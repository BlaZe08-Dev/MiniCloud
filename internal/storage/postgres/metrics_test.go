package postgres_test

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// TestPostgres_QueryObserverAndJobStateCounts (ADR-0028 Section 5.2, slice V3-5c): every repository
// call reports its method name and a duration to the observer, and the op names are exported
// methods of *Repository only (a fixed list, never data); CountJobsByState groups jobs by state.
func TestPostgres_QueryObserverAndJobStateCounts(t *testing.T) {
	pool, _ := setupTestPool(t)
	var mu sync.Mutex
	ops := map[string]int{}
	repo := postgres.NewRepository(pool, postgres.WithQueryObserver(func(op string, d time.Duration) {
		if d < 0 {
			t.Errorf("%s: negative duration %v", op, d)
		}
		mu.Lock()
		ops[op]++
		mu.Unlock()
	}))
	svc := coordinator.NewPostgresService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := svc.SubmitJob(ctx, "echo", []byte(`{"message":"x"}`), 60, 1); err != nil {
			t.Fatal(err)
		}
	}
	job, err := svc.SubmitJob(ctx, "echo", []byte(`{"message":"y"}`), 60, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CancelJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	counts, err := repo.CountJobsByState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counts[domain.StateQueued] != 3 || counts[domain.StateCancelled] != 1 || len(counts) != 2 {
		t.Errorf("counts %v, want QUEUED 3 and CANCELLED 1", counts)
	}
	mu.Lock()
	defer mu.Unlock()
	if ops["SubmitJob"] != 4 || ops["CountJobsByState"] != 1 || ops["CancelJob"] != 1 {
		t.Errorf("ops %v: want SubmitJob 4, CancelJob 1, CountJobsByState 1", ops)
	}
	rt := reflect.TypeOf(repo)
	for op := range ops {
		if _, ok := rt.MethodByName(op); !ok {
			t.Errorf("op %q is not a method of *Repository", op)
		}
	}
}
