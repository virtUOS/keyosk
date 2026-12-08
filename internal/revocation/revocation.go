// Package revocation retries the revocation of keys that a new key replaced,
// when revoking them at the time failed.
//
// A user who regenerates a key because it leaked expects the old one to stop
// working. The new key is stored before the old one is revoked, so that a
// failure never leaves the user without a key, but from then on nothing in the
// portal refers to the old key: neither its owner nor an admin could revoke it
// later. So when the revocation fails, the handler queues the old key, and
// this job retries it until the gateway no longer has it (#168).
package revocation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/keyprovider"
	"github.com/virtuos/keyosk/internal/metrics"
)

// gateway is the slice of the key provider this job needs.
type gateway interface {
	DeleteKey(ctx context.Context, ref string) error
}

// Runner retries queued revocations.
type Runner struct {
	store *database.Store
	keys  gateway
}

// NewRunner returns a Runner.
func NewRunner(store *database.Store, keys gateway) *Runner {
	return &Runner{store: store, keys: keys}
}

// Run tries every queued revocation once.
//
// A key the gateway no longer has counts as revoked, whoever removed it. A key
// that expired before it could be revoked is dropped from the queue, since the
// gateway refuses it anyway. One key's failure does not stop the others; it
// stays queued for the next run. A cancelled ctx ends the run with its error;
// the keys left over are not failures.
func (r *Runner) Run(ctx context.Context) error {
	queued, err := r.store.PendingRevocations(ctx)
	if err != nil {
		return fmt.Errorf("list pending revocations: %w", err)
	}
	for i := range queued {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p := &queued[i]
		if err := r.revoke(ctx, p); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// key_ref is the token the gateway knows the key by, so that an
			// admin can delete it there directly (see concepts/gateway.md).
			slog.Error("retry revocation", "key_prefix", p.KeyPrefix, "key_ref", p.KeyRef,
				"user_id", p.UserID, "attempts", p.Attempts+1, "err", err)
			metrics.JobItemFailed(metrics.JobKeyRevocation)
		}
	}
	return nil
}

func (r *Runner) revoke(ctx context.Context, p *database.PendingRevocation) error {
	if !p.ExpiresAt.After(time.Now()) {
		if err := r.store.DropRevocation(ctx, p.ID); err != nil {
			return fmt.Errorf("drop the revocation of an expired key: %w", err)
		}
		slog.Info("dropped the revocation of a key that expired first",
			"key_prefix", p.KeyPrefix, "user_id", p.UserID)
		return nil
	}
	if err := r.keys.DeleteKey(ctx, p.KeyRef); err != nil && !errors.Is(err, keyprovider.ErrKeyNotFound) {
		if ctx.Err() != nil {
			// Shutting down cut the attempt short, which says nothing about
			// the gateway, and the cancelled ctx could not record it anyway.
			return err
		}
		if recErr := r.store.RecordRevocationFailure(ctx, p.ID, err.Error()); recErr != nil {
			slog.Error("record a failed revocation", "key_prefix", p.KeyPrefix, "err", recErr)
		}
		return fmt.Errorf("delete key upstream: %w", err)
	}
	detail := fmt.Sprintf("key %s, revoked on attempt %d", p.KeyPrefix, p.Attempts+1)
	if err := r.store.FinishRevocation(ctx, p, detail); err != nil {
		return fmt.Errorf("remove the revoked key from the queue: %w", err)
	}
	slog.Info("revoked a replaced key", "key_prefix", p.KeyPrefix, "user_id", p.UserID)
	return nil
}

// Start runs the job on an interval until ctx is cancelled.
func (r *Runner) Start(ctx context.Context, every time.Duration) {
	metrics.JobStarted(metrics.JobKeyRevocation, every)
	run := func() {
		err := r.Run(ctx)
		if ctx.Err() != nil {
			// Shutting down: a run cut short is neither an error nor a success.
			return
		}
		if err != nil {
			slog.Error("key revocation run", "err", err)
			return
		}
		metrics.JobSucceeded(metrics.JobKeyRevocation)
	}
	// Run once at startup, so a restart does not delay a revocation.
	run()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			run()
		case <-ctx.Done():
			return
		}
	}
}
