package database

import (
	"context"
	"errors"
	"testing"
	"time"
)

// moveFixture is a store with the profiles the move tests work on: "closing"
// is the one to delete, with a quota window of its own.
type moveFixture struct {
	*Store
	t                      *testing.T
	closing, target, other *Profile
	deadline               time.Time
}

func newMoveFixture(t *testing.T, name string) *moveFixture {
	t.Helper()
	f := &moveFixture{
		Store:    migratedStore(t, name),
		t:        t,
		closing:  &Profile{Name: "closing"},
		target:   &Profile{Name: "target"},
		other:    &Profile{Name: "other"},
		deadline: time.Now().Add(48 * time.Hour).Truncate(time.Second),
	}
	for _, p := range []*Profile{f.closing, f.target, f.other} {
		if _, err := f.CreateProfile(context.Background(), p, []ProfileQuota{{Budget: 1, Period: "24h"}}); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// user creates a user with an assignment; a nil until makes it permanent.
func (f *moveFixture) user(sub string, profile *Profile, until *time.Time, after *Profile, revoke bool) int64 {
	f.t.Helper()
	ctx := context.Background()
	u, err := f.GetOrCreateUser(ctx, sub, sub+"@example.edu", sub)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.SetUserProfileUntil(ctx, u.ID, idOf(profile), until, idOf(after), revoke); err != nil {
		f.t.Fatal(err)
	}
	return u.ID
}

func idOf(p *Profile) *int64 {
	if p == nil {
		return nil
	}
	return &p.ID
}

// want checks a user's whole assignment.
func (f *moveFixture) want(what string, id int64, profile *Profile, until *time.Time, after *Profile, revoke bool) {
	f.t.Helper()
	u, err := f.GetUserByID(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	if !sameID(u.ProfileID, idOf(profile)) {
		f.t.Errorf("%s: profile = %v, want %v", what, show(u.ProfileID), show(idOf(profile)))
	}
	if (u.ProfileExpiresAt == nil) != (until == nil) ||
		until != nil && !u.ProfileExpiresAt.Equal(*until) {
		f.t.Errorf("%s: deadline = %v, want %v", what, u.ProfileExpiresAt, until)
	}
	if !sameID(u.ProfileAfterExpiry, idOf(after)) {
		f.t.Errorf("%s: afterwards = %v, want %v", what, show(u.ProfileAfterExpiry), show(idOf(after)))
	}
	if u.RevokeKeyAtExpiry != revoke {
		f.t.Errorf("%s: revoke = %v, want %v", what, u.RevokeKeyAtExpiry, revoke)
	}
}

func sameID(a, b *int64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func show(id *int64) any {
	if id == nil {
		return "the default"
	}
	return *id
}

// Deleting a profile with a target moves everyone on it there, and anyone due
// to land on it later is due to land on the target instead. A deadline and
// what follows it stay, unless the user is already where it would take them.
func TestDeleteProfileMovesUsersToAnotherProfile(t *testing.T) {
	f := newMoveFixture(t, "pmove-to")
	ctx := context.Background()
	until := &f.deadline

	permanent := f.user("permanent", f.closing, nil, nil, false)
	thenOther := f.user("then-other", f.closing, until, f.other, false)
	thenDefault := f.user("then-default", f.closing, until, nil, false)
	thenTarget := f.user("then-target", f.closing, until, f.target, false)
	thenRevoked := f.user("then-revoked", f.closing, until, nil, true)
	dueToLand := f.user("due-to-land", f.other, until, f.closing, false)
	elsewhere := f.user("elsewhere", f.other, until, f.target, false)
	follower := f.user("follower", nil, nil, nil, false)

	moved, err := f.DeleteProfileAndMoveUsers(ctx, f.closing.ID, &f.target.ID)
	if err != nil {
		t.Fatal(err)
	}

	f.want("permanent", permanent, f.target, nil, nil, false)
	f.want("then other", thenOther, f.target, until, f.other, false)
	f.want("then default", thenDefault, f.target, until, nil, false)
	f.want("then target", thenTarget, f.target, nil, nil, false)
	f.want("then revoked", thenRevoked, f.target, until, nil, true)
	f.want("due to land", dueToLand, f.other, until, f.target, false)
	f.want("elsewhere", elsewhere, f.other, until, f.target, false)
	f.want("follower", follower, nil, nil, nil, false)

	// The moved users are returned as they are now, for the audit log.
	deadlines := map[string]bool{}
	for _, u := range moved {
		if !sameID(u.ProfileID, &f.target.ID) {
			t.Errorf("%s returned with profile %v, want the target", u.Email, show(u.ProfileID))
		}
		deadlines[u.OIDCSub] = u.ProfileExpiresAt != nil
	}
	wantDeadlines := map[string]bool{"permanent": false, "then-other": true, "then-default": true,
		"then-target": false, "then-revoked": true}
	if len(moved) != len(wantDeadlines) {
		t.Errorf("%d users returned, want %d", len(moved), len(wantDeadlines))
	}
	for sub, want := range wantDeadlines {
		if got, ok := deadlines[sub]; !ok || got != want {
			t.Errorf("%s returned: %v with a deadline: %v, want true with %v", sub, ok, got, want)
		}
	}

	if _, err := f.GetProfile(ctx, f.closing.ID); err == nil {
		t.Error("the profile is still there")
	}
	var quotas int
	if err := f.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM profile_quotas WHERE profile_id = ?`,
		f.closing.ID).Scan(&quotas); err != nil {
		t.Fatal(err)
	}
	if quotas != 0 {
		t.Errorf("%d quota rows orphaned", quotas)
	}
}

// Without a profile as the target, the users follow the default from then on.
func TestDeleteProfileMovesUsersToTheDefault(t *testing.T) {
	f := newMoveFixture(t, "pmove-default")
	until := &f.deadline

	permanent := f.user("permanent", f.closing, nil, nil, false)
	thenDefault := f.user("then-default", f.closing, until, nil, false)
	thenOther := f.user("then-other", f.closing, until, f.other, false)
	thenRevoked := f.user("then-revoked", f.closing, until, nil, true)

	moved, err := f.DeleteProfileAndMoveUsers(context.Background(), f.closing.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) != 4 {
		t.Errorf("%d users returned, want 4", len(moved))
	}
	f.want("permanent", permanent, nil, nil, nil, false)
	f.want("then default", thenDefault, nil, nil, nil, false)
	f.want("then other", thenOther, nil, until, f.other, false)
	f.want("then revoked", thenRevoked, nil, until, nil, true)
}

// A refused delete moves nobody and leaves the profile alone.
func TestDeleteProfileAndMoveUsersRefusals(t *testing.T) {
	f := newMoveFixture(t, "pmove-refused")
	ctx := context.Background()
	def := &Profile{Name: "default", IsDefault: true}
	if _, err := f.CreateProfile(ctx, def, nil); err != nil {
		t.Fatal(err)
	}
	onClosing := f.user("on-closing", f.closing, nil, nil, false)
	onDefault := f.user("on-default", def, nil, nil, false)
	missing := int64(9999)

	for _, tt := range []struct {
		name    string
		profile *Profile
		to      *int64
		want    error
	}{
		{"the default profile", def, &f.target.ID, ErrDefaultProfile},
		{"a target that does not exist", f.closing, &missing, ErrMoveTarget},
		{"the profile itself as the target", f.closing, &f.closing.ID, ErrMoveTarget},
	} {
		t.Run(tt.name, func(t *testing.T) {
			moved, err := f.DeleteProfileAndMoveUsers(ctx, tt.profile.ID, tt.to)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if len(moved) != 0 {
				t.Errorf("%d users returned as moved", len(moved))
			}
			if _, err := f.GetProfile(ctx, tt.profile.ID); err != nil {
				t.Errorf("profile gone: %v", err)
			}
		})
	}
	f.want("on closing", onClosing, f.closing, nil, nil, false)
	f.want("on default", onDefault, def, nil, nil, false)
}
