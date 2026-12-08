package modelnotice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/keyprovider"
)

// Detector finds the changes in what profiles can use.
type Detector struct {
	store   *database.Store
	gateway keyprovider.ModelLister
	now     func() time.Time // time.Now; tests replace it
}

// NewDetector returns a Detector reading the gateway's model list.
func NewDetector(store *database.Store, gateway keyprovider.ModelLister) *Detector {
	return &Detector{store: store, gateway: gateway, now: time.Now}
}

// ErrNoModels is returned when the gateway lists no models. Like a failed
// call, it skips the run: an outage or a gateway still starting must never
// look like every model being removed.
var ErrNoModels = errors.New("the gateway lists no models")

// Run compares every profile's effective list with what was confirmed, and
// writes the result in one ApplyModelDetection.
func (d *Detector) Run(ctx context.Context) error {
	gateway, err := d.gateway.ListModels(ctx)
	if err != nil {
		return fmt.Errorf("list models: %w", err)
	}
	if len(gateway) == 0 {
		return ErrNoModels
	}
	now := d.now()

	profiles, err := d.store.ListProfiles(ctx)
	if err != nil {
		return fmt.Errorf("list profiles: %w", err)
	}
	watches, err := d.store.ModelWatches(ctx)
	if err != nil {
		return fmt.Errorf("read model watches: %w", err)
	}
	marks, err := d.store.ModelMarks(ctx)
	if err != nil {
		return fmt.Errorf("read model marks: %w", err)
	}

	onGateway := make(map[string]bool, len(gateway))
	for _, m := range gateway {
		onGateway[m] = true
	}
	// Read before anything is cleared, so a marked model that leaves the
	// gateway in this run still has its removal marked.
	marked := make(map[string]bool, len(marks))
	for _, m := range marks {
		marked[m.Model] = true
	}

	var det database.ModelDetection
	effective := make(map[int64][]string, len(profiles))
	for _, p := range profiles {
		eff := Effective(p, gateway)
		effective[p.ID] = eff
		var prev *database.ModelWatch
		if w, ok := watches[p.ID]; ok {
			prev = &w
		}
		watch, changes := Step(prev, p.ID, eff, onGateway, marked, now)
		det.Watches = append(det.Watches, watch)
		det.Changes = append(det.Changes, changes...)
	}

	// The models whose removal from some profile is still waiting to be
	// confirmed, after this run.
	removing := map[string]bool{}
	for _, w := range det.Watches {
		for _, p := range w.Pending {
			if p.Kind == database.ModelChangeRemoved {
				removing[p.Model] = true
			}
		}
	}

	for _, m := range marks {
		if !onGateway[m.Model] {
			// A model missing for a run or two may come back, so its mark
			// stays until its removal is confirmed, or goes at once if no
			// profile had it; a new model of the same name later then starts
			// out unmarked. It is not announced while the gateway lacks it.
			if !removing[m.Model] {
				det.Cleared = append(det.Cleared, m.Model)
			}
			continue
		}
		if !m.Announced && !now.Before(m.MarkedAt.Add(MarkGrace)) {
			for _, p := range profiles {
				if contains(effective[p.ID], m.Model) {
					det.Changes = append(det.Changes, database.ModelChange{
						ProfileID: p.ID,
						Model:     m.Model,
						Kind:      database.ModelChangeRetiring,
						CreatedAt: now,
					})
				}
			}
			det.Announced = append(det.Announced, m.Model)
		}
	}

	if err := d.store.ApplyModelDetection(ctx, det); err != nil {
		return fmt.Errorf("apply model detection: %w", err)
	}
	for _, m := range det.Cleared {
		slog.Info("model notice: cleared the retiring mark of a model gone from the gateway", "model", m)
	}
	return nil
}

func contains(list []string, m string) bool {
	for _, s := range list {
		if s == m {
			return true
		}
	}
	return false
}
