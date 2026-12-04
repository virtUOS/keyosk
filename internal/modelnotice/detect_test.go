package modelnotice

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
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

// pendingRemoval is the default profile's pending removal of the model, if
// there is one.
func pendingRemoval(t *testing.T, s *database.Store, model string) (database.ModelPending, bool) {
	t.Helper()
	ctx := context.Background()
	def, err := s.GetDefaultProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.ModelWatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range w[def.ID].Pending {
		if p.Model == model && p.Kind == database.ModelChangeRemoved {
			return p, true
		}
	}
	return database.ModelPending{}, false
}

func kinds(cs []database.ModelChange) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Kind + " " + c.Model
	}
	return out
}

// A marked model that leaves the gateway keeps its mark until its removal is
// announced, which then takes the short wait. Only then is the mark cleared,
// so a new model of the same name later does not start out marked.
func TestDetectClearsTheMarkOfAGoneModel(t *testing.T) {
	for _, tc := range []struct {
		name     string
		goneAt   time.Duration // after marking
		announce bool          // the mark was announced before the model went
		want     []string      // the changes in the end
	}{
		{"announced", 2 * time.Hour, true, []string{"retiring b", "removed b"}},
		// Gone before the hour was up: there is nothing to announce as
		// retiring any more, only the removal.
		{"not yet announced", 10 * time.Minute, false, []string{"removed b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			d, s, fake, now := detectSetup(t, "detect_gone_"+strings.ReplaceAll(tc.name, " ", "_"), "a", "b")
			mustRun(t, d)
			if _, err := s.MarkModelRetiring(ctx, "b", "admin", t0); err != nil {
				t.Fatal(err)
			}
			if tc.announce {
				*now = t0.Add(MarkGrace)
				mustRun(t, d)
				if !marks(t, s)["b"].Announced {
					t.Fatal("mark not Announced")
				}
			}

			gone := t0.Add(tc.goneAt)
			fake.AvailableModels = []string{"a"}
			for _, at := range []time.Time{gone, gone.Add(ShortWait - Interval)} {
				*now = at
				mustRun(t, d)
				p, ok := pendingRemoval(t, s, "b")
				if !ok || !p.Marked || !p.ConfirmAt.Equal(gone.Add(ShortWait)) {
					t.Fatalf("at +%v: pending removal = %+v, %v; want it marked, confirming after the short wait", at.Sub(t0), p, ok)
				}
				if mk, ok := marks(t, s)["b"]; !ok || mk.Announced != tc.announce {
					t.Fatalf("at +%v: mark = %+v, %v; want it kept, Announced %v", at.Sub(t0), mk, ok, tc.announce)
				}
			}

			*now = gone.Add(ShortWait)
			mustRun(t, d)
			if got := kinds(changes(t, s)); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("changes = %v, want %v", got, tc.want)
			}
			if _, ok := marks(t, s)["b"]; ok {
				t.Error("the mark outlived the announced removal")
			}
		})
	}
}

// A mark on a model that leaves the gateway, and that no profile had, has no
// removal to wait for: it is cleared at once.
func TestDetectClearsAMarkNoProfileHad(t *testing.T) {
	ctx := context.Background()
	d, s, fake, now := detectSetup(t, "detect_gone_unused", "a", "b")
	def, _ := s.GetDefaultProfile(ctx)
	def.Models = []string{"a"}
	if _, _, err := s.UpdateProfile(ctx, def, nil); err != nil {
		t.Fatal(err)
	}
	mustRun(t, d)
	if _, err := s.MarkModelRetiring(ctx, "b", "admin", t0); err != nil {
		t.Fatal(err)
	}
	fake.AvailableModels = []string{"a"}
	*now = t0.Add(Interval)
	mustRun(t, d)
	if len(marks(t, s)) != 0 {
		t.Error("the mark is still there")
	}
}

// A marked model missing from the gateway for a run keeps its mark, and its
// badge: nothing changed for its users.
func TestDetectKeepsTheMarkOfAModelBrieflyGone(t *testing.T) {
	ctx := context.Background()
	d, s, fake, now := detectSetup(t, "detect_blip", "a", "b")
	mustRun(t, d)
	if _, err := s.MarkModelRetiring(ctx, "b", "admin", t0); err != nil {
		t.Fatal(err)
	}
	*now = t0.Add(MarkGrace)
	mustRun(t, d)

	fake.AvailableModels = []string{"a"}
	*now = t0.Add(2 * time.Hour)
	mustRun(t, d)
	fake.AvailableModels = []string{"a", "b"}
	for _, at := range []time.Duration{2*time.Hour + Interval, 2*time.Hour + ShortWait} {
		*now = t0.Add(at)
		mustRun(t, d)
		if mk, ok := marks(t, s)["b"]; !ok || !mk.Announced {
			t.Fatalf("at +%v: mark = %+v, %v; want it kept and Announced", at, mk, ok)
		}
		if got := kinds(changes(t, s)); !reflect.DeepEqual(got, []string{"retiring b"}) {
			t.Fatalf("at +%v: changes = %v, want only the retiring one", at, got)
		}
	}
	if p, ok := pendingRemoval(t, s, "b"); ok {
		t.Errorf("pending removal = %+v, want none", p)
	}
}

// A mark is announced only while the gateway lists its model: one missing at
// the end of the hour is announced once it is back.
func TestDetectAnnouncesAMarkOnlyWhileListed(t *testing.T) {
	ctx := context.Background()
	d, s, fake, now := detectSetup(t, "detect_unlisted_mark", "a", "b")
	*now = t0.Add(-Interval)
	mustRun(t, d)
	if _, err := s.MarkModelRetiring(ctx, "b", "admin", t0); err != nil {
		t.Fatal(err)
	}

	fake.AvailableModels = []string{"a"}
	*now = t0.Add(MarkGrace)
	mustRun(t, d)
	mk, ok := marks(t, s)["b"]
	if !ok || mk.Announced {
		t.Fatalf("mark = %+v, %v; want it kept, not Announced", mk, ok)
	}
	if c := changes(t, s); len(c) != 0 {
		t.Fatalf("changes = %v, want none", kinds(c))
	}

	fake.AvailableModels = []string{"a", "b"}
	*now = t0.Add(MarkGrace + Interval)
	mustRun(t, d)
	if !marks(t, s)["b"].Announced {
		t.Error("mark not Announced once the model was back")
	}
	def, _ := s.GetDefaultProfile(ctx)
	c := changes(t, s)
	if got := kinds(c); !reflect.DeepEqual(got, []string{"retiring b"}) || c[0].ProfileID != def.ID {
		t.Errorf("changes = %+v, want the default profile's retiring b", c)
	}
}
