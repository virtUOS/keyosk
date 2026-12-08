package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
	"github.com/virtuos/keyosk/internal/modelnotice"
)

// modelNoticeView is the model change notice on a page: a popup on the first
// page a user opens after a change to their profile's models, then a note in
// the corner for a while, whose Details button opens the popup again.
type modelNoticeView struct {
	Open bool   // show the popup on load
	Note bool   // show the corner note
	Text string // the admin's text in the page's language
	modelnotice.Lists
	Through int64 // the newest change ID listed; the seen form sends it
}

// modelNoticeFor is nil when there is nothing to show, and when anything
// fails, which it logs: the page is never refused over it.
//
// It covers the changes to the user's profile since the account was created,
// at most PopupWindow old. A retiring change is left out unless its model's
// mark is there and announced: an admin who took the mark back took the
// warning back, and one set again counts once it is announced again.
//
// The popup lists the changes the user has not seen yet. The note's Details
// lists again what the popup closed last listed.
func modelNoticeFor(ctx context.Context, store *database.Store, user *database.User,
	lang i18n.Lang, now time.Time) *modelNoticeView {
	if user == nil {
		return nil
	}
	var profileID int64
	if user.ProfileID != nil {
		profileID = *user.ProfileID
	} else {
		def, err := store.GetDefaultProfile(ctx)
		if err != nil {
			slog.Error("model notice: load default profile", "user", user.ID, "err", err)
			return nil
		}
		profileID = def.ID
	}

	after := now.Add(-modelnotice.PopupWindow)
	if user.CreatedAt.After(after) {
		after = user.CreatedAt
	}
	changes, err := store.RecentModelChanges(ctx, profileID, after)
	if err != nil {
		slog.Error("model notice: load changes", "user", user.ID, "err", err)
		return nil
	}
	if len(changes) == 0 {
		return nil
	}

	retiring := false
	for _, c := range changes {
		retiring = retiring || c.Kind == database.ModelChangeRetiring
	}
	if retiring {
		marks, err := store.ModelMarks(ctx)
		if err != nil {
			slog.Error("model notice: load marks", "user", user.ID, "err", err)
			return nil
		}
		marked := make(map[string]bool, len(marks))
		for _, m := range marks {
			marked[m.Model] = m.Announced
		}
		kept := make([]database.ModelChange, 0, len(changes))
		for _, c := range changes {
			if c.Kind != database.ModelChangeRetiring || marked[c.Model] {
				kept = append(kept, c)
			}
		}
		changes = kept
	}

	// The popup lists the changes the user has not seen. Once it is closed,
	// the note's Details shows what it listed: the changes after the seen
	// value before that, up to the seen value now.
	var unseen, shown []database.ModelChange
	for _, c := range changes {
		switch {
		case c.ID > user.NoticesSeenThrough:
			unseen = append(unseen, c)
		case c.ID > user.NoticesShownAfter:
			shown = append(shown, c)
		}
	}
	open := len(unseen) > 0
	listed := unseen
	if !open {
		if user.NoticeNoteUntil == nil || !user.NoticeNoteUntil.After(now) {
			return nil
		}
		listed = shown
	}
	lists := modelnotice.Summarize(listed)
	if lists.Empty() {
		return nil
	}
	var through int64
	for _, c := range listed {
		through = max(through, c.ID)
	}

	texts, err := modelnotice.LoadTexts(ctx, store)
	if err != nil {
		slog.Error("model notice: load texts", "user", user.ID, "err", err)
		return nil
	}
	return &modelNoticeView{Open: open, Note: !open, Text: texts.Text(lang), Lists: lists, Through: through}
}

// announcedRetiring is the set of models marked retiring whose mark the users
// have been told about, for the dashboard's badge. Within the grace after
// marking, an admin can still take a mistaken mark back before anyone sees it.
// Nil when the marks cannot be read, which it logs.
func announcedRetiring(ctx context.Context, store *database.Store) map[string]bool {
	marks, err := store.ModelMarks(ctx)
	if err != nil {
		slog.Error("dashboard: load model marks", "err", err)
		return nil
	}
	out := make(map[string]bool, len(marks))
	for _, m := range marks {
		if m.Announced {
			out[m.Model] = true
		}
	}
	return out
}

// safeNext is next when it is one of "/", "/account", "/about", "/privacy",
// "/admin", and "/" otherwise.
//
// The notice's forms send the page they are on, so the user comes back to it.
// Only the pages that show the notice are accepted: anything else, an address
// on another site above all, would make the form an open redirect.
func safeNext(next string) string {
	switch next {
	case "/", "/account", "/about", "/privacy", "/admin":
		return next
	}
	return "/"
}

// NoticeSeen handles POST /notices/seen, sent when the popup is closed in any
// way. Changes up to through no longer open it, and the corner note starts.
// A through the user makes up only affects their own popup.
func (u *UI) NoticeSeen(w http.ResponseWriter, r *http.Request) {
	su, err := u.requireSession(r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	through, err := strconv.ParseInt(r.FormValue("through"), 10, 64)
	if err != nil || through < 0 {
		http.Error(w, "invalid through", http.StatusBadRequest)
		return
	}
	if err := u.store.SetModelNoticeSeen(r.Context(), su.User.ID, through,
		time.Now().Add(modelnotice.NoteDuration)); err != nil {
		httpError(w, r, http.StatusInternalServerError, "Failed to save the notice", err)
		return
	}
	http.Redirect(w, r, safeNext(r.FormValue("next")), http.StatusSeeOther)
}

// NoticeDismiss handles POST /notices/dismiss, the corner note's close button.
func (u *UI) NoticeDismiss(w http.ResponseWriter, r *http.Request) {
	su, err := u.requireSession(r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	if err := u.store.DismissModelNoticeNote(r.Context(), su.User.ID, time.Now()); err != nil {
		httpError(w, r, http.StatusInternalServerError, "Failed to save the notice", err)
		return
	}
	http.Redirect(w, r, safeNext(r.FormValue("next")), http.StatusSeeOther)
}
