package api

import (
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// JobResponse is the public /v1 view of a job (ADR-0023 Sections 4.1 and 6.1.2). It is domain.Job (whose
// placement fields are json:"-") plus two members that are absent for a job without requirements and
// without unplaceable columns, so such a job serializes byte for byte as before.
type JobResponse struct {
	domain.Job
	Requirements *domain.Requirements `json:"requirements,omitempty"`
	Unplaceable  *UnplaceableView     `json:"unplaceable,omitempty"`
}

// UnplaceableView is the unplaceable member of a job view. FailsAt is the time the placement limit
// ends the episode; it is omitted when the limit is 0 and on a FAILED job (the failure already
// happened; its JOB_FAILED event holds the timeout and the deadline).
type UnplaceableView struct {
	Reason  string     `json:"reason"`
	Detail  string     `json:"detail"`
	Since   time.Time  `json:"since"`
	FailsAt *time.Time `json:"fails_at,omitempty"`
}

// newJobResponse builds the view of j. timeout is the placement limit in force now.
func newJobResponse(j *domain.Job, timeout time.Duration) JobResponse {
	v := JobResponse{Job: *j}
	if !j.Requirements.IsEmpty() {
		req := *j.Requirements
		v.Requirements = &req
	}
	if j.UnplaceableReason != nil && j.UnplaceableSince != nil &&
		(j.State == domain.StateQueued || j.State == domain.StateRetrying || j.State == domain.StateFailed) {
		u := &UnplaceableView{Reason: string(*j.UnplaceableReason), Since: j.UnplaceableSince.UTC()}
		if j.UnplaceableDetail != nil {
			u.Detail = *j.UnplaceableDetail
		}
		if timeout > 0 && j.State != domain.StateFailed {
			f := u.Since.Add(timeout)
			u.FailsAt = &f
		}
		v.Unplaceable = u
	}
	return v
}

func (h *Handler) jobView(j *domain.Job) JobResponse {
	return newJobResponse(j, h.coord.UnplaceableTimeout())
}
