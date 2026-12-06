package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// TestInvestigate_V23f_HeadOfLineBatchLimit reproduces the Q1 head-of-line stall on Postgres:
// K holdable-but-currently-blocked memory-demand jobs ahead of one zero-demand control job,
// tested across K = 49, 50, 51 and BatchLimit B = 50 (default) vs B = 500.
func TestInvestigate_V23f_HeadOfLineBatchLimit(t *testing.T) {
	cases := []struct {
		name       string
		k          int
		batchLimit int
		wantClaim  bool
	}{
		{name: "K=49_B=50_default", k: 49, batchLimit: 50, wantClaim: true},
		{name: "K=50_B=50_default", k: 50, batchLimit: 50, wantClaim: false},
		{name: "K=51_B=50_default", k: 51, batchLimit: 50, wantClaim: false},
		{name: "K=50_B=500_raised", k: 50, batchLimit: 500, wantClaim: true},
		{name: "K=51_B=500_raised", k: 51, batchLimit: 500, wantClaim: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, _, repo := newPostgresPlacementHarnessWith(t)
			ctx := context.Background()

			const totalMB int64 = 4096
			mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 256, ReservePercent: 10}
			// ReserveMB(4096 MiB) = 410 MiB; usable = 3686 MiB.
			// Demand = 512 MiB (holdable: 512 <= 3686).
			// Available = 910 MiB => headroom above reserve = 500 MiB < 512 MiB (blocked now).
			const demandMB int64 = 512
			const availMB int64 = 910

			nid := storagetest.NodeTestID(1)
			if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
				NodeID: nid, ContractVersion: domain.ContractVersion, AgentVersion: "v",
				Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(totalMB * domain.MiB)},
			}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
				t.Fatalf("RegisterNode: %v", err)
			}
			h.Advance(t, time.Second)
			if err := repo.RecordNodeTelemetry(ctx, nid, domain.NodeTelemetryReport{
				ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(99), Seq: 1,
				NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64p(availMB * domain.MiB)},
			}, storagetest.NodeTestInterval); err != nil {
				t.Fatalf("RecordNodeTelemetry: %v", err)
			}
			if err := repo.UpsertWorker(ctx, &domain.Worker{
				ID: "w_1", Version: "v", Status: domain.WorkerStatusHealthy, TotalSlots: 12,
				ExecutesConcurrently: true, SupportedTasks: []string{"sleep"},
				NodeID: &nid, ChecksResources: true,
			}); err != nil {
				t.Fatalf("UpsertWorker: %v", err)
			}
			if err := repo.RecordPoll(ctx, "w_1"); err != nil {
				t.Fatalf("RecordPoll: %v", err)
			}
			repo.SetPlacementSettings(storage.PlacementSettings{
				Memory:        mem,
				Cooldown:      time.Minute,
				WorkerTimeout: storagetest.AssignTestWorkerTimeout,
				BatchLimit:    tc.batchLimit,
			})

			base := h.Now(t)
			for i := 0; i < tc.k; i++ {
				ts := base.Add(time.Duration(i) * time.Millisecond)
				if err := repo.SubmitJob(ctx, &domain.Job{
					ID: fmt.Sprintf("j_mem_%03d", i), TaskType: "sleep", State: domain.StateQueued, Payload: []byte(`{}`),
					MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{MemoryMB: i64p(demandMB)},
					CreatedAt: ts, UpdatedAt: ts,
				}); err != nil {
					t.Fatalf("SubmitJob mem %d: %v", i, err)
				}
			}
			zeroTS := base.Add(time.Duration(tc.k) * time.Millisecond)
			if err := repo.SubmitJob(ctx, &domain.Job{
				ID: "j_zero", TaskType: "sleep", State: domain.StateQueued, Payload: []byte(`{}`),
				MaxAttempts: 1, TimeoutSeconds: 30,
				CreatedAt: zeroTS, UpdatedAt: zeroTS,
			}); err != nil {
				t.Fatalf("SubmitJob zero: %v", err)
			}

			// 1. Run round_robin assignment pass + ClaimForPoll.
			res, err := repo.AssignQueuedJobs(ctx, storage.AssignParams{
				AcceptWindow:  5 * time.Second,
				WorkerTimeout: storagetest.AssignTestWorkerTimeout,
				BatchLimit:    tc.batchLimit,
				MaxLapses:     3,
				Memory:        mem,
				Cooldown:      time.Minute,
			})
			if err != nil {
				t.Fatalf("AssignQueuedJobs: %v", err)
			}

			claim, cerr := repo.ClaimForPoll(ctx, "w_1", storage.ClaimOptions{
				MaxLapses:     3,
				FallbackAge:   30 * time.Second,
				AgeArmOpen:    false,
				Memory:        mem,
				Cooldown:      time.Minute,
				WorkerTimeout: storagetest.AssignTestWorkerTimeout,
				BatchLimit:    tc.batchLimit,
			})

			gotClaim := cerr == nil && claim != nil && claim.Job.ID == "j_zero"
			t.Logf("round_robin pass: candidates_read=%v reserved=%d claim_err=%v got_zero=%v",
				res.CandidatesRead, res.Reserved, cerr, gotClaim)
			if gotClaim != tc.wantClaim {
				t.Fatalf("gotClaim=%v, want %v (cerr=%v)", gotClaim, tc.wantClaim, cerr)
			}
			if !tc.wantClaim && !errors.Is(cerr, domain.ErrNoQueuedJobs) {
				t.Fatalf("expected ErrNoQueuedJobs when not claimed, got %v", cerr)
			}

			// 2. Also verify fallback age arm (if pass silent & FallbackAge elapsed): claimScanReadSQL has the same LIMIT B.
			if !tc.wantClaim {
				h.Advance(t, 35*time.Second)
				// Refresh node telemetry & worker heartbeat/poll so worker stays HEALTHY & telemetry fresh.
				if err := repo.RecordNodeTelemetry(ctx, nid, domain.NodeTelemetryReport{
					ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(99), Seq: 2,
					NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64p(availMB * domain.MiB)},
				}, storagetest.NodeTestInterval); err != nil {
					t.Fatalf("RecordNodeTelemetry 2: %v", err)
				}
				if err := repo.UpsertWorker(ctx, &domain.Worker{
					ID: "w_1", Version: "v", Status: domain.WorkerStatusHealthy, TotalSlots: 12,
					ExecutesConcurrently: true, SupportedTasks: []string{"sleep"},
					NodeID: &nid, ChecksResources: true,
				}); err != nil {
					t.Fatalf("UpsertWorker 2: %v", err)
				}
				_, ageErr := repo.ClaimForPoll(ctx, "w_1", storage.ClaimOptions{
					MaxLapses:     3,
					FallbackAge:   30 * time.Second,
					AgeArmOpen:    true,
					Memory:        mem,
					Cooldown:      time.Minute,
					WorkerTimeout: storagetest.AssignTestWorkerTimeout,
					BatchLimit:    tc.batchLimit,
				})
				t.Logf("fallback age arm after 35s: err=%v", ageErr)
				if !errors.Is(ageErr, domain.ErrNoQueuedJobs) {
					t.Fatalf("expected fallback age arm to also hit ErrNoQueuedJobs at K=%d B=%d, got %v", tc.k, tc.batchLimit, ageErr)
				}
			}
		})
	}
}
