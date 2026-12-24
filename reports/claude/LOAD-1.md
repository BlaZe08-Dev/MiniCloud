Task: LOAD-1 (part 1: the tool; part 2: the measurement)
Branch: agent/claude/LOAD-1
Work tip (last commit before this report): 5b2886b
Date: 2026-12-24

# Handoff LOAD-1, part 1

**The tool is ready. Nothing in this report is a result:** every number comes from a dry run on a machine that was not idle.

## What changed (by package)

- `cmd/mcbench`: new scenario `load` (`load.go` matrix, limits and table; `loadcell.go` one cell; `loadproc.go` processor time, `/metrics`, lock counters; `loadlimits.go` the default limits; `lockstat_overlay.txt` the lock counter; `load_test.go`). `main.go` only hands over to it.
- `docs/benchmarks/README.md`, `docs/agents/TASKS.md`.
- No product code, no migration, no new dependency (`git diff --stat origin/main` lists only `cmd/mcbench` and `docs`).

## Design decisions and deviations from the plan

1. **The simulated workers are the real worker agent** (`internal/worker`), many in one process, each with its own connections. So polling, backoff, heartbeat and result delivery are the shipped code, not a copy.
2. **M1 is measured in the lock, not with method (c).** The coordinator is built with a Go build overlay that gives `Service.mu` a counting type; the repository is not changed. Reason: method (c) sees only database calls. In the control it did not notice the longer lock at all (below). Both values are recorded. The overlay also gives the waiting time directly, so the Go mutex profile is not used.
3. **The measured coordinator is therefore not byte for byte the shipped one.** The difference is two clock reads per lock.
4. **No setting has to be raised for the loopback cells:** loopback is exempt from the connection limits, and 500 jobs are below the open-job limits. The default limits are recorded by a separate step (`-load-limits`) on the address of `docker0`, which other computers cannot reach.
5. "Living workers counted as dead", refused jobs and unfinished jobs also make a cell broken; other programs above 10% of the processor make it void. The 10% is a placeholder, not from the plan.

## Dry run (executed; not a result: machine not idle, 10 s cells, 1 repetition)

```
| load | workers | mTLS | valid/cells | M1 lock held | of it database | lock wait avg ms | polls/s | M2 start p95 ms | M3 result p95 ms | M4 lost | M5 PostgreSQL cores | coordinator cores | jobs/s | simulation | result |
| idle | 2 | false | 1/1 | 4.1% | 4.1% | 0.13 | 10 | - | - | 0 | 0.02 | 0.02 | - | 0% | good |
| idle | 10 | false | 1/1 | 10.8% | 10.8% | 1.22 | 49 | - | - | 0 | 0.06 | 0.05 | - | 0% | good |
| rate1 | 2 | false | 1/1 | 5.7% | 5.8% | 0.51 | 13 | 189 | 9 | 0 | 0.04 | 0.02 | - | 0% | good |
| rate1 | 10 | false | 1/1 | 13.8% | 13.8% | 1.11 | 52 | 201 | 9 | 0 | 0.08 | 0.06 | - | 0% | good |
| rate5 | 2 | false | 1/1 | 13.2% | 13.4% | 0.61 | 23 | 210 | 12 | 0 | 0.09 | 0.05 | - | 0% | good |
| rate5 | 10 | false | 1/1 | 21.8% | 22.0% | 0.89 | 66 | 186 | 11 | 0 | 0.14 | 0.09 | - | 0% | good |
| burst | 2 | false | 1/1 | 84.1% | 83.8% | 17.42 | 79 | 6257 | 32 | 0 | 0.53 | 0.24 | 93 | 1% | good |
| burst | 10 | false | 1/1 | 85.8% | 85.2% | 76.50 | 98 | 5415 | 116 | 0 | 0.53 | 0.26 | 106 | 1% | good |
| idle | 10 | true | 1/1 | 10.7% | 10.7% | 0.71 | 49 | - | - | 0 | 0.09 | 0.06 | - | 0% | good |
| rate5 | 10 | true | 1/1 | 20.1% | 20.2% | 0.80 | 66 | 178 | 12 | 0 | 0.16 | 0.11 | - | 0% | good |
```

## Control (executed): 10 ms sleep under the lock in `PollWork`, throwaway worktree, idle

| Workers | M1 normal | M1 control | method (c) normal | method (c) control |
|---|---|---|---|---|
| 2 | 4.1% | 13.3% | 4.1% | 3.8% |
| 10 | 10.8% | 60.3% | 10.8% | 12.7% |

M1 gets worse, so the tool passes its control.

## Function check of `-load-limits` (executed; it is run again with the measurement)

- All workers from one address: 64 of 80 registered. The worker log says only `enrollment status check failed; retrying ... EOF`; the reason (`connection closed by the per-address limits`) is only in the coordinator log.
- With the per-address limit off (many addresses): 185 of 280 registered after 15 s; the coordinator logged `MINICLOUD_MAX_CONNS connections are open`, and 70 times `database outage or connection failure deadline_exceeded`; 70 worker starts ended with `registration returned HTTP status #` (the tool replaces numbers by #). Cause not examined [guess: many registrations at once wait for the lock longer than the 8 s request limit].
- Waiting jobs: refused after 1,000 with authentication (`429 QUEUE_LIMIT`) and after 10,000 without (`503 QUEUE_FULL`).

## Tests added

`cmd/mcbench/load_test.go`, 14 tests: `TestLoad_CPUGroup`, `TestLoad_ProcParsing`, `TestLoad_CPUShares`, `TestLoad_FillArithmetic`, `TestLoad_ParseMetrics`, `TestLoad_BrokenAndVoid`, `TestLoad_RowStatus`, `TestLoad_SkipAndLargest`, `TestLoad_Estimate`, `TestLoad_CellsFile`, `TestLoad_Guards`, `TestLoad_OnBattery`, `TestLoad_OverlayRefusesUnknownSource`, `TestLoad_MeasuredCoordinator` (builds the coordinator with the overlay and runs three real agents against it on in-memory storage).

Mutation proof: 27 mutants, 27 killed. In the first run two survived (the database guard and the output directory guard, because a later refusal hid them) and two did not compile; the guard test now checks which refusal answers, and all four were run again and killed.

Interruption (executed): stopped with SIGINT in the second cell, the first cell was kept, the same command ran only the missing cell, and no schema, process or directory was left behind.

## Commands run

`make gate`:
```
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 851 database skips, each in exactly one target
PASS 1286 SKIP 281 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	2.020s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 851 database skips, each in exactly one target
GATE PASSED (281 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
`make test-db`, `make test-security`, `make test-docker`, `make test-stress`: not run; no product code changed.

## Known gaps

- Not run: more than 10 workers in a measured cell (280 agents ran in the limits check). Whether the simulation stays below half of the processor at 500 is not known yet.
- The workers use the default of 4 slots and do not send node telemetry, as with default settings.
- The database is reached through Docker's port forwarding, as on the owner's machine; `docker-proxy` is recorded separately.

## Security review

- Attacks tried: the owner's database name, another server port, a name other than the allowed one, a dry run written into `docs/benchmarks/` (`TestLoad_Guards`, executed). `MINICLOUD_*` variables of the caller never reach a cell (`cleanEnv`, same test).
- The database URL is read from the environment; `make bench` still puts it on a command line (older behaviour, against AGENTS.md rule 11), so the README gives the direct command for this scenario. Severity minor, confirmed by code reading, not changed here.
- The admin token and node keys of a cell live only in memory and in a temporary directory (0700) that is removed.
- Not tested: the lock counter socket as an attack surface (it exists only in the measured build, in that directory).

## Next: only when the owner says "run it"

96 cells, then up to 12 with mTLS: about 1 h 51 min by calculation, plus about 2 min for the limits. Large sizes that struggle to register take longer. The laptop must be plugged in and idle (1-minute load at most 1.0).

---

# Part 2: the measurement

Work tip (last commit before this part): 4f2fa05
Date: 2026-12-25

**One coordinator on this laptop serves 100 workers without users noticing (a new job starts in 0.2 s). From 200 workers on it is slow, and 25 is the largest measured size inside every limit of the plan.** No worker lost a job in any cell. Numbers: `docs/benchmarks/README.md` (load results) and the files next to it.

| Workers | A new job starts within (95 of 100 jobs, at 5 jobs/s) | Jobs per second (500 waiting, `echo`) | In plain words |
|---|---|---|---|
| 2 | 0.2 s | 108 | good |
| 10 | 0.2 s | 115 | good |
| 25 | 0.2 s | 116 | good |
| 50 | 0.2 s | 110 | good for users; the idle limit of the lock is passed |
| 100 | 0.2 s | 92 | good for users; the lock is almost always taken, no reserve |
| 200 | 1.2 s | 62 | slow |
| 500 | 3.2 s | 27 | slow |
| 1000 | 4.4 s (22.8 s in the void repetition) | 23 (12 in the void repetition) | slow; requests time out in some repetitions |
| 50, mTLS | 0.2 s | not measured | good for users; the idle limits of the lock and of PostgreSQL are passed |
| 1000, mTLS | - | not measured | broken: only 258 to 299 workers could register in 60 s |

- **First limit: the one lock in the coordinator** (`Service.mu`), held during database calls: 41.3% of the time with 50 idle workers, 96.9% with 100, 99.8% from 200 on. Neither the processor nor the simulation is the limit (simulation at most 3.4% of the machine).
- **mTLS:** 50 workers work. At 1,000 only 258 to 299 registered in 60 s. Sizes between them were not measured, so the real limit with mTLS is not known.
- **Default settings:** 64 workers from one address, 189 of 280 with that limit off. The worker sees only `EOF`; the reason is only in the coordinator log.
- **No size and none of the plan's choices A to F is picked here**, as the task asks. That is the owner's decision.

## The run

- 2026-12-24 22:55 to 2026-12-25 00:48 (local time), first start, no restart needed, sleep blocked by `systemd-inhibit`, heavy lock held. 108 cells: 100 valid and not broken, 2 void, 6 broken (all mTLS with 1,000 workers).
- Command: `mcbench -scenario load -allowed-db minicloud_claude_test -out <dir>`, then the same with `-load-limits`. No setting changed.
- 1,000 workers were run because no cell at 500 was void.
- Nothing was left behind: no `mcload_*` schema and no temporary directory (checked).

## What to know when reading the numbers

1. **The two void cells are the two worst ones, not faults of the tool.** Both are 1,000 workers without mTLS, with about 1,100 timed-out requests each. The tool calls them void because a stored result was answered with HTTP 503 and its retry with 409. The medians at 1,000 therefore look better than the truth. The rule was not changed after seeing the numbers.
2. The generated table says "good" for every burst, because the plan has no limit for it. Jobs per second fall from 116 (25 workers) to 23 (1,000).
3. In the void cells PostgreSQL's share is too low and "other programs" too high (1.0 core instead of about 0.15) [guess: timed-out requests end their database connections, and the tool does not count processes that ended].

## Findings

| Finding | Severity | Evidence |
|---|---|---|
| A worker that cannot register in 8 s tries again without end. At 1,000 mTLS workers about 9,300 to 9,700 failed registrations per cell were counted; the server spent about 8.5 s on each | minor on one laptop | executed |
| After a stored result whose answer was lost, the worker logs `coordinator permanently rejected result` or `coordinator declared the attempt lost`, although the job is finished | minor, misleading message | executed (5 times in the two void cells) |

Not fixed: this task changes no product code. No new SEC number was given, because `docs/security/findings.md` is not owned by this task.

## Commands run

`make gate` (before the commits of this part, same content except one sentence of the README):
```
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 851 database skips, each in exactly one target
PASS 1286 SKIP 281 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	2.015s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 851 database skips, each in exactly one target
GATE PASSED (281 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
`make test-docs` ran again last, after this report was written. `make test-db`, `make test-security`, `make test-docker`, `make test-stress`: not run; no product code changed.

## Open

- `docs/benchmarks/README.md` rule 8 wants a "kept by orchestrator decision" line in `docs/agents/handoffs/V2-2.md`. That file is not owned by this task, so the line is missing.
- Not told by this measurement: other computers, real networks, real jobs, more than 5 jobs per second as a steady rate.
