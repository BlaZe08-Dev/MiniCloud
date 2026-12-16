package storage_test

import (
	"context"
	"testing"
	"time"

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
		ForceAttemptState: func(t *testing.T, attemptID string, state domain.AttemptState) {
			t.Helper()
			att, err := repo.GetAttempt(ctx, attemptID)
			if err != nil {
				t.Fatalf("GetAttempt(%s): %v", attemptID, err)
			}
			att.State = state
			if err := repo.UpdateAttempt(ctx, att); err != nil {
				t.Fatalf("UpdateAttempt(%s): %v", attemptID, err)
			}
		},
		SetNotBefore: func(t *testing.T, jobID string, in time.Duration) {
			t.Helper()
			job := mustJob(t, repo, jobID)
			nb := ah.Now(t).Add(in)
			job.NotBefore = &nb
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
		HoldableEval: func(t *testing.T, s storage.PlacementSettings) map[string]map[string]bool {
			t.Helper()
			jobs, err := repo.ListQueuedJobs(ctx)
			if err != nil {
				t.Fatalf("ListQueuedJobs: %v", err)
			}
			submit := map[string]bool{}
			for _, j := range jobs {
				submit[j.ID] = j.UnplaceableReason == nil
			}
			return map[string]map[string]bool{"holdableLocked": repo.HoldableForTest(s), "submit": submit}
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

// The shared ADR-0023 slice V2-3c admission cases (storagetest/admission.go).

func TestConformance_LegacyWorker_ZeroDemandUnchanged_ConstraintRefused(t *testing.T) {
	storagetest.RunLegacyWorkerZeroDemandUnchangedConstraintRefusedConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_NodeReserve_UnknownCapacityRefusesDemand(t *testing.T) {
	storagetest.RunNodeReserveUnknownCapacityRefusesDemandConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_OwnArm_NodeChangedRevokes(t *testing.T) {
	storagetest.RunOwnArmNodeChangedRevokesConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_FallbackArm_SkipsInadmissibleHead(t *testing.T) {
	storagetest.RunFallbackArmSkipsInadmissibleHeadConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_FifoPull_RulesAndBoundedScan(t *testing.T) {
	storagetest.RunFifoPullRulesAndBoundedScanConformance(t, newInMemoryPlacementHarness)
}

func TestProperty_BatchHeadSkipsNeverFits(t *testing.T) {
	storagetest.RunBatchHeadSkipsNeverFitsProperty(t, newInMemoryPlacementHarness)
}

func TestProperty_Pass_S1WithMixedDemand(t *testing.T) {
	storagetest.RunPassS1WithMixedDemandProperty(t, newInMemoryPlacementHarness)
}

func TestConformance_Cooldown_EveryPath(t *testing.T) {
	storagetest.RunCooldownEveryPathConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_NodeReserve_TwoWorkersOneNode_NoOvercommit(t *testing.T) {
	storagetest.RunNodeReserveTwoWorkersOneNodeNoOvercommitConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_NodeReserve_TelemetryAndHeadroom(t *testing.T) {
	storagetest.RunNodeReserveTelemetryAndHeadroomConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_Holdable_SQLMatchesDomain(t *testing.T) {
	storagetest.RunHoldableSQLMatchesDomainConformance(t, newInMemoryPlacementHarness)
}

// The shared ADR-0023 slice V2-3c unplaceable cases (storagetest/unplaceable.go), one test per case.

func runUnplaceableCase(t *testing.T, cases []storagetest.UnplaceableCase, name string) {
	t.Helper()
	for _, c := range cases {
		if c.Name == name {
			c.Run(t, newInMemoryPlacementHarness)
			return
		}
	}
	t.Fatalf("no unplaceable case %q", name)
}

func TestConformance_Unplaceable_Core_SubmitMarksNoEvent(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "SubmitMarksNoEvent")
}

func TestConformance_Unplaceable_Core_EpisodeAfterWorkerTimeout(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "EpisodeAfterWorkerTimeout")
}

func TestConformance_Unplaceable_Core_HoldableBeforeDelayWritesNoEvent(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "HoldableBeforeDelayWritesNoEvent")
}

func TestConformance_Unplaceable_Core_ReasonChangeWritesNoEvent(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "ReasonChangeWritesNoEvent")
}

func TestConformance_Unplaceable_Core_FailsAtIsFirstObservationPlusLimit(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "FailsAtIsFirstObservationPlusLimit")
}

func TestConformance_Unplaceable_Core_LimitShorterThanDelayFailsRightAfterEvent(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "LimitShorterThanDelayFailsRightAfterEvent")
}

func TestConformance_Unplaceable_Core_ZeroRequirementNeverMarked(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "ZeroRequirementNeverMarked")
}

func TestConformance_Unplaceable_Core_NodeJoinClearsAndJobRuns(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "NodeJoinClearsAndJobRuns")
}

func TestConformance_Unplaceable_Core_DeadlineFailsFromQueued(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "DeadlineFailsFromQueued")
}

func TestConformance_Unplaceable_Core_DeadlineFailsFromRetrying(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "DeadlineFailsFromRetrying")
}

func TestConformance_Unplaceable_Core_NodePresentAtDeadlineSavesJob(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "NodePresentAtDeadlineSavesJob")
}

func TestConformance_Unplaceable_Core_LeaveAndReturnStartsNewEpisode(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "LeaveAndReturnStartsNewEpisode")
}

func TestConformance_Unplaceable_Core_LimitZeroMarksButNeverFails(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "LimitZeroMarksButNeverFails")
}

func TestConformance_Unplaceable_Core_CancelWins(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "CancelWins")
}

func TestConformance_Unplaceable_Core_ClaimClearsColumns(t *testing.T) {
	runUnplaceableCase(t, storagetest.CoreUnplaceableCases, "ClaimClearsColumns")
}

func TestConformance_Unplaceable_NeverAdmittedFailsNotAdmitted(t *testing.T) {
	runUnplaceableCase(t, storagetest.UnplaceableCases, "NeverAdmittedFailsNotAdmitted")
}

func TestConformance_Unplaceable_DeadlineClearsStaleReservation(t *testing.T) {
	runUnplaceableCase(t, storagetest.UnplaceableCases, "DeadlineClearsStaleReservation")
}

func TestConformance_WaitingSince_EverySite(t *testing.T) {
	storagetest.RunWaitingSinceSitesConformance(t, newInMemoryPlacementHarness)
}

func TestConformance_UnplaceableColumns_EveryClaimSite(t *testing.T) {
	storagetest.RunUnplaceableColumnSitesConformance(t, newInMemoryPlacementHarness)
}

// ADR-0026 Section 7.2 (V3-3b): drain, both repositories.
func TestConformance_WorkerDrain(t *testing.T) {
	storagetest.RunWorkerDrainConformance(t, newInMemoryPlacementHarness)
}
