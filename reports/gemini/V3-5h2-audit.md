Task: V3-5h2-audit
Branch: agent/gemini/V3-5h2-audit
Work tip (last commit before this report): ab2a18b
Date: 2026-12-23

V3-5h2-audit is complete on `agent/gemini/V3-5h2-audit` (review in `docs/agents/reviews/V3-5h2-audit.md`).

**Verdict: CHANGES REQUIRED** (1 minor finding):
- **F-V3-5h2-audit-1** (minor, executed): `ParseCoordinatorURLs` in `internal/pki/failover.go` compares `strings.ToLower(u.Host)` without normalizing the default `https` port `:443`, so `https://a,https://a:443` and `https://[::1],https://[::1]:443` are accepted instead of refused as duplicates (`TestFailover_Audit_DefaultPortDuplicate` in `internal/pki/failover_audit_test.go`).

All other audit checks (items 1–8) passed:
- Never twice: `TestFailover_Audit_ConnDiesDuringWrite`, `TestFailover_Audit_HTTP2GoAway` (PASS).
- Never to a wrong server: `TestFailover_Audit_ExpiredServerCert` on both stacks and HTTP/1.1 + HTTP/2 (PASS).
- One slow URL must not hurt others: `TestFailover_Audit_ConcurrentHangAndCancelNoLeaks` with 20 concurrent requests, caller cancellation, and goroutine leak check (PASS).
- Leases: `TestFault_TLS_URLSwitchThreeURLsDefaultSettings` with default 30 s lease, default 3 s `ConnectAttemptLimit`, 3 URLs (2 dead/hanging) -> PASS (12.23s).
- Kill switch: `TestFailover_Audit_DistrustDuringCertRenewal` (PASS).
- `https` checks: `TestFailover_Audit_HTTPSChecks` (upper case, spaces, IPv6 `[::1]`) PASS; `TestFailover_Audit_DefaultPortDuplicate` FAIL (F-V3-5h2-audit-1).
- `enroll` with a list: `TestFailover_Audit_EnrollOneTimeToken` (PASS).
- Docs: `docs/configuration.md`, ADR-0025 Section 3.5, and ADR-0028 Sections 17, 18.1, 18.2 match the implementation.

Gates and mutation proofs:
- `make gate` (before audit tests): `go test -v -race -count=1 ./...` PASS 1180, SKIP 267, FAIL 0 (`scripts/check-db-coverage.sh` failed on `origin/main`'s `TestRestoreDrill_Audit_CountsOrderUnderParallelPlan`).
- `flock ~/.minicloud-heavy.lock make test-db`: PASS 420, SKIP 0, FAIL 0.
- `flock ~/.minicloud-heavy.lock make test-security`: PASS 93, SKIP 0, FAIL 0.
- 4 compiling mutation proofs (`A1_conn_dies_during_write_moves_on`, `A2_expired_cert_insecure_skip_verify`, `A3_distrust_outside_failover_renewal`, `A4_enroll_no_failover`) all KILLED in throwaway worktree `~/mc-mut-gemini/v35h2-audit`.
- `make test-docs`: passed.

## Fix round 1 (V3-5h2-fix2)

- **Verdict: APPROVE**
- Merged `origin/main` (`2b70d66`) into `agent/gemini/V3-5h2-audit`.
- Fixed `F-V3-5h2-audit-1` in `internal/pki/failover.go` (`ParseCoordinatorURLs`): normalizes the deduplication key using `net.JoinHostPort(strings.ToLower(u.Hostname()), port)` with default `port = "443"`, and refuses empty ports (`strings.HasSuffix(u.Host, ":")`); returned URLs stay as written.
- Updated `TestFailover_Audit_DefaultPortDuplicate` (`internal/pki/failover_audit_test.go`) with reverse order, empty ports, and non-443 opposite cases (`https://a,https://a:8443`, `https://[::1],https://[::1]:8443`); killed mutation proof in throwaway worktree `~/mc-mut-gemini/v35h2-fix2`.
- Clarified in `docs/agents/reviews/V3-5h2-audit.md` that in `TestFault_TLS_URLSwitchThreeURLsDefaultSettings`, URL 2 (hanging blackhole) is dead at the start and URL 1 (fault proxy) dies mid-job via `px.Close()`.
- Gates after fix:
  - `make gate`: `GATE PASSED` (`PASS 1198 SKIP 268 FAIL 0`).
  - `flock ~/.minicloud-heavy.lock make test-db`: `DB: PASS 421 SKIP 0 FAIL 0`.
  - `flock ~/.minicloud-heavy.lock make test-security`: `SECURITY: PASS 93 SKIP 0 FAIL 0`.
  - `make test-docs`: passed.
