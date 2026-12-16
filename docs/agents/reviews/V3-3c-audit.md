# Review V3-3c

Commit reviewed: `origin/agent/claude/V3-3c` at `21281ea` (work tip `a8174ec`; merged with `origin/main` at `fdb6e70`)
Verdict: APPROVE

## Summary

V3-3c implements agent-side drain awareness per ADR-0026 Sections 7.3, 7.4, 11, and 12. All 9 audit checks passed with no blocker, major, or minor findings.

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `make gate` passes | `flock ~/.minicloud-heavy.lock make gate` | `PASS 1044 SKIP 259 FAIL 0`, `DB COVERAGE OK: 807 database skips, each in exactly one target`, `GATE PASSED` (1044 vs 1034 due to merged `origin/main` V3-3a tests) | yes |
| `make test-db` passes | `flock ~/.minicloud-heavy.lock make test-db` | `EXIT=0`, `414` top-level PASS / `1195` total PASS lines (incl. subtests), `0` SKIP, `0` FAIL (`internal/storage/postgres 375.200s`, `internal/coordinator 8.359s`, `tests/integration 32.614s`, `tests/review 1.742s`) | yes |
| `make test-docker` passes | `make test-docker` (not in flock) | `EXIT=0`, `41` top-level PASS / `65` total PASS lines (incl. subtests), `0` SKIP, `0` FAIL | yes |
| Mutant M1: ignore `draining` field | `sed` `_ = body.Draining` in `internal/worker/client.go`, `go test -race -count=1 -run '^(TestDrain_StopsPollingAndResumes\|TestDrain_HeartbeatBody)$' ./internal/worker/` | `FAIL` `TestDrain_StopsPollingAndResumes` (`drain_test.go:163`: polled, `polls=3`) and `TestDrain_HeartbeatBody` (`drain_test.go:229`: `draining=false, want true`) | yes |
| Mutant M4: `attemptEnded` does not wake | `sed` `case <-make(chan struct{}):` in `internal/worker/client.go`, `go test -race -count=1 -run '^TestDrain_StopsPollingAndResumes$' ./internal/worker/` | `FAIL` `TestDrain_StopsPollingAndResumes` (`drain_test.go:168`: `timed out waiting for the drain wait`) | yes |

## Count explanation (`1195` vs `411–414` and `65` vs `41`)

- `make test-db`: `414` is the count of top-level tests (`grep -c '^--- PASS'`), while `1195` is the count of all `--- PASS` lines including indented subtests (`grep -c -- '--- PASS'`, e.g. `    --- PASS: ...`).
- `make test-docker`: `41` is the count of top-level tests (`grep -c '^--- PASS'`), while `65` is the count of all `--- PASS` lines including subtests (`grep -c -- '--- PASS'`).

## Checklist verification (file:line evidence)

1. **`sendHeartbeat` decoding (`internal/worker/client.go:641-648`):** Decodes `struct { Draining bool \`json:"draining"\` }` via `json.NewDecoder(io.LimitReader(resp.Body, MaxPollResponseBytes)).Decode(&body)`. Missing `draining` defaults to `false`; unknown fields are ignored; `{"status":"ACK"}` parses as `false`. On decode error, `setDraining` is skipped so the prior `drainOn` state is preserved — this is the safe choice: a corrupted heartbeat response neither un-drains a draining worker (preventing unwanted poll churn) nor falsely drains a healthy one.
2. **`waitUndrained` (`internal/worker/client.go:485-510`):** Called immediately after `acquireSlot(ctx, sem)` (`client.go:337`). Blocks on `select { case <-resume: ... case <-a.attemptEnded: case <-ctx.Done(): <-sem; return false }`: no busy loop, no poll while drained, wakes on undrain (`close(a.resume)` in `setDraining(false)` at `client.go:477`) and on attempt end (`a.attemptEnded <- struct{}{}` in `runAttempt` at `client.go:451-454`). On `ctx.Done()` (including SIGTERM), `<-sem` releases the slot token (non-blocking because `waitUndrained` holds the token it just acquired and `sem` has capacity `TotalSlots`) and returns `false`, so `Run` logs shutdown, runs `a.drain(&attempts)`, and returns `nil` promptly (`client.go:337-340`). No deadlock.
3. **Log lines:** `setDraining` (`client.go:465-479`) returns early when `on == a.drainOn`, so `"worker drained by the coordinator; running attempts continue"` and `"worker undrained by the coordinator; polling resumes"` log once per transition. `"worker drained and idle; safe to stop"` (`client.go:494-497`) is gated by `!idleLogged && a.running.Load() == 0`, with `idleLogged` reset on `<-resume`. Because only the poll loop starts attempts (incrementing `a.running` before launching), `a.running` can only fall while the loop waits in `waitUndrained`, including with `TotalSlots > 1`.
4. **Running attempts & shutdown:** Renewals, commits, declines, and SIGINT/SIGTERM handling are untouched.
5. **Restart while drained:** Confirmed: `Agent.Run` calls `a.register(ctx)` (`client.go:323`) and starts `heartbeatTicker := time.NewTicker(a.cfg.HeartbeatInterval)` (`client.go:331`), which fires one interval later, so `drainOn` starts `false` and the worker polls until the first heartbeat tick. It **cannot** be assigned anything in that window: `UpsertWorker` preserves `DRAINING` (`internal/storage/postgres/repository.go:487`, `internal/storage/inmemory.go`), `DispatchNextJob` / `ClaimForPoll` reject non-`HEALTHY` workers with `ErrWorkerUnhealthy`, and `Service.PollWork` (`internal/coordinator/service.go:546-550`) converts `ErrWorkerUnhealthy` for a `DRAINING` worker into `domain.ErrNoQueuedJobs` (HTTP 204).
6. **Docker test (`internal/worker/docker_lifecycle_test.go:407-471`):** `TestDocker_Lifecycle_AgentDrain/drained=false` is falsifiable: it cancels `ctx` mid-run, asserts no container survives (`lcExists("mc-"+a.AttemptID)`), and fails if any result has `error == ""`. Noted from builder's report: lease-expiry retry after `drained=false` is coordinator behaviour (not shown by the fake coordinator), and no Docker-level mutant was run (unit M1–M4 were run).
7. **Mutants:** M1 and M4 reproduced above (both failed cleanly).
8. **Counts:** Explained above.
9. **Gates:** All three passed (`make gate`, `make test-db`, `make test-docker`).

## Findings

None.

## Attacks attempted that did NOT find issues

- Ignored `draining` field (M1) and dropped `attemptEnded` wakeup (M4), both caught by `TestDrain_StopsPollingAndResumes` and `TestDrain_HeartbeatBody`.
- Checked `waitUndrained` slot token release on `ctx.Done()` for deadlock; token is released before returning `false`.
- Checked restart-while-drained window against `UpsertWorker` and `Service.PollWork`; coordinator refuses assignment and returns 204.

## Tests added

None (findings only).
