package migrations

import (
	"context"
	"fmt"

	"github.com/uptrace/bun"
)

// Mark every key as out of date, so the limit sync pushes each one again.
//
// A push now also restricts the key to the gateway's model routes (#257). A
// key issued before that keeps the management routes until it is pushed, and
// without this that would be whenever its profile next changes.
//
// This is what `keyosk -resync-limits` does. The statement is written out
// here, since a migration must not change with the code it once ran beside.
func init() {
	Migrations.MustRegister(inTx(func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE api_keys SET synced_rev = NULL`); err != nil {
			return fmt.Errorf("mark every key for a limit sync: %w", err)
		}
		return nil
	}), inTx(func(ctx context.Context, tx bun.Tx) error {
		// Nothing to undo: the keys are pushed once more, with the limits
		// they already have.
		return nil
	}))
}
