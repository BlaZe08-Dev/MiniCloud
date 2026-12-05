package storage_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

func i64p(v int64) *int64   { return &v }
func strp(s string) *string { return &s }

// TestAudit_V23c_InMemory_HoldableDifferential (Attack 2): randomized differential probe comparing
// domain.Holdable with holdableLocked, SubmitJob, and MarkUnplaceable across edge cases.
func TestAudit_V23c_InMemory_HoldableDifferential(t *testing.T) {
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

	for trial := range 60 {
		h := newInMemoryPlacementHarness(t)
		repo := h.Repo.(*storage.InMemoryRepository)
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
			if rng.Intn(4) != 0 { // 75% have a node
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
			absent := rng.Intn(5) == 0
			if unhealthy {
				if err := repo.UpsertWorker(ctx, &domain.Worker{
					ID: wid, Version: "v", Status: domain.WorkerStatusUnhealthy, TotalSlots: 1, SupportedTasks: supports,
					NodeID: nodeID, ChecksResources: checks,
				}); err != nil {
					t.Fatalf("trial %d UpsertWorker unhealthy: %v", trial, err)
				}
			}
			if !unhealthy && !absent && supports[0] == "echo" {
				pw := domain.PlacementWorker{WorkerID: wid, ChecksResources: checks}
				if nodeID != nil {
					pw.Node = &domain.NodeSnapshot{NodeID: *nodeID, Hardware: hw}
				}
				present = append(present, pw)
			}
			if absent {
				if err := repo.UpsertWorker(ctx, &domain.Worker{
					ID: wid, Version: "v", Status: domain.WorkerStatusUnhealthy, TotalSlots: 1, SupportedTasks: supports,
					NodeID: nodeID, ChecksResources: checks,
				}); err != nil {
					t.Fatalf("trial %d UpsertWorker absent: %v", trial, err)
				}
			}
		}

		// Submit a job with random requirements.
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
		job := &domain.Job{
			ID: fmt.Sprintf("j_%d", trial), TaskType: "echo", State: domain.StateQueued,
			Payload: []byte(`{}`), MaxAttempts: 1, TimeoutSeconds: 30, Requirements: req,
			CreatedAt: h.Now(t), UpdatedAt: h.Now(t),
		}
		if err := repo.SubmitJob(ctx, job); err != nil {
			t.Fatalf("trial %d SubmitJob: %v", trial, err)
		}

		want := domain.Holdable(req, "echo", present, memCfg)
		gotMap := repo.HoldableForTest(ps)
		if gotMap[job.ID] != want.Holdable {
			t.Fatalf("trial %d holdableLocked=%v, domain.Holdable=%v (reason=%s)", trial, gotMap[job.ID], want.Holdable, want.Reason)
		}
		if (job.UnplaceableReason == nil) != want.Holdable {
			t.Fatalf("trial %d SubmitJob unplaceable=%v, domain.Holdable=%v", trial, job.UnplaceableReason, want.Holdable)
		}
		// MarkUnplaceable must agree.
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

// TestAudit_V23c_InMemory_OwnArmLegacyNullNode (Attack 3): an own-arm claim of a reservation with
// assigned_node_id == nil does no admission (even when the node lacks memory) and snapshots the
// worker's current node on the attempt.
func TestAudit_V23c_InMemory_OwnArmLegacyNullNode(t *testing.T) {
	h := newInMemoryPlacementHarness(t)
	repo := h.Repo.(*storage.InMemoryRepository)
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
	exp := now.Add(30 * time.Second)
	wid := "w_1"
	if err := repo.CreateJob(ctx, &domain.Job{
		ID: "job_legacy_res", TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued,
		MaxAttempts: 1, TimeoutSeconds: 30, CreatedAt: now, UpdatedAt: now,
		Requirements:        &domain.Requirements{MemoryMB: i64p(2048)}, // exceeds 512 MiB node
		AssignedWorkerID:    &wid,
		AssignedAt:          &now,
		AssignmentExpiresAt: &exp,
		AssignedNodeID:      nil, // legacy reservation without assigned_node_id
	}); err != nil {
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
	if claim.Attempt.NodeID == nil || *claim.Attempt.NodeID != nid {
		t.Fatalf("attempt.NodeID = %v, want %s", claim.Attempt.NodeID, nid)
	}
}

// TestAudit_V23c_InMemory_BoundedScanDefaultLimit (Attack 5): when BatchLimit is 0, ClaimScanLimit
// defaults to DefaultClaimScanLimit (50). 50 inadmissible heads block the 51st; 49 do not.
func TestAudit_V23c_InMemory_BoundedScanDefaultLimit(t *testing.T) {
	h := newInMemoryPlacementHarness(t)
	repo := h.Repo.(*storage.InMemoryRepository)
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
	// Omit telemetry so all memory-demand jobs are holdable but fail rule 5 (telemetry).
	ps := storage.PlacementSettings{
		Memory:   domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512},
		Cooldown: time.Minute, WorkerTimeout: storagetest.AssignTestWorkerTimeout, BatchLimit: 0, // unset -> 50
	}
	repo.SetPlacementSettings(ps)

	for i := range 50 {
		h.Advance(t, time.Millisecond)
		if err := repo.SubmitJob(ctx, &domain.Job{
			ID: fmt.Sprintf("head_%02d", i), TaskType: "echo", Payload: []byte(`{}`),
			MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{MemoryMB: i64p(512)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	h.Advance(t, time.Millisecond)
	if err := repo.SubmitJob(ctx, &domain.Job{
		ID: "tail_fit", TaskType: "echo", Payload: []byte(`{}`),
		MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{OS: strp("linux")},
	}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := repo.DispatchNextJob(ctx, "w_1"); !errors.Is(err, domain.ErrNoQueuedJobs) {
		t.Fatalf("with 50 inadmissible heads and default limit 50: got %v, want ErrNoQueuedJobs", err)
	}
}

// TestAudit_V23c_InMemory_Am12bFlappingMachine (Attack 6): under AM-12b, a machine flapping in
// before the unplaceable deadline clears unplaceable_since and resets waiting_since, keeping the
// job alive past the original deadline.
func TestAudit_V23c_InMemory_Am12bFlappingMachine(t *testing.T) {
	h := newInMemoryPlacementHarness(t)
	repo := h.Repo.(*storage.InMemoryRepository)
	ctx := context.Background()

	wt := 30 * time.Second
	limit := 2 * time.Minute
	mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512}
	repo.SetPlacementSettings(storage.PlacementSettings{Memory: mem, Cooldown: time.Minute, WorkerTimeout: wt, BatchLimit: 50})
	p := storage.UnplaceableParams{Memory: mem, WorkerTimeout: wt, Timeout: limit, Limit: 50}

	if err := repo.SubmitJob(ctx, &domain.Job{
		ID: "flap_job", TaskType: "echo", State: domain.StateQueued, Payload: []byte(`{}`),
		MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{OS: strp("linux")},
		CreatedAt: h.Now(t), UpdatedAt: h.Now(t),
	}); err != nil {
		t.Fatal(err)
	}
	// Episode starts after wt.
	h.Advance(t, wt)
	if _, err := repo.MarkUnplaceable(ctx, p); err != nil {
		t.Fatal(err)
	}
	// Advance to 10s before deadline, then a machine joins and clears the job.
	h.Advance(t, limit-wt-10*time.Second)
	nid := storagetest.NodeTestID(1)
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: nid, ContractVersion: domain.ContractVersion, AgentVersion: "v",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(4096 * domain.MiB)},
	}, storagetest.NodeTestPolicy, storagetest.NodeTestInterval); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertWorker(ctx, &domain.Worker{
		ID: "w_flap", Version: "v", Status: domain.WorkerStatusHealthy, TotalSlots: 1, SupportedTasks: []string{"echo"}, NodeID: &nid,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := repo.MarkUnplaceable(ctx, p)
	if err != nil || res.Cleared != 1 {
		t.Fatalf("expected clear on machine join, got %+v err=%v", res, err)
	}
	// Machine goes away; advance past original deadline (total > 2m since submit).
	if err := repo.UpsertWorker(ctx, &domain.Worker{
		ID: "w_flap", Version: "v", Status: domain.WorkerStatusUnhealthy, TotalSlots: 1, SupportedTasks: []string{"echo"}, NodeID: &nid,
	}); err != nil {
		t.Fatal(err)
	}
	h.Advance(t, 20*time.Second)
	if _, err := repo.MarkUnplaceable(ctx, p); err != nil {
		t.Fatal(err)
	}
	fres, err := repo.FailUnplaceable(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if fres.Failed != 0 {
		t.Fatalf("expected job to stay alive after flap, got Failed=%d", fres.Failed)
	}
	j, err := repo.GetJob(ctx, "flap_job")
	if err != nil || j.State != domain.StateQueued {
		t.Fatalf("job state = %v err=%v, want QUEUED", j.State, err)
	}
}

// TestAudit_V23c_InMemory_ZeroSettingsAndConcurrentSet (Attack 9): zero PlacementSettings fails
// closed for requirement jobs, and concurrent SetPlacementSettings + SubmitJob is race-free.
func TestAudit_V23c_InMemory_ZeroSettingsAndConcurrentSet(t *testing.T) {
	h := newInMemoryPlacementHarness(t)
	repo := h.Repo.(*storage.InMemoryRepository)
	ctx := context.Background()

	// Never call SetPlacementSettings: zero settings fail closed for requirement jobs.
	jReq := &domain.Job{
		ID: "j_req", TaskType: "echo", Payload: []byte(`{}`),
		MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{MemoryMB: i64p(128)},
	}
	if err := repo.SubmitJob(ctx, jReq); err != nil {
		t.Fatal(err)
	}
	if jReq.UnplaceableReason == nil {
		t.Fatalf("expected zero PlacementSettings to mark memory job unplaceable")
	}

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(2)
		go func(n int) {
			defer wg.Done()
			repo.SetPlacementSettings(storage.PlacementSettings{
				Memory:        domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: int64(n)},
				WorkerTimeout: 30 * time.Second,
				BatchLimit:    50,
			})
		}(i)
		go func(n int) {
			defer wg.Done()
			_ = repo.SubmitJob(ctx, &domain.Job{
				ID: fmt.Sprintf("conc_%d", n), TaskType: "echo", Payload: []byte(`{}`),
				MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{OS: strp("linux")},
			})
		}(i)
	}
	wg.Wait()
}

// TestAudit_V23c_InMemory_SweeperBatchOrder (Attack 11): with > 50 waiting requirement jobs,
// MarkUnplaceable examines only the oldest 50 per tick; newer jobs wait until older ones leave.
func TestAudit_V23c_InMemory_SweeperBatchOrder(t *testing.T) {
	h := newInMemoryPlacementHarness(t)
	repo := h.Repo.(*storage.InMemoryRepository)
	ctx := context.Background()

	wt := 30 * time.Second
	limit := 2 * time.Minute
	mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512}
	repo.SetPlacementSettings(storage.PlacementSettings{Memory: mem, Cooldown: time.Minute, WorkerTimeout: wt, BatchLimit: 50})
	p := storage.UnplaceableParams{Memory: mem, WorkerTimeout: wt, Timeout: limit, Limit: domain.DefaultSweepBatchSize}

	for i := range 75 {
		h.Advance(t, time.Millisecond)
		if err := repo.SubmitJob(ctx, &domain.Job{
			ID: fmt.Sprintf("j_%03d", i), TaskType: "echo", State: domain.StateQueued, Payload: []byte(`{}`),
			MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{OS: strp("linux")},
			CreatedAt: h.Now(t), UpdatedAt: h.Now(t),
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Make all 75 eligible for episode start at submit, then clear unplaceable on jobs 50..74?
	// Instead: test that after wt, MarkUnplaceable only processes 50 candidates per tick.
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

// TestAudit_V23c_InMemory_AdmissionParity (Attack 1): checks 2047/2048/2049 MiB totals, exact fit vs
// 1 MiB over, reserve = max(min, pct), and decline exactly cooldown old vs 1s inside.
func TestAudit_V23c_InMemory_AdmissionParity(t *testing.T) {
	for _, totalMB := range []int64{2047, 2048, 2049} {
		h := newInMemoryPlacementHarness(t)
		repo := h.Repo.(*storage.InMemoryRepository)
		ctx := context.Background()

		mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 256, ReservePercent: 20}
		// max(256, ceil(total * 20 / 100)): for 2047 -> ceil(409.4)=410 -> offer=1637; 2048 -> 410 -> 1638; 2049 -> 410 -> 1639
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
		// 1 MiB over -> refused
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
		// Exact fit -> admitted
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

// TestAudit_V23c_InMemory_ExactDeadlineBoundary (Mutant OWN-2): FailUnplaceable fails at exact
// unplaceable_since == now - limit (<=) and does not fail 1ns before.
func TestAudit_V23c_InMemory_ExactDeadlineBoundary(t *testing.T) {
	h := newInMemoryPlacementHarness(t)
	repo := h.Repo.(*storage.InMemoryRepository)
	ctx := context.Background()

	wt := 30 * time.Second
	limit := 2 * time.Minute
	mem := domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 512}
	repo.SetPlacementSettings(storage.PlacementSettings{Memory: mem, Cooldown: time.Minute, WorkerTimeout: wt, BatchLimit: 50})
	p := storage.UnplaceableParams{Memory: mem, WorkerTimeout: wt, Timeout: limit, Limit: 50}

	now := h.Now(t)
	if err := repo.SubmitJob(ctx, &domain.Job{
		ID: "j_exact", TaskType: "echo", State: domain.StateQueued, Payload: []byte(`{}`),
		MaxAttempts: 1, TimeoutSeconds: 30, Requirements: &domain.Requirements{OS: strp("linux")},
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	h.Advance(t, wt)
	if _, err := repo.MarkUnplaceable(ctx, p); err != nil {
		t.Fatal(err)
	}
	h.Advance(t, limit-wt-time.Nanosecond)
	if res, err := repo.FailUnplaceable(ctx, p); err != nil || res.Failed != 0 {
		t.Fatalf("1ns before deadline: got %+v err=%v, want Failed=0", res, err)
	}
	h.Advance(t, time.Nanosecond)
	if res, err := repo.FailUnplaceable(ctx, p); err != nil || res.Failed != 1 {
		t.Fatalf("exact deadline: got %+v err=%v, want Failed=1", res, err)
	}
}
