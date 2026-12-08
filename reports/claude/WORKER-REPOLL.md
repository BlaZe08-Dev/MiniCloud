# Handoff WORKER-REPOLL

Branch / last commit: `agent/claude/WORKER-REPOLL`, based on `origin/main` at `01f06ec`; code commit `34bb6cb`, this report in the commit after it.

## What changed (by package)

`internal/worker/client.go`:
- `quickRepollDelays = [10 ms, 20 ms, 40 ms]` (unexported, no setting) and an `Agent.repollsLeft atomic.Int32`.
- `deliverResult`: a result the coordinator accepts (HTTP 200, any outcome, the fallback failure report included) sets `repollsLeft` to 3. A rejected result (409/403/404/400), a lost lease, the budget or shutdown sets nothing. This one line is outside the loop itself: the loop cannot see the commit. It is in the same file.
- Work loop: after an empty poll (204 or nil assignment) the loop calls the new `idleSleep`. It takes the next quick delay while `repollsLeft > 0` (CAS decrement), otherwise `IdlePollInterval`. Work received, a failed poll and `WORKER_UNHEALTHY` set `repollsLeft` to 0, so quick re-polls never shorten the backoff or the unhealthy wait.
- `pollSleep(ctx, d)` now also returns when ctx ends and stops its timer. Before this change it ignored ctx (at most 3 s late on shutdown). Test d needs a cancel during a quick delay to exit at once.

`internal/worker/repoll_test.go` (new), `export_test.go` (`QuickRepollDelaysForTest`), `concurrency_test.go` (comment on `stop` updated: pollSleep watches ctx now).

No coordinator, protocol or config change. `docs/protocol.md` does not describe worker poll timing (only the 503 `WORKER_UNHEALTHY` handling), so it is unchanged.

## Design decisions (with reasons)

- **Delays 10/20/40 ms**: the proposed starting point. They add up to 70 ms, less than one idle sleep. At most 3 extra polls per commit, and only from a worker that just finished a job, so idle-cluster load is unchanged. With them, round_robin `slots=1` saturation dropped from about 18 s to 8.6 s (below). I did not tune further: the light evidence rule leaves benchmarks to the audit.
- **Reset to 0 on work**: as specified. The next commit sets the full series again, so after back-to-back jobs every gap gets the full series ("d: a new commit re-arms").
- **Not covered**: with `TotalSlots > 1` and a free slot, the loop may already be inside a 200 ms idle sleep when another slot's commit lands. The commit does not wake that sleep, so the next poll still waits for it to finish. The worker was already polling in that case. Waking it would need a channel. Not done (YAGNI); the stress `slots=2` row still improved (10.7 s to 7.6 s).

## Tests added (`internal/worker/repoll_test.go`, fake clock, no real sleeps)

A scripted coordinator and a fake clock log polls and poll sleeps in order. Poll sleeps fire at once; longer timers (renewal, delivery budget) never fire.

| Test | Guards |
|---|---|
| `TestRepoll/a:` | commit, then 204 x5 gives sleeps 10, 20, 40, 200, 200 ms (bound holds) |
| `TestRepoll/b: an idle worker...` | no commit: every sleep 200 ms |
| `TestRepoll/b: a result that is not committed (409)...` | a rejected result arms nothing |
| `TestRepoll/c: a failed poll after a commit...` | 500 backs off (jittered), then 200 ms (state cleared) |
| `TestRepoll/c: WORKER_UNHEALTHY after a commit...` | 200 ms, then 200 ms |
| `TestRepoll/c: a failed quick re-poll backs off` | 10 ms, 500 leads to backoff, then 200 ms |
| `TestRepoll/d: work received resets...` | commit, 10 ms, job with 409 result, then 200 ms (not 20) |
| `TestRepoll/d: a new commit re-arms...` | the full series again after a second commit |
| `TestRepoll_ShutdownDuringQuickDelay` | the quick-delay timer never fires; cancel ends Run at once |

Existing tests are unchanged except one comment. `TestPollTiming_RunSleepsWithinMaxBackoff` still pins INV-17 (every poll sleep is at most `MaxPollBackoff`) and 200 ms after an idle poll when nothing was committed.

### Mutants (throwaway `~/mc-mut-claude`, `go test -run 'TestRepoll|TestPollTiming_RunSleeps'`)

| Mutant | Result |
|---|---|
| M1 quick re-poll disabled | killed (`TestRepoll`, `TestRepoll_ShutdownDuringQuickDelay`) |
| M2 bound removed (always 10 ms) | killed (`TestRepoll` a) |
| M3 no clear after a failed poll / unhealthy | killed (`TestRepoll` c) |
| M4 quick re-polls without a commit (loop starts armed) | killed (`TestRepoll` b) |
| M5 no reset on work | killed (`TestRepoll` d) |
| M6 pollSleep ignores ctx | killed (`TestRepoll_ShutdownDuringQuickDelay`, hangs until its 10 s guard) |
| M7 failed poll sleeps idleSleep instead of backoff | killed (`TestPollTiming_RunSleepsWithinMaxBackoff`, `TestRepoll`) |

A first M4 attempt was a no-op edit (a struct tag) and survived for that reason. It was replaced with the real mutant above, which was killed.

## Proof run: `make test-stress` once, under the lock

`uptime` before `load average: 0.54, 1.09, 1.23`; after `1.20, 1.09, 1.21`. `exit=0`, 0 `503`s.

| Subtest | RR-WAKE audit (before) | WORKER-REPOLL (this run) |
|---|---|---|
| burst round_robin | 13.6 to 23.4 s | **12.859 s** (155.5/s) |
| burst fifo_pull | 9.0 to 9.7 s | 9.511 s |
| sat slots=1 round_robin | about 18 s, max/min 1.19 to 1.29 | **8.556 s**, max/min 1.02, busiest 8.4% |
| sat slots=1 fifo_pull | 6.05 s | 6.13 s, max/min 1.04 |
| sat slots=2 round_robin | about 10.7 s, max/min 1.09 to 1.18 | **7.598 s**, max/min 1.18, busiest 9.2% |
| sat slots=2 fifo_pull | 6.05 s, max/min 1.45 to 1.58 | 6.053 s, max/min 1.67, busiest 10.6% |

round_robin is now closer to fifo_pull (8.6 vs 6.1 s, 7.6 vs 6.1 s) but not equal; the rest of the gap is the pass round trip. fifo_pull drain times are unchanged. Its `slots=2` max/min of 1.67 is one run, a little above the audit's range. fifo_pull promises no spreading, and the stress test passed. This is one run, not a benchmark.

## Commands run + real output

- `go test -race -count=1 ./internal/worker/` (under the lock): `ok ... internal/worker 25.257s`
- `make gate` (under the lock): `PASS 870 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips`, `GATE PASSED`
- `make test-db` (under the lock): exit 0, 0 `--- FAIL`; `ok internal/storage/postgres 207.098s`, `ok internal/coordinator 7.692s`, `ok tests/integration 19.589s`, `ok tests/review 1.263s`
- `make test-security` (under the lock): exit 0, 84 `--- PASS`, 0 `--- FAIL`; `ok tests/faultinject 141.297s`, `ok tests/abuse 47.703s`
- `make test-docs` after the TASKS.md edit: `ok tests/docs`

## Known gaps / TODOs

- No real-clock test of the quick delays. The fake-clock tests check the order, and the stress run shows the effect.
- The multi-slot sleep that is already running is not woken (see design).

## Open questions for the orchestrator

1. Should the 200 ms sleep already running when another slot commits be woken (`slots > 1`)? Small, but adds a channel. Not done.
2. Tuning the delays (for example 5/10/20) is left to the audit's benchmark if wanted.

## Security review

- Load: the worst case is 3 extra polls per committed result, only from the worker that committed. Bounded by M2's test. A worker cannot be driven into a tight loop by the coordinator: 204s without commits give 200 ms sleeps (test b), and errors keep the backoff (test c, M3, M7; INV-17 test unchanged).
- Shutdown: `pollSleep` now honours ctx, which is strictly faster than before. Timers are stopped (`defer t.Stop()`).
- Concurrency: `repollsLeft` is atomic. A commit landing between Load and CAS just makes that sleep a full idle one (harmless). `-race` is clean.
- Not tested: the behaviour against a real coordinator under `fifo_pull` other than the stress run. Findings: none.
