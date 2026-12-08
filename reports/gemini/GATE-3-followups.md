Task: GATE-3-followups (Two pre-v1.4.0 investigations: `two_workers_never_share` flake and `round_robin` vs `fifo_pull` throughput)
Branch: agent/gemini/GATE-3-followups
Work tip (last commit before this report): 5c626ed
Date: 2026-12-08

# GATE-3 follow-ups (investigations only; no code edited)

Labels: **[Decided]** = shipped code, measured output in this session on `minicloud_gemini_test`, or task files. **[Proposed]** = root-cause fix proposal and release judgement.

---

## Investigation 1: `TestBackfill_V23g_RulesStillApply/two_workers_never_share` (`internal/storage/postgres/backfill_test.go:506`)

### 1. Reproduction [Decided]

Command run against `minicloud_gemini_test`:
```bash
go test -race -count=200 -run 'TestBackfill_V23g_RulesStillApply/two_workers_never_share' ./internal/storage/postgres/ > /tmp/gate3-inv1.log 2>&1
```

Result: **199 failures out of 200 runs** (`EXIT=1`).

Exact failure line(s) (every single one of the 199 failures is the same assertion at `internal/storage/postgres/backfill_test.go:534`, `domain.ErrNoQueuedJobs`):
```text
--- FAIL: TestBackfill_V23g_RulesStillApply (0.90s)
    --- FAIL: TestBackfill_V23g_RulesStillApply/two_workers_never_share (0.90s)
        backfill_test.go:534: round 1 w_1: no queued jobs available
--- FAIL: TestBackfill_V23g_RulesStillApply (0.83s)
    --- FAIL: TestBackfill_V23g_RulesStillApply/two_workers_never_share (0.83s)
        backfill_test.go:534: round 0 w_2: no queued jobs available
```
Failure summary across all 200 runs:
```text
    199         backfill_test.go:534: no queued jobs available
```
Zero duplicate claims and zero attempt-count mismatches occurred.

### 2. Cause, with evidence [Decided]

**Category (b): a worker getting `ErrNoQueuedJobs` although 10 free zero-demand jobs exist** — specifically, **node-lock contention/timeout in `claimScanTx` (`internal/storage/postgres/assignment.go:883-892`)**, NOT a double claim and NOT `FOR UPDATE SKIP LOCKED` on the zero-demand rows:

1. `newHOL(t, 50)` (`internal/storage/postgres/backfill_test.go:55`) constructs the test repository with `postgres.WithSweepLockTimeout(100*time.Millisecond)` (compared to `DefaultSweepLockTimeout = 5 * time.Second` in `internal/storage/postgres/repository.go:49`).
2. `two_workers_never_share` (`internal/storage/postgres/backfill_test.go:507-514`) registers both `w_1` and `w_2` on the **same node** (`x.node`), queues 50 holdable-but-blocked demand jobs (`512 MiB` each, `x.blocked(50, false)`), and then queues 10 zero-demand jobs (`j_z00`..`j_z09`).
3. In each round, `w_1` and `w_2` call `x.repo.DispatchNextJob(x.ctx, w)` concurrently. Both execute `claimScanReadSQL` (unlocked) and both read the 50 blocked demand jobs (`sc.req.DemandMB() > 0`).
4. On the first candidate (`j_mem_000`), `claimScanTx` (`internal/storage/postgres/assignment.go:883-892`) sees `sc.req.DemandMB() > 0 && node != nil && !nodeLocked` and calls `lockNodeTx(ctx, tx, *node, r.sweepLockTimeout)` (`FOR NO KEY UPDATE` on `nodes`, `100ms` lock timeout).
5. The first worker acquires the `nodes` row lock and holds it to commit while running 50 savepoint begin/lock/admit/rollback cycles on the 50 blocked demand jobs, then `claimScanBackfillSQL`, then claiming `j_z00`, locking its worker row, and committing. Under `-race` with `StatementTracer`, this exceeds `100ms`.
6. The second worker blocks on `lockNodeTx` for `100ms`, hits `lock_timeout` (`ok == false`), and `claimScanTx` returns `domain.ErrNoQueuedJobs` at `internal/storage/postgres/assignment.go:889` before ever reaching `claimScanBackfillSQL`.

**Comparison with V2-3g audit Attack 6 (`TestAudit_V23g_PassBackfillLockHold`, `internal/storage/postgres/zz_audit_v23g_test.go:198-240`) and pre-V2-3g `921af73`:**
- In Attack 6, `passBackfillSQL` holds `FOR UPDATE OF j SKIP LOCKED` on the only zero-demand job (`j_z1`), so `fifo_pull` skips `j_z1` in `claimScanLockSQL` and returns `ErrNoQueuedJobs`. In `two_workers_never_share`, there are 10 zero-demand jobs for 2 workers and no pass is running; `claimScanLockSQL` would have skipped `j_z00` and claimed `j_z01` if the second worker had reached `claimScanBackfillSQL`. It never reached it because `lockNodeTx` timed out first (the exact path tested by `TestAudit_V23g_NodeLockTimeoutBeforeBackfill` at `internal/storage/postgres/zz_audit_v23g_test.go:122-145`).
- `921af73:internal/storage/postgres/assignment.go:850-858` already had the identical `lockNodeTx` pattern in `claimScanTx` before V2-3g.

### 3. Proposed fix [Proposed]

- **Test-only fix** (does **not** block `v1.4.0`; production uses `DefaultSweepLockTimeout = 5 * time.Second`, and a node-lock timeout returning `ErrNoQueuedJobs` -> HTTP `204` so the worker retries after `IdlePollInterval = 200ms` is the intended ADR-0023 design).
- **Smallest change:** In `internal/storage/postgres/backfill_test.go:55`, change `postgres.WithSweepLockTimeout(100*time.Millisecond)` in `newHOL` to `postgres.DefaultSweepLockTimeout` (or `2*time.Second`), and if `TestAudit_V23g_NodeLockTimeoutBeforeBackfill` (`internal/storage/postgres/zz_audit_v23g_test.go:122-145`) wants a fast intentional timeout, have that test construct its own repo with `postgres.WithSweepLockTimeout(100*time.Millisecond)`.
- **Proof plan:** Run `go test -race -count=200 -run 'TestBackfill_V23g_RulesStillApply/two_workers_never_share' ./internal/storage/postgres/` and verify `0` failures out of `200`.

---

## Investigation 2: `round_robin` vs `fifo_pull` throughput

### 1. Measurements (`mcbench -scenario s1`) [Decided]

Measured on the same machine (`AMD Ryzen 7 7445HS`, 12 cores, 15.5 GB RAM, PostgreSQL 16.16, `minicloud_gemini_test`) in detached throwaway worktrees (`~/mc-mut-gemini-v130` at tag `v1.3.0` `459ff4f`, and `~/mc-mut-gemini-main` at `origin/main` `6e89147`).

Note on load: `brave` and `antigravity-ide` produced a steady baseline desktop 1-minute load of ~3.3–4.6 during the session, so `-max-load 5.0` was passed to `mcbench` (with `-dry-run` on `origin/main`; `v1.3.0` predates `-dry-run`). Both `v1.3.0` and `origin/main` ran under the same ~3.3–4.6 load, and all outputs were written under `/tmp/mcbench-v130/` and `/tmp/mcbench-main/` (outside the repo).

Parameters: `-scenario s1 -m 200 -task sleep -sleep-ms 50 -repeats 2` (1 discarded warm-up + 2 recorded repeats).

`uptime` around `v1.3.0` runs:
- Before: `12:09:39 up 15:50,  1 user,  load average: 3.32, 3.34, 3.02`
- After: `12:10:20 up 15:50,  1 user,  load average: 4.57, 3.59, 3.12`

`uptime` around `origin/main` runs:
- Before: `12:10:25 up 15:50,  1 user,  load average: 4.44, 3.58, 3.11` (pre-migration check), `load before 4.14/3.55/3.11` at start of `rr-12x1`
- After: `12:12:11 up 15:52,  1 user,  load average: 3.91, 3.71, 3.22`

| Ref | Policy | Workers × Slots | `s1_wall_time` min / median / max (ms) | `s1_jobs_per_second` min / median / max (jobs/s) |
|---|---|---|---|---|
| `v1.3.0` (`459ff4f`) | `round_robin` | 12 × 1 | 2424.851 / 3487.941 / 4551.030 | 43.946 / 63.213 / 82.479 |
| `v1.3.0` (`459ff4f`) | `fifo_pull` | 12 × 1 | 1339.164 / 1364.997 / 1390.830 | 143.799 / 146.573 / 149.347 |
| `v1.3.0` (`459ff4f`) | `round_robin` | 3 × 4 | 4091.914 / 4489.537 / 4887.160 | 40.924 / 44.900 / 48.877 |
| `v1.3.0` (`459ff4f`) | `fifo_pull` | 3 × 4 | 1332.370 / 1376.197 / 1420.023 | 140.843 / 145.476 / 150.108 |
| `origin/main` (`6e89147`) | `round_robin` | 12 × 1 | 13993.007 / 14000.573 / 14008.138 | 14.277 / 14.285 / 14.293 |
| `origin/main` (`6e89147`) | `fifo_pull` | 12 × 1 | 1377.718 / 1429.140 / 1480.562 | 135.084 / 140.126 / 145.168 |
| `origin/main` (`6e89147`) | `round_robin` | 3 × 4 | 14983.353 / 15006.669 / 15029.985 | 13.307 / 13.327 / 13.348 |
| `origin/main` (`6e89147`) | `fifo_pull` | 3 × 4 | 1434.519 / 1444.137 / 1453.755 | 137.575 / 138.497 / 139.420 |

### 2. Where `round_robin`'s time goes [Decided]

1. **Pass cadence (`internal/coordinator/assignment_loop.go:48-63`):** `AssignmentLoop.Run` runs `l.Round(ctx)` and then blocks in `select` on `<-ctx.Done()`, `<-ticker.C` (period `s.assignment.Interval`, i.e., `MINICLOUD_ASSIGNMENT_INTERVAL`, default **`1 * time.Second`** in `DefaultAssignmentSettings()` at `internal/coordinator/assignment.go:38`), or `<-l.svc.assignKick` (sent only by `SubmitJobWithRequirements` in `internal/coordinator/service.go:323`). **Job completion and worker polls never wake `AssignmentLoop.Run`.**
2. **Sleep between passes (`internal/coordinator/assignment_loop.go:69-95, 116-126`):** `Round` repeats a pass after `l.yield(ctx, minYield)` (`MinYield = 10 * time.Millisecond`, `internal/coordinator/assignment.go:42`) **only while `repeatsAfter` holds** (`!res.Skipped && res.Reserved > 0 && CandidatesRead >= BatchLimit` where `BatchLimit = 50`).
3. **Reservations per pass (`internal/storage/postgres/assignment.go:452-456`):** `assignChooseWorker` requires `active_attempts + live_reservations < assignable_slots` (and `live_reservations < domain.MaxReservationsPerWorker`, `8`). With **12 total slots** (`12 × 1` or `3 × 4`), one pass can reserve at most **12 jobs** total. Once all 12 slots are full, the next repeat pass (`10ms` later) reserves `0` jobs, so `repeatsAfter` is false and `Round` exits.
4. **Idle worker poll interval (`internal/worker/client.go:66, 265, 286`):** When a worker finishes a `50ms` job and polls, no new reservation exists yet, so it gets `204 No Content` and sleeps `IdlePollInterval = 200 * time.Millisecond` until the next `1s` `ticker.C` pass reserves the next 12 jobs.
5. **Throughput-bounding setting:** **`MINICLOUD_ASSIGNMENT_INTERVAL` (`AssignmentSettings.Interval`, default `1s`, `internal/coordinator/assignment.go:38`)**, which bounds burst-drain throughput once submissions finish to `total_slots / Interval` = `12 / 1s = 12 jobs/s` (observed: `14.3 jobs/s` for `12×1`, `13.3 jobs/s` for `3×4` on `origin/main`, because ~24–36 jobs are reserved during the initial `submitN` burst via `assignKick`).

### 3. Verdict [Proposed]

- **Regression vs `v1.3.0`:** **Yes** in `mcbench -scenario s1` (`12×1` dropped from `63.2` to `14.3 jobs/s`; `3×4` dropped from `44.9` to `13.3 jobs/s`; `fifo_pull` stayed at ~140 jobs/s).
- **Which change caused it:** Commit `1e5f1ad` (`fix(coordinator): DefaultMaxAttempts reads under settingsMu, so POST /v1/jobs never waits behind a poll`, V2-3d2a), which changed `Service.DefaultMaxAttempts()` (`internal/coordinator/service.go:83-88`) from `s.mu.Lock()` to `s.settingsMu.RLock()`.
  - At `v1.3.0`, `POST /v1/jobs` blocked on `s.mu` behind `AssignmentLoop.pass()`, stretching `submitN(200)` across ~3.5–4.5s and keeping `assignKick` firing while workers completed 50ms jobs.
  - After `1e5f1ad`, `submitN(200)` completes in <1s, exposing `round_robin`'s structural `total_slots / MINICLOUD_ASSIGNMENT_INTERVAL` ceiling (`12 / 1s = 12 jobs/s`).
- **Does it block `v1.4.0`?** **No** (`1e5f1ad` fixed real `s.mu` contention on `POST /v1/jobs`; `AssignmentLoop` waking only on `ticker.C` (`1s`) and `assignKick` is the existing ADR-0017 design, and `fifo_pull` is unaffected). Document in `docs/` that `round_robin` burst-drain throughput is bounded by `total_slots / MINICLOUD_ASSIGNMENT_INTERVAL` (default `1s`, min `100ms`) because passes are triggered by the interval timer and job submission, not job completion.
