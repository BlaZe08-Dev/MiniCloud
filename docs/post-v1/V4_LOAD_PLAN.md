# V4 load plan: do we need Redis?

Status: **[Proposed]**, designed, not executed (V4-0-DESIGN, 2026-12-24). Owner decisions behind it: Redis only if a measurement shows a need, and any alternative must be free (2026-12-23). The target size is OD-29, question 7 in [`V4_QUESTIONS.md`](V4_QUESTIONS.md). **The limits below are fixed before the measurement and are not changed after seeing the numbers.** If one turns out to be senseless, the report says so and the owner decides.

## 1. What happens today (confirmed by code reading at `0165f8a`)

- A worker with a free slot asks for work every 200 ms (`internal/worker/client.go`). N idle workers make about 5 x N requests per second.
- Each of these requests holds the coordinator's one lock while it talks to the database (`Service.PollWork`). Giving back a result, cancelling, registering and the assignment pass use the same lock. **Not every request does:** submitting, heartbeat, lease renewal and reading a job do not.
- So the first limit is probably not the network and not PostgreSQL, but this one lock, held by workers that ask for nothing.

**Only number we have, and it is not a result:** a dry run on a busy machine (`reports/claude/C4-PART1.md`) gave about 1.5 ms for one empty request. Calculated from that, the lock would be busy all the time at about 130 idle workers, and 30% busy at about 40. This may be wrong by a large factor. It is the reason to measure, not a finding.

## 2. The choices, cheapest first

| | What it is | New software | What it can fix | What it cannot fix |
|---|---|---|---|---|
| **A. Leave it** | nothing | none | | |
| **B. Ask less often** | an idle worker slows down from 200 ms to 1 s | none | idle load, by 5 | a new job then waits up to 1 s |
| **C. Long polling** | the request waits up to 5 s in the coordinator, **without the lock**, and is woken when work arrives | none | idle load and waiting time | many jobs per second |
| **D. Smaller lock** (C5) | the lock covers only what is in memory; PostgreSQL's row locks do the rest | none | many jobs per second | a slow database |
| **E. LISTEN/NOTIFY** | PostgreSQL wakes the coordinator | none | waking **several** coordinators | nothing for us: with one active coordinator (ADR-0032 draft) the wake-up is inside one process, and a channel in Go does that |
| **F. Valkey or Redis** | a second server beside PostgreSQL | yes, to run, secure and back up on every installation | the queue load on PostgreSQL | the lock in the coordinator, which is in front of it |

**Free?** Valkey is BSD-3-Clause. Redis 8 can be used under AGPLv3 or two licences that are not open source; Redis 7.4 has only those two. If F is ever chosen: Valkey. Sources: [Redis licences](https://redis.io/legal/licenses/), [Valkey](https://github.com/valkey-io/valkey), read 2026-12-24.

**Notes for C.** The handler may take 8 s and the write 10 s (`internal/api/server.go`), so 5 s fits. A waiting worker must still count as "seen" for the assignment. Each waiting worker holds a connection; the coordinator accepts 256 in all and 64 per address by default, so more than about 200 workers need a setting. An older worker keeps working, because it simply asks again.

**Notes for E.** NOTIFY is sent only at commit, its text is under 8,000 bytes, and LISTEN does not work on a standby database ([NOTIFY](https://www.postgresql.org/docs/16/sql-notify.html), [hot standby](https://www.postgresql.org/docs/16/hot-standby.html)).

## 3. Limits, fixed now

**N** = the target number of workers from OD-29 (proposed: 50). All values are medians of 5 runs, at N workers.

| Measure | Good if |
|---|---|
| M1: share of time the lock is held, all workers idle | at most 30% |
| M2: time from "submitted" to "started", p95, free workers present | at most 1 s |
| M3: time to give back a result, p95, at 5 jobs per second | at most 250 ms |
| M4: attempts lost, although the worker was alive | 0 |
| M5: processor use of PostgreSQL, all workers idle | at most 25% of one core |

| Choose | When |
|---|---|
| **A** | M1 to M5 are all good at N **and** M1 to M4 are good at 2 x N |
| **B** | only as a stopgap, if C is not ready and M2 stays good with it |
| **C** | M1 or M5 is not good, or A fails only at 2 x N |
| **D** | after C, M3 is not good **and** waiting for the lock is more than half of the M3 time |
| **E** | never by this measurement; only if a later decision makes two coordinators active at once |
| **F** | after C **and** D, M2 or M3 is still not good, **and** PostgreSQL is the reason (more than 80% of one core, or more than half of the time in dispatch queries), **and** a test version with Valkey is at least 2 times better on the failing measure at N |

F also needs an ADR, because the queue would then live in two places. PostgreSQL stays the truth in every case.

## 4. The measurement

**Tool:** a new scenario in the existing `cmd/mcbench`, with simulated workers: goroutines that speak the real worker protocol over HTTP to a real coordinator process and a real PostgreSQL. They do no work. No new program.

| | Values |
|---|---|
| Workers | 10, 25, 50, 100, 200 (and 2 x N if missing) |
| Load | idle for 60 s; 1 and 5 jobs per second for 60 s; 500 jobs waiting at once |
| Policy | `round_robin` (the default) |
| Repetitions | 5, each with a fresh database schema |
| Security | loopback without authentication for all cells; N again with mTLS |

- **Lock time (M1):** method (c) of `reports/claude/C4-PART1.md` (from the first to the last database call of each locked operation), and the Go mutex profile for the waiting time. The report says which is which.
- **Rules:** machine idle (1-minute load at most 1.0, the rule `mcbench` already has), own test database, no other agent running, shared heavy lock. Simulated workers run on the same machine and take processor time themselves; their share is reported, and a run where they use more than half the machine is void.
- **Control:** a run with a lock held 10 ms longer on purpose must show M1 getting worse. If it does not, the tool is broken.
- **Result file:** in `docs/benchmarks/`, with commit, machine, all raw numbers and the row of Section 3 that applies.

**Order:** measure A. If it fails, build C and measure again with the same cells. Go down the table only as far as the numbers force it.

## 5. What this does not tell

Real networks, real jobs, and other computers. One laptop's numbers hold for that laptop. Smaller machines will reach the limits earlier.
