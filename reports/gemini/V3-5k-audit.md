Task: V3-5k-audit
Branch: agent/gemini/V3-5k-audit
Work tip (last commit before this report): d98a9b1
Date: 2026-12-23

Audited `agent/claude/V3-5k` (`6d02e0f`, after `V3-5k-fix1` and merging `origin/main` `45d64bf`) against ADR-0028 Section 18.4 and specs 240 and 243.

Verdict: APPROVE (no blocker, major, or minor findings).

What was verified:
1. Bypass: IPv4-mapped IPv6, IPv6 zones, concurrent Close() on limitedConn, failures on already-open connections, two listen addresses sharing one ConnLimiter, slow TLS handshakes (2 s ReadHeaderTimeout), and HTTP/2 multiplexing over a single connection (`internal/api/connlimit_internal_audit_test.go`, `internal/api/connlimit_audit_test.go`).
2. Lock-out: loopback and `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` (including IPv4-mapped) still get HTTP 200 when `TableMax` is full of active bans and `MaxConns` is full; missing credentials do not count toward bans.
3. Bookkeeping: 8-goroutine random fuzz under `-race` returns `open=0`, `len(table)=0`, `idle.Len()=0`, `bans.Len()=0`, no goroutine leak; monotonic clock reading (`m=+`) prevents NTP backward steps from extending bans.
4. Expired certificates: only expired client certs (`ExtKeyUsageClientAuth`) signed by our own CA are skipped from ban counting; expired server certs of our CA and expired certs of another CA still trigger bans.
5. Settings: invalid values for all 7 settings refuse startup and name the setting; old env without the 7 new names starts with defaults; `MINICLOUD_MAX_CONNS=100000` without larger `MINICLOUD_LIMIT_TABLE_MAX` refuses startup (`internal/config/address_limits_audit_test.go`).
6. Behaviour change: full `MINICLOUD_MAX_CONNS` closes connections immediately; `mc submit` prints `Error submitting job: Post ".../v1/jobs": EOF` (or `connection reset by peer`); a running worker recovers automatically when slots open and completes the job with 1 `COMPLETED` attempt (`tests/integration/addr_limits_audit_test.go`).
7. Logs and metrics: no secret tokens in logs, sampled limit log lines during floods, closed labels in `/metrics`, no IP address labels.
8. Runbook "Choosing the limits" (`docs/runbooks/remote-access.md` Section 7): `(50 + 10) × 4 = 240` plus margin, plus `MINICLOUD_MAX_CONNS` / `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` guidance is sensible for 50 people and 10 workers behind one address.

Mutation proofs (executed in `~/mc-mut-gemini`, removed): 4 mutants (`M-A1`..`M-A4`), 4 KILLED, 0 survived.

Gates after final test commit (`cef21d4`):
- `make gate`: `GATE PASSED (269 skipped; a skip is not a pass, AGENTS.md section 5)` (`PASS 1232 SKIP 269 FAIL 0`, `DB COVERAGE OK: 835 database skips`).
- `flock ~/.minicloud-heavy.lock make test-db`: `PASS 422 SKIP 0 FAIL 0`.
- `flock ~/.minicloud-heavy.lock make test-security`: `PASS 93 SKIP 0 FAIL 0`.
- `make test-docs`: passed after `d98a9b1`.

## Close round (`V3-5k-close`)

- Merged `origin/main` (`8970e7e`, V3-GATE-PLAN), keeping both sides of `docs/agents/TASKS.md`.
- Applied the two post-review updates: narrowed the `ca init --force` sentence in `docs/runbooks/remote-access.md` (`MINICLOUD_AUTH_FAILURES_BEFORE_BAN` row, labeled `confirmed by reading, not tested`), and added the `[Proposed]` cap for exempt connections in `docs/agents/TASKS.md`.
- Updated `docs/security/v3-gate.md` so B1 and G-32 are marked met once `agent/gemini/V3-5k-audit` is merged, and ADR-0028 AM-16 is marked applied (with V3-5k).
- Gate on merged tip (`6bed8ee`): `GATE PASSED (269 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)` (`PASS 1232 SKIP 269 FAIL 0`), `make test-docs` passed.
