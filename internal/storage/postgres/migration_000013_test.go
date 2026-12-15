package postgres_test

import (
	"context"
	"strings"
	"testing"
)

const migration000013Name = "000013_api_clients_tokens.sql"

// TestMigration000013_UpgradeAddsClientsTokensOwner applies 000013 to a database at 000012 that
// holds a job and checks: exactly one migration applied, earlier checksums unchanged, the two tables
// with the ADR-0025 Section 10 columns, jobs.owner_client_id nullable with its foreign key (the
// existing job keeps NULL), the partial open-job index, token_hash unique, and a re-run applying
// nothing. It pins 000013 as the thirteenth embedded migration.
func TestMigration000013_UpgradeAddsClientsTokensOwner(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()

	m12, all := migrationsUpTo(t, 12)
	if len(all) < 13 || all[12].Name != migration000013Name {
		t.Fatalf("expected the thirteenth embedded migration to be %s, got %d migrations (last %q)", migration000013Name, len(all), all[len(all)-1].Name)
	}
	if n, err := m12.Migrate(ctx, conn); err != nil || n != 12 {
		t.Fatalf("migrating to 000012: applied=%d err=%v", n, err)
	}
	mustExec(t, conn, `INSERT INTO jobs (id, task_type, payload, state) VALUES ('j_old', 'echo', '\x00', 'QUEUED')`)
	checksumsSQL := `SELECT version::text || ':' || sha256_checksum FROM schema_migrations ORDER BY version`
	before := scanStrings(t, conn, checksumsSQL)

	m13, _ := migrationsUpTo(t, 13)
	if n, err := m13.Migrate(ctx, conn); err != nil || n != 1 {
		t.Fatalf("upgrading 000012 -> 000013: applied=%d err=%v", n, err)
	}
	after := scanStrings(t, conn, checksumsSQL)
	if len(after) != 13 || strings.Join(after[:12], "|") != strings.Join(before, "|") || after[12] != "13:"+all[12].Checksum {
		t.Fatalf("checksums before %v after %v", before, after)
	}

	cols := scanStrings(t, conn, `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable
		FROM information_schema.columns WHERE table_schema = $1 AND (table_name IN ('api_clients', 'api_tokens')
		OR (table_name = 'jobs' AND column_name = 'owner_client_id')) ORDER BY 1`, schema)
	want := []string{
		"api_clients.created_at:timestamp with time zone:NO",
		"api_clients.disabled_at:timestamp with time zone:YES",
		"api_clients.id:text:NO",
		"api_clients.name:text:NO",
		"api_clients.scopes:ARRAY:NO",
		"api_tokens.client_id:text:NO",
		"api_tokens.created_at:timestamp with time zone:NO",
		"api_tokens.expires_at:timestamp with time zone:NO",
		"api_tokens.id:text:NO",
		"api_tokens.revoked_at:timestamp with time zone:YES",
		"api_tokens.token_hash:bytea:NO",
		"jobs.owner_client_id:text:YES",
	}
	if strings.Join(cols, "\n") != strings.Join(want, "\n") {
		t.Fatalf("columns:\n%s\nwant:\n%s", strings.Join(cols, "\n"), strings.Join(want, "\n"))
	}
	if kept := scanStrings(t, conn, `SELECT id || ':' || COALESCE(owner_client_id, 'NULL') FROM jobs`); len(kept) != 1 || kept[0] != "j_old:NULL" {
		t.Fatalf("existing job after 000013 = %v", kept)
	}
	idx := scanStrings(t, conn, `SELECT indexdef FROM pg_indexes WHERE schemaname = $1 AND indexname = 'idx_jobs_owner_open'`, schema)
	if len(idx) != 1 || !strings.Contains(idx[0], "(owner_client_id)") || !strings.Contains(idx[0], "owner_client_id IS NOT NULL") ||
		!strings.Contains(idx[0], "'SUCCEEDED'") || !strings.Contains(idx[0], "'FAILED'") || !strings.Contains(idx[0], "'CANCELLED'") {
		t.Fatalf("idx_jobs_owner_open = %v", idx)
	}

	mustExec(t, conn, `INSERT INTO api_clients (id, name, scopes) VALUES ('cl_1', 'ci', ARRAY['jobs:read'])`)
	mustExec(t, conn, `INSERT INTO api_tokens (id, client_id, token_hash, expires_at) VALUES ('tok_1', 'cl_1', '\x01', now())`)
	mustExec(t, conn, `UPDATE jobs SET owner_client_id = 'cl_1' WHERE id = 'j_old'`) // positive control for the foreign key
	cases := []struct{ name, sql, code string }{
		{"duplicate client name", `INSERT INTO api_clients (id, name, scopes) VALUES ('cl_2', 'ci', ARRAY[]::text[])`, "23505"},
		{"client without scopes", `INSERT INTO api_clients (id, name) VALUES ('cl_3', 'other')`, "23502"},
		{"duplicate token hash", `INSERT INTO api_tokens (id, client_id, token_hash, expires_at) VALUES ('tok_2', 'cl_1', '\x01', now())`, "23505"},
		{"token without expiry", `INSERT INTO api_tokens (id, client_id, token_hash) VALUES ('tok_3', 'cl_1', '\x02')`, "23502"},
		{"token of unknown client", `INSERT INTO api_tokens (id, client_id, token_hash, expires_at) VALUES ('tok_4', 'cl_x', '\x03', now())`, "23503"},
		{"job owner unknown", `UPDATE jobs SET owner_client_id = 'cl_x' WHERE id = 'j_old'`, "23503"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := conn.Exec(ctx, c.sql); pgCode(err) != c.code {
				t.Fatalf("expected SQLSTATE %s, got %v\n%s", c.code, err, c.sql)
			}
		})
	}

	if n, err := m13.Migrate(ctx, conn); err != nil || n != 0 {
		t.Fatalf("re-run after 000013: applied=%d err=%v, want 0 and nil", n, err)
	}
}
