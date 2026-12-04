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
	if u.NoticesSeenThrough != 0 || u.NoticesShownAfter != 0 || u.NoticeNoteUntil != nil {
		t.Errorf("new user has NoticesSeenThrough %d, NoticesShownAfter %d, NoticeNoteUntil %v; want 0, 0 and nil",
			u.NoticesSeenThrough, u.NoticesShownAfter, u.NoticeNoteUntil)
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

func TestModelChangeRecipients(t *testing.T) {
	s := migratedStore(t, "mcr")
	ctx := context.Background()
	def := defaultProfileForNotices(t, s)
	now := time.Now().UTC()
	op := &Profile{Name: "other", CreatedAt: now, UpdatedAt: now}
	if _, err := s.CreateProfile(ctx, op, nil); err != nil {
		t.Fatal(err)
	}

	mk := func(name string, profile *int64, exp *time.Time) *User {
		t.Helper()
		u, err := s.GetOrCreateUser(ctx, "sub-"+name, name+"@x.y", name)
		if err != nil {
			t.Fatal(err)
		}
		if profile != nil {
			if _, err := s.db.ExecContext(ctx, `UPDATE users SET profile_id = ? WHERE id = ?`, *profile, u.ID); err != nil {
				t.Fatal(err)
			}
		}
		if exp != nil {
			k := &APIKey{UserID: u.ID, KeyRef: "sk-" + name, KeyPrefix: "sk-" + name, ExpiresAt: *exp}
			if err := s.ReplaceAPIKey(ctx, k); err != nil {
				t.Fatal(err)
			}
			if name == "missing" {
				if _, err := s.MarkKeyMissing(ctx, k.ID, u.ID, u.Email, "gone"); err != nil {
					t.Fatal(err)
				}
			}
		}
		return u
	}
	valid := now.Add(24 * time.Hour)
	past := now.Add(-time.Hour)
	nullDefault := mk("nulldefault", nil, &valid)
	byID := mk("byid", &def.ID, &valid)
	other := mk("other", &op.ID, &valid)
	mk("expired", nil, &past)
	mk("missing", nil, &valid)
	mk("nokey", nil, nil)

	ids := func(rs []ModelChangeRecipient) map[int64]bool {
		m := map[int64]bool{}
		for _, r := range rs {
			m[r.UserID] = true
		}
		return m
	}
	got, err := s.ModelChangeRecipients(ctx, def.ID, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if m := ids(got); len(got) != 2 || !m[nullDefault.ID] || !m[byID.ID] {
		t.Errorf("default recipients = %+v, want nulldefault and byid", got)
	}
	for _, r := range got {
		if r.Email == "" || r.Name == "" {
			t.Errorf("recipient lacks email or name: %+v", r)
		}
	}
	got, err = s.ModelChangeRecipients(ctx, op.ID, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].UserID != other.ID {
		t.Errorf("other recipients = %+v, want only other", got)
	}
}

func TestModelChangeMails(t *testing.T) {
	s := migratedStore(t, "mcm")
	ctx := context.Background()
	def := defaultProfileForNotices(t, s)
	now := time.Now().UTC()
	u1, _ := s.GetOrCreateUser(ctx, "s1", "a@b.c", "A")
	changes := []ModelChange{
		{ProfileID: def.ID, Model: "m1", Kind: ModelChangeAdded, CreatedAt: now},
		{ProfileID: def.ID, Model: "m2", Kind: ModelChangeAdded, CreatedAt: now},
		{ProfileID: def.ID, Model: "m3", Kind: ModelChangeRemoved, CreatedAt: now},
	}
	if err := s.RecordModelChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	un, err := s.UnmailedModelChanges(ctx)
	if err != nil || len(un) != 3 {
		t.Fatalf("unmailed = %+v, %v", un, err)
	}
	c1, c2, c3 := un[0].ID, un[1].ID, un[2].ID
	for i := 0; i < 2; i++ {
		if err := s.RecordModelChangeMail(ctx, u1.ID, []int64{c1, c2}, now); err != nil {
			t.Fatal(err)
		}
	}
	sent, err := s.ModelChangeMailsSent(ctx, []int64{c1, c2, c3})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]map[int64]bool{u1.ID: {c1: true, c2: true}}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("sent = %v, want %v", sent, want)
	}
	if err := s.MarkModelChangesMailed(ctx, []int64{c1}, now); err != nil {
		t.Fatal(err)
	}
	un, err = s.UnmailedModelChanges(ctx)
	if err != nil || len(un) != 2 || un[0].ID != c2 || un[1].ID != c3 {
		t.Errorf("unmailed after = %+v, %v", un, err)
	}
}

func TestRecentModelChanges(t *testing.T) {
	s := migratedStore(t, "rmc")
	ctx := context.Background()
	def := defaultProfileForNotices(t, s)
	now := time.Now().UTC()
	op := &Profile{Name: "other", CreatedAt: now, UpdatedAt: now}
	if _, err := s.CreateProfile(ctx, op, nil); err != nil {
		t.Fatal(err)
	}
	err := s.RecordModelChanges(ctx, []ModelChange{
		{ProfileID: def.ID, Model: "old", Kind: ModelChangeAdded, CreatedAt: now.Add(-40 * 24 * time.Hour)},
		{ProfileID: def.ID, Model: "mid", Kind: ModelChangeAdded, CreatedAt: now.Add(-2 * 24 * time.Hour)},
		{ProfileID: def.ID, Model: "new", Kind: ModelChangeRemoved, CreatedAt: now.Add(-time.Hour)},
		{ProfileID: op.ID, Model: "elsewhere", Kind: ModelChangeAdded, CreatedAt: now.Add(-time.Hour)},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.RecentModelChanges(ctx, def.ID, now.Add(-30*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Model != "mid" || got[1].Model != "new" {
		t.Errorf("recent = %+v, want mid then new", got)
	}
}

func TestSetModelNoticeSeen(t *testing.T) {
	s := migratedStore(t, "msn")
	ctx := context.Background()
	u, _ := s.GetOrCreateUser(ctx, "s1", "a@b.c", "A")
	base := time.Now().UTC().Truncate(time.Second)
	t1, t2, t3, t4, t5 := base.Add(1*time.Hour), base.Add(2*time.Hour), base.Add(3*time.Hour), base.Add(4*time.Hour), base.Add(5*time.Hour)

	// shownAfter is the seen value before the last raise: the popup closed
	// last showed the changes after it, up to the seen one.
	check := func(through, shownAfter int64, until time.Time) {
		t.Helper()
		got, err := s.GetUserByID(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.NoticesSeenThrough != through || got.NoticesShownAfter != shownAfter ||
			got.NoticeNoteUntil == nil || !got.NoticeNoteUntil.Equal(until) {
			t.Errorf("seen through %d, shown after %d, note until %v; want %d, %d, %v",
				got.NoticesSeenThrough, got.NoticesShownAfter, got.NoticeNoteUntil, through, shownAfter, until)
		}
	}
	steps := []struct {
		through   int64
		at        time.Time
		wantID    int64
		wantAfter int64
		wantAt    time.Time
	}{{5, t1, 5, 0, t1}, {5, t2, 5, 0, t1}, {3, t3, 5, 0, t1}, {7, t4, 7, 5, t4}, {6, t4, 7, 5, t4}}
	for _, st := range steps {
		if err := s.SetModelNoticeSeen(ctx, u.ID, st.through, st.at); err != nil {
			t.Fatal(err)
		}
		check(st.wantID, st.wantAfter, st.wantAt)
	}
	if err := s.DismissModelNoticeNote(ctx, u.ID, t5); err != nil {
		t.Fatal(err)
	}
	check(7, 5, t5)
}

func TestSettings(t *testing.T) {
	s := migratedStore(t, "set")
	ctx := context.Background()
	at := time.Now().UTC()
	if err := s.SaveSettings(ctx, map[string]string{"a": "1", "b": "2"}, "admin@x", at); err != nil {
		t.Fatal(err)
	}
	got, err := s.Settings(ctx, "a", "b", "c")
	if err != nil || !reflect.DeepEqual(got, map[string]string{"a": "1", "b": "2"}) {
		t.Fatalf("settings = %v, %v", got, err)
	}
	if err := s.SaveSettings(ctx, map[string]string{"a": "9"}, "other@x", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Settings(ctx, "a", "b")
	if got["a"] != "9" || got["b"] != "2" {
		t.Errorf("after overwrite = %v", got)
	}
	if got, err := s.Settings(ctx); err != nil || len(got) != 0 {
		t.Errorf("no keys = %v, %v", got, err)
	}
}
