package modelnotice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/keyprovider"
	"github.com/virtuos/keyosk/internal/metrics"
	"github.com/virtuos/keyosk/internal/notify"
)

// Job runs the detection and then the mails.
type Job struct {
	detector *Detector
	mailer   *Mailer
}

// NewJob returns a Job. With mail false the changes are still detected and
// shown, but no mail is sent for them.
func NewJob(store *database.Store, gateway keyprovider.ModelLister, n notify.Notifier, frontendURL string, mail bool) *Job {
	return &Job{
		detector: NewDetector(store, gateway),
		mailer:   NewMailer(store, n, frontendURL, mail),
	}
}

// Run detects, then mails. A failed detection still lets the mailer send
// what was confirmed earlier; both errors are returned, joined.
func (j *Job) Run(ctx context.Context) error {
	var errs []error
	if err := j.detector.Run(ctx); err != nil {
		errs = append(errs, fmt.Errorf("detect model changes: %w", err))
	}
	if err := j.mailer.Run(ctx); err != nil {
		errs = append(errs, fmt.Errorf("mail model changes: %w", err))
	}
	return errors.Join(errs...)
}

// Start runs Run at once and then every `every`, until ctx ends, reporting
// to the job metrics as notify.Reminder.Start does.
func (j *Job) Start(ctx context.Context, every time.Duration) {
	metrics.JobStarted(metrics.JobModelNotices, every)
	run := func() {
		err := j.Run(ctx)
		if ctx.Err() != nil {
			// Shutting down: a run cut short is neither an error nor a success.
			return
		}
		if err != nil {
			slog.Error("model change notices", "err", err)
			return
		}
		metrics.JobSucceeded(metrics.JobModelNotices)
	}
	run()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			run()
		case <-ctx.Done():
			return
		}
	}
}
