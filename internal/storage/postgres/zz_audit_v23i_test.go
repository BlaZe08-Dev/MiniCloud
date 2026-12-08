package postgres_test

import (
	"context"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// TestAudit_V23i_PlannerUsesIndexWithoutHints verifies that with realistic skew (5,000 finished
// jobs, 1,000 blocked demand jobs, 20 zero-demand jobs), the default PostgreSQL planner (without
// enable_seqscan=off or enable_bitmapscan=off) chooses idx_jobs_dispatch_waiting in (created_at, id)
// order with no Sort for claimScanReadSQL across fifo_pull, lapse arm, and age arm.
func TestAudit_V23i_PlannerUsesIndexWithoutHints(t *testing.T) {
	conn, _ := setupTestSchema(t)
	ctx := context.Background()
	if _, err := postgres.NewMigrator().Migrate(ctx, conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, created_at)
		SELECT 'f' || g, 'sleep', '\x00', (ARRAY['SUCCEEDED', 'FAILED', 'CANCELLED'])[1 + g % 3], now() - interval '1 day' + g * interval '1 ms'
		FROM generate_series(1, 5000) g`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, req_memory_mb, created_at)
		SELECT 'm' || g, 'sleep', '\x00', 'QUEUED', 512, now() - interval '1 hour' + g * interval '1 ms' FROM generate_series(1, 1000) g`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, created_at)
		SELECT 'z' || g, 'sleep', '\x00', (ARRAY['QUEUED', 'RETRYING'])[1 + g % 2], now() - interval '30 minutes' + g * interval '1 ms'
		FROM generate_series(1, 20) g`)
	mustExec(t, conn, `ANALYZE jobs`)

	cases := []struct {
		name           string
		requireOrdered bool
		args           []any
	}{
		{"fifo_pull", true, []any{[]string{"sleep"}, true, 3, false, 2.0, 10.0, true, 256, 10, 50}},
		{"lapse_arm", false, []any{[]string{"sleep"}, false, 3, false, 2.0, 10.0, true, 256, 10, 50}},
		{"age_arm", false, []any{[]string{"sleep"}, false, 3, true, 2.0, 10.0, true, 256, 10, 50}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows, err := conn.Query(ctx, "EXPLAIN "+postgres.ClaimScanReadSQL, c.args...)
			if err != nil {
				t.Fatalf("EXPLAIN: %v", err)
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
			p := strings.Join(plan, "\n")
			if !strings.Contains(p, dispatchWaitingIndex) {
				t.Fatalf("default planner did not use %s:\n%s", dispatchWaitingIndex, p)
			}
			if strings.Contains(p, "idx_jobs_created_at") || strings.Contains(p, "Seq Scan on jobs") {
				t.Fatalf("default planner fell back to full-history scan:\n%s", p)
			}
			if c.requireOrdered {
				if !strings.Contains(p, "Index Scan using "+dispatchWaitingIndex+" on jobs") {
					t.Fatalf("default planner did not ordered-scan %s:\n%s", dispatchWaitingIndex, p)
				}
				if strings.Contains(p, "Sort") {
					t.Fatalf("default planner sorts instead of reading %s in order:\n%s", dispatchWaitingIndex, p)
				}
			}
		})
	}
}

// TestAudit_V23i_SkewedDistributionReturnsFIFO verifies that when future-RETRYING jobs and
// other-task-type QUEUED jobs sit ahead of claimable QUEUED jobs, claimScanReadSQL still
// returns the claimable jobs in (created_at, id) FIFO order.
func TestAudit_V23i_SkewedDistributionReturnsFIFO(t *testing.T) {
	conn, _ := setupTestSchema(t)
	ctx := context.Background()
	if _, err := postgres.NewMigrator().Migrate(ctx, conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, created_at)
		SELECT 'f' || g, 'sleep', '\x00', 'SUCCEEDED', now() - interval '1 day' + g * interval '1 ms'
		FROM generate_series(1, 500) g`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, created_at, not_before)
		SELECT 'r' || g, 'sleep', '\x00', 'RETRYING', now() - interval '2 hours' + g * interval '1 ms', now() + interval '1 hour'
		FROM generate_series(1, 50) g`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, created_at)
		SELECT 'o' || g, 'other', '\x00', 'QUEUED', now() - interval '90 minutes' + g * interval '1 ms'
		FROM generate_series(1, 50) g`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, created_at) VALUES
		('q_1', 'sleep', '\x00', 'QUEUED', now() - interval '30 minutes'),
		('q_2', 'sleep', '\x00', 'QUEUED', now() - interval '20 minutes'),
		('q_3', 'sleep', '\x00', 'QUEUED', now() - interval '10 minutes')`)
	mustExec(t, conn, `ANALYZE jobs`)

	rows, err := conn.Query(ctx, postgres.ClaimScanReadSQL, []string{"sleep"}, true, 3, false, 2.0, 10.0, true, 256, 10, 50)
	if err != nil {
		t.Fatalf("ClaimScanReadSQL: %v", err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id string
		var rm *int64
		var ros, rarch *string
		if err := rows.Scan(&id, &rm, &ros, &rarch); err != nil {
			t.Fatal(err)
		}
		got = append(got, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := "q_1,q_2,q_3"
	if strings.Join(got, ",") != want {
		t.Fatalf("ClaimScanReadSQL got %v, want [%s]", got, want)
	}
}

// TestAudit_V23i_DropIndexRollbackKeepsQueriesValid verifies that dropping idx_jobs_dispatch_waiting
// on schema 11 leaves claimScanReadSQL functional across fifo_pull, lapse arm, and age arm.
func TestAudit_V23i_DropIndexRollbackKeepsQueriesValid(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()
	if _, err := postgres.NewMigrator().Migrate(ctx, conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	mustExec(t, conn, `DROP INDEX `+schema+`.`+dispatchWaitingIndex)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, assignment_lapses, created_at) VALUES
		('q_fifo', 'sleep', '\x00', 'QUEUED', 3, now() - interval '5 minutes')`)

	for _, arm := range []struct {
		name string
		args []any
	}{
		{"fifo_pull", []any{[]string{"sleep"}, true, 3, false, 2.0, 10.0, true, 256, 10, 50}},
		{"lapse_arm", []any{[]string{"sleep"}, false, 3, false, 2.0, 10.0, true, 256, 10, 50}},
		{"age_arm", []any{[]string{"sleep"}, false, 3, true, 2.0, 10.0, true, 256, 10, 50}},
	} {
		t.Run(arm.name, func(t *testing.T) {
			rows, err := conn.Query(ctx, postgres.ClaimScanReadSQL, arm.args...)
			if err != nil {
				t.Fatalf("ClaimScanReadSQL without index: %v", err)
			}
			defer rows.Close()
			if !rows.Next() {
				t.Fatalf("ClaimScanReadSQL returned 0 rows, want q_fifo")
			}
			var id string
			var rm *int64
			var ros, rarch *string
			if err := rows.Scan(&id, &rm, &ros, &rarch); err != nil {
				t.Fatal(err)
			}
			if id != "q_fifo" {
				t.Fatalf("ClaimScanReadSQL got %q, want q_fifo", id)
			}
		})
	}
}
