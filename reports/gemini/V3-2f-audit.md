Task: V3-2f-audit
Branch: agent/gemini/V3-2f-audit
Work tip (last commit before this report): afc4a2d
Date: 2026-12-15

# Review V3-2f
Commit reviewed: `48fe53d` (`origin/agent/claude/V3-2f`, work tip `820794c`)
Verdict: APPROVE

## Handoff claims re-run (each claim, the command, real output, match yes/no)
- `make test-docs`: `go test ./tests/docs` -> `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.791s` (match: yes).
- `make gate`: `PASS 1004 SKIP 249 FAIL 0`, `DB COVERAGE OK: 790 database skips, each in exactly one target`, `GATE PASSED` (match: yes).
- `flock ~/.minicloud-heavy.lock make test-db`: `PASS 400 SKIP 0 FAIL 0`; includes `TestConformance_Audit (1.39s)`, `TestMigration000015_UpgradeAddsAuditEvents (0.25s)`, `TestAuditLeakScan_V32FlowRealBinariesPostgres (2.21s)`, `TestEnrollE2E_RealBinariesPostgres (3.07s)` (match: yes).
- `flock ~/.minicloud-heavy.lock make test-security`: `PASS 84 SKIP 0 FAIL 0` (match: yes).
- Mutation proofs (4 re-run in throwaway worktree `~/mc-mut-gemini`, removed afterwards; all failed under mutation and passed after restore):
  1. **M4 (startup accepting 1h):** `sed -i 's/r < MinAuditRetention/r < 0/' internal/config/config.go` -> `go test -v -run TestConfig_AuditRetention ./internal/config/` failed (`MUTANT_EXIT=1`) on `1h`, `24m`, `23h59m59s`, `1ns` in both `off` and `on` modes; restored -> passed (`0.004s`) (match: yes).
  2. **P1 (missing audit row):** removed `insertAudit` in `ApproveNodeCredential` (`internal/storage/postgres/enroll.go`) -> `TestConformance_Audit/EveryActionOneRowNoSecret` failed (`P1_EXIT=1`) missing `node.approved` (match: yes).
  3. **P5 (secret in details):** added `hex.EncodeToString(tok.Hash)` to `AuditTokenCreated` details (`internal/storage/postgres/auth.go`) -> `TestConformance_Audit/EveryActionOneRowNoSecret` failed (`P5_EXIT=1`, `audit.go:150: audit rows hold secret material`) (match: yes).
  4. **P3 (retention boundary):** changed `retention.Microseconds()` to `(retention + 1000*time.Hour).Microseconds()` (`internal/storage/postgres/audit.go`) -> `TestConformance_Audit/RetentionDeletesOnlyOlderRowsInBatches` failed (`P3_EXIT=1`, `first batch: 0 <nil>, want 2`) (match: yes).

## Audit checklist (10 checks)

1. **Coverage (executed + confirmed by code reading):**
   Every action in ADR-0025 Section 9.1 writes exactly one `audit_events` row in the same transaction (`postgres`) or under the same `r.mu.Lock()` (`inmemory`) as the state change:
   - `admin.bootstrap` (`BootstrapAdmin` in `internal/storage/postgres/auth.go:209` and `inmemory_auth.go:170`)
   - `client.created` (`CreateClient` in `internal/storage/postgres/auth.go:69` and `inmemory_auth.go:63`)
   - `client.disabled` (`DisableClient` in `internal/storage/postgres/auth.go:93` and `inmemory_auth.go:83`; `RETURNING disabled_at = now()` / `c.DisabledAt == nil` ensures repeated disable writes no row)
   - `token.created` (`CreateToken` in `internal/storage/postgres/auth.go:115` and `inmemory_auth.go:100`)
   - `token.revoked` (`RevokeToken` in `internal/storage/postgres/auth.go:161` and `inmemory_auth.go:130`; repeated revoke writes no row)
   - `enroll_token.created` (`CreateEnrollToken` in `internal/storage/postgres/enroll.go:31` and `inmemory_enroll.go:42`)
   - `enroll_token.revoked` (`RevokeEnrollToken` in `internal/storage/postgres/enroll.go:48` and `inmemory_enroll.go:53`; repeated revoke writes no row)
   - `node.enrolled` (`Enroll` in `internal/storage/postgres/enroll.go:96` and `inmemory_enroll.go:80`; actor is `enroll_token:<tokenID>`)
   - `node.approved` (`ApproveNodeCredential` in `internal/storage/postgres/enroll.go:207` and `inmemory_enroll.go:148`)
   - `node.renewed` (`RenewNodeCredential` in `internal/storage/postgres/enroll.go:142` and `inmemory_enroll.go:103`)
   - `node.revoked` (`RevokeNode` in `internal/storage/postgres/enroll.go:229` and `inmemory_enroll.go:167`; writes `was_pending` and `credentials_revoked` only when `n > 0`)
   - `container.submitted` (`SubmitJob` in `internal/storage/postgres/repository.go:638` and `inmemory.go:449` when `job.TaskType == storage.ContainerTaskType`)
   Refused actions return before `insertAudit` / `auditLocked` or roll back the transaction, writing zero rows (`TestConformance_Audit/RefusedActionWritesNoRow`).
   Route walk (`internal/api/server.go:154-188`):
   - Admin routes: `POST /v1/admin/clients` (`client.created`), `POST /v1/admin/clients/{id}/disable` (`client.disabled`), `POST /v1/admin/tokens` (`token.created`), `POST /v1/admin/tokens/{id}/revoke` (`token.revoked`), `POST /v1/admin/enroll-tokens` (`enroll_token.created`), `POST /v1/admin/enroll-tokens/{id}/revoke` (`enroll_token.revoked`), `POST /v1/admin/nodes/{node_id}/approve` (`node.approved`), `POST /v1/admin/nodes/{node_id}/revoke` (`node.revoked`); `GET` routes (`clients`, `tokens`, `nodes/credentials`, `audit`) are read-only and write no audit row.
   - Enroll routes: `POST /v1/enroll` (`node.enrolled`), `POST /v1/enroll/renew` (`node.renewed`), `GET /v1/enroll/status` (read-only, no audit row).
   - Node/worker routes: `POST /v1/workers/register`, `POST /v1/workers/{id}/heartbeat`, `POST /v1/workers/{id}/poll`, `POST /v1/jobs/{id}/attempts/{attempt_id}/result`, `POST /v1/jobs/{id}/attempts/{attempt_id}/renew`, `POST /v1/jobs/{id}/attempts/{attempt_id}/decline`, `POST /v1/nodes/register`, `POST /v1/nodes/{node_id}/telemetry`, `GET /v1/nodes`, `GET /v1/nodes/{node_id}` produce no `audit_events` row (result/decline record `job_events`).
   No ADR-0025 Section 9.1 audited action is missing.

2. **Atomicity (executed):**
   Verified with a temporary fault-injection test (`TestAuditProbe_AtomicityRollsBackOnAuditInsertFailure` in `~/mc-mut-gemini`, removed afterwards) adding `ALTER TABLE audit_events ADD CONSTRAINT audit_fault_check CHECK (target <> 'cl_atom' AND event <> 'node.approved')`:
   - `CreateClient` failed with `SQLSTATE 23514` and `SELECT count(*) FROM api_clients WHERE id = 'cl_atom'` returned `0`.
   - `ApproveNodeCredential` failed with `SQLSTATE 23514` and `node_credentials.state` remained `'pending'`.
   Passed in `0.275s`.

3. **No secrets (executed + confirmed by code reading):**
   `TestAuditLeakScan_V32FlowRealBinariesPostgres` passed (`2.21s`). `leakHits` (`tests/integration/audit_leakscan_e2e_pg_test.go:28`) scans coordinator logs, `mc` stdout/stderr (excluding the two one-time create replies), `audit_events`, and `job_events` for `secrets` plus `mct_`, `mce_`, `"PRIVATE KEY"`, and `"CERTIFICATE REQUEST"`, with a positive control verifying each planted secret and marker is detected.
   The 15 planted secrets in `secrets` (lines 292-293) are: `adminTok` (admin bootstrap token), `ciTok` (API token), `enrollTok` (enrollment token), `plantedAPI`, `plantedEnroll`, `"mct_malformed-secret-value"`, `lease` (lease token), 4 SHA-256 hex digests (`adminTok`, `ciTok`, `enrollTok`, `lease`), 2 node private key PEM bodies (`keyPEM`, `newKey`), and 2 CSR PEM bodies (`csrPEM`, `newCSR`). Note: `ca.key` and `server.key` base64 bodies and public certificates are not in `secrets`, though `"PRIVATE KEY"` catches any PEM private key header in scanned text.

4. **Auth-failure logging (OD-43 A) & F-V3-2f-2 (confirmed by code reading + executed tests):**
   `internal/api/audit.go` (`failureLog`, `AuthFailureLogInterval = 10s`) logs only fixed cause strings, route pattern, `count`, and `r.RemoteAddr` via `slog.Warn` — never credentials, raw paths, or `audit_events` rows (`TestAudit_AuthFailureLogSampled`, `TestFailureLog_OneLinePerCausePerInterval`).
   **F-V3-2f-2 assessment:** A burst that stops after the first logged line (`count=1`) leaves its suppressed count unlogged until that same cause fails again (potentially hours/days later, or lost on restart). It is minor because the first failure is already logged immediately, but if burst magnitude matters for incident triage, the smallest fix (~10 lines) is a `Flush()` method on `failureLog` (logging any `cause` with `count > 0` after `AuthFailureLogInterval` or at shutdown) called from `Server.Shutdown` and/or a periodic ticker.

5. **Retention (OD-44 C) & 100k-row cost (executed + confirmed by code reading):**
   - Config (`internal/config/config.go`): unset/`""`/`0`/`0s` -> keep forever; `< 24h`, negative, or unparsable -> refuses startup in both `off` and `on` modes (`TestConfig_AuditRetention`).
   - Sweeper (`internal/coordinator/sweeper.go:198`): `sweepAuditEvents` runs after lease sweep in its own statement, batch `AuditRetentionBatch = 1000`, `DELETE FROM audit_events WHERE id IN (SELECT id FROM audit_events WHERE at < now() - $1 * interval '1 microsecond' ORDER BY at LIMIT $2)` (`internal/storage/postgres/audit.go:61`). Boundary verified by `TestConformance_Audit/RetentionDeletesOnlyOlderRowsInBatches` and `TestCoordinator_LeaseSweeper_AuditRetentionStep`.
   - **100k-row measurement (executed once in `~/mc-mut-gemini`):** inserted 100,000 rows (50,000 older than 48h, 50,000 newer than 1h) and ran `DeleteExpiredAuditEvents(ctx, 24*time.Hour, 1000)` -> `100k rows: deleted 1000 in 4.411851ms, remaining 99000` (`0.50s` total test). Fast via `idx_audit_events_at`.

6. **Actor in `job_events` (confirmed by code reading + executed tests):**
   `SubmitJob` and `CancelJob` record `details.actor_client_id` via `storage.ActorClientDetails` when `ActorFrom(ctx).Kind == ActorClient` (and leave details unchanged when auth is off). Checked all `JobEventType` constants in `internal/domain/events.go`: all other events (`JOB_QUEUED`, `JOB_DISPATCHED`, `JOB_COMPLETED`, `JOB_FAILED`, `JOB_RETRYING`, `LEASE_EXPIRED`, `JOB_ASSIGNED*`, `JOB_DECLINED`, `JOB_UNPLACEABLE`, `DIAGNOSTIC_LATE_RESULT`) are coordinator/worker internal transitions (worker ID already recorded where applicable). No other job event needs `actor_client_id`.

7. **`GET /v1/admin/audit` and `mc admin audit` (confirmed by code reading + executed tests):**
   Route registered as `adminRoute` (`internal/api/server.go:183`), returning 403 for non-admin tokens and 401 without a token (`TestAudit_ReadRoute`). `since` validates Go duration >= 0 (400 otherwise); `limit` validates `1..1000`, default `100` (400 otherwise). Ordered newest first (`ORDER BY at DESC, id DESC`). `mc admin audit [--since] [--limit]` validates flags locally and prints `AT`, `EVENT`, `ACTOR`, `TARGET`, `DETAILS` with no secrets (`TestMC_AdminAudit`).

8. **Migration `000015` (confirmed by code reading + executed tests):**
   `internal/storage/postgres/migrations/000015_audit_events.sql` is forward-only, creates `audit_events` and `idx_audit_events_at (at)` on the new empty table with no locks on existing tables (`job_events` untouched). `TestMigration000015_UpgradeAddsAuditEvents` passes (`0.25s`).

9. **F-V3-2f-1 (table editable by a DB user with write access):**
   Agreed: accepted V3 risk (code-only append-only); trigger / `REVOKE UPDATE, DELETE` hardening belongs in V3-5.

## Findings
No new blocker or major findings. Existing minor findings F-V3-2f-1 (accepted V3 risk, V3-5 candidate) and F-V3-2f-2 (unlogged trailing burst count until next failure of same cause; optional small `Flush()` fix noted above) are already recorded in `reports/claude/V3-2f.md`.

## Attacks attempted that did NOT find issues
- Forged actor / direct `SubmitJob` or `CancelJob` without middleware: context actor defaults to `system`, never `client` (`TestAudit_EveryActionThroughTheAPI`).
- Non-admin / unauthenticated access to `GET /v1/admin/audit` and `mc admin audit`: returns 403 / 401 with no event leakage (`TestAudit_ReadRoute`, `TestMC_AdminAudit`).
- Auth-failure flood into `audit_events`: 25 failed auth attempts produced 0 rows in `audit_events` (`TestAudit_AuthFailureLogSampled`).
- Repeated `DisableClient`, `RevokeToken`, `RevokeEnrollToken`, `RevokeNode`: idempotent 200, 0 extra audit rows (`TestConformance_Audit/EveryActionOneRowNoSecret`).
- Transaction rollback on `audit_events` insert failure: `CreateClient` and `ApproveNodeCredential` rolled back cleanly (`TestAuditProbe_AtomicityRollsBackOnAuditInsertFailure`).

## Tests added
None (all checks passed with existing tests and temporary throwaway probes in `~/mc-mut-gemini`, removed after execution).
