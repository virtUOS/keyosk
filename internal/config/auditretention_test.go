package config

import "testing"

// The audit log keeps three months by default (#189).
func TestAuditRetentionDefault(t *testing.T) {
	setRequiredEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuditRetentionDays != 90 {
		t.Errorf("AuditRetentionDays = %d, want 90", cfg.AuditRetentionDays)
	}
}

// Zero is allowed and keeps every event.
func TestAuditRetentionIsRead(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{{"365", 365}, {"0", 0}, {"36500", 36500}} {
		t.Run(tc.value, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("AUDIT_LOG_RETENTION_DAYS", tc.value)
			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.AuditRetentionDays != tc.want {
				t.Errorf("AuditRetentionDays = %d, want %d", cfg.AuditRetentionDays, tc.want)
			}
		})
	}
}

func TestAuditRetentionRejectsNonsense(t *testing.T) {
	// 9223372036854775807 would overflow the cutoff into the future and
	// delete the whole log at the first prune.
	for _, value := range []string{"-1", "3 months", "90d", "36501", "9223372036854775807"} {
		t.Run(value, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("AUDIT_LOG_RETENTION_DAYS", value)
			if _, err := Load(); err == nil {
				t.Errorf("Load accepted AUDIT_LOG_RETENTION_DAYS=%s", value)
			}
		})
	}
}
