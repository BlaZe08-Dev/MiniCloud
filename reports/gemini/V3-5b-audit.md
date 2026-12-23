Task: V3-5b-audit
Branch: agent/gemini/V3-5b-audit
Work tip (last commit before this report): b5738e4
Date: 2026-12-23

# Review V3-5b
Commit reviewed: `0d6eb6f` (`origin/agent/claude/V3-5b`, merged with `origin/main` `b73ae20` at `d2b0b61`)
Verdict: APPROVE (runbook/index fixes applied on `agent/gemini/V3-5b-audit` at `d4e706b`; 0 script bugs found)

Handoff claims re-run:
- `(set -a; . ./.env; set +a; flock ~/.minicloud-heavy.lock go test -v -count=1 -run 'TestBackupScript_RealDumpOwnTestDatabase\|TestRestoreDrill_RealOwnTestDatabase' ./tests/integration)` -> `PASS TestBackupScript_RealDumpOwnTestDatabase (2.39s)`, `PASS TestRestoreDrill_RealOwnTestDatabase (5.89s)` (match: yes).
- `env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...` -> `PASS 1164 SKIP 265 FAIL 0` (match: yes).
- `flock ~/.minicloud-heavy.lock make test-db` -> `PASS 420 SKIP 0 FAIL 0` (match: yes).
- `make test-docs` -> `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.911s` (match: yes; re-run last after this report).

Findings:
- `F-V3-5b-audit-1` (minor, fixed on audit branch in `d4e706b`): `docs/runbooks/restore.md` Part B2 lacked `--no-owner --no-privileges`. Executed in throwaway container `minicloud-audit-rb2` with `POSTGRES_USER=newowner` restoring a dump from `POSTGRES_USER=oldowner`: failed with `ERROR: role "oldowner" does not exist` (`exit=1`). Fixed Part B2 in `docs/runbooks/restore.md` to add `--no-owner --no-privileges`.
- `F-V3-5b-audit-2` (minor, fixed on audit branch in `d4e706b`): `docs/runbooks/restore.md` Parts B, C, D and `docs/runbooks/README.md` needed `V3-5d` alignment (`coordinator.md`, `/etc/minicloud/coordinator.service.env`, `/etc/minicloud/tls/`, linking `restore.md`, and adding the "New disk or new machine" row). Fixed in `docs/runbooks/restore.md` and `docs/runbooks/README.md`.

Attacks and checks attempted that did NOT find script bugs:
- Real PostgreSQL `\if :SHELL_ERROR` in throwaway container `minicloud-audit-pg`: both `pg_dump` failing to start and `pg_dump` killed mid-stream (`kill -9`) triggered `SELECT 'pg_dump failed'::int;` and exited `3`.
- `backup-db.sh dump` failure cases (`TestBackupScript_Audit_FailureCasesLeaveNoFinalFile`): `pg_dump_fails_to_start`, `pg_dump_dies_halfway`, `psql_killed_after_counts`, and `target_disk_full_ulimit` (`ulimit -f 1`) all exited non-zero and left zero `minicloud-*` files.
- `split_dump` archive byte-completeness on ~24.5 MB DB with `pg_dump --verbose` stderr warnings: `direct_bytes=24470357`, `split_bytes=24470357`, matching SHA-256 `4711ac4994524a9c2f6092f583d6737f1bde0d6bb2c56201ce2dcf18f6d03a1f`, `stderr_lines=50`, `pg_restore --list: OK`.
- `--no-counts` (`TestRestoreDrill_Audit_NoCountsStillChecksEverythingElse`): wrong checksum, wrong schema version, and missing job history all failed cleanly with zero leftovers.
- `SIGTERM` during `pg_isready` wait and `pg_restore` (`TestRestoreDrill_Audit_SIGTERMAndCtrlCAtSteps`): exited `143` with `FAIL restore drill: terminated` and zero leftovers.
- Runbook Parts B, C, and D3 rehearsal in throwaway containers `minicloud-audit-rb1`/`rb2` (owner's real run stays `[Not run]`): D3 `0`, B2 with `--no-owner --no-privileges` `exit=0`, B3 `COUNTS OK`, B4 `ALTER DATABASE` x2, B5 `0 migrations applied`, Part C `UPDATE 1` and `admin.tok` `600 48`.
- 4 mutation proofs KILLED in `~/mc-mut-gemini` (`AM2` checksum check disabled, `AM3` job history check disabled, `AM4` `TERM` trap removed, `AM5` `MINICLOUD_PG_CONTAINER` guard disabled).

Tests added:
- `tests/integration/restore_drill_audit_test.go` on `agent/gemini/V3-5b-audit` (`TestBackupScript_Audit_FailureCasesLeaveNoFinalFile`, `TestRestoreDrill_Audit_NoCountsStillChecksEverythingElse`, `TestRestoreDrill_Audit_SIGTERMAndCtrlCAtSteps`, all passing).

Full review: `docs/agents/reviews/V3-5b-audit.md`.

## Fix round 2 (V3-5b-fix2)
Work tip: `922177f`
- **H1 (major):** Wrapped `scripts/backup-counts.sql` in `SELECT line FROM (...) AS counts(line) ORDER BY line COLLATE "C"`. Updated `scripts/restore-drill.sh` and `docs/runbooks/restore.md` Part B3 to `LC_ALL=C sort` both sides before comparing so old, unsorted `.counts` files are also accepted.
- **H2 (medium):** Updated `scripts/backup-mover.sh` to stage `.sha256` and `.dump` via `archive/.tmp-move.XXXXXX` (`stage_into_archive`), verify the dump checksum, `sync -- "$tmp"`, and rename with `mv -n` (rolling back a newly staged `.sha256` if the dump rename refuses to overwrite), remove stale `.tmp-move.*` files at the start of `process_incoming`, and quarantine any archived dump that does NOT match its own archived `.sha256` (`repair_broken_archive_dump`) so the good copy from `incoming/` replaces it (both with and without a second send) while valid archived dumps are never replaced.
- **H3 (major):** Updated `scripts/backup-mover.sh` to always make a real copy (`cp --reflink=never`, never `mv`/reflink/hardlink, even on the same filesystem) into `archive/.tmp-move.XXXXXX` and `quarantine/.tmp-quar.XXXXXX` (falling back to `mv -n` in `quarantine_file` only when the source is unreadable e.g. mode `000`), verify the copy's checksum, sync, rename with `mv -n`, and remove the `incoming/` original. Failed `chmod 0600` or `touch` in `archive/` or `quarantine/` is logged as `alert:` and sets `rc=1` (`set_archive_meta`, no `2>/dev/null || true`). Added `check_archive_ownership` to log one alert naming any archived files owned by another UID while keeping them readable and in retention, and documented the alert + one-time `sudo chown` / `chmod` command in `docs/runbooks/backup.md`.
- **Tests added (`tests/integration/restore_drill_audit_test.go`):** `TestRestoreDrill_Audit_CountsOrderUnderParallelPlan` (60,000 jobs + forced parallel plan on `minicloud_gemini_test`), `TestRestoreDrill_Audit_OldUnsortedCountsFileAccepted` (2 subtests), `TestBackupMover_Audit_CrossFSCrashAndRepair` (5 subtests using `/dev/shm` for `incoming/`), `TestBackupMover_Audit_SameFSRealCopyAndOpenFD` (2 subtests), `TestBackupMover_Audit_FailedChmodOrTouchFails` (2 subtests), `TestBackupMover_Audit_TwoUsersInContainer` (throwaway `postgres:16.4-bookworm` container with `sender` and non-root `mover`).
- **Mutation proofs (5 KILLED in `~/mc-mut-gemini`, removed afterward):** M1 (`backup-counts.sql` `ORDER BY` removed), M2 (`restore-drill.sh` `LC_ALL=C sort` replaced with `cat`), M3 (`repair_broken_archive_dump` disabled), M4 (`.tmp-move.*` cleanup disabled), M5 (`mv -n` / `mv -f` put back in `stage_into_archive`).
- **Gates:** `gofmt -l .` clean; `go vet ./...` and `go build ./...` pass; `env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...` -> `PASS 1169 SKIP 266 FAIL 0`; `flock ~/.minicloud-heavy.lock make test-db` -> `PASS 420 SKIP 0 FAIL 0`; `make test-docs` pass (run last).
