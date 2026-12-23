package api

import (
	"bytes"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// GET /metrics (ADR-0028 Section 5, slice V3-5c): the API series of Section 5.2 and the endpoint.

// MetricsRoute is the route pattern of the metrics endpoint.
const MetricsRoute = "GET /metrics"

// metricsRead is the access of GET /metrics with auth on: metrics:read (admin implies it); a node
// certificate gets 403, no credential 401 (Section 5.3). With auth off the route is open like every
// other one; the coordinator is then loopback-only (OD-40 A).
var metricsRead = routeAccess{anyOf: []string{storage.ScopeMetricsRead}}

// Auth-failure kinds and reasons (minicloud_auth_failures_total). The reasons are the fixed causes
// the auth code already logs; anything else (a wrapped error) is counted as "other".
const (
	authKindToken  = "token"
	authKindCert   = "cert"
	authKindEnroll = "enroll"
)

var authReasons = []string{
	causeMissing, "malformed",
	storage.ErrTokenUnknown.Error(), storage.ErrTokenExpired.Error(), storage.ErrTokenRevoked.Error(), storage.ErrTokenClientDisabled.Error(),
	causeCertNoNode, storage.ErrCredentialUnknown.Error(), storage.ErrCredentialRevoked.Error(), causeCertNodeMismatch,
	causeEnrollMalformed, storage.ErrEnrollTokenInvalid.Error(), storage.ErrCredentialNotApproved.Error(),
}

// Rate-limit names (minicloud_rate_limited_total): the ADR-0025 Section 8 limits that answer a request.
const (
	limitSubmitRate     = "submit_rate"      // 429 RATE_LIMITED, Section 8.1
	limitClientOpenJobs = "client_open_jobs" // 429 QUEUE_LIMIT, Section 8.1
	limitGlobalOpenJobs = "global_open_jobs" // 503 QUEUE_FULL, Section 8.2
)

// apiMetrics are the API series. Nil fields (no WithMetrics) do nothing.
type apiMetrics struct {
	reg            *metrics.Registry
	requests       *metrics.Vec
	duration       *metrics.Histogram
	authFailures   *metrics.Vec
	rateLimited    *metrics.Vec
	addressLimited *metrics.Vec // counted by connLimiter (ADR-0028 Section 18.4)
	evictions      *metrics.Vec // counted by connLimiter (ADR-0028 Section 18.4)
}

// WithMetrics registers the API series on reg and serves reg on GET /metrics.
func WithMetrics(reg *metrics.Registry) Option {
	return func(s *Server) { s.handler.metrics.reg = reg }
}

// registerMetrics creates the API series once every route is registered, so the route label's
// closed set is exactly the route table.
func (s *Server) registerMetrics() {
	m := &s.handler.metrics
	reg := m.reg
	routes := make([]string, 0, len(s.access))
	for p := range s.access {
		routes = append(routes, p)
	}
	slices.Sort(routes)
	route := metrics.Label{Name: "route", Values: routes}
	m.requests = reg.NewCounter("minicloud_http_requests_total", "HTTP requests by route pattern and status code.",
		route, metrics.Label{Name: "code"})
	m.duration = reg.NewHistogram("minicloud_http_request_duration_seconds", "HTTP request duration by route pattern.",
		metrics.DefaultBuckets, route)
	m.authFailures = reg.NewCounter("minicloud_auth_failures_total", "Refused credentials by kind and cause.",
		metrics.Label{Name: "kind", Values: []string{authKindToken, authKindCert, authKindEnroll}},
		metrics.Label{Name: "reason", Values: authReasons})
	m.rateLimited = reg.NewCounter("minicloud_rate_limited_total", "Requests refused by a client or global limit.",
		metrics.Label{Name: "limit", Values: []string{limitSubmitRate, limitClientOpenJobs, limitGlobalOpenJobs}})
	m.addressLimited = reg.NewCounter("minicloud_address_limited_total", "Connections closed at accept by a connection limit or a ban.",
		metrics.Label{Name: "reason", Values: []string{limitedConns, limitedBanned, limitedCap}})
	m.evictions = reg.NewCounter("minicloud_limit_table_evictions_total", "Entries evicted from the full per-address limit table.",
		metrics.Label{Name: "kind", Values: []string{evictedIdle, evictedExpiredBan, evictedActiveBan}})
	if c := s.handler.connLimiter; c != nil {
		c.limited, c.evictions = m.addressLimited, m.evictions
	}
}

// metricsMiddleware counts every request by its registered route pattern (never the raw path, so
// IDs never become labels; an unknown route is "other") and status code.
func (s *Server) metricsMiddleware(next http.Handler) http.Handler {
	m := &s.handler.metrics
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		_, pattern := s.mux.Handler(r)
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		m.requests.Inc(pattern, codeLabel(rec.status))
		m.duration.ObserveSince(start, pattern)
	})
}

func codeLabel(status int) string {
	if status == 0 {
		return "200" // nothing written: net/http answers 200
	}
	if status < 100 || status > 599 {
		return metrics.Other
	}
	return strconv.Itoa(status)
}

// statusRecorder keeps the first status code written.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// HandleMetrics serves GET /metrics. It reads only memory: the gauges that need the database are
// served from the coordinator's cache (coordinator.MetricsRefreshInterval).
func (h *Handler) HandleMetrics(w http.ResponseWriter, r *http.Request) {
	var b bytes.Buffer
	if _, err := h.metrics.reg.WriteTo(&b); err != nil {
		h.writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", metrics.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b.Bytes())
}
