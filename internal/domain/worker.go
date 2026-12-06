package domain

import (
	"time"
)

// Worker represents a registered worker process executing on a host.
type Worker struct {
	ID              string       `json:"id"`
	Version         string       `json:"version"`
	Status          WorkerStatus `json:"status"`
	TotalSlots      int          `json:"total_slots"`
	AvailableSlots  int          `json:"available_slots"`
	SupportedTasks  []string     `json:"supported_tasks"`
	LastHeartbeatAt time.Time    `json:"last_heartbeat_at"`
	RegisteredAt    time.Time    `json:"registered_at"`

	// ExecutesConcurrently is the optional register field executes_concurrently (ADR-0020
	// Section 2.6): true when the worker executes up to TotalSlots attempts at the same time.
	// Absent (false) means the round-robin pass treats the worker as having one slot, which keeps
	// the v1.0.0 and V2-0 workers, which do not send it, at their one-slot behaviour.
	ExecutesConcurrently bool `json:"executes_concurrently"`

	// NodeID is the optional node this worker runs on (ADR-0022 Section 4.3). nil means a legacy
	// worker, which keeps its V1 JSON byte-identical (omitempty): the API slice V2-1c decides how
	// null is rendered through its own view. Every registration rewrites it.
	NodeID *string `json:"node_id,omitempty"`

	// ChecksResources is true when the worker makes the final resource check before it starts a job
	// (ADR-0023 rule 3, Sections 7.5 and 10). The register field checks_resources, always shown in
	// the worker list (no omitempty, like executes_concurrently): false for a worker that never sent it.
	ChecksResources bool `json:"checks_resources"`

	// LastPollAt is the time of the last poll that reached this worker while it was HEALTHY
	// (ADR-0017 Section 2.2). nil means the worker has never polled, so it is not assignable.
	// It is internal: it is not part of any response.
	LastPollAt *time.Time `json:"-"`
}

// SupportsTask returns true if the worker advertises support for the task type.
func (w *Worker) SupportsTask(taskType string) bool {
	for _, t := range w.SupportedTasks {
		if t == taskType {
			return true
		}
	}
	return false
}

// HasCapacity returns true if the worker has at least one available execution slot.
func (w *Worker) HasCapacity() bool {
	return w.AvailableSlots > 0 && w.Status == WorkerStatusHealthy
}
