package coordinator_test

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Attack 8b: Concurrent lock-order and race test across poll, decline, cancel, commit, renew,
// submit, job reads and SetPlacementSettings with a deadlock watchdog. Runs 1s by default in
// normal gates, or 60s when MINICLOUD_AUDIT_60S=1.
func TestAuditV23d2a_Attack8_ConcurrentLockOrder(t *testing.T) {
	dur := 1 * time.Second
	if os.Getenv("MINICLOUD_AUDIT_60S") == "1" {
		dur = 60 * time.Second
	}

	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)
	ctx := context.Background()

	n1 := "00000000-0000-4000-8000-000000000001"
	mem := int64(8589934592)
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: n1, DisplayName: "n1", ContractVersion: 1, AgentVersion: "1",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: &mem},
	}, domain.HardwareChangePolicy{MaxChanges: 10, Window: time.Minute}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	avail := int64(6442450944)
	if err := repo.RecordNodeTelemetry(ctx, n1, domain.NodeTelemetryReport{
		ContractVersion: 1, SessionID: "00000000-0000-4000-8000-0000000000a1", Seq: 1,
		NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: &avail},
	}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterWorker(ctx, &domain.Worker{
		ID: "w1", Version: "1", TotalSlots: 8, SupportedTasks: []string{"echo"},
		NodeID: &n1, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	var ops atomic.Int64
	var lastProgress atomic.Int64
	lastProgress.Store(time.Now().UnixNano())
	bump := func() {
		ops.Add(1)
		lastProgress.Store(time.Now().UnixNano())
	}

	var wg sync.WaitGroup
	// Submitters
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				reqMem := int64(256)
				j, err := svc.SubmitJobWithRequirements(ctx, "echo", []byte(`{"message":"x"}`), 60, 3, &domain.Requirements{MemoryMB: &reqMem})
				if err == nil {
					_, _ = svc.GetJob(ctx, j.ID)
					_, _ = svc.ListAttempts(ctx, j.ID)
					_ = svc.UnplaceableTimeout()
				}
				bump()
			}
		}
	}()
	// Pollers + renew/decline/commit
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					a, err := svc.PollWork(ctx, "w1")
					if err == nil && a != nil {
						_, _ = svc.RenewLease(ctx, a.JobID, a.AttemptID, a.LeaseToken, "w1")
						switch idx % 3 {
						case 0:
							_, _ = svc.DeclineAttempt(ctx, a.JobID, a.AttemptID, a.LeaseToken, "w1", domain.DeclineMemory)
						case 1:
							_, _ = svc.CommitResult(ctx, a.JobID, a.AttemptID, a.LeaseToken, "w1", 0, "ok", "", "")
						case 2:
							_, _ = svc.CancelJob(ctx, a.JobID)
							_, _ = svc.DeclineAttempt(ctx, a.JobID, a.AttemptID, a.LeaseToken, "w1", domain.DeclineMemory)
						}
					}
					bump()
				}
			}
		}(i)
	}
	// Placement settings writer
	wg.Add(1)
	go func() {
		defer wg.Done()
		toggle := false
		for {
			select {
			case <-stop:
				return
			default:
				toggle = !toggle
				to := time.Hour
				capN := 5
				if toggle {
					to = 2 * time.Hour
					capN = 3
				}
				svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, 10*time.Second, to)
				_ = svc.SetMaxDeclines(capN)
				bump()
				time.Sleep(time.Millisecond)
			}
		}
	}()

	// Deadlock watchdog
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if time.Since(time.Unix(0, lastProgress.Load())) > 5*time.Second {
					t.Errorf("deadlock watchdog triggered: no progress for >5s")
					close(stop)
					return
				}
			}
		}
	}()

	time.Sleep(dur)
	close(stop)
	wg.Wait()
	close(done)
	if ops.Load() == 0 {
		t.Fatalf("no operations completed")
	}
}
