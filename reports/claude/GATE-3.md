Task: GATE-3 (V2 release gate `v1.4.0`: burst and worker-saturation stress tests, test plan section 2.2)
Branch: agent/claude/GATE-3
Base: `origin/main` at `340061b` (fetched at start; it is the merge of PR #115, `agent/gemini/DOC-SYNC-18`). During the session `origin/main` moved to `6e89147` (PR #116, FLAKY-5-investigate, docs only, touches `docs/agents/TASKS.md`); not rebased.
Work tip (last commit before this report): 9247a3f
Date: 2026-12-08

# Handoff GATE-3

Labels: **[Decided]** = shipped code, measured in this session on `minicloud_claude_test`, or task files. **[Proposed]** = judgement.

**Summary.** **[Decided]**
- `TestStress_Burst` and `TestStress_WorkerSaturation` passed all 6 subtests in all 3 recorded runs of `make test-stress`. They also passed once under `-race`.
- No production code changed. No production defect found.
- Observation, not a failure: `round_robin` with 12 workers × 1 slot drains 1,200 50 ms jobs at about 16–17 jobs/s, against about 140–150 jobs/s for `fifo_pull`. Thresholds are not decided (section 3).
- `make test-db` hit a pre-existing flake on its first run (`TestBackfill_V23g_RulesStillApply/two_workers_never_share`, 8 of 50 alone, no code diff against the base) and passed on the second; `make gate` and `make test-security` passed (section 6).
- Mutant M3 found a harness limit: a `go test` timeout panic (or SIGINT) skips `t.Cleanup` and leaves the coordinator and workers running. The make target's `-timeout 90m` stays above the worst case of the per-subtest drain bounds (section 5, open question 1).

## 1. What was built, by file [Decided]

| File | Change |
|---|---|
| `tests/stress/stress_test.go` | New, `//go:build stress`. `TestMain` (leftover-process check), cluster start/stop, submitter, sampler, drain wait, correctness checks, the two tests. |
| `tests/stress/doc.go` | New, untagged, package comment only. It keeps the package non-empty so `go vet ./...` (and the repository's post-edit vet hook) does not fail with "build constraints exclude all Go files". It holds no test. |
| `Makefile` | `.PHONY` entry and the `test-stress` target with its comment. |
| `docs/testing-postgres.md` | `test-stress` in the section 5 target block and a new `### make test-stress` subsection. |
| `docs/agents/TASKS.md` | One `GATE-3` row in Active and one entry. |
| `reports/claude/GATE-3.md` | This report. |

`make test-stress`: `go-version`, then `RESOLVE_DB_URL` (`tests/require-own-db.sh`, the `make test-db` rule), then `go test -tags stress -count=1 -timeout 90m -v ./tests/stress/`. Refusals were checked. An empty URL gives "MINICLOUD_TEST_DATABASE_URL is unset" (exit 2). `.../minicloud_test` gives "database is the shared "minicloud_test"" (exit 2).

**Binaries [Proposed].** The tests build `coordinator` and `worker` from the tree through the existing `sectest.Binaries` (`go build` into a private temp directory, once per test process), the same way `make test-security` gets them. The target does not run `make build` as well. Building twice would add nothing, and `bin/` could be stale.

## 2. How processes are started and stopped [Decided]
- Reused from `tests/internal/sectest`: `NewPGSchema` (own random schema per subtest, migrated, dropped on cleanup; refuses non-`_test` and `minicloud_test`), `Binaries`, `FreePort`, `StartProc`, `CoordinatorEnv`, `WorkerEnv`, `WaitFor`, `Cleanup`, `CheckInvariants`, `NewRig` (as a read-only repository view).
- Coordinator: `CoordinatorEnv` with lease 30 s and startup grace 30 s. `MINICLOUD_DISPATCH_POLICY` is replaced with the subtest's policy. The database URL gets `application_name=mcstress_coord`, so `pg_stat_activity` counts only the coordinator's connections. The test waits for `/readyz` 200.
- Workers: `WorkerEnv(id, url, slots)`, ids `w01`…`w12`. The test waits until all are registered (`ListWorkers`).
- Stop, normal path: `cluster.stop()` sends SIGTERM to each worker and waits 15 s, then does the same for the coordinator. A process still alive after that is an error and gets SIGKILL.
- Stop, failure path: `StartProc` registers a SIGKILL `t.Cleanup` for every process. `TestMain` calls `sectest.Cleanup()`, which fails the run on any started PID still alive.
- Process list after each recorded run: `pgrep -f minicloud-sectest-bin | wc -l` printed `0` all three times.

## 3. Pass rules [Decided]
Hard rules (they fail the test):
1. Submit: any 5xx other than 503 fails. A 503 is counted and retried (backoff 50 ms × try, up to 20 tries). A submit that never gets 201 is a lost job and fails. Any other non-201 fails.
2. The stored job set equals the acknowledged set: no lost job, and no job stored that no submitter was acknowledged for.
3. Every job is `SUCCEEDED`.
4. Every job has exactly one successful attempt. The attempt state for success is `COMPLETED` (`domain.AttemptCompleted`). The job state is `SUCCEEDED`.
5. No attempt is `RUNNING` or `PENDING` after the drain. No job still holds a `round_robin` reservation (`assigned_worker_id`).
6. No double claim: the attempts of one job, ordered by `started_at`, never overlap. An attempt counts as active from `started_at` to `finished_at`, and forever if unfinished.
7. Drain bound: 10 minutes per subtest (`drainBound`). Past it, the subtest fails and prints the coordinator log tail.
8. Saturation only: every one of the 12 workers completes at least one job.
9. Invariants: `sectest.CheckInvariants` (the P4-4e checks), on every acknowledged job. They cover attempt numbers 1..n without gaps, used attempts ≤ `max_attempts`, at most one active attempt, no active attempt on a terminal job, one result row per `SUCCEEDED` job and never more than one, worker slots not exceeded, and the database-wide checks (no job with more than one active attempt or result row). The C4 checks (`checkSubStateInvariants`) are not reusable: they are in a `_test.go` file of `internal/coordinator` and run on an in-memory fault repository.
10. No leftover process (`TestMain`).
11. The test code is race-clean. `go test -race -tags stress` passed (section 4).

Recorded, not failed on (thresholds not decided): see the tables.
- Timings use the database clock: first claim = `min(attempts.started_at) − min(jobs.created_at)`, drain = `max(attempts.finished_at) − min(jobs.created_at)`, and jobs/s = jobs / drain. Submit time is the client wall clock from the first request to the last response.
- Memory is `VmRSS` and `VmHWM` from `/proc/<pid>/status`, in kB: before the burst, peak (sampled every 200 ms through submit and drain), and 30 s after the drain.
- Goroutines: **not measurable**. The coordinator exposes no goroutine count and no pprof, and no endpoint was added.

Workloads: burst = 3 workers × 4 slots, 2,000 jobs alternating `sleep {"duration_ms":20}` and `echo`, 16 concurrent submitters. Saturation = 12 workers × 1, then × 2 slots, 1,200 `sleep {"duration_ms":50}` jobs released one every 5 ms (200/s) to 4 submitters. Both use `max_attempts` 3.

## 4. Runs [Decided]
Each run started when the 1-minute load was below 1.0 (a script waited, then printed `uptime`). Tip `fe8c04b` (the tests as shipped; `9247a3f` changes only the make target's `-timeout` from 60m to 90m).

| Run | uptime before | uptime after | Burst rr | Burst fifo | Sat 1/rr | Sat 1/fifo | Sat 2/rr | Sat 2/fifo | `ok` line | leftover |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | 11:20:31 load 0.96, 1.61, 1.54 | 11:24:07 load 1.03, 1.39, 1.48 | PASS | PASS | PASS | PASS | PASS | PASS | `ok ... tests/stress 214.499s` | 0 |
| 2 | 11:24:22 load 0.88, 1.34, 1.46 | 11:28:07 load 1.42, 1.35, 1.43 | PASS | PASS | PASS | PASS | PASS | PASS | `ok ... tests/stress 224.492s` | 0 |
| 3 | 11:29:22 load 0.79, 1.19, 1.37 | 11:33:01 load 2.55, 1.93, 1.64 | PASS | PASS | PASS | PASS | PASS | PASS | `ok ... tests/stress 218.439s` | 0 |

Race run (`go test -race -tags stress -count=1`, before the recorded runs, load 1.92 at start, not a recorded run): all 6 subtests PASS, `ok ... 224.019s`, no `DATA RACE`.

Pass/fail lines, run 1 (runs 2 and 3 identical apart from the times):
```
--- PASS: TestStress_Burst (104.25s)
    --- PASS: TestStress_Burst/round_robin (58.54s)
    --- PASS: TestStress_Burst/fifo_pull (45.70s)
--- PASS: TestStress_WorkerSaturation (110.24s)
    --- PASS: TestStress_WorkerSaturation/slots1/round_robin (70.70s)
    --- PASS: TestStress_WorkerSaturation/slots1/fifo_pull (10.23s)
    --- PASS: TestStress_WorkerSaturation/slots2/round_robin (20.46s)
    --- PASS: TestStress_WorkerSaturation/slots2/fifo_pull (8.85s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/stress	214.499s
```

### Burst (2,000 jobs; 503 count was 0 in every run)

| Run | Policy | Submit | First claim | Drain | Jobs/s | Coord RSS kB before/peak/after | Coord HWM after | Worker w01 RSS kB before/peak/after | DB conns before/peak/after |
|---|---|---|---|---|---|---|---|---|---|
| 1 | round_robin | 422ms | 220ms | 25.156s | 79.5 | 14616 / 23556 / 23284 | 23284 | 9112 / 15144 / 15044 | 3 / 20 / 20 |
| 1 | fifo_pull | 642ms | 251ms | 13.664s | 146.4 | 14764 / 22928 / 23108 | 23108 | 8972 / 14672 / 14924 | 3 / 20 / 20 |
| 2 | round_robin | 395ms | 212ms | 22.137s | 90.3 | 15036 / 23424 / 23228 | 23228 | 8980 / 15088 / 14996 | 3 / 20 / 20 |
| 2 | fifo_pull | 571ms | 242ms | 13.551s | 147.6 | 14692 / 23248 / 23408 | 23408 | 8636 / 14944 / 14456 | 3 / 20 / 20 |
| 3 | round_robin | 379ms | 225ms | 21.157s | 94.5 | 14836 / 23308 / 23272 | 23272 | 8856 / 15164 / 15260 | 3 / 20 / 20 |
| 3 | fifo_pull | 622ms | 223ms | 13.830s | 144.6 | 14828 / 22916 / 22856 | 22856 | 8964 / 15156 / 15192 | 3 / 20 / 20 |

In every row, `VmHWM` before equals `VmRSS` before, and the peak `VmHWM` equals the peak `VmRSS` column (full lines in the logs). DB connections: the pool reached `MINICLOUD_DB_MAX_CONNS` (default 20) and still held 20 connections 30 s after the drain (idle pool connections are not closed that fast). Goroutines: not measurable.

### Worker saturation (1,200 jobs, 12 workers; 503 count was 0 in every run)

| Run | Slots | Policy | Per worker min / median / max | max/min | Busiest share | Drain | Jobs/s |
|---|---|---|---|---|---|---|---|
| 1 | 1 | round_robin | 95 / 100.0 / 105 | 1.11 | 8.8% | 1m9.133s | 17.4 |
| 1 | 1 | fifo_pull | 99 / 100.0 / 101 | 1.02 | 8.4% | 8.690s | 138.1 |
| 1 | 2 | round_robin | 90 / 100.0 / 109 | 1.21 | 9.1% | 19.137s | 62.7 |
| 1 | 2 | fifo_pull | 100 / 100.0 / 100 | 1.00 | 8.3% | 7.331s | 163.7 |
| 2 | 1 | round_robin | 97 / 101.0 / 102 | 1.05 | 8.5% | 1m13.982s | 16.2 |
| 2 | 1 | fifo_pull | 100 / 100.0 / 100 | 1.00 | 8.3% | 8.017s | 149.7 |
| 2 | 2 | round_robin | 87 / 101.0 / 108 | 1.24 | 9.0% | 27.103s | 44.3 |
| 2 | 2 | fifo_pull | 99 / 100.0 / 101 | 1.02 | 8.4% | 7.525s | 159.5 |
| 3 | 1 | round_robin | 91 / 101.0 / 106 | 1.16 | 8.8% | 1m10.123s | 17.1 |
| 3 | 1 | fifo_pull | 99 / 100.0 / 101 | 1.02 | 8.4% | 8.184s | 146.6 |
| 3 | 2 | round_robin | 92 / 100.0 / 105 | 1.14 | 8.8% | 25.175s | 47.7 |
| 3 | 2 | fifo_pull | 100 / 100.0 / 100 | 1.00 | 8.3% | 7.727s | 155.3 |

The fair share is 8.3% (1/12).

**Reading [Proposed].** No worker starved under either policy. `round_robin` is the default policy. With one slot per worker it drained about 9× slower than `fifo_pull` (about 70 s against about 8 s), and it was slower in the burst too (21–25 s against about 13.6 s). A likely cause is that a worker gets work only once an assignment pass has reserved a job for it. Not investigated: no production code was in scope, and no throughput threshold is decided. It is open question 2.

## 5. Mutants [Decided]
Throwaway worktree `~/mc-mut-claude-gate3` at `fe8c04b`, one subtest per mutant, restored (`git checkout -- .`) before each. A check can only be killed when something is wrong, so each check-removal mutant runs against a **probe**: a fault injected only in the worktree. The probe run (check present) must fail, and the mutant run (check removed) then shows what the check alone was guarding.

| # | Probe / mutant | Subtest | Result |
|---|---|---|---|
| M1-probe | One `SUCCEEDED` job's `results` row deleted before the checks | Burst/fifo_pull | FAIL `invariant: SUCCEEDED job job_1000_a04afcb1b3d6 has 0 result rows, want 1` |
| M1 | Same probe, `sectest.CheckInvariants` call removed | Burst/fifo_pull | PASS: the invariant check is the only guard for result rows; the mutant survives only because the probe is invisible to the other rules |
| M2-probe | Worker `w12` SIGSTOPped right after registration | Sat slots1/fifo_pull | FAIL `starvation: worker w12 completed no job` |
| M2 | Same probe, starvation check removed | Sat slots1/fifo_pull | PASS (the starvation check is the only guard) |
| M3-probe | All workers SIGSTOPped after the submit, drain bound 30 s for the probe | Burst/fifo_pull | FAIL after 33 s: `drain did not finish within 30s: 1991 jobs still waiting or running` |
| M3 | Same probe, drain bound removed (1,000,000 h), `go test -timeout 4m` | Burst/fifo_pull | **Hangs** until `panic: test timed out after 4m0s` (exit 1 at 241 s). **4 processes leaked** (coordinator + 3 workers): the panic skips `t.Cleanup` and `TestMain`. The runner killed them by PID |
| M4 | One overlapping attempt (other worker, `started_at` +1 ms, state `LOST`) appended to one job in the test's bookkeeping | Burst/fifo_pull | FAIL `1 x job claimed twice at the same time (overlapping attempts)` |
| M5 | Cleanup removed: both `c.stop()` calls and `StartProc`'s SIGKILL `t.Cleanup` | Sat slots1/fifo_pull | Subtest PASS, run FAIL: `TestMain` printed `LEFTOVER PROCESS pid ...` 13 times (coordinator + 12 workers), killed them, and printed `13 process(es) outlived the run` (exit 1) |
| M5b | M5 plus the `TestMain` leftover check removed | Sat slots1/fifo_pull | Run PASS (exit 0), **processes leaked**: 12 of the 13 started PIDs were still alive when the runner looked (`pgrep`, filtered on the test's working directory); why the 13th was already gone was not investigated. The runner killed them by PID |

Follow-up from M3 **[Decided]**: `make test-stress` uses `-timeout 90m`, not 60m (commit `9247a3f`). The worst case is 6 subtests each failing at the 10-minute drain bound, plus setup. With 60m, `go test`'s timeout could fire first and leak the processes the way M3 did.

An interrupted run leaks the same way. During the first shakedown, SIGINT to the test binary left a coordinator and 3 workers running; I killed them by PID.

## 6. Gates [Decided]
Each run on its own, after the mutants, at `9247a3f`.
- `go vet ./...`: OK. The untagged package vets clean, and `go vet -tags stress ./tests/stress` is clean too.
- `make gate`: `GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5)`, `DB COVERAGE OK: 660 database skips, each in exactly one target`. The stress tests are not compiled: `.gate.log` line 9025 `?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]`.
- `make test-db`: first run **FAIL** (exit 2), second run **PASS**.
  - First run: `--- FAIL: TestBackfill_V23g_RulesStillApply/two_workers_never_share` with `backfill_test.go:534: round 1 w_2: no queued jobs available`, then `FAIL github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres 250.432s`. `internal/coordinator` was ok. The target stopped there (`set -e`), so integration and review did not run.
  - The flake predates this branch. `git diff 340061b HEAD -- internal cmd go.mod go.sum` is empty. Run alone, the subtest failed **8 of 50** times (`go test -count=50 -run 'TestBackfill_V23g_RulesStillApply/two_workers_never_share'`, each failure "round N w_X: no queued jobs available"). Under `-race -count=20` it failed at least once (round 4 w_2). It is not one of the three FLAKY-5 tests. Open question 4.
  - Second run: `ok internal/storage/postgres 246.179s`, `ok internal/coordinator 4.629s`, `ok tests/integration 24.437s`, `ok tests/review 1.309s` (exit 0). No `TestStress` in either log.
- `make test-security`: PASS (exit 0): `ok tests/faultinject 146.766s`, `ok tests/abuse 51.803s`. No `TestStress` in the log.

## 7. Open questions
1. **[Proposed]** `sectest.StartProc` children outlive the test binary when it dies without running cleanups (a `go test` timeout panic, SIGINT, SIGKILL). Setting `SysProcAttr.Pdeathsig = SIGKILL` (Linux) in `sectest.StartProc` would close this for every real-process suite. It is outside this task's owned files.
2. **[Proposed]** Is `round_robin`'s single-slot throughput (16–17 jobs/s here with 50 ms jobs, against 140–150 for `fifo_pull`) acceptable for `v1.4.0`, or should a later task measure where the time goes (assignment interval, reservation turnaround)? The gate has no throughput threshold.
3. Housekeeping: `minicloud_claude_test` holds 4 orphan schemas (`test_sec_4bf15565c8fa`, `test_sec_cef69f064e60`, `test_sec_a280e6f9c054`, `test_sec_83dc3e905549`). At least two come from this session's aborted runs (the SIGINT shakedown and M3); they may include older ones. I did not drop them. `~/mc-mut-claude-gate3` (worktree) and `/tmp/minicloud-sectest-bin-299005953` (binaries of the SIGINT run) remain for the owner to remove.
4. **[Proposed]** New flake, not on the FLAKY-5 list: `TestBackfill_V23g_RulesStillApply/two_workers_never_share` (`internal/storage/postgres/backfill_test.go:534`) fails about 1 in 6 runs on this machine (8/50) when two concurrent `DispatchNextJob` calls are made and one returns `no queued jobs available`. The cause was not investigated (outside this task). Whether the test's expectation (both concurrent callers always get a job) or the dispatch path is wrong is open. A candidate for the FLAKY-5 follow-up before `v1.4.0`.
