package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/virtuos/keyosk/internal/database"
)

// The prune deletes what is older than the retention, counted from now, and
// a retention of zero deletes nothing.
func TestPruneAuditLog(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := database.NewStore(db)
	ctx := context.Background()
	if err := store.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordAudit(ctx, &database.AuditEvent{
		Action: database.AuditKeyGenerated, ActorEmail: "a@b.c", SubjectEmail: "a@b.c",
	}); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		events, err := store.ListAuditEvents(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(events)
	}

	// Seen from 100 days on, the event recorded now is 100 days old.
	later := time.Now().AddDate(0, 0, 100)
	pruneAuditLog(ctx, store, 0, later)
	if count() != 1 {
		t.Fatal("a retention of zero deleted an event")
	}
	pruneAuditLog(ctx, store, 101, later)
	if count() != 1 {
		t.Fatal("an event within the retention was deleted")
	}
	pruneAuditLog(ctx, store, 90, later)
	if count() != 0 {
		t.Error("an event older than the retention was kept")
	}
}
