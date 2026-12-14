package handlers

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
)

// The audit tab says which events it shows: those within the retention, in
// the singular for one day, since older ones are gone for good, or all of
// them when every event is kept (#189).
func TestAuditTabStatesTheRetention(t *testing.T) {
	for _, tc := range []struct {
		days int
		note func(i18n.Lang) string
	}{
		{90, func(l i18n.Lang) string { return fmt.Sprintf(i18n.T(l, "admin.audit.note"), 90) }},
		{1, func(l i18n.Lang) string { return i18n.T(l, "admin.audit.note.one") }},
		{0, func(l i18n.Lang) string { return i18n.T(l, "admin.audit.note.all") }},
	} {
		t.Run(fmt.Sprint(tc.days), func(t *testing.T) {
			a, _, token, _ := newSyncTestAdmin(t, t.Name())
			a.cfg.AuditRetentionDays = tc.days
			body, lang := renderPanel(t, a, token)
			if want := tc.note(lang); !strings.Contains(body, want) {
				t.Errorf("panel does not say %q", want)
			}
		})
	}
}

// The audit tab shows every event up to the cap, and counts them in its
// heading like the other tables. Past the cap, the oldest events are left
// out and a last row says so. It is an empty-row, which the filter leaves
// visible, since while filtering is when the missing events matter (#189).
func TestAuditTabSaysWhenTheCapIsReached(t *testing.T) {
	for _, tc := range []struct {
		name   string
		events int
		capped bool
	}{
		{"below the cap", 2, false},
		{"at the cap", 3, false},
		{"past the cap", 4, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, store, token, _ := newSyncTestAdmin(t, t.Name())
			a.auditCap = 3
			ctx := context.Background()
			if existing, err := store.ListAuditEvents(ctx, 10); err != nil || len(existing) != 0 {
				t.Fatalf("audit log before the test = %d events, %v; want none", len(existing), err)
			}
			for i := range tc.events {
				if err := store.RecordAudit(ctx, &database.AuditEvent{
					Action: database.AuditKeyGenerated, ActorEmail: "a@uni.de",
					SubjectEmail: "s@uni.de", Detail: fmt.Sprintf("event-%d", i),
				}); err != nil {
					t.Fatal(err)
				}
			}

			body, lang := renderPanel(t, a, token)
			shown := min(tc.events, 3)
			count := fmt.Sprintf(`%s <span class="count">(%d)</span>`, i18n.T(lang, "admin.audit"), shown)
			if !strings.Contains(body, count) {
				t.Errorf("audit heading does not count %d events", shown)
			}
			if got := strings.Contains(body, "event-0"); got == tc.capped {
				t.Errorf("oldest event shown: %v, want %v", got, !tc.capped)
			}
			if got := strings.Contains(body, fmt.Sprintf("event-%d", tc.events-1)); !got {
				t.Error("newest event not shown")
			}
			row := fmt.Sprintf(`<tr class="empty-row audit-capped"><td colspan="5" class="text-faint" style="text-align:center">%s</td></tr>`,
				fmt.Sprintf(i18n.T(lang, "admin.audit.capped"), "3"))
			if got := strings.Contains(body, row); got != tc.capped {
				t.Errorf("cap row shown: %v, want %v", got, tc.capped)
			}
		})
	}
}
