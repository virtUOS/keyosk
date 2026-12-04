package modelnotice

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/keyprovider"
)

func detectSetup(t *testing.T, name string, models ...string) (*Detector, *database.Store, *keyprovider.Fake, *time.Time) {
	t.Helper()
	sqldb, err := sql.Open("sqlite", "file:"+name+"?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	db := bun.NewDB(sqldb, sqlitedialect.New())
	t.Cleanup(func() { db.Close() })
	s := database.NewStore(db)
	ctx := context.Background()
	if err := s.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.SeedDefaultProfile(ctx); err != nil {
		t.Fatal(err)
	}
	fake := &keyprovider.Fake{AvailableModels: models}
	d := NewDetector(s, fake)
	now := t0
	d.now = func() time.Time { return now }
	return d, s, fake, &now
}

func mustRun(t *testing.T, d *Detector) {
	t.Helper()
	if err := d.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func changes(t *testing.T, s *database.Store) []database.ModelChange {
	t.Helper()
	c, err := s.UnmailedModelChanges(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDetectSkipsWhenTheGatewayFails(t *testing.T) {
	d, s, fake, _ := detectSetup(t, "detect_fails", "a")
	boom := errors.New("boom")
	fake.ModelsErr = boom
	if err := d.Run(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap boom", err)
	}
	w, err := s.ModelWatches(context.Background())
	if err != nil || len(w) != 0 {
		t.Fatalf("watches = %v, %v; want none", w, err)
	}
}

func TestDetectSkipsAnEmptyList(t *testing.T) {
	d, s, _, _ := detectSetup(t, "detect_empty")
	if err := d.Run(context.Background()); !errors.Is(err, ErrNoModels) {
		t.Fatalf("err = %v, want ErrNoModels", err)
	}
	w, err := s.ModelWatches(context.Background())
	if err != nil || len(w) != 0 {
		t.Fatalf("watches = %v, %v; want none", w, err)
	}
}

func TestDetectBaselinesThenAnnounces(t *testing.T) {
	d, s, fake, now := detectSetup(t, "detect_baseline", "a", "b")
	mustRun(t, d)
	w, _ := s.ModelWatches(context.Background())
	if len(w) != 1 {
		t.Fatalf("watches = %d, want 1", len(w))
	}
	if c := changes(t, s); len(c) != 0 {
		t.Fatalf("baseline changes = %v", c)
	}
	fake.AvailableModels = []string{"a"}
	mustRun(t, d)
	*now = t0.Add(LongWait)
	mustRun(t, d)
	def, _ := s.GetDefaultProfile(context.Background())
	c := changes(t, s)
	if len(c) != 1 || c[0].Kind != database.ModelChangeRemoved || c[0].Model != "b" || c[0].ProfileID != def.ID {
		t.Fatalf("changes = %+v", c)
	}
}

func marks(t *testing.T, s *database.Store) map[string]database.ModelMark {
	t.Helper()
	ms, err := s.ModelMarks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]database.ModelMark{}
	for _, m := range ms {
		out[m.Model] = m
	}
	return out
}

func TestDetectAnnouncesAMarkAfterTheGrace(t *testing.T) {
	ctx := context.Background()
	d, s, _, now := detectSetup(t, "detect_mark", "a", "b")
	if _, err := s.CreateProfile(ctx, &database.Profile{Name: "restricted", Models: []string{"a"}}, nil); err != nil {
		t.Fatal(err)
	}
	mustRun(t, d)
	if _, err := s.MarkModelRetiring(ctx, "b", "admin", t0); err != nil {
		t.Fatal(err)
	}
	*now = t0.Add(59 * time.Minute)
	mustRun(t, d)
	if c := changes(t, s); len(c) != 0 {
		t.Fatalf("before the grace: %+v", c)
	}
	*now = t0.Add(time.Hour)
	mustRun(t, d)
	def, _ := s.GetDefaultProfile(ctx)
	c := changes(t, s)
	if len(c) != 1 || c[0].Kind != database.ModelChangeRetiring || c[0].Model != "b" || c[0].ProfileID != def.ID {
		t.Fatalf("after the grace: %+v", c)
	}
	if !marks(t, s)["b"].Announced {
		t.Fatal("mark not Announced")
	}
	*now = t0.Add(2 * time.Hour)
	mustRun(t, d)
	if c := changes(t, s); len(c) != 1 {
		t.Fatalf("a second run added changes: %+v", c)
	}
}

func TestDetectUndoneMarkSendsNothing(t *testing.T) {
	ctx := context.Background()
	d, s, _, now := detectSetup(t, "detect_undone", "a", "b")
	mustRun(t, d)
	if _, err := s.MarkModelRetiring(ctx, "b", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UnmarkModelRetiring(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	for _, h := range []time.Duration{time.Hour, 2 * time.Hour} {
		*now = t0.Add(h)
		mustRun(t, d)
	}
	if c := changes(t, s); len(c) != 0 {
		t.Fatalf("changes = %+v", c)
	}
}

func TestDetectMarkOnAnUnusedModel(t *testing.T) {
	ctx := context.Background()
	d, s, _, now := detectSetup(t, "detect_unlisted", "a", "b")
	def, _ := s.GetDefaultProfile(ctx)
	def.Models = []string{"a"}
	if _, _, err := s.UpdateProfile(ctx, def, nil); err != nil {
		t.Fatal(err)
	}
	mustRun(t, d)
	if _, err := s.MarkModelRetiring(ctx, "b", "admin", t0); err != nil {
		t.Fatal(err)
	}
	*now = t0.Add(time.Hour)
	mustRun(t, d)
	if c := changes(t, s); len(c) != 0 {
		t.Fatalf("changes = %+v", c)
	}
	if !marks(t, s)["b"].Announced {
		t.Fatal("mark not Announced")
	}
}

func TestDetectClearsTheMarkOfAGoneModel(t *testing.T) {
	ctx := context.Background()
	d, s, fake, now := detectSetup(t, "detect_gone", "a", "b")
	mustRun(t, d)
	if _, err := s.MarkModelRetiring(ctx, "b", "admin", t0); err != nil {
		t.Fatal(err)
	}
	fake.AvailableModels = []string{"a"}
	*now = t0.Add(10 * time.Minute)
	mustRun(t, d)
	if len(marks(t, s)) != 0 {
		t.Fatal("the mark is still there")
	}
	def, _ := s.GetDefaultProfile(ctx)
	w, _ := s.ModelWatches(ctx)
	p := w[def.ID].Pending
	if len(p) != 1 || p[0].Model != "b" || !p[0].Marked {
		t.Fatalf("pending = %+v", p)
	}
	*now = t0.Add(10*time.Minute + ShortWait)
	mustRun(t, d)
	c := changes(t, s)
	if len(c) != 1 || c[0].Kind != database.ModelChangeRemoved || c[0].Model != "b" {
		t.Fatalf("changes = %+v", c)
	}
}
