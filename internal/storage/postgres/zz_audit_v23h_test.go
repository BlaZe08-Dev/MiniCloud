package postgres_test

import (
	"context"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// TestAudit_V23h_PlannerUsesIndexWithoutHints verifies that with realistic skew (5,000 finished
// jobs, 200 blocked demand jobs, 20 zero-demand jobs), the PostgreSQL planner chooses
// idx_jobs_dispatch_no_req for both V2-3g second reads without enable_seqscan=off.
func TestAudit_V23h_PlannerUsesIndexWithoutHints(t *testing.T) {
	conn, _ := setupTestSchema(t)
	ctx := context.Background()
	if _, err := postgres.NewMigrator().Migrate(ctx, conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, created_at)
		SELECT 'f' || g, 'sleep', '\x00', (ARRAY['SUCCEEDED', 'FAILED', 'CANCELLED'])[1 + g % 3], now() - interval '1 day' + g * interval '1 ms'
		FROM generate_series(1, 5000) g`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, req_memory_mb, created_at)
		SELECT 'm' || g, 'sleep', '\x00', 'QUEUED', 512, now() - interval '1 hour' + g * interval '1 ms' FROM generate_series(1, 200) g`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, created_at)
		SELECT 'z' || g, 'sleep', '\x00', (ARRAY['QUEUED', 'RETRYING'])[1 + g % 2], now() - interval '30 minutes' + g * interval '1 ms'
		FROM generate_series(1, 20) g`)
	mustExec(t, conn, `ANALYZE jobs`)

	cases := []struct {
		name, sql string
		args      []any
	}{
		{"passBackfillSQL", postgres.PassBackfillSQL, []any{"sleep", 3, 50}},
		{"claimScanBackfillSQL_fifo_pull", postgres.ClaimScanBackfillSQL, []any{[]string{"sleep"}, true, 3, false, 2.0, 50}},
		{"claimScanBackfillSQL_fallback", postgres.ClaimScanBackfillSQL, []any{[]string{"sleep"}, false, 3, true, 2.0, 50}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows, err := conn.Query(ctx, "EXPLAIN "+c.sql, c.args...)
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
			if p := strings.Join(plan, "\n"); !strings.Contains(p, "idx_jobs_dispatch_no_req") {
				t.Fatalf("default planner did not use %s:\n%s", dispatchNoReqIndex, p)
			}
		})
	}
}

// TestAudit_V23h_IndexDefinitionAndPgGetIndexdef checks pg_get_indexdef on the migrated schema.
func TestAudit_V23h_IndexDefinitionAndPgGetIndexdef(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()
	if _, err := postgres.NewMigrator().Migrate(ctx, conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var def string
	if err := conn.QueryRow(ctx, `SELECT pg_get_indexdef(($1 || '.' || $2)::regclass)`, schema, dispatchNoReqIndex).Scan(&def); err != nil {
		t.Fatalf("pg_get_indexdef: %v", err)
	}
	t.Logf("pg_get_indexdef: %s", def)
	for _, want := range []string{
		"CREATE INDEX " + dispatchNoReqIndex,
		"USING btree (created_at, id)",
		"'QUEUED'",
		"'RETRYING'",
		"req_memory_mb IS NULL",
		"req_os IS NULL",
		"req_arch IS NULL",
	} {
		if !strings.Contains(def, want) {
			t.Fatalf("pg_get_indexdef %q missing %q", def, want)
		}
	}
}

// TestAudit_V23h_DropIndexRollbackKeepsQueriesValid verifies that dropping idx_jobs_dispatch_no_req
// on schema 10 leaves both V2-3g second reads functional and returning the expected zero-demand job.
func TestAudit_V23h_DropIndexRollbackKeepsQueriesValid(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()
	if _, err := postgres.NewMigrator().Migrate(ctx, conn); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	mustExec(t, conn, `DROP INDEX `+schema+`.`+dispatchNoReqIndex)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, req_memory_mb) VALUES ('blocked_1', 'sleep', '\x00', 'QUEUED', 512)`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state) VALUES ('zero_1', 'sleep', '\x00', 'QUEUED')`)

	pRows, err := conn.Query(ctx, postgres.PassBackfillSQL, "sleep", 3, 50)
	if err != nil {
		t.Fatalf("PassBackfillSQL without index: %v", err)
	}
	defer pRows.Close()
	if !pRows.Next() {
		t.Fatalf("PassBackfillSQL returned 0 rows, want zero_1")
	}
	pVals, err := pRows.Values()
	if err != nil || len(pVals) == 0 {
		t.Fatalf("pRows.Values: vals=%v err=%v", pVals, err)
	}
	if passID, _ := pVals[0].(string); passID != "zero_1" {
		t.Fatalf("PassBackfillSQL got %q, want zero_1", passID)
	}
	pRows.Close()

	rows, err := conn.Query(ctx, postgres.ClaimScanBackfillSQL, []string{"sleep"}, true, 3, false, 2.0, 50)
	if err != nil {
		t.Fatalf("ClaimScanBackfillSQL without index: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("ClaimScanBackfillSQL returned 0 rows, want zero_1")
	}
	var scanID string
	vals, err := rows.Values()
	if err != nil || len(vals) == 0 {
		t.Fatalf("rows.Values: vals=%v err=%v", vals, err)
	}
	scanID, _ = vals[0].(string)
	if scanID != "zero_1" {
		t.Fatalf("ClaimScanBackfillSQL got %q, want zero_1", scanID)
	}
}
