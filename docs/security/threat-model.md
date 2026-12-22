# MiniCloud Threat Model

## 1. Overview and Trust Boundaries

MiniCloud is a distributed job execution system. This threat model evaluates the system's security posture, assets, threat vectors, trust boundaries, and existing mitigations across V1, V2, and V3.

### Trust Boundary Architecture

```
[ Untrusted Clients / Operators ]
            │ HTTP (Plaintext / Localhost in V1)
            ▼
┌────────────────────────────────────────────────────────┐
│ HTTP API & Coordinator Boundary (internal/api)         │
│  - Max body size: 1 MiB                                │
│  - Unauthenticated in V1 (Accepted Risk)               │
└──────────────────────────────────┬─────────────────────┘
                                   │
      ┌────────────────────────────┼────────────────────────────┐
      ▼                            ▼                            ▼
┌──────────────────┐     ┌──────────────────┐     ┌──────────────────┐
│ State Machine    │     │ Scheduler        │     │ Storage Layer    │
│ (internal/domain)│     │ (Round-Robin V1) │     │ (Postgres/InMem) │
└──────────────────┘     └──────────────────┘     └──────────────────┘
                                   ▲
                                   │ HTTP Polling (Localhost in V1)
┌──────────────────────────────────┴─────────────────────┐
│ Worker Boundary (internal/worker)                      │
│  - Task Executor (Allowlist-only in V1)                │
└────────────────────────────────────────────────────────┘
```

## 2. Component Threat Matrix

| Component | Assets | Trust Boundary | Threats | Existing Mitigations & Citations | Status |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **CLI (`cmd/mc`)** | Operator commands, job submission params | Host user shell to Coordinator HTTP API | Parameter tampering, accidental exposure of arguments in shell history, unauthenticated job cancel/submission. | Payload bounds enforced by client CLI before submission; client binds to local endpoint. | inferred from code review (unconfirmed) |
| **HTTP API (`internal/api`)** | Coordinator availability, HTTP request handling, response data | Public/Local Network to Coordinator HTTP server | **Oversized request body (DoS)**: Attacker sends giant JSON to exhaust memory. | `maxBytesMiddleware(MaxRequestSizeBytes)` (`internal/api/server.go:36`, `internal/api/handlers.go:303`). Payload limit tested in `TestExecutor_PayloadSizeLimit` (`internal/executor/executor_test.go:96`) and `TestPostgresRepository_Security_PayloadAndOutputBoundaryLimits` (`internal/storage/postgres/security_test.go:104`). HTTP-level 1 MiB cutoff test is designed-not-executed. | designed-not-executed |
| | | | **Slowloris / Idle connection exhaustion**: Slow header write exhausts file descriptors. | `ReadTimeout: 5s`, `WriteTimeout: 10s`, `IdleTimeout: 60s`, `ReadHeaderTimeout: 2s` (`internal/api/server.go:15,42`). Tested in `TestAPI_Slowloris_ReadHeaderTimeout` (`internal/api/api_test.go`). | covered by a named test |
| | | | **Unauthenticated API Access**: Anyone reaching port 8080 can submit/cancel jobs (SEC-004). | Coordinator binds to `127.0.0.1:8080` by default (`internal/config/config.go` func `LoadCoordinatorConfig`). | accepted risk |
| | | | **Internal Error / Schema Leakage**: Unmapped errors return raw driver strings in HTTP responses (SEC-007). | `mapDomainErrorToHTTP` maps unmapped errors to HTTP 500 `INTERNAL_ERROR` with opaque message; sanitized server logging; fixed malformed JSON response. Tested in `TestAPI_UnmappedError_SimulatedDriverError_SanitizedInternalError500`, `TestAPI_OutageMapping_503RetryAfterOpaqueBody`, and `TestAPI_SubmitJob_MalformedJSON_FixedMessage` (`internal/api/api_test.go`). | covered by a named test |
| | | | **Invalid Numeric Parameters in Job Submission**: Negative or out-of-bounds `max_attempts` or `timeout_seconds` accepted or mapped to 500 (SEC-014). | Explicit boundary validation (1..20 and 1..86400) at API and coordinator returning 400; PostgreSQL check constraints mapped to `domain.ErrInvalidRequest`. Tested in `TestAPI_SubmitJob_BoundaryValues`, `TestAPI_PostgresCheckConstraint_MapsToClientErrorNever500` (`internal/api/api_test.go`), `TestPostgresRepository_Security_CheckConstraints_NumericBounds` (`internal/storage/postgres/security_test.go:809-883`). | covered by a named test |
| **Coordinator (`internal/coordinator`)** | Job coordination state, dispatch logic, attempt sequencing | HTTP Handlers to Domain Services & Storage | **Stale Attempt / Rogue Worker Results**: Worker commits results for an expired lease or wrong worker ID (SEC-001). | Atomic check of worker ID and lease token; `domain.ErrWorkerMismatch` and `domain.ErrStaleAttempt`. Tested in `TestService_WorkerMismatch_Rejected` (`internal/coordinator/service_test.go`) and `TestAPI_StaleAttemptRejection` (`internal/api/api_test.go`). | covered by a named test |
| | | | **Predictable Job/Attempt IDs**: Attacker guesses IDs to cancel or commit jobs (SEC-013). | IDs combine atomic monotonic sequence + 6 cryptographically random bytes (`crypto/rand`) (`internal/coordinator/service.go` func `generateID`). | inferred from code review (unconfirmed) |
| | | | **Worker ID Spoofing / Malformed IDs**: Registration accepts unbounded length or control chars (SEC-008). | `isValidIdentifier` enforces <= 128 chars and `^[a-zA-Z0-9_-]+$` across worker registration and routes (`internal/api/handlers.go:27-39`). Tested in `TestAPI_IdentifierValidation_NegativeCases` (`internal/api/api_test.go`). | covered by a named test |
| | | | **Unbounded Worker Registration Parameters (Slots, Version, Tasks)**: Extreme values or arrays skew scheduling or trigger errors (SEC-015, SEC-016, SEC-017). | Registration validates `TotalSlots` in `[1, 1024]`, `Version` <= 64 chars, and `SupportedTasks` <= 16 items (`internal/coordinator/service.go` func `RegisterWorker`), backed by DB check constraints (Migration 000003). Tested in `TestAPI_RegisterWorker_SlotsUpperLimit`, `TestAPI_RegisterWorker_VersionLengthLimit`, `TestAPI_RegisterWorker_SupportedTasksAllowlist` (`internal/api/api_test.go`). | covered by a named test |
| | | | **Unbounded In-Memory Growth (DoS)**: Monotonic map growth under load without rate limits (SEC-010). | None in `InMemoryRepository` (`internal/storage/inmemory.go:19-25`) or `InMemoryQueue` (`internal/queue/inmemory.go:18-24`). | inferred from code review (unconfirmed) |
| **Worker Protocol (`internal/worker`)** | Attempt lease tokens, worker availability | Remote Worker process to Coordinator API | **Forged Attempt Commit**: Attacker crafts commit with guessed token. | Cryptographic 32-byte base64url lease tokens (`domain.NewLeaseToken`) verified atomically against database state on commit. Tested in `TestPostgresRepository_Security_ForgedTokenAndReplayAttacks` (`internal/storage/postgres/security_test.go:192`) and `internal/storage/storagetest/conformance.go`. | covered by a named test |
| | | | **Unauthenticated Worker Registration / Hijacking**: Impersonating workers to steal jobs. | Localhost binding only in V1 (`internal/config/config.go` func `LoadCoordinatorConfig`). Full mTLS and auth deferred to V3 (SEC-004). | accepted risk |
| | | | **Coordinator Timeout Manipulation**: Malicious coordinator sends huge `TimeoutSeconds` (SEC-012, fixed in Slice P4-09). | Fixed in Slice P4-09: `ClampExecutionTimeout` in `internal/worker/client.go` clamps coordinator-supplied timeout to `[1, 86400]` s (`MaxExecutionTimeoutSeconds = coordinator.MaxTimeoutSeconds`) with 64-bit multiplication overflow protection and warning logging (historically worker converted coordinator timeout directly in `internal/worker/client.go` func `ExecuteAndReport` with fallback `<= 0 -> 30s` but unconstrained max timeout). Tested in `TestClampExecutionTimeout` and `TestWorker_ExcessiveTimeoutClamped` (`internal/worker/timeout_test.go`). | covered by a named test |
| **Scheduler (`internal/scheduler`)** | Dispatch fairness, worker assignment | Coordinator to Registered Worker pool | **Deadlock on Unhealthy Worker**: Dispatch assigning work to dead workers. | Worker health filtered via `HeartbeatTimeout`; reaper marks dead workers. Tested in `TestService_Claim_JobNotQueuedAndWorkerUnhealthy_DroppedAndAckedNeverReleased` (`internal/coordinator/service_test.go`). | covered by a named test |
| | | | **Priority Starvation / Resource Exhaustion**: High-demand jobs starving normal jobs. | Round-robin scheduler baseline in V1. Resource-aware scheduling deferred to V2. | designed-not-executed |
| **Job State Machine (`internal/domain`)** | Job & Attempt state invariants, transition validity | Service layer to State Machine | **Illegal State Transitions**: Bypassing pending/running to force completion. | Centralized FSM transition validation (`internal/domain/transition.go:15-46`). Tested in `TestJobTransitionMatrix_AllPairs` and `TestJob_TransitionTo` (`internal/domain/transition_test.go:10-100`). | covered by a named test |
| | | | **Oversized Payloads & Outputs**: Jobs with massive payloads crashing workers. | Validated in executor (`MaxPayloadSizeBytes` 64 KiB, `MaxOutputSizeBytes` 64 KiB in `internal/executor/executor.go:14-15,74`) and coordinator (`internal/coordinator/service.go` func `SubmitJob`). Dedicated domain-level validation package is proposed, does not exist yet. Tested in `TestExecutor_PayloadSizeLimit` (`internal/executor/executor_test.go:96`) and `TestPostgresRepository_Security_PayloadAndOutputBoundaryLimits` (`internal/storage/postgres/security_test.go:104`). | covered by a named test |
| **PostgreSQL Persistence (`internal/storage/postgres`)** | Durable job records, execution attempts, lease consistency | Repository to PostgreSQL Engine | **SQL Injection**: Untrusted input concatenated into raw queries. | Strictly parameterized SQL queries. Automated AST check enforces zero string concatenation in queries. Tested in `TestPostgresRepository_Security_ASTCheck_NoDynamicSQLConcatenation` (`internal/storage/postgres/security_test.go:569`). | covered by a named test |
| | | | **Connection Pool Exhaustion**: High concurrency starving connection pool. | `pgxpool.Pool` bounded by config (`MaxConns` default 20, test pool 10) with `statement_timeout` and `lock_timeout`. Tested under genuine saturation in `TestSecurity_PartD_PoolExhaustion` (`tests/integration/part_d_security_test.go:48`). | covered by a named test |
| | | | **Dynamic SQL in Test Fixtures (SEC-006)**: Dynamic schema names in test helpers. | Test helper uses `fmt.Sprintf("CREATE SCHEMA %s;", schemaName)` with in-process random hex (`internal/storage/postgres/testhelper_test.go:52-61`). | inferred from code review (unconfirmed) |
| **Task Executor (`internal/executor`)** | Host Operating System security | Worker process to Host OS | **Arbitrary Remote Code Execution (RCE)**: Attacker submits shell commands as tasks. | Host command execution strictly forbidden in V1. Tasks restricted to in-process allowlist (`echo`, `sleep`, `sha256_loop`). Tested in `TestExecutor_UnknownTaskType` (`internal/executor/executor_test.go:80`). | covered by a named test |
| **Configuration & Secrets (`internal/config`, `deployments`)** | DB passwords, listening ports, connection URLs | Environment / Flags to Runtime | **Database Credential Leakage in CLI**: `-database-url` passed via CLI flag visible in `ps aux` (SEC-011). | CLI prioritizes `MINICLOUD_DATABASE_URL` environment variable; `-database-url` emits deprecation warning (`cmd/migrate/main.go:16-33`). Tested in `TestMigrateCLI_ResolveDatabaseURL_EnvironmentVariable`, `TestMigrateCLI_ResolveDatabaseURL_DeprecatedFlagWarning`, and `TestMigrateCLI_ResolveDatabaseURL_MissingURL` (`cmd/migrate/main_test.go:8-61`). | covered by a named test |
| | | | **Compose Missing Fail-Fast Password (SEC-003)**: Compose file specifies `POSTGRES_PASSWORD: ${POSTGRES_PASSWORD}` without fail-fast form (`deployments/docker-compose.yml:8`). Confirmed by execution; fixed with `${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD in .env}` and `--env-file .env`. | PostgreSQL bound to localhost (`127.0.0.1:5433:5432` in `deployments/docker-compose.yml:11`). Compose startup without `.env` fails fast. | covered by a named test |
| **Logs & Metrics** | Audit trail, debugging logs | Internal loggers to stdout | **Lease Token / Credential Exposure**: Sensitive tokens printed to stdout. | Coordinator logger explicitly excludes lease tokens, payloads, and task outputs (`internal/coordinator/service.go`). Verified by real base64url lease token scan with planted positive control in `TestSecurity_PartD_LeakScan` (`tests/integration/part_d_security_test.go`). | covered by a named test |
| **Metrics endpoint `GET /metrics` (V3-5c)** | Cluster usage counts, auth-failure and limit counts, database pool state | Scraper (Prometheus on Mint) to coordinator listener | **Information Disclosure / Cardinality DoS / Scrape-Storm DB Load** (ADR-0028 Sections 5.2, 5.3, 9): an unauthenticated caller reads how the cluster is used; request data (IDs, tokens, paths, payloads) becomes a label or a value; many distinct IDs grow the series without bound; frequent scrapes load the database. | `on`: `metrics:read` or `admin` token only (401 without, 403 with another scope or a node certificate); `metrics:read` reaches no other route; every label is a closed set fixed in code (unknown values become `other`; `route` is the registered pattern); job and worker counts are cached for 15 s and a scrape never waits for another's refresh. A stolen `metrics:read` token reads counts only and is revocable. | executed (2026-12-22, V3-5c): `TestMetrics_SeriesBoundedUnderManyIDs`, `TestMetrics_NoPayloadTokenSecretOrPathLeaks`, `TestMetrics_ScrapeNeverBlocksTheAPI`, `TestMetrics_AuthOnNeedsMetricsRead`, `TestMetricsRead_OnlyTheMetricsRoute` (`internal/api`) |
| **Redis Streams** *(not yet introduced)* | Job queue messages, at-least-once dispatch | Coordinator to Redis Broker | **Message Tampering / Stale Queue Delivery / Split-Brain**: Unacknowledged messages redelivered to stale workers. | Not yet introduced. Deferred to V2 (ADR-0004, ADR-0006). | designed-not-executed |
| **Docker Isolation** *(not yet introduced)* | Host OS containment, container runtime | Worker to Container Engine | **Container Escape / Host Resource Starvation**: Malicious task breaking out of container. | Not yet introduced. Deferred to V3 (ADR-0005). | designed-not-executed |
| **Same-Network Attacker (V3-4)** `[Decided: V3-4e2]` | Coordinator availability, TLS traffic, enrollment & worker routes, lease stability | Same-network device on LAN/Wi-Fi to Coordinator TLS listener (`MINICLOUD_AUTH_MODE=on`) | **Eavesdropping / MITM / Unauthenticated Route Calls / Enrollment Guessing / LAN DoS** (ADR-0027 Section 4.2, AM-7): Attacker sees traffic timing/volume, calls `/healthz` or `/readyz` (1 DB ping/call), guesses `POST /v1/enroll`, competes for connection slots, or spoofs LAN addresses to drop traffic and expire leases. | TLS 1.3 + CA pinning prevents reading/modifying traffic or impersonating the coordinator; `on` enforces auth on all client/admin/worker routes (401) and keeps pending nodes from receiving work; host firewall (`ufw`) restricts port 8443 to machine 2. Same-network DoS (connection slots, LAN spoofing, forced lease expiry) remains an accepted risk for a home network. | covered by ADR-0027 Section 4.2; two-machine run recorded in [2026-12-18-two-machine.md](../runs/2026-12-18-two-machine.md) (V3-4e1) |

## 3. Read-Only Code Review Findings (Unconfirmed Items)

The following items were identified during static inspection of the codebase. Items fixed in Slice 3d are noted with their regression tests; remaining items are labeled **inferred from code review (unconfirmed)** until demonstrated by an automated test:

1. **HTTP Server Header Timeouts (`internal/api/server.go:15,42`)** (SEC-009, Fixed in Slice 3d):
   - Configured `DefaultReadHeaderTimeout = 2 * time.Second` on `http.Server`.
   - Verified by `TestAPI_Slowloris_ReadHeaderTimeout` (`internal/api/api_test.go`).

2. **Unvalidated Route Parameters and Worker IDs (`internal/api/handlers.go:27-39,105-248`)** (SEC-008, Fixed in Slice 3d):
   - Added `isValidIdentifier` enforcing <= 128 characters and character set `^[a-zA-Z0-9_-]+$` across worker registration and route IDs.
   - Verified by `TestAPI_IdentifierValidation_NegativeCases` (`internal/api/api_test.go`).

3. **Storage Error Information Disclosure (`internal/api/handlers.go:19-75`)** (SEC-007, Fixed in Slice 3d):
   - Unmapped repository and driver errors map to HTTP 500 `INTERNAL_ERROR` with opaque `"internal server error"` message while logging sanitized error server-side.
   - JSON decoding errors return fixed `"malformed JSON request body"`.
   - Verified by `TestAPI_UnmappedError_SimulatedDriverError_SanitizedInternalError500`, `TestAPI_OutageMapping_503RetryAfterOpaqueBody`, `TestAPI_SubmitJob_MalformedJSON_FixedMessage` (`internal/api/api_test.go`).

4. **CLI Database URL in Process Arguments (`cmd/migrate/main.go:16-33`)** (SEC-011, Fixed in Slice 3d):
   - The migration CLI prioritizes `MINICLOUD_DATABASE_URL` and issues a deprecation warning when `-database-url` is passed on the command line.
   - Verified by `TestMigrateCLI_ResolveDatabaseURL_EnvironmentVariable`, `TestMigrateCLI_ResolveDatabaseURL_DeprecatedFlagWarning`, `TestMigrateCLI_ResolveDatabaseURL_MissingURL` (`cmd/migrate/main_test.go:8-61`).

5. **Unbounded In-Memory Collections (`internal/storage/inmemory.go:19-25`, `internal/queue/inmemory.go:18-24`)** (SEC-010):
   - `InMemoryRepository` stores jobs, workers, and events in unbounded Go maps and slices without eviction or size caps. `InMemoryQueue` slice is unbounded. A high volume of submissions will consume memory indefinitely.
   - Verification step: `TestInMemoryRepository_MemoryExhaustion_Cap` (future test).

6. **Sequential Component in ID Generation (`internal/coordinator/service.go` func `generateID`)** (SEC-013):
   - `generateID()` combines an atomic sequence counter with 6 random bytes (`job_<counter>_<random>`). While the 48 bits of randomness prevent brute-force guessing, the sequence counter reveals the total volume of jobs created since coordinator startup.
   - Verification step: `TestCoordinator_IDLeakage` (future test).

7. **Worker Client Unbounded Execution Timeout (`internal/worker/client.go` func `ExecuteAndReport`)** (SEC-012, Fixed in Slice P4-09):
   - Historical description: Worker client set context timeout directly from coordinator's `TimeoutSeconds`. It enforced a minimum fallback (`<= 0 -> 30s`), but did not clamp an upper bound.
   - Fixed in Slice P4-09: `ClampExecutionTimeout` in `internal/worker/client.go` clamps coordinator-supplied timeout to `[1, 86400]` seconds (`MaxExecutionTimeoutSeconds = coordinator.MaxTimeoutSeconds`) with 64-bit integer multiplication overflow protection and warning logging.
   - Verified by `TestClampExecutionTimeout` and `TestWorker_ExcessiveTimeoutClamped` (`internal/worker/timeout_test.go`).

8. **Unvalidated Numeric Boundaries in Job Submission (`internal/api/handlers.go:138-158`, `internal/coordinator/service.go` func `SubmitJob` (bounds `MinMaxAttempts`, `MaxMaxAttempts`, `MinTimeoutSeconds`, `MaxTimeoutSeconds`))** (SEC-014, Fixed in Slice 3d):
   - `SubmitJobRequest` validates `max_attempts` (1..20, default 3) and `timeout_seconds` (1..86400, default 60) at API and coordinator boundary with typed errors returning HTTP 400. PostgreSQL check constraints (`chk_jobs_max_attempts`, `chk_jobs_timeout`) mapped to `domain.ErrInvalidRequest`.
   - Verified by `TestAPI_SubmitJob_BoundaryValues`, `TestAPI_PostgresCheckConstraint_MapsToClientErrorNever500` (`internal/api/api_test.go`), and `TestPostgresRepository_Security_CheckConstraints_NumericBounds` (`internal/storage/postgres/security_test.go:809-883`).

9. **Unbounded Slots Upper Bound in Worker Registration (`internal/coordinator/service.go` func `RegisterWorker`)** (SEC-015):
   - Worker registration now validates `TotalSlots` in `[1, 1024]` with HTTP 400 client rejection, backed by PostgreSQL `chk_workers_total_slots_range`.
   - Verified by `TestAPI_RegisterWorker_SlotsUpperLimit` (`internal/api/api_test.go`), `TestPostgresRepository_Security_WorkerCheckConstraints` (`internal/storage/postgres/security_test.go:888`), and `TestSchemaInvariants_SQLViolations/WorkerSlotsRange_RejectedByCheckConstraints` (`internal/storage/postgres/migrator_test.go:481`).

10. **Unbounded Version String Length in Worker Registration (`internal/domain/worker.go:10`)** (SEC-016):
    - Worker version string is bounded to <= 64 characters (empty string explicitly permitted) with HTTP 400 rejection, backed by PostgreSQL `chk_workers_version_length` and SQLSTATE `22001` mapping.
    - Verified by `TestAPI_RegisterWorker_VersionLengthLimit` (`internal/api/api_test.go`), `TestPostgresRepository_Security_WorkerCheckConstraints` (`internal/storage/postgres/security_test.go:888`), and `TestSchemaInvariants_SQLViolations/WorkerVersionLength_RejectedByCheckConstraint` (`internal/storage/postgres/migrator_test.go:507`).

11. **Unbounded Slice and Unvalidated Task Types in Supported Tasks (`internal/domain/worker.go:14`)** (SEC-017):
    - Worker `SupportedTasks` array length is bounded to <= 16 items (empty array permitted), individual task names validated to `^[a-z0-9_]{1,64}$`, and unknown well-formed tasks accepted for rolling upgrades. Backed by PostgreSQL `chk_workers_supported_tasks_count`.
    - Verified by `TestAPI_RegisterWorker_SupportedTasksAllowlist` (`internal/api/api_test.go`), `TestPostgresRepository_Security_WorkerCheckConstraints` (`internal/storage/postgres/security_test.go:888`), and `TestSchemaInvariants_SQLViolations/WorkerSupportedTasksCount_RejectedByCheckConstraint` (`internal/storage/postgres/migrator_test.go:522`).

12. **Premature Job Finalization and Permanent Slot Leak via Duplicate Cancel on CANCEL_REQUESTED (`internal/storage/inmemory.go` func `CancelJob`, `internal/storage/postgres/repository.go` func `CancelJob`)** (SEC-022, Medium, Fixed in slice 4a, executed):
    - A second cancellation request for a job in `CANCEL_REQUESTED` falls through to the `else` branch and transitions the job directly to `CANCELLED` while the worker attempt remains `RUNNING`. When the worker finishes and issues `CommitAttempt`, the commit is rejected with HTTP 409 `JOB_ALREADY_TERMINAL`, but neither backend closes the attempt nor frees the worker slot. In PostgreSQL, `worker_capacity` counts `RUNNING` attempts, permanently zeroing `available_slots` and exhausting cluster capacity across subsequent polls.
    - Remediation: (a) Handle `CANCEL_REQUESTED` as an idempotent no-op returning HTTP 200 with `state: "CANCEL_REQUESTED"` and message `"cancellation processed"`; (b) in `CommitAttempt` on a terminal job, close the attempt strictly if still in `RUNNING` and free the worker slot in the same transaction as the rejection, write diagnostic event, and return HTTP 409 (authorized in Slice 4a; the single stored result stands and worker treats 409 as final).
    - Verification step: `TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot` (audit probe, executed on `agent/claude/P4-00-review`; regression in slice 4a). Conformance test: `TestConformance_CancelJob_IdempotentCancelRequested` (executed in slice 4a).

---

## 4. Phase 4 Threat Model Addendum (Leases, Retries, and Cancellation)

Phase 4 expands the control plane attack surface with attempt lease renewal endpoints, automated retry scheduling, and cooperative cancellation workflows:

| Threat Vector | Asset at Risk | Attack Scenario | Mitigation in Phase 4 Architecture | Status |
| :--- | :--- | :--- | :--- | :--- |
| **Forged or Replayed Lease Renewals** | Task ownership, Lease validity | Malicious actor guesses or replays an expired `lease_token` to extend execution of an illegitimate attempt. | Tokens carry >= 256 bits of entropy from `crypto/rand` (`domain.NewLeaseToken`). Only SHA-256 digests (`lease_token_hash`) are stored durably. Renewals verify tokens in constant time (`subtle.ConstantTimeCompare`) against active attempt state. Expired attempts fail with HTTP 409. | covered by a named test (`test-plan.md` Section 1.4, executed) |
| **Renewal Floods (Coordinator / DB DoS)** | Coordinator availability, DB connection pool | Rogue worker spams `POST /v1/jobs/{id}/attempts/{attempt_id}/renew` at high frequency, starving database connections. | Rate limiting is designed, not implemented (no rate limiting exists in repository; confirmed in `internal/api/server.go:12-45` and `internal/api/handlers.go:15-80`). In-place defenses rely on: (1) state short-circuit rejecting unknown or inactive attempts before taking row locks (designed, not yet implemented), (2) indexed primary key lookups (designed, not yet implemented), and (3) pooled `statement_timeout` and `lock_timeout` (5s). Residual flood risk is an accepted risk under SEC-004 (localhost-only bind default). Application-layer token bucket rate limiting is deferred to V3 multi-machine hardening. | designed, not implemented |
| **Retry Storms & Thundering Herds** | Cluster worker capacity, DB throughput | Systemic outage or poison job causes mass concurrent retries across thousands of jobs, crashing the database. | Exponential backoff with full jitter ([0.5, 1.5]) decorrelates retry dispatch. `jobs.not_before` prevents premature pull dispatch in SQL. Bounded `max_attempts` (1..20) ensures permanent failure after budget exhaustion. | bounded retries and backoff tested in unit/conformance suites; `TestFault_Task_TimeoutAndPoisonRepeat` (`test-plan.md` Section 1.4) remains designed, not executed |
| **Cancellation Race Exploitation & Abuse** | State integrity, Job lifecycle consistency | Attacker repeatedly hammers `/cancel` during active commit or completion to trigger deadlock or invalid state transitions. | Central FSM validates all transitions. Atomic row locks on `jobs` serialize cancel vs completion. Duplicate cancels on `CANCEL_REQUESTED` return idempotent HTTP 200 `CANCEL_REQUESTED`; terminal cancels return HTTP 409 `JOB_ALREADY_TERMINAL`. Cooperative context cancellation cleans up safely. | covered by a named test (`test-plan.md` Section 1.4, executed) |
| **Worker Clock Skew Manipulation** | Lease duration, Failure detection | Attacker deliberately manipulates worker system time forward or backward to forge lease validity or delay timeouts. | Worker clocks are completely untrusted. All lease deadlines, renewals, and expiration checks evaluate strictly against PostgreSQL `clock_timestamp()` (or coordinator `Clock.Now()`). | covered by a named test (`test-plan.md` Section 1.4, executed) |
| **Diagnostic Late-Result Table Bloat** | Storage capacity, DB performance | Attacker repeatedly sends late result reports for terminal jobs, flooding `job_events` with diagnostic rows under SEC-004. | At most one `DIAGNOSTIC_LATE_RESULT` event is written per attempt (guaranteed by unique constraint or `ON CONFLICT DO NOTHING`). Additional calls return HTTP 409 without inserting duplicate event rows. | covered by a named test (`test-plan.md` Section 1.4, executed) |
| **Unauthenticated API & Renewal Endpoints (SEC-004)** | Entire platform | Anyone reaching HTTP port can renew, cancel, or report attempts. | Accepted risk in V1. Mitigated by binding exclusively to `127.0.0.1:8080`. Full mutual TLS (mTLS) and token authentication are staged for V3 (ADR-0004). | accepted risk |


