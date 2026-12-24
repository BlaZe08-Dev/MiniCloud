package api

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// jobCursor and parseJobCursor are the next_cursor text of GET /v1/jobs: "<created_at in ns>.<job id>".
func jobCursor(j *storage.JobSummary) string {
	return strconv.FormatInt(j.CreatedAt.UnixNano(), 10) + "." + j.ID
}

func parseJobCursor(s string) (*storage.JobCursor, bool) {
	at, id, _ := strings.Cut(s, ".")
	ns, err := strconv.ParseInt(at, 10, 64)
	if err != nil || !isValidIdentifier(id) {
		return nil, false
	}
	return &storage.JobCursor{CreatedAt: time.Unix(0, ns).UTC(), ID: id}, true
}

// HandleListJobs serves GET /v1/jobs?limit=&state=&after=&all= (V4-S1): the caller's own jobs, newest
// first. Own means submitted by the client of the token; with auth off, submitted without a client.
// all=true lists every job and needs jobs:read_all (or admin); without it the answer never tells that
// other jobs exist, and an admin gets only its own.
func (h *Handler) HandleListJobs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := storage.JobListQuery{Owner: ownerOf(r.Context()), Limit: storage.DefaultJobPageSize}
	if q.Has("limit") {
		raw := q.Get("limit")
		n, err := strconv.Atoi(raw)
		if !allDigits(raw) || err != nil || n < 1 || n > storage.MaxJobPageSize {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "limit must be between 1 and "+strconv.Itoa(storage.MaxJobPageSize))
			return
		}
		query.Limit = n
	}
	if q.Has("state") {
		query.State = domain.JobState(q.Get("state"))
		if !slices.Contains(domain.AllJobStates(), query.State) {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "state must be one job state, such as QUEUED or SUCCEEDED")
			return
		}
	}
	if q.Has("after") {
		cur, ok := parseJobCursor(q.Get("after"))
		if !ok {
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "after must be a next_cursor of this route")
			return
		}
		query.After = cur
	}
	switch q.Get("all") {
	case "", "false":
	case "true":
		if p := principalFrom(r.Context()); p == nil || !p.Has(storage.ScopeJobsReadAll) {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "all=true needs the jobs:read_all scope")
			return
		}
		query.AllOwners = true
	default:
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "all must be true or false")
		return
	}

	jobs, err := h.coord.ListJobs(r.Context(), query)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	var next *string
	if len(jobs) == query.Limit {
		c := jobCursor(jobs[len(jobs)-1])
		next = &c
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs, "next_cursor": next})
}
