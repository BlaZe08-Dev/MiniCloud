package coordinator

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

type metricsClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *metricsClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *metricsClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// countingRepo counts the repository reads of the metrics refresh.
type countingRepo struct {
	*storage.InMemoryRepository
	counts, lists atomic.Int32
}

func (c *countingRepo) CountJobsByState(ctx context.Context) (map[domain.JobState]int, error) {
	c.counts.Add(1)
	return c.InMemoryRepository.CountJobsByState(ctx)
}

func (c *countingRepo) ListWorkers(ctx context.Context) ([]*domain.Worker, error) {
	c.lists.Add(1)
	return c.InMemoryRepository.ListWorkers(ctx)
}

func scrapeText(t *testing.T, reg *metrics.Registry) string {
	t.Helper()
	var b bytes.Buffer
	if _, err := reg.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestMetricsRefresh_AtMostOncePerInterval (ADR-0028 Section 5.2): minicloud_jobs and
// minicloud_workers are read from the repository on the first scrape, then served from memory
// until MetricsRefreshInterval has passed on the service clock.
func TestMetricsRefresh_AtMostOncePerInterval(t *testing.T) {
	repo := &countingRepo{InMemoryRepository: storage.NewInMemoryRepository()}
	svc := NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	clock := &metricsClock{t: time.Now()}
	svc.SetClock(clock)
	reg := metrics.NewRegistry()
	svc.SetMetrics(reg)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := svc.SubmitJob(ctx, "echo", []byte(`{"message":"x"}`), 60, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.RegisterWorker(ctx, &domain.Worker{ID: "w1", Version: "v1", TotalSlots: 1, SupportedTasks: []string{"echo"}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		scrapeText(t, reg)
	}
	if got := svc.metrics.jobs.Value(string(domain.StateQueued)); got != 2 {
		t.Errorf("QUEUED = %v, want 2", got)
	}
	if got := svc.metrics.workers.Value(string(domain.WorkerStatusHealthy)); got != 1 {
		t.Errorf("HEALTHY = %v, want 1", got)
	}
	if c, l := repo.counts.Load(), repo.lists.Load(); c != 1 || l != 1 {
		t.Fatalf("5 scrapes: %d counts, %d lists, want 1 each", c, l)
	}
	if _, err := svc.SubmitJob(ctx, "echo", []byte(`{"message":"x"}`), 60, 1); err != nil {
		t.Fatal(err)
	}
	clock.advance(MetricsRefreshInterval - time.Second)
	scrapeText(t, reg)
	if c := repo.counts.Load(); c != 1 {
		t.Errorf("inside the interval: %d counts, want 1", c)
	}
	if got := svc.metrics.jobs.Value(string(domain.StateQueued)); got != 2 {
		t.Errorf("inside the interval QUEUED = %v, want the cached 2", got)
	}
	clock.advance(time.Second)
	scrapeText(t, reg)
	if c := repo.counts.Load(); c != 2 {
		t.Errorf("after the interval: %d counts, want 2", c)
	}
	if got := svc.metrics.jobs.Value(string(domain.StateQueued)); got != 3 {
		t.Errorf("after the interval QUEUED = %v, want 3", got)
	}
}

// TestMetrics_SweeperAndAssignmentPass: every attempt the lease sweeper closes counts one expired
// lease and one finished attempt by its end state; an assignment pass is timed.
func TestMetrics_SweeperAndAssignmentPass(t *testing.T) {
	svc := NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	reg := metrics.NewRegistry()
	svc.SetMetrics(reg)
	sw := svc.NewLeaseSweeper(time.Second)
	sw.report(&domain.SweepResult{Swept: []domain.SweepOutcome{{AttemptState: domain.AttemptLost}, {AttemptState: domain.AttemptLost}}})
	if got := svc.metrics.leasesExpired.Value(); got != 2 {
		t.Errorf("leases expired %v, want 2", got)
	}
	if got := svc.metrics.attemptsFinished.Value(string(domain.AttemptLost)); got != 2 {
		t.Errorf("LOST %v, want 2", got)
	}
	if _, _, _, err := svc.NewAssignmentLoop().pass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(scrapeText(t, reg), "\nminicloud_assignment_pass_duration_seconds_count 1\n") {
		t.Error("the assignment pass was not timed")
	}
}
