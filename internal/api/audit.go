package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Audit (ADR-0025 Section 9, slice V3-2f): the audit_events rows are written by the repository in the
// transaction of each change; this file has the read route and the sampled authentication-failure log.

// AuthFailureLogInterval is the sampling interval of the authentication-failure log (Section 9.1,
// OD-43 A: log only, never the table): at most one line per cause per interval, with a count.
// [Proposed; placeholder 10 s]
const AuthFailureLogInterval = 10 * time.Second

// failureLog samples authentication-failure log lines per cause. Causes are fixed strings from this
// package and from storage errors (never request data), so the maps stay small.
type failureLog struct {
	mu    sync.Mutex
	now   func() time.Time // nil: time.Now
	last  map[string]time.Time
	count map[string]int
}

// record counts one failure of cause. It returns true when a line is due: the first failure of the
// cause, or the first one AuthFailureLogInterval or more after the last line; n is then the number of
// failures of the cause since the last line, this one included.
func (f *failureLog) record(cause string) (n int, due bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	if f.now != nil {
		now = f.now()
	}
	if f.last == nil {
		f.last, f.count = map[string]time.Time{}, map[string]int{}
	}
	f.count[cause]++
	if last, ok := f.last[cause]; ok && now.Sub(last) < AuthFailureLogInterval {
		return 0, false
	}
	n = f.count[cause]
	f.last[cause], f.count[cause] = now, 0
	return n, true
}

// flush logs and resets the failures counted since each cause's last line, so the count of a burst
// that stops is not held until the cause fails again (F-V3-2f-2). Server runs it every
// AuthFailureLogInterval and on Shutdown. It returns the counts it logged.
func (f *failureLog) flush() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int{}
	for cause, n := range f.count {
		if n > 0 {
			out[cause], f.count[cause] = n, 0
			slog.Warn("authentication failed", "cause", cause, "count", n, "flushed", true)
		}
	}
	return out
}

// noNodeCertCause is the failureLog cause of the old-worker diagnostic (ADR-0026 Section 9, OD-48 B).
const noNodeCertCause = "worker request without a node certificate"

// noNodeCert logs, sampled like every authentication failure, that a worker route was called without a
// client certificate: in auth mode on that is most likely a pre-V3-2 worker. Route pattern and remote
// address only; the response is the caller's unchanged 401.
func (h *Handler) noNodeCert(r *http.Request, route string) {
	if n, due := h.authFails.record(noNodeCertCause); due {
		slog.Warn(noNodeCertCause+" (pre-V3-2 worker?)", "count", n, "route", route, "remote", r.RemoteAddr)
	}
}

// unauthenticated writes the one fixed 401 of Section 5.3 and logs the cause class, sampled. The line
// carries the cause, the route pattern and the remote address, never a credential or the raw path.
// It closes the connection so unauthenticated callers cannot hold connection slots (V3-2e).
// kind and cause are counted in minicloud_auth_failures_total (ADR-0028 Section 5.2).
func (h *Handler) unauthenticated(w http.ResponseWriter, r *http.Request, kind, cause, route string) {
	h.metrics.authFailures.Inc(kind, cause)
	if cause != causeMissing { // no credential presented is not a failed one (ADR-0028 Section 18.4)
		h.connLimiter.authFailed(r.RemoteAddr)
	}
	if n, due := h.authFails.record(cause); due {
		slog.Warn("authentication failed", "cause", cause, "count", n, "route", route, "remote", r.RemoteAddr)
	}
	w.Header().Set("Connection", "close")
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "authentication required")
}

// HandleListAudit serves GET /v1/admin/audit?since=<Go duration>&limit=<1..1000>&after_id=<0..>:
// without after_id, returns audit events newest first; with after_id, returns events with id > after_id
// oldest first (audit:read or admin scope, ADR-0028 Section 20.2). since 0 or absent: no age bound.
func (h *Handler) HandleListAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var since time.Duration
	if v := q.Get("since"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "since must be a Go duration of 0 or more, such as 24h")
			return
		}
		since = d
	}
	limit := storage.DefaultAuditListLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > storage.MaxAuditListLimit {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "limit must be 1.."+strconv.Itoa(storage.MaxAuditListLimit))
			return
		}
		limit = n
	}
	var (
		hasAfterID bool
		afterID    int64
	)
	if v := q.Get("after_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "after_id must be a non-negative integer")
			return
		}
		hasAfterID = true
		afterID = n
	}
	var (
		evs []*storage.AuditEvent
		err error
	)
	if hasAfterID {
		evs, err = h.auth.ListAuditEventsAfter(r.Context(), afterID, since, limit)
	} else {
		evs, err = h.auth.ListAuditEvents(r.Context(), since, limit)
	}
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": evs})
}
