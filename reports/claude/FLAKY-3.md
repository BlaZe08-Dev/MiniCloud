Task: FLAKY-3
Branch: agent/claude/FLAKY-3
Work tip (last commit before this report): 47b7d84
Date: 2026-12-01

# FLAKY-3 final report

**Diagnosis (Decided, executed).** The test uses `coordinator.NewService` with no `SetDispatchPolicy`, so the policy is `fifo_pull` (service.go:75; ADR-0017 Section 5.2 and note on tests). It submits 4 jobs (echo, 100 ms sleep, sha256_loop, echo); the assertion is `tests/integration/local_core_test.go:200` (before fix). Neither ADR-0017 nor ADR-0011 nor docs/protocol.md promises distribution under `fifo_pull` (ADR-0011 calls it raw unconstrained pull); distribution is reserved only under `round_robin`. So the test asserted something the policy does not guarantee: a bug in the test, not the code. Registration alone also does not mean a worker is polling.

**Base failure counts (executed).** Test alone -count=50, idle: 0 failures. Same under CPU load (one busy loop per core, nproc=12): 22 of 50 failed, all with `only observed: map[worker-integration-1:true]`.

**Fix (Decided), tests/integration/local_core_test.go only.** Combination of (a) and (b):
- (a) a handler wrapper records POST /v1/workers/{id}/poll; the test waits until both workers have polled before submitting.
- (b) two 1 s sleep jobs lead the queue, so a worker holding them is busy while the other worker's next poll (200 ms idle interval) takes the rest.
No timeout, retry or longer wait was added. Every other assertion kept, including the final both-workers check.

**Verify (executed).**
1. Post-fix, alone -count=100, idle: 0 failures (ok, 158.9 s).
2. Post-fix, -count=50 under the same CPU load: 0 failures (ok, 121.9 s).
3. Positive control: killing worker 2 after the poll gate makes the test fail at the distribution assertion: `only observed: map[worker-integration-1:true]`. Reverted.
4. make gate (idle): PASS 599 SKIP 142 FAIL 0.
5. git diff --stat origin/main: tests/integration/local_core_test.go only (the report is committed after).

**Not done / risk.** stress-ng not installed; load was shell busy loops. The fix is probabilistic in one narrow way: it fails only if the second worker does not poll for about 1 s after being seen polling. Temporary diagnostics (step 1.3) were not needed. Dispatch assertion is unchanged in meaning, so no Gemini audit needed.
