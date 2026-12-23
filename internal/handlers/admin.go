package handlers

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/virtuos/keyosk/internal/config"
	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
	"github.com/virtuos/keyosk/internal/keyprovider"
	"github.com/virtuos/keyosk/internal/litellm"
	"github.com/virtuos/keyosk/internal/metrics"
	"github.com/virtuos/keyosk/internal/session"
	"github.com/virtuos/keyosk/web"
)

type Admin struct {
	cfg      *config.Config
	store    *database.Store
	sessions *session.Manager
	keys     keyprovider.Provider
	models   *modelCache
	tmpl     *template.Template
	csrf     *session.CSRF
	sync     LimitSync
	// upstreamTimeout is how long the panel waits for the gateway's model list.
	upstreamTimeout time.Duration
}

// LimitSync is the background limit sync, as the admin pages use it: they
// start a run after a change, and report how far it has got.
type LimitSync interface {
	Kick()
	Status() (running bool, lastFinished time.Time)
}

// kickSync starts a limit sync run after a change that may affect what keys
// enforce. A run that finds nothing out of date costs one query, so handlers
// kick on every save rather than working out whether limits changed. They
// defer it, so a save that failed halfway still pushes the part that reached
// the database.
func (a *Admin) kickSync() {
	if a.sync != nil {
		a.sync.Kick()
	}
}

// formatPeriod renders a reset window as words, so the table reads
// "1.5M per day" rather than "1.5M 24h".
func formatPeriod(p string) string {
	switch p {
	case "1h":
		return "per hour"
	case "24h":
		return "per day"
	case "7d":
		return "per week"
	case "30d":
		return "per month"
	default:
		return p
	}
}

// parseAdminTemplate builds the admin template with its helper functions.
// Tests use it too, so a helper added here cannot be missed there.
func parseAdminTemplate() *template.Template {
	funcs := langFuncs()
	funcs["fmtPeriod"] = formatPeriod
	return template.Must(template.New("admin.html").
		Funcs(funcs).
		ParseFS(web.TemplateFS, "templates/admin.html", "templates/layout.html"))
}

func NewAdmin(cfg *config.Config, store *database.Store, sessions *session.Manager, keys keyprovider.Provider, csrf *session.CSRF, sync LimitSync) *Admin {
	tmpl := parseAdminTemplate()
	// Only some gateways can enumerate models; the form degrades to free text
	// when the provider cannot.
	lister, _ := keys.(keyprovider.ModelLister)
	return &Admin{cfg: cfg, store: store, sessions: sessions, keys: keys,
		models: newModelCache(lister), tmpl: tmpl, csrf: csrf, sync: sync, upstreamTimeout: pageUpstreamTimeout}
}

// actor is the admin performing the current request, or nil when the session
// has gone in the meantime, which is a race with logout.
func (a *Admin) actor(r *http.Request) *database.User {
	su, err := a.sessions.Get(r.Context(), a.sessions.TokenFromRequest(r))
	if err != nil || su == nil {
		return nil
	}
	return su.User
}

// actorEmail identifies the admin performing the current request, for audit.
func (a *Admin) actorEmail(r *http.Request) string {
	if u := a.actor(r); u != nil {
		return u.Email
	}
	return "unknown"
}

// audit records an event without failing the request if the write fails.
func (a *Admin) audit(r *http.Request, action, subjectEmail string, subjectID *int64, detail string) {
	if err := a.store.RecordAudit(r.Context(), &database.AuditEvent{
		Action:       action,
		ActorEmail:   a.actorEmail(r),
		SubjectEmail: subjectEmail,
		SubjectID:    subjectID,
		Detail:       detail,
	}); err != nil {
		slog.Error("record audit event", "action", action, "err", err)
	}
}

// RevokeUserKey handles POST /admin/users/{id}/key/revoke, deleting another
// user's key both upstream and locally.
func (a *Admin) RevokeUserKey(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid user id", http.StatusBadRequest)
		return
	}

	user, err := a.store.GetUserByID(r.Context(), userID)
	if err != nil {
		http.Redirect(w, r, "/admin?flash=User+not+found#users", http.StatusFound)
		return
	}

	key, err := a.store.GetAPIKeyByUser(r.Context(), userID)
	if err != nil {
		slog.Error("revoke: load key", "user_id", userID, "err", err)
		http.Redirect(w, r, "/admin?flash=Failed+to+load+key#users", http.StatusFound)
		return
	}
	if key == nil {
		http.Redirect(w, r, "/admin?flash=User+has+no+key#users", http.StatusFound)
		return
	}

	// Revoke upstream first: if that fails the key is still live, so the local
	// row must stay to keep it revocable.
	r, cancel := detach(r)
	defer cancel()
	if err := a.keys.DeleteKey(r.Context(), key.KeyRef); err != nil {
		slog.Error("revoke: delete upstream key", "key_prefix", key.KeyPrefix, "err", err)
		metrics.KeyOperations.WithLabelValues("revoke", "provider_error").Inc()
		http.Redirect(w, r, "/admin?flash=Failed+to+revoke+key+upstream#users", http.StatusFound)
		return
	}
	// The key is revoked either way, so record that even if the row stays.
	storeErr := a.store.DeleteAPIKey(r.Context(), key.ID)
	a.audit(r, database.AuditKeyRevoked, user.Email, &userID, "key "+key.KeyPrefix+recordNote(storeErr))
	if storeErr != nil {
		// Revoking again removes the row: the gateway reports a key that is
		// already gone as deleted.
		slog.Error("revoke: delete local key row", "key_id", key.ID, "err", storeErr)
		metrics.KeyOperations.WithLabelValues("revoke", "store_error").Inc()
		msg := "Key revoked, but Keyosk could not update its records. Revoke it again to remove it from the list."
		http.Redirect(w, r, "/admin?flash="+url.QueryEscape(msg)+"#users", http.StatusFound)
		return
	}

	metrics.KeyOperations.WithLabelValues("revoke", "success").Inc()
	http.Redirect(w, r, "/admin?flash=Key+revoked#users", http.StatusFound)
}

// Middleware checks that the current session belongs to an admin user.
func (a *Admin) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := a.sessions.TokenFromRequest(r)
		if token == "" {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		su, err := a.sessions.Get(r.Context(), token)
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		// The flag on the account is the only thing that opens the panel. The
		// session loads the account on every request, so a removal takes
		// effect on the person's next click rather than their next login.
		if !su.User.IsAdmin {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type userRow struct {
	database.User
	ProfileIDVal int64 // 0 if no profile assigned
	KeyPrefix    string
	KeyExpires   string
	KeyExpired   bool
	HasKey       bool
	// KeyMissingSince is the date, as YYYY-MM-DD, the gateway was first found
	// not to have the key, empty for a key it has.
	KeyMissingSince string
	// ExpiresAt is the deadline as YYYY-MM-DD for the date input, empty when
	// the assignment is permanent.
	ExpiresAt      string
	AfterExpiryID  int64 // 0 means the default profile
	RevokeAtExpiry bool
}

type adminData struct {
	Lang     i18n.Lang
	Theme    Theme
	Path     string
	TitleKey string
	// User, IsAdmin and PrivacyNotice feed the shared header and footer.
	// IsAdmin is always true here, since the route is gated on it.
	User            *database.User
	IsAdmin         bool
	PrivacyNotice   bool
	AvailableModels []string
	// DefaultKeyDays is the server-wide expiry a profile falls back to, shown
	// so "default" in the table is a number rather than a mystery.
	DefaultKeyDays int
	Profiles       []database.Profile
	// AssignedUsers counts the users on each profile by its ID, without those
	// who only follow the default. Deleting a profile that has some asks where
	// to move them.
	AssignedUsers map[int64]int
	Users         []userRow
	Audit         []database.AuditEvent
	Flash         string
	CSRFToken     string
	// BudgetUnit labels quota amounts
	BudgetUnit string
	// Admins are the rows of the Admins tab, and Candidates the accounts its
	// promotion form offers: everyone who has logged in and is not an admin.
	Admins     []adminRow
	Candidates []database.User
	// AdminGroup is the IdP group whose members are admins, when the login
	// system decides. The tab then only lists who held the panel at their
	// last login, with nothing to grant or remove.
	AdminGroup string
	// LimitSync is the card saying whether keys carry their profiles'
	// limits yet.
	LimitSync limitSyncView
}

// Panel renders the admin page with profile and user lists.
func (a *Admin) Panel(w http.ResponseWriter, r *http.Request) {
	profiles, err := a.store.ListProfiles(r.Context())
	if err != nil {
		http.Error(w, "Failed to load profiles", http.StatusInternalServerError)
		return
	}
	rawUsers, err := a.store.ListUsers(r.Context())
	if err != nil {
		slog.Error("list users", "err", err)
		http.Error(w, "Failed to load users", http.StatusInternalServerError)
		return
	}
	// One query for all keys rather than one per user.
	keys, err := a.store.ListAPIKeys(r.Context())
	if err != nil {
		slog.Error("list api keys", "err", err)
	}
	keyByUser := make(map[int64]database.APIKey, len(keys))
	for _, k := range keys {
		keyByUser[k.UserID] = k
	}

	assigned := make(map[int64]int, len(profiles))
	users := make([]userRow, len(rawUsers))
	for i, u := range rawUsers {
		row := userRow{User: u}
		if u.ProfileID != nil {
			row.ProfileIDVal = *u.ProfileID
			assigned[*u.ProfileID]++
		}
		if u.ProfileExpiresAt != nil {
			row.ExpiresAt = u.ProfileExpiresAt.Format("2006-01-02")
		}
		if u.ProfileAfterExpiry != nil {
			row.AfterExpiryID = *u.ProfileAfterExpiry
		}
		row.RevokeAtExpiry = u.RevokeKeyAtExpiry
		if k, ok := keyByUser[u.ID]; ok {
			row.HasKey = true
			row.KeyPrefix = k.KeyPrefix
			row.KeyExpires = k.ExpiresAt.Format("2006-01-02")
			row.KeyExpired = time.Now().After(k.ExpiresAt)
			if k.MissingSince != nil {
				row.KeyMissingSince = k.MissingSince.Format("2006-01-02")
			}
		}
		users[i] = row
	}

	audit, err := a.store.ListAuditEvents(r.Context(), 500)
	if err != nil {
		slog.Error("list audit events", "err", err)
	}
	admins, err := a.store.ListAdmins(r.Context())
	if err != nil {
		slog.Error("list admins", "err", err)
	}
	flash := r.URL.Query().Get("flash")
	// The gate in front of this route has already loaded the session, so a
	// failure here is a race with logout; the page still renders, without
	// the account menu.
	user := a.actor(r)
	var actorID int64
	if user != nil {
		actorID = user.ID
	}
	lang := i18n.FromRequest(r)
	// The model list comes from the gateway: on a hung one the form comes back
	// at the deadline with the last good list rather than after the client's
	// timeout.
	mctx, cancel := context.WithTimeout(r.Context(), a.upstreamTimeout)
	defer cancel()
	if err := a.tmpl.Execute(w, adminData{
		Lang:            lang,
		Theme:           ThemeFromRequest(r),
		Path:            r.URL.Path,
		TitleKey:        "admin.title",
		User:            user,
		IsAdmin:         true,
		PrivacyNotice:   hasPrivacyNotice(a.cfg),
		AvailableModels: a.models.Models(mctx),
		DefaultKeyDays:  a.cfg.KeyDurationDays,
		Profiles:        profiles,
		AssignedUsers:   assigned,
		Users:           users,
		Audit:           audit,
		Flash:           flash,
		CSRFToken:       a.csrf.Token(w, r),
		BudgetUnit:      a.cfg.BudgetUnit,
		Admins:          adminRows(admins, actorID),
		Candidates:      adminCandidates(rawUsers),
		AdminGroup:      a.cfg.AdminGroup,
		LimitSync:       a.limitSyncStatus(r.Context(), lang),
	}); err != nil {
		slog.Error("admin template", "err", err)
	}
}

// CreateProfile handles POST /admin/profiles.
func (a *Admin) CreateProfile(w http.ResponseWriter, r *http.Request) {
	defer a.kickSync()

	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	p, quotas, err := profileFromForm(r)
	if p.Name == "" {
		http.Redirect(w, r, "/admin?flash=Name+is+required", http.StatusFound)
		return
	}
	if err != nil {
		http.Redirect(w, r, "/admin?flash="+url.QueryEscape("Invalid quota window: "+err.Error()), http.StatusFound)
		return
	}

	demoted, err := a.store.CreateProfile(r.Context(), p, quotas)
	if err != nil {
		slog.Error("create profile", "err", err)
		http.Redirect(w, r, "/admin?flash=Failed+to+create+profile", http.StatusFound)
		return
	}
	a.audit(r, database.AuditProfileCreated, p.Name, nil, describeProfile(p, quotas))
	a.auditDemoted(r, demoted)
	http.Redirect(w, r, "/admin?flash=Profile+created", http.StatusFound)
}

// UpdateProfile handles POST /admin/profiles/{id}.
func (a *Admin) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	defer a.kickSync()

	// Profile IDs start at 1, so anything lower is a malformed URL, not a
	// profile that has gone.
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	p, quotas, err := profileFromForm(r)
	if p.Name == "" {
		http.Redirect(w, r, "/admin?flash=Name+is+required", http.StatusFound)
		return
	}
	if err != nil {
		http.Redirect(w, r, "/admin?flash="+url.QueryEscape("Invalid quota window: "+err.Error()), http.StatusFound)
		return
	}
	p.ID = id

	prev, demoted, err := a.store.UpdateProfile(r.Context(), p, quotas)
	if errors.Is(err, database.ErrDefaultProfile) {
		slog.Info("refused to un-default the default profile", "profile", id)
		http.Redirect(w, r, "/admin?flash=The+default+profile+must+stay+the+default.+Mark+another+profile+as+default+instead.", http.StatusFound)
		return
	} else if err != nil {
		slog.Error("update profile", "err", err)
		http.Redirect(w, r, "/admin?flash=Failed+to+update+profile", http.StatusFound)
		return
	}
	// A save that changed nothing is not worth a row. A rename shows in the
	// detail; the subject is the new name.
	if detail := diffProfile(prev, p, quotas); detail != "" {
		a.audit(r, database.AuditProfileUpdated, p.Name, nil, detail)
	}
	a.auditDemoted(r, demoted)
	http.Redirect(w, r, "/admin?flash=Profile+updated", http.StatusFound)
}

// auditDemoted records the profiles a save demoted from default. Every user
// without a profile of their own moved off their limits, so the change is
// worth a row of its own, not only the "now default" on the new one.
func (a *Admin) auditDemoted(r *http.Request, names []string) {
	for _, name := range names {
		a.audit(r, database.AuditProfileUpdated, name, nil, "no longer default")
	}
}

// DeleteProfile handles POST /admin/profiles/{id}/delete.
//
// move_to says where the users assigned to the profile go: a profile's id, or
// 0 to follow the default. Without it a profile that has users is refused.
func (a *Admin) DeleteProfile(w http.ResponseWriter, r *http.Request) {
	defer a.kickSync()

	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	moveTo := r.FormValue("move_to")
	var target *int64
	if moveTo != "" && moveTo != "0" {
		to, err := strconv.ParseInt(moveTo, 10, 64)
		if err != nil || to < 1 {
			http.Error(w, "invalid move_to", http.StatusBadRequest)
			return
		}
		target = &to
	}
	// Loaded first, since the audit row needs the name and what the profile
	// was once it is gone.
	prev, err := a.store.GetProfile(r.Context(), id)
	if err != nil {
		slog.Warn("delete profile: load for audit", "profile", id, "err", err)
	}
	var moved []database.User
	if moveTo == "" {
		err = a.store.DeleteProfile(r.Context(), id)
	} else {
		moved, err = a.store.DeleteProfileAndMoveUsers(r.Context(), id, target)
	}
	if errors.Is(err, database.ErrDefaultProfile) {
		slog.Info("refused to delete the default profile", "profile", id)
		http.Redirect(w, r, "/admin?flash=The+default+profile+cannot+be+deleted.+Mark+another+profile+as+default+first.", http.StatusFound)
		return
	} else if inUse := (*database.ProfileInUseError)(nil); errors.As(err, &inUse) {
		slog.Info("refused to delete an assigned profile", "profile", id, "users", inUse.Users)
		// The panel asks for a target when a profile has users, so this one got
		// its first after the page was loaded.
		msg := fmt.Sprintf("Profile is assigned to %d user(s). Delete it again to choose where to move them.", inUse.Users)
		http.Redirect(w, r, "/admin?flash="+url.QueryEscape(msg), http.StatusFound)
		return
	} else if errors.Is(err, database.ErrMoveTarget) {
		slog.Info("refused to move users to a missing profile", "profile", id, "target", moveTo)
		http.Redirect(w, r, "/admin?flash=The+profile+to+move+the+users+to+no+longer+exists.+Nothing+was+changed.", http.StatusFound)
		return
	} else if err != nil {
		slog.Error("delete profile", "err", err)
		http.Redirect(w, r, "/admin?flash=Failed+to+delete+profile", http.StatusFound)
		return
	}
	if prev != nil {
		a.audit(r, database.AuditProfileDeleted, prev.Name, nil, describeProfile(prev, prev.Quotas))
	}
	msg := "Profile deleted"
	if len(moved) > 0 {
		from := fmt.Sprintf("profile #%d", id)
		if prev != nil {
			from = prev.Name
		}
		name, shown := "default", "the default profile"
		if target != nil {
			name = "profile #" + moveTo
			if p, err := a.store.GetProfile(r.Context(), *target); err == nil {
				name = p.Name
			}
			shown = name
		}
		a.auditMoved(r, moved, from, name)
		msg = fmt.Sprintf("Profile deleted, %d user(s) moved to %s", len(moved), shown)
	}
	http.Redirect(w, r, "/admin?flash="+url.QueryEscape(msg), http.StatusFound)
}

// auditMoved records each user's new assignment, so that the log answers who
// changed one person's profile, not only that a profile was deleted.
func (a *Admin) auditMoved(r *http.Request, moved []database.User, from, to string) {
	for i := range moved {
		u := &moved[i]
		detail := to
		if u.ProfileExpiresAt != nil {
			detail += " until " + u.ProfileExpiresAt.Format("2006-01-02")
		}
		a.audit(r, database.AuditProfileSet, u.Email, &u.ID, detail+", moved from "+from)
	}
}

// SetUserProfile handles POST /admin/users/{id}/profile.
func (a *Admin) SetUserProfile(w http.ResponseWriter, r *http.Request) {
	defer a.kickSync()

	userID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid user id", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	var profileID *int64
	if v := r.FormValue("profile_id"); v != "" && v != "0" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err == nil {
			profileID = &id
		}
	}

	// An empty date means a permanent assignment. A date that will not parse is
	// refused outright rather than treated as empty: silently dropping it would
	// leave the admin believing a deadline was set.
	var expiresAt *time.Time
	if v := strings.TrimSpace(r.FormValue("expires_at")); v != "" {
		d, err := time.Parse("2006-01-02", v)
		if err != nil {
			http.Redirect(w, r, "/admin?flash=Enter+the+date+as+YYYY-MM-DD#users", http.StatusFound)
			return
		}
		// End of the chosen day, so "until 4 October" includes the 4th.
		d = d.Add(24*time.Hour - time.Second)
		expiresAt = &d
	}

	var afterExpiry *int64
	if v := r.FormValue("after_expiry"); v != "" && v != "0" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			afterExpiry = &id
		}
	}
	revokeKey := r.FormValue("revoke_at_expiry") != ""

	if err := a.store.SetUserProfileUntil(r.Context(), userID, profileID, expiresAt, afterExpiry, revokeKey); err != nil {
		slog.Error("set user profile", "err", err)
		http.Redirect(w, r, "/admin?flash=Failed+to+update+user+profile", http.StatusFound)
		return
	}

	detail := "cleared"
	if profileID != nil {
		if p, err := a.store.GetProfile(r.Context(), *profileID); err == nil {
			detail = p.Name
		}
	}
	if expiresAt != nil {
		detail += " until " + expiresAt.Format("2006-01-02")
	}
	subjectEmail := ""
	if u, err := a.store.GetUserByID(r.Context(), userID); err == nil {
		subjectEmail = u.Email
	}
	a.audit(r, database.AuditProfileSet, subjectEmail, &userID, detail)

	http.Redirect(w, r, "/admin?flash=User+profile+updated#users", http.StatusFound)
}

// GrantAdmin handles POST /admin/admins, giving an account the admin panel.
//
// The form names an account the portal has seen, never an address: rights are
// recorded against the person, so an address the IdP reassigns later carries
// nothing with it.
func (a *Admin) GrantAdmin(w http.ResponseWriter, r *http.Request) {
	if a.refuseWhenGroupManaged(w, r) {
		return
	}
	user, ok := a.accountFromForm(w, r)
	if !ok {
		return
	}
	if err := a.store.SetUserAdmin(r.Context(), user.ID, true); err != nil {
		slog.Error("grant admin", "user_id", user.ID, "err", err)
		http.Redirect(w, r, "/admin?flash=Failed+to+grant+admin#admins", http.StatusFound)
		return
	}
	a.audit(r, database.AuditAdminGranted, user.Email, &user.ID, "admin granted")
	http.Redirect(w, r, "/admin?flash=Admin+granted#admins", http.StatusFound)
}

// RevokeAdmin handles POST /admin/admins/revoke.
//
// An admin cannot remove their own rights. Every removal is then made by
// someone who stays, so the panel can never be left with nobody in charge by
// accident.
func (a *Admin) RevokeAdmin(w http.ResponseWriter, r *http.Request) {
	if a.refuseWhenGroupManaged(w, r) {
		return
	}
	user, ok := a.accountFromForm(w, r)
	if !ok {
		return
	}
	if actor := a.actor(r); actor != nil && actor.ID == user.ID {
		http.Redirect(w, r, "/admin?flash=You+cannot+remove+your+own+admin+rights#admins", http.StatusFound)
		return
	}
	if err := a.store.SetUserAdmin(r.Context(), user.ID, false); err != nil {
		slog.Error("revoke admin", "user_id", user.ID, "err", err)
		http.Redirect(w, r, "/admin?flash=Failed+to+revoke+admin#admins", http.StatusFound)
		return
	}
	a.audit(r, database.AuditAdminRevoked, user.Email, &user.ID, "admin revoked")
	http.Redirect(w, r, "/admin?flash=Admin+revoked#admins", http.StatusFound)
}

// refuseWhenGroupManaged turns a grant or removal away when the login system
// decides who is an admin. The next login would overwrite the flag anyway, so
// a change here would only look like it worked. The tab offers no such forms
// then; this catches a stale page or a hand-made request.
func (a *Admin) refuseWhenGroupManaged(w http.ResponseWriter, r *http.Request) bool {
	if !a.cfg.AdminFromGroups() {
		return false
	}
	http.Redirect(w, r, "/admin?flash=Admins+are+managed+in+the+login+system#admins", http.StatusFound)
	return true
}

// accountFromForm reads the account the Admins tab's forms name. A malformed
// id is a hand-made request and gets a 400; an id that names no account, from
// a form that outlived the account, sends the admin back with a notice. Either
// way nothing is changed or audited.
func (a *Admin) accountFromForm(w http.ResponseWriter, r *http.Request) (*database.User, bool) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return nil, false
	}
	id, err := strconv.ParseInt(r.FormValue("user_id"), 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "invalid user id", http.StatusBadRequest)
		return nil, false
	}
	user, err := a.store.GetUserByID(r.Context(), id)
	if err != nil {
		http.Redirect(w, r, "/admin?flash=That+account+is+not+known+to+Keyosk#admins", http.StatusFound)
		return nil, false
	}
	return user, true
}

// --- helpers ---

// profileFromForm reads the profile form that both the create and the edit
// handler receive. The profile is returned even when the quota windows do not
// parse, so a caller can check the name first. The ID is left for the caller.
func profileFromForm(r *http.Request) (*database.Profile, []database.ProfileQuota, error) {
	p := &database.Profile{
		Name:            strings.TrimSpace(r.FormValue("name")),
		Description:     strings.TrimSpace(r.FormValue("description")),
		Models:          selectedModels(r),
		IsDefault:       r.FormValue("is_default") == "on",
		TPMLimit:        parseOptionalInt64(r.FormValue("tpm_limit")),
		RPMLimit:        parseOptionalInt64(r.FormValue("rpm_limit")),
		KeyDurationDays: parseNonNegativeInt(r.FormValue("key_duration_days")),
	}
	quotas, err := parseQuotaWindows(r.Form)
	return p, quotas, err
}

// selectedModels reads the model checkboxes, falling back to the comma-
// separated text field when the picker was not rendered. An empty result means
// "all models", which is what the gateway understands from an empty list.
func selectedModels(r *http.Request) []string {
	if vals := r.Form["model"]; len(vals) > 0 {
		out := make([]string, 0, len(vals))
		for _, v := range vals {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	return parseModelsField(r.FormValue("models"))
}

func parseModelsField(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseOptionalInt64(s string) *int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil
	}
	return &v
}

// parseNonNegativeInt reads an optional whole number, treating blank, invalid
// and negative input as 0 ("not set").
func parseNonNegativeInt(s string) int {
	v := parseNonNegativeInt64(s)
	return int(v)
}

func parseNonNegativeInt64(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

// parseQuotaWindows reads the repeating quota rows the profile form posts.
//
// Rows are paired by position: quota_budget[i] with quota_period[i]. A blank
// amount is how an admin removes a window, so it is dropped rather than
// stored — a zero budget would read upstream as an allowance of nothing,
// blocking every request. Anything else that is not a positive number is a
// mistake and is rejected rather than silently dropped.
func parseQuotaWindows(form url.Values) ([]database.ProfileQuota, error) {
	amounts := form["quota_budget"]
	periods := form["quota_period"]

	out := make([]database.ProfileQuota, 0, len(amounts))
	seen := make(map[string]bool, len(amounts))

	for i, raw := range amounts {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		// A German-locale browser submits a decimal number as "0,10" from a
		// number input, and ParseFloat rejects that — the admin would see
		// "invalid quota window" for an amount they typed correctly.
		raw = strings.ReplaceAll(raw, ",", ".")
		amount, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) {
			return nil, errors.New("the amount is not a number")
		}
		if amount <= 0 {
			continue
		}
		period := ""
		if i < len(periods) {
			period = strings.TrimSpace(periods[i])
		}
		if !litellm.IsValidQuotaPeriod(period) || period == "" {
			return nil, errors.New("unknown period")
		}
		if seen[period] {
			return nil, fmt.Errorf("the %s window is set twice", periodName(period))
		}
		seen[period] = true
		out = append(out, database.ProfileQuota{Budget: amount, Period: period})
	}

	if err := checkWindowsBind(out); err != nil {
		return nil, err
	}
	return out, nil
}

// periodName names a period the way the form's period menu does, for the
// error an admin reads after saving.
func periodName(p string) string {
	switch p {
	case "1h":
		return "hourly"
	case "24h":
		return "daily"
	case "7d":
		return "weekly"
	case "30d":
		return "monthly"
	default:
		return p
	}
}

// periodHours orders the windows by length so they can be compared. The
// profile form in admin.html checks the same rules before it posts; keep the
// two in step.
var periodHours = map[string]int{"1h": 1, "24h": 24, "7d": 168, "30d": 720}

// checkWindowsBind rejects a window that can never take effect.
//
// A shorter period with a larger allowance is unreachable: spending the hourly
// cap would already have exceeded the weekly one, so the hourly limit never
// binds and the admin has configured something that does nothing. Equal
// allowances are permitted — the shorter period simply binds first.
func checkWindowsBind(qs []database.ProfileQuota) error {
	for i, a := range qs {
		for j, b := range qs {
			if i == j {
				continue
			}
			// a is the shorter window; it must not allow more than b.
			if periodHours[a.Period] < periodHours[b.Period] && a.Budget > b.Budget {
				return fmt.Errorf("the %s allowance (%g) is larger than the %s one (%g)",
					periodName(a.Period), a.Budget, periodName(b.Period), b.Budget)
			}
		}
	}
	return nil
}
