Task: TEST-HYGIENE-2
Branch: agent/claude/TEST-HYGIENE-2
Work tip (last commit before this report): f00c98f
Date: 2026-12-08

# Handoff TEST-HYGIENE-2

Branch / last commit: `agent/claude/TEST-HYGIENE-2`, based on `origin/main` at `7d50f83`; code commit `ca89669`, TASKS commit `f00c98f`, this report in the commit after it.

## What changed (by file)

Test code only. No production file and no non-test file in `internal/worker/` changed.

- `tests/integration/worker_lease_e2e_test.go` (F-TH1-audit-1 fix 1): in `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob`, after the first `Pending() >= 3` wait (the agent is running), the test fails if `newGoroutines(pre)` is empty. If the stack pattern stops matching, the later "no agent goroutine left" wait can no longer pass without checking anything.
- `tests/review/worker_clock_source_test.go` (new, F-TH1-audit-1 fix 2): `TestReviewWorker_TimersGoThroughClock` parses every non-test `.go` file under `internal/worker/` (subpackages included) with `go/parser`. It fails on any selector `time.AfterFunc`, `time.After`, `time.NewTimer`, `time.NewTicker` or `time.Sleep`, calls and method values alike, and it follows an aliased `time` import. Allowed uses are keyed by file + function + call, and each is allowed once:
  - `client.go:115` `realClock.NewTimer` → `time.NewTimer`: the production Clock itself.
  - `client.go:242` `Agent.Run` → `time.NewTicker`: the heartbeat ticker (Run is not fake-clock driven).
  - `workertest/clock.go:89` `FakeClock.BlockUntil` → `time.Sleep`: the bounded real-time poll in the fake clock (test-support package).
  If an allowed use disappears, the test also fails, so the list cannot go stale. I verified each line on `7d50f83`. `client.go:181` mentions `time.Sleep` only in a comment, and the AST scan ignores comments.
- `tests/internal/sectest/proc.go`: new `StartCmd(cmd *exec.Cmd) error`. It sets `SysProcAttr.Pdeathsig = SIGKILL` (keeping any existing `SysProcAttr`) and starts the command on the existing locked spawner thread. `StartProc` now calls it. Behaviour is otherwise unchanged.
- F-TH1-audit-3: every `exec.Command` start of a `coordinator` or `worker` binary in `tests/integration` now goes through `sectest.StartCmd` (21 call sites):

  | File | Starts |
  |---|---|
  | `startup_env_test.go` | 1 (coordinator and worker, table test) |
  | `leakscan_poll_test.go` | 1 coordinator |
  | `coordinator_restart_test.go` | 1 worker |
  | `worker_liveness_test.go` | 2 workers |
  | `postgres_wiring_test.go` | 7 (coordinators incl. restarts, workers) |
  | `local_core_test.go` | 2 workers (not in the audit list) |
  | `multi_worker_batch_test.go` | 1 worker loop (not in the audit list) |
  | `part_d_security_test.go` | 6 (coordinators, worker) (not in the audit list) |

  Not changed: `go build` and `docker compose` calls, which are short-lived tools and not services. Also not changed: `compat_tag_test.go`, which runs `scripts/test-compat.sh` with `CombinedOutput`. Pdeathsig on bash would not reach the processes the script starts, so it would not help.

## Design decisions (with reasons)

- **`StartCmd` instead of `StartProc`** (the task allows the same locked-thread method when the helper does not fit): these tests build their own `exec.Cmd`. `StartProc` would change their behaviour. It replaces the environment with PATH/HOME plus a given list, while several tests inherit `os.Environ()`. It owns stdout/stderr, while tests write to their own buffers. It hides `cmd`, while tests call `cmd.Wait()` for exit status (`startup_env`) and kill and start the coordinator again on their own schedule. `StartCmd` changes only how the process starts, so kill, restart and wait code is untouched.
- **Source check uses the AST, not a regex**: it ignores comments and strings, follows an aliased import, and gives the enclosing function name, so allowed uses are not tied to line numbers.

## Proofs

### F-TH1-audit-1 fix 1: positive control fails when the pattern stops matching
Throwaway worktree `~/mc-th2-mut` at `ca89669`, with `/internal/worker.` changed to `/internal/workerX.` in `workerGoroutines`:
```
    worker_lease_e2e_test.go:266: goroutine scan found no agent goroutine while the agent runs; the stack pattern no longer matches
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/tests/integration	0.006s
```

### F-TH1-audit-1 fix 2: source check fails on a new real timer
Same worktree (pattern change reverted), with `time.AfterFunc(50*time.Millisecond, func() {})` added as the first line of `Agent.ExecuteAndReport`:
```
    worker_clock_source_test.go:67: ../../internal/worker/client.go:865:2: time.AfterFunc in Agent.ExecuteAndReport: worker timers must go through a.clock (F-TH1-audit-1)
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/tests/review	0.005s
```
I removed the worktree afterwards (`git worktree list` no longer shows it).

### F-TH1-audit-3: `kill -9` of a running integration test binary
`go test -c ./tests/integration/` on this branch. I ran `TestLocalCore_MultiProcessIntegration`, waited until both workers had logged `worker registered`, then sent `kill -9` to the test binary. All of this ran under one `flock` hold:
```
test binary pid 1065246
children before kill:
    PID    PPID STAT COMMAND
1065360 1065246 Sl   worker
1065361 1065246 Sl   worker
kill -9 1065246 sent
ps -p 1065360,1065361 after kill:
    PID    PPID STAT COMMAND
ps exit=1
```
An earlier attempt with `TestWorkerLiveness_DeadWorkerReapedAndWorkContinues` showed one worker before and none after (`ps exit=1`). That test SIGKILLs worker 1 itself right after registration, so I repeated the proof with the test above, where both workers stay alive.

## Commands run + real output

`-race -count=50`, each test under its own `flock ~/.minicloud-heavy.lock` hold, DB tests against `minicloud_claude_test`:
```
TestReviewWorker_TimersGoThroughClock exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/review	1.531s
TestStartProc_ChildrenDieWhenTestProcessIsKilled exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/internal/sectest	32.732s
TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	3.101s
TestStartup_BadEnvStopsProcess exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	41.445s
TestLeakScanPollHelper_DefaultPolicy exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	90.194s
TestWorker_CoordinatorRestart_AutoReRegistrationAndCompletion exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	48.217s
TestWorkerLiveness_DeadWorkerReapedAndWorkContinues exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	83.225s
TestPostgresWiring_CoordinatorRestartRecovery exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	106.421s
TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	197.231s
TestLocalCore_MultiProcessIntegration exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	78.494s
TestThreeWorkerBatch_Integration exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	33.484s
TestSecurity_PartD_PoolExhaustion exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	102.338s
TestSecurity_PartD_SlowQuery_ContextDeadline exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	46.275s
TestSecurity_PartD_SQLInjection_EndToEnd exit=0 PASS 50 FAIL 0 SKIP 0 ok  	.../tests/integration	37.030s
TestSecurity_PartD_LeakScan exit=0 PASS 0 FAIL 0 SKIP 50 ok  	.../tests/integration	1.023s
```
In total, 700 race runs and 0 failures.

Gates, each under its own `flock` hold:
```
make gate exit=0
PASS 871 SKIP 239 FAIL 0
DB COVERAGE OK: 660 database skips, each in exactly one target
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
make test-db exit=0          (--- PASS 991, --- FAIL 0, --- SKIP 0)
make test-security exit=0    (--- PASS 240, --- FAIL 0, --- SKIP 0)
```

## Known gaps / TODOs

- The three outage tests (`TestPostgresWiring_DatabaseOutageAndRecovery`, `TestSecurity_PartD_Outage_MidDispatchAndMidCommit`, `TestSecurity_PartD_LeakScan`) got the same one-line start change but were **not run**. They stop the shared `minicloud-postgres` container and run only under `make test-outage`, which I did not run while other sessions were using that container. The `-count=50` line for LeakScan above is 50 skips, not 50 passes. Candidate: run `make test-outage` once when the machine is idle.
- `compat_tag_test.go` is unchanged (see above).
- The source check covers the five `time` functions the audit named. `time.Tick` is not covered (no current use).

## Open questions for the orchestrator

None.

## Security review

- Assumptions challenged: whether a child forked from the spawner thread outlives a SIGKILLed test binary. It does not (kill -9 proof above, and `TestStartProc_ChildrenDieWhenTestProcessIsKilled` 50/50). Whether `StartCmd` on a reused or restarted coordinator command breaks the restart tests. It does not (`CoordinatorRestartRecovery`, `BurstConcurrentJobs_WithMidRunCoordinatorRestart` 50/50 each).
- Attacks tried: a hidden real timer in worker code (caught by the source check, proof above), and a stack pattern that silently stops matching (caught by the positive control, proof above).
- Not tested: the outage tests (see Known gaps); grandchildren of `scripts/test-compat.sh`.
- Findings: none new.

## Final message

TEST-HYGIENE-2 is done and pushed on `agent/claude/TEST-HYGIENE-2`. Test code only. F-TH1-audit-1: the lease test now fails if its goroutine scan stops seeing the agent, and a new check in `tests/review/` fails on any real-clock timer in worker code except three named uses. Both checks failed on a fault I injected in a throwaway worktree. F-TH1-audit-3: all 21 places in `tests/integration` that start coordinator or worker binaries now start them through a new `sectest.StartCmd`, which uses the same Pdeathsig method as `StartProc`. After `kill -9` of a running integration test binary, both of its worker children were gone. 14 changed tests passed `-race -count=50` with no failures. `make gate`, `make test-db` and `make test-security` passed. Not run: the three outage tests, which stop the shared Postgres container (`make test-outage`).

## Fix round 1

Input: `reports/gemini/TEST-HYGIENE-2-audit.md` on `origin/agent/gemini/TEST-HYGIENE-2-audit` (verdict APPROVE, one minor finding).

- Merged `origin/main`. Conflict in `docs/agents/TASKS.md` only: kept both sides (TEST-HYGIENE-2 and WORKER-REPOLL-audit rows and entries), nothing else changed.
- **F-TH2-audit-1** (dot import of `"time"` hid a bare `After(Second)` from the source check): fixed. `TestReviewWorker_TimersGoThroughClock` now fails on any non-test file in `internal/worker/` that dot-imports `"time"`. Worker code must import `time` by name, so the selector check sees every call.
- Mutation proof (the auditor's exact mutant, added in this worktree and then deleted): `internal/worker/zz_mut_dot.go` with `import . "time"` and `func mutDot() { _ = After(Second) }`:
  ```
  --- FAIL: TestReviewWorker_TimersGoThroughClock (0.00s)
      worker_clock_source_test.go:52: ../../internal/worker/zz_mut_dot.go:3:8: dot import of "time": worker code must import time by name
  FAIL
  mut exit=1
  ```
  With the mutant removed: `ok  github.com/BlaZe08-Dev/MiniCloud/tests/review  0.006s`, `clean exit=0`.
- Not done: `time.Tick` is still not in `realClockCalls` (optional in the audit; no current use).
- `make gate`: exit 0, `PASS 875 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`.
