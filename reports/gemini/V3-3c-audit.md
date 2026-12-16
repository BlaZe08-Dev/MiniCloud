Task: V3-3c-audit
Branch: agent/gemini/V3-3c-audit
Work tip (last commit before this report): 02e6f4a
Date: 2026-12-16

# Review V3-3c
Commit reviewed: `origin/agent/claude/V3-3c` at `21281ea` (work tip `a8174ec`; merged `origin/main` at `fdb6e70`)
Verdict: APPROVE

## Handoff claims re-run
- `flock ~/.minicloud-heavy.lock make gate`: `PASS 1044 SKIP 259 FAIL 0` (top-level; +10 from merged `origin/main` V3-3a), `DB COVERAGE OK: 807 database skips, each in exactly one target`, `GATE PASSED`.
- `flock ~/.minicloud-heavy.lock make test-db`: `EXIT=0`, `414` top-level PASS / `1195` total PASS lines (incl. subtests), `0` SKIP, `0` FAIL (`internal/storage/postgres 375.200s`, `internal/coordinator 8.359s`, `tests/integration 32.614s`, `tests/review 1.742s`).
- `make test-docker` (not in flock): `EXIT=0`, `41` top-level PASS / `65` total PASS lines (incl. subtests), `0` SKIP, `0` FAIL.
- Mutants reproduced in `~/mc-mut-gemini` (both failed cleanly):
  - M1 ignore `draining` field (`_ = body.Draining` in `internal/worker/client.go:647`) -> `FAIL` `TestDrain_StopsPollingAndResumes` (`drain_test.go:163`, `polls=3`) and `TestDrain_HeartbeatBody` (`drain_test.go:229`).
  - M4 `attemptEnded` does not wake (`case <-make(chan struct{}):` in `internal/worker/client.go:504`) -> `FAIL` `TestDrain_StopsPollingAndResumes` (`drain_test.go:168`, `timed out waiting for the drain wait`).

## Count explanation
- `make test-db` `1195` vs `414`: `414` counts top-level tests (`grep -c '^--- PASS'`), whereas `1195` counts all `--- PASS` lines including indented subtests (`grep -c -- '--- PASS'`).
- `make test-docker` `65` vs `41`: `41` counts top-level tests (`^--- PASS`), whereas `65` counts all `--- PASS` lines including subtests (`--- PASS`).

## Checklist summary
1. `sendHeartbeat` (`internal/worker/client.go:641-648`): missing `draining` -> `false`; unknown fields ignored; `{"status":"ACK"}` -> `false`; malformed body keeps prior `drainOn` state (safe choice: avoids un-draining a draining worker on a corrupted response).
2. `waitUndrained` (`client.go:485-510`): blocks on `resume`, `attemptEnded`, `ctx.Done()` — no busy loop, no poll while drained, wakes on undrain and attempt end. On `ctx.Done()` (including SIGTERM), releases `<-sem` and returns `false`, so `Run` drains and exits promptly without deadlock.
3. Log lines: `setDraining` (`client.go:465-479`) logs drain/undrain once per transition; `"worker drained and idle; safe to stop"` (`client.go:494-497`) logs once per drain when `running == 0` (which can only fall while waiting, even with multiple slots).
4. Running attempts, renewals, commits, and SIGINT/SIGTERM handling are untouched.
5. Restart while drained: worker polls until first heartbeat tick (`client.go:331`), but coordinator refuses assignment because `UpsertWorker` preserves `DRAINING` (`internal/storage/postgres/repository.go:487`, `internal/storage/inmemory.go`) and `Service.PollWork` (`internal/coordinator/service.go:546-550`) turns `ErrWorkerUnhealthy` for `DRAINING` into `ErrNoQueuedJobs` (204).
6. `TestDocker_Lifecycle_AgentDrain` (`internal/worker/docker_lifecycle_test.go:407-471`): control `drained=false` is falsifiable (asserts no container survives and no success result). Builder's "not checked" items noted (coordinator lease-expiry retry not shown; no Docker-level mutant run).
7. Mutants M1 and M4 reproduced above.
8. Counts explained above.
9. All three gates passed.

## Findings
None.

## Tests added
None (findings only). Full review in `docs/agents/reviews/V3-3c-audit.md`.
