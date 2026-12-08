Task: FLAKY-5-audit
Branch: agent/gemini/FLAKY-5-audit
Work tip (last commit before this report): 5af7318
Date: 2026-12-08

# Review FLAKY-5

Labels: **[Decided]** = shipped code, task file, or executed in this session. **[Proposed]** = judgement.

**Commit reviewed:** `0462522` (PR #119, merge of `agent/claude/FLAKY-5` tip `8a9f619` into `origin/main`).
**Verdict:** **APPROVE WITH FINDINGS** (0 blockers, 0 major, 1 minor).

All five tests passed 500/500 idle and 500/500 with `-cpu 1` under `-race` (5,000 runs total, 0 failures). The `sampleMemory` fix is sound on both the normal and panic paths, preserves the abandoned-probe guard, and leaks no goroutines.

---

## Findings

- **F-FLAKY-5-audit-1** (severity: **minor**, location: `tests/integration/worker_lease_e2e_test.go:279-296`, evidence label: **executed**):
  The new assertion `r.late.Load() <= 1` in `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` only catches late renewals that arrive in the microseconds before `t.Cleanup(ts.Close)`, because the subsequent 8x `r.clk.Advance(5 * time.Second)` loop does not yield or wait for background timers. In a throwaway mutant where `ExecuteAndReport`'s defer spawned a background goroutine calling `a.renewOnce` 3 times after return, the test still passed (`--- PASS ... 0.05s`) and the 3 calls hit `dial tcp ...: connect: connection refused` after `ts.Close()`.
  - *Suggested fix:* **[Proposed]** Keep as-is or add a brief `runtime.Gosched()` / `waitFor` if strict post-return renewal detection is desired later; the test's primary property (lease kept alive during 59s retry, then reclaimed to `RETRYING/LOST` after budget exhaustion) is intact and verified.

---

## A. Builder claims re-run (`0462522`, before adding audit test) [Decided]

### A.1 Gates (`make gate`, `make test-db`, `make test-security`)

| Check | Builder (`reports/claude/FLAKY-5.md`) | Audit re-run (real output) | Match |
|---|---|---|---|
| `make gate` | exit 0, `PASS 856 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips` | exit 0, `PASS 856 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`, `GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5)` (load `1.03, 1.00, 1.27`) | yes |
| `make test-db` | exit 0; `postgres` 214.2s, `coordinator` 4.5s, `integration` 21.7s, `review` 1.3s; 0 FAIL, 0 SKIP | exit 0; `PASS 366 SKIP 0 FAIL 0`; `postgres` 216.470s, `coordinator` 4.494s, `integration` 20.978s, `review` 1.285s (load `1.72, 1.22, 1.34`, `minicloud_gemini_test`) | yes |
| `make test-security` | exit 0; `faultinject` 142.0s, `abuse` 49.4s; 0 FAIL, 0 SKIP | exit 0; `PASS 84 SKIP 0 FAIL 0`; `tests/faultinject` 141.921s, `tests/abuse` 49.223s (load `1.60, 1.66, 1.60`) | yes |

### A.2 `-race -count=500` stress runs (idle and `-cpu 1`)

Load before loop: `13:31:25 up 17:11, 1 user, load average: 1.47, 1.58, 1.59`. Load after loop: `13:56:30 up 17:36, 1 user, load average: 2.08, 2.47, 2.22`.

```text
TestWorker_Check_BackToBackProbeNeverBusy [idle] rc=0 PASS=500 SKIP=0 FAIL=0 | ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	40.025s
TestWorker_Check_BackToBackProbeNeverBusy [cpu1] rc=0 PASS=500 SKIP=0 FAIL=0 | ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	27.308s
TestWorker_Check_CheckMu_Barrier [idle] rc=0 PASS=500 SKIP=0 FAIL=0 | ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	102.609s
TestWorker_Check_CheckMu_Barrier [cpu1] rc=0 PASS=500 SKIP=0 FAIL=0 | ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	102.466s
TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal [idle] rc=0 PASS=500 SKIP=0 FAIL=0 | ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	3.296s
TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal [cpu1] rc=0 PASS=500 SKIP=0 FAIL=0 | ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	3.479s
TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob [idle] rc=0 PASS=500 SKIP=0 FAIL=0 | ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	22.392s
TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob [cpu1] rc=0 PASS=500 SKIP=0 FAIL=0 | ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	23.002s
TestBackfill_V23g_RulesStillApply/two_workers_never_share [idle] rc=0 PASS=500 SKIP=0 FAIL=0 | ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	597.304s
TestBackfill_V23g_RulesStillApply/two_workers_never_share [cpu1] rc=0 PASS=500 SKIP=0 FAIL=0 | ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	577.854s
```

Match: **yes** (all 5 tests, both idle and `-cpu 1`: 500 PASS, 0 FAIL).

---

## B. Attacks [Decided]

### Attack 1: Production change (`internal/worker/resource_check.go`, `sampleMemory`)
- **What I did:** Read `internal/worker/resource_check.go` and inspected `git show a01243e`. Added `TestAudit_FLAKY5_AbandonedProbeKeepsBusyNoGoroutineLeak` in `internal/worker/zz_audit_flaky5_test.go` using a `memProbe` with `hang` that blocks past `probeCallTimeout` (2s), verifies 20 in-between calls return `ErrProbeBusyForTest` within 100ms with `p.n() == 1` and `runtime.NumGoroutine() <= before+2`, closes `hang`, waits for recovery, and polls `runtime.NumGoroutine() <= before`. Also verified the test fails if `ch` is made unbuffered (`make(chan res)`).
- **Real output:**
  - `git show a01243e --stat`: only `internal/worker/resource_check.go` (`sampleMemory` lines 68-84), `internal/worker/export_test.go`, `internal/worker/resource_check_test.go` changed.
  - `go test -race -count=1 -v -run '^TestAudit_FLAKY5_AbandonedProbeKeepsBusyNoGoroutineLeak$' ./internal/worker/`:
    `--- PASS: TestAudit_FLAKY5_AbandonedProbeKeepsBusyNoGoroutineLeak (2.02s)` / `PASS` / `ok ... 3.031s`.
  - Unbuffered `ch` mutant in `~/mc-mut-gemini`:
    `zz_audit_flaky5_test.go:88: goroutine leak after abandoned probe returned: before=3 after=4` / `--- FAIL: TestAudit_FLAKY5_AbandonedProbeKeepsBusyNoGoroutineLeak (4.02s)`.
- **Result:** Confirmed (a) `a.probeBusy.Store(false)` runs before `ch <- r` on both normal and panic paths; (b) abandoned-probe rule holds without stacking goroutines; (c) no goroutine leak on late return; (d) nothing else in `resource_check.go` changed.

### Attack 2: Mutant proof (`~/mc-mut-gemini`, removed afterwards)
- **What I did:** Applied four mutations to `internal/worker/resource_check.go` in `~/mc-mut-gemini`.
- **Real output:** See Mutation Table below.
- **Result:** All four mutations are caught by the test suite.

### Attack 3: Test fixes did not weaken the tests
- **What I did:** Compared old vs new assertions from `git show 5fdd33d ab1bbf0 0fc200f` and injected faults in `~/mc-mut-gemini`.
  1. **Attack13** (`internal/worker/zz_audit_v23d2b_test.go`): Old waited with 4x `time.Sleep(10ms)+clk.Advance(3s)` and asserted `declines == 1 && results >= 2 && renews >= 1`. New keeps `/result` at `503` until `renews.Load() > 0`, polls `done` or `clk.Pending() >= 3`, and keeps the exact same assertion `declines.Load() != 1 || results.Load() < 2 || renews.Load() < 1`.
  2. **Lease E2E** (`tests/integration/worker_lease_e2e_test.go`): Old asserted `RUNNING/RUNNING` for 59s, waited for `ExecuteAndReport` at +61s, advanced 40s, asserted `RETRYING/LOST`. New keeps all of those assertions and adds `inFlight == 0` wait + `r.late.Load() <= 1`. (See `F-FLAKY-5-audit-1` regarding background goroutine timing.)
  3. **`two_workers_never_share`** (`internal/storage/postgres/backfill_test.go`): Old used `newHOL(t, 50)` (100ms sweep lock timeout) and asserted no worker error, no duplicate job in `seen`, and `COUNT(*) > 1` attempts == 0 with `len(seen) == 2*rounds`. New only overrides `WithSweepLockTimeout(5*time.Second)` for this subtest while keeping `100ms` for `TestAudit_V23g_NodeLockTimeoutBeforeBackfill` and all assertions identical.
- **Real output (fault injections in `~/mc-mut-gemini`):**
  - Attack13 fault (`stopRenew()` before `a.deliverDecline` in `internal/worker/client.go`):
    `zz_audit_v23d2b_test.go:793: fallback delivery did not finish; declines=1 results=15 renews=0` -> `--- FAIL` (48.01s).
  - Lease E2E fault (sweeper no-op in `internal/storage/inmemory.go`):
    `worker_lease_e2e_test.go:292: job RUNNING attempt RUNNING, want RETRYING/LOST after the worker gave up and the lease lapsed` -> `--- FAIL` (0.05s).
  - `two_workers_never_share` fault (allowing `'RUNNING'` in `assignment.go` / skipping transition check in `repository.go`):
    `backfill_test.go:537: round 0 w_1: invalid request payload or parameters` -> `--- FAIL` (0.56s).
- **Result:** None of the three test fixes weakened the core assertions.

### Attack 4: `internal/worker/export_test.go`
- **What I did:** Read `internal/worker/export_test.go:85-93`.
- **Real output:** Adds only `SampleMemoryForTest` and `ErrProbeBusyForTest` in a `_test.go` file (`package worker`).
- **Result:** Test-only; adds no production surface.

### Attack 5: Remaining timing patterns
- **What I did:** Checked `git diff --stat a76cff8..0462522` on `internal/worker/zz_audit_v23d2b_test.go`, `internal/worker/resource_check_fix2_test.go`, and `tests/integration/worker_lease_e2e_test.go`, and compared against `reports/gemini/FLAKY-5-investigate.md` section 4 and `reports/claude/FLAKY-5.md` section 7.
- **Real output:** `resource_check_fix2_test.go` has 0 diff; `zz_audit_v23d2b_test.go` only changed Attack13; `worker_lease_e2e_test.go` only changed `leaseRig` and `DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob`. All 6 remaining patterns (Attack3, Attack4, Attack6, Attack7, `TestWorker_Check_CheckMu_Barrier`, `WorkerWhoseRenewalsStopIsDeclaredLostAndAborts`) are untouched and listed in `reports/claude/FLAKY-5.md` section 7.
- **Result:** Confirmed.

### Attack 6: Docs (`docs/agents/TASKS.md`)
- **What I did:** Checked `git show 8a9f619 -- docs/agents/TASKS.md` and grepped for conflict markers.
- **Real output:** One row and one entry for `FLAKY-5` added; `grep -rnE '^(<<<<<<<|=======|>>>>>>>)' docs/agents/TASKS.md` returned `NO CONFLICT MARKERS`.
- **Result:** Confirmed.

---

## Mutation Table (`~/mc-mut-gemini`, removed afterwards) [Decided]

| Mutant | Test run | Real failure output | Caught |
|---|---|---|---|
| M1: Old order (`defer probeBusy.Store(false)` after send) + 10ms sleep | `TestWorker_Check_CheckMu_Barrier`, `TestWorker_Check_BackToBackProbeNeverBusy` | `declines [probe_unknown] executions 1 probe calls 1; want [memory], 1, 2` and `panics=false call 1: the previous resource probe call has not returned` | yes |
| M2: `probeBusy.Store(false)` before `p.Telemetry` | `TestWorker_Check_ProbeHangs`, `TestWorker_Register_ChecksResources_FalseLogsCause` | `declines [probe_unknown probe_unknown] probe calls 2, want two probe_unknown and 1 call` and `causes [probe_error probe_error], want [probe_error probe_busy]` | yes |
| M3: Panic path not clearing `probeBusy` | `TestWorker_Check_BackToBackProbeNeverBusy` | `panics=true call 1: the previous resource probe call has not returned` | yes |
| M4: Panic path not sending on `ch` | `TestWorker_Check_BackToBackProbeNeverBusy` (`-timeout 10s`) | `panic: test timed out after 10s` | yes |
| M5: Unbuffered `ch := make(chan res)` | `TestAudit_FLAKY5_AbandonedProbeKeepsBusyNoGoroutineLeak` | `zz_audit_flaky5_test.go:88: goroutine leak after abandoned probe returned: before=3 after=4` | yes |

---

## Tests Added [Decided]

- `internal/worker/zz_audit_flaky5_test.go`: `TestAudit_FLAKY5_AbandonedProbeKeepsBusyNoGoroutineLeak` — verifies abandoned probe keeps `probeBusy` true without stacking goroutines, clears after returning, and exits without leaking a goroutine (guarded by M5 above).

---

## Final Gate (`5af7318`, after all test/doc edits and worktree removal) [Decided]

- `make gate`: exit 0, `PASS 857 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`, `GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5)`.
- `git worktree list`: `~/mc-mut-gemini` removed.
