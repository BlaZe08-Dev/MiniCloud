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

// TestInMemory_Backfill_V23g is the in-memory side of the V2-3g backfill read, the same setup as the
// PostgreSQL TestBackfill_V23g_* tests: K blocked memory jobs ahead of one job "behind". A job without
// requirements is taken on every path for every K; an os-only job is not (the documented limit).
func TestInMemory_Backfill_V23g(t *testing.T) {
	const b = 50
	mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 256, ReservePercent: 10}
	i64 := func(v int64) *int64 { return &v }
	osLinux := "linux"
	paths := []string{"pass", "fifo_pull", "fallback_age"}
	for _, path := range paths {
		for _, tc := range []struct {
			k      int
			behind *domain.Requirements
			want   bool
		}{
			{49, nil, true}, {50, nil, true}, {51, nil, true},
			{50, &domain.Requirements{OS: &osLinux}, false},
		} {
			t.Run(fmt.Sprintf("%s/K=%d/zero=%v", path, tc.k, tc.behind == nil), func(t *testing.T) {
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
				repo.SetPlacementSettings(storage.PlacementSettings{Memory: mem, Cooldown: time.Minute,
					WorkerTimeout: testWorkerTimeout, BatchLimit: b})
				base := h.Now(t)
				for i := 0; i <= tc.k; i++ {
					id, req := fmt.Sprintf("j_mem_%03d", i), &domain.Requirements{MemoryMB: i64(512)}
					if i == tc.k {
						id, req = "j_behind", tc.behind
					}
					ts := base.Add(time.Duration(i) * time.Millisecond)
					if err := repo.SubmitJob(ctx, &domain.Job{ID: id, TaskType: "sleep", State: domain.StateQueued,
						Payload: []byte(`{}`), MaxAttempts: 1, TimeoutSeconds: 30, Requirements: req, CreatedAt: ts, UpdatedAt: ts}); err != nil {
						t.Fatal(err)
					}
				}
				if path == "fallback_age" {
					h.Advance(t, testFallbackAge+time.Second)
				}
				if err := repo.UpsertWorker(ctx, &domain.Worker{ID: "w_1", Version: "v", Status: domain.WorkerStatusHealthy,
					TotalSlots: 12, ExecutesConcurrently: true, SupportedTasks: []string{"sleep"}, NodeID: &nid, ChecksResources: true}); err != nil {
					t.Fatal(err)
				}
				if err := repo.RecordPoll(ctx, "w_1"); err != nil {
					t.Fatal(err)
				}
				opts := storage.ClaimOptions{MaxLapses: testMaxLapses, FallbackAge: testFallbackAge, AgeArmOpen: path == "fallback_age",
					Memory: mem, Cooldown: time.Minute, WorkerTimeout: testWorkerTimeout, BatchLimit: b}
				var got string
				var err error
				switch path {
				case "pass":
					if _, err := repo.AssignQueuedJobs(ctx, storage.AssignParams{AcceptWindow: testAcceptWindow, WorkerTimeout: testWorkerTimeout,
						BatchLimit: b, MaxLapses: testMaxLapses, Memory: mem, Cooldown: time.Minute}); err != nil {
						t.Fatal(err)
					}
					fallthrough
				case "fallback_age":
					var c *storage.AssignedClaim
					if c, err = repo.ClaimForPoll(ctx, "w_1", opts); err == nil {
						got = c.Job.ID
					}
				case "fifo_pull":
					var j *domain.Job
					if j, _, err = repo.DispatchNextJob(ctx, "w_1"); err == nil {
						got = j.ID
					}
				}
				if err != nil && !errors.Is(err, domain.ErrNoQueuedJobs) {
					t.Fatalf("claim: %v", err)
				}
				if (got == "j_behind") != tc.want || (got != "" && got != "j_behind") {
					t.Fatalf("claimed %q, want j_behind=%v", got, tc.want)
				}
			})
		}
	}
}
