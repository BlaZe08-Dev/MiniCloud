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
	migration000011Name   = "000011_dispatch_waiting_index.sql"
	dispatchWaitingIndex  = "idx_jobs_dispatch_waiting"
	dispatchWaitingIdxDef = "CREATE INDEX idx_jobs_dispatch_waiting ON jobs USING btree (created_at, id) WHERE ((state)::text = ANY ((ARRAY['QUEUED'::character varying, 'RETRYING'::character varying])::text[]))"
)

// TestMigration000011_UpgradeFrom000010AddsIndex applies 000011 to a database at 000010 holding jobs
// and checks that exactly one migration is applied, the stored checksums of 000001 to 000010 are
// unchanged, and pg_get_indexdef of idx_jobs_dispatch_waiting is exactly the V2-3i definition. It
// pins 000011 as the eleventh embedded migration (">= 11", so a later migration does not need this
// test changed). A re-run applies nothing.
func TestMigration000011_UpgradeFrom000010AddsIndex(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()

	m10, all := migrationsUpTo(t, 10)
	if len(all) < 11 || all[10].Name != migration000011Name {
		t.Fatalf("expected the eleventh embedded migration to be %s, got %d migrations (last %q)", migration000011Name, len(all), all[len(all)-1].Name)
	}
	if n, err := m10.Migrate(ctx, conn); err != nil || n != 10 {
		t.Fatalf("migrating to 000010: applied=%d err=%v", n, err)
	}
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state) VALUES ('j_q', 'echo', '\x00', 'QUEUED'), ('j_s', 'echo', '\x00', 'SUCCEEDED')`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state, req_memory_mb) VALUES ('j_m', 'echo', '\x00', 'QUEUED', 512)`)
	checksumsSQL := `SELECT version::text || ':' || sha256_checksum FROM schema_migrations ORDER BY version`
	before := scanStrings(t, conn, checksumsSQL)

	m11, _ := migrationsUpTo(t, 11)
	if n, err := m11.Migrate(ctx, conn); err != nil || n != 1 {
		t.Fatalf("upgrading 000010 -> 000011: applied=%d err=%v", n, err)
	}
	after := scanStrings(t, conn, checksumsSQL)
	if len(after) != 11 || strings.Join(after[:10], "|") != strings.Join(before, "|") || after[10] != "11:"+all[10].Checksum {
		t.Fatalf("checksums before %v after %v: the first ten must be unchanged and the eleventh must be %s", before, after, all[10].Checksum)
	}

	// pg_get_indexdef qualifies the table with the random test schema; strip it before comparing.
	def := scanStrings(t, conn, `SELECT replace(pg_get_indexdef(($1 || '.' || $2)::regclass), ' ON ' || $1 || '.jobs ', ' ON jobs ')`,
		schema, dispatchWaitingIndex)
	if len(def) != 1 || def[0] != dispatchWaitingIdxDef {
		t.Fatalf("pg_get_indexdef(%s) = %q, want [%q]", dispatchWaitingIndex, def, dispatchWaitingIdxDef)
	}
	var valid, ready bool
	if err := conn.QueryRow(ctx, `SELECT indisvalid, indisready FROM pg_index WHERE indexrelid = ($1 || '.' || $2)::regclass`,
		schema, dispatchWaitingIndex).Scan(&valid, &ready); err != nil || !valid || !ready {
		t.Fatalf("%s valid=%v ready=%v err=%v, want valid and ready", dispatchWaitingIndex, valid, ready, err)
	}

	if n, err := m11.Migrate(ctx, conn); err != nil || n != 0 {
		t.Fatalf("re-run after 000011: applied=%d err=%v, want 0 and nil", n, err)
	}
}

// TestMigration000011_FirstReadUsesIndex: with a few thousand finished jobs, some blocked demand jobs
// and some waiting jobs without requirements, after ANALYZE, claimScanReadSQL for fifo_pull, the
// lapse arm and the age arm plans an index scan on idx_jobs_dispatch_waiting when sequential and
// bitmap scans are off, in (created_at, id) order with no Sort. This fails when the index is missing,
// when its predicate is no longer implied by the query's state filter (a changed query or a changed
// index), or when the query's order no longer matches the index.
func TestMigration000011_FirstReadUsesIndex(t *testing.T) {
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

	// $1 tasks, $2 fifo, $3 max lapses, $4 age arm open, $5 fallback age s, $6 worker timeout s,
	// $7 to $9 memory settings, $10 B.
	cases := []struct {
		name string
		args []any
	}{
		{"fifo_pull", []any{[]string{"sleep"}, true, 3, false, 2.0, 10.0, true, 256, 10, 50}},
		{"lapse arm", []any{[]string{"sleep"}, false, 3, false, 2.0, 10.0, true, 256, 10, 50}},
		{"age arm", []any{[]string{"sleep"}, false, 3, true, 2.0, 10.0, true, 256, 10, 50}},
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
			rows, err := tx.Query(ctx, "EXPLAIN "+postgres.ClaimScanReadSQL, c.args...)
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
			p := strings.Join(plan, "\n")
			if !strings.Contains(p, "Index Scan using "+dispatchWaitingIndex+" on jobs") {
				t.Fatalf("plan does not scan %s:\n%s", dispatchWaitingIndex, p)
			}
			// The index must also give the (created_at, id) order, so LIMIT stops early without a Sort.
			if strings.Contains(p, "Sort") {
				t.Fatalf("plan sorts instead of reading %s in order:\n%s", dispatchWaitingIndex, p)
			}
		})
	}
}
