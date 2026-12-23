# ADR 0025: Authentication, Authorization and Transport Security (V3-2)

## Status

**Accepted (2026-12-14; design only, not implemented).** Proposed by task V3-2-ADR (branch `agent/claude/V3-2-ADR`, based on `origin/main` at `9b07890`), audited by Gemini (V3-2-ADR-audit), owner answers recorded by task V3-2-ACCEPT. Builder: Claude Code. Auditor: Gemini.

Owner answers (Decided, owner, 2026-12-14; Section 16):

| OD | Answer |
|---|---|
| OD-37 | **A**: bearer tokens for API clients |
| OD-38 | **C**: MiniCloud CA for node certificates; the server certificate from the MiniCloud CA or the owner's own CA |
| OD-39 | **D**: one-time enrollment token **and** owner approval; the node stays inactive (`pending`) until approved |
| OD-40 | **A**: `off` stays, loopback only; refused at startup on a non-loopback address |
| OD-41 | **B**: only clients explicitly granted `container:submit` |
| OD-42 | **A**: token expiry 90 days by default, at most 1 year |
| OD-43 | **A**: audit events in a database table; authentication failures in the log only |
| OD-44 | **C**: configurable retention, default keep forever |
| OD-45 | **A**: one credential per node |
| OD-46 | **A**: 404 `JOB_NOT_FOUND` for cross-owner reads and cancels |

Two answers differ from the recommendation: OD-39 (D, recommended A) and OD-44 (C, recommended A). Their consequences are designed in Sections 6.2 to 6.5 (pending nodes and approval) and Section 9.2 (retention setting); that design is orchestrator design, labelled [Proposed], and the implementing slice may refine it.

Design only. No code, no migration, no certificate or key file and no setting ships with this ADR. It changes no other ADR and no other document: every change to an accepted ADR, `AGENTS.md`, a design document or `docs/security/test-plan.md` is listed as AM-n (Section 15) and applied by the slice that implements it.

Builds on [ADR 0002](0002-go-stdlib-http-for-initial-api.md) (stdlib first), [ADR 0004](0004-version-boundaries-and-compatibility.md) (additive `/v1`), [ADR 0010](0010-migrations-policy.md) (forward-only migrations), [ADR 0012](0012-security-and-adversarial-testing-workflow.md) (gates), [ADR 0014](0014-lease-model-and-expiry.md) (leases, lease tokens), [ADR 0016](0016-cancellation-semantics.md) (cancel), [ADR 0018](0018-ai-assisted-workflow-dispatch.md) (D2, authenticated ingress), [ADR 0022](0022-node-capability-model.md) (node identity, OD-19), [ADR 0023](0023-resource-aware-placement.md) (decline endpoint) and [ADR 0024](0024-docker-executor.md) (OD-30 C).

### Labels

- **[Decided: source]**: an accepted ADR, `AGENTS.md`, or merged code on `origin/main` at `9b07890` (confirmed by code reading).
- **[Proposed]**: this ADR's design choice, accepted with the ADR but not itself an owner answer; the implementing slice may refine it and records any change in its report.
- **[Proposed; placeholder]**: a number chosen for the design, not measured. It must be confirmed or measured before it is relied on.
- **[Decided: owner OD-n X]**: the owner's answer X to question OD-n, 2026-12-14 (Section 16).
- A label on the first line of a section or table covers every statement in it that has no label of its own.

No number in this ADR is a measurement.

## 1. Context

### 1.1 What exists

[Decided: source]

- Every coordinator route is unauthenticated: `GET /healthz`, `GET /readyz`, the client routes `POST /v1/jobs`, `GET /v1/jobs/{id}`, `GET /v1/jobs/{id}/attempts`, `POST /v1/jobs/{id}/cancel`, `GET /v1/workers`, the worker routes `POST /v1/workers/register`, `POST /v1/workers/{id}/heartbeat`, `POST /v1/workers/{id}/poll`, `POST /v1/jobs/{id}/attempts/{attempt_id}/result`, `.../renew`, `.../decline`, and the node routes `POST /v1/nodes/register`, `POST /v1/nodes/{node_id}/telemetry`, `GET /v1/nodes`, `GET /v1/nodes/{node_id}` (`internal/api/server.go` func `registerRoutes`). This is SEC-004, the accepted V1 gap (`AGENTS.md` section 2).
- The listener is plain HTTP from `net/http` (`internal/api/server.go` func `Start` calls `ListenAndServe`); the address defaults to `127.0.0.1:8080` (`internal/config/config.go` func `LoadCoordinatorConfig`, `MINICLOUD_HTTP_ADDR`). A non-loopback address is accepted today; it only turns the node routes off.
- The node routes are registered only when the configured address is a loopback address (`config.IsLocalOnlyAddr`, `api.WithLocalOnly`, wired in `cmd/coordinator/main.go`). ADR-0022 Section 4.4 calls this "a network restriction, not authentication" and says V3-2 replaces it with an authenticated check.
- Server limits: 1 MiB request body, 8 s request deadline, header, read, write and idle timeouts (`internal/api/server.go` func `NewServer`). No rate limit, connection cap or queue cap (SEC-047, SEC-063).
- Lease tokens: 32 bytes from `crypto/rand`, base64url, stored as a SHA-256 digest and compared with `subtle.ConstantTimeCompare` (`internal/domain/lease.go` funcs `NewLeaseToken`, `HashLeaseToken`; `internal/storage/postgres/repository.go` func `CommitAttempt`). A wrong token is answered 409 `STALE_ATTEMPT_REJECTED`. The raw token goes only to the claiming worker in the poll reply and is never returned by an attempt route (`docs/protocol.md`, OD-28).
- Worker identity is the configured `MINICLOUD_WORKER_ID`; node identity is a random UUID persisted by the worker when node reporting is on (`internal/platform` func `LoadOrCreateNodeID`; ADR-0022 Section 5). Neither is a credential (ADR-0022 Section 2 item 5: Identity, Observation and Authority are separate).
- The worker's HTTP client is `&http.Client{Timeout: 15 * time.Second}` with no `CheckRedirect` policy (`internal/worker/client.go` func `NewAgent`); a 307 or 308 would forward `lease_token` to the redirect target (ADR-0023 audit finding `F-V2-3d2b-audit-4`, accepted with hardening deferred to V3 authentication).
- `mc` reads the coordinator URL from `MINICLOUD_COORDINATOR_URL` (`cmd/mc/main.go`).
- The coordinator never registers `container` (OD-30 C); `TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs` pins that, and `TestGuard_OD30C_WorkerBuildsContainerTaskOnlyWithMTLSAndSetting` (`tests/review/container_disabled_guard_test.go`, replacing the pre-V3-2g import guard under AM-4) pins the worker mTLS + setting gate. The decline endpoint accepts `container_unavailable` for an attempt of any task type until V3-2g (ADR-0024 Section 13.1 item 6).
- Jobs have no owner: no table in `internal/storage/postgres/migrations/` has an owner or client column. `job_events` is an append-only event table with a `details JSONB` column (`docs/schema.md` section 3.5).
- Migrations run in one transaction under `pg_advisory_xact_lock` at coordinator startup (ADR-0010). The last migration is `000012_decline_container_unavailable.sql`.
- `go.mod` requires only `github.com/jackc/pgx/v5` directly. Go's standard library has `crypto/tls`, `crypto/x509`, `crypto/ecdsa` and `crypto/rand`, which is everything this design uses.

### 1.2 What V3-2 must achieve

[Decided: `docs/roadmap.md` V3-2 row] "An unauthenticated device cannot enroll, submit, inspect or execute." Also: credential revocation and rotation, per-client request and queue limits with 429/503 (SEC-047, SEC-063), cross-owner access tests, attempt output visible only to authorized callers (SEC-069 part 2), telemetry bound to the authenticated node identity (SEC-070), lease-token verification before state inspection (SEC-024, SEC-025, SEC-027). Closes SEC-004.

[Decided: `docs/roadmap.md` section 6 item 3, ADR-0012] The V3 gate requires worker mTLS and API token authentication "fully implemented and validated with negative test vectors before any multi-machine deployment claim".

[Decided: ADR-0024 Section 4.4 and Section 12, owner OD-30 C] V3-2 designs the settings that enable container jobs, decides who may submit them, and owns the coordinator-to-container end-to-end test.

## 2. Decision summary

[Proposed]

1. **One mode switch.** `MINICLOUD_AUTH_MODE` = `off` (default, today's behaviour) or `on`. With `on`, every listener is TLS and every route except `/healthz` and `/readyz` requires an authenticated principal. With `off`, nothing changes from today except that a non-loopback address is refused at startup (OD-40 A, Section 3.3).
2. **TLS from the standard library**, TLS 1.3 minimum, Go's default cipher suites (Section 3.2). One listener serves clients and workers.
3. **Workers and nodes authenticate with mTLS** client certificates signed by a MiniCloud-owned CA (OD-38). One certificate per node (OD-45); the node UUID of ADR-0022 is in the certificate.
4. **API clients authenticate with bearer tokens** (OD-37): 256-bit random, stored as SHA-256 like lease tokens, belonging to a named client so that rotation keeps job ownership.
5. **First-time worker enrollment uses a one-time enrollment token and owner approval** (OD-39 D): the worker makes its own key, sends a CSR with the token, the coordinator signs it and records the node as `pending`; the node can do nothing but ask for its status until the owner runs `mc admin node approve`. The private key never leaves the worker's machine.
6. **Scopes, not roles**, on clients; jobs get an owner; reading, cancelling and reading output of another client's job is refused as if the job did not exist (OD-46).
7. **Credential checks come before state inspection** on every worker route: authentication in middleware, then the path worker ID against the certificate, then the lease token before any row lock (SEC-024, SEC-025, SEC-027).
8. **Container jobs only with `MINICLOUD_AUTH_MODE=on`** plus an explicit coordinator setting, only for clients holding the `container:submit` scope (OD-41); `container_unavailable` declines accepted only for `container` attempts.
9. **Limits:** per-client submit rate and open-job caps (429), a global open-job cap (503), a connection cap (Section 8).
10. **Audit:** security and admin events in a new `audit_events` table; job submit and cancel record the acting client in the existing `job_events.details`; authentication failures go to the log only, rate limited (Section 9, OD-43, OD-44).
11. **No new dependency.**
12. **Slices V3-2a to V3-2h**, each off by default until the mode is turned on, so the gate is never broken (Section 13).

## 3. Scope, threat model and modes

### 3.1 Who talks to whom

[Proposed]

| Caller | Routes | Credential with `on` |
|---|---|---|
| API client (`mc`, a future SDK, scripts) | `POST /v1/jobs`, `GET /v1/jobs/{id}`, `GET /v1/jobs/{id}/attempts`, `POST /v1/jobs/{id}/cancel`, `GET /v1/workers`, `GET /v1/nodes`, `GET /v1/nodes/{node_id}`, the new admin routes (Section 5.4) | bearer token |
| Worker (and the V3-3 Node Agent, which extends it, OD-07) | `POST /v1/workers/register`, `.../heartbeat`, `.../poll`, `.../result`, `.../renew`, `.../decline`, `POST /v1/nodes/register`, `POST /v1/nodes/{node_id}/telemetry` | client certificate (mTLS) |
| Worker, first contact | `POST /v1/enroll` (new) | one-time enrollment token over server-authenticated TLS |
| Worker, waiting for approval | `GET /v1/enroll/status` (new) | client certificate of a `pending` or approved node (Section 6.2) |
| Health probes | `GET /healthz`, `GET /readyz` | none (they reveal nothing beyond liveness) |
| Coordinator to PostgreSQL | pgx | unchanged; the database URL and its TLS settings are outside V3-2 |

### 3.2 What an unauthenticated device must not be able to do

[Proposed] With `MINICLOUD_AUTH_MODE=on`, a device without a valid credential:

| Roadmap verb | Blocked by |
|---|---|
| enroll | `POST /v1/enroll` needs an unused, unexpired, unrevoked enrollment token, and the resulting node is `pending` until the owner approves it (Section 6.2) |
| submit | `POST /v1/jobs` needs a bearer token with `jobs:submit` (Section 7) |
| inspect | every read route needs a token; job reads are owner-scoped (Section 7.2); `GET /v1/workers` and the node views need `cluster:read` |
| execute | every worker route needs a client certificate from the MiniCloud CA whose credential is approved and not revoked (Section 6); without it no poll, so no attempt, so no lease token |

It also must not learn anything from the attempt routes (SEC-025): the certificate check comes first, so an unauthenticated request gets 401 before any database read.

### 3.3 Modes and the plain-HTTP question

[Decided: owner OD-40 A]

| `MINICLOUD_AUTH_MODE` | Address | Result |
|---|---|---|
| `off` (default) | loopback | today's behaviour exactly: plain HTTP, no credential, node routes on (ADR-0022 Section 4.4) |
| `off` | non-loopback | **refused at startup** (OD-40 A). Today it starts with node routes off |
| `on` | any | TLS only, every route except health requires a credential, node routes served to authenticated nodes regardless of address (replaces the loopback rule, Section 6.5) |

[Proposed] `off` is the development and test mode and stays the default during V3-2, so `make demo`, `make gate`, `make test-db` and every existing test keep working unchanged (Section 12). There is no "TLS without authentication" and no "authentication without TLS" mode: tokens and certificates over plain HTTP would be sent in clear, and TLS without authentication would close nothing on the roadmap list.

### 3.4 SEC items this closes

[Proposed]

| Item | How | Slice |
|---|---|---|
| SEC-004 | every route but health needs a principal when `on`; `off` limited to loopback (OD-40) | V3-2a to V3-2c |
| SEC-024 | `CommitAttempt` verifies the lease token and worker before reading job terminality (Section 6.6) | V3-2d |
| SEC-025 | same for the lease-expired check in `CommitAttempt` and `RenewLease`; with `on`, a caller also needs the attempt's worker certificate | V3-2d |
| SEC-027 | `RenewLease` verifies the token before `SELECT ... FOR UPDATE` on the job row | V3-2d |
| SEC-047 | connection cap, per-client rate and open-job caps (Section 8). `GET /v1/workers` pagination (SEC-010) stays out of scope | V3-2e |
| SEC-063 | per-client submit rate 429 and global open-job cap 503 | V3-2e |
| SEC-068 | a reservation holder must be an enrolled node; sybil registrations need a credential each | V3-2c |
| SEC-069 part 2 | attempt `output` only to the job's owner or `jobs:read_all` | V3-2b |
| SEC-070 | node routes accept only the certificate whose node UUID equals the path or body `node_id`; worker `node_id` taken from the certificate | V3-2c |

[Proposed] Each item's register entry in `docs/security/findings.md` is updated by slice V3-2h with the real test names and results (AM-8); this ADR does not change the register.

### 3.5 Out of scope

- **V3-3 Node Agent** (OD-07, OD-20, OD-25): process model, several workers per agent, old and new workers coexisting. V3-2 issues per-node certificates so V3-3 can choose freely (OD-45).
- **V3-4 multi-machine**: networking, partitions, mixed clocks (SEC-065), several coordinators (SEC-028). V3-2 makes a non-loopback coordinator *possible* with `on`; it does not claim multi-machine operation. Remote execution stays disabled until V3-1 and V3-2 pass [Decided: `docs/roadmap.md` section 6 item 4]. *(Amended, ADR-0028 AM-13, V3-5h1: remote developer access over a VPN or a public address is supported through RA-1 — comma-separated `MINICLOUD_HTTP_ADDR` — and `docs/runbooks/remote-access.md`; a public address has the per-address limits of ADR-0028 Section 18.4 since V3-5k. Not covered: many attacking addresses at once (a botnet), and an attacker behind the same address as a developer.)*
- **Multi-tenancy** stays prohibited [Decided: `AGENTS.md` section 1]. Job ownership (Section 7.2) is per client of one owner's cluster, so that a leaked or narrow token cannot read everything; it is not tenant isolation of quotas, data or schedules.
- **Database transport** (coordinator to PostgreSQL) and secrets in the database URL.
- **OCSP, CRL distribution, ACME, HSMs.**
- **Web UI login, OAuth, SSO.**
- **AI CLI credentials** (ADR-0018 standing rule: provider credentials never leave their node).

[Decided: V3-5h2] (ADR-0028 AM-13, RA-6 part): a developer or worker may reach the one coordinator over several routes (office LAN, VPN, public address). The worker and `mc` accept an ordered, comma-separated list of `https` URLs in `MINICLOUD_COORDINATOR_URL` (`docs/configuration.md`, "Several coordinator URLs"). Each host is verified under its own name against the same CA, and a request moves to the next URL only when the connection or the TLS handshake failed, before any byte of the request was sent. This adds routes to one cluster; it is not multi-tenancy and not several coordinators.

### 3.6 Threats

[Proposed]

| ID | Threat | Handling |
|---|---|---|
| A1 | Network caller without a credential calls any route | 401 before any database read (Section 5.3); TLS handshake fails for a worker route without a certificate only if the listener demands one, so the middleware is the enforcing check (Section 4.3) |
| A2 | Stolen bearer token | expiry (OD-42), revocation (Section 5.2), narrow scopes; tokens never logged (Section 9.3) |
| A3 | Stolen node key | revoke the node credential (Section 6.4); certificate lifetime bounds an unnoticed theft |
| A4 | Stolen CA key | full compromise of worker identity; mitigated only by file permissions and a fresh CA plus re-enrollment (Section 4.5). Stated limit |
| A5 | Replayed enrollment token | single use, enforced by one conditional `UPDATE` (Section 6.2) |
| A5b | Leaked enrollment token used first by another machine | the node it creates is `pending`; the owner compares the fingerprint the real worker logged with the one `mc admin node approve` shows, and revokes the stranger (Section 6.2, OD-39 D) |
| A6 | Enrollment token used to claim an enrolled node's UUID | refused unless the token was issued for that UUID (re-key, Section 6.3) |
| A7 | Worker A uses its valid certificate to act as worker B or node B | path and body worker IDs and node IDs must match the certificate's node (Section 6.5) |
| A8 | Client A reads or cancels client B's job, or reads its output | owner check, answered as not found (Section 7.2, OD-46) |
| A9 | Token or key in logs, errors, `ps`, shell history | redaction rules (Section 9.3); `mc` reads tokens from a file or environment, never a flag (Section 5.5) |
| A10 | Lease-token probing on attempt routes | certificate first, then token before state (Section 6.6) |
| A11 | Redirect forwards a credential | worker and `mc` clients refuse redirects when `on` (Section 4.4) |
| A12 | Flood from one authenticated client | rate and open-job caps (Section 8) |
| A13 | Handshake or connection flood | connection cap and the existing header timeout (Section 8.3); TLS handshake CPU cost is not measured (no number claimed) |
| A14 | Downgrade to plain HTTP | no plain listener when `on`; clients configured with an `https://` URL and a CA file refuse `http://` (Section 4.4) |
| A15 | Reverse proxy on the coordinator's machine (ADR-0022 T12) | with `on` the proxy's requests carry no credential and are refused; a proxy that terminates TLS cannot present a worker's client certificate. Deployment behind a TLS-terminating proxy is not supported |
| A16 | Clock skew makes valid certificates look expired | `crypto/x509` checks validity against the coordinator's clock; certificates are issued with `NotBefore` set back by a small margin [Proposed; placeholder: 5 minutes] |

## 4. Transport security

### 4.1 Listener

[Proposed] With `on`, `Server.Start` calls `ListenAndServeTLS` on the same `http.Server` (same timeouts and middleware as today) with a `tls.Config`:

- `MinVersion: tls.VersionTLS13`. Every client is first-party Go (`mc`, the worker, `mcbench`), so TLS 1.2 support has no user. TLS 1.3 cipher suites are not configurable in Go, so there is nothing to pin.
- `ClientAuth: tls.VerifyClientCertIfGiven`, `ClientCAs`: the MiniCloud CA. One listener carries both API clients (no certificate) and workers (certificate). A presented certificate that does not chain to the CA, is expired or not yet valid fails the handshake; an absent one is allowed through to the middleware, which refuses worker routes without it (Section 6.5).
- `Certificates`: the server certificate and key from files (Section 4.2).

Alternative considered: two listeners (one `RequireAndVerifyClientCert` for workers, one token-only for clients). It makes a missing worker certificate fail at the handshake, which the test plan row "TLS Certificate Revocation" expects for expired certificates, but doubles the ports and configuration. Rejected for V3-2; the middleware check is the enforcement point either way, because revocation (Section 6.4) cannot be checked by the handshake's chain verification alone. The test-plan row is amended to say "handshake fails for an expired or foreign certificate; a revoked one is refused with 401 before any handler runs" (AM-7).

### 4.2 Files, ownership and permissions

[Proposed] New settings (all ignored when `off`): `MINICLOUD_TLS_CERT_FILE`, `MINICLOUD_TLS_KEY_FILE`, `MINICLOUD_TLS_CLIENT_CA_FILE`, `MINICLOUD_CA_KEY_FILE` (coordinator); `MINICLOUD_CA_FILE`, `MINICLOUD_NODE_CERT_FILE`, `MINICLOUD_NODE_KEY_FILE` (worker; defaults under `MINICLOUD_NODE_STATE_DIR`); `MINICLOUD_CA_FILE` (`mc`, and `cmd/mcbench`, see below).

`cmd/mcbench` is an API client too: V3-2a teaches it `MINICLOUD_CA_FILE` and `MINICLOUD_TOKEN` (read as `mc` does, Section 5.5), so the Section 17 `on` versus `off` benchmark can run.

- Private keys: ECDSA P-256 (`crypto/ecdsa`), PEM, written with mode `0600` in a directory with mode `0700`, owned by the account that runs the process. At startup a process refuses a key file that is group- or world-readable or not owned by its own UID (the same fail-closed rule as SSH). Certificates may be `0644`.
- The CA private key lives only on the coordinator's machine, in `MINICLOUD_CA_KEY_FILE`, a separate file from the server key. It is read by the coordinator process (`POST /v1/enroll`, `POST /v1/enroll/renew`) and by `coordinator ca init` and `ca issue-server`. The same rule as every private key applies: mode `0600` and owned by the process's own UID, checked at startup; otherwise the coordinator (or the `ca` subcommand) refuses to start. With `on`, a missing `MINICLOUD_CA_KEY_FILE` is also a startup refusal, because enrollment cannot sign without it.
- Nothing is committed: `.gitignore` gains the default state directory names if any default falls inside the repository (V3-2a checks).

### 4.3 Certificate authority

[Decided: owner OD-38 C] A MiniCloud-owned CA created by `coordinator ca init` (a subcommand of the existing `cmd/coordinator` binary, so no new binary): self-signed, `IsCA`, `MaxPathLen 0`, key usage `CertSign`. It signs (a) node client certificates on enrollment and renewal, and (b) by default the coordinator's server certificate (`coordinator ca issue-server --host <name>...`, SANs from the flags). The owner may instead point `MINICLOUD_TLS_CERT_FILE` and `MINICLOUD_TLS_KEY_FILE` at a certificate from any other CA and give clients that CA in `MINICLOUD_CA_FILE`; node certificates always come from the MiniCloud CA, because enrollment must sign CSRs.

Lifetimes [Proposed; placeholder]: CA 5 years, server 1 year, node 90 days.

Node certificate content [Proposed]: `Subject.CommonName` = node UUID; one URI SAN `minicloud:node:<uuid>`; `ExtKeyUsage` client auth only; serial 128 random bits. The coordinator identifies a node by the URI SAN, never by `CommonName` alone.

### 4.4 Clients

[Proposed] Worker and `mc` build a `tls.Config` with `RootCAs` from `MINICLOUD_CA_FILE` (not the system pool, so a public CA cannot impersonate the coordinator) and `MinVersion` TLS 1.3; the worker adds its node certificate. With `on`-style configuration (an `https://` URL), both set `CheckRedirect` to refuse every redirect, closing `F-V2-3d2b-audit-4` for that mode. With an `http://` URL both behave as today. A client given a CA file and an `http://` URL refuses to start ("CA file set but URL is not https"), so a typo cannot silently send credentials in clear.

### 4.5 Rotation and revocation

[Proposed]

| Credential | Rotation | Revocation |
|---|---|---|
| Node certificate | the worker calls `POST /v1/enroll/renew` with its current, approved certificate when two thirds of its lifetime has passed, sending a new CSR (new key); the coordinator records the new serial as approved (the caller proved it holds an approved key, so no second approval); old and new are both valid until the old expires or is revoked. A pending certificate cannot renew (403 `NODE_PENDING_APPROVAL`) | `mc admin node revoke <node_id>` sets `revoked_at` on every credential of that node; effective on the next request on the single V3-2 coordinator (Section 6.4) |
| Server certificate | owner replaces the files and restarts the coordinator (no hot reload in V3-2) | not applicable; clients trust the CA |
| CA | `coordinator ca init --force` with the coordinator stopped, then re-issue the server certificate and re-enroll every node. Deliberately manual: it is the A4 recovery | not applicable |
| Bearer token | create a new token for the same client, switch, revoke the old one (Section 5.2) | `mc admin token revoke <token_id>`; effective on the next request on the single V3-2 coordinator |
| Enrollment token | not applicable (single use, short expiry) | `mc admin enroll-token revoke <id>` |

"Effective on the next request" holds because V3-2 runs one coordinator and the revoke API handler updates that coordinator's in-process cache when its transaction commits (Section 5.3). With more than one coordinator (V3-4, not in V3-2) another coordinator would keep accepting the revoked credential for up to the cache refresh interval [Proposed; placeholder: 5 s]; a revoke written straight to the database, bypassing the API, lags by the same interval on any coordinator.

No CRL or OCSP: the coordinator is the only relying party and holds the revocation list in its own database.

[Decided: V3-4e2] (ADR-0027 AM-3; implemented in V3-4a, PR #171 `50c24bc`, not previously applied here): the worker certificate renewal loop waits at most 1 hour at a time and recomputes the due time on each wake, so suspend and clock skew do not delay renewal.

## 5. API client authentication

### 5.1 Method

[Decided: owner OD-37 A] Bearer tokens in `Authorization: Bearer <token>`. Client certificates for API clients are not used in V3-2.

### 5.2 Tokens

[Proposed]

- **Format:** `mct_` followed by 43 base64url characters (32 bytes from `crypto/rand`). The prefix lets secret scanners and the log redactor (Section 9.3) recognise it. Enrollment tokens use `mce_`.
- **Storage:** SHA-256 digest only (`api_tokens.token_hash`, unique), the pattern of `domain.HashLeaseToken`. Lookup is by digest with an index; with 256-bit random tokens the lookup leaks nothing useful by timing, so no constant-time compare is needed after it.
- **Belongs to a client.** `api_clients` holds the name and scopes; `api_tokens` holds the digests; a client has zero or more live tokens. Ownership of jobs is by client, so rotating a token never orphans jobs.
- **Create:** `mc admin token create --client <name> [--expires <duration>]` prints the raw token once to stdout and never again. Creating a client: `mc admin client create <name> --scopes ...`.
- **List:** `mc admin token list` shows ID, client, created, expires, revoked; never the token or its digest.
- **Revoke:** sets `revoked_at`. Effective on the next request (Section 5.3).
- **Expiry:** [Decided: owner OD-42 A] 90 days by default; `--expires` up to 1 year (`8760h`), a longer value refused with 400.
- **Bootstrap:** the first admin client and token are created by `coordinator admin bootstrap` run on the coordinator's machine with the database URL (like `cmd/migrate`), which refuses when an admin client already exists. Every later admin action goes through the authenticated API.

### 5.3 Middleware

[Proposed] A new `authMiddleware` in `internal/api`, placed after `recoveryMiddleware` and before the request deadline, size limit and router. Order per request:

1. `/healthz`, `/readyz`: pass.
2. Verified client certificate present (TLS state): look up its serial in the in-process credential cache (Section 6.4). Revoked or unknown: 401. `pending` (Section 6.2): principal = pending node, which may call only `GET /v1/enroll/status`; any other route answers 403 `NODE_PENDING_APPROVAL`. Otherwise principal = node.
3. Else `Authorization: Bearer mct_...`: digest, look up in the in-process token cache. Missing, malformed, unknown, expired, revoked, or the client disabled: 401 `UNAUTHENTICATED` with `WWW-Authenticate: Bearer`. Otherwise principal = client with its scopes.
4. Else `POST /v1/enroll` with a `mce_` token: pass to the enroll handler (Section 6.2).
5. Else: 401.

The 401 body is the existing error envelope with one fixed message for every cause, so the response does not tell a caller whether a token exists, expired or was revoked. The cause goes to the log (Section 9.3). The route handler then checks that the principal kind fits the route (a node on a client route or a client on a worker route: 403 `FORBIDDEN`) and the scope (Section 7).

*(Updated for built code, Section 18: no in-process token or credential cache was built. In `internal/api/auth.go`, `authenticate` and `authenticateNode` query PostgreSQL directly on every request with a `RequestTimeout` deadline, so token/node revocation and client disable take effect immediately across any coordinator; the measured overhead is +0.25 to +0.46 ms.)*

Caches (original design, not built): the token and credential tables are loaded at startup and refreshed on a short interval [Proposed; placeholder: 5 s]; a revoke through the API updates the cache of the coordinator that handled it immediately. With one coordinator (V3-2 scope) revocation is therefore immediate; with several (V3-4, SEC-028) it is bounded by the refresh interval. A cache miss falls through to one indexed database read, so a token created a moment ago works. `authMiddleware` sits outside `requestDeadlineMiddleware` (`internal/api/server.go` func `Handler` wraps deadline inside recovery), so that read gets its own deadline: a `context.WithTimeout` of `RequestTimeout` around the query; a timeout answers 503 `SERVICE_UNAVAILABLE`, never lets the request through. [Proposed; V3-2b]

### 5.4 Admin routes

[Proposed] Additive `/v1` routes, all requiring `admin`, except `GET /v1/admin/audit`, which also accepts `audit:read` (AM-14): `POST /v1/admin/clients`, `GET /v1/admin/clients`, `POST /v1/admin/clients/{id}/disable`, `POST /v1/admin/tokens`, `GET /v1/admin/tokens`, `POST /v1/admin/tokens/{id}/revoke`, `POST /v1/admin/enroll-tokens`, `POST /v1/admin/enroll-tokens/{id}/revoke`, `GET /v1/admin/nodes/credentials`, `POST /v1/admin/nodes/{node_id}/approve`, `POST /v1/admin/nodes/{node_id}/revoke`, `GET /v1/admin/audit`. Not registered when `off`.

### 5.5 How `mc` and a future SDK send the token

[Proposed] `mc` reads `MINICLOUD_TOKEN`, else the file `MINICLOUD_TOKEN_FILE` (default `$XDG_CONFIG_HOME/minicloud/token`, refused if group- or world-readable). There is no `--token` flag, so the token never lands in shell history or `ps`. A future Go SDK takes the token as a value from its caller and sends the same header; it never reads files on its own.

## 6. Node and worker identity and enrollment

### 6.1 What gets a credential

[Decided: owner OD-45 A] One credential per **node** (the ADR-0022 UUID). A credential is usable for worker routes only once it is approved (Section 6.2, OD-39 D). Every worker process on that machine uses the node's certificate and key and registers worker IDs under it. With `on`, a worker always has a node ID: it calls `LoadOrCreateNodeID` at startup even when node reporting (`MINICLOUD_NODE_REPORTING_ENABLED`) is off, because identity is now required; reporting stays opt-in (ADR-0022 Section 4.5 consent concerns hardware and telemetry, not the UUID). [Proposed]

### 6.2 First enrollment

[Decided: owner OD-39 D: token and owner approval; the steps below are Proposed]

1. Admin: `mc admin enroll-token create [--node <uuid>] [--expires 1h]` prints a `mce_` token once. Default expiry [Proposed; placeholder: 1 hour].
2. Owner copies the token and the CA certificate to the new machine (out of band: they are the trust anchor).
3. Worker: `worker enroll --token-file <f>` generates an ECDSA key locally (`0600`), builds a CSR with its node UUID, and calls `POST /v1/enroll` over TLS verified against `MINICLOUD_CA_FILE` (server authentication only). The body also carries the node's display name, validated by the ADR-0022 Section 9 rules and used only to show the owner which machine asks.
4. Coordinator, in one transaction: `UPDATE enrollment_tokens SET used_at = now(), used_by_node = $uuid WHERE token_hash = $1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now() AND (node_id IS NULL OR node_id = $uuid) RETURNING id`. No row: 401, nothing else happens (A5). Then the A6 check (Section 6.3), insert the `nodes` row if absent (ADR-0022 Section 3.1 shape, no hardware), sign the CSR (CA key), insert `node_credentials` with `state = 'pending'`, write the `node.enrolled` audit event (with the fingerprint), commit, return the certificate and its SHA-256 fingerprint.
5. Worker writes the certificate next to its key and prints the fingerprint. Later runs use mTLS.
6. **Pending.** A valid certificate whose credential is `pending` passes the TLS handshake and the credential check, but the middleware lets it call only `GET /v1/enroll/status` (answer `{"state":"pending"}` or `{"state":"approved"}`); every other worker and node route, and `POST /v1/enroll/renew`, answer 403 `NODE_PENDING_APPROVAL` before any handler runs (Section 5.3). A pending node cannot register a worker, poll, heartbeat, report telemetry or touch an attempt.
7. **Approval.** `mc admin node list` (reads `GET /v1/admin/nodes/credentials`) shows every node with its state (`pending`, `approved`, `revoked`), display name, credential fingerprints and expiry. `mc admin node approve <node_id>` fetches the node's pending credential, shows its fingerprint and the display name, asks for confirmation, then calls `POST /v1/admin/nodes/{node_id}/approve` with that `fingerprint_sha256` in the body. The coordinator approves only the pending credential with that fingerprint (none: 409 `NODE_NOT_PENDING`), so a credential that appeared after the owner looked is never approved by mistake. Requires `admin` (403 `FORBIDDEN` otherwise); writes the `node.approved` audit event in the same transaction; takes effect on the next request (cache updated on commit, as for revoke, Section 4.5).
8. **Rejection.** `mc admin node revoke <node_id>` on a pending node is the rejection: it revokes every credential of the node (Section 4.5); the next request with that certificate gets 401. The audit event is `node.revoked` with `details.was_pending = true`.
9. **Worker while pending** (`cmd/worker`): at startup, with mTLS, it calls `GET /v1/enroll/status` first. While the answer is `pending` it logs once, at warning level, `node pending approval; certificate fingerprint sha256:<hex>` so the owner can compare it with `mc admin node approve`, then retries the status call with the existing backoff (`ComputeBackoffWithJitter`, `internal/worker`) up to a cap [Proposed; placeholder: 30 s], without registering or polling. On `approved` it starts as today. A 401 (rejected, revoked or expired) stops the worker with an error that says the node must be enrolled again; a 403 `NODE_PENDING_APPROVAL` on any later route sends it back to the status loop.

A renewed certificate stays approved (Section 4.5); a re-key with a bound token (Section 6.3) is a new key from a token and starts `pending` again. A pending credential that is never approved stays harmless until it expires (node lifetime, Section 4.3) or is revoked.

CSR checks [Proposed], before the token `UPDATE` so a bad CSR does not consume the token: `x509.ParseCertificateRequest` succeeds; `csr.CheckSignature()` succeeds (proof that the worker holds the private key); the public key is `*ecdsa.PublicKey` on `elliptic.P256()`, every other type or curve refused with 400. The coordinator takes only the public key and the node UUID from the request; subject, SANs, key usage and validity come from the coordinator (Section 4.3), never from the CSR.

### 6.3 Re-enrollment and binding to existing IDs

[Proposed]

- A UUID with an active (unrevoked, unexpired) credential cannot be enrolled again with an unbound token (409 `NODE_ALREADY_ENROLLED`); an admin must issue a token bound to that UUID (`--node`), which is the re-key path after a lost key (A6).
- A pending credential counts as active for this rule, so an unbound token cannot add a second pending credential to a node.
- A UUID that exists in `nodes` from V2 unauthenticated reporting but has no credential may be enrolled with an unbound token and then approved like any new node; its history is kept. This is how an existing local setup moves to `on` (Section 12). [Decided: ADR-0022 Section 3.1 "V3-2 adds credential columns ... V2-1 does not change for it"; the separate-table shape is Proposed, see Section 10]
- Worker IDs: the first registration of a worker ID under `on` binds it to the registering node (`workers.node_id`, which exists). A later registration of the same worker ID from a different node's certificate is refused with 403 `WORKER_MISMATCH` (A7). A worker row bound in `off` mode with `node_id` NULL is bound on its first `on` registration.

### 6.4 Credential check per request

[Proposed] After the handshake verified the chain and validity, the middleware looks up the leaf certificate's serial in the credential cache: unknown or `revoked_at` set: 401; the node's own `nodes` row missing: 401; `state = 'pending'`: only `GET /v1/enroll/status`, otherwise 403 `NODE_PENDING_APPROVAL` (Section 6.2). This is how revocation works without CRLs (Section 4.5). It is immediate on the single V3-2 coordinator because the revoke handler updates the cache on commit; with more than one coordinator (not in V3) it would lag by up to the refresh interval (Section 5.3).

### 6.5 Binding requests to the authenticated node

[Proposed]

| Route | Check with `on` (every row first requires an approved credential; a pending one gets 403 `NODE_PENDING_APPROVAL`, Section 6.2) |
|---|---|
| `POST /v1/workers/register` | body `node_id`, if present, must equal the certificate's UUID (else 403); if absent, the coordinator stores the certificate's UUID. A worker ID bound to another node: 403 |
| `POST /v1/workers/{id}/heartbeat`, `.../poll` | worker `{id}` must be bound to the certificate's node (else 403 `WORKER_MISMATCH`) |
| `.../result`, `.../renew`, `.../decline` | body `worker_id` must be bound to the certificate's node, before the repository is called (Section 6.6) |
| `POST /v1/nodes/register`, `POST /v1/nodes/{node_id}/telemetry` | path or body node ID must equal the certificate's UUID (SEC-070) |
| `GET /v1/nodes`, `GET /v1/nodes/{node_id}` | client with `cluster:read`; served regardless of address when `on`, replacing the loopback rule (AM-3) |
| `GET /v1/enroll/status` | any node certificate that is not revoked, pending or approved; answers only that node's own state |

### 6.6 Lease-token checks before state inspection (SEC-024, SEC-025, SEC-027)

[Proposed] In `CommitAttempt`, `RenewLease` and `DeclineAttempt`, both repositories:

1. Read, without a lock, the job and the named attempt of that job in one query: `SELECT a.worker_id, a.lease_token_hash FROM jobs j LEFT JOIN attempts a ON a.id = $1 AND a.job_id = j.id WHERE j.id = $2`. The `a.job_id = j.id` condition (that is, `attempts.id = $1 AND attempts.job_id = $2`) means an attempt ID of another job is treated as unknown and its own token or worker can never pass step 2. The in-memory repository does the same check: the attempt must exist and its `JobID` must equal the job ID.
2. Answer without locking, writing an event or reading more state, in this order: no job row: `ErrJobNotFound` (404, as today); no attempt row: `ErrStaleAttempt` (409 `STALE_ATTEMPT_REJECTED`, which is what an unknown attempt ID or an attempt of another job gets today on a non-terminal job: `unknown_attempt_on_running_job` in both `zz_audit_v23d1_test.go`, and the `unknown_attempt` and `attempt_of_another_job` cases of `RunRenewLeaseAcceptUntilSweptConformance`); token digest mismatch (constant-time): `ErrStaleAttempt`; `worker_id` mismatch: `WorkerMismatchError` (403). Token before worker, as today (`ErrorOrder` in `internal/storage/storagetest/decline.go`, "wrong token and wrong worker: stale first").
3. Only then lock the job row and run today's evaluation order unchanged (terminality, `LOST`, supersession, attempt state, lease expiry, symmetric accept-until-swept). The token and worker checks inside that order stay and are now always passed.

`ErrAttemptNotFound` (404) is not used by step 2. Today it is reachable only when the job's current attempt ID names a missing row, a state the repositories never create (`jobs.current_attempt_id` has no foreign key, so it is not impossible, only unreached); answering 404 for an unknown attempt ID would change the answer on running jobs as well and would tell a caller which attempt IDs exist.

**A valid request gets today's exact answer in every job and attempt state.** Valid means: the attempt exists and belongs to the named job, the token is that attempt's token, and `worker_id` is that attempt's worker. Such a request passes step 2 untouched and step 3 is today's code. An unknown job ID also gets today's answer.

**Every answer that changes** (all modes, all three methods unless stated; "today" is `origin/main` at this ADR):

| Request | Job or attempt state | Today | After V3-2d |
|---|---|---|---|
| wrong token | job terminal, attempt `RUNNING` (commit, decline) | 409 `JOB_ALREADY_TERMINAL`; the attempt is closed and the slot freed (SEC-022 `rejectTerminalCommit`) | 409 `STALE_ATTEMPT_REJECTED`; nothing written; the sweeper closes the attempt at lease expiry |
| wrong token | job terminal, attempt not `RUNNING` (renew, or any method on a closed attempt) | 409 `JOB_ALREADY_TERMINAL` | 409 `STALE_ATTEMPT_REJECTED` |
| wrong token | attempt `LOST` (swept), with or without a newer attempt | 409 `LEASE_EXPIRED` (`ErrLeaseExpired`); commit also writes `DIAGNOSTIC_LATE_RESULT` | 409 `STALE_ATTEMPT_REJECTED` (`ErrStaleAttempt`); no diagnostic |
| unknown attempt ID, or an attempt ID of another job | job terminal | 409 `JOB_ALREADY_TERMINAL` (`ErrJobAlreadyTerminal`) | 409 `STALE_ATTEMPT_REJECTED` (`ErrStaleAttempt`) |
| right token, wrong `worker_id` | job terminal (any attempt state) | 409 `JOB_ALREADY_TERMINAL`; commit and decline on a `RUNNING` attempt also close it | 403 `WORKER_MISMATCH` (`WorkerMismatchError`); nothing written |
| right token, wrong `worker_id` | attempt `LOST` | 409 `LEASE_EXPIRED`; commit writes `DIAGNOSTIC_LATE_RESULT` | 403 `WORKER_MISMATCH`; no diagnostic |
| right token, wrong `worker_id` | attempt superseded but not `LOST`, or `COMPLETED`, `FAILED`, `CANCELLED`, `TIMED_OUT` | 409 `STALE_ATTEMPT_REJECTED` | 403 `WORKER_MISMATCH` |

A wrong token together with a wrong worker follows the wrong-token rows. Today a commit rejected on a terminal job also writes `DIAGNOSTIC_LATE_RESULT` for any attempt of that job (at most one per attempt); after V3-2d only a request that passes step 2 can write it. Every changed answer goes to a request that names an attempt it cannot prove it holds; none of them changes job state. SEC-022's slot-leak fix is unaffected for valid late commits (they still reach `rejectTerminalCommit`); a `RUNNING` attempt of a terminal job whose worker is silent or sends a wrong token is closed by `SweepExpiredLeases` at lease expiry, as for any silent worker.

**Existing tests that assert today's answers** and that V3-2d changes deliberately, in the same commit as the code, each with a comment naming this section:

- `internal/storage/storagetest/conformance.go`: `RunCommitAttemptConflictOrderConformance` subtest `lost_is_evaluated_before_token_mismatch_and_supersession` ("old attempt, wrong token: want ErrLeaseExpired (LOST precedes token mismatch)"); `RunRenewLeaseRejectedAfterLostConformance` ("wrong token on a LOST attempt: want ErrLeaseExpired").
- `internal/storage/storagetest/decline.go`: `ErrorOrder`, "lost, wrong token and worker" (want `ErrLeaseExpired`).
- `internal/storage/zz_audit_v23d1_test.go` and `internal/storage/postgres/zz_audit_v23d1_test.go`: cases `terminal_unknown_attempt` (want `ErrJobAlreadyTerminal`) and `lost_and_superseded_attempt` (wrong token, want `ErrLeaseExpired` and a commit event).

Found with `git grep` over `*_test.go` and `internal/storage/storagetest` for wrong, unknown and foreign tokens, attempts and workers; V3-2d re-runs that search and adds a conformance case for every row of the table above, plus one proving the valid-request answer is unchanged in each state.

Needs an ADR-0014 amendment and a CHANGELOG "Behaviour change" entry listing the table above (AM-1). It applies in `off` mode too, because it is cheaper and closes SEC-027's lock contention there as well. [Proposed]

## 7. Authorization

### 7.1 Scopes

[Proposed] Clients carry a set of scopes; nodes carry none (a node certificate allows exactly the worker routes of Section 6.5 and nothing else).

| Scope | Allows |
|---|---|
| `jobs:submit` | `POST /v1/jobs` for in-process task types |
| `jobs:read` | `GET /v1/jobs/{id}`, `GET /v1/jobs/{id}/attempts` for jobs the client owns |
| `jobs:cancel` | `POST /v1/jobs/{id}/cancel` for jobs the client owns |
| `jobs:read_all` | read any job and its attempts and output |
| `jobs:cancel_all` | cancel any job |
| `cluster:read` | `GET /v1/workers`, `GET /v1/nodes`, `GET /v1/nodes/{node_id}` |
| `container:submit` | additionally submit `task_type: container` (Section 7.4, OD-41) |
| `audit:read` | `GET /v1/admin/audit` (AM-14, ADR-0028 Section 20.2) |
| `metrics:read` | `GET /metrics` (AM-2, ADR-0028 Section 5.3) |
| `admin` | the admin routes (Section 5.4); implies every other scope |

The default for `mc admin client create` without `--scopes` is `jobs:submit jobs:read jobs:cancel`.

### 7.2 Job ownership

[Proposed] `jobs.owner_client_id` is set from the principal at submit. With `on`, a client without `jobs:read_all` that asks for a job it does not own gets the same 404 `JOB_NOT_FOUND` as for a job that does not exist ([Decided: owner OD-46 A]), on `GET /v1/jobs/{id}`, `GET /v1/jobs/{id}/attempts` and (without `jobs:cancel_all`) `POST /v1/jobs/{id}/cancel`. Attempt `output` is therefore only visible to the owner and to `jobs:read_all` (SEC-069 part 2). Jobs created in `off` mode have `owner_client_id` NULL and are visible only to `jobs:read_all` when `on`.

### 7.3 What a node may and may not call

[Proposed] An approved node principal may call only the worker routes and the node write routes of Section 6.5, for itself, plus `POST /v1/enroll/renew` and `GET /v1/enroll/status`; a pending one only `GET /v1/enroll/status` (Section 6.2). It may not submit, read or cancel jobs, list workers or nodes, or call admin routes (403). A worker receives job payloads only through poll, which is the existing channel.

### 7.4 Container jobs after V3-2 (ADR-0024 OD-30 C)

[Proposed; who may submit is Decided: owner OD-41 B]

- **Coordinator registers `container` only when** `MINICLOUD_AUTH_MODE=on` **and** `MINICLOUD_CONTAINER_JOBS_ENABLED=true` (default false). With `off`, the setting is refused at startup if true, so `container` is never registered in unauthenticated mode, and every coordinator in `off` still answers 400 `UNKNOWN_TASK_TYPE` as today.
- **Submit** of `task_type: container` needs `container:submit` (403 `FORBIDDEN` otherwise), checked after authentication and before validation. No client gets the scope by default; an admin grants it explicitly.
- **Worker builds the `container` task only when** it runs with mTLS (`https://` coordinator URL and a node certificate) **and** `MINICLOUD_WORKER_CONTAINER_ENABLED=true` (default false), with the Docker settings that V3-1 sets in code today (docker path, `DOCKER_HOST`, digest allowlist; ADR-0024 Section 12 V3-1b) becoming worker settings. The self-check (ADR-0024 Section 8.1) still decides advertisement.
- **Decline:** `ValidateDecline` gains the job's task type; `container_unavailable` for a non-`container` attempt is 409 `DECLINE_NOT_ALLOWED`. This closes ADR-0024 Section 13.1 item 6 (AM-4).
- **Guards:** `TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs` keeps its meaning for every `off` configuration and every `on` configuration with the container setting false; the pre-V3-2g import guard is replaced by `TestGuard_OD30C_WorkerBuildsContainerTaskOnlyWithMTLSAndSetting` (`tests/review/container_disabled_guard_test.go`), because `cmd/worker` must import the package to build the task (AM-4). The replacement asserts the worker never builds the task when either condition is false (implemented in V3-2g, PR #159 `10ac846`).
- **End-to-end test** (moved here by OD-30 C): under the `docker` build tag and `make test-docker`, a coordinator with `on`, a test CA, the container setting true; a worker enrolled with a test enrollment token and the container task enabled under `mcworker`; a client with `container:submit` submits a busybox job by digest; the job reaches `SUCCEEDED` with the expected output. Negative controls in the same run: a client without the scope gets 403; a coordinator in `off` gets 400. Also the real `cmd/worker` SIGKILL case of ADR-0024 Section 13.1 item 15 (planned tests, slice V3-2g).

## 8. Limits and abuse (SEC-047, SEC-063)

[Measured in V3-2e, Section 18; `internal/config/config.go` and `internal/api/limits.go`: `DefaultRateLimitRPS = 200`, `DefaultRateLimitBurst = 400`, `DefaultClientMaxOpenJobs = 1000`, `DefaultGlobalMaxOpenJobs = 10000`, `DefaultMaxConns = 256` (`20/40` below were pre-measurement placeholders).]

### 8.1 Per client (429)

- **Submit rate:** a token bucket per client ID in memory (a small stdlib implementation; `golang.org/x/time/rate` would be a new direct dependency and is not needed). Placeholder: 20 per second, burst 40. Over: 429 `RATE_LIMITED` with `Retry-After`.
- **`Retry-After` on every limit answer:** today `writeError` (`internal/api/handlers.go`) sets `Retry-After: 1` only for 503 `SERVICE_UNAVAILABLE`. V3-2e extends it to 429 `RATE_LIMITED`, 429 `QUEUE_LIMIT` and 503 `QUEUE_FULL` (value from the bucket refill time for `RATE_LIMITED`, `1` [Proposed; placeholder] for the others) and adds a test for each.
- **Open jobs:** count of the client's non-terminal jobs (partial index, Section 10) checked at submit inside the insert transaction. Placeholder: 1000. Over: 429 `QUEUE_LIMIT`.
- Nodes have no submit; their poll rate is already bounded by the worker's backoff (`internal/worker` func `ComputeBackoffWithJitter`) and by `ReadHeaderTimeout`. A per-node request rate is not added in V3-2.

### 8.2 Global (503)

- **Open jobs across all clients.** Placeholder: 10000. Over: 503 `QUEUE_FULL` with `Retry-After` (set by the V3-2e change to `writeError`, Section 8.1), in the existing error envelope.

### 8.3 Connections

- A listener wrapper capping concurrent connections (a few lines over `net.Listener` with a semaphore; `golang.org/x/net/netutil` would be a new dependency). Placeholder: 256. Over: the connection waits in the kernel backlog, as `netutil.LimitListener` does.
- Unauthenticated requests cost a TLS handshake and a cache lookup; there is no per-IP failure limit in V3-2, because 256-bit tokens cannot be guessed and a per-IP table is itself a memory target. Failures are logged with sampling (Section 9.3).

*(Amended, ADR-0028 AM-16, V3-5k: the first bullet's "waits in the kernel backlog" and the second's "no per-IP failure limit" no longer hold. The coordinator accepts first and looks at the source address. Loopback and `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` are not limited and take no slot. Any other connection is closed at once when the cap is full, when its address has `MINICLOUD_MAX_CONNS_PER_ADDRESS` connections open, or while its address is banned after `MINICLOUD_AUTH_FAILURES_BEFORE_BAN` failed authentications. The table is bounded by `MINICLOUD_LIMIT_TABLE_MAX`. Design: ADR-0028 Section 18.4.)*

## 9. Audit events

### 9.1 Which events

[Proposed]

| Event | Where |
|---|---|
| `client.created`, `client.disabled`, `token.created`, `token.revoked`, `enroll_token.created`, `enroll_token.revoked`, `node.enrolled`, `node.approved` (actor, node ID, fingerprint), `node.renewed`, `node.revoked`, `admin.bootstrap`, `worker.drained`, `worker.undrained` (V3-3b, ADR-0026 Section 7.2) | `audit_events` |
| `container.submitted` (who, job ID, image digest) | `audit_events` |
| Job submit and cancel | the existing `JOB_SUBMITTED` and cancel events in `job_events`, with `details.actor_client_id` added (no second copy) |
| Authentication failure (cause class, route, remote address) | log only, at most one line per cause per interval [Proposed; placeholder: 10 s] with a count |

### 9.2 Storage and retention

[Decided: owner OD-43 A for storage (table) and OD-44 C for retention (configurable, default keep forever); the retention design is Proposed] `audit_events(id BIGSERIAL, at TIMESTAMPTZ DEFAULT clock_timestamp(), actor_kind, actor_id, event, target, details JSONB)`. Written in the same transaction as the change it records, so an action and its audit row commit together. No code path updates a row; the only delete is the retention sweep below, and it runs only when retention is set (tested).

Retention [Proposed]:

- **Setting:** `MINICLOUD_AUDIT_RETENTION`, a Go duration (`time.ParseDuration`, for example `8760h`). Unset or `0`: keep forever, the default. A negative value, an unparsable value, or a value below the minimum [Proposed; placeholder: `24h`] refuses coordinator startup, so a typo such as `24m` cannot delete fresh records. Read and applied in both modes.
- **Sweep:** the existing lease sweeper (`internal/coordinator/sweeper.go`, `LeaseSweeper.Tick`) gains one step when retention is set: delete at most one batch per tick, `DELETE FROM audit_events WHERE id IN (SELECT id FROM audit_events WHERE at < now() - $1 ORDER BY at LIMIT $2)`, batch [Proposed; placeholder: 1000 rows]. The database clock decides age (as for leases); a bounded batch keeps each delete short. It touches only `audit_events`, after the lease work of the tick and in its own transaction, so it never holds a lock the lease sweep needs. A failure is logged by class and retried on the next tick; it does not stop the lease sweep. The in-memory repository does the same.
- **Record:** the coordinator logs the effective retention at startup and, per tick that deleted rows, the count (no row contents). The deletes are not themselves audit rows.

### 9.3 Never log secrets

[Proposed] Raw tokens (`mct_`, `mce_`, lease tokens), private keys, CSR bodies and the `Authorization` header never appear in a log line, an error message, an audit row or an HTTP response other than the one-time create reply. Token IDs (not digests) identify tokens in logs and audit rows. A log leak scan in the style of `TestSecurity_PartD_LeakScan` (`tests/integration/part_d_security_test.go`) covers the new prefixes (planned test).

## 10. Storage

[Proposed] Forward-only, one migration per slice (ADR-0010).

| Migration | Slice | Content |
|---|---|---|
| `000013` | V3-2b | `api_clients(id TEXT PK, name TEXT UNIQUE, scopes TEXT[] NOT NULL, created_at, disabled_at)`; `api_tokens(id TEXT PK, client_id FK, token_hash BYTEA UNIQUE NOT NULL, created_at, expires_at NOT NULL, revoked_at)`; `jobs.owner_client_id TEXT NULL REFERENCES api_clients(id)`; partial index `jobs(owner_client_id) WHERE state NOT IN ('SUCCEEDED','FAILED','CANCELLED')` for the open-job cap |
| `000014` | V3-2c | `enrollment_tokens(id, token_hash BYTEA UNIQUE, node_id TEXT NULL, created_by, created_at, expires_at, used_at, used_by_node, revoked_at)`; `node_credentials(serial TEXT PK, node_id TEXT FK nodes(id), fingerprint_sha256 BYTEA UNIQUE, state TEXT NOT NULL CHECK (state IN ('pending','approved')), approved_at, approved_by, not_before, not_after, issued_at, revoked_at)`, index on `node_id`. Enrollment inserts `pending`; approval sets `approved` once (no path back to `pending`); renewal inserts `approved`; rejection and revocation set `revoked_at`. The node state `mc admin node list` shows is derived: `approved` if any live credential is approved, else `pending` if any live credential is pending, else `revoked` |
| `000015` | V3-2f | `audit_events` (Section 9.2), index `(at)` (serves both `GET /v1/admin/audit` newest first and the retention delete) |

- **Why a table and not columns on `nodes`:** rotation keeps two valid certificates for one node at once (Section 4.5), which one column cannot hold. ADR-0022 Section 3.1 left the shape to V3-2 ("the column shape is Proposed and belongs to V3-2").
- **Hashing:** SHA-256 of the raw token, as lease tokens. No salt or slow hash: the input is 256 random bits, not a password.
- **Lock impact (inferred, not measured):** `CREATE TABLE` touches no existing table. `ALTER TABLE jobs ADD COLUMN ... NULL` without default is a catalog change in PostgreSQL 16 but takes an `ACCESS EXCLUSIVE` lock briefly; migrations run at coordinator startup before the listener opens (ADR-0010), so no request waits. `CREATE INDEX` (not `CONCURRENTLY`, which cannot run inside the migration transaction) blocks writes to `jobs` for the build time, which depends on table size and is not measured; it happens at startup only.
- **Lock order:** new tables are read without locks on the request path (Sections 5.3, 6.4); enrollment locks only `enrollment_tokens` and `nodes`, never `jobs` or `attempts`. `docs/schema.md`'s lock order (jobs, workers, attempts, results, job_events) gains `audit_events` last (AM-6).
- **In-memory repository:** same behaviour behind the same interface, as for every earlier table; the conformance suites run on both.

## 11. Testing plan

[Proposed] Every row is a planned test with a positive control in the same test (the same request with a valid credential succeeds), so a test cannot pass because the server is down.

| Vector | Expected | Positive control | Target |
|---|---|---|---|
| no client certificate on a worker route | 401 | same request with an enrolled certificate: 200 | `make gate` (httptest TLS) |
| certificate from another CA | handshake fails | MiniCloud-CA certificate | `make gate` |
| expired certificate | handshake fails | valid one | `make gate` |
| revoked certificate | 401, no handler runs | before revoke: 200 | `make test-db` |
| worker A's certificate with worker B's ID or node B's ID | 403 | own IDs | `make test-db` |
| no token, malformed, unknown, expired, revoked token, disabled client | 401 with one fixed body | valid token | `make gate` |
| missing scope (submit, cancel, cluster read, admin, container) | 403 | token with the scope | `make gate` |
| cross-owner get, attempts and cancel | 404 indistinguishable from a missing job (status, body, headers) | owner: 200 | `make test-db` (both repositories) |
| replayed enrollment token, also two concurrent uses | second use 401; exactly one certificate issued | first use: 200 | `make test-db` |
| unbound enrollment token for an enrolled UUID | 409 | bound token: 200 | `make test-db` |
| pending node registers a worker, polls, heartbeats, sends telemetry or renews | 403 `NODE_PENDING_APPROVAL`, no handler runs, no row written; `GET /v1/enroll/status` answers `pending` | same node after approval: 200 | `make test-db` |
| approval enables the node | after `POST /v1/admin/nodes/{node_id}/approve` with the right fingerprint, register and poll succeed on the next request; one `node.approved` audit row | before approval: 403 | `make test-db` |
| approval with a fingerprint that is not the pending credential's, or of a node with nothing pending | 409 `NODE_NOT_PENDING`, nothing approved | right fingerprint: 200 | `make test-db` |
| rejection revokes | after `mc admin node revoke` on a pending node, its certificate gets 401 on status and every route; approve then answers 409 | before rejection: status 200 `pending` | `make test-db` |
| approval by a non-admin client | 403 `FORBIDDEN`, credential stays `pending`, no audit row | admin client: 200 | `make test-db` |
| worker while pending | logs the fingerprint line exactly once, never registers or polls, starts work after approval, stops with the re-enroll error after rejection | approved node starts at once | `make test-db` |
| audit retention unset or `0` | no row deleted, however old | retention set: old rows deleted | `make test-db` (both repositories) |
| audit retention set | rows older than the retention deleted, younger rows kept, at most one batch per tick | as stated | `make test-db` (both repositories) |
| `MINICLOUD_AUDIT_RETENTION` below `24h`, negative or unparsable | startup refused | `24h` and `0` start | `make gate` |
| wrong lease token on a terminal job's running attempt (SEC-024) | 409 `STALE_ATTEMPT_REJECTED`, attempt unchanged, no event | right token: today's answer | `make test-db` |
| wrong lease token, attempt swept (SEC-025) | same answer as for a live attempt | right token | `make test-db` |
| wrong-token renew flood does not take the job row lock (SEC-027) | a concurrent valid commit is not delayed by the flood (lock observed through `pg_locks`, not timing) | no flood | `make test-security` |
| tokens and keys in logs | leak scan finds no `mct_`, `mce_`, lease token, `PRIVATE KEY` | the scanner finds a planted token | `make test-security` |
| submit over rate and over open-job cap; global cap | 429 and 503 with `Retry-After` | under the cap: 201 | `make gate` and `make test-db` |
| `off` with a non-loopback address | startup refused (OD-40 A) | loopback starts | `make gate` |
| `off` with the container setting true | startup refused | `on`: starts | `make gate` |
| container end to end and its negatives (Section 7.4) | as stated | as stated | `make test-docker` |
| redirect from the coordinator | client refuses, token not sent | no redirect | `make gate` |
| `mc` with a group-readable token file | refuses | `0600` file | `make gate` |

[Proposed] Tests added to `make test-security` also go into its test list file (the false-green guard in the Makefile compares the list with `go test -list`). Each new guard gets a mutation proof in its slice (`AGENTS.md` section 6).

## 12. Compatibility and rollout

[Proposed]

- **`/v1`:** additive. New routes (`/v1/enroll`, `/v1/enroll/renew`, `/v1/enroll/status`, `/v1/admin/...`), new error codes (`UNAUTHENTICATED`, `FORBIDDEN`, `RATE_LIMITED`, `QUEUE_LIMIT`, `QUEUE_FULL`, `NODE_ALREADY_ENROLLED`, `NODE_PENDING_APPROVAL`, `NODE_NOT_PENDING`), no field removed. With `off`, every response is byte-identical to today except the SEC-024 ordering change for requests with a wrong token, worker or attempt ID (Section 6.6 table, AM-1) and the OD-40 startup refusal. With `on`, 401/403/404/429 for requests that lack a credential, scope or ownership: that is the purpose, and `on` is opt-in.
- **Existing local setups:** unchanged while `off`. Moving to `on`: `coordinator ca init`, `coordinator ca issue-server`, `coordinator admin bootstrap`, enroll each worker and approve its node, give `mc` a token and the CA. A runbook in `docs/configuration.md` (AM-5).
- **Tests and `make` targets:** the default `off` keeps `make gate`, `make test-db`, `make test-security`, `make demo` and `make bench` as they are. New tests build TLS with `httptest.NewUnstartedServer` plus `StartTLS`, and certificates generated in memory by a test helper (no key file in the repository).
- **Old workers against an `on` coordinator:** they speak plain HTTP and fail; intended. Old and new worker coexistence is V3-3.
- **Default:** `off` stays the default throughout V3-2. Whether the default changes, and whether `off` survives V3, is for a later decision once V3-4 exists.

## 13. Slicing

[Proposed] Each slice is one build plus audit (`AGENTS.md` section 7). Each is inert with `off`, so the gate stays green at every merge.

| Slice | Content | Builder | Auditor |
|---|---|---|---|
| V3-2a | `MINICLOUD_AUTH_MODE`; TLS listener and client `tls.Config` from files; `coordinator ca init` and `ca issue-server`; key-file permission checks; redirect refusal; OD-40 startup refusal; test certificate helper | Claude Code | Gemini |
| V3-2b | migration `000013`; clients, tokens, scopes; `authMiddleware` (token part); `coordinator admin bootstrap`; admin client and token routes; `mc admin` and `mc` token sending; job ownership and SEC-069 part 2 | Claude Code | Gemini |
| V3-2c | migration `000014`; enrollment tokens, `POST /v1/enroll`, renewal; pending state, `GET /v1/enroll/status`, `POST /v1/admin/nodes/{node_id}/approve`, `mc admin node list`, `approve` and `revoke`; worker status loop while pending (OD-39 D, Section 6.2); node credential cache and per-request check; worker enrollment command and mTLS client; Section 6.5 bindings; node routes under `on` (SEC-070, SEC-068) | Claude Code | Gemini |
| V3-2d | lease-token-first order in `CommitAttempt`, `RenewLease`, `DeclineAttempt`, both repositories (SEC-024, SEC-025, SEC-027); AM-1 | Claude Code | Gemini |
| V3-2e | rate, open-job and connection limits (Section 8) with measured defaults | Gemini | Claude Code |
| V3-2f | migration `000015`; audit events and `job_events` actor; `MINICLOUD_AUDIT_RETENTION` and the retention step in the lease sweeper (OD-44 C, Section 9.2); sampled auth-failure logging; log leak scan | Claude Code | Gemini |
| V3-2g | container wiring (Section 7.4): settings, scope, decline restriction, guard replacement, end-to-end and real SIGKILL tests under `make test-docker` | Claude Code | Gemini |
| V3-2h | test-plan rows, findings register updates, `docs/protocol.md`, `docs/configuration.md`, gate evidence (docs only) | Gemini | orchestrator review |

Order: a, then b and d in either order, then c, then e and f, then g, then h. V3-2d does not depend on authentication and may go first.

## 14. Consequences

- Positive: SEC-004 and the eight items of Section 3.4 have a closing design; container jobs gain a safe way on; no new dependency.
- Negative: two credential kinds (tokens and certificates) and a CA to look after; every new node takes two owner steps (token, then approval, OD-39 D); a stolen CA key (A4) is a full compromise of worker identity; `off` mode keeps SEC-004 for local development by design.
- The middleware is the single enforcement point; a route registered without it would be open. V3-2b adds a test that walks every registered route under `on` without a credential and expects 401 except health (planned test).

## 15. Proposed amendments (not applied here)

| ID | Target | Change | Slice |
|---|---|---|---|
| AM-1 | ADR-0014 Section 1 renew contract and commit order; CHANGELOG "Behaviour change"; the tests listed in Section 6.6 | token and worker check before job lock and terminality (Section 6.6, step 1 scoped to the job). Every changed answer of the Section 6.6 table goes in the entry: wrong token on a terminal job or a `LOST` attempt (`ErrJobAlreadyTerminal` or `ErrLeaseExpired` -> `ErrStaleAttempt`); unknown or foreign attempt ID on a terminal job (`ErrJobAlreadyTerminal` -> `ErrStaleAttempt`); right token and wrong `worker_id` on a terminal, `LOST`, superseded or closed attempt (-> `WorkerMismatchError` 403). A valid request gets today's answer in every state | V3-2d |
| AM-2 | `AGENTS.md` section 2 | the SEC-004 accepted gap applies only to `off` mode on loopback | V3-2h |
| AM-3 | ADR-0022 Section 4.4 | with `on`, node routes are served to authenticated nodes regardless of address; the loopback rule applies to `off` only | V3-2c |
| AM-4 | ADR-0024 Sections 4.4 and 13.1 item 6; `tests/review/container_disabled_guard_test.go` | container enabled only under Section 7.4; decline restricted; guard test replaced | V3-2g |
| AM-5 | `docs/configuration.md` | the settings of Sections 4.2, 7.4 and 9.2 (`MINICLOUD_AUDIT_RETENTION`) and the `on` runbook, including node approval (includes ADR-0024 AM-5) | V3-2a to V3-2g |
| AM-6 | `docs/schema.md`, `docs/protocol.md` | new tables, columns, lock order, routes and error codes | V3-2b, V3-2c, V3-2f, V3-2h |
| AM-7 | `docs/security/test-plan.md` section 3.2 | rows of Section 11. Orchestrator decision (fix round 1), accepted with this ADR, taking the audit's wording: "TLS Certificate Revocation": an expired or foreign certificate fails at the TLS handshake; a revoked certificate gets 401 in the middleware before any handler runs (Section 4.1). "Client API Authorization": a missing scope gets 403 `FORBIDDEN`; a cross-owner read or cancel gets 404 `JOB_NOT_FOUND`, identical to a missing job (Decided: owner OD-46 A); also the Section 11 rows for pending nodes and approval (OD-39 D); "tenant" becomes "client" in both columns. The test plan is not edited by this ADR | V3-2h |
| AM-8 | `docs/security/findings.md` | SEC-004, SEC-024, SEC-025, SEC-027, SEC-047, SEC-063, SEC-068, SEC-069, SEC-070 status with test evidence | V3-2h |
| AM-9 | `docs/security/threat-model.md` | trust boundaries with `on`; the Section 3.6 threats | V3-2h |
| AM-10 | CHANGELOG "Behaviour change" | OD-40 A: `off` with a non-loopback address is refused at startup (today it starts with node routes off) | V3-2a |

## 16. Owner questions

Numbers OD-37 to OD-46 (OD-36 was the last used on `origin/main` at `9b07890`). All answered by the owner on 2026-12-14; the options are kept as they were asked. A recommendation the owner did not take is marked "(not taken)".

### OD-37: How API clients authenticate

**Decided (owner, 2026-12-14): A.**

- **A. Bearer tokens.** `mc` sends `Authorization: Bearer mct_...`; example: `MINICLOUD_TOKEN_FILE=~/.config/minicloud/token mc submit echo ...`. Consequence: simple to create, revoke and use from any language; a stolen token works from anywhere until revoked or expired.
- **B. Client certificates (mTLS) for clients too.** Example: `mc --cert me.crt --key me.key submit ...`, issued by `coordinator ca issue-client alice`. Consequence: the key cannot be replayed from a log line; every client needs certificate handling, which is heavy for scripts and a future SDK.
- **C. Both, client's choice.** Consequence: two client paths to build and test.

Recommendation: **A**. It is what the roadmap names ("API token authentication"), it keeps the client side trivial, and the ownership and scope model is the same either way.

### OD-38: Who issues certificates

**Decided (owner, 2026-12-14): C.**

- **A. MiniCloud CA for everything.** `coordinator ca init` makes the CA; it signs the server and all node certificates. Consequence: one command sets everything up; the CA key is one more secret on the coordinator machine.
- **B. Owner-provided certificates only.** The owner runs their own CA (for example `openssl` or `step-ca`) and gives the coordinator server and node certificates. Consequence: no CA key in MiniCloud; enrollment cannot sign CSRs, so OD-39 A is impossible and every node needs a hand-made certificate.
- **C. MiniCloud CA for nodes, server certificate from either.** Example: node certificates from `coordinator ca`, server certificate from the owner's own CA if they want a name their browser trusts. Consequence: enrollment works; a little more configuration surface.

Recommendation: **C**. It keeps automated enrollment and lets the owner use another server certificate without code changes.

### OD-39: How a worker enrolls the first time

**Decided (owner, 2026-12-14): D.**

- **A. One-time enrollment token.** Admin runs `mc admin enroll-token create --expires 1h`, copies it to the machine, `worker enroll --token-file t`. Consequence: one step, no waiting; whoever holds the token within its hour can enroll a node.
- **B. Owner approval.** The worker sends a CSR, it waits as pending; the admin compares the shown fingerprint and runs `mc admin node approve <uuid>`. Consequence: a human checks every node; enrollment blocks until then, and the fingerprint comparison is only as good as the owner's attention.
- **C. Pre-shared certificate.** The admin runs `coordinator ca issue-node <uuid>` and copies key and certificate to the machine. Consequence: no enrollment endpoint at all; the private key travels between machines.
- **D. A plus B.** Token enrolls, but the node stays inactive until approved. Consequence: safest; two steps for every node. Designed in Section 6.2 items 6 to 9.

Recommendation (not taken): **A**. For a solo owner the token is created and used by the same person minutes apart; the key never leaves the node; the endpoint is single-use and audited.

### OD-40: Does plain-HTTP, unauthenticated local mode stay

**Decided (owner, 2026-12-14): A.**

- **A. `off` stays, loopback only.** `MINICLOUD_AUTH_MODE=off` with `MINICLOUD_HTTP_ADDR=0.0.0.0:8080` refuses to start. Consequence: development and every current test keep working; the only unauthenticated setup is the one SEC-004 already accepts; anyone who today binds a non-loopback address without auth must switch to `on`.
- **B. `off` stays, any address.** As today. Consequence: no behaviour change; a remote, unauthenticated coordinator stays one setting away.
- **C. No `off` mode.** TLS and authentication always, even on loopback; tests use generated certificates. Consequence: strongest; every test, `make demo` and `mcbench` need credentials; large migration of the suite.

Recommendation: **A**. It removes the dangerous combination without breaking development.

### OD-41: Who may run container jobs after V3-2

**Decided (owner, 2026-12-14): B.**

- **A. Admin clients only.** Example: only the bootstrap admin token can submit `task_type: container`. Consequence: narrowest; scripts need an admin token, which can also revoke and enroll.
- **B. Any client explicitly granted `container:submit`.** Example: `mc admin client create ci --scopes jobs:submit,jobs:read,container:submit`. Consequence: least privilege per client; the grant is an audited admin action.
- **C. Any authenticated client with `jobs:submit`.** Consequence: simplest; every token holder can run containers on the owner's machines.

Recommendation: **B**. Containers are designed for hostile workloads (ADR-0024 Section 3.1), but they still cost the owner's hardware; an explicit grant matches OD-30's caution without tying it to admin power.

### OD-42: Default token expiry

**Decided (owner, 2026-12-14): A.**

- **A. 90 days, maximum 1 year.** Example: `mc admin token create --client ci` expires in 90 days; `--expires 8760h` is the longest. Consequence: a forgotten token dies on its own; scripts need a renewal every quarter.
- **B. No expiry unless asked.** Consequence: no surprise breakage; a leaked old token works until someone revokes it.
- **C. 30 days.** Consequence: shorter exposure; more frequent rotation.
- **D. Expiry required at creation, no default.** Consequence: every creator decides consciously; one more flag every time.

Recommendation: **A**.

### OD-43: Where audit events are stored

**Decided (owner, 2026-12-14): A.**

- **A. A database table `audit_events`.** Example: `mc admin audit --since 24h` reads it through `GET /v1/admin/audit`. Consequence: queryable, survives log rotation, committed with the change it records; one more table to keep.
- **B. Structured log only.** Example: `slog` lines with `audit=true`. Consequence: nothing new in the database; lost on log rotation; not transactional with the change.
- **C. Both.** Consequence: two writes per event; useful only if logs are shipped somewhere.

Recommendation: **A**, with authentication failures in the log only (Section 9.1) so a flood cannot fill the table.

### OD-44: How long audit events are kept

**Decided (owner, 2026-12-14): C.**

- **A. Kept until the owner deletes them by hand.** Consequence: the table holds only low-volume admin and security events (job submit and cancel go to `job_events`), so growth is small; no deletion code.
- **B. Fixed retention, for example 365 days, deleted by the sweeper.** Consequence: bounded size; one more background job and a test.
- **C. Configurable retention, default keep.** Consequence: flexible; one more setting. Designed in Section 9.2.

Recommendation (not taken): **A** for V3-2; revisit in V3-5 hardening if volume is shown to matter.

### OD-45: What a credential belongs to

**Decided (owner, 2026-12-14): A.**

- **A. One credential per node.** Example: a machine enrolls once; its two worker processes share the node certificate and register `w1` and `w2` under it. Consequence: matches ADR-0022 identity and leaves OD-20 (workers per node) open for V3-3; one worker on a node can act for another worker on the same node.
- **B. One credential per worker process.** Example: `w1` and `w2` each enroll. Consequence: finer revocation; more enrollments; the node binding becomes a field of each worker certificate and constrains OD-20.

Recommendation: **A**. Workers on one machine share one OS trust domain anyway (same account in V1, `mcworker` for containers).

### OD-46: How a cross-owner read or cancel is answered

**Decided (owner, 2026-12-14): A.**

- **A. 404 `JOB_NOT_FOUND`, identical to a missing job.** Consequence: a client cannot learn whether another client's job ID exists; `docs/security/test-plan.md` section 3.2 says 403 and is amended by slice V3-2h (AM-7).
- **B. 403 `FORBIDDEN`.** Consequence: clearer error for a confused user; confirms the job exists. Matches the current test-plan row.

Recommendation: **A**. Job IDs appear in logs and scripts, and existence is information a narrow token should not get.

## 17. What this ADR could not decide

- The limit numbers of Section 8 and the cache interval of Section 5.3 need a measured run (slice V3-2e); every value here is a placeholder.
- The cost of TLS handshakes and per-request cache lookups on worker poll latency is not measured; V3-2a should run the existing `mcbench` scenarios with `on` and `off` and report both.
- Whether `off` mode survives into V3-4 and later (Section 12).

## 18. Built and measured (V3-2a to V3-2g, recorded in V3-2h and V3-2-DOCS-ADDENDUM)

This section records what slices V3-2a to V3-2g actually built and measured against this ADR. No owner answer in Section 16 is changed.

- **`on` was loopback-only between V3-2a and V3-2c** `[Decided: orchestrator V3-2a]` (`reports/claude/V3-2a.md` D1, Q2): `validateAuthMode` initially restricted `MINICLOUD_AUTH_MODE=on` to literal loopback IPs while token and node-certificate checks were not yet implemented, so no mode exposed an unauthenticated listener beyond loopback. V3-2c removed that interim `on` restriction once every route required a credential (`reports/claude/V3-2c.md`); `off` remains loopback-only (`OD-40 A`).
- **CA key required with `on` in every setup** `[Decided: orchestrator V3-2a-audit]` (`reports/claude/V3-2a.md` D7, Q1; `reports/gemini/V3-2a-audit.md` item 6): `validateAuthMode` and `pki.ServerTLSConfig` require and validate `MINICLOUD_CA_KEY_FILE` whenever `on` is enabled, even if the server certificate comes from an owner-provided CA, because enrollment and renewal cannot sign CSRs without it.
- **TLS listener built in `cmd/coordinator`** `[Decided: orchestrator V3-2a]` (`reports/claude/V3-2a.md` D8, Q3; `reports/gemini/V3-2e.md` N-b): instead of `api.Server.Start` calling `ListenAndServeTLS`, `cmd/coordinator/main.go` (`serveWithLimit`) wraps `net.Listen` with `LimitListener` and `tls.NewListener`, then calls `api.Server.Serve`.
- **Redirects refused in the transport** `[Decided: orchestrator V3-2a]` (`reports/claude/V3-2a.md` D4, Q3): `pki.ClientTransport` wraps requests in a `noRedirect` round tripper (rather than per-client `CheckRedirect` callbacks) for `mc`, `mcbench`, and `worker`; any 3xx with `Location` on an `https://` URL returns an error without echoing the `Location` value.
- **Token file read before `MINICLOUD_TOKEN`** `[Decided: orchestrator V3-2b]` (`reports/claude/V3-2b.md` deviation 3; `internal/pki/token.go`): `pki.APIToken` checks `MINICLOUD_TOKEN_FILE` first (mode `0600`/`0400`, owner UID), then `MINICLOUD_TOKEN`, then `$XDG_CONFIG_HOME/minicloud/token` (for `https://` only). An explicitly set token with a non-`https` URL is refused at startup.
- **No credential cache; measured cost +0.25–0.46 ms** `[Measured: V3-2e]` (`reports/claude/V3-2b.md` deviation 1; `reports/claude/V3-2c.md` deviation 1; `reports/gemini/V3-2e.md`): neither API bearer tokens nor node certificates use an in-process cache. Each request performs one indexed PostgreSQL read, making revocation and client disable immediate across any coordinator. Measured on `minicloud_gemini_test` via `mcbench -scenario s2` (`on` vs `off`, 300 samples after 20 warm-up): `s2_submit` p50 `+0.255 ms` (`1.159 ms` -> `1.414 ms`), `s2_poll_idle` p50 `+0.457 ms` (`0.939 ms` -> `1.396 ms`), `s2_poll_claim` p50 `+0.041 ms` (`3.562 ms` -> `3.603 ms`). Because the per-request cost is small, no cache was added.
- **`on` refuses the memory driver** `[Decided: orchestrator V3-2b]` (`reports/claude/V3-2b.md` deviation 7; `reports/claude/V3-2c.md` F-V3-2b-audit-1): `MINICLOUD_AUTH_MODE=on` with `MINICLOUD_STORAGE_DRIVER=memory` is refused at startup in `internal/config` (`validateAuthMode`), because `admin bootstrap` and credential storage require PostgreSQL.
- **Per-credential approval and approve-by-fingerprint** `[Decided: owner OD-39 D]` `[Decided: orchestrator V3-2-ACCEPT]` (`reports/claude/V3-2-ACCEPT.md`; `reports/claude/V3-2c.md`): `node_credentials.state` (`pending` or `approved`) is stored per credential, and `POST /v1/admin/nodes/{node_id}/approve` requires `fingerprint_sha256` matching the pending credential (returning 409 `NODE_NOT_PENDING` otherwise), preventing check-then-act approval races.
- **Unknown attempt on a terminal job returns `ErrStaleAttempt`** `[Decided: orchestrator V3-2-ADR-audit]` (`reports/claude/V3-2-ADR.md` F-V3-2-ADR-audit-1; `reports/claude/V3-2d.md`): Section 6.6 step 2 returns `ErrStaleAttempt` (409 `STALE_ATTEMPT_REJECTED`) rather than `ErrAttemptNotFound` (404) for an unknown or foreign attempt ID on a terminal job, matching the existing non-terminal behavior and avoiding an attempt-existence oracle.
- **Extra changed tests found in V3-2d** `[Decided: orchestrator V3-2d]` (`reports/claude/V3-2d.md`): beyond the tests listed in Section 6.6 (and `RunRenewLeaseRejectedAfterLostConformance`, `decline.go` `ErrorOrder`, and `lost_and_superseded_attempt` added in V3-2-ADR fix round 1), V3-2d found and updated two additional subtests in `internal/storage/storagetest/conformance.go` (`RunCommitAttemptTerminalJobConformance`: `foreign_attempt_is_not_closed` and `unknown_attempt_records_nothing`) from `ErrJobAlreadyTerminal` to `ErrStaleAttempt`, keeping their no-write/no-diagnostic assertions intact.
- **`idx_jobs_owner_open` predicate fix** `[Decided: orchestrator V3-2b]` (`reports/claude/V3-2b.md` F-V3-2b-1): migration `000013` narrows `idx_jobs_owner_open` to `WHERE owner_client_id IS NOT NULL AND state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED')` so the PostgreSQL planner does not combine it in a `BitmapAnd` + `Sort` on dispatch queries (`TestAudit_V23h_PlannerUsesIndexWithoutHints` and `TestAudit_V23i_PlannerUsesIndexWithoutHints`).
- **Migration numbers actually used (`000013` to `000017`, `000015` unused)** `[Decided: orchestrator V3-2e, V3-2f]` (`reports/gemini/V3-2e.md` fix round 1 F4; `reports/claude/V3-2f.md` merge round 1): `000013_api_clients_tokens.sql` (V3-2b), `000014_enrollment_node_credentials.sql` (V3-2c), `000015` skipped/unused (left open after V3-2f renumbered around V3-2e; must not be reused), `000016_open_jobs_index.sql` (V3-2e, `CREATE INDEX idx_jobs_open ON jobs (id) WHERE state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED') AND id <> ''` — the `id <> ''` conjunct prevents dispatch queries from matching the index in a `BitmapAnd`, reducing a 200k-row global open-job count from `15.682 ms` `Parallel Seq Scan` to `0.064 ms` `Index Only Scan`), and `000017_audit_events.sql` (V3-2f).
- **Per-client open-job cap strict; global cap bounded by concurrent submitters** `[Decided: orchestrator V3-2e]` (`reports/gemini/V3-2e.md` fix rounds 1 & 2; `reports/claude/V3-2e-audit.md` R1): `SubmitJob` enforces both caps inside the insert transaction. Per-client counting takes `pg_advisory_xact_lock(ClientOpenJobLockID(*job.OwnerClientID))` in PostgreSQL (strict cap). Global counting runs inside the same transaction without a global advisory lock, so concurrent submitters across distinct clients can overshoot the global cap by at most the number of submits in flight.
- **Measured rate, queue, and connection defaults** `[Measured: V3-2e]` (`reports/gemini/V3-2e.md` fix round 1 F2): `DefaultRateLimitRPS = 200`, `DefaultRateLimitBurst = 400`, `DefaultClientMaxOpenJobs = 1000`, `DefaultGlobalMaxOpenJobs = 10000`, `DefaultMaxConns = 256` (derived from `mcbench -scenario s2` `on` runs: ~100 submits/s mixed-workload average, `s2_submit` median `1.705 ms` / ~586 req/s single-client loopback capacity). `Retry-After: 1` is set on `429 RATE_LIMITED`, `429 QUEUE_LIMIT`, and `503 QUEUE_FULL` (at integer `rps >= 1`, one token refills in at most 1 s).
- **`Connection: close` on unauthenticated responses** `[Decided: orchestrator V3-2e]` (`reports/gemini/V3-2e.md` fix round 1 F5; `reports/claude/V3-2f.md` merge): `HandleHealthz`, `HandleReadyz`, and `Handler.unauthenticated` set `Connection: close` so unauthenticated HTTP keep-alive callers and health probes cannot hold `LimitListener` slots.
- **Enrollment node cap with advisory lock** `[Decided: orchestrator V3-2e]` (`reports/gemini/V3-2e.md` fix round 1 F3): when `nodeMaxCount > 0`, `Enroll` takes `pg_advisory_xact_lock(enrollNodeCapLockID)` in PostgreSQL before checking existing nodes and counting `nodes`, making the cap strict under concurrent enrollments while still allowing existing nodes to re-enroll.
- **Actor in `details.actor_client_id` and audit refinements** `[Decided: orchestrator V3-2f]` (`reports/claude/V3-2f.md` decisions 1–5, merge F-V3-2f-2): `job_events` is not altered; `SubmitJob` and `CancelJob` record `details.actor_client_id` when a client actor is present in context. `admin.bootstrap` records actor `cli:coordinator admin bootstrap`, and `node.enrolled` records `enroll_token:<tokenID>`. Repeated idempotent disables/revokes write no duplicate audit row. `failureLog.flush()` flushes trailing authentication-failure counts every 10 s (`AuthFailureLogInterval`) and on `Server.Shutdown`.
- **Leak scan in `make test-db`** `[Decided: orchestrator V3-2f]` (`reports/claude/V3-2f.md` decision 6): `TestAuditLeakScan_V32FlowRealBinariesPostgres` (`tests/integration/audit_leakscan_e2e_pg_test.go`) runs under `make test-db` rather than `make test-security` because it drives real `coordinator`, `worker`, and `mc` binaries against PostgreSQL.
- **Accepted risks (V3-2)** `[Decided: orchestrator V3-2e, V3-2f]` (`reports/claude/V3-2f.md` F-V3-2f-1; `reports/gemini/V3-2f-audit.md` item 9; `reports/claude/V3-2e-audit.md` F5 & latent note):
  1. `audit_events` is append-only by application code only (no trigger or `REVOKE UPDATE, DELETE` against a DB writer; candidate for V3-5 hardening).
  2. `domain.StateRejected` is terminal in `internal/domain`, but open-job queries and partial indexes (`idx_jobs_owner_open`, `idx_jobs_open`) only exclude `SUCCEEDED`, `FAILED`, and `CANCELLED` (safe today because no production path stores `REJECTED`).
  3. Authenticated keep-alive clients can still hold `LimitListener` connection slots up to `IdleTimeout` (60 s) by design (`Connection: close` applies to unauthenticated and health responses only).
- **Container jobs behind auth (V3-2g, PR #159 `10ac846`, audit `V3-2g-audit` APPROVE)** `[Decided: orchestrator V3-2g]` (`reports/claude/V3-2g.md`; `reports/gemini/V3-2g-audit.md`):
  - **Settings:** coordinator adds `MINICLOUD_CONTAINER_IMAGES` (required, validated digest allowlist when `MINICLOUD_CONTAINER_JOBS_ENABLED=true`, ADR-0024 Section 5) alongside `MINICLOUD_CONTAINER_JOBS_ENABLED` (refused at startup unless `MINICLOUD_AUTH_MODE=on`); worker adds `MINICLOUD_WORKER_CONTAINER_ENABLED`, `MINICLOUD_WORKER_DOCKER_PATH` (default `/usr/bin/docker`), `MINICLOUD_WORKER_DOCKER_HOST` (`unix://<absolute clean socket path>`, not bare `DOCKER_HOST`), and `MINICLOUD_WORKER_CONTAINER_IMAGES` (`internal/config/config.go`).
  - **Submit limits check:** `SubmitJobAs` runs `ValidateRequirements` (`ResolveLimits`, ADR-0024 Section 4.2) at submission so container jobs missing `memory_mb` or violating `tmpfs_mb + 8 < memory_mb` are rejected with `400 INVALID_REQUEST` before storage.
  - **Worker deadline reaper and unstable ID fallback:** `Agent.startContainer` runs the 60 s (`ContainerReapInterval`) deadline reaper (`ReapExpired`) on `a.clock` with at least `domain.DefaultLeaseDuration` (`30s`). In `cmd/worker/main.go`, when `MINICLOUD_WORKER_CONTAINER_ENABLED=true` and `MINICLOUD_WORKER_ID` is unset, the container task is disabled with a warning because the `worker_<hostname>_<pid>` fallback changes on every start (untested branch, finding `F-V3-2g-audit-1`).
  - **End-to-end test and repository:** `TestDocker_E2E_ContainerJobAuthOn` (`cmd/worker/e2e_docker_test.go`) runs `api.Server` + `coordinator.Service` in-process on `storage.NewInMemoryRepository()` because the T1 wrapper passes no database URL and forbids `go build` as `mcworker`; PostgreSQL container submit and `container_unavailable` decline paths are covered under `make test-db` (`TestPostgresDecline_ContainerUnavailable`, `TestConformance_Decline_ContainerUnavailableOnlyForContainerAttempts`, `TestConformance_Audit`). Under `make test-docker` (`PASS 40 SKIP 0 FAIL 0`), `TestDocker_E2E_ContainerJobAuthOn` ran a real `cmd/worker` process through enrollment, approval, busybox digest execution (`SUCCEEDED`, `"hello-from-container\n"`), `container.submitted` audit row, negative controls (`403 FORBIDDEN` without `container:submit`, `400 UNKNOWN_TASK_TYPE` in `off`), and real `cmd/worker` `SIGKILL` followed by restart orphan reaping.
