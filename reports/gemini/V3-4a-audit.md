Task: V3-4a-audit
Branch: agent/gemini/V3-4a-audit
Work tip (last commit before this report): 20a9efc
Date: 2026-12-17

# Review V3-4a

Commit reviewed: `ae1d7eb` (`origin/agent/claude/V3-4a`; code commit `84fdddf`)
Verdict: **APPROVE**

## Findings
- **F-V3-4a-1 (pre-existing, Minor, confirmed by code reading):** `certRenewLoop` (`internal/worker/enroll.go:201`) calls `ComputeBackoffWithJitter(failures, time.Second, renewRetryMax)`, which clamps `failureCount` at `5` (`internal/worker/client.go:91-93`), capping retries at 8–16 s instead of 1 h. If `POST /v1/enroll/renew` succeeds on the coordinator (`HandleEnrollRenew` -> `h.issuer.IssueNode` -> `RenewNodeCredential` inserting a new `approved` row in `node_credentials` without revoking `oldSerial`, `internal/api/enroll.go:160-166`, `internal/storage/postgres/enroll.go:164-198`, `internal/storage/inmemory_enroll.go:106-121`) and `writeNodePair` (`internal/worker/enroll.go:263`) then fails on disk, `a.nodeCert` is not updated and each 8–16 s retry creates another `approved` credential row and audit event. Does **not** need to be fixed before the two-machine run (V3-4d).

## Orchestrator decisions recorded
1. A worker with an expired certificate keeps retrying with the clear error log and does not exit (its own clock may be wrong, and exiting would create a restart loop under the V3-4e service).
2. ADR-0025 amendment AM-3 is applied by V3-4e (docs), not by this slice.

## Verification summary
- **G1 & G2 (`internal/worker/enroll.go:185,192-212`, `internal/worker/client.go:208-215`):** Re-checks `renewAt` against `a.now()` on every loop, caps waits at `renewRetryMax` (`time.Hour`), enforces a 1-hour floor after a successful renewal, and exits cleanly on `ctx.Done()`.
- **Expired cert (`internal/worker/enroll.go:167,203,217-222`):** `logIfCertExpired` logs `worker enroll --force --token-file <file>` and `not_after` only (no secret) in both `certRenewLoop` and `waitApproved`.
- **Atomic `.new` + rename & `client.go` diff (`internal/worker/enroll.go:282-328`, `internal/worker/client.go:178-179`):** Untouched except for a 1-line comment on `now`.
- **Mutants (in `~/mc-mut-gemini`, removed after):** M0 control passed (`1.044s`); M1 (single-timer) failed (`20.944s`); M2 (uncapped wait) failed (`10.995s`); M3 (no floor after success) failed (`21.000s`).
- **50× `-race` (`flock ~/.minicloud-heavy.lock`):** All 9 renewal/enrollment tests passed 50/50 (`450 PASS, 0 FAIL, 0 DATA RACE, 321.263s`).
- **Gates:** `flock ~/.minicloud-heavy.lock make gate` (`PASS 1051 SKIP 259 FAIL 0`, `DB COVERAGE OK: 812`), `flock ~/.minicloud-heavy.lock make test-db` (`PASS 414 SKIP 0 FAIL 0`), `make test-docs` passed.
