package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/virtuos/keyosk/internal/config"
	"github.com/virtuos/keyosk/internal/handlers"
	"github.com/virtuos/keyosk/internal/metrics"
	"github.com/virtuos/keyosk/internal/session"
	"github.com/virtuos/keyosk/web"
)

// pinger is what /readyz needs from the database.
type pinger interface {
	PingContext(ctx context.Context) error
}

// newRouter puts every route behind the middleware it needs. It is separate
// from main so a test can check that, route by route, on the real table.
func newRouter(cfg *config.Config, ui *handlers.UI, admin *handlers.Admin, csrf *session.CSRF, db pinger) *chi.Mux {
	r := chi.NewRouter()
	r.Use(handlers.ClientIP(cfg.TrustedProxies))
	// Before the Logger, so access-log lines carry the ID that error pages show.
	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(handlers.MaxBody(handlers.MaxRequestBody))
	// The sign-out form redirects to the OIDC provider, so its origin must be a
	// permitted form-action target.
	idpOrigin := ""
	if u, err := url.Parse(cfg.OIDCIssuerURL); err == nil && u.Scheme != "" {
		idpOrigin = u.Scheme + "://" + u.Host
	}
	r.Use(handlers.SecurityHeaders(cfg.CookieSecure, idpOrigin))
	// chi fills in the matched pattern, so metrics label by route template
	// rather than concrete path — otherwise every user id is a new series.
	r.Use(metrics.Middleware(func(req *http.Request) string {
		if rctx := chi.RouteContext(req.Context()); rctx != nil {
			return rctx.RoutePattern()
		}
		return ""
	}))

	r.Handle("/static/*", http.StripPrefix("/static/", staticFiles(http.FileServer(http.FS(web.StaticFS)))))
	// Browsers ask for /favicon.ico at the root whatever the page links to.
	r.Get("/favicon.ico", func(w http.ResponseWriter, req *http.Request) {
		http.ServeFileFS(w, req, web.StaticFS, "favicon.ico")
	})

	// Called server-to-server by the OIDC provider, authenticated by the signed
	// logout_token in the body — no browser cookie, so CSRF does not apply.
	r.Post("/backchannel-logout", ui.BackchannelLogout)

	r.Group(func(r chi.Router) {
		r.Use(handlers.NoStore)
		r.Use(csrf.Protect)

		r.Get("/login", ui.Login)
		r.Get("/callback", ui.Callback)
		r.Post("/logout", ui.Logout)
		r.Get("/session/status", ui.SessionStatus)
		r.Get("/privacy", ui.Privacy)

		r.Get("/", ui.Dashboard)
		r.Get("/account", ui.Account)
		r.Post("/account", ui.SaveAccount)
		r.Get("/about", ui.About)
		r.Post("/key/generate", ui.GenerateKey)
		r.Post("/key/extend", ui.ExtendKey)
		r.Post("/key/delete", ui.DeleteKey)
		r.Post("/notices/seen", ui.NoticeSeen)
		r.Post("/notices/dismiss", ui.NoticeDismiss)
	})

	r.Route("/admin", func(r chi.Router) {
		r.Use(handlers.NoStore)
		r.Use(csrf.Protect)
		r.Use(admin.Middleware)
		r.Get("/", admin.Panel)
		r.Post("/profiles", admin.CreateProfile)
		r.Post("/profiles/{id}", admin.UpdateProfile)
		r.Post("/profiles/{id}/delete", admin.DeleteProfile)
		r.Post("/users/{id}/profile", admin.SetUserProfile)
		r.Post("/users/{id}/key/revoke", admin.RevokeUserKey)
		r.Post("/admins", admin.GrantAdmin)
		r.Post("/admins/revoke", admin.RevokeAdmin)
		r.Post("/models/retiring", admin.SetModelRetiring)
		r.Post("/notices/texts", admin.SaveNoticeTexts)
	})

	// Scraped by the monitoring host, with METRICS_TOKEN when one is set.
	r.With(metrics.RequireToken(cfg.MetricsToken)).Handle("/metrics", metrics.Handler())

	// Liveness/readiness for the reverse proxy and orchestrator.
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	r.Get("/readyz", func(w http.ResponseWriter, req *http.Request) {
		if err := db.PingContext(req.Context()); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	return r
}

// staticFiles lets browsers keep the web fonts for good. They are never edited
// in place, so a new version would get a new file name. The stylesheet and
// scripts are not fingerprinted and keep the default caching.
func staticFiles(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "fonts/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		next.ServeHTTP(w, r)
	})
}
