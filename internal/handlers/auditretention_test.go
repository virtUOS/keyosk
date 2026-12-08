package handlers

import (
	"fmt"
	"strings"
	"testing"

	"github.com/virtuos/keyosk/internal/i18n"
)

// The audit tab says how long events are kept, since older ones are gone for
// good, and says nothing of the kind when every event is kept (#189).
func TestAuditTabStatesTheRetention(t *testing.T) {
	for _, days := range []int{90, 0} {
		t.Run(fmt.Sprint(days), func(t *testing.T) {
			a, _, token, _ := newSyncTestAdmin(t, t.Name())
			a.cfg.AuditRetentionDays = days
			body, lang := renderPanel(t, a, token)
			stated := fmt.Sprintf(i18n.T(lang, "admin.audit.retention"), 90)
			if got := strings.Contains(body, stated); got != (days > 0) {
				t.Errorf("panel states %q: %v, want %v", stated, got, days > 0)
			}
			if days == 0 && strings.Contains(body, fmt.Sprintf(i18n.T(lang, "admin.audit.retention"), 0)) {
				t.Error("panel says events older than 0 days are deleted")
			}
		})
	}
}
