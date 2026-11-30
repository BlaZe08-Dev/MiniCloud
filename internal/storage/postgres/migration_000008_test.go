package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// All tests in this file build their schema with setupTestSchema, which refuses any database whose
// name does not end in "_test" (SEC-023).

const migration000008Name = "000008_node_telemetry_interval.sql"

// TestMigrator_Migration000008_FreshSchema applies the first eight migrations to an empty schema and
// checks NODE-HARDEN (OD-23): nodes.telemetry_interval_ms INTEGER NOT NULL DEFAULT 10000 with
// chk_nodes_telemetry_interval (1000..300000), node_telemetry.expires_at TIMESTAMPTZ NOT NULL with
// chk_node_telemetry_expiry (expires_at > received_at), both CHECKs validated. It pins 000008 as the
// eighth embedded migration (">= 8", so a later migration does not need this test changed).
func TestMigrator_Migration000008_FreshSchema(t *testing.T) {
	conn, schema := setupTestSchema(t)
	ctx := context.Background()

	m8, all := migrationsUpTo(t, 8)
	if len(all) < 8 || all[7].Name != migration000008Name {
		t.Fatalf("expected the eighth embedded migration to be %s, got %d migrations (last %q)", migration000008Name, len(all), all[len(all)-1].Name)
	}
	if n, err := m8.Migrate(ctx, conn); err != nil || n != 8 {
		t.Fatalf("Migrate: applied=%d err=%v", n, err)
	}

	cols := scanStrings(t, conn, `
		SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable || ':' || COALESCE(column_default, '')
		FROM information_schema.columns
		WHERE table_schema = $1 AND ((table_name = 'nodes' AND column_name = 'telemetry_interval_ms')
		   OR (table_name = 'node_telemetry' AND column_name = 'expires_at'))
		ORDER BY 1`, schema)
	want := []string{
		"node_telemetry.expires_at:timestamp with time zone:NO:",
		"nodes.telemetry_interval_ms:integer:NO:10000",
	}
	if strings.Join(cols, "|") != strings.Join(want, "|") {
		t.Fatalf("columns = %v, want %v", cols, want)
	}
	checks := scanStrings(t, conn, `
		SELECT conname || ':' || convalidated::text FROM pg_constraint
		WHERE contype = 'c' AND conname IN ('chk_nodes_telemetry_interval', 'chk_node_telemetry_expiry')
		  AND connamespace = $1::regnamespace ORDER BY 1`, schema)
	if strings.Join(checks, "|") != "chk_node_telemetry_expiry:true|chk_nodes_telemetry_interval:true" {
		t.Fatalf("CHECKs = %v, want both present and validated", checks)
	}

	// The CHECKs reject out-of-range rows (SQLSTATE 23514 naming the constraint) and accept the edges.
	const node = "3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23"
	const session = "'b6d1e0c4-2a57-4f0e-8d3b-6c9a41f2e7a0'"
	cases := []insertCase{
		{"interval 999", `INSERT INTO nodes (id, telemetry_interval_ms) VALUES ('4f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23', 999)`, "chk_nodes_telemetry_interval"},
		{"interval 300001", `INSERT INTO nodes (id, telemetry_interval_ms) VALUES ('4f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23', 300001)`, "chk_nodes_telemetry_interval"},
		{"interval 1000 accepted", `INSERT INTO nodes (id, telemetry_interval_ms) VALUES ('5f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23', 1000)`, ""},
		{"interval 300000 accepted", `INSERT INTO nodes (id, telemetry_interval_ms) VALUES ('6f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23', 300000)`, ""},
		{"expiry equal to received", `INSERT INTO node_telemetry (node_id, contract_version, session_id, seq, received_at, sampled_at, expires_at)
			VALUES ('` + node + `', 1, ` + session + `, 1, now(), now(), now())`, "chk_node_telemetry_expiry"},
		{"expiry after received accepted", `INSERT INTO node_telemetry (node_id, contract_version, session_id, seq, received_at, sampled_at, expires_at)
			VALUES ('` + node + `', 1, ` + session + `, 1, now(), now(), now() + interval '30 seconds')`, ""},
	}
	mustExec(t, conn, `INSERT INTO nodes (id) VALUES ('`+node+`')`)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := conn.Exec(ctx, c.sql)
			if c.wantConstraint == "" {
				if err != nil {
					t.Fatalf("expected the row to be accepted, got %v", err)
				}
				return
			}
			var pgErr interface{ SQLState() string }
			if !errors.As(err, &pgErr) || pgErr.SQLState() != "23514" || !strings.Contains(err.Error(), c.wantConstraint) {
				t.Fatalf("expected a 23514 violation of %s, got %v", c.wantConstraint, err)
			}
		})
	}
	var nullErr interface{ SQLState() string }
	_, err := conn.Exec(ctx, `INSERT INTO node_telemetry (node_id, contract_version, session_id, seq, sampled_at)
		VALUES ('5f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23', 1, `+session+`, 1, now() - interval '1 second')`)
	if !errors.As(err, &nullErr) || nullErr.SQLState() != "23502" || !strings.Contains(err.Error(), "expires_at") {
		t.Fatalf("telemetry without expires_at: err = %v, want a 23502 NOT NULL violation of expires_at", err)
	}
}

// TestMigrator_Migration000008_UpgradeFrom000007_WithExistingRows applies 000008 to a database at
// 000007 that already holds nodes, hardware, telemetry and a worker on a node. Existing nodes read
// telemetry_interval_ms 10000, existing telemetry rows are backfilled with
// expires_at = received_at + 3 x 10 s, every other value is unchanged, and the stored checksums of
// 000001 to 000007 are unchanged.
func TestMigrator_Migration000008_UpgradeFrom000007_WithExistingRows(t *testing.T) {
	conn, _ := setupTestSchema(t)
	ctx := context.Background()

	m7, all := migrationsUpTo(t, 7)
	if n, err := m7.Migrate(ctx, conn); err != nil || n != 7 {
		t.Fatalf("migrating to 000007: applied=%d err=%v", n, err)
	}
	const (
		nodeA = "3f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23" // hardware and telemetry
		nodeB = "4f1c9a2e-6b7d-4e21-9c4a-0d5e8f7a1b23" // no telemetry
	)
	mustExec(t, conn, `INSERT INTO nodes (id, display_name) VALUES ('`+nodeA+`', 'a'), ('`+nodeB+`', 'b')`)
	mustExec(t, conn, `INSERT INTO node_hardware (node_id, version, contract_version, os, arch, content_hash)
		VALUES ('`+nodeA+`', 1, 1, 'linux', 'amd64', repeat('a', 64))`)
	mustExec(t, conn, `INSERT INTO node_telemetry (node_id, contract_version, session_id, seq, received_at, sampled_at, cpu_load_1m_milli)
		VALUES ('`+nodeA+`', 1, 'b6d1e0c4-2a57-4f0e-8d3b-6c9a41f2e7a0', 7, '2026-11-30 10:00:00+00', '2026-11-30 09:59:59+00', 850)`)
	mustExec(t, conn, `INSERT INTO workers (id, version, total_slots, status, supported_tasks, node_id)
		VALUES ('w_a', 'v0', 1, 'HEALTHY', ARRAY['echo'], '`+nodeA+`')`)

	const snapshotSQL = `SELECT n.id || '|' || n.display_name || '|' || n.created_at::text || '|' || n.last_seen_at::text || '|' ||
		COALESCE(t.session_id || '|' || t.seq || '|' || t.received_at::text || '|' || t.sampled_at::text || '|' || t.cpu_load_1m_milli, 'none') || '|' ||
		(SELECT count(*) FROM node_hardware h WHERE h.node_id = n.id) || '|' || (SELECT count(*) FROM workers w WHERE w.node_id = n.id)
		FROM nodes n LEFT JOIN node_telemetry t ON t.node_id = n.id ORDER BY n.id`
	before := scanStrings(t, conn, snapshotSQL)
	checksumsSQL := `SELECT version::text || ':' || sha256_checksum FROM schema_migrations ORDER BY version`
	checksumsBefore := scanStrings(t, conn, checksumsSQL)

	if len(all) < 8 || all[7].Name != migration000008Name {
		t.Fatalf("expected %s as the eighth migration, got %d migrations", migration000008Name, len(all))
	}
	m8, _ := migrationsUpTo(t, 8)
	n, err := m8.Migrate(ctx, conn)
	if errors.Is(err, postgres.ErrChecksumMismatch) {
		t.Fatalf("upgrade 000007 -> 000008 reported a checksum mismatch: %v", err)
	}
	if err != nil || n != 1 {
		t.Fatalf("upgrading 000007 -> 000008: applied=%d err=%v", n, err)
	}

	checksumsAfter := scanStrings(t, conn, checksumsSQL)
	if len(checksumsAfter) != 8 || strings.Join(checksumsAfter[:7], "|") != strings.Join(checksumsBefore, "|") {
		t.Fatalf("checksums before %v after %v: the first seven must be unchanged", checksumsBefore, checksumsAfter)
	}
	if want := fmt.Sprintf("8:%s", all[7].Checksum); checksumsAfter[7] != want {
		t.Errorf("stored checksum of migration 8 = %s, want %s", checksumsAfter[7], want)
	}
	if after := scanStrings(t, conn, snapshotSQL); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Fatalf("existing values changed by the upgrade:\nbefore %v\nafter  %v", before, after)
	}
	intervals := scanStrings(t, conn, `SELECT id || ':' || telemetry_interval_ms FROM nodes ORDER BY id`)
	if strings.Join(intervals, "|") != nodeA+":10000|"+nodeB+":10000" {
		t.Fatalf("intervals after upgrade = %v, want 10000 for both nodes", intervals)
	}
	var backfill string
	if err := conn.QueryRow(ctx, `SELECT (expires_at - received_at)::text FROM node_telemetry WHERE node_id = $1`, nodeA).Scan(&backfill); err != nil || backfill != "00:00:30" {
		t.Fatalf("backfilled expires_at - received_at = %q (err=%v), want 00:00:30 (3 x 10 s)", backfill, err)
	}

	// A re-run applies nothing and still finds no checksum mismatch.
	if n, err := m8.Migrate(ctx, conn); err != nil || n != 0 {
		t.Fatalf("re-run after 000008: applied=%d err=%v, want 0 and nil", n, err)
	}
}
