package revocation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	_ "modernc.org/sqlite"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/keyprovider"
	"github.com/virtuos/keyosk/internal/metrics/metricstest"
)

func testStore(t *testing.T) *database.Store {
	t.Helper()
	sqldb, err := sql.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	db := bun.NewDB(sqldb, sqlitedialect.New())
	t.Cleanup(func() { db.Close() })
	store := database.NewStore(db)
	if err := store.RunMigrations(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store
}

// stubGateway deletes every key except those it is told to fail on.
type stubGateway struct {
	fail    map[string]error
	deleted []string
}

func (g *stubGateway) DeleteKey(_ context.Context, ref string) error {
	if err := g.fail[ref]; err != nil {
		return err
	}
	g.deleted = append(g.deleted, ref)
	return nil
}

func queue(t *testing.T, store *database.Store, ref string, expiresAt time.Time) {
	t.Helper()
	if err := store.QueueRevocation(context.Background(), &database.PendingRevocation{
		UserID:       7,
		SubjectEmail: "s@uni-osnabrueck.de",
		KeyRef:       ref,
		KeyPrefix:    "sk-" + ref,
		ExpiresAt:    expiresAt,
	}, "gateway down"); err != nil {
		t.Fatal(err)
	}
}

func queued(t *testing.T, store *database.Store) []database.PendingRevocation {
	t.Helper()
	ps, err := store.PendingRevocations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func auditActions(t *testing.T, store *database.Store) []string {
	t.Helper()
	events, err := store.ListAuditEvents(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range events {
		actions = append(actions, e.Action+" "+e.Detail)
	}
	return actions
}

func itemFailures(t *testing.T) float64 {
	return metricstest.Counter(t, "keyosk_job_item_failures_total", `task="key_revocation"`)
}

var tomorrow = time.Now().Add(24 * time.Hour)

// Once the gateway answers, the queued key is revoked, leaves the queue and
// is recorded as revoked.
func TestRunRevokesAQueuedKey(t *testing.T) {
	store := testStore(t)
	queue(t, store, "old", tomorrow)
	gw := &stubGateway{}

	if err := NewRunner(store, gw).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gw.deleted, []string{"old"}) {
		t.Errorf("deleted = %v, want the queued key", gw.deleted)
	}
	if ps := queued(t, store); len(ps) != 0 {
		t.Errorf("still queued: %+v", ps)
	}
	if got, want := auditActions(t, store), []string{"key.old_revoked key sk-old, revoked on attempt 2"}; !slices.Equal(got, want) {
		t.Errorf("audit = %q, want %q", got, want)
	}
}

// While the gateway refuses, the key stays queued with the attempt counted,
// and each failure is counted for the alert. The next run tries again.
func TestRunKeepsTheKeyWhileTheGatewayFails(t *testing.T) {
	store := testStore(t)
	queue(t, store, "old", tomorrow)
	gw := &stubGateway{fail: map[string]error{"old": errors.New("connection refused")}}
	before := itemFailures(t)

	if err := NewRunner(store, gw).Run(context.Background()); err != nil {
		t.Fatalf("a failed item failed the run: %v", err)
	}
	ps := queued(t, store)
	if len(ps) != 1 || ps[0].Attempts != 2 || ps[0].LastError != "connection refused" {
		t.Errorf("queued = %+v, want the key with two attempts and the gateway's error", ps)
	}
	if got := itemFailures(t) - before; got != 1 {
		t.Errorf("item failures rose by %v, want 1", got)
	}
	if got := auditActions(t, store); len(got) != 0 {
		t.Errorf("audit = %q, want nothing yet", got)
	}

	gw.fail = nil
	if err := NewRunner(store, gw).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ps := queued(t, store); len(ps) != 0 {
		t.Errorf("still queued after the gateway recovered: %+v", ps)
	}
}

// A key the gateway reports as not found is gone, which is what the
// revocation is for.
func TestRunCountsANotFoundKeyAsRevoked(t *testing.T) {
	store := testStore(t)
	queue(t, store, "old", tomorrow)
	gw := &stubGateway{fail: map[string]error{
		"old": fmt.Errorf("LiteLLM /key/delete returned 404: %w", keyprovider.ErrKeyNotFound),
	}}

	if err := NewRunner(store, gw).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ps := queued(t, store); len(ps) != 0 {
		t.Errorf("still queued: %+v", ps)
	}
	if got := auditActions(t, store); len(got) != 1 {
		t.Errorf("audit = %q, want the revocation recorded", got)
	}
}

// A key that expired before it could be revoked is dropped without asking
// the gateway, which refuses it anyway, and without an audit event.
func TestRunDropsAnExpiredKey(t *testing.T) {
	store := testStore(t)
	queue(t, store, "old", time.Now().Add(-time.Minute))
	gw := &stubGateway{fail: map[string]error{"old": errors.New("must not be called")}}

	if err := NewRunner(store, gw).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ps := queued(t, store); len(ps) != 0 {
		t.Errorf("still queued: %+v", ps)
	}
	if got := auditActions(t, store); len(got) != 0 {
		t.Errorf("audit = %q, want nothing", got)
	}
}

// One key the gateway refuses does not keep the others queued.
func TestRunGoesOnPastAFailure(t *testing.T) {
	store := testStore(t)
	queue(t, store, "stuck", tomorrow)
	queue(t, store, "fine", tomorrow)
	gw := &stubGateway{fail: map[string]error{"stuck": errors.New("timeout")}}

	if err := NewRunner(store, gw).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	ps := queued(t, store)
	if len(ps) != 1 || ps[0].KeyRef != "stuck" {
		t.Errorf("queued = %+v, want only the key the gateway refused", ps)
	}
	if !slices.Equal(gw.deleted, []string{"fine"}) {
		t.Errorf("deleted = %v, want the other key", gw.deleted)
	}
}
