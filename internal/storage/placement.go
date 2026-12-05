package storage

import (
	"context"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// Placement settings of ADR-0023 slice V2-3c (decision D5). The assignment pass and the round-robin
// claim receive them per call in AssignParams and ClaimOptions, and the two sweeper steps in
// UnplaceableParams. SubmitJob and DispatchNextJob have no parameter struct and their signatures are
// part of Repository, so a repository also holds one PlacementSettings, set once at startup through
// PlacementConfigurable; the coordinator fills every struct from the same configuration.

// PlacementSettings are the placement inputs of SubmitJob (holdable at submit) and DispatchNextJob
// (fifo_pull admission and its bounded scan). The zero value means: memory not configured, no
// cool-down, no worker present for holdable (so every job with requirements is unplaceable and
// filtered out), and the default scan bound. Jobs without requirements never read it.
type PlacementSettings struct {
	Memory        domain.MemoryHeadroom
	Cooldown      time.Duration
	WorkerTimeout time.Duration
	BatchLimit    int
}

// PlacementConfigurable is implemented by both repositories. The coordinator asserts for it at
// startup, as it does for AssignmentRepository.
type PlacementConfigurable interface {
	SetPlacementSettings(PlacementSettings)
}

// DefaultClaimScanLimit is the claim scan bound when none is set: the default of
// MINICLOUD_ASSIGNMENT_BATCH_LIMIT (coordinator.DefaultAssignmentSettings).
const DefaultClaimScanLimit = 50

// ClaimScanLimit is the bounded claim scan B of ADR-0023 Section 3.6: b, or DefaultClaimScanLimit
// when b is not set. A scan reads up to B candidates without locks and locks them one at a time with
// SKIP LOCKED, so a job locked by a concurrent claim is passed over exactly as LIMIT 1 SKIP LOCKED did.
func ClaimScanLimit(b int) int {
	if b <= 0 {
		return DefaultClaimScanLimit
	}
	return b
}

// DeclineParams are the settings of one DeclineAttempt call (ADR-0023 Section 7.2; the caller fills
// them from MINICLOUD_PLACEMENT_MAX_DECLINES and MINICLOUD_PLACEMENT_DECLINE_COOLDOWN). The cool-down
// is only reported in the JOB_DECLINED event: rule 6 derives the live cool-down from the attempt row.
type DeclineParams struct {
	MaxDeclines int
	Cooldown    time.Duration
}

// UnplaceableParams are the inputs of the two sweeper steps (ADR-0023 Sections 6.1.3 and 6.1.4).
// Timeout is MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT (0: never fail). Limit bounds the candidates
// per step (domain.DefaultSweepBatchSize in production).
type UnplaceableParams struct {
	Memory        domain.MemoryHeadroom
	WorkerTimeout time.Duration
	Timeout       time.Duration
	Limit         int
}

// UnplaceableResult counts what one step did. Skipped counts candidates whose row was locked
// elsewhere or had left QUEUED/RETRYING.
type UnplaceableResult struct {
	Candidates int
	Marked     int // first observation: the three columns set
	Refreshed  int // reason or detail changed, no event
	Episodes   int // episode started, JOB_UNPLACEABLE written
	Cleared    int // holdable again: all four columns cleared
	Failed     int // QUEUED/RETRYING -> FAILED (unplaceable or not_admitted)
	Skipped    int
}

// UnplaceableRepository is the sweeper surface of ADR-0023 Section 6.1.4. Each step runs per job in
// its own transaction under the job row lock (FOR UPDATE SKIP LOCKED, lock_timeout), re-checks that
// the job is still QUEUED or RETRYING, and writes only when a value changes.
type UnplaceableRepository interface {
	// MarkUnplaceable is step 1: first observation, episode start after p.WorkerTimeout (one
	// JOB_UNPLACEABLE), reason refresh without an event, or clearing all four columns when the job is
	// holdable again.
	MarkUnplaceable(ctx context.Context, p UnplaceableParams) (UnplaceableResult, error)
	// FailUnplaceable is step 2: a job whose episode started and whose first observation is at least
	// p.Timeout old fails with reason unplaceable if it is still not holdable; a holdable job whose
	// waiting_since is at least p.Timeout old fails with reason not_admitted. p.Timeout 0 fails none.
	FailUnplaceable(ctx context.Context, p UnplaceableParams) (UnplaceableResult, error)
}

// HasRequirements reports whether j states any requirement (rule 0 does not apply).
func HasRequirements(j *domain.Job) bool { return !j.Requirements.IsEmpty() }

// UnplaceableEventDetails is the JOB_UNPLACEABLE payload (ADR-0023 Sections 6.1.3 and 10):
// reason, detail, since, timeout_s and, when the limit is not 0, fails_at = since + limit.
func UnplaceableEventDetails(reason domain.UnplaceableReason, detail string, since time.Time, timeout time.Duration) map[string]any {
	d := map[string]any{
		"reason":            string(reason),
		"detail":            detail,
		"unplaceable_since": since.UTC(),
		"timeout_s":         int64(timeout / time.Second),
	}
	if timeout > 0 {
		d["fails_at"] = since.Add(timeout).UTC()
	}
	return d
}

// PlacementFailedDetails is the JOB_FAILED payload of the unplaceable deadline (ADR-0023 Section
// 6.1.5): {reason, unplaceable_reason, detail, unplaceable_since, timeout_s}.
func PlacementFailedDetails(reason domain.PlacementFailureReason, unplaceable domain.UnplaceableReason, detail string, since time.Time, timeout time.Duration) map[string]any {
	return map[string]any{
		"reason":             string(reason),
		"unplaceable_reason": string(unplaceable),
		"detail":             detail,
		"unplaceable_since":  since.UTC(),
		"timeout_s":          int64(timeout / time.Second),
	}
}

// NotAdmittedDetail is the detail of a not_admitted failure.
func NotAdmittedDetail(timeout time.Duration) string {
	return "not admitted on any present machine for " + timeout.String()
}
