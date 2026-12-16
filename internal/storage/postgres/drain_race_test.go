package postgres_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// TestDrainRacingClaims (ADR-0026 Sections 7.2 and 10): a drain racing claims on the same worker. The
// drain and every claim lock the one workers row, so once SetWorkerDraining has returned (committed),
// no claim creates a new attempt for that worker: the attempts seen right after the drain are all the
// worker ever gets. Both claim paths run (round-robin ClaimForPoll and fifo_pull DispatchNextJob).
// Control: claims made before the drain do create attempts. Run it with -race and -count=50.
func TestDrainRacingClaims(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()
	const jobs = 40
	if err := repo.UpsertWorker(ctx, &domain.Worker{ID: "w_1", Version: "v1", TotalSlots: jobs, Status: domain.WorkerStatusHealthy,
		SupportedTasks: []string{"echo"}}); err != nil {
		t.Fatal(err)
	}
	for i := range jobs {
		if err := repo.SubmitJob(ctx, &domain.Job{ID: fmt.Sprintf("job_%02d", i), TaskType: "echo", Payload: []byte("{}"),
			State: domain.StateQueued, MaxAttempts: 3, TimeoutSeconds: 30}); err != nil {
			t.Fatal(err)
		}
	}
	countAttempts := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM attempts WHERE worker_id = 'w_1'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if g%2 == 0 {
					_, _ = repo.ClaimForPoll(ctx, "w_1", storagetest.AssignTestClaimOpts(true))
				} else {
					_, _, _ = repo.DispatchNextJob(ctx, "w_1")
				}
			}
		}()
	}
	// Let some claims land first (the control), then drain at a random instant.
	deadline := time.Now().Add(5 * time.Second)
	for countAttempts() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(time.Duration(rand.IntN(3000)) * time.Microsecond)
	if err := repo.SetWorkerDraining(ctx, "w_1", true); err != nil {
		t.Fatal(err)
	}
	atDrain := countAttempts()
	time.Sleep(100 * time.Millisecond) // claims keep trying against the drained worker
	close(stop)
	wg.Wait()

	t.Logf("attempts at drain: %d of %d jobs", atDrain, jobs)
	if atDrain == 0 {
		t.Fatalf("control: no claim succeeded before the drain")
	}
	if after := countAttempts(); after != atDrain {
		t.Fatalf("a claim created an attempt after the drain committed: %d attempts at drain, %d after", atDrain, after)
	}
}
