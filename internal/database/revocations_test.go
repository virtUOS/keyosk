package database

import (
	"context"
	"testing"
	"time"
)

func queueOne(t *testing.T, s *Store, userID int64, ref string) PendingRevocation {
	t.Helper()
	p := PendingRevocation{
		UserID:       userID,
		SubjectEmail: "s@uni.de",
		KeyRef:       ref,
		KeyPrefix:    "sk-" + ref,
		ExpiresAt:    time.Now().Add(24 * time.Hour),
	}
	if err := s.QueueRevocation(context.Background(), &p, "gateway down"); err != nil {
		t.Fatal(err)
	}
	return p
}

// A queued key is listed with its first failure, and its owner's dashboard
// can tell that it is waiting; another user's cannot.
func TestQueueRevocation(t *testing.T) {
	s := migratedStore(t, t.Name())
	ctx := context.Background()
	queueOne(t, s, 7, "old")

	got, err := s.PendingRevocations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("queued = %d, want 1", len(got))
	}
	p := got[0]
	if p.KeyRef != "old" || p.UserID != 7 || p.Attempts != 1 || p.LastError != "gateway down" || p.LastTriedAt == nil {
		t.Errorf("queued row = %+v, want key old of user 7, one attempt failing with the error", p)
	}
	if n, err := s.CountPendingRevocations(ctx); err != nil || n != 1 {
		t.Errorf("CountPendingRevocations = %d, %v; want 1", n, err)
	}
	if has, err := s.HasPendingRevocation(ctx, 7); err != nil || !has {
		t.Errorf("HasPendingRevocation(owner) = %v, %v; want true", has, err)
	}
	if has, err := s.HasPendingRevocation(ctx, 8); err != nil || has {
		t.Errorf("HasPendingRevocation(someone else) = %v, %v; want false", has, err)
	}
}

// A queued key that has expired no longer makes the dashboard warn its owner,
// though it stays queued until the job drops it.
func TestHasPendingRevocationSkipsAnExpiredKey(t *testing.T) {
	s := migratedStore(t, t.Name())
	ctx := context.Background()
	if err := s.QueueRevocation(ctx, &PendingRevocation{
		UserID:       7,
		SubjectEmail: "s@uni.de",
		KeyRef:       "old",
		KeyPrefix:    "sk-old",
		ExpiresAt:    time.Now().Add(-time.Minute),
	}, "gateway down"); err != nil {
		t.Fatal(err)
	}

	if has, err := s.HasPendingRevocation(ctx, 7); err != nil || has {
		t.Errorf("HasPendingRevocation(expired key) = %v, %v; want false", has, err)
	}
	if n, err := s.CountPendingRevocations(ctx); err != nil || n != 1 {
		t.Errorf("CountPendingRevocations = %d, %v; want the expired key still queued", n, err)
	}
}

func TestRecordRevocationFailure(t *testing.T) {
	s := migratedStore(t, t.Name())
	ctx := context.Background()
	p := queueOne(t, s, 7, "old")

	if err := s.RecordRevocationFailure(ctx, p.ID, "timeout"); err != nil {
		t.Fatal(err)
	}
	got, err := s.PendingRevocations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Attempts != 2 || got[0].LastError != "timeout" {
		t.Errorf("after a second failure = %+v, want two attempts and the new error", got)
	}
}

// Finishing removes the row and records the revocation, once: the job may
// find the same key gone twice, for instance when two runs overlap.
func TestFinishRevocationRecordsItOnce(t *testing.T) {
	s := migratedStore(t, t.Name())
	ctx := context.Background()
	p := queueOne(t, s, 7, "old")

	for range 2 {
		if err := s.FinishRevocation(ctx, &p, "key sk-old"); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := s.CountPendingRevocations(ctx); n != 0 {
		t.Errorf("queued after finishing = %d, want 0", n)
	}
	events, err := s.ListAuditEvents(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("audit events = %d, want 1", len(events))
	}
	e := events[0]
	if e.Action != AuditOldKeyRevoked || e.ActorEmail != "system" || e.SubjectEmail != "s@uni.de" ||
		e.SubjectID == nil || *e.SubjectID != 7 || e.Detail != "key sk-old" {
		t.Errorf("audit event = %+v, want %s by system for user 7", e, AuditOldKeyRevoked)
	}
}

// A key that expired before it could be revoked is dropped without an event.
func TestDropRevocation(t *testing.T) {
	s := migratedStore(t, t.Name())
	ctx := context.Background()
	p := queueOne(t, s, 7, "old")
	keep := queueOne(t, s, 8, "other")

	if err := s.DropRevocation(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	got, err := s.PendingRevocations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != keep.ID {
		t.Errorf("queued after dropping = %+v, want only the other key", got)
	}
	if events, _ := s.ListAuditEvents(ctx, 10); len(events) != 0 {
		t.Errorf("audit events = %+v, want none", events)
	}
}
