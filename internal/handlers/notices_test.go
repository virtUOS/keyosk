package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
	"github.com/virtuos/keyosk/internal/modelnotice"
)

// noticeSetup is newTestUI with the test user as a page sees it, read back
// from the database, the default profile's ID, and a fixed now an hour after
// the account was created.
func noticeSetup(t *testing.T, name string) (*UI, *database.Store, *database.User, int64, time.Time) {
	t.Helper()
	ui, _, store, user := newTestUI(t, name)
	def, err := store.GetDefaultProfile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	user = reloadUser(t, store, user.ID)
	return ui, store, user, def.ID, user.CreatedAt.Add(time.Hour)
}

func reloadUser(t *testing.T, store *database.Store, id int64) *database.User {
	t.Helper()
	u, err := store.GetUserByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// recordChanges stores the changes and returns every change of the profile,
// with its ID, oldest first.
func recordChanges(t *testing.T, store *database.Store, profileID int64, changes ...database.ModelChange) []database.ModelChange {
	t.Helper()
	ctx := context.Background()
	if err := store.RecordModelChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	all, err := store.RecentModelChanges(ctx, profileID, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func change(profileID int64, kind, model string, at time.Time) database.ModelChange {
	return database.ModelChange{ProfileID: profileID, Kind: kind, Model: model, CreatedAt: at}
}

// postNotice posts the form to one of the notice handlers as the test user.
// CSRF is the router's job, so the handler is called directly.
func postNotice(t *testing.T, h http.HandlerFunc, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "session_token", Value: os.Getenv("SESSION_TOKEN")})
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestModelNoticeNothingToShow(t *testing.T) {
	_, store, user, _, now := noticeSetup(t, "notice-none")
	if v := modelNoticeFor(context.Background(), store, user, i18n.DE, now); v != nil {
		t.Errorf("view = %+v, want nil", v)
	}
}

// unseenChangesOpen records a removal and an addition on the default profile
// after the account was created, and checks the popup opens with both.
func unseenChangesOpen(t *testing.T, store *database.Store, user *database.User, defID int64, now time.Time) {
	t.Helper()
	all := recordChanges(t, store, defID,
		change(defID, database.ModelChangeRemoved, "m1", user.CreatedAt.Add(time.Minute)),
		change(defID, database.ModelChangeAdded, "m2", user.CreatedAt.Add(2*time.Minute)))
	v := modelNoticeFor(context.Background(), store, user, i18n.DE, now)
	if v == nil {
		t.Fatal("view = nil, want the popup")
	}
	if !v.Open || v.Note {
		t.Errorf("Open = %v, Note = %v; want the popup and no note", v.Open, v.Note)
	}
	if !reflect.DeepEqual(v.Removed, []string{"m1"}) || !reflect.DeepEqual(v.Added, []string{"m2"}) || len(v.Retiring) != 0 {
		t.Errorf("lists = %+v, want removed m1 and added m2", v.Lists)
	}
	if v.Through != all[len(all)-1].ID {
		t.Errorf("Through = %d, want %d, the newer change", v.Through, all[len(all)-1].ID)
	}
	if v.Text != modelnotice.DefaultTexts.TextDE {
		t.Errorf("Text = %q, want the German default", v.Text)
	}
}

func TestModelNoticeOpensForUnseenChanges(t *testing.T) {
	_, store, user, defID, now := noticeSetup(t, "notice-open")
	unseenChangesOpen(t, store, user, defID, now)
}

// A user assigned the default profile by its ID, rather than by having none,
// is on the default profile all the same.
func TestModelNoticeForAUserAssignedTheDefaultByID(t *testing.T) {
	_, store, user, defID, now := noticeSetup(t, "notice-byid")
	if err := store.SetUserProfileUntil(context.Background(), user.ID, &defID, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	user = reloadUser(t, store, user.ID)
	if user.ProfileID == nil || *user.ProfileID != defID {
		t.Fatalf("ProfileID = %v, want the default's %d", user.ProfileID, defID)
	}
	unseenChangesOpen(t, store, user, defID, now)
}

// A user on another profile is told about that profile's changes only.
func TestModelNoticeFollowsTheUsersProfile(t *testing.T) {
	ctx := context.Background()
	_, store, user, defID, now := noticeSetup(t, "notice-other")
	other := &database.Profile{Name: "other"}
	if _, err := store.CreateProfile(ctx, other, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.SetUserProfileUntil(ctx, user.ID, &other.ID, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	user = reloadUser(t, store, user.ID)
	recordChanges(t, store, defID, change(defID, database.ModelChangeAdded, "default-only", user.CreatedAt.Add(time.Minute)))
	if v := modelNoticeFor(ctx, store, user, i18n.DE, now); v != nil {
		t.Errorf("the default's change: view = %+v, want nil", v)
	}
	recordChanges(t, store, other.ID, change(other.ID, database.ModelChangeAdded, "mine", user.CreatedAt.Add(time.Minute)))
	if v := modelNoticeFor(ctx, store, user, i18n.DE, now); v == nil || !reflect.DeepEqual(v.Added, []string{"mine"}) {
		t.Errorf("the profile's own change: view = %+v, want it", v)
	}
}

// A change from before the account was created was never this user's, and
// one older than the popup window is history.
func TestModelNoticeSkipsOldChanges(t *testing.T) {
	_, store, user, defID, soon := noticeSetup(t, "notice-old")
	recordChanges(t, store, defID, change(defID, database.ModelChangeAdded, "before", user.CreatedAt.Add(-time.Hour)))
	if v := modelNoticeFor(context.Background(), store, user, i18n.DE, soon); v != nil {
		t.Errorf("a change from before the account: view = %+v, want nil", v)
	}

	now := user.CreatedAt.Add(40 * 24 * time.Hour)
	recordChanges(t, store, defID, change(defID, database.ModelChangeAdded, "stale", now.Add(-31*24*time.Hour)))
	if v := modelNoticeFor(context.Background(), store, user, i18n.DE, now); v != nil {
		t.Errorf("a change 31 days old: view = %+v, want nil", v)
	}

	// Within the window it shows, so the nil above was the age's doing.
	recordChanges(t, store, defID, change(defID, database.ModelChangeAdded, "recent", now.Add(-29*24*time.Hour)))
	v := modelNoticeFor(context.Background(), store, user, i18n.DE, now)
	if v == nil || !reflect.DeepEqual(v.Added, []string{"recent"}) {
		t.Errorf("view = %+v, want only the recent addition", v)
	}
}

// An admin who takes a mark back after it was announced takes the warning
// back too. A mark set again counts once it is announced again, as the badge
// does: until then the admin can still take it back unseen.
func TestModelNoticeDropsUnmarkedRetiring(t *testing.T) {
	ctx := context.Background()
	_, store, user, defID, now := noticeSetup(t, "notice-unmarked")
	if _, err := store.MarkModelRetiring(ctx, "m1", "admin", user.CreatedAt); err != nil {
		t.Fatal(err)
	}
	announce := func() {
		t.Helper()
		if err := store.ApplyModelDetection(ctx, database.ModelDetection{Announced: []string{"m1"}}); err != nil {
			t.Fatal(err)
		}
	}
	announce()
	recordChanges(t, store, defID, change(defID, database.ModelChangeRetiring, "m1", user.CreatedAt.Add(time.Minute)))
	if _, err := store.UnmarkModelRetiring(ctx, "m1"); err != nil {
		t.Fatal(err)
	}
	if v := modelNoticeFor(ctx, store, user, i18n.DE, now); v != nil {
		t.Errorf("without the mark: view = %+v, want nil", v)
	}

	if _, err := store.MarkModelRetiring(ctx, "m1", "admin", user.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if v := modelNoticeFor(ctx, store, user, i18n.DE, now); v != nil {
		t.Errorf("marked again, not yet announced: view = %+v, want nil", v)
	}

	announce()
	v := modelNoticeFor(ctx, store, user, i18n.DE, now)
	if v == nil || !v.Open || !reflect.DeepEqual(v.Retiring, []string{"m1"}) {
		t.Errorf("with the mark announced: view = %+v, want the popup with m1 retiring", v)
	}
}

func TestNoticeSeenThenNoteThenDismiss(t *testing.T) {
	ctx := context.Background()
	ui, store, user, defID, now := noticeSetup(t, "notice-seen")
	recordChanges(t, store, defID, change(defID, database.ModelChangeAdded, "m1", user.CreatedAt.Add(time.Minute)))
	v := modelNoticeFor(ctx, store, user, i18n.EN, now)
	if v == nil || !v.Open {
		t.Fatalf("view = %+v, want the popup", v)
	}

	// The handlers read the clock themselves; now is an hour ahead of it, and
	// the note lasts far longer than that.
	rec := postNotice(t, ui.NoticeSeen, "/notices/seen",
		url.Values{"through": {strconv.FormatInt(v.Through, 10)}, "next": {"/account"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/account" {
		t.Fatalf("seen: %d to %q, want 303 to /account", rec.Code, rec.Header().Get("Location"))
	}
	user = reloadUser(t, store, user.ID)
	v = modelNoticeFor(ctx, store, user, i18n.EN, now)
	if v == nil || v.Open || !v.Note {
		t.Fatalf("after seen: view = %+v, want the note and no popup", v)
	}
	if v := modelNoticeFor(ctx, store, user, i18n.EN, now.Add(modelnotice.NoteDuration)); v != nil {
		t.Errorf("once the note has run out: view = %+v, want nil", v)
	}

	rec = postNotice(t, ui.NoticeDismiss, "/notices/dismiss", url.Values{"next": {"/"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("dismiss: %d to %q, want 303 to /", rec.Code, rec.Header().Get("Location"))
	}
	user = reloadUser(t, store, user.ID)
	if v := modelNoticeFor(ctx, store, user, i18n.EN, now); v != nil {
		t.Errorf("after dismiss: view = %+v, want nil", v)
	}
}

// The popup lists what the user has not seen yet, not what they closed it on
// before. The note's Details shows what the popup closed last listed.
func TestModelNoticeListsOnlyUnseenChanges(t *testing.T) {
	ctx := context.Background()
	ui, store, user, defID, now := noticeSetup(t, "notice-unseen")
	closePopup := func(v *modelNoticeView) {
		t.Helper()
		rec := postNotice(t, ui.NoticeSeen, "/notices/seen",
			url.Values{"through": {strconv.FormatInt(v.Through, 10)}, "next": {"/"}})
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("seen: %d, want 303", rec.Code)
		}
		user = reloadUser(t, store, user.ID)
	}
	view := func(wantOpen bool, wantAdded ...string) *modelNoticeView {
		t.Helper()
		v := modelNoticeFor(ctx, store, user, i18n.EN, now)
		if v == nil {
			t.Fatalf("view = nil, want Open %v with %v", wantOpen, wantAdded)
		}
		if v.Open != wantOpen || v.Note == wantOpen {
			t.Errorf("Open = %v, Note = %v; want Open %v and the note otherwise", v.Open, v.Note, wantOpen)
		}
		if !reflect.DeepEqual(v.Added, wantAdded) || len(v.Removed) != 0 || len(v.Retiring) != 0 {
			t.Errorf("lists = %+v, want only %v added", v.Lists, wantAdded)
		}
		return v
	}

	first := recordChanges(t, store, defID, change(defID, database.ModelChangeAdded, "m1", user.CreatedAt.Add(time.Minute)))
	closePopup(view(true, "m1"))
	// Nothing unseen, and the note still up: Details shows m1 again, and
	// closing that popup again records nothing new.
	if v := view(false, "m1"); v.Through != first[0].ID {
		t.Errorf("note: Through = %d, want %d", v.Through, first[0].ID)
	}

	all := recordChanges(t, store, defID, change(defID, database.ModelChangeAdded, "m2", user.CreatedAt.Add(2*time.Minute)))
	v := view(true, "m2")
	if v.Through != all[1].ID {
		t.Errorf("Through = %d, want %d, m2's", v.Through, all[1].ID)
	}
	closePopup(v)
	view(false, "m2")
}

// The forms send the page they are on as next. Anything else, an address off
// the site above all, goes to the dashboard.
func TestNoticeNextStaysOnSite(t *testing.T) {
	ui, _, _, _, _ := noticeSetup(t, "notice-next")
	for _, next := range []string{"//evil.example", "https://evil.example/", "/admin/../x", "", "/\\evil.example"} {
		for path, h := range map[string]http.HandlerFunc{"/notices/seen": ui.NoticeSeen, "/notices/dismiss": ui.NoticeDismiss} {
			rec := postNotice(t, h, path, url.Values{"through": {"1"}, "next": {next}})
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
				t.Errorf("%s with next %q: %d to %q, want 303 to /", path, next, rec.Code, rec.Header().Get("Location"))
			}
		}
	}
	for _, next := range []string{"/", "/account", "/about", "/privacy", "/admin"} {
		if got := safeNext(next); got != next {
			t.Errorf("safeNext(%q) = %q, want it kept", next, got)
		}
	}
}

func TestNoticeSeenRefusesABadThrough(t *testing.T) {
	ui, store, user, _, _ := noticeSetup(t, "notice-bad")
	for _, through := range []string{"", "x", "1.5", "-1"} {
		rec := postNotice(t, ui.NoticeSeen, "/notices/seen", url.Values{"through": {through}, "next": {"/"}})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("through %q: %d, want 400", through, rec.Code)
		}
	}
	if got := reloadUser(t, store, user.ID); got.NoticesSeenThrough != 0 || got.NoticeNoteUntil != nil {
		t.Errorf("a refused request changed the user: through %d, note %v", got.NoticesSeenThrough, got.NoticeNoteUntil)
	}
}

// A new key is shown once, on the page the key flash leads to. The popup
// would cover it, and closing the popup reloads the page, so the key would be
// lost: that page leaves the popup out, and the next one opens it.
func TestDashboardWithANewKeyLeavesThePopupOut(t *testing.T) {
	ui, store, user, defID, _ := noticeSetup(t, "notice-newkey")
	recordChanges(t, store, defID, change(defID, database.ModelChangeAdded, "m1", user.CreatedAt.Add(time.Minute)))
	token, err := ui.flash.Put(user.ID, "sk-the-new-key")
	if err != nil {
		t.Fatal(err)
	}

	body := getPage(t, ui, ui.Dashboard, "/?k="+url.QueryEscape(token)).Body.String()
	if !strings.Contains(body, "sk-the-new-key") {
		t.Fatal("the page does not show the new key")
	}
	if strings.Contains(body, `id="model-notice"`) {
		t.Error("the popup is on the page that shows the new key")
	}
	if got := reloadUser(t, store, user.ID); got.NoticesSeenThrough != 0 {
		t.Errorf("NoticesSeenThrough = %d, want 0: the popup was not shown", got.NoticesSeenThrough)
	}

	body = getPage(t, ui, ui.Dashboard, "/").Body.String()
	if !regexp.MustCompile(`<dialog id="model-notice"[^>]*\bdata-open\b`).MatchString(body) {
		t.Error("the next page does not open the popup")
	}
}

// The admin's wording is text, not markup, and keeps its line breaks.
func TestPopupEscapesTheText(t *testing.T) {
	ctx := context.Background()
	ui, store, user, defID, _ := noticeSetup(t, "notice-escape")
	if err := store.SaveSettings(ctx, map[string]string{modelnotice.SettingTextEN: "<script>x</script>\nline two"}, "admin", time.Now()); err != nil {
		t.Fatal(err)
	}
	recordChanges(t, store, defID, change(defID, database.ModelChangeAdded, "m1", user.CreatedAt.Add(time.Minute)))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "session_token", Value: os.Getenv("SESSION_TOKEN")})
	req.AddCookie(&http.Cookie{Name: i18n.CookieName, Value: string(i18n.EN)})
	rec := httptest.NewRecorder()
	ui.Dashboard(rec, req)
	body := rec.Body.String()

	if strings.Contains(body, "<script>x") {
		t.Error("the admin's text is rendered as markup")
	}
	if !strings.Contains(body, `<p class="model-notice-text">&lt;script&gt;x&lt;/script&gt;`+"\nline two</p>") {
		t.Error("the popup does not show the escaped text, line break kept, in .model-notice-text")
	}
	if !regexp.MustCompile(`<dialog id="model-notice"[^>]*\bdata-open\b`).MatchString(body) {
		t.Error("the popup is not marked to open")
	}
	css := stylesheet(t)
	i := strings.Index(css, ".model-notice-text {")
	if i < 0 {
		t.Fatal("no .model-notice-text rule")
	}
	if rule := css[i : i+strings.Index(css[i:], "}")]; !strings.Contains(rule, "white-space: pre-line") {
		t.Error(".model-notice-text does not keep line breaks")
	}
}

// The badge is for marks the users have been told about: within the grace
// after marking, an admin can still take a mistaken mark back unseen.
func TestDashboardMarksRetiringModels(t *testing.T) {
	ctx := context.Background()
	ui, fake, store, _ := newTestUI(t, "notice-badge")
	fake.AvailableModels = []string{"a", "b", "c"}
	for _, m := range []string{"b", "c"} {
		if _, err := store.MarkModelRetiring(ctx, m, "admin", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.ApplyModelDetection(ctx, database.ModelDetection{Announced: []string{"b"}}); err != nil {
		t.Fatal(err)
	}

	body := getPage(t, ui, ui.Dashboard, "/").Body.String()
	badge := i18n.T(dashboardLang(), "dash.models.retiring")
	items := regexp.MustCompile(`(?s)<li><button type="button" class="model-copy" data-model="([^"]*)">.*?</li>`).FindAllStringSubmatch(body, -1)
	if len(items) != 3 {
		t.Fatalf("found %d model items, want 3", len(items))
	}
	for _, it := range items {
		has := strings.Contains(it[0], `<span class="badge badge-warn">`+badge+`</span>`)
		if want := it[1] == "b"; has != want {
			t.Errorf("model %s: badge %v, want %v", it[1], has, want)
		}
	}
}

// Every page renders the notice for a signed-in user: the popup is on
// whichever page they open first.
func TestEveryPageShowsTheNotice(t *testing.T) {
	ui, store, user, defID, _ := noticeSetup(t, "notice-pages")
	ui.cfg.PrivacyNoticeEN, ui.cfg.PrivacyNoticeDE = "<p>notice</p>", "<p>Hinweis</p>"
	recordChanges(t, store, defID, change(defID, database.ModelChangeAdded, "m1", user.CreatedAt.Add(time.Minute)))
	for path, h := range map[string]http.HandlerFunc{
		"/": ui.Dashboard, "/account": ui.Account, "/about": ui.About, "/privacy": ui.Privacy,
	} {
		body := getPage(t, ui, h, path).Body.String()
		if !strings.Contains(body, `<dialog id="model-notice"`) || !strings.Contains(body, `<script src="/static/notices.js">`) {
			t.Errorf("%s: no popup", path)
		}
		if !strings.Contains(body, `name="next" value="`+path+`"`) {
			t.Errorf("%s: the forms do not come back to the page", path)
		}
	}

	// An anonymous privacy reader has no models.
	rec := httptest.NewRecorder()
	ui.Privacy(rec, httptest.NewRequest(http.MethodGet, "/privacy", nil))
	if strings.Contains(rec.Body.String(), "model-notice") || strings.Contains(rec.Body.String(), "notices.js") {
		t.Error("the anonymous privacy page has the notice")
	}
}

func TestAdminPanelShowsTheNotice(t *testing.T) {
	a, store, token, _ := newSyncTestAdmin(t, "notice-admin")
	def, err := store.GetDefaultProfile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// After the admin's account was created, whenever that was.
	recordChanges(t, store, def.ID, change(def.ID, database.ModelChangeAdded, "m1", time.Now().Add(time.Minute)))
	body, _ := renderPanel(t, a, token)
	if !strings.Contains(body, `<dialog id="model-notice"`) || !strings.Contains(body, `<script src="/static/notices.js">`) {
		t.Error("the admin panel has no popup")
	}
}
