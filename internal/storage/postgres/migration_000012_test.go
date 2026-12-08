package postgres_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// All tests in this file build their schema with setupTestSchema, which refuses any database whose
// name does not end in "_test" (SEC-023).

const migration000012Name = "000012_decline_container_unavailable.sql"

// TestMigration000012_UpgradeAddsContainerUnavailable applies 000012 to a database at 000011 that
// holds a DECLINED probe_unknown attempt and checks: exactly one migration applied, earlier
// checksums unchanged, decline_reason widened to VARCHAR(32), the existing row kept, and the new
// CHECK accepting container_unavailable (without a node) while still rejecting an unknown reason, a
// reason on a non-DECLINED attempt and a memory decline without a node. It pins 000012 as the
// twelfth embedded migration (">= 12"). A re-run applies nothing.
func TestMigration000012_UpgradeAddsContainerUnavailable(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()

	m11, all := migrationsUpTo(t, 11)
	if len(all) < 12 || all[11].Name != migration000012Name {
		t.Fatalf("expected the twelfth embedded migration to be %s, got %d migrations (last %q)", migration000012Name, len(all), all[len(all)-1].Name)
	}
	if n, err := m11.Migrate(ctx, conn); err != nil || n != 11 {
		t.Fatalf("migrating to 000011: applied=%d err=%v", n, err)
	}
	const node = "3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23"
	hash := domain.HashLeaseToken("t")
	mustExec(t, conn, `INSERT INTO nodes (id) VALUES ('`+node+`')`)
	mustExec(t, conn, `INSERT INTO workers (id, version, total_slots, status, supported_tasks) VALUES ('w1', 'v', 1, 'HEALTHY', ARRAY['echo'])`)
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state) VALUES ('j1', 'echo', '\x00', 'QUEUED')`)
	no := 0
	att := func(state, cols, vals string) string {
		no++
		return fmt.Sprintf(`INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_hash, state, lease_expires_at, %s)
			VALUES ('a%d', 'j1', %d, 'w1', '%s', '%s', now(), %s)`, cols, no, no, hash, state, vals)
	}
	// Before 000012 the new reason is refused (the column is too short and the CHECK lacks it).
	if _, err := conn.Exec(ctx, att("DECLINED", "decline_reason", "'container_unavailable'")); err == nil {
		t.Fatalf("container_unavailable accepted before 000012")
	}
	mustExec(t, conn, att("DECLINED", "decline_reason", "'probe_unknown'"))
	checksumsSQL := `SELECT version::text || ':' || sha256_checksum FROM schema_migrations ORDER BY version`
	before := scanStrings(t, conn, checksumsSQL)

	m12, _ := migrationsUpTo(t, 12)
	if n, err := m12.Migrate(ctx, conn); err != nil || n != 1 {
		t.Fatalf("upgrading 000011 -> 000012: applied=%d err=%v", n, err)
	}
	after := scanStrings(t, conn, checksumsSQL)
	if len(after) != 12 || strings.Join(after[:11], "|") != strings.Join(before, "|") || after[11] != "12:"+all[11].Checksum {
		t.Fatalf("checksums before %v after %v", before, after)
	}
	col := scanStrings(t, conn, `SELECT data_type || ':' || character_maximum_length::text || ':' || is_nullable
		FROM information_schema.columns WHERE table_schema = $1 AND table_name = 'attempts' AND column_name = 'decline_reason'`, schema)
	if len(col) != 1 || col[0] != "character varying:32:YES" {
		t.Fatalf("attempts.decline_reason = %v, want [character varying:32:YES]", col)
	}
	kept := scanStrings(t, conn, `SELECT id || ':' || decline_reason FROM attempts ORDER BY id`)
	if len(kept) != 1 || kept[0] != "a2:probe_unknown" {
		t.Fatalf("existing rows after 000012 = %v, want [a2:probe_unknown]", kept)
	}
	var validated bool
	if err := conn.QueryRow(ctx, `SELECT convalidated FROM pg_constraint WHERE conname = 'chk_attempts_decline_reason'
		AND connamespace = $1::regnamespace`, schema).Scan(&validated); err != nil || !validated {
		t.Fatalf("chk_attempts_decline_reason validated=%v err=%v", validated, err)
	}

	cases := []struct{ name, sql, code string }{
		{"container_unavailable without node accepted", att("DECLINED", "decline_reason", "'container_unavailable'"), ""},
		{"container_unavailable with node accepted", att("DECLINED", "node_id, decline_reason", "'"+node+"', 'container_unavailable'"), ""},
		{"container_unavailable without DECLINED", att("FAILED", "decline_reason", "'container_unavailable'"), "23514"},
		{"memory decline without node", att("DECLINED", "decline_reason", "'memory'"), "23514"},
		{"unknown decline reason", att("DECLINED", "decline_reason", "'container_gone'"), "23514"},
		{"DECLINED without a reason", att("DECLINED", "decline_reason", "NULL"), "23514"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := conn.Exec(ctx, c.sql)
			if c.code == "" {
				if err != nil {
					t.Fatalf("expected success, got %v\n%s", err, c.sql)
				}
				return
			}
			if pgCode(err) != c.code || !strings.Contains(err.Error(), "chk_attempts_decline_reason") {
				t.Fatalf("expected SQLSTATE %s naming chk_attempts_decline_reason, got %v\n%s", c.code, err, c.sql)
			}
		})
	}

	if n, err := m12.Migrate(ctx, conn); err != nil || n != 0 {
		t.Fatalf("re-run after 000012: applied=%d err=%v, want 0 and nil", n, err)
	}
}
