package api

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

const (
	// MaxRequestSizeBytes enforces 1 MiB max body size on incoming HTTP requests.
	MaxRequestSizeBytes = 1024 * 1024

	// RequestTimeout bounds how long one request may wait on the repository. It sits below the
	// server WriteTimeout so a half-open database connection yields a 503 instead of a hung
	// request (F-4e-2). A handler that outlives it sees context.DeadlineExceeded, which
	// mapDomainErrorToHTTP maps to 503 SERVICE_UNAVAILABLE.
	RequestTimeout = 8 * time.Second

	// DefaultReadHeaderTimeout bounds the time allowed to read request headers (mitigates Slowloris, SEC-009).
	DefaultReadHeaderTimeout = 2 * time.Second
)

// Server wraps the standard library net/http Server for the MiniCloud coordinator.
type Server struct {
	httpServer *http.Server
	mux        *http.ServeMux
	handler    *Handler
	// localOnly is the startup decision of ADR-0022 Section 4.4 (config.IsLocalOnlyAddr). It is
	// fixed at construction and never recomputed or read from a request.
	localOnly bool
	// auth is set by WithAuth (MINICLOUD_AUTH_MODE=on): bearer tokens are checked by authMiddleware
	// and the admin routes are registered. nil (off) keeps every route as it was.
	auth storage.AuthRepository
	// access maps every registered route pattern to the scopes that may call it (routeAccess).
	access map[string]routeAccess
	// issuer signs node certificates (WithNodeIssuer); with auth on, the enroll routes need it.
	issuer *pki.Issuer
	// rateLimiter caps per-client POST /v1/jobs submissions (WithRateLimit, ADR-0025 Section 8.1).
	rateLimiter *RateLimiter
	// stopFlush ends the periodic auth-failure flush started by Start or Serve (closed by Shutdown).
	stopFlush chan struct{}
	flushOnce sync.Once
	stopOnce  sync.Once
}

// Option configures NewServer.
type Option func(*Server)

// WithLocalOnly sets the local-only decision. The default is false: the node routes are not
// registered and the V1 shapes are kept.
func WithLocalOnly(localOnly bool) Option {
	return func(s *Server) { s.localOnly = localOnly }
}

// WithAuth turns on authentication (ADR-0025 slices V3-2b, V3-2c) with store as the token, client
// and node credential store: bearer tokens for client routes, node certificates for worker and node
// routes, and the node routes served whatever the address (AM-3). The caller passes it only with
// MINICLOUD_AUTH_MODE=on.
func WithAuth(store storage.AuthRepository) Option {
	return func(s *Server) { s.auth = store }
}

// WithNodeIssuer gives the server the MiniCloud CA that signs node certificates; with WithAuth it
// registers POST /v1/enroll and POST /v1/enroll/renew.
func WithNodeIssuer(iss *pki.Issuer) Option {
	return func(s *Server) { s.issuer = iss }
}

// WithRateLimit enables per-client token bucket rate limiting on POST /v1/jobs (ADR-0025 Section 8.1).
func WithRateLimit(rps, burst int) Option {
	return func(s *Server) { s.rateLimiter = NewRateLimiter(rps, burst, nil) }
}

// WithRateLimiter sets a custom RateLimiter (for deterministic clock testing).
func WithRateLimiter(rl *RateLimiter) Option {
	return func(s *Server) { s.rateLimiter = rl }
}

// WithConnLimiter reports failed authentications to c, the limiter that wraps the server's listeners,
// and connects its metrics (ADR-0028 Section 18.4).
func WithConnLimiter(c *ConnLimiter) Option {
	return func(s *Server) { s.handler.connLimiter = c }
}

// NewServer configures an HTTP server with route pattern matching, limits, and timeouts.
func NewServer(addr string, coord *coordinator.Service, opts ...Option) *Server {
	mux := http.NewServeMux()
	h := NewHandler(coord)

	s := &Server{
		mux:       mux,
		handler:   h,
		stopFlush: make(chan struct{}),
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.auth != nil {
		s.localOnly = true // with auth on the node routes are served regardless of address (ADR-0025 AM-3)
	}
	h.localOnly = s.localOnly
	h.auth = s.auth
	h.issuer = s.issuer
	h.rateLimiter = s.rateLimiter
	s.registerRoutes()
	if h.metrics.reg != nil {
		s.registerMetrics()
	}

	// Apply global middleware: Panic Recovery and Request Size Limit (1 MiB). With auth, the token
	// check sits outside the request deadline with its own deadline (ADR-0025 Section 5.3).
	var handler http.Handler = mux
	handler = maxBytesMiddleware(MaxRequestSizeBytes)(handler)
	handler = requestDeadlineMiddleware(RequestTimeout)(handler)
	if s.auth != nil {
		handler = s.authMiddleware(handler)
	}
	handler = recoveryMiddleware(handler)
	if h.metrics.reg != nil {
		handler = s.metricsMiddleware(handler) // outermost: it also counts the 500 of a recovered panic
	}

	s.httpServer = &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	if h.connLimiter != nil {
		s.httpServer.ConnState = func(c net.Conn, st http.ConnState) { h.connLimiter.countRejectedCert(c, st, h.issuer) }
	}

	return s
}

// routeAccess says who may call a route under MINICLOUD_AUTH_MODE=on (ADR-0025 Sections 3.1 and
// 7): open routes need no credential in the middleware (health; POST /v1/enroll, whose enrollment
// token is checked by its handler); node routes need an approved node certificate (pendingOK: a
// pending one too); otherwise a client token with any one of anyOf.
type routeAccess struct {
	open      bool
	node      bool
	pendingOK bool
	anyOf     []string
}

var (
	openRoute   = routeAccess{open: true}
	nodeRoute   = routeAccess{node: true}
	statusRoute = routeAccess{node: true, pendingOK: true}
	submitRoute = routeAccess{anyOf: []string{storage.ScopeJobsSubmit}}
	readRoute   = routeAccess{anyOf: []string{storage.ScopeJobsRead, storage.ScopeJobsReadAll}}
	cancelRoute = routeAccess{anyOf: []string{storage.ScopeJobsCancel, storage.ScopeJobsCancelAll}}
	clusterRead = routeAccess{anyOf: []string{storage.ScopeClusterRead}}
	auditRead   = routeAccess{anyOf: []string{storage.ScopeAuditRead}}
	adminRoute  = routeAccess{anyOf: []string{storage.ScopeAdmin}}
)

// handle registers one route and records who may call it, so no route exists without an entry.
func (s *Server) handle(pattern string, a routeAccess, h http.HandlerFunc) {
	if s.access == nil {
		s.access = make(map[string]routeAccess)
	}
	s.access[pattern] = a
	s.mux.HandleFunc(pattern, h)
}

func (s *Server) registerRoutes() {
	// Health and Readiness
	s.handle("GET /healthz", openRoute, s.handler.HandleHealthz)
	s.handle("GET /readyz", openRoute, s.handler.HandleReadyz)
	if s.handler.metrics.reg != nil {
		s.handle(MetricsRoute, metricsRead, s.handler.HandleMetrics) // ADR-0028 Section 5
	}

	// Public Client Job API
	s.handle("POST /v1/jobs", submitRoute, s.handler.HandleSubmitJob)
	s.handle("GET /v1/jobs", readRoute, s.handler.HandleListJobs)
	s.handle("GET /v1/jobs/{id}", readRoute, s.handler.HandleGetJob)
	s.handle("GET /v1/jobs/{id}/attempts", readRoute, s.handler.HandleListAttempts)
	s.handle("POST /v1/jobs/{id}/cancel", cancelRoute, s.handler.HandleCancelJob)
	s.handle("GET /v1/workers", clusterRead, s.handler.HandleListWorkers)

	// Worker Coordination Protocol
	s.handle("POST /v1/workers/register", nodeRoute, s.handler.HandleRegisterWorker)
	s.handle("POST /v1/workers/{id}/heartbeat", nodeRoute, s.handler.HandleWorkerHeartbeat)
	s.handle("POST /v1/workers/{id}/poll", nodeRoute, s.handler.HandlePollWork)
	s.handle("POST /v1/jobs/{id}/attempts/{attempt_id}/result", nodeRoute, s.handler.HandleReportResult)
	s.handle("POST /v1/jobs/{id}/attempts/{attempt_id}/renew", nodeRoute, s.handler.HandleRenewLease)
	s.handle("POST /v1/jobs/{id}/attempts/{attempt_id}/decline", nodeRoute, s.handler.HandleDecline)

	// Node routes (ADR-0022 Section 4.4): registered only when local-only (always with auth on, AM-3);
	// otherwise the router's normal 404 for an unknown route applies.
	if s.localOnly {
		s.handle("POST /v1/nodes/register", nodeRoute, s.handler.HandleRegisterNode)
		s.handle("POST /v1/nodes/{node_id}/telemetry", nodeRoute, s.handler.HandleNodeTelemetry)
		s.handle("GET /v1/nodes", clusterRead, s.handler.HandleListNodes)
		s.handle("GET /v1/nodes/{node_id}", clusterRead, s.handler.HandleGetNode)
	}

	// Admin routes (ADR-0025 Section 5.4): only with auth on.
	if s.auth != nil {
		s.handle("POST /v1/admin/clients", adminRoute, s.handler.HandleCreateClient)
		s.handle("GET /v1/admin/clients", adminRoute, s.handler.HandleListClients)
		s.handle("POST /v1/admin/clients/{id}/disable", adminRoute, s.handler.HandleDisableClient)
		s.handle("POST /v1/admin/tokens", adminRoute, s.handler.HandleCreateToken)
		s.handle("GET /v1/admin/tokens", adminRoute, s.handler.HandleListTokens)
		s.handle("POST /v1/admin/tokens/{id}/revoke", adminRoute, s.handler.HandleRevokeToken)
		s.handle("POST /v1/admin/enroll-tokens", adminRoute, s.handler.HandleCreateEnrollToken)
		s.handle("POST /v1/admin/enroll-tokens/{id}/revoke", adminRoute, s.handler.HandleRevokeEnrollToken)
		s.handle("GET /v1/admin/nodes/credentials", adminRoute, s.handler.HandleListNodeCredentials)
		s.handle("POST /v1/admin/nodes/{node_id}/approve", adminRoute, s.handler.HandleApproveNode)
		s.handle("POST /v1/admin/nodes/{node_id}/revoke", adminRoute, s.handler.HandleRevokeNode)
		s.handle("GET /v1/admin/audit", auditRead, s.handler.HandleListAudit)
		s.handle("POST /v1/admin/workers/{id}/drain", adminRoute, s.handler.HandleDrainWorker)     // ADR-0026 OD-49 A
		s.handle("POST /v1/admin/workers/{id}/undrain", adminRoute, s.handler.HandleUndrainWorker) // ADR-0026 OD-49 A
		s.handle("GET /v1/enroll/status", statusRoute, s.handler.HandleEnrollStatus)
		if s.issuer != nil {
			s.handle("POST /v1/enroll", openRoute, s.handler.HandleEnroll)
			s.handle("POST /v1/enroll/renew", nodeRoute, s.handler.HandleEnrollRenew)
		}
	}
}

// Handler returns the underlying http.Handler (useful for httptest.Server in tests).
func (s *Server) Handler() http.Handler {
	return s.httpServer.Handler
}

// Start listens and serves on the configured address.
func (s *Server) Start() error {
	s.flushOnce.Do(func() { go s.flushAuthFailures() })
	return s.httpServer.ListenAndServe()
}

// Serve accepts incoming connections on the listener ln.
func (s *Server) Serve(ln net.Listener) error {
	s.flushOnce.Do(func() { go s.flushAuthFailures() })
	return s.httpServer.Serve(ln)
}

// Shutdown gracefully stops the HTTP server without interrupting in-flight requests, then logs the
// authentication failures still counted but not yet logged (F-V3-2f-2).
func (s *Server) Shutdown(ctx context.Context) error {
	err := s.httpServer.Shutdown(ctx)
	s.stopOnce.Do(func() { close(s.stopFlush) })
	s.handler.authFails.flush()
	return err
}

// flushAuthFailures logs the pending authentication-failure counts every AuthFailureLogInterval
// until Shutdown.
func (s *Server) flushAuthFailures() {
	t := time.NewTicker(AuthFailureLogInterval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.handler.authFails.flush()
		case <-s.stopFlush:
			return
		}
	}
}
