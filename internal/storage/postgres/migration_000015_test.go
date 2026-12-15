package postgres_test

import (
	"context"
	"strings"
	"testing"
)

const migration000015Name = "000015_audit_events.sql"

// TestMigration000015_UpgradeAddsAuditEvents applies 000015 to a database at 000014 that holds a job
// event and checks: exactly one migration applied, earlier checksums unchanged, audit_events with the
// ADR-0025 Section 9.2 columns, the (at) index, the defaults, job_events unchanged (the actor is a
// details key), and a re-run applying nothing. It pins 000015 as the fifteenth migration.
func TestMigration000015_UpgradeAddsAuditEvents(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()

	m14, all := migrationsUpTo(t, 14)
	if len(all) < 15 || all[14].Name != migration000015Name {
		t.Fatalf("expected the fifteenth embedded migration to be %s, got %d migrations (last %q)", migration000015Name, len(all), all[len(all)-1].Name)
	}
	if n, err := m14.Migrate(ctx, conn); err != nil || n != 14 {
		t.Fatalf("migrating to 000014: applied=%d err=%v", n, err)
	}
	colsSQL := `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || coalesce(column_default, '')
		FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2 ORDER BY 1`
	jobEventsBefore := scanStrings(t, conn, colsSQL, schema, "job_events")
	checksumsSQL := `SELECT version::text || ':' || sha256_checksum FROM schema_migrations ORDER BY version`
	before := scanStrings(t, conn, checksumsSQL)

	m15, _ := migrationsUpTo(t, 15)
	if n, err := m15.Migrate(ctx, conn); err != nil || n != 1 {
		t.Fatalf("upgrading 000014 -> 000015: applied=%d err=%v", n, err)
	}
	after := scanStrings(t, conn, checksumsSQL)
	if len(after) != 15 || strings.Join(after[:14], "|") != strings.Join(before, "|") || after[14] != "15:"+all[14].Checksum {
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

	if n, err := m15.Migrate(ctx, conn); err != nil || n != 0 {
		t.Fatalf("re-run after 000015: applied=%d err=%v, want 0 and nil", n, err)
	}
}
