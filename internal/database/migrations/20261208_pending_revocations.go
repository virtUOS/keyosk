package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

// Queue the keys whose revocation failed when a new key replaced them.
//
// Once the new key is stored, nothing else refers to the old one, so neither
// its owner nor an admin can revoke it through the portal; until now it stayed
// valid until it expired. A row here keeps it revocable: a background job
// retries the revocation and removes the row once the gateway has no such key,
// or once the key has expired, when the gateway refuses it anyway (#168).
//
// user_id has no foreign key, and subject_email is copied, as in
// audit_events: a key still has to be revoked after its owner's account is
// gone, and the audit event for it names the owner.
func init() {
	Migrations.MustRegister(inTx(func(ctx context.Context, tx bun.Tx) error {
		for _, stmt := range []string{
			`CREATE TABLE pending_revocations (
				id            INTEGER PRIMARY KEY AUTOINCREMENT,
				user_id       INTEGER  NOT NULL,
				subject_email TEXT     NOT NULL,
				key_ref       TEXT     NOT NULL,
				key_prefix    TEXT     NOT NULL,
				expires_at    DATETIME NOT NULL,
				created_at    DATETIME NOT NULL,
				attempts      INTEGER  NOT NULL DEFAULT 0,
				last_error    TEXT     NOT NULL DEFAULT '',
				last_tried_at DATETIME
			)`,
			// The dashboard asks on every load whether its user has one.
			`CREATE INDEX idx_pending_revocations_user_id ON pending_revocations (user_id)`,
		} {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("create pending_revocations: %w", err)
			}
		}
		return nil
	}), inTx(func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.ExecContext(ctx, `DROP TABLE pending_revocations`); err != nil {
			return fmt.Errorf("drop pending_revocations: %w", err)
		}
		return nil
	}))
}
