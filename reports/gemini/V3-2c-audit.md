Task: V3-2c-audit
Branch: agent/gemini/V3-2c-audit
Work tip (last commit before this report): e11dfc7
Date: 2026-12-15

# Review V3-2c

Commit reviewed: `5a5f6bd` (`origin/agent/claude/V3-2c`, work tip `889c243`, merged with `origin/main` at `3d900a4`)
Verdict: APPROVE

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `make test-docs` | `make test-docs` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.787s` | yes |
| `make gate` | `flock ~/.minicloud-heavy.lock make gate` | `GATE_EXIT=0`, `PASS 992 SKIP 247 FAIL 0`, `DB COVERAGE OK: 783 database skips, each in exactly one target` | yes |
| `make test-db` | `flock ~/.minicloud-heavy.lock make test-db` | `DB_EXIT=0`, `ok internal/storage/postgres 301.087s`, `ok internal/coordinator 7.708s`, `ok tests/integration 26.391s`, `ok tests/review 1.838s` | yes |
| `make test-security` | `flock ~/.minicloud-heavy.lock make test-security` | `SEC_EXIT=0`, `ok tests/faultinject 153.898s`, `ok tests/abuse 50.390s` | yes |
| `make demo` | `flock ~/.minicloud-heavy.lock make demo` | `DEMO_EXIT=0`, `>> Demo cleanup completed.` | yes |
| `make test-docker` | `make test-docker` (no flock) | `DOCKER_EXIT=0`, `PASS 39 SKIP 0 FAIL 0` | yes |
| PG enrollment token concurrency | `flock ~/.minicloud-heavy.lock go test -v -race -count=20 -run 'TestConformance_Enroll/ConcurrentUseOfOneTokenEnrollsOnce' ./internal/storage/postgres/` | `20/20 PASS`, `ok github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres 7.064s` | yes |
| E2E real binaries + PG | `flock ~/.minicloud-heavy.lock go test -v -race -count=1 -run 'TestEnrollE2E_RealBinariesPostgres' ./tests/integration/` | `--- PASS: TestEnrollE2E_RealBinariesPostgres (3.98s)` | yes |
| `gofmt` and `go vet` | `gofmt -l . && go vet ./...` | no unformatted files, `VET-OK` | yes |

## Audit checklist verification (items 1-10)

1. **Enrollment tokens** (executed, confirmed by code reading):
   - Single use under real concurrency on PostgreSQL: `internal/storage/postgres/enroll.go:91-93` uses one conditional `UPDATE enrollment_tokens SET used_at = now(), used_by_node = $2 WHERE token_hash = $1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now() AND (node_id IS NULL OR node_id = $2) RETURNING node_id`. `TestConformance_Enroll/ConcurrentUseOfOneTokenEnrollsOnce` passed 20/20 runs with `-race` against PostgreSQL.
   - Hashed at rest: `storage.NewEnrollToken()` (`internal/storage/enroll.go:139-146`) hashes with SHA-256 (`HashAPIToken`); `TestEnroll_TokenHashedAtRest` scans PostgreSQL columns for the raw token.
   - 24 h cap & expiry: `MaxEnrollTokenExpiry = 24 * time.Hour` (`internal/storage/enroll.go:26`), enforced by `CheckEnrollExpiry` and `HandleCreateEnrollToken` (`internal/api/enroll.go:224`).
   - Never logged: `TestEnroll_TokenNeverLogged` (`internal/api/enroll_test.go:595-635`) scans logs with a planted-token positive control; `TestEnrollE2E_RealBinariesPostgres` scans both `coordinator` and `worker` process logs.

2. **CSR (ADR-0025 Section 6.2)** (executed, confirmed by code reading):
   - `pki.IssueNode` (`internal/pki/node.go:75-111`) enforces one `CERTIFICATE REQUEST` PEM block, `csr.CheckSignature()`, and ECDSA P-256 only (`*ecdsa.PublicKey` with `elliptic.P256()`).
   - Subject (`CommonName: nodeID`), single URI SAN (`minicloud:node:<nodeID>`), `KeyUsageDigitalSignature`, `ExtKeyUsageClientAuth` only, 128-bit random serial, and 90-day lifetime are set solely by the coordinator. Verified by `TestIssueNode_CSRChecks` (`internal/pki/node_test.go:38-114`) with tampered signatures, RSA, P-384, and CSRs requesting another node's CN/org/DNS/IP/email/URI SANs.

3. **Pending and approval (OD-39 D)** (executed, confirmed by code reading):
   - `authMiddleware` (`internal/api/auth.go:58-61`) restricts `NodeState != approved` to routes with `pendingOK: true` (`GET /v1/enroll/status` only); all other routes (worker, node, renewal, client, unknown) return 403 `NODE_PENDING_APPROVAL` (`TestEnroll_PendingNodeOnlyStatus`).
   - `POST /v1/admin/nodes/{node_id}/approve` requires `admin` scope and matches `fingerprint_sha256` against the pending credential, returning 409 `NODE_NOT_PENDING` on mismatch (`TestEnroll_ApproveRules`).
   - Per-credential state: `RenewNodeCredential` inserts `approved`; re-enrollment with a bound token via `Enroll` inserts `pending` (`TestEnroll_RenewKeepsApprovalReKeyNeedsApproval`).
   - Rejection (`RevokeNode` on pending) sets `revoked_at`, returning 401 on the next request; `worker.waitApproved` returns `ErrNodeRejected` and stops the worker (`TestWorker_RejectedStops`).

4. **Identity (SEC-070)** (executed, confirmed by code reading):
   - Node A's certificate cannot act as node B on any route: `callerIsNode` checks `HandleRegisterWorker` (`node_id` body field), `HandleRegisterNode`, and `HandleNodeTelemetry`; `workerBound` checks `HandleWorkerHeartbeat`, `HandlePollWork`, `HandleReportResult`, `HandleRenewLease`, and `HandleDecline`; `bindMu` serializes worker binding on `HandleRegisterWorker` (`internal/api/handlers.go:506-520`). Verified by `TestMTLS_CrossNodeBinding`.
   - Token-only callers on node routes and cert-only callers on client/admin routes both get 403 `FORBIDDEN` (`TestMTLS_Vectors`, `TestAuth_EveryRouteNeedsACredential` across all 31 routes).
   - Revoked certificate gets 401 on the next request (`AuthenticateNodeCert` queries PostgreSQL per request with no cache; `TestEnroll_RevokeAndRejection`, `TestEnrollE2E_RealBinariesPostgres`).

5. **Renewal and crash-between-writes gap** (executed, confirmed by code reading):
   - `renewAt` (`internal/worker/enroll.go:160-162`) triggers at `NotBefore + (NotAfter - NotBefore) * 2 / 3`; `HandleEnrollRenew` stores the new credential as `approved` (`TestWorker_RenewsAtTwoThirds`).
   - **Crash between writing key and cert (`internal/worker/enroll.go:235-240`)**: `renewNodeCert` writes `keyFile` (`node.key`, mode `0600`) first and `certFile` (`node.crt`, mode `0644`) second. If the worker crashes between these two writes, `node.key` on disk holds the **new** private key (the old key is overwritten and lost), while `node.crt` still holds the **old** certificate (the new certificate is lost from memory, even though PostgreSQL already committed the new `node_credentials` row). On restart, `Agent.setupTLS()` calls `pki.LoadNodeCert(certFile, keyFile)`, where `tls.X509KeyPair` fails because the old certificate's public key does not match the new private key, and the worker refuses to start. The worker **cannot** recover without re-enrollment (`mc admin enroll-token create --node <uuid>`, `worker enroll --token-file ... --force`, and a fresh `mc admin node approve`).

6. **Address binding, memory driver refusal, bootstrap name** (executed, confirmed by code reading):
   - `MINICLOUD_AUTH_MODE=on` accepts any address (`0.0.0.0` tested in `TestConfig_AuthMode_Address` and `TestEnrollE2E_RealBinariesPostgres`); `off` refuses non-loopback (`TestConfig_AuthMode_Address`); `on` with `memory` or empty driver is refused in `validateAuthMode` (`TestConfig_AuthMode_OnNeedsPostgres`); `coordinator admin bootstrap --name` validates with `api.ValidIdentifier` (`TestAdminBootstrap_NameRule`).

7. **Worker TLS transport isolation** (executed, confirmed by code reading):
   - `Agent.setupTLS()` (`internal/worker/enroll.go:74-106`) configures `a.httpClient.Transport` via `pki.NodeClientTransportFunc` without modifying `http.DefaultTransport` (`TestWorker_TLSTransport`).

8. **Migration 000014** (executed, confirmed by code reading):
   - `internal/storage/postgres/migrations/000014_enrollment_node_credentials.sql` is forward-only, creates `enrollment_tokens` and `node_credentials` plus `idx_node_credentials_node`. Takes only brief `SHARE ROW EXCLUSIVE` locks on `api_clients` and `nodes` for foreign keys at coordinator startup before the listener opens; no existing table is rewritten or scanned (`TestMigration000014_UpgradeAddsEnrollmentAndCredentials`).

9. **End-to-end test (`tests/integration/enroll_e2e_pg_test.go`)** (executed, confirmed by code reading):
   - `TestEnrollE2E_RealBinariesPostgres` passed in 3.98s. It exercises real `coordinator`, `worker`, and `mc` binaries against PostgreSQL: `ca init`, `ca issue-server`, `admin bootstrap`, coordinator `on` on `0.0.0.0`, `enroll-token create`, `worker enroll` (`0600` key), pending worker logging fingerprint once without registering, `mc admin node list`, `mc admin node approve --fingerprint --yes`, worker registration bound to node, `mc submit` + `mc get` echo job `SUCCEEDED`, `mc admin node revoke` -> 401 on next mTLS call, and scanning both process logs for tokens/keys.
   - Scope note: `TestEnrollE2E_RealBinariesPostgres` does not exercise 2/3-lifetime renewal or node telemetry in E2E; both are covered by `TestWorker_RenewsAtTwoThirds`, `TestEnroll_RenewKeepsApprovalReKeyNeedsApproval`, and `TestMTLS_CrossNodeBinding`.

10. **Mutation proofs re-run (5 of Claude's 25, in throwaway worktree `~/mc-mut-gemini`, cleaned up afterwards)** (executed):
    - **Token single use (PG, M3)**: removed `AND used_at IS NULL` in `internal/storage/postgres/enroll.go` -> `TestConformance_Enroll/ConcurrentUseOfOneTokenEnrollsOnce` KILLED (`EXIT=1`, `successes 8, other errors [], credentials 8; want exactly one`).
    - **CSR subject override**: changed `Subject: pkix.Name{CommonName: nodeID}` to `Subject: csr.Subject` in `internal/pki/node.go` -> `TestIssueNode_CSRChecks` KILLED (`EXIT=1`, `issued certificate took identity from the CSR`).
    - **Pending gate (M6)**: disabled `NODE_PENDING_APPROVAL` check in `internal/api/auth.go` -> `TestEnroll_PendingNodeOnlyStatus` KILLED (`EXIT=1`, pending node reached worker/node routes).
    - **Cross-node identity (M10)**: disabled `callerIsNode` in `HandleNodeTelemetry` (`internal/api/nodes.go`) -> `TestMTLS_CrossNodeBinding` KILLED (`EXIT=1`, `A: telemetry for B: 200`).
    - **Fingerprint mismatch (M12)**: removed `bytes.Equal(c.Fingerprint, fingerprint)` in `internal/storage/inmemory_enroll.go` -> `TestEnroll_ApproveRules` KILLED (`EXIT=1`, `wrong fingerprint: 200`).

## Findings

- **F-V3-2c-audit-1 (minor, confirmed by code reading)**: In `internal/worker/enroll.go:235-240` (`renewNodeCert`), the renewed key (`node.key`) and certificate (`node.crt`) are written as two separate files. A crash between those writes leaves `node.key` (new) mismatched with `node.crt` (old), causing `pki.LoadNodeCert` to fail on restart so the worker refuses to start and cannot recover without re-enrollment (`worker enroll --force` with a bound token and fresh admin approval). Noted for the orchestrator's planned fix round.

## Attacks attempted that did NOT find issues

- Concurrent single-use enrollment token race (20x `-race` against PostgreSQL).
- CSR subject/SAN/usage spoofing, tampered signature, RSA/P-384 keys.
- Pending node access to all worker, node, renewal, client, and unknown routes.
- Cross-node impersonation across worker register/heartbeat/poll, node register/telemetry, and attempt result/renew/decline.
- Approval by non-admin token, node certificate, or mismatched fingerprint.
- Token/key leakage in coordinator, worker, and API logs.

## Tests added

- None (all required properties are covered by V3-2c's existing tests, verified by 20x concurrency run, E2E run, and 5 mutation proofs).
