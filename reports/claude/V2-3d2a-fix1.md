Task: V2-3d2a-fix1 (the job view must not wait on the service lock)
Branch: agent/claude/V2-3d2a
Base: `7097fd9` (V2-3d2a report)
Work tip (last commit before this report): 1eda4a3
Date: 2026-12-06

**Summary.** Fixed on `agent/claude/V2-3d2a`. The four placement settings request paths read now have their own `settingsMu` (RWMutex); `UnplaceableTimeout`, the memory check in `SubmitJobWithRequirements` and the copy in `DeclineAttempt` take it instead of `s.mu`. The only difference in the set of methods that take `s.mu`, base `b7016e3` against the tip, is the new startup setter `SetMaxDeclines`. **Gates:** `make gate` PASS 757 / SKIP 216 / FAIL 0, `DB COVERAGE OK: 554` (before the edit 754/215/0 and 553; +3 tests, +1 database test); `make test-db` 332/0/0 (before 331); `make test-security` 84/0/0; `make test-compat` v1.3.0 and v1.2.0 pass (URL exported); `-race -count=20` on `internal/api`, `internal/coordinator`, `cmd/coordinator` and the new PostgreSQL case pass. **Mutants:** 4, all killed on the first run. Labels: **[Decided]** = the brief; **[Proposed]** = my choice. Pushed.

## Commits

- `b84e380` fix(coordinator): placement settings the request paths read get their own lock; tests for the lock, the race and the undelivered attempt
- `5b50ccb` test(storage): say the not_before case is defence in depth
- `1eda4a3` test(storage): the Service wrapper keeps the assignment, staleness and unplaceable interfaces

## The fix [Decided]

`Service.settingsMu sync.RWMutex` guards `placementMemory`, `placementCooldown`, `unplaceableTimeout`, `maxDeclines`. Writers (`SetPlacementSettings`, `SetMaxDeclines`) take `s.mu` then `settingsMu`, so readers that already hold `s.mu` (the poll, the assignment pass, `pushPlacementLocked`, `sweepUnplaceable`, `assignmentLocked`) stay correct untouched. Readers without `s.mu` take `settingsMu.RLock()`, copy the value and release before any repository call: `UnplaceableTimeout`, the memory-configured check, the copy in `DeclineAttempt`. I found no other reader on a request path that does not need `s.mu`.

## Methods that take `s.mu` (base `b7016e3` and tip)

Same set on both, except the one marked: `AssignmentSettings`, `CancelJob`, `CommitResult`, `DefaultMaxAttempts`, `DispatchPolicy`, `NewLeaseSweeper`, `PollWork`, `RegisterWorker`, `SetAssignmentSettings`, `SetClock`, `SetDefaultMaxAttempts`, `SetDispatchPolicy`, `SetGracePeriods`, `SetLeaseDuration`, `SetPlacementSettings`, `SetSweepRandom`, `sweepUnplaceable`, the assignment loop body. **Added: `SetMaxDeclines`**, a startup setter (called once by `applyPlacementConfig`), not a request path. `GetJob`, `ListAttempts`, `RenewLease`, `DeclineAttempt`, `UnplaceableTimeout` and `SubmitJobWithRequirements` take no `s.mu`. [Decided]

**Finding while testing.** The HTTP submit handler calls `DefaultMaxAttempts()` on every request, and that takes `s.mu` on the base too. So `POST /v1/jobs` already waited behind a slow poll before V2-3d2a; this fix does not change it, and the 201 reply cannot meet "within 1 second" through HTTP. The test checks the service path (`SubmitJobWithRequirements`) and the getter directly. [Proposed] A follow-up could make `DefaultMaxAttempts` lock-free the same way (it is set only at startup); I did not, it is outside the brief.

## Tests

- `TestService_JobViewAndDecline_DoNotWaitOnTheServiceLock` (`internal/api`, in memory): a poll blocks inside `DispatchNextJob` (holding `s.mu`); then `GET /v1/jobs/{id}` answers within 1 s with `fails_at` = `since` + 90 min; `SubmitJobWithRequirements` returns within 1 s; a decline reaches the repository (spy counts it) within 1 s; the poll is released and waited for. `-race -count=20` passes.
- `TestService_PlacementSettings_ConcurrentReadWrite`: `SetMaxDeclines` and `SetPlacementSettings` against `UnplaceableTimeout`, submit and decline in parallel; meaningful under `-race`.
- `TestService_PollNodeReadFails_SweeperReclaimsTheUndeliveredAttempt` (memory) and `TestPostgres_Wire_PollNodeReadFails_...` (PostgreSQL), one shared wire case: the poll is a bare 500; the claim is committed (RUNNING, one RUNNING attempt); after the lease expiry `SweepExpiredLeases` marks it LOST with `LEASE_EXPIRED`, the job is RETRYING, events exactly `JOB_SUBMITTED, JOB_QUEUED, JOB_DISPATCHED, LEASE_EXPIRED, JOB_RETRYING`. The harness can move the lease clock on both backends. It calls the repository sweep, not the Service sweeper tick (no grace logic involved). The gap named in the V2-3d2a report is closed.
- The Service in the wire cases now sees the repository through a wrapper that fails the node read on demand. My first version hid `AssignmentRepository`, so the round-robin wire cases failed in the gate (`dispatch policy round_robin needs an assignment-capable repository`); the wrapper now forwards all interfaces the Service asserts (assignment, staleness, unplaceable, placement). The first gate run of this fix had that one failure (PASS 756 / FAIL 1); fixed, then 757/216/0.

## Mutants (one literal patch each, throwaway worktree, removed)

| Mutant | Result |
|---|---|
| `UnplaceableTimeout` takes `s.mu` | KILLED (`GET job did not answer within 1s`) |
| memory-configured read in submit takes `s.mu` | KILLED |
| `DeclineAttempt` takes `s.mu` for the copy | KILLED |
| `SetMaxDeclines` writes without `settingsMu` | KILLED (`DATA RACE` under `-race`; the cap test alone has no concurrency, so the race test is what kills it) |

No first-run survivors.

## Decisions of the brief applied [Decided: orchestrator]

1. `unplaceable.detail` stays; no code change. Known gap: a coordinator restarted from local-only to non-local-only while a worker that has not re-registered keeps its old `node_id` can still show node-derived `detail` on the public routes.
2. `fails_at` uses the limit in force now: kept. 3. Harness clock: unchanged. 4. The forced-`not_before` case now says in a comment that it is defence in depth (a claim clears `not_before`).

## Commands (real results)

Before the edit: as the V2-3d2a report. After: `make gate` PASS 757 / SKIP 216 / FAIL 0, DB coverage 554; `make test-db` 332/0/0; `make test-security` 84/0/0; `make test-compat` v1.3.0 and v1.2.0 PASS; `-race -count=20` ok for `internal/api` (272 s), `internal/coordinator`, `cmd/coordinator` and the PostgreSQL case. No known flake appeared. `make test-outage`: pending: owner.

## Known gaps and not checked

- The local-only to non-local-only edge above; `POST /v1/jobs` still waits on `s.mu` through `DefaultMaxAttempts` (as on the base); the sweep in the new case is the repository call, not the Service sweeper tick; no latency numbers were measured, the test only shows "answers within 1 s while the lock is held".
