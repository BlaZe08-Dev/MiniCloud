Task: V2-OD23-audit (independent audit of benchmark scenario s5 and its results)
Branch: agent/gemini/V2-OD23-audit
Work tip (last commit before this report): 80fac23
Date: 2026-11-30

# V2-OD23 independent audit

**Verdict: merge as is.**
No OD-23 value is chosen or recommended in this report.

Audit target: `origin/agent/claude/V2-OD23` at `80fac23` (`fdb0fd6`, `31ba944`, `a5192b1`, `5a1ca9e`, `80fac23`).
Branch base: `f71b488` (`origin/main` is currently `e54a83f`, which merged `agent/gemini/DOC-SYNC-4` after `f71b488`).
Environment: `go version go1.22.2`, Linux `7.0.0-44-generic`, AMD Ryzen 7 7445HS (12 logical cores), RAM 15570912 kB, PostgreSQL 16.16, test database `minicloud_gemini_test`.

## Findings

| ID | Severity | File:line | What is wrong | Impact | Evidence | Smallest fix |
|---|---|---|---|---|---|---|
| — | none | — | No defects found in code, tests, docs, or kept results | — | executed / read | — |

## Scope, `TASKS.md`, and `dirty: true`

- **Scope** (executed `git diff --stat origin/main...HEAD`): 16 files changed — `cmd/mcbench/main.go`, `cmd/mcbench/report.go`, `cmd/mcbench/s5.go`, `cmd/mcbench/s5_test.go`, `cmd/mcbench/scenarios.go`, `docs/agents/TASKS.md`, `docs/benchmarks/README.md`, 8 new `docs/benchmarks/s5-*.{json,md}` files (no existing result changed), and `reports/claude/V2-OD23.md`.
- **`docs/agents/TASKS.md`** (read `git diff origin/main...HEAD -- docs/agents/TASKS.md`): `V2-1e` marked done (`43a1f3c`, `f71b488`), `V2-OD23` and `DOC-SYNC-4` added as active, and the Unicode format-character observation added under "Not started, not approved". Nothing else changed.
- **`dirty: true` in the 4 kept JSON files** (executed): `git -C ~/MiniCloud-claude status --porcelain` prints only `?? "Claude outputs/"`, an untracked directory that does not affect the Go build. `cmd/mcbench/env.go:85` computes `Dirty` via `cmdOut("git", "status", "--porcelain") != ""`. Using `git status --porcelain` is conservative (flags any untracked file or directory, whereas `git status --porcelain --untracked-files=no` checks tracked changes only; untracked `.go` files can affect a Go build, while non-Go folders like `Claude outputs/` do not).

## Method (`cmd/mcbench/s5.go`)

- **Database-stamped gaps** (read `cmd/mcbench/s5.go:76,140`): `NodeTrack.Observe` computes gaps from consecutive `received_at` timestamps returned by `GET /v1/nodes/{id}`.
- **Duplicate skipping** (read `cmd/mcbench/s5.go:66-68`): `if received.Equal(last.ReceivedAt) { return }` skips repeated polls of the same report; older `received_at` increments `Backwards` (`s5.go:69-72`).
- **Warm-up discard** (read `cmd/mcbench/s5.go:74,77-82`): the first report per node is marked `Discarded: true` (`warmup_discarded`), and the gap ending at the second report (`len(n.Reports) == 1`) goes to `WarmGaps`, excluded from `Gaps` and `Stats`.
- **Poll-rate limit** (read `cmd/mcbench/s5.go:19-21`): `CheckS5Flags` refuses `-poll <= 0` or `-poll > nodeInterval/10`.
- **`sample_age_ms` derivation** (read `cmd/mcbench/s5.go:74` and `internal/storage/postgres/nodes.go:168,174,193-194`): the harness derives `received.Sub(*sampled)` because the node view has no `sample_age_ms` field; `RecordNodeTelemetry` reads `clock_timestamp()` into `dbNow`, computes `sampledAt := dbNow.Add(-time.Duration(report.SampleAgeMS) * time.Millisecond)` (`nodes.go:174`), and stores `received_at = dbNow` and `sampled_at = sampledAt`.
- **Report replaced before a poll** (read `cmd/mcbench/s5.go:56-84`): if a newer report overwrites `node_telemetry` before a poll reads the previous one, the overwritten report is silently lost from `Reports` and the two adjacent gaps merge into one longer gap (~`2 * interval`). The harness surfaces this via a lower per-node `distinct reports` count than `duration / interval` and a ~2x gap in the series. In all 4 kept JSON files (executed Python check on `raw`), every node recorded exactly 150 reports (2s/300s) and 72 reports (10s/720s), matching the builder's claim.

## Recomputed numbers (nearest-rank from raw `values` in the 4 JSON files)

All values below were recomputed directly from `series[*].values` in `docs/benchmarks/s5-*.json` (executed) and match the kept `.md` tables and `reports/claude/V2-OD23.md` to 3 decimal places:

| File | Series | N | p50 (ms) | p90 (ms) | p95 (ms) | p99 (ms) | max (ms) | Per-node reports |
|---|---|---|---|---|---|---|---|---|
| `s5-2s-none-20261130-a5192b1.json` | `s5_gap_pooled` | 444 | 2004.320 | 2005.000 | 2005.158 | 2006.387 | 2006.976 | 150, 150, 150 |
| `s5-2s-none-20261130-a5192b1.json` | `s5_sample_age_pooled` | 447 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | 150, 150, 150 |
| `s5-2s-jobs-20261130-a5192b1.json` | `s5_gap_pooled` | 444 | 2003.471 | 2004.964 | 2005.257 | 2006.054 | 2006.854 | 150, 150, 150 |
| `s5-2s-jobs-20261130-a5192b1.json` | `s5_sample_age_pooled` | 447 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | 150, 150, 150 |
| `s5-10s-none-20261130-a5192b1.json` | `s5_gap_pooled` | 210 | 10003.101 | 10004.893 | 10005.008 | 10005.834 | 10007.135 | 72, 72, 72 |
| `s5-10s-none-20261130-a5192b1.json` | `s5_sample_age_pooled` | 213 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | 72, 72, 72 |
| `s5-10s-jobs-20261130-a5192b1.json` | `s5_gap_pooled` | 210 | 10002.943 | 10004.648 | 10004.866 | 10005.053 | 10005.731 | 72, 72, 72 |
| `s5-10s-jobs-20261130-a5192b1.json` | `s5_sample_age_pooled` | 213 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | 72, 72, 72 |

## Gates and unit tests (executed on `go1.22.2` at `80fac23`)

- `make gate`: `PASS 582 SKIP 136 FAIL 0` (`GATE PASSED`).
- `make test-db` (`minicloud_gemini_test`): `PASS 212 SKIP 0 FAIL 0`.
- `make test-security`: `PASS 84 SKIP 0 FAIL 0`.
- `go test -race -count=10 ./cmd/mcbench/`: `ok github.com/BlaZe08-Dev/Minicloud/cmd/mcbench 1.279s`.

## Mutation tests (executed in throwaway worktree `~/mc-mut-gemini-od23`, removed afterwards)

| Mutant | Change in `cmd/mcbench/s5.go` | Test command | Result |
|---|---|---|---|
| 1 (builder's) | Remove duplicate-`received_at` check (`s5.go:66-68`) | `go test -v ./cmd/mcbench/ -run 'TestNodeTrack_GapsDuplicatesAndWarmup'` | Killed (`s5_test.go:24: no=1 back=1 reports=6`) |
| 2 | Remove warm-up gap split (`s5.go:77-81`, append all gaps to `n.Gaps`) | `go test -v ./cmd/mcbench/ -run 'TestNodeTrack_GapsDuplicatesAndWarmup\|TestS5Series_PooledAndPerNode'` | Killed (`s5_test.go:27,30,48`) |
| 3 | Remove `-poll > nodeInterval/10` check (`s5.go:19`) | `go test -v ./cmd/mcbench/ -run 'TestCheckS5Flags'` | Killed (`s5_test.go:76: poll above interval/10: err=<nil>`) |

Restore check after `git checkout`: `ok github.com/BlaZe08-Dev/Minicloud/cmd/mcbench 0.012s`.

## Reproduction and saturation runs (executed, not kept)

**Indexer note:** `tracker-miner-fs-3.service` (`tracker-miner-f` ~75% CPU, `tracker-extract` ~46% CPU) kept 1-minute load at `3.59`. With owner approval, `systemctl --user stop tracker-miner-fs-3.service` was run before the reproduction run and `systemctl --user start tracker-miner-fs-3.service` was run after both runs completed (verified `active`). `minicloud_gemini_test` was migrated with `MINICLOUD_DATABASE_URL="$MINICLOUD_TEST_DATABASE_URL" ./bin/migrate up` (7 migrations).

Both runs used `make bench SCENARIO=s5 BENCH_ALLOWED_DB=minicloud_gemini_test` at commit `80fac23` (`dirty=false`), `go1.22.2`, 3 workers, `-node-interval 2s -poll 200ms -duration 300s -load none`, output under `/tmp/audit-s5-repro` and `/tmp/audit-s5-sat` (outside the repo):

| Run | Extra flags / load | Load before (1/5/15) | Load after (1/5/15) | N | p50 (ms) | p90 (ms) | p99 (ms) | max (ms) | Missed reports |
|---|---|---|---|---|---|---|---|---|---|
| Kept baseline (`a5192b1`) | `-load none` | 0.16/0.98/1.51 | — | 444 | 2004.320 | 2005.000 | 2006.387 | 2006.976 | 0 (150/node) |
| Reproduction (`80fac23`) | `-load none` | 1.00/1.66/1.61 | 1.12/1.26/1.44 | 444 | 2004.009 | 2004.753 | 2005.166 | 2006.457 | 0 (150/node) |
| Saturation (`80fac23`) | `-max-load 100` + 12x `yes > /dev/null` | 2.14/1.46/1.50 | 13.06/9.01/4.80 | 444 | 2004.878 | 2008.411 | 2011.492 | 2013.151 | 0 (150/node) |

- Idle check bypass for saturation only: passed `-max-load 100` in `BENCH_ARGS` (all 12 `yes` processes were killed immediately after the run via `trap` and verified absent).
- Under 12-core CPU saturation, pooled `s5_gap_pooled` stretched by ~0.9 ms at p50, ~3.7 ms at p90, ~6.3 ms at p99, and ~6.7 ms at max vs the idle reproduction, with 0 missed reports, 0 failed reads, longest poll spacing 203 ms (vs 201 ms idle), and `s5_sample_age_pooled` = 0.000 ms across all 447 samples.

## What the data cannot support (limits before setting OD-23)

1. **Network latency, jitter, and packet loss:** all HTTP traffic ran over `127.0.0.1` loopback.
2. **Multiple machines:** coordinator, PostgreSQL, 3 workers, and the harness shared one 12-core host.
3. **Restarts, reconnects, and error storms:** no worker or coordinator restarts, no `409`/`429` bursts.
4. **Clock skew:** gaps and `sample_age_ms` used the single local database clock only; `sample_age_ms` was `0` in every report.
5. **Real CPU/memory/I/O-heavy MiniCloud jobs:** the `jobs` runs used 1000 ms `sleep` jobs; the saturation run used external CPU-only `yes` loops without disk or database contention.
6. **Hardware re-registration interval:** not exercised without node restarts or hardware changes.
7. **Run-to-run variance:** one run per kept condition.
