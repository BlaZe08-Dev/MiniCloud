//go:build benchdb

package postgres_test

// C4 (V2-2b): coordinator DB path and Service.mu measurement harness. Measurement only: it changes
// no production code and proposes no threshold (OD-29 is undecided). The benchdb build tag keeps it
// out of make gate and make test-db; run it with make bench-db.
//
// Quantities and how each is obtained:
//   - statements per operation (BEGIN and COMMIT included): a postgres.StatementTracer per call,
//     reached through the call's context (measured);
//   - transaction duration: BEGIN start to COMMIT or ROLLBACK end on the call's context (measured);
//   - pool acquire wait: pgxpool AcquireTracer on the call's context, plus pgxpool.Stat deltas
//     (measured);
//   - Service.mu wait: runtime mutex profile, records whose releasing frame is a Service.mu
//     critical section in internal/coordinator (measured; runtime attributes the wait to the holder);
//   - Service.mu hold: not measured; derived from latency at concurrency 1 (labelled derived);
//   - latency p50/p95/p99/max (nearest rank) and throughput (measured).
//
// Workload per run: W workers (one slot each) as goroutines calling the Service directly, sleeping
// 200 ms after an empty poll as the worker agent does, and committing each claim at once (no-op
// jobs). Queue "backlog" submits all jobs before the workers start; "empty" submits one job at a time
// and waits for its claim. About one job in ten (seeded) is cancelled. Background work runs as in
// cmd/coordinator: reaper, lease sweeper, heartbeats, and under round_robin the assignment loop.
//
// Parameters (environment): BENCH_DB_WORKERS (default 1,4,8,16), BENCH_DB_POLICIES
// (round_robin,fifo_pull), BENCH_DB_QUEUES (empty,backlog), BENCH_DB_JOBS (1000), BENCH_DB_REPS (5),
// BENCH_DB_SEED (1), BENCH_DB_OUT (a directory: recording mode, refused at load >= 1.0; unset: dry
// run), BENCH_DB_MUTATE=skip_commit (guard mutation proof), BENCH_DB_COMMIT and BENCH_DB_DIRTY
// (set by make bench-db).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

const (
	opSubmit    = "submit"
	opPollEmpty = "poll_empty"
	opPollWork  = "poll_work"
	opCommit    = "commit"
	opCancel    = "cancel"
	opRegister  = "register"

	benchCancelEvery = 10 // every job whose seeded draw hits 0 of 10 is cancelled (about 10%)
	benchRunTimeout  = 30 * time.Minute
	// The worker agent sleeps IdlePollInterval after an empty poll (internal/worker/client.go). Not
	// imported: internal/worker pulls in internal/platform, which internal/storage must not (ADR-0022).
	benchIdlePoll  = 200 * time.Millisecond
	coordinatorPkg = "github.com/BlaZe08-Dev/MiniCloud/internal/coordinator."
)

// Ops that run under Service.mu; submit does not take it (service.go SubmitJob).
var mutexOps = []string{opPollEmpty, opPollWork, opCommit, opCancel, opRegister}

// ---- per-call tracing ----

type callKey struct{}
type acquireStartKey struct{}

// callRec collects what one service call sent to the pool. Each call runs on one goroutine.
type callRec struct {
	stmts   postgres.StatementTracer
	txBegin time.Time
	tx      time.Duration
	txN     int
	acq     time.Duration
	acqN    int
}

// benchTracer is the pool's tracer (pgx.QueryTracer and pgxpool.AcquireTracer). Work with no call
// in its context (assignment loop, sweeper, reaper, heartbeats) is counted as background.
type benchTracer struct {
	bgAcqNanos atomic.Int64
	bgAcqN     atomic.Int64
}

func (bt *benchTracer) TraceQueryStart(ctx context.Context, c *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if r, ok := ctx.Value(callKey{}).(*callRec); ok {
		r.stmts.TraceQueryStart(ctx, c, d)
		if len(d.SQL) >= 5 && strings.EqualFold(strings.TrimSpace(d.SQL)[:5], "begin") {
			r.txBegin = time.Now()
		}
	}
	return ctx
}

func (bt *benchTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryEndData) {
	r, ok := ctx.Value(callKey{}).(*callRec)
	if !ok || r.txBegin.IsZero() {
		return
	}
	if tag := d.CommandTag.String(); tag == "COMMIT" || tag == "ROLLBACK" {
		r.tx += time.Since(r.txBegin)
		r.txN++
		r.txBegin = time.Time{}
	}
}

func (bt *benchTracer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	return context.WithValue(ctx, acquireStartKey{}, time.Now())
}

func (bt *benchTracer) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireEndData) {
	start, ok := ctx.Value(acquireStartKey{}).(time.Time)
	if !ok {
		return
	}
	d := time.Since(start)
	if r, ok := ctx.Value(callKey{}).(*callRec); ok {
		r.acq += d
		r.acqN++
		return
	}
	bt.bgAcqNanos.Add(int64(d))
	bt.bgAcqN.Add(1)
}

type sample struct {
	lat, tx, acq time.Duration
	stmts, txN   int
	sql          []string
}

// timed runs f with a fresh callRec in its context.
func timed(ctx context.Context, f func(context.Context) error) (sample, error) {
	r := &callRec{}
	cctx := context.WithValue(ctx, callKey{}, r)
	t0 := time.Now()
	err := f(cctx)
	lat := time.Since(t0)
	sql := r.stmts.SQL()
	return sample{lat: lat, tx: r.tx, acq: r.acq, stmts: len(sql), txN: r.txN, sql: sql}, err
}

type samples map[string][]sample

func (s samples) merge(o samples) {
	for k, v := range o {
		s[k] = append(s[k], v...)
	}
}

// ---- Service.mu wait from the runtime mutex profile ----

type holderWait struct {
	Count  int64   `json:"contentions"`
	Cycles int64   `json:"-"`
	WaitMs float64 `json:"wait_ms"`
}

// serviceMuProfile sums the mutex profile records released by a Service.mu critical section, keyed
// by the releasing function. graceMu is the only other Service mutex; its two functions are skipped.
func serviceMuProfile() map[string]holderWait {
	var recs []runtime.BlockProfileRecord
	for {
		n, _ := runtime.MutexProfile(nil)
		recs = make([]runtime.BlockProfileRecord, n+64)
		if n, ok := runtime.MutexProfile(recs); ok {
			recs = recs[:n]
			break
		}
	}
	out := map[string]holderWait{}
	for _, rec := range recs {
		frames := runtime.CallersFrames(rec.Stack())
		for {
			f, more := frames.Next()
			fn := f.Function
			if strings.HasPrefix(fn, "sync.") || strings.HasPrefix(fn, "internal/sync.") || strings.HasPrefix(fn, "runtime.") {
				if more {
					continue
				}
				break
			}
			if strings.HasPrefix(fn, coordinatorPkg) && !strings.HasSuffix(fn, ".publishPassGrace") && !strings.HasSuffix(fn, ".passGraceInput") {
				k := strings.TrimPrefix(fn, coordinatorPkg)
				if i := strings.Index(k, ".deferwrap"); i > 0 { // the race build wraps deferred Unlocks
					k = k[:i]
				}
				h := out[k]
				h.Count += rec.Count
				h.Cycles += rec.Cycles
				out[k] = h
			}
			break
		}
	}
	return out
}

// cyclesPerSecond reads the runtime's tick rate from the text mutex profile header.
func cyclesPerSecond(t *testing.T) float64 {
	var b bytes.Buffer
	if err := pprof.Lookup("mutex").WriteTo(&b, 1); err != nil {
		t.Fatalf("mutex profile: %v", err)
	}
	for _, line := range strings.Split(b.String(), "\n") {
		if v, ok := strings.CutPrefix(line, "cycles/second="); ok {
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err == nil && f > 0 {
				return f
			}
		}
	}
	t.Fatalf("mutex profile header has no cycles/second")
	return 0
}

// ---- statistics (nearest rank, as cmd/mcbench and docs/benchmarks) ----

func nearestRank(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return math.NaN()
	}
	rank := int(math.Ceil(p / 100 * float64(len(sorted))))
	return sorted[min(max(rank, 1), len(sorted))-1]
}

func median(v []float64) float64 {
	s := slices.Sorted(slices.Values(v))
	n := len(s)
	if n == 0 {
		return math.NaN()
	}
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

type opStats struct {
	N          int      `json:"n"`
	P50Ms      float64  `json:"p50_ms"`
	P95Ms      float64  `json:"p95_ms"`
	P99Ms      float64  `json:"p99_ms"`
	MaxMs      float64  `json:"max_ms"`
	OpsPerSec  float64  `json:"ops_per_sec"`
	StmtsMin   int      `json:"statements_min"`
	StmtsMed   float64  `json:"statements_median"`
	StmtsMax   int      `json:"statements_max"`
	TxPerCall  float64  `json:"transactions_per_call_median"`
	TxP50Ms    float64  `json:"tx_duration_p50_ms"`
	TxP95Ms    float64  `json:"tx_duration_p95_ms"`
	TxMaxMs    float64  `json:"tx_duration_max_ms"`
	AcqP95Ms   float64  `json:"acquire_wait_p95_ms"`
	AcqMaxMs   float64  `json:"acquire_wait_max_ms"`
	AcqTotalMs float64  `json:"acquire_wait_total_ms"`
	SampleSQL  []string `json:"sample_sql"`
	LatencyUs  []int64  `json:"latency_us"`
}

func summarize(ss []sample, wall time.Duration) opStats {
	var lat, tx, acq, st, txn []float64
	var acqTotal time.Duration
	st = make([]float64, 0, len(ss))
	us := make([]int64, 0, len(ss))
	for _, s := range ss {
		lat = append(lat, ms(s.lat))
		us = append(us, s.lat.Microseconds())
		st = append(st, float64(s.stmts))
		txn = append(txn, float64(s.txN))
		acq = append(acq, ms(s.acq))
		acqTotal += s.acq
		if s.txN > 0 {
			tx = append(tx, ms(s.tx))
		}
	}
	slices.Sort(lat)
	slices.Sort(tx)
	slices.Sort(acq)
	slices.Sort(st)
	o := opStats{N: len(ss), LatencyUs: us}
	if len(ss) == 0 {
		return o
	}
	o.P50Ms, o.P95Ms, o.P99Ms, o.MaxMs = nearestRank(lat, 50), nearestRank(lat, 95), nearestRank(lat, 99), lat[len(lat)-1]
	if wall > 0 {
		o.OpsPerSec = float64(len(ss)) / wall.Seconds()
	}
	o.StmtsMin, o.StmtsMed, o.StmtsMax = int(st[0]), median(st), int(st[len(st)-1])
	o.TxPerCall = median(txn)
	if len(tx) > 0 {
		o.TxP50Ms, o.TxP95Ms, o.TxMaxMs = nearestRank(tx, 50), nearestRank(tx, 95), tx[len(tx)-1]
	}
	o.AcqP95Ms, o.AcqMaxMs, o.AcqTotalMs = nearestRank(acq, 95), acq[len(acq)-1], ms(acqTotal)
	for _, q := range ss[0].sql {
		q = strings.Join(strings.Fields(q), " ")
		if len(q) > 70 {
			q = q[:70] + "..."
		}
		o.SampleSQL = append(o.SampleSQL, q)
	}
	return o
}

// ---- environment record ----

type envRecord struct {
	Commit        string  `json:"commit"`
	Dirty         string  `json:"dirty"`
	GoVersion     string  `json:"go_version"`
	CPU           string  `json:"cpu"`
	LogicalCores  int     `json:"cpu_logical_cores"`
	RAM           string  `json:"ram"`
	Postgres      string  `json:"postgres_version"`
	DBMaxConns    int     `json:"minicloud_db_max_conns"`
	Load1AtStart  float64 `json:"load1_at_start"`
	Mode          string  `json:"mode"`
	StartedAtUTC  string  `json:"started_at_utc"`
	MutexFraction int     `json:"mutex_profile_fraction"`
}

func procField(path, prefix string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, prefix) {
			if _, v, ok := strings.Cut(line, ":"); ok {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

func load1() float64 {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(strings.Fields(string(b))[0], 64)
	return f
}

// ---- configuration ----

type cell struct {
	Policy  string `json:"policy"`
	Workers int    `json:"workers"`
	Queue   string `json:"queue"` // empty: closed-loop submitter; backlog: all jobs queued before the workers start
}

type benchCfg struct {
	workers  []int
	policies []string
	queues   []string
	jobs     int
	reps     int
	seed     uint64
	out      string
	mutate   string
}

func envList(t *testing.T, key, def string) []string {
	v := os.Getenv(key)
	if v == "" {
		v = def
	}
	return strings.Split(v, ",")
}

func envInt(t *testing.T, key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		t.Fatalf("%s=%q: want a positive integer", key, v)
	}
	return n
}

func loadBenchCfg(t *testing.T) benchCfg {
	c := benchCfg{
		policies: envList(t, "BENCH_DB_POLICIES", "round_robin,fifo_pull"),
		queues:   envList(t, "BENCH_DB_QUEUES", "empty,backlog"),
		jobs:     envInt(t, "BENCH_DB_JOBS", 1000),
		reps:     envInt(t, "BENCH_DB_REPS", 5),
		seed:     uint64(envInt(t, "BENCH_DB_SEED", 1)),
		out:      os.Getenv("BENCH_DB_OUT"),
		mutate:   os.Getenv("BENCH_DB_MUTATE"),
	}
	for _, w := range envList(t, "BENCH_DB_WORKERS", "1,4,8,16") {
		n, err := strconv.Atoi(w)
		if err != nil || n < 1 {
			t.Fatalf("BENCH_DB_WORKERS: %q is not a positive integer", w)
		}
		c.workers = append(c.workers, n)
	}
	for _, p := range c.policies {
		if p != domain.DispatchPolicyRoundRobin && p != domain.DispatchPolicyFifoPull {
			t.Fatalf("BENCH_DB_POLICIES: unknown policy %q", p)
		}
	}
	for _, q := range c.queues {
		if q != "empty" && q != "backlog" {
			t.Fatalf("BENCH_DB_QUEUES: unknown queue %q (empty or backlog)", q)
		}
	}
	if c.mutate != "" && c.mutate != "skip_commit" {
		t.Fatalf("BENCH_DB_MUTATE=%q: only skip_commit", c.mutate)
	}
	if c.mutate != "" && c.out != "" {
		t.Fatalf("BENCH_DB_MUTATE is for the guard mutation proof and never records")
	}
	return c
}

// ---- one run ----

type poolDelta struct {
	MaxConns         int32   `json:"max_conns"`
	Acquires         int64   `json:"acquires"`
	EmptyAcquires    int64   `json:"empty_acquires"`
	EmptyAcqWaitMs   float64 `json:"empty_acquire_wait_ms"`
	AcquireDurMs     float64 `json:"acquire_duration_ms"`
	CanceledAcquires int64   `json:"canceled_acquires"`
	NewConns         int64   `json:"new_conns"`
}

type runResult struct {
	Cell             cell                  `json:"cell"`
	Rep              int                   `json:"rep"`
	Valid            bool                  `json:"valid"`
	Problems         []string              `json:"problems,omitempty"`
	Jobs             int                   `json:"jobs"`
	Cancelled        int                   `json:"cancel_calls"`
	WallMs           float64               `json:"drain_wall_ms"`
	JobsPerSec       float64               `json:"jobs_per_sec"`
	Ops              map[string]opStats    `json:"ops"`
	MutexWaitMs      float64               `json:"service_mu_wait_ms"`
	MutexContentions int64                 `json:"service_mu_contentions"`
	MutexByHolder    map[string]holderWait `json:"service_mu_wait_by_holder"`
	Pool             poolDelta             `json:"pool"`
	BgAcquireMs      float64               `json:"background_acquire_wait_ms"`
	BgAcquires       int64                 `json:"background_acquires"`
}

type run struct {
	svc      *coordinator.Service
	n        int
	resolved atomic.Int64
	done     chan struct{}      // closed when the last job is resolved
	abort    context.CancelFunc // a worker that cannot go on ends the run (it is invalid anyway)
	doneAt   time.Time          // written once, before done is closed
	skipped  atomic.Bool
	mutate   bool

	mu       sync.Mutex
	problems []string
	claims   map[string]int  // job ID -> claims seen
	attempts map[string]bool // attempt IDs seen
	waiters  sync.Map        // job ID -> chan struct{}, closed on its first claim
}

// resolve counts one job as resolved (committed, or ended by its cancel).
func (r *run) resolve() {
	if r.resolved.Add(1) == int64(r.n) {
		r.doneAt = time.Now()
		close(r.done)
	}
}

func (r *run) problem(format string, a ...any) {
	r.mu.Lock()
	r.problems = append(r.problems, fmt.Sprintf(format, a...))
	r.mu.Unlock()
}

func (r *run) waiter(jobID string) chan struct{} {
	ch, _ := r.waiters.LoadOrStore(jobID, make(chan struct{}))
	return ch.(chan struct{})
}

func (r *run) claimed(wa *coordinator.WorkAssignment, worker string) {
	r.mu.Lock()
	r.claims[wa.JobID]++
	first := r.claims[wa.JobID] == 1
	dupAttempt := r.attempts[wa.AttemptID]
	r.attempts[wa.AttemptID] = true
	r.mu.Unlock()
	if !first {
		r.problem("job %s claimed again by %s", wa.JobID, worker)
	}
	if dupAttempt {
		r.problem("attempt %s handed out twice", wa.AttemptID)
	}
	if first {
		close(r.waiter(wa.JobID))
	}
}

func (r *run) worker(ctx context.Context, id string) samples {
	out := samples{}
	for r.resolved.Load() < int64(r.n) && ctx.Err() == nil {
		var wa *coordinator.WorkAssignment
		s, err := timed(ctx, func(c context.Context) error {
			var e error
			wa, e = r.svc.PollWork(c, id)
			return e
		})
		if errors.Is(err, domain.ErrNoQueuedJobs) {
			out[opPollEmpty] = append(out[opPollEmpty], s)
			select {
			case <-time.After(benchIdlePoll):
			case <-r.done:
			case <-ctx.Done():
			}
			continue
		}
		if err != nil {
			if ctx.Err() == nil {
				r.problem("poll %s: %v", id, err)
				r.abort()
			}
			return out
		}
		out[opPollWork] = append(out[opPollWork], s)
		r.claimed(wa, id)
		if r.mutate && r.skipped.CompareAndSwap(false, true) {
			r.resolve() // mutation: the harness believes this job committed
			continue
		}
		s, err = timed(ctx, func(c context.Context) error {
			_, e := r.svc.CommitResult(c, wa.JobID, wa.AttemptID, wa.LeaseToken, id, 0, "", "", "")
			return e
		})
		out[opCommit] = append(out[opCommit], s)
		if err != nil {
			r.problem("commit %s by %s: %v", wa.JobID, id, err)
		}
		r.resolve()
	}
	return out
}

// cancel cancels a job and counts it resolved when the cancel itself ended it.
func (r *run) cancel(ctx context.Context, out samples, jobID string) {
	var job *domain.Job
	s, err := timed(ctx, func(c context.Context) error {
		var e error
		job, e = r.svc.CancelJob(c, jobID)
		return e
	})
	out[opCancel] = append(out[opCancel], s)
	switch {
	case errors.Is(err, domain.ErrJobAlreadyTerminal):
	case err != nil:
		r.problem("cancel %s: %v", jobID, err)
	case job.State == domain.StateCancelled:
		r.resolve()
	}
}

func (r *run) submit(ctx context.Context, out samples) (string, error) {
	var job *domain.Job
	s, err := timed(ctx, func(c context.Context) error {
		var e error
		job, e = r.svc.SubmitJob(c, "echo", []byte(`{}`), 30, 3)
		return e
	})
	out[opSubmit] = append(out[opSubmit], s)
	if err != nil {
		return "", err
	}
	return job.ID, nil
}

func benchPool(t *testing.T, ccfg *config.CoordinatorConfig, tr *benchTracer) *pgxpool.Pool {
	_, schema := setupTestPool(t)
	cfg, err := pgxpool.ParseConfig(os.Getenv("MINICLOUD_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.MaxConns = int32(ccfg.DBMaxConns)
	cfg.MinConns = int32(ccfg.DBMinConns)
	cfg.ConnConfig.Tracer = tr
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("bench pool: %v", err)
	}
	t.Cleanup(pool.Close)
	// cmd/coordinator pings at boot, so its first request does not open the first connection.
	if err := pool.Ping(context.Background()); err != nil {
		t.Fatalf("bench pool ping: %v", err)
	}
	return pool
}

func runOnce(t *testing.T, bc benchCfg, ccfg *config.CoordinatorConfig, c cell, rep int, cps float64) runResult {
	tr := &benchTracer{}
	pool := benchPool(t, ccfg, tr)
	repo := postgres.NewRepository(pool, postgres.WithLeaseDuration(ccfg.LeaseDuration))
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), ccfg.WorkerTimeout)
	if err := svc.SetDispatchPolicy(c.Policy); err != nil {
		t.Fatalf("SetDispatchPolicy: %v", err)
	}
	r := &run{svc: svc, n: bc.jobs, mutate: bc.mutate == "skip_commit", claims: map[string]int{}, attempts: map[string]bool{}, done: make(chan struct{})}
	ctx, cancelRun := context.WithTimeout(context.Background(), benchRunTimeout)
	defer cancelRun()
	r.abort = cancelRun

	// Background work as the coordinator binary starts it (cmd/coordinator startBackground), plus the
	// workers' heartbeats.
	bgCtx, stopBg := context.WithCancel(context.Background())
	var bg sync.WaitGroup
	ids := make([]string, c.Workers)
	for i := range ids {
		ids[i] = fmt.Sprintf("bench_w%02d", i+1)
	}
	sweeper := svc.NewLeaseSweeper(ccfg.SweeperInterval)
	bgFns := []func(){
		func() { svc.StartReaper(bgCtx, ccfg.ReaperInterval) },
		func() { sweeper.Run(bgCtx) },
		func() {
			tk := time.NewTicker(ccfg.HeartbeatInterval)
			defer tk.Stop()
			for {
				select {
				case <-bgCtx.Done():
					return
				case <-tk.C:
					for _, id := range ids {
						_ = svc.Heartbeat(bgCtx, id, 1)
					}
				}
			}
		},
	}
	if c.Policy == domain.DispatchPolicyRoundRobin {
		bgFns = append(bgFns, func() { svc.StartAssignmentLoop(bgCtx) })
	}
	for _, f := range bgFns {
		bg.Add(1)
		go func() { defer bg.Done(); f() }()
	}
	stopBackground := sync.OnceFunc(func() { stopBg(); bg.Wait() })
	defer stopBackground()

	all := samples{}
	for _, id := range ids {
		s, err := timed(ctx, func(cc context.Context) error {
			return svc.RegisterWorker(cc, &domain.Worker{ID: id, Version: "bench", TotalSlots: 1, SupportedTasks: []string{"echo"}})
		})
		all[opRegister] = append(all[opRegister], s)
		if err != nil {
			t.Fatalf("RegisterWorker %s: %v", id, err)
		}
	}

	rng := rand.New(rand.NewPCG(bc.seed, 0))
	cancelSet := make([]bool, bc.jobs)
	cancels := 0
	for i := range cancelSet {
		cancelSet[i] = rng.IntN(benchCancelEvery) == 0
		if cancelSet[i] {
			cancels++
		}
	}

	poolBefore := pool.Stat()
	muBefore := serviceMuProfile()
	bgAcqBefore, bgAcqNBefore := tr.bgAcqNanos.Load(), tr.bgAcqN.Load()

	var jobIDs []string
	if c.Queue == "backlog" {
		for range bc.jobs {
			id, err := r.submit(ctx, all)
			if err != nil {
				t.Fatalf("submit: %v", err)
			}
			jobIDs = append(jobIDs, id)
		}
	}

	start := time.Now()
	var wg sync.WaitGroup
	results := make([]samples, c.Workers+1)
	for i, id := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); results[i] = r.worker(ctx, id) }()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		out := samples{}
		results[c.Workers] = out
		if c.Queue == "backlog" {
			for i, id := range jobIDs {
				if cancelSet[i] {
					r.cancel(ctx, out, id)
				}
			}
			return
		}
		// empty: closed loop, so the queue holds at most one job and most polls find nothing.
		for i := range bc.jobs {
			id, err := r.submit(ctx, out)
			if err != nil {
				r.problem("submit: %v", err)
				return
			}
			if cancelSet[i] {
				r.cancel(ctx, out, id)
				continue
			}
			select {
			case <-r.waiter(id):
			case <-ctx.Done():
				return
			}
		}
	}()
	wg.Wait()
	wall := time.Since(start)
	select {
	case <-r.done:
		wall = r.doneAt.Sub(start)
	default:
		r.problem("run ended before all jobs were resolved (worker failure or %s timeout)", benchRunTimeout)
	}
	muAfter := serviceMuProfile()
	poolAfter := pool.Stat()
	bgAcq, bgAcqN := tr.bgAcqNanos.Load()-bgAcqBefore, tr.bgAcqN.Load()-bgAcqNBefore
	stopBackground()

	for _, s := range results {
		all.merge(s)
	}
	res := runResult{Cell: c, Rep: rep, Jobs: bc.jobs, Cancelled: cancels, WallMs: ms(wall), Ops: map[string]opStats{},
		MutexByHolder: map[string]holderWait{}, BgAcquireMs: ms(time.Duration(bgAcq)), BgAcquires: bgAcqN}
	res.JobsPerSec = float64(bc.jobs) / wall.Seconds()
	for _, op := range []string{opSubmit, opPollEmpty, opPollWork, opCommit, opCancel, opRegister} {
		res.Ops[op] = summarize(all[op], wall)
	}
	for k, a := range muAfter {
		b := muBefore[k]
		if d := (holderWait{Count: a.Count - b.Count, Cycles: a.Cycles - b.Cycles}); d.Count > 0 {
			d.WaitMs = float64(d.Cycles) / cps * 1000
			res.MutexByHolder[k] = d
			res.MutexWaitMs += d.WaitMs
			res.MutexContentions += d.Count
		}
	}
	res.Pool = poolDelta{
		MaxConns:         poolAfter.MaxConns(),
		Acquires:         poolAfter.AcquireCount() - poolBefore.AcquireCount(),
		EmptyAcquires:    poolAfter.EmptyAcquireCount() - poolBefore.EmptyAcquireCount(),
		EmptyAcqWaitMs:   ms(poolAfter.EmptyAcquireWaitTime() - poolBefore.EmptyAcquireWaitTime()),
		AcquireDurMs:     ms(poolAfter.AcquireDuration() - poolBefore.AcquireDuration()),
		CanceledAcquires: poolAfter.CanceledAcquireCount() - poolBefore.CanceledAcquireCount(),
		NewConns:         poolAfter.NewConnsCount() - poolBefore.NewConnsCount(),
	}

	res.Problems = append(r.problems, guard(t, pool, bc.jobs)...)
	res.Valid = len(res.Problems) == 0
	return res
}

// guard checks the job and attempt invariants after a run (C4 step 5). Any failure makes the run
// invalid. No failure, retry or lease expiry is injected, so a cancel that lands on a running job
// ends SUCCEEDED (its commit wins) and a CANCELLED job never had an attempt.
func guard(t *testing.T, pool *pgxpool.Pool, jobs int) []string {
	checks := []struct{ name, sql string }{
		{"jobs not terminal (SUCCEEDED or CANCELLED)", `SELECT count(*) FROM jobs WHERE state NOT IN ('SUCCEEDED','CANCELLED')`},
		{"SUCCEEDED jobs without exactly one attempt, COMPLETED", `SELECT count(*) FROM jobs j WHERE j.state = 'SUCCEEDED' AND (
			(SELECT count(*) FROM attempts a WHERE a.job_id = j.id) <> 1 OR
			(SELECT count(*) FROM attempts a WHERE a.job_id = j.id AND a.state = 'COMPLETED') <> 1)`},
		{"SUCCEEDED jobs without a result row for their COMPLETED attempt", `SELECT count(*) FROM jobs j WHERE j.state = 'SUCCEEDED' AND NOT EXISTS (
			SELECT 1 FROM results r JOIN attempts a ON a.id = r.attempt_id WHERE r.job_id = j.id AND a.job_id = j.id AND a.state = 'COMPLETED')`},
		{"CANCELLED jobs with an attempt", `SELECT count(*) FROM jobs j WHERE j.state = 'CANCELLED' AND EXISTS (SELECT 1 FROM attempts a WHERE a.job_id = j.id)`},
		{"attempts not COMPLETED", `SELECT count(*) FROM attempts WHERE state <> 'COMPLETED'`},
		{"reservations left", `SELECT count(*) FROM jobs WHERE assigned_worker_id IS NOT NULL OR assigned_at IS NOT NULL OR assignment_expires_at IS NOT NULL`},
		{"jobs not terminal exactly once in job_events", `SELECT count(*) FROM jobs j WHERE (SELECT count(*) FROM job_events e
			WHERE e.job_id = j.id AND e.to_state IN ('SUCCEEDED','CANCELLED','FAILED','DEAD_LETTER')) <> 1`},
		{"jobs whose current attempt is not their only attempt", `SELECT count(*) FROM jobs j WHERE j.state = 'SUCCEEDED' AND j.current_attempt_id IS DISTINCT FROM
			(SELECT a.id FROM attempts a WHERE a.job_id = j.id)`},
	}
	var problems []string
	ctx := context.Background()
	var total int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs`).Scan(&total); err != nil {
		t.Fatalf("guard: %v", err)
	}
	if total != jobs {
		problems = append(problems, fmt.Sprintf("guard: %d jobs in the database, want %d", total, jobs))
	}
	for _, c := range checks {
		var n int
		if err := pool.QueryRow(ctx, c.sql).Scan(&n); err != nil {
			t.Fatalf("guard %q: %v", c.name, err)
		}
		if n != 0 {
			problems = append(problems, fmt.Sprintf("guard: %d %s", n, c.name))
		}
	}
	return problems
}

// ---- the test ----

func TestBenchDB(t *testing.T) {
	if os.Getenv("MINICLOUD_TEST_DATABASE_URL") == "" {
		t.Skip("skipping postgres test: MINICLOUD_TEST_DATABASE_URL is unset")
	}
	bc := loadBenchCfg(t)
	ccfg, err := config.LoadCoordinatorConfig()
	if err != nil {
		t.Fatalf("coordinator config: %v", err)
	}
	// The coordinator logs JSON at Info (cmd/coordinator); the records are built as there, then
	// discarded so the harness output stays readable.
	prevLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo})))
	defer slog.SetDefault(prevLog)

	label := "[dry run, not idle, not a result]"
	mode := "dry_run"
	l1 := load1()
	if bc.out != "" {
		mode, label = "record", "[recorded]"
		if !(l1 < 1.0) {
			t.Fatalf("REFUSED: 1-minute load average %.2f >= 1.0; recording needs an idle machine", l1)
		}
	} else if !(l1 < 1.0) {
		fmt.Printf("WARNING: 1-minute load average %.2f >= 1.0 (dry run continues; recording would refuse)\n", l1)
	}
	if bc.mutate != "" {
		label = "[mutation " + bc.mutate + ", not a result]"
		mode = "mutation"
	}

	prev := runtime.SetMutexProfileFraction(1)
	defer runtime.SetMutexProfileFraction(prev)
	cps := cyclesPerSecond(t)

	env := envRecord{
		Commit: os.Getenv("BENCH_DB_COMMIT"), Dirty: os.Getenv("BENCH_DB_DIRTY"), GoVersion: runtime.Version(),
		CPU: procField("/proc/cpuinfo", "model name"), LogicalCores: runtime.NumCPU(), RAM: procField("/proc/meminfo", "MemTotal"),
		DBMaxConns: ccfg.DBMaxConns, Load1AtStart: l1, Mode: mode, StartedAtUTC: time.Now().UTC().Format(time.RFC3339), MutexFraction: 1,
	}
	{
		pool, _ := setupTestPool(t)
		if err := pool.QueryRow(context.Background(), `SHOW server_version`).Scan(&env.Postgres); err != nil {
			t.Fatalf("server_version: %v", err)
		}
	}
	envJSON, _ := json.Marshal(env)
	fmt.Printf("%s environment %s\n", label, envJSON)
	fmt.Printf("%s matrix workers=%v policies=%v queues=%v jobs=%d reps=%d seed=%d cancel=1/%d\n",
		label, bc.workers, bc.policies, bc.queues, bc.jobs, bc.reps, bc.seed, benchCancelEvery)

	invalid := 0
	var hold1 []string
	for _, p := range bc.policies {
		for _, q := range bc.queues {
			for _, w := range bc.workers {
				c := cell{Policy: p, Workers: w, Queue: q}
				var reps []runResult
				for rep := 1; rep <= bc.reps; rep++ {
					var res runResult
					t.Run(fmt.Sprintf("%s/%s/w%d/rep%d", p, q, w, rep), func(t *testing.T) {
						res = runOnce(t, bc, ccfg, c, rep, cps)
						if !res.Valid {
							t.Errorf("INVALID RUN %s/%s/w%d rep %d: %s", p, q, w, rep, strings.Join(res.Problems, "; "))
						}
					})
					printRun(label, res)
					if !res.Valid {
						invalid++
					}
					reps = append(reps, res)
				}
				printCell(label, c, reps)
				if w == 1 {
					hold1 = append(hold1, derivedHold(c, reps)...)
				}
				if bc.out != "" && invalid == 0 {
					writeCell(t, bc.out, env, c, reps)
				}
			}
		}
	}
	for _, line := range hold1 {
		fmt.Printf("%s %s\n", label, line)
	}
	if invalid > 0 {
		fmt.Printf("%s RESULT: INVALID (%d invalid run(s))\n", label, invalid)
	} else {
		fmt.Printf("%s RESULT: all runs passed the guard\n", label)
	}
}

func printRun(label string, r runResult) {
	v := "valid"
	if !r.Valid {
		v = "INVALID: " + strings.Join(r.Problems, "; ")
	}
	fmt.Printf("%s run %s/%s/w%d rep %d: %s; drain %.0f ms, %.1f jobs/s; Service.mu wait %.2f ms over %d contentions; pool empty acquires %d (%.2f ms)\n",
		label, r.Cell.Policy, r.Cell.Queue, r.Cell.Workers, r.Rep, v, r.WallMs, r.JobsPerSec, r.MutexWaitMs, r.MutexContentions, r.Pool.EmptyAcquires, r.Pool.EmptyAcqWaitMs)
}

// printCell prints the median over the repetitions and the spread (min-max) of each figure.
func printCell(label string, c cell, reps []runResult) {
	agg := func(f func(runResult) float64) string {
		var v []float64
		for _, r := range reps {
			if x := f(r); !math.IsNaN(x) {
				v = append(v, x)
			}
		}
		if len(v) == 0 {
			return "n/a"
		}
		return fmt.Sprintf("%.3f [%.3f-%.3f]", median(v), slices.Min(v), slices.Max(v))
	}
	h := fmt.Sprintf("%s cell %s/%s/w%d (%d reps; median [min-max])", label, c.Policy, c.Queue, c.Workers, len(reps))
	fmt.Println(h)
	fmt.Printf("%s   measured throughput jobs/s %s\n", label, agg(func(r runResult) float64 { return r.JobsPerSec }))
	fmt.Printf("%s   measured Service.mu wait ms %s, contentions %s\n", label,
		agg(func(r runResult) float64 { return r.MutexWaitMs }), agg(func(r runResult) float64 { return float64(r.MutexContentions) }))
	holders := map[string]bool{}
	for _, r := range reps {
		for k := range r.MutexByHolder {
			holders[k] = true
		}
	}
	for _, k := range slices.Sorted(func(yield func(string) bool) {
		for k := range holders {
			if !yield(k) {
				return
			}
		}
	}) {
		fmt.Printf("%s     wait released by %-34s ms %s\n", label, k, agg(func(r runResult) float64 { return r.MutexByHolder[k].WaitMs }))
	}
	fmt.Printf("%s   measured pool: acquires %s, empty acquires %s, empty-acquire wait ms %s, background acquire wait ms %s\n", label,
		agg(func(r runResult) float64 { return float64(r.Pool.Acquires) }), agg(func(r runResult) float64 { return float64(r.Pool.EmptyAcquires) }),
		agg(func(r runResult) float64 { return r.Pool.EmptyAcqWaitMs }), agg(func(r runResult) float64 { return r.BgAcquireMs }))
	fmt.Printf("%s   %-10s %6s %22s %22s %22s %22s %10s %8s %22s %22s\n", label, "op", "n", "p50 ms", "p95 ms", "p99 ms", "max ms", "stmts", "tx/call", "tx p50 ms", "acquire p95 ms")
	for _, op := range []string{opSubmit, opPollEmpty, opPollWork, opCommit, opCancel, opRegister} {
		get := func(f func(opStats) float64) string {
			return agg(func(r runResult) float64 {
				if r.Ops[op].N == 0 {
					return math.NaN()
				}
				return f(r.Ops[op])
			})
		}
		n := agg(func(r runResult) float64 { return float64(r.Ops[op].N) })
		st := "n/a"
		if o := reps[0].Ops[op]; o.N > 0 {
			st = fmt.Sprintf("%d-%d", o.StmtsMin, o.StmtsMax)
		}
		tx := get(func(o opStats) float64 { return o.TxPerCall })
		fmt.Printf("%s   %-10s %6s %22s %22s %22s %22s %10s %8s %22s %22s\n", label, op, strings.Fields(n)[0],
			get(func(o opStats) float64 { return o.P50Ms }), get(func(o opStats) float64 { return o.P95Ms }),
			get(func(o opStats) float64 { return o.P99Ms }), get(func(o opStats) float64 { return o.MaxMs }),
			st, strings.Fields(tx)[0], get(func(o opStats) float64 { return o.TxP50Ms }), get(func(o opStats) float64 { return o.AcqP95Ms }))
	}
	for _, op := range []string{opSubmit, opPollEmpty, opPollWork, opCommit, opCancel, opRegister} {
		if o := reps[0].Ops[op]; o.N > 0 {
			fmt.Printf("%s   statements of one %s call (rep 1, first call): %s\n", label, op, strings.Join(o.SampleSQL, " | "))
		}
	}
}

// derivedHold is option (b): at one worker, the latency of a Service.mu operation approximates its
// hold time. It is an estimate, never a measurement: it includes the in-lock validation and logging
// and any wait behind the assignment loop or the canceller, which the measured wait shows.
func derivedHold(c cell, reps []runResult) []string {
	var out []string
	for _, op := range mutexOps {
		var v []float64
		for _, r := range reps {
			if r.Ops[op].N > 0 {
				v = append(v, r.Ops[op].P50Ms)
			}
		}
		if len(v) > 0 {
			out = append(out, fmt.Sprintf("DERIVED (not measured) Service.mu hold estimate %s/%s %s: p50 latency at 1 worker %.3f ms [%.3f-%.3f]",
				c.Policy, c.Queue, op, median(v), slices.Min(v), slices.Max(v)))
		}
	}
	return out
}

func writeCell(t *testing.T, dir string, env envRecord, c cell, reps []runResult) {
	b, err := json.MarshalIndent(map[string]any{"environment": env, "cell": c, "runs": reps}, "", " ")
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	name := fmt.Sprintf("c4-%s-%s-w%d-%s-%s.json", c.Policy, c.Queue, c.Workers, time.Now().UTC().Format("20060102"), env.Commit)
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
