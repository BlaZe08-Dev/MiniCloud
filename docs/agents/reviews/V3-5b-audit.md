# Review V3-5b
Commit reviewed: `0d6eb6f` (`origin/agent/claude/V3-5b`, merged with `origin/main` `b73ae20` at `d2b0b61`)
Verdict: APPROVE (with runbook/index fixes applied on `agent/gemini/V3-5b-audit` at `d4e706b`; 0 script bugs found)

## Handoff claims re-run
| Claim | Command | Real output | Match |
|---|---|---|---|
| `TestBackupScript_RealDumpOwnTestDatabase` and `TestRestoreDrill_RealOwnTestDatabase` pass on real PostgreSQL/Docker | `(set -a; . ./.env; set +a; flock ~/.minicloud-heavy.lock go test -v -count=1 -run 'TestBackupScript_RealDumpOwnTestDatabase\|TestRestoreDrill_RealOwnTestDatabase' ./tests/integration)` | `PASS TestBackupScript_RealDumpOwnTestDatabase (2.39s)`, `PASS TestRestoreDrill_RealOwnTestDatabase (5.89s)` | yes |
| `go test -race` (DB URL unset) passes | `env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...` | `PASS 1164 SKIP 265 FAIL 0` | yes |
| `make test-db` passes | `flock ~/.minicloud-heavy.lock make test-db` | `PASS 420 SKIP 0 FAIL 0` | yes |
| `make test-docs` passes | `make test-docs` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.911s` | yes |

## Findings
- **F-V3-5b-audit-1 (minor, fixed on audit branch in `d4e706b`)** — `docs/runbooks/restore.md` Part B2 (`pg_restore` without `--no-owner --no-privileges`):
  - **Evidence (executed in throwaway container `minicloud-audit-rb2`):** Restoring a dump created by `POSTGRES_USER=oldowner` into a new container with `POSTGRES_USER=newowner` (Part D new-machine case) failed with `pg_restore: error: could not execute query: ERROR: role "oldowner" does not exist` (`exit=1`). Adding `--no-owner --no-privileges` (matching `scripts/restore-drill.sh`) succeeded (`exit=0`).
  - **Fix applied:** Added `--no-owner --no-privileges` to Part B2 in `docs/runbooks/restore.md` with an explanation.
- **F-V3-5b-audit-2 (minor, fixed on audit branch in `d4e706b`)** — `docs/runbooks/restore.md` Parts B, C, D and `docs/runbooks/README.md` needed `V3-5d` alignment:
  - **Evidence (confirmed by code/doc reading):** `docs/runbooks/README.md` still listed `restore.md` as `(planned, slice V3-5b — not on main yet)` and lacked the "New disk or new machine" row; `docs/runbooks/restore.md` still pointed to `remote-worker.md` for coordinator settings/CA instead of `coordinator.md` (`/etc/minicloud/coordinator.service.env`, `/etc/minicloud/tls/`, `systemd-run --uid=minicloud`).
  - **Fix applied:** Updated `docs/runbooks/restore.md` (Parts B4, B5, C3, D, D2, D7) to reference `coordinator.md`, and updated `docs/runbooks/README.md` to link `restore.md` and add the new-disk/new-machine row.

## Adversarial checks executed
1. **Snapshot & `\if :SHELL_ERROR` on real PostgreSQL (throwaway container `minicloud-audit-pg`):**
   - `pg_dump` fails to start (`pg_dump-nonexistent`): `psql` hit `\if :SHELL_ERROR` -> `ERROR: invalid input syntax for type integer: "pg_dump failed"`, `exit_code=3`.
   - `pg_dump` dies halfway (`kill -9` after 512 bytes): `psql` hit `\if :SHELL_ERROR` -> `exit_code=3`.
   - `backup-db.sh` failure cases (`TestBackupScript_Audit_FailureCasesLeaveNoFinalFile`): `pg_dump_fails_to_start`, `pg_dump_dies_halfway`, `psql_killed_after_counts`, and `target_disk_full_ulimit` (`ulimit -f 1`) all exited non-zero and left zero `minicloud-*` files.
2. **Archive byte-completeness (`split_dump`) on ~24.5 MB DB with `pg_dump --verbose` warnings:**
   - `direct_bytes=24470357`, `split_bytes=24470357`, `direct_sha=4711ac4994524a9c2f6092f583d6737f1bde0d6bb2c56201ce2dcf18f6d03a1f` == `split_sha`, `stderr_lines=50`, `pg_restore --list: OK`.
3. **Drill safety, `SIGTERM`/`Ctrl-C`, and `--no-counts` (`TestRestoreDrill_Audit_NoCountsStillChecksEverythingElse`, `TestRestoreDrill_Audit_SIGTERMAndCtrlCAtSteps`):**
   - `--no-counts` still failed on wrong checksum (`checksum mismatch`), wrong schema (`schema version|migrations is`), and missing job history (`3 jobs have no job_events`), leaving no container and an empty drill dir.
   - `SIGTERM` during `pg_isready` wait and during `pg_restore` exited `143` with `FAIL restore drill: terminated`, leaving no container and an empty drill dir.
4. **Runbook Parts B, C, and D3 rehearsal** (throwaway containers `minicloud-audit-rb1`/`rb2`, **not** the live container; owner's real run stays `[Not run]`):
   ```text
   === D3 empty-database check ===
   0
   === B2 WITHOUT --no-owner on different POSTGRES_USER (expected to fail) ===
   pg_restore: error: could not execute query: ERROR:  role "oldowner" does not exist
   Command was: ALTER TABLE public.api_clients OWNER TO oldowner;

   b2_without_no_owner_exit=1
   === B2 WITH --no-owner --no-privileges ===
   b2_with_no_owner_exit=0
   === B3 paste | diff ===
   COUNTS OK
   === B4 rename swap ===
   ALTER DATABASE
   ALTER DATABASE
   === B5 migrate ===
   Database is already up to date. 0 migrations applied.
   === Part C break-glass G1 ===
                id              |   name    |          created_at          
   -----------------------------+-----------+------------------------------
    cl_d58fd951023a3004e0bd3972 | old-owner | 2026-12-22 21:26:30.72361+00
   (1 row)

   UPDATE 1
   600 48
   ```
5. **Mutation proofs** (4 KILLED in `~/mc-mut-gemini`, removed afterward):
   - `AM2` (checksum check disabled in `restore-drill.sh`): KILLED by `TestRestoreDrill_Audit_NoCountsStillChecksEverythingElse/wrong_checksum_fails`.
   - `AM3` (job history check disabled in `restore-drill.sh`): KILLED by `TestRestoreDrill_Audit_NoCountsStillChecksEverythingElse/missing_job_history_fails`.
   - `AM4` (`TERM` trap removed in `restore-drill.sh`): KILLED by `TestRestoreDrill_Audit_SIGTERMAndCtrlCAtSteps/sigterm_during_ready_wait`.
   - `AM5` (`MINICLOUD_PG_CONTAINER` guard disabled in `restore-drill.sh`): KILLED by `TestRestoreDrill_RefusesForeignContainer`.

## Tests added
- Branch `agent/gemini/V3-5b-audit`, file `tests/integration/restore_drill_audit_test.go`:
  - `TestBackupScript_Audit_FailureCasesLeaveNoFinalFile` (4 subtests)
  - `TestRestoreDrill_Audit_NoCountsStillChecksEverythingElse` (3 subtests)
  - `TestRestoreDrill_Audit_SIGTERMAndCtrlCAtSteps` (2 subtests)
  All 9 subtests pass.
