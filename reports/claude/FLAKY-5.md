Task: FLAKY-5 (fix the three worker flakes from `reports/gemini/FLAKY-5-investigate.md`, one a production race; plus the `two_workers_never_share` flake from `reports/gemini/GATE-3-followups.md`)
Branch: agent/claude/FLAKY-5
Base: `origin/main` at `a76cff8` (PR #117, GATE-3; contains the FLAKY-5-investigate merge `6e89147`, PR #116). `origin/main` at `66e834e` (PR #118, GATE-3-followups) merged in at `e674d2e`.
Work tip (last commit before this report): ab1bbf0
Date: 2026-12-08

# Handoff FLAKY-5

Labels: **[Decided]** = shipped code, task file, or measured in this session. **[Proposed]** = judgement.

**Summary.** **[Decided]**
- All four flakes fixed, each with 0 failures in 500 `-race` runs idle and 500 with `-cpu 1` (section 5).
- One production fix: `sampleMemory` (`internal/worker/resource_check.go`) now clears `probeBusy` before it sends the probe result. Before, a healthy probe could make the next demand job decline with `probe_unknown`, and make a registration report `checks_resources=false`.
- Three test-only fixes: `TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal`, `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob`, and `TestBackfill_V23g_RulesStillApply/two_workers_never_share` (the last one was already pushed as `0fc200f`).
- `make gate` passed twice in a row; `make test-db` and `make test-security` passed (section 6).

## 1. Commits [Decided]

| Commit | File | Change |
|---|---|---|
| `0fc200f` | `internal/storage/postgres/backfill_test.go` | `newHOL` takes optional repository options applied after its 100 ms node lock timeout; only `two_workers_never_share` passes `WithSweepLockTimeout(5s)`. |
| `a01243e` | `internal/worker/resource_check.go` (`sampleMemory` only), `internal/worker/export_test.go`, `internal/worker/resource_check_test.go` | Production fix plus `TestWorker_Check_BackToBackProbeNeverBusy` and two test seams (`SampleMemoryForTest`, `ErrProbeBusyForTest`). |
| `5fdd33d` | `internal/worker/zz_audit_v23d2b_test.go` | Attack13 without sleeps. |
| `ab1bbf0` | `tests/integration/worker_lease_e2e_test.go` | No in-flight renewal handled after the clock moves. |
| (this commit) | `docs/agents/TASKS.md`, `reports/claude/FLAKY-5.md` | One `FLAKY-5` row and entry; this report. |

`CHANGELOG.md` not touched: AGENTS.md says it is updated at merge by the owner or by a task that owns it, so no rule requires a line from this task.

## 2. Production race in `sampleMemory` [Decided]

**Cause** (Gemini's report, confirmed by the mutant below): the probe goroutine sent on the buffered `ch` and only then ran `defer a.probeBusy.Store(false)`. The caller could receive, return and release `checkMu`, and the next caller's `CompareAndSwap(false, true)` still saw `true`, so it got `errProbeBusy`.

**Fix.** The goroutine keeps its result in `r`; one deferred function recovers a panic into `r`, then runs `a.probeBusy.Store(false)`, then `ch <- r`. The clear comes before the send on both the normal and the panic path. The abandoned-probe rule still holds: a call that has not returned has not reached the defer, so `probeBusy` stays true and later calls get `errProbeBusy` at once.

**Tests.**
- (a) New `TestWorker_Check_BackToBackProbeNeverBusy`: 2,000 back-to-back `sampleMemory` calls under `checkMu` with a fast probe, then 2,000 with a probe that panics; none may return `errProbeBusy`.
- (b) Abandoned-probe behaviour is already covered: `TestWorker_Check_ProbeHangs` (a hung probe is abandoned after about 2 s; the next check declines `probe_unknown` without a second probe call; once the call returns the probe is used again) and the `probe_busy` subtest of `TestWorker_Register_ChecksResources_FalseLogsCause`. Both pass unchanged, so no new test was added.
- (c) Mutant proof, throwaway worktree in the scratchpad (removed afterwards):
  - Old code (clear after the send) plus `time.Sleep(10 * time.Millisecond)` after each `ch <- ...` send:
    ```
    --- FAIL: TestWorker_Check_CheckMu_Barrier (0.20s)
        resource_check_fix2_test.go:163: declines [probe_unknown] executions 1 probe calls 1; want [memory], 1, 2
    --- FAIL: TestWorker_Check_BackToBackProbeNeverBusy (0.00s)
        resource_check_test.go:916: panics=false call 1: the previous resource probe call has not returned
    ```
    The panic path alone (test limited to `panics=true`) also fails: `panics=true call 1: the previous resource probe call has not returned`.
  - Fixed code plus the same 10 ms sleep after `ch <- r`: `go test -race -count=1 ./internal/worker/` → `ok ... 28.246s` (the whole package, nothing fails).

## 3. `TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal` (test bug) [Decided]

**Cause** (Gemini): four `time.Sleep(10ms)` + `clk.Advance(3s)` steps assumed the renewal reaches the server before the retried `/result` succeeds; when both timers fired in one advance, the result could win, `ExecuteAndReport` returned and cancelled the renewal (`renews=0`).

**Fix.** Gemini's proposal, slightly changed:
- `/result` answers 503 until at least one renewal has landed (`results.Add(1) == 1 || renews.Load() == 0`), so delivery is always still retrying when a renewal arrives.
- No sleeps: each step polls (1 ms, bounded by 3 s) until either the run has finished or the renewal, delivery-budget and delivery-backoff timers are all armed (`clk.Pending() >= 3`), then advances 3 s. At most 15 steps (45 s, inside the 60 s delivery budget). The "finished" check is mine: with plain `BlockUntil(3)` the last step waited 3 s for timers that never come because the run had already ended.
- Same final assertion: `declines == 1`, `results >= 2`, `renews >= 1`. What the test proves is unchanged: the renewal keeps running while the fallback `/result` is retried.

## 4. `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` (test bug) [Decided]

**Cause** (Gemini): the renewal timer and the delivery budget both fire at t0+60 s. The agent cancels that renewal on giving up, but the coordinator handler can still be running it while the test advances the clock 40 s; the late `RenewLease` stamps an expiry past the end of the sweep loop.

**Fix.** Neither of Gemini's two options. More sweep ticks would leave a smaller window open. Dropping renewals before the last advance would stop the test proving that renewals stop with the agent. Instead the rig wrapper:
- counts running handlers (`inFlight`, incremented before anything else);
- once `ExecuteAndReport` has returned, the test sets `returned`; later `/renew` requests get 503 and are counted (`late`);
- the test then waits (bounded) until `inFlight == 0` before moving the clock.

A handler that read `returned` as false incremented `inFlight` first, so the wait covers it. Any later handler is refused, so no renewal is handled after the clock moves.

What the test proves is kept and slightly tightened: the lease lapses and the sweeper reclaims the job (RETRYING/LOST), and the new assertion `late <= 1` over the 40 s fails if the agent keeps renewing after giving up (it would send one every 10 s). Only the one cancelled request may arrive.

## 5. Proof runs [Decided]

Each run: `go test -race [-cpu 1] -count=500 -v -run '^<name>$' <pkg>`, counts from `--- PASS` / `--- FAIL` lines, machine otherwise idle (runs one after another, 2026-12-08 12:58–13:03 +05:30).

| Test | Before (Gemini, idle / `-cpu 1`) | After idle | After `-cpu 1` |
|---|---|---|---|
| `TestWorker_Check_BackToBackProbeNeverBusy` (new, guards the production fix) | n/a (new); fails 1/1 on the mutant | 500 pass, 0 fail (40.4 s) | 500 pass, 0 fail (28.4 s) |
| `TestWorker_Check_CheckMu_Barrier` | 0/200 and 0/200; mutant 1/1 fail | 500 pass, 0 fail (102.9 s) | 500 pass, 0 fail (102.8 s) |
| `TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal` | 2/200 and 2/200 fail | 500 pass, 0 fail (3.3 s) | 500 pass, 0 fail (3.6 s) |
| `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` | 1/200 and 0/200 fail | 500 pass, 0 fail (22.6 s) | 500 pass, 0 fail (23.3 s) |
| `TestBackfill_V23g_RulesStillApply/two_workers_never_share` (`0fc200f`, `minicloud_claude_test`) | 199/200 fail under load (`reports/gemini/GATE-3-followups.md`) | 500 pass, 0 fail | 500 pass, 0 fail |

For the last row, `TestAudit_V23g_NodeLockTimeoutBeforeBackfill`, which keeps the 100 ms timeout, was also 500/0 idle and 500/0 `-cpu 1` (recorded in the `0fc200f` commit message).

## 6. Gates [Decided]

All at work tip `ab1bbf0`, one after another, after the proof runs.
- `make gate` run 1 (13:03:44 +05:30): exit 0, `PASS 856 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`, `GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5)`.
- `make gate` run 2 (13:04:17 +05:30): exit 0, same counts and lines.
- `make test-db` (13:04:49 +05:30, `minicloud_claude_test`): exit 0; `ok` for `internal/storage/postgres` (214.2 s), `internal/coordinator` (4.5 s), `tests/integration` (21.7 s), `tests/review` (1.3 s); 0 `--- FAIL`, 0 `--- SKIP`.
- `make test-security` (13:08:54 +05:30): exit 0; `ok` for `tests/faultinject` (142.0 s) and `tests/abuse` (49.4 s); 0 `--- FAIL`, 0 `--- SKIP`.

## 7. Remaining (listed, not fixed; out of this task's owned files) [Decided]

Gemini's similar timing patterns (`reports/gemini/FLAKY-5-investigate.md` section 4), untouched:
- `internal/worker/zz_audit_v23d2b_test.go`: Attack3 (`clk.Advance(time.Second)` without `BlockUntil`; `time.Sleep(50ms)`), Attack4 (`time.Sleep(50ms)`), Attack6 (`clk.Advance(6s)` loop without `BlockUntil`), Attack7 (`time.Sleep(100ms)` before asserting `regCalled` / `checksResources`).
- `internal/worker/resource_check_fix2_test.go`: `TestWorker_Check_CheckMu_Barrier` still uses a 200 ms `time.After`; it passed 1,000 of 1,000 above.
- `tests/integration/worker_lease_e2e_test.go`: `TestWorkerLeaseE2E_WorkerWhoseRenewalsStopIsDeclaredLostAndAborts` (`time.Sleep(2ms)` inside the `r.step` loop).

## 8. Open questions

None.
