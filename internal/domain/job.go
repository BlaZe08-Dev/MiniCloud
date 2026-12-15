package domain

import (
	"encoding/json"
	"time"
)

// Result represents the committed outcome of a job execution.
type Result struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
	Error    string `json:"error,omitempty"`
}

// Job represents a unit of computation submitted to MiniCloud.
type Job struct {
	ID                string          `json:"id"`
	TaskType          string          `json:"task_type"`
	Payload           json.RawMessage `json:"payload"`
	State             JobState        `json:"state"`
	Priority          int             `json:"priority"`
	MaxAttempts       int             `json:"max_attempts"`
	TimeoutSeconds    int             `json:"timeout_seconds"`
	CurrentAttemptID  string          `json:"current_attempt_id,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
	NotBefore         *time.Time      `json:"not_before,omitempty"`
	CancelRequestedAt *time.Time      `json:"cancel_requested_at,omitempty"`
	Result            *Result         `json:"result,omitempty"`

	// Assignment (ADR-0017 Section 1.1). A reservation is all-or-nothing: the three assignment
	// times are set together and only while the job is QUEUED or RETRYING. The wire names are the
	// ones Section 5.1 lists; AssignedAt is internal and is not part of the job view.
	AssignedWorkerID         *string    `json:"assigned_worker_id"`
	AssignedAt               *time.Time `json:"-"`
	AssignmentExpiresAt      *time.Time `json:"assignment_expires_at"`
	AssignmentLapses         int        `json:"assignment_lapses"`
	AssignmentFallbackReason *string    `json:"assignment_fallback_reason"`

	// Placement (ADR-0023, slice V2-3b). Stored and read back, but not part of the job view until
	// V2-3d2, hence json:"-". Requirements is immutable after submit; nil and an empty object are the
	// same (stored as NULL columns). AssignedNodeID is the node a reservation was made against, set
	// only for a job with requirements and cleared with AssignedWorkerID (ClearAssignment). The
	// unplaceable fields are plain storage fields: nothing sets them before V2-3c.
	Requirements         *Requirements      `json:"-"`
	AssignedNodeID       *string            `json:"-"`
	UnplaceableSince     *time.Time         `json:"-"`
	UnplaceableReason    *UnplaceableReason `json:"-"`
	UnplaceableDetail    *string            `json:"-"`
	UnplaceableEpisodeAt *time.Time         `json:"-"`
	WaitingSince         *time.Time         `json:"-"`

	// OwnerClientID is the API client that submitted the job (ADR-0025 Section 7.2, slice V3-2b): set
	// from the authenticated principal with MINICLOUD_AUTH_MODE=on, nil with off. Immutable after
	// submit and never part of the job view.
	OwnerClientID *string `json:"-"`
}

// TransitionTo validates and applies a state transition to the job.
func (j *Job) TransitionTo(target JobState) error {
	if err := ValidateJobTransition(j.State, target); err != nil {
		return err
	}
	j.State = target
	j.UpdatedAt = time.Now().UTC()
	return nil
}
