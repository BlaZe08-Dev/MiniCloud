# MiniCloud benchmarks (V2-2, ADR-0021)

`cmd/mcbench` measures MiniCloud over its real HTTP API on 127.0.0.1. Nothing here is a performance claim: a result is a baseline of **this machine and these settings** and nothing more. It is the input the owner uses to decide OD-22 (the value of N for the proposed V2-3 placement score) and to weigh SEC-036 and SEC-037 with data.

## How to run
1. `make db-up`, then migrate your own database with the migrator (`MINICLOUD_DATABASE_URL=<own url> go run ./cmd/migrate`). `mcbench` never runs migrations; on an unmigrated database the coordinator refuses to start and `mcbench` says so.
2. Close other work. `mcbench` aborts when the 1-minute load average exceeds `-max-load` (default 1.0). Do not raise it for a result you intend to keep; an override is recorded and marks the result `idle_check: overridden`.
3. `make bench SCENARIO=s1 BENCH_OUT=docs/benchmarks` (scenarios `s1` to `s6`). Extra flags go in `BENCH_ARGS`, for example `BENCH_ARGS="-policy fifo_pull -workers 3 -slots 2"`. `make bench` reads `MINICLOUD_TEST_DATABASE_URL` from `.env` and allows only `BENCH_ALLOWED_DB` (default `minicloud_claude_test`) on `127.0.0.1:5433`; `minicloud_test` is always refused. Write results to a directory outside the repository first, so the recorded `dirty` flag stays false, then copy kept files here.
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

## Coordinator DB path and mutex measurement (C4, V2-2b)
`make bench-db` runs the measurement-only harness in `internal/storage/postgres/benchdb_test.go` (build tag `benchdb`, so `make gate` and `make test-db` never compile it). It drives the real `coordinator.Service` on the PostgreSQL repository from goroutine workers (no HTTP) and reports, per operation (submit, empty poll, poll with work, commit, cancel, register), statements, transaction duration, pool acquire wait, latency percentiles and throughput, plus the measured `Service.mu` wait from the runtime mutex profile. `Service.mu` hold time is not measured; the harness prints a derived estimate (latency at one worker), labelled as derived. The database URL follows the `make test-db` rule (`minicloud_test` refused). It first runs one reduced configuration under `-race` as a correctness check, then the matrix; every run is checked against the job and attempt invariants, and a failed check makes the run invalid and the target fail.

- Dry run (nothing written, numbers are not results): `BENCH_DB_WORKERS=1,4 BENCH_DB_REPS=1 BENCH_DB_JOBS=50 make bench-db`
- Full matrix, recorded (refused at a 1-minute load average of 1.0 or more): `BENCH_DB_OUT=<dir outside the repository> make bench-db`
- Other parameters: `BENCH_DB_POLICIES`, `BENCH_DB_QUEUES`, `BENCH_DB_SEED` (see the file header).

No C4 result is recorded here yet.

## How to read a result
Each run writes `<scenario>-<UTC date>-<short commit>.json` and `.md`. The JSON holds the command, parameters, the environment record, every warm-up value (labelled `warmup_discarded` and excluded from statistics), every recorded value and the statistics. Percentiles are nearest-rank; for N below 20 the p95 equals the maximum and the table says so. A series with N=0 shows `n/a` in the table and its JSON `stats` object holds only `"n": 0`. Nothing is trimmed and no mean is reported. A result whose environment record is incomplete is refused (`invalid`) and no file is written.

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
Two result sets are kept from owner runs on `main` at `cb13a81` (clean worktree, Ryzen 7 7445HS, 12 logical cores, PostgreSQL 16.16):
- `s6-sim-20261206-cb13a81.json` and `.md` (simulated run, started 14:02 IST)
- `s6-real-20261206-cb13a81.json` and `.md` (`-real` run)

`mcbench` wrote both runs as `s6-20261206-cb13a81.*`, so the `-real` run overwrote the first simulated run's files (its console output is the only record and is not kept) and the kept simulated run was renamed to `s6-sim-20261206-cb13a81.*`; `BENCH-FIX-2` (planned) will prevent filename collisions.

Settings (simulated run): 3 nodes, 1 simulated worker per node (12 slots each), node memory 4096 MiB, reserve 410 MiB (usable 3686 MiB), job 512 MiB held 2 s, submit 2 demand + 2 control jobs/s, 120 s per script, `-node-interval 2s`, seed 1, load before 0.65/0.61/0.78. Thresholds are placeholders, not a performance claim.

| Item | Result |
|---|---|
| Scripts 1 and 2 (quiet, noise below reserve) | 0 verdict flips, 0 declines, 0 failed jobs; placement switches are all rotation |
| Script 3 (noise at the edge) | Verdict flips per node 40/33/42 over 130 s; 13 declines of 123 claims (10.6%, above placeholder 5%); 0 cap failures; 21 jobs `FAILED`; 173 cancelled |
| Script 4 (one-interval dip) | 4/2/2 flips; 4 declines of 240 claims; 0 `FAILED` |
| Script 5 (telemetry stops) | 18 declines of 139 claims (all while sample still fresh); 14 `FAILED`; 163 cancelled |
| Unplaceable run | 5 never-fit jobs marked at submit, `FAILED` after 60.9 s; none claimed; normal jobs behind them placed in 22.7 ms median |
| Time to placement (scripts 1, 2, 4) | About 20 to 23 ms median, p95 30 to 38 ms |
| OV-13 verdict | `"smoothing is a candidate"` (only because script 3 declines exceed placeholder 5%) |
| `-real` run | 480 jobs, 0 declined, 0 failed, 0 cancelled; placement p50 ~110 ms (demand) and 118 ms (control), p95 ~206 and 209 ms; no memory pressure on that machine |

Not measured (not exposed by the API): cool-down hits, the three coordinator cost series, decline reasons in `-real`. 16 `HTTP 503 NO_WORKERS_AVAILABLE` poll errors were seen once in script 5 of the first simulated run (0 in the second kept run; cause unproven). OD-22 decision (2026-12-06): no smoothing now; investigate and fix the head-of-line stall (`V2-3g`, planned) first.
