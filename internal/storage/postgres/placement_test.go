package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// newPostgresPlacementHarness builds the ADR-0023 slice V2-3b placement harness: the assignment
// harness, with Advance also moving the node tables' timestamps back.
func newPostgresPlacementHarness(t *testing.T) storagetest.PlacementHarness {
	ah, pool, _ := newPostgresAssignmentHarnessWithRepo(t)
	ctx := context.Background()
	ah.Advance = func(t *testing.T, d time.Duration) {
		shiftTimestampsBack(t, pool, d)
		shiftNodeTimestampsBack(t, pool, d)
	}
	return storagetest.PlacementHarness{
		AssignmentHarness: ah,
		ForceJobState: func(t *testing.T, jobID string, state domain.JobState) {
			t.Helper()
			if _, err := pool.Exec(ctx, `UPDATE jobs SET state = $1 WHERE id = $2`, string(state), jobID); err != nil {
				t.Fatalf("force job %s to %s: %v", jobID, state, err)
			}
		},
		SetDeclined: func(t *testing.T, attemptID string, reason domain.DeclineReason) {
			t.Helper()
			if _, err := pool.Exec(ctx, `UPDATE attempts SET state = 'DECLINED', decline_reason = $2, finished_at = clock_timestamp() WHERE id = $1`,
				attemptID, string(reason)); err != nil {
				t.Fatalf("set attempt %s DECLINED: %v", attemptID, err)
			}
		},
	}
}

// The shared ADR-0023 slice V2-3b placement storage cases (storagetest/placement.go).

func TestConformance_Placement_ColumnsRoundTrip(t *testing.T) {
	storagetest.RunPlacementColumnsRoundTripConformance(t, newPostgresPlacementHarness)
}

func TestConformance_Placement_SnapshotEveryClaimPath(t *testing.T) {
	storagetest.RunPlacementSnapshotEveryClaimPathConformance(t, newPostgresPlacementHarness)
}

func TestConformance_ZeroDemandWritesNoNodeColumns(t *testing.T) {
	storagetest.RunPlacementZeroDemandWritesNoNodeColumnsConformance(t, newPostgresPlacementHarness)
}

func TestConformance_Placement_AssignedNodeClearedEverySite(t *testing.T) {
	storagetest.RunPlacementAssignedNodeClearedEverySiteConformance(t, newPostgresPlacementHarness)
}

func TestConformance_NodeReserve_ReleasedOnCommitSuccess(t *testing.T) {
	storagetest.RunNodeReserveReleasedOnCommitSuccessConformance(t, newPostgresPlacementHarness)
}

func TestConformance_NodeReserve_ReleasedOnCommitFailure(t *testing.T) {
	storagetest.RunNodeReserveReleasedOnCommitFailureConformance(t, newPostgresPlacementHarness)
}

func TestConformance_NodeReserve_Cancellation(t *testing.T) {
	storagetest.RunNodeReserveCancellationConformance(t, newPostgresPlacementHarness)
}

func TestConformance_NodeReserve_LeaseExpiry(t *testing.T) {
	storagetest.RunNodeReserveLeaseExpiryConformance(t, newPostgresPlacementHarness)
}

func TestConformance_NodeReserve_ClaimMovesDemandWithoutDoubleCount(t *testing.T) {
	storagetest.RunNodeReserveClaimMovesDemandWithoutDoubleCountConformance(t, newPostgresPlacementHarness)
}

func TestConformance_NodeReserve_LiveReservationBlocksPlacement(t *testing.T) {
	storagetest.RunNodeReserveLiveReservationBlocksPlacementConformance(t, newPostgresPlacementHarness)
}

func TestConformance_Worker_ReRegisterKeepsNodeDemand(t *testing.T) {
	storagetest.RunWorkerReRegisterKeepsNodeDemandConformance(t, newPostgresPlacementHarness)
}

func TestConformance_NodeSnapshot_RecentWindow(t *testing.T) {
	storagetest.RunNodeSnapshotRecentWindowConformance(t, newPostgresPlacementHarness)
}

// TestPostgresWiring_NodeReserve_SurvivesCoordinatorRestart (ADR-0022 Section 14.4 "Coordinator
// restart"): demand is a query over durable rows. A RUNNING attempt and a live reservation on a node
// are made through one repository and pool; a second repository on a new pool (the restarted
// coordinator) reads the same reserved(node) and recent inputs; after its commit and the reservation's
// claim-and-commit, reserved(node) is zero. The in-memory backend keeps nothing across a restart.
func TestPostgresWiring_NodeReserve_SurvivesCoordinatorRestart(t *testing.T) {
	h := newPostgresPlacementHarness(t)
	ctx := context.Background()
	node := storagetest.NodeTestID(1)
	total := int64(4096) * domain.MiB
	if _, err := h.Repo.RegisterNode(ctx, domain.NodeRegistration{NodeID: node, DisplayName: "n", ContractVersion: domain.ContractVersion, AgentVersion: "v",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: &total}}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
		t.Fatalf("RegisterNode: %v", err)
	}
	// From V2-3c the pass admits (ADR-0023 Section 5.2): a memory total, fresh telemetry and
	// checks_resources make the node admissible for the reservation below.
	h.Advance(t, time.Second)
	if err := h.Repo.RecordNodeTelemetry(ctx, node, domain.NodeTelemetryReport{ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(98), Seq: 1,
		NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: &total}}, storagetest.NodeTestInterval); err != nil {
		t.Fatalf("RecordNodeTelemetry: %v", err)
	}
	mem := int64(512)
	for _, id := range []string{"w_1", "w_2"} {
		if err := h.Repo.UpsertWorker(ctx, &domain.Worker{ID: id, Version: "v", TotalSlots: 1, Status: domain.WorkerStatusHealthy, SupportedTasks: []string{"echo"}, NodeID: &node, ChecksResources: true}); err != nil {
			t.Fatalf("UpsertWorker(%s): %v", id, err)
		}
	}
	for _, id := range []string{"job_run", "job_res"} {
		if err := h.Repo.SubmitJob(ctx, &domain.Job{ID: id, TaskType: "echo", Payload: []byte("{}"), State: domain.StateQueued, MaxAttempts: 3, TimeoutSeconds: 30,
			Requirements: &domain.Requirements{MemoryMB: &mem}}); err != nil {
			t.Fatalf("SubmitJob(%s): %v", id, err)
		}
	}
	running, err := h.Repo.DispatchJob(ctx, "job_run", "w_1")
	if err != nil {
		t.Fatalf("DispatchJob: %v", err)
	}
	storagetest.AssignPoll(t, h.AssignmentHarness, "w_2")
	if _, err := h.Repo.(*postgres.Repository).AssignQueuedJobs(ctx, storagetest.PlaceParams()); err != nil {
		t.Fatalf("AssignQueuedJobs: %v", err)
	}
	before, err := h.Repo.NodeSnapshot(ctx, node)
	if err != nil || before.ReservedMB() != 2*mem || before.ReservationsMB != mem {
		t.Fatalf("before restart: snapshot %+v err %v, want 1024 reserved with 512 of reservations", before, err)
	}

	// The restarted coordinator: a new pool and repository with the first pool's configuration (the
	// URL setupTestPool guarded, and the test schema's search_path).
	pool2, err := pgxpool.NewWithConfig(ctx, h.Repo.(*postgres.Repository).Pool().Config())
	if err != nil {
		t.Fatalf("second pool: %v", err)
	}
	defer pool2.Close()
	repo2 := postgres.NewRepository(pool2)
	after, err := repo2.NodeSnapshot(ctx, node)
	if err != nil || after.ReservedMB() != before.ReservedMB() || after.ReservationsMB != before.ReservationsMB ||
		len(after.Active) != 1 || !after.Active[0].StartedAt.Equal(before.Active[0].StartedAt) {
		t.Fatalf("after restart: snapshot %+v err %v, want the pre-restart inputs %+v", after, err, before)
	}

	if _, err := repo2.CommitAttempt(ctx, "job_run", running.ID, running.LeaseToken, "w_1", domain.AttemptOutcome{}, func(int) time.Duration { return 0 }); err != nil {
		t.Fatalf("CommitAttempt after restart: %v", err)
	}
	claim, err := repo2.ClaimForPoll(ctx, "w_2", storagetest.AssignTestClaimOpts(false))
	if err != nil {
		t.Fatalf("own-arm claim after restart: %v", err)
	}
	if _, err := repo2.CommitAttempt(ctx, "job_res", claim.Attempt.ID, claim.Attempt.LeaseToken, "w_2", domain.AttemptOutcome{}, func(int) time.Duration { return 0 }); err != nil {
		t.Fatalf("CommitAttempt of the claimed reservation: %v", err)
	}
	if s, err := repo2.NodeSnapshot(ctx, node); err != nil || s.ReservedMB() != 0 {
		t.Fatalf("after both commits: snapshot %+v err %v, want nothing reserved", s, err)
	}
}
