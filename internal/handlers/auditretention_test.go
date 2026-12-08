package handlers

import (
	"fmt"
	"strings"
	"testing"

	"github.com/virtuos/keyosk/internal/i18n"
)

// The audit tab says how long events are kept, since older ones are gone for
// good, in the singular for one day, and says nothing of the kind when every
// event is kept (#189).
func TestAuditTabStatesTheRetention(t *testing.T) {
	for _, tc := range []struct {
		days int
		key  string // "" when nothing is stated
	}{
		{90, "admin.audit.kept"},
		{1, "admin.audit.kept.one"},
		{0, ""},
	} {
		t.Run(fmt.Sprint(tc.days), func(t *testing.T) {
			a, _, token, _ := newSyncTestAdmin(t, t.Name())
			a.cfg.AuditRetentionDays = tc.days
			body, lang := renderPanel(t, a, token)
			for _, key := range []string{"admin.audit.kept", "admin.audit.kept.one"} {
				stated := fmt.Sprintf(i18n.T(lang, key), tc.days)
				if got := strings.Contains(body, stated); got != (key == tc.key) {
					t.Errorf("panel states %q: %v, want %v", stated, got, key == tc.key)
				}
			}
		})
	}
}
