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

## Fix round 1
Date: 2026-12-16. Commits:
- `b97f42b`: merge `origin/main`.
- `388a701`: (a) the renewal wait.
- `ec024fc`: (b) the clean stop during registration.
- `2ca40d4`: merge `origin/main` `fe78eba`.
- `4269611`: TASKS owned files.

Both merges had a `docs/agents/TASKS.md` conflict between rows and entries added at the end. I kept both sides (main's first, then FLAKY-6). `git diff origin/main -- docs/agents/TASKS.md` removes 0 lines.

### (a) F-FLAKY-6-1: Run waits for an in-flight certificate renewal (orchestrator decision)
- Change (`internal/worker/client.go:262-264`): `certRenewLoop` runs under a `sync.WaitGroup`. A deferred `cancel(); renewWG.Wait()` runs before `Run` returns, the same way `Run` waits for the heartbeat.
  - Why cancel first: Go runs deferred calls in reverse order, so a plain `defer renewWG.Wait()` would run before `Run`'s own `defer cancel()`. An early error return, such as `startNode` failing, would then leave `ctx` live and block forever on the renewal timer.
  - A renewal that is already writing finishes. One cancelled before it receives the answer never touches the disk: `renewNodeCert` returns at the HTTP call.
- Test: `TestWorker_RunWaitsForRenewal` (`internal/worker/enroll_test.go:351`).
  - It holds a renewal after its first write (`key-written`, through `SetRenewStepForTest`) and cancels `ctx`.
  - It checks that `Run` has not returned within 300 ms. `Run` cannot return before the hold is released, so a pass never depends on timing; the 300 ms only limits how long a mutant has to show itself.
  - After the release, it checks that `Run` returns nil, the renewed pair is installed (new serial), no `.new` file is left, and no renewal step runs after `Run` returned.
- Mutation proof (executed, throwaway worktree `~/mc-mut-claude`, since removed): restoring `go a.certRenewLoop(ctx) // MUTATION: no wait`:
```
--- FAIL: TestWorker_RunWaitsForRenewal (0.03s)
    enroll_test.go:379: Run returned (<nil>) while the renewal was writing the node key and certificate
    testing.go:1867: race detected during execution of test
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/worker	0.039s
```
(The line number is from the mutant's copy of the test at that point.) With the fix, the test passes; see the loop counts below.

### (b) TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting/mtls_setting_false_not_built ("context canceled")
- Gemini's failure (`reports/gemini/V3-2-DOCS-ADDENDUM.md`): `container_wiring_test.go:86: Run = failed to register worker: Post "https://127.0.0.1:43407/v1/workers/register": context canceled`.
- Loop reproduction (executed, before the fix): `-race -count=200` of the test passed 200 of 200 in isolation, so the window is too narrow to hit unloaded.
- Forced reproduction (executed, throwaway worktree): in the register handler, `time.Sleep(50 * time.Millisecond)` after `h.coord.RegisterWorker` widens the window between "stored" and "answered". All three subtests fail with Gemini's error:
```
    container_wiring_test.go:74: Run = failed to register worker: Post "https://127.0.0.1:45459/v1/workers/register": context canceled
    container_wiring_test.go:86: Run = failed to register worker: Post "https://127.0.0.1:38917/v1/workers/register": context canceled
    container_wiring_test.go:101: Run = failed to register worker: Post "http://127.0.0.1:36533/v1/workers/register": context canceled
--- FAIL: TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting (0.20s)
```
- Root cause (production code, executed): `runUntilRegistered` (`internal/worker/container_wiring_test.go:39`) cancels as soon as the coordinator has stored the worker. The coordinator stores before it answers, so the cancel can land while the worker's `register` is still waiting for the response.
  - `Run` turned that cancelled registration into an error. Every other stop of `Run` is a clean nil: during `waitApproved` (`if ctx.Err() != nil { return nil }`) and in the poll loop.
  - In production, a SIGTERM during registration made `cmd/worker` exit with an error. So this is a code defect, not only a test one.
  - The same window explains 9 of 200 `Run` returns in the interim loop of (a), before (b) existed: `Run returned failed to register worker: ... context canceled`. At that point the test logged the return instead of asserting it; it asserts nil again now.
- Fix (`internal/worker/client.go:283`): a register error after `ctx` is done returns nil. Any other register error is returned unchanged.
- With the fix and the same forced 50 ms widening: `-race -count=20`, `PASS 60 FAIL 0` (3 subtests × 20).
- Test: `TestWorker_RunCancelledDuringRegistrationReturnsNil` (`internal/worker/container_wiring_test.go:116`). A coordinator holds `/v1/workers/register` open until the request ends; the test cancels there and expects `Run` to return nil.
- Mutation proof (executed): with the `ctx.Err()` check removed, which is the pre-fix code:
```
--- FAIL: TestWorker_RunCancelledDuringRegistrationReturnsNil (0.00s)
    container_wiring_test.go:145: Run stopped during registration = failed to register worker: Post "http://127.0.0.1:40345/v1/workers/register": context canceled, want nil
FAIL
```

### Loop counts after both fixes (executed)
`flock ~/.minicloud-heavy.lock go test -timeout 25m -race -count=200 -v -run '^TestWorker_RenewsAtTwoThirds$|^TestWorker_RunWaitsForRenewal$|^TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting$|^TestWorker_RunCancelledDuringRegistrationReturnsNil$' ./internal/worker/`
```
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/worker	182.190s
TestWorker_RenewsAtTwoThirds PASS 200 FAIL 0
TestWorker_RunWaitsForRenewal PASS 200 FAIL 0
TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting PASS 200 FAIL 0
TestWorker_RunCancelledDuringRegistrationReturnsNil PASS 200 FAIL 0
TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting/mtls_setting_false_not_built PASS 200 FAIL 0
```

### Gates after the second merge (executed)
- `make test-docs`: `ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	1.268s`
- `make gate`: `PASS 1024 SKIP 258 FAIL 0`, `GATE PASSED (258 skipped; a skip is not a pass, AGENTS.md section 5)`
- `flock ~/.minicloud-heavy.lock make test-db`: `exit=0 PASS 411 SKIP 0 FAIL 0 | --- PASS: TestAudit_V23g_CoordinatorRepeatsAndDrain (9.93s)`

### Known gaps
- Not checked: whether `startNode` (node reporting on) has the same cancelled-is-error shape as `register`. No test covers it, and I did not change it.
- The first version of `TestWorker_RunCancelledDuringRegistrationReturnsNil` hung in `srv.Close`: its handler waited only on the request context, which the server had not yet seen as cancelled. The handler now also stops on a channel closed before `srv.Close`. This was a test-harness issue, not a product one.

### Security review (fix round 1)
Both changes affect shutdown only:
- No credential is written after `Run` returns.
- A stop during registration is no longer reported as a failure.
- A real registration failure (HTTP error, refused status, with `ctx` live) still returns an error, unchanged.

No new finding.
