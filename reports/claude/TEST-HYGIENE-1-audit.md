Task: TEST-HYGIENE-1-audit
Branch: agent/claude/TEST-HYGIENE-1-audit
Audited: agent/claude2/TEST-HYGIENE-1 at e269d8a (report `reports/claude2/TEST-HYGIENE-1.md`)
Date: 2026-12-08

# Audit TEST-HYGIENE-1

## Verdict: APPROVE WITH FINDINGS

The change is test code only and stays within scope. Pdeathsig works: a real faultinject cluster dies when its test binary is SIGKILLed, and the same run without Pdeathsig leaves the coordinator behind. Each rewritten test still fails on an injected production fault I chose myself (six faults, six failures). The builder's late-renewal mutant fails 3 of 3 runs. Every changed test passes `-race -count=50`, and `make gate` passes. One Low finding: the new goroutine scan cannot see a renewal scheduled on a real-time timer. Two Info findings. None blocks the merge.

## Findings

- **F-TH1-audit-1 (Low): the late-renewal check misses renewals scheduled on a real-time timer, and it would pass without checking anything if the stack pattern stopped matching.** `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` waits until no new goroutine with `/internal/worker.` in its stack is left. A `time.AfterFunc` that has not fired yet is not a goroutine. I injected a fault where `ExecuteAndReport`'s defer schedules 3 `renewOnce` calls with `time.AfterFunc(50ms)`. The test passed 3 of 3 runs (check 4). Because the test takes 0.03 s, the renewals fire after it ends. The old version of the test misses this too, so this is not a regression. Second risk: if the agent code moved out of `internal/worker` or the stack format changed, `newGoroutines` would always return empty and the wait would succeed without checking anything. Proposed fix (not applied):
  1. Add a positive control: right after `newLeaseRig`, require `len(newGoroutines(pre)) > 0` (the renewal goroutine must match). If the pattern stops matching, the test then fails instead of passing without checking anything.
  2. Add a source check in `internal/worker` (an `_test.go` file) that fails on `time.AfterFunc`, `time.After(`, `time.NewTimer`, `time.Sleep` and `time.NewTicker` in non-test worker files, except `realClock.NewTimer` (`client.go:109`) and the heartbeat ticker in `Run` (`client.go:218`). Today those two are the only uses. Every agent timer then goes through `a.clock`. Waiting on a fake-clock timer needs a goroutine, which the scan sees.
- **F-TH1-audit-2 (Info): Attack3 `goroutine_leak_1000` now allows goroutines up to 5 s to exit, where the old test waited 50 ms.** A goroutine that outlives its attempt by less than 5 s is no longer reported. That is acceptable, because such a goroutine is not a lasting leak. The real leak fault (budget goroutine never cancelled) still fails with `before=4 after=1004`.
- **F-TH1-audit-3 (Info, outside this task's scope): integration tests start real binaries without Pdeathsig.** `tests/integration/worker_liveness_test.go`, `coordinator_restart_test.go`, `postgres_wiring_test.go`, `leakscan_poll_test.go` and `startup_env_test.go` call `exec.Command` directly, not `sectest.StartProc`. Their children can still outlive a killed `go test`. Candidate follow-up: route them through `StartProc`, or the same spawner.

## Check 1: Scope

What I did: `git diff --stat origin/main...origin/agent/claude2/TEST-HYGIENE-1` after `git fetch origin`.

Real output:
```
 docs/agents/TASKS.md                       |   7 ++
 internal/worker/zz_audit_v23d2b_test.go    |  74 +++++++++++----
 reports/claude2/TEST-HYGIENE-1.md          | 142 +++++++++++++++++++++++++++++
 tests/integration/worker_lease_e2e_test.go |  47 +++++++++-
 tests/internal/sectest/pdeathsig_test.go   | 142 +++++++++++++++++++++++++++++
 tests/internal/sectest/proc.go             |  30 +++++-
 6 files changed, 419 insertions(+), 23 deletions(-)
```

Result: PASS. These are the expected files. The only non-`_test.go` file, `tests/internal/sectest/proc.go`, is a test-helper package. There is no production code under `internal/**` or `cmd/**`.

## Check 2: Pdeathsig design in `proc.go`

What I did: I read `StartProc` and `startOnSpawner`. I ran the proof test 5 times, then a by-hand SIGKILL of a real sectest test binary, then the same by hand with Pdeathsig removed as a control.

Reading:
- **Thread lifetime.** The spawner goroutine calls `runtime.LockOSThread` and never unlocks or returns (`for c := range spawnReq`, and `spawnReq` is never closed). The Go runtime retires a thread only when its locked goroutine exits, so this thread lives as long as the process. If the goroutine lands on the main thread, that is also fine: Go never terminates the main thread.
- **Panic.** `exec.Cmd.Start` returns errors and does not panic. A panic there would be an unrecovered goroutine panic, which kills the whole test binary. Pdeathsig then kills the children, so a panic cannot leave them behind or cause a hang.
- **`t.Parallel`.** `spawnReq` is unbuffered and the spawner only runs `Start`, so concurrent callers queue up and are served one at a time. Nothing can deadlock: each reply channel has a buffer of 1.
- **Pipes and `Wait`.** `Stdout`/`Stderr` are a `SafeBuffer`, so `Start` creates the pipes and their copy goroutines. Those goroutines are not locked to any thread. `Wait` still runs in the per-process goroutine in `StartProc`. On Linux a thread can wait for a child that a sibling thread forked. `Kill9` and `Alive` are unchanged.
- **Cleanup.** `t.Cleanup(func() { p.Kill9() })`, the `started` PID list and `Cleanup()`'s leftover check are unchanged, so every existing caller still gets its process stopped.
- **Grandchildren.** Neither the worker nor the coordinator runs `exec.Command`. Only `cmd/mcbench` does, and it is not started through `StartProc`. So no grandchildren escape.

Real output, `flock ~/.minicloud-heavy.lock go test -count=5 -v -run '^TestStartProc_ChildrenDieWhenTestProcessIsKilled$' ./tests/internal/sectest/`:
```
    pdeathsig_test.go:76: helper pid 970714, children [970722 970734]
--- PASS: TestStartProc_ChildrenDieWhenTestProcessIsKilled (1.96s)
    pdeathsig_test.go:76: helper pid 970743, children [970751 970763]
--- PASS: TestStartProc_ChildrenDieWhenTestProcessIsKilled (0.61s)
    pdeathsig_test.go:76: helper pid 970771, children [970779 970791]
--- PASS: TestStartProc_ChildrenDieWhenTestProcessIsKilled (0.66s)
    pdeathsig_test.go:76: helper pid 970803, children [970811 970823]
--- PASS: TestStartProc_ChildrenDieWhenTestProcessIsKilled (0.61s)
    pdeathsig_test.go:76: helper pid 970831, children [970840 970850]
--- PASS: TestStartProc_ChildrenDieWhenTestProcessIsKilled (0.61s)
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest	4.434s
```

By-hand proof (my own run, not the builder's test). I built the faultinject test binary on this branch (`go test -c ./tests/faultinject/`) and ran `TestFault_WorkerPartition_ProxyBlackhole_ZombieAbortsAndLateCommit409` against `minicloud_claude_test`. Once a `worker` child appeared, I sent `kill -9` to the test binary's PID and checked the children by PID. All of this ran under one `flock` hold:
```
test binary pid 976554
children before kill:
    PID    PPID STAT COMMAND
 976788  976554 Sl   coordinator
 976800  976554 Sl   worker
kill -9 976554 sent
ps -p 976788,976800 after kill:
    PID    PPID STAT COMMAND
ps exit=1
```
Control: the same binary built with the `Pdeathsig` line removed and `p.cmd.Start()` on the caller's thread (in a throwaway worktree):
```
test binary pid 983090
    PID    PPID STAT COMMAND
 983354  983090 Sl   coordinator
 983368  983090 Sl   worker
ps -p 983354,983368 after kill:
    PID    PPID STAT COMMAND
 983354   20001 Sl   coordinator
ps exit=0
```
(I killed the leftover coordinator 983354 afterwards. `ps -p` then printed nothing, exit 1.)

Result: PASS. The design is sound. With the change, both children are gone 1 s after the SIGKILL. Without it, the coordinator survives and is reparented.

## Check 3: Rewritten tests, old vs new, one injected fault each

What I did: I read each rewrite side by side with `origin/main` (diff in the builder's report, re-read in full here). I checked the fake-clock semantics in `internal/worker/workertest`: `Advance` removes fired timers, and `Pending` counts armed ones. I then injected one production fault per test in a throwaway worktree, `~/mc-mut-claude`, detached at `e269d8a`. I ran each test under its own `flock` hold and restored the files after each fault. The faults differ from the builder's except where noted. I removed the worktree afterwards (`git worktree remove ~/mc-mut-claude`; `git worktree list` no longer shows it).

Reading:
- **Attack3 `renew_409_while_decline_in_flight`.** Old: an unchecked `BlockUntil(1, 1s)` before `<-declineStarted`. The budget timer alone could satisfy it, so `Advance` could miss the renewal timer. New: after the decline arrives, a checked `BlockUntil(2, 10s)`. At that point the only timers are the renewal timer and the delivery budget timer. The backoff timer cannot be armed yet, because the decline is held in the handler. The assertion `exec=0 results=0 declines<=1` is unchanged. No sleep is left.
- **Attack3 `goroutine_leak_1000`.** The 50 ms sleep became a bounded poll with the same `before+4` limit (see F-TH1-audit-2).
- **Attack4 `returns_after_2s_abandon_then_recovers`.** The 50 ms sleep became `waitFor` until `SampleMemoryForTest` stops returning `ErrProbeBusyForTest`. Each poll may make one real probe call, which does not affect the checked map. The assertion is unchanged.
- **Attack6 `status_matrix_200_to_599`.** `BlockUntil(3)` is now checked (fatal with the pending count), and the timeouts went from 1 s/2 s to 10 s. The assertions are unchanged.
- **Attack7.** The 1.9 s probe, the 100 ms sleep and the 500 ms threshold became `blockingProbe` plus a causal check: register's probe context ends only at the 2 s `probeCallTimeout`, so a heartbeat that waited for `a.mu` sees `probeCtx.Err() != nil`. This proves the same claim, that heartbeat does not wait for register's lock, with no timing margin.
- **Lease E2E `WorkerWhoseRenewalsStopIsDeclaredLostAndAborts`.** The 2 ms sleep was removed. `step` waits until `isDone()` or `Pending() >= 1`. Because `Advance` removes the fired renewal timer, `Pending` reaches 1 again only after `renewOnce` returns and the next timer is armed. So each renewal has been answered before the next step, and the sleep was redundant.
- **Lease E2E budget test.** See check 4 and F-TH1-audit-1.

Injected faults (each line: fault → real output):

| Test | Fault (production code) | Result |
|---|---|---|
| Attack3 `renew_409…` | `renewLoop` `renewLost`: `cancelTask()` kept, `run.markLost()` removed | `zz_audit_v23d2b_test.go:206: ExecuteAndReport did not return after 409 renewal` → FAIL |
| Attack3 `goroutine_leak_1000` | `deliveryBudget` `stop()` does not call `cancel()` | `zz_audit_v23d2b_test.go:267: goroutine leak: before=4 after=1004` → FAIL |
| Attack4 `returns_after…` | `sampleMemory`: `probeBusy.Store(false)` only when the probe call failed | `zz_audit_v23d2b_test.go:393: timed out waiting for hung probe call to return` → FAIL |
| Attack6 `status_matrix…` | `deliverDecline`: 429 treated as a final refusal | `zz_audit_v23d2b_test.go:585: status 429: renew, budget and backoff timers not armed; pending=0` → FAIL |
| Attack7 | `sendHeartbeat` holds `a.mu` for its whole call (close to the builder's fault) | `zz_audit_v23d2b_test.go:682: heartbeat/availableSlots finished only after register gave up its probe call (context deadline exceeded, took 2.002215722s)` → FAIL |
| Lease lost E2E | `renewOnce`: 409 maps to `renewTransient` instead of `renewLost` | `worker_lease_e2e_test.go:221: agent did not finish` → FAIL |

My first Attack7 fault (`availableSlots` takes `a.mu`) was invalid: `postRegister` calls `availableSlots` while register already holds `a.mu`, so register deadlocked on itself and the run hit the 300 s timeout. I replaced it with the heartbeat fault above.

Result: PASS. No `time.Sleep` or unchecked fake-clock step is left where a test relies on ordering. The sleeps that remain are bounded poll intervals inside `waitFor`/`BlockUntil`. Every assertion proves what it proved before, and every test fails on its fault.

## Check 4: Delivery-budget late-renewal count

What I did: I re-applied the builder's fault (`ExecuteAndReport`'s defer starts a goroutine that calls `renewOnce` 3 times after return) and ran `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` 3 times, each run under its own `flock` hold. I also tried a real-time-timer variant (F-TH1-audit-1).

Real output:
```
run 1: worker_lease_e2e_test.go:305: 3 renewals after the agent returned over 40 s, want at most the one cancelled request  --- FAIL (0.03s)
run 2: worker_lease_e2e_test.go:305: 4 renewals after the agent returned over 40 s, want at most the one cancelled request  --- FAIL (0.04s)
run 3: worker_lease_e2e_test.go:305: 3 renewals after the agent returned over 40 s, want at most the one cancelled request  --- FAIL (0.04s)
```
(In run 2, the one allowed cancelled renewal also arrived, which makes 4.)

Variant: the defer schedules 3 `renewOnce` calls with `time.AfterFunc(50ms, …)`, `-count=3`:
```
--- PASS: TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob (0.03s)
--- PASS: TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob (0.03s)
--- PASS: TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob (0.03s)
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	0.107s
```

Result: PASS for the builder's claim (3 of 3 fail). The real-time-timer variant passes, which is F-TH1-audit-1.

## Check 5: Stack-trace matching on `/internal/worker.`

What I did: I read `workerGoroutines`/`newGoroutines` and checked which goroutines the pattern matches.

Reading:
- Goroutine IDs are never reused in Go, so keying by the `goroutine N` header is safe.
- A goroutine that worker code creates matches even while it runs code from another package, because its `created by …/internal/worker.(*Agent)…` line contains the pattern. Goroutines that `net/http` starts (`persistConn` read/write loops) do not match, and they do not need to: an HTTP request blocks a worker-frame goroutine until the response arrives.
- `/internal/worker/workertest.` does not match, because the pattern needs a `.` right after `worker`.
- Failure in the safe direction: a parallel test that runs worker code would make the wait time out (a flaky failure, not a false pass). The package has no `t.Parallel`.
- Failure in the unsafe direction (the test passes while the worker misbehaves): (a) a renewal scheduled on a real-time timer has no goroutine until it fires, as shown in check 4; (b) a package move or a change in the stack format makes the scan always return empty, so the test passes without checking anything.

Result: fragile in the unsafe direction in those two cases. The proposed fix is in F-TH1-audit-1 (a positive control, plus a source check that keeps every agent timer on `a.clock`). I edited nothing.

## Check 6: Short repetition and `make gate`

What I did: `go test -race -count=50 -v -run '^<Test>$' <pkg>` once per changed test, each command under its own `flock ~/.minicloud-heavy.lock`, then `flock ~/.minicloud-heavy.lock make gate`.

Real output:
```
TestStartProc_ChildrenDieWhenTestProcessIsKilled exit=0 PASS 50 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest	32.582s
TestAudit_V23d2b_Attack3_CheckLeaseRenewalRacesAndLeak exit=0 PASS 50 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	19.034s
TestAudit_V23d2b_Attack4_ProbeMisbehaviour exit=0 PASS 50 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	101.399s
TestAudit_V23d2b_Attack6_DeclineMatrixAndRedirects exit=0 PASS 50 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	43.344s
TestAudit_V23d2b_Attack7_RegistrationLockAndProbeTiming exit=0 PASS 50 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	1.200s
TestWorkerLeaseE2E_WorkerWhoseRenewalsStopIsDeclaredLostAndAborts exit=0 PASS 50 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	1.743s
TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob exit=0 PASS 50 FAIL 0 ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	3.298s
```
The first `make gate` failed (`PASS 867 SKIP 239 FAIL 2`). Both failures were `TestCitations/RuleA_RepoPaths`, caused by my own new TASKS entry: it named the optional audit test files, which I did not create. I removed those names. `make gate` then passed (exit 0):
```
PASS 868 SKIP 239 FAIL 0
DB COVERAGE OK: 660 database skips, each in exactly one target
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

Result: PASS. 0 failures in 350 race runs. The gate is green on this branch.

## What I changed

- `docs/agents/TASKS.md`: a TEST-HYGIENE-1-audit row at the end of the Active table and an entry after TEST-HYGIENE-1.
- `reports/claude/TEST-HYGIENE-1-audit.md`: this report.
- No test files added. I did not touch the builder's files.

Environment: `go1.27.4 linux/amd64`, 12 cores, test DB `minicloud_claude_test`. The lock was shared, so load varied.

## Final message

TEST-HYGIENE-1 audit: APPROVE WITH FINDINGS. Test code only, in scope. Pdeathsig works: I SIGKILLed a real faultinject test binary and its coordinator and worker were gone by PID, and the same run without Pdeathsig left the coordinator behind. Each rewritten test caught a fault I injected, and the builder's late-renewal fault fails 3 of 3. All 7 changed tests pass `-race -count=50`, and `make gate` passes. One Low finding (F-TH1-audit-1): the new goroutine scan cannot see a renewal on a real-time timer, and it would pass without checking anything if the stack pattern stopped matching. I propose a positive control and a source check, and edited nothing. Two Info findings.
