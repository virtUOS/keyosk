package database

import (
	"context"
	"reflect"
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

func TestModelWatchRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := migratedStore(t, t.Name())
	def := defaultProfileForNotices(t, s)
	t0 := time.Now().UTC().Truncate(time.Second)
	want := ModelWatch{
		ProfileID: def.ID,
		Confirmed: []string{"a", "b"},
		Pending:   []ModelPending{{Model: "c", Kind: ModelChangeAdded, Since: t0, ConfirmAt: t0.Add(6 * time.Hour)}},
		UpdatedAt: t0,
	}
	if err := s.ApplyModelDetection(ctx, ModelDetection{Watches: []ModelWatch{want}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ModelWatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, ok := got[def.ID]
	if !ok {
		t.Fatalf("no watch for profile %d in %v", def.ID, got)
	}
	if !reflect.DeepEqual(w.Confirmed, want.Confirmed) || len(w.Pending) != 1 {
		t.Fatalf("got %+v, want %+v", w, want)
	}
	p, wp := w.Pending[0], want.Pending[0]
	if p.Model != wp.Model || p.Kind != wp.Kind || !p.Since.Equal(wp.Since) || !p.ConfirmAt.Equal(wp.ConfirmAt) {
		t.Errorf("pending = %+v, want %+v", p, wp)
	}
	if !w.UpdatedAt.Equal(t0) {
		t.Errorf("UpdatedAt = %v, want %v", w.UpdatedAt, t0)
	}

	empty := ModelWatch{ProfileID: def.ID, UpdatedAt: t0}
	if err := s.ApplyModelDetection(ctx, ModelDetection{Watches: []ModelWatch{empty}}); err != nil {
		t.Fatal(err)
	}
	got, err = s.ModelWatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w = got[def.ID]
	if w.Confirmed == nil || len(w.Confirmed) != 0 || w.Pending == nil || len(w.Pending) != 0 {
		t.Errorf("empty watch read back as %#v, %#v; want empty slices", w.Confirmed, w.Pending)
	}
	var raw string
	if err := s.db.NewRaw(`SELECT confirmed || pending FROM model_watches`).Scan(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	if raw != "[][]" {
		t.Errorf("stored %q, want [][]", raw)
	}
}

func TestApplyModelDetectionIsAtomic(t *testing.T) {
	ctx := context.Background()
	s := migratedStore(t, t.Name())
	def := defaultProfileForNotices(t, s)
	now := time.Now().UTC()
	err := s.ApplyModelDetection(ctx, ModelDetection{
		Watches: []ModelWatch{{ProfileID: def.ID, Confirmed: []string{"a"}, UpdatedAt: now}},
		Changes: []ModelChange{
			{ProfileID: def.ID, Model: "a", Kind: ModelChangeAdded, CreatedAt: now},
			{ProfileID: def.ID, Model: "b", Kind: "bogus", CreatedAt: now},
		},
	})
	if err == nil {
		t.Fatal("a change of kind bogus was accepted")
	}
	for _, table := range []string{"model_watches", "model_changes"} {
		var n int
		if err := s.db.NewRaw(`SELECT COUNT(*) FROM `+table).Scan(ctx, &n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s has %d rows after a failed detection, want 0", table, n)
		}
	}
}

func TestMarkModelRetiring(t *testing.T) {
	ctx := context.Background()
	s := migratedStore(t, t.Name())
	at := time.Now().UTC().Truncate(time.Second)

	if ok, err := s.MarkModelRetiring(ctx, "m", "first", at); err != nil || !ok {
		t.Fatalf("first mark = %v, %v; want true", ok, err)
	}
	if ok, err := s.MarkModelRetiring(ctx, "m", "second", at.Add(time.Hour)); err != nil || ok {
		t.Fatalf("second mark = %v, %v; want false", ok, err)
	}
	marks, err := s.ModelMarks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(marks) != 1 || marks[0].MarkedBy != "first" || !marks[0].MarkedAt.Equal(at) {
		t.Errorf("marks = %+v, want the first one kept", marks)
	}
	if ok, err := s.UnmarkModelRetiring(ctx, "m"); err != nil || !ok {
		t.Errorf("unmark = %v, %v; want true", ok, err)
	}
	if ok, err := s.UnmarkModelRetiring(ctx, "m"); err != nil || ok {
		t.Errorf("second unmark = %v, %v; want false", ok, err)
	}
}

func TestApplyModelDetectionAnnouncesAndClears(t *testing.T) {
	ctx := context.Background()
	s := migratedStore(t, t.Name())
	at := time.Now().UTC()
	for _, m := range []string{"y", "x"} {
		if _, err := s.MarkModelRetiring(ctx, m, "admin", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ApplyModelDetection(ctx, ModelDetection{Announced: []string{"x"}, Cleared: []string{"y"}}); err != nil {
		t.Fatal(err)
	}
	marks, err := s.ModelMarks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(marks) != 1 || marks[0].Model != "x" || !marks[0].Announced {
		t.Errorf("marks = %+v, want only x, announced", marks)
	}
}

// defaultProfileForNotices creates a default profile, which a migrated store
// does not have, and reads it back through GetDefaultProfile.
func defaultProfileForNotices(t *testing.T, s *Store) *Profile {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	p := &Profile{Name: "default", IsDefault: true, CreatedAt: now, UpdatedAt: now}
	if _, err := s.CreateProfile(ctx, p, nil); err != nil {
		t.Fatal(err)
	}
	def, err := s.GetDefaultProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return def
}
