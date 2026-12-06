Task: V2-3g-audit
Branch: agent/gemini/V2-3g-audit
Work tip (last commit before this report): b707ee5
Date: 2026-12-06

# Review V2-3g

Commit reviewed: `133fcc4` (`origin/main`, merge of `agent/claude/V2-3g` tip `d168998`)
Verdict: **APPROVE WITH FINDINGS** — V2-3g resolves the head-of-line stall for zero-demand jobs across all four PostgreSQL dispatch paths and in-memory parity without breaking invariants, SQL safety, or healthy-path query counts; two Minor performance/throughput findings (O(N) deep-backlog scan and 1-per-pass backfill rate) and two Info items are recorded below.

Labels: **[Decided]** = code read, command/test output executed, or spec/merge record. **[Proposed]** = auditor judgement or recommendation.

## Findings

### F-V2-3g-audit-1 (Minor) — O(N) sequential scan under deep demand-job backlog
- **What:** **[Decided, executed]** `passBackfillSQL` and `claimScanBackfillSQL` filter `req_memory_mb IS NULL AND req_os IS NULL AND req_arch IS NULL`, which is not covered by any index. Under 5,000 and 50,000 queued blocked demand jobs ahead of 1 zero-demand job, PostgreSQL falls back to `Seq Scan on jobs j` and scans/filters every demand row (`Rows Removed by Filter: 5000` -> `50000`), growing linearly O(N) with backlog depth.
- **Repro:** Attack 7 (`EXPLAIN (ANALYZE, BUFFERS)` on `minicloud_gemini_test` with 5,000 and 50,000 queued `sleep` demand jobs + 1 `j_zero`).
- **Real output (excerpt):**
  ```
  N=5000  passBackfillSQL:      Seq Scan on jobs j ... Rows Removed by Filter: 5000  | Execution Time: 0.448 ms
  N=5000  claimScanBackfillSQL: Seq Scan on jobs j ... Rows Removed by Filter: 5000  | Execution Time: 0.512 ms
  N=50000 passBackfillSQL:      Seq Scan on jobs j ... Rows Removed by Filter: 50000 | Execution Time: 3.357 ms
  N=50000 claimScanBackfillSQL: Seq Scan on jobs j ... Rows Removed by Filter: 50000 | Execution Time: 3.693 ms
  ```
- **Suggested fix [Proposed]:** Add a partial index in a future migration (not in this audit):
  ```sql
  CREATE INDEX idx_jobs_dispatch_no_req
    ON jobs (created_at ASC, id ASC)
    WHERE state IN ('QUEUED', 'RETRYING')
      AND req_memory_mb IS NULL
      AND req_os IS NULL
      AND req_arch IS NULL;
  ```

### F-V2-3g-audit-2 (Minor) — Pass backfill reserves only 1 zero-demand job per type per pass
- **What:** **[Decided, executed]** `assignReserve` passes `once=true` to `reserve(backfill, true)`. When 30 zero-demand jobs sit behind a full blocked window (`B=50`) with 3 healthy polling workers (36 total slots), `AssignQueuedJobs` reserves 1 job per pass and takes 31 passes (30 reserving + 1 terminating) to drain via passes alone.
- **Repro:** `TestAudit_V23g_CoordinatorRepeatsAndDrain` (`internal/storage/postgres/zz_audit_v23g_test.go`).
- **Real output:**
  ```
  --- PASS: TestAudit_V23g_CoordinatorRepeatsAndDrain (5.92s)
  ```
- **Suggested fix [Proposed]:** If pass-driven zero-demand throughput matters under deep blocked demand windows, consider filling up to `B` reservations in `reserve(backfill, false)` instead of `once=true`.

### F-V2-3g-audit-3 (Info) — M18 (`claimScanBackfillSQL` arm predicate) is not equivalent and was unguarded
- **What:** **[Decided, executed]** The builder reported M18 as an equivalent survivor because `claimScanLockSQL` re-checks the arm. However, when `>= B` zero-demand jobs on no arm precede a zero-demand job that *is* on the arm, dropping the arm predicate in `claimScanBackfillSQL` fills `LIMIT B` with non-arm jobs, `claimScanLockSQL` rejects all `B`, and the valid job is missed (`ErrNoQueuedJobs`).
- **Repro:** `TestAudit_V23g_M18_ArmPredicateInBackfill` (`internal/storage/postgres/zz_audit_v23g_test.go`), plus mutant `M18-audit`.
- **Real output:**
  ```
  --- FAIL: TestAudit_V23g_M18_ArmPredicateInBackfill (0.45s)
      zz_audit_v23g_test.go:510: ClaimForPoll: no queued jobs available, want j_lapsed
  ```

### F-V2-3g-audit-4 (Info) — Node-lock timeout in `claimScanTx` returns `ErrNoQueuedJobs` before backfill
- **What:** **[Decided, executed]** When a demand job is first in `claimScanReadSQL` and its node is locked by another transaction past `sweepLockTimeout`, `claimScanTx` returns `ErrNoQueuedJobs` before `claimScanBackfillSQL` runs. Confirmed identical to pre-V2-3g (`921af73`).
- **Repro:** `TestAudit_V23g_NodeLockTimeoutBeforeBackfill` (`internal/storage/postgres/zz_audit_v23g_test.go`).
- **Real output:**
  ```
  --- PASS: TestAudit_V23g_NodeLockTimeoutBeforeBackfill (0.44s)
  ```

## A. Re-run of Builder Claims

1. **`make gate` on `origin/main` (`133fcc4`) — Match: yes** **[Decided, executed]**
   - Builder (`8b1bcb0`): `PASS 845 SKIP 224 FAIL 0`, `DB COVERAGE OK: 619`.
   - Auditor (`133fcc4`): `PASS 849 SKIP 224 FAIL 0`, `DB COVERAGE OK: 619 database skips, each in exactly one target`, `GATE PASSED`. The +4 passes are the 4 `BENCH-FIX-2-audit` tests merged onto `main` after `64a11cf`.
2. **Targeted suites on `133fcc4` (`minicloud_gemini_test`) — Match: yes** **[Decided, executed]**
   - `go test -race -count=1 ./internal/storage/postgres/ ./internal/coordinator/`: `ok ... internal/storage/postgres 202.689s`, `ok ... internal/coordinator 4.558s` (builder: `201.892s`, `4.617s`).
   - `make test-db`: `internal/storage/postgres 201.619s`, `internal/coordinator 4.477s`, `tests/integration 21.212s`, `tests/review 1.280s`; `PASS 346 SKIP 0 FAIL 0` (`--- PASS` lines without `-v` on all 4 packages; builder ran with `-v` and reported 918).
   - `make test-security`: `tests/faultinject 142.705s`, `tests/abuse 50.614s`; `EXIT=0` (builder: `146.651s`, `49.326s`).
   - `make test-compat`: `PASS: test-compat v1.3.0 (schema minicloud_gemini_test.compat_v1_3_0_1769192 at this tree's latest migration)` (builder: `PASS: test-compat v1.3.0`).
3. **Acceptance dry runs (s6 script 3 & script 5, `-seed 2`) — Not executed (host load > 1.00)** **[Decided, executed]**
   - What I did: checked `uptime` across multiple idle waits (`1.13`, `1.14`, `1.53`, `1.44`, `1.34`, `1.26`, `2.05`, `2.12`) and ran `make bench SCENARIO=s6 BENCH_OUT="$HOME/mcbench-audit-v23g-s3" BENCH_ALLOWED_DB=minicloud_gemini_test BENCH_ARGS="-node-interval 2s -script 3 -seed 2 -dry-run"` without `-max-load` (prohibited by 94a).
   - Real output:
     ```
     mcbench: machine is not idle: 1-minute load average 2.03 exceeds --max-load 1.00; close other work and retry (do not raise --max-load for a kept result)
     ```
   - Result: Refused by `mcbench` idle check; no benchmark numbers invented or `-max-load` overridden.
4. **Mutants (M3, M6, M13, M20, M22, M18) — Match: yes** **[Decided, executed]**
   - M3, M13, M20 killed by the exact builder tests; M6 and M22 killed at compile time as written and also killed at runtime when `_ = reserved` / `_ = stopped` is added; M18 survived on builder's `arm_still_applies` (as builder reported) and was killed by `TestAudit_V23g_M18_ArmPredicateInBackfill`.

## B. Attacks (1 to 14)

1. **Scope** **[Decided, executed]**
   - What I did: `git diff --stat 133fcc4^1..133fcc4`.
   - Real output:
     ```
      docs/agents/TASKS.md                               |   9 +-
      internal/storage/inmemory_assignment.go            |  50 +-
      internal/storage/inmemory_backfill_test.go         | 105 ++++
      internal/storage/postgres/assignment.go            | 315 ++++++-----
      internal/storage/postgres/backfill_test.go         | 585 +++++++++++++++++++++
      internal/storage/postgres/export_test.go           |   6 +
      .../storage/postgres/zz_investigate_v23f_test.go   | 162 ------
      reports/claude/V2-3g.md                            | 297 +++++++++++
     ```
   - Result: Only files listed in builder report; no migration, no new env setting, no string-built SQL (`make test-security` passes), `internal/domain` untouched.

2. **First-that-passes order and starvation** **[Decided, executed]**
   - What I did: `TestAudit_V23g_OrderAndRelease` (`fifo_pull` and `pass`): `z1 < z2 < z3` behind 50 blocked demand jobs; lock `z1` in an open tx -> `z2` taken -> rollback lock -> `z1` taken next -> `z3` third.
   - Real output: `--- PASS: TestAudit_V23g_OrderAndRelease (1.12s)`.
   - Result: FIFO order preserved; no permanent starvation. `SKIP LOCKED` in `passBackfillSQL` only skips rows actively locked by another tx; `claimScanBackfillSQL` re-reading a locked first-window `z1` skips it via `claimScanLockSQL` and takes `z2`, then takes `z1` once unlocked.

3. **Trigger edge (`FOR UPDATE SKIP LOCKED` in pass)** **[Decided, executed]**
   - What I did: `TestAudit_V23g_PassSkipLockedTriggerEdge` for `K = 49, 50, 51` x `locked = 0, 1, 2` blocked demand rows.
   - Real output: `--- PASS: TestAudit_V23g_PassSkipLockedTriggerEdge (3.74s)` (all 9 subtests passed).
   - Result: PostgreSQL applies `LIMIT` after `SKIP LOCKED`. Whenever `K - locked >= B` (`50/0`, `51/0`, `51/1`), `len == B` and backfill fires (1 backfill); whenever `K - locked < B`, `j_zero` itself enters the first window and is reserved directly (0 backfills). `j_zero` is never stalled.

4. **Node-lock timeout path** **[Decided, executed]**
   - What I did: `TestAudit_V23g_NodeLockTimeoutBeforeBackfill` on `133fcc4` and `TestPreV23gCheck` on `921af73` (pre-V2-3g) in `~/mc-mut-gemini`.
   - Real output: `DispatchNextJob` returns `ErrNoQueuedJobs` with `0` backfills on `133fcc4`; `921af73` also returned `no queued jobs available` (`ErrNoQueuedJobs`).
   - Result: Identical to pre-V2-3g; recorded as `F-V2-3g-audit-4` (Info).

5. **`repeatsAfter` and `CandidatesRead`** **[Decided, executed]**
   - What I did: `TestAudit_V23g_CoordinatorRepeatsAndDrain` with 50 blocked demand jobs + 30 zero-demand jobs and 3 polling workers (12 slots each), driving `AssignQueuedJobs` under `repeatsAfter` (`!Skipped && Reserved > 0 && CandidatesRead >= B`).
   - Real output: `--- PASS: TestAudit_V23g_CoordinatorRepeatsAndDrain (5.92s)` (30 jobs drained in 31 passes, terminated cleanly with `Reserved == 0`).
   - Result: `repeatsAfter` repeats as designed and never loops forever, but 1 reservation per type per pass is 1/B-th throughput (`F-V2-3g-audit-2`, Minor).

6. **Lock hold during pass backfill** **[Decided, executed]**
   - What I did: `TestAudit_V23g_PassBackfillLockHold` holds `passBackfillSQL` `FOR UPDATE OF j SKIP LOCKED` open in a tx while `DispatchNextJob` (`fifo_pull`) polls.
   - Real output: `--- PASS: TestAudit_V23g_PassBackfillLockHold (0.42s)` (`DispatchNextJob` skipped the locked row and returned `ErrNoQueuedJobs`).
   - Result: Concurrent `fifo_pull` skips pass-locked backfill rows during the pass tx; pass duration in deep-backlog test was ~70–79 ms (mostly first-window admission), comparable to pre-V2-3g where the first read already locked `B` rows.

7. **Deep-backlog cost (5,000 and 50,000 blocked demand jobs)** **[Decided, executed]**
   - What I did: Inserted 5,000 and then 50,000 `QUEUED` `sleep` demand jobs (`req_memory_mb = 512`, holdable but blocked by 500 MiB headroom) + 1 `j_zero`, ran `ANALYZE jobs`, ran `EXPLAIN (ANALYZE, BUFFERS)` for both backfill queries, timed `AssignQueuedJobs` and `DispatchNextJob`, and truncated test data after.
   - Real output:
     ```
     N=5000  passBackfillSQL:      Planning 0.938 ms | Execution 0.448 ms | Seq Scan | Rows Removed by Filter: 5000  | shared hit=104
     N=5000  claimScanBackfillSQL: Planning 0.206 ms | Execution 0.512 ms | Seq Scan | Rows Removed by Filter: 5000  | shared hit=104
     N=5000  REAL AssignQueuedJobs: 79.30 ms | REAL DispatchNextJob: 67.54 ms
     N=50000 passBackfillSQL:      Planning 0.691 ms | Execution 3.357 ms | Seq Scan | Rows Removed by Filter: 50000 | shared hit=680
     N=50000 claimScanBackfillSQL: Planning 0.127 ms | Execution 3.693 ms | Seq Scan | Rows Removed by Filter: 50000 | shared hit=680
     N=50000 REAL AssignQueuedJobs: 70.28 ms | REAL DispatchNextJob: 58.74 ms
     ```
   - Result: Backfill query execution time and rows scanned grow linearly O(N) with backlog depth (`F-V2-3g-audit-1`, Minor).

8. **In-memory vs PostgreSQL parity (lapse arm)** **[Decided, executed]**
   - What I did: Added `TestInMemory_Audit_V23g_LapseArmParity` (`internal/storage/zz_audit_v23g_test.go`) and `TestAudit_V23g_LapseArmParity` (`internal/storage/postgres/zz_audit_v23g_test.go`) for `K = 50, 51` on the lapse arm + negative `not_on_arm` case.
   - Real output: `--- PASS: TestInMemory_Audit_V23g_LapseArmParity (0.00s)`, `--- PASS: TestAudit_V23g_LapseArmParity (0.88s)`.
   - Result: Full parity on both `K=B` and `K=B+1` and negative arm check.

9. **Rules still apply & full lifecycle** **[Decided, executed]**
   - What I did: `TestAudit_V23g_LifecycleAndGuards` (`worker_not_found`, `cancelled_and_leased_not_claimed`, `pass_respects_max_lapses`, `full_lifecycle_accept_heartbeat_complete` via `AssignQueuedJobs` -> `ClaimForPoll` -> `RenewLease` -> `CommitAttempt`).
   - Real output: `--- PASS: TestAudit_V23g_LifecycleAndGuards (1.59s)`.
   - Result: All guards enforced; backfilled job completes full lifecycle to `SUCCEEDED`.

10. **Short window, exact-B boundary, and healthy-case statement counts** **[Decided, executed]**
    - What I did: `TestAudit_V23g_HealthyAndExactB` (`K = 49, 50` with nothing behind; empty queue; short claimable queue) plus `TestPreV23gCheck` comparing `921af73` vs `133fcc4`.
    - Real output: `--- PASS: TestAudit_V23g_HealthyAndExactB (3.86s)`; `PRE-V23G statements: passEmpty=7 pollEmpty=5 passClaim=17 pollClaim=15` vs `133fcc4`: `passEmpty=7 pollEmpty=5 passClaim=17 pollClaim=15`.
    - Result: Exact-B triggers 1 backfill, B-1 triggers 0, healthy paths send 0 extra statements.

11. **Concurrency** **[Decided, executed]**
    - What I did: `TestAudit_V23g_ConcurrentPassAndTwoWorkers` (pass loop + 2 `fifo_pull` workers against `K=50` blocked + 20 zero-demand jobs), run with `-race -count=3`.
    - Real output: 3/3 passes (`1.19s`, `1.06s`, `1.17s`), `ok ... 4.432s`.
    - Result: All 20 claimed once, 0 duplicate attempts, 0 data races.

12. **M18 survivor** **[Decided, executed]**
    - What I did: Added `TestAudit_V23g_M18_ArmPredicateInBackfill` (`K=50` blocked on arm + 50 non-arm zero-demand + 1 `j_lapsed` on arm).
    - Real output: Passes on `133fcc4` (`0.47s`), fails under M18 (`ClaimForPoll: no queued jobs available, want j_lapsed`).
    - Result: M18 killed (`F-V2-3g-audit-3`, Info).

13. **Docs (`docs/agents/TASKS.md`)** **[Decided, executed]**
    - What I did: `git diff 133fcc4^1..133fcc4 -- docs/agents/TASKS.md`.
    - Result: Exactly one `V2-3g` row and entry, no conflict markers, only the one-line `V2-3f-investigate` path citation changed.

14. **Builder honesty** **[Decided, executed]**
    - Result: All re-run gate/suite/mutant numbers in `reports/claude/V2-3g.md` match (noting `make test-db` prints 346 `--- PASS` lines without `-v` vs 918 with `-v`, `make gate` on `133fcc4` is 849 vs 845 due to `BENCH-FIX-2-audit`, and M18 is non-equivalent under `>= B` non-arm zero-demand jobs). Acceptance `mcbench` dry runs could not be re-run due to host load > 1.00.

## Mutation Testing (`~/mc-mut-gemini`, removed after)

| ID | Mutant | Test | Result |
|---|---|---|---|
| M3 | `claimScanTx`: `n == limit` -> `n > limit` | `HeadOfLine/fifo_pull/K=50_B=50` | KILLED |
| M6-runtime | `assignReserve`: `reserved == 0` dropped | `HeadOfLine/pass/K=49_B=50` | KILLED |
| M13 | `passBackfillSQL`: `ORDER BY ... DESC` | `OrderAndTaskTypes/pass_reserves_first_that_passes_per_pass` | KILLED |
| M16-audit | `passBackfillSQL`: `SKIP LOCKED` removed | `TestAudit_V23g_OrderAndRelease/pass` | KILLED |
| M18-builder | `claimScanBackfillSQL`: arm predicate dropped | `RulesStillApply/arm_still_applies` | SURVIVED |
| M18-audit | `claimScanBackfillSQL`: arm predicate dropped | `TestAudit_V23g_M18_ArmPredicateInBackfill` | KILLED |
| M20 | `claimScanTx`: `n == limit && a.fifo` | `HeadOfLine/fallback_age/K=50_B=50` | KILLED |
| M22-runtime | `assignReserve`: `!stopped` dropped | `RulesStillApply/pass_early_exit_no_backfill` | KILLED |
| M23 | `inmemory_assignment.go`: pass backfill disabled | `TestInMemory_Backfill_V23g/pass/K=50/zero=true` | KILLED |
| M25-claimScan | `inmemory_assignment.go`: `req.IsEmpty()` dropped | `TestInMemory_Backfill_V23g/fifo_pull/K=50/zero=true` | KILLED |

## Tests Added

- `internal/storage/zz_audit_v23g_test.go`: `TestInMemory_Audit_V23g_LapseArmParity`
- `internal/storage/postgres/zz_audit_v23g_test.go`: `TestAudit_V23g_OrderAndRelease`, `TestAudit_V23g_PassSkipLockedTriggerEdge`, `TestAudit_V23g_NodeLockTimeoutBeforeBackfill`, `TestAudit_V23g_CoordinatorRepeatsAndDrain`, `TestAudit_V23g_PassBackfillLockHold`, `TestAudit_V23g_LapseArmParity`, `TestAudit_V23g_LifecycleAndGuards`, `TestAudit_V23g_HealthyAndExactB`, `TestAudit_V23g_ConcurrentPassAndTwoWorkers`, `TestAudit_V23g_M18_ArmPredicateInBackfill`

## Final Gate (`b707ee5`)

```
PASS 855 SKIP 229 FAIL 0
DB COVERAGE OK: 650 database skips, each in exactly one target
GATE PASSED (229 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
