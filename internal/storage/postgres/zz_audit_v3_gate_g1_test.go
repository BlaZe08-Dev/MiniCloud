package postgres_test

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

// TestAudit_RevokeAllSQL_ConcurrentOpsAndExpiredRows verifies:
//  1. Concurrent BootstrapAdmin, Enroll, RenewNodeCredential, and ApproveNodeCredential racing with
//     revoke-all-credentials.sql never leave an old credential valid.
//  2. Expired api_tokens, enrollment_tokens, and node_credentials (including expired pending) are
//     revoked with still_valid=0 and was_pending=false when only expired pending rows exist.
func TestAudit_RevokeAllSQL_ConcurrentOpsAndExpiredRows(t *testing.T) {
	f := newRevokeAllFixture(t)
	ctx := context.Background()
	r := f.repo

	// Add expired rows (api_token, enrollment_token, expired pending node_credential) and a used enrollment_token.
	_, expTokHash, err := storage.NewAPIToken()
	must(t, err)
	_, err = f.pool.Exec(ctx, `INSERT INTO api_tokens (id, client_id, token_hash, expires_at) VALUES ('tok_exp', 'cl_user', $1, now() - interval '1 hour')`, expTokHash)
	must(t, err)

	_, expEnrollHash, err := storage.NewEnrollToken()
	must(t, err)
	_, err = f.pool.Exec(ctx, `INSERT INTO enrollment_tokens (id, token_hash, created_by, expires_at) VALUES ('et_exp', $1, 'cl_admin', now() - interval '1 hour')`, expEnrollHash)
	must(t, err)

	expPending := storagetest.NewTestCred(storagetest.EnrollNodeID(99))
	_, err = f.pool.Exec(ctx, `INSERT INTO nodes (id, display_name) VALUES ($1, 'exp-box')`, expPending.NodeID)
	must(t, err)
	_, err = f.pool.Exec(ctx, `INSERT INTO node_credentials (serial, node_id, fingerprint_sha256, state, not_before, not_after)
		VALUES ($1, $2, $3, 'pending', now() - interval '2 hours', now() - interval '1 hour')`,
		expPending.Serial, expPending.NodeID, expPending.Fingerprint)
	must(t, err)

	// Prepare concurrent operations that race with revoke-all-credentials.sql.
	_, raceAdminHash, err := storage.NewAPIToken()
	must(t, err)
	_, raceEnrollHash, err := storage.NewEnrollToken()
	must(t, err)
	must(t, r.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: "et_race", Hash: raceEnrollHash, CreatedBy: "cl_admin"}, time.Hour))
	raceEnrollCred := storagetest.NewTestCred(storagetest.EnrollNodeID(50))
	raceRenewCred := storagetest.NewTestCred(f.approved.NodeID)

	start := make(chan struct{})
	var wg sync.WaitGroup
	var sqlReport map[string][3]string
	var sqlErr error
	var bootErr, enrollErr, renewErr, approveErr error

	wg.Add(5)
	go func() {
		defer wg.Done()
		<-start
		sqlReport, sqlErr = runRevokeAll(ctx, t, f.pool)
	}()
	go func() {
		defer wg.Done()
		<-start
		bootErr = r.BootstrapAdmin(ctx, &storage.APIClient{ID: "cl_race_boot", Name: "race-boot"}, &storage.APIToken{ID: "tok_race_boot", Hash: raceAdminHash}, time.Hour)
	}()
	go func() {
		defer wg.Done()
		<-start
		enrollErr = r.Enroll(ctx, raceEnrollHash, "race-box", raceEnrollCred)
	}()
	go func() {
		defer wg.Done()
		<-start
		renewErr = r.RenewNodeCredential(ctx, f.approved.Serial, raceRenewCred)
	}()
	go func() {
		defer wg.Done()
		<-start
		_, approveErr = r.ApproveNodeCredential(ctx, f.pending.NodeID, f.pending.Fingerprint, "cl_admin")
	}()

	close(start)
	wg.Wait()

	must(t, sqlErr)
	for name, row := range sqlReport {
		if row[2] != "0" {
			t.Errorf("table %s still_valid = %s, want 0", name, row[2])
		}
	}

	// Regardless of ordering:
	// - If BootstrapAdmin ran after SQL, it succeeded and is the ONLY valid token; if before, SQL revoked it.
	if bootErr == nil {
		if _, err := r.AuthenticateToken(ctx, raceAdminHash); err != nil {
			t.Errorf("post-SQL BootstrapAdmin token should work, got %v", err)
		}
	} else if !errors.Is(bootErr, storage.ErrAdminExists) {
		t.Errorf("unexpected BootstrapAdmin err: %v", bootErr)
	}

	// - Neither raceEnrollCred nor raceRenewCred nor f.pending may be valid now.
	if enrollErr == nil {
		if _, err := r.AuthenticateNodeCert(ctx, raceEnrollCred.Serial, raceEnrollCred.Fingerprint); !errors.Is(err, storage.ErrCredentialRevoked) {
			t.Errorf("enrolled cred before SQL must be revoked, got %v", err)
		}
	}
	if renewErr == nil {
		if _, err := r.AuthenticateNodeCert(ctx, raceRenewCred.Serial, raceRenewCred.Fingerprint); !errors.Is(err, storage.ErrCredentialRevoked) {
			t.Errorf("renewed cred before SQL must be revoked, got %v", err)
		}
	}
	if approveErr == nil {
		if _, err := r.AuthenticateNodeCert(ctx, f.pending.Serial, f.pending.Fingerprint); !errors.Is(err, storage.ErrCredentialRevoked) {
			t.Errorf("approved cred before SQL must be revoked, got %v", err)
		}
	}

	// Check expired pending node audit row has was_pending=false.
	var wasPending bool
	must(t, f.pool.QueryRow(ctx, `SELECT (details->>'was_pending')::boolean FROM audit_events WHERE event = 'node.revoked' AND target = $1`, expPending.NodeID).Scan(&wasPending))
	if wasPending {
		t.Errorf("expired pending node got was_pending=true, want false")
	}
}

// TestAudit_RevokeAllSQL_NoOnErrorStop_Schema16 simulates running psql WITHOUT ON_ERROR_STOP=1 on a
// schema 16 database: the transaction must abort on DO $$ RAISE EXCEPTION and roll back on COMMIT,
// leaving every table unchanged.
func TestAudit_RevokeAllSQL_NoOnErrorStop_Schema16(t *testing.T) {
	f := newRevokeAllFixture(t)
	ctx := context.Background()
	_, err := f.pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version >= 17`)
	must(t, err)

	before := snapshotTables(ctx, t, f.pool)

	conn, err := f.pool.Acquire(ctx)
	must(t, err)
	defer conn.Release()

	// Execute the script via simple protocol without stopping on errors, mimicking psql without ON_ERROR_STOP.
	// Note: PgConn().Exec sends the whole script as one multi-statement batch, which stops at the first error
	// in PostgreSQL simple query protocol; to mimic psql sending statement-by-statement without ON_ERROR_STOP,
	// we also test BEGIN -> DO $$ error -> LOCK TABLE -> COMMIT on the same connection.
	_, err = conn.Exec(ctx, `BEGIN`)
	must(t, err)
	_, err = conn.Exec(ctx, `SET LOCAL lock_timeout = '10s'`)
	must(t, err)
	_, err = conn.Exec(ctx, `DO $$ BEGIN RAISE EXCEPTION 'REFUSED: the database is at schema version 16'; END $$`)
	if err == nil {
		t.Fatal("expected DO block to fail")
	}
	// Subsequent statements in psql without ON_ERROR_STOP continue to run in aborted tx state:
	lockLine := regexp.MustCompile(`(?m)^LOCK TABLE .*;$`).FindString(revokeAllSQL(t))
	if lockLine == "" {
		t.Fatal("no LOCK TABLE line in scripts/revoke-all-credentials.sql")
	}
	_, lockErr := conn.Exec(ctx, lockLine)
	if lockErr == nil || !strings.Contains(lockErr.Error(), "current transaction is aborted") {
		t.Errorf("expected 25P02 aborted transaction, got %v", lockErr)
	}
	_, commitErr := conn.Exec(ctx, `COMMIT`)
	// pgx returns nil on COMMIT of an aborted tx (Postgres responds with ROLLBACK command tag).
	_ = commitErr

	if got := changedTables(before, snapshotTables(ctx, t, f.pool)); len(got) != 0 {
		t.Errorf("tables changed without ON_ERROR_STOP: %v", got)
	}
}
