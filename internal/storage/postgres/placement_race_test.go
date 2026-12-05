package postgres_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// F-V2-3c-audit-2: SetPlacementSettings writes the settings that SubmitJob and DispatchNextJob read.
// Run under -race: without the guard the race detector fails this test.
func TestPostgresRepository_SetPlacementSettings_ConcurrentWithSubmit_NoRace(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()
	if err := repo.UpsertWorker(ctx, &domain.Worker{ID: "w_race", Version: "v", Status: domain.WorkerStatusHealthy, TotalSlots: 1000,
		SupportedTasks: []string{"echo"}, LastHeartbeatAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(3)
		go func() {
			defer wg.Done()
			for i := range 25 {
				repo.SetPlacementSettings(storage.PlacementSettings{
					Memory: domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: int64(i)}, Cooldown: time.Duration(i+1) * time.Second,
					WorkerTimeout: time.Minute, BatchLimit: i + 1,
				})
			}
		}()
		go func() {
			defer wg.Done()
			mb := int64(64)
			for i := range 10 {
				_ = repo.SubmitJob(ctx, &domain.Job{
					ID: fmt.Sprintf("job_race_%d_%d", g, i), TaskType: "echo", Payload: []byte("{}"), State: domain.StateQueued,
					MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{MemoryMB: &mb},
				})
			}
		}()
		go func() {
			defer wg.Done()
			for range 10 {
				_, _, _ = repo.DispatchNextJob(ctx, "w_race")
			}
		}()
	}
	wg.Wait()
}
