Task: V2-3d1 audit (ADR-0023 slice 4: decline in storage)
Branch: agent/gemini/V2-3d1-audit
Work tip (last commit before this report): dae2382
Date: 2026-12-06

# Review V2-3d1

Commit reviewed: `8472e1e` (`Merge pull request #90 from BlaZe08-Dev/agent/claude/V2-3d1`) [Decided]
Verdict: **PASS with findings** (0 Blocker, 0 Major, 3 Minor, 1 Info; 0 fix rounds required for V2-3d1 storage). [Proposed]

## Findings

- **F-V2-3d1-audit-1** (Minor, `scripts/test-compat.sh:22-26`, executed): No length cap in the `case "$TAG"` validation. A 5000-character ASCII tag (`aaaa...`) passes the `case` check (exits `0` when `MINICLOUD_TEST_DATABASE_URL` is unset, or reaches `git rev-parse` and exits `1` when set) instead of exiting `2` as Attack 11 specifies (`all must exit 2 with nothing created`). All 13 other hostile values (empty, `-v1`, `--help`, newline, newline + command, tab, CR, `$(...)`, backticks, space, UTF-8 letter, Unicode digit, zero-width space) exited `2` with nothing created. Suggested fix: add a length check (e.g. `[ "${#TAG}" -le 64 ] || exit 2`) before the `case` or `git rev-parse`. [Decided]
- **F-V2-3d1-audit-2** (Minor, `internal/storage/storagetest/decline.go`, executed): Mutation survivor `own-2-cancel-writes-waiting` — mutating `if outcome == domain.DeclineRequeue` to `if outcome == domain.DeclineRequeue || outcome == domain.DeclineCancel` in `internal/storage/postgres/decline.go` survived `TestConformance_Decline_CancelRequestedCancels` because `waiting_since` is not asserted to remain unchanged/NULL on cancel. Suggested fix: assert `waiting_since` is not updated in `CancelRequestedCancels` and `CancelWinsOverTheCap`. [Decided]
- **F-V2-3d1-audit-3** (Minor, `internal/storage/storagetest/decline.go`, executed): Mutation survivor `own-4-not-before-kept` — omitting `not_before = NULL` in `internal/storage/postgres/decline.go` `UPDATE jobs` survived `TestConformance_Decline_Requeue` because `DispatchNextJob`/`DispatchJob` already clears `not_before` at claim. Suggested fix: if `not_before = NULL` is a defensive invariant on requeue, force a non-NULL `not_before` before `DeclineAttempt` in a conformance case or remove the redundant write. [Decided]
- **Info** (`tests/internal/sectest/invariants.go:40`, confirmed by code reading): `len(atts) > j.MaxAttempts` in the security test invariant helper does not yet subtract `DECLINED` attempts; V2-3d2 will need to update this when `/decline` is wired to the API (same category as `cmd/mc/failure.go:20` noted by the builder). [Decided]

## Attacks 1 to 13

1. **Error parity with `CommitAttempt`**: Differential probes (`TestAudit_V23d1_InMemory_ErrorParityWithCommitAttempt`, `TestAudit_V23d1_Postgres_ErrorParityWithCommitAttempt`) across `unknown_job`, `terminal_completed_running_attempt`, `terminal_cancelled_running_attempt`, `terminal_failed_closed_attempt`, `terminal_unknown_attempt`, `lost_attempt`, `lost_and_superseded_attempt`, `superseded_attempt`, `not_running_current_attempt`, `wrong_token`, `wrong_worker`, and `unknown_attempt_on_running_job` match `CommitAttempt` on both backends except for the documented Q1 difference (no `DIAGNOSTIC_LATE_RESULT` for `LOST` or closed terminal attempts). Nothing found. [Decided]
2. **Terminal job**: Declining a `SUCCEEDED` or `CANCELLED` job with a still-`RUNNING` current attempt closes it (`LOST` or `CANCELLED`), writes one `DIAGNOSTIC_LATE_RESULT`, and returns `ErrJobAlreadyTerminal`; a second call writes nothing. Nothing found. [Decided]
3. **Cap and cancel**: Probes (`TestAudit_V23d1_*_Cap20_AndInvalidMaxDeclines` + `storagetest/decline.go` caps 1, 2, 5) verify cap 1, 2, 5, 20 fail at the exact cap across workers and past cool-down, `CANCEL_REQUESTED` beats the cap, `max_declines < 1` (`0`, `-1`) returns `ErrInvalidRequest`, and zero `results` rows are written. Nothing found. [Decided]
4. **Used attempts**: Independent grep over `internal/`, `cmd/`, `tests/` (`attempt_no|AttemptNo|MaxAttempts|max_attempts`) confirms only the four sites (`postgres/repository.go:CommitAttempt`, `inmemory.go:CommitAttempt`, `postgres/leases.go:applySweep`, `inmemory.go:sweepAttemptLocked`) decide retry budgets or backoffs (`cmd/mc/failure.go:20` is display-only; `tests/internal/sectest/invariants.go:40` is a test helper for V2-3d2). `TestUsedAttempts_BudgetAndBackoff` passes on both backends. Nothing found. [Decided]
5. **Locks and races**: `TestAudit_V23d1_InMemory_ConcurrentDeclineCancelSweepClaim` (`-race -count=20`, 1.140s) and `TestAudit_V23d1_Postgres_ConcurrentDeclineCancelSweepClaimPassRegister` + `TestPostgresRepository_DeclineAttempt_*` (`-race -count=20 -p 1`, 31.480s) passed 20/20 with zero hangs, zero `40P01`, and zero lock timeouts. Nothing found. [Decided]
6. **End-to-end cycle**: `TestAudit_V23d1_*_EndToEndCycle*` verified submit with memory requirement -> `AssignQueuedJobs` -> `DispatchNextJob` -> `DeclineAttempt(memory)` -> `waiting_since` set, four unplaceable columns NULL, cool-down blocks another worker on the same node (`w1b` gets `ErrNoQueuedJobs`), second worker claims with `attempt_no = 2`, second decline hits cap -> `FAILED`. Nothing found. [Decided]
7. **Event rows (Q2)**: Grep of `FromState|ToState|from_state|to_state` across `internal/api/`, `cmd/`, `tests/` returned zero matches; `ListJobEvents` is not exposed in `internal/api/` or `cmd/` yet. Core docs (`docs/schema.md`, `docs/state-machine.md`) do not require a strict 1-to-1 chain across multiple events emitted by one transaction. Nothing found. [Decided]
8. **Late-result rule (Q1)**: Verified by differential probes (`TestAudit_V23d1_*_ErrorParityWithCommitAttempt`) that replayed declines on terminal jobs and `LOST` attempts write zero `job_events` rows (event count before == after). Nothing found. [Decided]
9. **Cool-down predicate (Q4)**: Both `postgres/admission.go:134` and `inmemory_placement.go:72` call `domain.Admit`. Mutating `postgres/admission.go` to pass `Declines: nil` killed `TestConformance_Decline_CooldownMemoryBlocksEveryWorkerOfTheNode`. On PostgreSQL, `TestAudit_V23d1_Postgres_EndToEndCycleCooldownAndEdges` proves `clock_timestamp()` strictly past `Cooldown` admits `w1b`, though it cannot hit exact equality (`>` vs `>=`) against `clock_timestamp()`. Nothing found. [Decided]
10. **The flaky integration test (Q3)**: `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` `-race -count=50`:
    - Base `884c6b0` (no load): 0/50 failures (`ok 3.141s`)
    - Merge `8472e1e` (no load): **1/50 failure** (`job_40`: `worker_lease_e2e_test.go:274: job RUNNING attempt RUNNING, want RETRYING/LOST after the worker gave up and the lease lapsed`)
    - Base `884c6b0` (12 `yes > /dev/null` loops): 0/50 failures (`ok 4.162s`)
    - Merge `8472e1e` (12 `yes > /dev/null` loops): 0/50 failures (`ok 4.153s`)
    By code reading, `8472e1e` only added `declinedCountLocked` inside `sweepAttemptLocked` after `lease_expires_at <= now`, which was never reached for `job_40`; the failure is a pre-existing timing race in `worker_lease_e2e_test.go:248-256` (`waitFor` checks `r.clk.Pending() >= 3` without synchronizing with in-flight `/renew` HTTP handlers). [Decided]
11. **Part 0**: 13 of 14 hostile `COMPAT_TAG` values exited `2` with nothing created; the 5000-char tag passed the `case` check (finding **F-V2-3d1-audit-1**). `LC_ALL=C` in `scripts/test-compat.sh:21` is unexported, so it forces ASCII byte ranges in bash's `case` glob but does not affect child processes (`grep`, `tr`, `sed`, `psql`). No other `Set*` setters exist on `postgres.Repository` or `InMemoryRepository`. `make test-compat` passed for `v1.3.0` and `v1.2.0`. [Decided]
12. **Query cost**: Seeded 10,000 jobs and 100,000 attempts (30 `DECLINED`) in a temporary schema on `minicloud_gemini_test` (one run on this machine):
    - `declinedCountTx` (3 DECLINED): `Index Only Scan using idx_attempts_declined`, `Execution Time: 0.066 ms`, `Buffers: shared hit=4`.
    - `declinedCountTx` (0 DECLINED): `Index Only Scan using idx_attempts_declined`, `Execution Time: 0.062 ms`, `Buffers: shared hit=1`.
    - `CommitAttempt` locks: `jobs_pkey` `0.029 ms`, `attempts_pkey` `0.024 ms`.
    - Sweep candidate scan (`idx_attempts_lease_expiry`): `0.992 ms`.
    Nothing found. [Decided]
13. **Edges**: `probe_unknown` without a node writes `node_id: null` in `JOB_DECLINED`; unknown reason returns `ErrInvalidRequest` and writes nothing; odd job/worker IDs (`job:odd/1#a`, `w:odd/1#a`) behave identically on both backends. Nothing found. [Decided]

## Answers on Q1 to Q4

- **Q1 (Agree)**: Writing nothing for `LOST` attempts and replayed declines matches ADR-0023 Section 7.1 and prevents unauthenticated/replayed declines from growing `job_events`. [Proposed]
- **Q2 (Agree)**: Recording the transaction's pre- and post-state on `JOB_DECLINED` (`RUNNING -> FAILED`, `CANCEL_REQUESTED -> CANCELLED`) has no conflicting consumer in `internal/api/`, `cmd/`, or `tests/`. [Proposed]
- **Q3 (Agree)**: Do not add `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` to the known-flake list on one failure; it is a pre-existing timing race in `worker_lease_e2e_test.go` (`1/50` on `8472e1e`, `0/50` on `884c6b0`, `0/50` under 12-core load) that should be fixed in the test harness rather than masked. [Proposed]
- **Q4 (Agree)**: Both backends call `domain.Admit`; proving `>` vs `>=` in-memory with the injected clock covers the shared predicate, and PostgreSQL tests prove the window admits once `clock_timestamp()` passes `Cooldown`. [Proposed]

## Mutant table (throwaway worktree `~/mc-mut-gemini/wt`, removed)

| # | Mutant | Killing test | Result |
|---|---|---|---|
| V5 | `declines >= maxDeclines` -> `>` | `TestResolveDecline_Table` | KILLED |
| V6a | PG `CommitAttempt` `used = attNo` | `TestUsedAttempts_BudgetAndBackoff/CommitAttempt/*` | KILLED |
| V6b | PG `applySweep` `used = attemptNo` | `TestUsedAttempts_BudgetAndBackoff/LeaseSweeper/*` | KILLED |
| V6c | Mem `CommitAttempt` `used = att.AttemptNo` | `TestUsedAttempts_BudgetAndBackoff/CommitAttempt/*` | KILLED |
| V6d | Mem `sweepAttemptLocked` `used = att.AttemptNo` | `TestUsedAttempts_BudgetAndBackoff/LeaseSweeper/*` | KILLED |
| V7 | PG decline increments `assignment_lapses` | `TestConformance_Decline_NotALapse` | KILLED |
| V13a | `DeclineMemory` checks `WorkerID` instead of `NodeID` | `TestConformance_Decline_CooldownMemoryBlocksEveryWorkerOfTheNode` | KILLED |
| V13b | `DeclineProbeUnknown` checks `NodeID` instead of `WorkerID` | `TestConformance_Decline_CooldownProbeUnknownBlocksOnlyTheWorker` | KILLED |
| cap-beats-cancel | `ResolveDecline` checks cap before `StateCancelRequested` | `TestResolveDecline_Table` | KILLED |
| results-row-on-cap | PG `DeclineCap` inserts `results` row | `TestConformance_Decline_CapFailsTheJobAndNotOneEarlier` | KILLED |
| terminal-no-late-close | PG `DeclineAttempt` skips `rejectTerminalCommit` | `TestConformance_Decline_TerminalJobClosesStillRunningAttempt` | KILLED |
| error-order | PG `DeclineAttempt` checks `WorkerID` before token | `TestConformance_Decline_ErrorOrder` | KILLED |
| requeue-no-waiting-since | PG `DeclineRequeue` skips `markWaitingTx` | `TestConformance_WaitingSince_EverySite/DeclineRequeue` | KILLED |
| F-2 | PG `SetPlacementSettings`/`placementSettings` drop `placementMu` | `TestPostgresRepository_SetPlacementSettings_ConcurrentWithSubmit_NoRace` (`-race`) | KILLED |
| own-1-prev-not-plus1 | PG `declines := previous` (no `+ 1`) | `TestConformance_Decline_CapFailsTheJobAndNotOneEarlier` | KILLED |
| own-2-cancel-writes-waiting | PG `DeclineCancel` calls `markWaitingTx` | `TestConformance_Decline_CancelRequestedCancels` | **SURVIVED** (F-V2-3d1-audit-2) |
| own-3-null-finished-at | PG `DeclineAttempt` sets `finished_at = NULL` | `TestConformance_Decline_Requeue` | KILLED |
| own-4-not-before-kept | PG `DeclineAttempt` omits `not_before = NULL` | `TestConformance_Decline_Requeue` | **SURVIVED** (F-V2-3d1-audit-3) |
| own-5-sweep-raw-budget | PG `applySweep` uses `attemptNo < maxAttempts` | `TestUsedAttempts_BudgetAndBackoff/LeaseSweeper/*` | KILLED |
| own-6-admit-callsite | PG `admitTx` passes `Declines: nil` to `domain.Admit` | `TestConformance_Decline_CooldownMemoryBlocksEveryWorkerOfTheNode` | KILLED |

## Commands run and counts

**Before probes (on `8472e1e`):**
- `make gate`: `PASS 718 SKIP 201 FAIL 0`, `DB COVERAGE OK: 516 database skips, each in exactly one target`
- `make test-db`: `PASS 312 SKIP 0 FAIL 0`
- `make test-security`: `PASS 84 SKIP 0 FAIL 0`
- `make test-compat COMPAT_TAG=v1.3.0`: `PASS: test-compat v1.3.0 (schema minicloud_gemini_test.compat_v1_3_0_940155 at this tree's latest migration)`
- `make test-compat COMPAT_TAG=v1.2.0`: `PASS: test-compat v1.2.0 (schema minicloud_gemini_test.compat_v1_2_0_940735 at this tree's latest migration)`

**After probes (with `internal/storage/zz_audit_v23d1_test.go` and `internal/storage/postgres/zz_audit_v23d1_test.go`):**
- `make gate`: `PASS 723 SKIP 204 FAIL 0`, `DB COVERAGE OK: 531 database skips, each in exactly one target`
- `make test-db`: `PASS 316 SKIP 0 FAIL 0`
- `env -u MINICLOUD_TEST_DATABASE_URL go test -race -count=20 -run '^TestAudit_V23d1_InMemory_' ./internal/storage/`: `ok github.com/BlaZe08-Dev/MiniCloud/internal/storage 1.140s`
- `go test -race -count=20 -p 1 -run '^(TestAudit_V23d1_Postgres_ConcurrentDeclineCancelSweepClaimPassRegister|TestPostgresRepository_DeclineAttempt_)$' ./internal/storage/postgres/`: `ok github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres 31.480s`

**Not run:** `make test-outage` (owner-only per spec).
