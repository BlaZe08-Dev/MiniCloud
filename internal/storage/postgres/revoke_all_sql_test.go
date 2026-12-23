package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Tests of scripts/revoke-all-credentials.sql (ADR-0028 Section 20.4 step 6,
// docs/runbooks/coordinator-compromised.md).

func revokeAllSQL(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../../scripts/revoke-all-credentials.sql")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// runRevokeAll runs the file as psql does (simple protocol) and returns its report,
// credential -> [total, revoked_now, still_valid].
func runRevokeAll(ctx context.Context, t *testing.T, pool *pgxpool.Pool) (map[string][3]string, error) {
	t.Helper()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release() // the pool closes a connection left in a failed transaction
	results, err := conn.Conn().PgConn().Exec(ctx, revokeAllSQL(t)).ReadAll()
	if err != nil {
		return nil, err
	}
	// psql commits statement by statement without these, so a failure half-way would leave half the credentials valid.
	if first, last := results[0].CommandTag.String(), results[len(results)-1].CommandTag.String(); first != "BEGIN" || last != "COMMIT" {
		t.Errorf("the file runs %s ... %s, want one transaction", first, last)
	}
	report := map[string][3]string{}
	for _, r := range results {
		if len(r.FieldDescriptions) == 4 && r.FieldDescriptions[0].Name == "credential" {
			for _, row := range r.Rows {
				report[string(row[0])] = [3]string{string(row[1]), string(row[2]), string(row[3])}
			}
		}
	}
	return report, nil
}

func queryStrings(ctx context.Context, t *testing.T, pool *pgxpool.Pool, sql string, args ...any) []string {
	t.Helper()
	rows, err := pool.Query(ctx, sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func tableNames(ctx context.Context, t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	return queryStrings(ctx, t, pool, `SELECT table_name::text FROM information_schema.tables WHERE table_schema = current_schema() ORDER BY 1`)
}

// snapshotTables returns every row of every table, by table name.
func snapshotTables(ctx context.Context, t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	snap := map[string]string{}
	for _, name := range tableNames(ctx, t, pool) {
		snap[name] = strings.Join(queryStrings(ctx, t, pool, `SELECT x::text FROM `+pgx.Identifier{name}.Sanitize()+` x ORDER BY 1`), "\n")
	}
	return snap
}

// changedTables names the tables whose rows differ.
func changedTables(before, after map[string]string) []string {
	var out []string
	for name := range after {
		if before[name] != after[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

type revokeAllFixture struct {
	pool               *pgxpool.Pool
	repo               *postgres.Repository
	adminTok, userTok  []byte
	unusedEnroll       []byte
	boundEnroll        []byte
	approved, pending  *storage.NodeCredential
	oldDisabled, oldRe time.Time
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newRevokeAllFixture(t *testing.T) *revokeAllFixture {
	t.Helper()
	pool, _ := setupTestPool(t)
	ctx := context.Background()
	f := &revokeAllFixture{pool: pool, repo: postgres.NewRepository(pool)}
	r := f.repo

	token := func(client, id string) []byte {
		_, hash, err := storage.NewAPIToken()
		must(t, err)
		must(t, r.CreateToken(ctx, client, &storage.APIToken{ID: id, Hash: hash}, time.Hour))
		return hash
	}
	enrollToken := func(id string, node *string) []byte {
		_, hash, err := storage.NewEnrollToken()
		must(t, err)
		must(t, r.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: id, Hash: hash, NodeID: node, CreatedBy: "cl_admin"}, time.Hour))
		return hash
	}
	enrolled := func(tokenID string, n int) *storage.NodeCredential {
		c := storagetest.NewTestCred(storagetest.EnrollNodeID(n))
		must(t, r.Enroll(ctx, enrollToken(tokenID, nil), "box", c))
		return c
	}

	must(t, r.CreateClient(ctx, &storage.APIClient{ID: "cl_admin", Name: "admin", Scopes: []string{storage.ScopeAdmin}}))
	must(t, r.CreateClient(ctx, &storage.APIClient{ID: "cl_user", Name: "user", Scopes: []string{storage.ScopeJobsSubmit}}))
	must(t, r.CreateClient(ctx, &storage.APIClient{ID: "cl_old", Name: "old"}))
	f.adminTok, f.userTok = token("admin", "tok_admin"), token("user", "tok_user")
	token("user", "tok_old")

	// Node 1 is approved and has renewed once, node 2 is pending, node 3 was revoked before.
	first := enrolled("et_1", 1)
	_, err := r.ApproveNodeCredential(ctx, first.NodeID, first.Fingerprint, "cl_admin")
	must(t, err)
	f.approved = storagetest.NewTestCred(first.NodeID)
	must(t, r.RenewNodeCredential(ctx, first.Serial, f.approved))
	f.pending = enrolled("et_2", 2)
	_, err = r.RevokeNode(ctx, enrolled("et_3", 3).NodeID)
	must(t, err)
	f.unusedEnroll, f.boundEnroll = enrollToken("et_unused", nil), enrollToken("et_bound", &first.NodeID)

	// Revoked before the attack: those times must survive.
	c, err := r.DisableClient(ctx, "cl_old")
	must(t, err)
	tok, err := r.RevokeToken(ctx, "tok_old")
	must(t, err)
	f.oldDisabled, f.oldRe = *c.DisabledAt, *tok.RevokedAt

	// Job history: one finished job, one still queued.
	must(t, r.UpsertWorker(ctx, &domain.Worker{ID: "w1", Version: "v", TotalSlots: 1, SupportedTasks: []string{"echo"}}))
	for _, id := range []string{"job_done", "job_queued"} {
		must(t, r.SubmitJob(ctx, &domain.Job{ID: id, TaskType: "echo", Payload: []byte(`{"message":"x"}`), State: domain.StateQueued, MaxAttempts: 3, TimeoutSeconds: 60}))
	}
	att, err := r.DispatchJob(ctx, "job_done", "w1")
	must(t, err)
	_, err = r.CommitAttempt(ctx, "job_done", att.ID, att.LeaseToken, "w1", domain.AttemptOutcome{Output: "ok"}, nil)
	must(t, err)
	return f
}

// TestRevokeAllSQL_NoOldCredentialWorks: after the file has run, every credential that worked before is
// refused, the job history is byte-identical, earlier revocation times are kept, a second run changes no
// row of any table, and a fresh bootstrap, enrollment and approval work, also for an old node ID.
func TestRevokeAllSQL_NoOldCredentialWorks(t *testing.T) {
	f := newRevokeAllFixture(t)
	ctx, r := context.Background(), f.repo

	bootstrap := func() ([]byte, error) {
		_, hash, err := storage.NewAPIToken()
		must(t, err)
		return hash, r.BootstrapAdmin(ctx, &storage.APIClient{ID: "cl_new", Name: "owner-new"}, &storage.APIToken{ID: "tok_new", Hash: hash}, time.Hour)
	}
	// Controls: everything works before.
	for _, h := range [][]byte{f.adminTok, f.userTok} {
		_, err := r.AuthenticateToken(ctx, h)
		must(t, err)
	}
	for _, c := range []*storage.NodeCredential{f.approved, f.pending} {
		_, err := r.AuthenticateNodeCert(ctx, c.Serial, c.Fingerprint)
		must(t, err)
	}
	if _, err := bootstrap(); !errors.Is(err, storage.ErrAdminExists) {
		t.Fatalf("control: bootstrap before = %v, want ErrAdminExists", err)
	}

	before := snapshotTables(ctx, t, f.pool)
	report, err := runRevokeAll(ctx, t, f.pool)
	must(t, err)
	want := map[string][3]string{
		"api_clients":       {"3", "2", "0"},
		"api_tokens":        {"3", "2", "0"},
		"enrollment_tokens": {"5", "5", "0"},
		"node_credentials":  {"4", "3", "0"},
	}
	for name, w := range want {
		if report[name] != w {
			t.Errorf("report %s = %v, want %v (total, revoked_now, still_valid)", name, report[name], w)
		}
	}
	after := snapshotTables(ctx, t, f.pool)
	if got, want := changedTables(before, after), []string{"api_clients", "api_tokens", "audit_events", "enrollment_tokens", "node_credentials"}; !slices.Equal(got, want) {
		t.Errorf("changed tables %v, want %v (the job history must stay)", got, want)
	}

	for _, h := range [][]byte{f.adminTok, f.userTok} {
		if _, err := r.AuthenticateToken(ctx, h); !errors.Is(err, storage.ErrTokenRevoked) {
			t.Errorf("old API token: %v, want ErrTokenRevoked", err)
		}
	}
	for _, c := range []*storage.NodeCredential{f.approved, f.pending} {
		if _, err := r.AuthenticateNodeCert(ctx, c.Serial, c.Fingerprint); !errors.Is(err, storage.ErrCredentialRevoked) {
			t.Errorf("old certificate: %v, want ErrCredentialRevoked", err)
		}
	}
	if err := r.RenewNodeCredential(ctx, f.approved.Serial, storagetest.NewTestCred(f.approved.NodeID)); !errors.Is(err, storage.ErrCredentialNotApproved) {
		t.Errorf("renewal of an old certificate: %v, want ErrCredentialNotApproved", err)
	}
	if _, err := r.ApproveNodeCredential(ctx, f.pending.NodeID, f.pending.Fingerprint, "x"); !errors.Is(err, storage.ErrNodeNotPending) {
		t.Errorf("approval of an old pending node: %v, want ErrNodeNotPending", err)
	}
	for _, h := range [][]byte{f.unusedEnroll, f.boundEnroll} {
		if err := r.Enroll(ctx, h, "evil", storagetest.NewTestCred(f.approved.NodeID)); !errors.Is(err, storage.ErrEnrollTokenInvalid) {
			t.Errorf("old enrollment token: %v, want ErrEnrollTokenInvalid", err)
		}
	}
	_, hash, _ := storage.NewAPIToken()
	if err := r.CreateToken(ctx, "user", &storage.APIToken{ID: "tok_x", Hash: hash}, time.Hour); !errors.Is(err, storage.ErrClientDisabled) {
		t.Errorf("new token for an old client: %v, want ErrClientDisabled", err)
	}
	var disabled, revoked time.Time
	must(t, f.pool.QueryRow(ctx, `SELECT c.disabled_at, t.revoked_at FROM api_clients c, api_tokens t WHERE c.id = 'cl_old' AND t.id = 'tok_old'`).Scan(&disabled, &revoked))
	if !disabled.Equal(f.oldDisabled) || !revoked.Equal(f.oldRe) {
		t.Error("an earlier revocation time was overwritten")
	}

	// The audit rows are the ones the API writes for the same changes.
	events := queryStrings(ctx, t, f.pool, `SELECT event || ' ' || target || ' ' || details::text FROM audit_events
		WHERE actor_kind = 'cli' AND actor_id = 'scripts/revoke-all-credentials.sql' ORDER BY id`)
	wantEvents := []string{
		"client.disabled cl_admin {}", "client.disabled cl_user {}",
		"enroll_token.revoked et_1 {}", "enroll_token.revoked et_2 {}", "enroll_token.revoked et_3 {}", "enroll_token.revoked et_bound {}", "enroll_token.revoked et_unused {}",
		`node.revoked ` + f.approved.NodeID + ` {"was_pending": false, "credentials_revoked": 2}`,
		`node.revoked ` + f.pending.NodeID + ` {"was_pending": true, "credentials_revoked": 1}`,
		`token.revoked tok_admin {"client_id": "cl_admin"}`, `token.revoked tok_user {"client_id": "cl_user"}`,
	}
	slices.Sort(events)
	slices.Sort(wantEvents)
	if !slices.Equal(events, wantEvents) {
		t.Errorf("audit events:\n%s\nwant:\n%s", strings.Join(events, "\n"), strings.Join(wantEvents, "\n"))
	}

	report, err = runRevokeAll(ctx, t, f.pool)
	must(t, err)
	for name, r := range report {
		if r[1] != "0" || r[2] != "0" {
			t.Errorf("second run %s = %v, want nothing revoked and nothing valid", name, r)
		}
	}
	if got := changedTables(after, snapshotTables(ctx, t, f.pool)); len(got) != 0 {
		t.Errorf("second run changed %v", got)
	}

	// Fresh start.
	newTok, err := bootstrap()
	must(t, err)
	if p, err := r.AuthenticateToken(ctx, newTok); err != nil || !p.Has(storage.ScopeAdmin) {
		t.Fatalf("new admin token: %+v %v", p, err)
	}
	_, eh, _ := storage.NewEnrollToken()
	must(t, r.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: "et_new", Hash: eh, CreatedBy: "cl_new"}, time.Hour))
	fresh := storagetest.NewTestCred(f.approved.NodeID)
	must(t, r.Enroll(ctx, eh, "box", fresh))
	_, err = r.ApproveNodeCredential(ctx, fresh.NodeID, fresh.Fingerprint, "cl_new")
	must(t, err)
	if c, err := r.AuthenticateNodeCert(ctx, fresh.Serial, fresh.Fingerprint); err != nil || c.State != storage.NodeStateApproved {
		t.Fatalf("re-enrolled node: %+v %v", c, err)
	}
}

// TestRevokeAllSQL_RefusesOtherSchemaVersion: an older, a newer and a foreign database are refused with
// a clear message and no change.
func TestRevokeAllSQL_RefusesOtherSchemaVersion(t *testing.T) {
	f := newRevokeAllFixture(t)
	ctx := context.Background()
	for _, tc := range []struct{ name, setup, want string }{
		{"newer", `INSERT INTO schema_migrations SELECT (jsonb_populate_record(m, '{"version": 18}')).* FROM schema_migrations m WHERE version = 17`, "schema version 18"},
		{"older", `DELETE FROM schema_migrations WHERE version >= 17`, "schema version 16"},
		{"empty", `DELETE FROM schema_migrations`, "schema version 0"},
		{"foreign", `DROP TABLE schema_migrations`, "not a MiniCloud database"},
	} {
		if _, err := f.pool.Exec(ctx, tc.setup); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		before := snapshotTables(ctx, t, f.pool)
		_, err := runRevokeAll(ctx, t, f.pool)
		if err == nil || !strings.Contains(err.Error(), "REFUSED") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want REFUSED and %q", tc.name, err, tc.want)
		}
		if got := changedTables(before, snapshotTables(ctx, t, f.pool)); len(got) != 0 {
			t.Errorf("%s: changed %v", tc.name, got)
		}
	}
}

// waitForLock returns once a session waits for a lock that matches where, and fails if the file ends first.
func waitForLock(ctx context.Context, t *testing.T, pool *pgxpool.Pool, done <-chan error, where string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-done:
			t.Fatalf("the file did not wait for the open transaction (result: %v)", err)
		default:
		}
		var waiting bool
		must(t, pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE NOT granted AND `+where+`)`).Scan(&waiting))
		if waiting {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the file did not wait for the open transaction")
		}
	}
}

// stillValid counts the credentials of all four kinds that are not revoked.
const stillValid = `SELECT (SELECT count(*) FROM api_clients WHERE disabled_at IS NULL) + (SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL)
	+ (SELECT count(*) FROM enrollment_tokens WHERE revoked_at IS NULL) + (SELECT count(*) FROM node_credentials WHERE revoked_at IS NULL)`

// auditLockWait matches a wait for auditInsertLockID.
const auditLockWait = `locktype = 'advisory' AND (classid::bigint << 32 | objid::bigint) = x'4d434175646974'::bigint`

// TestRevokeAllSQL_WaitsForCheckedTransaction: a transaction that has made its check but not yet inserted
// its credential when the file starts is waited for, on the table named, and nothing stays valid.
// The statements are those of the repository functions, which cannot be paused between check and insert.
func TestRevokeAllSQL_WaitsForCheckedTransaction(t *testing.T) {
	const newToken = `INSERT INTO api_tokens (id, client_id, token_hash, expires_at) VALUES ('tok_late', '%s', sha256('late'), now() + interval '1 hour')`
	const newCred = `INSERT INTO node_credentials (serial, node_id, fingerprint_sha256, state, approved_at, not_before, not_after)
		SELECT 'abcdef', node_id, sha256('late'), %s, now(), now() + interval '1 hour' FROM node_credentials WHERE serial = '%s'`
	for _, tc := range []struct {
		name, table string
		check       func(f *revokeAllFixture) string
		insert      func(f *revokeAllFixture) []string
	}{
		{"RenewNodeCredential", "node_credentials",
			func(f *revokeAllFixture) string {
				return `SELECT 1 FROM node_credentials WHERE serial = '` + f.approved.Serial + `' AND state = 'approved' AND revoked_at IS NULL AND not_after > now()`
			},
			func(f *revokeAllFixture) []string {
				return []string{fmt.Sprintf(newCred, "'approved', now()", f.approved.Serial)}
			}},
		{"Enroll", "enrollment_tokens",
			func(f *revokeAllFixture) string {
				return `UPDATE enrollment_tokens SET used_at = now(), used_by_node = '` + f.approved.NodeID + `' WHERE id = 'et_bound' AND used_at IS NULL AND revoked_at IS NULL`
			},
			func(f *revokeAllFixture) []string {
				return []string{fmt.Sprintf(newCred, "'pending', NULL", f.approved.Serial)}
			}},
		{"CreateToken", "api_clients",
			func(*revokeAllFixture) string {
				return `SELECT id, disabled_at FROM api_clients WHERE name = 'user' AND disabled_at IS NULL FOR SHARE`
			},
			func(*revokeAllFixture) []string { return []string{fmt.Sprintf(newToken, "cl_user")} }},
		{"BootstrapAdmin", "api_clients",
			func(*revokeAllFixture) string { return `LOCK TABLE api_clients IN SHARE ROW EXCLUSIVE MODE` },
			func(*revokeAllFixture) []string {
				return []string{`INSERT INTO api_clients (id, name, scopes) VALUES ('cl_late', 'late', '{admin}')`, fmt.Sprintf(newToken, "cl_late")}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRevokeAllFixture(t)
			ctx := context.Background()
			tx, err := f.pool.Begin(ctx)
			must(t, err)
			defer tx.Rollback(ctx)
			tag, err := tx.Exec(ctx, tc.check(f))
			must(t, err)
			if tag.RowsAffected() != 1 && tc.name != "BootstrapAdmin" {
				t.Fatalf("control: the check found %d rows, want 1", tag.RowsAffected())
			}
			done := make(chan error, 1)
			go func() { _, err := runRevokeAll(ctx, t, f.pool); done <- err }()
			waitForLock(ctx, t, f.pool, done, `relation = '`+tc.table+`'::regclass`)
			for _, sql := range tc.insert(f) {
				tag, err := tx.Exec(ctx, sql)
				must(t, err)
				if tag.RowsAffected() != 1 {
					t.Fatalf("inserted %d rows, want 1", tag.RowsAffected())
				}
			}
			must(t, tx.Commit(ctx))
			must(t, <-done)
			var valid int
			must(t, f.pool.QueryRow(ctx, stillValid).Scan(&valid))
			if valid != 0 {
				t.Errorf("%d credentials still valid, want 0", valid)
			}
		})
	}
}

// TestRevokeAllSQL_LateRequestsRefused: requests that start while the file holds its locks wait, then see
// the revocation. The file is held at its last lock, the audit lock, by another audited transaction.
func TestRevokeAllSQL_LateRequestsRefused(t *testing.T) {
	f := newRevokeAllFixture(t)
	ctx, r := context.Background(), f.repo
	tx, err := f.pool.Begin(ctx)
	must(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(x'4d434175646974'::bigint)`)
	must(t, err)
	done := make(chan error, 1)
	go func() { _, err := runRevokeAll(ctx, t, f.pool); done <- err }()
	waitForLock(ctx, t, f.pool, done, auditLockWait)

	_, hash, err := storage.NewAPIToken()
	must(t, err)
	var late []func() // read after the commit: a failed wait must not block the rollback
	for _, tc := range []struct {
		table string
		call  func() error
		want  error
	}{
		{"api_clients", func() error {
			return r.CreateToken(ctx, "user", &storage.APIToken{ID: "tok_late", Hash: hash}, time.Hour)
		}, storage.ErrClientDisabled},
		{"enrollment_tokens", func() error {
			return r.Enroll(ctx, f.unusedEnroll, "late", storagetest.NewTestCred(storagetest.EnrollNodeID(9)))
		}, storage.ErrEnrollTokenInvalid},
		{"node_credentials", func() error {
			return r.RenewNodeCredential(ctx, f.approved.Serial, storagetest.NewTestCred(f.approved.NodeID))
		}, storage.ErrCredentialNotApproved},
	} {
		res := make(chan error, 1)
		go func() { res <- tc.call() }()
		waitForLock(ctx, t, f.pool, done, `relation = '`+tc.table+`'::regclass`)
		late = append(late, func() {
			if err := <-res; !errors.Is(err, tc.want) {
				t.Errorf("late request on %s: %v, want %v", tc.table, err, tc.want)
			}
		})
	}
	must(t, tx.Commit(ctx))
	must(t, <-done)
	for _, check := range late {
		check()
	}
}

// TestRevokeAllSQL_DeadlockAllOrNothing: a transaction that holds the audit lock and then needs a table
// the file has locked is a deadlock. PostgreSQL aborts one of the two; the file does everything or nothing.
func TestRevokeAllSQL_DeadlockAllOrNothing(t *testing.T) {
	f := newRevokeAllFixture(t)
	ctx := context.Background()
	before := snapshotTables(ctx, t, f.pool)
	tx, err := f.pool.Begin(ctx)
	must(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(x'4d434175646974'::bigint)`)
	must(t, err)
	done := make(chan error, 1)
	go func() { _, err := runRevokeAll(ctx, t, f.pool); done <- err }()
	waitForLock(ctx, t, f.pool, done, auditLockWait)
	_, apiErr := tx.Exec(ctx, `SELECT 1 FROM api_clients`)
	must(t, tx.Rollback(ctx))
	fileErr := <-done
	t.Logf("file: %v; other transaction: %v", fileErr, apiErr)
	if (fileErr == nil) == (apiErr == nil) {
		t.Fatal("want exactly one side aborted")
	}
	if fileErr != nil {
		if got := changedTables(before, snapshotTables(ctx, t, f.pool)); len(got) != 0 {
			t.Errorf("the aborted file changed %v", got)
		}
		return
	}
	var valid int
	must(t, f.pool.QueryRow(ctx, stillValid).Scan(&valid))
	if valid != 0 {
		t.Errorf("%d credentials still valid, want 0", valid)
	}
}

// TestRevokeAllSQL_WaitsForOpenTransaction: a token whose insert has not committed yet when the file
// starts is revoked too.
func TestRevokeAllSQL_WaitsForOpenTransaction(t *testing.T) {
	f := newRevokeAllFixture(t)
	ctx := context.Background()
	tx, err := f.pool.Begin(ctx)
	must(t, err)
	defer tx.Rollback(ctx)
	_, hash, _ := storage.NewAPIToken()
	_, err = tx.Exec(ctx, `INSERT INTO api_tokens (id, client_id, token_hash, expires_at) VALUES ('tok_late', 'cl_user', $1, now() + interval '1 hour')`, hash)
	must(t, err)
	done := make(chan error, 1)
	go func() { _, err := runRevokeAll(ctx, t, f.pool); done <- err }()
	waitForLock(ctx, t, f.pool, done, `relation IN ('api_clients'::regclass, 'api_tokens'::regclass)`)
	must(t, tx.Commit(ctx))
	must(t, <-done)
	if _, err := f.repo.AuthenticateToken(ctx, hash); !errors.Is(err, storage.ErrTokenRevoked) {
		t.Fatalf("token committed during the run: %v, want ErrTokenRevoked", err)
	}
}

// TestRevokeAllSQL_MatchesSchema fails when a migration is added, until someone has checked whether it
// brings a new kind of credential: the version in the file is the newest migration, and the tables and
// credential-like columns are the ones reviewed for it.
func TestRevokeAllSQL_MatchesSchema(t *testing.T) {
	files, err := filepath.Glob("migrations/*.sql")
	must(t, err)
	slices.Sort(files)
	latest, err := strconv.Atoi(filepath.Base(files[len(files)-1])[:6])
	must(t, err)
	m := regexp.MustCompile(`v IS DISTINCT FROM (\d+)`).FindStringSubmatch(revokeAllSQL(t))
	if m == nil || m[1] != strconv.Itoa(latest) {
		t.Errorf("scripts/revoke-all-credentials.sql is for version %v, the newest migration is %d: review it for new credentials", m, latest)
	}
	pool, _ := setupTestPool(t)
	ctx := context.Background()
	if got, want := tableNames(ctx, t, pool), []string{"api_clients", "api_tokens", "assignment_cursor", "assignment_pass_state", "attempts", "audit_events",
		"enrollment_tokens", "job_events", "jobs", "node_credentials", "node_hardware", "node_telemetry", "nodes", "results", "schema_migrations", "worker_capacity", "workers"}; !slices.Equal(got, want) {
		t.Errorf("tables %v, reviewed %v", got, want)
	}
	// Not revoked on purpose: attempts.lease_token_hash is useless without a node certificate and
	// expires with its lease; jobs.payload is job history; the other two are content checksums.
	want := []string{"api_tokens.token_hash", "attempts.lease_token_hash", "enrollment_tokens.token_hash", "jobs.payload",
		"node_credentials.fingerprint_sha256", "node_hardware.content_hash", "schema_migrations.sha256_checksum"}
	got := queryStrings(ctx, t, pool, `SELECT table_name || '.' || column_name FROM information_schema.columns WHERE table_schema = current_schema()
		AND (data_type = 'bytea' OR column_name ~ 'token|hash|secret|passw|finger|cred|cert|key|checksum') ORDER BY 1`)
	if !slices.Equal(got, want) {
		t.Errorf("credential-like columns %v, reviewed %v", got, want)
	}
}
