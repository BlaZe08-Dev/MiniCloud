package api

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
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
}

// Option configures NewServer.
type Option func(*Server)

// WithLocalOnly sets the local-only decision. The default is false: the node routes are not
// registered and the V1 shapes are kept.
func WithLocalOnly(localOnly bool) Option {
	return func(s *Server) { s.localOnly = localOnly }
}

// WithAuth turns on API client authentication (ADR-0025 slice V3-2b) with store as the token and
// client store. The caller passes it only with MINICLOUD_AUTH_MODE=on.
func WithAuth(store storage.AuthRepository) Option {
	return func(s *Server) { s.auth = store }
}

// NewServer configures an HTTP server with route pattern matching, limits, and timeouts.
func NewServer(addr string, coord *coordinator.Service, opts ...Option) *Server {
	mux := http.NewServeMux()
	h := NewHandler(coord)

	s := &Server{
		mux:     mux,
		handler: h,
	}
	for _, opt := range opts {
		opt(s)
	}
	h.localOnly = s.localOnly
	h.auth = s.auth
	s.registerRoutes()

	// Apply global middleware: Panic Recovery and Request Size Limit (1 MiB). With auth, the token
	// check sits outside the request deadline with its own deadline (ADR-0025 Section 5.3).
	var handler http.Handler = mux
	handler = maxBytesMiddleware(MaxRequestSizeBytes)(handler)
	handler = requestDeadlineMiddleware(RequestTimeout)(handler)
	if s.auth != nil {
		handler = s.authMiddleware(handler)
	}
	handler = recoveryMiddleware(handler)

	s.httpServer = &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	return s
}

// routeAccess lists the scopes that may call a route under MINICLOUD_AUTH_MODE=on (ADR-0025 Section
// 7.1); any one of them is enough. open routes need no credential: health, and until V3-2c the worker
// and node write routes, which have no credential system yet (the loopback rule still applies).
type routeAccess struct {
	open  bool
	anyOf []string
}

var (
	openRoute   = routeAccess{open: true}
	nodeRoute   = routeAccess{open: true} // V3-2c: node certificate
	submitRoute = routeAccess{anyOf: []string{storage.ScopeJobsSubmit}}
	readRoute   = routeAccess{anyOf: []string{storage.ScopeJobsRead, storage.ScopeJobsReadAll}}
	cancelRoute = routeAccess{anyOf: []string{storage.ScopeJobsCancel, storage.ScopeJobsCancelAll}}
	clusterRead = routeAccess{anyOf: []string{storage.ScopeClusterRead}}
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

	// Public Client Job API
	s.handle("POST /v1/jobs", submitRoute, s.handler.HandleSubmitJob)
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

	// Node routes (ADR-0022 Section 4.4): registered only when local-only; otherwise the router's
	// normal 404 for an unknown route applies.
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
	}
}

// Handler returns the underlying http.Handler (useful for httptest.Server in tests).
func (s *Server) Handler() http.Handler {
	return s.httpServer.Handler
}

// Start listens and serves on the configured address.
func (s *Server) Start() error {
	return s.httpServer.ListenAndServe()
}

// Serve accepts incoming connections on the listener ln.
func (s *Server) Serve(ln net.Listener) error {
	return s.httpServer.Serve(ln)
}

// Shutdown gracefully stops the HTTP server without interrupting in-flight requests.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}
