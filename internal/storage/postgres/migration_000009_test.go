package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// All tests in this file build their schema with setupTestSchema, which refuses any database whose
// name does not end in "_test" (SEC-023).

const migration000009Name = "000009_resource_placement.sql"

// TestMigration000009_FreshSchemaAndConstraints applies the first nine migrations to an empty schema
// and checks ADR-0023 Section 9.1: every new column with its type, nullability and default; every
// new CHECK and foreign key present and validated, the foreign keys ON DELETE RESTRICT to nodes; the
// four partial indexes; each CHECK rejecting its bad rows (SQLSTATE 23514 naming it) and accepting
// the edges, DECLINED included; the foreign keys rejecting an unknown node and a node delete. It pins
// 000009 as the ninth embedded migration (">= 9", so a later migration does not need this test changed).
func TestMigration000009_FreshSchemaAndConstraints(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()

	m9, all := migrationsUpTo(t, 9)
	if len(all) < 9 || all[8].Name != migration000009Name {
		t.Fatalf("expected the ninth embedded migration to be %s, got %d migrations (last %q)", migration000009Name, len(all), all[len(all)-1].Name)
	}
	if n, err := m9.Migrate(ctx, conn); err != nil || n != 9 {
		t.Fatalf("Migrate: applied=%d err=%v", n, err)
	}

	cols := scanStrings(t, conn, `
		SELECT table_name || '.' || column_name || ':' || data_type || ':' || COALESCE(character_maximum_length::text, '') || ':' ||
		       is_nullable || ':' || COALESCE(column_default, '')
		FROM information_schema.columns
		WHERE table_schema = $1 AND (
		    (table_name = 'jobs' AND column_name IN ('req_memory_mb', 'req_os', 'req_arch', 'assigned_node_id', 'unplaceable_since',
		        'unplaceable_reason', 'unplaceable_detail', 'unplaceable_episode_at', 'waiting_since'))
		 OR (table_name = 'attempts' AND column_name IN ('node_id', 'demand_memory_mb', 'decline_reason'))
		 OR (table_name = 'workers' AND column_name = 'checks_resources'))
		ORDER BY 1`, schema)
	want := []string{
		"attempts.decline_reason:character varying:16:YES:",
		"attempts.demand_memory_mb:integer::YES:",
		"attempts.node_id:text::YES:",
		"jobs.assigned_node_id:text::YES:",
		"jobs.req_arch:character varying:32:YES:",
		"jobs.req_memory_mb:integer::YES:",
		"jobs.req_os:character varying:32:YES:",
		"jobs.unplaceable_detail:character varying:256:YES:",
		"jobs.unplaceable_episode_at:timestamp with time zone::YES:",
		"jobs.unplaceable_reason:character varying:16:YES:",
		"jobs.unplaceable_since:timestamp with time zone::YES:",
		"jobs.waiting_since:timestamp with time zone::YES:",
		"workers.checks_resources:boolean::NO:false",
	}
	if strings.Join(cols, "\n") != strings.Join(want, "\n") {
		t.Fatalf("columns:\n%s\nwant:\n%s", strings.Join(cols, "\n"), strings.Join(want, "\n"))
	}

	cons := scanStrings(t, conn, `
		SELECT conname || ':' || contype::text || ':' || convalidated::text || ':' || COALESCE(NULLIF(confrelid, 0)::regclass::text, '-') || ':' || confdeltype::text
		FROM pg_constraint
		WHERE connamespace = $1::regnamespace AND conname IN ('chk_jobs_requirements', 'chk_jobs_unplaceable', 'fk_jobs_assigned_node',
		    'chk_attempts_demand', 'chk_attempts_decline_reason', 'fk_attempts_node', 'chk_attempts_state')
		ORDER BY 1`, schema)
	wantCons := []string{
		"chk_attempts_decline_reason:c:true:-: ",
		"chk_attempts_demand:c:true:-: ",
		"chk_attempts_state:c:true:-: ",
		"chk_jobs_requirements:c:true:-: ",
		"chk_jobs_unplaceable:c:true:-: ",
		"fk_attempts_node:f:true:nodes:r",
		"fk_jobs_assigned_node:f:true:nodes:r",
	}
	if strings.Join(cons, "|") != strings.Join(wantCons, "|") {
		t.Fatalf("constraints:\n%s\nwant:\n%s", strings.Join(cons, "\n"), strings.Join(wantCons, "\n"))
	}

	idx := scanStrings(t, conn, `
		SELECT indexname || ' ' || regexp_replace(indexdef, '^.* USING ', '')
		FROM pg_indexes WHERE schemaname = $1 AND indexname IN ('idx_attempts_node_active', 'idx_jobs_assigned_node',
		    'idx_attempts_declined', 'idx_jobs_waiting_requirements') ORDER BY 1`, schema)
	wantIdx := []string{
		"idx_attempts_declined btree (job_id, finished_at) WHERE ((state)::text = 'DECLINED'::text)",
		"idx_attempts_node_active btree (node_id, started_at) WHERE ((node_id IS NOT NULL) AND ((state)::text = ANY ((ARRAY['PENDING'::character varying, 'RUNNING'::character varying])::text[])))",
		"idx_jobs_assigned_node btree (assigned_node_id) WHERE (assigned_node_id IS NOT NULL)",
		"idx_jobs_waiting_requirements btree (created_at, id) WHERE (((state)::text = ANY ((ARRAY['QUEUED'::character varying, 'RETRYING'::character varying])::text[])) AND ((req_memory_mb IS NOT NULL) OR (req_os IS NOT NULL) OR (req_arch IS NOT NULL)))",
	}
	if strings.Join(idx, "\n") != strings.Join(wantIdx, "\n") {
		t.Fatalf("indexes:\n%s\nwant:\n%s", strings.Join(idx, "\n"), strings.Join(wantIdx, "\n"))
	}

	const node = "3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23"
	const other = "4f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23" // never inserted
	mustExec(t, conn, `INSERT INTO nodes (id) VALUES ('`+node+`')`)
	mustExec(t, conn, `INSERT INTO workers (id, version, total_slots, status, supported_tasks) VALUES ('w1', 'v', 1, 'HEALTHY', ARRAY['echo'])`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state) VALUES ('j1', 'echo', '\x00', 'QUEUED')`)
	hash := domain.HashLeaseToken("t")
	job := func(id, cols, vals string) string {
		return fmt.Sprintf(`INSERT INTO jobs (id, task_type, payload, state, %s) VALUES ('%s', 'echo', '\x00', 'QUEUED', %s)`, cols, id, vals)
	}
	no := 0
	att := func(state, cols, vals string) string {
		no++
		return fmt.Sprintf(`INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_hash, state, lease_expires_at, %s)
			VALUES ('a%d', 'j1', %d, 'w1', '%s', '%s', now(), %s)`, cols, no, no, hash, state, vals)
	}
	const unpl = "unplaceable_since, unplaceable_reason, unplaceable_detail, unplaceable_episode_at"
	cases := []struct {
		name, sql, code, constraint string
	}{
		{"memory 0", job("jb1", "req_memory_mb", "0"), "23514", "chk_jobs_requirements"},
		{"memory -1", job("jb2", "req_memory_mb", "-1"), "23514", "chk_jobs_requirements"},
		{"os upper case", job("jb3", "req_os", "'Linux'"), "23514", "chk_jobs_requirements"},
		{"os empty", job("jb4", "req_os", "''"), "23514", "chk_jobs_requirements"},
		{"arch with a dash", job("jb5", "req_arch", "'x86-64'"), "23514", "chk_jobs_requirements"},
		{"requirements at the edges accepted", job("jg1", "req_memory_mb, req_os, req_arch", "2147483647, 'linux', '"+strings.Repeat("a", 32)+"'"), "", ""},
		{"memory 1 accepted", job("jg2", "req_memory_mb", "1"), "", ""},
		{"unplaceable since only", job("jb6", "unplaceable_since", "now()"), "23514", "chk_jobs_unplaceable"},
		{"unplaceable reason without detail", job("jb7", "unplaceable_since, unplaceable_reason", "now(), 'memory'"), "23514", "chk_jobs_unplaceable"},
		{"unplaceable detail only", job("jb8", "unplaceable_detail", "'x'"), "23514", "chk_jobs_unplaceable"},
		{"episode without the mark", job("jb9", "unplaceable_episode_at", "now()"), "23514", "chk_jobs_unplaceable"},
		{"unknown unplaceable reason", job("jb10", unpl, "now(), 'cpu', 'x', NULL"), "23514", "chk_jobs_unplaceable"},
		{"unplaceable set accepted", job("jg3", unpl, "now(), 'not_admitted', 'x', now()"), "", ""},
		{"unplaceable set without episode accepted", job("jg4", unpl, "now(), 'no_node', '', NULL"), "", ""},
		{"waiting_since alone accepted", job("jg5", "waiting_since", "now()"), "", ""},
		{"assigned node unknown", job("jb11", "assigned_node_id", "'"+other+"'"), "23503", "fk_jobs_assigned_node"},
		{"assigned node known accepted", job("jg6", "assigned_node_id", "'"+node+"'"), "", ""},
		{"demand 0", att("FAILED", "demand_memory_mb", "0"), "23514", "chk_attempts_demand"},
		{"decline reason without DECLINED", att("FAILED", "decline_reason", "'probe_unknown'"), "23514", "chk_attempts_decline_reason"},
		{"DECLINED without a reason", att("DECLINED", "decline_reason", "NULL"), "23514", "chk_attempts_decline_reason"},
		{"memory decline without node", att("DECLINED", "decline_reason", "'memory'"), "23514", "chk_attempts_decline_reason"},
		{"unknown decline reason", att("DECLINED", "node_id, decline_reason", "'"+node+"', 'cpu'"), "23514", "chk_attempts_decline_reason"},
		{"unknown attempt state", att("PAUSED", "node_id", "NULL"), "23514", "chk_attempts_state"},
		{"attempt node unknown", att("FAILED", "node_id", "'"+other+"'"), "23503", "fk_attempts_node"},
		{"DECLINED probe_unknown without node accepted", att("DECLINED", "decline_reason", "'probe_unknown'"), "", ""},
		{"DECLINED memory with node accepted", att("DECLINED", "node_id, decline_reason, demand_memory_mb", "'"+node+"', 'memory', 1"), "", ""},
		{"RUNNING snapshot accepted", att("RUNNING", "node_id, demand_memory_mb", "'"+node+"', 2147483647"), "", ""},
		{"node delete restricted", `DELETE FROM nodes WHERE id = '` + node + `'`, "23503", "fk_"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := conn.Exec(ctx, c.sql)
			if c.code == "" {
				if err != nil {
					t.Fatalf("expected the statement to succeed, got %v\n%s", err, c.sql)
				}
				return
			}
			if pgCode(err) != c.code || !strings.Contains(err.Error(), c.constraint) {
				t.Fatalf("expected SQLSTATE %s naming %s, got %v\n%s", c.code, c.constraint, err, c.sql)
			}
		})
	}
	var checks bool
	mustExec(t, conn, `INSERT INTO workers (id, version, total_slots, status, supported_tasks) VALUES ('w_default', 'v', 1, 'HEALTHY', ARRAY['echo'])`)
	if err := conn.QueryRow(ctx, `SELECT checks_resources FROM workers WHERE id = 'w_default'`).Scan(&checks); err != nil || checks {
		t.Fatalf("checks_resources default = %v (err %v), want false", checks, err)
	}
}

// TestMigration000009_UpgradeFromPopulated000008 applies 000009 to a database at 000008 that holds
// jobs in several states (one with a reservation), attempts in every 000001 state, workers with and
// without a node, and node rows. Every VALIDATE passes, every existing value is unchanged, every new
// column is NULL (workers.checks_resources false), and the stored checksums of 000001 to 000008 are
// unchanged. A re-run applies nothing.
func TestMigration000009_UpgradeFromPopulated000008(t *testing.T) {
	conn, _ := setupTestSchema(t)
	ctx := context.Background()

	m8, all := migrationsUpTo(t, 8)
	if n, err := m8.Migrate(ctx, conn); err != nil || n != 8 {
		t.Fatalf("migrating to 000008: applied=%d err=%v", n, err)
	}
	const node = "3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23"
	mustExec(t, conn, `INSERT INTO nodes (id, display_name) VALUES ('`+node+`', 'a')`)
	mustExec(t, conn, `INSERT INTO node_hardware (node_id, version, contract_version, os, arch, memory_total_bytes, content_hash)
		VALUES ('`+node+`', 1, 1, 'linux', 'amd64', 8589934592, repeat('a', 64))`)
	mustExec(t, conn, `INSERT INTO workers (id, version, total_slots, status, supported_tasks, node_id, executes_concurrently)
		VALUES ('w_node', 'v1', 4, 'HEALTHY', ARRAY['echo'], '`+node+`', true), ('w_legacy', 'v0', 1, 'UNHEALTHY', ARRAY['echo'], NULL, false)`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state) VALUES
		('j_q', 'echo', '\x00', 'QUEUED'), ('j_r', 'echo', '\x00', 'RUNNING'), ('j_f', 'echo', '\x00', 'FAILED'), ('j_c', 'echo', '\x00', 'CANCELLED')`)
	mustExec(t, conn, `UPDATE jobs SET assigned_worker_id = 'w_node', assigned_at = now(), assignment_expires_at = now() + interval '5 seconds' WHERE id = 'j_q'`)
	hash := domain.HashLeaseToken("t")
	for i, st := range []string{"PENDING", "COMPLETED", "FAILED", "TIMED_OUT", "CANCELLED", "LOST", "RUNNING"} {
		job := "j_f"
		if st == "RUNNING" || st == "PENDING" {
			job = map[string]string{"RUNNING": "j_r", "PENDING": "j_c"}[st]
		}
		mustExec(t, conn, `INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_hash, state, lease_expires_at)
			VALUES ($1, $2, $3, 'w_node', $4, $5, now())`, fmt.Sprintf("a%d", i), job, i+1, hash, st)
	}

	const snapshotSQL = `
		SELECT 'job ' || id || '|' || state || '|' || COALESCE(assigned_worker_id, '-') || '|' || created_at::text FROM jobs
		UNION ALL SELECT 'attempt ' || id || '|' || job_id || '|' || state || '|' || worker_id || '|' || started_at::text FROM attempts
		UNION ALL SELECT 'worker ' || id || '|' || status || '|' || COALESCE(node_id, '-') || '|' || executes_concurrently::text FROM workers
		UNION ALL SELECT 'node ' || id || '|' || display_name FROM nodes
		ORDER BY 1`
	before := scanStrings(t, conn, snapshotSQL)
	checksumsSQL := `SELECT version::text || ':' || sha256_checksum FROM schema_migrations ORDER BY version`
	checksumsBefore := scanStrings(t, conn, checksumsSQL)

	if len(all) < 9 || all[8].Name != migration000009Name {
		t.Fatalf("expected %s as the ninth migration, got %d migrations", migration000009Name, len(all))
	}
	m9, _ := migrationsUpTo(t, 9)
	n, err := m9.Migrate(ctx, conn)
	if errors.Is(err, postgres.ErrChecksumMismatch) {
		t.Fatalf("upgrade 000008 -> 000009 reported a checksum mismatch: %v", err)
	}
	if err != nil || n != 1 {
		t.Fatalf("upgrading 000008 -> 000009: applied=%d err=%v", n, err)
	}

	checksumsAfter := scanStrings(t, conn, checksumsSQL)
	if len(checksumsAfter) != 9 || strings.Join(checksumsAfter[:8], "|") != strings.Join(checksumsBefore, "|") {
		t.Fatalf("checksums before %v after %v: the first eight must be unchanged", checksumsBefore, checksumsAfter)
	}
	if want := fmt.Sprintf("9:%s", all[8].Checksum); checksumsAfter[8] != want {
		t.Errorf("stored checksum of migration 9 = %s, want %s", checksumsAfter[8], want)
	}
	if after := scanStrings(t, conn, snapshotSQL); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Fatalf("existing values changed by the upgrade:\nbefore %v\nafter  %v", before, after)
	}
	var setJobs, setAttempts, checking int
	if err := conn.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM jobs WHERE req_memory_mb IS NOT NULL OR req_os IS NOT NULL OR req_arch IS NOT NULL OR assigned_node_id IS NOT NULL
		    OR unplaceable_since IS NOT NULL OR unplaceable_reason IS NOT NULL OR unplaceable_detail IS NOT NULL
		    OR unplaceable_episode_at IS NOT NULL OR waiting_since IS NOT NULL),
		(SELECT count(*) FROM attempts WHERE node_id IS NOT NULL OR demand_memory_mb IS NOT NULL OR decline_reason IS NOT NULL),
		(SELECT count(*) FROM workers WHERE checks_resources)`).Scan(&setJobs, &setAttempts, &checking); err != nil {
		t.Fatalf("reading new columns: %v", err)
	}
	if setJobs != 0 || setAttempts != 0 || checking != 0 {
		t.Fatalf("new columns set on existing rows: jobs %d attempts %d workers checking %d, want 0", setJobs, setAttempts, checking)
	}
	var notValid int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_constraint WHERE connamespace = current_schema()::regnamespace AND NOT convalidated`).Scan(&notValid); err != nil || notValid != 0 {
		t.Fatalf("%d constraints left NOT VALID after the upgrade (err %v)", notValid, err)
	}

	if n, err := m9.Migrate(ctx, conn); err != nil || n != 0 {
		t.Fatalf("re-run after 000009: applied=%d err=%v, want 0 and nil", n, err)
	}
}
