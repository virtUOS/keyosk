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
	Cleared   []string      // marks to delete: their models left the gateway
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
