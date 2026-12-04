package database

import (
	"context"
	"fmt"
	"time"

	"github.com/uptrace/bun"
)

// The kinds of change a profile's model list can go through. A model that is
// marked retiring is announced as ModelChangeRetiring before it is gone.
const (
	ModelChangeRetiring = "retiring"
	ModelChangeRemoved  = "removed"
	ModelChangeAdded    = "added"
)

// ModelPending is a difference between a profile's effective and confirmed
// lists that has not lasted long enough to be announced.
type ModelPending struct {
	Model     string    `json:"model"`
	Kind      string    `json:"kind"` // ModelChangeAdded or ModelChangeRemoved
	Since     time.Time `json:"since"`
	Marked    bool      `json:"marked"` // the model was marked retiring while pending
	ConfirmAt time.Time `json:"confirm_at"`
}

// ModelWatch is what the notice job last confirmed about a profile's models,
// and the differences it is still waiting on.
type ModelWatch struct {
	bun.BaseModel `bun:"table:model_watches"`

	ProfileID int64          `bun:"profile_id,pk"`
	Confirmed []string       `bun:"confirmed,type:text"` // JSON, never nil when written
	Pending   []ModelPending `bun:"pending,type:text"`   // JSON, never nil when written
	UpdatedAt time.Time      `bun:"updated_at,notnull"`
}

// ModelMark is an admin's note that a model is going away.
type ModelMark struct {
	bun.BaseModel `bun:"table:model_marks"`

	Model     string    `bun:"model,pk"`
	MarkedAt  time.Time `bun:"marked_at,notnull"`
	MarkedBy  string    `bun:"marked_by,notnull"`
	Announced bool      `bun:"announced,notnull"`
}

// ModelChange is a change that was announced for a profile.
type ModelChange struct {
	bun.BaseModel `bun:"table:model_changes"`

	ID        int64      `bun:"id,pk,autoincrement"`
	ProfileID int64      `bun:"profile_id,notnull"`
	Model     string     `bun:"model,notnull"`
	Kind      string     `bun:"kind,notnull"`
	CreatedAt time.Time  `bun:"created_at,notnull"`
	MailedAt  *time.Time `bun:"mailed_at"`
}

// Setting is a value an admin can change while the server runs.
type Setting struct {
	bun.BaseModel `bun:"table:settings"`

	Key       string    `bun:"key,pk"`
	Value     string    `bun:"value,notnull"`
	UpdatedAt time.Time `bun:"updated_at,notnull"`
	UpdatedBy string    `bun:"updated_by,notnull"`
}

// ModelWatches returns what the notice job last confirmed, by profile ID.
func (s *Store) ModelWatches(ctx context.Context) (map[int64]ModelWatch, error) {
	var rows []ModelWatch
	if err := s.db.NewSelect().Model(&rows).Scan(ctx); err != nil {
		return nil, fmt.Errorf("list model watches: %w", err)
	}
	out := make(map[int64]ModelWatch, len(rows))
	for _, w := range rows {
		if w.Confirmed == nil {
			w.Confirmed = []string{}
		}
		if w.Pending == nil {
			w.Pending = []ModelPending{}
		}
		out[w.ProfileID] = w
	}
	return out, nil
}

// ModelMarks returns the retiring marks, ordered by model.
func (s *Store) ModelMarks(ctx context.Context) ([]ModelMark, error) {
	var marks []ModelMark
	if err := s.db.NewSelect().Model(&marks).Order("model").Scan(ctx); err != nil {
		return nil, fmt.Errorf("list model marks: %w", err)
	}
	return marks, nil
}

// MarkModelRetiring returns false when the model was already marked; the
// existing mark is kept as it is.
func (s *Store) MarkModelRetiring(ctx context.Context, model, by string, at time.Time) (bool, error) {
	res, err := s.db.NewInsert().
		Model(&ModelMark{Model: model, MarkedAt: at, MarkedBy: by}).
		On("CONFLICT (model) DO NOTHING").Exec(ctx)
	if err != nil {
		return false, fmt.Errorf("mark model retiring: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("mark model retiring: %w", err)
	}
	return n > 0, nil
}

// UnmarkModelRetiring returns false when there was no mark.
func (s *Store) UnmarkModelRetiring(ctx context.Context, model string) (bool, error) {
	res, err := s.db.NewDelete().Model((*ModelMark)(nil)).Where("model = ?", model).Exec(ctx)
	if err != nil {
		return false, fmt.Errorf("unmark model retiring: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("unmark model retiring: %w", err)
	}
	return n > 0, nil
}

// ModelDetection is what one detection run writes, all in one transaction.
type ModelDetection struct {
	Watches   []ModelWatch  // upserted by profile ID
	Changes   []ModelChange // inserted
	Announced []string      // marks whose retiring changes are in Changes
	Cleared   []string      // marks to delete: their models left the gateway, removal confirmed
}

// ApplyModelDetection writes one detection run, or none of it.
func (s *Store) ApplyModelDetection(ctx context.Context, d ModelDetection) error {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for i := range d.Watches {
			w := d.Watches[i]
			if w.Confirmed == nil {
				w.Confirmed = []string{}
			}
			if w.Pending == nil {
				w.Pending = []ModelPending{}
			}
			if _, err := tx.NewInsert().Model(&w).
				On("CONFLICT (profile_id) DO UPDATE").
				Set("confirmed = EXCLUDED.confirmed").
				Set("pending = EXCLUDED.pending").
				Set("updated_at = EXCLUDED.updated_at").
				Exec(ctx); err != nil {
				return fmt.Errorf("save watch: %w", err)
			}
		}
		if len(d.Changes) > 0 {
			if _, err := tx.NewInsert().Model(&d.Changes).Exec(ctx); err != nil {
				return fmt.Errorf("insert changes: %w", err)
			}
		}
		if len(d.Announced) > 0 {
			if _, err := tx.NewUpdate().Model((*ModelMark)(nil)).
				Set("announced = 1").Where("model IN (?)", bun.In(d.Announced)).Exec(ctx); err != nil {
				return fmt.Errorf("mark announced: %w", err)
			}
		}
		if len(d.Cleared) > 0 {
			if _, err := tx.NewDelete().Model((*ModelMark)(nil)).
				Where("model IN (?)", bun.In(d.Cleared)).Exec(ctx); err != nil {
				return fmt.Errorf("clear marks: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("apply model detection: %w", err)
	}
	return nil
}

// RecordModelChanges inserts changes as they are; the dev seed uses it.
func (s *Store) RecordModelChanges(ctx context.Context, changes []ModelChange) error {
	if len(changes) == 0 {
		return nil
	}
	if _, err := s.db.NewInsert().Model(&changes).Exec(ctx); err != nil {
		return fmt.Errorf("record model changes: %w", err)
	}
	return nil
}

// ModelChangeMail records that a user was mailed about a change.
type ModelChangeMail struct {
	bun.BaseModel `bun:"table:model_change_mails"`

	ChangeID int64     `bun:"change_id,pk"`
	UserID   int64     `bun:"user_id,pk"`
	SentAt   time.Time `bun:"sent_at,notnull"`
}

// ModelChangeRecipient is a user a change is mailed to.
type ModelChangeRecipient struct {
	UserID int64
	Email  string
	Name   string
}

// UnmailedModelChanges returns the changes not yet marked as mailed, by ID.
func (s *Store) UnmailedModelChanges(ctx context.Context) ([]ModelChange, error) {
	var out []ModelChange
	if err := s.db.NewSelect().Model(&out).Where("mailed_at IS NULL").Order("id").Scan(ctx); err != nil {
		return nil, fmt.Errorf("list unmailed model changes: %w", err)
	}
	return out, nil
}

// ModelChangeRecipients are the users on the profile with a key that has not
// expired at now and is not marked missing. For the default profile, users
// with profile_id NULL count as well as those assigned it by ID.
func (s *Store) ModelChangeRecipients(ctx context.Context, profileID int64, isDefault bool, now time.Time) ([]ModelChangeRecipient, error) {
	var rows []struct {
		ID    int64  `bun:"id"`
		Email string `bun:"email"`
		Name  string `bun:"name"`
	}
	err := s.db.NewSelect().
		TableExpr("users AS u").
		ColumnExpr("u.id AS id, u.email AS email, u.name AS name").
		Join("JOIN api_keys AS k ON k.user_id = u.id").
		Where("k.expires_at > ?", now).
		Where("k.missing_since IS NULL").
		Where("(u.profile_id = ? OR (? AND u.profile_id IS NULL))", profileID, isDefault).
		GroupExpr("u.id").
		Order("u.id").
		Scan(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("list model change recipients: %w", err)
	}
	out := make([]ModelChangeRecipient, 0, len(rows))
	for _, r := range rows {
		out = append(out, ModelChangeRecipient{UserID: r.ID, Email: r.Email, Name: r.Name})
	}
	return out, nil
}

// ModelChangeMailsSent returns, by user ID, which of the changes were mailed
// to that user.
func (s *Store) ModelChangeMailsSent(ctx context.Context, changeIDs []int64) (map[int64]map[int64]bool, error) {
	out := map[int64]map[int64]bool{}
	if len(changeIDs) == 0 {
		return out, nil
	}
	var rows []ModelChangeMail
	if err := s.db.NewSelect().Model(&rows).Where("change_id IN (?)", bun.In(changeIDs)).Scan(ctx); err != nil {
		return nil, fmt.Errorf("list model change mails: %w", err)
	}
	for _, r := range rows {
		if out[r.UserID] == nil {
			out[r.UserID] = map[int64]bool{}
		}
		out[r.UserID][r.ChangeID] = true
	}
	return out, nil
}

// RecordModelChangeMail records that the user was mailed the changes. One
// already recorded is left as it is.
func (s *Store) RecordModelChangeMail(ctx context.Context, userID int64, changeIDs []int64, at time.Time) error {
	if len(changeIDs) == 0 {
		return nil
	}
	rows := make([]ModelChangeMail, 0, len(changeIDs))
	for _, id := range changeIDs {
		rows = append(rows, ModelChangeMail{ChangeID: id, UserID: userID, SentAt: at})
	}
	if _, err := s.db.NewInsert().Model(&rows).On("CONFLICT (change_id, user_id) DO NOTHING").Exec(ctx); err != nil {
		return fmt.Errorf("record model change mail: %w", err)
	}
	return nil
}

// MarkModelChangesMailed settles the changes: they are not offered again.
func (s *Store) MarkModelChangesMailed(ctx context.Context, ids []int64, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := s.db.NewUpdate().Model((*ModelChange)(nil)).
		Set("mailed_at = ?", at).Where("id IN (?)", bun.In(ids)).Exec(ctx); err != nil {
		return fmt.Errorf("mark model changes mailed: %w", err)
	}
	return nil
}

// RecentModelChanges returns the profile's changes created after the given
// time, oldest first.
func (s *Store) RecentModelChanges(ctx context.Context, profileID int64, after time.Time) ([]ModelChange, error) {
	var out []ModelChange
	if err := s.db.NewSelect().Model(&out).
		Where("profile_id = ?", profileID).Where("created_at > ?", after).
		Order("id").Scan(ctx); err != nil {
		return nil, fmt.Errorf("list recent model changes: %w", err)
	}
	return out, nil
}

// SetModelNoticeSeen raises notices_seen_through to throughID. Only when that
// raises it does it set notice_note_until to noteUntil, so reopening the popup
// and closing it again does not stretch the note, and notices_shown_after to
// the old notices_seen_through, so the note's Details shows what the popup
// closed showed.
func (s *Store) SetModelNoticeSeen(ctx context.Context, userID, throughID int64, noteUntil time.Time) error {
	// Every expression reads the row as it was, so notices_shown_after gets the
	// old notices_seen_through.
	if _, err := s.db.NewUpdate().Model((*User)(nil)).
		Set("notices_shown_after = notices_seen_through").
		Set("notices_seen_through = ?", throughID).
		Set("notice_note_until = ?", noteUntil).
		Where("id = ?", userID).Where("notices_seen_through < ?", throughID).Exec(ctx); err != nil {
		return fmt.Errorf("set model notice seen: %w", err)
	}
	return nil
}

// DismissModelNoticeNote ends the corner note at the given time.
func (s *Store) DismissModelNoticeNote(ctx context.Context, userID int64, at time.Time) error {
	if _, err := s.db.NewUpdate().Model((*User)(nil)).
		Set("notice_note_until = ?", at).Where("id = ?", userID).Exec(ctx); err != nil {
		return fmt.Errorf("dismiss model notice note: %w", err)
	}
	return nil
}

// Settings returns the values saved under the keys; a key never saved is
// absent.
func (s *Store) Settings(ctx context.Context, keys ...string) (map[string]string, error) {
	out := map[string]string{}
	if len(keys) == 0 {
		return out, nil
	}
	var rows []Setting
	if err := s.db.NewSelect().Model(&rows).Where("key IN (?)", bun.In(keys)).Scan(ctx); err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	for _, r := range rows {
		out[r.Key] = r.Value
	}
	return out, nil
}

// SaveSettings upserts the values in one transaction.
func (s *Store) SaveSettings(ctx context.Context, values map[string]string, by string, at time.Time) error {
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		for k, v := range values {
			if _, err := tx.NewInsert().
				Model(&Setting{Key: k, Value: v, UpdatedAt: at, UpdatedBy: by}).
				On("CONFLICT (key) DO UPDATE").
				Set("value = EXCLUDED.value").
				Set("updated_at = EXCLUDED.updated_at").
				Set("updated_by = EXCLUDED.updated_by").
				Exec(ctx); err != nil {
				return fmt.Errorf("save setting %q: %w", k, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	return nil
}
