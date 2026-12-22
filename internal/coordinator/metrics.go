package coordinator

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/logsafe"
	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// MetricsRefreshInterval: minicloud_jobs, minicloud_workers and minicloud_db_ping_duration_seconds
// are read from the repository at most this often and served from memory in between, so a scrape
// storm cannot load the database (ADR-0028 Section 5.2) [Proposed; placeholder 15 s].
const MetricsRefreshInterval = 15 * time.Second

// metricsRefreshTimeout bounds the reads of one refresh. Only the one scrape that runs the refresh
// waits for it; other scrapes and API requests never do.
const metricsRefreshTimeout = 2 * time.Second

// serviceMetrics are the coordinator series of Section 5.2. Its *Vec and *Histogram fields are nil
// until SetMetrics, and nil ones do nothing, so the service reports unconditionally.
type serviceMetrics struct {
	submissions      *metrics.Vec
	attemptsFinished *metrics.Vec
	leasesExpired    *metrics.Vec
	passDuration     *metrics.Histogram
	jobs             *metrics.Vec
	workers          *metrics.Vec
	ping             *metrics.Vec

	refreshMu   sync.Mutex // TryLock: at most one refresh at a time
	lastRefresh time.Time  // guarded by refreshMu; service clock
}

// attemptOutcomes is the closed set of attempt end states (Section 5.2).
var attemptOutcomes = []string{string(domain.AttemptCompleted), string(domain.AttemptFailed), string(domain.AttemptTimedOut),
	string(domain.AttemptCancelled), string(domain.AttemptLost), string(domain.AttemptDeclined)}

var workerStatuses = []domain.WorkerStatus{domain.WorkerStatusHealthy, domain.WorkerStatusUnhealthy, domain.WorkerStatusDraining}

// SetMetrics registers the coordinator series on reg. Call it once, before the server and the
// background loops start.
func (s *Service) SetMetrics(reg *metrics.Registry) {
	m := &s.metrics
	var states, statuses []string
	for _, st := range domain.AllJobStates() {
		states = append(states, string(st))
	}
	for _, st := range workerStatuses {
		statuses = append(statuses, string(st))
	}
	// task_type has no fixed list here: it is counted only after the task registry accepted it.
	m.submissions = reg.NewCounter("minicloud_job_submissions_total", "Jobs accepted, by task type.", metrics.Label{Name: "task_type"})
	m.attemptsFinished = reg.NewCounter("minicloud_attempts_finished_total", "Attempts that reached an end state through a result, a decline or the lease sweeper; attempts of cancelled jobs are not counted (see minicloud_jobs).",
		metrics.Label{Name: "outcome", Values: attemptOutcomes})
	m.leasesExpired = reg.NewCounter("minicloud_leases_expired_total", "Attempts closed by the lease sweeper.")
	m.passDuration = reg.NewHistogram("minicloud_assignment_pass_duration_seconds", "Duration of one round-robin assignment pass.", metrics.DefaultBuckets)
	m.jobs = reg.NewGauge("minicloud_jobs", "Jobs by state, refreshed at most every 15 s.", metrics.Label{Name: "state", Values: states})
	m.workers = reg.NewGauge("minicloud_workers", "Workers by status, refreshed at most every 15 s.", metrics.Label{Name: "status", Values: statuses})
	m.ping = reg.NewGauge("minicloud_db_ping_duration_seconds", "Duration of the last repository ping, taken with the refresh.")
	reg.OnScrape(s.refreshMetrics)
}

// refreshMetrics re-reads the cached gauges when the last refresh is MetricsRefreshInterval old. A
// scrape that finds a refresh running, or a recent one, serves the cache without waiting.
func (s *Service) refreshMetrics() {
	m := &s.metrics
	if !m.refreshMu.TryLock() {
		return
	}
	defer m.refreshMu.Unlock()
	now := s.clock.Now()
	if !m.lastRefresh.IsZero() && now.Sub(m.lastRefresh) < MetricsRefreshInterval {
		return
	}
	m.lastRefresh = now // set first, so a failing database is not asked again on every scrape
	ctx, cancel := context.WithTimeout(context.Background(), metricsRefreshTimeout)
	defer cancel()

	start := time.Now()
	if err := s.repo.Ping(ctx); err != nil {
		slog.Warn("metrics refresh: ping failed", logsafe.Err(err))
	} else {
		m.ping.Set(time.Since(start).Seconds())
	}
	if c, ok := s.repo.(storage.JobStateCounter); ok {
		counts, err := c.CountJobsByState(ctx)
		if err != nil {
			slog.Warn("metrics refresh: job count failed", logsafe.Err(err))
		} else {
			for _, st := range domain.AllJobStates() {
				m.jobs.Set(float64(counts[st]), string(st))
			}
		}
	}
	ws, err := s.repo.ListWorkers(ctx)
	if err != nil {
		slog.Warn("metrics refresh: worker list failed", logsafe.Err(err))
		return
	}
	counts := map[domain.WorkerStatus]int{}
	for _, w := range ws {
		counts[w.Status]++
	}
	for _, st := range workerStatuses {
		m.workers.Set(float64(counts[st]), string(st))
	}
}
