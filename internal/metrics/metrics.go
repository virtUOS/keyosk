// Package metrics exposes Prometheus instrumentation for Keyosk.
//
// Scraped by the central monitoring host over HTTPS. With METRICS_TOKEN set,
// /metrics answers only requests that carry the token; see RequireToken.
package metrics

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Where the portal can first notice that the gateway no longer has a key. They
// are the label values of KeysMarkedMissing, and the text the audit log and the log
// say it was noticed by.
const (
	SourceDashboard = "dashboard"
	SourceExtend    = "extend"
	SourceSync      = "sync"
)

var (
	requestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "keyosk_http_requests_total",
		Help: "HTTP requests by route template, method and status.",
	}, []string{"route", "method", "status"})

	requestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "keyosk_http_request_duration_seconds",
		Help:    "HTTP request latency by route template.",
		Buckets: prometheus.DefBuckets,
	}, []string{"route"})

	// KeyOperations counts issuance and revocation separately from HTTP status,
	// because a failed upstream call can still return a redirect to the user.
	KeyOperations = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "keyosk_key_operations_total",
		Help: "API key operations by action and outcome.",
	}, []string{"action", "outcome"})

	// KeysMarkedMissing counts keys the gateway reported as gone, by where
	// Keyosk first noticed: the dashboard, an extend, or the limit sync. The
	// key is marked, not removed, and counted once per marking, however often
	// it is seen again. A key deleted in the gateway on purpose is rare; a run
	// of them means an instance pointed at the wrong gateway or a restored
	// gateway database, which this is the early warning for (issue #108).
	//
	// It is not called keys_missing_total: in OpenMetrics that would be the
	// same metric family as the keys_missing gauge, and the two would be easy
	// to confuse in a query.
	KeysMarkedMissing = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "keyosk_keys_marked_missing_total",
		Help: "Keys marked as missing because the gateway no longer had them, by where Keyosk noticed.",
	}, []string{"source"})

	// KeysMissingRemoved counts marked keys whose record the sync removed
	// because they stayed missing past the grace period. That is the damage
	// done: the owner has lost the key.
	KeysMissingRemoved = promauto.NewCounter(prometheus.CounterOpts{
		Name: "keyosk_keys_missing_removed_total",
		Help: "Keys removed after staying missing from the gateway past the grace period.",
	})

	// Gauges are refreshed from the database rather than incremented, so a
	// restart cannot leave them drifting from reality.
	activeKeys = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "keyosk_active_keys",
		Help: "API keys currently issued.",
	})

	expiringKeys = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "keyosk_keys_expiring_7d",
		Help: "Issued keys expiring within seven days.",
	})

	// jobLastSuccess and jobInterval together make one alert rule fit every
	// background job: time() - last success > 2 * interval.
	jobLastSuccess = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "keyosk_job_last_success_timestamp_seconds",
		Help: "When each background job last ran without error, in Unix seconds; the time the job started until it first succeeds.",
	}, []string{"task"})

	jobInterval = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "keyosk_job_interval_seconds",
		Help: "How often each background job is scheduled to run.",
	}, []string{"task"})

	// jobItemFailures counts what a run could not get done and leaves for the
	// next run: a notice not sent, an assignment not reverted, limits not
	// pushed. The run itself still counts as a success, so this is the alarm
	// for a mail relay or gateway that keeps refusing.
	jobItemFailures = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "keyosk_job_item_failures_total",
		Help: "Items a background job could not process and retries on its next run, by task.",
	}, []string{"task"})
)

// The background jobs, as the values of the task label of the job metrics.
// The label is not called job: Prometheus stamps its own job label on every
// scraped series and renames a clashing one to exported_job.
const (
	JobExpiryReminder = "expiry_reminder"
	JobProfileExpiry  = "profile_expiry"
	JobLimitSync      = "limit_sync"
	JobSessionCleanup = "session_cleanup"
	JobKeyRevocation  = "key_revocation"
	JobAuditPrune     = "audit_prune"
)

// JobStarted publishes the interval of a job whose loop is starting. Until
// the job first succeeds, its last success reads as now: a job that never
// succeeds then alerts after twice its interval, like one that stopped, where
// zero would alert on every restart and a missing series never would.
func JobStarted(job string, every time.Duration) {
	jobLastSuccess.WithLabelValues(job).SetToCurrentTime()
	jobInterval.WithLabelValues(job).Set(every.Seconds())
}

// JobSucceeded records that a run of the job finished without error.
func JobSucceeded(job string) {
	jobLastSuccess.WithLabelValues(job).SetToCurrentTime()
}

// JobItemFailed counts one item a run of the job could not process. The run
// goes on, still counts as a success when it gets through, and the next run
// retries the item.
func JobItemFailed(job string) {
	jobItemFailures.WithLabelValues(job).Inc()
}

// init pre-registers the label combinations so each series exists at zero from
// startup. A CounterVec otherwise emits nothing until first use, which makes a
// dashboard panel read "no data" whether Keyosk is idle or broken.
func init() {
	for _, action := range []string{"generate", "extend", "delete", "revoke"} {
		for _, outcome := range []string{"success", "provider_error", "store_error"} {
			KeyOperations.WithLabelValues(action, outcome)
		}
	}
	for _, source := range []string{SourceDashboard, SourceExtend, SourceSync} {
		KeysMarkedMissing.WithLabelValues(source)
	}
	// Session cleanup has no items; it either runs or fails as a whole.
	for _, job := range []string{JobExpiryReminder, JobProfileExpiry, JobLimitSync, JobKeyRevocation} {
		jobItemFailures.WithLabelValues(job)
	}
	prometheus.MustRegister(missingKeys, pendingRevocations)
}

// Handler serves the OpenMetrics format to scrapers that ask for it and falls
// back to the Prometheus text format otherwise.
func Handler() http.Handler {
	return promhttp.InstrumentMetricHandler(prometheus.DefaultRegisterer,
		promhttp.HandlerFor(prometheus.DefaultGatherer, promhttp.HandlerOpts{
			EnableOpenMetrics: true,
		}))
}

// RequireToken lets a request through only when it carries
// "Authorization: Bearer <token>", the way Prometheus sends a credential set
// with authorization.credentials_file. An empty token lets every request
// through, which keeps the endpoint as open as it was without one.
func RequireToken(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if token == "" {
			return next
		}
		// Comparing hashes keeps the compare constant-time in the length too.
		want := sha256.Sum256([]byte(token))
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scheme, got, ok := strings.Cut(r.Header.Get("Authorization"), " ")
			sum := sha256.Sum256([]byte(got))
			if !ok || !strings.EqualFold(scheme, "Bearer") ||
				subtle.ConstantTimeCompare(sum[:], want[:]) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// SetKeyGauges publishes the current key counts.
func SetKeyGauges(active, expiringWithin7d int) {
	activeKeys.Set(float64(active))
	expiringKeys.Set(float64(expiringWithin7d))
}

// The gauges counted from the database on every scrape, so they are exact
// however and wherever the rows they count were added or removed.
var (
	missingKeys = newCountedGauge("keyosk_keys_missing",
		"Keys marked as missing from the gateway, waiting out the grace period.")
	pendingRevocations = newCountedGauge("keyosk_revocations_pending",
		"Replaced keys whose revocation failed, waiting for the job that retries it.")
)

// CountMissingKeysWith sets how the keys_missing gauge counts the keys marked
// as missing. Until it is set, the gauge is left out.
func CountMissingKeysWith(count func(context.Context) (int, error)) {
	missingKeys.count.Store(&count)
}

// CountPendingRevocationsWith sets how the revocations_pending gauge counts
// the queued revocations. Until it is set, the gauge is left out.
func CountPendingRevocationsWith(count func(context.Context) (int, error)) {
	pendingRevocations.count.Store(&count)
}

// countedGauge is a gauge counted when it is scraped.
type countedGauge struct {
	name  string
	desc  *prometheus.Desc
	count atomic.Pointer[func(context.Context) (int, error)]
}

func newCountedGauge(name, help string) *countedGauge {
	return &countedGauge{name: name, desc: prometheus.NewDesc(name, help, nil, nil)}
}

func (g *countedGauge) Describe(ch chan<- *prometheus.Desc) { ch <- g.desc }

// Collect leaves the gauge out of a scrape whose count fails, rather than
// failing the scrape or reporting a count it does not have.
func (g *countedGauge) Collect(ch chan<- prometheus.Metric) {
	count := g.count.Load()
	if count == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	n, err := (*count)(ctx)
	if err != nil {
		slog.Error("metrics: count for a gauge", "metric", g.name, "err", err)
		return
	}
	ch <- prometheus.MustNewConstMetric(g.desc, prometheus.GaugeValue, float64(n))
}

// statusRecorder captures the status code for the middleware.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Middleware records request counts and latency.
//
// routeOf must return the route *template* (e.g. "/admin/users/{id}/profile")
// rather than the concrete path, or every user id would create a new time
// series and blow up cardinality.
func Middleware(routeOf func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

			next.ServeHTTP(rec, r)

			route := routeOf(r)
			if route == "" {
				route = "other"
			}
			requestsTotal.WithLabelValues(route, r.Method, strconv.Itoa(rec.status)).Inc()
			requestDuration.WithLabelValues(route).Observe(time.Since(start).Seconds())
		})
	}
}
