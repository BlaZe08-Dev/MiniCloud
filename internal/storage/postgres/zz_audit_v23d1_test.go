package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

func auditSetupPG(t *testing.T) (storagetest.PlacementHarness, *pgxpool.Pool, *postgres.Repository) {
	t.Helper()
	h, pool, repo := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()
	n1 := storagetest.NodeTestID(1)
	n2 := storagetest.NodeTestID(2)
	for i, nid := range []string{n1, n2} {
		if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
			NodeID: nid, DisplayName: nid, ContractVersion: domain.ContractVersion, AgentVersion: "v1.0.0",
			Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(4096 * domain.MiB)},
		}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
			t.Fatalf("RegisterNode(%s): %v", nid, err)
		}
		if err := repo.RecordNodeTelemetry(ctx, nid, domain.NodeTelemetryReport{
			ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(98 + i), Seq: 1,
			NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64p(3072 * domain.MiB)},
		}, storagetest.NodeTestInterval); err != nil {
			t.Fatalf("RecordNodeTelemetry(%s): %v", nid, err)
		}
	}
	for _, w := range []struct {
		id     string
		nodeID *string
		checks bool
	}{
		{"w1", &n1, true},
		{"w1b", &n1, true},
		{"w2", &n2, true},
		{"w_nonode", nil, false},
	} {
		if err := repo.UpsertWorker(ctx, &domain.Worker{
			ID: w.id, Version: "v1.0.0", Status: domain.WorkerStatusHealthy, TotalSlots: 2, ExecutesConcurrently: true,
			SupportedTasks: []string{"echo"}, LastHeartbeatAt: h.Now(t), NodeID: w.nodeID, ChecksResources: w.checks,
		}); err != nil {
			t.Fatal(err)
		}
	}
	return h, pool, repo
}

func auditSubmitDemandJobPG(t *testing.T, repo storage.Repository, id string, maxAttempts int, memMB int64) {
	t.Helper()
	if err := repo.SubmitJob(context.Background(), &domain.Job{
		ID: id, TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued, MaxAttempts: maxAttempts, TimeoutSeconds: 60,
		Requirements: &domain.Requirements{MemoryMB: &memMB},
	}); err != nil {
		t.Fatalf("SubmitJob(%s): %v", id, err)
	}
}

func TestAudit_V23d1_Postgres_ErrorParityWithCommitAttempt(t *testing.T) {
	ctx := context.Background()
	dp := storage.DeclineParams{MaxDeclines: 5, Cooldown: time.Minute}
	zeroBO := func(int) time.Duration { return 0 }
	failOutcome := domain.AttemptOutcome{ExitCode: 1, Error: "boom", ErrorClassification: domain.ClassTransient}
	okOutcome := domain.AttemptOutcome{ExitCode: 0, Output: "ok"}

	type setupFn func(t *testing.T, h storagetest.PlacementHarness, pool *pgxpool.Pool, repo *postgres.Repository) (jobID, attID, tok, workerID string, wantErr error, commitWritesEvent bool)
	cases := []struct {
		name  string
		setup setupFn
	}{
		{
			name: "unknown_job",
			setup: func(t *testing.T, _ storagetest.PlacementHarness, _ *pgxpool.Pool, _ *postgres.Repository) (string, string, string, string, error, bool) {
				return "no-such-job", "no-att", "tok", "w1", domain.ErrJobNotFound, false
			},
		},
		{
			name: "terminal_completed_running_attempt",
			setup: func(t *testing.T, h storagetest.PlacementHarness, _ *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j1", 3, 512)
				att, err := repo.DispatchJob(ctx, "j1", "w1")
				if err != nil {
					t.Fatal(err)
				}
				h.ForceJobState(t, "j1", domain.StateSucceeded)
				return "j1", att.ID, att.LeaseToken, "w1", domain.ErrJobAlreadyTerminal, true
			},
		},
		{
			name: "terminal_cancelled_running_attempt",
			setup: func(t *testing.T, h storagetest.PlacementHarness, _ *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j2", 3, 512)
				att, err := repo.DispatchJob(ctx, "j2", "w1")
				if err != nil {
					t.Fatal(err)
				}
				h.ForceJobState(t, "j2", domain.StateCancelled)
				return "j2", att.ID, att.LeaseToken, "w1", domain.ErrJobAlreadyTerminal, true
			},
		},
		{
			name: "terminal_failed_closed_attempt",
			setup: func(t *testing.T, _ storagetest.PlacementHarness, _ *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j3", 1, 512)
				att, err := repo.DispatchJob(ctx, "j3", "w1")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := repo.CommitAttempt(ctx, "j3", att.ID, att.LeaseToken, "w1", failOutcome, zeroBO); err != nil {
					t.Fatal(err)
				}
				return "j3", att.ID, att.LeaseToken, "w1", domain.ErrJobAlreadyTerminal, true
			},
		},
		{
			name: "terminal_unknown_attempt",
			setup: func(t *testing.T, _ storagetest.PlacementHarness, _ *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j4", 3, 512)
				att, err := repo.DispatchJob(ctx, "j4", "w1")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := repo.CommitAttempt(ctx, "j4", att.ID, att.LeaseToken, "w1", okOutcome, nil); err != nil {
					t.Fatal(err)
				}
				// ADR-0025 Section 6.6 (V3-2d): unknown attempt on a terminal job, was ErrJobAlreadyTerminal.
				return "j4", "unknown-att", "tok", "w1", domain.ErrStaleAttempt, false
			},
		},
		{
			name: "lost_attempt",
			setup: func(t *testing.T, _ storagetest.PlacementHarness, pool *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j5", 3, 512)
				att, err := repo.DispatchJob(ctx, "j5", "w1")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := pool.Exec(ctx, `UPDATE attempts SET state = 'LOST', finished_at = now() WHERE id = $1`, att.ID); err != nil {
					t.Fatal(err)
				}
				return "j5", att.ID, att.LeaseToken, "w1", domain.ErrLeaseExpired, true
			},
		},
		{
			name: "lost_and_superseded_attempt",
			setup: func(t *testing.T, h storagetest.PlacementHarness, pool *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j6", 3, 512)
				att1, err := repo.DispatchJob(ctx, "j6", "w1")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := pool.Exec(ctx, `UPDATE attempts SET state = 'LOST', finished_at = now() WHERE id = $1`, att1.ID); err != nil {
					t.Fatal(err)
				}
				h.ForceJobState(t, "j6", domain.StateQueued)
				if _, err := repo.DispatchJob(ctx, "j6", "w2"); err != nil {
					t.Fatal(err)
				}
				// ADR-0025 Section 6.6 (V3-2d): wrong token on a LOST attempt, was ErrLeaseExpired plus a
				// DIAGNOSTIC_LATE_RESULT commit event; now ErrStaleAttempt and nothing written.
				return "j6", att1.ID, "wrong-token", "w1", domain.ErrStaleAttempt, false
			},
		},
		{
			name: "superseded_attempt",
			setup: func(t *testing.T, _ storagetest.PlacementHarness, _ *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j7", 3, 512)
				att1, err := repo.DispatchJob(ctx, "j7", "w1")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := repo.DeclineAttempt(ctx, "j7", att1.ID, att1.LeaseToken, "w1", domain.DeclineMemory, dp); err != nil {
					t.Fatal(err)
				}
				if _, err := repo.DispatchJob(ctx, "j7", "w2"); err != nil {
					t.Fatal(err)
				}
				return "j7", att1.ID, att1.LeaseToken, "w1", domain.ErrStaleAttempt, false
			},
		},
		{
			name: "not_running_current_attempt",
			setup: func(t *testing.T, _ storagetest.PlacementHarness, _ *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j8", 3, 512)
				att1, err := repo.DispatchJob(ctx, "j8", "w1")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := repo.DeclineAttempt(ctx, "j8", att1.ID, att1.LeaseToken, "w1", domain.DeclineMemory, dp); err != nil {
					t.Fatal(err)
				}
				return "j8", att1.ID, att1.LeaseToken, "w1", domain.ErrStaleAttempt, false
			},
		},
		{
			name: "wrong_token",
			setup: func(t *testing.T, _ storagetest.PlacementHarness, _ *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j9", 3, 512)
				att, err := repo.DispatchJob(ctx, "j9", "w1")
				if err != nil {
					t.Fatal(err)
				}
				return "j9", att.ID, "bad-token", "w1", domain.ErrStaleAttempt, false
			},
		},
		{
			name: "wrong_worker",
			setup: func(t *testing.T, _ storagetest.PlacementHarness, _ *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j10", 3, 512)
				att, err := repo.DispatchJob(ctx, "j10", "w1")
				if err != nil {
					t.Fatal(err)
				}
				return "j10", att.ID, att.LeaseToken, "w2", &domain.WorkerMismatchError{AssignedWorker: "w1", ReportingWorker: "w2"}, false
			},
		},
		{
			name: "unknown_attempt_on_running_job",
			setup: func(t *testing.T, _ storagetest.PlacementHarness, _ *pgxpool.Pool, repo *postgres.Repository) (string, string, string, string, error, bool) {
				auditSubmitDemandJobPG(t, repo, "j11", 3, 512)
				if _, err := repo.DispatchJob(ctx, "j11", "w1"); err != nil {
					t.Fatal(err)
				}
				return "j11", "no-such-att", "tok", "w1", domain.ErrStaleAttempt, false
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hC, poolC, repoC := auditSetupPG(t)
			jobC, attC, tokC, wC, wantErr, commitWritesEvent := tc.setup(t, hC, poolC, repoC)
			evBeforeC, _ := repoC.ListEventsByJob(ctx, jobC)
			_, errC := repoC.CommitAttempt(ctx, jobC, attC, tokC, wC, okOutcome, nil)
			evAfterC, _ := repoC.ListEventsByJob(ctx, jobC)

			hD, poolD, repoD := auditSetupPG(t)
			jobD, attD, tokD, wD, _, _ := tc.setup(t, hD, poolD, repoD)
			evBeforeD, _ := repoD.ListEventsByJob(ctx, jobD)
			_, errD := repoD.DeclineAttempt(ctx, jobD, attD, tokD, wD, domain.DeclineMemory, dp)
			evAfterD, _ := repoD.ListEventsByJob(ctx, jobD)

			var wm *domain.WorkerMismatchError
			if errors.As(wantErr, &wm) {
				var wmC, wmD *domain.WorkerMismatchError
				if !errors.As(errC, &wmC) || !errors.As(errD, &wmD) {
					t.Fatalf("WorkerMismatch parity: commit=%v decline=%v", errC, errD)
				}
			} else if !errors.Is(errC, wantErr) || !errors.Is(errD, wantErr) {
				t.Fatalf("err parity: commit=%v decline=%v want=%v", errC, errD, wantErr)
			}

			if tc.name == "terminal_completed_running_attempt" || tc.name == "terminal_cancelled_running_attempt" {
				if len(evAfterD) != len(evBeforeD)+1 || len(evAfterC) != len(evBeforeC)+1 {
					t.Fatalf("terminal RUNNING close events: commit=%d->%d decline=%d->%d",
						len(evBeforeC), len(evAfterC), len(evBeforeD), len(evAfterD))
				}
				if _, errD2 := repoD.DeclineAttempt(ctx, jobD, attD, tokD, wD, domain.DeclineMemory, dp); !errors.Is(errD2, domain.ErrJobAlreadyTerminal) {
					t.Fatalf("second decline err = %v", errD2)
				}
				evAfterD2, _ := repoD.ListEventsByJob(ctx, jobD)
				if len(evAfterD2) != len(evAfterD) {
					t.Fatalf("replayed terminal decline wrote %d events", len(evAfterD2)-len(evAfterD))
				}
			} else {
				if len(evAfterD) != len(evBeforeD) {
					t.Fatalf("DeclineAttempt wrote %d events on %s", len(evAfterD)-len(evBeforeD), tc.name)
				}
				if commitWritesEvent && len(evAfterC) != len(evBeforeC)+1 {
					t.Fatalf("CommitAttempt expected +1 event, got %d->%d", len(evBeforeC), len(evAfterC))
				}
			}
		})
	}
}

func TestAudit_V23d1_Postgres_Cap20_AndInvalidMaxDeclines(t *testing.T) {
	ctx := context.Background()
	h, pool, repo := auditSetupPG(t)

	auditSubmitDemandJobPG(t, repo, "j-bad", 3, 512)
	att, err := repo.DispatchJob(ctx, "j-bad", "w1")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []int{0, -1} {
		if _, err := repo.DeclineAttempt(ctx, "j-bad", att.ID, att.LeaseToken, "w1", domain.DeclineMemory, storage.DeclineParams{MaxDeclines: bad, Cooldown: time.Minute}); !errors.Is(err, domain.ErrInvalidRequest) {
			t.Fatalf("MaxDeclines=%d: got %v, want ErrInvalidRequest", bad, err)
		}
	}

	auditSubmitDemandJobPG(t, repo, "j-cap20", 3, 512)
	dp := storage.DeclineParams{MaxDeclines: 20, Cooldown: time.Minute}
	for i := 1; i <= 20; i++ {
		w := "w1"
		if i%2 == 0 {
			w = "w2"
		}
		a, err := repo.DispatchJob(ctx, "j-cap20", w)
		if err != nil {
			t.Fatalf("dispatch %d: %v", i, err)
		}
		if a.AttemptNo != i {
			t.Fatalf("attempt_no = %d, want %d", a.AttemptNo, i)
		}
		job, err := repo.DeclineAttempt(ctx, "j-cap20", a.ID, a.LeaseToken, w, domain.DeclineMemory, dp)
		if err != nil {
			t.Fatalf("decline %d: %v", i, err)
		}
		wantState := domain.StateQueued
		if i == 20 {
			wantState = domain.StateFailed
		}
		if job.State != wantState {
			t.Fatalf("after decline %d: state=%s, want %s", i, job.State, wantState)
		}
		h.Advance(t, 2*time.Minute)
	}
	var resCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM results WHERE job_id = $1`, "j-cap20").Scan(&resCount); err != nil {
		t.Fatal(err)
	}
	if resCount != 0 {
		t.Fatalf("results row count = %d, want 0", resCount)
	}
}

func TestAudit_V23d1_Postgres_EndToEndCycleCooldownAndEdges(t *testing.T) {
	ctx := context.Background()
	h, pool, repo := auditSetupPG(t)
	dp := storage.DeclineParams{MaxDeclines: 2, Cooldown: time.Minute}
	ps := storage.PlacementSettings{
		Memory: domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512}, Cooldown: time.Minute, WorkerTimeout: time.Hour, BatchLimit: 100,
	}
	repo.SetPlacementSettings(ps)

	oddJobID := "job:odd/1#a"
	oddWorkerID := "w:odd/1#a"
	n1 := storagetest.NodeTestID(1)
	if err := repo.UpsertWorker(ctx, &domain.Worker{
		ID: oddWorkerID, Version: "v1.0.0", Status: domain.WorkerStatusHealthy, TotalSlots: 1, ExecutesConcurrently: true,
		SupportedTasks: []string{"echo"}, LastHeartbeatAt: h.Now(t), NodeID: &n1, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}
	auditSubmitDemandJobPG(t, repo, oddJobID, 3, 512)

	if _, err := repo.AssignQueuedJobs(ctx, storagetest.AdmissionParams(ps)); err != nil {
		t.Fatal(err)
	}

	jClaim1, c1, err := repo.DispatchNextJob(ctx, oddWorkerID)
	if err != nil || jClaim1 == nil || c1 == nil {
		t.Fatalf("DispatchNextJob(%s): job=%v att=%v err=%v", oddWorkerID, jClaim1, c1, err)
	}
	j1, err := repo.DeclineAttempt(ctx, oddJobID, c1.ID, c1.LeaseToken, oddWorkerID, domain.DeclineMemory, dp)
	if err != nil {
		t.Fatal(err)
	}
	if j1.State != domain.StateQueued {
		t.Fatalf("after decline 1: state=%s", j1.State)
	}
	// Check waiting_since set and unplaceable columns NULL
	var waitingSet bool
	var uReason, uDetail *string
	var uSince, uEp *time.Time
	if err := pool.QueryRow(ctx, `SELECT waiting_since IS NOT NULL, unplaceable_since, unplaceable_reason, unplaceable_detail, unplaceable_episode_at FROM jobs WHERE id = $1`, oddJobID).
		Scan(&waitingSet, &uSince, &uReason, &uDetail, &uEp); err != nil {
		t.Fatal(err)
	}
	if !waitingSet || uSince != nil || uReason != nil || uDetail != nil || uEp != nil {
		t.Fatalf("waiting=%v unplaceable=(%v,%v,%v,%v)", waitingSet, uSince, uReason, uDetail, uEp)
	}
	// w1b on same node n1 blocked by cooldown
	if _, _, err := repo.DispatchNextJob(ctx, "w1b"); !errors.Is(err, domain.ErrNoQueuedJobs) {
		t.Fatalf("w1b on same node n1: got %v, want ErrNoQueuedJobs", err)
	}
	// Advance past cooldown -> refresh telemetry and w1b can claim! (PostgreSQL cooldown boundary check)
	h.Advance(t, time.Minute+time.Second)
	if err := repo.RecordNodeTelemetry(ctx, n1, domain.NodeTelemetryReport{
		ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(98), Seq: 2,
		NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64p(3072 * domain.MiB)},
	}, storagetest.NodeTestInterval); err != nil {
		t.Fatal(err)
	}
	_, c2, err := repo.DispatchNextJob(ctx, "w1b")
	if err != nil || c2 == nil {
		t.Fatalf("w1b after cooldown: att=%v err=%v", c2, err)
	}
	if c2.AttemptNo != 2 {
		t.Fatalf("attempt_no = %d, want 2", c2.AttemptNo)
	}
	j2, err := repo.DeclineAttempt(ctx, oddJobID, c2.ID, c2.LeaseToken, "w1b", domain.DeclineMemory, dp)
	if err != nil {
		t.Fatal(err)
	}
	if j2.State != domain.StateFailed {
		t.Fatalf("after decline 2: state=%s, want FAILED", j2.State)
	}

	// Edge: probe_unknown without node -> node_id NULL in event
	auditSubmitDemandJobPG(t, repo, "j-nonode", 3, 512)
	aNoNode, err := repo.DispatchJob(ctx, "j-nonode", "w_nonode")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.DeclineAttempt(ctx, "j-nonode", aNoNode.ID, aNoNode.LeaseToken, "w_nonode", domain.DeclineReason("bogus"), dp); !errors.Is(err, domain.ErrInvalidRequest) {
		t.Fatalf("unknown reason: got %v, want ErrInvalidRequest", err)
	}
	if _, err := repo.DeclineAttempt(ctx, "j-nonode", aNoNode.ID, aNoNode.LeaseToken, "w_nonode", domain.DeclineProbeUnknown, dp); err != nil {
		t.Fatal(err)
	}
	evs, _ := repo.ListEventsByJob(ctx, "j-nonode")
	lastEv := evs[len(evs)-1]
	if lastEv.EventType != domain.JobEventDeclined || lastEv.Details["node_id"] != nil {
		t.Fatalf("probe_unknown without node: event=%+v", lastEv)
	}
}

func TestAudit_V23d1_Postgres_ConcurrentDeclineCancelSweepClaimPassRegister(t *testing.T) {
	ctx := context.Background()
	dp := storage.DeclineParams{MaxDeclines: 5, Cooldown: time.Minute}
	ps := storage.PlacementSettings{
		Memory: domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512}, Cooldown: time.Minute, WorkerTimeout: time.Hour, BatchLimit: 100,
	}
	for iter := range 5 {
		h, _, repo := auditSetupPG(t)
		repo.SetPlacementSettings(ps)
		jobID := fmt.Sprintf("j-race-%d", iter)
		auditSubmitDemandJobPG(t, repo, jobID, 3, 512)
		att, err := repo.DispatchJob(ctx, jobID, "w1")
		if err != nil {
			t.Fatal(err)
		}
		h.Advance(t, time.Minute)
		var wg sync.WaitGroup
		wg.Add(6)
		errs := make(chan error, 6)
		go func() {
			defer wg.Done()
			_, err := repo.DeclineAttempt(ctx, jobID, att.ID, att.LeaseToken, "w1", domain.DeclineMemory, dp)
			errs <- err
		}()
		go func() {
			defer wg.Done()
			_, err := repo.CancelJob(ctx, jobID)
			errs <- err
		}()
		go func() {
			defer wg.Done()
			_, err := repo.SweepExpiredLeases(ctx, domain.SweepParams{Limit: 10, Backoff: func(int) time.Duration { return 0 }})
			errs <- err
		}()
		go func() {
			defer wg.Done()
			_, _, err := repo.DispatchNextJob(ctx, "w2")
			if errors.Is(err, domain.ErrNoQueuedJobs) {
				err = nil
			}
			errs <- err
		}()
		go func() {
			defer wg.Done()
			_, err := repo.AssignQueuedJobs(ctx, storagetest.AdmissionParams(ps))
			errs <- err
		}()
		go func() {
			defer wg.Done()
			n1 := storagetest.NodeTestID(1)
			err := repo.UpsertWorker(ctx, &domain.Worker{
				ID: "w1", Version: "v1.0.0", Status: domain.WorkerStatusHealthy, TotalSlots: 2, ExecutesConcurrently: true,
				SupportedTasks: []string{"echo"}, LastHeartbeatAt: h.Now(t), NodeID: &n1, ChecksResources: true,
			})
			errs <- err
		}()
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil && !errors.Is(err, domain.ErrStaleAttempt) && !errors.Is(err, domain.ErrLeaseExpired) && !errors.Is(err, domain.ErrJobAlreadyTerminal) {
				t.Fatalf("iter %d unexpected error (deadlock/timeout?): %v", iter, err)
			}
		}
	}
}
