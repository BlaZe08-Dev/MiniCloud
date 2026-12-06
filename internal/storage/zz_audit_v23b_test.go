package storage_test

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestAuditV23b_DomainJSONByteIdentical verifies that marshaling Job, Attempt, and Worker with
// every new V2-3b field set produces byte-identical JSON to marshaling with none set (json:"-").
func TestAuditV23b_DomainJSONByteIdentical(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	mem := int64(512)
	osStr := "linux"
	archStr := "amd64"
	nodeID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	unplReason := domain.UnplaceableMemory
	unplDetail := "needs 512 MiB"
	declReason := domain.DeclineMemory

	jEmpty := domain.Job{ID: "j1", TaskType: "echo", State: domain.StateQueued}
	jFull := jEmpty
	jFull.Requirements = &domain.Requirements{MemoryMB: &mem, OS: &osStr, Arch: &archStr}
	jFull.AssignedNodeID = &nodeID
	jFull.UnplaceableSince = &now
	jFull.UnplaceableReason = &unplReason
	jFull.UnplaceableDetail = &unplDetail
	jFull.UnplaceableEpisodeAt = &now
	jFull.WaitingSince = &now

	b1, err := json.Marshal(jEmpty)
	if err != nil {
		t.Fatalf("marshal jEmpty: %v", err)
	}
	b2, err := json.Marshal(jFull)
	if err != nil {
		t.Fatalf("marshal jFull: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("Job JSON differs:\nempty: %s\nfull:  %s", b1, b2)
	}

	aEmpty := domain.Attempt{ID: "a1", JobID: "j1", AttemptNo: 1, WorkerID: "w1", State: domain.AttemptRunning}
	aFull := aEmpty
	aFull.NodeID = &nodeID
	aFull.DemandMemoryMB = &mem
	aFull.DeclineReason = &declReason

	a1, err := json.Marshal(aEmpty)
	if err != nil {
		t.Fatalf("marshal aEmpty: %v", err)
	}
	a2, err := json.Marshal(aFull)
	if err != nil {
		t.Fatalf("marshal aFull: %v", err)
	}
	if !bytes.Equal(a1, a2) {
		t.Fatalf("Attempt JSON differs:\nempty: %s\nfull:  %s", a1, a2)
	}

	wEmpty := domain.Worker{ID: "w1", Status: domain.WorkerStatusHealthy, TotalSlots: 2}
	wFull := wEmpty
	wFull.ChecksResources = true

	w1, err := json.Marshal(wEmpty)
	if err != nil {
		t.Fatalf("marshal wEmpty: %v", err)
	}
	w2, err := json.Marshal(wFull)
	if err != nil {
		t.Fatalf("marshal wFull: %v", err)
	}
	// V2-3d2a: checks_resources is a wire member now (always shown), and the only difference.
	if bytes.Equal(w1, w2) || !bytes.Equal(bytes.ReplaceAll(w2, []byte(`"checks_resources":true`), []byte(`"checks_resources":false`)), w1) {
		t.Fatalf("Worker JSON: checks_resources must be the only difference:\nempty: %s\nfull:  %s", w1, w2)
	}
}

// TestAuditV23b_InMemoryNodeSnapshot_ReservationBoundaryAndOverflow verifies in-memory parity:
// - assignment_expires_at == now is NOT counted (> now only);
// - PENDING attempts count, DECLINED and LOST attempts do not;
// - summing multiple MaxRequirementMemoryMB values does not overflow int32.
func TestAuditV23b_InMemoryNodeSnapshot_ReservationBoundaryAndOverflow(t *testing.T) {
	ah := newInMemoryAssignmentHarness(t)
	repo := ah.Repo.(*storage.InMemoryRepository)
	ctx := context.Background()

	nodeA := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	memBytes := int64(8192) * domain.MiB
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: nodeA, ContractVersion: 1, DisplayName: "n",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: &memBytes},
	}, domain.HardwareChangePolicy{MaxChanges: 10, Window: time.Minute}, 10*time.Second); err != nil {
		t.Fatalf("RegisterNode: %v", err)
	}
	if err := repo.UpsertWorker(ctx, &domain.Worker{
		ID: "w1", Version: "v1", TotalSlots: 4, Status: domain.WorkerStatusHealthy,
		SupportedTasks: []string{"echo"}, LastHeartbeatAt: ah.Now(t), NodeID: &nodeA, ChecksResources: true,
	}); err != nil {
		t.Fatalf("UpsertWorker: %v", err)
	}

	// 1. Reservation with assignment_expires_at == now must NOT count.
	mem := int64(256)
	now := ah.Now(t)
	if err := repo.SubmitJob(ctx, &domain.Job{
		ID: "j_bound", TaskType: "echo", Payload: []byte(`{}`), State: domain.StateQueued,
		MaxAttempts: 3, TimeoutSeconds: 60, CreatedAt: now, UpdatedAt: now,
		Requirements: &domain.Requirements{MemoryMB: &mem},
	}); err != nil {
		t.Fatalf("SubmitJob: %v", err)
	}
	jBound := mustJob(t, repo, "j_bound")
	w := "w1"
	n := nodeA
	jBound.AssignedWorkerID = &w
	jBound.AssignedNodeID = &n
	jBound.AssignedAt = &now
	jBound.AssignmentExpiresAt = &now // exactly equal to now
	if err := repo.UpdateJob(ctx, jBound); err != nil {
		t.Fatalf("UpdateJob: %v", err)
	}
	snap, err := repo.NodeSnapshot(ctx, nodeA)
	if err != nil {
		t.Fatalf("NodeSnapshot at boundary: %v", err)
	}
	if snap.ReservationsMB != 0 {
		t.Fatalf("ReservationsMB at assignment_expires_at == now = %d, want 0", snap.ReservationsMB)
	}

	// Move expiry 1ms into the future -> must count.
	expFuture := now.Add(time.Millisecond)
	jBound.AssignmentExpiresAt = &expFuture
	if err := repo.UpdateJob(ctx, jBound); err != nil {
		t.Fatalf("UpdateJob: %v", err)
	}
	snap, err = repo.NodeSnapshot(ctx, nodeA)
	if err != nil {
		t.Fatalf("NodeSnapshot after boundary: %v", err)
	}
	if snap.ReservationsMB != 256 {
		t.Fatalf("ReservationsMB at assignment_expires_at > now = %d, want 256", snap.ReservationsMB)
	}

	// Stale AssignedNodeID with AssignedWorkerID == nil must NOT count even if AssignmentExpiresAt > now.
	jBound.AssignedWorkerID = nil
	if err := repo.UpdateJob(ctx, jBound); err != nil {
		t.Fatalf("UpdateJob stale node: %v", err)
	}
	snap, err = repo.NodeSnapshot(ctx, nodeA)
	if err != nil {
		t.Fatalf("NodeSnapshot stale node: %v", err)
	}
	if snap.ReservationsMB != 0 {
		t.Fatalf("ReservationsMB with stale AssignedNodeID (AssignedWorkerID nil) = %d, want 0", snap.ReservationsMB)
	}
	// Restore AssignedWorkerID for the remaining assertions.
	jBound.AssignedWorkerID = &w
	if err := repo.UpdateJob(ctx, jBound); err != nil {
		t.Fatalf("UpdateJob restore: %v", err)
	}

	// 2. Two MaxRequirementMemoryMB active attempts (PENDING + RUNNING) -> no int32 overflow.
	maxMB := int64(domain.MaxRequirementMemoryMB)
	leaseExp := now.Add(time.Minute)
	for _, id := range []string{"a_max_1", "a_max_2"} {
		st := domain.AttemptRunning
		if id == "a_max_2" {
			st = domain.AttemptPending
		}
		if err := repo.CreateAttempt(ctx, &domain.Attempt{
			ID:             id,
			JobID:          "j_bound",
			AttemptNo:      1,
			WorkerID:       "w1",
			State:          st,
			StartedAt:      now,
			LeaseExpiresAt: &leaseExp,
			NodeID:         &n,
			DemandMemoryMB: &maxMB,
		}); err != nil {
			t.Fatalf("CreateAttempt %s: %v", id, err)
		}
	}
	// DECLINED and LOST attempts must not count.
	decl := domain.DeclineMemory
	for _, pair := range []struct {
		id string
		st domain.AttemptState
		dr *domain.DeclineReason
	}{
		{"a_decl", domain.AttemptDeclined, &decl},
		{"a_lost", domain.AttemptLost, nil},
	} {
		if err := repo.CreateAttempt(ctx, &domain.Attempt{
			ID:             pair.id,
			JobID:          "j_bound",
			AttemptNo:      1,
			WorkerID:       "w1",
			State:          pair.st,
			StartedAt:      now,
			LeaseExpiresAt: &leaseExp,
			NodeID:         &n,
			DemandMemoryMB: &maxMB,
			DeclineReason:  pair.dr,
		}); err != nil {
			t.Fatalf("CreateAttempt %s: %v", pair.id, err)
		}
	}

	snap, err = repo.NodeSnapshot(ctx, nodeA)
	if err != nil {
		t.Fatalf("NodeSnapshot maxMB: %v", err)
	}
	if len(snap.Active) != 2 {
		t.Fatalf("len(Active) = %d, want 2", len(snap.Active))
	}
	if want := 2*maxMB + 256; snap.ReservedMB() != want {
		t.Fatalf("ReservedMB = %d, want %d", snap.ReservedMB(), want)
	}
}
