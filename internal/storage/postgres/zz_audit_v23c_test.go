package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

func i64p(v int64) *int64   { return &v }
func strp(s string) *string { return &s }

// TestAudit_V23c_Postgres_HoldableDifferential (Attack 2): randomized differential probe comparing
// domain.Holdable with passCandidateSQL, claimScanReadSQL, SubmitJob, and MarkUnplaceable (holdableTx).
func TestAudit_V23c_Postgres_HoldableDifferential(t *testing.T) {
	rng := rand.New(rand.NewSource(20261205))
	oses := []string{"linux", "darwin"}
	arches := []string{"amd64", "arm64"}
	totals := []*int64{
		nil,
		i64p(2047 * domain.MiB),
		i64p(2048 * domain.MiB),
		i64p(2049 * domain.MiB),
		i64p(4096 * domain.MiB),
	}

	for trial := range 30 {
		h, pool, repo := newPostgresPlacementHarnessWith(t)
		ctx := context.Background()

		memCfg := domain.MemoryHeadroom{
			Configured:       trial%7 != 0,
			MinFreeReserveMB: []int64{0, 512, 2048, 3000}[rng.Intn(4)],
			ReservePercent:   []int64{0, 10, 25}[rng.Intn(3)],
		}
		ps := storage.PlacementSettings{
			Memory:        memCfg,
			Cooldown:      time.Minute,
			WorkerTimeout: storagetest.AssignTestWorkerTimeout,
			BatchLimit:    50,
		}
		repo.SetPlacementSettings(ps)

		var present []domain.PlacementWorker
		nWorkers := 1 + rng.Intn(4)
		for wi := range nWorkers {
			wid := fmt.Sprintf("w_%d", wi)
			var nodeID *string
			var hw *domain.NodeHardware
			if rng.Intn(4) != 0 {
				nid := storagetest.NodeTestID(wi + 1)
				nodeID = &nid
				tot := totals[rng.Intn(len(totals))]
				hwVal := domain.NodeHardware{
					OS:               oses[rng.Intn(len(oses))],
					Arch:             arches[rng.Intn(len(arches))],
					MemoryTotalBytes: tot,
				}
				hw = &hwVal
				if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
					NodeID: nid, ContractVersion: domain.ContractVersion,
					AgentVersion: "v", Hardware: hwVal,
				}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
					t.Fatalf("trial %d RegisterNode: %v", trial, err)
				}
			}
			supports := []string{"echo"}
			if rng.Intn(5) == 0 {
				supports = []string{"other"}
			}
			checks := rng.Intn(2) == 0
			if err := repo.UpsertWorker(ctx, &domain.Worker{
				ID: wid, Version: "v", Status: domain.WorkerStatusHealthy, TotalSlots: 1, SupportedTasks: supports,
				NodeID: nodeID, ChecksResources: checks,
			}); err != nil {
				t.Fatalf("trial %d UpsertWorker: %v", trial, err)
			}
			unhealthy := rng.Intn(5) == 0
			if unhealthy {
				if _, err := pool.Exec(ctx, `UPDATE workers SET status = 'UNHEALTHY' WHERE id = $1`, wid); err != nil {
					t.Fatalf("trial %d mark unhealthy: %v", trial, err)
				}
			}
			if !unhealthy && supports[0] == "echo" {
				pw := domain.PlacementWorker{WorkerID: wid, ChecksResources: checks}
				if nodeID != nil {
					pw.Node = &domain.NodeSnapshot{NodeID: *nodeID, Hardware: hw}
				}
				present = append(present, pw)
			}
		}

		req := &domain.Requirements{}
		if rng.Intn(2) == 0 {
			req.OS = strp(oses[rng.Intn(len(oses))])
		}
		if rng.Intn(2) == 0 {
			req.Arch = strp(arches[rng.Intn(len(arches))])
		}
		if rng.Intn(2) == 0 {
			req.MemoryMB = i64p([]int64{1, 512, 1536, 2048, 3584, 4096}[rng.Intn(6)])
		}
		if req.IsEmpty() {
			req.OS = strp("linux")
		}
		now := time.Now().UTC()
		job := &domain.Job{
			ID: fmt.Sprintf("j_%d", trial), TaskType: "echo", State: domain.StateQueued,
			Payload: []byte(`{}`), MaxAttempts: 1, TimeoutSeconds: 30, Requirements: req,
			CreatedAt: now, UpdatedAt: now,
		}
		if err := repo.SubmitJob(ctx, job); err != nil {
			t.Fatalf("trial %d SubmitJob: %v", trial, err)
		}

		want := domain.Holdable(req, "echo", present, memCfg)
		evals := h.HoldableEval(t, ps)
		for copyName, m := range evals {
			if m[job.ID] != want.Holdable {
				t.Fatalf("trial %d %s=%v, domain.Holdable=%v (reason=%s)", trial, copyName, m[job.ID], want.Holdable, want.Reason)
			}
		}
		if _, err := repo.MarkUnplaceable(ctx, storage.UnplaceableParams{
			Memory: memCfg, WorkerTimeout: ps.WorkerTimeout, Timeout: time.Hour, Limit: 50,
		}); err != nil {
			t.Fatalf("trial %d MarkUnplaceable: %v", trial, err)
		}
		after, err := repo.GetJob(ctx, job.ID)
		if err != nil {
			t.Fatalf("trial %d GetJob: %v", trial, err)
		}
		if (after.UnplaceableReason == nil) != want.Holdable {
			t.Fatalf("trial %d MarkUnplaceable reason=%v, domain.Holdable=%v", trial, after.UnplaceableReason, want.Holdable)
		}
	}
}

// TestAudit_V23c_Postgres_OwnArmLegacyNullNode (Attack 3): own-arm claim of a reservation with
// assigned_node_id NULL does no admission and snapshots the worker's locked node on the attempt.
func TestAudit_V23c_Postgres_OwnArmLegacyNullNode(t *testing.T) {
	h, pool, repo := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()

	nid := storagetest.NodeTestID(1)
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: nid, ContractVersion: domain.ContractVersion, AgentVersion: "v",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(512 * domain.MiB)},
	}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertWorker(ctx, &domain.Worker{
		ID: "w_1", Version: "v", Status: domain.WorkerStatusHealthy, TotalSlots: 1, SupportedTasks: []string{"echo"},
		NodeID: &nid, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}
	now := h.Now(t)
	if err := repo.CreateJob(ctx, &domain.Job{
		ID: "job_legacy_res", TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued,
		MaxAttempts: 1, TimeoutSeconds: 30, CreatedAt: now, UpdatedAt: now,
		Requirements: &domain.Requirements{MemoryMB: i64p(2048)},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE jobs SET assigned_worker_id = $2, assigned_at = clock_timestamp(),
		       assignment_expires_at = clock_timestamp() + interval '30 seconds', assigned_node_id = NULL
		WHERE id = $1`, "job_legacy_res", "w_1"); err != nil {
		t.Fatal(err)
	}

	claim, err := repo.ClaimForPoll(ctx, "w_1", storage.ClaimOptions{
		MaxLapses: 3, FallbackAge: 30 * time.Second,
		Memory: domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 256},
	})
	if err != nil {
		t.Fatalf("ClaimForPoll: %v", err)
	}
	if claim.Policy != domain.DispatchPolicyRoundRobin {
		t.Fatalf("policy = %s, want round_robin", claim.Policy)
	}
	var attNode *string
	if err := pool.QueryRow(ctx, `SELECT node_id FROM attempts WHERE id = $1`, claim.Attempt.ID).Scan(&attNode); err != nil {
		t.Fatal(err)
	}
	if attNode == nil || *attNode != nid {
		t.Fatalf("attempts.node_id = %v, want %s", attNode, nid)
	}
}

// TestAudit_V23c_Postgres_LockAndDeadlockChaos (Attack 4): concurrent passes, claims, worker
// re-registrations across nodes, cancel, and both sweeper steps must never deadlock.
func TestAudit_V23c_Postgres_LockAndDeadlockChaos(t *testing.T) {
	h, _, repo := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()
	storagetest.AdmissionUse(t, h)
	n1 := storagetest.AdmissionNode(t, h, 1, 4096, 4096)
	n2 := storagetest.AdmissionNode(t, h, 2, 4096, 4096)
	storagetest.AdmissionWorker(t, h, "w_1", &n1, 2)
	storagetest.AdmissionWorker(t, h, "w_2", &n2, 2)
	for i := range 20 {
		storagetest.AdmissionSubmit(t, h, fmt.Sprintf("j_%02d", i), 256)
	}

	ps := storagetest.PlaceParams()
	co := storagetest.AssignTestClaimOpts(true)
	co.Memory, co.Cooldown, co.WorkerTimeout = ps.Memory, ps.Cooldown, ps.WorkerTimeout
	up := storage.UnplaceableParams{Memory: ps.Memory, WorkerTimeout: ps.WorkerTimeout, Timeout: time.Hour, Limit: 50}

	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	report := func(op string, err error) {
		if err == nil || errors.Is(err, domain.ErrNoQueuedJobs) || errors.Is(err, domain.ErrWorkerNoCapacity) ||
			errors.Is(err, domain.ErrJobNotFound) || errors.Is(err, domain.ErrJobAlreadyTerminal) {
			return
		}
		if strings.Contains(err.Error(), "deadlock") || strings.Contains(err.Error(), "40P01") {
			errCh <- fmt.Errorf("%s: DEADLOCK: %w", op, err)
			return
		}
		errCh <- fmt.Errorf("%s: %w", op, err)
	}

	for g := range 2 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 15 {
				_, err := repo.AssignQueuedJobs(ctx, ps)
				report("pass", err)
			}
		}(g)
	}
	for g := range 2 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			wid := fmt.Sprintf("w_%d", id+1)
			for range 15 {
				c, err := repo.ClaimForPoll(ctx, wid, co)
				report("claim", err)
				if c != nil {
					_, _ = repo.CommitAttempt(ctx, c.Job.ID, c.Attempt.ID, c.Attempt.WorkerID, c.Attempt.LeaseToken, domain.AttemptOutcome{ExitCode: 0}, nil)
				}
			}
		}(g)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		nodes := []string{n1, n2}
		for i := range 20 {
			nid := nodes[i%2]
			err := repo.UpsertWorker(ctx, &domain.Worker{
				ID: "w_1", Version: "v", Status: domain.WorkerStatusHealthy, TotalSlots: 2,
				SupportedTasks: []string{"echo"}, NodeID: &nid, ChecksResources: true,
			})
			report("rereg", err)
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 10 {
			_, err := repo.MarkUnplaceable(ctx, up)
			report("mark", err)
			_, err = repo.FailUnplaceable(ctx, up)
			report("fail", err)
			_, err = repo.CancelJob(ctx, fmt.Sprintf("j_%02d", i))
			report("cancel", err)
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

// TestAudit_V23c_Postgres_BoundedScanDefaultLimit (Attack 5): when BatchLimit is 0, ClaimScanLimit
// defaults to 50.
func TestAudit_V23c_Postgres_BoundedScanDefaultLimit(t *testing.T) {
	h, _, repo := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()

	nid := storagetest.NodeTestID(1)
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: nid, ContractVersion: domain.ContractVersion, AgentVersion: "v",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(4096 * domain.MiB)},
	}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertWorker(ctx, &domain.Worker{
		ID: "w_1", Version: "v", Status: domain.WorkerStatusHealthy, TotalSlots: 1, SupportedTasks: []string{"echo"},
		NodeID: &nid, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}
	repo.SetPlacementSettings(storage.PlacementSettings{
		Memory:   domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512},
		Cooldown: time.Minute, WorkerTimeout: storagetest.AssignTestWorkerTimeout, BatchLimit: 0,
	})
	now := h.Now(t)
	for i := range 50 {
		ts := now.Add(time.Duration(i) * time.Millisecond)
		if err := repo.SubmitJob(ctx, &domain.Job{
			ID: fmt.Sprintf("head_%02d", i), TaskType: "echo", State: domain.StateQueued, Payload: []byte(`{}`),
			MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{MemoryMB: i64p(512)},
			CreatedAt: ts, UpdatedAt: ts,
		}); err != nil {
			t.Fatal(err)
		}
	}
	ts := now.Add(60 * time.Millisecond)
	if err := repo.SubmitJob(ctx, &domain.Job{
		ID: "tail_fit", TaskType: "echo", State: domain.StateQueued, Payload: []byte(`{}`),
		MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{OS: strp("linux")},
		CreatedAt: ts, UpdatedAt: ts,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.DispatchNextJob(ctx, "w_1"); !errors.Is(err, domain.ErrNoQueuedJobs) {
		t.Fatalf("with 50 inadmissible heads and default limit 50: got %v, want ErrNoQueuedJobs", err)
	}
}

// TestAudit_V23c_Postgres_SweeperBatchOrder (Attack 11): with > 50 waiting requirement jobs,
// MarkUnplaceable examines only the oldest 50 per tick.
func TestAudit_V23c_Postgres_SweeperBatchOrder(t *testing.T) {
	h, _, repo := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()

	wt := 30 * time.Second
	mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512}
	repo.SetPlacementSettings(storage.PlacementSettings{Memory: mem, Cooldown: time.Minute, WorkerTimeout: wt, BatchLimit: 50})
	p := storage.UnplaceableParams{Memory: mem, WorkerTimeout: wt, Timeout: 2 * time.Minute, Limit: domain.DefaultSweepBatchSize}

	now := h.Now(t)
	for i := range 75 {
		ts := now.Add(time.Duration(i) * time.Millisecond)
		if err := repo.SubmitJob(ctx, &domain.Job{
			ID: fmt.Sprintf("j_%03d", i), TaskType: "echo", State: domain.StateQueued, Payload: []byte(`{}`),
			MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{OS: strp("linux")},
			CreatedAt: ts, UpdatedAt: ts,
		}); err != nil {
			t.Fatal(err)
		}
	}
	h.Advance(t, wt)
	res, err := repo.MarkUnplaceable(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Candidates != 50 || res.Episodes != 50 {
		t.Fatalf("got Candidates=%d Episodes=%d, want 50/50", res.Candidates, res.Episodes)
	}
	j50, err := repo.GetJob(ctx, "j_050")
	if err != nil {
		t.Fatal(err)
	}
	if j50.UnplaceableEpisodeAt != nil {
		t.Fatalf("job 50 should not have episode started in tick 1")
	}
}

// TestAudit_V23c_Postgres_ZeroSettingsFailClosed (Attack 9): zero PlacementSettings fails closed
// for requirement jobs.
func TestAudit_V23c_Postgres_ZeroSettingsFailClosed(t *testing.T) {
	h, _, repo := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()
	now := h.Now(t)
	jReq := &domain.Job{
		ID: "j_req", TaskType: "echo", State: domain.StateQueued, Payload: []byte(`{}`),
		MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{MemoryMB: i64p(128)},
		CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.SubmitJob(ctx, jReq); err != nil {
		t.Fatal(err)
	}
	if jReq.UnplaceableReason == nil {
		t.Fatalf("expected zero PlacementSettings to mark memory job unplaceable")
	}
}

// TestAudit_V23c_Postgres_AdmissionParity (Attack 1): checks 2047/2048/2049 MiB totals, exact fit
// vs 1 MiB over, and reserve = max(min, pct) in PostgreSQL fifo_pull.
func TestAudit_V23c_Postgres_AdmissionParity(t *testing.T) {
	for _, totalMB := range []int64{2047, 2048, 2049} {
		h, _, repo := newPostgresPlacementHarnessWith(t)
		ctx := context.Background()

		mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 256, ReservePercent: 20}
		reserve := mem.ReserveMB(totalMB * domain.MiB)
		offer := totalMB - reserve

		nid := storagetest.NodeTestID(1)
		if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
			NodeID: nid, ContractVersion: domain.ContractVersion, AgentVersion: "v",
			Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(totalMB * domain.MiB)},
		}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
			t.Fatal(err)
		}
		h.Advance(t, time.Second)
		if err := repo.RecordNodeTelemetry(ctx, nid, domain.NodeTelemetryReport{
			ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(98), Seq: 1,
			NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64p(totalMB * domain.MiB)},
		}, storagetest.NodeTestInterval); err != nil {
			t.Fatal(err)
		}
		if err := repo.UpsertWorker(ctx, &domain.Worker{
			ID: "w_1", Version: "v", Status: domain.WorkerStatusHealthy, TotalSlots: 1, SupportedTasks: []string{"echo"},
			NodeID: &nid, ChecksResources: true,
		}); err != nil {
			t.Fatal(err)
		}
		repo.SetPlacementSettings(storage.PlacementSettings{
			Memory: mem, Cooldown: time.Minute, WorkerTimeout: storagetest.AssignTestWorkerTimeout, BatchLimit: 50,
		})

		now := h.Now(t)
		if err := repo.SubmitJob(ctx, &domain.Job{
			ID: "j_over", TaskType: "echo", State: domain.StateQueued, Payload: []byte(`{}`),
			MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{MemoryMB: i64p(offer + 1)},
			CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := repo.DispatchNextJob(ctx, "w_1"); !errors.Is(err, domain.ErrNoQueuedJobs) {
			t.Fatalf("total=%d offer=%d: 1 MiB over got %v, want ErrNoQueuedJobs", totalMB, offer, err)
		}
		if err := repo.SubmitJob(ctx, &domain.Job{
			ID: "j_fit", TaskType: "echo", State: domain.StateQueued, Payload: []byte(`{}`),
			MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{MemoryMB: i64p(offer)},
			CreatedAt: now.Add(time.Millisecond), UpdatedAt: now.Add(time.Millisecond),
		}); err != nil {
			t.Fatal(err)
		}
		j, _, err := repo.DispatchNextJob(ctx, "w_1")
		if err != nil || j.ID != "j_fit" {
			t.Fatalf("total=%d offer=%d: exact fit got (%v, %v), want j_fit", totalMB, offer, j, err)
		}
	}
}
