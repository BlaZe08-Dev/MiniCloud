# MiniCloud benchmarks (V2-2, ADR-0021)

`cmd/mcbench` measures MiniCloud over its real HTTP API on 127.0.0.1. Nothing here is a performance claim: a result is a baseline of **this machine and these settings** and nothing more. It is the input the owner uses to decide OD-22 (the value of N for the proposed V2-3 placement score) and to weigh SEC-036 and SEC-037 with data.

## How to run
1. `make db-up`, then migrate your own database with the migrator (`MINICLOUD_DATABASE_URL=<own url> go run ./cmd/migrate`). `mcbench` never runs migrations; on an unmigrated database the coordinator refuses to start and `mcbench` says so.
2. Close other work. `mcbench` aborts when the 1-minute load average exceeds `-max-load` (default 1.0). Do not raise it for a result you intend to keep; an override is recorded and marks the result `idle_check: overridden`.
3. `make bench SCENARIO=s1 BENCH_OUT=docs/benchmarks` (scenarios `s1` to `s6` and `load`). Extra flags go in `BENCH_ARGS`, for example `BENCH_ARGS="-policy fifo_pull -workers 3 -slots 2"`. `make bench` reads `MINICLOUD_TEST_DATABASE_URL` from `.env` and allows only `BENCH_ALLOWED_DB` (default `minicloud_claude_test`) on `127.0.0.1:5433`; `minicloud_test` is always refused. Write results to a directory outside the repository first, so the recorded `dirty` flag stays false, then copy kept files here.
4. The coordinator, PostgreSQL, the workers and `mcbench` all run on the same machine and compete for CPU and memory. Results are noisy and are not comparable across machines. `cpu_cores` in the record means logical cores (the i3-7020U has 2 physical cores and 4 threads).
5. The idle check reads only the 1-minute load average. Also wait until the 5-minute average is below 1.0 before you start.
6. `make bench` builds the binaries first, and compiling raises the load, so the idle check may refuse. Run `make build` first, wait for the load to settle, then run `make bench`.
7. The database URL may carry only the `sslmode` query key, and `sslmode=disable` must be spelled in lower case; the guard refuses every other key and any URL that pgx would resolve to another host, port or database.
8. Benchmarks are not part of `go test` or any gate. Keep a result in this directory only with a "kept by orchestrator decision" line in `docs/agents/handoffs/V2-2.md`.

## Scenarios
- **s1 throughput:** M jobs (`-m`), W workers (`-workers`), S slots (`-slots`), policy (`-policy`); wall time, jobs per second, max concurrent attempts (a lower bound from sampling).
- **s2 claim cost:** latency of `PollWork` (idle 204 and claiming 200) and of job submission, client-observed, with a probe worker registered over HTTP and no other worker running. Placeholder sample size `-polls 200`, `-claims 200`.
- **s3 worker speed:** `sha256_loop` with fixed `-iterations`, `-n` repeats per worker (placeholder default 5, not the V2-3 value). Duration is attempt `finished_at` minus `started_at` on one coordinator clock: claim to commit, includes result delivery.
- **s4 burst:** B jobs (`-b`) submitted at once into an idle cluster; time to first claim (earliest attempt `started_at` minus the first submit) and time to drain.
- **s5 telemetry freshness (V2-OD23):** each worker reports its node (own state directory). The required `-node-interval` (no default) sets `MINICLOUD_NODE_TELEMETRY_INTERVAL` on the coordinator, which assigns it to every node; until NODE-HARDEN (`35a1439`) it was set in each worker's environment. The result files below were recorded before that change and are unchanged; the interval each worker used is the same either way. The harness reads `GET /v1/nodes/{id}` every `-poll` (at most `-node-interval`/10, otherwise refused) for `-duration`, and records each distinct `received_at`, the gap between consecutive ones, `sample_age_ms` (derived as `received_at` minus `sampled_at`, both database-stamped) and the polls that saw no telemetry. The first report per node and the gap ending at the second are discarded as warm-up. `-load jobs` keeps the workers busy with `sleep` jobs (`-sleep-ms`, at most `-load-rate` per second, at most 2 x workers x slots unfinished). It measures only; it proposes no TTL, default or bound (OD-23 belongs to the owner).
- **s6 flip-flop (V2-3e, ADR-0023 Section 11):** measures whether memory admission flip-flops, as input for the owner's smoothing decision (OD-22, OV-13); it decides nothing. The coordinator under test is the real binary, started with `MINICLOUD_RESOURCE_MEMORY_STRATEGY=dynamic`, the two reserve settings and `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` (only for `s6`). `mcbench` plays `-nodes` nodes and one worker per node over HTTP: it registers each node with `-node-mem-mb`, posts scripted `memory_available_bytes` at the interval the coordinator assigns (`-node-interval`, required, 1s to 5m), and runs a poll, check, decline or hold-and-report loop per worker that calls `domain.WorkerMemoryCheck` on a scripted live value. Scripts (`-script 1..5|all`, each `-script-duration` long, noise seeded by `-seed`): 1 quiet, 2 noise below the reserve, 3 noise at the edge (`-edge-amp-mb`), 4 a one-interval step below the threshold, 5 telemetry stops while the live value falls. Then, with `-never-fit` above 0, an unplaceable run (never-fitting jobs at the head of the type, `-unplaceable-timeout`). Demand jobs (`-job-mb`, held `-job-ms`) and zero-demand control jobs are submitted at `-submit-rate` each. It records verdict flips per node per minute for `-ref-mb` (the harness's computation with the domain functions, not the coordinator's internal verdict), placement switches (raw, and those that coincide with a change of the eligible set), declines by reason, cap failures, time to placement (demand and control), the balance spread and the OV-13 signals; cool-down hits and the coordinator's internal costs are reported as not measured. `-real` instead runs real workers with node reporting on and `sha256_loop` jobs (no scripts, no signals). `-dry-run` marks a run "dry run" and is refused under `docs/benchmarks/`. Every default is a placeholder, not measured. Example: `make bench SCENARIO=s6 BENCH_OUT=<dir outside the repository> BENCH_ARGS="-node-interval 2s"`. See [s6 results](#s6-results) below.

- **load (LOAD-1, R-16):** how many workers one coordinator serves on this machine. `mcbench` runs `-load-workers` real worker agents (`internal/worker`, defaults: 4 slots, heartbeat 2 s) in its own process, each with its own connections, against a coordinator process and a fresh private schema per cell (`mcload_*`, dropped afterwards; no migration needed first). Loads (`-load-kinds`): `idle`, `rate1`, `rate5` (jobs per second, for `-load-window`), `burst` (`-load-burst` jobs wait before the first worker starts). Jobs are `echo`, so workers do no work. Afterwards `idle` and `rate5` run with mTLS (`-load-tls`), where every worker is an enrolled node.
  - *Lock (M1):* the coordinator is built from the working directory with a build overlay that replaces the type of `Service.mu` by a mutex with counters (`cmd/mcbench/lockstat_overlay.txt`); no repository file changes. `lock_held_share` is measured in the lock; `lock_db_share` is the older method (c), the database calls made under the lock.
  - *M2* is `attempts.started_at` minus `jobs.created_at`; *M3* is from "work done" to "result accepted" in the worker, retries included; *M4* is attempts `LOST` or `TIMED_OUT`; *M5* is the processor use of this database's connections and of the shared PostgreSQL processes. The owner's coordinator, worker and database connections are recorded separately (`owner_minicloud`, `pg_other_db`).
  - *Void:* the simulation takes more than half of the processor, other programs more than 10% (placeholder), the laptop is on battery or slept, or the harness missed results. *Broken:* workers not registered in 60 s, living workers counted as dead, lost attempts, unfinished or refused jobs. A load that broke in most repetitions is not run with more workers.
  - Each cell is appended to `load-cells-*.jsonl` in `-out` at once; the same command goes on after an interruption. `-load-plan` prints the expected time and exits. `-load-limits` records only what a user meets with the default limits (shipped `bin/coordinator`; it also listens on the address of `docker0`, with mTLS, because loopback is exempt from the connection limits).
  - Run it from the repository root with the database URL in the environment: `make build && go build -o bin/mcbench ./cmd/mcbench`, then `flock ~/.minicloud-heavy.lock systemd-inhibit --what=sleep:idle:handle-lid-switch bin/mcbench -scenario load -allowed-db minicloud_claude_test -out <dir outside the repository>`.

## Coordinator DB path and mutex measurement (C4, V2-2b)
`make bench-db` runs the measurement-only harness in `internal/storage/postgres/benchdb_test.go` (build tag `benchdb`, so `make gate` and `make test-db` never compile it). It drives the real `coordinator.Service` on the PostgreSQL repository from goroutine workers (no HTTP) and reports, per operation (submit, empty poll, poll with work, commit, cancel, register), statements, transaction duration, pool acquire wait, latency percentiles and throughput, plus the measured `Service.mu` wait from the runtime mutex profile. `Service.mu` hold time is not measured; the harness prints a derived estimate (latency at one worker), labelled as derived. The database URL follows the `make test-db` rule (`minicloud_test` refused). It first runs one reduced configuration under `-race` as a correctness check, then the matrix; every run is checked against the job and attempt invariants, and a failed check makes the run invalid and the target fail.

- Dry run (nothing written, numbers are not results): `BENCH_DB_WORKERS=1,4 BENCH_DB_REPS=1 BENCH_DB_JOBS=50 make bench-db`
- Full matrix, recorded (refused at a 1-minute load average of 1.0 or more): `BENCH_DB_OUT=<dir outside the repository> make bench-db`
- Other parameters: `BENCH_DB_POLICIES`, `BENCH_DB_QUEUES`, `BENCH_DB_SEED` (see the file header).

No C4 result is recorded here yet.

## How to read a result
Each run writes `<scenario>-<UTC date>-<short commit>.json` and `.md` (since `BENCH-FIX-2` PR #105 `64a11cf`, `s6 -real` writes `s6-real-<UTC date>-<short commit>.json` and `.md`, simulated `s6` stays `s6-<UTC date>-<short commit>`, `s1` to `s5` are unchanged, and a run refuses to overwrite an existing result file). The JSON holds the command, parameters, the environment record, every warm-up value (labelled `warmup_discarded` and excluded from statistics), every recorded value and the statistics. Percentiles are nearest-rank; for N below 20 the p95 equals the maximum and the table says so. A series with N=0 shows `n/a` in the table and its JSON `stats` object holds only `"n": 0`. Nothing is trimmed and no mean is reported. A result whose environment record is incomplete is refused (`invalid`) and no file is written.

## Kept results
The files in this directory come from real runs on the machine described in each file's environment record (commit `deaa293`, one run per scenario; S2 was re-run at commit `d07c59e` in fix round 1). They are not examples.

S5 was run once per row at commit `a5192b1`, with `-workers 3 -slots 1 -sleep-ms 1000 -load-rate 4` and the policy default (`round_robin`):

| file prefix | `-node-interval` | `-poll` | `-duration` | `-load` |
|---|---|---|---|---|
| `s5-2s-none-20261130-a5192b1` | 2s | 200ms | 300s | none |
| `s5-2s-jobs-20261130-a5192b1` | 2s | 200ms | 300s | jobs |
| `s5-10s-none-20261130-a5192b1` | 10s | 1s | 720s | none |
| `s5-10s-jobs-20261130-a5192b1` | 10s | 1s | 720s | jobs |

Each has a `.json` and a `.md`. The intervals are measurement points, not proposals. The `dirty` flag is true in these files because an untracked folder of the owner (`Claude outputs/`) was in the worktree; all code was committed.

### s6 results
All kept `s6` files are single runs on one machine (owner runs on `main`, clean worktree, Ryzen 7 7445HS, 12 logical cores, PostgreSQL 16.16):

| Files | Commit | Date | What it is |
|---|---|---|---|
| `s6-sim-20261206-cb13a81.json`, `.md` | `cb13a81` | 2026-12-06 | Simulated before `V2-3g` (hand-renamed from `s6-20261206-cb13a81.*` after the `-real` run overwrote the first simulated run; console output of the first run is not kept) |
| `s6-real-20261206-cb13a81.json`, `.md` | `cb13a81` | 2026-12-06 | `-real` run before `V2-3g` (`BENCH-FIX-2` PR #105 `64a11cf` later added `s6-real-` naming and overwrite refusal) |
| `s6-sim-20261206-62ef868.json`, `.md` | `62ef868` | 2026-12-06 | Simulated after `V2-3g` (hand-renamed from `s6-20261206-62ef868.*` to sit next to `s6-sim-20261206-cb13a81.*`; `-real` was not repeated) |

Settings (simulated runs): 3 nodes, 1 simulated worker per node (12 slots each), node memory 4096 MiB, reserve 410 MiB (usable 3686 MiB), job 512 MiB held 2 s, submit 2 demand + 2 control jobs/s, 120 s per script, `-node-interval 2s`, seed 1. Before-fix (`cb13a81`) load before `0.65/0.61/0.78`; after-fix (`62ef868`) load before `0.52/0.32/0.30`, after `0.74/0.78/0.66`, idle check passed (`max-load 1.00`). Thresholds are placeholders, not a performance claim.

| Item | Before (`cb13a81`, kept) | After (`62ef868`, kept) |
|---|---|---|
| Scripts 1 and 2 | 0 flips, 0 declines, 0 failed; switches all rotation | 0 flips, 0 declines, 0 failed |
| Script 3 control | N=176, p50 7891.9 ms, p95 41225.1 ms (60 never placed) | N=236, p50 107.9 ms, p95 229.6 ms, p99 326.5 ms, max 358.5 ms (all placed) |
| Script 5 control | N=184, p50 30.0 ms, p95 37904.8 ms (52 never placed) | N=236, p50 38.9 ms, p95 153.6 ms, p99 207.6 ms, max 223.2 ms (all placed) |
| Script 3 demand | N=109, p50 43625.4 ms, p95 63122.2 ms; 21 `FAILED`, 173 cancelled | N=106, p50 42841.4 ms, p95 64956.9 ms; 26 `FAILED`, 107 cancelled |
| Script 5 demand | N=128, p95 33.5 ms; 14 `FAILED`, 163 cancelled | N=128, p95 31.5 ms; 15 `FAILED`, 100 cancelled |
| Script 3 declines & flips | 13 of 123 (10.6%); flips 40, 33, 42 | 5 of 115 (4.3%); flips 41, 35, 42 |
| Script 4 (one-interval dip) | 4 of 240 declines; flips 4, 2, 2; 0 `FAILED` | 4 of 240 declines; flips 4, 2, 2 |
| Script 5 declines | 18 of 139 (all while sample fresh) | 18 of 139 (all while sample fresh) |
| Unplaceable run | 5 never-fit failed at 60.9 s; 0 claimed; normal jobs median 22.7 ms | 5 never-fit failed at ~61.3 s; 0 claimed; normal demand jobs p95 30.8 ms |
| OV-13 verdict | `"smoothing is a candidate"` | `"smoothing not needed by these signals"` |
| `-real` run | 480 jobs, 0 declined, 0 failed, 0 cancelled; p50 ~110 ms (demand) / 118 ms (control), p95 ~206 / 209 ms | Not repeated |

OD-22 decision stands: no smoothing now (thresholds are placeholders; the drop from 13/123 to 5/115 is from the code change, cause uninvestigated, and 4.3% is close to the 5% line). Still open and out of scope for `V2-3g`: script 3 demand jobs wait long and 26 end `FAILED not_admitted` (script design and the 1-minute benchmark limit; production default is 1 hour).

Not measured (not exposed by the API): cool-down hits, the three coordinator cost series, decline reasons in `-real`. Known notes (`[Proposed]`, unproven):
- `get node: HTTP 404` startup case in `s6 -real` (`F-BENCH-FIX-2-audit-2`: safe, cleans up, writes nothing; cause unproven — Gemini suspects a Ctrl-C before node registration, or a normal startup race).
- 16 `HTTP 503 NO_WORKERS_AVAILABLE` poll errors seen once in script 5 of run 1 (0 in run 2 and 0 in the after-fix run; cause unproven).
