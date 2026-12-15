Task: V3-2e-audit
Branch: agent/claude/V3-2e-audit
Work tip (last commit before this report): 90b0dfd
Date: 2026-12-15

# Review V3-2e

Commit reviewed: `c2cc0aa` (`origin/agent/gemini/V3-2e`; work tip `5dee892`, code commit `ce23051`).
`origin/main` merged right after branching: `Already up to date.`

Verdict: **CHANGES REQUIRED.** 2 major, 3 minor, 1 note, 3 nits. No blocker.

- F1: the open-job limits are not checked inside the insert transaction, so ADR-0025 Section 8.1 is not met. A
  real concurrent test overshoots a limit of 5 to 24 jobs on PostgreSQL and to 31 jobs in memory.
- F2: the default rate limit (50/s, burst 100) makes the project's own `mcbench s2` fail in `on` mode
  (`submit: HTTP 429`). The defaults are not derived from a measured need, and Gemini's `on` measurement cannot
  have run with the shipped defaults.

Everything else in Section 8 is implemented as the ADR says. The token bucket, per-client isolation, `off`
mode, health checks, route scope, listener order, handshake timeout, token not consumed on refusal, and
re-enroll all check out (evidence below).

Method: code reading of `git diff origin/main...c2cc0aa`. I wrote probe tests, ran them, and removed them
afterwards; their source is kept outside the repository. I re-ran 3 mutation proofs and 1 extra mutation in a
throwaway detached worktree at `c2cc0aa`. I ran one `mcbench s2` pair against my own database
`minicloud_claude_test`. Every database or benchmark run was under `flock ~/.minicloud-heavy.lock`. Host: AMD
Ryzen 7 7445HS (12 threads), Linux 7.0.0-44-generic, Go 1.27.4, PostgreSQL 16 in the compose container.

## Findings

### F1 (major): open-job limits are a separate count, not inside the insert transaction (ADR 8.1)

ADR-0025 Section 8.1: the client's open-job count is "checked at submit inside the insert transaction".
`coordinator.Service.SubmitJobAs` (`internal/coordinator/service.go`, the block after "Open-job caps") calls
`s.repo.CountOpenJobs` twice. Each call is its own pool query (`internal/storage/postgres/repository.go`
`CountOpenJobs`) or its own `RLock` (`internal/storage/inmemory.go`). The insert happens later in
`repo.SubmitJob`. Nothing serializes concurrent submits from one client between the count and the insert, so
both the per-client limit (`QUEUE_LIMIT`) and the global limit (`QUEUE_FULL`) are soft.

The report's "ADR-0025 edits for V3-2h" proposes writing "soft under concurrent submits" into Section 8.1.
That changes the ADR to match the defect. It is not an accepted design change, and the owner has not decided
it.

Proof (probe `TestAudit_OpenJobLimitRace`): limit 5, 50 goroutines released together, each calling
`svc.SubmitJobAs` as client `cl_race`. `go test -count=3`, real output:

```text
AUDIT postgres client limit=5 submits=50 accepted=16 limited=34 open_jobs_in_db=16
AUDIT inmemory client limit=5 submits=50 accepted=8 limited=42 open_jobs=8
AUDIT postgres global limit=5 submits=50 accepted=16 limited=34 open_jobs_in_db=16
AUDIT inmemory global limit=5 submits=50 accepted=10 limited=40 open_jobs=10
AUDIT postgres client limit=5 submits=50 accepted=17 limited=33 open_jobs_in_db=17
AUDIT inmemory client limit=5 submits=50 accepted=25 limited=25 open_jobs=25
AUDIT postgres global limit=5 submits=50 accepted=16 limited=34 open_jobs_in_db=16
AUDIT inmemory global limit=5 submits=50 accepted=31 limited=19 open_jobs=31
AUDIT postgres client limit=5 submits=50 accepted=24 limited=26 open_jobs_in_db=24
AUDIT inmemory client limit=5 submits=50 accepted=25 limited=25 open_jobs=25
AUDIT postgres global limit=5 submits=50 accepted=14 limited=36 open_jobs_in_db=14
AUDIT inmemory global limit=5 submits=50 accepted=16 limited=34 open_jobs=16
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	116.329s
```

The overshoot is bounded only by how many submits one client can have in flight. A single client with a
valid token can exceed its limit several times over. The global limit has the same problem, so many clients
together can exceed it too.

Fix (builder's choice of mechanism): move both checks into the repository's insert path.

- **PostgreSQL:** inside the `SubmitJob` transaction, take `pg_advisory_xact_lock` keyed on the owner, plus a
  global key for the global count. Alternatively, keep a counter row per client and one global counter row
  and lock them `FOR UPDATE`. Then count and insert in the same transaction.
- **In memory:** count and insert under one `r.mu.Lock()`.

Add a test with the shape of the probe above (N parallel submits, assert accepted == limit) for both backends
and both limits. Kill it with the current code as the break-before-fix control.

### F2 (major): default rate 50/s burst 100 breaks `mcbench s2` in `on` mode; defaults not derived from a measured need

Re-run of the `on` half of the pair, with `MINICLOUD_AUTH_MODE=on`, TLS, an enrolled and approved node, and an
admin token. The setup is the one in `tests/integration/enroll_e2e_pg_test.go`, scripted. The shipped default
limits were in effect:

```text
mcbench: submit: HTTP 429
```

`s2` submits 8 jobs, then claims and reports them, and repeats. My clean `off` run did all of its 320 submits
and 320 claims in under 3 s of wall clock, coordinator start included (`uptime` 11:11:39 → 11:11:42). That
is more than 100 submits/s from one sequential client, so the bucket (100 burst, 50/s refill) empties during
the run.

So the `on` numbers in `reports/gemini/V3-2e.md` cannot come from the command shown there with the shipped
defaults. The report does not say the limit was raised or disabled.

The justification in "Chosen defaults and margins" is also not a measurement. "~7% of single-client loopback
capacity" and ">90% DB pool headroom" are a ratio picked after the fact. No measured number says 50/s is what
a legitimate client needs, or what the coordinator can sustain per client. The task asked for defaults derived
from measured numbers, which is the ADR placeholder rule.

Fix:

1. Rerun `s2` `on` with the shipped defaults and state the outcome.
2. Pick the rate from a measured legitimate peak, such as `s2` or `s4` sequential submit rate with a margin.
   Alternatively, keep 50/s and record in the report and for V3-2h that `mcbench` needs
   `MINICLOUD_RATE_LIMIT_RPS` raised in `on` mode, and say which run measured what.
3. Report the actual environment of the `on` run.

My pair for check 6 therefore ran `on` with `MINICLOUD_RATE_LIMIT_RPS=1000000 MINICLOUD_RATE_LIMIT_BURST=1000000`.
The limiter is still in the path but never binds. Results under "mcbench s2 re-run" below.

### F3 (minor): node cap on enrollment overshoots under concurrent enrollments on PostgreSQL

`postgres.Repository.Enroll` (`internal/storage/postgres/enroll.go`) runs `SELECT count(*) FROM nodes`, then
inserts the node in the same transaction. Under READ COMMITTED with no lock, concurrent enrollments all see
the old count.

Probe `TestAudit_EnrollNodeCapRace`: cap 2, 20 different single-use tokens, 20 parallel `Enroll` calls.
Real output, 3 runs:

```text
AUDIT postgres enroll cap=2 parallel=20 enrolled=11 refused=9 nodes_in_db=11
AUDIT postgres enroll cap=2 parallel=20 enrolled=14 refused=6 nodes_in_db=14
AUDIT postgres enroll cap=2 parallel=20 enrolled=18 refused=2 nodes_in_db=18
```

The report lists this race under "Not tested" and calls it soft like `RegisterNode`. The `RegisterNode` cap
is documented soft in `internal/coordinator/nodes.go`. Overshoot is bounded by the number of unused
admin-issued tokens, so I rate it minor.

The in-memory `Enroll` holds `r.mu` for the whole operation, so it is exact.

Fix: `pg_advisory_xact_lock` on a fixed key before the count. Alternatively, record "soft, bounded by
outstanding tokens" in the ADR as an owner decision.

### F4 (minor): the global open-job count is a sequential scan of the whole `jobs` table on every submit

`CountOpenJobs(nil)` runs `SELECT count(*) FROM jobs WHERE state NOT IN ('SUCCEEDED','FAILED','CANCELLED')`.
`idx_jobs_owner_open` (migration 000013) covers only `owner_client_id IS NOT NULL`, and terminal jobs are
never deleted. So the global check costs time in proportion to all jobs ever submitted, and it runs on every
submit in both modes.

Probe `TestAudit_GlobalCountCost`: 200,000 `SUCCEEDED` rows plus 1 open job, `ANALYZE`. Real output:

```text
AUDIT plan:   ->  Gather  (cost=1000.00..5222.94 rows=1 width=0)
AUDIT plan:         ->  Parallel Seq Scan on jobs  (cost=0.00..4222.84 rows=1 width=0)
AUDIT plan:               Filter: ((state)::text <> ALL ('{SUCCEEDED,FAILED,CANCELLED}'::text[]))
AUDIT global CountOpenJobs with 200000 terminal + 1 open jobs: best of 20 = 12.650701ms
```

12.65 ms is about 10 times today's whole `s2_submit` median (1.33 ms). The `s2` measurement did not see this
because its database had a few hundred rows.

Fix: a partial index whose predicate matches the query, for example
`CREATE INDEX idx_jobs_open ON jobs (id) WHERE state NOT IN ('SUCCEEDED','FAILED','CANCELLED')`, in a new
migration. Alternatively, use the counter row from the F1 fix, which also removes the count.

### F5 (minor, for V3-2h): unauthenticated keep-alive clients can hold every connection slot

`LimitListener` sits under `tls.NewListener` (`cmd/coordinator/main.go` `serveWithLimit`), so it counts TCP
connections before the handshake, as ADR 8.3 says. The handshake is bounded: net/http uses the smallest of
`ReadHeaderTimeout`, `ReadTimeout` and `WriteTimeout` (2 s).

But a connection that completes the handshake and sends any request, even an unauthenticated `/healthz`,
keeps its slot for `IdleTimeout` (60 s). It renews that with each request.

Probes (`internal/api`, the server built by `api.NewServer` behind the same listener order, cap 2):

```text
AUDIT cap=2, 2 silent TCP conns: 3rd client healthz=200 err=<nil> after 2s
AUDIT cap=2, 2 keep-alive healthz clients: 3rd client handshake err=context deadline exceeded
```

The first line is good: silent connections are dropped at the handshake timeout. The second line shows 256
idle keep-alive connections, needing no credential, lock out every worker and client while the clients keep
them alive.

ADR 8.3 chose "wait in the backlog" and no per-IP table. It does not mention that the cap can be held this
way. Record it in V3-2h as an accepted risk, or shorten `IdleTimeout`.

### N1 (note): `Retry-After` for `RATE_LIMITED` is always `1` with valid settings

`RateLimiter.Allow` computes `ceil((1 - tokens) / rps)`. With integer `rps >= 1` and `tokens >= 0`, that is
at most 1 s. So the "value from the bucket refill time" (ADR 8.1) is always `1`.

My extra mutation `return false, sec` → `return false, 1` survives the whole `internal/api` package
(`ok ... 11.729s`). It is an equivalent mutant, not a missing test. V3-2h can say "1 s, the refill time of one
token at >= 1/s" instead.

### Nits

- N-a: the defaults are declared twice: `config.DefaultClientMaxOpenJobs` / `DefaultGlobalMaxOpenJobs` and
  `coordinator.DefaultClientMaxOpenJobs` / `DefaultGlobalMaxOpenJobs`. One will drift.
- N-b: `serve` in `cmd/coordinator/main.go` is now only a wrapper kept for `TestServe_TLSListener`.
- N-c: bucket eviction in `RateLimiter.Allow` deletes only full buckets, so the map can grow past
  `maxRateLimitBuckets`. Growth is bounded by the number of admin-created clients (the limiter runs after
  authentication), so it is acceptable. The comment could say so.

## Checks from the task

| # | Check | Result | Evidence |
|---|---|---|---|
| 1 | Open-job limit atomicity (client and global, PG and memory) | **fails** (F1) | race probe above |
| 2 | Token bucket refill and burst | ok | `Allow` refills `min(burst, tokens + elapsed*rate)` and only moves `last` forward; `TestLimits_RateLimit_BurstRecoveryAndIsolation` (burst 3 then 429, +1 s then 201) |
| 2 | Clock source | ok in tests | `NewRateLimiter(rps, burst, now)` takes the clock; the test passes `clock.Now` of a fake clock, so no sleeps. Production `WithRateLimit` uses `time.Now` |
| 2 | `Retry-After` from bucket | ok (N1) | header set from `Allow` before `writeError`, which keeps an existing header; always 1 |
| 2 | Per-client isolation | ok | client B 201 while A limited (same test) |
| 2 | Map growth | bounded by client count (N-c) | code reading |
| 2 | `off` and health checks never limited | ok | limiter only when `principalFrom(ctx).ClientID != ""`; `WithRateLimit` only added when `tlsCfg != nil`; `TestLimits_OffMode_NotRateLimited`; `/healthz` and `/readyz` 200 while limited |
| 3 | Routes | ok | `grep rateLimiter`: only `HandleSubmitJob`, registered only at `POST /v1/jobs` (`internal/api/server.go:160`); ADR limits submit only; enroll and node routes not limited, as ADR 8.1 says |
| 4 | Listener order, backlog, slow handshake | ok, with F5 | `LimitListener` under `tls.NewListener`; `Accept` blocks on the semaphore, so new connections wait in the kernel backlog; silent connection freed after 2 s (probe) |
| 5 | Node cap: new nodes counted, re-enroll allowed, token not consumed | ok | `TestPostgres_Enroll_NodeMaxCount` (used_at NULL after refusal, re-enroll at cap ok); in memory `tok.UsedAt` is now set after the cap check |
| 5 | Race of enrollments at the cap on PG | **fails** (F3) | probe above |
| 6 | Defaults from measurements; `s2` pair re-run | **fails** (F2); pair reproduced with limiter non-binding | below |
| 7 | Re-run 3 of 6 mutation proofs | 3/3 killed | below |

## mcbench s2 re-run (check 6)

Commands (both `-dry-run`, both under `flock ~/.minicloud-heavy.lock`, own database migrated with
`bin/migrate`):

- `off`: `./bin/mcbench -scenario s2 -start=true -policy round_robin -polls 300 -claims 300 -warmup 20 -max-load 2.0 -allowed-db minicloud_claude_test -out <scratch>/bench-off2 -dry-run`
- `on`: the coordinator started with `MINICLOUD_AUTH_MODE=on`, TLS from `coordinator ca init` / `ca issue-server --host 127.0.0.1`,
  `admin bootstrap`, `mc admin enroll-token create`, `worker enroll`, and `mc admin node approve`, then
  `MINICLOUD_NODE_CERT_FILE=… MINICLOUD_NODE_KEY_FILE=… ./bin/mcbench -scenario s2 -start=false -coordinator-url https://127.0.0.1:18091 … -dry-run`.
  First run with the default limits: `mcbench: submit: HTTP 429` (F2). Second run with
  `MINICLOUD_RATE_LIMIT_RPS=1000000 MINICLOUD_RATE_LIMIT_BURST=1000000`:

```text
off:
| s2_poll_idle | ms | 300 | 0.837 | 1.024 | 1.377 | 2.893 | 20 |
| s2_poll_claim | ms | 300 | 2.714 | 3.686 | 6.530 | 9.988 | 20 |
| s2_submit | ms | 300 | 1.021 | 1.333 | 1.799 | 3.704 | 20 |
on (limiter in path, not binding):
| s2_poll_idle | ms | 300 | 1.035 | 1.711 | 2.503 | 3.892 | 20 |
| s2_poll_claim | ms | 300 | 2.601 | 3.714 | 6.456 | 10.921 | 20 |
| s2_submit | ms | 300 | 1.281 | 1.668 | 2.395 | 3.637 | 20 |
```

(Columns: N, min, median, p95, max, warm-up discarded.) Median deltas: submit +0.335 ms, idle poll +0.687 ms,
claim +0.028 ms. These match the size of Gemini's deltas (+0.255, +0.457, +0.041 ms at p50). The cost of TLS
plus per-request credential reads is small, as the report says.

An earlier `off` run, taken while another session's `make test-db` was releasing the lock, gave submit median
3.626 ms. I discarded it as load noise and re-ran.

## Mutation proofs re-run (check 7)

In a detached worktree at `c2cc0aa`, one mutant at a time, `go test -count=1 -run <test> ./internal/api/`:

| Mutant | Change | Result |
|---|---|---|
| M1 | `if !allowed {` → `if false && !allowed {` (`handlers.go`) | KILLED: `limits_test.go:66: over burst: status=201` |
| M2 | `if n >= clientMax {` → `if false && n >= clientMax {` (`service.go`) | KILLED: `limits_test.go:164: A3 over client cap: 201 Retry-After=""` |
| M5 | `LimitListener` returns `l` (`limits.go`) | KILLED: `limits_test.go:352: 3rd connection accepted while 2 connections were still open` |
| extra | `return false, sec` → `return false, 1` (`limits.go`) | survives, equivalent (N1) |

Clean tree after restore: `go test -run 'TestLimits_' ./internal/api/` → `ok ... 0.074s`.

## Finish commands (real output)

Counts are `--- PASS` / `--- SKIP` / `--- FAIL` lines in each log, subtests included, so they are not comparable with the builder's counts.

- `make test-docs` (after the TASKS.md edit): `ok  github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.783s`
- `make gate`: exit 0, `PASS 1001 SKIP 249 FAIL 0`, `DB COVERAGE OK: 785 database skips, each in exactly one target`, `GATE PASSED (249 skipped; a skip is not a pass, AGENTS.md section 5)`
- `flock ~/.minicloud-heavy.lock make test-db`: exit 0, 5 packages `ok`, 0 `FAIL`; 1161 PASS lines, 0 SKIP, 0 FAIL; last line `ok  github.com/BlaZe08-Dev/MiniCloud/tests/review 1.635s`
- `flock ~/.minicloud-heavy.lock make test-security`: exit 0, 3 packages `ok`, 0 `FAIL`; 240 PASS lines, 0 SKIP, 0 FAIL; last line `ok  github.com/BlaZe08-Dev/MiniCloud/tests/abuse 48.936s`

The probe tests were removed before these runs (`git status --short` empty), so the gate's DB-coverage check saw only the reviewed code.

## Probe source

The probes are not committed (owned files are this report and TASKS.md only). The core of the race probe,
for whoever writes the F1 test:

```go
svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
_ = svc.SetOpenJobLimits(5, 10000) // or (10000, 5) for the global limit
start := make(chan struct{})
for i := 0; i < 50; i++ {
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		_, err := svc.SubmitJobAs(ctx, &owner, "echo", []byte(`{"message":"x"}`), 10, 1, nil)
		// count err == nil as accepted, ErrQueueLimit / ErrQueueFull as limited
	}()
}
close(start)
wg.Wait() // want accepted == 5
```

## Fix round 1 re-check

Re-check of `origin/agent/gemini/V3-2e` at `4cc84f5`: fix commits `1350f84`, `c7ab658` and `2ce5648`, plus the
report `4cc84f5`. Branch `agent/claude/V3-2e-recheck` from that tip. My F1, F3 and F5 probes were re-run
unchanged, plus 2 new probes. Mutations were run in a throwaway detached worktree at `4cc84f5`. Every database
run used my own database under `flock ~/.minicloud-heavy.lock`. The probes are not committed.

Verdict: **CHANGES REQUIRED (small).** F3, F4 and F5 are fixed. The F1 per-client limit is fixed. Two items
remain:

- R1: the PostgreSQL global limit still overshoots, and no test can catch its removal.
- R2: the production global-count SQL is not checked to use the new index.

F2 is addressed in the report (200/s, burst 400, `s2` `on` re-run with the shipped defaults). I did not
re-run the benchmark this round.

### Probe re-runs

F1, one client, 50 parallel submits, limit 5 (`go test -count=3`, first run shown; the other two are identical):

```text
AUDIT postgres client limit=5 submits=50 accepted=5 limited=45 open_jobs_in_db=5
AUDIT inmemory client limit=5 submits=50 accepted=5 limited=45 open_jobs=5
AUDIT postgres global limit=5 submits=50 accepted=5 limited=45 open_jobs_in_db=5
AUDIT inmemory global limit=5 submits=50 accepted=5 limited=45 open_jobs=5
```

The "postgres global" line holds only because all 50 submits come from one client, so the per-client advisory
lock serializes them. With 50 distinct clients (new probe `TestAudit_GlobalLimitDistinctClients`, limit 5,
3 runs):

```text
AUDIT postgres global limit=5, 50 distinct clients: accepted=20 limited=30
AUDIT postgres global limit=5, 50 distinct clients: accepted=13 limited=37
AUDIT postgres global limit=5, 50 distinct clients: accepted=18 limited=32
```

F3, cap 2, 20 parallel enrollments (3 runs, all identical):

```text
AUDIT postgres enroll cap=2 parallel=20 enrolled=2 refused=18 nodes_in_db=2
```

F4, 200,000 terminal rows plus 1 open job: `CountOpenJobs(nil)` best of 20 = `58.731µs`, `59.422µs`, `71.636µs`.
It was `12.650701ms` before the fix.

F5, cap 2, two keep-alive clients repeating one unauthenticated request every second, then a third client
(the probe is now a table over request kinds):

```text
AUDIT cap=2, 2 silent TCP conns: 3rd client healthz=200 err=<nil> after 2s
... "KeepAliveHolds/healthz" clients: 3rd client healthz=200 err=<nil> after 0s
... "KeepAliveHolds/readyz" clients: 3rd client healthz=200 err=<nil> after 0s
... "KeepAliveHolds/401_jobs" clients: 3rd client healthz=200 err=<nil> after 0s
... "KeepAliveHolds/unknown_path" clients: 3rd client healthz=200 err=<nil> after 0s
... "KeepAliveHolds/bad_method" clients: 3rd client healthz=200 err=<nil> after 0s
... "KeepAliveHolds/enroll_badtok" clients: 3rd client healthz=200 err=<nil> after 0s
... "KeepAliveHolds/enroll_status" clients: 3rd client healthz=200 err=<nil> after 0s
```

Before the fix, the `healthz` case gave `3rd client handshake err=context deadline exceeded`. An
authenticated client can still hold slots with keep-alive. That is by design: it holds a credential.

| Finding | Status |
|---|---|
| F1 per-client (PG and memory) | fixed: exactly 5 of 50 |
| F1 global, memory | fixed: exactly 5 of 50 |
| F1 global, PostgreSQL | **not fixed** (R1): 13 to 20 of 5 with distinct clients |
| F2 | addressed by the builder (defaults 200/400, `s2` `on` re-run with defaults); not re-run by me |
| F3 | fixed: exactly 2 of 20 |
| F4 | fixed: about 60 µs |
| F5 | fixed for every unauthenticated request kind I tried |
| N1, N-a, N-b, N-c | done |

### R1 (major): PostgreSQL global open-job limit is still soft, and its only test cannot fail

`postgres.Repository.SubmitJob` counts global open jobs inside the insert transaction but takes no lock. Its
comment says so: "concurrent submits can overshoot by at most the number of submits in flight". F1 covered
both limits, so half of F1 remains, and the probe above shows it.

Worse, the global check is untested on PostgreSQL. `TestPostgres_OpenJobLimit_GlobalBounded` asserts
`accepted` in `[5, 25]` with only 20 submitters. `accepted` can never exceed 20, so the upper bound can never
fail. The global-limit tests in `internal/coordinator` and `internal/api` use the in-memory store only.

Mutant G, `if n >= globalMax {` → `if false && n >= globalMax {` in `internal/storage/postgres/repository.go`,
survives (`-run OpenJobLimit`, database set):

```text
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	1.147s
```

Fix, needed in both cases:

1. Add a PostgreSQL global test that can fail, for example a sequential one: global cap 5, 5 submits accepted,
   the 6th gets `ErrQueueFull`. It must kill mutant G.
2. Either make the global limit strict with `pg_advisory_xact_lock` on one fixed key, which serializes every
   submit's count and insert (measure the `s2_submit` cost if chosen), or have the owner record "global limit
   soft, overshoot bounded by concurrent submits" in ADR-0025 Section 8.2 as a decision. Section 8.2 does not
   repeat the "inside the insert transaction" wording of 8.1, so a soft global limit is defensible, but it
   needs an owner decision, not a code comment.

### Migration 000016 predicate `AND id <> ''`: judgement

**It is sound, and it is the right minimal mechanism. Keep it.** The guard around it should be stronger (R2).

- **It is needed.** With the conjunct removed from the migration and the queries, both existing dispatch
  planner tests fail. The default planner adds `idx_jobs_open` to a `BitmapAnd` in the dispatch scan:

  ```text
  --- FAIL: TestAudit_V23h_PlannerUsesIndexWithoutHints
      default planner did not use idx_jobs_dispatch_no_req:
        ->  BitmapAnd  (cost=36.39..36.39 rows=1 width=0)
              ->  Bitmap Index Scan on idx_jobs_open  (cost=0.00..9.24 rows=220 width=0)
              ->  Bitmap Index Scan on idx_jobs_dispatch_waiting  (cost=0.00..9.24 rows=220 width=0)
  --- FAIL: TestAudit_V23i_PlannerUsesIndexWithoutHints
        ->  BitmapAnd  (cost=93.69..93.69 rows=29 width=0)
              ->  Bitmap Index Scan on idx_jobs_open  (cost=0.00..29.38 rows=1020 width=0)
  ```

- **Why it works.** PostgreSQL may use a partial index only when the query's own `WHERE` clauses imply the
  index predicate. CHECK constraints are not used for that proof. The dispatch queries say
  `state IN ('QUEUED','RETRYING')`, which implies `state NOT IN (terminal)`, so they could use a plain partial
  index. They never say `id <> ''`, so they cannot use this one. That holds for every query that does not spell
  out the conjunct, now and after future changes.

- **It is always true.** `jobs.id` is the primary key, and every ID is generated by the coordinator
  (`generateID`, never empty). If an empty ID ever appeared, the job would simply be left out of the global
  count. An optional `CHECK (id <> '')` would make that a schema rule. It does not affect the planner effect.

- **A different key column does not help.** Mutant K keyed the index on `(state)` without the conjunct, and
  V23h fails the same way (`BitmapAnd ... Bitmap Index Scan on idx_jobs_open`). The cause is the predicate
  implication, not the key.

- **Asserting the dispatch plan directly is already in place.** V23h and V23i assert
  `Index Scan using <dispatch index>` and reject `Seq Scan` and `idx_jobs_created_at`. They caught both
  variants above, so they are the sturdy guard for the dispatch side. Leaving out the conjunct and relying on
  those tests would just make them fail. Other approaches cost more:
  - An expression index on `(state NOT IN (...))` indexes every terminal row forever.
  - A counter table updated by a trigger turns one global row into a hot spot for every submit and completion.
    It would only make sense together with the R1 strict option.

The fragile side is the other direction, which is R2.

### R2 (minor): nothing checks that the production global-count SQL uses `idx_jobs_open`

A query gets the index only if it repeats `AND id <> ''` exactly. Two copies of the string exist,
`CountOpenJobs(nil)` and the global check in `SubmitJob`. `TestPostgres_Migration000016_OpenJobsIndex`
EXPLAINs a third, hand-written copy under `SET LOCAL enable_seqscan = off`. That setting forces an index path
even when the default planner would not choose it.

Mutant Q removes the conjunct from the two production queries only, so they silently go back to a sequential
scan. My first-round probe, whose EXPLAIN uses the old text, still printed `Parallel Seq Scan on jobs`. The
mutant survives:

```text
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	2.121s
```

Fix: put the global-count SQL in one constant used by both call sites, exported for tests the way
`claimScanReadSQL` / `postgres.ClaimScanReadSQL` (`export_test.go`) already is. Then EXPLAIN that constant
with the default planner settings, on a table with enough terminal rows (as the F4 probe does), and assert
`idx_jobs_open`. The comment on the constant should say why `id <> ''` is there.

### Note (pre-existing, latent)

`domain.StateRejected` is terminal (`JobState.IsTerminal`). Every open-job query and both partial indexes
(`idx_jobs_owner_open` from 000013, `idx_jobs_open` from 000016) list only `SUCCEEDED`, `FAILED` and
`CANCELLED`. No production code stores `REJECTED` today (it appears only in `internal/domain`), so nothing is
miscounted. If `REJECTED` jobs are ever stored, all of these, plus `countOpenJobsLocked` in memory, must
change together. One shared predicate constant would make that a single edit.

### Finish commands (re-check, real output)

- `make test-docs`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.839s`
- `make gate`: exit 0, `PASS 1003 SKIP 254 FAIL 0`, `DB COVERAGE OK: 790 database skips, each in exactly one target`, `GATE PASSED (254 skipped; a skip is not a pass, AGENTS.md section 5)`

Re-check tip: the commit that adds this section, on top of `8df761c`.
