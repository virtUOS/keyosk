package modelnotice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/metrics"
	"github.com/virtuos/keyosk/internal/notify"
)

const recordTimeout = 10 * time.Second

// Mailer sends each user one mail for the changes made to their profile
// together.
type Mailer struct {
	store    *database.Store
	notifier notify.Notifier
	frontend string
	enabled  bool
	now      func() time.Time
}

// NewMailer returns a Mailer. When enabled is false it sends nothing and
// marks the changes mailed, so turning it on later does not mail old ones.
func NewMailer(store *database.Store, n notify.Notifier, frontendURL string, enabled bool) *Mailer {
	return &Mailer{store: store, notifier: n, frontend: frontendURL, enabled: enabled, now: time.Now}
}

func ids(changes []database.ModelChange) []int64 {
	out := make([]int64, len(changes))
	for i, c := range changes {
		out[i] = c.ID
	}
	return out
}

// Run mails the changes not mailed yet. A profile whose own changes confirm
// within MailGrouping is held, so they go out in one mail. Failed sends leave
// the profile's changes unmailed; the next run retries those users only.
func (m *Mailer) Run(ctx context.Context) error {
	pending, err := m.store.UnmailedModelChanges(ctx)
	if err != nil {
		return fmt.Errorf("read unmailed model changes: %w", err)
	}
	if len(pending) == 0 {
		return nil
	}
	now := m.now()
	if !m.enabled {
		return m.store.MarkModelChangesMailed(ctx, ids(pending), now)
	}
	texts, err := LoadTexts(ctx, m.store)
	if err != nil {
		return err
	}
	watches, err := m.store.ModelWatches(ctx)
	if err != nil {
		return err
	}
	marks, err := m.store.ModelMarks(ctx)
	if err != nil {
		return err
	}
	def, err := m.store.GetDefaultProfile(ctx)
	if err != nil {
		return fmt.Errorf("read default profile: %w", err)
	}

	byProfile := map[int64][]database.ModelChange{}
	var order []int64
	for _, c := range pending {
		if _, ok := byProfile[c.ProfileID]; !ok {
			order = append(order, c.ProfileID)
		}
		byProfile[c.ProfileID] = append(byProfile[c.ProfileID], c)
	}

	for _, pid := range order {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		changes := byProfile[pid]
		if held(watches[pid], marks, now) {
			continue
		}
		recipients, err := m.store.ModelChangeRecipients(ctx, pid, def != nil && pid == def.ID, now)
		if err != nil {
			return err
		}
		sent, err := m.store.ModelChangeMailsSent(ctx, ids(changes))
		if err != nil {
			return err
		}
		failed := false
		for _, r := range recipients {
			var todo []database.ModelChange
			for _, c := range changes {
				if !sent[r.UserID][c.ID] {
					todo = append(todo, c)
				}
			}
			lists := Summarize(todo)
			if lists.Empty() {
				continue
			}
			err := m.notifier.Notify(ctx, Message(r.Email, r.Name, texts, lists, m.frontend))
			switch {
			case errors.Is(err, notify.ErrRejected):
				slog.Warn("model change notice rejected by the relay, not retrying",
					"email", r.Email, "err", err)
			case err != nil && ctx.Err() != nil:
				return ctx.Err()
			case err != nil:
				failed = true
				slog.Error("send model change notice", "email", r.Email, "err", err)
				metrics.JobItemFailed(metrics.JobModelNotices)
				continue
			}
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
			err = m.store.RecordModelChangeMail(rctx, r.UserID, ids(todo), now)
			cancel()
			if err != nil {
				failed = true
				slog.Error("record model change notice", "user_id", r.UserID, "err", err)
				metrics.JobItemFailed(metrics.JobModelNotices)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		if !failed {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
			err := m.store.MarkModelChangesMailed(rctx, ids(changes), now)
			cancel()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// held reports whether another change of the profile confirms within
// MailGrouping: a pending one, or the announcement of a mark on a model the
// profile has.
func held(w database.ModelWatch, marks []database.ModelMark, now time.Time) bool {
	limit := now.Add(MailGrouping)
	for _, p := range w.Pending {
		if p.ConfirmAt.Before(limit) {
			return true
		}
	}
	confirmed := map[string]bool{}
	for _, c := range w.Confirmed {
		confirmed[c] = true
	}
	for _, mk := range marks {
		if !mk.Announced && confirmed[mk.Model] && mk.MarkedAt.Add(MarkGrace).Before(limit) {
			return true
		}
	}
	return false
}
