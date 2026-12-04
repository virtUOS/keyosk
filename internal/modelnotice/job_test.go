package modelnotice

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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

// jobAt is a Job whose detection and mails both read *now.
func jobAt(e *mailEnv, gw *keyprovider.Fake, mail bool, now *time.Time) *Job {
	j := NewJob(e.s, gw, e.rec, "https://k", mail)
	j.detector.now = func() time.Time { return *now }
	j.mailer.now = func() time.Time { return *now }
	return j
}

// With the mail off the job sends nothing, and settles the changes so that
// turning it on later does not mail them.
func TestJobWithoutMail(t *testing.T) {
	e := mailSetup(t, "job_nomail", "ann")
	e.record(t, "m1")
	now := t0
	j := jobAt(e, &keyprovider.Fake{AvailableModels: []string{"a"}}, false, &now)
	if err := j.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.rec.count(); got != 0 {
		t.Errorf("mails sent = %d, want none", got)
	}
	if c := changes(t, e.s); len(c) != 0 {
		t.Errorf("unmailed = %+v, want none", c)
	}
}

// A mark goes from the admin's click to one mail, an hour later, through the
// detection and the mailer as the server runs them.
func TestJobMailsAMarkAnHourLater(t *testing.T) {
	ctx := context.Background()
	e := mailSetup(t, "job_mark", "ann")
	now := t0.Add(-Interval)
	j := jobAt(e, &keyprovider.Fake{AvailableModels: []string{"a", "b"}}, true, &now)
	if err := j.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.MarkModelRetiring(ctx, "b", "admin", t0); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(MarkGrace)
	if err := j.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.rec.count(); got != 1 {
		t.Fatalf("mails sent = %d, want 1", got)
	}
	for _, want := range []string{"Bald nicht mehr verfügbar: b", "Going away soon: b"} {
		if !strings.Contains(e.rec.sent[0].Body, want) {
			t.Errorf("mail lacks %q:\n%s", want, e.rec.sent[0].Body)
		}
	}
}
