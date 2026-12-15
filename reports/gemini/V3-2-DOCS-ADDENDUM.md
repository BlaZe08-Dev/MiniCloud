Task: V3-2-DOCS-ADDENDUM
Branch: agent/gemini/V3-2-DOCS-ADDENDUM
Work tip (last commit before this report): 4de703b
Date: 2026-12-15

# Handoff V3-2-DOCS-ADDENDUM

Branch / last commit: `agent/gemini/V3-2-DOCS-ADDENDUM`, based on `origin/main` at `10ac846`; work tip `4de703b`, this report is the next commit.

## What changed (by file)

- `docs/adr/0025-authentication-and-transport-security.md`: replaced `TestGuard_OD30C_BinariesDoNotImportContainerPackage` in Section 1.1 and Section 7.4 with `TestGuard_OD30C_WorkerBuildsContainerTaskOnlyWithMTLSAndSetting` (AM-4, V3-2g PR #159 `10ac846`); updated Section 18 heading to `(V3-2a to V3-2g, recorded in V3-2h and V3-2-DOCS-ADDENDUM)` and added the V3-2g built-and-measured entry (`MINICLOUD_CONTAINER_IMAGES`, `MINICLOUD_WORKER_DOCKER_HOST`, `MINICLOUD_WORKER_CONTAINER_ENABLED`, `MINICLOUD_WORKER_DOCKER_PATH`, `MINICLOUD_WORKER_CONTAINER_IMAGES`; `ValidateRequirements` / `ResolveLimits` at submit; 60 s `ReapExpired` reaper on `a.clock`; `MINICLOUD_WORKER_ID` unset disabling the container task in `cmd/worker/main.go`, untested `F-V3-2g-audit-1`; in-process `storage.NewInMemoryRepository()` coordinator in `TestDocker_E2E_ContainerJobAuthOn` because the T1 wrapper passes no database URL, with PostgreSQL paths covered by `make test-db`; and real `make test-docker` `PASS 40 SKIP 0 FAIL 0` result).
- `docs/adr/0024-docker-executor.md`: added the `[Note, 2026-12-15, V3-2g]` in Section 11.1 explaining why `TestDocker_E2E_ContainerJobAuthOn` runs the coordinator in-process on `storage.NewInMemoryRepository()` under the T1 wrapper; closed Section 13.1 item 6 (`ValidateDecline` task-type check, `TestValidateDecline_Table`, `TestConformance_Decline_ContainerUnavailableOnlyForContainerAttempts`, `TestPostgresDecline_ContainerUnavailable`) and item 15 (real `cmd/worker` SIGKILL and restart orphan reaping in `TestDocker_E2E_ContainerJobAuthOn`).
- `tests/docs/citation_allowlist.txt`: removed the two lines for the retired `TestGuard_OD30C_BinariesDoNotImportContainerPackage` entry.
- `docs/security/test-plan.md`: added the executed `Container Jobs Auth, mTLS Gate & Real-Binary E2E` row to Section 3.2 with `TestDocker_E2E_ContainerJobAuthOn` (`make test-docker`: `PASS 40 SKIP 0 FAIL 0`) and the V3-2g unit/integration/guard/conformance tests.
- `docs/configuration.md`: added `MINICLOUD_CONTAINER_JOBS_ENABLED`, `MINICLOUD_CONTAINER_IMAGES`, `MINICLOUD_WORKER_CONTAINER_ENABLED`, `MINICLOUD_WORKER_DOCKER_PATH`, `MINICLOUD_WORKER_DOCKER_HOST`, and `MINICLOUD_WORKER_CONTAINER_IMAGES` from `internal/config/config.go` (defaults, validation, and read-when conditions), and noted the `MINICLOUD_WORKER_ID` container-disable warning when unset.
- `CHANGELOG.md`: added the `V3-2g` (PR #159 `10ac846`, audit `V3-2g-audit` APPROVE) bullet under `[Unreleased]` `### Added`.
- `docs/PROJECT_STATE.md`: updated Section 0 `Current implementation task` to record `V3-2h` (PR #158 `06a5e69`) and `V3-2g` (PR #159 `10ac846`, audit `V3-2g-audit` APPROVE) merged, V3-2 complete, and `V3-2-DOCS-ADDENDUM` / `FLAKY-6` open.
- `docs/roadmap.md`: updated the `V3-2` row in Section 2a to record `V3-2h` and `V3-2g` merged and V3-2 done.
- `docs/agents/TASKS.md`: appended the `V3-2-DOCS-ADDENDUM` row at the end of the active table and its entry at the end of the active section.

## Design decisions and deviations from the design doc (with reasons)

- Docs-only task; no code or test changes. In `docs/agents/TASKS.md`, the `V3-2-DOCS-ADDENDUM` Goal refers to "the old OD-30 C import guard citation" instead of repeating the retired test identifier, so `tests/docs` `RuleC_TestIdentifiers` stays green after removing its allowlist entry.

## Tests added

None (docs-only task).

## Commands run + real output

Preflight:
```
worktree: /home/neelesh/MiniCloud-gemini
test URL: postgres://***@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable
test DB:  minicloud_gemini_test
preflight OK
```

`gofmt`, `go vet`, `go build`, `make test-docs`:
```
$ test -z "$(gofmt -l .)" && go vet ./... && go build ./... && make test-docs
(exit 0 before final TASKS.md wording tweak; after final edit:)
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	1.398s
```

`make gate` (run 1 — failed with 2 pre-existing timing/flake failures):
```
FAILED: env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 799 database skips, each in exactly one target
PASS 1020 SKIP 258 FAIL 2
```
Failing tests in `.gate.log` (run 1):
```
    container_wiring_test.go:86: Run = failed to register worker: Post "https://127.0.0.1:43407/v1/workers/register": context canceled
--- FAIL: TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting (0.22s)
    --- PASS: TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting/mtls_and_setting_builds (0.10s)
    --- FAIL: TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting/mtls_setting_false_not_built (0.10s)
    --- PASS: TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting/plain_http_setting_true_not_built (0.02s)
```
and
```
    enroll_test.go:336: age 1464h0m0s: certificate on disk renewed=false, want true
--- FAIL: TestWorker_RenewsAtTwoThirds (0.51s)
```

`make gate` (run 2 — passed):
```
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 799 database skips, each in exactly one target
PASS 1022 SKIP 258 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	3.472s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 799 database skips, each in exactly one target
GATE PASSED (258 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

## Known gaps / TODOs

- `TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting/mtls_setting_false_not_built` (`internal/worker/container_wiring_test.go:86`) and `TestWorker_RenewsAtTwoThirds` (`internal/worker/enroll_test.go:336`, already noted as `F-V3-2g-2`) failed in the first `make gate` run and passed on the second run.

## Open questions for the orchestrator

None.

## Security review

Docs-only change; no production or test code modified. All cited test names, file paths, settings, and command outputs were verified against `internal/config/config.go`, `cmd/worker/main.go`, `reports/claude/V3-2g.md`, `reports/gemini/V3-2g-audit.md`, and executed `make test-docs` / `make gate` runs (`executed` / `confirmed by code reading`). No new findings.
