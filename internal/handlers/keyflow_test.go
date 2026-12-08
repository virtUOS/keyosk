package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	_ "modernc.org/sqlite"

	"github.com/virtuos/keyosk/internal/config"
	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/keyprovider"
	"github.com/virtuos/keyosk/internal/metrics/metricstest"
	"github.com/virtuos/keyosk/internal/session"
)

// newTestUI builds a UI backed by an in-memory database and a fake provider,
// plus a logged-in user and the cookies needed to satisfy CSRF.
func newTestUI(t *testing.T, name string) (*UI, *keyprovider.Fake, *database.Store, *database.User) {
	t.Helper()
	sqldb, err := sql.Open("sqlite", memoryDSN(name))
	if err != nil {
		t.Fatal(err)
	}
	db := bun.NewDB(sqldb, sqlitedialect.New())
	t.Cleanup(func() { db.Close() })

	store := database.NewStore(db)
	ctx := context.Background()
	if err := store.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedDefaultProfile(ctx); err != nil {
		t.Fatal(err)
	}
	user, err := store.GetOrCreateUser(ctx, "sub-1", "s@uni-osnabrueck.de", "S")
	if err != nil {
		t.Fatal(err)
	}

	fake := keyprovider.NewFake()
	csrf, err := session.NewCSRF(false, "test-seed")
	if err != nil {
		t.Fatal(err)
	}
	sessions := session.NewManager(store, time.Hour, false)
	token, err := sessions.Create(ctx, user.ID, "id-token")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SESSION_TOKEN", token)

	ui := NewUI(&config.Config{KeyDurationDays: 90, FrontendURL: "http://x"},
		store, sessions, nil, fake, csrf, nil)
	return ui, fake, store, user
}

func memoryDSN(name string) string {
	return "file:" + name + "?mode=memory&cache=shared"
}

// rawDB opens a second handle on the in-memory database of newTestUI(t, name),
// for tests that need SQL the store does not offer: to break a table, or to
// look at what a row holds. The shared cache makes both handles see the same
// database while newTestUI's stays open.
func rawDB(t *testing.T, name string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", memoryDSN(name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// post issues an authenticated, CSRF-valid POST to h.
func post(t *testing.T, ui *UI, h http.HandlerFunc, path string) *httptest.ResponseRecorder {
	t.Helper()
	return postCtx(t, context.Background(), ui, h, path)
}

// postCtx is post with the request carrying ctx, so a test can cancel it the
// way the server does when the client disconnects.
func postCtx(t *testing.T, ctx context.Context, ui *UI, h http.HandlerFunc, path string) *httptest.ResponseRecorder {
	t.Helper()
	// Mint a CSRF cookie/token pair the way a rendered page would.
	warm := httptest.NewRecorder()
	tok := ui.csrf.Token(warm, httptest.NewRequest(http.MethodGet, "/", nil))
	csrfCookie := warm.Result().Cookies()[0]

	req := httptest.NewRequestWithContext(ctx, http.MethodPost, path,
		strings.NewReader(session.CSRFFormField+"="+tok))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(csrfCookie)
	req.AddCookie(&http.Cookie{Name: "session_token", Value: os.Getenv("SESSION_TOKEN")})

	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestGenerateKeyStoresAndIssues(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf1")
	rec := post(t, ui, ui.GenerateKey, "/key/generate")
	if rec.Code != http.StatusFound {
		t.Fatalf("generate returned %d: %s", rec.Code, rec.Body.String())
	}
	if fake.LiveCount() != 1 {
		t.Fatalf("provider holds %d keys, want 1", fake.LiveCount())
	}
	k, err := store.GetAPIKeyByUser(context.Background(), user.ID)
	if err != nil || k == nil {
		t.Fatalf("key not stored: %v", err)
	}
	// The fake's first secret; the provider hands it out exactly once.
	const secret = "sk-fake-001"

	// What is stored is the provider's ref, never the secret: anyone reading
	// the database would otherwise hold a working key.
	if _, ok := fake.Keys[k.KeyRef]; !ok {
		t.Errorf("stored ref %q is not the provider's ref", k.KeyRef)
	}
	var leaked int
	if err := rawDB(t, "kf1").QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM api_keys WHERE key_ref LIKE '%' || ? || '%'`, secret).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Error("api_keys holds the secret")
	}

	// The redirect must carry an opaque token, never the secret.
	if loc := rec.Header().Get("Location"); strings.Contains(loc, secret) {
		t.Errorf("redirect leaks the key: %s", loc)
	}
}

// If the key cannot be stored, it must be revoked upstream rather than left
// live with no local record of it — an unrevokable orphan.
func TestGenerateKeyRevokesOrphanWhenStoreFails(t *testing.T) {
	ui, fake, _, _ := newTestUI(t, "kf2")
	ctx := context.Background()

	// Reject any insert into api_keys so the handler's write fails after the
	// provider has already issued the key.
	if _, err := rawDB(t, "kf2").ExecContext(ctx, `CREATE TRIGGER block_insert BEFORE INSERT ON api_keys
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatal(err)
	}

	rec := post(t, ui, ui.GenerateKey, "/key/generate")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when the store fails, got %d", rec.Code)
	}
	if len(fake.Created) != 1 {
		t.Fatalf("provider created %d keys, want 1", len(fake.Created))
	}
	// The key must have been taken back rather than left live and unrevokable.
	if fake.LiveCount() != 0 {
		t.Errorf("orphaned key left live upstream: %d remain", fake.LiveCount())
	}
}

// Rotation must revoke the previous key, leaving exactly one live.
func TestGenerateKeyRevokesOldKeyAfterSuccess(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf3")

	post(t, ui, ui.GenerateKey, "/key/generate")
	first, _ := store.GetAPIKeyByUser(context.Background(), user.ID)

	post(t, ui, ui.GenerateKey, "/key/generate")
	second, _ := store.GetAPIKeyByUser(context.Background(), user.ID)

	if first.KeyRef == second.KeyRef {
		t.Fatal("rotation did not issue a new key")
	}
	if fake.LiveCount() != 1 {
		t.Errorf("provider holds %d keys after rotation, want 1 (old key leaked)", fake.LiveCount())
	}
	if len(fake.Deleted) != 1 || fake.Deleted[0] != first.KeyRef {
		t.Errorf("old key not revoked; deleted=%v", fake.Deleted)
	}
}

// Rotation must not collide with the key it is replacing. LiteLLM requires
// aliases to be unique across live keys, and the replacement is created while
// the old key is still live, so a per-user constant alias fails with a 400.
// See issue #4.
func TestGenerateKeyUsesDistinctAliasPerRotation(t *testing.T) {
	ui, fake, _, _ := newTestUI(t, "kf3b")

	post(t, ui, ui.GenerateKey, "/key/generate")
	rec := post(t, ui, ui.GenerateKey, "/key/generate")
	if rec.Code != http.StatusFound {
		t.Fatalf("regenerating a key failed with %d, want a redirect", rec.Code)
	}

	if len(fake.Created) != 2 {
		t.Fatalf("expected 2 create calls, got %d", len(fake.Created))
	}
	if fake.Created[0].Alias == fake.Created[1].Alias {
		t.Errorf("both rotations used alias %q; aliases must differ", fake.Created[0].Alias)
	}
	// The alias still has to identify the person in LiteLLM's UI, but by the
	// subject rather than the email: an address can be reassigned, which would
	// leave a key labelled with someone else's. See issue #31.
	for i, c := range fake.Created {
		if !strings.HasPrefix(c.Alias, "sub-1-") {
			t.Errorf("create %d: alias %q does not lead with the subject", i, c.Alias)
		}
		if strings.Contains(c.Alias, "@") {
			t.Errorf("create %d: alias %q carries an email address", i, c.Alias)
		}
		if c.User.ID != "sub-1" {
			t.Errorf("create %d: owner id = %q, want the subject", i, c.User.ID)
		}
	}
}

// A creation failure must leave the existing key untouched, not strand the user.
func TestGenerateKeyKeepsOldKeyWhenCreateFails(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf4")

	post(t, ui, ui.GenerateKey, "/key/generate")
	original, _ := store.GetAPIKeyByUser(context.Background(), user.ID)

	fake.CreateErr = errors.New("gateway down")
	rec := post(t, ui, ui.GenerateKey, "/key/generate")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on create failure, got %d", rec.Code)
	}

	after, _ := store.GetAPIKeyByUser(context.Background(), user.ID)
	if after == nil || after.KeyRef != original.KeyRef {
		t.Fatal("existing key was lost when creation failed")
	}
	if fake.LiveCount() != 1 {
		t.Errorf("provider holds %d keys, want the original still live", fake.LiveCount())
	}
}

// LiteLLM errors carry the response body; the user sees only a request ID.
func TestGenerateKeyHidesProviderError(t *testing.T) {
	ui, fake, _, _ := newTestUI(t, "kf4b")

	fake.CreateErr = errors.New("LiteLLM /key/generate returned 500: secret-body")
	rec := post(t, ui, middleware.RequestID(http.HandlerFunc(ui.GenerateKey)).ServeHTTP, "/key/generate")
	assertHidesError(t, rec, "secret-body")
}

func TestExtendKeyHidesProviderError(t *testing.T) {
	ui, fake, _, _ := newTestUI(t, "kf5b")

	post(t, ui, ui.GenerateKey, "/key/generate")
	fake.ExpiryErr = errors.New("LiteLLM /key/update returned 500: secret-body")
	rec := post(t, ui, middleware.RequestID(http.HandlerFunc(ui.ExtendKey)).ServeHTTP, "/key/extend")
	assertHidesError(t, rec, "secret-body")
}

// A gateway error on extend is counted, as generate and delete count theirs,
// or the failed-operations panel and its alert never see one (#204).
func TestExtendKeyCountsAProviderError(t *testing.T) {
	ui, fake, _, _ := newTestUI(t, "kf5c")

	post(t, ui, ui.GenerateKey, "/key/generate")
	fake.ExpiryErr = errors.New("LiteLLM /key/update returned 500: gateway down")
	before := keyOperations(t, "extend", "provider_error")
	post(t, ui, ui.ExtendKey, "/key/extend")
	if got := keyOperations(t, "extend", "provider_error") - before; got != 1 {
		t.Errorf("key_operations{extend,provider_error} rose by %v, want 1", got)
	}
}

// keyOperations reads the key operations counter for one action and outcome.
func keyOperations(t *testing.T, action, outcome string) float64 {
	t.Helper()
	return metricstest.Counter(t, "keyosk_key_operations_total", `action="`+action+`",outcome="`+outcome+`"`)
}

func assertHidesError(t *testing.T, rec *httptest.ResponseRecorder, secret string) {
	t.Helper()
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, secret) {
		t.Errorf("response leaks the upstream error: %q", body)
	}
	if !strings.Contains(body, "request ID: ") {
		t.Errorf("response has no request ID: %q", body)
	}
}

func TestExtendKeyUsesProfileDuration(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf5")
	ctx := context.Background()

	p := &database.Profile{Name: "students", KeyDurationDays: 30}
	if _, err := store.CreateProfile(ctx, p, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.SetUserProfileUntil(ctx, user.ID, &p.ID, nil, nil, false); err != nil {
		t.Fatal(err)
	}

	post(t, ui, ui.GenerateKey, "/key/generate")
	rec := post(t, ui, ui.ExtendKey, "/key/extend")
	if rec.Code != http.StatusFound {
		t.Fatalf("extend returned %d", rec.Code)
	}
	if len(fake.Extended) != 1 {
		t.Fatalf("provider not asked to extend: %v", fake.Extended)
	}
	k, _ := store.GetAPIKeyByUser(ctx, user.ID)
	days := int(time.Until(k.ExpiresAt).Hours() / 24)
	if days < 28 || days > 31 {
		t.Errorf("expiry %d days out, want ~30 from the profile", days)
	}
}

// An expired key is never pushed, so one whose profile changed while it was
// expired still carries the old limits. Extending it has to start a sync, and
// only once the stored expiry has moved, or the run still finds it expired.
func TestExtendKeyStartsALimitSync(t *testing.T) {
	ui, _, store, user := newTestUI(t, "kf-extend-sync")
	ctx := context.Background()

	post(t, ui, ui.GenerateKey, "/key/generate")
	k, err := store.GetAPIKeyByUser(ctx, user.ID)
	if err != nil || k == nil {
		t.Fatalf("no key after generate: %v", err)
	}
	if err := store.UpdateAPIKeyExpiry(ctx, k.ID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	var kicks, kicksAfterExpiryMoved int
	ui.kickSync = func() {
		kicks++
		if cur, _ := store.GetAPIKeyByUser(ctx, user.ID); cur != nil && cur.ExpiresAt.After(time.Now()) {
			kicksAfterExpiryMoved++
		}
	}

	if rec := post(t, ui, ui.ExtendKey, "/key/extend"); rec.Code != http.StatusFound {
		t.Fatalf("extend returned %d", rec.Code)
	}
	if kicks != 1 {
		t.Fatalf("limit sync started %d times, want 1", kicks)
	}
	if kicksAfterExpiryMoved != 1 {
		t.Error("limit sync started while the stored key was still expired")
	}
}

func TestDeleteKeyRevokesUpstream(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf6")
	post(t, ui, ui.GenerateKey, "/key/generate")

	post(t, ui, ui.DeleteKey, "/key/delete")
	if fake.LiveCount() != 0 {
		t.Errorf("provider still holds %d keys after delete", fake.LiveCount())
	}
	k, _ := store.GetAPIKeyByUser(context.Background(), user.ID)
	if k != nil {
		t.Error("key row still present after delete")
	}
}

// A failed upstream delete leaves the key live, so the row must stay to keep
// it revocable, and the user must not be told it is gone.
func TestDeleteKeyKeepsRowWhenUpstreamFails(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf6b")
	post(t, ui, ui.GenerateKey, "/key/generate")
	original, _ := store.GetAPIKeyByUser(context.Background(), user.ID)

	fake.DeleteErr = errors.New("gateway down")
	rec := post(t, ui, ui.DeleteKey, "/key/delete")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("delete with a failing provider returned %d, want 500", rec.Code)
	}
	k, _ := store.GetAPIKeyByUser(context.Background(), user.ID)
	if k == nil || k.KeyRef != original.KeyRef {
		t.Fatal("key row lost although the key is still live upstream")
	}
	if fake.LiveCount() != 1 {
		t.Errorf("provider holds %d keys, want the original still live", fake.LiveCount())
	}

	// Once the provider recovers, the same key can still be revoked.
	fake.DeleteErr = nil
	if rec := post(t, ui, ui.DeleteKey, "/key/delete"); rec.Code != http.StatusFound {
		t.Fatalf("retried delete returned %d, want 302", rec.Code)
	}
	if fake.LiveCount() != 0 {
		t.Errorf("provider still holds %d keys after the retry", fake.LiveCount())
	}
}

// If the row cannot be removed after the upstream delete, the user must hear
// about it rather than be sent back to a dashboard that still shows the key.
func TestDeleteKeyReportsStoreFailure(t *testing.T) {
	ui, fake, store, _ := newTestUI(t, "kf6c")
	ctx := context.Background()
	post(t, ui, ui.GenerateKey, "/key/generate")

	if _, err := rawDB(t, "kf6c").ExecContext(ctx, `CREATE TRIGGER block_delete BEFORE DELETE ON api_keys
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatal(err)
	}

	rec := post(t, ui, ui.DeleteKey, "/key/delete")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when the store fails, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Your key was revoked, but Keyosk could not update its records. Please try again.") {
		t.Errorf("body = %q, want it to say the key was revoked and to try again", rec.Body.String())
	}
	if fake.LiveCount() != 0 {
		t.Errorf("provider still holds %d keys", fake.LiveCount())
	}
	events, err := store.ListAuditEvents(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 || events[0].Action != database.AuditKeyDeleted || !strings.HasSuffix(events[0].Detail, " (record not updated)") {
		t.Errorf("audit = %+v, want the delete, marked as not recorded", events)
	}
}

// If the new date cannot be stored after the gateway extended the key, the
// user must hear about it rather than see the old date on the dashboard, and
// extending again must store it.
func TestExtendKeyReportsStoreFailure(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf-extend-store")
	ctx := context.Background()
	post(t, ui, ui.GenerateKey, "/key/generate")
	before, _ := store.GetAPIKeyByUser(ctx, user.ID)

	if _, err := rawDB(t, "kf-extend-store").ExecContext(ctx, `CREATE TRIGGER block_update BEFORE UPDATE ON api_keys
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatal(err)
	}

	rec := post(t, ui, ui.ExtendKey, "/key/extend")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when the store fails, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Your key was extended") {
		t.Errorf("body = %q, want it to say the key was extended", rec.Body.String())
	}
	if len(fake.Extended) != 1 {
		t.Fatalf("provider extends = %v, want one", fake.Extended)
	}
	if k, _ := store.GetAPIKeyByUser(ctx, user.ID); !k.ExpiresAt.Equal(before.ExpiresAt) {
		t.Errorf("stored expiry moved to %v although the write failed", k.ExpiresAt)
	}
	events, err := store.ListAuditEvents(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var extended []database.AuditEvent
	for _, e := range events {
		if e.Action == database.AuditKeyExtended {
			extended = append(extended, e)
		}
	}
	if len(extended) != 1 || !strings.HasSuffix(extended[0].Detail, " (record not updated)") {
		t.Errorf("audit = %+v, want one extend, which happened in the gateway, marked as not recorded", events)
	}

	if _, err := rawDB(t, "kf-extend-store").ExecContext(ctx, `DROP TRIGGER block_update`); err != nil {
		t.Fatal(err)
	}
	if rec := post(t, ui, ui.ExtendKey, "/key/extend"); rec.Code != http.StatusFound {
		t.Fatalf("retried extend returned %d, want 302", rec.Code)
	}
	if events, _ := store.ListAuditEvents(ctx, 1); len(events) != 1 || events[0].Action != database.AuditKeyExtended ||
		strings.Contains(events[0].Detail, "record not updated") {
		t.Errorf("audit = %+v, want the retry's extend without the note", events)
	}
	k, _ := store.GetAPIKeyByUser(ctx, user.ID)
	// The database keeps microseconds, the fake nanoseconds.
	if want := fake.Keys[k.KeyRef].ExpiresAt; !k.ExpiresAt.Truncate(time.Second).Equal(want.Truncate(time.Second)) {
		t.Errorf("stored expiry = %v after the retry, want the gateway's %v", k.ExpiresAt, want)
	}
}

// The profile's quota must reach the provider as a spend budget.
func TestGenerateKeyPassesQuotaToProvider(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf7")
	ctx := context.Background()

	p := &database.Profile{Name: "students"}
	if _, err := store.CreateProfile(ctx, p, []database.ProfileQuota{
		{Budget: 0.1, Period: "24h"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetUserProfileUntil(ctx, user.ID, &p.ID, nil, nil, false); err != nil {
		t.Fatal(err)
	}

	post(t, ui, ui.GenerateKey, "/key/generate")
	if len(fake.Created) != 1 {
		t.Fatal("no key created")
	}
	got := fake.Created[0].Limits
	if len(got.Quotas) != 1 || got.Quotas[0].Budget != 0.1 || got.Quotas[0].Period != "24h" {
		t.Errorf("limits = %+v, want one window of 0.1/24h", got.Quotas)
	}
}

// A portal being retired must not hand out or prolong keys, even to a
// request that skips the hidden buttons. Deleting stays allowed so users
// can clean up before the cut-off.
func TestRetiredPortalRefusesGenerateAndExtend(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf-retired")

	// Issue a key while the portal is still open, so extend has something
	// to act on and delete has something to remove.
	post(t, ui, ui.GenerateKey, "/key/generate")
	before, _ := store.GetAPIKeyByUser(context.Background(), user.ID)

	ui.cfg.SuccessorURL = "https://ai-keys.example.edu"

	if rec := post(t, ui, ui.GenerateKey, "/key/generate"); rec.Code != http.StatusForbidden {
		t.Errorf("generate on a retired portal returned %d, want 403", rec.Code)
	}
	if len(fake.Created) != 1 {
		t.Errorf("provider created %d keys, want 1", len(fake.Created))
	}

	if rec := post(t, ui, ui.ExtendKey, "/key/extend"); rec.Code != http.StatusForbidden {
		t.Errorf("extend on a retired portal returned %d, want 403", rec.Code)
	}
	after, _ := store.GetAPIKeyByUser(context.Background(), user.ID)
	if !after.ExpiresAt.Equal(before.ExpiresAt) {
		t.Errorf("expiry moved from %v to %v", before.ExpiresAt, after.ExpiresAt)
	}

	if rec := post(t, ui, ui.DeleteKey, "/key/delete"); rec.Code != http.StatusFound {
		t.Errorf("delete on a retired portal returned %d, want 302", rec.Code)
	}
	if fake.LiveCount() != 0 {
		t.Errorf("delete left %d keys live", fake.LiveCount())
	}
}

// A client that disconnects once the new key exists upstream must not leave
// it there unrecorded: the handler still stores it and revokes the old one.
func TestGenerateKeyFinishesAfterDisconnect(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf-generate-disconnect")
	post(t, ui, ui.GenerateKey, "/key/generate")
	old, _ := store.GetAPIKeyByUser(context.Background(), user.ID)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake.OnCreate = cancel
	postCtx(t, ctx, ui, ui.GenerateKey, "/key/generate")

	if fake.LiveCount() != 1 {
		t.Fatalf("provider holds %d live keys, want 1", fake.LiveCount())
	}
	k, err := store.GetAPIKeyByUser(context.Background(), user.ID)
	if err != nil || k == nil {
		t.Fatalf("key not stored: %v", err)
	}
	if k.KeyRef == old.KeyRef {
		t.Fatal("the new key was not stored")
	}
	if _, ok := fake.Keys[k.KeyRef]; !ok {
		t.Errorf("the stored key %q is not the live one", k.KeyRef)
	}
}

// A client that disconnects and a store write that then fails must not leave
// the new key live upstream: the handler revokes it on a context of its own
// and keeps the old key and its row, the case the detached context is for.
func TestGenerateKeyRollsBackAfterDisconnect(t *testing.T) {
	const name = "kf-generate-rollback"
	ui, fake, store, user := newTestUI(t, name)
	post(t, ui, ui.GenerateKey, "/key/generate")
	old, _ := store.GetAPIKeyByUser(context.Background(), user.ID)

	// A second connection to the shared in-memory database, to break the
	// row insert from outside the store once the gateway has acted.
	raw, err := sql.Open("sqlite", "file:"+name+"?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake.OnCreate = func() {
		cancel()
		if _, err := raw.Exec(`CREATE TRIGGER fail_insert BEFORE INSERT ON api_keys
			BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
			t.Error(err)
		}
	}
	rec := postCtx(t, ctx, ui, ui.GenerateKey, "/key/generate")
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want %d", rec.Code, http.StatusInternalServerError)
	}

	if fake.LiveCount() != 1 {
		t.Fatalf("provider holds %d live keys, want only the old one", fake.LiveCount())
	}
	if _, ok := fake.Keys[old.KeyRef]; !ok {
		t.Error("the old key was revoked")
	}
	if len(fake.Deleted) != 1 || fake.Deleted[0] == old.KeyRef {
		t.Errorf("gateway deletes = %v, want only the new key", fake.Deleted)
	}
	k, err := store.GetAPIKeyByUser(context.Background(), user.ID)
	if err != nil || k == nil || k.KeyRef != old.KeyRef {
		t.Errorf("stored key = %v, %v; want the old one kept", k, err)
	}
}

// A client that disconnects once the gateway has extended the key must still
// get the new expiry recorded, or the dashboard and the expiry jobs go by the
// old one.
func TestExtendKeyFinishesAfterDisconnect(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf-extend-disconnect")
	post(t, ui, ui.GenerateKey, "/key/generate")
	k, _ := store.GetAPIKeyByUser(context.Background(), user.ID)
	if err := store.UpdateAPIKeyExpiry(context.Background(), k.ID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake.OnExpiry = cancel
	postCtx(t, ctx, ui, ui.ExtendKey, "/key/extend")

	if len(fake.Extended) != 1 {
		t.Fatalf("provider not asked to extend: %v", fake.Extended)
	}
	k, _ = store.GetAPIKeyByUser(context.Background(), user.ID)
	if !k.ExpiresAt.After(time.Now()) {
		t.Errorf("stored expiry %v was not moved", k.ExpiresAt)
	}
}

// A client that disconnects once the key is revoked upstream must still have
// the row removed, rather than keep a record of a key that is gone.
func TestDeleteKeyFinishesAfterDisconnect(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf-delete-disconnect")
	post(t, ui, ui.GenerateKey, "/key/generate")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake.OnDelete = cancel
	postCtx(t, ctx, ui, ui.DeleteKey, "/key/delete")

	if fake.LiveCount() != 0 {
		t.Errorf("provider still holds %d keys after delete", fake.LiveCount())
	}
	if k, _ := store.GetAPIKeyByUser(context.Background(), user.ID); k != nil {
		t.Error("key row still present after delete")
	}
}

// gateCreate makes the first CreateKey call block until release is closed and
// reports how many calls have started. The rest pass straight through, so a
// request that is not serialized behind the first shows up in the count.
func gateCreate(fake *keyprovider.Fake) (release chan struct{}, started *atomic.Int32, entered chan struct{}) {
	release = make(chan struct{})
	entered = make(chan struct{}, 1)
	started = new(atomic.Int32)
	fake.OnCreate = func() {
		if started.Add(1) == 1 {
			entered <- struct{}{}
			<-release
		}
	}
	return release, started, entered
}

// Two generate requests from one user (a double-click) must not both act on
// the same old key: the second waits, then replaces the first's key, and
// nothing is left live upstream without a record.
func TestConcurrentGenerateLeavesOneKey(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf-concurrent")
	release, started, entered := gateCreate(fake)

	var wg sync.WaitGroup
	recs := make([]*httptest.ResponseRecorder, 2)
	run := func(i int) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recs[i] = post(t, ui, ui.GenerateKey, "/key/generate")
		}()
	}
	run(0)
	<-entered
	run(1)
	time.Sleep(100 * time.Millisecond)
	if n := started.Load(); n != 1 {
		t.Fatalf("%d CreateKey calls started while the first was in flight, want 1", n)
	}
	close(release)
	wg.Wait()

	for i, rec := range recs {
		if rec.Code != http.StatusFound {
			t.Errorf("request %d returned %d: %s", i, rec.Code, rec.Body.String())
		}
	}
	if fake.LiveCount() != 1 {
		t.Fatalf("provider holds %d live keys, want 1", fake.LiveCount())
	}
	k, err := store.GetAPIKeyByUser(context.Background(), user.ID)
	if err != nil || k == nil {
		t.Fatalf("key not stored: %v", err)
	}
	if _, ok := fake.Keys[k.KeyRef]; !ok {
		t.Errorf("the stored key %q is not the live one", k.KeyRef)
	}
}

// Deleting while a regenerate is in flight waits for it, so it revokes the
// key the user ends up with instead of the one being replaced.
func TestDeleteWaitsForGenerate(t *testing.T) {
	ui, fake, store, user := newTestUI(t, "kf-delete-wait")
	post(t, ui, ui.GenerateKey, "/key/generate")
	release, _, entered := gateCreate(fake)
	// The setup call above ran before the gate; the next CreateKey is the first gated one.

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		post(t, ui, ui.GenerateKey, "/key/generate")
	}()
	<-entered

	del := make(chan *httptest.ResponseRecorder, 1)
	go func() { del <- post(t, ui, ui.DeleteKey, "/key/delete") }()
	select {
	case <-del:
		t.Fatal("delete finished while the regenerate was still running")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	if rec := <-del; rec.Code != http.StatusFound {
		t.Fatalf("delete returned %d: %s", rec.Code, rec.Body.String())
	}

	if fake.LiveCount() != 0 {
		t.Errorf("provider holds %d live keys after delete, want 0", fake.LiveCount())
	}
	if k, err := store.GetAPIKeyByUser(context.Background(), user.ID); err != nil || k != nil {
		t.Errorf("key row remains after delete: %v, %v", k, err)
	}
}

// The key forms disable their button on submit; the script keys off data-once,
// so a form that loses it can be double-submitted again.
func TestDashboardKeyFormsSubmitOnce(t *testing.T) {
	ui, _, _, _ := newTestUI(t, "kf-once")

	noKey := getPage(t, ui, ui.Dashboard, "/").Body.String()
	if !strings.Contains(noKey, `action="/key/generate" data-once`) {
		t.Error("generate form lacks data-once")
	}

	post(t, ui, ui.GenerateKey, "/key/generate")
	withKey := getPage(t, ui, ui.Dashboard, "/").Body.String()
	for _, action := range []string{"/key/generate", "/key/extend", "/key/delete"} {
		if !strings.Contains(withKey, `action="`+action+`" data-once`) {
			t.Errorf("%s form lacks data-once", action)
		}
	}
}
