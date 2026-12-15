package postgres_test

import (
	"context"
	"strings"
	"testing"
)

const migration000017Name = "000017_audit_events.sql"

// TestMigration000017_UpgradeFrom16AddsAuditEvents applies 000017 to a database at 000016 (main after
// V3-2e: open-jobs index applied, no audit table) that holds a job event and checks: exactly one migration applied, earlier checksums unchanged, audit_events with the
// ADR-0025 Section 9.2 columns, the (at) index, the defaults, job_events unchanged (the actor is a
// details key), and a re-run applying nothing. It pins 000017 as the embedded migration after 000016.
func TestMigration000017_UpgradeFrom16AddsAuditEvents(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()

	// Version 15 is unused (V3-2f's 000015 was renumbered after main took 000016), so the embedded
	// list is 1..14, 16, 17: the first 15 entries are a database at version 16.
	m16, all := migrationsUpTo(t, 15)
	if len(all) < 16 || all[14].Name != "000016_open_jobs_index.sql" || all[15].Name != migration000017Name {
		t.Fatalf("expected the embedded migrations to end 000016_open_jobs_index.sql, %s; got %d migrations (last %q)", migration000017Name, len(all), all[len(all)-1].Name)
	}
	if n, err := m16.Migrate(ctx, conn); err != nil || n != 15 {
		t.Fatalf("migrating to 000016: applied=%d err=%v", n, err)
	}
	colsSQL := `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || coalesce(column_default, '')
		FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2 ORDER BY 1`
	jobEventsBefore := scanStrings(t, conn, colsSQL, schema, "job_events")
	checksumsSQL := `SELECT version::text || ':' || sha256_checksum FROM schema_migrations ORDER BY version`
	before := scanStrings(t, conn, checksumsSQL)

	if v := scanStrings(t, conn, `SELECT max(version)::text FROM schema_migrations`); len(v) != 1 || v[0] != "16" {
		t.Fatalf("start version %v, want 16", v)
	}
	if got := scanStrings(t, conn, `SELECT coalesce(to_regclass('audit_events')::text, '')`); len(got) != 1 || got[0] != "" {
		t.Fatalf("audit_events exists before 000017: %v", got)
	}

	m17, _ := migrationsUpTo(t, 16)
	if n, err := m17.Migrate(ctx, conn); err != nil || n != 1 {
		t.Fatalf("upgrading 000016 -> 000017: applied=%d err=%v", n, err)
	}
	after := scanStrings(t, conn, checksumsSQL)
	if len(after) != 16 || strings.Join(after[:15], "|") != strings.Join(before, "|") || after[15] != "17:"+all[15].Checksum {
		t.Fatalf("checksums before %v after %v", before, after)
	}
	if got := scanStrings(t, conn, colsSQL, schema, "job_events"); strings.Join(got, "\n") != strings.Join(jobEventsBefore, "\n") {
		t.Fatalf("job_events changed:\n%s\nwas:\n%s", strings.Join(got, "\n"), strings.Join(jobEventsBefore, "\n"))
	}

	cols := scanStrings(t, conn, `SELECT column_name || ':' || data_type || ':' || is_nullable
		FROM information_schema.columns WHERE table_schema = $1 AND table_name = 'audit_events' ORDER BY 1`, schema)
	want := []string{
		"actor_id:text:NO",
		"actor_kind:text:NO",
		"at:timestamp with time zone:NO",
		"details:jsonb:NO",
		"event:text:NO",
		"id:bigint:NO",
		"target:text:NO",
	}
	if strings.Join(cols, "\n") != strings.Join(want, "\n") {
		t.Fatalf("columns:\n%s\nwant:\n%s", strings.Join(cols, "\n"), strings.Join(want, "\n"))
	}
	if idx := scanStrings(t, conn, `SELECT indexdef FROM pg_indexes WHERE schemaname = $1 AND indexname = 'idx_audit_events_at'`, schema); len(idx) != 1 || !strings.Contains(idx[0], "(at)") {
		t.Fatalf("idx_audit_events_at = %v", idx)
	}
	// Defaults: id, at (clock_timestamp: two rows of one transaction differ) and details.
	mustExec(t, conn, `INSERT INTO audit_events (actor_kind, actor_id, event, target) VALUES ('cli', 'x', 'admin.bootstrap', 'cl_1'), ('cli', 'x', 'client.created', 'cl_2')`)
	if got := scanStrings(t, conn, `SELECT (count(DISTINCT at) = 2 AND min(id) > 0 AND bool_and(details = '{}'::jsonb))::text FROM audit_events`); len(got) != 1 || got[0] != "true" {
		t.Fatalf("defaults: %v", got)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO audit_events (actor_kind, actor_id, event) VALUES ('cli', 'x', 'e')`); pgCode(err) != "23502" {
		t.Fatalf("target NOT NULL: %v", err)
	}

	if n, err := m17.Migrate(ctx, conn); err != nil || n != 0 {
		t.Fatalf("re-run after 000017: applied=%d err=%v, want 0 and nil", n, err)
	}
}
