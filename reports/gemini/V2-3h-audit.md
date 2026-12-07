Task: V2-3h-audit
Branch: agent/gemini/V2-3h-audit
Work tip (last commit before this report): 7307373
Date: 2026-12-07

# Audit V2-3h — Partial index `idx_jobs_dispatch_no_req` (migration `000010`)

Labels: **[Decided]** = code read, command output run, or measured in this session on `minicloud_gemini_test`. **[Proposed]** = auditor judgement.

**Verdict: APPROVE WITH FINDINGS.** **[Proposed]** Migration `000010` adds the exact `idx_jobs_dispatch_no_req` partial index with zero query/setting changes, reproduces the Shape B empty-handed `DispatchNextJob` speedup (`368.647 ms -> 208.836 ms`), passes all gates, compatibility, rollback, and mutation checks, and has only minor/informational operational caveats (already documented in `docs/schema.md` and `reports/claude/V2-3h.md`).

---

## Findings

- **`F-V2-3h-audit-1` (Minor): Plain `CREATE INDEX` takes a `ShareLock` on `jobs` for the entire migration transaction and errors if the index already exists.** **[Decided]**
  - *What*: `000010_dispatch_no_req_index.sql` runs plain `CREATE INDEX idx_jobs_dispatch_no_req ...` (no `CONCURRENTLY`, no `IF NOT EXISTS`) inside `Migrator.Migrate`'s single transaction. Concurrent `INSERT INTO jobs` blocks until the migration transaction commits, while `SELECT` continues; a pre-existing index fails with `SQLSTATE 42P07` and rolls back.
  - *Repro & real output*: Attack B2 (`1,000,000` finished + `50,000` queued jobs, `./bin/migrate` with concurrent `SELECT` and `INSERT`):
    ```
    saw_share_lock=true
    migrate: dur=94.264ms err=<nil> out="Successfully applied 1 migration(s)."
    concurrent SELECT: dur=8.905ms count=1 err=<nil>
    concurrent INSERT: dur=75.584ms err=<nil>
    same_tx_check: idx_class.xmin=2234828 schema_migrations(10).xmin=2234828 equal=true
    ```
    Attack B3b (pre-existing `idx_jobs_dispatch_no_req`):
    ```
    migrate with pre-existing index: err=exit status 1 out="2026/12/07 23:55:11 ERROR migration failed err=\"failed to execute migration 000010_dispatch_no_req_index.sql: ERROR: relation \\\"idx_jobs_dispatch_no_req\\\" already exists (SQLSTATE 42P07)\""
    schema_migrations max(version) after failed migrate = 9
    ```
  - *Note*: **[Proposed]** Documented in `000010_dispatch_no_req_index.sql`, `docs/schema.md` section 10, and `reports/claude/V2-3h.md` section 8 (orchestrator decision to advise stopping the coordinator in release notes).

- **`F-V2-3h-audit-2` (Minor): Current coordinator refuses to start on schema 9 (`current < required`), so rollback without an older binary requires keeping schema 10 and dropping the index.** **[Decided]**
  - *What*: `cmd/coordinator/main.go` checks `currentVer < LatestEmbeddedVersion()`. Running the current `bin/coordinator` on schema 9 exits cleanly with status 1 (does not crash/panic). Keeping schema 10 and running `DROP INDEX idx_jobs_dispatch_no_req` leaves all V2-3g queries functional.
  - *Repro & real output*: Attack B9:
    ```
    coordinator readyz=false
    log: {"time":"2026-12-07T23:55:11.733798563+05:30","level":"ERROR","msg":"database schema is behind required version","current":9,"required":10}
    ```
    Attack B8 (`DROP INDEX` / `SELECT 1;` in `000010` + `TestBackfill_V23g_|TestAudit_V23g_`): `PASS=15 FAIL=0` in `36.914s`.

- **`F-V2-3h-audit-3` (Info): `VACUUM jobs` does not shrink `pg_relation_size(idx_jobs_dispatch_no_req)` on disk after completing 500,000 zero-demand jobs.** **[Decided]**
  - *What*: Standard `VACUUM` marks dead B-tree pages reusable in the FSM without truncating the relation file; `REINDEX INDEX` (or `VACUUM FULL`) is required to shrink the file size after a large historical queue drain.
  - *Repro & real output*: Attack B7:
    ```
    pg_relation_size(idx_jobs_dispatch_no_req): queued=20267008 bytes (19.33 MiB), after_complete_before_vacuum=20267008 bytes (19.33 MiB), after_vacuum=20267008 bytes (19.33 MiB)
    ```

- **`F-V2-3h-audit-4` (Info): Builder's Shape C Go inversion (+8.8 ms slower with index) did not reproduce; our Shape C Go times were faster with the index.** **[Decided]**
  - *What*: At Shape C (`1M` finished + `50` queued blocked), our median `DispatchNextJob` went from `57.211 ms` (without) to `53.678 ms` (with), and `AssignQueuedJobs` went from `50.453 ms` to `48.880 ms`, matching `reports/gemini/V2-3h-measure.md`. Confirms the builder's caveat (`reports/claude/V2-3h.md` sections 6 and 8) that the ~9 ms difference in Shape C is round-trip noise.

---

## Section A — Re-run of Builder's Claims [Decided]

| Claim | What I ran | Real output | Match? |
|---|---|---|---|
| A1: `make gate` on `origin/main` (`f551393`) | `make gate` | `PASS 855 SKIP 231 FAIL 0`, `DB COVERAGE OK: 652 database skips, each in exactly one target`, `GATE PASSED` | **Yes** |
| A2a: `go test -race -count=1 ./internal/storage/postgres/ ./internal/coordinator/` | Same command with `.env` sourced | `ok .../internal/storage/postgres 215.689s`, `ok .../internal/coordinator 4.631s` | **Yes** |
| A2b: `make test-db` | `make test-db` | `exit=0 PASS=358 SKIP=0 FAIL=0`; `postgres 210.795s`, `coordinator 4.427s`, `integration 22.017s`, `review 1.274s` | **Yes** (builder reported 960 PASS lines including subtests; all 4 packages passed) |
| A2c: `make test-security` | `make test-security` | `exit=0 PASS=84 SKIP=0 FAIL=0`; `faultinject 142.018s`, `abuse 49.033s` | **Yes** (builder omitted `faultinject` line in prose; both passed) |
| A2d: `make test-compat COMPAT_TAG=v1.3.0` | Same command | `PASS: test-compat v1.3.0 (schema minicloud_gemini_test.compat_v1_3_0_157186 at this tree's latest migration)`, `schema version 10`, `SUCCEEDED` | **Yes** |
| A2e: `make test-compat COMPAT_TAG=v1.2.0` | Same command | `PASS: test-compat v1.2.0 (schema minicloud_gemini_test.compat_v1_2_0_157781 at this tree's latest migration)`, `schema version 10`, `SUCCEEDED` | **Yes** |
| A3: Shape B `DispatchNextJob` (`fifo_pull`, empty-handed) | `bench-shapes` on `minicloud_gemini_test` (load `0.96–1.06`, 5 reps) | Without index: `363.335 / 368.647 / 381.121 ms`; with index: `203.189 / 208.836 / 215.367 ms` (builder: `368.622` -> `199.728 ms`) | **Yes** (within 4.6%) |
| A4: Mutants (>=5 of 9, incl. `req_arch IS NULL`) | 6 mutants in `~/mc-mut-gemini` (`M1, M2, M3, M5, M6, M9`) | 6 of 6 killed (details in Mutation Table below) | **Yes** |

---

## Section B — Attacks 1 to 12 [Decided]

### Attack 1 — Scope
- **What I did:** Ran `git diff --stat 19a01e6..f551393` and `git diff 19a01e6..f551393 -- internal/storage/postgres/assignment.go`.
- **Real output:**
  ```
   docs/agents/TASKS.md                               |   7 +
   docs/schema.md                                     |  12 +-
   internal/storage/postgres/migration_000010_test.go | 126 +++++++++++++
   .../migrations/000010_dispatch_no_req_index.sql    |  13 ++
   reports/claude/V2-3h.md                            | 210 +++++++++++++++++++++
   5 files changed, 367 insertions(+), 1 deletion(-)
  --- assignment.go diff ---
  (empty)
  ```
- **Result:** Pass. Only the migration, its tests, `docs/schema.md`, `docs/agents/TASKS.md`, and `reports/claude/V2-3h.md` changed; `assignment.go` is byte-identical; no new setting.

### Attack 2 — Migration on a populated database
- **What I did:** Built `audit_v23h_b2` at schema 9 with `1,000,000` finished + `50,000` queued (`req_memory_mb=512`) jobs, ran `./bin/migrate` while concurrently running `SELECT count(*) FROM jobs WHERE id = 'f1'` and `INSERT INTO jobs ... ('concurrent_1', ...)`, and compared `pg_class.xmin` vs `schema_migrations.xmin`.
- **Real output:**
  ```
  loaded 1,000,000 finished + 50,000 queued in 5.27s
  saw_share_lock=true
  migrate: dur=94.264ms err=<nil> out="Successfully applied 1 migration(s)."
  concurrent SELECT: dur=8.905ms count=1 err=<nil>
  concurrent INSERT: dur=75.584ms err=<nil>
  same_tx_check: idx_class.xmin=2234828 schema_migrations(10).xmin=2234828 equal=true
  ```
- **Result:** Confirmed one transaction (`xmin` equal), `ShareLock` held during build (`94.264 ms`), concurrent `INSERT` waited (`75.584 ms`) and succeeded, concurrent `SELECT` continued (`8.905 ms`). Logged as `F-V2-3h-audit-1` (Minor).

### Attack 3 — Re-run safety
- **What I did:** Ran `./bin/migrate` a second time on `audit_v23h_b2`, then created `audit_v23h_b3` at schema 9 with `idx_jobs_dispatch_no_req` pre-created by hand and ran `./bin/migrate`.
- **Real output:**
  ```
  migrate 2nd run: err=<nil> out="Database is already up to date. 0 migrations applied."
  migrate with pre-existing index: err=exit status 1 out="2026/12/07 23:55:11 ERROR migration failed err=\"failed to execute migration 000010_dispatch_no_req_index.sql: ERROR: relation \\\"idx_jobs_dispatch_no_req\\\" already exists (SQLSTATE 42P07)\""
  schema_migrations max(version) after failed migrate = 9
  ```
- **Result:** Re-run is a clean no-op. Pre-existing index fails loudly and rolls back (`max(version) = 9`), acceptable for a forward-only migrator (recorded in `F-V2-3h-audit-1`).

### Attack 4 — Planner without hints (`enable_seqscan` default)
- **What I did:** Ran `EXPLAIN (ANALYZE, BUFFERS)` (5 reps, default planner, no `enable_seqscan = off`) on `passBackfillSQL`, `claimScanBackfillSQL`, `passCandidateSQL`, and `claimScanReadSQL` at Shape C (`50`), `1,000`, `10,000`, Shape B (`50,000`), and `100,000` queued blocked jobs over `1,000,000` finished jobs.
- **Real output** (medians in ms; `uptime` load `0.96–0.98` across all batches):
  - **Shape C (`Q=50`)**:
    - Without index: `passBackfillSQL` `0.160 ms` (`Bitmap Heap Scan`), `claimScanBackfillSQL` `0.109 ms` (`Bitmap Heap Scan`), `passCandidateSQL` `0.218 ms`, `claimScanReadSQL` `0.129 ms`.
    - With index: `passBackfillSQL` `0.052 ms` (`Bitmap Heap Scan`, cost `16.87..21.06`), `claimScanBackfillSQL` `0.070 ms` (`Bitmap Heap Scan`, cost `16.87..21.05`), `passCandidateSQL` `0.276 ms`, `claimScanReadSQL` `0.233 ms`.
  - **Sweep `Q=1,000`**:
    - Without index: `passBackfillSQL` `0.321 ms` (`idx_jobs_dispatch_by_type`), `claimScanBackfillSQL` `147.201 ms` (`idx_jobs_created_at` Backward), `passCandidateSQL` `0.247 ms`, `claimScanReadSQL` `4.688 ms`.
    - With index: `passBackfillSQL` `0.026 ms` (`Index Scan using idx_jobs_dispatch_no_req`), `claimScanBackfillSQL` `0.024 ms` (`Index Scan using idx_jobs_dispatch_no_req`), `passCandidateSQL` `0.245 ms`, `claimScanReadSQL` `3.236 ms`.
  - **Sweep `Q=10,000`**:
    - Without index: `passBackfillSQL` `0.961 ms` (`idx_jobs_dispatch_by_type`), `claimScanBackfillSQL` `159.257 ms` (`idx_jobs_created_at` Backward), `passCandidateSQL` `0.289 ms`, `claimScanReadSQL` `149.765 ms`.
    - With index: `passBackfillSQL` `0.023 ms` (`Index Scan using idx_jobs_dispatch_no_req`), `claimScanBackfillSQL` `0.021 ms` (`Index Scan using idx_jobs_dispatch_no_req`), `passCandidateSQL` `0.258 ms`, `claimScanReadSQL` `142.769 ms`.
  - **Shape B (`Q=50,000`)**:
    - Without index: `passBackfillSQL` `4.786 ms` (`idx_jobs_dispatch_by_type`), `claimScanBackfillSQL` `160.143 ms` (`idx_jobs_created_at` Backward), `passCandidateSQL` `0.286 ms`, `claimScanReadSQL` `143.208 ms`.
    - With index: `passBackfillSQL` `0.038 ms` (`Index Scan using idx_jobs_dispatch_no_req`), `claimScanBackfillSQL` `0.034 ms` (`Index Scan using idx_jobs_dispatch_no_req`), `passCandidateSQL` `0.317 ms`, `claimScanReadSQL` `153.141 ms`.
  - **Sweep `Q=100,000`**:
    - Without index: `passBackfillSQL` `9.977 ms` (`idx_jobs_dispatch_by_type`), `claimScanBackfillSQL` `178.409 ms` (`idx_jobs_created_at` Backward), `passCandidateSQL` `0.261 ms`, `claimScanReadSQL` `154.404 ms`.
    - With index: `passBackfillSQL` `0.025 ms` (`Index Scan using idx_jobs_dispatch_no_req`), `claimScanBackfillSQL` `0.022 ms` (`Index Scan using idx_jobs_dispatch_no_req`), `passCandidateSQL` `0.287 ms`, `claimScanReadSQL` `143.351 ms`.
- **Result:** Pass. At `Q >= 1,000` (including Shape B), the default planner picks `Index Scan using idx_jobs_dispatch_no_req` without hints; at `Q=50` it picks a `Bitmap Heap Scan` that is still faster (`0.052/0.070 ms` vs `0.160/0.109 ms`). No worse plan chosen at any size.

### Attack 5 — Other queries must not regress (Shape B and Shape D)
- **What I did:** Measured `passCandidateSQL`, `claimScanReadSQL`, `claimScanLockSQL`, `markUnplaceableSQL`, `failUnplaceableSQL`, and `repo.SubmitJob` (zero-demand), 5 reps each, without and with `idx_jobs_dispatch_no_req`, at Shape D (`load 1.03–1.31`) and Shape B (`load 0.96–1.06`).
- **Real output** (medians in ms):
  - **Shape D** (without -> with): `passCandidateSQL` `0.101 -> 0.099`, `claimScanReadSQL` `0.071 -> 0.118`, `claimScanLockSQL` `0.023 -> 0.035`, `markUnplaceableSQL` `0.024 -> 0.053`, `failUnplaceableSQL` `0.023 -> 0.020`, `SubmitJob` `1.543 -> 1.005`.
  - **Shape B** (without -> with): `passCandidateSQL` `0.286 -> 0.317`, `claimScanReadSQL` `143.208 -> 153.141`, `claimScanLockSQL` `0.035 -> 0.034`, `markUnplaceableSQL` `0.032 -> 0.033`, `failUnplaceableSQL` `5.637 -> 5.315`, `SubmitJob` `1.208 -> 1.070`.
- **Result:** Pass. All deltas are within measurement noise (`< 0.05 ms` on Shape D, `< 7%` on Shape B `claimScanReadSQL`).

### Attack 6 — Full-lifecycle write cost (`50,000` zero-demand jobs)
- **What I did:** On a `1,000,000`-row finished table, ran `SubmitJob` + `DispatchNextJob` + `CommitAttempt` sequentially for `50,000` zero-demand jobs through `postgres.Repository`, without and with `idx_jobs_dispatch_no_req`.
- **Real output:**
  ```
  [B6 (withIdx=false)] uptime before:  00:22:13 up  4:02,  1 user,  load average: 0.99, 1.30, 1.45
  [B6 (withIdx=false)] uptime after:   00:30:55 up  4:11,  1 user,  load average: 1.99, 1.91, 1.73
  B6 withIdx=false: 50000 full lifecycles (CreateJob+DispatchNextJob+CommitAttempt) took 8m41.887s (10.438 ms/job)
  [B6 (withIdx=true)] uptime before:  00:33:05 up  4:13,  1 user,  load average: 1.39, 1.71, 1.68
  [B6 (withIdx=true)] uptime after:   00:42:35 up  4:22,  1 user,  load average: 2.08, 1.96, 1.84
  B6 withIdx=true: 50000 full lifecycles (CreateJob+DispatchNextJob+CommitAttempt) took 9m29.757s (11.395 ms/job)
  ```
- **Result:** `+47.870s` (`+9.2%`, `+0.957 ms/job`) over the full lifecycle (note `withIdx=true` started at resting load `1.39` vs `0.99`).

### Attack 7 — Index bloat
- **What I did:** Inserted `500,000` `QUEUED` zero-demand jobs, updated all to `SUCCEEDED`, ran `VACUUM jobs`, and measured `pg_relation_size('idx_jobs_dispatch_no_req')` at each step.
- **Real output:**
  ```
  pg_relation_size(idx_jobs_dispatch_no_req): queued=20267008 bytes (19.33 MiB), after_complete_before_vacuum=20267008 bytes (19.33 MiB), after_vacuum=20267008 bytes (19.33 MiB)
  ```
- **Result:** Does not shrink on disk after `VACUUM` (`19.33 MiB` unchanged; FSM marks pages reusable, `REINDEX` needed to truncate). Logged as `F-V2-3h-audit-3` (Info).

### Attack 8 — Rollback story (`DROP INDEX idx_jobs_dispatch_no_req`)
- **What I did:** Replaced `000010_dispatch_no_req_index.sql` with `SELECT 1;` in `~/mc-mut-gemini` and ran all V2-3g backfill and audit tests (`go test -v -count=1 -run 'TestBackfill_V23g_|TestAudit_V23g_' ./internal/storage/postgres/`). Also added `TestAudit_V23h_DropIndexRollbackKeepsQueriesValid`.
- **Real output:**
  ```
  ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	36.914s
  PASS=15 FAIL=0
  ```
- **Result:** Pass. All 15 V2-3g backfill/audit tests pass without the index; only speed is affected.

### Attack 9 — Compatibility (`v1.3.0`, `v1.2.0`, and current coordinator on schema 9)
- **What I did:** Ran `make test-compat COMPAT_TAG=v1.3.0` and `COMPAT_TAG=v1.2.0`, and started current `./bin/coordinator` against `audit_v23h_b9` at schema 9.
- **Real output:** `v1.3.0` and `v1.2.0` both passed (`schema version 10`, job `SUCCEEDED`). Current coordinator on schema 9:
  ```
  coordinator readyz=false
  log: {"time":"2026-12-07T23:55:11.733798563+05:30","level":"ERROR","msg":"database schema is behind required version","current":9,"required":10}
  ```
- **Result:** Backward compatibility (`v1.2.0`/`v1.3.0` on schema 10) passes. Current coordinator enforces `currentVer >= 10` without crashing (logged as `F-V2-3h-audit-2`, Minor).

### Attack 10 — Index definition & `pg_get_indexdef`
- **What I did:** Checked `pg_get_indexdef` in `TestAudit_V23h_IndexDefinitionAndPgGetIndexdef` and broke `claimScanBackfillSQL` in `~/mc-mut-gemini` by removing `AND j.req_arch IS NULL` (`M9`).
- **Real output:**
  ```
  pg_get_indexdef: CREATE INDEX idx_jobs_dispatch_no_req ON test_bdae2b2b.jobs USING btree (created_at, id) WHERE (((state)::text = ANY ((ARRAY['QUEUED'::character varying, 'RETRYING'::character varying])::text[])) AND (req_memory_mb IS NULL) AND (req_os IS NULL) AND (req_arch IS NULL))
  ```
  Removing `j.req_arch IS NULL` caused `TestMigration000010_SecondReadsUseIndex` to fail on all 3 subtests (`exit=1`).
- **Result:** Pass.

### Attack 11 — Docs
- **What I did:** Inspected `docs/schema.md` section 10, `docs/agents/TASKS.md`, and ran `git grep -nE '^(<<<<<<< |=======$|>>>>>>> )'`.
- **Real output:** `docs/schema.md` section 10 documents `idx_jobs_dispatch_no_req` and the `SHARE` lock warning (`66 ms` on `1,050,000` rows, "run it with the coordinator stopped or at a quiet moment"); `docs/agents/TASKS.md` has one `V2-3h` row and entry; `git grep` found no conflict markers.
- **Result:** Pass.

### Attack 12 — Builder honesty
- **What I did:** Compared every number in `reports/claude/V2-3h.md` against our runs on `minicloud_gemini_test`.
- **Real output:** Shape B medians match within ~5% (`368.647 -> 208.836 ms` vs builder's `368.622 -> 199.728 ms`). Shape C Go times (`57.211 -> 53.678 ms` poll; `50.453 -> 48.880 ms` pass) went in the opposite direction of the builder's (`52.963 -> 61.807 ms`), confirming the builder's own caveat that Shape C's ~9 ms delta is noise (logged as `F-V2-3h-audit-4`, Info).
- **Result:** Pass.

---

## Mutation Table (`~/mc-mut-gemini`, all 6 killed) [Decided]

| # | Mutant | Killed by | Result |
|---|---|---|---|
| M1 | Missing index (`SELECT 1;`) | `TestMigration000010_UpgradeFrom000009AddsIndex`, `SecondReadsUseIndex` (all 3) | Killed (`exit=1`) |
| M2 | Predicate drops `req_os IS NULL` | `TestMigration000010_UpgradeFrom000009AddsIndex` | Killed (`exit=1`) |
| M3 | Predicate drops `req_arch IS NULL` | `TestMigration000010_UpgradeFrom000009AddsIndex` | Killed (`exit=1`) |
| M5 | Predicate `state IN ('QUEUED')` only | `TestMigration000010_UpgradeFrom000009AddsIndex`, `SecondReadsUseIndex` (all 3) | Killed (`exit=1`) |
| M6 | Column order `(id ASC, created_at ASC)` | `TestMigration000010_UpgradeFrom000009AddsIndex`, `SecondReadsUseIndex` (`passBackfillSQL`, `claimScanBackfillSQL_fifo_pull`) | Killed (`exit=1`) |
| M9 | Query side: drop `j.req_arch IS NULL` in `claimScanBackfillSQL` | `TestMigration000010_SecondReadsUseIndex` (all 3) | Killed (`exit=1`) |

`~/mc-mut-gemini` was removed and `git worktree list` confirmed clean. `minicloud_gemini_test` has zero `audit_*` schemas left.

---

## Tests Added [Decided]

In `internal/storage/postgres/zz_audit_v23h_test.go`:
- `TestAudit_V23h_PlannerUsesIndexWithoutHints` (3 subtests: `passBackfillSQL`, `claimScanBackfillSQL_fifo_pull`, `claimScanBackfillSQL_fallback`)
- `TestAudit_V23h_IndexDefinitionAndPgGetIndexdef`
- `TestAudit_V23h_DropIndexRollbackKeepsQueriesValid`

Ran `go test -v -race -count=1 -run 'TestAudit_V23h_' ./internal/storage/postgres/`:
```
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	1.600s
```

---

## Final Gate [Decided]

Ran `make gate` on work tip `7307373`:
```
PASS 855 SKIP 234 FAIL 0
DB COVERAGE OK: 655 database skips, each in exactly one target
GATE PASSED (234 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
