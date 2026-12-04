package database

import (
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
