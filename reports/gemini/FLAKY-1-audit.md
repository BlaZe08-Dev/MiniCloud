Task: FLAKY-1
Branch: agent/gemini/FLAKY-1-audit
Work tip (last commit before this report): 4e4701a
Date: 2026-12-01

# Review FLAKY-1

Commit reviewed: 4e4701a (fix commit 2e2a345)
Verdict: APPROVE

## Handoff claims re-run (each claim, the command, real output, match yes/no)

1. **Base failure on `origin/main` (`a1f7f95`)** (executed, throwaway worktree `~/mc-mut-gemini`, removed afterwards)
   - Command:
     `go test -race -count=500 -run '^TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd$' ./internal/coordinator`
   - Real output (9 failures of 500):
     ```
     EXIT=1
     9
     --- FAIL: TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd (0.10s)
         assignment_loop_test.go:186: first pass after the expiry: lapsed=0, want 1 (INV-6: revoke within one pass)
     ...
     FAIL
     FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	41.870s
     FAIL
     ```
   - Match: yes (Claude saw 11/500; independent run saw 9/500 with the exact `lapsed=0, want 1` failure).

2. **Fix holds: 2000x test run on `agent/gemini/FLAKY-1-audit`** (executed)
   - Command:
     `go test -race -count=2000 -run '^TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd$' ./internal/coordinator`
   - Real output:
     ```
     2000_EXIT=0
     ok  	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	172.893s
     ```
   - Match: yes (0 failures in 2000 runs).

3. **Package 20x run on `agent/gemini/FLAKY-1-audit`** (executed)
   - Command:
     `go test -race -count=20 ./internal/coordinator`
   - Real output:
     ```
     PKG20_EXIT=1
     1
     --- FAIL: TestLogSafe_LeaseSweeperTickFailed_LogsClassOnly (0.00s)
         logsafe_sites_test.go:153: SECURITY LEAK: logs contain "6543":
             {"time":"2026-12-01T19:57:43.271306543+05:30","level":"WARN","msg":"lease sweeper tick failed","err":"connection_refused"}
     FAIL
     FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	46.510s
     FAIL
     ```
   - Match: partial. `TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd` passed 20/20, and `FLAKY-1` introduced no failure. One unrelated pre-existing test (`TestLogSafe_LeaseSweeperTickFailed_LogsClassOnly` in `internal/coordinator/logsafe_sites_test.go:153`) failed 1/20 because the real-time slog nanosecond field (`...306543`) happened to contain `"6543"`.

4. **Mutation check on `agent/gemini/FLAKY-1-audit` (`4e4701a`)** (executed, throwaway worktree `~/mc-mut-gemini`, removed afterwards)
   - Edit (`internal/storage/inmemory_assignment.go:147`):
     ```diff
     --- a/internal/storage/inmemory_assignment.go
     +++ b/internal/storage/inmemory_assignment.go
     @@ -144,7 +144,7 @@ func (r *InMemoryRepository) AssignQueuedJobs(ctx context.Context, p AssignParam
      			examined++
      			continue
      		}
     -		if j.AssignmentExpiresAt != nil && !j.AssignmentExpiresAt.After(now) {
     +		if false && j.AssignmentExpiresAt != nil && !j.AssignmentExpiresAt.After(now) {
      			// Grace gates lapse counting, never revocation (ADR-0017 Section 4.4, INV-9).
      			counted := LapseCounts(p, now)
      			j.ClearAssignment()
     ```
   - Command:
     `go test -race -count=1 -run '^TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd$' ./internal/coordinator`
   - Real output:
     ```
     MUT_EXIT=1
     --- FAIL: TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd (0.10s)
         assignment_loop_test.go:200: first pass after the expiry: lapsed=0, want 1 (INV-6: revoke within one pass)
     FAIL
     FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	0.116s
     FAIL
     ```
   - Match: yes.

5. **Assertions unchanged** (executed `git diff origin/main -- internal/`)
   - Diff touches only `internal/coordinator/assignment_loop_test.go` (+16/-2): adds `inflight sync.RWMutex` and `advance(d time.Duration)` to `loopRepo`, wraps `loopRepo.AssignQueuedJobs` with `inflight.RLock()` / `defer r.inflight.RUnlock()`, and replaces the two `clk.Advance(...)` calls in `TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd` (`assignment_loop_test.go:172`, `assignment_loop_test.go:176`) with `repo.advance(...)`. No `t.Fatalf` or `t.Errorf` condition was changed.
   - Match: yes.

6. **Deadlock and coverage review** (confirmed by code reading)
   - **No caller of `loopRepo.AssignQueuedJobs` can call `repo.advance` while holding `inflight.RLock`:**
     - `repo.advance` (`internal/coordinator/assignment_loop_test.go:46`) is called only at `internal/coordinator/assignment_loop_test.go:172` and `internal/coordinator/assignment_loop_test.go:176`, both on the test goroutine of `TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd`, which sets neither `onStart` nor `SetYieldForTest`.
     - `onStart` (`internal/coordinator/assignment_loop_test.go:63`) is set only in `TestCoordinator_AssignmentRepeat_YieldsToPolls` (`internal/coordinator/assignment_loop_test.go:421`), where it spawns a goroutine calling `svc.PollWork(context.Background(), "w_idle")`. `PollWork` (including any poll-time refresh calling `loopRepo.AssignQueuedJobs`) only takes `inflight.RLock` and never calls `repo.advance`.
     - `SetYieldForTest` is set only in `TestCoordinator_AssignmentRepeat_YieldsToPolls` (`internal/coordinator/assignment_loop_test.go:440`) and `TestCoordinator_AssignmentRepeat_OnlyWithProgress` (`internal/coordinator/assignment_loop_test.go:510`). Both run between `AssignQueuedJobs` calls (not while `inflight.RLock` is held) and call `clk.Advance(d)` directly rather than `repo.advance`.
   - **No other test calls `clk.Advance` while a `StartAssignmentLoop` goroutine runs on a `loopRepo`:**
     - Confirmed via `grep -n "StartAssignmentLoop\|clk\.Advance" internal/coordinator/*_test.go`. `StartAssignmentLoop` appears in exactly three tests:
       - `internal/coordinator/assignment_loop_test.go:159` (`TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd`), now using `repo.advance` at lines 172 and 176.
       - `internal/coordinator/assignment_loop_test.go:702` (`TestCoordinator_AssignmentLoop_SubmitTriggersPass`), no `clk.Advance`.
       - `internal/coordinator/assignment_fix1_test.go:171` (`TestCoordinator_AssignmentLoop_SubmitBurstAddsOneRound`), no `clk.Advance`.
     - All other `clk.Advance` calls in `internal/coordinator/assignment_loop_test.go` and `internal/coordinator/assignment_fix1_test.go` (including `assignment_fix1_test.go:193` in `TestCoordinator_AssignmentLoop_StaleHeartbeatWindowIsOneMinute`) drive `loop.Round` synchronously on the test goroutine.
   - Match: yes.

7. **H1 evidence in `reports/claude/FLAKY-1.md`** (confirmed by code/report reading)
   - Both verbatim dumps in `reports/claude/FLAKY-1.md` show `pass 2` starting before `expiredAt=12:00:05.001` and ending at `12:00:05.001` with `lapsed=1 uncounted=0 revoked=0 reserved=1`, `before: holder=w_1 exp=12:00:05.000 | after: holder=w_2 exp=12:00:10.001`, and `GracePending:false` / zero grace fields, followed by `pass 3` (`first=3`) with `lapsed=0 uncounted=0 revoked=0 reserved=0`.
   - Quoted dump from `reports/claude/FLAKY-1.md`:
     ```
     assignment_loop_test.go:213: DIAG expiredAt=12:00:05.001 first=3 holder=w_1 other=w_2
     pass 1 start=12:00:00.000 end=12:00:00.000 skipped=false lapsed=0 uncounted=0 revoked=0 reserved=1 | before: nojob | after: nojob | grace: {AcceptWindow:5s WorkerTimeout:10s BatchLimit:50 MaxLapses:3 Grace:{StartupGraceUntil:0001-01-01 00:00:00 +0000 UTC OutageWindowUntil:0001-01-01 00:00:00 +0000 UTC CooldownUntil:0001-01-01 00:00:00 +0000 UTC} GracePending:false GracePendingUntil:0001-01-01 00:00:00 +0000 UTC}
     pass 2 start=12:00:04.000 end=12:00:05.001 skipped=false lapsed=1 uncounted=0 revoked=0 reserved=1 | before: holder=w_1 exp=12:00:05.000 | after: holder=w_2 exp=12:00:10.001 | grace: {AcceptWindow:5s WorkerTimeout:10s BatchLimit:50 MaxLapses:3 Grace:{StartupGraceUntil:0001-01-01 00:00:00 +0000 UTC OutageWindowUntil:0001-01-01 00:00:00 +0000 UTC CooldownUntil:0001-01-01 00:00:00 +0000 UTC} GracePending:false GracePendingUntil:0001-01-01 00:00:00 +0000 UTC}
     pass 3 start=12:00:05.001 end=12:00:05.001 skipped=false lapsed=0 uncounted=0 revoked=0 reserved=0 | before: holder=w_2 exp=12:00:10.001 | after: holder=w_2 exp=12:00:10.001 | grace: {AcceptWindow:5s WorkerTimeout:10s BatchLimit:50 MaxLapses:3 Grace:{StartupGraceUntil:0001-01-01 00:00:00 +0000 UTC OutageWindowUntil:0001-01-01 00:00:00 +0000 UTC CooldownUntil:0001-01-01 00:00:00 +0000 UTC} GracePending:false GracePendingUntil:0001-01-01 00:00:00 +0000 UTC}
     ```
   - Match: yes.

8. **`make gate`** (executed)
   - Command: `make gate`
   - Real output:
     ```
     GATE_EXIT=0
     ./scripts/gate.sh
     ok:     go version go1.27.4
     ok:     gofmt -l .
     ok:     go vet ./...
     ok:     go build ./...
     ok:     make test-docs
     ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
     PASS 599 SKIP 142 FAIL 0
     ...
     GATE PASSED (142 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
     ```
   - Match: yes.

## Findings

No findings against `FLAKY-1` (`2e2a345`).

(Out-of-scope observation: `TestLogSafe_LeaseSweeperTickFailed_LogsClassOnly` at `internal/coordinator/logsafe_sites_test.go:153` flaked 1/20 during `go test -race -count=20 ./internal/coordinator` because the wall-clock nanosecond timestamp contained `"6543"`.)

## Attacks attempted that did NOT find issues

- Disabled expired-reservation revocation in `internal/storage/inmemory_assignment.go:147`; `TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd` still caught the broken INV-6 invariant (`lapsed=0, want 1`).
- Checked all `onStart`, `SetYieldForTest`, `StartAssignmentLoop`, and `clk.Advance` call sites in `internal/coordinator/*_test.go` for lock-order inversion or remaining clock races.
- Verified `git diff origin/main -- internal/` changes no test assertions.

## Tests added (branch + files + current result)

None (audit-only).
