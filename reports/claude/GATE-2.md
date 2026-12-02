Task: GATE-2
Branch: agent/claude/GATE-2
Work tip (last commit before this report): 1a3c3c9
Date: 2026-12-03

# Handoff GATE-2

Branch / last commit: `agent/claude/GATE-2`, work tip `1a3c3c9`. Base: origin/main `0d78974` (C3 and C3b
merged), as instructed. origin/main has since moved to `accb26b` (DOC-SYNC-8, docs only). It does not touch
the four files below, so I did not rebase.

## What changed

- `scripts/check-db-coverage.sh` (new; bash + awk). It reads the unset run's `go test -v` log (default
  `.gate.log`). It collects every `--- SKIP` (top-level and subtests) whose skip reason is a known
  database message, using the `=== RUN/CONT/NAME` context lines, and per package (the `ok`/`FAIL` line).
  For each one it counts the targets that would run it, applying go test's own `-run` semantics per target
  (package set + pattern):
  - `test-db packages` (`DB_PACKAGES`);
  - `test-db list` (`INTEGRATION_PACKAGE`, `^(names in tests/db-integration-tests.list)$`);
  - `test-db review rule` (`DB_REVIEW_PACKAGE`, `DB_REVIEW_RUN` = `/^postgres$`);
  - `test-security` (`SECURITY_PACKAGES`, `^(names in tests/security-tests.list)$`);
  - `test-outage` (`INTEGRATION_PACKAGE`, `OUTAGE_TESTS`).

  It fails with every uncovered (0 targets) and double-covered (>1) test, giving the package, the test and
  the targets. It also fails on a skip message that names `MINICLOUD_TEST_DATABASE_URL` but is not a known
  message, so a new helper with new wording cannot slip past.
  **Why shell, not Go:** it parses a text log and reads Makefile variables. awk does this in 0.02 s with no
  compile step, and a `package main` under `scripts/` would add a build to `./...`.
- `Makefile`: one source for the patterns. New variables `DB_PACKAGES`, `INTEGRATION_PACKAGE`,
  `DB_REVIEW_PACKAGE`, `DB_REVIEW_RUN` and `SECURITY_PACKAGES` are used by the `test-db`, `test-security` and
  `test-outage` recipes and read by the checker. A `print-%` target prints one variable. The checker makes one
  `make -s print-A print-B ...` call, so there is no second copy of any pattern.
  **`DB_INTEGRATION_TESTS` (the prefix pattern) is removed.** The checker now finds every unlisted database
  test in `./tests/integration` by its skip message, so the prefix only got in the way: a correctly named
  `TestDBDummy_X` could never be listed, because the old guard required list == prefix matches. The list
  is now the source. `test-db` keeps a false-green guard: it fails when a listed name is not found by
  `go test -list .`, since go test `-run` exits 0 for a name matching nothing.
  `tests/db-integration-tests.list` itself is unchanged (not regenerated).
- `scripts/gate.sh`: runs the checker on `.gate.log` right after the unset test run, logs its output, prints
  `ok:`/`FAILED:` with the names, and sets the gate to failed.
- `docs/testing-postgres.md`: the `-list` guard sentence now matches the new behaviour. New paragraph
  "Registering a new database test": where each kind of database test must be registered.

## Design decisions and deviations (with reasons)

1. **Skip messages matched (exact text, verified by grep):**
   - `tests/integration/postgres_wiring_test.go:33`: `skipping postgres integration test: MINICLOUD_TEST_DATABASE_URL is unset`
   - `tests/review/sec022_probe_test.go:170`: `skipping postgres probe: MINICLOUD_TEST_DATABASE_URL is unset`
   - `tests/internal/sectest/pg.go:55`: `skipping database test: MINICLOUD_TEST_DATABASE_URL is unset` (the string is built from `EnvTestDatabaseURL`, `pg.go:24`)
   - `internal/storage/postgres/migrator_test.go:26`, `:187`, `:654` and `internal/storage/postgres/testhelper_test.go:25`: `skipping postgres test: MINICLOUD_TEST_DATABASE_URL is unset`
   - `internal/storage/postgres/migrator_test.go:549`: `skipping postgres test: MINICLOUD_TEST_DATABASE_URL is not set`
2. **Deviation: the outage tests' container-control skip also counts as a database skip.** The message is
   `tests/integration/container_guard_test.go:37`, `skipping: this test stops and starts the shared %s container (%s); use make test-outage` (the source wraps
   `make test-outage` in backquotes).
   In the unset run, the three outage tests skip on container control before they reach the URL check
   (log: `part_d_security_test.go:795`, `:1004`, `postgres_wiring_test.go:353`). If they were not counted,
   `OUTAGE_TESTS` would never be checked and a new outage test would escape. They need the database, so they
   fall under the Makefile's coverage rule. Count: 262 URL skips + 3 container skips = **265**.
3. **Review rule = go test `-run` semantics, not "has a /postgres subtest".** `-run '/^postgres$'` also runs a
   top-level review test with no subtests (the existing Makefile comment says so), so the checker counts that
   as covered. A review test whose database subtest is named anything other than `postgres` is uncovered.
4. **Package-scoped lists.** A list name counts only in the packages its target runs. An integration test
   name put into `security-tests.list` covers nothing, matching what `make` actually runs.
5. Known limit, marked `shortcut:` in the script: `-run` patterns are split on every `/`. That is fine for
   the current Makefile patterns, but would be wrong for a pattern with `/` inside `[...]`.

## Tests added / mutation proof

No Go tests: this is a build guard (no `.go` files outside `scripts/` were allowed). Proof by mutation,
executed in the throwaway worktree `~/mc-mut-claude` at `e6a0647` (now removed). The script wrote each
mutation, ran `make gate`, printed the gate's `FAILED`/count lines and the checker lines, then restored the tree.

| Mutation | Expected | Result |
|---|---|---|
| (a) `TestDBDummy_X` in `tests/integration`, calls `setupPostgresTestSchema` | fail, named | rc=2, `uncovered: …/tests/integration TestDBDummy_X` |
| (b) `TestOrphanDB` in a new package `tests/dbdummymut`, calls `sectest.NewPGSchema` | fail, named | rc=2, `uncovered: …/tests/dbdummymut TestOrphanDB` |
| (c) `TestReviewMut_NewTopLevel` in `tests/review`, `memory` + `postgres` subtests | pass | rc=0, `DB COVERAGE OK: 266` |
| (d) `TestPostgresWiring_CoordinatorRestartRecovery` added to `OUTAGE_TESTS` (it is already in the list) | fail, named | rc=2, `double-covered: … (test-db list …, test-outage OUTAGE_TESTS)` |

Extra guards, executed:
- unknown-message guard: one `sectest` message in a copy of the gate log was rewritten to
  `skipping db test: MINICLOUD_TEST_DATABASE_URL is empty`, giving rc=1;
- `test-db` stale-name guard: `TestNoSuchDBTest` was appended to the list, giving rc=2 and naming it; the
  list was then restored.

## Commands run + real output

Verify 1, the checker on the base log (`make gate` on `0d78974` before any change; that log was saved):
```
DB COVERAGE OK: 265 database skips, each in exactly one target

real	0m0.019s
```
The base log has 262 lines with a URL message (19 `skipping database test`, 10 `skipping postgres integration
test`, 1 `skipping postgres probe`, 231 + 1 `skipping postgres test` unset/not set) and 3 container-control
lines. The spec expected "about 264 plus C3". The real count is 262 URL skips, 265 counting the outage tests.

Verify 2, mutations (rerun at `e6a0647` after the docs fix below):
```
##### mutation (a) TestDBDummy_X in tests/integration
FAILED: scripts/check-db-coverage.sh
PASS 601 SKIP 145 FAIL 0
make gate rc=2
  uncovered: github.com/BlaZe08-Dev/MiniCloud/tests/integration TestDBDummy_X
DB COVERAGE FAILED: 266 database skips, 1 not in exactly one target (Makefile Coverage rule, docs/testing-postgres.md)
##### mutation (b) database test in a package no target runs
FAILED: scripts/check-db-coverage.sh
PASS 601 SKIP 145 FAIL 0
make gate rc=2
  uncovered: github.com/BlaZe08-Dev/MiniCloud/tests/dbdummymut TestOrphanDB
DB COVERAGE FAILED: 266 database skips, 1 not in exactly one target (Makefile Coverage rule, docs/testing-postgres.md)
##### mutation (c) /postgres subtest in a new top-level tests/review test
PASS 602 SKIP 144 FAIL 0
make gate rc=0
DB COVERAGE OK: 266 database skips, each in exactly one target
OUTAGE_TESTS := ^(TestPostgresWiring_CoordinatorRestartRecovery|TestPostgresWiring_DatabaseOutageAndRecovery|TestSecurity_PartD_Outage_MidDispatchAndMidCommit|TestSecurity_PartD_LeakScan)$$
##### mutation (d) TestPostgresWiring_CoordinatorRestartRecovery in the list and in OUTAGE_TESTS
FAILED: scripts/check-db-coverage.sh
PASS 601 SKIP 144 FAIL 0
make gate rc=2
  double-covered: github.com/BlaZe08-Dev/MiniCloud/tests/integration TestPostgresWiring_CoordinatorRestartRecovery (test-db list tests/db-integration-tests.list, test-outage OUTAGE_TESTS)
DB COVERAGE FAILED: 265 database skips, 1 not in exactly one target (Makefile Coverage rule, docs/testing-postgres.md)
```
Unknown-message guard (final script):
```
  unknown database skip message (add it to scripts/check-db-coverage.sh): TestAbuse_RealBinaryBattery: skipping db test: MINICLOUD_TEST_DATABASE_URL is empty
DB COVERAGE FAILED: 264 database skips, 0 not in exactly one target, 1 unknown skip messages (Makefile Coverage rule, docs/testing-postgres.md)
rc=1
```
`test-db` stale-name guard:
```
rc=2
FALSE-GREEN GUARD: names in tests/db-integration-tests.list not found by go test -list:
  TestNoSuchDBTest
make: *** [Makefile:106: test-db] Error 1
```

Verify 3 and 4, `make gate` before (base `0d78974`) and after (`1a3c3c9`):
```
# before
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
PASS 601 SKIP 144 FAIL 0
GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
WALL 25.85 s
# after
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 265 database skips, each in exactly one target
PASS 601 SKIP 144 FAIL 0
GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
WALL 25.64 s
```
PASS/SKIP/FAIL are unchanged. The wall-time difference is noise: the checker alone takes 0.019 s. The
`gofmt -l .`, `go vet ./...`, `go build ./...` and `make test-docs` steps print `ok:` in both runs.

`make test-db` (Makefile recipe changed; own database `minicloud_claude_test`, preflight OK), run at `8c012ac`.
The later commits did not change the Makefile:
```
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	78.899s
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	3.517s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	15.525s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.271s
rc=0
PASS 482 SKIP 0 FAIL 0
```

Verify 5, `git diff --stat 0d78974` (the base; origin/main has moved, see above):
```
 Makefile                     | 55 ++++++++++++++-----------
 docs/testing-postgres.md     | 18 +++++++-
 scripts/check-db-coverage.sh | 97 ++++++++++++++++++++++++++++++++++++++++++++
 scripts/gate.sh              |  6 +++
 4 files changed, 151 insertions(+), 25 deletions(-)
```
That stat was taken at `e6a0647`. `1a3c3c9` changes one line in `scripts/check-db-coverage.sh`, and this
report adds `reports/claude/GATE-2.md`: still only owned files.

## Disclosed during the build

- My first docs note cited `TestFault_*`/`TestAbuse_*` in backticks. `TestCitations/RuleC_TestIdentifiers`
  read them as missing test names (`docs/testing-postgres.md:174: [RuleC] cited test "TestFault_" does not
  exist`). I found this in the first mutation run, where it also made `make gate` fail for (a) to (d). Fixed in
  `e6a0647` (the note now names `SECURITY_TESTS`), and all four mutations were rerun. The output above is
  the rerun.
- The first version of the checker missed every package line, which are `ok  <TAB>pkg` (two spaces, then a
  tab). The checker's own guard caught it ("no database skips found"). Fixed before the first commit.
- The summary line printed an empty count when only unknown messages failed. Fixed in `1a3c3c9`.

## Known gaps / TODOs

- The checker only sees tests that run in the unset gate. A database test behind a build tag, or one in a
  package `./...` does not build, is invisible to it (inferred).
- It trusts the `-v` log format of the current Go (`=== RUN/CONT/NAME`, `--- SKIP:` and the `ok`/`FAIL`
  package lines, verified on go1.27.4). If go test output changes, the "no database skips found" guard turns
  this into a loud failure, not a silent pass (confirmed by the parse bug above).
- `test-db` no longer catches an unlisted integration test by itself; `make gate` does. AGENTS.md section 6
  runs the gate on every task.

## Open questions for the orchestrator

- Counting the outage container-control skip as a database skip (decision 2) goes slightly beyond the spec's
  "missing database URL" wording. Keep it, or limit the checker to the URL messages?

## Security review

- Assumptions challenged: that test names identify database tests (no: mutation (a)); that a package outside
  the targets is noticed (no before, yes now: (b)); that a test cannot run twice (no before, yes now: (d)); that
  a new helper with different wording is noticed (the unknown-message guard, executed).
- Attacks tried that did not find issues: a valid review `postgres` subtest is accepted, not flagged ((c), executed).
- Not tested: a `-run` pattern with `/` inside a character class (none exists; marked `shortcut:`); a
  database test whose helper skips without mentioning `MINICLOUD_TEST_DATABASE_URL` at all (it would be
  invisible, inferred); parallel subtests whose skip message is printed under another test's `=== NAME`
  context (go test prints the right context line; not exercised).
- Findings: none new against the system. The build-time issues above were all fixed on this branch
  (executed).
