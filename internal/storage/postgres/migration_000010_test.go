package postgres_test

import (
	"context"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// All tests in this file build their schema with setupTestSchema, which refuses any database whose
// name does not end in "_test" (SEC-023).

const (
	migration000010Name = "000010_dispatch_no_req_index.sql"
	dispatchNoReqIndex  = "idx_jobs_dispatch_no_req"
)

// TestMigration000010_UpgradeFrom000009AddsIndex applies 000010 to a database at 000009 holding jobs
// and checks that exactly one migration is applied, the stored checksums of 000001 to 000009 are
// unchanged, and idx_jobs_dispatch_no_req has exactly the V2-3h definition (columns, order and
// predicate as PostgreSQL stores them). It pins 000010 as the tenth embedded migration (">= 10", so
// a later migration does not need this test changed). A re-run applies nothing.
func TestMigration000010_UpgradeFrom000009AddsIndex(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()

	m9, all := migrationsUpTo(t, 9)
	if len(all) < 10 || all[9].Name != migration000010Name {
		t.Fatalf("expected the tenth embedded migration to be %s, got %d migrations (last %q)", migration000010Name, len(all), all[len(all)-1].Name)
	}
	if n, err := m9.Migrate(ctx, conn); err != nil || n != 9 {
		t.Fatalf("migrating to 000009: applied=%d err=%v", n, err)
	}
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state) VALUES ('j_q', 'echo', '\x00', 'QUEUED'), ('j_s', 'echo', '\x00', 'SUCCEEDED')`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, req_memory_mb) VALUES ('j_m', 'echo', '\x00', 'QUEUED', 512)`)
	checksumsSQL := `SELECT version::text || ':' || sha256_checksum FROM schema_migrations ORDER BY version`
	before := scanStrings(t, conn, checksumsSQL)

	m10, _ := migrationsUpTo(t, 10)
	if n, err := m10.Migrate(ctx, conn); err != nil || n != 1 {
		t.Fatalf("upgrading 000009 -> 000010: applied=%d err=%v", n, err)
	}
	after := scanStrings(t, conn, checksumsSQL)
	if len(after) != 10 || strings.Join(after[:9], "|") != strings.Join(before, "|") || after[9] != "10:"+all[9].Checksum {
		t.Fatalf("checksums before %v after %v: the first nine must be unchanged and the tenth must be %s", before, after, all[9].Checksum)
	}

	idx := scanStrings(t, conn, `SELECT regexp_replace(indexdef, '^.* USING ', '') FROM pg_indexes
		WHERE schemaname = $1 AND tablename = 'jobs' AND indexname = $2`, schema, dispatchNoReqIndex)
	const want = "btree (created_at, id) WHERE (((state)::text = ANY ((ARRAY['QUEUED'::character varying, 'RETRYING'::character varying])::text[])) AND (req_memory_mb IS NULL) AND (req_os IS NULL) AND (req_arch IS NULL))"
	if len(idx) != 1 || idx[0] != want {
		t.Fatalf("%s definition = %q, want [%q]", dispatchNoReqIndex, idx, want)
	}
	var valid, ready bool
	if err := conn.QueryRow(ctx, `SELECT indisvalid, indisready FROM pg_index WHERE indexrelid = ($1 || '.' || $2)::regclass`,
		schema, dispatchNoReqIndex).Scan(&valid, &ready); err != nil || !valid || !ready {
		t.Fatalf("%s valid=%v ready=%v err=%v, want valid and ready", dispatchNoReqIndex, valid, ready, err)
	}

	if n, err := m10.Migrate(ctx, conn); err != nil || n != 0 {
		t.Fatalf("re-run after 000010: applied=%d err=%v, want 0 and nil", n, err)
	}
}

// TestMigration000010_SecondReadsUseIndex: with a few thousand finished jobs, some blocked demand jobs
// and some waiting jobs without requirements, after ANALYZE, both V2-3g second reads (passBackfillSQL,
// and claimScanBackfillSQL for fifo_pull and for the fallback arms) with the V2-3g test parameters
// plan an index scan on idx_jobs_dispatch_no_req when sequential and bitmap scans are off. This fails
// when the index is missing or when its predicate is no longer implied by a query's filters (a
// changed query or a changed index), because the planner then cannot pick it at all.
func TestMigration000010_SecondReadsUseIndex(t *testing.T) {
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
		{"claimScanBackfillSQL fifo_pull", postgres.ClaimScanBackfillSQL, []any{[]string{"sleep"}, true, 3, false, 2.0, 50}},
		{"claimScanBackfillSQL fallback arms", postgres.ClaimScanBackfillSQL, []any{[]string{"sleep"}, false, 3, true, 2.0, 50}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tx, err := conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off; SET LOCAL enable_bitmapscan = off`); err != nil {
				t.Fatal(err)
			}
			rows, err := tx.Query(ctx, "EXPLAIN "+c.sql, c.args...)
			if err != nil {
				t.Fatalf("EXPLAIN: %v", err)
			}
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
			if p := strings.Join(plan, "\n"); !strings.Contains(p, "Index Scan using "+dispatchNoReqIndex+" on jobs") {
				t.Fatalf("plan does not scan %s:\n%s", dispatchNoReqIndex, p)
			}
		})
	}
}
