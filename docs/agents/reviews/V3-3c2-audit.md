# Review V3-3c2

Commit reviewed: `origin/agent/claude/V3-3c2` at `424afec` (work tip `3ee53cd`; audited diff `origin/agent/claude/V3-3c...origin/agent/claude/V3-3c2`, merged with `origin/main` at `302ac86`)
Verdict: APPROVE

## Summary

V3-3c2 implements capability refresh without restart per ADR-0026 Section 8a and Section 11. All 11 audit checks passed. One minor test-coverage finding is recorded (`F-V3-3c2-audit-1`: no test exercises a worker that is simultaneously non-HEALTHY and missing the reserved job's task to verify `worker_unhealthy` takes precedence over `task_withdrawn`). No blocker or major findings.

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `make gate` passes | `flock ~/.minicloud-heavy.lock make gate` | `PASS 1047 SKIP 259 FAIL 0`, `DB COVERAGE OK: 810 database skips, each in exactly one target`, `GATE PASSED` (1047 vs 1037 due to merged `origin/main` V3-3a tests) | yes |
| `make test-db` passes | `flock ~/.minicloud-heavy.lock make test-db` | `EXIT=0`, 414 top-level PASS / 1198 total PASS lines (incl. subtests), 0 SKIP, 0 FAIL (`internal/storage/postgres 302.644s`, `internal/coordinator 7.530s`, `tests/integration 27.160s`, `tests/review 1.580s`) | yes |
| `make test-docker` passes | `make test-docker` (not in flock, `pgrep` clean) | `EXIT=0`, 42 top-level PASS / 68 total PASS lines (incl. subtests), 0 SKIP, 0 FAIL (`TestDocker_Lifecycle_CapabilityRefresh/symlink=false` 6.02s, `symlink=true` 32.77s) | yes |
| Mutant: withdraw on 1 failure | `sed` `failures >= 1` in `internal/worker/container.go`, `go test -race -count=1 -run '^TestContainerRefresh_HysteresisAndReporting$' ./internal/worker/` | `FAIL` at `refresh_test.go:128` (`registrations [[... container] [...] [... container] [...]], want exactly two`) | yes |
| Mutant: re-register every tick | `sed` `(adv != accepted \|\| true)` in `internal/worker/container.go`, `go test -race -count=1 -run '^TestContainerRefresh_HysteresisAndReporting$' ./internal/worker/` | `FAIL` at `refresh_test.go:128` (`registrations [[... container] x5 [...]], want exactly two`) | yes |
| Mutant: Postgres `task_withdrawn` predicate off | `sed` `OR FALSE` in `internal/storage/postgres/assignment.go`, `go test -v -count=1 -run '^TestConformance_WorkerDrain/TaskWithdrawn$' ./internal/storage/postgres/` | `FAIL` at `drain.go:124` (`withdrawn task: want one revoke without a lapse, got {... Revoked:0 ...}`) | yes |
| Mutant: Docker reaper on every refresh | `sed` `if full \|\| true {` in `internal/worker/container.go`, T1 wrapper `-test.run=^TestDocker_Lifecycle_CapabilityRefresh$` | `FAIL` at `docker_lifecycle_test.go:765,770` (`attempt container running at withdrawal: false`, `the refresh removed the running attempt's container`) | yes |

## Checklist verification (file:line evidence)

1. **Reaper safety:** Confirmed by code reading. `Recheck` (`internal/executor/container/selfcheck.go:37`) calls `selfCheck(ctx, nodeReporting, false)` (`selfcheck.go:41,105`), never calling `ReapStartup`. `runContainer` (`internal/worker/container.go:92-145`) is called once via `startContainer` (`container.go:71`) from `Agent.Run` (`internal/worker/client.go:320`). Local `registered` starts `false` (`container.go:95`), is set to `true` only once when `check(ctx, !registered)` succeeds with `ctx.Err() == nil` (`container.go:98-114`), and is never reset even across withdrawals and re-adds. `reapLoop` (`container.go:149-162`) calls only `ReapExpired`. `AdvertisedTasks` has no production callers.
2. **Registry & deadline reaper:** `a.registry.Register(t)` and `wg.Go(func() { a.reapLoop(ctx, t) })` execute inside `if !registered` (`internal/worker/container.go:110-114`), so the task is added once, never removed, and `reapLoop` starts once.
3. **Hysteresis & `accepted` tracking:** `advertised` becomes `true` after 1 pass (`container.go:109-117`) and `false` after 2 consecutive failures (`container.go:103-106`). `accepted` starts at startup `a.advertised.Load()` (`container.go:120`) and updates only after `a.register(ctx)` succeeds (`container.go:133-141`); failed `register` logs `"capability change not reported; retried next tick"` and retries next tick. Heartbeat 404 (`client.go:656-662`) and poll 404 (`client.go:695-700`) call `a.register(ctx)`, which locks `a.mu` (`client.go:567-568`) and reads `a.supportedTasks()` -> `a.advertised.Load()` (`container.go:181-187`), preventing bad interleaving.
4. **Goroutine lifecycle:** `startContainer` returns a no-op `wait` if `ContainerTask` returns `nil` (`container.go:51-58`). `runContainer` uses `a.clock.NewTimer(interval)` (`container.go:125`) with the first tick one interval after the synchronous startup `pass()` (`container.go:119-131`), stops on `ctx.Done()`, and `Agent.Run` waits via `defer a.startContainer(ctx, node != nil)()` (`client.go:320`) calling `stop(); wg.Wait()` (`container.go:144`). Clean under `-race`.
5. **Config:** `MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL` (`internal/config/config.go:202-206,248-255`): default `5m`, range `30s` to `1h`, read only in `loadWorkerContainer` after `MINICLOUD_WORKER_CONTAINER_ENABLED` is true (`config.go:230-233`), error names the setting (`config.go:253`).
6. **Revoke predicate:** Both `internal/storage/postgres/assignment.go:190-198` and `internal/storage/inmemory_assignment.go:138-143` revoke `task_withdrawn` without counting a lapse and check `worker_unhealthy` before `task_withdrawn`. Old workers see no response change. See `F-V3-3c2-audit-1` below for the missing combined-condition test.
7. **Docker test deviation:** `TestDocker_Lifecycle_CapabilityRefresh` (`internal/worker/docker_lifecycle_test.go:715-789`) asserts `len(got) == 2 && !slices.Contains(got[1], container.TaskName)` and `lcRunning("mc-" + a.AttemptID)` *before* restoring the symlink (`docker_lifecycle_test.go:760-776`). It proves (a) withdrawal occurred while the container ran and (b) the refresh did not remove the container. Control (b) remains falsifiable (reproduced above).
8. **Renamed log line:** Grepped repository for `"container task enabled"`: no doc, runbook, or test still uses `"container task enabled: self-check passed"`.
9. **`AdvertisedTasks` note:** `AdvertisedTasks` (`internal/executor/container/selfcheck.go:170-177`) is unused in production (test-only callers in `selfcheck_test.go` and `docker_lifecycle_test.go`).

## Findings

- **F-V3-3c2-audit-1** (minor, confirmed by code reading): `internal/storage/storagetest/drain.go` tests `TaskWithdrawn` on a `HEALTHY` worker and `DrainedRegainsTaskStaysDraining` on a `DRAINING` worker, but does not test a worker that is both non-`HEALTHY` (e.g. `UNHEALTHY` or `DRAINING`) AND missing the reserved job's task (`supported_tasks` without `container`) to exercise the `CASE` / `if-else` precedence (`worker_unhealthy` over `task_withdrawn`).
  - Suggested fix: Add a subtest in `RunWorkerDrainConformance` (or a follow-up) where an `UNHEALTHY` worker without `container` in `supported_tasks` holds a `container` reservation and verify `assignment_revoked` records `reason: "worker_unhealthy"`.

## Attacks attempted that did NOT find issues

- Tried to force `ReapStartup` after first advertisement via `Recheck` or refresh loop (blocked by `!registered` and `Recheck` passing `reap=false`).
- Tried to trigger redundant registration or lose withdrawal state on failed `register` (blocked by `accepted = adv` only on `err == nil`).
- Tried to bypass `task_withdrawn` revocation in Postgres (`OR FALSE` mutant caught by `TestConformance_WorkerDrain/TaskWithdrawn/keep=false`).
- Tried to run startup reaper on refresh in Docker test (`if full || true` mutant caught by `TestDocker_Lifecycle_CapabilityRefresh/symlink=true`).

## Tests added

None (findings only).
