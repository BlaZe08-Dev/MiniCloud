# Review V3-GATE-G1

Commit reviewed: `74e9196` (`agent/claude/V3-gate-g1`)
Auditor: Gemini (`agent/gemini/V3-gate-g1-audit`)
Verdict: **CHANGES REQUIRED** (1 Blocker SQL race found by `TestAudit_RevokeAllSQL_ConcurrentOpsAndExpiredRows`; O1 and O2 fixed in `docs/runbooks/coordinator-compromised.md`)

## 1. Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `TestRevokeAllSQL_NoOldCredentialWorks`, `TestRevokeAllSQL_RefusesOtherSchemaVersion`, `TestRevokeAllSQL_WaitsForOpenTransaction`, `TestRevokeAllSQL_MatchesSchema` pass | `go test -v -race -run 'TestRevokeAllSQL_NoOldCredentialWorks\|TestRevokeAllSQL_RefusesOtherSchemaVersion\|TestRevokeAllSQL_WaitsForOpenTransaction\|TestRevokeAllSQL_MatchesSchema' ./internal/storage/postgres/` | 4 passed, 0 failed (`3.660s`) | yes |
| `make test-compat COMPAT_TAG=v1.4.0` passes | `flock ~/.minicloud-heavy.lock make test-compat COMPAT_TAG=v1.4.0` | `PASS: test-compat v1.4.0 (schema minicloud_gemini_test.compat_v1_4_0_151451 at this tree's latest migration)` | yes |
| `v1.4.0` ignores `MINICLOUD_AUTH_MODE` | `git grep -n "MINICLOUD_AUTH_MODE" v1.4.0` | no matches (confirmed by reading `v1.4.0`) | yes |
| README "From a clean checkout" passes in a new clone | Isolated clone `~/mc-clean-audit`, port `55434`, `minicloud-audit-clean` | `make db-up`, `make build`, `./bin/migrate` (16 migrations), `make demo`, PG `echo` job `SUCCEEDED`, `make gate` (`PASS 1232 SKIP 273 FAIL 0`), `make db-down` — all exited 0 | yes |

## 2. Runbook fixes applied (O1, O2)

- **O1 (Medium, fixed in `docs/runbooks/coordinator-compromised.md`):** Moved GitHub password change, session termination, token/SSH-key revocation, and recent commit/PR/tag inspection **before** `git clone` in Step 3 (from a clean device), noting honestly that Git tags in this repository are not signed and explaining how to verify `<release tag>` from a source outside Zorin (such as a clone on Mint via `git rev-parse <release tag>^{commit}` or a saved `SHA256SUMS.txt`). Kept a short cross-reference in Step 8.
- **O2 (Low, fixed in `docs/runbooks/coordinator-compromised.md`):** Added removal/verification of Zorin's SSH key in Mint's `~/.ssh/authorized_keys` to Step 1 (and its "It worked when" check), leaving only new key creation in Step 8.

## 3. Findings

- **F-V3-gate-g1-audit-1 (Blocker)** — `scripts/revoke-all-credentials.sql:25`, `internal/storage/postgres/enroll.go` (`RenewNodeCredential`), **[executed]**:
  - **Evidence:** During `flock ~/.minicloud-heavy.lock make test-db`, `TestAudit_RevokeAllSQL_ConcurrentOpsAndExpiredRows` (`internal/storage/postgres/zz_audit_v3_gate_g1_test.go:114`) failed with:
    `zz_audit_v3_gate_g1_test.go:114: renewed cred before SQL must be revoked, got <nil>`
  - **Root cause:** `scripts/revoke-all-credentials.sql` takes `LOCK TABLE api_clients, api_tokens, enrollment_tokens, node_credentials IN EXCLUSIVE MODE`. In PostgreSQL, `EXCLUSIVE` does **not** conflict with `ACCESS SHARE` (`SELECT`). `RenewNodeCredential` reads `node_id` and checks `SELECT EXISTS (... FROM node_credentials WHERE serial = $1 AND state = 'approved' AND revoked_at IS NULL AND not_after > now())` under `ACCESS SHARE`, `revoke-all-credentials.sql` acquires `EXCLUSIVE`, revokes all existing rows, and commits; then `RenewNodeCredential` inserts the new `approved` credential and commits, leaving a valid node credential after the SQL reports `still_valid = 0`.
  - **Suggested fix (for Claude):** Change `LOCK TABLE api_clients, api_tokens, enrollment_tokens, node_credentials IN EXCLUSIVE MODE;` to `LOCK TABLE api_clients, api_tokens, enrollment_tokens, node_credentials IN ACCESS EXCLUSIVE MODE;`. `ACCESS EXCLUSIVE` conflicts with `ACCESS SHARE`, so `revoke-all-credentials.sql` waits for any in-flight `SELECT` transaction to finish before revoking, and blocks new `SELECT`s until it commits.
- **F-V3-gate-g1-audit-2 (Minor)** — `docs/security/v3-gate.md`, **[confirmed by reading]**:
  - In `G-24`, the second sub-row still says `"will change on the coordinator side (V3-5k)"` and `question 3` / `question 7` labels remain in the status column even though V3-5k is merged (PR #190) and Section 8 answers those questions.

## 4. SQL, migrations, and concurrency audit

- **All 16 migrations read (`000001`–`000017`, `000015` unused):** Credential-bearing tables are `api_clients`, `api_tokens`, `enrollment_tokens`, and `node_credentials`. `attempts.lease_token_hash` is intentionally excluded (useless without a node cert when auth is `on`, and expires with the lease). No credential table was missed.
- **Audit rows:** Verified against `internal/storage/postgres/auth.go` (`DisableClient`, `RevokeToken`) and `internal/storage/postgres/enroll.go` (`RevokeEnrollToken`, `RevokeNode`) — event names and `details` JSON match. `pg_advisory_xact_lock(x'4d434175646974'::bigint)` matches `auditInsertLockID` (`0x4d434175646974` in `internal/storage/postgres/audit.go`) and is acquired after `LOCK TABLE` in lock order.
- **Audit tests added (`agent/gemini/V3-gate-g1-audit`, `internal/storage/postgres/zz_audit_v3_gate_g1_test.go`):**
  - `TestAudit_RevokeAllSQL_ConcurrentOpsAndExpiredRows`: **FAIL** in `make test-db` (caught `F-V3-gate-g1-audit-1` above).
  - `TestAudit_RevokeAllSQL_NoOnErrorStop_Schema16`: **PASS** (simulates `psql` without `ON_ERROR_STOP=1` on schema 16; `BEGIN` -> `DO $$ RAISE EXCEPTION` -> `LOCK TABLE` hits `25P02` -> `COMMIT` rolls back with zero table changes).

## 5. Mutation proofs (7 killed, 1 informative survivor)

Run in throwaway worktree `~/mc-mut-gemini` at `74e9196` (removed afterwards):

| Mutant | Change to `scripts/revoke-all-credentials.sql` | Result |
|---|---|---|
| M1 | Omit `api_tokens` from `LOCK TABLE` | SURVIVED (FK on `api_clients` already holds `ROW SHARE`) |
| M2 | Remove `WHERE disabled_at IS NULL` on `api_clients` | KILLED (`TestRevokeAllSQL_NoOldCredentialWorks`) |
| M3 | Remove `WHERE revoked_at IS NULL` on `api_tokens` | KILLED (`TestRevokeAllSQL_NoOldCredentialWorks`) |
| M4 | Remove `WHERE revoked_at IS NULL` on `enrollment_tokens` | KILLED (`TestRevokeAllSQL_NoOldCredentialWorks`) |
| M5 | Remove `WHERE revoked_at IS NULL` on `node_credentials` | KILLED (`TestRevokeAllSQL_NoOldCredentialWorks`) |
| M6 | Change `IF v IS DISTINCT FROM 17 THEN` to `IF v < 17 THEN` | KILLED (`TestRevokeAllSQL_RefusesOtherSchemaVersion`) |
| M7b | Change `IF v IS DISTINCT FROM 17 THEN` to `IF v > 17 THEN` | KILLED (`TestRevokeAllSQL_RefusesOtherSchemaVersion`) |
| M8 | Remove `BEGIN;` | KILLED (`TestRevokeAllSQL_NoOldCredentialWorks`) |

## 6. Runbooks, README clean checkout, and `v3-gate.md`

- **Runbooks:** Verified `docs/runbooks/coordinator-compromised.md`, `restore.md` (D2–D6), `coordinator.md` (Sections 1–3), `worker-distrust.md`, and `deployments/systemd/` unit names, CLI flags (`worker distrust`, `ca init`, `ca issue-server`, `admin bootstrap`), file modes/owners, and secrets-off-cmdline.
- **README clean checkout:** Executed in `~/mc-clean-audit` with isolated Compose project `minicloud-audit-clean`, container `minicloud-postgres-audit-clean`, port `55434`, volume `minicloud_pgdata_audit_clean`. All steps passed; clone and container removed (`make db-down` + `rm -rf ~/mc-clean-audit`). Volume `minicloud_pgdata_audit_clean` remains for owner cleanup (`docker volume rm minicloud_pgdata_audit_clean`).
- **`docs/security/v3-gate.md`:** B1–B5 "Closed" and all "met" rows match merged PRs (`#190`, `#191`), run records, and `docs/security/findings.md` (no unfixed High/Critical findings).
