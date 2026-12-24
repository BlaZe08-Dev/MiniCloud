package storage

import (
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// GET /v1/jobs page size (V4-S1).
const (
	DefaultJobPageSize = 50
	MaxJobPageSize     = 200
)

// JobListQuery selects one page of ListJobs. The zero value selects no client's jobs: with AllOwners
// false and Owner nil only jobs without an owner match (submitted with MINICLOUD_AUTH_MODE=off).
type JobListQuery struct {
	Owner     *string         // jobs of exactly this client
	AllOwners bool            // every job; Owner is ignored. The caller checks jobs:read_all first
	State     domain.JobState // "" means any
	After     *JobCursor      // only jobs that sort after this position
	Limit     int             // 1..MaxJobPageSize, else domain.ErrInvalidRequest
}

// JobCursor is a position in the list order (created_at DESC, id DESC). It carries no access: the owner
// filter applies to every page.
type JobCursor struct {
	CreatedAt time.Time
	ID        string
}

// JobSummary is one row of ListJobs: no payload, result or owner.
type JobSummary struct {
	ID        string          `json:"id"`
	TaskType  string          `json:"task_type"`
	State     domain.JobState `json:"state"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}
