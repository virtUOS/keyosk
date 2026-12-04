package handlers

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
	"github.com/virtuos/keyosk/internal/modelnotice"
)

const (
	noticeSubjectMax = 200
	noticeTextMax    = 4000
	modelTimeLayout  = "2006-01-02 15:04"
)

// modelRow is one line of the Models tab.
type modelRow struct {
	Name      string
	Profiles  []string // names of the profiles whose effective list has it
	Marked    bool
	MarkedAt  string // "2006-01-02 15:04", server zone
	MarkedBy  string
	Announced bool // the mark has been announced to the users
	Pending   string
	OnGateway bool
}

// modelRows lists the gateway's models, those still pending in a watch and
// those marked, sorted by name.
func modelRows(gateway []string, profiles []database.Profile, watches map[int64]database.ModelWatch,
	marks []database.ModelMark, lang i18n.Lang) []modelRow {
	rows := map[string]*modelRow{}
	row := func(name string) *modelRow {
		r := rows[name]
		if r == nil {
			r = &modelRow{Name: name}
			rows[name] = r
		}
		return r
	}
	for _, m := range gateway {
		row(m).OnGateway = true
	}
	for _, p := range profiles {
		for _, m := range modelnotice.Effective(p, gateway) {
			r := row(m)
			r.Profiles = append(r.Profiles, p.Name)
		}
	}
	for _, mk := range marks {
		r := row(mk.Model)
		r.Marked = true
		r.MarkedAt = mk.MarkedAt.Format(modelTimeLayout)
		r.MarkedBy = mk.MarkedBy
		r.Announced = mk.Announced
	}
	ids := make([]int64, 0, len(watches))
	for id := range watches {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		for _, pe := range watches[id].Pending {
			key := "admin.models.pending.removed"
			if pe.Kind == database.ModelChangeAdded {
				key = "admin.models.pending.added"
			}
			text := fmt.Sprintf(i18n.T(lang, key), pe.Since.Format(modelTimeLayout), pe.ConfirmAt.Format(modelTimeLayout))
			r := row(pe.Model)
			if r.Pending == "" {
				r.Pending = text
			} else if !strings.Contains(r.Pending, text) {
				r.Pending += "; " + text
			}
		}
	}
	out := make([]modelRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// modelsTab loads what the Models tab shows. A failure leaves that part
// empty: the rest of the panel is worth more than a complete tab.
func (a *Admin) modelsTab(ctx context.Context, gateway []string, profiles []database.Profile, lang i18n.Lang) ([]modelRow, modelnotice.Texts) {
	watches, err := a.store.ModelWatches(ctx)
	if err != nil {
		slog.Error("list model watches", "err", err)
	}
	marks, err := a.store.ModelMarks(ctx)
	if err != nil {
		slog.Error("list model marks", "err", err)
	}
	texts, err := modelnotice.LoadTexts(ctx, a.store)
	if err != nil {
		slog.Error("load notice texts", "err", err)
		texts = modelnotice.DefaultTexts
	}
	return modelRows(gateway, profiles, watches, marks, lang), texts
}

func modelsRedirect(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/admin?flash="+url.QueryEscape(msg)+"#models", http.StatusFound)
}

// SetModelRetiring handles POST /admin/models/retiring. The model's name
// travels in the form, not the path: real names hold slashes.
func (a *Admin) SetModelRetiring(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	model := strings.TrimSpace(r.PostFormValue("model"))
	retiring := r.PostFormValue("retiring")
	if model == "" || (retiring != "0" && retiring != "1") {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	if retiring == "0" {
		// Any name can be unmarked, so a mark can be lifted while the
		// gateway cannot be reached.
		removed, err := a.store.UnmarkModelRetiring(r.Context(), model)
		if err != nil {
			slog.Error("unmark model retiring", "model", model, "err", err)
			modelsRedirect(w, r, "Failed to update model")
			return
		}
		if removed {
			a.audit(r, database.AuditModelRetiringUndone, model, nil, "")
		}
		modelsRedirect(w, r, "No longer marked as retiring")
		return
	}

	mctx, cancel := context.WithTimeout(r.Context(), a.upstreamTimeout)
	defer cancel()
	listed := false
	for _, m := range a.models.Models(mctx) {
		if m == model {
			listed = true
			break
		}
	}
	if !listed {
		modelsRedirect(w, r, "Model not found")
		return
	}
	marked, err := a.store.MarkModelRetiring(r.Context(), model, a.actorEmail(r), time.Now())
	if err != nil {
		slog.Error("mark model retiring", "model", model, "err", err)
		modelsRedirect(w, r, "Failed to update model")
		return
	}
	if marked {
		a.audit(r, database.AuditModelRetiring, model, nil, "")
	}
	modelsRedirect(w, r, "Marked as retiring")
}

// SaveNoticeTexts handles POST /admin/notices/texts.
func (a *Admin) SaveNoticeTexts(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	fields := []struct {
		field, setting string
		subject        bool
	}{
		{"subject_de", modelnotice.SettingSubjectDE, true},
		{"subject_en", modelnotice.SettingSubjectEN, true},
		{"text_de", modelnotice.SettingTextDE, false},
		{"text_en", modelnotice.SettingTextEN, false},
	}
	values := make(map[string]string, len(fields))
	for _, f := range fields {
		v := strings.TrimSpace(r.PostFormValue(f.field))
		n := utf8.RuneCountInString(v)
		switch {
		case n == 0:
			modelsRedirect(w, r, "Invalid "+f.field+": must not be empty")
			return
		case f.subject && n > noticeSubjectMax:
			modelsRedirect(w, r, fmt.Sprintf("Invalid %s: at most %d characters", f.field, noticeSubjectMax))
			return
		case f.subject && strings.ContainsAny(v, "\r\n"):
			modelsRedirect(w, r, "Invalid "+f.field+": must be one line")
			return
		case !f.subject && n > noticeTextMax:
			modelsRedirect(w, r, fmt.Sprintf("Invalid %s: at most %d characters", f.field, noticeTextMax))
			return
		}
		values[f.setting] = v
	}
	if err := a.store.SaveSettings(r.Context(), values, a.actorEmail(r), time.Now()); err != nil {
		slog.Error("save notice texts", "err", err)
		modelsRedirect(w, r, "Failed to save notice wording")
		return
	}
	a.audit(r, database.AuditNoticeTextsSaved, "", nil, "")
	modelsRedirect(w, r, "Notice wording saved")
}
