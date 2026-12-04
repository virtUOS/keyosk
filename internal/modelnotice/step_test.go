package modelnotice

import (
	"slices"
	"testing"
	"time"

	"github.com/virtuos/keyosk/internal/database"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func set(models ...string) map[string]bool {
	m := map[string]bool{}
	for _, s := range models {
		m[s] = true
	}
	return m
}

func baseline(t *testing.T, models ...string) database.ModelWatch {
	t.Helper()
	w, changes := Step(nil, 1, models, set(models...), nil, t0)
	if len(changes) != 0 {
		t.Fatalf("baseline changes = %v", changes)
	}
	return w
}

func TestEffective(t *testing.T) {
	got := Effective(database.Profile{}, []string{"b", "a", "a"})
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("all = %v", got)
	}
	got = Effective(database.Profile{Models: []string{"a", "x"}}, []string{"a", "b"})
	if !slices.Equal(got, []string{"a"}) {
		t.Errorf("picked = %v", got)
	}
}

func TestStepBaseline(t *testing.T) {
	w, changes := Step(nil, 1, []string{"b", "a"}, set("a", "b"), nil, t0)
	if len(changes) != 0 || len(w.Pending) != 0 || w.Pending == nil {
		t.Errorf("changes = %v, pending = %v", changes, w.Pending)
	}
	if !slices.Equal(w.Confirmed, []string{"a", "b"}) {
		t.Errorf("confirmed = %v", w.Confirmed)
	}
}

func TestStepAddedWaitsShortWait(t *testing.T) {
	w := baseline(t, "a")
	ab := []string{"a", "b"}
	w, changes := Step(&w, 1, ab, set("a", "b"), nil, t0)
	if len(changes) != 0 || len(w.Pending) != 1 {
		t.Fatalf("changes = %v, pending = %v", changes, w.Pending)
	}
	want := database.ModelPending{Model: "b", Kind: database.ModelChangeAdded, Since: t0, ConfirmAt: t0.Add(ShortWait)}
	if w.Pending[0] != want {
		t.Errorf("pending = %+v, want %+v", w.Pending[0], want)
	}
	w2, changes := Step(&w, 1, ab, set("a", "b"), nil, t0.Add(ShortWait-time.Minute))
	if len(changes) != 0 || len(w2.Pending) != 1 {
		t.Fatalf("early: changes = %v", changes)
	}
	at := t0.Add(ShortWait)
	w3, changes := Step(&w2, 1, ab, set("a", "b"), nil, at)
	wantChange := database.ModelChange{ProfileID: 1, Model: "b", Kind: database.ModelChangeAdded, CreatedAt: at}
	if len(changes) != 1 || changes[0] != wantChange {
		t.Fatalf("changes = %+v", changes)
	}
	if !slices.Equal(w3.Confirmed, ab) || len(w3.Pending) != 0 || w3.Pending == nil {
		t.Errorf("watch = %+v", w3)
	}
}

func TestStepRevertIsDropped(t *testing.T) {
	w := baseline(t, "a", "b")
	w, _ = Step(&w, 1, []string{"a"}, set("a"), nil, t0)
	if len(w.Pending) != 1 {
		t.Fatalf("pending = %v", w.Pending)
	}
	w, changes := Step(&w, 1, []string{"a", "b"}, set("a", "b"), nil, t0.Add(time.Hour))
	if len(changes) != 0 || len(w.Pending) != 0 {
		t.Fatalf("changes = %v, pending = %v", changes, w.Pending)
	}
	_, changes = Step(&w, 1, []string{"a", "b"}, set("a", "b"), nil, t0.Add(80*time.Hour))
	if len(changes) != 0 {
		t.Errorf("changes = %v", changes)
	}
}

func TestStepUnmarkedGatewayRemovalWaitsLongWait(t *testing.T) {
	w := baseline(t, "a", "b")
	w, _ = Step(&w, 1, []string{"a"}, set("a"), nil, t0)
	if len(w.Pending) != 1 || !w.Pending[0].ConfirmAt.Equal(t0.Add(LongWait)) {
		t.Fatalf("pending = %+v", w.Pending)
	}
	w, changes := Step(&w, 1, []string{"a"}, set("a"), nil, t0.Add(71*time.Hour))
	if len(changes) != 0 {
		t.Fatalf("changes = %v", changes)
	}
	at := t0.Add(72 * time.Hour)
	w, changes = Step(&w, 1, []string{"a"}, set("a"), nil, at)
	if len(changes) != 1 || changes[0].Kind != database.ModelChangeRemoved || changes[0].Model != "b" || !changes[0].CreatedAt.Equal(at) {
		t.Fatalf("changes = %+v", changes)
	}
	if !slices.Equal(w.Confirmed, []string{"a"}) {
		t.Errorf("confirmed = %v", w.Confirmed)
	}
}

func TestStepProfileRemovalWaitsShortWait(t *testing.T) {
	w := baseline(t, "a", "b")
	gw := set("a", "b")
	w, _ = Step(&w, 1, []string{"a"}, gw, nil, t0)
	w, changes := Step(&w, 1, []string{"a"}, gw, nil, t0.Add(ShortWait-time.Minute))
	if len(changes) != 0 {
		t.Fatalf("early changes = %v", changes)
	}
	_, changes = Step(&w, 1, []string{"a"}, gw, nil, t0.Add(ShortWait))
	if len(changes) != 1 || changes[0].Kind != database.ModelChangeRemoved || changes[0].Model != "b" {
		t.Errorf("changes = %+v", changes)
	}
}

func TestStepMarkedRemovalWaitsShortWait(t *testing.T) {
	w := baseline(t, "a", "b")
	w, _ = Step(&w, 1, []string{"a"}, set("a"), set("b"), t0)
	w, _ = Step(&w, 1, []string{"a"}, set("a"), nil, t0.Add(time.Hour))
	if len(w.Pending) != 1 || !w.Pending[0].Marked {
		t.Fatalf("pending = %+v", w.Pending)
	}
	_, changes := Step(&w, 1, []string{"a"}, set("a"), nil, t0.Add(ShortWait))
	if len(changes) != 1 || changes[0].Kind != database.ModelChangeRemoved || changes[0].Model != "b" {
		t.Errorf("changes = %+v", changes)
	}
}

func TestStepIgnoresOrderAndDuplicates(t *testing.T) {
	w := baseline(t, "a", "b")
	w, changes := Step(&w, 1, []string{"b", "a", "a"}, set("a", "b"), nil, t0.Add(time.Hour))
	if len(changes) != 0 || len(w.Pending) != 0 {
		t.Errorf("changes = %v, pending = %v", changes, w.Pending)
	}
}

func TestStepDoesNotMutatePrev(t *testing.T) {
	w := baseline(t, "a")
	w2, _ := Step(&w, 1, []string{"a", "b"}, set("a", "b"), nil, t0)
	_, _ = Step(&w2, 1, []string{"a", "b"}, set("a", "b"), nil, t0.Add(ShortWait))
	if len(w2.Pending) != 1 || !slices.Equal(w.Confirmed, []string{"a"}) || len(w.Pending) != 0 {
		t.Errorf("prev changed: %+v %+v", w, w2)
	}
}
