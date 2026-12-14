Task: V3-2-ADR
Branch: agent/claude/V3-2-ADR
Work tip (last commit before this report): 6ccfc11
Date: 2026-12-14

# Handoff V3-2-ADR

Branch / last commit: `agent/claude/V3-2-ADR`, work tip `6ccfc11` (based on `origin/main` at `9b07890`).

## Summary

What changed (docs only, no code, no migration, no key or certificate, no other ADR touched):
- `docs/adr/0025-authentication-and-transport-security.md`: new ADR, Status **Proposed**. Every statement is labelled `[Decided: source]`, `[Proposed]`, `[Proposed; placeholder]` or `[Owner question OD-n]`. It covers all 13 points of the content brief:
  1. scope and threat model (Section 3)
  2. TLS and mTLS, CA, files, rotation and revocation (Section 4)
  3. bearer tokens (Section 5)
  4. enrollment, identity binding, and lease-token checks before state inspection (Section 6)
  5. scopes and job ownership (Section 7)
  6. container jobs after V3-2 (Section 7.4)
  7. limits (Section 8)
  8. audit events (Section 9)
  9. storage, migrations `000013` to `000015` (Section 10)
  10. testing plan (Section 11)
  11. compatibility and rollout (Section 12)
  12. slices V3-2a to V3-2h (Section 13)
  13. amendments AM-1 to AM-9 (Section 15) and owner questions OD-37 to OD-46 (Section 16)
- `docs/agents/TASKS.md`: V3-2-ADR row at the end of the Active table and its entry at the end of the Active section.

Main design, all Proposed:
- **Mode switch.** One setting, `MINICLOUD_AUTH_MODE`. `off` (the default) behaves exactly as today. `on` means TLS 1.3 from the standard library and a credential on every route except the health routes. One listener uses `VerifyClientCertIfGiven`.
- **Credentials.** Workers and nodes use mTLS with one certificate per node (ADR-0022 UUID in a URI SAN). API clients use bearer tokens (`mct_`, 256-bit, stored as SHA-256). A token belongs to a named client, so rotating it keeps job ownership.
- **Revocation.** The coordinator checks the database-backed credential cache on every request. No CRL or OCSP.
- **Enrollment.** One-time token plus a CSR; the private key never leaves the node. Single use is enforced by one conditional `UPDATE`.
- **Lease-token order.** The token and worker are checked before the job lock in every mode. This is a recorded behaviour change, AM-1.
- **Container jobs.** Available only with `on`, the coordinator setting and the `container:submit` scope. `container_unavailable` declines are accepted only for `container` attempts.
- **Limits.** Per-client 429 and global 503, with placeholder numbers.
- **Audit.** An `audit_events` table. The acting client is added to `job_events.details`. Authentication failures go to the log only.
- **No new dependency.**

## Owner questions (OD-37 to OD-46; OD-36 was the last used on main), with recommendations

| OD | Question | Options | Recommendation |
|---|---|---|---|
| OD-37 | API client authentication | A bearer tokens, B client mTLS, C both | **A** |
| OD-38 | Certificate authority | A MiniCloud CA for all, B owner-provided only, C MiniCloud CA for nodes and server certificate from either | **C** |
| OD-39 | Worker enrollment | A one-time token, B owner approval, C pre-shared certificate, D token plus approval | **A** |
| OD-40 | Plain-HTTP local mode | A `off` stays but loopback only (non-loopback refused at startup), B `off` anywhere as today, C no `off` mode | **A** |
| OD-41 | Who may run container jobs | A admin only, B clients explicitly granted `container:submit`, C any client with `jobs:submit` | **B** |
| OD-42 | Default token expiry | A 90 days (max 1 year), B none, C 30 days, D required at creation | **A** |
| OD-43 | Audit storage | A table, B log only, C both | **A** (auth failures to the log only) |
| OD-44 | Audit retention | A keep, B fixed 365 days, C configurable | **A** for V3-2 |
| OD-45 | Credential granularity | A per node, B per worker process | **A** (leaves OD-20 open for V3-3) |
| OD-46 | Cross-owner read or cancel | A 404 like a missing job, B 403 (the current test-plan row) | **A** |

## Design decisions and deviations

- The test-plan row "TLS Certificate Revocation" expects a handshake failure. With one listener and revocation checked against the database, an expired or foreign certificate still fails at the handshake, but a **revoked** certificate is refused with 401 before any handler runs. The ADR proposes rewording the row (AM-7) and records the two-listener alternative it rejected (Section 4.1).
- The test-plan row "Client API Authorization" expects 403. The ADR recommends 404 for cross-owner access (OD-46) and proposes AM-7 if the owner agrees.
- ADR-0022 Section 3.1 suggested credential columns on `nodes`. The ADR proposes a separate `node_credentials` table instead, because rotation needs two valid certificates per node at once. ADR-0022 left the shape to V3-2.
- The SEC-024 reordering (Section 6.6) changes one response in `off` mode too: a wrong-token commit on a terminal job now gets 409 `STALE_ATTEMPT_REJECTED` instead of `JOB_ALREADY_TERMINAL`, and no longer closes the attempt. This needs AM-1 and a CHANGELOG "Behaviour change" entry.
- `TestGuard_OD30C_BinariesDoNotImportContainerPackage` must be replaced in V3-2g, because `cmd/worker` has to import the container package (AM-4).

## What I could not decide

- **Limits and cache interval.** The limit numbers (Section 8), the credential cache refresh interval, the certificate and CA lifetimes and the enrollment-token expiry are placeholders, not measurements. V3-2e must measure them.
- **TLS cost.** The cost of TLS handshakes and cache lookups on worker poll latency is not measured. The ADR asks V3-2a to run `mcbench` with `on` and with `off`.
- **Future of `off`.** Whether `off` mode survives into V3-4 is left for a later decision.
- **Behind a proxy.** Running behind a TLS-terminating reverse proxy is stated as unsupported, not designed.

## Commands run + real output

`make test-docs`:
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.745s
```

`make gate` (exit 0):
```
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 674 database skips, each in exactly one target
PASS 928 SKIP 241 FAIL 0
GATE PASSED (241 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

I did not run `make test-db`, because the task touches no persistence.

## Tests added

None. This is a design-only task. Every test in ADR Section 11 is a planned test.

## Known gaps

- The database preflight (AGENTS.md section 9) was not run, because no database test was needed.
- **Line citations.** Code facts in the ADR are cited by file and function, not by line, and were confirmed by reading code on `9b07890`.

## Security review

- **Assumptions challenged.**
  - The loopback rule is a network restriction, not authentication (ADR-0022 T12). The ADR replaces it under `on` and keeps it only for `off`.
  - Token lookup by digest needs no constant-time compare, because the input is 256 random bits.
  - Raw 409 and 401 causes must not tell a caller whether a token or job exists. The ADR uses one fixed 401 body and a 404 for cross-owner access.
- **Attacks designed** (planned tests, Section 11): no certificate, wrong CA, expired, revoked, another worker's ID, every invalid token case, missing scope, cross-owner access, replayed and concurrent enrollment token, unbound token for an enrolled UUID, SEC-024/025/027 ordering, leak scan, rate and queue caps, redirect, a token file readable by others, and the container end-to-end test with negatives.
- **Not tested:** nothing was executed; the task ships no code.
- **Findings:** none new. Two inconsistencies with `docs/security/test-plan.md` section 3.2 are recorded above as deviations (AM-7), not as findings (inferred).
