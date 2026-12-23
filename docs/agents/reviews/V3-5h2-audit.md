# Review V3-5h2-audit

Commit reviewed: `e738088` (`origin/agent/claude/V3-5h2`, after `V3-5h2-fix1`), merged with `origin/main` (`b73ae20`..HEAD) on `agent/gemini/V3-5h2-audit`.
Verdict: CHANGES REQUIRED

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `make gate` (before audit tests) | `make gate` | `go test -v -race -count=1 ./...` -> `PASS 1180 SKIP 267 FAIL 0`; `scripts/check-db-coverage.sh` failed only on `origin/main`'s `TestRestoreDrill_Audit_CountsOrderUnderParallelPlan` | yes (V3-5h2 code passes all) |
| `make test-db` (`minicloud_gemini_test`) | `flock ~/.minicloud-heavy.lock make test-db` | `EXIT=0`, `DB: PASS 420 SKIP 0 FAIL 0`, `ok github.com/BlaZe08-Dev/MiniCloud/tests/review 1.853s` | yes |
| `make test-security` (with new 3-URL test) | `flock ~/.minicloud-heavy.lock make test-security` | `EXIT=0`, `SECURITY: PASS 93 SKIP 0 FAIL 0`, `ok tests/faultinject 314.340s`, `ok tests/abuse 61.692s` | yes |
| Audit tests in `internal/pki` | `go test -race -v -run 'Failover_Audit' ./internal/pki/` | `TestFailover_Audit_ConnDiesDuringWrite`, `TestFailover_Audit_HTTP2GoAway`, `TestFailover_Audit_ExpiredServerCert`, `TestFailover_Audit_ConcurrentHangAndCancelNoLeaks`, `TestFailover_Audit_HTTPSChecks` PASS; `TestFailover_Audit_DefaultPortDuplicate` FAIL (finding below) | — |
| Audit tests in `internal/worker` | `go test -race -v -run 'Failover_Audit' ./internal/worker/` | `TestFailover_Audit_DistrustDuringCertRenewal` (0.31s) PASS, `TestFailover_Audit_EnrollOneTimeToken` (0.03s) PASS | — |
| Audit test in `tests/faultinject` | `flock ~/.minicloud-heavy.lock ... go test -race -v -run TestFault_TLS_URLSwitchThreeURLsDefaultSettings ./tests/faultinject/` | `--- PASS: TestFault_TLS_URLSwitchThreeURLsDefaultSettings (12.23s)` | — |

## Findings

1. **F-V3-5h2-audit-1** — **minor** — `internal/pki/failover.go:44` (`ParseCoordinatorURLs`) — **executed**
   - `ParseCoordinatorURLs` deduplicates entries with `key := strings.ToLower(u.Host)` without normalizing the default `https` port `:443`.
   - Evidence (`go test -race -v -run "TestFailover_Audit_DefaultPortDuplicate" ./internal/pki/`):
     ```
     === RUN   TestFailover_Audit_DefaultPortDuplicate
         failover_audit_test.go:325: ParseCoordinatorURLs("https://a,https://a:443") succeeded, want duplicate refusal
         failover_audit_test.go:328: ParseCoordinatorURLs("https://[::1],https://[::1]:443") succeeded, want duplicate refusal
     --- FAIL: TestFailover_Audit_DefaultPortDuplicate (0.00s)
     ```
   - Suggested fix: normalize the deduplication key (for example, strip `:443` when `u.Port() == "443"`, or append `:443` when `u.Port() == ""`) so `https://a` and `https://a:443` (and `https://[::1]` and `https://[::1]:443`) are treated as the same address.

## Audit checklist (items 1–8)

1. **Never twice**: `TestFailover_Audit_ConnDiesDuringWrite` (aborted mid-body on both stacks, HTTP/1.1 + HTTP/2 -> no move, URL 2 hits = 0) and `TestFailover_Audit_HTTP2GoAway` (graceful GOAWAY after 2nd request -> list matches single URL: POST count 3 vs 3, URL 2 hits = 0) PASS.
2. **Never to a wrong server**: `TestFailover_Audit_ExpiredServerCert` (expired server cert from right CA for `127.0.0.1`, both stacks, HTTP/1.1 + HTTP/2 -> moves to URL 2, URL 1 receives 0 requests, 0 tokens, 0 client certificates) PASS.
3. **One slow URL must not hurt others**: `TestFailover_Audit_ConcurrentHangAndCancelNoLeaks` (20 concurrent requests while URL 1 hangs -> all 20 succeed via URL 2; caller-cancelled request returns `context.DeadlineExceeded` with 0 hits on URL 2; `runtime.NumGoroutine()` shows no leak after `CloseIdleConnections` and subtest cleanup) PASS.
4. **Leases**: `TestFault_TLS_URLSwitchThreeURLsDefaultSettings` (real coordinator, real worker, PostgreSQL, default 30 s lease, default 3 s `ConnectAttemptLimit`, 3 URLs: URL 1 = fault proxy, URL 2 = hanging blackhole dead at the start, URL 3 = coordinator; URL 1 dies mid-job via `px.Close()`, worker skips the already-dead URL 2 within 3 s, completes job through URL 3 with 1 `COMPLETED` attempt, 1 result row, 0 `LEASE_EXPIRED` events, invariants checked) PASS.
5. **Kill switch**: `TestFailover_Audit_DistrustDuringCertRenewal` (distrust marker written while URL 1 hangs during `RenewNodeCert` -> returns `"distrusted"` error, URL 2 hits = 0) PASS.
6. **`https` checks**: `TestFailover_Audit_HTTPSChecks` (upper case `HTTPS://`, spaces, IPv6 `[::1]` including real `tcp6` loopback TLS listener) PASS; `TestFailover_Audit_DefaultPortDuplicate` (`https://a,https://a:443` and `https://[::1],https://[::1]:443`) FAIL -> **F-V3-5h2-audit-1**.
7. **`enroll` with a list**: `TestFailover_Audit_EnrollOneTimeToken` (`worker.Enroll` with URL 1 wrong CA, URL 2 enforcing one-time token -> URL 1 hits = 0, token uses = 1, enrollment succeeds) PASS.
8. **Docs**: `docs/configuration.md`, `docs/adr/0025-authentication-and-transport-security.md` Section 3.5, and `docs/adr/0028-operations-backup-metrics.md` Sections 17, 18.1, 18.2 match the implementation, including "does **not** move back to an earlier URL by itself".

## Mutation proofs (throwaway worktree `~/mc-mut-gemini/v35h2-audit`, removed afterwards)

- `A1_conn_dies_during_write_moves_on` (`case state.Load() == connected && err == nil:` in `internal/pki/failover.go`) -> **KILLED** (`TestFailover_Audit_ConnDiesDuringWrite`)
- `A2_expired_cert_insecure_skip_verify` (`InsecureSkipVerify: true` in `internal/pki/pki.go`) -> **KILLED** (`TestFailover_Audit_ExpiredServerCert`)
- `A3_distrust_outside_failover_renewal` (gate outside `WrapAttempts` in `internal/worker/enroll.go`) -> **KILLED** (`TestFailover_Audit_DistrustDuringCertRenewal`)
- `A4_enroll_no_failover` (`FirstCoordinatorURL` in `Enroll` in `internal/worker/enroll.go`) -> **KILLED** (`TestFailover_Audit_EnrollOneTimeToken`)

## Tests added (branch `agent/gemini/V3-5h2-audit`)

- `internal/pki/failover_audit_test.go`: `TestFailover_Audit_ConnDiesDuringWrite`, `TestFailover_Audit_HTTP2GoAway`, `TestFailover_Audit_ExpiredServerCert`, `TestFailover_Audit_ConcurrentHangAndCancelNoLeaks`, `TestFailover_Audit_HTTPSChecks`, `TestFailover_Audit_DefaultPortDuplicate` (fails on F-V3-5h2-audit-1)
- `internal/worker/failover_audit_test.go`: `TestFailover_Audit_DistrustDuringCertRenewal`, `TestFailover_Audit_EnrollOneTimeToken`
- `tests/faultinject/url_failover_audit_test.go` + `tests/security-tests.list`: `TestFault_TLS_URLSwitchThreeURLsDefaultSettings`

## Fix round 1 (V3-5h2-fix2)

- **Updated Verdict: APPROVE**
- Merged `origin/main` (`2b70d66`) into `agent/gemini/V3-5h2-audit`.
- Fixed `F-V3-5h2-audit-1` in `internal/pki/failover.go` (`ParseCoordinatorURLs`): normalizes the deduplication key using `net.JoinHostPort(strings.ToLower(u.Hostname()), port)` with default `port = "443"` when `u.Port() == ""`, and refuses empty ports (`strings.HasSuffix(u.Host, ":")`). Returned URLs stay as written.
- Updated `TestFailover_Audit_DefaultPortDuplicate` in `internal/pki/failover_audit_test.go` to cover both orders (`https://a,https://a:443`, `https://a:443,https://a`, IPv6 `[::1]` equivalents), empty ports (`https://a:,https://b`, `https://[::1]:,https://b`), and opposite non-443 cases (`https://a,https://a:8443`, `https://[::1],https://[::1]:8443`).
- Mutation proof (throwaway worktree `~/mc-mut-gemini/v35h2-fix2`, removed afterwards): reverting the `:443` dedup normalization and empty-port guard -> **KILLED** by `TestFailover_Audit_DefaultPortDuplicate`.
- Re-verified after fix:
  - `make gate`: `GATE PASSED (268 skipped; a skip is not a pass, AGENTS.md section 5)` (`PASS 1198 SKIP 268 FAIL 0`).
  - `flock ~/.minicloud-heavy.lock make test-db`: `DB: PASS 421 SKIP 0 FAIL 0`.
  - `flock ~/.minicloud-heavy.lock make test-security`: `SECURITY: PASS 93 SKIP 0 FAIL 0` (`TestFault_TLS_URLSwitchThreeURLsDefaultSettings` PASS 10.93s).
  - `make test-docs`: passed.
