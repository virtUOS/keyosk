package config

import (
	"strings"
	"testing"
)

func TestModelChangeMailSetting(t *testing.T) {
	t.Run("unset is on", func(t *testing.T) {
		setRequiredEnv(t)
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.ModelChangeMail {
			t.Error("ModelChangeMail = false, want true by default")
		}
	})
	t.Run("false", func(t *testing.T) {
		setRequiredEnv(t)
		t.Setenv("MODEL_CHANGE_MAIL", "false")
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ModelChangeMail {
			t.Error("ModelChangeMail = true, want false")
		}
	})
	t.Run("not a boolean", func(t *testing.T) {
		setRequiredEnv(t)
		t.Setenv("MODEL_CHANGE_MAIL", "maybe")
		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), "MODEL_CHANGE_MAIL") {
			t.Errorf("err = %v, want one naming MODEL_CHANGE_MAIL", err)
		}
	})
}
