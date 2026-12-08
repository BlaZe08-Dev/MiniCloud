Task: RR-WAKE
Branch: agent/claude/RR-WAKE
Work tip (last commit before this report): a0f306d
Date: 2026-12-08

# Handoff RR-WAKE

Branch / last commit: `agent/claude/RR-WAKE`, based on `origin/main` at `5f9d133` (contains the AGENTS-1 merge, PR #124); work tip `a0f306d`.

## What changed (by package)

- `internal/coordinator`: one helper, `Service.kickAssignment()` (`assignment_loop.go:164`), a non-blocking send on the existing `assignKick` channel (buffer of one, unchanged). `SubmitJob` now calls it instead of its inline `select`. The slot-freeing paths below call it. The loop (`AssignmentLoop.Run`) is unchanged: it already woke on `assignKick`.
- `docs/adr/0017-assignment-round-robin.md`: dated amendment "Amendment 2026-12-08 (RR-WAKE)" at the end.
- `docs/agents/TASKS.md`: one row at the end of the Active table and one entry at the end of the Active section.

## The slot-freeing paths (file and line of the kick)

| Path | Kick | Condition |
|---|---|---|
| Submit (existing trigger, now through the helper) | `internal/coordinator/service.go:320` | after `repo.SubmitJob` succeeded |
| Cancel | `internal/coordinator/service.go:359` | after `repo.CancelJob` succeeded and the job is `CANCELLED` (a `QUEUED` or `RETRYING` job cancelled at once; it drops any reservation). A `RUNNING` job only becomes `CANCEL_REQUESTED`: no kick; its slot frees on the worker's commit or the sweep, which kick |
| Attempt result committed (any final outcome) | `internal/coordinator/service.go:566` | after `repo.CommitAttempt` succeeded; rejected commits (stale, terminal, mismatch, bad class) do not kick |
| Decline accepted | `internal/coordinator/placement.go:111` | after `repo.DeclineAttempt` succeeded |
| Lease expiry (the sweeper) | `internal/coordinator/sweeper.go:176` | after `SweepExpiredLeases` succeeded with at least one swept attempt |
| Job failed at the placement time limit (unplaceable sweep, owner decision 3 of this task) | `internal/coordinator/placement.go:67` | after `FailUnplaceable` succeeded with `Failed > 0` |

Worker loss: the reaper (`ReapInactiveWorkers`, `service.go`) only marks a worker `UNHEALTHY`. That frees no slot another worker can use (slots belong to their worker); the dead worker's attempts free their slots at lease expiry, through the sweeper kick above. No kick added there.

No path takes a new lock for the kick: the send is non-blocking and needs none. `CommitResult` and `CancelJob` already hold `s.mu` and send while holding it (a pass waits for `s.mu`, so it runs after the commit is visible); `DeclineAttempt`, the sweeper and the unplaceable step send without `s.mu`, as they ran before.

## Design decisions and deviations (with reasons)

- As specified: same channel, same buffer of one, no new setting, every pass rule unchanged (`MinYield`, batch limit, repeat rule, lapses, reservations, advisory pass lock). `fifo_pull` runs no loop, so nobody reads the kick (as for submits before).
- Every kick is sent after the repository call returned without error, so a pass never runs for a slot that is not free yet, and a rejected call does not wake the loop.
- Unplaceable kick: `storage.UnplaceableResult` counts failed jobs, not dropped reservations, and changing it is outside the owned files, so the kick follows any failure (`shortcut:` comment at `placement.go:65`). An extra kick costs at most one coalesced pass.

## Tests added (`internal/coordinator/rr_wake_test.go`)

| Test | Property |
|---|---|
| `TestRRWake_CommitResultKicks` | a committed result kicks; a rejected commit does not; with the buffer full the call returns (no block) |
| `TestRRWake_CancelKicksOnlyWhenSlotFrees` | cancel of a queued job kicks; cancel of a running job does not; the commit that ends the cancel-requested attempt kicks; no block |
| `TestRRWake_DeclineKicks` | an accepted decline kicks; a rejected decline does not; no block |
| `TestRRWake_SweptLeaseKicks` | a tick that swept a lease kicks; a tick that swept nothing or failed does not; no block |
| `TestRRWake_UnplaceableFailKicks` | a job failed at the placement limit kicks; no failure or a failed call does not; no block |
| `TestRRWake_BurstCoalescesToOnePass` | 40 commits with no pass reading the kick leave exactly one extra round: the loop runs its start round plus one, then waits for the 10 s ticker. Bound: any number of kicks while no pass reads them gives at most one pending pass |
| `TestRRWake_RoundRobinDrainsWithoutTicker` | round_robin, 12 one-slot workers, 48 short jobs, interval 10 s and a frozen clock (no lapse, no age fallback): the queue drains in under 5 s (17 to 30 ms observed); before the change it needs four ticker intervals |

Two test helpers in `export_assignment_test.go`: `TakeAssignKickForTest`, `FillAssignKickForTest`.

### Mutants (throwaway worktree `~/mc-mut-claude`, removed afterwards; each restored before the next)

| # | Mutant | Killed by |
|---|---|---|
| M1 | kick removed from `CommitResult` | CommitResultKicks, CancelKicksOnlyWhenSlotFrees, BurstCoalescesToOnePass, RoundRobinDrainsWithoutTicker |
| M2 | kick removed from `DeclineAttempt` | DeclineKicks |
| M3 | kick removed from `CancelJob` | CancelKicksOnlyWhenSlotFrees |
| M4 | kick removed from the sweeper | SweptLeaseKicks |
| M5 | blocking send instead of non-blocking | CommitResultKicks fails at the 2 s no-block check; the package then hangs until the 60 s test timeout |
| M6 | buffer 0 | five tests (every path test and the coalescing test) |
| M7 | buffer 8 | BurstCoalescesToOnePass |
| M8 | kick before `repo.CommitAttempt` | CommitResultKicks (the rejected commit kicks) |
| M9 | kick before `repo.DeclineAttempt` | DeclineKicks |
| M10 | cancel kicks in every state | CancelKicksOnlyWhenSlotFrees |
| M11 | sweeper kicks on every tick | SweptLeaseKicks |
| M12 | kick removed from the unplaceable step | UnplaceableFailKicks |
| M13 | unplaceable kick before `FailUnplaceable` | UnplaceableFailKicks |

13 of 13 killed; the clean tree passed in the same worktree.

## Measurements

Machine: AMD Ryzen 7 7445HS (12 threads), 14 GiB RAM, Go 1.27.4, PostgreSQL in the shared container, database `minicloud_claude_test`. Each heavy command ran under `flock ~/.minicloud-heavy.lock` on its own; claude2 ran its own heavy commands between mine. One run each.

### `mcbench -scenario s1` (jobs per second, `-m 200 -task sleep -sleep-ms 50 -repeats 2 -dry-run -max-load 5`, output in the session scratchpad, outside the repo)

Before = `origin/main` `5f9d133` (coordinator code equal to v1.4.0), after = `a0f306d`. Min / median / max of the 2 recorded repeats.

| Policy | Workers × slots | Before | After |
|---|---|---|---|
| round_robin | 12 × 1 | 13.40 / 13.81 / 14.22 | 75.42 / 78.07 / 80.72 |
| round_robin | 3 × 4 | 13.25 / 13.34 / 13.42 | 56.17 / 58.06 / 59.95 |
| fifo_pull | 12 × 1 | 169.51 / 172.46 / 175.41 | 173.30 / 175.18 / 177.06 |
| fifo_pull | 3 × 4 | 167.78 / 172.18 / 176.58 | 165.81 / 170.66 / 175.51 |

1-minute load average around the runs: 0.06 to 1.00 before, 0.07 to 0.83 after (each run's `uptime` before and after is in its `stdout.log`).

### `make test-stress` (after only; owner decision: the v1.4.0 release run is the baseline)

`uptime` before: `16:27:58 up 20:08, load average: 0.77, 0.49, 0.59`; after: `16:30:22 up 20:10, load average: 0.81, 0.62, 0.63`. `PASS` (143.1 s).

| Run | v1.4.0 owner run drain | RR-WAKE drain | RR-WAKE jobs/s | max/min | Busiest share |
|---|---|---|---|---|---|
| burst round_robin (2,000 jobs, 3 × 4) | 1m46.0s | 25.346s | 78.9 | | |
| burst fifo_pull | 9.3s | 8.954s | 223.4 | | |
| saturation slots=1 round_robin (1,200 jobs, 12 workers) | 1m13.1s | 18.504s | 64.8 | 1.29 | 9.2% |
| saturation slots=1 fifo_pull | 6.2s | 6.052s | 198.3 | 1.06 | 8.6% |
| saturation slots=2 round_robin | 24.1s | 10.918s | 109.9 | 1.18 | 8.9% |
| saturation slots=2 fifo_pull | 6.1s | 6.054s | 198.2 | 1.58 | 10.2% |

503s: 0 in every run. Burst coordinator RSS peak 23,420 kB (round_robin) and 22,916 kB (fifo_pull); DB connections peak 19.

Fairness against the v1.4.0-era range (GATE-3, three runs, `reports/claude/GATE-3.md`): round_robin max/min 1.05 to 1.24, busiest share 8.5% to 9.1%. After: slots=2 1.18 and 8.9% (inside); slots=1 1.29 and 9.2%, slightly above the top of that range (counts 86 to 111 against a fair 100). No worker starved. fifo_pull slots=2 at 1.58 is fifo_pull's own spread (no round_robin code involved) and higher than GATE-3's 1.00 to 1.02 in this one run.

### Coordinator passes per second (after only)

How counted: every committed assignment pass ends with one upsert of the singleton row `assignment_pass_state` (`internal/storage/postgres/assignment.go:167`), so that table's `n_tup_upd` in `pg_stat_user_tables` counts passes, per stress schema (each cluster has its own schema). A sampler read it every second during the run (`docker exec ... psql`). PostgreSQL flushes table statistics with a delay of up to about 1 s, so the spans are ±1 s.

| Cluster | Passes | Over | Passes per second |
|---|---|---|---|
| burst round_robin | 1,304 | 57 s life of the schema (25.3 s drain, 30 s settle at about one timer pass per second) | about 50 during the drain ((1,304 − about 30) / 25.3 s) |
| saturation slots=1 round_robin | 1,425 | 18 s | about 78 |
| saturation slots=2 round_robin | 828 | 11 s | about 77 |
| every fifo_pull cluster | 0 | | 0 (no loop) |

So about one pass per finished job, coalesced below that in the burst (1,304 passes for 2,000 jobs). Before the change the loop ran about one timer pass per second plus submit-triggered passes; the "before" stress run was skipped by owner decision, so there is no measured "before" figure for this column.

Remaining gap to fifo_pull [Proposed, not investigated]: a worker that polls right after its commit can arrive before the kicked pass has reserved for it, gets 204 and sleeps the 200 ms idle poll interval (`worker.IdlePollInterval`).

## Commands run + real output

- `make gate`: `PASS 864 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`, `GATE PASSED (239 skipped; a skip is not a pass)`. (The first run failed `make test-docs`: the ADR cited `TestRRWake_*` as a wildcard; fixed in `a0f306d` by naming the tests.)
- `go test -v -race -count=1 ./internal/coordinator/ ./internal/storage/...` with `MINICLOUD_TEST_DATABASE_URL` set to `minicloud_claude_test`: `ok` for all three packages, `PASS 1466 SKIP 0 FAIL 0`.
- `flock ~/.minicloud-heavy.lock make test-db`: exit 0, `PASS 987 SKIP 0 FAIL 0`.
- `flock ~/.minicloud-heavy.lock make test-security`: exit 0, `PASS 240 SKIP 0 FAIL 0`.
- `flock ~/.minicloud-heavy.lock make test-stress`: exit 0 (table above).
- Counts are `grep -c -- '--- PASS'` (and SKIP, FAIL) over each log, subtests included.

## Known gaps / TODOs

- Fairness at saturation slots=1 (1.29, 9.2%) is one run, slightly above the GATE-3 range; more runs would show whether it is noise.
- The unplaceable kick fires on any failed job, not only one that held a reservation (see above).

## Open questions for the orchestrator

1. Is round_robin saturation slots=1 max/min 1.29 (busiest 9.2%) acceptable, or should the fairness check be repeated?
2. The remaining round_robin gap to fifo_pull (about 78 against about 175 jobs/s in s1 12 × 1) looks like the worker's 200 ms idle poll after a 204. Follow-up task?
3. `docs/release/v1.4.0-notes.md` "Behaviour to know" and the configuration docs describe the once-per-interval hand-out; they are not owned here and need a docs sync once this merges.

## Security review

- Assumptions challenged: (a) a worker could force extra passes: every kick follows a request that already holds a valid lease token (commit, decline) or an accepted cancel; rejected calls do not kick (tests for commit and decline), and kicks coalesce into at most one pending pass, so the pass rate is bounded by about one pass per pass duration whatever the request rate (`TestRRWake_BurstCoalescesToOnePass`). The submit path already had the same property. (b) Blocking: a full buffer never blocks a request or the sweeper (the no-block checks, mutant M5). (c) Lock order: no new lock; the kick is a channel send.
- Attacks tried: commit and decline floods with bad tokens (no kick, tested); a burst of 40 valid commits (one extra pass); 2,000-job burst through the real binaries (0 503s, RSS unchanged against v1.4.0).
- Not tested: pass rate under a sustained flood of valid commits from many workers beyond the stress shape; the PostgreSQL advisory-lock skip path under the higher pass rate (the existing tests ran green).
- Findings: none. [Decided: no security-relevant change in what a client can do; the only new effect is more assignment passes, bounded as above.]

## Final message

RR-WAKE is done and pushed on `agent/claude/RR-WAKE` (work tip `a0f306d`, report commit on top).

In plain words: round_robin used to hand out work at most about once per `MINICLOUD_ASSIGNMENT_INTERVAL` once submissions stopped. Now the coordinator also starts an assignment pass whenever a worker slot frees: a committed result, an accepted decline, a cancel that drops a queued job, a swept lease, or a job failed at the placement time limit. It uses the same non-blocking, coalescing signal that submits already used, with no new setting and no change to fifo_pull.

round_robin drain, before (v1.4.0 owner run) and after: burst 1m46.0s to 25.3s; saturation slots=1 1m13.1s to 18.5s; slots=2 24.1s to 10.9s. fifo_pull is unchanged (9.0s, 6.1s, 6.1s). In `mcbench s1`, round_robin went from 13.8 to 78.1 jobs/s (12 × 1) and from 13.3 to 58.1 jobs/s (3 × 4); fifo_pull stays at about 172. That is still well below fifo_pull, so the proposed expectation is not fully met.

The coordinator now runs about 50 to 78 passes per second during a drain, about one per finished job (counted from the pass heartbeat row's update counter).

Gates: `make gate` passed (864 pass, 239 skip, 0 fail); `make test-db` 987/0/0; `make test-security` 240/0/0; `make test-stress` passed; the coordinator and storage packages under `-race` with the database passed 1466/0/0. Mutants: 13 of 13 killed.

To check: fairness at saturation slots=1 came out at max/min 1.29 (busiest 9.2%), a little above the 1.05 to 1.24 seen in GATE-3. It is one run, and no worker starved.
