package handlers

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/virtuos/keyosk/internal/config"
	"github.com/virtuos/keyosk/internal/database"
	"github.com/virtuos/keyosk/internal/i18n"
	"github.com/virtuos/keyosk/internal/keyprovider"
	"github.com/virtuos/keyosk/internal/litellm"
	"github.com/virtuos/keyosk/internal/metrics"
	"github.com/virtuos/keyosk/internal/notify"
	oidcpkg "github.com/virtuos/keyosk/internal/oidc"
	"github.com/virtuos/keyosk/internal/session"
	"github.com/virtuos/keyosk/web"
)

type UI struct {
	cfg      *config.Config
	store    *database.Store
	sessions *session.Manager
	oidc     *oidcpkg.Provider
	keys     keyprovider.Provider
	tmpl     *template.Template
	flash    *keyFlash
	csrf     *session.CSRF
	models   *modelCache
	usage    *usageReader
	// upstreamTimeout is how long a page waits for the gateway's reads.
	upstreamTimeout time.Duration

	// keyLocks serializes the handlers that read and replace a user's key.
	keyLocks keyedLock

	// kickSync starts a limit sync run. A login may bring a new name or
	// email, which the owner's gateway user is labelled with; the run pushes
	// it without waiting for the interval. Nil in tests.
	kickSync func()

	// privacyTmpl renders /privacy, the deployment's privacy notice.
	privacyTmpl *template.Template
	// accountTmpl renders /account, the account settings.
	accountTmpl *template.Template
	// aboutTmpl renders /about, the build and the project's links.
	aboutTmpl *template.Template
}

func NewUI(cfg *config.Config, store *database.Store, sessions *session.Manager, oidc *oidcpkg.Provider, keys keyprovider.Provider, csrf *session.CSRF, kickSync func()) *UI {
	tmpl := parseDashboardTemplate()
	// Only some gateways can enumerate models; the dashboard omits the list
	// when the provider cannot.
	lister, _ := keys.(keyprovider.ModelLister)
	reporter, _ := keys.(keyprovider.UsageReporter)
	usage := newUsageReader(reporter)
	if cfg.UsageHistoryDays > 0 {
		usage.windowDays = cfg.UsageHistoryDays
	}
	return &UI{cfg: cfg, store: store, sessions: sessions, oidc: oidc, keys: keys,
		tmpl: tmpl, privacyTmpl: parsePrivacyTemplate(), accountTmpl: parseAccountTemplate(), aboutTmpl: parseAboutTemplate(), flash: newKeyFlash(), csrf: csrf,
		models: newModelCache(lister), usage: usage, upstreamTimeout: pageUpstreamTimeout, kickSync: kickSync}
}

func (u *UI) requireSession(r *http.Request) (*session.SessionUser, error) {
	token := u.sessions.TokenFromRequest(r)
	if token == "" {
		return nil, http.ErrNoCookie
	}
	return u.sessions.Get(r.Context(), token)
}

// parseDashboardTemplate builds the dashboard template with its helpers.
// Tests use it too, so a helper added here cannot be missed there.
func parseDashboardTemplate() *template.Template {
	return template.Must(template.New("dashboard.html").
		Funcs(langFuncs()).
		ParseFS(web.TemplateFS, "templates/dashboard.html", "templates/layout.html"))
}

// dashboardData is what dashboard.html renders. Named rather than anonymous so
// tests cannot drift from the handler's shape.
type dashboardData struct {
	Lang          i18n.Lang
	Theme         Theme
	Path          string
	TitleKey      string
	User          *database.User
	APIKey        *database.APIKey
	NewKey        string
	IsAdmin       bool
	APIBaseURL    string
	ExtendUntil   time.Time
	ExpiresInDays int
	ExpiryUrgent  bool
	// KeyRevokeNotice warns that the key is deleted when the user's profile
	// ends, empty otherwise. The profile itself, its deadline and its limits
	// are on the account settings; this one outcome is repeated here, beside
	// the key it takes away.
	KeyRevokeNotice string
	// BudgetUnit labels every spend figure on the page, so a deployment that
	// bills in credits rather than dollars reads correctly.
	BudgetUnit string
	Models     []string
	// EmbeddingModels are the ones among Models that take /embeddings and an
	// "input" body rather than /chat/completions and "messages".
	EmbeddingModels map[string]bool
	Usage           usageReport
	CSRFToken       string
	// SuccessorURL, when set, puts a banner on the page pointing users to
	// the portal that replaces this one, and hides the key issuing buttons.
	SuccessorURL string
	// PrivacyNotice reports that /privacy has a notice to show, so the page
	// links it rather than a 404.
	PrivacyNotice bool

	// ProfileError and KeyError report that the user's profile or key could
	// not be loaded. The page says so instead of falling back to defaults:
	// the server-wide key validity or the gateway's full model list would
	// look like this user's when they may not be, and a key that failed to
	// load must not read as "you have no key".
	ProfileError bool
	KeyError     bool

	// KeyMissing reports that the gateway does not have the user's key, which
	// the portal keeps for now: it may return, and is removed after the grace
	// period. The page says so beside the key, which it cannot extend.
	KeyMissing bool
	// OldKeyPending reports that a key the user replaced could not be revoked
	// yet, so it may still work. The page says so until the revocation job
	// gets through.
	OldKeyPending bool
}

// audit records a self-service action, attributing it to the user themselves.
// A failed audit write must not fail the user's action.
func (u *UI) audit(r *http.Request, action string, user *database.User, detail string) {
	if err := u.store.RecordAudit(r.Context(), &database.AuditEvent{
		Action:       action,
		ActorEmail:   user.Email,
		SubjectEmail: user.Email,
		SubjectID:    &user.ID,
		Detail:       detail,
	}); err != nil {
		slog.Error("record audit event", "action", action, "err", err)
	}
}

// markMissingKey records that the gateway no longer has a key. The record
// stays: the limit sync unmarks the key if it returns and removes it once the
// grace period has passed. A failure only means the key is marked on the next
// sighting instead.
func (u *UI) markMissingKey(ctx context.Context, user *database.User, k *database.APIKey, where string) {
	slog.Warn("key no longer exists in the gateway; marking it missing", "key_prefix", k.KeyPrefix, "user", user.Email, "noticed_by", where)
	newly, err := u.store.MarkKeyMissing(ctx, k.ID, user.ID, user.Email,
		"key "+k.KeyPrefix+" no longer exists in the gateway ("+where+")")
	if err != nil {
		slog.Error("mark missing key", "key_prefix", k.KeyPrefix, "err", err)
	}
	// Counted only when this request marked the key, so two views of the same
	// gone key are one sighting on the monitoring dashboard.
	if newly {
		metrics.KeysMarkedMissing.WithLabelValues(where).Inc()
	}
}

// pageUpstreamTimeout is how long a page waits for the gateway. The
// dashboard's reads share this one deadline, so a slow gateway costs the page
// a few seconds rather than the server's WriteTimeout, and what has not
// arrived by then is left out, with the usage marked incomplete.
const pageUpstreamTimeout = 5 * time.Second

// Dashboard renders the user dashboard.
func (u *UI) Dashboard(w http.ResponseWriter, r *http.Request) {
	su, err := u.requireSession(r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}

	apiKey, err := u.store.GetAPIKeyByUser(r.Context(), su.User.ID)
	keyErr := err != nil
	if keyErr {
		slog.Error("dashboard: load key", "err", err)
	}

	lang := i18n.FromRequest(r)

	// The dashboard advertises the extend duration and the models, both of
	// which come from the user's profile rather than the server default.
	// The page only reads. Limits reach the gateway when a key is created and
	// through the limit sync after an admin change, never from a page view.
	profile, err := u.resolveProfile(r, su.User)
	profileErr := err != nil
	if profileErr {
		slog.Error("dashboard: resolve profile", "err", err)
	}

	// Every read from the gateway on this page shares one deadline. The reads
	// run side by side, so each has all of it: a model list that hangs does
	// not leave the usage to be read once the deadline has passed. The lists
	// are read on goroutines of their own, the usage below on this one.
	gctx, cancel := context.WithTimeout(r.Context(), u.upstreamTimeout)
	defer cancel()
	var (
		models     []string
		embeddings map[string]bool
		lists      sync.WaitGroup
	)
	lists.Go(func() {
		_ = safely("list embedding models", func() error {
			embeddings = u.models.Embeddings(gctx)
			return nil
		})
	})

	// Without the profile, the extend date and the model list would fall back
	// to server-wide defaults that may not be this user's, so leave them out.
	var extendUntil time.Time
	if !profileErr {
		extendUntil = u.extendUntil(profile)
		lists.Go(func() {
			_ = safely("list models", func() error {
				models = u.userModels(gctx, profile)
				return nil
			})
		})
	}

	// The Admin link must agree with what the /admin gate allows, and both
	// read the same flag on the account the session just loaded.
	isAdmin := su.User.IsAdmin

	// Redeem a one-time new key stashed by GenerateKey. The secret never
	// appears in the URL; the query string carries only an opaque token.
	newKey := u.flash.Take(su.User.ID, r.URL.Query().Get("k"))

	revokeNotice := ""
	if apiKey != nil {
		revokeNotice = keyRevokeNotice(su.User, lang)
	}

	oldKeyPending, err := u.store.HasPendingRevocation(r.Context(), su.User.ID)
	if err != nil {
		slog.Error("check for a pending revocation", "user_id", su.User.ID, "err", err)
	}

	// A key the gateway does not have is marked, and the page says it does not
	// work and offers a new one. The limit sync unmarks it if it returns and
	// removes it after the grace period, so the page leaves the gateway alone
	// for a marked key: there is nothing to report on it.
	var usage usageReport
	keyMissing := apiKey != nil && apiKey.MissingSince != nil
	if !keyMissing {
		usage = u.userUsage(gctx, apiKey, u.cfg.LiteLLMUserID(su.User.OIDCSub), lang)
		if usage.KeyMissing {
			u.markMissingKey(r.Context(), su.User, apiKey, metrics.SourceDashboard)
			usage, keyMissing = usageReport{}, true
		}
	}
	lists.Wait()

	if err := u.tmpl.Execute(w, dashboardData{
		User:            su.User,
		APIKey:          apiKey,
		NewKey:          newKey,
		IsAdmin:         isAdmin,
		APIBaseURL:      strings.TrimRight(u.cfg.LiteLLMBaseURL, "/") + "/v1",
		ExtendUntil:     extendUntil,
		ExpiresInDays:   daysUntilExpiry(apiKey),
		ExpiryUrgent:    isExpiryUrgent(apiKey) && !keyMissing,
		KeyRevokeNotice: revokeNotice,
		BudgetUnit:      u.cfg.BudgetUnit,
		SuccessorURL:    u.cfg.SuccessorURL,
		PrivacyNotice:   hasPrivacyNotice(u.cfg),
		Models:          models,
		EmbeddingModels: embeddings,
		Usage:           usage,
		CSRFToken:       u.csrf.Token(w, r),
		Lang:            lang,
		Theme:           ThemeFromRequest(r),
		Path:            r.URL.Path,
		TitleKey:        "app.title",
		ProfileError:    profileErr,
		KeyError:        keyErr,
		KeyMissing:      keyMissing,
		OldKeyPending:   oldKeyPending,
	}); err != nil {
		slog.Error("dashboard template", "err", err)
	}
}

// Login redirects to the OIDC provider.
func (u *UI) Login(w http.ResponseWriter, r *http.Request) {
	u.oidc.LoginHandler(w, r)
}

// Callback handles the OIDC authorization code callback.
func (u *UI) Callback(w http.ResponseWriter, r *http.Request) {
	result, err := u.oidc.HandleCallback(w, r)
	if err != nil {
		httpError(w, r, http.StatusBadRequest, "Authentication failed", err)
		return
	}

	user, err := u.oidc.GetOrCreateUser(r.Context(), result.UserInfo)
	if err != nil {
		httpError(w, r, http.StatusInternalServerError, "Failed to load user", err)
		return
	}
	// The login updated the stored name and email. If either changed, the
	// user's key is now pending; a run with nothing pending costs one query.
	if u.kickSync != nil {
		u.kickSync()
	}

	token, err := u.sessions.Create(r.Context(), user.ID, result.IDToken)
	if err != nil {
		httpError(w, r, http.StatusInternalServerError, "Failed to create session", err, "user_id", user.ID)
		return
	}

	u.sessions.SetCookie(w, token)
	http.Redirect(w, r, "/", http.StatusFound)
}

// Logout clears the session and optionally redirects to the OIDC logout endpoint.
func (u *UI) Logout(w http.ResponseWriter, r *http.Request) {
	su, err := u.requireSession(r)
	logoutURL := ""
	if err == nil {
		logoutURL = u.oidc.LogoutURL(su.IDToken)
		_ = u.sessions.Delete(r.Context(), su.SessionID)
	}
	u.sessions.ClearCookie(w)
	// no-store is not enough: Chrome may keep a no-store page in the
	// back/forward cache, and Back after signing out would show the dashboard,
	// a newly generated key included. Browsers honour this only over HTTPS and
	// on localhost.
	w.Header().Set("Clear-Site-Data", `"cache"`)
	if logoutURL != "" {
		http.Redirect(w, r, logoutURL, http.StatusFound)
	} else {
		http.Redirect(w, r, "/", http.StatusFound)
	}
}

// BackchannelLogout handles OIDC back-channel logout requests.
func (u *UI) BackchannelLogout(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	rawToken := r.FormValue("logout_token")
	sub, err := u.oidc.ValidateLogoutToken(r.Context(), rawToken)
	if err != nil {
		// A refused token from the IdP leaves its user signed in here; a
		// clock that runs off shows up only in this log. Anyone can post a
		// token that does not verify, so those stay below Warn.
		level := slog.LevelWarn
		if errors.Is(err, oidcpkg.ErrLogoutTokenUnverified) {
			level = slog.LevelInfo
		}
		slog.Log(r.Context(), level, "backchannel logout: refused token",
			"err", err, "client", middleware.GetClientIP(r.Context()))
		http.Error(w, "invalid logout token", http.StatusBadRequest)
		return
	}
	if err := u.sessions.DeleteByOIDCSub(r.Context(), sub); err != nil {
		slog.Error("backchannel logout: delete sessions", "err", err)
	}
	w.WriteHeader(http.StatusOK)
}

// SessionStatus returns 200 if the session is valid, 401 otherwise.
func (u *UI) SessionStatus(w http.ResponseWriter, r *http.Request) {
	_, err := u.requireSession(r)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// refuseIfRetired rejects key issuance on a portal that has a successor.
// The dashboard hides the buttons, but a saved form or a scripted request
// would still reach the handlers; the ban has to hold here too. Deleting
// is not refused, so users can clean up before their keys are revoked.
func (u *UI) refuseIfRetired(w http.ResponseWriter) bool {
	if u.cfg.SuccessorURL == "" {
		return false
	}
	http.Error(w, "This Keyosk instance no longer issues or extends keys; use "+u.cfg.SuccessorURL, http.StatusForbidden)
	return true
}

// lockKeys takes the user's key lock, answering 503 itself when the request
// ends while it waits. The caller returns without a response when ok is false.
func (u *UI) lockKeys(w http.ResponseWriter, r *http.Request, userID int64) (unlock func(), ok bool) {
	unlock, err := u.keyLocks.Lock(r.Context(), userID)
	if err != nil {
		httpError(w, r, http.StatusServiceUnavailable, "Another key request is still running; please try again", err)
		return nil, false
	}
	return unlock, true
}

// finishTimeout bounds the work a key request does after it has started to
// change the key upstream. It is at most the shutdown grace in main.go, so a
// request that detaches just before SIGTERM still finishes within it.
const finishTimeout = 20 * time.Second

// detach returns r with a context that is no longer cancelled when the client
// goes away. A handler switches to it before it changes a key upstream: once
// the gateway has acted, the local record and any rollback must follow, or a
// disconnect leaves a live key nothing points to, or a record that no longer
// matches the gateway.
func detach(r *http.Request) (*http.Request, context.CancelFunc) {
	ctx, cancel := detachCtx(r.Context())
	return r.WithContext(ctx), cancel
}

// detachCtx is detach for a context: a copy of ctx that is not cancelled
// with it, bounded by finishTimeout.
func detachCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
}

// GenerateKey creates a new LiteLLM key for the user, replacing any existing one.
func (u *UI) GenerateKey(w http.ResponseWriter, r *http.Request) {
	su, err := u.requireSession(r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	if u.refuseIfRetired(w) {
		return
	}

	// Hold the lock from reading the old key to revoking it. A second request
	// for the same user waits here and then sees the first one's key as the
	// existing one, so it replaces that key instead of orphaning it. Waiting,
	// not refusing, means the response the browser keeps (a double-click
	// abandons the first) shows a key that works.
	unlock, ok := u.lockKeys(w, r, su.User.ID)
	if !ok {
		return
	}
	defer unlock()

	existing, err := u.store.GetAPIKeyByUser(r.Context(), su.User.ID)
	if err != nil {
		httpError(w, r, http.StatusInternalServerError, "Failed to load your key", err)
		return
	}

	profile, err := u.resolveProfile(r, su.User)
	if err != nil {
		httpError(w, r, http.StatusInternalServerError, "Failed to load profile", err)
		return
	}

	alias, err := keyprovider.NewAlias(su.User.OIDCSub, su.User.Name)
	if err != nil {
		metrics.KeyOperations.WithLabelValues("generate", "alias_error").Inc()
		httpError(w, r, http.StatusInternalServerError, "Failed to create key", err)
		return
	}

	r, cancel := detach(r)
	defer cancel()

	// Create the replacement BEFORE revoking the old one. The reverse order
	// leaves the user with no working key whenever creation fails.
	expiresAt := time.Now().AddDate(0, 0, u.keyDuration(profile))
	result, err := u.keys.CreateKey(r.Context(), keyprovider.KeyRequest{
		Alias:     alias,
		User:      u.cfg.LiteLLMUser(su.User.OIDCSub, su.User.Name, su.User.Email),
		ExpiresAt: expiresAt,
		Limits:    profile.Limits(),
	})
	if err != nil {
		metrics.KeyOperations.WithLabelValues("generate", "provider_error").Inc()
		httpError(w, r, http.StatusInternalServerError, "Failed to create key", err)
		return
	}

	key := result.Secret
	prefix := key
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	// Record what the key was created with, so the limit sync leaves it alone.
	// If an admin changed the profile since it was read above, the key is out
	// of date the moment it is stored, and the sync pushes the newer limits.
	if err := u.store.ReplaceAPIKey(r.Context(), &database.APIKey{
		UserID:           su.User.ID,
		KeyRef:           result.Ref,
		KeyPrefix:        prefix,
		ExpiresAt:        expiresAt,
		SyncedProfileID:  &profile.ID,
		SyncedRev:        &profile.LimitsRev,
		SyncedOwnerName:  &su.User.Name,
		SyncedOwnerEmail: &su.User.Email,
	}); err != nil {
		// The key exists upstream but could not be recorded, so nothing can
		// ever revoke it through this app. Revoke it now rather than leaking
		// it, on a budget of its own: a slow create and a store write that
		// waited on the busy timeout may have used up most of the request's.
		rollbackCtx, cancelRollback := detachCtx(r.Context())
		defer cancelRollback()
		if delErr := u.keys.DeleteKey(rollbackCtx, result.Ref); delErr != nil {
			slog.Error("roll back orphaned key", "key_prefix", prefix, "err", delErr)
		}
		metrics.KeyOperations.WithLabelValues("generate", "store_error").Inc()
		httpError(w, r, http.StatusInternalServerError, "Failed to save your key", err)
		return
	}

	// The new key is stored, so nothing refers to the old one any more: revoke
	// it. If the gateway refuses, the old key is queued for the revocation job
	// to retry, and the dashboard says meanwhile that it may still work.
	detail := "key " + prefix
	if existing != nil {
		if delErr := u.keys.DeleteKey(r.Context(), existing.KeyRef); delErr != nil {
			slog.Error("revoke replaced key", "key_prefix", existing.KeyPrefix, "key_ref", existing.KeyRef, "err", delErr)
			u.queueRevocation(r.Context(), su.User, existing, delErr)
			detail += "; the previous key " + existing.KeyPrefix + " is not revoked yet"
		}
	}

	metrics.KeyOperations.WithLabelValues("generate", "success").Inc()
	u.audit(r, database.AuditKeyGenerated, su.User, detail)

	token, err := u.flash.Put(su.User.ID, key)
	if err != nil {
		slog.Error("stash new key", "err", err)
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/?k="+token, http.StatusFound)
}

// queueRevocation hands a replaced key the gateway would not revoke to the
// revocation job. It has a budget of its own, since the failed call may have
// used up the request's. If it cannot be queued either, the key stays valid
// until it expires, as it did before the queue existed.
func (u *UI) queueRevocation(ctx context.Context, user *database.User, old *database.APIKey, cause error) {
	ctx, cancel := detachCtx(ctx)
	defer cancel()
	if err := u.store.QueueRevocation(ctx, &database.PendingRevocation{
		UserID:       user.ID,
		SubjectEmail: user.Email,
		KeyRef:       old.KeyRef,
		KeyPrefix:    old.KeyPrefix,
		ExpiresAt:    old.ExpiresAt,
	}, cause.Error()); err != nil {
		slog.Error("queue the revocation of a replaced key", "key_prefix", old.KeyPrefix, "err", err)
	}
}

// ExtendKey extends the user's key expiry by KEY_DURATION_DAYS from now.
func (u *UI) ExtendKey(w http.ResponseWriter, r *http.Request) {
	su, err := u.requireSession(r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	if u.refuseIfRetired(w) {
		return
	}

	unlock, ok := u.lockKeys(w, r, su.User.ID)
	if !ok {
		return
	}
	defer unlock()

	k, err := u.store.GetAPIKeyByUser(r.Context(), su.User.ID)
	if err != nil {
		httpError(w, r, http.StatusInternalServerError, "Failed to load your key", err)
		return
	}
	if k == nil {
		http.Error(w, "No key found", http.StatusBadRequest)
		return
	}
	// The gateway does not have this key, so there is nothing to extend. The
	// dashboard says what to do instead; it hides the button for this key too.
	if k.MissingSince != nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}

	profile, err := u.resolveProfile(r, su.User)
	if err != nil {
		httpError(w, r, http.StatusInternalServerError, "Failed to load profile", err)
		return
	}
	newExpiry := time.Now().AddDate(0, 0, u.keyDuration(profile))
	r, cancel := detach(r)
	defer cancel()
	if err := u.keys.UpdateExpiry(r.Context(), k.KeyRef, newExpiry); err != nil {
		if errors.Is(err, keyprovider.ErrKeyNotFound) {
			u.markMissingKey(r.Context(), su.User, k, metrics.SourceExtend)
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		metrics.KeyOperations.WithLabelValues("extend", "provider_error").Inc()
		httpError(w, r, http.StatusInternalServerError, "Failed to extend key", err)
		return
	}
	// The key is extended either way, so record that even if the row keeps the
	// old date.
	storeErr := u.store.UpdateAPIKeyExpiry(r.Context(), k.ID, newExpiry)
	u.audit(r, database.AuditKeyExtended, su.User, "until "+newExpiry.Format("2006-01-02")+recordNote(storeErr))
	if storeErr != nil {
		// The sync reads the old date from the row, so kicking it would not
		// help. Extending again is safe and writes the new date.
		metrics.KeyOperations.WithLabelValues("extend", "store_error").Inc()
		httpError(w, r, http.StatusInternalServerError, "Your key was extended, but Keyosk could not update its records. Please try again.", storeErr, "key_id", k.ID)
		return
	}

	metrics.KeyOperations.WithLabelValues("extend", "success").Inc()

	// An expired key is never pushed, so it may have missed a profile change
	// and now works again with the old limits. Push it now rather than on the
	// next interval.
	if u.kickSync != nil {
		u.kickSync()
	}

	http.Redirect(w, r, "/", http.StatusFound)
}

// DeleteKey removes the user's LiteLLM key. If the upstream delete fails, the
// local row is kept so the key stays revocable.
func (u *UI) DeleteKey(w http.ResponseWriter, r *http.Request) {
	su, err := u.requireSession(r)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}

	unlock, ok := u.lockKeys(w, r, su.User.ID)
	if !ok {
		return
	}
	defer unlock()

	k, err := u.store.GetAPIKeyByUser(r.Context(), su.User.ID)
	if err != nil || k == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}

	// Revoke upstream first: if that fails the key is still live, so the local
	// row must stay to keep it revocable.
	r, cancel := detach(r)
	defer cancel()
	if err := u.keys.DeleteKey(r.Context(), k.KeyRef); err != nil {
		metrics.KeyOperations.WithLabelValues("delete", "provider_error").Inc()
		httpError(w, r, http.StatusInternalServerError, "Failed to delete your key; it is still active. Please try again.", err, "key_prefix", k.KeyPrefix)
		return
	}
	// The key is revoked either way, so record that even if the row stays.
	storeErr := u.store.DeleteAPIKey(r.Context(), k.ID)
	u.audit(r, database.AuditKeyDeleted, su.User, "key "+k.KeyPrefix+recordNote(storeErr))
	if storeErr != nil {
		metrics.KeyOperations.WithLabelValues("delete", "store_error").Inc()
		httpError(w, r, http.StatusInternalServerError, "Your key was revoked, but Keyosk could not update its records. Please try again.", storeErr, "key_id", k.ID)
		return
	}
	metrics.KeyOperations.WithLabelValues("delete", "success").Inc()
	http.Redirect(w, r, "/", http.StatusFound)
}

// recordNote marks the audit detail of a key change that happened in the
// gateway but could not be stored. The user's or admin's retry is audited
// again, and the note tells the reader why the change appears twice.
func recordNote(storeErr error) string {
	if storeErr != nil {
		return " (record not updated)"
	}
	return ""
}

// daysUntilExpiry reports the whole days left, rounded down on either side of
// zero: 0 with less than a day left, negative from the moment the key has
// expired.
func daysUntilExpiry(k *database.APIKey) int {
	if k == nil {
		return 0
	}
	return int(math.Floor(time.Until(k.ExpiresAt).Hours() / 24))
}

// isExpiryUrgent marks the point where the dashboard nags rather than informs:
// the widest email threshold that applies to the key, so both channels agree.
// A short key skips the wider thresholds, as its mails do. An expired key is
// always urgent.
func isExpiryUrgent(k *database.APIKey) bool {
	if k == nil {
		return false
	}
	left := time.Until(k.ExpiresAt)
	if left <= 0 {
		return true
	}
	for _, days := range notify.DefaultThresholds {
		if notify.Relevant(k, days) && left < time.Duration(days)*24*time.Hour {
			return true
		}
	}
	return false
}

func profileName(p *database.Profile) string {
	if p == nil {
		return ""
	}
	return p.Name
}

// quotaLine is one allowance window as the dashboard shows it.
type quotaLine struct {
	Budget string // pre-formatted, with the deployment's unit
	Period string
	PerKey bool // see perKeyWindows
}

// profileQuotaLines renders a profile's allowance windows. Empty when the
// profile is unlimited.
//
// The period is translated rather than shown as the raw "24h": the account
// card is prose, and an untranslated unit reads badly beside German text.
func profileQuotaLines(p *database.Profile, lang i18n.Lang, unit string) []quotaLine {
	if p == nil {
		return nil
	}
	perKey := perKeyWindows(p.Limits().Quotas)

	out := make([]quotaLine, 0, len(p.Quotas))
	for _, q := range p.Quotas {
		if q.Budget <= 0 || q.Period == "" {
			continue
		}
		out = append(out, quotaLine{
			Budget: FormatBudget(q.Budget, unit),
			Period: periodLabel(q.Period, lang),
			PerKey: perKey[q.Period],
		})
	}
	return out
}

// perKeyWindows reports which of a profile's windows apply to each key on its
// own rather than to the person.
//
// Only the widest window is held against the person, across all their keys
// and every rotation. LiteLLM holds one window per user, so the shorter ones
// stay on the key: each key counts them separately, and a regenerated key
// starts them over. They protect the user against runaway spend rather than
// ration the deployment's budget. A single window is the person's.
//
// The split is the provider's own, so the label cannot drift from what is
// enforced. The dashboard's usage card does not need this: the provider
// reports where each window it read lives.
func perKeyWindows(windows []keyprovider.QuotaWindow) map[string]bool {
	_, rest := litellm.WidestWindow(effectiveWindows(windows))
	perKey := make(map[string]bool, len(rest))
	for _, w := range rest {
		perKey[w.Period] = true
	}
	return perKey
}

// effectiveWindows drops the windows that set no allowance.
func effectiveWindows(windows []keyprovider.QuotaWindow) []keyprovider.QuotaWindow {
	out := make([]keyprovider.QuotaWindow, 0, len(windows))
	for _, w := range windows {
		if w.Budget > 0 && w.Period != "" {
			out = append(out, w)
		}
	}
	return out
}

// periodLabel turns a gateway period into words the reader's language uses.
func periodLabel(period string, lang i18n.Lang) string {
	switch period {
	case "1h":
		return i18n.T(lang, "period.hour")
	case "24h":
		return i18n.T(lang, "period.day")
	case "7d":
		return i18n.T(lang, "period.week")
	case "30d":
		return i18n.T(lang, "period.month")
	default:
		return ""
	}
}

// keyDuration returns the profile's expiry in days, falling back to the
// server-wide default when the profile does not set one.
func (u *UI) keyDuration(p *database.Profile) int {
	if p != nil && p.KeyDurationDays > 0 {
		return p.KeyDurationDays
	}
	return u.cfg.KeyDurationDays
}

// usageReport is what the dashboard shows about consumption.
type usageReport struct {
	Days []keyprovider.DailyUsage
	// Total and Spend are the bars' tokens and cost together, in the
	// gateway's budget unit, so the figure above the chart is the chart's: a
	// day the gateway returns from outside the window is in neither.
	Total int64
	Spend float64
	// WindowDays is how many days back Days reaches, for the chart's title
	// and the note above it.
	WindowDays int
	// Bars is Days spread over the whole reporting window, one column per
	// day, week or month depending on the window's length, empty buckets
	// included — so the chart says when a key was used, not just how much.
	Bars []usageBar
	// Peak is the busiest bar's total, used to scale the bars. Zero when there
	// is no traffic, and callers must not divide by it unchecked.
	Peak int64
	// Models is what each model consumed over the same window as Days, from
	// the same daily totals.
	Models []keyprovider.ModelUsage

	// Windows is one entry per quota window, tightest first, so the card can
	// show what each allowance has left. A profile can hold several at once
	// and the tightest binds: a user with room on their monthly allowance can
	// still be blocked by an hourly cap.
	//
	// Empty when the key has no quota, or when the gateway could not be read,
	// which sets Incomplete.
	Windows []quotaWindowView

	// Incomplete is set when part of the report could not be read from the
	// gateway. The card says so, rather than passing off a shorter report as
	// the whole picture.
	Incomplete bool

	// KeyMissing is set when the gateway no longer has the key at all: it was
	// deleted outside the portal. Nothing else in the report is meaningful.
	KeyMissing bool
}

// AnyPerKey reports whether a window on the card is enforced per key, so the
// card explains the marker only when it shows one.
func (r usageReport) AnyPerKey() bool {
	for _, w := range r.Windows {
		if w.PerKey {
			return true
		}
	}
	return false
}

// ChartTitle is the catalogue key of the chart's heading, which names what a
// bar stands for: a day, a week or a month, as usageBars picks it from the
// window's length.
func (r usageReport) ChartTitle() string {
	switch {
	case r.WindowDays <= maxDailyWindowDays:
		return "dash.usagestats.chart.day"
	case r.WindowDays <= maxWeeklyWindowDays:
		return "dash.usagestats.chart.week"
	default:
		return "dash.usagestats.chart.month"
	}
}

// quotaWindowView is one quota window as the dashboard renders it.
//
// Label is pre-formatted here rather than in the template, the way the account
// card does it: the period has to be translated, and a template function would
// have to carry the language through a range. Used and Limit stay numbers, so
// the template formats them with the page's own budget unit.
type quotaWindowView struct {
	Period   string
	Label    string
	Used     float64
	Limit    float64
	Pct      int
	ResetsAt time.Time
	PerKey   bool // see keyprovider.WindowUsage
}

// userUsage summarises what the user has consumed.
//
// ownerID names the person. The history and the widest allowance are both
// theirs upstream, across every key they have held, so regenerating a key
// starts neither over. The shorter windows belong to the key.
//
// An empty report means "show nothing": no key, or a provider that does not
// report usage at all. A gateway that cannot be reached sets Incomplete.
func (u *UI) userUsage(ctx context.Context, k *database.APIKey, ownerID string, lang i18n.Lang) usageReport {
	if k == nil {
		return usageReport{}
	}
	// The history and the windows are independent reads. Side by side, the
	// slower of them sets the page's wait rather than their sum.
	var (
		h    keyprovider.History
		herr error
		done = make(chan struct{})
	)
	go func() {
		defer close(done)
		herr = safely("read usage history", func() (err error) {
			h, err = u.usage.History(ctx, ownerID)
			return err
		})
	}()
	windows, werr := u.quotaWindows(ctx, k.KeyRef, ownerID, lang)
	<-done

	var rep usageReport
	if herr != nil {
		rep.Incomplete = true
	}
	days := h.Days
	rep.Days = days
	rep.Models = h.Models
	rep.WindowDays = u.usage.windowDays
	if len(days) > 0 {
		rep.Bars = usageBars(days, u.usage.windowDays, time.Now())
		for _, b := range rep.Bars {
			rep.Total += b.Tokens
			rep.Spend += b.Spend
			if b.Tokens > rep.Peak {
				rep.Peak = b.Tokens
			}
		}
	}

	rep.Windows = windows
	if werr != nil {
		rep.Incomplete = true
		rep.KeyMissing = errors.Is(werr, keyprovider.ErrKeyNotFound)
	}
	return rep
}

// userModels is the model list to show a user: the ones their key will
// actually accept. A profile that restricts models is authoritative — listing
// everything the gateway serves would advertise models whose requests the key
// is rejected for. An unrestricted profile sees the whole gateway list.
//
// Returns nothing when the gateway cannot be reached or cannot enumerate, so
// the dashboard omits the row rather than showing an empty one.
func (u *UI) userModels(ctx context.Context, p *database.Profile) []string {
	if p != nil && len(p.Models) > 0 {
		return p.Models
	}
	return u.models.Models(ctx)
}

// extendUntil is the expiry the Extend button will set. Extend moves expiry to
// a full period from now rather than adding to whatever remains, so the
// button names the resulting moment instead of promising "+N days" — an
// addition it does not perform. Same source as ExtendKey, so the two cannot
// drift.
func (u *UI) extendUntil(p *database.Profile) time.Time {
	return time.Now().AddDate(0, 0, u.keyDuration(p))
}

func (u *UI) resolveProfile(r *http.Request, user *database.User) (*database.Profile, error) {
	if user.ProfileID != nil {
		return u.store.GetProfile(r.Context(), *user.ProfileID)
	}
	return u.store.GetDefaultProfile(r.Context())
}

// quotaPct is consumption as a percentage of an allowance, clamped to 100 so
// an over-spent window renders as full rather than overflowing its bar.
func quotaPct(used, limit float64) int {
	if limit <= 0 {
		return 0
	}
	pct := int(used / limit * 100)
	if pct > 100 {
		return 100
	}
	if pct < 0 {
		return 0
	}
	return pct
}

// quotaWindows reports each allowance window with what it has left.
//
// Returns nothing when the key has no quota or the provider does not report
// usage. An error means the gateway could not be read.
func (u *UI) quotaWindows(ctx context.Context, ref, ownerID string, lang i18n.Lang) ([]quotaWindowView, error) {
	windows, err := u.usage.Windows(ctx, ref, ownerID)
	if err != nil {
		slog.Error("read quota windows", "err", err)
		return nil, err
	}

	out := make([]quotaWindowView, 0, len(windows))
	for _, w := range windows {
		if w.Limit <= 0 {
			continue
		}
		out = append(out, quotaWindowView{
			Period:   w.Period,
			Label:    periodLabel(w.Period, lang),
			Used:     w.Used,
			Limit:    w.Limit,
			Pct:      quotaPct(w.Used, w.Limit),
			ResetsAt: w.ResetsAt,
			PerKey:   w.PerKey,
		})
	}
	return out, nil
}

// profileOverdue reports a deadline that has passed but that the expiry job
// has not handled yet: the pages say the change is coming rather than showing
// a past date as still ahead.
func profileOverdue(user *database.User) bool {
	return user.ProfileExpiresAt != nil && !user.ProfileExpiresAt.After(time.Now())
}

// keyRevokeNotice is the dashboard's warning that the user's key is deleted
// when their profile ends, empty when it is not.
func keyRevokeNotice(user *database.User, lang i18n.Lang) string {
	if user.ProfileExpiresAt == nil || !user.RevokeKeyAtExpiry {
		return ""
	}
	key := "dash.key.revoke"
	if profileOverdue(user) {
		key = "dash.key.revoke.overdue"
	}
	return fmt.Sprintf(i18n.T(lang, key), user.ProfileExpiresAt.Format("2006-01-02"))
}

// profileNotice is the sentence telling a user their assignment ends, and what
// happens when it does.
//
// It names the actual outcome rather than assuming the default one: an admin
// can send the user to any profile, or have the key deleted instead, and a
// notice promising "the standard limits return" would be wrong — worst of all
// for the user whose key is about to disappear.
//
// Once the deadline has passed the wording moves to the past tense. The user
// is still on the profile until the expiry job runs, so claiming it "applies
// until" a date already gone contradicts the page it sits on.
//
// Returns empty for a permanent assignment, which is almost every user.
func (u *UI) profileNotice(ctx context.Context, user *database.User, lang i18n.Lang) string {
	if user.ProfileExpiresAt == nil {
		return ""
	}
	date := user.ProfileExpiresAt.Format("2006-01-02")

	if profileOverdue(user) {
		return fmt.Sprintf(i18n.T(lang, "dash.profile.overdue"), date)
	}
	if user.RevokeKeyAtExpiry {
		return fmt.Sprintf(i18n.T(lang, "dash.profile.until.revoke"), date)
	}
	if user.ProfileAfterExpiry != nil {
		// A profile that has since been deleted leaves the row pointing at
		// nothing; the user then falls back to the default, so say that rather
		// than naming a profile that no longer exists.
		//
		// A database error looks the same from here and takes the same branch:
		// the page still renders, with the generic wording. Logged because it
		// is otherwise indistinguishable from the deleted-profile case, which
		// is routine.
		dest, err := u.store.GetProfile(ctx, *user.ProfileAfterExpiry)
		if err != nil {
			slog.Error("account: load post-expiry profile",
				"profile_id", *user.ProfileAfterExpiry, "err", err)
		}
		if err == nil && dest != nil {
			return fmt.Sprintf(i18n.T(lang, "dash.profile.until.profile"), date, dest.Name)
		}
	}
	return fmt.Sprintf(i18n.T(lang, "dash.profile.until"), date)
}
