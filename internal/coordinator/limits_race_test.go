package coordinator_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

func TestCoordinator_OpenJobLimitRace_InMemory(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		clientMax int
		globalMax int
		wantErr   error
	}{
		{"client_strict", 5, 10000, coordinator.ErrQueueLimit},
		{"global_strict", 10000, 5, coordinator.ErrQueueFull},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := storage.NewInMemoryRepository()
			if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_race", Name: "race", Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
				t.Fatal(err)
			}
			svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
			if err := svc.SetOpenJobLimits(tc.clientMax, tc.globalMax); err != nil {
				t.Fatal(err)
			}

			const submits = 50
			var accepted, limited atomic.Int32
			owner := "cl_race"
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := 0; i < submits; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					_, err := svc.SubmitJobAs(ctx, &owner, "echo", []byte(`{"message":"x"}`), 10, 1, nil)
					switch {
					case err == nil:
						accepted.Add(1)
					case errors.Is(err, tc.wantErr):
						limited.Add(1)
					default:
						t.Errorf("unexpected error: %v", err)
					}
				}()
			}
			close(start)
			wg.Wait()

			if got := accepted.Load(); got != 5 {
				t.Fatalf("accepted = %d, want 5 (limited=%d)", got, limited.Load())
			}
			if got := limited.Load(); got != submits-5 {
				t.Fatalf("limited = %d, want %d", got, submits-5)
			}
			if n, err := repo.CountOpenJobs(ctx, &owner); err != nil || n != 5 {
				t.Fatalf("CountOpenJobs = %d (err=%v), want 5", n, err)
			}
		})
	}
}

func TestCoordinator_OpenJobLimit_GlobalSequentialAndBounded(t *testing.T) {
	ctx := context.Background()

	t.Run("sequential_10_clients_cap_5", func(t *testing.T) {
		repo := storage.NewInMemoryRepository()
		svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
		if err := svc.SetOpenJobLimits(10000, 5); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 10; i++ {
			id := fmt.Sprintf("cl_seq_%d", i)
			if err := repo.CreateClient(ctx, &storage.APIClient{ID: id, Name: id, Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
				t.Fatal(err)
			}
			_, err := svc.SubmitJobAs(ctx, &id, "echo", []byte(`{"message":"x"}`), 10, 1, nil)
			if i < 5 && err != nil {
				t.Fatalf("submit %d: err=%v, want nil", i, err)
			}
			if i >= 5 && !errors.Is(err, coordinator.ErrQueueFull) {
				t.Fatalf("submit %d: err=%v, want ErrQueueFull", i, err)
			}
		}
	})

	t.Run("concurrent_bounded_overshoot", func(t *testing.T) {
		const globalCap = 5
		const submitters = 20
		const perSubmitter = 2 // 40 total > globalCap + submitters (25)

		repo := storage.NewInMemoryRepository()
		for i := 0; i < submitters; i++ {
			id := fmt.Sprintf("cl_gb_%d", i)
			if err := repo.CreateClient(ctx, &storage.APIClient{ID: id, Name: id, Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
				t.Fatal(err)
			}
		}
		svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
		if err := svc.SetOpenJobLimits(10000, globalCap); err != nil {
			t.Fatal(err)
		}

		var accepted, limited atomic.Int32
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < submitters; i++ {
			owner := fmt.Sprintf("cl_gb_%d", i)
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for j := 0; j < perSubmitter; j++ {
					_, err := svc.SubmitJobAs(ctx, &owner, "echo", []byte(`{"message":"x"}`), 10, 1, nil)
					switch {
					case err == nil:
						accepted.Add(1)
					case errors.Is(err, coordinator.ErrQueueFull):
						limited.Add(1)
					default:
						t.Errorf("unexpected error: %v", err)
					}
				}
			}()
		}
		close(start)
		wg.Wait()

		got := int(accepted.Load())
		overshoot := got - globalCap
		if got < globalCap || overshoot > submitters {
			t.Fatalf("accepted = %d (overshoot=%d), want in [%d, %d] (limited=%d)",
				got, overshoot, globalCap, globalCap+submitters, limited.Load())
		}
	})
}
