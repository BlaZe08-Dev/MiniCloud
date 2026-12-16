Task: V3-3c2-audit
Branch: agent/gemini/V3-3c2-audit
Work tip (last commit before this report): d5e7812
Date: 2026-12-16

# Review V3-3c2
Commit reviewed: `origin/agent/claude/V3-3c2` at `424afec` (work tip `3ee53cd`; merged `origin/main` at `302ac86`)
Verdict: APPROVE

## Handoff claims re-run
- `flock ~/.minicloud-heavy.lock make gate`: `PASS 1047 SKIP 259 FAIL 0` (top-level; +10 from merged `origin/main` V3-3a), `DB COVERAGE OK: 810 database skips, each in exactly one target`, `GATE PASSED`.
- `flock ~/.minicloud-heavy.lock make test-db`: `EXIT=0`, `414` top-level PASS / `1198` total PASS lines (incl. subtests), `0` SKIP, `0` FAIL (`internal/storage/postgres 302.644s`, `internal/coordinator 7.530s`, `tests/integration 27.160s`, `tests/review 1.580s`).
- `make test-docker` (not in flock, `pgrep` clean): `EXIT=0`, `42` top-level PASS / `68` total PASS lines (incl. subtests), `0` SKIP, `0` FAIL (`TestDocker_Lifecycle_CapabilityRefresh/symlink=false` 6.02s, `symlink=true` 32.77s).
- Mutants reproduced in `~/mc-mut-gemini` (all 4 failed cleanly):
  1. Withdraw on 1 failure (`failures >= 1` in `internal/worker/container.go:103`) -> `FAIL` `TestContainerRefresh_HysteresisAndReporting` at `refresh_test.go:128`.
  2. Re-register every tick (`adv != accepted || true` in `internal/worker/container.go:133`) -> `FAIL` `TestContainerRefresh_HysteresisAndReporting` at `refresh_test.go:128`.
  3. Postgres `task_withdrawn` predicate off (`OR FALSE` in `internal/storage/postgres/assignment.go:197`) -> `FAIL` `TestConformance_WorkerDrain/TaskWithdrawn/keep=false` at `drain.go:124`.
  4. Docker reaper on every refresh (`if full || true` in `internal/worker/container.go:78`, via T1 wrapper) -> `FAIL` `TestDocker_Lifecycle_CapabilityRefresh/symlink=true` at `docker_lifecycle_test.go:765,770` (`attempt container running at withdrawal: false`, `the refresh removed the running attempt's container`).

## Checklist summary
1. **Reaper safety:** `Recheck` (`internal/executor/container/selfcheck.go:37`) passes `reap=false` to `selfCheck` (`selfcheck.go:41,105`), never calling `ReapStartup`. `runContainer` (`internal/worker/container.go:92-145`) is called once from `Agent.Run` (`internal/worker/client.go:320`); `registered` becomes `true` once on the first passing check (`ctx.Err() == nil`) and is never reset. `reapLoop` calls only `ReapExpired`.
2. **Registry:** `a.registry.Register(t)` and `wg.Go(func() { a.reapLoop(ctx, t) })` run only inside `if !registered` (`container.go:110-114`).
3. **Hysteresis & `accepted`:** 1 pass advertises, 2 consecutive failures withdraw (`container.go:103-117`); `accepted` updates only on `a.register(ctx) == nil` (`container.go:133-141`); heartbeat/poll 404 re-registrations lock `a.mu` (`client.go:567`) and read `a.advertised.Load()` via `supportedTasks()`.
4. **Goroutine lifecycle:** Starts only when `ContainerTask` is non-nil (`container.go:51-58`), uses `a.clock.NewTimer` (`container.go:125`) with first tick one interval after startup `pass()`, stops on `ctx.Done()`, `Run` waits via `stop(); wg.Wait()` (`container.go:144`).
5. **Config:** `MINICLOUD_WORKER_CONTAINER_RECHECK_INTERVAL` (`internal/config/config.go:202-206,248-255`): default `5m`, range `30s` to `1h`, read only when `MINICLOUD_WORKER_CONTAINER_ENABLED` is true, errors name the setting.
6. **Revoke predicate:** Both `internal/storage/postgres/assignment.go:190-198` and `internal/storage/inmemory_assignment.go:138-143` revoke `task_withdrawn` without counting a lapse and order `worker_unhealthy` before `task_withdrawn`. Old workers see no response change.
7. **Docker test deviation:** `TestDocker_Lifecycle_CapabilityRefresh` (`internal/worker/docker_lifecycle_test.go:760-776`) checks withdrawal and `lcRunning` before restoring the symlink, proving (a) withdrawal while running and (b) container not removed; control (b) remains falsifiable (reproduced above).
8. **Renamed log line:** No doc, runbook, or test still uses `"container task enabled: self-check passed"`.
9. **`AdvertisedTasks` note:** `internal/executor/container/selfcheck.go:170-177` is unused in production (test callers only).

## Findings
- **F-V3-3c2-audit-1** (minor, confirmed by code reading): `internal/storage/storagetest/drain.go` does not test a worker that is simultaneously non-`HEALTHY` and missing the reserved job's task to verify `worker_unhealthy` takes precedence over `task_withdrawn`.

## Attacks attempted that did NOT find issues
- Forcing `ReapStartup` after first advertisement, dropping withdrawal state on failed `register`, bypassing Postgres `task_withdrawn` revocation, and running startup reaper on Docker refresh.

## Tests added
None (findings only). Full review in `docs/agents/reviews/V3-3c2-audit.md`.
