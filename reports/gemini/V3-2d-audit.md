Task: V3-2d-audit
Branch: agent/gemini/V3-2d-audit
Work tip (last commit before this report): 82e7a9f
Date: 2026-12-14

# Review V3-2d
Commit reviewed: `29f6527` (`origin/agent/claude/V3-2d`, work tip `b67bdb5`, based on `origin/main` `1ef1d84`; `git merge origin/main` on `agent/gemini/V3-2d-audit` was `Already up to date.`)
Verdict: APPROVE

## Handoff claims re-run (each claim, the command, real output, match yes/no)
- **`gofmt -l .`, `go vet ./...`, `go build ./...`, `make test-docs`**:
  - Command: `test -z "$(gofmt -l .)" && echo "GOFMT OK" && go vet ./... && go build ./... && make test-docs`
  - Output: `GOFMT OK`, `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.859s` (`ok:     go version go1.27.4`)
  - Match: yes.
- **`make gate` (`env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...`)**:
  - Command: `flock ~/.minicloud-heavy.lock make gate`
  - Output: `DB COVERAGE OK: 763 database skips, each in exactly one target`, `PASS 934 SKIP 242 FAIL 0`, `GATE PASSED (242 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)`
  - Match: yes.
- **`make test-db`**:
  - Command: `flock ~/.minicloud-heavy.lock make test-db`
  - Output: exit 0; top-level `PASS 389 SKIP 0 FAIL 0`, subtests `DB subtests PASS 1125 SKIP 0 FAIL 0`
  - Match: yes (exact 1125 PASS match).
- **`make test-security`**:
  - Command: `flock ~/.minicloud-heavy.lock make test-security`
  - Output: exit 0; `SEC PASS 240 SKIP 0 FAIL 0`
  - Match: yes (exact 240 PASS match).
- **Lock proof `-count=20`**:
  - Command: `flock ~/.minicloud-heavy.lock go test -race -count=20 -v -run TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock ./internal/storage/postgres/`
  - Output: exit 0; `ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	16.185s`, `PASS 20 FAIL 0` (every wrong-credential subtest completed in 0.00–0.02 s while `control_valid_commit_blocks` blocked for 0.50 s until its context expired).
  - Match: yes, no timing flake.
- **Valid-cases parity on `origin/main` (`1ef1d84`) in throwaway worktree `~/mc-mut-gemini`**:
  - Command: checked out `origin/main` (`1ef1d84`), copied only the new test files (`internal/storage/storagetest/lease_token_first.go`, `internal/storage/storagetest/placement.go`, `internal/storage/inmemory_placement_test.go`, `internal/storage/postgres/placement_test.go`, `internal/storage/inmemory_decline_test.go`, `internal/storage/postgres/decline_test.go`), ran `flock ~/.minicloud-heavy.lock go test -race -count=1 -v -run TestConformance_LeaseTokenFirst ./internal/storage ./internal/storage/postgres`
  - Output: `OLDMAIN_EXIT=1`; `ValidRequestUnchanged`: `66 PASS, 0 FAIL` (33 subtests × 2 backends); `ChangedAnswers`: `0 PASS, 96 FAIL` (48 subtests × 2 backends).
  - Match: yes.
- **Mutation M1 (pre-lock credential checks removed at all 6 call sites)**:
  - Command: removed `checkAttemptCredentialsLocked` / `checkAttemptCredentials` calls in `internal/storage/inmemory.go`, `internal/storage/inmemory_decline.go`, `internal/storage/postgres/{leases.go,repository.go,decline.go}` in `~/mc-mut-gemini`, ran `flock ~/.minicloud-heavy.lock go test -race -count=1 -v -run 'TestConformance_LeaseTokenFirst|TestDecline_ErrorOrder|TestConformance_Decline_ErrorOrder|TestConformance_RenewLease_RejectedAfterLost|TestConformance_CommitAttempt_ConflictEvaluationOrder|TestConformance_CommitAttempt_TerminalJob|TestAudit_V23d1_|TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock' ./internal/storage ./internal/storage/postgres`
  - Output: `M1_EXIT=1`, `PASS 123 FAIL 145` (including all 12 subtests of `TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock` timing out at 5.00 s).
  - Match: yes.
- **Mutation M2 (`job_id` match dropped in both repositories)**:
  - Command: replaced `if !ok || att.JobID != jobID {` with `if !ok {` in `internal/storage/attempt_credentials.go` and `LEFT JOIN attempts a ON a.id = $1 AND a.job_id = j.id` with `LEFT JOIN attempts a ON a.id = $1` in `internal/storage/postgres/leases.go`, ran `flock ~/.minicloud-heavy.lock go test -race -count=1 -v -run 'TestConformance_LeaseTokenFirst|TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock' ./internal/storage ./internal/storage/postgres`
  - Output: `M2_EXIT=1`, `PASS 176 FAIL 22` (failing `unknown_or_foreign_attempt_terminal/{commit,renew,decline}`, `ForeignAttemptWithItsOwnTokenRejected/terminal_running/{commit,renew,decline}` on both backends, and `TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock/foreign_attempt/{commit,renew,decline}`).
  - Match: yes.
- **`git grep` for remaining old-answer test assertions**:
  - Command: `git grep -n -E "(wrong|unknown|foreign|stale).*(token|attempt|worker)" -- '*_test.go' 'internal/storage/storagetest/' 'tests/' | grep -i -E "(LeaseExpired|AlreadyTerminal|409|AttemptNotFound)"`
  - Output: 13 hits, all already expecting `STALE_ATTEMPT_REJECTED` / `ErrStaleAttempt`, accepting `{ATTEMPT_NOT_FOUND, STALE_ATTEMPT_REJECTED}` (`tests/faultinject/core_test.go:117`), or explicitly updated with ADR-0025 Section 6.6 comments.
  - Match: yes.

## Audit checks
1. **Order and TOCTOU (confirmed by code reading)**:
   - In-memory (`internal/storage/inmemory.go`, `inmemory_decline.go`, `attempt_credentials.go`): `CommitAttempt`, `RenewLease`, and `DeclineAttempt` (after `p.MaxDeclines < 1`) acquire `r.mu.Lock()` and immediately call `r.checkAttemptCredentialsLocked`, which checks `r.jobs[jobID]` (`ErrJobNotFound`), `r.attempts[attemptID]` with `att.JobID == jobID` (`ErrStaleAttempt`), `subtle.ConstantTimeCompare` on the 64-byte SHA-256 hex digest (`domain.HashLeaseToken`) (`ErrStaleAttempt`), and `storedWorkerID != workerID` (`*domain.WorkerMismatchError`), before any job state read or event write.
   - PostgreSQL (`internal/storage/postgres/leases.go`, `repository.go`, `decline.go`): `CommitAttempt`, `RenewLease`, and `DeclineAttempt` (after `p.MaxDeclines < 1`) call `r.checkAttemptCredentials` on `r.pool` outside any transaction (`SELECT a.worker_id, a.lease_token_hash FROM jobs j LEFT JOIN attempts a ON a.id = $1 AND a.job_id = j.id WHERE j.id = $2`) before `r.pool.Begin(ctx)`.
   - TOCTOU: verified via `grep -rn "DELETE FROM attempts\|DELETE FROM jobs\|UPDATE attempts\|delete(r\.attempts\|delete(r\.jobs" internal/` that no production code deletes `attempts` or `jobs` rows or mutates `attempts.job_id`, `attempts.worker_id`, or `attempts.lease_token_hash`. Only mutable job/attempt state (`state`, `lease_expires_at`, `current_attempt_id`) can change between the unlocked read and the `FOR UPDATE` lock inside `tx`; once the caller has proven immutable attempt ownership, the locked evaluation order handles any concurrent state change identically to a valid request arriving slightly later.
2. **ADR-0025 Section 6.6 table & extra subtests (executed + confirmed by code reading)**:
   - Every row of the changed-answers table (including wrong token + wrong worker, unknown/foreign attempt on terminal job, and all 3 methods) is covered by `RunLeaseTokenFirstConformance/ChangedAnswers` and `ForeignAttemptWithItsOwnTokenRejected` in `internal/storage/storagetest/lease_token_first.go`.
   - The two extra subtests in `RunCommitAttemptTerminalJobConformance` (`foreign_attempt_is_not_closed`, `unknown_attempt_records_nothing` in `internal/storage/storagetest/conformance.go`) fall directly under table row 4 ("unknown attempt ID, or an attempt ID of another job | job terminal -> 409 `STALE_ATTEMPT_REJECTED` (`ErrStaleAttempt`)") and preserve their "nothing written / no diagnostic" assertions.
3. **SEC-022 (executed)**:
   - `WrongTokenOnTerminalJobLeavesSlotToSweeper` proves a wrong-token commit on a terminal job leaves the `RUNNING` attempt open and the worker slot at 0, `SweepExpiredLeases` closes it to `CANCELLED` and restores the slot to 1, and a valid late commit still frees the slot immediately via `rejectTerminalCommit`.
4. **CHANGELOG and ADR-0014 amendment text (confirmed by code reading)**:
   - `CHANGELOG.md` `[Unreleased]` / `Changed` includes a complete "Behaviour change" entry listing every row of the Section 6.6 table, `MINICLOUD_AUTH_MODE=off`, valid-request preservation, and the new tests.
   - The ADR-0014 amendment text in `reports/claude/V3-2d.md` accurately describes step 0 preceding Sections 3 and 5 and closing SEC-024.

## Findings
None.

## Attacks attempted that did NOT find issues
- Cross-job attempt ID with its own valid token and worker (`ForeignAttemptWithItsOwnTokenRejected` on live and terminal jobs, `TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock/foreign_attempt`).
- Concurrent `SELECT 1 FROM jobs WHERE id = 'j1' FOR UPDATE` lock hold while issuing wrong-token, wrong-worker, unknown-attempt, and foreign-attempt commits, renewals, and declines (`TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock`, `-count=20`).
- Wrong-token commit on a terminal job with a `RUNNING` attempt followed by `SweepExpiredLeases` (`WrongTokenOnTerminalJobLeavesSlotToSweeper`).

## Tests added
None (all conformance, lock-contention, and SEC-022 tests on the builder's branch passed and were verified via old-main parity and mutations M1/M2).
