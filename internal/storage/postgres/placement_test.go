package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// newPostgresPlacementHarness builds the ADR-0023 slice V2-3b placement harness: the assignment
// harness, with Advance also moving the node tables' timestamps back.
func newPostgresPlacementHarness(t *testing.T) storagetest.PlacementHarness {
	h, _, _ := newPostgresPlacementHarnessWith(t)
	return h
}

func newPostgresPlacementHarnessWith(t *testing.T, opts ...postgres.Option) (storagetest.PlacementHarness, *pgxpool.Pool, *postgres.Repository) {
	ah, pool, repo := newPostgresAssignmentHarnessWithRepo(t, opts...)
	ctx := context.Background()
	ah.Advance = func(t *testing.T, d time.Duration) {
		shiftTimestampsBack(t, pool, d)
		shiftNodeTimestampsBack(t, pool, d)
		// The ADR-0023 V2-3c job timestamps, which the ADR-0017 helper above predates.
		if _, err := pool.Exec(ctx, `UPDATE jobs SET unplaceable_since = unplaceable_since - $1::interval,
			unplaceable_episode_at = unplaceable_episode_at - $1::interval, waiting_since = waiting_since - $1::interval`, d); err != nil {
			t.Fatalf("shift placement timestamps back by %v: %v", d, err)
		}
	}
	h := storagetest.PlacementHarness{
		AssignmentHarness: ah,
		ForceJobState: func(t *testing.T, jobID string, state domain.JobState) {
			t.Helper()
			if _, err := pool.Exec(ctx, `UPDATE jobs SET state = $1 WHERE id = $2`, string(state), jobID); err != nil {
				t.Fatalf("force job %s to %s: %v", jobID, state, err)
			}
		},
		ForceAttemptState: func(t *testing.T, attemptID string, state domain.AttemptState) {
			t.Helper()
			if _, err := pool.Exec(ctx, `UPDATE attempts SET state = $1 WHERE id = $2`, string(state), attemptID); err != nil {
				t.Fatalf("force attempt %s to %s: %v", attemptID, state, err)
			}
		},
		SetNotBefore: func(t *testing.T, jobID string, in time.Duration) {
			t.Helper()
			if _, err := pool.Exec(ctx, `UPDATE jobs SET not_before = clock_timestamp() + $2::interval WHERE id = $1`, jobID, in); err != nil {
				t.Fatalf("set not_before of %s: %v", jobID, err)
			}
		},
		SetDeclined: func(t *testing.T, attemptID string, reason domain.DeclineReason) {
			t.Helper()
			if _, err := pool.Exec(ctx, `UPDATE attempts SET state = 'DECLINED', decline_reason = $2, finished_at = clock_timestamp() WHERE id = $1`,
				attemptID, string(reason)); err != nil {
				t.Fatalf("set attempt %s DECLINED: %v", attemptID, err)
			}
		},
		HoldableEval: func(t *testing.T, s storage.PlacementSettings) map[string]map[string]bool {
			t.Helper()
			out := map[string]map[string]bool{"submit": {}, "passCandidateSQL": {}, "claimScanReadSQL": {}}
			rows, _ := pool.Query(ctx, `SELECT id, unplaceable_reason IS NULL FROM jobs`)
			ids, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
				var id string
				var ok bool
				err := r.Scan(&id, &ok)
				out["submit"][id] = ok
				return id, err
			})
			if err != nil {
				t.Fatalf("read jobs: %v", err)
			}
			wt, m := s.WorkerTimeout.Seconds(), s.Memory
			for name, q := range map[string]func(tx pgx.Tx) (pgx.Rows, error){
				"passCandidateSQL": func(tx pgx.Tx) (pgx.Rows, error) {
					return tx.Query(ctx, postgres.PassCandidateSQL, "echo", 1000, 10000, wt, m.Configured, m.MinFreeReserveMB, m.ReservePercent)
				},
				"claimScanReadSQL": func(tx pgx.Tx) (pgx.Rows, error) {
					return tx.Query(ctx, postgres.ClaimScanReadSQL, []string{"echo"}, true, 0, false, 0.0, wt, m.Configured, m.MinFreeReserveMB, m.ReservePercent, 10000)
				},
			} {
				for _, id := range ids {
					out[name][id] = false
				}
				tx, err := pool.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				rows, err := q(tx)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				for rows.Next() {
					var id string
					var a, b, c any
					if err := rows.Scan(&id, &a, &b, &c); err != nil {
						t.Fatalf("%s scan: %v", name, err)
					}
					out[name][id] = true
				}
				if err := rows.Err(); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				_ = tx.Rollback(ctx)
			}
			return out
		},
	}
	return h, pool, repo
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

// The shared ADR-0023 slice V2-3c admission cases (storagetest/admission.go).

func TestConformance_LegacyWorker_ZeroDemandUnchanged_ConstraintRefused(t *testing.T) {
	storagetest.RunLegacyWorkerZeroDemandUnchangedConstraintRefusedConformance(t, newPostgresPlacementHarness)
}

func TestConformance_NodeReserve_UnknownCapacityRefusesDemand(t *testing.T) {
	storagetest.RunNodeReserveUnknownCapacityRefusesDemandConformance(t, newPostgresPlacementHarness)
}

func TestConformance_OwnArm_NodeChangedRevokes(t *testing.T) {
	storagetest.RunOwnArmNodeChangedRevokesConformance(t, newPostgresPlacementHarness)
}

func TestConformance_FallbackArm_SkipsInadmissibleHead(t *testing.T) {
	storagetest.RunFallbackArmSkipsInadmissibleHeadConformance(t, newPostgresPlacementHarness)
}

func TestConformance_FifoPull_RulesAndBoundedScan(t *testing.T) {
	storagetest.RunFifoPullRulesAndBoundedScanConformance(t, newPostgresPlacementHarness)
}

func TestProperty_BatchHeadSkipsNeverFits(t *testing.T) {
	storagetest.RunBatchHeadSkipsNeverFitsProperty(t, newPostgresPlacementHarness)
}

func TestProperty_Pass_S1WithMixedDemand(t *testing.T) {
	storagetest.RunPassS1WithMixedDemandProperty(t, newPostgresPlacementHarness)
}

func TestConformance_Cooldown_EveryPath(t *testing.T) {
	storagetest.RunCooldownEveryPathConformance(t, newPostgresPlacementHarness)
}

func TestConformance_NodeReserve_TwoWorkersOneNode_NoOvercommit(t *testing.T) {
	storagetest.RunNodeReserveTwoWorkersOneNodeNoOvercommitConformance(t, newPostgresPlacementHarness)
}

func TestConformance_NodeReserve_TelemetryAndHeadroom(t *testing.T) {
	storagetest.RunNodeReserveTelemetryAndHeadroomConformance(t, newPostgresPlacementHarness)
}

func TestConformance_Holdable_SQLMatchesDomain(t *testing.T) {
	storagetest.RunHoldableSQLMatchesDomainConformance(t, newPostgresPlacementHarness)
}

// The shared ADR-0023 slice V2-3c unplaceable cases (storagetest/unplaceable.go), one test per case.

func runUnplaceableCase(t *testing.T, cases []storagetest.UnplaceableCase, name string) {
	t.Helper()
	for _, c := range cases {
		if c.Name == name {
			c.Run(t, newPostgresPlacementHarness)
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
	storagetest.RunWaitingSinceSitesConformance(t, newPostgresPlacementHarness)
}

func TestConformance_UnplaceableColumns_EveryClaimSite(t *testing.T) {
	storagetest.RunUnplaceableColumnSitesConformance(t, newPostgresPlacementHarness)
}

// ADR-0026 Section 7.2 (V3-3b): drain, both repositories.
func TestConformance_WorkerDrain(t *testing.T) {
	storagetest.RunWorkerDrainConformance(t, newPostgresPlacementHarness)
}
