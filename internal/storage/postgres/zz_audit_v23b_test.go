package postgres_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestAuditV23b_OldCoordinatorStaleAssignedNodeIDAndUnsnapshottedAttempt verifies ADR-0023
// Section 9.3 by hand-written SQL:
//  1. A job with req_memory_mb and a stale assigned_node_id (assigned_worker_id NULL, left by an old
//     coordinator's claim) contributes 0 to reserved(node) and recent(node).
//  2. An unsnapshotted RUNNING attempt (node_id NULL, demand_memory_mb NULL) contributes 0.
//  3. A live reservation (assigned_worker_id set, assignment_expires_at > now) contributes req_memory_mb.
func TestAuditV23b_OldCoordinatorStaleAssignedNodeIDAndUnsnapshottedAttempt(t *testing.T) {
	ah, pool, repo := newPostgresAssignmentHarnessWithRepo(t)
	ctx := context.Background()

	nodeA := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	memBytes := int64(8192) * domain.MiB
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: nodeA, ContractVersion: 1, DisplayName: "n",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: &memBytes},
	}, domain.HardwareChangePolicy{MaxChanges: 10, Window: time.Minute}, 10*time.Second); err != nil {
		t.Fatalf("RegisterNode: %v", err)
	}
	if err := repo.UpsertWorker(ctx, &domain.Worker{
		ID: "w1", Version: "v1", TotalSlots: 2, Status: domain.WorkerStatusHealthy,
		SupportedTasks: []string{"echo"}, LastHeartbeatAt: ah.Now(t), NodeID: &nodeA, ChecksResources: true,
	}); err != nil {
		t.Fatalf("UpsertWorker: %v", err)
	}

	// 1. Job claimed by an old coordinator: RUNNING with stale assigned_node_id (assigned_worker_id NULL)
	// and an unsnapshotted RUNNING attempt (node_id NULL, demand_memory_mb NULL).
	if _, err := pool.Exec(ctx, `
		INSERT INTO jobs (id, task_type, payload, state, req_memory_mb, assigned_node_id, assigned_worker_id, assignment_expires_at)
		VALUES ('j_stale', 'echo', '\x00', 'RUNNING', 512, $1, NULL, NULL);`, nodeA); err != nil {
		t.Fatalf("insert j_stale: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_hash, state, lease_expires_at, node_id, demand_memory_mb)
		VALUES ('att_stale_1', 'j_stale', 1, 'w1', $1, 'RUNNING', clock_timestamp() + interval '60 seconds', NULL, NULL);`,
		domain.HashLeaseToken("tok1")); err != nil {
		t.Fatalf("insert att_stale_1: %v", err)
	}

	snap, err := repo.NodeSnapshot(ctx, nodeA)
	if err != nil {
		t.Fatalf("NodeSnapshot: %v", err)
	}
	if got := snap.ReservedMB(); got != 0 {
		t.Fatalf("ReservedMB with stale assigned_node_id and unsnapshotted attempt = %d, want 0", got)
	}
	if len(snap.Active) != 0 {
		t.Fatalf("Active = %+v, want empty", snap.Active)
	}

	// 2. A live reservation with assigned_worker_id set and assignment_expires_at > now counts.
	if _, err := pool.Exec(ctx, `
		INSERT INTO jobs (id, task_type, payload, state, req_memory_mb, assigned_node_id, assigned_worker_id, assigned_at, assignment_expires_at)
		VALUES ('j_live', 'echo', '\x00', 'QUEUED', 256, $1, 'w1', clock_timestamp(), clock_timestamp() + interval '60 seconds');`, nodeA); err != nil {
		t.Fatalf("insert j_live: %v", err)
	}
	snap, err = repo.NodeSnapshot(ctx, nodeA)
	if err != nil {
		t.Fatalf("NodeSnapshot after live reservation: %v", err)
	}
	if snap.ReservationsMB != 256 || snap.ReservedMB() != 256 {
		t.Fatalf("ReservationsMB=%d ReservedMB=%d, want 256/256", snap.ReservationsMB, snap.ReservedMB())
	}
}

// TestAuditV23b_NodeSnapshot_Int64SumAndDeclinedExcluded verifies that NodeSnapshot:
// - sums multiple MaxRequirementMemoryMB (2^31-1) attempts and reservations without int32 overflow;
// - excludes DECLINED, LOST, and terminal attempts even when node_id and demand_memory_mb are set;
// - includes PENDING attempts.
func TestAuditV23b_NodeSnapshot_Int64SumAndDeclinedExcluded(t *testing.T) {
	ah, pool, repo := newPostgresAssignmentHarnessWithRepo(t)
	ctx := context.Background()

	nodeA := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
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

	const maxMB = int64(domain.MaxRequirementMemoryMB)
	hash := domain.HashLeaseToken("tok")

	// Two RUNNING/PENDING attempts at 2^31-1 MiB each, plus two live reservations at 2^31-1 MiB each.
	for _, id := range []string{"j_att1", "j_att2"} {
		if _, err := pool.Exec(ctx, `INSERT INTO jobs (id, task_type, payload, state, req_memory_mb) VALUES ($1, 'echo', '\x00', 'RUNNING', $2)`, id, maxMB); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_hash, state, lease_expires_at, node_id, demand_memory_mb)
		VALUES ('a_run', 'j_att1', 1, 'w1', $1, 'RUNNING', clock_timestamp() + interval '60 seconds', $2, $3),
		       ('a_pend', 'j_att2', 1, 'w1', $1, 'PENDING', clock_timestamp() + interval '60 seconds', $2, $3)`,
		hash, nodeA, maxMB); err != nil {
		t.Fatalf("insert active attempts: %v", err)
	}

	// Non-active attempts (DECLINED, LOST, COMPLETED, FAILED, TIMED_OUT, CANCELLED) with node_id and demand_memory_mb set.
	if _, err := pool.Exec(ctx, `INSERT INTO jobs (id, task_type, payload, state, req_memory_mb) VALUES ('j_inactive', 'echo', '\x00', 'FAILED', 128)`); err != nil {
		t.Fatalf("insert j_inactive: %v", err)
	}
	for i, st := range []string{"DECLINED", "LOST", "COMPLETED", "FAILED", "TIMED_OUT", "CANCELLED"} {
		var reason *string
		if st == "DECLINED" {
			r := "memory"
			reason = &r
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_hash, state, lease_expires_at, node_id, demand_memory_mb, decline_reason)
			VALUES ($1, 'j_inactive', $2, 'w1', $3, $4, clock_timestamp() + interval '60 seconds', $5, 128, $6)`,
			"a_inact_"+st, i+1, hash, st, nodeA, reason); err != nil {
			t.Fatalf("insert inactive attempt %s: %v", st, err)
		}
	}

	for _, id := range []string{"j_res1", "j_res2"} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO jobs (id, task_type, payload, state, req_memory_mb, assigned_node_id, assigned_worker_id, assigned_at, assignment_expires_at)
			VALUES ($1, 'echo', '\x00', 'QUEUED', $2, $3, 'w1', clock_timestamp(), clock_timestamp() + interval '60 seconds')`,
			id, maxMB, nodeA); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}

	snap, err := repo.NodeSnapshot(ctx, nodeA)
	if err != nil {
		t.Fatalf("NodeSnapshot: %v", err)
	}
	if len(snap.Active) != 2 {
		t.Fatalf("len(Active) = %d, want 2 (RUNNING + PENDING only)", len(snap.Active))
	}
	if snap.ReservationsMB != 2*maxMB {
		t.Fatalf("ReservationsMB = %d, want %d", snap.ReservationsMB, 2*maxMB)
	}
	if got := snap.ReservedMB(); got != 4*maxMB {
		t.Fatalf("ReservedMB = %d, want %d", got, 4*maxMB)
	}
}

// TestAuditV23b_ExtraConstraintEdgeCases tests additional bad rows on schema 9.
func TestAuditV23b_ExtraConstraintEdgeCases(t *testing.T) {
	conn, _ := setupTestSchema(t)
	ctx := context.Background()

	m9, _ := migrationsUpTo(t, 9)
	if _, err := m9.Migrate(ctx, conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	mustExec(t, conn, `INSERT INTO workers (id, version, total_slots, status, supported_tasks) VALUES ('w1', 'v', 1, 'HEALTHY', ARRAY['echo'])`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state) VALUES ('j1', 'echo', '\x00', 'QUEUED')`)

	cases := []struct {
		name, sql, code, constraint string
	}{
		{
			name:       "unplaceable_episode_at set with unplaceable_since NULL",
			sql:        `INSERT INTO jobs (id, task_type, payload, state, unplaceable_episode_at) VALUES ('jb_ep', 'echo', '\x00', 'QUEUED', now())`,
			code:       "23514",
			constraint: "chk_jobs_unplaceable",
		},
		{
			name:       "req_os 33 chars rejected",
			sql:        `INSERT INTO jobs (id, task_type, payload, state, req_os) VALUES ('jb_os33', 'echo', '\x00', 'QUEUED', '` + strings.Repeat("a", 33) + `')`,
			code:       "22001",
			constraint: "character varying(32)",
		},
		{
			name:       "req_arch uppercase rejected",
			sql:        `INSERT INTO jobs (id, task_type, payload, state, req_arch) VALUES ('jb_archU', 'echo', '\x00', 'QUEUED', 'Amd64')`,
			code:       "23514",
			constraint: "chk_jobs_requirements",
		},
		{
			name:       "decline_reason memory with NULL node_id rejected",
			sql:        `INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_hash, state, lease_expires_at, decline_reason, node_id) VALUES ('ab_mem', 'j1', 1, 'w1', '` + domain.HashLeaseToken("t") + `', 'DECLINED', now(), 'memory', NULL)`,
			code:       "23514",
			constraint: "chk_attempts_decline_reason",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := conn.Exec(ctx, c.sql)
			if pgCode(err) != c.code || !strings.Contains(err.Error(), c.constraint) {
				t.Fatalf("expected SQLSTATE %s naming %s, got %v", c.code, c.constraint, err)
			}
		})
	}
}

var _ = storage.AssignParams{}
