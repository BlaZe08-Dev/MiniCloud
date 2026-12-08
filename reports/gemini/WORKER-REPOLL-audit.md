Task: WORKER-REPOLL-audit
Branch: agent/gemini/WORKER-REPOLL-audit
Work tip (last commit before this report): 72547cd5109212300893269317586374f00ae5e8
Date: 2026-12-08

# Review WORKER-REPOLL

- Commit reviewed: `7d50f83` (`Merge pull request #130 from BlaZe08-Dev/agent/claude/WORKER-REPOLL`, code commit `34bb6cb`)
- Verdict: **APPROVE**
- Findings: **none** (`0` blocker, `0` major, `0` minor). Two `Proposed` design observations (delay tuning and multi-slot in-flight sleep) are recorded under Attacks 5 and 6.

## A. Handoff claims re-run

### A.1 Gates (`make gate`, `make test-db`, `make test-security`)

| Claim | Command | Real output | Match |
|---|---|---|---|
| `make gate` (`870/239/0`, `660` skips) | `make gate` | `PASS 870 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`, `GATE PASSED` | yes |
| `make test-db` (0 failures) | `flock ~/.minicloud-heavy.lock make test-db` | `ok internal/storage/postgres 212.720s`, `ok internal/coordinator 7.677s`, `ok tests/integration 51.914s`, `ok tests/review 1.292s`, `FAIL count: 0` | yes |
| `make test-security` (`84` pass, `0` fail) | `flock ~/.minicloud-heavy.lock make test-security` | `ok tests/faultinject 143.000s`, `ok tests/abuse 47.908s`, `PASS 84 FAIL 0` | yes |

### A.2 `make test-stress` (2 runs, `flock ~/.minicloud-heavy.lock`)

- Run 1 `uptime`: before `load average: 1.17, 1.44, 0.95`, after `load average: 2.00, 1.73, 1.13`.
- Run 2 `uptime`: before `load average: 1.92, 1.72, 1.12`, after `load average: 1.17, 1.52, 1.13`.

| Subtest | Builder | Audit run 1 | Audit run 2 | RR-WAKE audit (before) | Match |
|---|---|---|---|---|---|
| `burst round_robin` | `12.859s` (`155.5/s`) | `14.517s` (`137.8/s`, `503s=0`) | `13.454s` (`148.7/s`, `503s=0`) | `13.6s–23.4s` | yes |
| `burst fifo_pull` | `9.511s` | `10.555s` (`189.5/s`, `503s=0`) | `9.767s` (`204.8/s`, `503s=0`) | `9.0s–9.7s` | yes |
| `sat slots=1 round_robin` | `8.556s`, `max/min=1.02` | `8.752s` (`137.1/s`), `max/min=1.03`, busiest `8.5%` | `8.68s` (`138.2/s`), `max/min=1.04`, busiest `8.5%` | `~18s`, `1.19–1.29` | yes |
| `sat slots=1 fifo_pull` | `6.13s`, `max/min=1.04` | `6.203s` (`193.5/s`), `max/min=1.00` | `6.052s` (`198.3/s`), `max/min=1.02` | `6.05s` | yes |
| `sat slots=2 round_robin` | `7.598s`, `max/min=1.18` | `7.914s` (`151.6/s`), `max/min=1.16`, busiest `9.0%` | `7.529s` (`159.4/s`), `max/min=1.15`, busiest `8.8%` | `~10.7s`, `1.09–1.18` | yes |
| `sat slots=2 fifo_pull` | `6.053s`, `max/min=1.67` | `6.053s` (`198.3/s`), `max/min=1.29`, busiest `9.2%` | `6.053s` (`198.2/s`), `max/min=1.60`, busiest `10.0%` | `6.05s`, `1.45–1.58` | yes |

### A.3 `mcbench -scenario s1` (`-m 200 -task sleep -sleep-ms 50 -repeats 2 -dry-run -max-load 5`, outside repo `/tmp/mcbench-*`)

| Policy | Workers × slots | Audit min / median / max (jobs/s) | RR-WAKE audit (before) | Match |
|---|---|---|---|---|
| `round_robin` | `12 × 1` | `119.372` / **123.086** / `126.800` | `71.2` | yes (+73% throughput) |
| `round_robin` | `3 × 4` | `101.553` / **105.029** / `108.505` | `60.4` | yes (+74% throughput) |
| `fifo_pull` | `12 × 1` | `181.249` / **185.449** / `189.648` | `163.5` | yes |
| `fifo_pull` | `3 × 4` | `178.896` / **181.192** / `183.488` | `160.9` | yes |

### A.4 Mutation table (throwaway `~/mc-mut-gemini`, `go test -race -count=1 -run 'TestRepoll|TestPollTiming_RunSleeps' ./internal/worker/`)

5 of the builder's 7 mutants verified (4+ required):

| Mutant | Real output | Result |
|---|---|---|
| M1 quick re-poll disabled (`repollsLeft.Store` removed in `deliverResult`) | `exit=1`: `TestRepoll` (4 subtests) and `TestRepoll_ShutdownDuringQuickDelay` failed (`sleep:200ms` instead of `10ms`) | killed (`executed`) |
| M2 bound removed (always `10ms`, `CompareAndSwap` removed) | `exit=1`: `TestRepoll/a` and `TestRepoll/d` failed (`sleep:10ms` repeated) | killed (`executed`) |
| M3 no clear after failed poll / unhealthy | `exit=1`: all 3 `TestRepoll/c` subtests failed (`sleep:10ms` / `20ms` instead of `200ms`) | killed (`executed`) |
| M5 no reset on work (`repollsLeft.Store(0)` removed on assignment) | `exit=1`: `TestRepoll/d: work received resets` failed (`20ms, 40ms` instead of `200ms`) | killed (`executed`) |
| M6 `pollSleep` ignores `ctx` | `exit=1`: `TestRepoll_ShutdownDuringQuickDelay (10.01s): Run did not return after cancel` | killed (`executed`) |

## B. Attacks

### B.1 Scope
- **What I did**: Inspected `git diff 8820640..7d50f83 --stat`.
- **Real output**: `docs/agents/TASKS.md` (+6), `internal/worker/client.go` (+51/-13), `internal/worker/concurrency_test.go` (+4/-4), `internal/worker/export_test.go` (+3), `internal/worker/repoll_test.go` (+203), `reports/claude/WORKER-REPOLL.md` (+93).
- **Result**: Pass (`executed`). No coordinator, protocol, or config setting changes.

### B.2 Safety of the re-polls and multi-slot burst bound
- **What I did**: Reviewed `internal/worker/client.go` lines 194–200, 286–317, 970 and added `TestAuditRepoll_MultiSlotBurstBounded` (`TotalSlots=4`, all 4 slots commit before `204`s).
- **Real output**: `--- PASS: TestAuditRepoll_MultiSlotBurstBounded (0.01s)` (`sleeps = [10ms 20ms 40ms 200ms 200ms]`).
- **Result**: Pass (`executed`). `deliverResult` only sets `repollsLeft.Store(3)` on HTTP 200 commit; `ErrWorkerUnhealthy`, `ErrServiceUnavailable`, any other poll error, and `assignment != nil` all execute `repollsLeft.Store(0)`. With `N` slots committing in a row, worst-case quick re-polls are bounded to `3 * N` (3 per commit) when interleaved with `204`s, or `3` total when all `N` commit before the next `204`; `CompareAndSwap(n, n-1)` strictly decrements `repollsLeft` to `0`, so re-polls can never run forever.

### B.3 Idle load (30 s before vs after)
- **What I did**: Measured idle poll count over 30 s with real clock (`TotalSlots=1`, `0` jobs) in `~/mc-mut-gemini` on `8820640` (before) and `7d50f83` (after), plus added `TestAuditRepoll_IdleWorkerPollsAt200msRealClock` (`1s` real-clock guard).
- **Real output**:
  - `8820640` (before): `idle_polls=150 elapsed=30.102s polls_per_sec=4.983`
  - `7d50f83` (after): `idle_polls=150 elapsed=30.001s polls_per_sec=5.000`
  - `--- PASS: TestAuditRepoll_IdleWorkerPollsAt200msRealClock (1.00s)`
- **Result**: Pass (`executed`). An idle worker that has not committed polls at `5.0` polls/s (`200 ms`), unchanged from `8820640`.

### B.4 Extra load right after commits (saturation drain poll rate)
- **What I did**: Measured coordinator `/poll` requests via an HTTP reverse proxy during `slots=1, round_robin` saturation (`1200` `sleep 50ms` jobs, `12` workers × `1` slot) in `~/mc-mut-gemini` on `8820640` and `7d50f83` under `flock ~/.minicloud-heavy.lock`.
- **Real output**:
  - `8820640`: `MEASURE drain=18.078s jobs_per_sec=66.4 total_polls=1895 polls_per_sec=104.8 polls_per_job=1.58`
  - `7d50f83`: `MEASURE drain=8.718s jobs_per_sec=137.6 total_polls=1865 polls_per_sec=213.9 polls_per_job=1.55`
- **Result**: Pass (`executed`). Total polls slightly *dropped* (`1865` vs `1895`, `1.55` vs `1.58` polls/job) because the drain finished `2.07x` faster (`8.718s` vs `18.078s`), eliminating wasted `200 ms` idle polls; `polls/s` doubled (`213.9` vs `104.8`) only because the same `~1865` polls ran in half the time. Bounded at `<= 3` extra polls per finished job (observed `0.55` empty polls/job).

### B.5 Delay tuning (`Proposed` only)
- **What I did**: Repeated the same `slots=1, round_robin` `1200`-job saturation proxy measurement in `~/mc-mut-gemini` under `flock ~/.minicloud-heavy.lock` with `5/10/20 ms` and `20/40/80 ms`.
- **Real output**:

| Delays | Drain time | Jobs/s | Total polls | Polls/s | Polls/job |
|---|---|---|---|---|---|
| None (`8820640`, `200 ms`) | `18.078s` | `66.4` | `1895` | `104.8` | `1.58` |
| `5/10/20 ms` (`Proposed`) | `8.616s` | `139.3` | `1820` | `211.2` | `1.52` |
| `10/20/40 ms` (`7d50f83`, current) | `8.718s` | `137.6` | `1865` | `213.9` | `1.55` |
| `20/40/80 ms` (`Proposed`) | `9.405s` | `127.6` | `1804` | `191.8` | `1.50` |

- **Result**: `Proposed`: `10/20/40 ms` is a sensible choice. `5/10/20 ms` is within ~1% run-to-run noise (`8.616s` vs `8.718s`), while `20/40/80 ms` loses `~0.7s` (`9.405s`, `-7.3%` throughput). Keeping `10/20/40 ms` avoids tighter `5 ms` polling with no measurable loss.

### B.6 Multi-slot open question (in-flight `200 ms` sleep)
- **What I did**: Added `TestAuditRepoll_MultiSlotAlreadySleepingNotWoken` (`TotalSlots=2`: slot 1 holds a job, slot 2 gets `204` and enters `200 ms` sleep, then slot 1 commits while slot 2 is sleeping). Compared `mcbench s1` `round_robin` `12×1` vs `3×4` and `stress` `slots=1` vs `slots=2`.
- **Real output**: `--- PASS: TestAuditRepoll_MultiSlotAlreadySleepingNotWoken (0.03s)` (`sleeps = [200ms, 10ms]`; `0` polls during the `30 ms` hold after commit). In `mcbench s1`, `3×4` (`105.0` jobs/s) trails `12×1` (`123.1` jobs/s) by `~15%`, whereas in `stress` (`12` workers × `2` slots = `24` total slots for `50 ms` jobs), `slots=2` (`7.53s–7.91s`) is faster than `slots=1` (`8.68s–8.75s`).
- **Result**: `Proposed` only (no blocker). Leaving the in-flight `200 ms` sleep unwoken is acceptable for now; if `3×4` throughput needs to match `12×1`, a `repollsWake` `chan struct{}` (buffered 1, non-blocking send in `deliverResult`, selected in `pollSleep` when `d == IdlePollInterval`) would wake it without busy-looping.

### B.7 Shutdown change (`pollSleep` watches `ctx`)
- **What I did**: Ran existing shutdown tests (`go test -v -race -count=1 -run 'Shutdown|Drain' ./internal/worker/`), added `TestAuditRepoll_CancelledCtxNoBusyPoll`, and ran a real-binary `SIGTERM` test (`TestAudit_RealBinarySIGTERMDrainsCleanly` in `~/mc-mut-gemini`) with a `sleep 800ms` job in flight.
- **Real output**:
  - `TestConcurrency_ShutdownDrainsWithoutLeaks`, `TestConcurrency_ShutdownDrainIsBounded`, `TestWorker_ExecuteAndReport_Shutdown_StopsRenewalAndReturns`, `TestRepoll_ShutdownDuringQuickDelay`, `TestWorker_Decline_ShutdownStops`: all `PASS` (`1.057s`).
  - `--- PASS: TestAuditRepoll_CancelledCtxNoBusyPoll (0.00s)` (`0` polls after `cancel()`).
  - `--- PASS: TestAudit_RealBinarySIGTERMDrainsCleanly (1.88s)` (`worker agent shutting down`, `worker process exited cleanly`, `0` `work poll error`s; note: as designed in V1/V2, `deliverResult(ctx, ...)` stops on `ctx` cancel with `result delivery interrupted by shutdown` so the lease expires and is reclaimed).
- **Result**: Pass (`executed`). Cancelling `ctx` exits `pollSleep`, hits `acquireSlot(ctx, sem) == false`, drains `&attempts`, and exits with zero busy polling.

### B.8 `fifo_pull` `slots=2` spread (`1.67` in builder run)
- **What I did**: Re-ran `TestStress_WorkerSaturation/slots2/fifo_pull` twice (Section A.2).
- **Real output**: `max_over_min=1.29` (run 1: `counts=[85..110]`), `max_over_min=1.60` (run 2: `counts=[75..120]`), compared to `1.45–1.58` in the `RR-WAKE` audit and `1.67` in the builder run.
- **Result**: Pass (`executed`). `fifo_pull` makes no fairness guarantee (workers greedily claim on poll, so whichever worker commits and re-polls first can streak); the `1.29–1.67` range is normal variance for `fifo_pull` `slots=2` and does not indicate a regression.

## Tests added

- `internal/worker/zz_audit_repoll_test.go`:
  - `TestAuditRepoll_MultiSlotBurstBounded` (`TotalSlots=4` burst commit bound)
  - `TestAuditRepoll_CancelledCtxNoBusyPoll` (`0` polls after `ctx` cancel)
  - `TestAuditRepoll_MultiSlotAlreadySleepingNotWoken` (documents Attack 6 behaviour)
  - `TestAuditRepoll_IdleWorkerPollsAt200msRealClock` (`1s` real-clock idle poll rate)

## Final gate

- `make gate` on `72547cd`: `PASS 874 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`, `GATE PASSED`.
- Throwaway worktree `~/mc-mut-gemini` removed and `git worktree prune` run.
