package modelnotice

import (
	"context"
	"errors"
	"testing"

	"github.com/virtuos/keyosk/internal/keyprovider"
)

func TestJobMailsAfterAFailedDetection(t *testing.T) {
	e := mailSetup(t, "job_mails", "ann")
	e.record(t, "m1")
	boom := errors.New("boom")
	gw := &keyprovider.Fake{AvailableModels: []string{"a"}, ModelsErr: boom}
	j := NewJob(e.s, gw, e.rec, "https://k", true)
	j.mailer.now = e.m.now

	if err := j.Run(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap boom", err)
	}
	if got := e.rec.count(); got != 1 {
		t.Errorf("mails sent = %d, want 1", got)
	}
}
