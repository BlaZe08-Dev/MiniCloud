Task: C4-PART1 (V2-2b), coordinator DB path and mutex measurement harness (measurement only)
Branch: agent/claude/C4
Work tip (last commit before this report): 254e8ba
Date: 2026-12-03

# Handoff C4-PART1

Branch / last commit: `agent/claude/C4`, based on `origin/main` `b08b238`, work tip `254e8ba`. Not merged, not tagged.

Every number in this report comes from a dry run on a machine that was not idle (1-minute load 2.2 to 3.7). **Dry run, not idle, not a result.** No file was written to `docs/benchmarks/`.

## What changed (by package)

- `internal/storage/postgres/benchdb_test.go` (new, `//go:build benchdb`, package `postgres_test`): the harness, a single test called `TestBenchDB` (checked with `go test -tags benchdb -list '.*' ./internal/storage/postgres/`). **Why here:** this package's external tests can already see the test-only `postgres.StatementTracer` (`export_test.go`) and `setupTestPool` (`testhelper_test.go`), so the harness reuses both and the production API doesn't grow. **Why tagged:** without `-tags benchdb` the file isn't compiled, so `make gate`, `make test-db` and the GATE-2 coverage checker never see it (the gate below shows DB coverage OK and the same 601/144/0).
- `Makefile`: the `bench-db` target only (plus `.PHONY`), with `BENCH_DB_RUN` and `BENCH_DB_RACE_ENV` defined once.
- `docs/benchmarks/README.md`: a section with the command only. No results.
- No production source change (`git diff --stat origin/main` below).

## Harness design

- **System under test:** the real `coordinator.Service` (`coordinator.NewService`) on `postgres.NewRepository`. Each repetition gets a fresh migrated schema in `minicloud_claude_test` (via `setupTestPool`) and its own `pgxpool`, built the way `cmd/coordinator` builds it: `MaxConns`/`MinConns` from `config.LoadCoordinatorConfig()` (so `MINICLOUD_DB_MAX_CONNS` applies; default 20), the lease duration from the same config, and a ping before measuring. Background work runs as in `cmd/coordinator` `startBackground`: the reaper, the lease sweeper, and the assignment loop under round_robin. On top of that, one goroutine sends the workers' heartbeats every `HeartbeatInterval`. Service logs go to a JSON handler at Info writing to `io.Discard`, so the records are still built as in production.
- **Workers:** W goroutines, one slot each, calling `PollWork` and `CommitResult` directly (no HTTP). A claim is committed at once with exit code 0 (no-op jobs). After an empty poll a worker sleeps 200 ms, as the worker agent does (`IdlePollInterval`, `internal/worker/client.go`). That value is copied, not imported: `internal/worker` imports `internal/platform`, which `internal/storage` must not import (ADR-0022, `tests/architecture`). In my first dry run the workers polled in a tight loop. That produced 34,236 empty polls for 50 jobs in one cell and measured the harness more than the coordinator, so I changed it.
- **Queue:** `backlog` submits all N jobs before the workers start, and a canceller goroutine cancels the seeded subset while the workers drain the queue. `empty` is a closed loop: submit one job, then wait until it is claimed (or cancel it), so the queue holds at most one job.
- **Operations measured:** submit, empty poll (`ErrNoQueuedJobs`), poll with work, commit, cancel and register (`RegisterWorker`, which holds `Service.mu`). About one job in ten is cancelled (seeded PCG draw, `BENCH_DB_SEED`, default 1), and the same seed is used in every repetition.
- **Matrix:** `BENCH_DB_WORKERS` (default 1,4,8,16) × `BENCH_DB_POLICIES` (round_robin,fifo_pull) × `BENCH_DB_QUEUES` (empty,backlog), `BENCH_DB_JOBS` (default 1000) and `BENCH_DB_REPS` (default 5). Each cell prints the median and the min–max spread of every figure across its repetitions.
- **Modes:** with `BENCH_DB_OUT` unset it is a dry run (warning at load ≥ 1.0, every line labelled `[dry run, not idle, not a result]`). With `BENCH_DB_OUT=<dir>` it records one JSON file per cell (environment, cell, every run with raw latencies in µs), and it refuses to start when the 1-minute load average is ≥ 1.0. `BENCH_DB_MUTATE=skip_commit` is the guard mutation, which never records.
- **Environment record, printed at start:** commit and dirty flag (set by `make bench-db`), Go version, CPU model, logical cores, RAM, PostgreSQL `server_version`, `MINICLOUD_DB_MAX_CONNS`, load at start, mode and mutex profile fraction. The policy is part of each cell.

## How each quantity is obtained

| Quantity | How | Label |
|---|---|---|
| Statements per operation (BEGIN and COMMIT included) | Each call runs with a fresh `postgres.StatementTracer` in its context. The pool's tracer (`benchTracer`, a `pgx.QueryTracer`) forwards `TraceQueryStart` to that call's tracer, so the count is exact per call even under concurrency. Shown as min–max, with the SQL of the first call. Statement preparation (`TracePrepare`) isn't counted. | measured |
| Transaction duration | From `TraceQueryStart` of a `begin…` statement to `TraceQueryEnd` with command tag `COMMIT` or `ROLLBACK`, on the same call context. Shown as p50/p95/max over the calls that ran a transaction, plus transactions per call. | measured |
| Pool acquire wait | The same tracer implements `pgxpool.AcquireTracer`. The wait is attributed to the call in the context, and work with no call in its context counts as "background". Also the `pgxpool.Stat()` delta per run: acquires, empty acquires, empty-acquire wait, acquire duration, cancelled acquires, new connections. | measured |
| `Service.mu` wait | `runtime.SetMutexProfileFraction(1)`. A snapshot of `runtime.MutexProfile` before and after the run, diffed by the releasing frame: the first frame outside `sync.`, `internal/sync.` and `runtime.` that belongs to `internal/coordinator`. `publishPassGrace` and `passGraceInput` are excluded because they release `graceMu`, the only other Service mutex. Under `-race`, `.deferwrapN` is stripped from the frame name. Cycles are converted with the `cycles/second` value from the mutex profile header. The runtime charges a waiter's delay to the **critical section that held the lock**, so "wait released by PollWork" means time others waited while a `PollWork` held `Service.mu`, not time `PollWork` itself waited. | measured (total, and by holder) |
| `Service.mu` hold | Not measured. Option (b): the p50 latency of each `Service.mu` operation at 1 worker, printed as `DERIVED (not measured) … hold estimate`. It includes in-lock validation and logging, plus any wait behind the assignment loop or the canceller, which the measured wait at w1 shows is not zero. | **derived** |
| Latency p50/p95/p99/max, throughput | Wall time per call. Percentiles are nearest-rank, using the same formula as `cmd/mcbench` `Percentile`, copied because `cmd/mcbench` is package `main`. Throughput is jobs per second from the workers' start to the last resolved job, plus calls per second per operation. | measured |

## Hold time: options (a), (b), (c) (recommendation: Proposed)

- **(b), implemented:** no production change. The hold time is derived from the latency at concurrency 1 and labelled derived. Cost: none. Limit: it is an upper bound polluted by any wait. Even at w1 the canceller, the assignment loop and the closed-loop submitter's cancels compete for the lock, and the dry run measured 7 to 100 contentions at w1.
- **(a), build-tagged mutex type:** `type serviceMutex = sync.Mutex` in a default file, plus a `benchdb` file defining a wrapper that timestamps `Lock` and `Unlock`. The `Service.mu` field type changes to `serviceMutex`. Cost: two small files in `internal/coordinator` and a one-word change to the field; the default build compiles to the same `sync.Mutex`. Risk: it is a production source change. A tagged build of `internal/coordinator` diverges from the shipped one; `make gate` doesn't vet the tagged variant (so add `go vet -tags benchdb`). The wrapper would also need the holder's identity to split hold time by operation, for example the caller via `runtime.Caller` in `Lock`, which costs time inside the measured section. This gives true per-acquisition wait and hold.
- **(c), found: bracket the hold from the tracer, with no production change.** In every `Service.mu` operation, `Lock` is the first statement and `defer Unlock` the last (`service.go` `PollWork`, `CommitResult`, `CancelJob`, `RegisterWorker`; confirmed by code reading). The harness already sees each call's first pool acquire through its context. Recording `t_first_acquire` per call gives, for each sample, wait ≤ `t_first_acquire − t_call` and hold ≥ `t_return − t_first_acquire`. The error is the CPU work done under the lock before the first database call (argument validation, class normalisation): microseconds, and the same each time. Cost: about 10 test-only lines in `benchdb_test.go`. Risk: no production change; the bounds are slightly off for `CommitResult` and `RegisterWorker`, whose in-lock validation counts as wait. It can't see the assignment loop's hold separately, since the loop has no call context, though a context could be added in the harness only if the loop accepted one (it does not). **Not implemented**, per the task: implement (b), report (a) and (c).
- **Recommendation (Proposed):** (c) for part 2. It turns the hold figure from derived into a per-sample measured bracket at almost no cost and with no production change, and the runtime mutex profile stays as the independent wait measure. Take (a) only if part 2 shows material contention and an exact per-acquisition hold is needed for the C5 decision.

## Dry run (executed, part 1 verification)

Command: `BENCH_DB_WORKERS=1,4 BENCH_DB_REPS=1 BENCH_DB_JOBS=50 make bench-db` at `254e8ba` (`real 1m27.539s`, `make exit 0`). The `dirty` flag is true because of the owner's untracked `Claude outputs/` folder; all code was committed. **Every number below: dry run, not idle, not a result.**

Reduced `-race` stage (W=4, backlog, 50 jobs, both policies), verbatim:
```
ok:     go version go1.27.4
WARNING: 1-minute load average 2.17 >= 1.0 (dry run continues; recording would refuse)
[dry run, not idle, not a result] run round_robin/backlog/w4 rep 1: valid; drain 10965 ms, 4.6 jobs/s; Service.mu wait 595.97 ms over 128 contentions; pool empty acquires 0 (0.00 ms)
[dry run, not idle, not a result] run fifo_pull/backlog/w4 rep 1: valid; drain 265 ms, 188.4 jobs/s; Service.mu wait 859.91 ms over 101 contentions; pool empty acquires 0 (0.00 ms)
[dry run, not idle, not a result] RESULT: all runs passed the guard
--- PASS: TestBenchDB (12.04s)
```

Measured stage, run lines and derived lines, verbatim (lines cut at 400 characters):
```
WARNING: 1-minute load average 2.21 >= 1.0 (dry run continues; recording would refuse)
[dry run, not idle, not a result] environment {"commit":"254e8ba","dirty":"true","go_version":"go1.27.4","cpu":"AMD Ryzen 7 7445HS w/ Radeon 740M Graphics","cpu_logical_cores":12,"ram":"15570916 kB","postgres_version":"16.16","minicloud_db_max_conns":20,"load1_at_start":2.21,"mode":"dry_run","started_at_utc":"2026-12-03T06:01:48Z","mutex_profile_fraction":1}
[dry run, not idle, not a result] matrix workers=[1 4] policies=[round_robin fifo_pull] queues=[empty backlog] jobs=50 reps=1 seed=1 cancel=1/10
[dry run, not idle, not a result] run round_robin/empty/w1 rep 1: valid; drain 8870 ms, 5.6 jobs/s; Service.mu wait 182.44 ms over 100 contentions; pool empty acquires 0 (0.00 ms)
[dry run, not idle, not a result] run round_robin/empty/w4 rep 1: valid; drain 5393 ms, 9.3 jobs/s; Service.mu wait 400.05 ms over 142 contentions; pool empty acquires 0 (0.00 ms)
[dry run, not idle, not a result] run round_robin/backlog/w1 rep 1: valid; drain 44101 ms, 1.1 jobs/s; Service.mu wait 46.88 ms over 7 contentions; pool empty acquires 0 (0.00 ms)
[dry run, not idle, not a result] run round_robin/backlog/w4 rep 1: valid; drain 11071 ms, 4.5 jobs/s; Service.mu wait 520.84 ms over 179 contentions; pool empty acquires 0 (0.00 ms)
[dry run, not idle, not a result] run fifo_pull/empty/w1 rep 1: valid; drain 632 ms, 79.1 jobs/s; Service.mu wait 24.61 ms over 18 contentions; pool empty acquires 1 (4.84 ms)
[dry run, not idle, not a result] run fifo_pull/empty/w4 rep 1: valid; drain 445 ms, 112.3 jobs/s; Service.mu wait 209.68 ms over 64 contentions; pool empty acquires 0 (0.00 ms)
[dry run, not idle, not a result] run fifo_pull/backlog/w1 rep 1: valid; drain 189 ms, 264.5 jobs/s; Service.mu wait 17.57 ms over 7 contentions; pool empty acquires 0 (0.00 ms)
[dry run, not idle, not a result] run fifo_pull/backlog/w4 rep 1: valid; drain 199 ms, 251.6 jobs/s; Service.mu wait 630.72 ms over 97 contentions; pool empty acquires 0 (0.00 ms)
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate round_robin/empty poll_empty: p50 latency at 1 worker 1.503 ms [1.503-1.503]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate round_robin/empty poll_work: p50 latency at 1 worker 5.388 ms [5.388-5.388]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate round_robin/empty commit: p50 latency at 1 worker 2.247 ms [2.247-2.247]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate round_robin/empty cancel: p50 latency at 1 worker 4.519 ms [4.519-4.519]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate round_robin/empty register: p50 latency at 1 worker 3.514 ms [3.514-3.514]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate round_robin/backlog poll_empty: p50 latency at 1 worker 1.880 ms [1.880-1.880]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate round_robin/backlog poll_work: p50 latency at 1 worker 4.213 ms [4.213-4.213]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate round_robin/backlog commit: p50 latency at 1 worker 1.928 ms [1.928-1.928]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate round_robin/backlog cancel: p50 latency at 1 worker 2.362 ms [2.362-2.362]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate round_robin/backlog register: p50 latency at 1 worker 4.211 ms [4.211-4.211]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate fifo_pull/empty poll_empty: p50 latency at 1 worker 0.969 ms [0.969-0.969]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate fifo_pull/empty poll_work: p50 latency at 1 worker 1.945 ms [1.945-1.945]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate fifo_pull/empty commit: p50 latency at 1 worker 1.759 ms [1.759-1.759]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate fifo_pull/empty cancel: p50 latency at 1 worker 4.246 ms [4.246-4.246]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate fifo_pull/empty register: p50 latency at 1 worker 3.215 ms [3.215-3.215]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate fifo_pull/backlog poll_work: p50 latency at 1 worker 1.980 ms [1.980-1.980]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate fifo_pull/backlog commit: p50 latency at 1 worker 1.818 ms [1.818-1.818]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate fifo_pull/backlog cancel: p50 latency at 1 worker 1.545 ms [1.545-1.545]
[dry run, not idle, not a result] DERIVED (not measured) Service.mu hold estimate fifo_pull/backlog register: p50 latency at 1 worker 3.587 ms [3.587-3.587]
[dry run, not idle, not a result] RESULT: all runs passed the guard
```

One full cell (fifo_pull/backlog/w4), verbatim (the SQL lines are cut at 70 characters per statement by the harness):
```
[dry run, not idle, not a result] cell fifo_pull/backlog/w4 (1 reps; median [min-max])
[dry run, not idle, not a result]   measured throughput jobs/s 251.620 [251.620-251.620]
[dry run, not idle, not a result]   measured Service.mu wait ms 630.719 [630.719-630.719], contentions 97.000 [97.000-97.000]
[dry run, not idle, not a result]     wait released by (*Service).CancelJob               ms 24.408 [24.408-24.408]
[dry run, not idle, not a result]     wait released by (*Service).CommitResult            ms 265.835 [265.835-265.835]
[dry run, not idle, not a result]     wait released by (*Service).PollWork                ms 340.476 [340.476-340.476]
[dry run, not idle, not a result]   measured pool: acquires 196.000 [196.000-196.000], empty acquires 0.000 [0.000-0.000], empty-acquire wait ms 0.000 [0.000-0.000], background acquire wait ms 0.000 [0.000-0.000]
[dry run, not idle, not a result]   op              n                 p50 ms                 p95 ms                 p99 ms                 max ms      stmts  tx/call              tx p50 ms         acquire p95 ms
[dry run, not idle, not a result]   submit     50.000    0.956 [0.956-0.956]    1.714 [1.714-1.714]    4.352 [4.352-4.352]    4.352 [4.352-4.352]        5-5    1.000    0.940 [0.940-0.940]    0.002 [0.002-0.002]
[dry run, not idle, not a result]   poll_empty  3.000    5.735 [5.735-5.735]    7.475 [7.475-7.475]    7.475 [7.475-7.475]    7.475 [7.475-7.475]        4-4    1.000    0.321 [0.321-0.321]    0.002 [0.002-0.002]
[dry run, not idle, not a result]   poll_work  45.000    8.253 [8.253-8.253] 14.438 [14.438-14.438] 21.899 [21.899-21.899] 21.899 [21.899-21.899]      11-11    1.000    1.858 [1.858-1.858]    0.004 [0.004-0.004]
[dry run, not idle, not a result]   commit     45.000    7.799 [7.799-7.799] 12.201 [12.201-12.201] 15.425 [15.425-15.425] 15.425 [15.425-15.425]      10-10    1.000    1.837 [1.837-1.837]    0.002 [0.002-0.002]
[dry run, not idle, not a result]   cancel      5.000    9.787 [9.787-9.787] 20.549 [20.549-20.549] 20.549 [20.549-20.549] 20.549 [20.549-20.549]        5-5    1.000    1.176 [1.176-1.176]    0.002 [0.002-0.002]
[dry run, not idle, not a result]   register    4.000    0.547 [0.547-0.547]    2.469 [2.469-2.469]    2.469 [2.469-2.469]    2.469 [2.469-2.469]        1-1    0.000    0.000 [0.000-0.000]    0.001 [0.001-0.001]
[dry run, not idle, not a result]   statements of one submit call (rep 1, first call): begin | INSERT INTO jobs (id, task_type, payload, state, max_attempts, timeout... | INSERT INTO job_events (job_id, event_type, details, created_at) VALUE... | INSERT INTO job_events (job_id, event_type, details, created_at) VALUE... | commit
[dry run, not idle, not a result]   statements of one poll_empty call (rep 1, first call): SELECT status, available_slots, supported_tasks FROM worker_capacity W... | begin | SELECT id, task_type, payload, state, max_attempts, timeout_seconds, c... | rollback
[dry run, not idle, not a result]   statements of one poll_work call (rep 1, first call): SELECT status, available_slots, supported_tasks FROM worker_capacity W... | begin | SELECT id, task_type, payload, state, max_attempts, timeout_seconds, c... | SELECT total_slots, status, supported_tasks FROM workers WHERE id = $1... | SELECT COUNT(*) FROM attempts WHERE worker_id = $1 AND state IN ('PEND... | SELECT COUNT(*) FROM attempts WHERE job_id = $1 AND state IN ('PENDING... | SELECT COALESCE(MAX(attempt_no), 0) + 1 FROM attempts WHERE job_id = $... | INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_h... | UPDATE jobs SET state = 'RUNNING', current_attempt_id = $2, not_before... | INSERT INTO job_events (job_id, attempt_id, event_type, from_state, to... | commit
[dry run, not idle, not a result]   statements of one commit call (rep 1, first call): begin | SELECT id, task_type, payload, state, max_attempts, timeout_seconds, c... | SELECT state FROM attempts WHERE id = $1 AND job_id = $2 FOR UPDATE; | SELECT id, job_id, attempt_no, worker_id, lease_token_hash, state, sta... | SELECT clock_timestamp(); | UPDATE attempts SET state = $1, finished_at = $2, exit_code = $3, outp... | UPDATE jobs SET state = $1, not_before = $2, updated_at = $3 WHERE id ... | INSERT INTO results (job_id, attempt_id, exit_code, output, error, com... | INSERT INTO job_events (job_id, attempt_id, event_type, from_state, to... | commit
[dry run, not idle, not a result]   statements of one cancel call (rep 1, first call): begin | SELECT id, task_type, payload, state, max_attempts, timeout_seconds, c... | UPDATE jobs SET state = $1, updated_at = CURRENT_TIMESTAMP, not_before... | INSERT INTO job_events (job_id, attempt_id, event_type, from_state, to... | commit
[dry run, not idle, not a result]   statements of one register call (rep 1, first call): INSERT INTO workers (id, version, total_slots, status, supported_tasks...
```

One round_robin cell (round_robin/empty/w4), verbatim without the SQL lines:
```
[dry run, not idle, not a result] cell round_robin/empty/w4 (1 reps; median [min-max])
[dry run, not idle, not a result]   measured throughput jobs/s 9.272 [9.272-9.272]
[dry run, not idle, not a result]   measured Service.mu wait ms 400.049 [400.049-400.049], contentions 142.000 [142.000-142.000]
[dry run, not idle, not a result]     wait released by (*AssignmentLoop).pass             ms 121.853 [121.853-121.853]
[dry run, not idle, not a result]     wait released by (*Service).CancelJob               ms 12.851 [12.851-12.851]
[dry run, not idle, not a result]     wait released by (*Service).CommitResult            ms 64.783 [64.783-64.783]
[dry run, not idle, not a result]     wait released by (*Service).PollWork                ms 200.563 [200.563-200.563]
[dry run, not idle, not a result]   measured pool: acquires 1067.000 [1067.000-1067.000], empty acquires 0.000 [0.000-0.000], empty-acquire wait ms 0.000 [0.000-0.000], background acquire wait ms 0.214 [0.214-0.214]
[dry run, not idle, not a result]   op              n                 p50 ms                 p95 ms                 p99 ms                 max ms      stmts  tx/call              tx p50 ms         acquire p95 ms
[dry run, not idle, not a result]   submit     50.000    1.274 [1.274-1.274]    2.122 [2.122-2.122]    6.117 [6.117-6.117]    6.117 [6.117-6.117]        5-5    1.000    1.231 [1.231-1.231]    0.003 [0.003-0.003]
[dry run, not idle, not a result]   poll_empty 107.000    1.706 [1.706-1.706] 17.199 [17.199-17.199] 23.485 [23.485-23.485] 25.320 [25.320-25.320]        8-9    1.000    0.722 [0.722-0.722]    0.015 [0.015-0.015]
[dry run, not idle, not a result]   poll_work  45.000    4.811 [4.811-4.811]    7.706 [7.706-7.706] 12.910 [12.910-12.910] 12.910 [12.910-12.910]      14-15    1.000    3.804 [3.804-3.804]    0.015 [0.015-0.015]
[dry run, not idle, not a result]   commit     45.000    1.970 [1.970-1.970]    3.850 [3.850-3.850]    5.023 [5.023-5.023]    5.023 [5.023-5.023]      10-10    1.000    1.953 [1.953-1.953]    0.005 [0.005-0.005]
[dry run, not idle, not a result]   cancel      5.000    3.069 [3.069-3.069]    6.284 [6.284-6.284]    6.284 [6.284-6.284]    6.284 [6.284-6.284]        5-5    1.000    1.133 [1.133-1.133]    0.001 [0.001-0.001]
[dry run, not idle, not a result]   register    4.000    0.659 [0.659-0.659]    3.733 [3.733-3.733]    3.733 [3.733-3.733]    3.733 [3.733-3.733]        1-1    0.000    0.000 [0.000-0.000]    0.002 [0.002-0.002]
=== RUN   TestBenchDB/round_robin/backlog/w1/rep1
```

Observations (inferred, dry run): in round_robin/backlog the drain ran at about 1.1 jobs/s with 1 worker and 4.5 jobs/s with 4 workers, against 250+ jobs/s under fifo_pull. This fits the design: the assignment pass (`Interval` 1 s, `DefaultAssignmentSettings`) reserves a job only for a worker with a free slot, and a one-slot worker frees its slot only after the pass has run. I recorded this as an observation and changed nothing. It's the main driver of the part 2 duration below.

## Mutation (executed)

`BENCH_DB_MUTATE=skip_commit` makes the first claiming worker skip its commit while the harness counts the job as resolved. Through `make bench-db` at `254e8ba` (the `-race` stage fails first and make stops), verbatim:
```
    benchdb_test.go:900: INVALID RUN round_robin/backlog/w4 rep 1: poll bench_w04: no healthy workers with available capacity; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 45 jobs not terminal (SUCCEEDED or CANCELLED); guard: 1 attempts not COMPLETED; guard: 3 reservations left; guard: 45 jobs not terminal exactly once in job_events
[mutation skip_commit, not a result] run round_robin/backlog/w4 rep 1: INVALID: poll bench_w04: no healthy workers with available capacity; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 45 jobs not terminal (SUCCEEDED or CANCELLED); guard: 1 attempts not COMPLETED; guard: 3 reservations left; guard: 45 jobs not terminal exactly once in job_events; drain 222 ms, 225.0 jobs/s; Service.mu wait 125.03 ms over 14 contentions; pool empty acquires 0 (0.00 ms)
    benchdb_test.go:900: INVALID RUN fifo_pull/backlog/w4 rep 1: poll bench_w01: no healthy workers with available capacity; cancel job_62_1edae8ed7d86: context canceled; commit job_53_65e1527c7cb2 by bench_w02: context canceled; commit job_55_1663fa51c086 by bench_w04: context canceled; commit job_56_3aeb5328a787 by bench_w03: context canceled; cancel job_95_2eae61f4d28e: context canceled; cancel job_98_9f97eafbe08b: context canceled; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 48 jobs not terminal (SUCCEEDED or CANCELLED); guard: 4 attempts not COMPLETED
[mutation skip_commit, not a result] run fifo_pull/backlog/w4 rep 1: INVALID: poll bench_w01: no healthy workers with available capacity; cancel job_62_1edae8ed7d86: context canceled; commit job_53_65e1527c7cb2 by bench_w02: context canceled; commit job_55_1663fa51c086 by bench_w04: context canceled; commit job_56_3aeb5328a787 by bench_w03: context canceled; cancel job_95_2eae61f4d28e: context canceled; cancel job_98_9f97eafbe08b: context canceled; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 48 jobs not terminal (SUCCEEDED or CANCELLED); guard: 4 attempts 
[mutation skip_commit, not a result] RESULT: INVALID (2 invalid run(s))
--- FAIL: TestBenchDB (1.00s)
    --- FAIL: TestBenchDB/round_robin/backlog/w4/rep1 (0.50s)
    --- FAIL: TestBenchDB/fifo_pull/backlog/w4/rep1 (0.30s)
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	1.022s
FAIL
make: *** [Makefile:198: bench-db] Error 1
make exit 2
```
The measured (non-race) path, `go test -tags benchdb … BENCH_DB_MUTATE=skip_commit BENCH_DB_POLICIES=fifo_pull,round_robin BENCH_DB_WORKERS=1,4 BENCH_DB_REPS=1 BENCH_DB_JOBS=50`, all 8 cells, verbatim (lines cut at 400 characters):
```
[mutation skip_commit, not a result] run fifo_pull/empty/w1 rep 1: INVALID: poll bench_w01: no healthy workers with available capacity; submit: context canceled; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 1 jobs in the database, want 50; guard: 1 jobs not terminal (SUCCEEDED or CANCELLED); guard: 1 attempts not COMPLETED; guard: 1 jobs not terminal exactly on
[mutation skip_commit, not a result] run fifo_pull/empty/w4 rep 1: INVALID: poll bench_w01: no healthy workers with available capacity; submit: timeout: context already done: context canceled; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 1 jobs in the database, want 50; guard: 1 jobs not terminal (SUCCEEDED or CANCELLED); guard: 1 attempts not COMPLETED; guard:
[mutation skip_commit, not a result] run fifo_pull/backlog/w1 rep 1: INVALID: poll bench_w01: no healthy workers with available capacity; cancel job_16_2ed0b3948fb2: context canceled; cancel job_49_435bdc1e33d1: context canceled; cancel job_52_5cd0d4f084a3: context canceled; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 48 jobs not terminal (SUCCEEDED or CANCELL
[mutation skip_commit, not a result] run fifo_pull/backlog/w4 rep 1: INVALID: poll bench_w02: no healthy workers with available capacity; cancel job_99_53f05d66b4a9: context canceled; commit job_59_42562a3d0de3 by bench_w01: context canceled; commit job_60_914c9ab9a1f7 by bench_w04: context canceled; cancel job_102_7adc0fbecc9c: context canceled; commit job_57_e767293d498e by bench_w03: context ca
[mutation skip_commit, not a result] run round_robin/empty/w1 rep 1: INVALID: poll bench_w01: no healthy workers with available capacity; submit: context canceled; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 1 jobs in the database, want 50; guard: 1 jobs not terminal (SUCCEEDED or CANCELLED); guard: 1 attempts not COMPLETED; guard: 1 jobs not terminal exactly 
[mutation skip_commit, not a result] run round_robin/empty/w4 rep 1: INVALID: poll bench_w01: no healthy workers with available capacity; submit: context canceled; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 1 jobs in the database, want 50; guard: 1 jobs not terminal (SUCCEEDED or CANCELLED); guard: 1 attempts not COMPLETED; guard: 1 jobs not terminal exactly 
[mutation skip_commit, not a result] run round_robin/backlog/w1 rep 1: INVALID: poll bench_w01: no healthy workers with available capacity; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 45 jobs not terminal (SUCCEEDED or CANCELLED); guard: 1 attempts not COMPLETED; guard: 45 jobs not terminal exactly once in job_events; drain 225 ms, 222.6 jobs/s; Service.mu wai
[mutation skip_commit, not a result] run round_robin/backlog/w4 rep 1: INVALID: poll bench_w02: no healthy workers with available capacity; run ended before all jobs were resolved (worker failure or 30m0s timeout); guard: 45 jobs not terminal (SUCCEEDED or CANCELLED); guard: 1 attempts not COMPLETED; guard: 3 reservations left; guard: 45 jobs not terminal exactly once in job_events; drain 221 ms, 
[mutation skip_commit, not a result] RESULT: INVALID (8 invalid run(s))
--- FAIL: TestBenchDB (2.84s)
    --- FAIL: TestBenchDB/fifo_pull/empty/w1/rep1 (0.19s)
    --- FAIL: TestBenchDB/fifo_pull/empty/w4/rep1 (0.20s)
    --- FAIL: TestBenchDB/fifo_pull/backlog/w1/rep1 (0.25s)
    --- FAIL: TestBenchDB/fifo_pull/backlog/w4/rep1 (0.26s)
    --- FAIL: TestBenchDB/round_robin/empty/w1/rep1 (0.40s)
    --- FAIL: TestBenchDB/round_robin/empty/w4/rep1 (0.41s)
    --- FAIL: TestBenchDB/round_robin/backlog/w1/rep1 (0.47s)
    --- FAIL: TestBenchDB/round_robin/backlog/w4/rep1 (0.47s)
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	2.843s
FAIL
exit 1
```
Disclosed harness defect found by this mutation and fixed before the commit: in the first version a worker that failed (its only slot held by the uncommitted attempt) returned, while the closed-loop submitter in an `empty` cell waited for a claim that would never come. The run hung until `go test`'s 10-minute timeout (`FAIL … 600.007s`). Now a failing worker cancels the run (`r.abort`), and the run is reported invalid within seconds. In an earlier run, before that fix, the DB guard alone reported `guard: 1 jobs not terminal (SUCCEEDED or CANCELLED); guard: 1 attempts not COMPLETED; guard: 1 jobs not terminal exactly once in job_events` on both policies, so the SQL checks catch the skipped commit on their own as well.

## Correctness guard (every run)

A run is **invalid** (the test fails, `make bench-db` exits non-zero, and nothing is recorded) when any of the following holds.

From the harness: a job claimed twice, an attempt ID handed out twice, a poll error other than `ErrNoQueuedJobs`, a commit error, a cancel error other than `ErrJobAlreadyTerminal`, or a run that ended before all jobs were resolved.

From SQL after the background loops stop:
- the job count is not N;
- any job is not SUCCEEDED or CANCELLED;
- a SUCCEEDED job doesn't have exactly one attempt, COMPLETED, with a `results` row pointing at it and `current_attempt_id` equal to it;
- a CANCELLED job has an attempt;
- any attempt is not COMPLETED (nothing left RUNNING);
- any reservation is left (`assigned_worker_id`, `assigned_at` or `assignment_expires_at` not null);
- a job doesn't have exactly one terminal `job_events` row.

These are the conformance invariants that matter here (one RUNNING attempt per job, a result for the committed attempt, a cancelled assigned job never claimed, no orphaned reservation), specialised to a workload with no failures, retries or lease expiry. A cancel that lands on a running job ends SUCCEEDED, because the commit wins.

## Part 2 run plan

1. Idle machine: close other work and wait until both the 1- and 5-minute load averages are below 1.0. Run `go vet -tags benchdb ./internal/storage/postgres/` first, then wait for the load to settle again.
2. `BENCH_DB_OUT=<dir outside the repo> make bench-db`. That's the full matrix: 4 worker counts × 2 policies × 2 queues = 16 cells, 1000 jobs, 5 repetitions, seed 1, preceded by the reduced `-race` correctness stage.
3. If the owner approves (c), add it first as a test-only change; it's a decision for part 2.
4. Copy the kept JSON files into `docs/benchmarks/` and write the summary there.
- **Expected duration (inferred from this 50-job dry run, not idle):** round_robin/backlog dominates. Per repetition: w1 ≈ 1000 / 1.1 jobs/s ≈ 15 min, w4 ≈ 1000 / 4.5 ≈ 4 min, w8 and w16 assumed ≤ 4 min each. round_robin/empty: w1 ≈ 1000 / 5.6 ≈ 3 min, w4 ≈ 2 min, w8 and w16 ≤ 2 min each. All fifo_pull cells together take under 1 min. That comes to about 30–35 min per repetition, so **about 2.5–3 hours** for 5 repetitions. Each run's timeout is 30 min; the largest expected run is about 15 min. `go test -timeout 0` is set for the measured stage.

## Commands run + real output

`make gate` at `254e8ba`, tail, verbatim:
```
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 265 database skips, each in exactly one target
PASS 601 SKIP 144 FAIL 0
-- tail of .gate.log
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.034s
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 265 database skips, each in exactly one target
GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
`make test-db` and `make test-security`, release-checklist subshell form (`( export MINICLOUD_TEST_DATABASE_URL="$(grep … ~/MiniCloud-claude/.env | cut -d= -f2-)"; make test-db; make test-security )`):
```
test-db exit 2
test-security exit 0
testdb: PASS 479 SKIP 0 FAIL 1
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	65.710s
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	3.453s
FAIL	github.com/BlaZe08-Dev/MiniCloud/tests/integration	41.345s
testsec: PASS 240 SKIP 0 FAIL 0
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/faultinject	142.768s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/abuse	49.298s
```
The failure:
```
=== RUN   TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart
    postgres_wiring_test.go:677: expected exactly 50 attempts, got 51
--- FAIL: TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart (32.70s)
```
That test alone, rerun 3 times (`go test -race -count=1 -run '^TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart$' ./tests/integration/`): `ok … 3.081s`, `ok … 3.088s`, `ok … 3.021s`. Then a full `make test-db` rerun in the same subshell form:
```
test-db rerun exit 0
PASS 482 SKIP 0 FAIL 0
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	66.189s
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	3.445s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	11.549s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.258s
```
`make test-outage` was not run, as the task says. `go vet -tags benchdb ./internal/storage/postgres/` passed (no output) and `gofmt -l .` is clean (part of the gate).

`git diff --stat origin/main` at `254e8ba`:
```
 Makefile                                  |   21 +-
 docs/benchmarks/README.md                 |    9 +
 internal/storage/postgres/benchdb_test.go | 1032 +++++++++++++++++++++++++++++
 3 files changed, 1061 insertions(+), 1 deletion(-)
```
These are owned files only. This report adds `reports/claude/C4-PART1.md`.

## Tests added

`TestBenchDB` (`internal/storage/postgres/benchdb_test.go`, `benchdb` tag) is a measurement harness, not a gate test. The property its guard protects (a run that breaks the job and attempt invariants is invalid) has the mutation proof above.

## Known gaps / TODOs

- Hold time is derived only, per the task. (c) is proposed for part 2.
- `statement_timeout` and `lock_timeout`, which `cmd/coordinator` sets from `MINICLOUD_DB_QUERY_TIMEOUT`, are not set on the harness pool. They change nothing on this happy path (no wait comes near them), but the pool isn't byte-for-byte the production one.
- The workload has no failures, retries, lease expiry or renewals (`RenewLease` doesn't take `Service.mu`), and no node registration (`RegisterNode` doesn't take `Service.mu`). "Register" is `RegisterWorker`.
- The mutex profile attributes wait to the holder, not the waiter. A per-waiter split would need the block profile (not added) or (a)/(c).
- The harness and the database share the machine, as in `docs/benchmarks/README.md` point 4.
- The mutation proof lives in the harness (`BENCH_DB_MUTATE`) instead of a throwaway worktree, because the thing being mutated is the harness's own behaviour; this needs no production change.

## Open questions for the orchestrator

1. Approve (c) (test-only, recommended) or (a) (production source change) for part 2, or keep (b) only?
2. Is a 200 ms idle-poll sleep (the worker agent's behaviour) the intended workload? The alternative is a tight loop, which measures worst-case contention but mostly measures empty-poll churn (first dry run: 34,236 empty polls for 50 jobs).
3. The about 2.5–3 hour part 2 duration is driven by round_robin/backlog with 1-slot workers. Keep 1000 jobs for every cell, or allow fewer jobs for the round_robin backlog cells? This would change "fixed job count" and needs an owner decision.
4. The intermittent `TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart` failure (below): who owns the follow-up?

## Security review

- **Assumptions challenged:**
  - Could the harness touch the shared database? No: `make bench-db` resolves the URL with `tests/require-own-db.sh` (`minicloud_test` refused, `_test` suffix required), and `setupTestPool` refuses any name not ending in `_test`. Executed implicitly: all runs used `minicloud_claude_test`.
  - Could a tagged file leak into the gate? No: the gate counts are unchanged (601/144/0) and DB coverage is OK (265 skips), executed.
  - Could an invalid run be recorded? No: recording requires `invalid == 0`, and mutation mode refuses `BENCH_DB_OUT` (confirmed by code reading).
- **Attacks tried:**
  - a skipped commit (the guard catches it, executed);
  - a worker failure in a closed loop (it hung, a harness defect, fixed, executed).
- **Not tested:**
  - recording mode end to end (refused on this non-idle machine by design; the load check is confirmed by code reading only);
  - the JSON file contents (never written in part 1).
- **Finding F-1 (minor, pre-existing, not in owned files):** `TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart` (`tests/integration/postgres_wiring_test.go:677`) failed once with 51 attempts for 50 jobs, taking 32.70 s instead of about 3 s. It then passed 3 times in isolation and in a full `make test-db` rerun. **Executed** (failure and reruns). Inferred cause: under machine load (1-minute load about 3.5), one attempt's 30 s lease expired across the mid-run coordinator restart and the job was retried. That's at-least-once behaviour, against which the test's exact count of 50 is timing-sensitive. Not caused by this branch: no production code and no test it uses changed. Not fixed (not an owned file).

## Final message

C4-PART1 is done on `agent/claude/C4` (work tip `254e8ba`, based on `b08b238`). Not merged, not tagged.
- Harness: `internal/storage/postgres/benchdb_test.go` (`benchdb` tag; reuses the test-only `StatementTracer` per call through the context, no production change) and `make bench-db` (GATE-1 URL rule, a reduced `-race` stage, then the matrix). The command is documented in `docs/benchmarks/README.md`.
- Measured: statements per call, transaction duration, pool acquire wait (tracer plus `pgxpool.Stat`), `Service.mu` wait from the runtime mutex profile (attributed to the holding critical section), and nearest-rank latency and throughput. Hold time is derived (latency at 1 worker) and labelled derived.
- Dry run (executed, `BENCH_DB_WORKERS=1,4 BENCH_DB_REPS=1 BENCH_DB_JOBS=50 make bench-db`): all 8 cells plus the `-race` stage passed the guard. Dry run, not idle, not a result.
- Mutation (executed): `BENCH_DB_MUTATE=skip_commit` reports every run INVALID and `make bench-db` fails. It also exposed a harness hang, which I fixed and disclosed.
- Gates: `make gate` PASS 601 SKIP 144 FAIL 0, DB coverage OK. `make test-security` 240/0/0. `make test-db` failed once on `TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart` (51 attempts for 50), then passed in 3 isolated reruns and a full rerun (482/0/0). It's recorded as pre-existing intermittent finding F-1, not fixed.
- Hold time: (b) implemented. Proposed: (c), a test-only bracket from each call's first pool acquire, for part 2; (a), the build-tagged mutex type, only if part 2 shows material contention.
- Part 2: about 2.5–3 h on an idle machine (inferred), dominated by round_robin backlog at about 1 job/s per one-slot worker. Four open questions are in the report.