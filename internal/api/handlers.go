package api

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/logsafe"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/jackc/pgx/v5/pgconn"
)

func isConnectionOrTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// PostgreSQL Class 08 — Connection Exception, Class 57 — Operator Intervention (57014 statement_timeout, 57P01/2/3), or 55P03 lock_not_available
		if strings.HasPrefix(pgErr.Code, "08") || strings.HasPrefix(pgErr.Code, "57") || pgErr.Code == "55P03" {
			return true
		}
	}
	errMsg := strings.ToLower(err.Error())
	if strings.Contains(errMsg, "connection refused") ||
		strings.Contains(errMsg, "failed to connect") ||
		strings.Contains(errMsg, "dial tcp") ||
		strings.Contains(errMsg, "closed pool") ||
		strings.Contains(errMsg, "broken pipe") ||
		strings.Contains(errMsg, "connection reset") ||
		strings.Contains(errMsg, "driver: bad connection") {
		return true
	}
	return false
}

const maxIdentifierLength = 128

// ValidIdentifier is the identifier rule of the API ([A-Za-z0-9_-], 1 to 128 bytes), for callers
// outside the package that create names the API must accept later (coordinator admin bootstrap).
func ValidIdentifier(id string) bool { return isValidIdentifier(id) }

func isValidIdentifier(id string) bool {
	if len(id) == 0 || len(id) > maxIdentifierLength {
		return false
	}
	for i := 0; i < len(id); i++ {
		b := id[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-' {
			continue
		}
		return false
	}
	return true
}

// ErrorResponse represents the standardized JSON error envelope.
type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

// writeJSON writes data as a JSON response.
//
// No HTML or JavaScript escaping (SEC-067): with it on, < > & become 6-byte escapes and
// U+2028/U+2029 double in size, so a valid payload under 64 KiB could reach the worker over the
// 64 KiB check in executor.Registry.Execute. The change is JSON-equivalent. X-Content-Type-Options:
// nosniff is the guard that keeps raw < and > safe in an application/json body. It is set here,
// before WriteHeader, and nowhere else in internal/api.
//
// The escaping is chosen here, not by the Go version (GO-127): from go1.27 the v1 Encoder runs on
// encoding/json/v2 and SetEscapeHTML(false) no longer turns off U+2028/U+2029 escaping, which
// broke SEC-067 again. v1 options keep the rest of the /v1 wire format (field names, omitempty,
// nil slices and maps as null); the two escape options are the only change from v1.
func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	b, err := jsonv2.Marshal(data, json.DefaultOptionsV1(), jsontext.EscapeForHTML(false), jsontext.EscapeForJS(false))
	if err != nil {
		return // as before: an encoding error writes no body
	}
	_, _ = w.Write(append(b, '\n')) // trailing newline, as json.Encoder wrote
}

// decodeJSONBody decodes a /v1 request body into v (OD-27, ADR-0004 amendment 2026-12-02). The body
// must be exactly one JSON value with unique member names; names equal under v1's case-insensitive
// matching count as duplicates. UnmarshalRead reads to EOF, so trailing data, including padding past
// the MaxBytesReader limit, is an error. Every other v1 semantic comes from DefaultOptionsV1: unknown
// members ignored, case-insensitive names, invalid UTF-8 replaced by U+FFFD. Callers map any error
// to the fixed MALFORMED_JSON message, so decoder text never reaches the client. opts are added last,
// so a caller can tighten one path (submit uses AllowInvalidUTF8(false), C3b).
func decodeJSONBody(r *http.Request, v any, opts ...jsonv2.Options) error {
	return jsonv2.UnmarshalRead(r.Body, v, append([]jsonv2.Options{json.DefaultOptionsV1(), jsontext.AllowDuplicateNames(false)}, opts...)...)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	if w.Header().Get("Retry-After") == "" {
		switch {
		case status == http.StatusServiceUnavailable && (code == "SERVICE_UNAVAILABLE" || code == "QUEUE_FULL"):
			w.Header().Set("Retry-After", "1")
		case status == http.StatusTooManyRequests && (code == "RATE_LIMITED" || code == "QUEUE_LIMIT"):
			w.Header().Set("Retry-After", "1")
		}
	}
	writeJSON(w, status, ErrorResponse{
		Error: ErrorDetail{
			Code:    code,
			Message: message,
		},
	})
}

func mapDomainErrorToHTTP(err error) (status int, code string, msg string) {
	if isConnectionOrTimeoutError(err) {
		slog.Error("database outage or connection failure", logsafe.Err(err))
		return http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "service temporarily unavailable"
	}

	switch {
	case errors.Is(err, domain.ErrJobNotFound):
		return http.StatusNotFound, "JOB_NOT_FOUND", err.Error()
	case errors.Is(err, domain.ErrAttemptNotFound):
		return http.StatusNotFound, "ATTEMPT_NOT_FOUND", err.Error()
	case errors.Is(err, domain.ErrWorkerNotFound):
		return http.StatusNotFound, "WORKER_NOT_FOUND", err.Error()
	case errors.Is(err, domain.ErrWorkerMismatch):
		return http.StatusForbidden, "WORKER_MISMATCH", err.Error()
	case errors.Is(err, domain.ErrLeaseExpired):
		return http.StatusConflict, "LEASE_EXPIRED", err.Error()
	case errors.Is(err, domain.ErrStaleAttempt):
		return http.StatusConflict, "STALE_ATTEMPT_REJECTED", err.Error()
	case errors.Is(err, domain.ErrJobAlreadyTerminal):
		return http.StatusConflict, "JOB_ALREADY_TERMINAL", err.Error()
	case errors.Is(err, domain.ErrDeclineNotAllowed):
		return http.StatusConflict, "DECLINE_NOT_ALLOWED", domain.ErrDeclineNotAllowed.Error()
	case errors.Is(err, domain.ErrUnknownTaskType):
		return http.StatusBadRequest, "UNKNOWN_TASK_TYPE", err.Error()
	case errors.Is(err, domain.ErrPayloadTooLarge):
		return http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", err.Error()
	case errors.Is(err, domain.ErrOutputTooLarge):
		return http.StatusBadRequest, "OUTPUT_TOO_LARGE", err.Error()
	case errors.Is(err, domain.ErrNoQueuedJobs):
		return http.StatusNoContent, "NO_QUEUED_JOBS", err.Error()
	case errors.Is(err, domain.ErrNoWorkersAvailable):
		return http.StatusServiceUnavailable, "NO_WORKERS_AVAILABLE", err.Error()
	case errors.Is(err, domain.ErrWorkerUnhealthy):
		return http.StatusServiceUnavailable, "WORKER_UNHEALTHY", err.Error()
	case errors.Is(err, domain.ErrInvalidRequest):
		return http.StatusBadRequest, "INVALID_REQUEST", err.Error()
	case errors.Is(err, domain.ErrJobNotQueued):
		return http.StatusConflict, "JOB_NOT_QUEUED", err.Error()
	case errors.Is(err, domain.ErrWorkerTaskUnsupported):
		return http.StatusBadRequest, "WORKER_TASK_UNSUPPORTED", err.Error()
	case errors.Is(err, domain.ErrWorkerNoCapacity):
		return http.StatusConflict, "WORKER_NO_CAPACITY", err.Error()
	// Node codes (ADR-0022 Sections 4.1 and 4.2). The 409 and 429 RATE_LIMITED bodies are opaque:
	// they do not say what is stored.
	case errors.Is(err, domain.ErrNodeNotFound):
		return http.StatusNotFound, "NODE_NOT_FOUND", "node not found"
	case errors.Is(err, domain.ErrTelemetryOutOfOrder):
		return http.StatusConflict, "TELEMETRY_OUT_OF_ORDER", "telemetry report out of order"
	case errors.Is(err, domain.ErrNodeRateLimited):
		return http.StatusTooManyRequests, "RATE_LIMITED", "node hardware update rate limited"
	case errors.Is(err, domain.ErrUnsupportedContractVersion):
		return http.StatusBadRequest, "UNSUPPORTED_CONTRACT_VERSION", "unsupported contract_version"
	case errors.Is(err, domain.ErrNodeLimitReached):
		return http.StatusTooManyRequests, "NODE_LIMIT_REACHED", "node limit reached"
	// Queue limits (ADR-0025 Section 8, slice V3-2e).
	case errors.Is(err, coordinator.ErrQueueLimit):
		return http.StatusTooManyRequests, "QUEUE_LIMIT", err.Error()
	case errors.Is(err, coordinator.ErrQueueFull):
		return http.StatusServiceUnavailable, "QUEUE_FULL", err.Error()
	// Admin codes (ADR-0025 Section 5.4, slice V3-2b).
	case errors.Is(err, storage.ErrClientNotFound):
		return http.StatusNotFound, "CLIENT_NOT_FOUND", err.Error()
	case errors.Is(err, storage.ErrClientExists):
		return http.StatusConflict, "CLIENT_EXISTS", err.Error()
	case errors.Is(err, storage.ErrClientDisabled):
		return http.StatusConflict, "CLIENT_DISABLED", err.Error()
	case errors.Is(err, storage.ErrTokenNotFound):
		return http.StatusNotFound, "TOKEN_NOT_FOUND", err.Error()
	// Enrollment and node codes (ADR-0025 Sections 6.2 and 6.3, slice V3-2c).
	case errors.Is(err, storage.ErrEnrollTokenNotFound):
		return http.StatusNotFound, "ENROLL_TOKEN_NOT_FOUND", err.Error()
	case errors.Is(err, storage.ErrNodeAlreadyEnrolled):
		return http.StatusConflict, "NODE_ALREADY_ENROLLED", err.Error()
	case errors.Is(err, storage.ErrNodeNotPending):
		return http.StatusConflict, "NODE_NOT_PENDING", err.Error()
	// The request's context was cancelled: the client hung up, for example a worker stopping its
	// in-flight lease renewal once the result is committed. Not a server fault, so not ERROR (V3-4e1).
	case errors.Is(err, context.Canceled):
		slog.Info("request cancelled before it finished", logsafe.Err(err))
		return http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error"
	default:
		var invErr *domain.InvalidStateTransitionError
		if errors.As(err, &invErr) {
			return http.StatusBadRequest, "INVALID_STATE_TRANSITION", invErr.Error()
		}
		slog.Error("internal server error", logsafe.Err(err))
		return http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error"
	}
}

// Handler holds dependencies for all API endpoints.
type Handler struct {
	coord *coordinator.Service
	// localOnly mirrors Server.localOnly: node routes served, node_id visible and accepted.
	localOnly bool
	// auth mirrors Server.auth: the admin routes' store; nil with MINICLOUD_AUTH_MODE=off.
	auth storage.AuthRepository
	// issuer mirrors Server.issuer (node certificates).
	issuer *pki.Issuer
	// rateLimiter mirrors Server.rateLimiter (per-client submit rate limit).
	rateLimiter *RateLimiter
	// bindMu makes the worker binding check and the registration one step on this coordinator, so two
	// nodes cannot both bind one new worker ID (ADR-0025 Section 6.3).
	bindMu sync.Mutex
	// authFails samples the authentication-failure log (ADR-0025 Section 9.1).
	authFails failureLog
	// connLimiter bans addresses after failed authentications (WithConnLimiter); nil: none.
	connLimiter *ConnLimiter
	// metrics are the API series of ADR-0028 Section 5.2 (metrics.go); no-ops without WithMetrics.
	metrics apiMetrics
}

func NewHandler(coord *coordinator.Service) *Handler {
	return &Handler{coord: coord}
}

// SubmitJobRequest defines the JSON schema for POST /v1/jobs.
// If max_attempts is omitted or null, it defaults to MINICLOUD_DEFAULT_MAX_ATTEMPTS (3 unless
// configured; valid range: 1..20).
// If timeout_seconds is omitted or null, it defaults to 60 (valid range: 1..86400).
type SubmitJobRequest struct {
	TaskType       string          `json:"task_type"`
	Payload        json.RawMessage `json:"payload"`
	TimeoutSeconds *int            `json:"timeout_seconds"`
	MaxAttempts    *int            `json:"max_attempts"`
	// Requirements is decoded again by decodeRequirements (ADR-0023 Section 4.1, OV-11): unknown members
	// are rejected inside it, while the top level keeps ignoring them (OD-27).
	Requirements json.RawMessage `json:"requirements"`
}

// decodeRequirements decodes the raw requirements member in two passes. The first is tolerant of
// unknown members and fails on a wrong type, a duplicate name or invalid UTF-8 (MALFORMED_JSON); the
// second rejects an unknown member, the only error left (INVALID_REQUEST, so a typo such as
// "memroy_mb" is not silently dropped). Absent, null and {} mean no requirement. Range and os/arch
// checks are Requirements.Validate, run by the service.
func decodeRequirements(raw json.RawMessage) (req *domain.Requirements, malformed bool, unknown bool) {
	if t := strings.TrimSpace(string(raw)); t == "" || t == "null" {
		return nil, false, false
	}
	opts := []jsonv2.Options{json.DefaultOptionsV1(), jsontext.AllowDuplicateNames(false), jsontext.AllowInvalidUTF8(false)}
	var r domain.Requirements
	if err := jsonv2.Unmarshal(raw, &r, opts...); err != nil {
		return nil, true, false
	}
	var strict domain.Requirements
	if err := jsonv2.Unmarshal(raw, &strict, append(opts, jsonv2.RejectUnknownMembers(true))...); err != nil {
		return nil, false, true
	}
	return &r, false, false
}

func (h *Handler) HandleSubmitJob(w http.ResponseWriter, r *http.Request) {
	if h.rateLimiter != nil {
		if p := principalFrom(r.Context()); p != nil && p.ClientID != "" {
			if allowed, retryAfter := h.rateLimiter.Allow(p.ClientID); !allowed {
				h.metrics.rateLimited.Inc(limitSubmitRate)
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "rate limit exceeded")
				return
			}
		}
	}

	var req SubmitJobRequest
	// Invalid UTF-8 anywhere, including inside the raw payload, is rejected here only: payload is stored
	// and echoed byte for byte, so accepting it made GET /v1/jobs/{id} invalid JSON (OD 2026-12-03, C3b).
	if err := decodeJSONBody(r, &req, jsontext.AllowInvalidUTF8(false)); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	// container:submit (ADR-0025 Section 7.4, OD-41 B): after authentication, before any validation,
	// so a client without it learns nothing about the payload rules or the allowlist.
	if p := principalFrom(r.Context()); p != nil && req.TaskType == storage.ContainerTaskType && !p.Has(storage.ScopeContainerSubmit) {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "task_type container needs the container:submit scope")
		return
	}

	if req.TaskType == "" {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "task_type is required")
		return
	}

	maxAttempts := h.coord.DefaultMaxAttempts()
	if req.MaxAttempts != nil {
		if *req.MaxAttempts < coordinator.MinMaxAttempts || *req.MaxAttempts > coordinator.MaxMaxAttempts {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", fmt.Sprintf("max_attempts must be between %d and %d", coordinator.MinMaxAttempts, coordinator.MaxMaxAttempts))
			return
		}
		maxAttempts = *req.MaxAttempts
	}

	timeoutSec := coordinator.DefaultTimeoutSeconds
	if req.TimeoutSeconds != nil {
		if *req.TimeoutSeconds < coordinator.MinTimeoutSeconds || *req.TimeoutSeconds > coordinator.MaxTimeoutSeconds {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", fmt.Sprintf("timeout_seconds must be between %d and %d", coordinator.MinTimeoutSeconds, coordinator.MaxTimeoutSeconds))
			return
		}
		timeoutSec = *req.TimeoutSeconds
	}

	requirements, malformed, unknown := decodeRequirements(req.Requirements)
	if malformed {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	if unknown {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "requirements has an unknown member; known members are memory_mb, os and arch")
		return
	}

	job, err := h.coord.SubmitJobAs(r.Context(), ownerOf(r.Context()), req.TaskType, req.Payload, timeoutSec, maxAttempts, requirements)
	if err != nil {
		switch {
		case errors.Is(err, coordinator.ErrQueueLimit):
			h.metrics.rateLimited.Inc(limitClientOpenJobs)
		case errors.Is(err, coordinator.ErrQueueFull):
			h.metrics.rateLimited.Inc(limitGlobalOpenJobs)
		}
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}

	writeJSON(w, http.StatusCreated, h.jobView(job))
}

func (h *Handler) HandleGetJob(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	if !isValidIdentifier(jobID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid job id")
		return
	}

	job, err := h.coord.GetJob(r.Context(), jobID)
	if err == nil {
		err = ownerCheck(r.Context(), job, storage.ScopeJobsReadAll)
	}
	if err != nil {
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}

	writeJSON(w, http.StatusOK, h.jobView(job))
}

func (h *Handler) HandleListAttempts(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	if !isValidIdentifier(jobID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid job id")
		return
	}

	err := h.checkJobOwner(r.Context(), jobID, storage.ScopeJobsReadAll)
	var attempts []*domain.Attempt
	if err == nil {
		attempts, err = h.coord.ListAttempts(r.Context(), jobID)
	}
	if err != nil {
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}

	var views []AttemptResponse // stays nil (JSON null) when the repository returns nil, as before
	if attempts != nil {
		views = make([]AttemptResponse, 0, len(attempts))
	}
	for _, a := range attempts {
		views = append(views, newAttemptResponse(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"job_id":   jobID,
		"attempts": views,
	})
}

// AttemptResponse is the public /v1 view of an attempt (OD-28). It has no lease fields:
// lease_token_hash is storage-only and lease_token goes only to the claiming worker (ADR-0014).
type AttemptResponse struct {
	ID             string              `json:"id"`
	JobID          string              `json:"job_id"`
	AttemptNo      int                 `json:"attempt_no"`
	WorkerID       string              `json:"worker_id"`
	State          domain.AttemptState `json:"state"`
	StartedAt      time.Time           `json:"started_at"`
	FinishedAt     *time.Time          `json:"finished_at,omitempty"`
	LeaseExpiresAt *time.Time          `json:"lease_expires_at,omitempty"`
	ErrorClass     domain.ErrorClass   `json:"error_class,omitempty"`
	ExitCode       int                 `json:"exit_code"`
	Output         string              `json:"output"`
	Error          string              `json:"error,omitempty"`
}

func newAttemptResponse(a *domain.Attempt) AttemptResponse {
	return AttemptResponse{
		ID: a.ID, JobID: a.JobID, AttemptNo: a.AttemptNo, WorkerID: a.WorkerID, State: a.State,
		StartedAt: a.StartedAt, FinishedAt: a.FinishedAt, LeaseExpiresAt: a.LeaseExpiresAt,
		ErrorClass: a.ErrorClass, ExitCode: a.ExitCode, Output: a.Output, Error: a.Error,
	}
}

func (h *Handler) HandleCancelJob(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	if !isValidIdentifier(jobID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid job id")
		return
	}

	err := h.checkJobOwner(r.Context(), jobID, storage.ScopeJobsCancelAll)
	var job *domain.Job
	if err == nil {
		job, err = h.coord.CancelJob(r.Context(), jobID)
	}
	if err != nil {
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"job_id":  job.ID,
		"state":   job.State,
		"message": "cancellation processed",
	})
}

// workerWithNodeID is the local-only shape of a worker: node_id is always present, a string or
// null. The shallower NodeID field shadows the embedded omitempty one.
type workerWithNodeID struct {
	domain.Worker
	NodeID *string `json:"node_id"`
}

func (h *Handler) HandleListWorkers(w http.ResponseWriter, r *http.Request) {
	workers, err := h.coord.ListWorkers(r.Context())
	if err != nil {
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}

	// Copies are marshalled so a stored NodeID is stripped (not local-only: the V1 shape, key
	// absent, even if a row carries one after a rollback or a manual insert) or rendered as a string
	// or null (local-only) without touching the repository's values.
	out := make([]any, 0, len(workers))
	for _, wk := range workers {
		cp := *wk
		if h.localOnly {
			nid := cp.NodeID
			cp.NodeID = nil
			out = append(out, workerWithNodeID{Worker: cp, NodeID: nid})
		} else {
			cp.NodeID = nil
			out = append(out, cp)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workers": out,
	})
}

// registerWorkerRequest decodes the worker body with node_id kept as a raw JSON value, so a wrong
// type can never fail the whole request when the field must be ignored (audit A-01). The shallower
// RawNodeID shadows the embedded Worker.NodeID.
type registerWorkerRequest struct {
	domain.Worker
	RawNodeID json.RawMessage `json:"node_id"`
}

func (h *Handler) HandleRegisterWorker(w http.ResponseWriter, r *http.Request) {
	var req registerWorkerRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	worker := req.Worker
	worker.NodeID = nil

	if !isValidIdentifier(worker.ID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid worker id")
		return
	}

	// PostgreSQL text cannot hold a NUL byte; reject it for every backend rather than surface a
	// driver error as a 500 (F-4e-19).
	if strings.ContainsRune(worker.Version, 0) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "version must not contain NUL bytes")
		return
	}

	// node_id (ADR-0022 Section 4.3): ignored completely, whatever its type, unless the node routes
	// are served. When served: absent or null is NULL; a string must be a valid node ID; any other
	// type is 400.
	if h.localOnly {
		raw := strings.TrimSpace(string(req.RawNodeID))
		if raw != "" && raw != "null" {
			var id string
			if err := json.Unmarshal(req.RawNodeID, &id); err != nil {
				writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "node_id must be a string")
				return
			}
			if err := domain.ValidateNodeID(id); err != nil {
				writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid node_id")
				return
			}
			worker.NodeID = &id
		}
	}

	// With a node certificate (ADR-0025 Section 6.5): a body node_id must be the certificate's node, the
	// stored node is always the certificate's, and a worker ID bound to another node is refused.
	if p := nodePrincipal(r.Context()); p != nil {
		if worker.NodeID != nil && !callerIsNode(w, r, *worker.NodeID) {
			return
		}
		worker.NodeID = &p.NodeID
		h.bindMu.Lock()
		defer h.bindMu.Unlock()
		if existing, err := h.auth.GetWorker(r.Context(), worker.ID); err == nil && (existing.NodeID != nil && *existing.NodeID != p.NodeID) {
			writeError(w, http.StatusForbidden, "WORKER_MISMATCH", "the worker is bound to another node")
			return
		} else if err != nil && !errors.Is(err, domain.ErrWorkerNotFound) {
			h.writeErr(w, err)
			return
		}
	}

	if err := h.coord.RegisterWorker(r.Context(), &worker); err != nil {
		if worker.NodeID != nil && errors.Is(err, domain.ErrNodeNotFound) {
			// An unregistered node is a client error on this endpoint, never a 500 or a 404.
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "node_id names no registered node")
			return
		}
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":                     "REGISTERED",
		"heartbeat_interval_seconds": 2,
	})
}

type HeartbeatRequest struct {
	AvailableSlots int `json:"available_slots"`
}

func (h *Handler) HandleWorkerHeartbeat(w http.ResponseWriter, r *http.Request) {
	workerID := r.PathValue("id")
	if !isValidIdentifier(workerID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid worker id")
		return
	}
	if !h.workerBound(w, r, workerID) {
		return
	}

	var req HeartbeatRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}

	draining, err := h.coord.HeartbeatDraining(r.Context(), workerID, req.AvailableSlots)
	if err != nil {
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}
	if draining { // ADR-0026 Section 5.2: the field is absent otherwise, so the V1 body is unchanged
		writeJSON(w, http.StatusOK, map[string]any{"status": "ACK", "draining": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ACK"})
}

func (h *Handler) HandlePollWork(w http.ResponseWriter, r *http.Request) {
	workerID := r.PathValue("id")
	if !isValidIdentifier(workerID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid worker id")
		return
	}
	if !h.workerBound(w, r, workerID) {
		return
	}

	assignment, err := h.coord.PollWork(r.Context(), workerID)
	if err != nil {
		if errors.Is(err, domain.ErrNoQueuedJobs) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"assignment": assignment,
	})
}

type ReportResultRequest struct {
	LeaseToken string `json:"lease_token"`
	WorkerID   string `json:"worker_id"`
	ExitCode   int    `json:"exit_code"`
	Output     string `json:"output"`
	Error      string `json:"error,omitempty"`
	// ErrorClassification is PERMANENT, TRANSIENT or UNKNOWN, supplied only with a failure
	// (protocol 6.2). The coordinator validates it; LEASE_EXPIRED is never accepted from a worker.
	ErrorClassification string `json:"error_classification,omitempty"`
}

func (h *Handler) HandleReportResult(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	attemptID := r.PathValue("attempt_id")
	if !isValidIdentifier(jobID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid job id")
		return
	}
	if !isValidIdentifier(attemptID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid attempt id")
		return
	}

	var req ReportResultRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}

	if !isValidIdentifier(req.WorkerID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid worker id")
		return
	}
	if !h.workerBound(w, r, req.WorkerID) { // before the repository is called (ADR-0025 Section 6.5)
		return
	}
	if strings.ContainsRune(req.Output, 0) || strings.ContainsRune(req.Error, 0) || strings.ContainsRune(req.ErrorClassification, 0) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "output and error must not contain NUL bytes")
		return
	}
	// attempts.exit_code is a 32-bit column; a wider value would surface as an unmapped driver
	// error and a 500 (F-4e-16).
	if req.ExitCode < math.MinInt32 || req.ExitCode > math.MaxInt32 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "exit_code out of range")
		return
	}

	job, err := h.coord.CommitResult(
		r.Context(),
		jobID,
		attemptID,
		req.LeaseToken,
		req.WorkerID,
		req.ExitCode,
		req.Output,
		req.Error,
		req.ErrorClassification,
	)
	if err != nil {
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "COMMITTED",
		"job_state": job.State,
	})
}

// RenewLeaseRequest defines the JSON schema for POST /v1/jobs/{id}/attempts/{attempt_id}/renew.
type RenewLeaseRequest struct {
	LeaseToken string `json:"lease_token"`
	WorkerID   string `json:"worker_id"`
}

// HandleRenewLease extends an attempt lease and delivers cancellation (docs/protocol.md 6.1).
// Identifier validation and the 1 MiB body limit match the result endpoint; error statuses come
// from mapDomainErrorToHTTP so renew and result share one table (protocol 6.3). The lease token is
// compared in constant time by the repository and is never logged.
func (h *Handler) HandleRenewLease(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	attemptID := r.PathValue("attempt_id")
	if !isValidIdentifier(jobID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid job id")
		return
	}
	if !isValidIdentifier(attemptID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid attempt id")
		return
	}

	var req RenewLeaseRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	if !isValidIdentifier(req.WorkerID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid worker id")
		return
	}
	if !h.workerBound(w, r, req.WorkerID) { // before the repository is called (ADR-0025 Section 6.5)
		return
	}

	renewal, err := h.coord.RenewLease(r.Context(), jobID, attemptID, req.LeaseToken, req.WorkerID)
	if err != nil {
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "RENEWED",
		"lease_expires_at": renewal.LeaseExpiresAt.UTC(),
		"cancel_requested": renewal.CancelRequested,
	})
}

// DeclineRequest defines the JSON schema for POST /v1/jobs/{id}/attempts/{attempt_id}/decline
// (ADR-0023 Section 7.1).
type DeclineRequest struct {
	LeaseToken string `json:"lease_token"`
	WorkerID   string `json:"worker_id"`
	Reason     string `json:"reason"`
}

// HandleDecline hands a claimed attempt back before the worker runs it. Identifier checks, the strict
// body decode and the body limit match the result endpoint; the reason is checked here, before the
// repository. All other rejections (409 order JOB_ALREADY_TERMINAL, LEASE_EXPIRED,
// STALE_ATTEMPT_REJECTED, DECLINE_NOT_ALLOWED; 403 WORKER_MISMATCH) come from the repository through
// mapDomainErrorToHTTP. 200 returns the job view after the decline.
func (h *Handler) HandleDecline(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	attemptID := r.PathValue("attempt_id")
	if !isValidIdentifier(jobID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid job id")
		return
	}
	if !isValidIdentifier(attemptID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid attempt id")
		return
	}

	var req DeclineRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
		return
	}
	if !isValidIdentifier(req.WorkerID) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid worker id")
		return
	}
	if !h.workerBound(w, r, req.WorkerID) { // before the repository is called (ADR-0025 Section 6.5)
		return
	}
	if strings.ContainsRune(req.Reason, 0) || strings.ContainsRune(req.LeaseToken, 0) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "reason and lease_token must not contain NUL bytes")
		return
	}
	reason := domain.DeclineReason(req.Reason)
	if !reason.Valid() {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "reason must be memory, probe_unknown or container_unavailable")
		return
	}

	job, err := h.coord.DeclineAttempt(r.Context(), jobID, attemptID, req.LeaseToken, req.WorkerID, reason)
	if err != nil {
		status, code, msg := mapDomainErrorToHTTP(err)
		writeError(w, status, code, msg)
		return
	}
	writeJSON(w, http.StatusOK, h.jobView(job))
}

func (h *Handler) HandleHealthz(w http.ResponseWriter, r *http.Request) {
	// Close unauthenticated probe connections so keep-alive probes cannot hold connection slots.
	w.Header().Set("Connection", "close")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) HandleReadyz(w http.ResponseWriter, r *http.Request) {
	// Close unauthenticated probe connections so keep-alive probes cannot hold connection slots.
	w.Header().Set("Connection", "close")
	if err := h.coord.Ping(r.Context()); err != nil {
		slog.Error("readiness probe failed", logsafe.Err(err))
		writeError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "service temporarily unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func recoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("recovered from panic in http handler", "err", rec)
				writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func maxBytesMiddleware(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			next.ServeHTTP(w, r)
		})
	}
}

// requestDeadlineMiddleware gives every request a context deadline so repository calls cannot
// wait forever on a database connection that accepts bytes and never answers (F-4e-2).
func requestDeadlineMiddleware(d time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
