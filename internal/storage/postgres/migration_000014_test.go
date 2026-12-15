package postgres_test

import (
	"context"
	"strings"
	"testing"
)

const migration000014Name = "000014_enrollment_node_credentials.sql"

// TestMigration000014_UpgradeAddsEnrollmentAndCredentials applies 000014 to a database at 000013 that
// holds a node and checks: exactly one migration applied, earlier checksums unchanged, the two tables
// with the ADR-0025 Section 10 columns, the node_id index, the state check, the unique digest and
// fingerprint, the foreign keys, and a re-run applying nothing. It pins 000014 as the fourteenth migration.
func TestMigration000014_UpgradeAddsEnrollmentAndCredentials(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()

	m13, all := migrationsUpTo(t, 13)
	if len(all) < 14 || all[13].Name != migration000014Name {
		t.Fatalf("expected the fourteenth embedded migration to be %s, got %d migrations (last %q)", migration000014Name, len(all), all[len(all)-1].Name)
	}
	if n, err := m13.Migrate(ctx, conn); err != nil || n != 13 {
		t.Fatalf("migrating to 000013: applied=%d err=%v", n, err)
	}
	const node = "11111111-1111-4111-8111-111111111111"
	mustExec(t, conn, `INSERT INTO nodes (id) VALUES ('`+node+`')`)
	checksumsSQL := `SELECT version::text || ':' || sha256_checksum FROM schema_migrations ORDER BY version`
	before := scanStrings(t, conn, checksumsSQL)

	m14, _ := migrationsUpTo(t, 14)
	if n, err := m14.Migrate(ctx, conn); err != nil || n != 1 {
		t.Fatalf("upgrading 000013 -> 000014: applied=%d err=%v", n, err)
	}
	after := scanStrings(t, conn, checksumsSQL)
	if len(after) != 14 || strings.Join(after[:13], "|") != strings.Join(before, "|") || after[13] != "14:"+all[13].Checksum {
		t.Fatalf("checksums before %v after %v", before, after)
	}

	cols := scanStrings(t, conn, `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable
		FROM information_schema.columns WHERE table_schema = $1 AND table_name IN ('enrollment_tokens', 'node_credentials') ORDER BY 1`, schema)
	want := []string{
		"enrollment_tokens.created_at:timestamp with time zone:NO",
		"enrollment_tokens.created_by:text:NO",
		"enrollment_tokens.expires_at:timestamp with time zone:NO",
		"enrollment_tokens.id:text:NO",
		"enrollment_tokens.node_id:text:YES",
		"enrollment_tokens.revoked_at:timestamp with time zone:YES",
		"enrollment_tokens.token_hash:bytea:NO",
		"enrollment_tokens.used_at:timestamp with time zone:YES",
		"enrollment_tokens.used_by_node:text:YES",
		"node_credentials.approved_at:timestamp with time zone:YES",
		"node_credentials.approved_by:text:YES",
		"node_credentials.fingerprint_sha256:bytea:NO",
		"node_credentials.issued_at:timestamp with time zone:NO",
		"node_credentials.node_id:text:NO",
		"node_credentials.not_after:timestamp with time zone:NO",
		"node_credentials.not_before:timestamp with time zone:NO",
		"node_credentials.revoked_at:timestamp with time zone:YES",
		"node_credentials.serial:text:NO",
		"node_credentials.state:text:NO",
	}
	if strings.Join(cols, "\n") != strings.Join(want, "\n") {
		t.Fatalf("columns:\n%s\nwant:\n%s", strings.Join(cols, "\n"), strings.Join(want, "\n"))
	}
	if idx := scanStrings(t, conn, `SELECT indexdef FROM pg_indexes WHERE schemaname = $1 AND indexname = 'idx_node_credentials_node'`, schema); len(idx) != 1 || !strings.Contains(idx[0], "(node_id)") {
		t.Fatalf("idx_node_credentials_node = %v", idx)
	}

	mustExec(t, conn, `INSERT INTO api_clients (id, name, scopes) VALUES ('cl_1', 'admin', ARRAY['admin'])`)
	mustExec(t, conn, `INSERT INTO enrollment_tokens (id, token_hash, created_by, expires_at) VALUES ('et_1', '\x01', 'cl_1', now())`)
	mustExec(t, conn, `INSERT INTO node_credentials (serial, node_id, fingerprint_sha256, state, not_before, not_after)
		VALUES ('a1', '`+node+`', '\x01', 'pending', now(), now())`) // positive control for the constraints below
	cases := []struct{ name, sql, code string }{
		{"duplicate token hash", `INSERT INTO enrollment_tokens (id, token_hash, created_by, expires_at) VALUES ('et_2', '\x01', 'cl_1', now())`, "23505"},
		{"token of unknown creator", `INSERT INTO enrollment_tokens (id, token_hash, created_by, expires_at) VALUES ('et_3', '\x02', 'cl_x', now())`, "23503"},
		{"token without expiry", `INSERT INTO enrollment_tokens (id, token_hash, created_by) VALUES ('et_4', '\x03', 'cl_1')`, "23502"},
		{"duplicate fingerprint", `INSERT INTO node_credentials (serial, node_id, fingerprint_sha256, state, not_before, not_after) VALUES ('a2', '` + node + `', '\x01', 'pending', now(), now())`, "23505"},
		{"unknown node", `INSERT INTO node_credentials (serial, node_id, fingerprint_sha256, state, not_before, not_after) VALUES ('a3', '22222222-2222-4222-8222-222222222222', '\x02', 'pending', now(), now())`, "23503"},
		{"state revoked is not stored", `INSERT INTO node_credentials (serial, node_id, fingerprint_sha256, state, not_before, not_after) VALUES ('a4', '` + node + `', '\x03', 'revoked', now(), now())`, "23514"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := conn.Exec(ctx, c.sql); pgCode(err) != c.code {
				t.Fatalf("expected SQLSTATE %s, got %v\n%s", c.code, err, c.sql)
			}
		})
	}

	if n, err := m14.Migrate(ctx, conn); err != nil || n != 0 {
		t.Fatalf("re-run after 000014: applied=%d err=%v, want 0 and nil", n, err)
	}
}
