Task: FLAKY-4
Branch: agent/claude/FLAKY-4
Work tip (last commit before this report): 3a2ddf1
Date: 2026-12-03

# Report FLAKY-4: burst restart test, cause and fix

## Result
- **Class (A), Decided (executed):** the extra attempt is correct at-least-once behaviour. It happens when the coordinator gets SIGKILL after a poll's claim has committed but before the worker reads the response. The worker never gets the lease token, so it never runs the job. The lease expires, the sweeper marks the attempt `LOST`/`LEASE_EXPIRED` and the job is retried (ADR-0014; ADR-0015 lines 82-85 and section 6). This happened in all 5 failing dumps. Each job still succeeded exactly once.
- **The C4 guess was half right (Decided):** it was a lease expiry and a retry, but load is not the trigger. The trigger is when the kill lands. Load only shifts the odds: 3/30 failed with load around 3.7, and 2/30 failed with 12 busy loops.
- **Fix (Decided):** test only, in `tests/integration/postgres_wiring_test.go`. The exact count of 50 attempts is replaced by per-job design guarantees. No production file was changed. The test name is unchanged.
- Base: branched from `2c30a90` (the REL-6 merge), as asked. `origin/main` then moved to `04a5565` (the CHECKLIST-1 merge, docs only) during the task, and the branch was rebased onto it. Commits: `aa88f22`, `3a2ddf1`.

## Step 1: the test as it was (Decided, read on `2c30a90`)
- Coordinator env: `MINICLOUD_HEARTBEAT_INTERVAL=1s`, `MINICLOUD_WORKER_TIMEOUT=5s`, `MINICLOUD_REAPER_INTERVAL=1s` (`:520-522`). The lease is the default 30 s; the sweeper interval (5 s) and the startup grace (30 s) are also defaults (`internal/config/config.go:195-197`). Each of the 3 workers runs with a 100 ms heartbeat and 10 slots (`:561`).
- Timing: a 200 ms sleep after the workers start (`:582`), 50 concurrent submits, a 250 ms sleep, then SIGKILL (`:618`). The restart waits for `/readyz` (5 s, `:535`), and the SUCCEEDED poll has a 45 s deadline (`:630`).
- Assertions: the build and start fatals (`:504`, `:508`, `:531`, `:547`, `:567`, `:625`); submit errors (`:595`, `:601`, `:609`); all 50 jobs SUCCEEDED (`:664`); **exactly 50 attempts (`:677`), which is the assertion that failed with 51**; no job with more than one attempt (`:696`); exactly 50 results (`:706`).

## Step 2: reproduction (Decided, executed; go1.27.4, 12 cores)
Command: `go test -count=N -v -run '^TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart$' ./tests/integration/` against `minicloud_claude_test`. For the load runs, one `while :; do :; done` subshell per core; each was killed and waited on by its own `$!` PID.
- "Idle" `-count=30`: `rc=1 secs=170 PASS=27 FAIL=3`. The machine was not truly idle (load average 3.7-4.0, mostly the desktop indexer).
- Under load, `-count=30`: `rc=1 secs=255 PASS=28 FAIL=2`.
- Each failure took about 33 s; each pass took about 2 s.

Base runs used a temporary diagnostic that read the DB only after the jobs finished and printed only on failure. It was removed before the commit (`git checkout` of the file).

## Step 3: the extra attempts (Decided, executed; all 5 failures, times UTC)
| run | job | kill | attempt 1 dispatched | lease expiry | swept `LOST`/`LEASE_EXPIRED` | attempt 2 `COMPLETED` |
|---|---|---|---|---|---|---|
| idle 1 | job_6 | 09:45:14.357 | 09:45:14.357 | 09:45:44.356 | 09:45:44.379 | 09:45:45.513 (other worker) |
| idle 2 | job_7 | 09:45:57.641 | 09:45:57.641 | 09:46:27.640 | 09:46:27.660 | 09:46:28.812 (other worker) |
| idle 3 | job_10 | 09:47:25.399 | 09:47:25.399 | 09:47:55.398 | 09:47:55.419 | 09:47:56.550 (same worker) |
| load 1 | job_7 | 09:50:04.338 | 09:50:04.335 | 09:50:34.333 | 09:50:39.384 | 09:50:41.495 |
| load 2 | job_4 | 09:52:04.577 | 09:52:04.576 | 09:52:34.575 | 09:52:34.624 | 09:52:36.844 |

One dump verbatim (idle 1):
```
DIAG kill=09:45:14.357 ready=09:45:14.418
DIAG attempt job=job_6_e25f9928ed10 no=1 worker=burst-worker-2 state=LOST class=LEASE_EXPIRED err="" started=09:45:14.356 finished=09:45:44.379 lease=09:45:44.356
DIAG attempt job=job_6_e25f9928ed10 no=2 worker=burst-worker-1 state=COMPLETED class= err="" started=09:45:45.508 finished=09:45:45.513 lease=09:46:15.508
DIAG event job=job_6_e25f9928ed10 JOB_DISPATCHED QUEUED->RUNNING at=09:45:14.357 {"policy": "round_robin", "worker_id": "burst-worker-2", "attempt_no": 1}
DIAG event job=job_6_e25f9928ed10 LEASE_EXPIRED -> at=09:45:44.379 {"worker_id": "burst-worker-2", "attempt_id": "att_job_6_e25f9928ed10_1", "expired_at": "2026-12-03T09:45:44.35636Z"}
DIAG event job=job_6_e25f9928ed10 JOB_RETRYING RUNNING->RETRYING at=09:45:44.379 {"attempt_no": 1, "not_before": "2026-12-03T09:45:45.232543897Z", "backoff_seconds": 0.853040897}
DIAG event job=job_6_e25f9928ed10 JOB_DISPATCHED RETRYING->RUNNING at=09:45:45.509 {"policy": "round_robin", "worker_id": "burst-worker-1", "attempt_no": 2}
DIAG event job=job_6_e25f9928ed10 JOB_COMPLETED RUNNING->SUCCEEDED at=09:45:45.513 {"exit_code": 0, "worker_id": "burst-worker-1"}
```
Reading the dumps:
- In every failure, attempt 1 was dispatched 0 to 3 ms before the kill.
- On a transport error, `pollWork` (`internal/worker/client.go:491-494`) returns the error with no assignment. So the worker had no token: it could not run, renew or commit. The heartbeats did not stall.
- The sweep came after lease expiry. Load run 1 waited about 5 s more, for the startup grace and a sweeper tick.
- Every job had one `COMPLETED` attempt, one `JOB_COMPLETED` event and one result row. Attempt 1 has no output.

**Classification:** (A). (B) is ruled out: no duplicate claim, no double execution and no lost commit, because the lost attempt never reached a worker. (C): none found.

## Fix (Decided)
The test now asserts, per job, in one SQL pass:
- the job is `SUCCEEDED`, with exactly one `JOB_COMPLETED` event and exactly one `results` row whose attempt is a `COMPLETED` attempt of that job;
- exactly one `COMPLETED` attempt;
- every other attempt is `LOST` with `error_class = LEASE_EXPIRED`;
- one `JOB_DISPATCHED` event per attempt, `max(attempt_no)` equal to the attempt count, and no attempt of a job overlapping in time with another attempt of the same job;
- exactly 50 jobs in the table.

Other notes:
- When the invariants hold and there were extra attempts, the test logs how many.
- The 45 s deadline is kept and its reason is now a comment: one lost claim needs the 30 s lease, up to one 5 s sweeper tick and the backoff, which measured about 37 s under load. With no lost claim, the test still finishes in about 2 s.
- No sleeps, retries or deadlines were added or widened.
- The old `>1 attempts` check is gone. It is replaced by the stronger "one `COMPLETED` attempt and explained extras".

## Verify (Decided, executed)
1. Base failure counts: idle 3/30, under load 2/30 (above).
2. After the fix:
   - Idle `-count=30`: `rc=0 secs=103 PASS=30 FAIL=0 SKIP=0`. One run hit the lost-claim path: `postgres_wiring_test.go:723: 51 attempts for 50 jobs: each extra attempt was swept LOST/LEASE_EXPIRED and retried`.
   - Under load `-count=20`: `rc=0 secs=214 PASS=20 FAIL=0 SKIP=0`. The same log line appeared 3 times.
3. Mutation, in the throwaway worktree `~/mc-mut-claude` (removed afterwards; `ls` reports `No such file or directory`). In `internal/storage/postgres/repository.go` `CommitAttempt`, the first successful commit per coordinator process marks the attempt `COMPLETED` but sends the job to `RETRYING`, so that job runs twice:
```
=== RUN   TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart
    postgres_wiring_test.go:707: INVARIANT VIOLATION: job job_1_b1ea24c5a19c has 2 COMPLETED attempts, want exactly 1
    postgres_wiring_test.go:707: INVARIANT VIOLATION: job job_29_61b8d955e03b has 2 COMPLETED attempts, want exactly 1
    postgres_wiring_test.go:723: 52 attempts for 50 jobs: each extra attempt was swept LOST/LEASE_EXPIRED and retried
--- FAIL: TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart (3.83s)
FAIL
```
   This exposed a misleading log line: it also printed on failure. Commit `3a2ddf1` now prints it only when the invariants held. The mutation was not rerun after that one-line change.
4. Gates:
   - `make gate` on the rebased tip: `PASS 601 SKIP 144 FAIL 0`, `DB COVERAGE OK: 265 database skips, each in exactly one target`, `GATE PASSED`.
   - `(make test-db > log 2>&1; echo rc=$?)`: `test-db rc=0`, top-level `PASS 227 SKIP 0 FAIL 0`, with this test at `--- PASS (2.06s)`.
   - `(make test-security > log 2>&1; echo rc=$?)`: `test-security rc=0`, top-level `PASS 84 SKIP 0 FAIL 0`.
   - test-db and test-security ran on the pre-rebase tip, which had the same test code. The rebase added only docs commits from main. The counts are top-level `^--- ` lines only, so they are not comparable with counts that include subtests.
5. `git diff --stat origin/main` (`04a5565`), before this report:
```
 tests/integration/postgres_wiring_test.go | 93 ++++++++++++++++++-------------
 1 file changed, 55 insertions(+), 38 deletions(-)
```

## Known gaps / not checked
- Worker processes log nothing to the test's stderr in these runs. "The worker never ran attempt 1" is shown by the code path and by the empty output of attempt 1, not by a worker log line.
- Pass counts are evidence, not proof. The lost-claim path ran 4 times under the fixed test and passed each time.
- The overlap check compares `finished_at` with the next attempt's `started_at`. Both are DB timestamps; the retry backoff (at least about 0.7 s in the dumps) keeps them apart.
- Proposed, not done: the 30 s retry cost of a lost claim response could be avoided by the worker resending the poll with an idempotency key, or by the coordinator replaying the assignment. That is a design change for the owner, and it is not needed for correctness.

## Security review
No production or protocol code changed. The finding confirms the lease model's recovery path: a claim whose response is lost cannot be committed by anyone, because no worker holds the token. It is closed by the sweeper. The mutation shows the fixed test still fails on double execution. No findings.
