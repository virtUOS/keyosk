package modelnotice

import (
	"slices"
	"sort"
	"time"

	"github.com/virtuos/keyosk/internal/database"
)

// Effective is the profile's effective model list, sorted and without
// duplicates: its picked models that the gateway lists, or the whole gateway
// list when none are picked.
func Effective(p database.Profile, gateway []string) []string {
	listed := make(map[string]bool, len(gateway))
	for _, m := range gateway {
		listed[m] = true
	}
	out := []string{}
	if len(p.Models) == 0 {
		for m := range listed {
			out = append(out, m)
		}
	} else {
		seen := map[string]bool{}
		for _, m := range p.Models {
			if listed[m] && !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	slices.Sort(out)
	return out
}

func wait(p database.ModelPending, onGateway map[string]bool) time.Duration {
	switch {
	case p.Kind == database.ModelChangeAdded, p.Marked, onGateway[p.Model]:
		return ShortWait
	default:
		return LongWait
	}
}

// Step advances one profile's state. prev nil means the profile has no state
// yet: the result is a baseline, with effective as confirmed and no changes.
// It does not change prev. It never reports retiring changes; those come from
// the marks.
func Step(prev *database.ModelWatch, profileID int64, effective []string,
	onGateway, marked map[string]bool, now time.Time) (database.ModelWatch, []database.ModelChange) {
	eff := make(map[string]bool, len(effective))
	for _, m := range effective {
		eff[m] = true
	}
	if prev == nil {
		confirmed := make([]string, 0, len(eff))
		for m := range eff {
			confirmed = append(confirmed, m)
		}
		slices.Sort(confirmed)
		return database.ModelWatch{ProfileID: profileID, Confirmed: confirmed,
			Pending: []database.ModelPending{}, UpdatedAt: now}, nil
	}

	confirmed := make(map[string]bool, len(prev.Confirmed))
	for _, m := range prev.Confirmed {
		confirmed[m] = true
	}

	// Keep the entries whose condition still holds.
	pending := map[string]database.ModelPending{}
	for _, p := range prev.Pending {
		if (p.Kind == database.ModelChangeAdded && eff[p.Model] && !confirmed[p.Model]) ||
			(p.Kind == database.ModelChangeRemoved && confirmed[p.Model] && !eff[p.Model]) {
			pending[p.Model] = p
		}
	}
	// Start entries for new differences.
	for m := range eff {
		if _, ok := pending[m]; !ok && !confirmed[m] {
			pending[m] = database.ModelPending{Model: m, Kind: database.ModelChangeAdded, Since: now}
		}
	}
	for m := range confirmed {
		if _, ok := pending[m]; !ok && !eff[m] {
			pending[m] = database.ModelPending{Model: m, Kind: database.ModelChangeRemoved, Since: now}
		}
	}

	models := make([]string, 0, len(pending))
	for m := range pending {
		models = append(models, m)
	}
	sort.Strings(models)

	remaining := []database.ModelPending{}
	changes := []database.ModelChange{}
	for _, m := range models {
		p := pending[m]
		p.Marked = p.Marked || marked[m]
		p.ConfirmAt = p.Since.Add(wait(p, onGateway))
		if now.Before(p.ConfirmAt) {
			remaining = append(remaining, p)
			continue
		}
		changes = append(changes, database.ModelChange{ProfileID: profileID, Model: m, Kind: p.Kind, CreatedAt: now})
		if p.Kind == database.ModelChangeAdded {
			confirmed[m] = true
		} else {
			delete(confirmed, m)
		}
	}

	out := make([]string, 0, len(confirmed))
	for m := range confirmed {
		out = append(out, m)
	}
	slices.Sort(out)
	return database.ModelWatch{ProfileID: profileID, Confirmed: out, Pending: remaining, UpdatedAt: now}, changes
}
