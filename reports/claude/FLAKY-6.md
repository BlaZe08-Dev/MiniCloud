Task: FLAKY-6
Branch: agent/claude/FLAKY-6
Work tip (last commit before this report): c169eee
Date: 2026-12-16

# Handoff FLAKY-6
Branch / last commit: `agent/claude/FLAKY-6`, based on `origin/main` `06a5e69`; work tip `c169eee`.

## What changed (by package)
- `internal/worker/enroll_test.go` (`8de850f`): `TestWorker_RenewsAtTwoThirds` waits until the renewed pair loads from disk with a new serial before it cancels the agent. It used to wait only for the coordinator's second credential. The credential count assertion stays as it was.
- `internal/storage/postgres/zz_audit_v23g_test.go` (`3de816f`): in `TestAudit_V23g_CoordinatorRepeatsAndDrain`, each worker calls `RecordHeartbeat` before its `ClaimForPoll` in every pass. A `ClaimForPoll` error other than `ErrNoQueuedJobs` now fails the test; it used to be ignored. This makes the test stricter, not looser.
- `docs/agents/TASKS.md` (`c169eee`): FLAKY-6 row and entry, added at the end.
- No production code changed. Both root causes are in the tests (evidence below).

## Test 2: TestWorker_RenewsAtTwoThirds (F-V3-2g-2)
Reproduction (executed, before the fix): `flock ~/.minicloud-heavy.lock go test -race -count=200 -run '^TestWorker_RenewsAtTwoThirds$' ./internal/worker/`
```
--- FAIL: TestWorker_RenewsAtTwoThirds (0.37s)
    enroll_test.go:336: age 1464h0m0s: certificate on disk renewed=false, want true
...
FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/worker	74.254s
```
19 `--- FAIL` lines in 200 runs. The log lines just before the failures show two mechanisms:
```
2026/12/15 22:44:21 INFO worker agent shutting down worker_id=w1
2026/12/15 22:44:21 WARN node certificate renewal failed; retrying err="Post \"https://127.0.0.1:44827/v1/enroll/renew\": context canceled"
--- FAIL: TestWorker_RenewsAtTwoThirds (0.37s)
```
```
2026/12/15 22:44:21 INFO worker agent shutting down worker_id=w1
2026/12/15 22:44:21 INFO node certificate renewed not_after=2027-03-15T17:14:21.000Z fingerprint=sha256:7748...
--- FAIL: TestWorker_RenewsAtTwoThirds (0.37s)
```
Root cause (executed log evidence plus code reading): the test synchronised on the coordinator side (second credential stored) but asserts the worker side (pair on disk). The coordinator stores the credential before it answers. The worker then reads the answer and writes the pair in `renewNodeCert` (`internal/worker/enroll.go:210`).
- (a) A cancel in that window aborts the renewal (`context canceled`); 7 of the 19 failures.
- (b) Otherwise the renewal finishes after `Run` returned, because `certRenewLoop` is started with a plain `go` (`internal/worker/client.go:258`) that `Run` does not wait for. The test then reads the disk before the write.

The test is wrong in both cases: even if `Run` waited for the goroutine, (a) would still fail. Fix: wait for the renewed pair on disk, then cancel.

After the fix (executed): `flock ~/.minicloud-heavy.lock go test -race -count=200 -v -run '^TestWorker_RenewsAtTwoThirds$' ./internal/worker/`
```
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	74.921s
PASS 200 FAIL 0
```

## Test 1: TestAudit_V23g_CoordinatorRepeatsAndDrain (F-V3-2g-1)
Root cause (executed): the database harness runs on the real clock (`clock_timestamp()`; `Advance` shifts rows back). The pass selects only workers with `last_heartbeat_at > clock_timestamp() - WorkerTimeout` (`internal/storage/postgres/assignment.go:449`), and the test uses `WorkerTimeout` = `storagetest.AssignTestWorkerTimeout` = 10 s. The test's three workers heartbeat once, at setup (`UpsertWorker`). Its 31 passes take about 9 to 10.5 s, so under the full suite's load the workers go stale before the end. A pass then reserves nothing, `repeat` becomes false, the loop stops early, and `claimed` is 26 to 28. Real workers heartbeat periodically, so the production predicate is correct and the test is wrong.

Timing evidence, executed: an unmodified `make test-db` before the fix passed, but at the edge:
```
--- PASS: TestAudit_V23g_CoordinatorRepeatsAndDrain (10.39s)
```
Forced reproduction, executed. Temporarily (reverted, not committed), one line before the loop aged the heartbeats by 8 s (`UPDATE workers SET last_heartbeat_at = last_heartbeat_at - interval '8 seconds'`); run alone:
```
    zz_audit_v23g_test.go:191: claimed=5, want 30
--- FAIL: TestAudit_V23g_CoordinatorRepeatsAndDrain (2.49s)
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	2.521s
FAIL
```
The same forced aging with the fix applied:
```
--- PASS: TestAudit_V23g_CoordinatorRepeatsAndDrain (12.72s)
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	13.749s
```
Fix: each worker heartbeats in every pass, as a real worker does. The test still proves what it was written for: 30 reservations, 1 per pass, then a 31st pass with `Reserved == 0`.

Package loop after the fix (executed): `flock ~/.minicloud-heavy.lock go test -timeout 20m -race -count=60 -v -run '^TestAudit_V23g_CoordinatorRepeatsAndDrain$' ./internal/storage/postgres/`
```
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres	662.144s
PASS 60 FAIL 0
```
Per-run durations ranged from 9.10 s to 22.73 s; `make gate` ran at the same time for part of the loop. Runs over 10 s used to fail; they now pass.

A first loop attempt without `-timeout` was killed by `go test`'s default 10-minute timeout after 56 passes, 0 failures (`FAIL ... 600.029s`, a timeout panic, not a test failure). It was rerun as above.

Full suite after the fix, 5 runs, each `flock ~/.minicloud-heavy.lock make test-db` (executed):
```
run 1 exit=0 PASS 410 SKIP 0 FAIL 0 | --- PASS: TestAudit_V23g_CoordinatorRepeatsAndDrain (9.48s)
run 2 exit=0 PASS 410 SKIP 0 FAIL 0 | --- PASS: TestAudit_V23g_CoordinatorRepeatsAndDrain (9.05s)
run 3 exit=0 PASS 410 SKIP 0 FAIL 0 | --- PASS: TestAudit_V23g_CoordinatorRepeatsAndDrain (9.51s)
run 4 exit=0 PASS 410 SKIP 0 FAIL 0 | --- PASS: TestAudit_V23g_CoordinatorRepeatsAndDrain (9.45s)
run 5 exit=0 PASS 410 SKIP 0 FAIL 0 | --- PASS: TestAudit_V23g_CoordinatorRepeatsAndDrain (9.99s)
```

## Tests added
None. Two existing tests were fixed. The "mutation proof" is the before and after runs above: test 2 failed 19 of 200 before the fix and passed 200 of 200 after; test 1 failed when forced before the fix and passed under the same forcing after.

## Commands run + real output
- `gofmt -l .`: empty (`gofmt OK`); `go vet ./...`: `vet OK`; `go build ./...`: `build OK`.
- `make test-docs`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	1.520s`
- `make gate`: `PASS 1016 SKIP 257 FAIL 0`, `GATE PASSED (257 skipped; a skip is not a pass, AGENTS.md section 5)`
- `make test-db` (under flock): 5 of 5 green, shown above.

## Known gaps / TODOs
- F-FLAKY-6-1 (minor, executed log evidence plus code reading, not fixed): `Agent.Run` does not wait for `certRenewLoop` (`internal/worker/client.go:258`). It does wait for its heartbeat and node goroutines. A renewal can therefore still be writing the node key and certificate after `Run` returned (the "renewed" log line after "shutting down" above). On disk this is safe, because `writeNodePair` and `loadNodePair` survive a crash at every step (F-V3-2c-audit-1). The only effect is a goroutine that outlives `Run`. `client.go` is not in my owned files, so I did not change it. The fix would be a `WaitGroup` around the `go a.certRenewLoop(ctx)` call, plus a unit test.

## Open questions for the orchestrator
- Should F-FLAKY-6-1 become a small task with `internal/worker/client.go` in its owned files?

## Security review
- Assumptions challenged: that test 1 failed because of a storage defect (reservations lapsing, or claims erroring). That is ruled out: the failure appears exactly when the heartbeats go stale, and the eligibility predicate (`assignment.go:449`) matches the design (a stale heartbeat means the worker is not trusted). That test 2 failed because of a renewal defect: ruled out as the cause of the flake, but one lifecycle gap was found (F-FLAKY-6-1).
- No assertion was loosened, and no sleep, retry or timeout was added. Test 1 now fails on unexpected `ClaimForPoll` errors, which it used to ignore.
- Not tested: the renewal under a coordinator that answers slowly (beyond the race reproduced here).
