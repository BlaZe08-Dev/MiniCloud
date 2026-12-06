package api

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// TestAPI_JobView_ByteIdenticalWithoutPlacement: a job with no requirements and no visible unplaceable
// columns serializes exactly as domain.Job did before V2-3d2a, for every state and many combinations of
// the assignment fields (the json_decode_characterization_test.go style: the old bytes are the oracle).
func TestAPI_JobView_ByteIdenticalWithoutPlacement(t *testing.T) {
	at := time.Date(2026, 12, 6, 10, 0, 0, 123456000, time.UTC)
	worker, reason, since, detail := "w1", "no_node", at, "d"
	unp := domain.UnplaceableReason(reason)
	emptyReq := &domain.Requirements{}
	n := 0
	for _, st := range domain.AllJobStates() {
		for mask := 0; mask < 64; mask++ {
			j := domain.Job{ID: "job_1", TaskType: "echo", Payload: []byte(`{"a":1}`), State: st, MaxAttempts: 3, TimeoutSeconds: 60, CreatedAt: at, UpdatedAt: at}
			if mask&1 != 0 {
				j.AssignedWorkerID, j.AssignmentExpiresAt = &worker, &at
			}
			if mask&2 != 0 {
				j.AssignmentLapses = 2
			}
			if mask&4 != 0 {
				fb := "lapses"
				j.AssignmentFallbackReason = &fb
			}
			if mask&8 != 0 {
				j.CurrentAttemptID, j.NotBefore = "att_1", &at
			}
			if mask&16 != 0 {
				j.CancelRequestedAt, j.Result = &at, &domain.Result{ExitCode: 1, Output: "o", Error: "e"}
			}
			if mask&32 != 0 {
				j.Requirements = emptyReq // an empty object is no requirement
				// Unplaceable columns are shown only in QUEUED, RETRYING and FAILED; elsewhere they are hidden.
				if st != domain.StateQueued && st != domain.StateRetrying && st != domain.StateFailed {
					j.UnplaceableReason, j.UnplaceableSince, j.UnplaceableDetail = &unp, &since, &detail
				}
			}
			old, got := httptest.NewRecorder(), httptest.NewRecorder()
			writeJSON(old, 200, &j)
			writeJSON(got, 201, newJobResponse(&j, time.Hour))
			if old.Body.String() != got.Body.String() {
				t.Fatalf("state %s mask %d:\nold %s\nnew %s", st, mask, old.Body.String(), got.Body.String())
			}
			n++
		}
	}
	if n < 64*8 {
		t.Fatalf("only %d combinations", n)
	}
}

// TestAPI_JobView_UnplaceableNeedsBothColumns (audit F-3): in QUEUED, RETRYING and FAILED the
// unplaceable member is shown only when reason and since are both set; either alone shows nothing.
// FAILED has no fails_at.
func TestAPI_JobView_UnplaceableNeedsBothColumns(t *testing.T) {
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	reason := domain.UnplaceableMemory
	for _, st := range []domain.JobState{domain.StateQueued, domain.StateRetrying, domain.StateFailed} {
		for _, c := range []struct {
			name  string
			since *time.Time
			rsn   *domain.UnplaceableReason
			shown bool
		}{
			{"since only", &at, nil, false},
			{"reason only", nil, &reason, false},
			{"both", &at, &reason, true},
		} {
			j := domain.Job{ID: "job_1", TaskType: "echo", State: st, MaxAttempts: 3, TimeoutSeconds: 60, CreatedAt: at, UpdatedAt: at,
				UnplaceableSince: c.since, UnplaceableReason: c.rsn}
			u := newJobResponse(&j, time.Hour).Unplaceable
			switch {
			case !c.shown && u != nil:
				t.Errorf("%s %s: unplaceable %+v, want none", st, c.name, u)
			case c.shown && (u == nil || u.Reason != "memory" || !u.Since.Equal(at)):
				t.Errorf("%s %s: unplaceable %+v, want memory since %v", st, c.name, u, at)
			case c.shown && (st == domain.StateFailed) != (u.FailsAt == nil):
				t.Errorf("%s %s: fails_at %v", st, c.name, u.FailsAt)
			}
		}
	}
}
