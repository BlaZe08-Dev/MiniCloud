Task: GATE-1-audit
Branch: agent/gemini/GATE-1-audit
Work tip (last commit before this report): bf98528
Date: 2026-12-02

# Review GATE-1
Commit reviewed: bf98528 (work tip 3e0d5c6, base f2a3251)
Verdict: APPROVE

## Handoff claims re-run
- Inventory (`env -u MINICLOUD_TEST_DATABASE_URL go test -v -count=1 ./...`) — **executed**: 264 total SKIPs (143 top-level, 121 subtests). Mapped every skipped test to its target on this branch:
  - `test-db`: 242 total (128 top-level, 114 subtests)
  - `test-outage`: 3 total (3 top-level, 0 subtests)
  - `test-security`: 19 total (12 top-level, 7 subtests)
  - In NO target: 0
  - In MULTIPLE targets: 0
  - Match: yes.
- Coverage (`make test-db` with `MINICLOUD_TEST_DATABASE_URL` exported to `minicloud_gemini_test`) — **executed**:
  - Top-level: `PASS 226 SKIP 0 FAIL 0`
  - With subtests: `PASS 481 SKIP 0 FAIL 0`
  - All 8 newly covered tests show `--- PASS` (plus the 22 `TestSecurity_PartD_SQLInjection_EndToEnd/*` subtests):
    - `TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial` (`0.23s`)
    - `TestLeakScanPollHelper_DefaultPolicy` (`1.84s`)
    - `TestSecurity_PartD_PoolExhaustion` (`2.03s`)
    - `TestSecurity_PartD_SlowQuery_ContextDeadline` (`0.93s`)
    - `TestSecurity_PartD_SQLInjection_EndToEnd` (`0.78s`)
    - `TestPostgresWiring_CoordinatorRestartRecovery` (`2.17s`)
    - `TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart` (`2.94s`)
    - `TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres` (`0.24s`)
  - Packages: `internal/storage/postgres` (`67.809s`), `internal/coordinator` (`3.469s`), `tests/integration` (`12.504s`), `tests/review` (`1.254s`).
  - Match: yes.
- `make test-security` on `minicloud_gemini_test` — **executed**:
  - Top-level: `PASS 84 SKIP 0 FAIL 0` (`tests/faultinject` `139.464s`, `tests/abuse` `44.863s`).
  - Match: yes.
- `make gate` and `make test-docs` — **executed**:
  - `make gate`: `PASS 600 SKIP 143 FAIL 0` (`rc=0`)
  - `make test-docs`: `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.629s`
  - Match: yes.

## Checks

### 1. Inventory, independently (**executed**)
Command: `env -u MINICLOUD_TEST_DATABASE_URL go test -v -count=1 ./...`
- 264 total `--- SKIP:` lines (143 top-level, 121 subtests).
- Every skipped test maps to exactly one target (`test-db`: 242, `test-outage`: 3, `test-security`: 19; 0 in none, 0 in multiple).

### 2. Coverage executed (**executed**)
- `make test-db` on `minicloud_gemini_test`: `PASS 226 SKIP 0 FAIL 0` (top-level), `PASS 481 SKIP 0 FAIL 0` (with subtests). All 8 newly covered tests passed.
- `make test-security` on `minicloud_gemini_test`: `PASS 84 SKIP 0 FAIL 0`.

### 3. Double runs (**read only** and **executed**)
- Overlap check (**read only**): `tests/db-integration-tests.list`, `OUTAGE_TESTS`, and `tests/security-tests.list` are pairwise disjoint (empty intersections). None of the 8 newly covered tests appear in `OUTAGE_TESTS` or `tests/security-tests.list`.
- `./tests/review` `-run '/^postgres$'` (**read only** and **executed**): `tests/review/sec022_probe_test.go` is the only test file in `tests/review` and contains only `TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot` with `memory` and `postgres` subtests. Running `go test -v -count=1 -run '/^postgres$' ./tests/review/` runs only `TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres` (0 top-level tests without subtests run in full today). This does not matter today; `Makefile:93-94` documents that a future top-level review test without subtests would run in full here.

### 4. URL rule (**executed**)
Tested with a temporary `.env` pointing to `postgres://dummy:dummy@127.0.0.1:1/minicloud_dummy_test?sslmode=disable` and a fake `go` shim on `PATH` (passing `version`, `env`, and `test -list` to real `go`, printing `DB=$DB` and exiting 0 for `go test` runs so nothing touched `minicloud_test`). `.env` was restored afterwards.
- (a) Exported URL wins over `.env`: `MINICLOUD_TEST_DATABASE_URL="postgres://u:p@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable" make test-db` -> `rc=0`, all 3 `go test` calls received `DB=minicloud_gemini_test`.
- (b) Make-variable form: `env -u MINICLOUD_TEST_DATABASE_URL make test-db MINICLOUD_TEST_DATABASE_URL="postgres://u:p@127.0.0.1:5433/minicloud_makevar_test?sslmode=disable"` -> `rc=0`, all 3 `go test` calls received `DB=minicloud_makevar_test`.
- (c) Exported empty value: `MINICLOUD_TEST_DATABASE_URL="" make test-db` -> `rc=2`, `ERROR: make test-db refused: MINICLOUD_TEST_DATABASE_URL is unset.` / `make: *** [Makefile:103: test-db] Error 2`.
- (d) Shared `minicloud_test` refused: `MINICLOUD_TEST_DATABASE_URL="postgres://u:p@127.0.0.1:5433/minicloud_test?sslmode=disable" make test-db` -> `rc=2`, `ERROR: make test-db refused: database is the shared "minicloud_test".` / `make: *** [Makefile:103: test-db] Error 2`.
- (e) `ALLOW_SHARED_DB=1` passes guard: `ALLOW_SHARED_DB=1 MINICLOUD_TEST_DATABASE_URL="postgres://u:p@127.0.0.1:5433/minicloud_test?sslmode=disable" make test-db` -> `rc=0`, all 3 `go test` calls received `DB=minicloud_test`.

### 5. Script compatibility (**read only**)
- `git grep -n require-own-db`: `Makefile:80` (`RESOLVE_DB_URL`) is the only code caller of `tests/require-own-db.sh`.
- `set -e` with `URL=$$($(RESOLVE_DB_URL));`: in POSIX `sh` under `set -e`, a failing command substitution in an assignment aborts the recipe immediately with exit code 2 (also observed in 4c and 4d above).

### 6. Guard mutations (**executed**)
Executed in throwaway worktree `~/mc-mut-gemini` (detached at `bf98528`, `.env` copied in, fake `go` shim on `PATH` for `go test` runs, worktree removed and pruned afterwards):
- (a) Renamed `TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial` to `TestPostgresAttemptEndpoints_NeverReturnLeaseMaterialRenamed` in `tests/integration/attempt_redaction_pg_test.go`: `make test-db` failed (`rc=2`) with `FALSE-GREEN GUARD`, naming `TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial` under `missing` and `TestPostgresAttemptEndpoints_NeverReturnLeaseMaterialRenamed` under `extra`.
- (b) Added `TestPostgresX_Dummy` in `tests/integration/dummy_pg_test.go`: `make test-db` failed (`rc=2`) with `FALSE-GREEN GUARD`, naming `TestPostgresX_Dummy` under `extra`.
- (c) Added `TestDBDummy_X` (prefix outside `DB_INTEGRATION_TESTS`) in `tests/integration/dummy_outside_pg_test.go`: `make test-db` exited `rc=0` and ran only the 8 listed integration tests; nothing caught `TestDBDummy_X`.

### 7. Residual risk (**read only**; proposal only, not implemented)
- Two gaps remain:
  1. `DB_INTEGRATION_TESTS` is prefix-based (`^(TestPostgres|TestSecurity_PartD_|TestLeakScanPollHelper_)`), so a new DB test in `tests/integration` (or another package outside `internal/storage/postgres`, `internal/coordinator`, `tests/faultinject`, `tests/abuse`) with a different prefix is not caught and would skip silently in `make gate` while running in no target.
  2. `tests/review` has no list guard (`go test -list` does not list subtests).
- Smallest durable guard (proposed): add a ~30-line check (e.g., at the end of `scripts/gate.sh` parsing `.gate.log`, or a `make check-db-coverage` target) that collects every `--- SKIP:` (top-level and subtest) from the unset `go test` run and asserts each belongs to `internal/storage/postgres`, `internal/coordinator`, `tests/integration` (in `tests/db-integration-tests.list` or `OUTAGE_TESTS`), `tests/faultinject`/`tests/abuse` (in `tests/security-tests.list`), or `tests/review/*/postgres` (and flags any top-level `tests/review` test without subtests).
- Cost estimate: ~0s extra when parsing `.gate.log` inside `scripts/gate.sh` (or ~10–15s standalone without `-race`); zero DB runtime cost.

### 8. Docs (**read only**)
- `docs/testing-postgres.md` section 5 (`make test-db`), `Makefile` comments, `README.md` lines 347 and 361, and `docs/release/RELEASE_CHECKLIST.md` step 1 all match the implemented behavior.
- `test-outage` and `bench` still read only `.env` (`Makefile:161,180`, out of scope by the spec). This is not a problem: `test-outage` is an explicit container-restarting target requiring `CONFIRM=minicloud-postgres`, and `bench` (`cmd/mcbench`) enforces `-allowed-db` (default `minicloud_claude_test`) and refuses `minicloud_test`.

### 9. Gates (**executed**)
- `make gate`: `PASS 600 SKIP 143 FAIL 0` (`rc=0`).
- `make test-docs`: `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.629s` (`rc=0`).

## Findings
None (no blocker, major, or minor findings; residual risks in Check 7 are documented and accepted by the spec).

## Attacks attempted that did NOT find issues
- Exported URL overriding `.env`, make-variable URL overriding `.env`, exported empty URL refusal, shared `minicloud_test` refusal, `ALLOW_SHARED_DB=1` bypass on `minicloud_test`, guard mutation on renamed test, and guard mutation on added matching-prefix test.

## Tests added
None (audit only).
