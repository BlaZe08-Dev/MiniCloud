# Review V3-4b

Commit reviewed: `d32c2a7` (`agent/gemini/V3-4b`), audited at `c450258` after merging `origin/main` (`ca494c6`). The only conflict was `docs/agents/TASKS.md`; both sides kept. Auditor: Claude Code. Date: 2026-12-18.

Verdict: **CHANGES REQUIRED**. 2 major, 7 minor. All are gaps in the tests; no production bug was found. The majors are F-1 (a bypassed proxy can pass) and F-2 (the short-partition test does not prove that renewal survives the cut). Both have small fixes that were tried in a throwaway worktree.

Machine: AMD Ryzen 7 7445HS, 14 GiB RAM, go1.27.4, `-race`. Database: `minicloud_claude_test` only. The database URL was exported, never put on a command line.

## Handoff claims re-run

| Claim | Result | Match |
|---|---|---|
| 20 runs, no flake | `top PASS 140 SKIP 0 FAIL 0`, incl. subtests `PASS 340 FAIL 0`, `1775.448s`, exit 0 | yes |
| `make test-security` | exit 0; `PASS 91 SKIP 0 FAIL 0`, incl. subtests 257; all seven `TestFault_TLS_*` passed | yes |
| `make test-db` | exit 0; `PASS 414 SKIP 0 FAIL 0`, incl. subtests 1200 | yes |
| `make gate` | `GATE PASSED`; `PASS 1056 SKIP 261 FAIL 0`, incl. subtests 3338 / 824 / 0; the seven tests compile and skip | yes |
| `InsecureSkipVerify` mutant fails `TestFault_TLS_ServerNameChange` | fails at line 607 | yes |
| "Proxy bypass is guarded by `assertProxyTrafficBeforeAndNoneDuring`" | three tests pass with their positive subtest bypassed | **no** (F-1) |
| "No deviations from ADR-0027 Section 6 or Section 9.1" | F-1 to F-6 and F-9 | **no** |
| List sorted and complete | `LC_ALL=C sort -c` passes; identical to `go test -list` | yes |
| No production Go change | confirmed from the diff | yes |

## Section 9.1, row by row

Mutants were applied one at a time in `~/mc-mut-claude` (removed afterwards). All results are **executed**.

| Row | Control present | Mutant tried | Caught? |
|---|---|---|---|
| `TestWorker_CertRenew_ClockJump`, `TestWorker_CertRenew_NoHotLoop` | V3-4a, not this slice | not repeated; `docs/agents/reviews/V3-4a-audit.md` has them. Both pass in `make gate` | n/a |
| `TestFault_TLS_PartitionShort_AttemptSurvives` | yes, subtest | worker aborts on the first failed renewal | **no** (F-2) |
| | | worker stops renewing after one failed renewal | **no** (F-2) |
| | | sweep disabled | yes, the control fails |
| `TestFault_TLS_PartitionLong_RetryAndLate409` | **no** "heal before expiry" control (F-4) | accept a commit on a `LOST` attempt | yes, F2b fails |
| | | 409 on renewal does not abort | yes, F2 fails |
| | | heal after 1 s | yes, F2 fails |
| `TestFault_TLS_CoordinatorRestartDuringPartition` | yes, subtest | no startup grace | yes |
| | | grace at its 3 s minimum, heal 5 s later | yes |
| `TestFault_TLS_FlappingLink` | yes, subtest | stop renewing, or abort, after one failed renewal | yes, both |
| `TestFault_TLS_SlowLink` | yes, 1500 ms phase | proxy delay not applied | yes |
| | | server timeouts raised to 60 s | **no** (F-3) |
| `TestFault_TLS_ServerNameChange` | yes, first phase | `InsecureSkipVerify` | yes |
| `TestFault_TLS_WorkerFrozen` | yes, short freeze | sweep disabled | yes, the long freeze fails |

The three the task asked for:

```
M1  accept a commit on a LOST attempt
    tls_realproc_test.go:400: attempts = [#1 COMPLETED wz][#2 RUNNING wb], want LOST then COMPLETED
    --- FAIL: .../F2b:_task_finishes_during_long_partition_and_late_result_gets_409 (5.02s)
M2t grace at minimum, heal after it
    tls_realproc_test.go:467: attempts = [#1 LOST w1][#2 COMPLETED w1], want single COMPLETED attempt
    --- FAIL: .../heal_within_startup_grace (13.54s)
M3  InsecureSkipVerify
    tls_realproc_test.go:607: worker did not log TLS name verification failure; log:
--- FAIL: TestFault_TLS_ServerNameChange (16.78s)
```

## Findings

All line numbers are in `tests/faultinject/tls_realproc_test.go` unless another file is named.

### F-1 (major): a test can pass with the proxy bypassed

Location: `assertProxyTrafficBeforeAndNoneDuring`. Evidence: **executed**.

ADR-0027 Section 9.1 says "a proxy that was bypassed cannot pass". The helper needs `ForwardedChunks > 0` before the fault and no change during it. Enrollment already goes through the proxy, so the first condition holds before the worker starts. A bypassed worker sends nothing through the proxy, so the second holds as well.

Repro: after enrollment, start the worker of the subtests "survives short partition", "heal within startup grace" and "up periods allow renewal" with `e.url` instead of `pxURL`:

```
--- PASS: TestFault_TLS_PartitionShort_AttemptSurvives (8.74s)
--- PASS: TestFault_TLS_CoordinatorRestartDuringPartition (16.00s)
--- PASS: TestFault_TLS_FlappingLink (21.63s)
exit=0
```

If **every** worker is bypassed, the controls fail, so today's shared wiring is protected indirectly. The guard itself detects nothing: the positive subtests pass with no fault applied.

Suggested fix: also require that the worker tried to use the proxy during the fault, meaning `ClientChunks + Accepted` grew. Tried: the four partition tests pass unchanged, and all three bypassed subtests fail with "no worker traffic reached the proxy during the fault".

### F-2 (major): the short-partition test does not prove that renewal survives the cut

Location: `TestFault_TLS_PartitionShort_AttemptSurvives`, line 259 (`durMS := 3000`). Evidence: **executed**.

F1 says that renewals fail and retry without aborting the task, and that the next renewal after healing extends the lease. The job lasts 3 s. The cut starts after the first renewal at about 1 s, and the renewal sent during the cut times out only at about 3 s, when the task is already done. The lease from the first renewal lasts until about 4 s, so attempt 1 commits without any later renewal.

Two mutants that break F1 both pass: abort on the first failed renewal, and stop renewing after it.

Suggested fix: `durMS := 6000`. Tried: the unmodified code passes (one run), and both mutants fail with `attempts = [#1 LOST w1][#2 COMPLETED w1], want single COMPLETED attempt`.

### F-3 (minor): the 1500 ms phase shows "slow", not "cannot connect"

Location: `TestFault_TLS_SlowLink`, line 569. Evidence: **executed**.

The test waits 6 s and checks that `w2` is not registered. With the server's 2 s, 5 s and 10 s limits all raised to 60 s the test still passes, because registration takes longer than 6 s at this delay anyway. The test comment credits the server limits, which the test does not exercise. The ADR's own control (the delay is applied) does work.

Suggested fix: wait longer, or check for the connection error in the worker log. With a 25 s wait the real code passes and the raised limits fail (`w2 registered despite 1500ms one-way delay`). Shorter waits were not tried.

### F-4 (minor): the "heal before expiry" control is missing

Location: `TestFault_TLS_PartitionLong_RetryAndLate409`. Evidence: **confirmed by code reading**.

Section 9.1 lists "Heal before expiry: no second attempt" for this test. The positive subtest of the short-partition test covers the same case, so this is a missing or unexplained control rather than an untested behaviour. The report does not mention it, and it records only one mutant run, although spec 197 asks for a control or mutant per test.

Suggested fix: add the subtest, or state in the report that the short-partition test serves as the control, after fixing F-2.

### F-5 (minor): F2b does not assert that the late result arrived, and half of F2b is untested

Location: line 405 (`n > 1`). Evidence: **executed** for delivery, **confirmed by code reading** for the rest.

The subtest name says "late result gets 409", but zero late results also passes. In 3 probe runs the result did arrive each time (`status 409`, one `DIAGNOSTIC_LATE_RESULT`), so the subtest works today, but it would not notice if delivery stopped. ADR-0027 F2b also says "Healed before the sweep: accepted" for a task that finished during the cut; no test covers that.

Suggested fix: wait for the worker's rejection line or the diagnostic event before the final checks, and add the healed-before-the-sweep case.

### F-6 (minor): no entry in the fault plan

Location: `docs/fault-injection-plan.md`. Evidence: **confirmed by code reading**.

ADR-0027 Section 11 gives V3-4b "list and fault-plan entries". The plan has no row for the seven tests. Spec 197 did not give Gemini this file, so this is a gap in the spec; the orchestrator should assign it.

### F-7 (minor): helpers copied instead of reused

Location: `tlsRealEnv` methods `job`, `attempts`, `waitJob` and `submit`. Evidence: **executed** (diff).

`job` and `attempts` match the `realEnv` methods in `tests/faultinject/realproc_test.go` except for one variable name, and `waitJob` has the same logic. Spec 197 says "reuse their helpers; don't copy". The `sectest` helpers are reused properly.

Suggested fix: embed `realEnv` in `tlsRealEnv` and keep only what TLS changes.

### F-8 (minor): the proxy counter has a small race

Location: `assertProxyTrafficBeforeAndNoneDuring` and `tests/internal/sectest/proxy.go:203-208`. Evidence: **executed** with synthetic traffic.

A chunk that passed the mode check just before `SetMode` is counted just after it, which would fail a correct test. With one chunk per millisecond this happened in 20 of 5000 cuts. Real worker traffic is much sparser, and the 20 runs had no such failure, so a flake should be rare [Inferred].

Suggested fix: take the "before" value a few milliseconds after the fault starts.

### F-9 (minor): the restart test forces lease expiry in the database and does not say so

Location: line 440. Evidence: **confirmed by code reading**.

Both subtests set `lease_expires_at` into the past with an `UPDATE`, and the positive case heals as soon as the grace log line appears. The lease therefore never runs out because of the cut. The existing restart test uses the same method (`tests/faultinject/realproc_test.go:209`), and the grace mutants are caught, so the method is acceptable. The report should list it as a deviation.

## Other checks

- **Setup:** real `coordinator`, `worker` and `mc` binaries, auth `on`, enrolled and approved node certificates, 3 s lease. Real enrollment and approval are used, not fixtures.
- **Cleanup after a kill (executed):** `TestFault_TLS_PartitionLong_RetryAndLate409` was stopped after 8 s, once with SIGKILL and once with SIGTERM. Each time the coordinator, both workers and all three listening ports were gone within 1 s. Left behind each time: one `test_sec_*` schema and about 39 MB of temp files, including the throwaway CA key and admin token. That comes from the existing harness, because Go runs no cleanup on these signals, so it is not a V3-4b finding. I removed my own leftovers.
- **Cleanup after a test failure (executed):** after the failing mutant runs, no `test_sec_*` schema was left, and no run reported a leftover process.
- **Command-line password:** the builder's 20× command used `env MINICLOUD_TEST_DATABASE_URL="$URL"`, which the new orchestrator rule forbids. The rule is newer than the build, so this is a note, not a finding.

## Attacks attempted that did NOT find issues

- Accepting a commit on a `LOST` attempt, ignoring a 409 on renewal, removing the startup grace, disabling the sweep, skipping server verification, removing the proxy delay: all caught.
- Suspected that F2b ends before the late result is delivered: wrong, it arrives.

## Not tested

- Ctrl-C (SIGINT) during a run: my attempt was invalid, because the shell had SIGINT ignored for the background test.
- The suggested fixes were each run once, not 20 times.
- Real network, two clocks and real suspend (V3-4d).
- `origin/main` moved to `41bfb9f` (V3-4d) during the audit and was not merged again.

Tests added: none (findings only).
