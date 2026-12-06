Task: V2-3f-investigate
Branch: agent/gemini/V2-3f-investigate
Work tip (last commit before this report): 1779404
Date: 2026-12-06

# V2-3f-investigate: s6 Head-of-Line Stall, FAILED Jobs, ADR-0023 Limits, and 503 Poll Errors

## Summary

All five questions from `89a` / `89b` are answered below with executed database tests, `-dry-run` `mcbench` runs against `minicloud_gemini_test`, and code/ADR inspection. No production code was modified.

- **Q1 (Head-of-line stall and batch limit):** **Confirmed.** Both `passCandidateSQL` (round-robin pass) and `claimScanReadSQL` (fifo_pull and round-robin fallback arms) read at most `B` (`MINICLOUD_ASSIGNMENT_BATCH_LIMIT`, default `50`) candidates ordered by `created_at ASC, id ASC`, filtering only by `holdable(j)` (static filter). Once `50` holdable-but-currently-blocked demand jobs sit at the head of the queue, a zero-demand control job of the same `task_type` behind them is never read.
- **Q2 (Why jobs ended FAILED in scripts 3 and 5):** **Confirmed.** In both scripts, all `512 MiB` demand jobs that ended `FAILED` failed via the `not_admitted` sweeper rule (`unplaceable_reason = 'not_admitted'`, `unplaceable_detail = 'not admitted on any present machine for 1m0s'`) at `60.04 s`–`75.02 s` after submit (matching the `1m0s` `-unplaceable-timeout`). Zero jobs failed by `declined_cap`. (The `5` never-fit `3687 MiB` jobs from the separate unplaceable sub-run failed with `unplaceable_reason = 'memory'` at `60.41 s`–`60.47 s`.)
- **Q3 (What ADR-0023 says):** **Accepted limit.** ADR-0023 Section 3.5 (option B'), Section 6.1 ("Holdable is not admissible"), and row A18 (`OV-14e`) explicitly note that `B` blocked-now / holdable-but-never-admitted jobs fill the batch and stall their type until admitted or failed by `not_admitted`.
- **Q4 (Harness artifact vs normal user):** **Confirmed (normal user can hit it).** Any normal workload where `>= 50` holdable-but-currently-blocked demand jobs accumulate ahead of zero-demand or smaller-demand jobs of the same `task_type` (e.g., all nodes memory-pressured, busy, in decline cool-down, or with stale telemetry) hits the same stall until those head jobs are admitted or fail after `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` (default `1h`).
- **Q5 (503 `NO_WORKERS_AVAILABLE` poll errors):** **Confirmed (simulated worker artifact in s6; reachable by a real worker only in narrow edge cases).** `simRun.poll` in `cmd/mcbench/s6run.go` has no slot semaphore and polls continuously while holding jobs asynchronously, hitting `available_slots <= 0` (`ErrWorkerNoCapacity` -> `503 NO_WORKERS_AVAILABLE`). A real worker (`internal/worker/client.go`) gates `PollWork` with a `TotalSlots` semaphore (`acquireSlot`), so normal operation does not hit it; only edge cases (e.g., worker restart with active attempts or a `RETRYING` live reservation with `not_before > now` blocking a fallback claim) can trigger `ErrWorkerNoCapacity`.

---

## Q1. Is the head-of-line stall real, and is the batch limit the cause?

**Verdict:** **Confirmed.**

**Evidence:**
1. **Default batch limit [Decided]:**
   - `internal/config/config.go:217`: `AssignmentBatchLimit: strictInt("MINICLOUD_ASSIGNMENT_BATCH_LIMIT", 50)` (valid range `1..500`, lines 345–346).
   - `internal/config/assignment_config_test.go:46`: asserts `cfg.AssignmentBatchLimit == 50`.
   - `internal/coordinator/assignment.go:41`: `DefaultAssignmentSettings()` sets `BatchLimit: 50`.
   - `internal/storage/placement.go:35`: `DefaultClaimScanLimit = 50`.
2. **Candidate read SQL [Decided]:**
   - **Round-robin pass (`passCandidateSQL`, `internal/storage/postgres/assignment.go:904-921`, called at lines 303–304):**
     - **Filters:** `j.task_type = $1`, `j.assigned_worker_id IS NULL`, `j.assignment_lapses < $2`, `(j.state = 'QUEUED' OR (j.state = 'RETRYING' AND (j.not_before IS NULL OR j.not_before <= clock_timestamp())))`, and `holdable(j)` (zero requirements, or `EXISTS` a `HEALTHY` worker with fresh heartbeat supporting `j.task_type`, matching `os`/`arch`, and `req_memory_mb <= total_mb - reserve`).
     - **Order:** `ORDER BY j.created_at ASC, j.id ASC`
     - **Limit:** `LIMIT $3` (`p.BatchLimit`, default `50`), `FOR UPDATE OF j SKIP LOCKED`.
   - **Claim scan (`claimScanReadSQL`, `internal/storage/postgres/assignment.go:927-951`, called in `claimScanTx` at lines 823–824):**
     - **Filters:** `j.task_type = ANY($1::text[])`, `(j.state = 'QUEUED' OR (j.state = 'RETRYING' AND (j.not_before IS NULL OR j.not_before <= clock_timestamp())))`, plus for `round_robin` fallback arms (`$2 = false`) no live reservation and (`assignment_lapses >= $3` or age arm open & aged `>= FallbackAge` & pass silent `>= FallbackAge`), plus `holdable(j)`.
     - **Order:** `ORDER BY j.created_at ASC, j.id ASC`
     - **Limit:** `LIMIT $10` (`storage.ClaimScanLimit(a.limit)`, default `50`).
   - In `cmd/mcbench/s6run.go:433,460-461`, both demand jobs (`512 MiB`) and control jobs (`0 MiB`) are submitted with `task_type = "sleep"`.
   - In `~/Downloads/s6-sim-20261206-cb13a81.json`, slots were not the limit [Decided]: max concurrent non-declined holds in any 2 s window was `18` total (`{0: 7, 1: 5, 2: 6}`) in script 3 and `10` total (`{1: 4, 2: 4, 0: 4}`) in script 5, well below `12` slots per node (`36` total).
3. **Real-database reproduction (`TestInvestigate_V23f_HeadOfLineBatchLimit` in `internal/storage/postgres/zz_investigate_v23f_test.go`) [Decided, executed]:**
   - Setup: 1 node (`4096 MiB` total, reserve `410 MiB`, usable `3686 MiB`), 1 `HEALTHY` worker (`12` slots, `sleep`), fresh telemetry with `910 MiB` available (`500 MiB` above reserve < `512 MiB` demand, so holdable but blocked now), `K` `512 MiB` jobs submitted before `1` zero-demand job `j_zero`.
   - Command:
     ```
     set -a && . ./.env && set +a && go test -v -race -count=1 -run TestInvestigate_V23f ./internal/storage/postgres
     ```
   - Real output:
     ```
     === RUN   TestInvestigate_V23f_HeadOfLineBatchLimit
     === RUN   TestInvestigate_V23f_HeadOfLineBatchLimit/K=49_B=50_default
         zz_investigate_v23f_test.go:120: round_robin pass: candidates_read=map[sleep:50] reserved=1 claim_err=<nil> got_zero=true
     === RUN   TestInvestigate_V23f_HeadOfLineBatchLimit/K=50_B=50_default
         zz_investigate_v23f_test.go:120: round_robin pass: candidates_read=map[sleep:50] reserved=0 claim_err=no queued jobs available got_zero=false
         zz_investigate_v23f_test.go:155: fallback age arm after 35s: err=no queued jobs available
     === RUN   TestInvestigate_V23f_HeadOfLineBatchLimit/K=51_B=50_default
         zz_investigate_v23f_test.go:120: round_robin pass: candidates_read=map[sleep:50] reserved=0 claim_err=no queued jobs available got_zero=false
         zz_investigate_v23f_test.go:155: fallback age arm after 35s: err=no queued jobs available
     === RUN   TestInvestigate_V23f_HeadOfLineBatchLimit/K=50_B=500_raised
         zz_investigate_v23f_test.go:120: round_robin pass: candidates_read=map[sleep:51] reserved=1 claim_err=<nil> got_zero=true
     === RUN   TestInvestigate_V23f_HeadOfLineBatchLimit/K=51_B=500_raised
         zz_investigate_v23f_test.go:120: round_robin pass: candidates_read=map[sleep:52] reserved=1 claim_err=<nil> got_zero=true
     --- PASS: TestInvestigate_V23f_HeadOfLineBatchLimit (2.31s)
     ```
   - Boundary is exact: `j_zero` is claimed at `K = 49, B = 50`, not claimed at `K = 50` or `51` with `B = 50` (including on the fallback age arm after 35 s), and claimed again at `K = 50` and `51` when `B = 500`.

**Not checked:** Mixed `task_type` queues (where `passCandidateSQL` isolates per `task_type`, while `claimScanReadSQL` spans `ANY($1::text[])`).

---

## Q2. Why did jobs end FAILED in scripts 3 and 5?

**Verdict:** **Confirmed.** All `512 MiB` demand jobs that ended `FAILED` in scripts 3 and 5 failed via the **`not_admitted`** rule (`FailUnplaceable` in `internal/storage/postgres/unplaceable.go:86-102`) after `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT=1m0s` (`cmd/mcbench/s6.go:105`). None failed by `declined_cap` or `unplaceable`.

**Evidence [Decided, executed]:**
1. **Script 3 dry-run:**
   - Command:
     ```
     make bench SCENARIO=s6 BENCH_OUT="$HOME/mcbench-inv" BENCH_ALLOWED_DB=minicloud_gemini_test BENCH_ARGS="-node-interval 2s -script 3 -dry-run -max-load 5"
     ```
     (`-max-load 5` was used only because machine 1-minute load was `1.62` during `-dry-run`; no kept result was written.)
   - Postgres query immediately after (`created_at >= '2026-12-06T10:10:00Z'`, which includes script 3 + its trailing unplaceable sub-run):
     ```
        state   | demand_mb | unplaceable_reason |                           unplaceable_detail                            | count | min_sec | max_sec
     -----------+-----------+--------------------+-------------------------------------------------------------------------+-------+---------+---------
      CANCELLED |         0 |                    |                                                                         |    62 |   12.86 |   39.19
      CANCELLED |       512 |                    |                                                                         |   106 |   12.86 |  104.08
      FAILED    |       512 | not_admitted       | not admitted on any present machine for 1m0s                            |    28 |   60.05 |   75.02
      FAILED    |      3687 | memory             | needs 3687 MiB; largest matching node offers 3686 MiB after its reserve |     5 |   60.47 |   60.47
      SUCCEEDED |         0 |                    |                                                                         |   308 |    2.01 |   56.65
      SUCCEEDED |       512 |                    |                                                                         |   228 |    2.01 |   78.64
     ```
   - `job_events` for `FAILED` jobs in that run: `JOB_FAILED` with `"reason": "not_admitted"`, `"timeout_s": 60`, `"unplaceable_reason": "not_admitted"` for all 28 `512 MiB` jobs, and `"reason": "unplaceable"`, `"unplaceable_reason": "memory"` for the 5 `3687 MiB` never-fit jobs.
2. **Script 5 dry-run:**
   - Command:
     ```
     make bench SCENARIO=s6 BENCH_OUT="$HOME/mcbench-inv" BENCH_ALLOWED_DB=minicloud_gemini_test BENCH_ARGS="-node-interval 2s -script 5 -dry-run -max-load 5"
     ```
   - Postgres query immediately after (`created_at >= '2026-12-06T10:15:35Z'`):
     ```
        state   | demand_mb | unplaceable_reason |                           unplaceable_detail                            | count | min_sec | max_sec
     -----------+-----------+--------------------+-------------------------------------------------------------------------+-------+---------+---------
      CANCELLED |         0 |                    |                                                                         |    25 |   12.80 |   24.72
      CANCELLED |       512 |                    |                                                                         |    99 |   12.80 |   61.30
      FAILED    |       512 | not_admitted       | not admitted on any present machine for 1m0s                            |    16 |   60.04 |   65.03
      FAILED    |      3687 | memory             | needs 3687 MiB; largest matching node offers 3686 MiB after its reserve |     5 |   60.41 |   60.42
      SUCCEEDED |         0 |                    |                                                                         |   337 |    2.01 |   43.49
      SUCCEEDED |       512 |                    |                                                                         |   247 |    2.02 |    2.55
     ```
3. **Comparison with `-unplaceable-timeout` (`1m0s`):**
   - `FailUnplaceable` (`internal/storage/postgres/unplaceable.go:90-97`) fails waiting requirement jobs when `waiting_since <= clock_timestamp() - 1m0s`, in batches of `DefaultSweepBatchSize = 50` per sweeper tick. This accounts for the `60.04 s`–`75.02 s` submit-to-`FAILED` range (60 s timeout plus sweeper tick / `50`-job batching / any reservation-reset offset).

**Not checked:** Per-job `waiting_since` vs `created_at` delta for jobs that had a reservation lapse before failing.

---

## Q3. What does ADR-0023 say about blocked-now jobs using scan slots?

**Verdict:** **Accepted limit.**

**Evidence [Decided, ADR-0023]:**
- **Section 3.5 (option B', line 153):** Under "Fails when", ADR-0023 explicitly states: `"`B` blocked-now jobs can still fill the batch, for as long as they stay blocked: bounded by load release, the cool-down and the refusal cap."`
- **Section 3.6 (Option A, line 166):** Specifies the bounded scan for `fifo_pull` and fallback arms: `"static filter in SQL, `created_at, id` order, at most `B`"` (with `"at most `B`"` row locks and admission checks).
- **Section 6.1 ("Holdable is not admissible", line 326):** Explicitly identifies the same mechanism: `"`B` such jobs would stall their type for good, reopening T-D6. Section 6.1.3 therefore bounds these jobs with the same limit (reason `not_admitted`) [Decided: OV-14e]."`
- **Row A18 (`OV-14e`, line 51 and line 703):** `"holdable-but-never-admitted jobs fail after the same limit with reason `not_admitted`."`

**Not checked:** Whether any later amendment in Sections 18–23 modified `B` or candidate scan ordering (none of the section headings in lines 721–787 mention `B` or scan ordering).

---

## Q4. Is this a harness artifact or would a normal user hit it?

**Verdict:** **Confirmed (a normal user can hit it; not solely a harness artifact).**

**Evidence [Decided from code/ADR; analysis of conditions]:**
- In `s6` (`cmd/mcbench/s6.go:166-190`), script 3 oscillates available memory around `reserve + 512 MiB` while submitting 2 demand + 2 control jobs/s, and script 5 stops telemetry at `ScriptDuration/2` (~60 s) so telemetry goes stale and no demand job can be admitted thereafter.
- In production, a normal user hits the exact same head-of-line stall whenever **all nodes capable of admitting a demand job are blocked for long enough that `>= MINICLOUD_ASSIGNMENT_BATCH_LIMIT` (`50`) holdable-but-blocked demand jobs accumulate ahead of zero-demand (or smaller-demand) jobs of the same `task_type`** (or across `supported_tasks` under `fifo_pull` / fallback arms).
- Concrete normal-user triggers:
  1. All nodes are memory-pressured or full with other work for a period where `>= 50` demand jobs queue up.
  2. All nodes' telemetry goes stale (`> 3 * telemetry_interval`) while demand jobs continue arriving.
  3. All eligible workers are in decline cool-down (`MINICLOUD_PLACEMENT_DECLINE_COOLDOWN`) for those head demand jobs.
- Under the default `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT=1h` (ADR-0023 Section 6.1), those `50` head jobs would sit in the batch slots for up to **1 hour** (vs 1 minute in `s6`), starving any zero-demand or smaller-demand jobs behind them until capacity frees or `not_admitted` fails them.

**Not checked:** Multi-`task_type` isolation under `round_robin` in a live coordinator run (verified by code reading of `passCandidateSQL` `WHERE j.task_type = $1` only).

---

## Q5. The 503 poll errors (`HTTP 503 NO_WORKERS_AVAILABLE`)

**Verdict:** **Confirmed (triggered by the simulated worker's un-gated poll loop in `s6`; a real worker gates polls with a slot semaphore, though narrow edge cases exist).**

**Evidence [Decided]:**
- **Error mapping:** `internal/storage/postgres/assignment.go:662-668` returns `domain.ErrWorkerNoCapacity` when `available_slots <= 0` (and lines 1042, 1053 when `active + live_reservations >= assignable_slots` on a fallback claim). `internal/coordinator/assignment.go:189-190` and `internal/coordinator/service.go:483-484` map `domain.ErrWorkerNoCapacity` to `domain.ErrNoWorkersAvailable`, which `internal/api/handlers.go:158-159` maps to `503 NO_WORKERS_AVAILABLE`.
- **Simulated worker (`cmd/mcbench/s6run.go:317-380`):** `simRun.poll` loops calling `PollFull` with no local slot semaphore and spawns `go func()` in `handle` to hold each non-declined job for `2000 ms`. When a burst of 12+ jobs is held on one simulated worker (observed in our script 3 and script 5 dry runs too, e.g. `poll mcbench...-s6w1: poll: HTTP 503: {"error":{"code":"NO_WORKERS_AVAILABLE"...}}`), the next `PollFull` hits `available_slots <= 0` and gets `503`.
- **Real worker (`internal/worker/client.go:250-294,326-364`):** `Agent.Run` creates `sem := make(chan struct{}, a.cfg.TotalSlots)` and calls `acquireSlot(ctx, sem)` before every `PollWork`, releasing the token only when `PollWork` returns no work or `runAttempt` finishes. Thus a real worker never polls while all local slots are busy.
- **Narrow real-worker edge cases [Confirmed by code reading]:** A real worker could still receive `503` if (a) it restarts/re-registers with the same `worker_id` while the coordinator still holds active `PENDING`/`RUNNING` attempts for it, or (b) on a fallback claim where `active + live_reservations >= assignable_slots` (for example, a live reservation in `RETRYING` with `not_before > now` skipped by `ownArmTx` at `assignment.go:751` while `available_slots > 0`).

**Not checked:** Live real-worker run (`mcbench -scenario s6 -real`) to confirm 0 `503`s in practice.

---

## Proposed Fix Options (Design Only, No Code)

1. **[Proposed] Two-pass or requirement-aware candidate read (separate zero-demand or backfill):** Keep `B` for demand jobs, or run a second `LIMIT B` read for zero-demand jobs (`req_memory_mb IS NULL AND req_os IS NULL AND req_arch IS NULL`) when the primary scan yields no claim/reservation, so zero-demand jobs are never starved by blocked demand jobs.
   - *Cost:* One extra indexed query only when the primary scan reserves/claims nothing; changes strict FIFO across demand vs zero-demand jobs of the same `task_type` (needs an ADR-0023 amendment to INV-15 / AM-2 / AM-10).
2. **[Proposed] Raise `MINICLOUD_ASSIGNMENT_BATCH_LIMIT`:** Increase `BatchLimit` (currently `1..500`, default `50`).
   - *Cost:* Delays the stall boundary from `50` to `B` without eliminating it, and increases per-pass / per-poll scan and lock-check work linearly with `B`.
3. **[Proposed] Separate `task_type` for demand vs control jobs in `s6`:** If `s6` only wants to measure control-job latency independently of `round_robin` per-type batching, use a distinct `task_type`.
   - *Cost:* Hides the real-world single-`task_type` head-of-line stall documented in Q1–Q4 rather than fixing it.

---

## Verification (`make gate`)

Command: `make gate` (run after commit `1779404` on `agent/gemini/V2-3f-investigate`):

```
./scripts/gate.sh
ok:     DB COVERAGE OK: 567 database skips, each in exactly one target
PASS 834 SKIP 224 FAIL 0
-- tail of .gate.log
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.037s
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 567 database skips, each in exactly one target
GATE PASSED (224 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

Probe test added: `TestInvestigate_V23f_HeadOfLineBatchLimit` (`internal/storage/postgres/zz_investigate_v23f_test.go`).
