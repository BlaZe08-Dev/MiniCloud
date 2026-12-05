package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// PostgreSQL-only admission cases of ADR-0023 slice V2-3c: the ADR-0022 Section 14.4 rows on node
// locks and re-checks, which need a second connection holding rows, and the deadlock checks. The
// waits below detect a blocked statement through pg_stat_activity, never a fixed sleep.

// waitBlocked waits until some backend is blocked by holder's connection (pg_blocking_pids), so a
// concurrent test process waiting on its own locks cannot release the wait early.
func waitBlocked(t *testing.T, pool *pgxpool.Pool, holder pgx.Tx) {
	t.Helper()
	ctx := context.Background()
	var pid int32
	if err := holder.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatalf("holder pid: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))`, pid).Scan(&n); err != nil {
			t.Fatalf("pg_blocking_pids: %v", err)
		}
		if n > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no backend blocked by the holder within 10s")
}

func holdNode(t *testing.T, pool *pgxpool.Pool, nodeID string) pgx.Tx {
	t.Helper()
	tx, err := pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := tx.QueryRow(context.Background(), `SELECT id FROM nodes WHERE id = $1 FOR NO KEY UPDATE`, nodeID).Scan(&id); err != nil {
		t.Fatalf("hold node: %v", err)
	}
	return tx
}

type claimResult struct {
	job *domain.Job
	err error
}

func claimAsync(repo *postgres.Repository, workerID string) <-chan claimResult {
	ch := make(chan claimResult, 1)
	go func() {
		job, _, err := repo.DispatchNextJob(context.Background(), workerID)
		ch <- claimResult{job, err}
	}()
	return ch
}

// TestPostgresRepository_NodeLock_HierarchyEnforced (ADR-0022 Section 14.4 "Lock order
// (hierarchy)"): while a claim waits for the node row, the claiming worker's row is not locked.
func TestPostgresRepository_NodeLock_HierarchyEnforced(t *testing.T) {
	h, pool, repo := newPostgresPlacementHarnessWith(t)
	storagetest.AdmissionUse(t, h)
	node := storagetest.AdmissionNode(t, h, 1, 4096, 4096)
	storagetest.AdmissionWorker(t, h, "w_1", &node, 1)
	storagetest.AdmissionSubmit(t, h, "job_1", 512)
	ctx := context.Background()

	holder := holdNode(t, pool, node)
	res := claimAsync(repo, "w_1")
	waitBlocked(t, pool, holder)
	third, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := third.QueryRow(ctx, `SELECT id FROM workers WHERE id = 'w_1' FOR UPDATE NOWAIT`).Scan(&id); err != nil {
		t.Fatalf("the worker row is locked while the claim waits for the node: %v", err)
	}
	_ = third.Rollback(ctx)
	_ = holder.Rollback(ctx)
	if r := <-res; r.err != nil || r.job.ID != "job_1" {
		t.Fatalf("claim after the node was released: %v %v", r.job, r.err)
	}
}

// TestPostgresRepository_NodeReserve_RecheckUnderNodeLock (ADR-0022 Section 14.4 "Atomicity
// (PostgreSQL)"): a second connection holds the node row and commits an attempt that takes the
// node's room while the claim waits; the claim reads the snapshot under the lock and refuses.
func TestPostgresRepository_NodeReserve_RecheckUnderNodeLock(t *testing.T) {
	h, pool, repo := newPostgresPlacementHarnessWith(t)
	storagetest.AdmissionUse(t, h)
	node := storagetest.AdmissionNode(t, h, 1, 1536, 1536) // room for 512 MiB
	storagetest.AdmissionWorker(t, h, "w_1", &node, 1)
	storagetest.AdmissionWorker(t, h, "w_2", &node, 1)
	storagetest.AdmissionSubmit(t, h, "job_1", 512)
	storagetest.AdmissionSubmit(t, h, "job_2", 512)
	ctx := context.Background()

	holder := holdNode(t, pool, node)
	res := claimAsync(repo, "w_1")
	waitBlocked(t, pool, holder)
	if _, err := holder.Exec(ctx, `UPDATE jobs SET state = 'RUNNING' WHERE id = 'job_2'`); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `
		INSERT INTO attempts (id, job_id, attempt_no, worker_id, state, lease_token_hash, started_at, lease_expires_at, node_id, demand_memory_mb)
		VALUES ('att_other', 'job_2', 1, 'w_2', 'RUNNING', 'h', clock_timestamp(), clock_timestamp() + interval '1 minute', $1, 512)`, node); err != nil {
		t.Fatalf("insert the competing attempt: %v", err)
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-res; !errors.Is(r.err, domain.ErrNoQueuedJobs) {
		t.Fatalf("claim after the node filled: %v %v, want ErrNoQueuedJobs", r.job, r.err)
	}
}

// TestPostgresRepository_NodeReserve_ClaimRechecksWorkerNodeAfterLock (ADR-0022 Section 14.4
// "Re-registration race"): workers.node_id changes after the claim's unlocked read and before it
// locks the worker row; the claim inserts no attempt on the old node.
func TestPostgresRepository_NodeReserve_ClaimRechecksWorkerNodeAfterLock(t *testing.T) {
	h, pool, repo := newPostgresPlacementHarnessWith(t)
	storagetest.AdmissionUse(t, h)
	a := storagetest.AdmissionNode(t, h, 1, 4096, 4096)
	b := storagetest.AdmissionNode(t, h, 2, 4096, 4096)
	storagetest.AdmissionWorker(t, h, "w_1", &a, 1)
	storagetest.AdmissionSubmit(t, h, "job_1", 512)
	ctx := context.Background()

	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `UPDATE workers SET node_id = $1 WHERE id = 'w_1'`, b); err != nil {
		t.Fatal(err)
	}
	res := claimAsync(repo, "w_1") // reads node A unlocked, then blocks on the worker row
	waitBlocked(t, pool, holder)
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	r := <-res
	if r.err == nil {
		t.Fatalf("claim succeeded after the worker moved: %v", r.job.ID)
	}
	if !errors.Is(r.err, domain.ErrNoQueuedJobs) {
		t.Fatalf("claim: %v, want ErrNoQueuedJobs", r.err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM attempts WHERE job_id = 'job_1'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d attempts (%v), want 0", n, err)
	}
}

// TestPostgresRepository_Pass_NodeLockTimeoutSkipsNodeWorkers (Part 1, pass): a node lock timeout
// skips every worker of that node for the rest of the pass, and the job goes to a worker elsewhere.
func TestPostgresRepository_Pass_NodeLockTimeoutSkipsNodeWorkers(t *testing.T) {
	h, pool, repo := newPostgresPlacementHarnessWith(t, postgres.WithSweepLockTimeout(50*time.Millisecond))
	s := storagetest.AdmissionUse(t, h)
	a := storagetest.AdmissionNode(t, h, 1, 4096, 4096)
	b := storagetest.AdmissionNode(t, h, 2, 4096, 4096)
	storagetest.AdmissionWorker(t, h, "w_a1", &a, 1)
	storagetest.AdmissionWorker(t, h, "w_a2", &a, 1)
	storagetest.AdmissionWorker(t, h, "w_b1", &b, 1)
	storagetest.AdmissionSubmit(t, h, "job_1", 512)
	ctx := context.Background()

	_ = repo
	tr := &postgres.StatementTracer{}
	cfg := pool.Config().Copy()
	cfg.ConnConfig.Tracer = tr
	traced, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer traced.Close()
	tracedRepo := postgres.NewRepository(traced, postgres.WithSweepLockTimeout(50*time.Millisecond))

	holder := holdNode(t, pool, a)
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := tracedRepo.AssignQueuedJobs(ctx, storagetest.AdmissionParams(s)); err != nil {
		t.Fatalf("AssignQueuedJobs: %v", err)
	}
	nodeLocks := 0
	for _, q := range tr.SQL() {
		if strings.Contains(q, "FROM nodes WHERE id = $1 FOR NO KEY UPDATE") {
			nodeLocks++
		}
	}
	if nodeLocks != 2 { // node A once (times out), node B once
		t.Fatalf("%d node lock statements, want 2: the timed-out node's other worker must not be tried", nodeLocks)
	}
	j, err := repo.GetJob(ctx, "job_1")
	if err != nil {
		t.Fatal(err)
	}
	if j.AssignedWorkerID == nil || *j.AssignedWorkerID != "w_b1" {
		t.Fatalf("reserved for %v, want w_b1 (node A locked elsewhere)", j.AssignedWorkerID)
	}
}

// TestPostgresRepository_NodeLock_NoDeadlockWithWorkerRegister (ADR-0022 Section 14.4 "Lock
// order") and TestPostgresRepository_Pass_NodeLocksAcrossDecisions_NoDeadlock (ADR-0023 Part 1):
// passes, fifo and fallback claims, worker re-registrations moving workers between two nodes, and
// node re-registrations run concurrently on the same nodes; none fails (a deadlock surfaces as
// SQLSTATE 40P01).
func TestPostgresRepository_NodeLock_NoDeadlockWithWorkerRegister(t *testing.T) {
	runNodeLockStress(t, false)
}

func TestPostgresRepository_Pass_NodeLocksAcrossDecisions_NoDeadlock(t *testing.T) {
	runNodeLockStress(t, true)
}

func runNodeLockStress(t *testing.T, passes bool) {
	h, _, repo := newPostgresPlacementHarnessWith(t)
	s := storagetest.AdmissionUse(t, h)
	nodes := []string{storagetest.AdmissionNode(t, h, 1, 8192, 8192), storagetest.AdmissionNode(t, h, 2, 8192, 8192)}
	workers := []string{"w_1", "w_2", "w_3", "w_4"}
	for i, w := range workers {
		storagetest.AdmissionWorker(t, h, w, &nodes[i%2], 2)
	}
	for i := 0; i < 16; i++ {
		storagetest.AdmissionSubmit(t, h, fmt.Sprintf("job_%02d", i), int64(256*(i%3)))
	}
	ctx := context.Background()
	opts := storagetest.AssignTestClaimOpts(false)
	opts.Memory, opts.Cooldown, opts.WorkerTimeout, opts.BatchLimit = s.Memory, s.Cooldown, s.WorkerTimeout, s.BatchLimit
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	ok := func(err error) {
		if err != nil && !errors.Is(err, domain.ErrNoQueuedJobs) && !errors.Is(err, domain.ErrWorkerNoCapacity) {
			errs <- err
		}
	}
	for g, w := range workers {
		wg.Add(1)
		go func(g int, w string) {
			defer wg.Done()
			for k := 0; k < 4; k++ {
				switch {
				case passes && g%2 == 0:
					_, err := repo.AssignQueuedJobs(ctx, storagetest.AdmissionParams(s))
					ok(err)
				case g%2 == 0:
					_, _, err := repo.DispatchNextJob(ctx, w)
					ok(err)
				default:
					_, err := repo.ClaimForPoll(ctx, w, opts)
					ok(err)
				}
				n := nodes[(g+k)%2]
				ok(repo.UpsertWorker(ctx, &domain.Worker{ID: w, Version: "v1.0.0", TotalSlots: 2, ExecutesConcurrently: true,
					Status: domain.WorkerStatusHealthy, SupportedTasks: []string{storagetest.AdmissionTask}, LastHeartbeatAt: time.Now(),
					NodeID: &n, ChecksResources: true}))
			}
		}(g, w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent placement: %v", err)
	}
}

// TestPostgresRepository_Unplaceable_LockedJobSkippedCancelWins (ADR-0023 Section 6.1.5 "Cancel
// wins"): a job row held by a concurrent cancel is skipped by both steps (SKIP LOCKED, no wait), and
// the cancel commits.
func TestPostgresRepository_Unplaceable_LockedJobSkippedCancelWins(t *testing.T) {
	h, pool, repo := newPostgresPlacementHarnessWith(t)
	s := storagetest.AdmissionUse(t, h)
	storagetest.AdmissionSubmitOS(t, h, "job_1", "windows") // no windows node: unplaceable
	ctx := context.Background()
	p := storage.UnplaceableParams{Memory: s.Memory, WorkerTimeout: time.Second, Timeout: time.Second, Limit: 10}
	h.Advance(t, time.Minute)
	if _, err := repo.MarkUnplaceable(ctx, p); err != nil {
		t.Fatal(err)
	}

	cancel, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cancel.Exec(ctx, `UPDATE jobs SET state = 'CANCELLED', updated_at = clock_timestamp() WHERE id = 'job_1'`); err != nil {
		t.Fatal(err)
	}
	res, err := repo.FailUnplaceable(ctx, p)
	if err != nil || res.Skipped != 1 || res.Failed != 0 {
		t.Fatalf("deadline step with the row held: %+v %v, want Skipped 1", res, err)
	}
	if err := cancel.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	j, err := repo.GetJob(ctx, "job_1")
	if err != nil || j.State != domain.StateCancelled {
		t.Fatalf("job %v %v, want CANCELLED", j, err)
	}
}
