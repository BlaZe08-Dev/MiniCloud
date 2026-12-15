package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

func TestPostgres_CountOpenJobs(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()

	if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_a", Name: "a", Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_b", Name: "b", Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
		t.Fatal(err)
	}

	clA, clB := "cl_a", "cl_b"
	for _, j := range []*domain.Job{
		{ID: "j_a1", TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued, MaxAttempts: 1, TimeoutSeconds: 10, OwnerClientID: &clA},
		{ID: "j_a2", TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued, MaxAttempts: 1, TimeoutSeconds: 10, OwnerClientID: &clA},
		{ID: "j_b1", TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued, MaxAttempts: 1, TimeoutSeconds: 10, OwnerClientID: &clB},
	} {
		if err := repo.SubmitJob(ctx, j); err != nil {
			t.Fatalf("SubmitJob(%s): %v", j.ID, err)
		}
	}

	if n, err := repo.CountOpenJobs(ctx, &clA); err != nil || n != 2 {
		t.Fatalf("CountOpenJobs(clA) = %d (err=%v), want 2", n, err)
	}
	if n, err := repo.CountOpenJobs(ctx, &clB); err != nil || n != 1 {
		t.Fatalf("CountOpenJobs(clB) = %d (err=%v), want 1", n, err)
	}
	if n, err := repo.CountOpenJobs(ctx, nil); err != nil || n != 3 {
		t.Fatalf("CountOpenJobs(nil) = %d (err=%v), want 3", n, err)
	}

	// Cancelling j_a1 decrements both clA and global counts.
	if _, err := repo.CancelJob(ctx, "j_a1"); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.CountOpenJobs(ctx, &clA); err != nil || n != 1 {
		t.Fatalf("CountOpenJobs(clA) after cancel = %d (err=%v), want 1", n, err)
	}
	if n, err := repo.CountOpenJobs(ctx, nil); err != nil || n != 2 {
		t.Fatalf("CountOpenJobs(nil) after cancel = %d (err=%v), want 2", n, err)
	}
}

func TestPostgres_Enroll_NodeMaxCount(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool, postgres.WithNodeMaxCount(2))
	ctx := context.Background()

	if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_admin", Name: "admin", Scopes: []string{storage.ScopeAdmin}}); err != nil {
		t.Fatal(err)
	}
	newTok := func(id string, nodeID *string) []byte {
		_, hash, _ := storage.NewEnrollToken()
		if err := repo.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: id, Hash: hash, NodeID: nodeID, CreatedBy: "cl_admin"}, time.Hour); err != nil {
			t.Fatal(err)
		}
		return hash
	}

	n1 := storagetest.EnrollNodeID(1)
	n2 := storagetest.EnrollNodeID(2)
	n3 := storagetest.EnrollNodeID(3)

	if err := repo.Enroll(ctx, newTok("et_1", nil), "n1", storagetest.NewTestCred(n1)); err != nil {
		t.Fatalf("enroll n1: %v", err)
	}
	if err := repo.Enroll(ctx, newTok("et_2", nil), "n2", storagetest.NewTestCred(n2)); err != nil {
		t.Fatalf("enroll n2: %v", err)
	}

	// 3rd new node exceeds cap -> ErrNodeLimitReached and token is NOT consumed.
	tok3 := newTok("et_3", nil)
	if err := repo.Enroll(ctx, tok3, "n3", storagetest.NewTestCred(n3)); !errors.Is(err, domain.ErrNodeLimitReached) {
		t.Fatalf("enroll n3 over cap: err=%v, want ErrNodeLimitReached", err)
	}
	var usedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT used_at FROM enrollment_tokens WHERE id = 'et_3'`).Scan(&usedAt); err != nil {
		t.Fatal(err)
	}
	if usedAt != nil {
		t.Fatalf("token et_3 was consumed despite ErrNodeLimitReached (used_at=%v)", usedAt)
	}

	// Existing node n1 can re-enroll with a node-bound token at the cap.
	if err := repo.Enroll(ctx, newTok("et_4", &n1), "n1", storagetest.NewTestCred(n1)); err != nil {
		t.Fatalf("re-enroll existing n1 at cap: %v", err)
	}
}

func TestPostgres_OpenJobLimitRace_ClientStrict(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()

	if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_race", Name: "race", Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
		t.Fatal(err)
	}
	svc := coordinator.NewPostgresService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	if err := svc.SetOpenJobLimits(5, 10000); err != nil {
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
			case errors.Is(err, coordinator.ErrQueueLimit):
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
		t.Fatalf("CountOpenJobs(cl_race) = %d (err=%v), want 5", n, err)
	}
}

func TestPostgres_OpenJobLimitRace_DifferentClientsDoNotBlock(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()

	for _, id := range []string{"cl_a", "cl_b"} {
		if err := repo.CreateClient(ctx, &storage.APIClient{ID: id, Name: id, Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
			t.Fatal(err)
		}
	}
	svc := coordinator.NewPostgresService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	if err := svc.SetOpenJobLimits(5, 10000); err != nil {
		t.Fatal(err)
	}

	// Hold cl_a's advisory lock in an open transaction.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, postgres.ClientOpenJobLockID("cl_a")); err != nil {
		t.Fatal(err)
	}

	// cl_b must submit immediately without blocking on cl_a's advisory lock.
	bCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ownerB := "cl_b"
	if _, err := svc.SubmitJobAs(bCtx, &ownerB, "echo", []byte(`{"message":"x"}`), 10, 1, nil); err != nil {
		t.Fatalf("SubmitJobAs(cl_b) while cl_a lock held: %v", err)
	}
}

func TestPostgres_OpenJobLimit_GlobalSequential(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()

	const globalCap = 5
	const total = 10
	svc := coordinator.NewPostgresService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	if err := svc.SetOpenJobLimits(10000, globalCap); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < total; i++ {
		id := fmt.Sprintf("cl_seq_%d", i)
		if err := repo.CreateClient(ctx, &storage.APIClient{ID: id, Name: id, Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
			t.Fatal(err)
		}
		_, err := svc.SubmitJobAs(ctx, &id, "echo", []byte(`{"message":"x"}`), 10, 1, nil)
		if i < globalCap && err != nil {
			t.Fatalf("sequential submit %d: err=%v, want nil", i, err)
		}
		if i >= globalCap && !errors.Is(err, coordinator.ErrQueueFull) {
			t.Fatalf("sequential submit %d: err=%v, want ErrQueueFull", i, err)
		}
	}
	if n, err := repo.CountOpenJobs(ctx, nil); err != nil || n != globalCap {
		t.Fatalf("CountOpenJobs(nil) = %d (err=%v), want %d", n, err, globalCap)
	}
}

func TestPostgres_OpenJobLimit_GlobalBounded(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool)
	ctx := context.Background()

	const globalCap = 5
	const submitters = 20
	const perSubmitter = 2 // 40 total submits > globalCap + submitters (25)
	for i := 0; i < submitters; i++ {
		id := fmt.Sprintf("cl_g_%d", i)
		if err := repo.CreateClient(ctx, &storage.APIClient{ID: id, Name: id, Scopes: []string{storage.ScopeJobsSubmit}}); err != nil {
			t.Fatal(err)
		}
	}
	svc := coordinator.NewPostgresService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	if err := svc.SetOpenJobLimits(10000, globalCap); err != nil {
		t.Fatal(err)
	}

	var accepted, limited atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < submitters; i++ {
		owner := fmt.Sprintf("cl_g_%d", i)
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
	if n, err := repo.CountOpenJobs(ctx, nil); err != nil || n != got {
		t.Fatalf("CountOpenJobs(nil) = %d (err=%v), want %d", n, err, got)
	}
}

func TestPostgres_Enroll_NodeCapRace(t *testing.T) {
	pool, _ := setupTestPool(t)
	repo := postgres.NewRepository(pool, postgres.WithNodeMaxCount(2))
	ctx := context.Background()

	if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_admin", Name: "admin", Scopes: []string{storage.ScopeAdmin}}); err != nil {
		t.Fatal(err)
	}

	const parallel = 20
	hashes := make([][]byte, parallel)
	for i := 0; i < parallel; i++ {
		_, h, _ := storage.NewEnrollToken()
		id := fmt.Sprintf("et_race_%d", i)
		if err := repo.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: id, Hash: h, CreatedBy: "cl_admin"}, time.Hour); err != nil {
			t.Fatal(err)
		}
		hashes[i] = h
	}

	var enrolled, refused atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < parallel; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			nid := storagetest.EnrollNodeID(100 + idx)
			err := repo.Enroll(ctx, hashes[idx], fmt.Sprintf("n%d", idx), storagetest.NewTestCred(nid))
			switch {
			case err == nil:
				enrolled.Add(1)
			case errors.Is(err, domain.ErrNodeLimitReached):
				refused.Add(1)
			default:
				t.Errorf("unexpected Enroll error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := enrolled.Load(); got != 2 {
		t.Fatalf("enrolled = %d, want 2 (refused=%d)", got, refused.Load())
	}
	if got := refused.Load(); got != parallel-2 {
		t.Fatalf("refused = %d, want %d", got, parallel-2)
	}
	var nodeCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM nodes`).Scan(&nodeCount); err != nil {
		t.Fatal(err)
	}
	if nodeCount != 2 {
		t.Fatalf("nodes in DB = %d, want 2", nodeCount)
	}
}

func TestPostgres_Migration000016_OpenJobsIndex(t *testing.T) {
	pool, _ := setupTestPool(t)
	ctx := context.Background()

	var idxDef string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() AND indexname = 'idx_jobs_open'`).Scan(&idxDef); err != nil {
		t.Fatalf("idx_jobs_open missing: %v", err)
	}

	// Populate enough terminal rows so the default planner (normal settings, no enable_seqscan=off)
	// chooses idx_jobs_open over a sequential scan.
	if _, err := pool.Exec(ctx, `
		INSERT INTO jobs (id, task_type, payload, state, max_attempts, timeout_seconds)
		SELECT 'j_term_' || g, 'echo', '{}'::bytea, 'SUCCEEDED', 1, 10
		FROM generate_series(1, 5000) AS g
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO jobs (id, task_type, payload, state, max_attempts, timeout_seconds)
		VALUES ('j_open_idx_1', 'echo', '{}'::bytea, 'QUEUED', 1, 10)
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ANALYZE jobs`); err != nil {
		t.Fatal(err)
	}

	rows, err := pool.Query(ctx, "EXPLAIN "+postgres.CountGlobalOpenJobsSQL)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(plan, "\n")
	if !strings.Contains(joined, "idx_jobs_open") {
		t.Fatalf("expected default-planner plan for CountGlobalOpenJobsSQL to use idx_jobs_open, got:\n%s", joined)
	}
}
