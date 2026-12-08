package database

import (
	"context"
	"time"

	"github.com/uptrace/bun"
)

// --- Pending revocations ---
//
// A new key replaces the old one before the old one is revoked, so that a
// failure never leaves the user without a key. If the revocation then fails,
// the old key is queued here, and the revocation job retries it.

// QueueRevocation records a replaced key whose revocation failed. lastError
// is that failure, counted as the first attempt.
func (s *Store) QueueRevocation(ctx context.Context, p *PendingRevocation, lastError string) error {
	now := time.Now()
	p.CreatedAt = now
	p.Attempts = 1
	p.LastError = lastError
	p.LastTriedAt = &now
	_, err := s.db.NewInsert().Model(p).Exec(ctx)
	return err
}

// PendingRevocations returns the queued revocations, oldest first.
func (s *Store) PendingRevocations(ctx context.Context) ([]PendingRevocation, error) {
	var ps []PendingRevocation
	err := s.db.NewSelect().Model(&ps).Order("id").Scan(ctx)
	return ps, err
}

// HasPendingRevocation reports whether a key the user replaced is still
// waiting to be revoked. A queued key that has expired does not count: the
// gateway refuses it already, though the job drops it only on its next run.
func (s *Store) HasPendingRevocation(ctx context.Context, userID int64) (bool, error) {
	return s.db.NewSelect().Model((*PendingRevocation)(nil)).
		Where("user_id = ?", userID).
		Where("expires_at > ?", time.Now()).
		Exists(ctx)
}

// CountPendingRevocations counts the queued revocations.
func (s *Store) CountPendingRevocations(ctx context.Context) (int, error) {
	n, err := s.db.NewSelect().Model((*PendingRevocation)(nil)).Count(ctx)
	return int(n), err
}

// RecordRevocationFailure notes another failed attempt at a queued revocation.
func (s *Store) RecordRevocationFailure(ctx context.Context, id int64, lastError string) error {
	_, err := s.db.NewUpdate().Model((*PendingRevocation)(nil)).
		Set("attempts = attempts + 1").
		Set("last_error = ?", lastError).
		Set("last_tried_at = ?", time.Now()).
		Where("id = ?", id).
		Exec(ctx)
	return err
}

// FinishRevocation removes a queued key the gateway no longer has, and records
// that it was revoked, in one transaction: the event is recorded once, however
// many times the job finds the key gone.
func (s *Store) FinishRevocation(ctx context.Context, p *PendingRevocation, detail string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewDelete().Model((*PendingRevocation)(nil)).
			Where("id = ?", p.ID).Exec(ctx)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return recordKeyAudit(ctx, tx, AuditOldKeyRevoked, p.UserID, p.SubjectEmail, detail)
	})
}

// DropRevocation removes a queued key without revoking it, for a key that
// expired first: the gateway refuses it anyway.
func (s *Store) DropRevocation(ctx context.Context, id int64) error {
	_, err := s.db.NewDelete().Model((*PendingRevocation)(nil)).
		Where("id = ?", id).Exec(ctx)
	return err
}
