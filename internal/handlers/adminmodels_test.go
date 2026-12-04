package handlers

import (
	"context"
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
	"github.com/virtuos/keyosk/internal/keyprovider"
	"github.com/virtuos/keyosk/internal/modelnotice"
)

const qwenModel = "Qwen/Qwen3.5-122B-A10B-FP8"

func newModelsTestAdmin(t *testing.T, name string) (*Admin, *database.Store, string) {
	t.Helper()
	a, store, token, _ := newSyncTestAdmin(t, name)
	a.models = newModelCache(&keyprovider.Fake{AvailableModels: []string{qwenModel, "b"}})
	return a, store, token
}

func TestSetModelRetiringWithASlash(t *testing.T) {
	a, store, token := newModelsTestAdmin(t, "mretire-slash")
	ctx := context.Background()

	rec := postAdminForm(t, a.SetModelRetiring, token, "/admin/models/retiring", 0,
		url.Values{"model": {qwenModel}, "retiring": {"1"}})
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "#models") || !strings.Contains(loc, "Marked+as+retiring") {
		t.Errorf("location = %q", loc)
	}
	marks, err := store.ModelMarks(ctx)
	if err != nil || len(marks) != 1 || marks[0].Model != qwenModel || marks[0].MarkedBy != actingAdminEmail {
		t.Fatalf("marks = %+v, err %v", marks, err)
	}
	// A second mark changes nothing and is not audited again.
	postAdminForm(t, a.SetModelRetiring, token, "/admin/models/retiring", 0,
		url.Values{"model": {qwenModel}, "retiring": {"1"}})

	rec = postAdminForm(t, a.SetModelRetiring, token, "/admin/models/retiring", 0,
		url.Values{"model": {qwenModel}, "retiring": {"0"}})
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "#models") || !strings.Contains(loc, "No+longer+marked+as+retiring") {
		t.Errorf("location = %q", loc)
	}
	if marks, _ := store.ModelMarks(ctx); len(marks) != 0 {
		t.Errorf("marks after unmark = %+v", marks)
	}
	events := auditEvents(t, store)
	if len(events) != 2 {
		t.Fatalf("events = %+v, want 2", events)
	}
	checkProfileEvent(t, events[0], database.AuditModelRetiring, qwenModel, "")
	checkProfileEvent(t, events[1], database.AuditModelRetiringUndone, qwenModel, "")
}

func TestSetModelRetiringUnknownModel(t *testing.T) {
	a, store, token := newModelsTestAdmin(t, "mretire-unknown")
	rec := postAdminForm(t, a.SetModelRetiring, token, "/admin/models/retiring", 0,
		url.Values{"model": {"nope"}, "retiring": {"1"}})
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "Model+not+found") {
		t.Errorf("location = %q", loc)
	}
	if marks, _ := store.ModelMarks(context.Background()); len(marks) != 0 {
		t.Errorf("marks = %+v", marks)
	}
	// Anything but 0 or 1 is a malformed request.
	rec = serveAdminForm(a.SetModelRetiring, token, "/admin/models/retiring", 0,
		url.Values{"model": {"b"}, "retiring": {"maybe"}})
	if rec.Code != 400 {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestSaveNoticeTexts(t *testing.T) {
	a, store, token := newModelsTestAdmin(t, "ntexts")
	ctx := context.Background()
	valid := func() url.Values {
		return url.Values{"subject_de": {" Betreff "}, "subject_en": {"Subject"},
			"text_de": {"Zeile 1\nZeile 2"}, "text_en": {"Line 1\nLine 2"}}
	}
	rec := postAdminForm(t, a.SaveNoticeTexts, token, "/admin/notices/texts", 0, valid())
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "#models") || !strings.Contains(loc, "Notice+wording+saved") {
		t.Errorf("location = %q", loc)
	}
	got, err := modelnotice.LoadTexts(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	want := modelnotice.Texts{SubjectDE: "Betreff", SubjectEN: "Subject", TextDE: "Zeile 1\nZeile 2", TextEN: "Line 1\nLine 2"}
	if got != want {
		t.Errorf("texts = %+v, want %+v", got, want)
	}
	if ev := auditEvents(t, store); len(ev) != 1 || ev[0].Action != database.AuditNoticeTextsSaved {
		t.Errorf("events = %+v", ev)
	}

	for name, mod := range map[string]func(url.Values){
		"subject_en": func(f url.Values) { f.Set("subject_en", "Hi\r\nBcc: x@y") },
		"text_de":    func(f url.Values) { f.Set("text_de", "  ") },
		"subject_de": func(f url.Values) { f.Set("subject_de", strings.Repeat("x", 201)) },
		"text_en":    func(f url.Values) { f.Set("text_en", strings.Repeat("x", 4001)) },
	} {
		f := valid()
		f.Set("subject_de", "Anders")
		mod(f)
		rec := postAdminForm(t, a.SaveNoticeTexts, token, "/admin/notices/texts", 0, f)
		if loc := rec.Header().Get("Location"); !strings.Contains(loc, name) {
			t.Errorf("%s: location = %q, want the field named", name, loc)
		}
		if got, _ := modelnotice.LoadTexts(ctx, store); got != want {
			t.Errorf("%s: texts changed to %+v", name, got)
		}
	}
}

func TestModelRows(t *testing.T) {
	profiles := []database.Profile{
		{ID: 1, Name: "default", IsDefault: true},
		{ID: 2, Name: "Small", Models: []string{"a"}},
	}
	s := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	c := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	watches := map[int64]database.ModelWatch{
		1: {ProfileID: 1, Pending: []database.ModelPending{{Model: "c", Kind: database.ModelChangeRemoved, Since: s, ConfirmAt: c}}},
	}
	marks := []database.ModelMark{{Model: "b", MarkedAt: s, MarkedBy: "x@y"}}
	rows := modelRows([]string{"a", "b"}, profiles, watches, marks, i18n.EN)
	if len(rows) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	if r := rows[0]; r.Name != "a" || strings.Join(r.Profiles, ",") != "default,Small" || r.Marked || !r.OnGateway {
		t.Errorf("a = %+v", r)
	}
	if r := rows[1]; r.Name != "b" || !r.Marked || r.MarkedBy != "x@y" || r.MarkedAt != "2026-12-01 10:00" ||
		strings.Join(r.Profiles, ",") != "default" {
		t.Errorf("b = %+v", r)
	}
	r := rows[2]
	if r.Name != "c" || r.OnGateway || !strings.Contains(r.Pending, "2026-12-01 10:00") || !strings.Contains(r.Pending, "2026-12-04 10:00") {
		t.Errorf("c = %+v", r)
	}
}

func TestPanelShowsTheModelsTab(t *testing.T) {
	a, store, token := newModelsTestAdmin(t, "mpanel")
	ctx := context.Background()
	if _, err := store.MarkModelRetiring(ctx, "b", actingAdminEmail, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSettings(ctx, map[string]string{modelnotice.SettingSubjectEN: "Saved subject"}, "x", time.Now()); err != nil {
		t.Fatal(err)
	}
	body, lang := renderPanel(t, a, token)
	body = html.UnescapeString(body)
	for _, want := range []string{`id="tab-models"`, `data-tab="models"`, `value="b"`, `value="Saved subject"`,
		`name="retiring" value="0"`, actingAdminEmail, i18n.T(lang, "admin.models.retiring")} {
		if !strings.Contains(body, want) {
			t.Errorf("panel lacks %q", want)
		}
	}
}

// admin.js looks up a .no-match row in every filtered table and throws when
// there is none, which stops the whole script: no tab would open.
func TestEveryFilteredTableHasANoMatchRow(t *testing.T) {
	a, _, token := newModelsTestAdmin(t, "mfilter")
	body, _ := renderPanel(t, a, token)
	ids := regexp.MustCompile(`data-filter="([^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(ids) == 0 {
		t.Fatal("no filter inputs found")
	}
	for _, m := range ids {
		start := strings.Index(body, `id="`+m[1]+`"`)
		end := strings.Index(body[start:], "</table>")
		if start < 0 || end < 0 || !strings.Contains(body[start:start+end], "no-match") {
			t.Errorf("table %s has no no-match row", m[1])
		}
	}
}
