package storage_test

import (
	"context"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// newInMemoryPlacementHarness builds the ADR-0023 slice V2-3b placement harness over the in-memory
// assignment harness; its injected clock also drives the node tables.
func newInMemoryPlacementHarness(t *testing.T) storagetest.PlacementHarness {
	ah := newInMemoryAssignmentHarness(t)
	repo := ah.Repo.(*storage.InMemoryRepository)
	ctx := context.Background()
	return storagetest.PlacementHarness{
		AssignmentHarness: ah,
		ForceJobState: func(t *testing.T, jobID string, state domain.JobState) {
			t.Helper()
			job := mustJob(t, repo, jobID)
			job.State = state
			if err := repo.UpdateJob(ctx, job); err != nil {
				t.Fatalf("UpdateJob(%s): %v", jobID, err)
			}
		},
		SetDeclined: func(t *testing.T, attemptID string, reason domain.DeclineReason) {
			t.Helper()
			att, err := repo.GetAttempt(ctx, attemptID)
			if err != nil {
				t.Fatalf("GetAttempt(%s): %v", attemptID, err)
			}
			now := ah.Now(t)
			att.State, att.DeclineReason, att.FinishedAt = domain.AttemptDeclined, &reason, &now
			if err := repo.UpdateAttempt(ctx, att); err != nil {
				t.Fatalf("UpdateAttempt(%s): %v", attemptID, err)
			}
		},
	}
}

// The shared ADR-0023 slice V2-3b placement storage cases (storagetest/placement.go).

func TestConformance_Placement_ColumnsRoundTrip(t *testing.T) {
	storagetest.RunPlacementColumnsRoundTripConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_Placement_SnapshotEveryClaimPath(t *testing.T) {
	storagetest.RunPlacementSnapshotEveryClaimPathConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_ZeroDemandWritesNoNodeColumns(t *testing.T) {
	storagetest.RunPlacementZeroDemandWritesNoNodeColumnsConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_Placement_AssignedNodeClearedEverySite(t *testing.T) {
	storagetest.RunPlacementAssignedNodeClearedEverySiteConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_NodeReserve_ReleasedOnCommitSuccess(t *testing.T) {
	storagetest.RunNodeReserveReleasedOnCommitSuccessConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_NodeReserve_ReleasedOnCommitFailure(t *testing.T) {
	storagetest.RunNodeReserveReleasedOnCommitFailureConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_NodeReserve_Cancellation(t *testing.T) {
	storagetest.RunNodeReserveCancellationConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_NodeReserve_LeaseExpiry(t *testing.T) {
	storagetest.RunNodeReserveLeaseExpiryConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_NodeReserve_ClaimMovesDemandWithoutDoubleCount(t *testing.T) {
	storagetest.RunNodeReserveClaimMovesDemandWithoutDoubleCountConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_NodeReserve_LiveReservationBlocksPlacement(t *testing.T) {
	storagetest.RunNodeReserveLiveReservationBlocksPlacementConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_Worker_ReRegisterKeepsNodeDemand(t *testing.T) {
	storagetest.RunWorkerReRegisterKeepsNodeDemandConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_NodeSnapshot_RecentWindow(t *testing.T) {
	storagetest.RunNodeSnapshotRecentWindowConformance(t, newInMemoryPlacementHarness)
}
