package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

// Tables for telling users that the models on their profile are going away,
// are gone, or are new.
//
//   - model_watches holds, per profile, the list the job last confirmed and the
//     differences it is still waiting to confirm.
//   - model_marks holds the models an admin marked as retiring.
//   - model_changes holds the announced changes; the popup and the mails read it.
//   - model_change_mails records each mail sent for a change, per user.
//   - settings holds values an admin changes while the server runs.
//
// users.notices_seen_through is the newest change the user closed the popup on,
// users.notices_shown_after what it was before, so that the changes in
// between are the ones that popup showed, and users.notice_note_until ends
// the note that follows it.
func init() {
	Migrations.MustRegister(inTx(func(ctx context.Context, tx bun.Tx) error {
		for _, stmt := range []string{
			`CREATE TABLE model_watches (
				profile_id INTEGER PRIMARY KEY REFERENCES profiles(id) ON DELETE CASCADE,
				confirmed  TEXT     NOT NULL DEFAULT '[]',
				pending    TEXT     NOT NULL DEFAULT '[]',
				updated_at DATETIME NOT NULL
			)`,
			`CREATE TABLE model_marks (
				model     TEXT PRIMARY KEY,
				marked_at DATETIME NOT NULL,
				marked_by TEXT     NOT NULL,
				announced INTEGER  NOT NULL DEFAULT 0
			)`,
			`CREATE TABLE model_changes (
				id         INTEGER PRIMARY KEY AUTOINCREMENT,
				profile_id INTEGER  NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
				model      TEXT     NOT NULL,
				kind       TEXT     NOT NULL CHECK (kind IN ('retiring', 'removed', 'added')),
				created_at DATETIME NOT NULL,
				mailed_at  DATETIME
			)`,
			`CREATE INDEX idx_model_changes_profile ON model_changes (profile_id, created_at)`,
			`CREATE TABLE model_change_mails (
				change_id INTEGER  NOT NULL REFERENCES model_changes(id) ON DELETE CASCADE,
				user_id   INTEGER  NOT NULL REFERENCES users(id) ON DELETE CASCADE,
				sent_at   DATETIME NOT NULL,
				PRIMARY KEY (change_id, user_id)
			)`,
			`CREATE TABLE settings (
				key        TEXT PRIMARY KEY,
				value      TEXT     NOT NULL,
				updated_at DATETIME NOT NULL,
				updated_by TEXT     NOT NULL
			)`,
			`ALTER TABLE users ADD COLUMN notices_seen_through INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE users ADD COLUMN notices_shown_after INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE users ADD COLUMN notice_note_until DATETIME`,
		} {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("create the model notice tables: %w", err)
			}
		}
		return nil
	}), inTx(func(ctx context.Context, tx bun.Tx) error {
		for _, stmt := range []string{
			`ALTER TABLE users DROP COLUMN notice_note_until`,
			`ALTER TABLE users DROP COLUMN notices_shown_after`,
			`ALTER TABLE users DROP COLUMN notices_seen_through`,
			`DROP TABLE settings`,
			`DROP TABLE model_change_mails`,
			`DROP TABLE model_changes`,
			`DROP TABLE model_marks`,
			`DROP TABLE model_watches`,
		} {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("drop the model notice tables: %w", err)
			}
		}
		return nil
	}))
}
