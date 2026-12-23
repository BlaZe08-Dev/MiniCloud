Task: V3-5h1-audit
Branch: agent/claude/V3-5h1-audit
Work tip (last commit before this report): 8b08630
Date: 2026-12-23

V3-5h1-audit is done. The verdict is CHANGES REQUIRED. The two required code changes are already made on the audit branch, each with a test and mutation proofs. The full review is in docs/agents/reviews/V3-5h1-audit.md.

Findings (labels: executed unless stated):
- F1 (major, fixed): when one listener failed, the coordinator called `Shutdown(context.Background())` with no limit. One request stuck in a handler kept it running with every listener closed, so systemd never restarted it. Reproduced: still running 5 s after the failure with a 300 ms limit. Fix: `serveUntilStopped` in `cmd/coordinator/main.go` uses the same 10 s limit after a signal and after a failure, and a failure exits 1. Test: `TestAuditServeUntilStopped_ListenerFailureStopsWithinGrace`.
- F2 (major, fixed): `limitListener` took its slot before `Accept`, so every idle address held one. At `MINICLOUD_MAX_CONNS=1` with two addresses, one address was locked out (3 runs in 3). With MaxConns equal to the number of addresses, a busy address got 1 connection, not the shared 2 (10 trials in 10). Fix in `internal/api/limits.go`: accept the connection first, then take the slot. Tests: `TestAuditMultiAddr_IdleAddressCannotLockOutAnother`, `TestAuditMultiAddr_CapIsSharedNotSplit`. RA-3 (per-address limits) is still V3-5k's job.
- F3 (minor, fixed): the cap test's 50 ms sleep was a timing dependency. At 0 ms it failed 1 run in 20. It now waits until Accept has returned both held connections, and passed 100 runs in 100.
- F4 (minor, for the builder): a single address keeps its exit codes (0 after SIGTERM, 1 when the port is in use). But the start log line gained `addrs`, and a bind failure now logs `failed to bind coordinator listener` instead of `http server failed` (and no longer logs a "listening" line first).
- F5 (minor, fixed): I followed `remote-access.md` Sections 3–6 word for word against a real auth-on coordinator with two addresses. Every command worked, and the developer got 401 straight after `client revoke`. Two gaps are added to the runbook: `node approve` asks y/N, and offboarding should revoke an unused enrollment token (there is no list command).
- F6 (nit, already true before V3-5h1): an empty port (`127.0.0.1:`) is accepted and binds a random port, which also defeats the `ca --force` check. One address written two ways (`localhost` and `127.0.0.1`, a wildcard plus a specific address) passes the parser but is refused at bind, and the error names the second entry.
- No issue found: the `off` rule against 11 mixed lists; the first address is released when the second fails to bind; IPv6 `[::1]`; `ca --force` with only the second address in use.

Mutation proofs (my own, throwaway worktree, under the lock): A1–A7 all KILLED. A1 is the slot taken before Accept, A2 no slot at all, A3 no shutdown limit after a failure, A4 a failure exits 0, A5 `off` checks only the first entry, A6 the first listener is not released, A7 `ca --force` checks only the first entry.

Gates (under the lock, on code tip 18e1160):
- make gate: PASS 1163 SKIP 264 FAIL 0
- make test-db: PASS 419 SKIP 0 FAIL 0
- make test-security: PASS 91 SKIP 0 FAIL 0
- make test-docs: run last, after this report.

Not executed: the effect of node revoke on a running worker (no worker ran in the rehearsal), and the runbook's sudo and systemctl steps (no sudo allowed).
