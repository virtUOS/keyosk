package handlers

import (
	"context"
	"errors"
	"html"
	"net/http"
	"strings"
	"testing"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
	"github.com/virtuos/keyosk/internal/revocation"
)

// A rotation whose revocation of the old key fails still gives the user the
// new key, but queues the old one and says on the page that it may still
// work. Once the gateway is back, the revocation job revokes it and the
// notice goes (#168).
func TestGenerateKeyQueuesAnOldKeyItCannotRevoke(t *testing.T) {
	ui, fake, store, user := newTestUI(t, t.Name())
	ctx := context.Background()
	notice := html.EscapeString(i18n.T(dashboardLang(), "dash.oldkey.pending"))

	post(t, ui, ui.GenerateKey, "/key/generate")
	old := storedKey(t, store, user)

	fake.DeleteErr = errors.New("gateway down")
	rec := post(t, ui, ui.GenerateKey, "/key/generate")
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/?k=") {
		t.Fatalf("rotation = %d to %q, want the redirect to the new key", rec.Code, rec.Header().Get("Location"))
	}
	if storedKey(t, store, user).KeyRef == old.KeyRef {
		t.Fatal("the new key was not stored")
	}
	queued, err := store.PendingRevocations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(queued) != 1 || queued[0].KeyRef != old.KeyRef || queued[0].UserID != user.ID ||
		queued[0].LastError != "gateway down" || !queued[0].ExpiresAt.Equal(old.ExpiresAt) {
		t.Fatalf("queued = %+v, want the old key with its expiry and the gateway's error", queued)
	}

	// The page that shows the new key says the old one may still work.
	body := getPage(t, ui, ui.Dashboard, rec.Header().Get("Location")).Body.String()
	if !strings.Contains(body, `id="new-key-val"`) {
		t.Error("the page does not show the new key")
	}
	if !strings.Contains(body, notice) {
		t.Error("the page does not say the old key is not revoked yet")
	}
	events, err := store.ListAuditEvents(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Action != database.AuditKeyGenerated ||
		!strings.Contains(events[0].Detail, old.KeyPrefix+" is not revoked yet") {
		t.Errorf("audit = %+v, want the new key's event to name the old key as not revoked", events)
	}

	fake.DeleteErr = nil
	if err := revocation.NewRunner(store, fake).Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, live := fake.Keys[old.KeyRef]; live {
		t.Error("the gateway still has the old key")
	}
	if fake.LiveCount() != 1 {
		t.Errorf("the gateway holds %d keys, want only the new one", fake.LiveCount())
	}
	if n, _ := store.CountPendingRevocations(ctx); n != 0 {
		t.Errorf("%d revocations still queued", n)
	}
	if body := getPage(t, ui, ui.Dashboard, "/").Body.String(); strings.Contains(body, notice) {
		t.Error("the notice stays after the old key was revoked")
	}
}

// A rotation that revokes the old key at once queues nothing and shows no
// notice.
func TestGenerateKeyQueuesNothingWhenTheRevocationWorks(t *testing.T) {
	ui, _, store, _ := newTestUI(t, t.Name())

	post(t, ui, ui.GenerateKey, "/key/generate")
	rec := post(t, ui, ui.GenerateKey, "/key/generate")

	if n, err := store.CountPendingRevocations(context.Background()); err != nil || n != 0 {
		t.Errorf("queued = %d, %v; want none", n, err)
	}
	body := getPage(t, ui, ui.Dashboard, rec.Header().Get("Location")).Body.String()
	if strings.Contains(body, html.EscapeString(i18n.T(dashboardLang(), "dash.oldkey.pending"))) {
		t.Error("the page says the old key is not revoked")
	}
}
