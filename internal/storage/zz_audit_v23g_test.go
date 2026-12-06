package storage_test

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

// TestInMemory_Audit_V23g_LapseArmParity covers Attack 8: in-memory vs PostgreSQL parity on the
// fallback_lapses arm (K = B, B+1 blocked demand jobs, then one zero-demand job, all with lapses >= MaxLapses).
func TestInMemory_Audit_V23g_LapseArmParity(t *testing.T) {
	const b = 50
	mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 256, ReservePercent: 10}
	i64 := func(v int64) *int64 { return &v }

	for _, k := range []int{b, b + 1} {
		t.Run(fmt.Sprintf("K=%d", k), func(t *testing.T) {
			h := newInMemoryPlacementHarness(t)
			repo := h.Repo.(*storage.InMemoryRepository)
			ctx := context.Background()
			nid := storagetest.NodeTestID(1)
			if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
				NodeID: nid, ContractVersion: domain.ContractVersion, AgentVersion: "v",
				Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64(4096 * domain.MiB)},
			}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
				t.Fatal(err)
			}
			if err := repo.RecordNodeTelemetry(ctx, nid, domain.NodeTelemetryReport{
				ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(99), Seq: 1,
				NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64(910 * domain.MiB)},
			}, storagetest.NodeTestInterval); err != nil {
				t.Fatal(err)
			}
			repo.SetPlacementSettings(storage.PlacementSettings{
				Memory: mem, Cooldown: time.Minute, WorkerTimeout: testWorkerTimeout, BatchLimit: b,
			})
			base := h.Now(t)
			for i := 0; i <= k; i++ {
				id, req := fmt.Sprintf("j_mem_%03d", i), &domain.Requirements{MemoryMB: i64(512)}
				if i == k {
					id, req = "j_zero", nil
				}
				ts := base.Add(time.Duration(i) * time.Millisecond)
				if err := repo.SubmitJob(ctx, &domain.Job{
					ID: id, TaskType: "sleep", State: domain.StateQueued,
					Payload: []byte(`{}`), MaxAttempts: 1, TimeoutSeconds: 30,
					Requirements: req, AssignmentLapses: testMaxLapses,
					CreatedAt: ts, UpdatedAt: ts,
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := repo.UpsertWorker(ctx, &domain.Worker{
				ID: "w_1", Version: "v", Status: domain.WorkerStatusHealthy,
				TotalSlots: 12, ExecutesConcurrently: true, SupportedTasks: []string{"sleep"},
				NodeID: &nid, ChecksResources: true,
			}); err != nil {
				t.Fatal(err)
			}
			if err := repo.RecordPoll(ctx, "w_1"); err != nil {
				t.Fatal(err)
			}
			opts := storage.ClaimOptions{
				MaxLapses: testMaxLapses, FallbackAge: testFallbackAge, AgeArmOpen: false,
				Memory: mem, Cooldown: time.Minute, WorkerTimeout: testWorkerTimeout, BatchLimit: b,
			}
			c, err := repo.ClaimForPoll(ctx, "w_1", opts)
			if err != nil {
				t.Fatalf("ClaimForPoll: %v", err)
			}
			if c.Job.ID != "j_zero" {
				t.Fatalf("claimed %q, want j_zero", c.Job.ID)
			}
			if c.FallbackReason != domain.FallbackReasonLapses {
				t.Fatalf("fallback reason %q, want lapses", c.FallbackReason)
			}
		})
	}

	// Negative case: blocked demand jobs on lapse arm, j_zero has lapses=0 and age arm closed -> ErrNoQueuedJobs.
	t.Run("not_on_arm", func(t *testing.T) {
		h := newInMemoryPlacementHarness(t)
		repo := h.Repo.(*storage.InMemoryRepository)
		ctx := context.Background()
		nid := storagetest.NodeTestID(1)
		if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
			NodeID: nid, ContractVersion: domain.ContractVersion, AgentVersion: "v",
			Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64(4096 * domain.MiB)},
		}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
			t.Fatal(err)
		}
		if err := repo.RecordNodeTelemetry(ctx, nid, domain.NodeTelemetryReport{
			ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(99), Seq: 1,
			NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64(910 * domain.MiB)},
		}, storagetest.NodeTestInterval); err != nil {
			t.Fatal(err)
		}
		repo.SetPlacementSettings(storage.PlacementSettings{
			Memory: mem, Cooldown: time.Minute, WorkerTimeout: testWorkerTimeout, BatchLimit: b,
		})
		base := h.Now(t)
		for i := 0; i <= b; i++ {
			id, req, lapses := fmt.Sprintf("j_mem_%03d", i), &domain.Requirements{MemoryMB: i64(512)}, testMaxLapses
			if i == b {
				id, req, lapses = "j_zero", nil, 0
			}
			ts := base.Add(time.Duration(i) * time.Millisecond)
			if err := repo.SubmitJob(ctx, &domain.Job{
				ID: id, TaskType: "sleep", State: domain.StateQueued,
				Payload: []byte(`{}`), MaxAttempts: 1, TimeoutSeconds: 30,
				Requirements: req, AssignmentLapses: lapses,
				CreatedAt: ts, UpdatedAt: ts,
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := repo.UpsertWorker(ctx, &domain.Worker{
			ID: "w_1", Version: "v", Status: domain.WorkerStatusHealthy,
			TotalSlots: 12, ExecutesConcurrently: true, SupportedTasks: []string{"sleep"},
			NodeID: &nid, ChecksResources: true,
		}); err != nil {
			t.Fatal(err)
		}
		if err := repo.RecordPoll(ctx, "w_1"); err != nil {
			t.Fatal(err)
		}
		opts := storage.ClaimOptions{
			MaxLapses: testMaxLapses, FallbackAge: testFallbackAge, AgeArmOpen: false,
			Memory: mem, Cooldown: time.Minute, WorkerTimeout: testWorkerTimeout, BatchLimit: b,
		}
		if _, err := repo.ClaimForPoll(ctx, "w_1", opts); !errors.Is(err, domain.ErrNoQueuedJobs) {
			t.Fatalf("ClaimForPoll: %v, want ErrNoQueuedJobs", err)
		}
	})
}
