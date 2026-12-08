Task: TEST-HYGIENE-2-audit
Branch: agent/gemini/TEST-HYGIENE-2-audit
Work tip (last commit before this report): f994c39
Date: 2026-12-08

# Review TEST-HYGIENE-2

Commit reviewed: `6ef6d69` (code commit `ca89669`, TASKS `f00c98f`, handoff `6ef6d69`)
Verdict: APPROVE

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| Diff only `tests/**`, TASKS, report; no production code | `git diff --stat origin/main...origin/agent/claude/TEST-HYGIENE-2` | 13 files: `docs/agents/TASKS.md`, `reports/claude/TEST-HYGIENE-2.md`, `tests/integration/*.go`, `tests/internal/sectest/proc.go`, `tests/review/worker_clock_source_test.go` | yes |
| 21 `coordinator`/`worker` starts in `tests/integration/*.go` via `sectest.StartCmd` | `grep -n 'exec.Command' tests/integration/*.go` and `grep -n 'StartCmd' tests/integration/*.go` | 21 `StartCmd` call sites; remaining `exec.Command` are `go build`, `docker compose`, and `compat_tag_test.go` (`bash ../../scripts/test-compat.sh`) | yes |
| Lease-test positive control fails when pattern stops matching | Mutation in `~/mc-mut-gemini` (`/internal/worker.` -> `/internal/workerX.`) + `go test -v -run '^TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob$' ./tests/integration/` | `worker_lease_e2e_test.go:266: goroutine scan found no agent goroutine while the agent runs; the stack pattern no longer matches` / `FAIL` (`exit=1`) | yes |
| `TestReviewWorker_TimersGoThroughClock` fails on new real timer | Mutation in `~/mc-mut-gemini` (`time.AfterFunc` in `internal/worker/zz_mut_test_helper.go`) + `go test -v -run '^TestReviewWorker_TimersGoThroughClock$' ./tests/review/` | `worker_clock_source_test.go:67: ../../internal/worker/zz_mut_test_helper.go:3:24: time.AfterFunc in mutHelper: worker timers must go through a.clock (F-TH1-audit-1)` / `FAIL` (`exit=1`) | yes |
| `kill -9` of running integration test binary kills child processes | Compiled `./tests/integration/` binary run under `flock`, `kill -9` by PID | Coordinator (`1168081`) and workers (`1168372`, `1168374`) gone (`ps exit=1`) after `kill -9` | yes |
| 14 non-outage changed tests pass `-race -count=50` | `flock ~/.minicloud-heavy.lock go test -race -count=50 -run ...` (one hold per test) | All 14 exited 0 (`ok`) | yes |
| `make gate` passes | `make gate` | `exit=0`, `PASS 871 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target` | yes |
| `make test-db` passes | `flock ~/.minicloud-heavy.lock make test-db` | `exit=0`, `PASS 377 SKIP 0 FAIL 0` | yes |

## Findings

- **F-TH2-audit-1** | severity: minor | location: `tests/review/worker_clock_source_test.go:43-70` | evidence label: **executed**
  - Evidence: In `~/mc-mut-gemini`, adding `internal/worker/zz_mut_dot.go` with `import . "time"` and `func mutDot() { _ = After(Second) }` passed `TestReviewWorker_TimersGoThroughClock`:
    ```
    === RUN   TestReviewWorker_TimersGoThroughClock
    --- PASS: TestReviewWorker_TimersGoThroughClock (0.00s)
    PASS
    ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	0.006s
    ```
    Because `imp.Name.Name` is `"."`, the selector check `id.Name == timeName` never matches bare `After(...)`. (Also, as the builder noted, `time.Tick` is not in `realClockCalls`, though no current code uses it.)
  - Suggested fix (proposed only): Fail in `TestReviewWorker_TimersGoThroughClock` if any non-test file in `internal/worker/` dot-imports `"time"` (`imp.Name != nil && imp.Name.Name == "."`), or inspect bare `*ast.Ident` nodes for `realClockCalls` when dot-imported; optionally add `"Tick": true` to `realClockCalls`.

## Attacks attempted that did NOT find issues

- **Aliased import (`import t "time"`)**: **executed** in `~/mc-mut-gemini` (`internal/worker/zz_mut_alias.go` calling `t.After(t.Second)`). Caught: `worker_clock_source_test.go:67: ../../internal/worker/zz_mut_alias.go:3:23: time.After in mutAlias: worker timers must go through a.clock (F-TH1-audit-1)` (`exit=1`).
- **Package-level var alias (`var mutAfter = time.After`)**: **executed** in `~/mc-mut-gemini` (`internal/worker/zz_mut_var.go`). Caught: `worker_clock_source_test.go:67: ../../internal/worker/zz_mut_var.go:3:16: time.After in <package>: worker timers must go through a.clock (F-TH1-audit-1)` (`exit=1`).
- **Allowed uses in `internal/worker/`**: **confirmed by code reading**.
  - `internal/worker/client.go:115`: `realClock.NewTimer` -> `time.NewTimer(d)` (the production `Clock` implementation).
  - `internal/worker/client.go:242`: `Agent.Run` -> `time.NewTicker(a.cfg.HeartbeatInterval)` (heartbeat loop ticker; `Run` is not fake-clock driven and waits on `heartbeatWG.Wait()`).
  - `internal/worker/workertest/clock.go:89`: `FakeClock.BlockUntil` -> `time.Sleep(time.Millisecond)` (bounded 1 ms poll in test-support helper).

## Checks

### Check 1 — Scope
- **What I did**: Ran `git diff --stat origin/main...origin/agent/claude/TEST-HYGIENE-2`.
- **Real output**:
  ```
   docs/agents/TASKS.md                          |   7 ++
   reports/claude/TEST-HYGIENE-2.md              | 126 ++++++++++++++++++++++++++
   tests/integration/coordinator_restart_test.go |   3 +-
   tests/integration/leakscan_poll_test.go       |   4 +-
   tests/integration/local_core_test.go          |   5 +-
   tests/integration/multi_worker_batch_test.go  |   3 +-
   tests/integration/part_d_security_test.go     |  13 +--
   tests/integration/postgres_wiring_test.go     |  15 +--
   tests/integration/startup_env_test.go         |   4 +-
   tests/integration/worker_lease_e2e_test.go    |   5 +
   tests/integration/worker_liveness_test.go     |   5 +-
   tests/internal/sectest/proc.go                |  13 ++-
   tests/review/worker_clock_source_test.go      | 101 +++++++++++++++++++++
   13 files changed, 281 insertions(+), 23 deletions(-)
  ```
- **Result**: PASS. Only `tests/**`, `docs/agents/TASKS.md`, and `reports/claude/TEST-HYGIENE-2.md` changed; zero production code touched.

### Check 2 — `sectest.StartCmd` and 21 call sites
- **What I did**: Inspected `tests/internal/sectest/proc.go` and `git diff origin/main...origin/agent/claude/TEST-HYGIENE-2 -- tests/integration/`, and ran `grep -n 'exec.Command' tests/integration/*.go` and `grep -n 'StartCmd' tests/integration/*.go`.
- **Real output**:
  `sectest.StartCmd` (`tests/internal/sectest/proc.go:150-170`) sets `cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL` (preserving any existing `SysProcAttr`) and starts `cmd` via `startOnSpawner`, which uses the single `spawnOnce` goroutine locked with `runtime.LockOSThread()`. `StartProc` calls `StartCmd(p.cmd)`. `StartCmd` does not alter `cmd.Env`, `cmd.Stdout`, `cmd.Stderr`, or `cmd.Wait()`/kill/restart handling.
  The 21 `StartCmd` call sites:
  - `tests/integration/coordinator_restart_test.go:95` (`workerCmd`)
  - `tests/integration/leakscan_poll_test.go:34` (`cmd`)
  - `tests/integration/local_core_test.go:86,98` (`worker1Cmd`, `worker2Cmd`)
  - `tests/integration/multi_worker_batch_test.go:74` (`cmd` in loop)
  - `tests/integration/part_d_security_test.go:77,381,513,832,871,1050` (5 coordinators, 1 worker)
  - `tests/integration/postgres_wiring_test.go:207,240,288,381,533,568,627` (coordinators incl. restarts, workers)
  - `tests/integration/startup_env_test.go:48` (`cmd` in table test)
  - `tests/integration/worker_liveness_test.go:83,99` (`worker1Cmd`, `worker2Cmd`)
  Remaining `exec.Command` calls in `tests/integration/*.go` are `go build`, `docker compose` (`postgres_wiring_test.go:113,122`), and `compat_tag_test.go:15` (`exec.Command("bash", "../../scripts/test-compat.sh", tag)` via `CombinedOutput`, where `Pdeathsig` on `bash` would not reach grandchildren).
- **Result**: PASS.

### Check 3 — By-hand `kill -9` child cleanup proof
- **What I did**: Compiled `./tests/integration/` with `go test -c` and ran `TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart` (for coordinator) and `TestLocalCore_MultiProcessIntegration` (for workers) from `tests/integration/` under `flock ~/.minicloud-heavy.lock`, sent `kill -9` to the test binary PID, and checked `ps -p` on the child PIDs.
- **Real output**:
  Coordinator child:
  ```
  test binary pid: 1167827
  children before kill -9:
      PID    PPID STAT COMMAND
  1168081 1167827 Sl+  coordinator
  ps -p 1168081 after kill -9:
      PID    PPID STAT COMMAND
  ps exit=1
  ```
  Worker children:
  ```
  test binary pid: 1168255
  children before kill -9:
      PID    PPID STAT COMMAND
  1168372 1168255 Sl+  worker
  1168374 1168255 Sl+  worker
  ps -p 1168372,1168374 after kill -9:
      PID    PPID STAT COMMAND
  ps exit=1
  ```
- **Result**: PASS. Both coordinator and worker children died immediately when the test binary was killed with `SIGKILL`.

### Check 4 — Mutation proofs and alias check
- **What I did**: Created throwaway worktree `~/mc-mut-gemini` at `6ef6d69`, copied `.env`, tested mutations for the lease positive control and `TestReviewWorker_TimersGoThroughClock`, tested `import t "time"`, `var mutAfter = time.After`, and `import . "time"`, then removed `~/mc-mut-gemini`.
- **Real output**:
  - Lease positive control mutation (`/internal/worker.` -> `/internal/workerX.`): failed at `worker_lease_e2e_test.go:266` (`Mut1 exit=1`).
  - `time.AfterFunc` added in `internal/worker/zz_mut_test_helper.go`: failed at `worker_clock_source_test.go:67` (`Mut2 exit=1`).
  - `import t "time"` (`t.After(t.Second)`): caught at `worker_clock_source_test.go:67` (`AliasA exit=1`).
  - `var mutAfter = time.After`: caught at `worker_clock_source_test.go:67` (`AliasB exit=1`).
  - `import . "time"` (`After(Second)`): not caught (`PASS`, recorded as minor finding `F-TH2-audit-1`).
- **Result**: PASS (with minor finding `F-TH2-audit-1`).

### Check 5 — `-race -count=50`, `make gate`, `make test-db`
- **What I did**: Ran `-race -count=50` once for each of the 14 non-outage changed tests (each under its own `flock ~/.minicloud-heavy.lock` hold), `make gate`, and `flock ~/.minicloud-heavy.lock make test-db`.
- **Real output**:
  `-race -count=50` (each `exit=0`):
  - `r1` `TestReviewWorker_TimersGoThroughClock`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.534s`
  - `r2` `TestStartProc_ChildrenDieWhenTestProcessIsKilled`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest	32.591s`
  - `r3` `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	3.079s`
  - `r4` `TestStartup_BadEnvStopsProcess`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	40.542s`
  - `r5` `TestLeakScanPollHelper_DefaultPolicy`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	92.627s`
  - `r6` `TestWorker_CoordinatorRestart_AutoReRegistrationAndCompletion`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	48.959s`
  - `r7` `TestWorkerLiveness_DeadWorkerReapedAndWorkContinues`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	81.947s`
  - `r8` `TestLocalCore_MultiProcessIntegration`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	79.761s`
  - `r9` `TestThreeWorkerBatch_Integration`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	34.697s`
  - `r10` `TestPostgresWiring_CoordinatorRestartRecovery`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	112.627s`
  - `r11` `TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	202.302s`
  - `r12` `TestSecurity_PartD_PoolExhaustion`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	100.299s`
  - `r13` `TestSecurity_PartD_SlowQuery_ContextDeadline`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	48.963s`
  - `r14` `TestSecurity_PartD_SQLInjection_EndToEnd`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	39.784s`

  `make gate`:
  ```
  make gate exit=0
  ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
  ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
  PASS 871 SKIP 239 FAIL 0
  GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
  ```
  `make test-db`:
  ```
  make test-db exit=0
  PASS 377 SKIP 0 FAIL 0
  ```
  `gofmt`, `go vet ./...`, `go build ./...`, `make test-docs`: all exited 0.
- **Result**: PASS.

### Check 6 — `make test-outage`
- **What I did**: Did not run `make test-outage` (owner only, as instructed).
- **Result**: Not run (by instruction).

## Tests added

None.

## Fix round 1 check

Commit reviewed: `12a0f75` (merged into `agent/gemini/TEST-HYGIENE-2-audit` at `db38d5c`; `docs/agents/TASKS.md` conflict resolved by keeping both `WORKER-REPOLL-audit` and `TEST-HYGIENE-2-audit` rows and entries).

- **F-TH2-audit-1** (dot import of `"time"`): **CLOSED** (verified by mutation proof in `~/mc-mut-gemini`, **executed**).
  - Mutant (`internal/worker/zz_mut_dot.go` with `import . "time"` and `func mutDot() { _ = After(Second) }`):
    ```
    === RUN   TestReviewWorker_TimersGoThroughClock
        worker_clock_source_test.go:52: ../../internal/worker/zz_mut_dot.go:2:8: dot import of "time": worker code must import time by name
    --- FAIL: TestReviewWorker_TimersGoThroughClock (0.00s)
    FAIL
    FAIL	github.com/BlaZe08-Dev/MiniCloud/tests/review	0.005s
    FAIL
    mut exit=1
    ```
  - Clean (`zz_mut_dot.go` removed): `PASS` (`ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	0.006s`).
- **`make gate`**: **executed**:
  ```
  make gate exit=0
  ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
  ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
  PASS 875 SKIP 239 FAIL 0
  GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
  ```
- **Verdict**: **APPROVE** (no open findings).
