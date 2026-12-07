Task: V2-3h-measure
Branch: agent/gemini/V2-3h-measure
Work tip (last commit before this report): bc151ca
Date: 2026-12-07

# Measurement V2-3h-measure — Does the V2-3g second read need `idx_jobs_dispatch_no_req`?

Labels: **[Decided]** = directly measured in this session via `EXPLAIN (ANALYZE, BUFFERS)` or Go repository timing on `minicloud_gemini_test`. **[Proposed]** = judgement or recommendation.

## Setup [Decided]

- Base: `origin/main` at `05310d7` (includes `DOC-SYNC-17`).
- Database: `minicloud_gemini_test` only (migrated to `000009_resource_placement.sql`, 0 rows before and after).
- Harness: throwaway worktree `~/mc-mut-gemini` (`cmd/v23hmeasure/main.go`), removed after measurements; `idx_jobs_dispatch_no_req` created and dropped on `minicloud_gemini_test` only; `TRUNCATE ... CASCADE` and `ANALYZE jobs` run at cleanup.
- Fixture: 1 node (`node-1`, `linux/amd64`, `4096 MiB` total RAM, `910 MiB` available RAM), 1 healthy worker (`worker-1`, `supported_tasks = ARRAY['sleep']`, `checks_resources = true`, `total_slots = 100`), `MemoryHeadroom{Configured: true, MinFreeReserveMB: 256, ReservePercent: 10}` (`3686 MiB` usable, `500 MiB` current headroom). Queued blocked demand jobs have `task_type = 'sleep'`, `state = 'QUEUED'`, `req_memory_mb = 512` (holdable, blocked now). Finished rows have `task_type = 'sleep'`, `req_memory_mb/req_os/req_arch = NULL`, rotating `SUCCEEDED`/`FAILED`/`CANCELLED` states, `created_at` 24h earlier. `ANALYZE jobs` was run after every shape load.
- Realistic SQL parameters:
  - `passCandidateSQL`: `$1='sleep'`, `$2=3` (`MaxLapses`), `$3=50` (`BatchLimit`), `$4=30.0` (`WorkerTimeout` s), `$5=true` (`Memory.Configured`), `$6=256`, `$7=10`.
  - `passBackfillSQL`: `$1='sleep'`, `$2=3`, `$3=50`.
  - `claimScanReadSQL`: `$1=ARRAY['sleep']`, `$2=true` (`fifo_pull`), `$3=3`, `$4=false` (`ageArmOpen`), `$5=2.0`, `$6=30.0`, `$7=true`, `$8=256`, `$9=10`, `$10=50` (`B`).
  - `claimScanBackfillSQL`: `$1=ARRAY['sleep']`, `$2=true`, `$3=3`, `$4=false`, `$5=2.0`, `$6=50`.
- Repetitions: 5 repetitions per query (`EXPLAIN (ANALYZE, BUFFERS)` in rolled-back tx) and 5 repetitions per Go repository call (`DispatchNextJob` `fifo_pull` and `AssignQueuedJobs` pass, empty-handed with `j-zero` set to `SUCCEEDED` so the second read still fires on Shapes A–C and does not fire on Shape D).

## Host Load (`uptime`) [Decided]

Note: Background desktop/IDE processes on this host kept resting 1-minute load around `0.96–1.50`. All runs were repeated 5 times and min/median/max reported.

| Batch | `uptime` before | `uptime` after |
|---|---|---|
| Shape A (no new index) | `21:39:10`, load `1.05, 1.38, 1.28` | `21:39:12`, load `1.04, 1.37, 1.28` |
| Shape B (no new index) | `21:42:56`, load `1.14, 1.29, 1.26` | `21:43:00`, load `1.14, 1.29, 1.26` |
| Shape C (no new index) | `21:43:10`, load `1.12, 1.28, 1.26` | `21:43:11`, load `1.19, 1.29, 1.26` |
| Shape D (no new index) | `21:43:22`, load `1.33, 1.31, 1.27` | `21:43:22`, load `1.33, 1.31, 1.27` |
| Write cost (without index) | `21:43:29`, load `1.46, 1.34, 1.28` | `21:43:52`, load `1.56, 1.38, 1.30` |
| Write cost (with index) | `21:43:58`, load `1.44, 1.36, 1.29` | `21:44:20`, load `1.72, 1.43, 1.31` |
| Shape B (with index) | `21:44:30`, load `1.54, 1.40, 1.31` | `21:44:32`, load `1.49, 1.39, 1.30` |
| Shape C (with index) | `21:44:41`, load `1.50, 1.40, 1.31` | `21:44:42`, load `1.50, 1.40, 1.31` |

## Measurements by Shape [Decided]

### Shape A — 100,000 finished + 50,000 queued blocked + 1 zero-demand (existing indexes only)

| Metric | First read | Second read | 2nd / 1st (median) | Plan / notes |
|---|---|---|---|---|
| Pass SQL (`passCandidateSQL` vs `passBackfillSQL`) | `0.231 / 0.283 / 0.503 ms` | `4.462 / 4.532 / 5.617 ms` | **16.0x** | Both use `idx_jobs_dispatch_by_type`; 2nd removes `50000` rows by filter (`shared hit=922`) |
| Poll SQL (`claimScanReadSQL` vs `claimScanBackfillSQL`) | `12.117 / 12.539 / 15.113 ms` | `16.659 / 16.999 / 20.787 ms` | **1.36x** | Both scan `idx_jobs_created_at` backward; 1st removes `100000` rows, 2nd removes `150000` rows |
| Go `AssignQueuedJobs` (empty-handed, 2nd read fires) | — | — | `59.270 / 65.683 / 70.625 ms` | Includes 50 `assignChooseWorker` round-trips |
| Go `DispatchNextJob` (`fifo_pull`, empty-handed, 2nd read fires) | — | — | `81.593 / 86.989 / 98.295 ms` | Includes 50 admission checks + both SQL reads |

*(All timings reported as `min / median / max` across 5 repetitions.)*

### Shape B — 1,000,000 finished + 50,000 queued blocked + 1 zero-demand (without vs with `idx_jobs_dispatch_no_req`)

| Metric | Without new index (1st read) | Without new index (2nd read) | 2nd / 1st (no idx) | With new index (1st read) | With new index (2nd read) | 2nd / 1st (with idx) |
|---|---|---|---|---|---|---|
| Pass SQL (`passCandidateSQL` vs `passBackfillSQL`) | `0.229 / 0.240 / 0.798 ms` | `4.588 / 4.638 / 6.917 ms` | **19.3x** | `0.241 / 0.244 / 0.539 ms` | `0.038 / 0.042 / 0.063 ms` | **0.17x** (110x faster) |
| Poll SQL (`claimScanReadSQL` vs `claimScanBackfillSQL`) | `140.815 / 150.025 / 163.497 ms` | `156.615 / 160.689 / 163.179 ms` | **1.07x** | `151.203 / 161.819 / 175.233 ms` | `0.021 / 0.021 / 0.027 ms` | **0.00013x** (7,652x faster) |
| Go `AssignQueuedJobs` (empty-handed) | `61.087 / 68.740 / 71.572 ms` | (total pass) | — | `57.718 / 61.917 / 65.149 ms` | (total pass) | saves `~6.8 ms` |
| Go `DispatchNextJob` (`fifo_pull`, empty-handed) | `358.893 / 368.078 / 392.970 ms` | (total poll) | — | `199.336 / 203.068 / 244.720 ms` | (total poll) | **1.81x faster** (saves `~165 ms`) |

Plan notes on Shape B:
- Without `idx_jobs_dispatch_no_req`: `passBackfillSQL` scans `idx_jobs_dispatch_by_type` and removes `50000` rows by filter; `claimScanReadSQL` and `claimScanBackfillSQL` both fall back to `Index Scan Backward using idx_jobs_created_at` and remove `1,000,000` and `1,050,000` rows respectively (because `fifo_pull` does not filter `assigned_worker_id IS NULL` and uses `state = 'QUEUED' OR state = 'RETRYING'`).
- With `idx_jobs_dispatch_no_req`: both `passBackfillSQL` and `claimScanBackfillSQL` switch to `Index Scan using idx_jobs_dispatch_no_req` (`Buffers: shared hit=2` / `read=2`), dropping `passBackfillSQL` from `4.638 ms` to `0.042 ms` and `claimScanBackfillSQL` from `160.689 ms` to `0.021 ms`.

### Shape C — 1,000,000 finished + 50 queued blocked + 1 zero-demand (without vs with `idx_jobs_dispatch_no_req`)

| Metric | Without new index (1st read) | Without new index (2nd read) | 2nd / 1st (no idx) | With new index (1st read) | With new index (2nd read) | 2nd / 1st (with idx) |
|---|---|---|---|---|---|---|
| Pass SQL (`passCandidateSQL` vs `passBackfillSQL`) | `0.427 / 0.442 / 0.851 ms` | `0.142 / 0.151 / 0.176 ms` | **0.34x** | `0.311 / 0.319 / 0.615 ms` | `0.091 / 0.101 / 0.103 ms` | **0.32x** (1.50x faster) |
| Poll SQL (`claimScanReadSQL` vs `claimScanBackfillSQL`) | `0.337 / 0.374 / 0.517 ms` | `0.084 / 0.096 / 0.104 ms` | **0.26x** | `0.263 / 0.270 / 0.276 ms` | `0.079 / 0.085 / 0.094 ms` | **0.31x** (1.13x faster) |
| Go `AssignQueuedJobs` (empty-handed) | `47.453 / 53.575 / 53.799 ms` | (total pass) | — | `43.686 / 48.319 / 59.540 ms` | (total pass) | saves `~5.3 ms` |
| Go `DispatchNextJob` (`fifo_pull`, empty-handed) | `49.151 / 50.753 / 72.321 ms` | (total poll) | — | `43.760 / 44.599 / 70.640 ms` | (total poll) | saves `~6.2 ms` |

### Shape D — 1,000,000 finished + 0 queued (healthy empty queue, existing indexes only)

| Metric | First read | Second read | Notes |
|---|---|---|---|
| Pass SQL (`passCandidateSQL`) | `0.057 / 0.064 / 0.327 ms` | not executed in pass | `len(candidates) == 0 < B=50`; `passBackfillSQL` standalone: `0.035 / 0.050 / 0.093 ms` |
| Poll SQL (`claimScanReadSQL`) | `0.087 / 0.091 / 0.191 ms` | not executed in poll | `n == 0 < B=50`; `claimScanBackfillSQL` standalone: `0.071 / 0.084 / 0.089 ms` |
| Go `AssignQueuedJobs` (empty-handed) | `1.162 / 1.178 / 2.534 ms` | — | Second read does not fire |
| Go `DispatchNextJob` (`fifo_pull`, empty-handed) | `0.999 / 1.021 / 6.673 ms` | — | Second read does not fire |

### Write Cost — Insert 100,000 `QUEUED` zero-demand jobs (`CopyFrom`, 5 reps on 1M-row table) [Decided]

| Index state | min | median | max |
|---|---|---|---|
| Without `idx_jobs_dispatch_no_req` | `586.056 ms` | `758.144 ms` | `781.153 ms` |
| With `idx_jobs_dispatch_no_req` | `787.391 ms` | `898.235 ms` | `1001.695 ms` |
| **Delta** | `+201.335 ms` | **`+140.091 ms` (+18.5%)** | `+220.542 ms` |

Per-job bulk insert overhead: `~1.4 µs/job` on `QUEUED` zero-demand jobs; finished jobs and jobs with requirements are excluded by the partial index predicate and pay zero index write cost on insert (and zero index entry retention once transitioned out of `QUEUED`/`RETRYING`).

## Verdict [Proposed]

Under the orchestrator rule (*acceptable without an index iff at every shape the second read takes no more time than the first read at the same shape*):

**Recommend adding `idx_jobs_dispatch_no_req`** in a future migration:
```sql
CREATE INDEX idx_jobs_dispatch_no_req
  ON jobs (created_at ASC, id ASC)
  WHERE state IN ('QUEUED', 'RETRYING')
    AND req_memory_mb IS NULL
    AND req_os IS NULL
    AND req_arch IS NULL;
```

- **Why the rule fails without it [Decided]:** At both deep-backlog shapes (A and B), the second read is slower than the first read on **both** paths: `passBackfillSQL` is **16.0x** (Shape A: `4.532 ms` vs `0.283 ms`) and **19.3x** (Shape B: `4.638 ms` vs `0.240 ms`) the first read; `claimScanBackfillSQL` is **1.36x** (Shape A: `16.999 ms` vs `12.539 ms`) and **1.07x** (Shape B: `160.689 ms` vs `150.025 ms`) the first read.
- **How much it helps [Decided]:** In Shape B, `idx_jobs_dispatch_no_req` cuts `passBackfillSQL` by **110x** (`4.638 ms -> 0.042 ms`) and `claimScanBackfillSQL` by **7,652x** (`160.689 ms -> 0.021 ms`), cutting empty-handed `DispatchNextJob` (`fifo_pull`) latency nearly in half (`368.078 ms -> 203.068 ms`, **1.81x** faster). In Shape C, it reduces `passBackfillSQL` (`0.151 ms -> 0.101 ms`) and `claimScanBackfillSQL` (`0.096 ms -> 0.085 ms`).
- **What it costs on writes [Decided]:** `+140.091 ms` median (`+18.5%`, `758.144 ms -> 898.235 ms`) per 100,000 `QUEUED` zero-demand `CopyFrom` inserts (`~1.4 µs/job`).
- **Additional observation [Decided]:** Without a dedicated index for `fifo_pull` (`state IN ('QUEUED', 'RETRYING')` without `assigned_worker_id IS NULL`), even the **first** read `claimScanReadSQL` still scans all `1,000,000` finished rows via `idx_jobs_created_at` backward in Shape B (`150–162 ms`). That is a separate finding from the second read.

## Quality Gate [Decided]

Executed on work tip `bc151ca` (docs-only change):
```
PASS 855 SKIP 229 FAIL 0
DB COVERAGE OK: 650 database skips, each in exactly one target
GATE PASSED (229 skipped; a skip is not a pass, AGENTS.md section 5)
```
