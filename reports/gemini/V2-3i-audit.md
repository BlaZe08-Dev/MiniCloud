Task: V2-3i-audit
Branch: agent/gemini/V2-3i-audit
Work tip (last commit before this report): 05e9fb5
Date: 2026-12-08

# Review V2-3i

Commit reviewed: `3f7cdbd` (merge of PR #113, `agent/claude/V2-3i`, into `origin/main`)
Verdict: APPROVE — Migration `000011` (`idx_jobs_dispatch_waiting`) keeps `claimScanReadSQL` within 1.64x of its zero-finished reference across every tested queue size up to 100,000, leaves all other dispatch and sweeper queries non-regressed, and passes all gates, mutants, and compatibility checks. **[Decided]**

Labels: **[Decided]** = shipped code, real test/command output in this session on `minicloud_gemini_test`, or task files. **[Proposed]** = judgement.

Findings: None.

## A. Builder claims re-run [Decided]

1. **A1 (`make gate` on `origin/main` after merge)**:
   - Command: `make gate`
   - Real output: `DB COVERAGE OK: 657 database skips, each in exactly one target` / `PASS 855 SKIP 236 FAIL 0`
   - Match: **yes** (exact match with builder's `PASS 855 SKIP 236 FAIL 0` and `657 database skips`).

2. **A2 (`go test -race`, `make test-db`, `make test-security`, `make test-compat`)**:
   - `go test -race -count=1 ./internal/storage/postgres/ ./internal/coordinator/` (with `MINICLOUD_TEST_DATABASE_URL` set): `ok ...internal/storage/postgres 220.562s`, `ok ...internal/coordinator 4.760s`.
   - `make test-db`: `postgres 216.050s`, `coordinator 4.465s`, `integration 22.401s`, `review 1.299s` (exit 0).
   - `make test-security`: `faultinject 143.280s`, `abuse 50.137s` (exit 0).
   - `make test-compat COMPAT_TAG=v1.3.0`: `schema version 11`, `committed; job state SUCCEEDED`, `PASS: test-compat v1.3.0`.
   - `make test-compat COMPAT_TAG=v1.2.0`: `schema version 11`, `committed; job state SUCCEEDED`, `PASS: test-compat v1.2.0`.
   - Match: **yes**.

3. **A3 (Rule table: `claimScanReadSQL` `fifo_pull`, `min / median / max` ms, default planner, 1-min load 0.94–0.97)**:

| Q queued blocked | 0 finished with A (load) | 1M finished without A (load) | 1M finished with A (load) | Ratio (with A / 0-fin) | <= 2x |
|---|---|---|---|---|---|
| 50 | 0.204 / **0.237** / 0.500 (0.97) | 0.222 / **0.227** / 0.244 (0.94) | 0.262 / **0.367** / 0.484 (0.94) | 1.55x | yes |
| 1,000 | 0.180 / **0.181** / 0.195 (0.97) | 2.167 / **2.274** / 3.140 (0.95) | 0.247 / **0.297** / 0.490 (0.95) | 1.64x | yes |
| 10,000 | 0.193 / **0.224** / 0.275 (0.97) | 136.737 / **149.540** / 163.571 (0.95) | 0.258 / **0.332** / 0.475 (0.95) | 1.48x | yes |
| 50,000 | 0.254 / **0.283** / 0.352 (0.97) | 136.810 / **151.793** / 170.151 (0.95) | 0.188 / **0.198** / 0.244 (0.95) | 0.70x | yes |
| 100,000 | 0.180 / **0.191** / 0.195 (0.97) | 144.342 / **154.105** / 164.420 (0.94) | 0.251 / **0.284** / 0.314 (0.94) | 1.49x | yes |

   - At Q=10,000 (1M finished): `149.540 ms` without A -> `0.332 ms` with A (builder: `141.511 ms` -> `0.190 ms`).
   - Match: **yes** (every ratio <= 2.0x; same orders of magnitude).

4. **A4 (Mutants in `~/mc-mut-gemini`, removed afterwards)**:

| # | Mutant | Result | Killed by |
|---|---|---|---|
| M1 | Index missing (`000011` body `SELECT 1;`) | killed | `TestMigration000011_UpgradeFrom000010AddsIndex`, `TestMigration000011_FirstReadUsesIndex` |
| M2 | Predicate `state IN ('QUEUED')` only | killed | `TestMigration000011_UpgradeFrom000010AddsIndex`, `TestMigration000011_FirstReadUsesIndex` |
| M3 | Predicate dropped (full index) | killed | `TestMigration000011_UpgradeFrom000010AddsIndex` |
| M6 | Query `j.state = 'QUEUED'` -> `j.state \|\| '' = 'QUEUED'` in `claimScanReadSQL` | killed | `TestMigration000011_FirstReadUsesIndex` |
| M7 | Query `ORDER BY j.id ASC, j.created_at ASC` in `claimScanReadSQL` | killed | `TestMigration000011_FirstReadUsesIndex` (`plan sorts instead of reading idx_jobs_dispatch_waiting in order`) |

   - Match: **yes** (5/5 killed).

## B. Attacks

1. **B1 Scope** [Decided]:
   - What I did: checked `git diff --stat 86081e6..3f7cdbd` excluding the 5 owned files, and `git diff 86081e6..3f7cdbd` on `internal/storage/postgres/assignment.go`, `internal/storage/postgres/migrations/000010_dispatch_no_req_index.sql`, and `internal/storage/postgres/unplaceable.go`.
   - Real output: `EMPTY_OTHER_DIFF_OK`; byte diff on `assignment.go`, `000010`, and `unplaceable.go` was `0` bytes.
   - Result: Pass. Only `000011`, `migration_000011_test.go`, `docs/schema.md`, `docs/agents/TASKS.md`, and `reports/claude/V2-3i.md` changed.

2. **B2 Hintless planner, both arms** [Decided]:
   - What I did: ran `EXPLAIN` without hints (`enable_seqscan = on`, `enable_bitmapscan = on`) for `claimScanReadSQL` across `fifo_pull`, `lapse`, and `age` arms at all 5 Q values (`0` and `1M` finished).
   - Real output: at `1M` finished: `fifo_pull` uses `Index Scan using idx_jobs_dispatch_waiting` at Q=1k, 10k, 50k, 100k (and `Bitmap Heap Scan` on `idx_jobs_dispatch_waiting` at Q=50, 0.367 ms). `lapse` arm uses `Index Scan using idx_jobs_dispatch_waiting` at Q=1k, 10k, 100k, and `Bitmap Heap Scan` at Q=50 and Q=50k. Neither falls back to `idx_jobs_created_at` or `Seq Scan` at any Q >= 50 with 1M finished.
   - Result: Pass. No Q shows a worse plan than without the index.

3. **B3 Other queries (1M finished, Q=50,000 and Q=0, loads 0.93–0.95)** [Decided]:
   - What I did: measured 1 warmup + 5 runs of all 7 SQL queries and 3 repository methods with and without A.
   - Real output (median ms at Q=50,000, without A -> with A):
     - `claimScanReadSQL`: `153.043` (`idx_jobs_created_at`) -> `0.276` (`idx_jobs_dispatch_waiting`)
     - `passCandidateSQL`: `0.219` (`idx_jobs_dispatch_by_type`) -> `0.206` (`idx_jobs_dispatch_waiting`)
     - `passBackfillSQL`: `0.026` (`idx_jobs_dispatch_no_req`) -> `0.028` (`idx_jobs_dispatch_no_req`)
     - `claimScanBackfillSQL`: `0.027` (`idx_jobs_dispatch_no_req`) -> `0.020` (`idx_jobs_dispatch_no_req`)
     - `claimScanLockSQL`: `0.043` (`jobs_pkey`) -> `0.038` (`jobs_pkey`)
     - `markUnplaceableSQL`: `0.047` (`idx_jobs_waiting_requirements`) -> `0.039` (`idx_jobs_waiting_requirements`)
     - `failUnplaceableSQL`: `5.237` (`idx_jobs_waiting_requirements`) -> `5.346` (`idx_jobs_waiting_requirements`)
     - `SubmitJob`: `0.894` -> `0.946`
     - `DispatchNextJob` (empty-handed `fifo_pull`): `221.940` -> `56.096`
     - `AssignQueuedJobs` (empty-handed): `25.045` -> `27.005`
     At Q=0 (empty partial index): all 7 SQL queries read `idx_jobs_dispatch_waiting` in `0.019–0.082 ms`; `DispatchNextJob` `0.665 -> 1.030 ms` (small-N noise, consistent with builder's 2x20 probe).
   - Result: Pass. Both V2-3g second reads stay on `idx_jobs_dispatch_no_req`; no query regresses beyond noise.

4. **B4 Skewed distributions** [Decided]:
   - What I did: 1M finished + (a) 10,000 `RETRYING` with `not_before = now() + 1h` ahead of 5 `QUEUED` `sleep` jobs; (b) 10,000 `QUEUED` `other_task` jobs ahead of 5 `QUEUED` `sleep` jobs.
   - Real output (load 0.99):
     - `retrying_future`: `1.492 / 1.515 / 2.299 ms`, `Index Scan using idx_jobs_dispatch_waiting`, `ids=[q_0000001 q_0000002 q_0000003 q_0000004 q_0000005]`.
     - `other_tasks`: `0.922 / 1.161 / 1.541 ms`, `Index Scan using idx_jobs_dispatch_waiting`, `ids=[q_0000001 q_0000002 q_0000003 q_0000004 q_0000005]`.
   - Result: Pass. Fast and exact FIFO order.

5. **B5 Populated migration `000010 -> 000011` via real `bin/migrate` + lock test** [Decided]:
   - What I did: populated schema `audit_b5` at version 10 with 1,000,000 finished + 50,000 queued, ran `./bin/migrate` twice, and tested concurrent `SELECT` + `INSERT` while `CREATE INDEX idx_jobs_dispatch_waiting` was uncommitted in a transaction.
   - Real output:
     - First `./bin/migrate`: `Successfully applied 1 migration(s).`, `B5_MIGRATE_MS=106`.
     - Second `./bin/migrate`: `Database is already up to date. 0 migrations applied.`
     - Concurrent `SELECT`: `cnt=1 elapsed=3ms`.
     - Concurrent `INSERT` (`lock_timeout = '500ms'`): `elapsed=500ms err=ERROR: canceling statement due to lock timeout (SQLSTATE 55P03)`.
     - Concurrent `INSERT` (no timeout): waited `406ms` for `tx.Commit`, then `err=<nil>`.
   - Result: Pass.

6. **B6 Upgrade schema 9 straight to 11 via `bin/migrate`** [Decided]:
   - What I did: migrated `audit_b6` to 9, ran `./bin/migrate`, checked `pg_index`.
   - Real output: `Successfully applied 2 migration(s).`, `B6_MIGRATE_MS=23`; `idx_jobs_dispatch_no_req` (`indisvalid=t, indisready=t`), `idx_jobs_dispatch_waiting` (`indisvalid=t, indisready=t`).
   - Result: Pass.

7. **B7 Write cost & index bloat** [Decided]:
   - What I did: `CopyFrom` 100,000 queued zero-demand jobs into 1M-finished table (5 runs each, load 0.93 / 0.96); churned 500,000 jobs `QUEUED -> SUCCEEDED` and checked `pg_relation_size('idx_jobs_dispatch_waiting')` before and after `VACUUM`.
   - Real output:
     - `BULK_INSERT_100K without_A (load=0.96)`: `705.141 / 715.110 / 753.465 ms`.
     - `BULK_INSERT_100K with_A (load=0.93)`: `759.872 / 829.312 / 908.621 ms` (+114.2 ms median, +16.0%).
     - `BLOAT_500K`: `queued=20267008 bytes, after_update=20267008 bytes, after_vacuum=20267008 bytes`.
   - Result: Pass. Standard B-tree page reuse after `VACUUM`; write cost bounded.

8. **B8 Rollback (`DROP INDEX idx_jobs_dispatch_waiting`)** [Decided]:
   - What I did: added `TestAudit_V23i_DropIndexRollbackKeepsQueriesValid` dropping `idx_jobs_dispatch_waiting` on schema 11 and running `claimScanReadSQL` across all 3 arms.
   - Real output: `--- PASS: TestAudit_V23i_DropIndexRollbackKeepsQueriesValid` (all 3 arms return `q_fifo`).
   - Result: Pass.

9. **B9 Compatibility** [Decided]:
   - What I did: `make test-compat` for `v1.3.0` and `v1.2.0` on schema 11 (A2), plus started `./bin/coordinator` on schema 10 (`audit_b9_s10`).
   - Real output: `v1.3.0` and `v1.2.0` both ran a job to `SUCCEEDED`. Current coordinator on schema 10 exited with code `1`: `"msg":"database schema is behind required version","current":10,"required":11`.
   - Result: Pass.

10. **B10 Docs & TASKS** [Decided]:
    - What I did: inspected `docs/schema.md` section 11, `docs/agents/TASKS.md`, and checked for conflict markers.
    - Real output: `docs/schema.md` section 11 documents `idx_jobs_dispatch_waiting` and the write-lock warning; `docs/agents/TASKS.md` has one `V2-3i` row and entry; zero conflict markers.
    - Result: Pass.

11. **B11 Builder honesty** [Decided / Proposed]:
    - What I did: compared every number in `reports/claude/V2-3i.md` against our runs and verified the builder's discarded-run explanation against `claimScanReadSQL` (`holdable(j)` checks `hw.last_heartbeat_at > clock_timestamp() - make_interval(...)` with `WorkerTimeout = 30s`).
    - Result: Pass. All numbers align within expected machine variance, and the discarded-run behaviour (stale worker after 30 s causing `holdable(j)` to be false for all blocked jobs so the scan walks the whole queue) is consistent with the SQL and `newHOL` fixture.

## Tests added

`internal/storage/postgres/zz_audit_v23i_test.go` (on branch `agent/gemini/V2-3i-audit`, commit `05e9fb5`):
- `TestAudit_V23i_PlannerUsesIndexWithoutHints` (PASS)
- `TestAudit_V23i_SkewedDistributionReturnsFIFO` (PASS)
- `TestAudit_V23i_DropIndexRollbackKeepsQueriesValid` (PASS)

## Final gate (`05e9fb5`) [Decided]

```
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 855 SKIP 239 FAIL 0
```
