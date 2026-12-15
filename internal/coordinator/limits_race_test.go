package coordinator_test

import (
	"context"
	"errors"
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
