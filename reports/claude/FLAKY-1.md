Task: FLAKY-1
Branch: agent/claude/FLAKY-1
Work tip (last commit before this report): 2e2a345
Date: 2026-12-01

# Report FLAKY-1: INV-6 test failure, cause and fix

## Result
- **Cause (Decided, executed): H1, attribution race in the test.** 19 of 19 failing dumps are H1. INV-6 held in every one. No production file was touched.
- **Fix (Decided):** test only. `internal/coordinator/assignment_loop_test.go`, +16/-2 lines, commit `2e2a345`.

## Step 1: base reproduction (Decided, executed on `a1f7f95`, go1.27.4)
- `-race -count=500`: **11 failures**.
- no `-race`, `-count=500`: **0 failures**.
- With the temporary diagnostics, `-race -count=500`: **19 failures**, 19 dumps.

## Classification (Decided, executed)
All 19 dumps have the same shape: a pass that started *before* `expiredAt` revoked the reservation (`lapsed=1`, holder w_1 to w_2). The first pass with start >= `expiredAt` then found nothing to revoke (`lapsed=0 uncounted=0 revoked=0 reserved=0`, holder already w_2). H2 ruled out: `uncounted=0` and grace is all zero, `GracePending:false`, in every pass. H3 ruled out: the revoke happened, one pass earlier than the test looked. "Other": none.

Two dumps, verbatim (grace fields are the `storage.AssignParams` the pass received):

```
assignment_loop_test.go:213: DIAG expiredAt=12:00:05.001 first=3 holder=w_1 other=w_2
pass 1 start=12:00:00.000 end=12:00:00.000 skipped=false lapsed=0 uncounted=0 revoked=0 reserved=1 | before: nojob | after: nojob | grace: {AcceptWindow:5s WorkerTimeout:10s BatchLimit:50 MaxLapses:3 Grace:{StartupGraceUntil:0001-01-01 00:00:00 +0000 UTC OutageWindowUntil:0001-01-01 00:00:00 +0000 UTC CooldownUntil:0001-01-01 00:00:00 +0000 UTC} GracePending:false GracePendingUntil:0001-01-01 00:00:00 +0000 UTC}
pass 2 start=12:00:04.000 end=12:00:05.001 skipped=false lapsed=1 uncounted=0 revoked=0 reserved=1 | before: holder=w_1 exp=12:00:05.000 | after: holder=w_2 exp=12:00:10.001 | grace: {AcceptWindow:5s WorkerTimeout:10s BatchLimit:50 MaxLapses:3 Grace:{StartupGraceUntil:0001-01-01 00:00:00 +0000 UTC OutageWindowUntil:0001-01-01 00:00:00 +0000 UTC CooldownUntil:0001-01-01 00:00:00 +0000 UTC} GracePending:false GracePendingUntil:0001-01-01 00:00:00 +0000 UTC}
pass 3 start=12:00:05.001 end=12:00:05.001 skipped=false lapsed=0 uncounted=0 revoked=0 reserved=0 | before: holder=w_2 exp=12:00:10.001 | after: holder=w_2 exp=12:00:10.001 | grace: {AcceptWindow:5s WorkerTimeout:10s BatchLimit:50 MaxLapses:3 Grace:{StartupGraceUntil:0001-01-01 00:00:00 +0000 UTC OutageWindowUntil:0001-01-01 00:00:00 +0000 UTC CooldownUntil:0001-01-01 00:00:00 +0000 UTC} GracePending:false GracePendingUntil:0001-01-01 00:00:00 +0000 UTC}
```

```
assignment_loop_test.go:213: DIAG expiredAt=12:00:05.001 first=3 holder=w_1 other=w_2
pass 1 start=12:00:00.000 end=12:00:00.000 skipped=false lapsed=0 uncounted=0 revoked=0 reserved=1 | before: nojob | after: nojob | grace: {AcceptWindow:5s WorkerTimeout:10s BatchLimit:50 MaxLapses:3 Grace:{StartupGraceUntil:0001-01-01 00:00:00 +0000 UTC OutageWindowUntil:0001-01-01 00:00:00 +0000 UTC CooldownUntil:0001-01-01 00:00:00 +0000 UTC} GracePending:false GracePendingUntil:0001-01-01 00:00:00 +0000 UTC}
pass 2 start=12:00:00.000 end=12:00:05.001 skipped=false lapsed=1 uncounted=0 revoked=0 reserved=1 | before: holder=w_1 exp=12:00:05.000 | after: holder=w_2 exp=12:00:10.001 | grace: {AcceptWindow:5s WorkerTimeout:10s BatchLimit:50 MaxLapses:3 Grace:{StartupGraceUntil:0001-01-01 00:00:00 +0000 UTC OutageWindowUntil:0001-01-01 00:00:00 +0000 UTC CooldownUntil:0001-01-01 00:00:00 +0000 UTC} GracePending:false GracePendingUntil:0001-01-01 00:00:00 +0000 UTC}
pass 3 start=12:00:05.001 end=12:00:05.001 skipped=false lapsed=0 uncounted=0 revoked=0 reserved=0 | before: holder=w_2 exp=12:00:10.001 | after: holder=w_2 exp=12:00:10.001 | grace: {AcceptWindow:5s WorkerTimeout:10s BatchLimit:50 MaxLapses:3 Grace:{StartupGraceUntil:0001-01-01 00:00:00 +0000 UTC OutageWindowUntil:0001-01-01 00:00:00 +0000 UTC CooldownUntil:0001-01-01 00:00:00 +0000 UTC} GracePending:false GracePendingUntil:0001-01-01 00:00:00 +0000 UTC}
```

Reading them: pass 2 starts at 12:00:04.000 (dump 1) or 12:00:00.000 (dump 2), before the clock reaches `expiredAt` 12:00:05.001. The test advances the clock while the loop runs. The pass reads the clock again inside the repository and sees 12:00:05.001 (its end time), so it revokes. The test's rule "first pass whose start >= expiredAt" picks pass 3, which has nothing left to do.

## Fix and why it is deterministic (Decided: executed results below)
`loopRepo` gets an `inflight sync.RWMutex`. `AssignQueuedJobs` read-locks it for the whole pass (start clock read to end clock read). A new `loopRepo.advance(d)` write-locks it around `clk.Advance`. The test uses `repo.advance` for its two clock steps.
- No pass is in flight across a clock step, so each pass sees one clock value for its start, its expiry evaluation and its end.
- A pass that starts before `expiredAt` finished before the advance and could not revoke. The first pass with start >= `expiredAt` is the first that evaluates at or after it, so the INV-6 assertion is now exact.
- No sleeps, no wider timeouts, no retry. Every assertion is unchanged (INV-6 within one pass, re-reservation to the other worker, claim).
- Cost: the clock step waits for a running pass. A pass never waits on the test, so there is no deadlock (`waitFor` reads take `repo.mu` only).
- The temporary diagnostics (per-pass dump) were removed; no permanent `t.Logf` was kept.

## Other tests checked (Decided by reading; exposure needs a clock step while a loop goroutine runs)
`StartAssignmentLoop` (a goroutine) appears in three tests; every other test drives `loop.Round` on the test goroutine, so no pass is in flight during `clk.Advance`.
- `assignment_loop_test.go` (`..._RevokesWithinOneInterval_EndToEnd`): exposed, fixed.
- `assignment_loop_test.go` `..._SubmitTriggersPass` (go func at the `StartAssignmentLoop` line near 702): not exposed, no `clk.Advance`.
- `assignment_fix1_test.go` `..._SubmitBurstAddsOneRound` (go func near 171): not exposed, no `clk.Advance`.
- `assignment_loop_test.go` yield test (`SetYieldForTest`, `clk.Advance(d)` inside the yield, near 451): synchronous `Round`, advance runs between passes; not exposed.
- `logsafe_sites_test.go`, `sweeper_test.go`, `service_test.go` goroutines run the lease sweeper or a poll, not an assignment pass; not examined further.
No other file was edited.

## Verify (Decided, executed; logs in the session scratchpad)
1. Base: 11/500 with `-race`, 0/500 without (above).
2. After the fix, the test alone, `-race -count=2000`:
```
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	173.645s

real	2m54.509s
user	0m4.629s
sys	0m1.303s
```
3. Package, `-race -count=20`:
```
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	47.482s

real	0m47.776s
user	0m35.749s
sys	0m4.915s
```
4. Mutation (throwaway worktree `~/mc-mut-claude`, removed afterwards): the revoke branch in `internal/storage/inmemory_assignment.go` made unreachable with `if false && ...`.
Broken:
```
2026/12/01 18:49:16 INFO worker registered worker_id=w_1 version=v1.0.0 slots=1 supported_tasks=[echo]
2026/12/01 18:49:16 INFO worker registered worker_id=w_2 version=v1.0.0 slots=1 supported_tasks=[echo]
2026/12/01 18:49:16 INFO job submitted and queued job_id=job_1_f3cef32afb79 task_type=echo state=QUEUED max_attempts=3
--- FAIL: TestCoordinator_AssignmentLoop_RevokesWithinOneInterval_EndToEnd (0.10s)
    assignment_loop_test.go:200: first pass after the expiry: lapsed=0, want 1 (INV-6: revoke within one pass)
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	0.114s
FAIL
```
Restored:
```
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/coordinator	1.114s
```
5. `make gate`: `PASS 599 SKIP 142 FAIL 0` (exit 0, "GATE PASSED").
6. `git diff --stat origin/main` (before this report): `internal/coordinator/assignment_loop_test.go | 18 ++++++++++++++++--`, 1 file.

## Known gaps / not checked
- The test still ends on a real-time `waitFor` (5 s) for later steps; unchanged.
- The Postgres repository's pass was not run: this test uses the in-memory repository only and no DB was needed.
- 2000 passes is evidence, not proof; the argument above is what makes it deterministic.
- Docs, `TASKS.md`, other tests and `TestLocalCore_MultiProcessIntegration` untouched, as specified.

## Security review
No production or protocol code changed. The failing test guarded INV-6, which held in all 19 dumps; the mutation check shows the fixed test still fails when INV-6 is broken. No findings.
