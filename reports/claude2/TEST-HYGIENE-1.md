Task: TEST-HYGIENE-1
Branch: agent/claude2/TEST-HYGIENE-1
Work tip (last commit before this report): 7a5771e
Date: 2026-12-08

# Handoff TEST-HYGIENE-1

Branch / last commit: `agent/claude2/TEST-HYGIENE-1`, work tip `7a5771e` (based on `origin/main` `5f9d133`, which contains the AGENTS-1 merge).

## What changed (test code only; no production code)

- `tests/internal/sectest/proc.go`: `StartProc` sets `SysProcAttr.Pdeathsig = SIGKILL` and forks every child through `startOnSpawner`, a single goroutine that calls `runtime.LockOSThread` and never returns. The existing `t.Cleanup(p.Kill9)` and `Cleanup()` leftover check are unchanged.
- `tests/internal/sectest/pdeathsig_test.go` (new): `TestStartProc_ChildrenDieWhenTestProcessIsKilled`, the SIGKILL proof (below).
- `internal/worker/zz_audit_v23d2b_test.go`:
  - Attack3 `renew_409_while_decline_in_flight`: waits for the decline to arrive, then `clk.BlockUntil(2, 10s)` (renewal timer + delivery budget timer), checked, before `Advance`. Before, `BlockUntil(1, 1s)` (unchecked) could be satisfied by the budget timer alone, so the advance could miss the renewal timer.
  - Attack3 `goroutine_leak_1000`: the fixed `time.Sleep(50ms)` before counting goroutines is a bounded poll (5 s) until the count is back within the same `before+4` limit.
  - Attack4 `returns_after_2s_abandon_then_recovers`: the `time.Sleep(50ms)` after releasing the hung probe is a wait for the observed state: `SampleMemoryForTest` no longer returns `ErrProbeBusyForTest`.
  - Attack6 `status_matrix_200_to_599`: `clk.BlockUntil(3, …)` is checked (fatal with the pending count) and its timeout is 10 s instead of an unchecked 1 s; the hang timeout is 10 s instead of 2 s.
  - Attack7: the 1.9 s `sleepProbe` and `time.Sleep(100ms)` are replaced by `blockingProbe`, which reports when register is inside its probe call (holding `a.mu`) and blocks until released. The `hbDur > 500ms` threshold is replaced by a causal check: register gives the probe up only when the probe's context ends (2 s), so a heartbeat that waited for `a.mu` cannot return before `probeCtx.Err()` is set. The test now takes about 6 ms instead of 1.9 s.
- `tests/integration/worker_lease_e2e_test.go`:
  - `TestWorkerLeaseE2E_WorkerWhoseRenewalsStopIsDeclaredLostAndAborts`: `time.Sleep(2ms)` removed. `step` already returns only when the agent has finished or armed its next timer, i.e. after the renewal it triggered was answered.
  - `F-FLAKY-5-audit-1` (`TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob`): after the agent returns, the test waits until no goroutine running `internal/worker` code that started during this test is left (stack scan against a snapshot taken at test start), and fails with their stacks if one stays for 5 s. Only an agent goroutine can send a renewal, so with none left and `inFlight == 0`, every renewal sent after return has been counted before `late` is checked. Before, renewals after `t.Cleanup(ts.Close)` were refused at the socket and never counted.
- `docs/agents/TASKS.md`: TEST-HYGIENE-1 row and entry at the end of the Active table and section.
- `internal/worker/resource_check_fix2_test.go`: not changed (not needed).

## Design decisions

- **Pdeathsig and thread retirement.** Linux delivers Pdeathsig when the *thread* that forked the child exits. The Go runtime terminates a thread when its goroutine exits while locked, and `exec.Cmd.Start` forks on whatever thread the caller is on. So one goroutine locks its thread and never unlocks or returns; all `StartProc` forks are sent to it over a channel. That thread lives exactly as long as the test process, so the children die with the test process (timeout, Ctrl-C, SIGKILL) and never earlier. The alternatives were rejected: Pdeathsig on the caller's thread is exactly the pitfall (shown by fault B below); a subreaper or process group only helps when the parent can still run cleanup, which SIGKILL prevents.
- The proof calls `StartProc` from a goroutine that exits while locked, which forces the runtime to retire that thread. A naive implementation kills the children there, and the test catches it.
- The F-FLAKY-5-audit-1 fix waits for an observed event (agent goroutines gone) instead of a sleep after the advance loop, as the audit suggested.

## Pdeathsig proof

`TestStartProc_ChildrenDieWhenTestProcessIsKilled` re-runs the test binary as a helper. The helper starts a real `coordinator` (memory storage) and `worker` through `StartProc`, waits for `/healthz` and both `Alive()`, then writes their PIDs. The parent records each PID's `/proc/<pid>/stat` start time, SIGKILLs the helper (no `t.Cleanup` runs), and requires each PID to be gone, a zombie, or reused with another start time within 10 s. It checks by PID, with no `pgrep`.

```
=== RUN   TestStartProc_ChildrenDieWhenTestProcessIsKilled
    pdeathsig_test.go:76: helper pid 768250, children [768258 768261]
--- PASS: TestStartProc_ChildrenDieWhenTestProcessIsKilled (1.92s)
```

Injected faults (in place, file restored with `git checkout` after each):
- Fault A, `Pdeathsig` line removed:
  `pdeathsig_test.go:85: child 769022 still running 10s after the test process was SIGKILLed` → `--- FAIL ... (11.88s)`
- Fault B, `Pdeathsig` kept but forked on the caller's thread (`p.cmd.Start()` instead of `startOnSpawner`):
  `pdeathsig_test.go:128: children died early; coordinator:` → `--- FAIL` (the helper's children died when its locked goroutine's thread was retired)

The test is not in `TestFault_`/`TestAbuse_`, so the security test list does not change. It runs in `make gate`.

## Per-test failure counts (`go test -race -count=N -v -run '^<Test>$'`, each command under its own `flock ~/.minicloud-heavy.lock`)

"before" = `origin/main` `5f9d133` in throwaway worktree `~/mc-mut-claude2`; "after" = this branch. "idle" = no `-cpu` flag (12 cores); "cpu1" = `-cpu 1`.
**Count changes (orchestrator decisions during the task):** the before runs started at `-count=500`. After two runs plus the Attack4 idle run already in progress, the remaining before runs used `-count=100`. The after runs started at 500. After four runs plus the Attack6 idle run already in progress, the remaining after runs used `-count=200`. Every count below is as measured.

| Test | before idle | before cpu1 | after idle | after cpu1 |
|---|---|---|---|---|
| Attack3 `CheckLeaseRenewalRacesAndLeak` | 0/500 | 0/500 | 0/500 | 0/500 |
| Attack4 `ProbeMisbehaviour` | 0/500 | 0/100 | 0/500 | 0/500 |
| Attack6 `DeclineMatrixAndRedirects` | 0/100 | 0/100 | 0/500 | 0/200 |
| Attack7 `RegistrationLockAndProbeTiming` | 0/100 | 0/100 | 0/200 | 0/200 |
| Lease E2E `WorkerWhoseRenewalsStopIsDeclaredLostAndAborts` | 0/100 | 0/100 | 0/200 | 0/200 |
| Lease E2E `DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` | 0/100 | 0/100 | 0/200 | 0/200 |

(failures/runs)

Summary lines (verbatim from `~/mc-mut-claude2-logs/summary.txt`):
```
before TestAudit_V23d2b_Attack3_CheckLeaseRenewalRacesAndLeak cpu=idle PASS 500 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	220.543s
before TestAudit_V23d2b_Attack3_CheckLeaseRenewalRacesAndLeak cpu=1 PASS 500 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	171.182s
before TestAudit_V23d2b_Attack4_ProbeMisbehaviour cpu=idle PASS 500 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	1029.747s
before TestAudit_V23d2b_Attack4_ProbeMisbehaviour cpu=1 PASS 100 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	206.785s
before TestAudit_V23d2b_Attack6_DeclineMatrixAndRedirects cpu=idle PASS 100 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	77.570s
before TestAudit_V23d2b_Attack6_DeclineMatrixAndRedirects cpu=1 PASS 100 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	79.877s
before TestAudit_V23d2b_Attack7_RegistrationLockAndProbeTiming cpu=idle PASS 100 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	191.358s
before TestAudit_V23d2b_Attack7_RegistrationLockAndProbeTiming cpu=1 PASS 100 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	191.298s
before TestWorkerLeaseE2E_WorkerWhoseRenewalsStopIsDeclaredLostAndAborts cpu=idle PASS 100 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	2.517s
before TestWorkerLeaseE2E_WorkerWhoseRenewalsStopIsDeclaredLostAndAborts cpu=1 PASS 100 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	2.469s
before TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob cpu=idle PASS 100 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	4.881s
before TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob cpu=1 PASS 100 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	4.874s
after TestAudit_V23d2b_Attack3_CheckLeaseRenewalRacesAndLeak cpu=idle PASS 500 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	165.812s
after TestAudit_V23d2b_Attack3_CheckLeaseRenewalRacesAndLeak cpu=1 PASS 500 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	123.710s
after TestAudit_V23d2b_Attack4_ProbeMisbehaviour cpu=idle PASS 500 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	1004.650s
after TestAudit_V23d2b_Attack4_ProbeMisbehaviour cpu=1 PASS 500 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	1004.177s
after TestAudit_V23d2b_Attack6_DeclineMatrixAndRedirects cpu=idle PASS 500 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	465.623s
after TestAudit_V23d2b_Attack6_DeclineMatrixAndRedirects cpu=1 PASS 200 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	162.466s
after TestAudit_V23d2b_Attack7_RegistrationLockAndProbeTiming cpu=idle PASS 200 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	1.237s
after TestAudit_V23d2b_Attack7_RegistrationLockAndProbeTiming cpu=1 PASS 200 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	1.199s
after TestWorkerLeaseE2E_WorkerWhoseRenewalsStopIsDeclaredLostAndAborts cpu=idle PASS 200 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	3.227s
after TestWorkerLeaseE2E_WorkerWhoseRenewalsStopIsDeclaredLostAndAborts cpu=1 PASS 200 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	3.220s
after TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob cpu=idle PASS 200 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	9.300s
after TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob cpu=1 PASS 200 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	9.294s
```

Honest reading: none of these tests failed on this machine before the change, idle or at `-cpu 1`, so the counts cannot show a lower failure rate. They show the rewrites add no failures. Each change removes a fixed-time assumption that only extra load can break: Attack3 `BlockUntil(1)` matching the wrong timer, unchecked 1 s `BlockUntil` in Attack6, the 500 ms heartbeat threshold in Attack7, and the 50 ms and 2 ms sleeps. Wall time also dropped: Attack7 went from 191 s per 100 runs to 1.2 s per 200 runs.

## Injected faults (production code, throwaway worktree `~/mc-mut-claude2-f` at `2387f42`, restored after each)

| Test | Fault | Result |
|---|---|---|
| Attack3 | `renewLoop`: `renewLost` returns without `markLost`/`cancelTask` | `zz_audit_v23d2b_test.go:206: ExecuteAndReport did not return after 409 renewal` → FAIL |
| Attack4 | `sampleMemory`: `probeBusy.Store(false)` removed | `zz_audit_v23d2b_test.go:393: timed out waiting for hung probe call to return` → FAIL |
| Attack6 | `deliverDecline`: 5xx treated as final | `zz_audit_v23d2b_test.go:585: status 500: renew, budget and backoff timers not armed; pending=0` → FAIL |
| Attack7 | `sendHeartbeat` takes and releases `a.mu` first | `zz_audit_v23d2b_test.go:682: heartbeat/availableSlots finished only after register gave up its probe call (context deadline exceeded, took 2.00375603s)` → FAIL |
| Lease lost | `renewLoop`: `renewLost` marks lost but does not cancel the task | `worker_lease_e2e_test.go:219: agent neither finished nor armed a timer` → FAIL |
| Lease budget (F-FLAKY-5-audit-1) | the audit's mutant: `ExecuteAndReport` defer starts a goroutine calling `renewOnce` 3 times after return | new test: `worker_lease_e2e_test.go:305: 3 renewals after the agent returned over 40 s, want at most the one cancelled request` → FAIL in 3 of 3 runs. Old test (`origin/main` version of the file, same mutant, `-count=20`): `PASS 14 FAIL 6` |

## Commands run + real output

- `make gate` (exit 0): `PASS 858 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`, `GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5)`.
- `flock ~/.minicloud-heavy.lock make test-db` (exit 0, `minicloud_claude2_test`): `--- PASS` lines 980 (including subtests), SKIP 0, FAIL 0; `internal/storage/postgres 203.170s`, `internal/coordinator 4.355s`, `tests/integration 20.610s`, `tests/review 1.714s`.
- `flock ~/.minicloud-heavy.lock make test-security` (exit 0): `--- PASS` lines 240 (including subtests), SKIP 0, FAIL 0; `tests/faultinject 141.147s`, `tests/abuse 48.273s`.
- `flock ~/.minicloud-heavy.lock make test-stress` (exit 0): `--- PASS` lines 8, SKIP 0, FAIL 0; `tests/stress 278.216s`.
- Preflight: `test DB: minicloud_claude2_test`, `preflight OK`. `go version go1.27.4 linux/amd64`.

## Known gaps / TODOs

- The Pdeathsig proof uses a memory-storage coordinator (no database needed). Postgres-backed children from the `faultinject`/`abuse` suites go through the same `StartProc` path, but they were not SIGKILL-tested separately.
- The lease-budget goroutine scan matches by stack text (`/internal/worker.`). A future change that runs agent code from another package would need the pattern widened.
- The lock was shared with `claude`, whose `make test-stress`/bench runs interleaved with mine, so load varied between count runs. Each log records `/proc/loadavg` at its start.

## Open questions for the orchestrator

None.

## Security review

- Assumptions challenged: that `t.Cleanup` always runs (it does not on SIGKILL or timeout; fixed); that Pdeathsig on `exec.Cmd` alone is enough (it is not under thread retirement; shown by fault B).
- Attacks tried: SIGKILL of the test process with live coordinator and worker children (`TestStartProc_ChildrenDieWhenTestProcessIsKilled`); thread retirement before the kill (same test); PID reuse (start-time check).
- Not tested: macOS or BSD (Pdeathsig is Linux-only; the field is Linux-only in `syscall`, and the sectest package already uses Linux `flock`).
- Findings: none. Test-only change, no production surface. Evidence label: executed.

## Final message

TEST-HYGIENE-1 is done and pushed (`agent/claude2/TEST-HYGIENE-1`, work tip `7a5771e`, report commit on top). Leftover processes: coordinator and worker processes started by the sectest helpers now die when the test process dies, even on SIGKILL. A new test proves it, and two broken variants of the fix make it fail. Flaky timing: the listed sleeps and unchecked fake-clock steps in Attack3, 4, 6 and 7 and the two lease E2E tests now wait for real events. The late-renewal check in the delivery-budget test now counts every renewal sent after the agent returns (F-FLAKY-5-audit-1). The audit's mutant now fails 3 of 3 runs; the old check let it pass 14 of 20. None of these tests failed before the change on this machine, and none failed after: 0 failures in all 24 count runs, at 100, 200 or 500 runs as the orchestrator directed. Every test still catches an injected production fault. `make gate`, `make test-db`, `make test-security` and `make test-stress` all passed. Test code only.

## Fix round 1 (merge of origin/main with RR-WAKE)

- Merge: `origin/main` `a970e4c` (RR-WAKE) merged in. `docs/agents/TASKS.md` conflict resolved by keeping both rows and entries (RR-WAKE first, then TEST-HYGIENE-1). Nothing else changed in the merge.
- The first `make gate` after the merge failed (`PASS 864 SKIP 239 FAIL 1`) in my own test `TestStartProc_ChildrenDieWhenTestProcessIsKilled`: the helper started the worker before the coordinator listened, the worker exited on `connect: connection refused`, and the helper reported `children died early`. Not caused by the merge.
- Fix (`36ad5ad`, owner approved): the helper starts the worker only after the coordinator's `/healthz` answers. While checking fault B again, the fixed test passed once with fault B in place: the goroutine meant to retire its thread can be locked to the main thread, which Go never terminates. The helper now parks any goroutine that lands on the main thread (`Gettid() == Getpid()`) and retries on another thread.
- Re-run: `go test -race -count=20 -run TestStartProc ./tests/internal/sectest/` → `ok ... 14.320s`. Fault B (fork on the caller's thread) → `pdeathsig_test.go:136: children died early` → `--- FAIL` in 5 of 5 runs.
- `make gate` after the fix: exit 0, `PASS 865 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`, `GATE PASSED`.
