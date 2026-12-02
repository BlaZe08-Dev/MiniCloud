Task: GATE-1 (every PostgreSQL test runs in some standard target, and the DB URL is resolved one way)
Branch: agent/claude/GATE-1 (base origin/main f2a3251)
Work tip (last commit before this report): 3e0d5c6
Date: 2026-12-02

# Handoff GATE-1

## Final message
GATE-1 is done on `agent/claude/GATE-1` (work tip `3e0d5c6`, based on `f2a3251`). Not merged, not tagged.
- Inventory (executed): 264 skips in the unset run, all DB-needing. 7 top-level tests plus 1 subtest (8 in all) ran in no target: TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial, TestPostgresWiring_CoordinatorRestartRecovery, TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart, TestSecurity_PartD_PoolExhaustion, TestSecurity_PartD_SlowQuery_ContextDeadline, TestSecurity_PartD_SQLInjection_EndToEnd, TestLeakScanPollHelper_DefaultPolicy, and TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres.
- URL rule: I moved the resolution into `tests/require-own-db.sh` (one shared script). It reads the exported variable first, then the make variable, then `.env`, applies the guard and prints the URL. `test-db` and `test-security` both call it through `RESOLVE_DB_URL`.
- `make test-db` on minicloud_claude_test (executed): before, 218 top-level and 450 with subtests; after, 226 and 481. 0 SKIP and 0 FAIL in both runs. TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial now shows `--- PASS`.
- URL rule, guard mutation, `test-security` (84/0/0), `test-docs` and `make gate` (`PASS 600 SKIP 143 FAIL 0`) all behave as the spec requires.
- Release step 1 now exports an idle agent's URL in a subshell. The guard refuses the shared minicloud_test from `~/MiniCloud/.env`.
- Open question: `test-outage` and `bench` still read only `.env`. The spec left them out of scope.

## What changed (Decided, read in the diff)
- `tests/require-own-db.sh`: now `require-own-db.sh <target> [<make var value>]`. It resolves the URL (exported, even empty → make variable → `.env`), keeps the three P4-12 refusals (unset, non-`_test`, `minicloud_test` unless `ALLOW_SHARED_DB=1`, exit 2), names the calling target in messages, and prints the URL on stdout. Chosen: shared script (not a copied snippet).
- `Makefile`: new `RESOLVE_DB_URL` used by `test-db` and `test-security` (the duplicated resolution in `test-security` is deleted). `test-db` now runs (one `go test` after another):
  1. `-p 1 ./internal/storage/postgres/... ./internal/coordinator/...` (`-p 1` added; today only storage/postgres needs the DB, so it is a safeguard, not a fix);
  2. `./tests/integration` with `-run "^(<names from tests/db-integration-tests.list>)$"`, guarded by a `go test -list '^(TestPostgres|TestSecurity_PartD_|TestLeakScanPollHelper_)'` minus `OUTAGE_TESTS` comparison that prints missing and extra names (replaces `GRACE_TEST`/`GRACE_TEST_COUNT`);
  3. `./tests/review` with `-run '/^postgres$'`: only the `postgres` subtests, so the `memory` subtest (already run by the unset gate) is not run twice. Confirmed: `grep -c 'DoubleCancelLeaksWorkerSlot/memory'` on the after log = 0.
  Comments for test-db and test-security rewritten to match.
- `tests/db-integration-tests.list`: new, 8 sorted names.
- `docs/testing-postgres.md` section 5: new `make test-db` subsection (URL order, guard, `ALLOW_SHARED_DB=1`, what runs).
- `docs/release/RELEASE_CHECKLIST.md` step 1: `make test-db` / `make test-security` now run in a subshell exporting the URL from `~/MiniCloud-claude/.env` (an idle agent DB); no `ALLOW_SHARED_DB`.
- `README.md` lines 347 and 361: both said test-db reads the URL from `.env` and runs one integration test / "a fixed, narrow set"; corrected.

## Design decisions and deviations
- Coverage rule: tests/faultinject and tests/abuse stay in test-security; the 3 container tests stay only in test-outage; everything else goes to test-db (Decided by spec). The 7 integration tests were checked not to control the container: only the 3 outage tests call `requireContainerControl`, and `TestEveryContainerRestartingTestCallsTheGuard` (tests/integration/container_guard_unit_test.go:67) statically enforces that any docker-helper caller starts with the guard (confirmed by code reading).
- The list guard's discovery pattern is a prefix set, so a new integration DB test with a different prefix is not detected automatically (it would show as covered by no target again). Documented in the Makefile comment. A rename to a different prefix still fails (shows as missing).
- tests/review has no list guard (`go test -list` does not list subtests). A review DB subtest not named `postgres` would be skipped silently; a top-level review test without subtests would run in full. Today: one test, `memory` + `postgres`.
- Guard message for the shared DB: the old text said the helpers refuse `minicloud_test`; only `tests/internal/sectest/pg.go:36` does (storage helpers accept it, `internal/storage/postgres/dbname_guard_test.go:24`), so the message now cites the database-wide advisory key (ADR-0017 INV-22) and sectest.

## Step 1 inventory (executed)
Command: `env -u MINICLOUD_TEST_DATABASE_URL go test -json -count=1 ./...` (rc=0), every `skip` action collected with its last log line. Skip messages, counted:
```
    231 skipping postgres test: MINICLOUD_TEST_DATABASE_URL is unset
     18 skipping database test: MINICLOUD_TEST_DATABASE_URL is unset
      9 skipping postgres integration test: MINICLOUD_TEST_DATABASE_URL is unset
      3 skipping: this test stops and starts the shared minicloud-postgres container (MINICLOUD_ALLOW_CONTAINER_RESTART=1 is not set); use `make test-outage`
      1 test body finished 8.446µs after start
      1 skipping postgres test: MINICLOUD_TEST_DATABASE_URL is not set
      1 skipping postgres probe: MINICLOUD_TEST_DATABASE_URL is unset
```
The "test body finished" line is TestFault_DBOutage_HalfOpen, whose previous line is `outage_test.go:166: skipping database test: MINICLOUD_TEST_DATABASE_URL is unset`. The 3 container-gated tests also need the URL (test-outage passes it). Parents whose subtests skip but which themselves pass (GRACE_TEST, the review test) are counted only through their subtests.

| Package | Test | Level | Target today | Evidence (Makefile at f2a3251) |
|---|---|---|---|---|
| internal/storage/postgres | all 121 top-level + 111 subtests | both | test-db | Makefile:89 `./internal/storage/postgres/...` |
| tests/integration | `TestLeakScanPollHelper_DefaultPolicy` | top | **none** | no Makefile pattern matches |
| tests/integration | `TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial` | top | **none** | no Makefile pattern matches |
| tests/integration | `TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart` | top | **none** | no Makefile pattern matches |
| tests/integration | `TestPostgresWiring_CoordinatorRestartRecovery` | top | **none** | no Makefile pattern matches |
| tests/integration | `TestSecurity_PartD_PoolExhaustion` | top | **none** | no Makefile pattern matches |
| tests/integration | `TestSecurity_PartD_SQLInjection_EndToEnd` | top | **none** | no Makefile pattern matches |
| tests/integration | `TestSecurity_PartD_SlowQuery_ContextDeadline` | top | **none** | no Makefile pattern matches |
| tests/review | `TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres` | sub | **none** | no target runs ./tests/review |
| tests/abuse | `TestAbuse_RealBinaryBattery` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_CoordinatorKill9_DuringCommitStorm_InvariantsAfterRestart` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_CoordinatorKill9_StartupGrace_SurvivingCommit/control_after_grace_ends` | sub | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_CoordinatorKill9_StartupGrace_SurvivingCommit/within_grace` | sub | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_CoordinatorShutdown_HalfOpenDatabase_Bounded` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_DBOutage_HalfOpen` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_DBOutage_HalfOpen_OtherRequestsNotStalled` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_DBOutage_HalfOpen_RecoveryTime` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_DBOutage_OutageGraceWindow_ProtectsSurvivingCommit/control_without_outage_reaps` | sub | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_DBOutage_OutageGraceWindow_ProtectsSurvivingCommit/outage_then_recovery` | sub | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_DBOutage_ProxyModes/delay` | sub | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_DBOutage_ProxyModes/drop` | sub | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_DBOutage_ProxyModes/reset` | sub | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_DBOutage_RoundRobin_CoordinatorLogsNoDBDetail` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_PollCost_DatabaseRoundTrips` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_RequestDeadline_NoLegitimateRequestCutOff` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_Sweeper_ResumesAfterHalfOpenDatabase` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_WorkerKill9_LeaseSweepAndRetry` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/faultinject | `TestFault_WorkerPartition_ProxyBlackhole_ZombieAbortsAndLateCommit409` | top | test-security | Makefile:106,132 `^(TestFault_|TestAbuse_)` |
| tests/integration | `TestPostgresWiring_CoordinatorRestartGrace_SurvivingCommit/control_without_grace_reaps_and_rejects_the_late_commit` | sub | test-db | Makefile:76,90 `GRACE_TEST` |
| tests/integration | `TestPostgresWiring_CoordinatorRestartGrace_SurvivingCommit/startup_grace_protects_the_surviving_worker` | sub | test-db | Makefile:76,90 `GRACE_TEST` |
| tests/integration | `TestPostgresWiring_DatabaseOutageAndRecovery` | top | test-outage | Makefile:136,150 `OUTAGE_TESTS` |
| tests/integration | `TestSecurity_PartD_LeakScan` | top | test-outage | Makefile:136,150 `OUTAGE_TESTS` |
| tests/integration | `TestSecurity_PartD_Outage_MidDispatchAndMidCommit` | top | test-outage | Makefile:136,150 `OUTAGE_TESTS` |

Totals (skips in the unset run, all name the database URL or are the container-gated outage tests):
- test-db: 121 top-level, 113 subtests
- test-security: 12 top-level, 7 subtests
- test-outage: 3 top-level, 0 subtests
- none: 7 top-level, 1 subtests
- all: 143 top-level, 121 subtests, 264 total

DB-needing tests run by no target today: **7 top-level, 8 including the tests/review subtest**.

## Verify 2: make test-db before/after on minicloud_claude_test (executed)
Before = Makefile at f2a3251 (unchanged file, `git diff --quiet Makefile`), after = 3e0d5c6. Counted with `grep -c '^--- X'` (top) and `grep -cE '^\s*--- X'` (all):
```
before top: PASS 218 SKIP 0 FAIL 0 | all: PASS 450 SKIP 0 FAIL 0
after top: PASS 226 SKIP 0 FAIL 0 | all: PASS 481 SKIP 0 FAIL 0
Before: rc=0, 1m11s. After: rc=0, 1m28s. Package lines of the after run:
ok:     go version go1.27.4
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	68.813s
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	3.514s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	12.252s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.240s
```
Names added (`comm -13` of the before/after `--- X` names; nothing removed), top-level:
```
--- PASS: TestLeakScanPollHelper_DefaultPolicy
--- PASS: TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial
--- PASS: TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart
--- PASS: TestPostgresWiring_CoordinatorRestartRecovery
--- PASS: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot
--- PASS: TestSecurity_PartD_PoolExhaustion
--- PASS: TestSecurity_PartD_SlowQuery_ContextDeadline
--- PASS: TestSecurity_PartD_SQLInjection_EndToEnd
```
plus 23 subtests: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres and 22 TestSecurity_PartD_SQLInjection_EndToEnd/* cases. (226-218 = 8 top-level: the 7 integration tests plus the review parent; 481-450 = 31.)
The new test in the after log:
```
1026:=== RUN   TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial
1031:--- PASS: TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial (0.23s)
```

## Verify 3: URL rule (executed)
`.env` was copied to the scratchpad, its URL line replaced with a dummy, and the copy restored afterwards. Cases 1b and 3 put a shim `go` first on PATH. The shim passes `go version` and `go test -list` through to the real go. For a `go test` run it prints the arguments and the database name it would get, then exits 0, so case 3 never runs a test on the shared minicloud_test. Case 1 is a real run.
```
### .env now:
MINICLOUD_TEST_DATABASE_URL=postgres://dummy:dummy@127.0.0.1:1/minicloud_dummy_test?sslmode=disable
### case 1: exported own DB, .env dummy (real run)
rc=0
top: PASS 226 SKIP 0 FAIL 0
ok:     go version go1.27.4
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	70.266s
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	3.398s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	11.406s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.268s
### case 1b: same, fake go shows the DB each go test call gets
ok:     go version go1.27.4
FAKE go test -v -race -count=1 -p 1 ./internal/storage/postgres/... ./internal/coordinator/... | DB=minicloud_claude_test
FAKE go test -v -race -count=1 -run ^(TestLeakScanPollHelper_DefaultPolicy|TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial|TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart|TestPostgresWiring_CoordinatorRestartGrace_SurvivingCommit|TestPostgresWiring_CoordinatorRestartRecovery|TestSecurity_PartD_PoolExhaustion|TestSecurity_PartD_SQLInjection_EndToEnd|TestSecurity_PartD_SlowQuery_ContextDeadline)$ ./tests/integration/ | DB=minicloud_claude_test
FAKE go test -v -race -count=1 -run /^postgres$ ./tests/review/ | DB=minicloud_claude_test
rc=0
### case 2: exported shared minicloud_test
ok:     go version go1.27.4
ERROR: make test-db refused: database is the shared "minicloud_test".
Two test processes on one database break each other's assignment tests (the advisory key is database-wide, ADR-0017 INV-22); tests/internal/sectest/pg.go guardDatabaseName also refuses it.
Set MINICLOUD_TEST_DATABASE_URL in .env or the environment to an isolated database name ending in '_test'.
Example: MINICLOUD_TEST_DATABASE_URL=postgres://blazeee:minicloud@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable
To override this guard and run anyway, pass ALLOW_SHARED_DB=1 (e.g. ALLOW_SHARED_DB=1 make test-db).
make: *** [Makefile:103: test-db] Error 2
rc=2
### case 3: exported shared minicloud_test + ALLOW_SHARED_DB=1 (fake go: no test touches minicloud_test)
ok:     go version go1.27.4
FAKE go test -v -race -count=1 -p 1 ./internal/storage/postgres/... ./internal/coordinator/... | DB=minicloud_test
FAKE go test -v -race -count=1 -run ^(TestLeakScanPollHelper_DefaultPolicy|TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial|TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart|TestPostgresWiring_CoordinatorRestartGrace_SurvivingCommit|TestPostgresWiring_CoordinatorRestartRecovery|TestSecurity_PartD_PoolExhaustion|TestSecurity_PartD_SQLInjection_EndToEnd|TestSecurity_PartD_SlowQuery_ContextDeadline)$ ./tests/integration/ | DB=minicloud_test
FAKE go test -v -race -count=1 -run /^postgres$ ./tests/review/ | DB=minicloud_test
rc=0
### .env restored:
MINICLOUD_TEST_DATABASE_URL=postgres://***@127.0.0.1:5433/minicloud_claude_test?sslmode=disable
```
Case 1 passing with `.env` on an unreachable dummy (port 1) shows the exported URL won. The make-variable branch (`make test-db MINICLOUD_TEST_DATABASE_URL=...`) was not run separately (GNU make exports command-line variables into the recipe environment, so it reaches branch 1; inferred).

## Verify 4: guard mutation (executed)
Throwaway worktree `~/mc-mut-claude` (detached at 3e0d5c6), `.env` copied in. `TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial` renamed to `...Renamed` with sed in tests/integration/attempt_redaction_pg_test.go, then `make test-db`:
```
ok:     go version go1.27.4
FALSE-GREEN GUARD: pattern '^(TestPostgres|TestSecurity_PartD_|TestLeakScanPollHelper_)' (minus the outage tests) does not match tests/db-integration-tests.list
missing (in the list, not found by go test -list):
  TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial
extra (found by go test -list, not in the list):
  TestPostgresAttemptEndpoints_NeverReturnLeaseMaterialRenamed
make: *** [Makefile:103: test-db] Error 1
rc=2
```
Afterwards: `git worktree remove --force ~/mc-mut-claude && git worktree prune`; `ls -d ~/mc-mut-claude` → `No such file or directory`.

## Verify 5: other targets (executed)
```
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.628s
$ make test-security   (rc=0, 3m6s)
top: PASS 84 SKIP 0 FAIL 0
ok:     go version go1.27.4
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/faultinject	139.287s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/abuse	45.999s
$ make gate   (rc=0)
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
PASS 600 SKIP 143 FAIL 0
-- tail of .gate.log
--- PASS: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot (0.01s)
    --- PASS: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/memory (0.01s)
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.026s
GATE PASSED (143 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
Gate equals the expected `PASS 600 SKIP 143 FAIL 0` (no .go file changed). `make test-outage` not run (per spec).

## Verify 6: diff stat
`origin/main` moved during the task to 9573195 (DOC-SYNC-6 merge: f1d62bc, 29a6f5c), so the two-dot `git diff --stat origin/main` also lists those commits' files in reverse. Branch-only diff (three-dot, base f2a3251):
```
 Makefile                          | 80 +++++++++++++++++++++++----------------
 README.md                         |  4 +-
 docs/release/RELEASE_CHECKLIST.md |  5 ++-
 docs/testing-postgres.md          | 35 ++++++++++++++++-
 tests/db-integration-tests.list   |  8 ++++
 tests/require-own-db.sh           | 40 ++++++++++++--------
 6 files changed, 120 insertions(+), 52 deletions(-)
```
No file overlaps with the DOC-SYNC-6 commits (`comm -12` of the two name lists printed nothing). After this report: plus `reports/claude/GATE-1.md`.

## Tests added
No Go tests (no .go file is owned). The new guard is the `test-db` `-list` comparison; its mutation proof is Verify 4.

## Commands run + real output
Above. gofmt / vet / build / test-docs / unset race counts are inside `make gate`.

## Known gaps / TODOs
- `test-outage` and `bench` still read the URL only from `.env` (outside the spec's URL rule). Proposed: a follow-up decides whether they use `RESOLVE_DB_URL` too.
- README.md:361 still says `go test ./...` with the URL set "runs outage tests" that stop the container; since the container guard they skip without `MINICLOUD_ALLOW_CONTAINER_RESTART=1`. It is not about test-db, so I left it. Proposed: a docs sync task.
- The integration list guard only sees the three prefixes; tests/review has no list guard (see design decisions).
- `docs/PROJECT_STATE.md` / TASKS.md baselines (test-db 218) will need the new 226 at merge (not my files).

## Open questions for the orchestrator
1. Should `test-outage` and `bench` adopt the shared URL rule?
2. The release checklist uses `~/MiniCloud-claude/.env` as the agent DB. Is that the owner's preferred one, or should it be minicloud_gemini_test?

## Security review
- Assumptions challenged: that an export would be honoured (it was not; now it is, case 1); that `ALLOW_SHARED_DB` could bypass an unset or non-`_test` URL (unchanged script order: those refusals come first and are not overridable; confirmed by code reading of tests/require-own-db.sh, not re-executed this task); that the 7 new test-db tests are safe on a shared container (only the 3 outage tests control it, statically guarded).
- Attacks tried: rename of a listed test (Verify 4, caught); export of the shared DB (refused, case 2).
- Not tested: a URL containing `"` or `$` passed as a make variable (the recipe quotes it in double quotes, same as before this task); concurrent `make test-db` from two worktrees on different DBs.
- Findings: none new. Severity n/a.
