package database

import (
	"context"
	"testing"
	"time"
)

func TestModelNoticeSchema(t *testing.T) {
	ctx := context.Background()
	s := migratedStore(t, t.Name())
	// The test database is opened without the pragma the real one has.
	if _, err := s.db.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()

	p := &Profile{Name: "notices", Models: []string{"a"}, CreatedAt: now, UpdatedAt: now}
	if _, err := s.db.NewInsert().Model(p).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	bad := &ModelChange{ProfileID: p.ID, Model: "a", Kind: "renamed", CreatedAt: now}
	if _, err := s.db.NewInsert().Model(bad).Exec(ctx); err == nil {
		t.Error("a change of kind renamed was accepted")
	}

	good := &ModelChange{ProfileID: p.ID, Model: "a", Kind: ModelChangeRetiring, CreatedAt: now}
	if _, err := s.db.NewInsert().Model(good).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	watch := &ModelWatch{ProfileID: p.ID, Confirmed: []string{"a"}, Pending: []ModelPending{}, UpdatedAt: now}
	if _, err := s.db.NewInsert().Model(watch).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := s.db.NewDelete().Model((*Profile)(nil)).Where("id = ?", p.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"model_watches", "model_changes"} {
		var n int
		if err := s.db.NewRaw(`SELECT COUNT(*) FROM `+table).Scan(ctx, &n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s has %d rows after its profile was deleted, want 0", table, n)
		}
	}

	u, err := s.GetOrCreateUser(ctx, "sub-notice", "n@example.org", "N")
	if err != nil {
		t.Fatal(err)
	}
	if u.NoticesSeenThrough != 0 || u.NoticeNoteUntil != nil {
		t.Errorf("new user has NoticesSeenThrough %d, NoticeNoteUntil %v; want 0 and nil",
			u.NoticesSeenThrough, u.NoticeNoteUntil)
	}
}
