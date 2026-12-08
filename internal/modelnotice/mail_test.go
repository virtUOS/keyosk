package modelnotice

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/notify"
)

type recorder struct {
	mu   sync.Mutex
	sent []notify.Message
	err  error
	fail int
}

func (r *recorder) Notify(_ context.Context, m notify.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	if r.fail > 0 {
		r.fail--
		return errors.New("relay down")
	}
	r.sent = append(r.sent, m)
	return nil
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sent)
}

type mailEnv struct {
	s    *database.Store
	rec  *recorder
	m    *Mailer
	prof int64
}

func mailSetup(t *testing.T, name string, users ...string) *mailEnv {
	t.Helper()
	_, s, _, _ := detectSetup(t, name)
	ctx := context.Background()
	def, err := s.GetDefaultProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		usr, err := s.GetOrCreateUser(ctx, "sub-"+u, u+"@x.y", u)
		if err != nil {
			t.Fatal(err)
		}
		k := &database.APIKey{UserID: usr.ID, KeyRef: "sk-" + u, KeyPrefix: "sk-" + u, ExpiresAt: t0.Add(24 * time.Hour)}
		if err := s.ReplaceAPIKey(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	rec := &recorder{}
	m := NewMailer(s, rec, "https://k", true)
	m.now = func() time.Time { return t0 }
	return &mailEnv{s: s, rec: rec, m: m, prof: def.ID}
}

func (e *mailEnv) record(t *testing.T, models ...string) {
	t.Helper()
	var cs []database.ModelChange
	for _, m := range models {
		cs = append(cs, database.ModelChange{ProfileID: e.prof, Model: m, Kind: database.ModelChangeAdded, CreatedAt: t0})
	}
	if err := e.s.RecordModelChanges(context.Background(), cs); err != nil {
		t.Fatal(err)
	}
}

func (e *mailEnv) run(t *testing.T) {
	t.Helper()
	if err := e.m.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestMailerOneMailPerUser(t *testing.T) {
	e := mailSetup(t, "mail1", "ann", "bob")
	e.record(t, "a", "b", "c")
	e.run(t)
	if e.rec.count() != 2 {
		t.Fatalf("sent %d, want 2", e.rec.count())
	}
	for _, m := range e.rec.sent {
		if !strings.Contains(m.Body, "Neu: a, b, c") {
			t.Errorf("mail lacks all models: %q", m.Body)
		}
	}
	if len(changes(t, e.s)) != 0 {
		t.Error("changes not marked mailed")
	}
	e.run(t)
	if e.rec.count() != 2 {
		t.Errorf("second run sent more: %d", e.rec.count())
	}
}

// A held mail is put off, not dropped: its changes stay unmailed, and once
// the change it waited for is confirmed they go out together with it.
func TestMailerHoldsForAChangeAboutToConfirm(t *testing.T) {
	ctx := context.Background()
	confirmed := func(models ...string) func(int64) database.ModelWatch {
		return func(p int64) database.ModelWatch {
			return database.ModelWatch{ProfileID: p, Confirmed: models}
		}
	}
	for _, tc := range []struct {
		name     string
		watch    func(prof int64) database.ModelWatch
		mark     bool
		markAt   time.Duration
		announce bool // the mark was announced already
		wantOut  bool
		// For a held mail, what the detection writes when the change it waits
		// for confirms; the next run then mails both.
		release  func(prof int64) database.ModelDetection
		wantNext string
	}{
		{name: "pending soon", watch: func(p int64) database.ModelWatch {
			return database.ModelWatch{ProfileID: p, Pending: []database.ModelPending{{Model: "x", Kind: database.ModelChangeAdded, ConfirmAt: t0.Add(30 * time.Minute)}}}
		}, release: func(p int64) database.ModelDetection {
			return database.ModelDetection{
				Watches: []database.ModelWatch{{ProfileID: p, Confirmed: []string{"x"}}},
				Changes: []database.ModelChange{{ProfileID: p, Model: "x", Kind: database.ModelChangeAdded, CreatedAt: t0.Add(30 * time.Minute)}},
			}
		}, wantNext: "Neu: a, x"},
		{name: "pending later", watch: func(p int64) database.ModelWatch {
			return database.ModelWatch{ProfileID: p, Pending: []database.ModelPending{{Model: "x", Kind: database.ModelChangeAdded, ConfirmAt: t0.Add(2 * time.Hour)}}}
		}, wantOut: true},
		{name: "mark grace ending soon", watch: confirmed("x"), mark: true, markAt: -15 * time.Minute,
			release: func(p int64) database.ModelDetection {
				return database.ModelDetection{
					Announced: []string{"x"},
					Changes:   []database.ModelChange{{ProfileID: p, Model: "x", Kind: database.ModelChangeRetiring, CreatedAt: t0.Add(45 * time.Minute)}},
				}
			}, wantNext: "Bald nicht mehr verfügbar: x\nNeu: a"},
		// An announced mark has nothing more to come.
		{name: "mark announced", watch: confirmed("x"), mark: true, markAt: -15 * time.Minute, announce: true, wantOut: true},
		// A mark on a model the profile does not have is no change of its own.
		{name: "mark on another model", watch: confirmed("y"), mark: true, markAt: -15 * time.Minute, wantOut: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := mailSetup(t, "hold"+strings.ReplaceAll(tc.name, " ", ""), "ann")
			e.record(t, "a")
			w := tc.watch(e.prof)
			if w.Confirmed == nil {
				w.Confirmed = []string{}
			}
			if err := e.s.ApplyModelDetection(ctx, database.ModelDetection{Watches: []database.ModelWatch{w}}); err != nil {
				t.Fatal(err)
			}
			if tc.mark {
				if _, err := e.s.MarkModelRetiring(ctx, "x", "admin", t0.Add(tc.markAt)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.announce {
				if err := e.s.ApplyModelDetection(ctx, database.ModelDetection{Announced: []string{"x"}}); err != nil {
					t.Fatal(err)
				}
			}
			e.run(t)
			if got := e.rec.count() == 1; got != tc.wantOut {
				t.Fatalf("mail out = %v, want %v", got, tc.wantOut)
			}
			if tc.wantOut {
				return
			}

			if c := changes(t, e.s); len(c) != 1 || c[0].Model != "a" {
				t.Fatalf("unmailed after a held run = %+v, want a still waiting", c)
			}
			if err := e.s.ApplyModelDetection(ctx, tc.release(e.prof)); err != nil {
				t.Fatal(err)
			}
			e.m.now = func() time.Time { return t0.Add(time.Hour) }
			e.run(t)
			if e.rec.count() != 1 {
				t.Fatalf("sent %d once released, want 1", e.rec.count())
			}
			if !strings.Contains(e.rec.sent[0].Body, tc.wantNext) {
				t.Errorf("mail lacks %q:\n%s", tc.wantNext, e.rec.sent[0].Body)
			}
			if c := changes(t, e.s); len(c) != 0 {
				t.Errorf("unmailed after the release = %+v, want none", c)
			}
		})
	}
}

// Changes nobody gets a mail for are settled all the same, so they are not
// looked at again on every run.
func TestMailerSettlesChangesWithoutRecipients(t *testing.T) {
	e := mailSetup(t, "mail_nobody")
	e.record(t, "a")
	e.run(t)
	if e.rec.count() != 0 {
		t.Errorf("sent %d, want none", e.rec.count())
	}
	if c := changes(t, e.s); len(c) != 0 {
		t.Errorf("unmailed = %+v, want none", c)
	}
}

func TestMailerRetriesOnlyTheFailed(t *testing.T) {
	e := mailSetup(t, "mail3", "ann", "bob")
	e.rec.fail = 1
	e.record(t, "a")
	e.run(t)
	if e.rec.count() != 1 || len(changes(t, e.s)) != 1 {
		t.Fatalf("sent %d, unmailed %d", e.rec.count(), len(changes(t, e.s)))
	}
	first := e.rec.sent[0].To
	e.run(t)
	if e.rec.count() != 2 || e.rec.sent[1].To == first {
		t.Errorf("retry went to %v", e.rec.sent)
	}
	if len(changes(t, e.s)) != 0 {
		t.Error("not marked mailed after retry")
	}
}

func TestMailerRecordsRejected(t *testing.T) {
	e := mailSetup(t, "mail4", "ann")
	e.rec.err = fmt.Errorf("%w: 550 5.1.1", notify.ErrRejected)
	e.record(t, "a")
	e.run(t)
	if e.rec.count() != 0 || len(changes(t, e.s)) != 0 {
		t.Errorf("sent %d, unmailed %d", e.rec.count(), len(changes(t, e.s)))
	}
	e.rec.err = nil
	e.run(t)
	if e.rec.count() != 0 {
		t.Error("rejected mail retried")
	}
}

func TestMailerDisabled(t *testing.T) {
	e := mailSetup(t, "mail5", "ann")
	e.m.enabled = false
	e.record(t, "a")
	e.run(t)
	if e.rec.count() != 0 || len(changes(t, e.s)) != 0 {
		t.Errorf("sent %d, unmailed %d", e.rec.count(), len(changes(t, e.s)))
	}
	e.m.enabled = true
	e.run(t)
	if e.rec.count() != 0 {
		t.Error("mail sent after enabling")
	}
}

func TestMailerUsesSavedTexts(t *testing.T) {
	e := mailSetup(t, "mail6", "ann")
	if err := e.s.SaveSettings(context.Background(), map[string]string{SettingSubjectEN: "Model news", SettingTextDE: "  "}, "admin", t0); err != nil {
		t.Fatal(err)
	}
	e.record(t, "a")
	e.run(t)
	if e.rec.count() != 1 {
		t.Fatal("no mail")
	}
	if got := e.rec.sent[0].Subject; got != "Änderungen bei den KI-Modellen / Model news" {
		t.Errorf("Subject = %q", got)
	}
	if !strings.Contains(e.rec.sent[0].Body, DefaultTexts.TextDE) {
		t.Error("blank saved text did not fall back to the default")
	}
}
