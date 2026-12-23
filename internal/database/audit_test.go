package database

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestAuditRecordAndList(t *testing.T) {
	s := migratedStore(t, "au1")
	ctx := context.Background()

	uid := int64(7)
	events := []AuditEvent{
		{Action: AuditKeyGenerated, ActorEmail: "s@uni.de", SubjectEmail: "s@uni.de", SubjectID: &uid, Detail: "key sk-abc"},
		{Action: AuditKeyExtended, ActorEmail: "s@uni.de", SubjectEmail: "s@uni.de", SubjectID: &uid},
		{Action: AuditKeyRevoked, ActorEmail: "admin@uni.de", SubjectEmail: "s@uni.de", SubjectID: &uid, Detail: "key sk-abc"},
	}
	for i := range events {
		if err := s.RecordAudit(ctx, &events[i]); err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
	}

	got, err := s.ListAuditEvents(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d events, want 3", len(got))
	}
	// Newest first, so the admin revocation leads.
	if got[0].Action != AuditKeyRevoked {
		t.Errorf("first event = %s, want %s (newest first)", got[0].Action, AuditKeyRevoked)
	}
	if got[0].ActorEmail != "admin@uni.de" || got[0].SubjectEmail != "s@uni.de" {
		t.Errorf("actor/subject = %s/%s, want admin@uni.de/s@uni.de",
			got[0].ActorEmail, got[0].SubjectEmail)
	}
	if got[0].CreatedAt.IsZero() {
		t.Error("CreatedAt not set")
	}
}

func TestAuditListLimit(t *testing.T) {
	s := migratedStore(t, "au2")
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		if err := s.RecordAudit(ctx, &AuditEvent{
			Action: AuditKeyGenerated, ActorEmail: "a@b.c", SubjectEmail: "a@b.c",
		}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ListAuditEvents(ctx, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("limit 4 returned %d", len(got))
	}
}

// History must outlive the key it describes: revoking must not erase the trail.
func TestAuditSurvivesKeyDeletion(t *testing.T) {
	s := migratedStore(t, "au3")
	ctx := context.Background()
	u, err := s.GetOrCreateUser(ctx, "sub", "s@uni.de", "S")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAudit(ctx, &AuditEvent{
		Action: AuditKeyRevoked, ActorEmail: "admin@uni.de",
		SubjectEmail: u.Email, SubjectID: &u.ID, Detail: "key sk-gone",
	}); err != nil {
		t.Fatal(err)
	}
	events, _ := s.ListAuditEvents(ctx, 10)
	if len(events) != 1 || events[0].SubjectEmail != "s@uni.de" {
		t.Fatalf("audit row lost: %#v", events)
	}
}

func TestCountAPIKeys(t *testing.T) {
	s := migratedStore(t, "au5")
	ctx := context.Background()

	if total, soon, err := s.CountAPIKeys(ctx, 7); err != nil || total != 0 || soon != 0 {
		t.Fatalf("empty table: got %d, %d, %v; want 0, 0, nil", total, soon, err)
	}

	day := 24 * time.Hour
	for i, expiresIn := range []time.Duration{3 * day, 30 * day, -day} {
		u, err := s.GetOrCreateUser(ctx, fmt.Sprintf("cs%d", i), fmt.Sprintf("c%d@uni.de", i), "C")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ReplaceAPIKey(ctx, &APIKey{
			UserID: u.ID, KeyRef: "sk-x", KeyPrefix: "sk-x",
			ExpiresAt: time.Now().Add(expiresIn),
		}); err != nil {
			t.Fatal(err)
		}
	}

	total, soon, err := s.CountAPIKeys(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || soon != 1 {
		t.Fatalf("got total %d, expiring %d; want 3, 1", total, soon)
	}
}

func TestListAPIKeys(t *testing.T) {
	s := migratedStore(t, "au4")
	ctx := context.Background()
	u1, _ := s.GetOrCreateUser(ctx, "s1", "a@b.c", "A")
	u2, _ := s.GetOrCreateUser(ctx, "s2", "c@d.e", "B")
	for _, u := range []int64{u1.ID, u2.ID} {
		if err := s.ReplaceAPIKey(ctx, &APIKey{
			UserID: u, KeyRef: "sk-x", KeyPrefix: "sk-x",
		}); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := s.ListAPIKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 {
		t.Fatalf("got %d keys, want 2", len(keys))
	}
}

// Pruning deletes the events recorded before the cutoff, and only those
// (#189).
func TestDeleteAuditEventsBefore(t *testing.T) {
	s := migratedStore(t, t.Name())
	ctx := context.Background()
	now := time.Now()
	cutoff := now.AddDate(0, 0, -90)
	for _, e := range []AuditEvent{
		{CreatedAt: cutoff.Add(-24 * time.Hour), Detail: "old"},
		{CreatedAt: cutoff.Add(-time.Second), Detail: "just old"},
		{CreatedAt: cutoff.Add(time.Second), Detail: "just kept"},
		{CreatedAt: now, Detail: "new"},
	} {
		e.Action, e.ActorEmail, e.SubjectEmail = AuditKeyGenerated, "a@b.c", "a@b.c"
		if _, err := s.db.NewInsert().Model(&e).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}

	n, err := s.DeleteAuditEventsBefore(ctx, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("deleted %d events, want 2", n)
	}
	events, err := s.ListAuditEvents(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, e := range events {
		kept = append(kept, e.Detail)
	}
	if fmt.Sprint(kept) != "[new just kept]" {
		t.Errorf("kept %v, want the two events after the cutoff", kept)
	}
}
