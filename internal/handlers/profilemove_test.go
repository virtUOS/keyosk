package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/virtuos/keyosk/internal/database"
)

// assignedProfile creates a profile with one user on it.
func assignedProfile(t *testing.T, store *database.Store, name, sub string, until *time.Time) (*database.Profile, *database.User) {
	t.Helper()
	ctx := context.Background()
	p := &database.Profile{Name: name}
	if _, err := store.CreateProfile(ctx, p, nil); err != nil {
		t.Fatal(err)
	}
	u, err := store.GetOrCreateUser(ctx, sub, sub+"@example.edu", sub)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetUserProfileUntil(ctx, u.ID, &p.ID, until, nil, until != nil); err != nil {
		t.Fatal(err)
	}
	return p, u
}

// Deleting a profile with a target moves its users there, says so, and leaves
// an event for each of them besides the profile's own.
func TestDeletingAProfileMovesItsUsers(t *testing.T) {
	a, store, token, _ := newSyncTestAdmin(t, "pmove-handler")
	ctx := context.Background()
	until := time.Date(2099, 1, 31, 23, 59, 59, 0, time.UTC)
	closing, timed := assignedProfile(t, store, "closing", "timed", &until)
	target, _ := assignedProfile(t, store, "target", "bystander", nil)
	permanent, err := store.GetOrCreateUser(ctx, "permanent", "permanent@example.edu", "P")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetUserProfileUntil(ctx, permanent.ID, &closing.ID, nil, nil, false); err != nil {
		t.Fatal(err)
	}

	rec := postAdminForm(t, a.DeleteProfile, token, "/admin/profiles/1/delete", closing.ID,
		url.Values{"move_to": {strconv.FormatInt(target.ID, 10)}})
	if f := flashOf(t, rec.Header().Get("Location")); f != "Profile deleted, 2 user(s) moved to target" {
		t.Errorf("flash = %q", f)
	}
	if _, err := store.GetProfile(ctx, closing.ID); err == nil {
		t.Error("the profile is still there")
	}

	events := auditEvents(t, store)
	if len(events) != 3 {
		t.Fatalf("audit = %+v, want the deletion and one event per moved user", events)
	}
	checkProfileEvent(t, events[0], database.AuditProfileDeleted, "closing", "models all; quotas unlimited")
	for i, want := range []struct {
		user   *database.User
		detail string
	}{
		{timed, "target until 2099-01-31, moved from closing"},
		{permanent, "target, moved from closing"},
	} {
		e := events[i+1]
		if e.Action != database.AuditProfileSet || e.ActorEmail != actingAdminEmail ||
			e.SubjectEmail != want.user.Email || e.SubjectID == nil || *e.SubjectID != want.user.ID ||
			e.Detail != want.detail {
			t.Errorf("event = %+v\nwant %s of %s, detail %q", e, database.AuditProfileSet, want.user.Email, want.detail)
		}
	}
}

// "Follow the default" is a target of its own, not a missing one.
func TestDeletingAProfileMovesItsUsersToTheDefault(t *testing.T) {
	a, store, token, _ := newSyncTestAdmin(t, "pmove-handler-default")
	closing, u := assignedProfile(t, store, "closing", "x", nil)

	rec := postAdminForm(t, a.DeleteProfile, token, "/admin/profiles/1/delete", closing.ID,
		url.Values{"move_to": {"0"}})
	if f := flashOf(t, rec.Header().Get("Location")); f != "Profile deleted, 1 user(s) moved to the default profile" {
		t.Errorf("flash = %q", f)
	}
	got, err := store.GetUserByID(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ProfileID != nil {
		t.Errorf("profile = %d, want none of their own", *got.ProfileID)
	}
	events := auditEvents(t, store)
	if len(events) != 2 || events[1].Detail != "default, moved from closing" {
		t.Errorf("audit = %+v, want the move to the default recorded", events)
	}
}

// A target that is gone, or no number at all, changes nothing.
func TestDeletingAProfileRefusesABadTarget(t *testing.T) {
	a, store, token, _ := newSyncTestAdmin(t, "pmove-handler-bad")
	ctx := context.Background()
	closing, u := assignedProfile(t, store, "closing", "x", nil)

	rec := postAdminForm(t, a.DeleteProfile, token, "/admin/profiles/1/delete", closing.ID,
		url.Values{"move_to": {"9999"}})
	if f := flashOf(t, rec.Header().Get("Location")); !strings.Contains(f, "no longer exists") {
		t.Errorf("flash = %q", f)
	}
	for _, bad := range []string{"x", "-1"} {
		if rec := serveAdminForm(a.DeleteProfile, token, "/admin/profiles/1/delete", closing.ID,
			url.Values{"move_to": {bad}}); rec.Code != http.StatusBadRequest {
			t.Errorf("move_to %q: status %d, want 400", bad, rec.Code)
		}
	}

	got, err := store.GetUserByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ProfileID == nil || *got.ProfileID != closing.ID {
		t.Errorf("profile = %v, want it unchanged", got.ProfileID)
	}
	if events := auditEvents(t, store); len(events) != 0 {
		t.Errorf("audit = %+v, want nothing for refused deletes", events)
	}
}

// Only a profile with users gets the dialog that asks where to move them, and
// it does not offer the profile that is being deleted.
func TestPanelAsksWhereToMoveUsers(t *testing.T) {
	a, store, token, _ := newSyncTestAdmin(t, "pmove-panel")
	closing, _ := assignedProfile(t, store, "closing", "x", nil)
	empty := &database.Profile{Name: "empty"}
	if _, err := store.CreateProfile(context.Background(), empty, nil); err != nil {
		t.Fatal(err)
	}

	body, _ := renderPanel(t, a, token)
	if strings.Contains(body, fmt.Sprintf(`id="profile-delete-%d"`, empty.ID)) {
		t.Error("a profile without users has the dialog")
	}
	_, dialog, ok := strings.Cut(body, fmt.Sprintf(`<dialog id="profile-delete-%d"`, closing.ID))
	if !ok {
		t.Fatal("no dialog for the assigned profile")
	}
	dialog, _, _ = strings.Cut(dialog, "</dialog>")
	for value, want := range map[string]bool{
		"0":                               true,
		strconv.FormatInt(empty.ID, 10):   true,
		strconv.FormatInt(closing.ID, 10): false,
	} {
		if got := strings.Contains(dialog, fmt.Sprintf(`<option value="%s"`, value)); got != want {
			t.Errorf("target %s offered: %v, want %v", value, got, want)
		}
	}
}
