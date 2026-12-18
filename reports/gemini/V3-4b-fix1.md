Task: V3-4b-fix1
Branch: agent/gemini/V3-4b
Work tip (last commit before this report): c8d2509
Date: 2026-12-18

# Handoff V3-4b-fix1 (Fix round 1)

Branch / last work commit: `agent/gemini/V3-4b` at `c8d2509` (merged `origin/agent/claude/V3-4b-audit` at `d67bb45` and `origin/main` at `41bfb9f`).

## Findings F-1 to F-9 mapping

| Finding | What changed | Evidence |
|---|---|---|
| F-1 (major) | `assertProxyTrafficBeforeAndNoneDuring` in `tests/faultinject/tls_realproc_test.go` now also asserts `ClientChunks + Accepted` grew during the fault (`no worker traffic reached the proxy during the fault`). | **executed**: bypassing the proxy on `survives_short_partition` fails (`before=4 after=4`); 20x `-race` passes. |
| F-2 (major) | `TestFault_TLS_PartitionShort_AttemptSurvives` in `tests/faultinject/tls_realproc_test.go` sets `durMS := 6000` (was `3000`). | **executed**: both renewal mutants F-2a and F-2b fail; 20x `-race` passes. |
| F-3 (minor) | `TestFault_TLS_SlowLink` in `tests/faultinject/tls_realproc_test.go` waits `25 * time.Second` (was `6 * time.Second`) during the 1500 ms delay phase. | **executed**: raising server limits to 60 s fails (`w2 registered despite 1500ms one-way delay`); 20x `-race` passes. |
| F-4 (minor) | Added `"heal before expiry: no second attempt"` subtest to `TestFault_TLS_PartitionLong_RetryAndLate409` in `tests/faultinject/tls_realproc_test.go`. | **executed**: passes in 20x `-race` and `make test-security`. |
| F-5 (minor) | `F2b: task finishes during long partition and late result gets 409` now waits for and asserts `DIAGNOSTIC_LATE_RESULT == 1`; added `"F2b: task finishes during partition and heals before sweep: accepted"` subtest. | **executed**: M1 mutant fails waiting for `DIAGNOSTIC_LATE_RESULT == 1`; 20x `-race` passes. |
| F-6 (minor) | Added Section 5 ("ADR-0027 mTLS Network Fault Scenarios (V3-4b)") covering all seven `TestFault_TLS_*` tests in `docs/fault-injection-plan.md` with `(executed)` markings, fault, injection, expected outcome, and evidence. | **executed**: `make test-docs` passes (`ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.858s`). |
| F-7 (minor) | Embedded `*realEnv` in `tlsRealEnv` (`tests/faultinject/tls_realproc_test.go`), added `client` and `bearer` fields to `realEnv` (`tests/faultinject/realproc_test.go`), and deleted the copied `submit`, `job`, `attempts`, and `waitJob` methods from `tlsRealEnv`. | **executed**: `go build ./...`, `go vet ./...`, and 20x `-race` pass. |
| F-8 (minor) | `assertProxyTrafficBeforeAndNoneDuring` now sets the proxy mode, sleeps `10 * time.Millisecond` so any in-flight chunk finishes, and then snapshots `beforeFwd` and `beforeTry`. | **executed**: 20x `-race` passes with 0 flakes. |
| F-9 (minor) | Documented the forced `lease_expires_at` `UPDATE` deviation in `TestFault_TLS_CoordinatorRestartDuringPartition` below. | **confirmed by code reading** (`tests/faultinject/tls_realproc_test.go`, matching `tests/faultinject/realproc_test.go`). |

## Deviations from the design doc

- **F-9 (restart test forced lease expiry):** Both subtests of `TestFault_TLS_CoordinatorRestartDuringPartition` force `lease_expires_at` into the past with `UPDATE attempts SET lease_expires_at = clock_timestamp() - interval '1 second' WHERE state = 'RUNNING'` while the coordinator is down, and the positive subtest heals as soon as `held back by grace` is logged. Reason: matches `TestFault_CoordinatorKill9_StartupGrace_SurvivingCommit` in `tests/faultinject/realproc_test.go` so the 3 s lease expires deterministically during the coordinator kill/restart without waiting for wall-clock expiry, while still exercising the startup grace hold-back and post-grace reap paths.

## Mutant proofs (6/6 caught in throwaway worktree `~/mc-mut-gemini`, removed afterwards)

All mutants were run with `MINICLOUD_TEST_DATABASE_URL` exported from `.env` against `minicloud_gemini_test`, then reverted (`git checkout -- .`) and the throwaway worktree removed (`git worktree remove ~/mc-mut-gemini`). `git diff --stat` in `~/MiniCloud-gemini` confirmed only the intended files changed.

1. **F-1 (start `survives_short_partition` worker on `e.url` instead of `pxURL`):**
```text
    tls_realproc_test.go:232: no worker traffic reached the proxy during the fault (before=4 after=4)
--- FAIL: TestFault_TLS_PartitionShort_AttemptSurvives (4.43s)
    --- FAIL: TestFault_TLS_PartitionShort_AttemptSurvives/survives_short_partition (4.43s)
```
2. **F-2a (abort on first failed renewal in `internal/worker/client.go`):**
```text
    tls_realproc_test.go:253: attempts = [#1 FAILED w1][#2 COMPLETED w1], want single COMPLETED attempt
--- FAIL: TestFault_TLS_PartitionShort_AttemptSurvives (12.16s)
    --- FAIL: TestFault_TLS_PartitionShort_AttemptSurvives/survives_short_partition (12.16s)
```
3. **F-2b (stop renewing after first failed renewal in `internal/worker/client.go`):**
```text
    tls_realproc_test.go:253: attempts = [#1 LOST w1][#2 COMPLETED w1], want single COMPLETED attempt
--- FAIL: TestFault_TLS_PartitionShort_AttemptSurvives (13.99s)
    --- FAIL: TestFault_TLS_PartitionShort_AttemptSurvives/survives_short_partition (13.99s)
```
4. **F-3 (raise server `DefaultReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout` to 60 s in `internal/api/server.go`):**
```text
    tls_realproc_test.go:621: w2 registered despite 1500ms one-way delay
--- FAIL: TestFault_TLS_SlowLink (29.41s)
```
5. **M1 (skip `AttemptLost` rejection on commit in `internal/storage/postgres/repository.go`):**
```text
    tls_realproc_test.go:345: expected 1 DIAGNOSTIC_LATE_RESULT event, got 0; wz log:
...
--- FAIL: TestFault_TLS_PartitionLong_RetryAndLate409 (22.63s)
    --- FAIL: TestFault_TLS_PartitionLong_RetryAndLate409/F2b:_task_finishes_during_long_partition_and_late_result_gets_409 (22.63s)
```
6. **`InsecureSkipVerify: true` in `internal/pki/pki.go`:**
```text
    tls_realproc_test.go:657: worker did not log TLS name verification failure; log:
...
--- FAIL: TestFault_TLS_ServerNameChange (16.97s)
```

## Commands run + real output

1. **20x run (`flock ~/.minicloud-heavy.lock go test -v -race -timeout 60m -count=20 -run 'TestFault_TLS_' ./tests/faultinject/`):**
```text
TOP PASS 140 SKIP 0 FAIL 0
20x incl-subtests: PASS 380 SKIP 0 FAIL 0
--- PASS: TestFault_TLS_WorkerFrozen (9.50s)
    --- PASS: TestFault_TLS_WorkerFrozen/frozen_shorter_than_lease_commits (2.70s)
    --- PASS: TestFault_TLS_WorkerFrozen/frozen_longer_than_lease_is_swept_and_retried (6.80s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/faultinject	2584.370s
```
(Note: an earlier run without `-timeout 60m` hit Go's default 10m timeout at `600.023s` with 32 PASS, 0 FAIL.)

2. **`flock ~/.minicloud-heavy.lock make test-security`:**
```text
sec top: PASS 91 SKIP 0 FAIL 0
sec incl-subtests: PASS 259 SKIP 0 FAIL 0
--- PASS: TestAbuse_WorkerVersion_InvalidUTF8_StoredAsReplacement (0.31s)
    --- PASS: TestAbuse_WorkerVersion_InvalidUTF8_StoredAsReplacement/memory (0.00s)
    --- PASS: TestAbuse_WorkerVersion_InvalidUTF8_StoredAsReplacement/postgres (0.31s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/abuse	52.065s
```

3. **`flock ~/.minicloud-heavy.lock make gate`:**
```text
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 826 database skips, each in exactly one target
PASS 1056 SKIP 261 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	2.038s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 826 database skips, each in exactly one target
GATE PASSED (261 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

4. **`make test-docs`:**
```text
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.858s
```

## Security review

- **Production code:** No production Go code was changed.
- **Assumptions challenged & attacks tried:** Verified via 6 executed mutant proofs that proxy bypass (F-1), premature renewal abort or stop (F-2a, F-2b), raised server HTTP timeouts (F-3), missing `AttemptLost` rejection on late commit (M1), and `InsecureSkipVerify: true` all fail the tests.
- **Not tested:** Two-machine real-network faults and clock skew (covered by V3-4d).
- **Findings:** None remaining open.
