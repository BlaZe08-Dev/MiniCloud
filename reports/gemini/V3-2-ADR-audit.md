Task: V3-2-ADR-audit
Branch: agent/gemini/V3-2-ADR-audit
Work tip (last commit before this report): 74e10eb
Date: 2026-12-14

# Review V3-2-ADR

Commit reviewed: `bc766be` (`origin/agent/claude/V3-2-ADR`; ADR commit `048a726`, handoff commit `bc766be`)
Verdict: **CHANGES REQUIRED** (accept after fixes)

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `make test-docs` passes | `make test-docs` | `go test ./tests/docs` / `ok  github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.741s` | yes |
| `make gate` passes (928 PASS, 241 SKIP, 0 FAIL) | `make gate` | `PASS 928 SKIP 241 FAIL 0` / `DB COVERAGE OK: 674 database skips, each in exactly one target` / `GATE PASSED (241 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)` | yes |
| All 17 existing routes in `internal/api/server.go` (`registerRoutes`) | `grep -n "HandleFunc\|Handle(" internal/api/server.go` | 17 routes (`GET /healthz`, `GET /readyz`, 5 client, 6 worker, 4 node) | yes |
| `go.mod` direct dependency is only `github.com/jackc/pgx/v5` | read `go.mod` | `require github.com/jackc/pgx/v5 v5.13.0` | yes |

## Findings

### F-V3-2-ADR-audit-1 (Major) — Section 6.6 omits three behaviour changes and conflicts with existing conformance/audit tests
- **Location:** `docs/adr/0025-authentication-and-transport-security.md` Section 6.6 (lines 284–292), Section 12 (line 421), Section 15 (`AM-1`, line 454).
- **Evidence label:** confirmed by code reading.
- **Evidence:**
  Section 6.6 moves attempt existence, `lease_token_hash`, and `worker_id` checks *before* locking the job row and checking job terminality / `AttemptLost` / `currentAttemptID`, and states: *"Behaviour change, in every mode: a commit with a wrong token for a running attempt of an already-terminal job now gets 409 `STALE_ATTEMPT_REJECTED` instead of 409 `JOB_ALREADY_TERMINAL`"*.
  Reading `internal/storage/storagetest/conformance.go` (`RunCommitAttemptConflictOrderConformance`, lines 2007–2025), `internal/storage/zz_audit_v23d1_test.go` (lines 138–149), `internal/storage/postgres/zz_audit_v23d1_test.go` (line 136), `internal/storage/postgres/repository.go` (`CommitAttempt`, lines 1141–1200), `internal/storage/postgres/leases.go` (`RenewLease`, lines 52–93), `internal/storage/postgres/decline.go` (`DeclineAttempt`, lines 47–100), and `internal/storage/inmemory.go` / `inmemory_decline.go` shows three additional behaviour changes in `off` and `on` modes:
  1. **Wrong token on a `LOST` (swept) attempt:** `RunCommitAttemptConflictOrderConformance` (`lost_is_evaluated_before_token_mismatch_and_supersession`, `conformance.go:2020-2022`) explicitly tests `commit(h, "j_c", att1, "wrong-token")` on a `LOST` attempt and asserts `ErrLeaseExpired` (`"LOST precedes token mismatch"`). Under Section 6.6 step 2, this changes to `ErrStaleAttempt` (`409 STALE_ATTEMPT_REJECTED`) across `CommitAttempt`, `RenewLease`, and `DeclineAttempt`.
  2. **Unknown attempt ID on a terminal job:** `zz_audit_v23d1_test.go:138-149` (`terminal_unknown_attempt`) and `postgres/zz_audit_v23d1_test.go:136` explicitly call `CommitAttempt` with `"unknown-att", "tok", "w1"` on a terminal job and assert `ErrJobAlreadyTerminal`. Under Section 6.6 step 2, this changes to `ErrAttemptNotFound` (`404`).
  3. **Wrong `worker_id` on a terminal or `LOST` attempt:** returns `WorkerMismatchError` (`403`) instead of `ErrJobAlreadyTerminal` (`409`) or `ErrLeaseExpired` (`409`).
  4. **Attempt-to-job scoping in step 1:** Step 1 says *"Read the attempt row by ID without a lock: `worker_id`, `lease_token_hash`"* without specifying `AND job_id = $2`. Querying `WHERE id = $1 AND job_id = $2` prevents an attempt ID from another job passing step 2 with its own token/worker (and should also be noted as returning `ErrAttemptNotFound` if `job_id` doesn't match).
- **Positive confirmation:** For a **valid** request (existing attempt of the job, correct token, matching worker), step 2 passes and step 3 executes today's exact evaluation order unchanged. SEC-022's slot-leak fix is unaffected because valid late commits still execute `rejectTerminalCommit`, and any `RUNNING` attempt on a terminal job whose worker is silent or sends a wrong token is closed by `SweepExpiredLeases` (`internal/storage/postgres/leases.go:150-165`).
- **Suggested fix:** Update Section 6.6 (and `AM-1` / Section 12) to document all of these caller-error precedence changes (`ErrAttemptNotFound`, `ErrStaleAttempt`, `WorkerMismatchError` before `ErrJobAlreadyTerminal` and `ErrLeaseExpired`), specify `WHERE id = $1 AND job_id = $2` in step 1, and note that `V3-2d` must update `RunCommitAttemptConflictOrderConformance` and `zz_audit_v23d1_test.go` (`terminal_unknown_attempt`) accordingly.

### F-V3-2-ADR-audit-2 (Minor) — Revocation timing wording between Section 4.5 and Sections 5.3 / 17
- **Location:** `docs/adr/0025-authentication-and-transport-security.md` Section 4.5 (lines 193, 196), Section 6.4 (line 270), Section 5.3 (line 232), Section 17 (line 550).
- **Evidence label:** confirmed by code reading (of the ADR text).
- **Evidence:** Section 4.5 states unconditionally that node certificate revocation and bearer token revocation are *"effective on the next request"*, whereas Section 5.3 specifies an in-process cache refreshed on a placeholder 5 s interval (updated immediately on the coordinator that handles the revoke API call) and Section 17 lists the cache interval as an unmeasured placeholder.
- **Suggested fix:** State in Section 4.5 and Section 6.4 that revocation is immediate on the single V3-2 coordinator because the revoke API handler updates its cache on commit, and otherwise (direct DB update or multi-coordinator V3-4) lags by up to the cache refresh interval.

### F-V3-2-ADR-audit-3 (Minor) — CSR signature/key validation and CA private key setting missing
- **Location:** `docs/adr/0025-authentication-and-transport-security.md` Section 4.2 (lines 169–172) and Section 6.2 (lines 254–258).
- **Evidence label:** confirmed by code reading (of the ADR text).
- **Evidence:**
  1. Section 6.2 says *"the coordinator ignores every CSR field except the public key and the UUID"*, without requiring `csr.CheckSignature()` (proof of possession) or server-side validation of the CSR public key type and size (ECDSA P-256).
  2. Section 4.2 lists `MINICLOUD_TLS_CERT_FILE`, `MINICLOUD_TLS_KEY_FILE`, and `MINICLOUD_TLS_CLIENT_CA_FILE` for the coordinator, but omits the setting name for the CA private key file needed by `coordinator` (`POST /v1/enroll`, `POST /v1/enroll/renew`, `coordinator ca init`, `ca issue-server`) and should subject it to the same `0600` + UID ownership check at startup.
- **Suggested fix:** Add the CA key file setting to Section 4.2 (with `0600` + UID check at startup) and require `csr.CheckSignature()` plus ECDSA P-256 key validation in Section 6.2.

### F-V3-2-ADR-audit-4 (Minor) — Middleware deadline on cache miss, `writeError` `Retry-After`, `mcbench` CA setting, and OD-40 A CHANGELOG note
- **Location:** `docs/adr/0025-authentication-and-transport-security.md` Section 5.3 (line 222), Section 8.2 (line 344), Section 4.4 / 17 (lines 185, 551), Section 15 (lines 452–462).
- **Evidence label:** confirmed by code reading.
- **Evidence:**
  1. Section 5.3 places `authMiddleware` *before* `requestDeadlineMiddleware`, yet `authMiddleware` falls through to PostgreSQL on a cache miss without a request deadline.
  2. Section 8.2 cites `writeError` (`internal/api/handlers.go:115-118`) for `503 QUEUE_FULL with Retry-After`, but `writeError` currently sets `Retry-After: 1` only when `code == "SERVICE_UNAVAILABLE"` (so `V3-2e` must extend `writeError` or set `Retry-After` explicitly for `QUEUE_FULL` and `429` responses).
  3. Section 17 asks `V3-2a` to run `mcbench` with `on` and `off`, so `cmd/mcbench/client.go` will also need `MINICLOUD_CA_FILE` (not listed in Section 4.2/4.4).
  4. Section 12 notes OD-40 A (`off` refusing non-loopback at startup) as a behaviour change, but Section 15 does not mention a CHANGELOG `"Behaviour change"` entry for it (unlike `AM-1`).
- **Suggested fix:** Note these four small details in the ADR (or track them into `V3-2a`/`V3-2b`/`V3-2e`/`V3-2h`).

## Summary of checks 1–11

1. **Facts (`[Decided: ...]`):** All cited files, functions, constants, and ADR/roadmap quotes match `origin/main` (`9b07890`) (`internal/api/server.go`, `internal/config/config.go`, `internal/domain/lease.go`, `internal/worker/client.go`, `internal/platform/nodeid.go`, `cmd/mc/main.go`, `cmd/coordinator/main.go`, `tests/review/container_disabled_guard_test.go`, `go.mod`, `docs/roadmap.md`, `docs/adr/0022-node-capability-model.md`).
2. **Revocation timing:** See `F-V3-2-ADR-audit-2`.
3. **Behaviour change (6.6, AM-1):** See `F-V3-2-ADR-audit-1`. Valid requests get today's answer; SEC-022 is preserved via `SweepExpiredLeases`.
4. **Enrollment (6.2):** Single-use conditional `UPDATE` handles concurrent CSRs atomically in Postgres; token is hashed at rest (`SHA-256`) and expires; private key stays on worker; stolen unused token allows enrolling a new node (unbound) or re-keying the target node (bound). See `F-V3-2-ADR-audit-3` for CSR signature/key checks.
5. **CA and files (4.2, 4.3):** `0600` key / `0700` dir / UID ownership startup refusal; CA compromise handling (A4) stated; TLS 1.3 supported by all Go 1.27.4 clients (`worker`, `mc`, `mcbench`, `httptest`), with `mcbench` needing `MINICLOUD_CA_FILE` in V3-2a (`F-V3-2-ADR-audit-4`). See `F-V3-2-ADR-audit-3` for CA key setting.
6. **Modes (3.3):** OD-40 A startup refusal is noted in Section 12 (and should be in CHANGELOG, `F-V3-2-ADR-audit-4`). Only `/healthz`, `/readyz` (and `/v1/enroll` with `mce_` token) are reachable without a bearer token or mTLS cert; `HandleHealthz` and `HandleReadyz` (`internal/api/handlers.go:695-706`) leak nothing.
7. **Authorization (7):** All 17 existing routes in `internal/api/server.go` are mapped cleanly to scopes or node mTLS; `404 JOB_NOT_FOUND` matches `internal/api/handlers.go:135`; container jobs require `on` + `MINICLOUD_CONTAINER_JOBS_ENABLED=true` + `container:submit`; `container_unavailable` restricted to `container` attempts.
8. **Limits (8), audit (9), storage (10):** All placeholders are labelled; no secret is stored or logged; migrations `000013`–`000015` are forward-only; hot-table lock impact (`jobs`) at startup is analysed; `docs/schema.md` lock order updated in `AM-6`.
9. **Testing (11) and slicing (13):** Every negative vector in Section 11 has a positive control; every slice is inert with `off` default; roadmap V3-2 exit criteria and V3 gate requirements are covered.
10. **Owner questions OD-37 to OD-46:** Options are fair, examples are concrete, consequences are honest; no missing owner decision.
11. **Test-plan conflicts (`AM-7`, `docs/security/test-plan.md` section 3.2):**
    - **TLS Certificate Revocation (`test-plan.md:129`):** **Recommend accepting `AM-7`.** Keep TLS-handshake failure for expired/foreign certs and specify `401` in middleware before any handler runs for revoked certs (avoids blocking TLS handshakes on Postgres I/O and avoids two listeners).
    - **Client API Authorization (`test-plan.md:127`):** **Recommend accepting `AM-7`** if OD-46 A is accepted — test `403 FORBIDDEN` for missing scopes and `404 JOB_NOT_FOUND` (indistinguishable from a missing job) for cross-owner reads/cancels, and replace `"tenant"` with `"client"` / `"owner"` per `AGENTS.md` section 1.
