# Review V3-4a

Commit reviewed: `ae1d7eb` (`origin/agent/claude/V3-4a`; code commit `84fdddf`)
Merged `origin/main`: `415e83c` (already ancestor of `ae1d7eb`)
Verdict: **APPROVE**

No blocker or major findings. One pre-existing minor finding (`F-V3-4a-1`, reported by the builder) was traced end-to-end and confirmed; it does not block the two-machine run (V3-4d).

## Orchestrator decisions recorded

1. **Expired certificate behaviour:** A worker with an expired certificate keeps retrying with the clear error log; it does not exit (its own clock may be the wrong one, and an exit would only turn into a restart loop under the service planned in V3-4e).
2. **ADR-0025 amendment AM-3:** Applied by V3-4e (docs), not by this slice.

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| Mutant M0 (control) | `go test -v -run '^TestWorker_(CertRenew_.*\|StartWithExpiredCert\|RenewsAtTwoThirds\|RunWaitsForRenewal)$' ./internal/worker/` | `PASS`, `ok github.com/BlaZe08-Dev/MiniCloud/internal/worker 1.044s`, exit 0 | Yes |
| Mutant M1 (original single-timer loop) | Same command in `~/mc-mut-gemini` with original `certRenewLoop` | `FAIL`: `TestWorker_CertRenew_ClockJump`, `TestWorker_CertRenew_NoHotLoop`, `TestWorker_CertRenew_Expired`, `20.944s`, exit 1 | Yes |
| Mutant M2 (wait not capped at 1 h) | Same command in `~/mc-mut-gemini` with `wait = due` | `FAIL`: `TestWorker_CertRenew_ClockJump` (`enroll_test.go:458: timed out waiting for the loop's next wait`), `10.995s`, exit 1 | Yes |
| Mutant M3 (no floor after success) | Same command in `~/mc-mut-gemini` with `continue` on success | `FAIL`: `TestWorker_CertRenew_NoHotLoop` (`enroll_test.go:469: timed out waiting for the loop's next wait`), `21.000s`, exit 1 | Yes |
| 50× `-race` worker renewal tests | `flock ~/.minicloud-heavy.lock go test -timeout 25m -race -count=50 -v -run '^TestWorker_(CertRenew_.*\|StartWithExpiredCert\|RenewsAtTwoThirds\|RunWaitsForRenewal\|RunCancelledDuringRegistrationReturnsNil\|RenewalCrashAtEachStep\|RevokedStops)$' ./internal/worker/` | 9 tests × 50 PASS = 450 PASS, 0 FAIL, 0 DATA RACE, `321.263s`, exit 0 | Yes |
| `make gate` | `flock ~/.minicloud-heavy.lock make gate` | `PASS 1051 SKIP 259 FAIL 0`, `DB COVERAGE OK: 812 database skips, each in exactly one target`, `GATE PASSED`, exit 0 | Yes |
| `make test-db` | `flock ~/.minicloud-heavy.lock make test-db` | `PASS 414 SKIP 0 FAIL 0`, exit 0 | Yes |

## Detailed checks (`file:line` evidence)

1. **G1 (wall-clock re-check ≤ 1 h, suspend recovery, no busy loop, clean stop):** Confirmed by code reading and execution. `certRenewLoop` (`internal/worker/enroll.go:192-212`) recomputes `due := renewAt(a.nodeCert.Load().Leaf).Sub(a.now())` on every iteration and caps the wait at `renewRetryMax` (`time.Hour`, `internal/worker/enroll.go:185`) via `min(due, renewRetryMax)` (`internal/worker/enroll.go:198`). `a.pollSleep(ctx, wait)` (`internal/worker/client.go:208-215`) selects on `t.C()` and `ctx.Done()`, and `certRenewLoop` returns immediately when `ctx.Err() != nil` (`internal/worker/enroll.go:208-210`). `TestWorker_CertRenew_ClockJump` (`internal/worker/enroll_test.go:453-463`) verifies that jumping `a.now` forward 61 days without advancing the timer renews within one hour of timer time.
2. **G2 (1 h floor after success, normal 2/3 renewal without drift):** Confirmed by code reading and execution. `wait := renewRetryMax` (`internal/worker/enroll.go:195`) is used after a successful `renewNodeCert(ctx)` (`internal/worker/enroll.go:204-205`), enforcing a 1-hour floor even when the worker clock is far ahead (`TestWorker_CertRenew_NoHotLoop`, `internal/worker/enroll_test.go:467-477`). On a normal clock, `due > 0` waits `min(due, 1h)` until `due <= 0`, renewing at 2/3 lifetime (`TestWorker_RenewsAtTwoThirds`).
3. **Expired certificate handling:** Confirmed by code reading and execution. `logIfCertExpired` (`internal/worker/enroll.go:217-222`) checks `a.now().After(notAfter)` and logs an `ERROR` naming `worker enroll --force --token-file <file>` (matching `cmd/worker/main.go:23`) and `not_after` only (no key or token). Called in `certRenewLoop` (`internal/worker/enroll.go:203`, verified by `TestWorker_CertRenew_Expired`) and in `waitApproved` (`internal/worker/enroll.go:167`, verified by `TestWorker_StartWithExpiredCert` where a worker started with an expired certificate logs the error, never registers, and stops cleanly on `ctx` cancel).
4. **Atomic `.new` + rename and `internal/worker/client.go` diff:** Confirmed by `git diff origin/main...HEAD -- internal/worker/client.go` (only a 1-line comment addition on `now` at `internal/worker/client.go:178-179`) and `writeNodePair` / `installPair` (`internal/worker/enroll.go:282-328`) remaining untouched.
5. **F-V3-4a-1 trace (worker renew → coordinator issue):** Confirmed by code reading.
   - `certRenewLoop` (`internal/worker/enroll.go:201`) computes `wait = ComputeBackoffWithJitter(failures, time.Second, renewRetryMax)`.
   - `ComputeBackoffWithJitter` (`internal/worker/client.go:87-101`) clamps `failureCount` at `5` (`multiplier = 16`, `dur = 16s`, `jitterFrac` in `[0.5, 1.0)`), so retries occur every **8–16 s** and never reach `renewRetryMax` (1 h).
   - `renewNodeCert` (`internal/worker/enroll.go:224-269`) generates a fresh keypair and CSR (`pki.NewNodeKey(nodeID)` at line 231), sends `POST /v1/enroll/renew`, and writes the pair via `writeNodePair` (line 263).
   - On the coordinator, `HandleEnrollRenew` (`internal/api/enroll.go:151-177`) calls `h.issuer.IssueNode(...)` (line 160) and `h.auth.RenewNodeCredential(r.Context(), p.Serial, cred)` (line 166).
   - `RenewNodeCredential` (`internal/storage/postgres/enroll.go:164-198`, `internal/storage/inmemory_enroll.go:106-121`) inserts a **new** `approved` row in `node_credentials` (`insertCred` at line 191) and an `AuditNodeRenewed` event without revoking `oldSerial`.
   - Therefore, if `writeNodePair` fails (e.g. disk full or read-only filesystem) after the coordinator returns 200 OK, `a.nodeCert` is not updated (line 266 is skipped) and each 8–16 s retry creates another `approved` `node_credentials` row and audit event on the coordinator.
   - **Severity:** **Minor** (pre-existing). Requires a local disk-write failure on a healthy, authenticated node. **Does not** need to be fixed before the two-machine run (V3-4d).

## Findings

- **F-V3-4a-1 (pre-existing, Minor, confirmed by code reading):** Failed certificate renewals retry every 8–16 s (`ComputeBackoffWithJitter` clamps `failureCount` at 5), and if the failure occurs in `writeNodePair` after `POST /v1/enroll/renew` succeeds, each retry inserts a new `approved` `node_credentials` row and audit event on the coordinator. Does not block V3-4d.

## Attacks attempted that did NOT find issues

- Clock jump forward past 2/3 lifetime without timer progress (`TestWorker_CertRenew_ClockJump`).
- Clock 70 days ahead attempting hot-loop renewal (`TestWorker_CertRenew_NoHotLoop`).
- Expired certificate in renewal loop and at startup (`TestWorker_CertRenew_Expired`, `TestWorker_StartWithExpiredCert`).
- Secret leakage check in `logIfCertExpired` (`internal/worker/enroll.go:217-222`): logs only `not_after`.

## Tests added

None (audit only; no production or test code changes).
