Task: V3-GATE-G1
Branch: agent/claude/V3-gate-g1
Work tip (last commit before this report): 31dc3b9
Date: 2026-12-23

# Handoff V3-GATE-G1

Branch / last commit: `agent/claude/V3-gate-g1`, `31dc3b9`, from `origin/main` `8970e7e`, merged with `c55d04d` (V3-5k and V3-GATE-DOCS). Auditor: Gemini.

**Result: B2, B3 and B4 are closed. B1 and B5 closed with the merges, so only B6 is open: all suites on one release commit.** The gate itself was not run. Full run record: `docs/runs/2026-12-23-v3-gate-g1.md`.

**Needs the owner:** two empty test volumes are left on Zorin, because the repository's guard hook does not let an agent delete volumes. Remove them with `docker volume rm minicloud_pgdata_clean minicloud_pgdata_clean2`. Everything else I created is removed.

## What changed

- `scripts/revoke-all-credentials.sql` (new): one transaction, refuses any schema version but 17, prints a table of what it revoked, writes audit events, leaves job history alone.
- `docs/runbooks/coordinator-compromised.md` (new): 11 steps, each with "It worked when". Linked from the runbook index, `restore.md` and `worker-distrust.md`.
- `internal/storage/postgres/revoke_all_sql_test.go` (new): 4 tests.
- `README.md`: "From a clean checkout" corrected; readiness wait added to "Quick start".
- `Makefile`: `COMPAT_TAG ?= v1.4.0`; `make db-up` prints the real port. `scripts/test-compat.sh`: comment.
- `docs/release/RELEASE_CHECKLIST.md`: `v1.4.0`, schema 11 to 17, and the rollback warning below.
- `docs/security/v3-gate.md` (ten answers, statuses), `docs/security/threat-model.md` (AM-15 row), ADR-0028 (build record), `docs/agents/TASKS.md`.

## A. Coordinator compromised (B4)

**Tables checked for credentials.** Revoked: `api_clients`, `api_tokens`, `enrollment_tokens`, `node_credentials`. Not revoked, on purpose: `attempts.lease_token_hash` (useless without a node certificate when authentication is on, and it expires with its lease), `jobs.payload` (history), `node_hardware.content_hash` and `schema_migrations.sha256_checksum` (checksums). No credentials: `assignment_cursor`, `assignment_pass_state`, `audit_events`, `job_events`, `jobs`, `node_telemetry`, `nodes`, `results`, `workers`, and the view `worker_capacity`.

**Rehearsal** with real binaries on one machine: 0 failed checks, 18 s. Distrust, restore, new CA, SQL, new admin, new enrollment, job `SUCCEEDED`. Before the SQL the restored database accepted the old tokens (200); after it, 401.

**Deviations from ADR-0028 Section 20.4:** `ca init` runs without `--force`, because a rebuilt machine has no old CA. The dump is chosen by the time machine 2 received it, because a hacked machine 1 chooses the file names.

## B. Rollback to v1.4.0 (B3)

`make test-compat COMPAT_TAG=v1.4.0`: PASS twice (before and after merging `main`), 1 run each, 0 skipped, 4.2 s, schema 11 to 17.

**What a rollback cannot do: keep authentication.** `v1.4.0` ignores `MINICLOUD_AUTH_MODE=on`. Started on loopback with that setting, it answered `GET /v1/workers` with 200 and `POST /v1/jobs` with 201 over plain HTTP without a token. On `0.0.0.0:8443` it would be open to the network. The checklist now says to bind to loopback first; the release notes should say it too.

## C. README from a clean clone (B2)

| Run | Time | Result |
|---|---|---|
| 1, text as it was | 22:15:38 to 22:15:46 | FAIL |
| 2, corrected text, new clone | 22:20:04 to 22:21:12 (68 s) | PASS, `make db-up`, `./bin/migrate`, PostgreSQL job and `make gate` included |

Five errors fixed: `GOTOOLCHAIN=local` missing, password told for one of three places, no wait for readiness, wrong `awk` pattern for the job ID, and isolation settings that `make db-down` would not have seen. Run 2 used another volume name than the README, because the first volume could not be deleted. During the readiness wait `curl` may print one "Failed to connect" line before it succeeds; the README does not mention this.

## Tests added

All in `internal/storage/postgres/revoke_all_sql_test.go`, run by `make test-db`:

| Test | Property |
|---|---|
| `TestRevokeAllSQL_NoOldCredentialWorks` | No old token, certificate or enrollment token works; a new bootstrap and enrollment do; a second run changes nothing; job history stays |
| `TestRevokeAllSQL_RefusesOtherSchemaVersion` | Older, newer and foreign databases are refused, unchanged |
| `TestRevokeAllSQL_WaitsForOpenTransaction` | A credential created in an open transaction is not missed |
| `TestRevokeAllSQL_MatchesSchema` | Fails when a migration is added until someone reviews the SQL |

Mutation proofs, in a throwaway worktree: 13 of 13 mutants killed; the unchanged file passes before and after.

## Commands run

| Command | Result |
|---|---|
| `make gate` (on `31dc3b9`) | `PASS 1232 SKIP 273 FAIL 0`, `DB COVERAGE OK`, `GATE PASSED`, 52 s |
| `flock ~/.minicloud-heavy.lock make test-db` (on `31dc3b9`) | PASS 426, SKIP 0, FAIL 0, exit 0; 9 min 38 s including any wait for the lock |
| `go test -race -run TestRevokeAllSQL ./internal/storage/postgres/` | ok |
| `make test-docs` | ok on `31dc3b9`; run again after this report, before the push |

Not run: `make test-security`, `make test-docker`, `make test-mixed-fleet`, `make test-stress`. They belong to the gate run (B6).

## Known gaps

- Nothing was tried on Mint or with `sudo`. In the runbook, network isolation, `smbpasswd`, choosing a dump from `archive/`, reinstalling, systemd, Prometheus, the backup mover and the audit puller reset are `[Not run]`.
- The rehearsal took the dump with `pg_dump` directly, because `scripts/backup-db.sh` accepts only the live container name, and it used a throwaway container instead of `make db-up`.
- The README was not tried on a machine without cached Go modules and Docker images, nor with the default instance on port 5433.
- The time a real recovery takes is still an estimate.

Open questions for the orchestrator: none.

## Security review

- **Assumptions challenged:** that a restored database is safe once the CA is new. It is not: API tokens do not depend on the CA, and the old ones answered 200 until the SQL ran [executed].
- **Attacks tried, all refused:** old admin token, old person's token, attacker-made admin token, unused old enrollment token, stolen node certificate and key, enrolling against the distrusted CA [executed, rehearsal]; the same credential kinds at the storage layer in `TestRevokeAllSQL_NoOldCredentialWorks`; a credential created while the SQL runs in `TestRevokeAllSQL_WaitsForOpenTransaction` [executed].
- **Not tested:** a dump that the attacker changed before machine 2 received it. The runbook handles it only by choosing an older dump [designed, not executed].
- **Finding, Medium, rollback only:** `v1.4.0` ignores `MINICLOUD_AUTH_MODE=on` [executed]. It cannot be fixed in a released version; it is documented in the checklist and disclosed in G-34.
- **Accepted:** the SQL's audit events carry the actor `cli`, like other local commands. Anyone with database access can write such rows [confirmed by code reading].
