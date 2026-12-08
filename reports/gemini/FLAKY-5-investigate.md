Task: FLAKY-5-investigate
Branch: agent/gemini/FLAKY-5-investigate
Work tip (last commit before this report): 49294a7
Date: 2026-12-08

# FLAKY-5-investigate — Three worker test flakes

Decided (owner, 2026-12-08): fix these three flakes before the `v1.4.0` release. This task investigates only (no test or production code edited); Claude Code fixes them in a later task from this report.

---

## 1. `TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal` (`internal/worker/zz_audit_v23d2b_test.go:739`)

**Classification:** Test bug.

### Reproduce
- Idle run (`2026-12-08T11:10:10+05:30`, `go test -race -count=200 -run '^TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal$' ./internal/worker/`): **2 failures out of 200**.
- CPU-constrained run (`2026-12-08T11:10:33+05:30`, `go test -race -cpu 1 -count=200 -run '^TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal$' ./internal/worker/`): **2 failures out of 200**.

Real failure output (from idle run):
```
2026/12/08 11:10:19 INFO executing job assignment job_id=j1 attempt_id=a1 task_type=spy timeout_seconds=10
2026/12/08 11:10:19 WARN final memory check failed; declining the attempt without running it job_id=j1 attempt_id=a1 reason=memory available_mib=10 reserve_mib=0 recent_mib=0 demand_mib=100
2026/12/08 11:10:19 WARN coordinator did not take the decline; reporting one TRANSIENT failure instead job_id=j1 attempt_id=a1 status=404 code=""
2026/12/08 11:10:19 WARN transient error reporting result to coordinator, retrying job_id=j1 attempt_id=a1 status=503 err="report failed with status 503" attempt=1
2026/12/08 11:10:19 INFO result successfully committed job_id=j1 attempt_id=a1 exit_code=1
2026/12/08 11:10:19 WARN lease renewal transport error job_id=j1 attempt_id=a1 err="Post \"http://127.0.0.1:44977/v1/jobs/j1/attempts/a1/renew\": context canceled"
--- FAIL: TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal (0.04s)
    zz_audit_v23d2b_test.go:784: declines=1 results=2 renews=0
```

### Cause
Confirmed by code reading (`internal/worker/zz_audit_v23d2b_test.go:751-777`, `internal/worker/client.go:848-868`, `internal/worker/client.go:934-977`) and executed failure logs:
1. The test uses `time.Sleep(10 * time.Millisecond)` + `clk.Advance(3 * time.Second)` four times without waiting for `renewLoop` and `deliverResult` to arm their timers (`clk.Pending()`).
2. `LeaseDurationSeconds` is `9` (so `renewLoop` fires every `3s`), while `deliverResult`'s first backoff is shorter (`ComputeBackoffWithJitter(1, deliveryBackoffBase, deliveryBackoffMax)` < `3s`).
3. When `clk.Advance(3 * time.Second)` fires both `renewLoop`'s `3s` timer and `deliverResult`'s backoff timer together, `deliverResult` can send its second `POST /result`, receive `200 OK`, return from `ExecuteAndReport`, and run `defer stopRenew()` before `renewLoop`'s `POST /renew` reaches the `httptest.Server` handler (`context canceled`, `renews=0`).

### Proposed fix (Proposed)
In `internal/worker/zz_audit_v23d2b_test.go`:
1. Keep `/result` returning `503` until at least one renewal has been observed:
   ```go
   // line 752:
   if results.Add(1) == 1 || renews.Load() == 0 {
       w.WriteHeader(http.StatusServiceUnavailable)
       return
   }
   ```
2. Replace the fixed `time.Sleep(10 * time.Millisecond)` + 4x `clk.Advance(3 * time.Second)` loop (lines 774-777) with a bounded `clk.BlockUntil(3, 3*time.Second)` + `clk.Advance(3 * time.Second)` loop until `renews.Load() >= 1` and `done` closes (3 pending timers: `renewLoop`, `deliveryBudget`, `deliverResult` backoff).

### Proof plan
Run `go test -race -count=500 -run '^TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal$' ./internal/worker/` both idle and with `-cpu 1`; require 0 failures.

---

## 2. `TestWorker_Check_CheckMu_Barrier` (`internal/worker/resource_check_fix2_test.go:142`)

**Classification:** **Production bug (Major)**.

### Reproduce
- Idle run (`2026-12-08T11:11:09+05:30`, `go test -race -count=200 -run '^TestWorker_Check_CheckMu_Barrier$' ./internal/worker/`): **0 failures out of 200** (`41.601s`).
- CPU-constrained run (`2026-12-08T11:11:58+05:30`, `go test -race -cpu 1 -count=200 -run '^TestWorker_Check_CheckMu_Barrier$' ./internal/worker/`): **0 failures out of 200** (`41.588s`).
- Deterministic reproduction in throwaway worktree `~/mc-mut-gemini` (removed afterwards): adding `time.Sleep(10 * time.Millisecond)` right after `ch <- res{t.MemoryAvailableBytes, err}` in `internal/worker/resource_check.go:79` (before the inner goroutine's `defer a.probeBusy.Store(false)` runs) fails `TestWorker_Check_CheckMu_Barrier` **1/1 deterministically** at line 163:

```
2026/12/08 11:12:49 INFO executing job assignment job_id=job-a attempt_id=a task_type=spy timeout_seconds=60
2026/12/08 11:12:49 INFO executing job assignment job_id=job-b attempt_id=b task_type=spy timeout_seconds=60
2026/12/08 11:12:49 WARN final memory check failed; declining the attempt without running it job_id=job-b attempt_id=b reason=probe_unknown available_mib=unknown reserve_mib=100 recent_mib=0 demand_mib=500
2026/12/08 11:12:49 INFO decline delivered job_id=job-b attempt_id=b reason=probe_unknown
--- FAIL: TestWorker_Check_CheckMu_Barrier (0.20s)
    resource_check_fix2_test.go:163: declines [probe_unknown] executions 1 probe calls 1; want [memory], 1, 2
FAIL
```

### Cause
Confirmed by code reading (`internal/worker/resource_check.go:60-86`) and deterministic reproduction above:
1. `sampleMemory` uses `a.probeBusy.CompareAndSwap(false, true)` to guard against stacking goroutines on a hung probe, and spawns a goroutine that clears it via `defer a.probeBusy.Store(false)` and sends the result on a **buffered** channel `ch := make(chan res, 1)` (`resource_check.go:69-80`).
2. Because `ch` is buffered, `ch <- res{...}` succeeds without waiting for the receiver, so the caller (`sampleMemory`) can receive `r := <-ch`, return from `finalCheck`, and release `a.checkMu` **before** the inner goroutine executes `defer a.probeBusy.Store(false)`.
3. The next attempt waiting on `a.checkMu.Lock()` enters `sampleMemory`, sees `a.probeBusy` still `true`, and returns `errProbeBusy` (`probe_unknown`) even though the previous probe call has already returned. In production, any concurrent or back-to-back memory-demand jobs on a multi-slot worker can spuriously decline with `probe_unknown`.

### Proposed fix (Proposed)
In `internal/worker/resource_check.go:69-80`, clear `a.probeBusy.Store(false)` **before** sending on `ch` (on both normal return and panic), so `ch <- r` establishes a happens-before edge with `r := <-ch`:
```go
	ch := make(chan res, 1)
	go func() {
		var r res
		defer func() {
			if rec := recover(); rec != nil {
				logAgentPanic("resource_probe", nil, rec)
				r = res{err: errors.New("resource probe panicked")}
			}
			a.probeBusy.Store(false)
			ch <- r
		}()
		t, err := p.Telemetry(pctx)
		r = res{t.MemoryAvailableBytes, err}
	}()
```

### Proof plan
1. Keep the `time.Sleep(10 * time.Millisecond)` mutation in `~/mc-mut-gemini` and verify `TestWorker_Check_CheckMu_Barrier` fails before the fix and passes after the fix (mutation proof).
2. Run `go test -race -count=200 -run '^TestWorker_Check_CheckMu_Barrier$' ./internal/worker/` both idle and with `-cpu 1`; require 0 failures.

---

## 3. `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` (`tests/integration/worker_lease_e2e_test.go:237`)

**Classification:** Test bug.

### Reproduce
- Idle run (`2026-12-08T11:12:58+05:30`, `go test -race -count=200 -run '^TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob$' ./tests/integration/`): **1 failure out of 200**.
- CPU-constrained run (`2026-12-08T11:13:12+05:30`, `go test -race -cpu 1 -count=200 -run '^TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob$' ./tests/integration/`): **0 failures out of 200**.
- Diagnostic run in throwaway worktree `~/mc-mut-gemini` (`-race -count=300`, printing `r.clk.Now()` and `a.LeaseExpiresAt` on failure, removed afterwards): **2 failures out of 300**.

Real failure output (from idle run):
```
2026/12/08 11:13:07 ERROR gave up delivering result after the delivery budget; the lease will expire and the job be reclaimed job_id=job_182_e760b3bad9f2 attempt_id=att_1_c8e934a6e12d budget=1m0s status=0 err="Post \"http://127.0.0.1:41091/v1/jobs/job_182_e760b3bad9f2/attempts/att_1_c8e934a6e12d/result\": context canceled"
2026/12/08 11:13:07 WARN lease renewal transport error job_id=job_182_e760b3bad9f2 attempt_id=att_1_c8e934a6e12d err="Post \"http://127.0.0.1:41091/v1/jobs/job_182_e760b3bad9f2/attempts/att_1_c8e934a6e12d/renew\": context canceled"
--- FAIL: TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob (0.04s)
    worker_lease_e2e_test.go:274: job RUNNING attempt RUNNING, want RETRYING/LOST after the worker gave up and the lease lapsed
```

Real diagnostic output (from `~/mc-mut-gemini`, showing `now` and `LeaseExpiresAt`):
```
2026/12/08 11:14:36 WARN lease renewal transport error job_id=job_169_99bd7720e3ab attempt_id=att_1_f53bc089d412 err="Post \"http://127.0.0.1:33505/v1/jobs/job_169_99bd7720e3ab/attempts/att_1_f53bc089d412/renew\": context canceled"
--- FAIL: TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob (0.04s)
    worker_lease_e2e_test.go:275: job RUNNING attempt RUNNING (now=2026-10-28 09:01:41 +0000 UTC expires=2026-10-28 09:01:46 +0000 UTC), want RETRYING/LOST after the worker gave up and the lease lapsed
```
(Second diagnostic failure: `now=2026-10-28 09:01:41 +0000 UTC expires=2026-10-28 09:01:51 +0000 UTC`.)

### Cause
Confirmed by code reading (`tests/integration/worker_lease_e2e_test.go:264-275`, `internal/storage/inmemory.go`) and the diagnostic timestamps:
1. `ResultDeliveryBudget` is `60s` and `renewInterval` is `10s` (`lease = 30s`), so both timers expire at `t0 + 60s`.
2. When `r.clk.Advance(2 * time.Second)` advances the clock from `t0 + 59s` (`09:00:59`) to `t0 + 61s` (`09:01:01`), `renewLoop`'s `09:01:00` timer fires and dispatches `POST /renew` over HTTP just as `deliveryBudget` expires and `ExecuteAndReport` calls `stopRenew()`.
3. The worker's `http.Client` cancels and returns `context canceled` (`r.waitDone()` returns immediately), **but the `httptest.Server` handler goroutine for that in-flight `POST /renew` is still running `svc.RenewLease` -> `repo.RenewLease`**.
4. The test main goroutine immediately enters `for i := 0; i < 8; i++ { r.clk.Advance(5 * time.Second); r.sweeper.Tick(...) }`, advancing `r.clk` in microseconds from `09:01:01` to `09:01:16` / `09:01:21` before the in-flight `POST /renew` handler reads `r.clock.Now()`. That handler stamps `LeaseExpiresAt = now + 30s` (`09:01:46` or `09:01:51`), which is still in the future when the 8-tick loop ends at `09:01:41`.

### Proposed fix (Proposed)
In `tests/integration/worker_lease_e2e_test.go:267-272`, advance the sweeper loop long enough for any single in-flight `POST /renew` from `t0 + 60s` to expire (e.g., up to 16 ticks / `+80s`, breaking early once `RETRYING/LOST` is reached), or set `r.dropRenew.Store(true)` right before `r.clk.Advance(2 * time.Second)` at line 264 (with a comment noting the `t0 + 60s` timer collision).

### Proof plan
Run `go test -race -count=500 -run '^TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob$' ./tests/integration/` both idle and with `-cpu 1`; require 0 failures.

---

## 4. Similar timing patterns in the same files (listed, not fixed)

- `internal/worker/zz_audit_v23d2b_test.go`:
  - `TestAudit_V23d2b_Attack3_CheckLeaseRenewalRacesAndLeak`: line 196 (`clk.Advance(time.Second)` without `clk.BlockUntil`), line 253 (`time.Sleep(50 * time.Millisecond)`).
  - `TestAudit_V23d2b_Attack4_ProbeMisbehaviour`: line 381 (`time.Sleep(50 * time.Millisecond)`).
  - `TestAudit_V23d2b_Attack6_DeclineMatrixAndRedirects`: line 569 (`clk.Advance(6 * time.Second)` in a loop without `clk.BlockUntil`).
  - `TestAudit_V23d2b_Attack7_RegistrationLockAndProbeTiming`: line 651 (`time.Sleep(100 * time.Millisecond)` before asserting `regCalled` / `checksResources`).
- `internal/worker/resource_check_fix2_test.go`:
  - `TestWorker_Check_CheckMu_Barrier` is the only test in this file with `time.After(200 * time.Millisecond)` (line 154); `TestWorker_Check_DuplicateAttempt_RecordRemovedOnEveryExit` (lines 60-115) also exercises `sampleMemory` concurrently via `r.agent.ExecuteAndReport`.
- `tests/integration/worker_lease_e2e_test.go`:
  - `TestWorkerLeaseE2E_WorkerWhoseRenewalsStopIsDeclaredLostAndAborts`: line 206 (`time.Sleep(2 * time.Millisecond)` inside the `r.step(5 * time.Second)` loop).

---

## 5. Gate run (`make gate`)

Run after all doc edits, with all throwaway worktrees removed (`git worktree list` verified clean):
```
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
Summary: `PASS 855 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`.
