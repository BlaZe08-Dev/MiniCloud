# Security Findings Register

This document tracks security and adversarial testing findings for MiniCloud. Every finding is assigned a unique identifier (`SEC-xxx`), categorized by severity, and evaluated against the evidence rules in [security-testing.md](security-testing.md).

For findings of **Medium** severity and above, the full structured report format is required. For **Low** and **Informational** findings, entries are summarized in the register table.

---

## Findings Summary Register

| ID | Severity | Status | Affected Component | Summary | Regression Test / Verification Step |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **SEC-001** | Medium | Confirmed, Fixed | Coordinator Logging | Worker mismatch log misattributed assigned worker ID to the reporting worker. | `TestService_WorkerMismatch_Rejected` (`internal/coordinator/service_test.go`), `TestAPI_StaleAttemptRejection` (`internal/api/api_test.go`) |
| **SEC-002** | Low | Confirmed, Fixed | Dispatch Precedence | In-memory repository checked worker health before job state, causing dead jobs to be released back to queue. | `TestService_Claim_JobNotQueuedAndWorkerUnhealthy_DroppedAndAckedNeverReleased` (`internal/coordinator/service_test.go`), Conformance Suite (`internal/storage/storagetest/conformance.go`) |
| **SEC-003** | Informational | Confirmed, Fixed (Slice 3d) | Docker Compose | Compose `POSTGRES_PASSWORD: ${POSTGRES_PASSWORD}` lacked fail-fast syntax `${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD in .env}` (`deployments/docker-compose.yml:8`), causing empty password warning. Confirmed by execution. | Fixed via fail-fast `${POSTGRES_PASSWORD:?...}` and `--env-file .env` in Makefile and integration test helpers. |
| **SEC-004** | Medium | Fixed for `MINICLOUD_AUTH_MODE=on` (V3-2a–V3-2c: PR #152 `8a1bb07`, PR #154 `3d900a4`, PR #155 `35709ca`); Accepted Risk for `MINICLOUD_AUTH_MODE=off` on loopback only (OD-40 A) | HTTP API & Workers | HTTP API and worker endpoints lacked authentication and authorization. With `on`, TLS 1.3 + bearer tokens + node mTLS + scopes/ownership protect every route except `/healthz`, `/readyz`, and `POST /v1/enroll`. With `off` (default), non-loopback `MINICLOUD_HTTP_ADDR` is refused at startup. | `TestConfig_AuthMode_Address` (`internal/config/auth_config_test.go`), `TestAuth_EveryRouteNeedsACredential` (`internal/api/auth_routes_internal_test.go`), `TestAuth_TokenVectors`, `TestAuth_ScopeMatrix` (`internal/api/auth_test.go`), `TestMTLS_Vectors` (`internal/api/enroll_test.go`), `TestEnrollE2E_RealBinariesPostgres` (`tests/integration/enroll_e2e_pg_test.go`) |
| **SEC-005** | Low | Confirmed, Fixed | AST SQL Checker | Initial AST check scanned only `repository.go` and accepted identifier variables; coverage was overstated. | `TestPostgresRepository_Security_ASTCheck_NoDynamicSQLConcatenation` (`internal/storage/postgres/security_test.go:569`) |
| **SEC-006** | Informational | Open (inferred from code review, unconfirmed) | Test Helpers | Test helper builds `CREATE SCHEMA` / `DROP SCHEMA` with `fmt.Sprintf` from in-process generated hex string (`internal/storage/postgres/testhelper_test.go:52-61`). | Verification step: add schema name validation against `^[a-z0-9_]+$` and quote via `pgx.Identifier`. |
| **SEC-007** | Low | Fixed (Slice 3d) | HTTP API Error Handling | Unmapped errors mapped to generic HTTP 500 `INTERNAL_ERROR` with opaque message; credentials/passwords scrubbed in server logs; malformed JSON returns fixed message (`internal/api/handlers.go:19-75`). | `TestAPI_UnmappedError_SimulatedDriverError_SanitizedInternalError500`, `TestAPI_OutageMapping_503RetryAfterOpaqueBody`, `TestAPI_SubmitJob_MalformedJSON_FixedMessage` (`internal/api/api_test.go`) |
| **SEC-008** | Low | Fixed (Slice 3d) | Coordinator & API Validation | Worker IDs and route parameters strictly bounded ($\le 128$ chars) and validated against `^[a-zA-Z0-9_-]+$` at API boundary (`internal/api/handlers.go:27-39,105-248`). | `TestAPI_IdentifierValidation_NegativeCases` (`internal/api/api_test.go`) |
| **SEC-009** | Low | Fixed (Slice 3d) | HTTP Server Timeouts | HTTP server enforces explicit `ReadHeaderTimeout` (2s) mitigating Slowloris delays (`internal/api/server.go:15,42`). | `TestAPI_Slowloris_ReadHeaderTimeout` (`internal/api/api_test.go`) |
| **SEC-010** | Low | Accepted Risk (V1) | In-Memory Collections | Unbounded in-memory collections in `InMemoryRepository` (maps/events) and `InMemoryQueue` (slice) lack size caps and eviction (`internal/storage/inmemory.go:19-25`, `internal/queue/inmemory.go:18-24`). | Verification step: `TestInMemoryRepository_MemoryExhaustion_Cap` (future test submitting high volume of jobs asserting memory ceiling or backpressure). |
| **SEC-011** | Informational | Fixed (Slice 3d) | Migration CLI | Migration CLI prioritizes `MINICLOUD_DATABASE_URL` environment variable; `-database-url` flag emits deprecation warning about process table exposure (`cmd/migrate/main.go:16-33`). | `TestMigrateCLI_ResolveDatabaseURL_EnvironmentVariable`, `TestMigrateCLI_ResolveDatabaseURL_DeprecatedFlagWarning`, `TestMigrateCLI_ResolveDatabaseURL_MissingURL` (`cmd/migrate/main_test.go:8-61`) |
| **SEC-012** | Informational | Confirmed, Fixed (Slice P4-09) | Worker Client | Worker execution timeout is not clamped above from coordinator `TimeoutSeconds` (`internal/worker/client.go` func `ExecuteAndReport`). Fixed via `ClampExecutionTimeout`. | `TestClampExecutionTimeout`, `TestWorker_ExcessiveTimeoutClamped` (`internal/worker/timeout_test.go`) |
| **SEC-013** | Informational | Open (inferred from code review, unconfirmed) | Coordinator ID Generation | Job and attempt ID format (`prefix_counter_random`) exposes monotonic sequence counter, leaking total job submission volume (`internal/coordinator/service.go` func `generateID`). | Verification step: `TestCoordinator_IDLeakage` (future test verifying whether sequence counters are exposed or replaced with opaque cryptographically random identifiers). |
| **SEC-014** | Medium/Low | Confirmed, Fixed (Slice 3d) | Coordinator & API Boundary | `POST /v1/jobs` accepted negative or zero `max_attempts` and `timeout_seconds` returning 201 in memory mode and violating PostgreSQL check constraints (`internal/coordinator/service.go` func `SubmitJob` (bounds `MinMaxAttempts`, `MaxMaxAttempts`, `MinTimeoutSeconds`, `MaxTimeoutSeconds`), `internal/api/handlers.go:138-158`, `internal/storage/postgres/repository.go` func `CreateJob`). | `TestAPI_SubmitJob_BoundaryValues`, `TestAPI_PostgresCheckConstraint_MapsToClientErrorNever500` (`internal/api/api_test.go`), `TestPostgresRepository_Security_CheckConstraints_NumericBounds` (`internal/storage/postgres/security_test.go:809-883`) |
| **SEC-015** | Low | Confirmed, Fixed (Slice 3d) | Worker Registration | `total_slots` is bounded to `[1, 1024]` at domain boundary and backed by database constraint `chk_workers_total_slots_range` (`internal/coordinator/service.go` func `RegisterWorker`, migration 000003). Since ADR-0020 (V2-0b) the bound also limits round-robin reservations and claims of a worker that declares `executes_concurrently` (see SEC-068). | `TestAPI_RegisterWorker_SlotsUpperLimit` (`internal/api/api_test.go`), `TestPostgresRepository_Security_WorkerCheckConstraints` (`internal/storage/postgres/security_test.go:888`), `TestConformance_Assign_ReservationCapPerWorker` (ADR-0020) |
| **SEC-016** | Low | Confirmed, Fixed (Slice 3d) | Worker Registration | `version` string length capped at 64 chars at domain boundary and backed by database constraint `chk_workers_version_length` (`internal/coordinator/service.go` func `RegisterWorker`, migration 000003). Empty version allowed. | `TestAPI_RegisterWorker_VersionLengthLimit` (`internal/api/api_test.go`), `TestPostgresRepository_Security_WorkerCheckConstraints` (`internal/storage/postgres/security_test.go:888`) |
| **SEC-017** | Low | Confirmed, Fixed (Slice 3d) | Worker Registration | `supported_tasks` slice bounded to $\le 16$ unique items (duplicates deduplicated), individual task names bounded to 64 chars `^[a-z0-9_]{1,64}$`, backed by `chk_workers_supported_tasks_count` (`internal/coordinator/service.go` func `RegisterWorker`, migration 000003). | `TestAPI_RegisterWorker_SupportedTasksAllowlist` (`internal/api/api_test.go`), `TestPostgresRepository_Security_WorkerCheckConstraints` (`internal/storage/postgres/security_test.go:888`) |
| **SEC-018** | Informational | Confirmed, Remediated (Slice 3d) | Process / Reporting Integrity | Slice 3d follow-up report contained reconstructed test output, nonexistent test names, nonexistent ADR citation, and wrong supported_tasks limit (1..32 vs 16); remedied by mandatory file redirection (`> /tmp/<name>.log 2>&1`) and raw grep evidence. | Disclosed in SEC-018 detailed section below; all citations verified against `go test -list '.*' ./...` |
| **SEC-019** | Informational | Confirmed by mutation, Fixed (Slice 3d) | Test Quality / Pool Saturation Verification | `TestSecurity_PartD_PoolExhaustion` relied on a weak latency control (`waitedNearHold >= 10`) that passed even when the lock hold was removed. Replaced with primary admin `pg_stat_activity` Lock wait sampling (`>= pool_size - 2`) and secondary relative max latency margin over 3-run unlocked baseline median (`>= 0.25 * holdDuration`), verified by mutation. | `TestSecurity_PartD_PoolExhaustion` (`tests/integration/part_d_security_test.go:45`) |
| **SEC-020** | Low | Confirmed, Remediated by Tooling | Documentation Integrity / Citation Checker | Prior documentation and reports cited nonexistent test names, invalid repository file paths, and obsolete API routes without automated verification. Remediated by standard-library static citation checker (`TestCitations`, `TestFixtures`) and strict allowlist (`tests/docs/citation_allowlist.txt`). | `TestCitations` (`tests/docs/citations_test.go:695`), `TestFixtures` (`tests/docs/citations_test.go:754`) |
| **SEC-021** | Informational | Confirmed by owner mutation; remediated for unrelated names; residual limitation documented | Documentation Citation Checker / Rule C Exemption Scope | Rule C's exemption keywords (`proposed`, `future`, `planned`, `designed not executed`, `does not exist`, `nonexistent`, `invented`) initially exempted every test name on the line. Remediated by tightening exemption evaluation to individual table cells and sentence clauses (`[|;]|\. |\.\t|<br\s*/?>`) with identifier token stripping. Residual limitation documented: a fabricated name carrying its own label in the same clause passes by design; exemption is a convention requiring human review. | `TestFixtures/RuleC_SeparateClause_Fail`, `TestFixtures/RuleC_ProposedExemption_Pass` (`tests/docs/citations_test.go:857-888`) |
| **SEC-022** | Medium | Fixed in slice 4a (executed) | Storage Layer (In-Memory & Postgres) | Duplicate CancelJob on CANCEL_REQUESTED marks job CANCELLED prematurely while attempt remains RUNNING; late commit rejected as terminal without closing attempt, permanently leaking worker slot. | `TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot` (regression test, executed in slice 4a) |
| **SEC-023** | Low | Resolved by P4-T1 (PR #26, merge 9fbbbcf); confirmed by code reading of the guard and the test | PostgreSQL Migrator Tests | TestMigrator_PreExistingInvalidRow_ValidationFails lacks _test database-name guardrail; connects to non-_test database without SAFETY VIOLATION. | `TestMigrator_PreExistingInvalidRow_ValidationFails` (`internal/storage/postgres/migrator_test.go` func `TestMigrator_PreExistingInvalidRow_ValidationFails`) |
| **SEC-024** | Informational | Fixed in V3-2d (PR #153 `73c8d70`, ADR-0025 Section 6.6, AM-1; applies in `off` and `on` modes) | Storage Layer / Commit Evaluation Order | In `CommitAttempt` on a terminal job, evaluating terminal state before verifying attempt lease token closed the attempt and recorded a diagnostic event prior to credential checks. Fixed by checking attempt existence, `job_id` match, token digest (constant-time), and `worker_id` before locking `jobs`. | `TestConformance_LeaseTokenFirst` (`internal/storage/storagetest/lease_token_first.go`), `TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock` (`internal/storage/postgres/lease_token_first_lock_test.go`) |
| **SEC-025** | Low | Fixed in V3-2d (PR #153 `73c8d70`) & V3-2c (PR #155 `35709ca`) | Storage Layer / Expiry Disclosure | In `CommitAttempt` and `RenewLease`, lease-expired check preceded token verification, disclosing sweep state. Fixed by pre-lock token/worker verification in V3-2d (both modes) and node mTLS binding in V3-2c (`on`). | `TestConformance_LeaseTokenFirst` (`internal/storage/storagetest/lease_token_first.go`), `TestMTLS_CrossNodeBinding` (`internal/api/enroll_test.go`) |
| **SEC-026** | Informational | Open (confirmed by code reading in P4-4b review) | Storage Layer / Sweeper Unexpected States | Sweeper default branch skips attempts whose jobs are in unexpected states (`QUEUED`, `SUBMITTED`, `RETRYING`) without closing the attempt or freeing the worker slot; unreachable through the normal state machine API. Severity Informational (orchestrator decision; see docs/phase4-plan.md section 'Orchestrator decisions recorded for Phase 4 implementation'; sources: builder finding F-4b-3 [Low], auditor finding F-4b-A3 [Minor]). | Verification step: review sweeper default branch in Slice 4d/Phase 4 hardening. |
| **SEC-027** | Low | Fixed in V3-2d (PR #153 `73c8d70`, applies in `off` and `on` modes) | Storage Layer / Renew Row Lock Contention | `RenewLease` (and `CommitAttempt`/`DeclineAttempt`) took the job row lock before validating the lease token or worker ID. Fixed by pre-lock unlocked credential check (`SELECT ... LEFT JOIN attempts ...`) before `FOR UPDATE`. | `TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock` (`internal/storage/postgres/lease_token_first_lock_test.go`, 12 subtests × 20 runs against held `FOR UPDATE` lock) |
| **SEC-028** | Informational | Open (confirmed by code reading in P4-4c-a review) | Coordinator / Sweeper Multi-Node Architecture | Lease sweeper startup grace and database outage grace state is kept in-process memory, which would behave incorrectly or diverge if multiple coordinator instances run concurrently. Severity Informational (orchestrator decision; see docs/phase4-plan.md section 'Orchestrator decisions recorded for Phase 4 implementation'; source: builder finding F-4c-a-3 [Low] in P4-4c-a handoff, agreed by auditor in review). | Verification step: revisit when horizontal coordinator scaling or shared distributed coordinator state is designed. |
| **SEC-029** | Informational | Open (confirmed by code reading) | Developer Tooling / Makefile | The dev Makefile targets `db-reset-test` and `db-down` are destructive and take no confirmation. | Verification step: add confirmation requirement (e.g. `CONFIRM=minicloud-postgres`) to destructive Makefile targets. |
| **SEC-030** | Low | Resolved by P4-T1 (PR #26, merge 9fbbbcf); confirmed by code reading | Test Safety / Integration Tests | `TestSecurity_PartD_LeakScan` stopped the shared container without an opt-in safety guard. | `TestSecurity_PartD_LeakScan` (`tests/integration/part_d_security_test.go` func `TestSecurity_PartD_LeakScan`) and AST guard `TestEveryContainerRestartingTestCallsTheGuard` (`tests/integration/container_guard_unit_test.go`). |
| **SEC-031** | Informational | Documented | Storage / API Protocol | F-4e-1: An unknown attempt ID under an existing job answers HTTP 409 `STALE_ATTEMPT_REJECTED`, not HTTP 404 `ATTEMPT_NOT_FOUND`. | `TestFault_StaleTokenMatrix` (`tests/faultinject/core_test.go`) |
| **SEC-032** | Medium | Confirmed, Fixed (Slice 4e) | HTTP Server / API Handlers | F-4e-2: A half-open database connection accepting bytes and never answering made coordinator API requests hang indefinitely; fixed via `requestDeadlineMiddleware` enforcing 8s `RequestTimeout`. | `TestFault_DBOutage_HalfOpen` (`tests/faultinject/outage_test.go`) |
| **SEC-033** | Low | Accepted Risk (V1) | PostgreSQL Driver / Outage Recovery | F-4e-3: After a half-open partition heals, connection pool recovery takes up to approximately 15 s (measured 15.07 s) due to pgx internal `asyncClose` deadline. Documented limit. | `TestFault_DBOutage_HalfOpen_RecoveryTime` (`tests/faultinject/deadline_test.go`) |
| **SEC-034** | Informational | Recorded | Coordinator Lifecycle | F-4e-4: Graceful shutdown of coordinator with a half-open database connection and an in-flight request took 17.1 s (bounded, not unbounded). | `TestFault_CoordinatorShutdown_HalfOpenDatabase_Bounded` (`tests/faultinject/shutdown_test.go`) |
| **SEC-035** | High | Confirmed, Fixed (Slice 4e) | Coordinator Background Loops | F-4e-5: Lease sweeper and worker reaper background loops lacked deadlines, causing them to stall forever on a half-open database connection; fixed via 8s `BackgroundCallTimeout`. | `TestFault_Sweeper_ResumesAfterHalfOpenDatabase` (`tests/faultinject/background_test.go`) |
| **SEC-036** | Informational | Recorded | Coordinator Service Mutex | F-4e-6: `PollWork` and `CommitResult` hold a single service mutex across database calls, serializing poll and commit operations during hung database calls until request deadline. Measurement planned in V2-2b (C4); any change conditional (C5). | `TestFault_DBOutage_HalfOpen_OtherRequestsNotStalled` (`tests/faultinject/deadline_test.go`) |
| **SEC-037** | Informational | Recorded | Database Dispatch Transport | F-4e-7: A work poll costs 20 database network flights, an empty poll 4, and a job submission 5. High-latency database connections (>400ms round trips) risk hitting the 8s request deadline. | `TestFault_PollCost_DatabaseRoundTrips` (`tests/faultinject/deadline_test.go`) |
| **SEC-038** | Informational | Fixed by C3 (OD-27, merge `9d62e3e`) | HTTP API JSON Decoding | F-4e-8: Trailing data after the first valid JSON value in request body was ignored by Go JSON decoder; only first value was processed. C3: all seven decode paths use one decoder that reads to EOF, so trailing data, including padding past the 1 MiB limit, is 400 `MALFORMED_JSON`. | `TestAbuse_TrailingDuplicateUnknownFields` (`tests/abuse/abuse_test.go`), `TestAPI_JSONDecodeCharacterization` rows `OD27_trailing_*` and `oversized_trailing_whitespace` (`internal/api/json_decode_characterization_test.go`) |
| **SEC-039** | Informational | Fixed by C3 (OD-27, merge `9d62e3e`) | HTTP API JSON Decoding | F-4e-9: Duplicate JSON keys in request payload: last value won; unknown keys are ignored and never stored or echoed. C3: duplicate member names, including names that differ only in case, are 400 `MALFORMED_JSON` on all seven decode paths; unknown keys are still ignored. | `TestAbuse_TrailingDuplicateUnknownFields` (`tests/abuse/abuse_test.go`), `TestAPI_JSONDecodeCharacterization` rows `OD27_duplicate_key`, `OD27_inner_node_id_duplicate_key`, `duplicate_key_case_variant` and `unknown_field` (`internal/api/json_decode_characterization_test.go`) |
| **SEC-040** | Informational | Open | HTTP API Routing | F-4e-10: Route responses for 404 Not Found and 405 Method Not Allowed return plain text rather than standard JSON error envelope. | `TestAbuse_MethodsAndPaths` (`tests/abuse/transport_test.go`) |
| **SEC-041** | Low | Confirmed, Fixed (Slice 4e) | Coordinator Input Validation | F-4e-11: An oversized `task_type` (up to 1 MiB) was reflected in the HTTP 400 error response body; fixed by validating task type charset and length prior to error generation. | `TestAbuse_OversizedBodies` (`tests/abuse/abuse_test.go`) |
| **SEC-042** | Informational | Open | HTTP API Request Validation | F-4e-12: `Content-Type: application/json` is not strictly enforced on request endpoints. | `TestAbuse_ContentTypes` (`tests/abuse/abuse_test.go`) |
| **SEC-043** | Informational | Open | HTTP API Body Limits | F-4e-13: Request bodies exceeding 1 MiB return HTTP 400 `MALFORMED_JSON` instead of HTTP 413 `PAYLOAD_TOO_LARGE` due to `http.MaxBytesReader` error wrapping. | `TestAbuse_OversizedBodies` (`tests/abuse/abuse_test.go`) |
| **SEC-044** | Low | Confirmed, Fixed (Slice 4e) | In-Memory Storage Bounds | F-4e-14: In-memory repository stored attempt error strings exceeding 10,240 bytes (violating PostgreSQL parity); fixed by enforcing `MaxErrorSizeBytes`. | `TestAbuse_OversizeErrorText_RetryPath` (`tests/abuse/errortext_test.go`) |
| **SEC-045** | Low | Confirmed, Fixed (Slice 4e) | HTTP API Error Mapping | F-4e-15: Output exceeding 64 KiB mapped to HTTP 500 `INTERNAL_ERROR` on PostgreSQL; fixed to return HTTP 400 `OUTPUT_TOO_LARGE` and clamped in in-memory repository. | `TestAbuse_OversizeErrorText_RetryPath` (`tests/abuse/errortext_test.go`) |
| **SEC-046** | Low | Confirmed, Fixed (Slice 4e) | HTTP API Numeric Validation | F-4e-16: `exit_code` values outside signed 32-bit integer range caused SQL integer overflow (HTTP 500) on PostgreSQL; fixed with explicit boundary check. | `TestAbuse_NumericBounds` (`tests/abuse/abuse_test.go`) |
| **SEC-047** | Low | Fixed in V3-2e (PR #156 `f334c32`; `GET /v1/workers` pagination remains out of scope) | HTTP API / Resource Limits | F-4e-17: Coordinator lacked application-level rate limiting, connection caps, or job queue caps. V3-2e adds `LimitListener` (`MINICLOUD_MAX_CONNS`), global open-job cap (`MINICLOUD_GLOBAL_MAX_OPEN_JOBS`, 503 `QUEUE_FULL`), per-client rate/open-job caps under `on`, and `Connection: close` on unauthenticated/health responses. `GET /v1/workers` pagination (related to SEC-010) stays out of scope. | `TestLimits_LimitListener_CapsConcurrentConnections`, `TestLimits_Unauthenticated_ConnectionClose_NoLockout`, `TestLimits_OpenJobLimit_GlobalSequential_10Clients` (`internal/api/limits_test.go`), `TestPostgres_OpenJobLimit_GlobalSequential` (`internal/storage/postgres/limits_test.go`) |
| **SEC-048** | Low | Confirmed, Fixed (Slice P4-07) | Operator CLI Presentation | F-4e-18: `mc get` and `mc attempts` print worker-supplied error strings raw to terminal without escaping ANSI control codes or escapes; reachable by unauthenticated workers under SEC-004. | `TestAbuse_MCOutput_HostileErrorText` (`tests/abuse/resources_test.go`) |
| **SEC-049** | Low | Confirmed, Fixed (Slice 4e) | HTTP API Validation | F-4e-19: Unescaped NUL (`\x00`) bytes in worker text fields (version, output, error) produced HTTP 500 on PostgreSQL; fixed by rejecting raw NUL bytes with HTTP 400 `INVALID_REQUEST`. | `TestAbuse_NULBytes` (`tests/abuse/errortext_test.go`) |
| **SEC-050** | Informational | Withdrawn | Storage / Sweeper Lock Order | F-4e-20: Hypothesis that reversed sweeper lock order (M18) survives testing was withdrawn; `TestPostgresRepository_Sweeper_CanonicalLockOrder` kills M18 under `make test-db`. Recorded as withdrawn, not as a finding. | `TestPostgresRepository_Sweeper_CanonicalLockOrder` (`internal/storage/postgres/sweeper_test.go`) |
| **SEC-051** | Medium | Confirmed, Fixed (Slice 4e) | Executor & Worker Text Bounds | F-4e-21: Truncation at 64 KiB boundary mid-rune caused JSON encoder expansion beyond 64 KiB, triggering coordinator 400 rejections and poison retry loops where every attempt was marked `LOST`; fixed with `ClampText` (rune-safe cut, U+FFFD replacement, `\n[truncated]` marker). | `TestAbuse_OversizeOutput_BuiltinEchoMidRuneTruncation`, `TestClampText` (`tests/abuse/oversize_worker_test.go`, `internal/executor/truncate_test.go`) |
| **SEC-052** | Low | Confirmed, Fixed (Slice 4e) | PostgreSQL Dispatch Tests | F-4e-22: Mutation removing `FOR UPDATE SKIP LOCKED` from `DispatchNextJob` survived test suites; fixed by adding `TestPostgresRepository_DispatchNextJob_SkipsLockedHead`. | `TestPostgresRepository_DispatchNextJob_SkipsLockedHead` (`internal/storage/postgres/dispatch_skiplocked_test.go`) |
| **SEC-053** | Low | Confirmed, Fixed (Slice 4e) | Developer Tooling / Makefile | F-4e-23: `make test-security` guard verified test count only, allowing simultaneous test rename and addition to pass; fixed by comparing sorted test names against `tests/security-tests.list`. | Verified via Makefile target `test-security` |
| **SEC-054** | Informational | Recorded | Worker Registration | F-4e-24: Worker `version` containing invalid UTF-8 bytes is repaired by Go JSON decoder to U+FFFD before database insertion; stored value is valid UTF-8. | `TestAbuse_WorkerVersion_InvalidUTF8_StoredAsReplacement` (`tests/abuse/workerversion_test.go`) |
| **SEC-055** | Informational | Recorded | Worker Heartbeat | F-4e-25: Heartbeat payload accepts arbitrary `available_slots` integers; field is ignored by coordinator as capacity is computed dynamically from active attempts. | Confirmed by code reading (`internal/api/handlers.go`, `internal/storage/postgres/repository.go`) |
| **SEC-056** | Medium | Confirmed, Fixed (Slice 4e) | Executor & Worker Validation | F-4e-26: Raw NUL bytes in task outputs or error strings were rejected by coordinator with HTTP 400, causing worker result drop and attempt `LOST` poison loop; fixed by having `ClampText` replace NUL bytes with `\uFFFD`. | `TestAbuse_WorkerResult_NULByteInOutput`, `TestClampText` (`tests/abuse/oversize_worker_test.go`, `internal/executor/truncate_test.go`) |
| **SEC-057** | Medium | Confirmed, Fixed (Slice 4e) | Worker Result Delivery Protocol | F-4e-27: Coordinator validation rejections (HTTP 400 `INVALID_REQUEST` or `OUTPUT_TOO_LARGE`) caused worker to drop results without renewal, leaving attempt running until lease expiry and burning all retries as `LOST`; fixed by worker fallback failure report (exit code 1, class `PERMANENT`). | `TestWorker_ResultRejected400_SendsOneFallbackFailureReport`, `TestAbuse_WorkerResult_RejectedResultBecomesFailedJob` (`internal/worker/client_test.go`, `tests/abuse/oversize_worker_test.go`) |
| **SEC-058** | Informational | Confirmed, Handled (Slice 4e) | Worker Result Delivery Protocol | F-4e-28: Result body corrupted in transit (HTTP 400 `MALFORMED_JSON`) does not trigger fallback failure report, allowing at-least-once retry after lease expiration instead of falsely marking computation as permanently failed. | `TestWorker_ResultRejected400_MalformedJSON_NoFallback` (`internal/worker/client_test.go`) |
| **SEC-059** | Informational | Open (confirmed by code reading) | Worker Client | `renewalInterval` wraps `LeaseDurationSeconds*time.Second/3` in `min(max(x, MinRenewalInterval), DefaultRenewalInterval)` (`MinRenewalInterval = time.Second` (1 s), `DefaultRenewalInterval = 10 * time.Second` (10 s)); result is ALWAYS inside `[MinRenewalInterval, DefaultRenewalInterval]`, even if multiplication overflows; an overflow only gives a wrong in-bounds value (`internal/worker/client.go` func `renewalInterval`). | Verification step: add overflow guard or table-driven test for math.MaxInt64 LeaseDurationSeconds. |
| **SEC-060** | Low | Fixed (Slice P4-10) | Worker Coordination Client | In `internal/worker/client.go` func `pollWork`, coordinator HTTP response body decoding was unbounded. Fixed by wrapping both `json.NewDecoder` reads (HTTP 503 error envelope and HTTP 200 assignment decode) in `io.LimitReader(resp.Body, MaxPollResponseBytes)` where `MaxPollResponseBytes = 6*executor.MaxPayloadSizeBytes + 64*1024` (448 KiB / 458752 bytes, accounting for writeJSON HTML escaping of task payloads up to 64 KiB). | Tested in `TestPollWork_OversizedResponseRejected`, `TestPollWork_MaxLegalAssignmentAccepted`, `TestPollWork_MaxLegalAssignmentEscapedAccepted`, `TestPollWork_NullAssignmentRejected` (`internal/worker/hardening_test.go`). |
| **SEC-061** | Informational | Fixed (Slice P4-10) | Worker Coordination Client | Worker request URLs in `internal/worker/client.go` func `renewOnce` and func `reportResult` interpolated unescaped `JobID` and `AttemptID` directly via `fmt.Sprintf`. Fixed by escaping both identifiers with `url.PathEscape`. | Tested in `TestWorker_URLPathEscaping_RenewAndReport` (`internal/worker/hardening_test.go`). |
| **SEC-062** | Low | Fixed in P4-16 (PR #46) | Configuration / Environment | The older environment helpers (`getIntEnv` and `getDurationEnv` in `internal/config/config.go`) silently fell back to the default on a malformed value, so a typo in an existing variable was not a startup error. Fixed: both helpers now return an error for a set value that does not parse, and the coordinator and worker mains exit non-zero naming the variable. | `TestGetIntEnv_Table`, `TestGetPositiveIntEnv_Table`, `TestGetDurationEnv_Table`, `TestGetPositiveDurationEnv_Table`, `TestLoadCoordinatorConfig_OldVariablesRejectBadValue`, `TestLoadWorkerConfig_OldVariablesRejectBadValue` (`internal/config/env_helpers_test.go`), `TestStartup_BadEnvStopsProcess` (`tests/integration/startup_env_test.go`). |
| **SEC-063** | Low | Fixed in V3-2b & V3-2e (PR #154 `3d900a4`, PR #156 `f334c32`) | HTTP API / Coordinator Submit | The submit endpoint (`POST /v1/jobs`) lacked authentication and rate/queue limits. Under `on`, `jobs:submit` bearer auth, per-client token bucket (`200/s`, burst `400`, 429 `RATE_LIMITED`), strict per-client open-job cap (`1000`, 429 `QUEUE_LIMIT`), and bounded global open-job cap (`10000`, 503 `QUEUE_FULL`) apply. | `TestLimits_RateLimit_BurstRecoveryAndIsolation`, `TestLimits_OpenJobLimits_ClientAndGlobal` (`internal/api/limits_test.go`), `TestPostgres_OpenJobLimitRace_ClientStrict` (`internal/storage/postgres/limits_test.go`) |
| **SEC-064** | Medium | Fixed in P4-14 (PR #42) | Worker Client | Audit finding F-5c2-1: `ComputeBackoffWithJitter` returned 0 s from 64 consecutive failures due to integer shift overflow, causing the work poll loop to poll in a tight loop after 90 to 180 s (1.5 to 3 minutes) of consecutive failures (poll constants only). The lease renewal loop (`renewLoop`) called the same function with its own base and cap (see the detailed section); its figure is computed separately. Result delivery is not exposed (bounded by the 60 s budget). Fixed by pre-shift clamp (`if failureCount > 5 { failureCount = 5 }`). | `TestComputeBackoffWithJitter_Table`, `TestComputeBackoffWithJitter_Property`, `TestComputeBackoffWithJitter_CallerSettings` (`internal/worker/client_test.go`). |
| **SEC-065** | Low | Accepted Risk (V1); Revisited (V3-4e2) | Coordinator / Storage | Mixed clocks (ADR-0017 note 14): `jobs.created_at` is stamped by the coordinator process clock while decisions use the database clock. In PostgreSQL, `jobs.not_before` is computed from the database clock (`CommitAttempt` and `SweepExpiredLeases` read `clock_timestamp()`), so only `created_at` mixes the clocks there. [Decided: V3-4e2] (ADR-0027 AM-5): revisited for V3-4; harmless while the coordinator and PostgreSQL share one machine; reopen if they are separated. | Confirmed by code reading (ADR-0017 implementation notes); V3-4 revisit recorded in ADR-0027 AM-5. |
| **SEC-066** | Low | Fixed in P4-22 (PR #50) | Coordinator Logging | When the database was unreachable, the coordinator logged the full pgx connect error (`user`, `database`, host and port) at the lease sweeper, the assignment pass, the poll-time pass refresh, the HTTP error path and startup. Fixed with `internal/logsafe`: every such log site now logs a fixed error class, never error text. Error values, HTTP statuses, grace counting and retry classification are unchanged. | `TestLogsafe_Class_RealPgxConnectErrors`, `TestLogsafe_Class_ServerAndDomainErrors`, `TestLogsafe_Class_NeverEchoesInput` (`internal/logsafe/logsafe_test.go`), `TestLogSafe_AssignmentPassFailed_LogsClassOnly`, `TestLogSafe_AssignmentPassRefreshFailed_LogsClassOnly`, `TestLogSafe_LeaseSweeperTickFailed_LogsClassOnly` (`internal/coordinator/logsafe_sites_test.go`), `TestLogSafe_APISites_LogClassOnly_StatusUnchanged` (`internal/api/logsafe_sites_test.go`), `TestFault_DBOutage_RoundRobin_CoordinatorLogsNoDBDetail`, `TestFault_CoordinatorStartup_DBUnreachable_LogsNoDBDetail`, `TestFault_CoordinatorLogLeakScanner_PositiveControl` (`tests/faultinject/logleak_test.go`). |
| **SEC-067** | Low | Fixed (task V1x-02, branch `agent/claude/V1x-02`) | HTTP API / Worker Coordination | HTML-escaped API responses inflated the poll payload so a valid job under 64 KiB failed PERMANENT on the worker. Severity Low (orchestrator ruling). Root cause: `writeJSON` without `SetEscapeHTML(false)` plus the raw-bytes check in `executor.Registry.Execute`. Fix: `writeJSON` in `internal/api/handlers.go` now uses `SetEscapeHTML(false)` and sets `X-Content-Type-Options: nosniff` on every response it writes (only place the header is set). Poll payloads (`json.RawMessage`) are now byte-exact, including U+2028/U+2029. Note: `encoding/json` still escapes U+2028/U+2029 inside plain string values (for example error messages) even with HTML escaping off; no payload path is affected. Wire change is JSON-equivalent. Hardened in GO-127: on go1.27 `encoding/json` runs on v2 and `SetEscapeHTML(false)` no longer kept U+2028/U+2029 raw in poll payloads, so `writeJSON` now sets the escaping explicitly with `encoding/json/v2` (v1 options, HTML and JavaScript escaping off), which also leaves U+2028/U+2029 raw in plain string values. | Evidence: `reports/gemini/O1-check.md`, `docs/agents/reviews/O1-check-evidence/`; fix evidence `docs/agents/handoffs/V1x-02-evidence/` (break-before-fix output, three mutants, real-binary job states with the new and the v1.0.0 worker). Regression tests (executed): `TestAPI_PollPayloadIsNotHTMLEscaped`, `TestAPI_PollPayloadMaxSizeBoundary`, `TestAPI_NosniffHeaderOnEveryWriteJSONResponse`, `TestAPI_ResponseWireChangeIsJSONEquivalent`, `TestAPI_ErrorBodyIsNotHTMLEscaped` in `internal/api/escape_test.go`. |
| **SEC-068** | Low | Fixed for `MINICLOUD_AUTH_MODE=on` in V3-2c (PR #155 `35709ca`); `off` remains loopback-only | Worker Registration / Round-Robin Assignment | Unauthenticated sybil registrations could hold round-robin reservations. Under `on`, worker registration requires an approved node mTLS certificate and binds the worker ID to that node UUID (`WORKER_MISMATCH` 403 otherwise). | `TestMTLS_Vectors`, `TestMTLS_CrossNodeBinding` (`internal/api/enroll_test.go`), `TestConformance_Assign_ReservationCapPerWorker` |
| **SEC-069** | Informational | Fixed (C1 OD-28 `6dd1cc8` for `lease_token_hash`; V3-2b PR #154 `3d900a4` for `output` under `MINICLOUD_AUTH_MODE=on`) | HTTP API / Information Disclosure | `GET /v1/jobs/{id}/attempts` exposed `lease_token_hash` and `output` to any caller. `lease_token_hash` was removed in C1; under `on`, `output` and job/attempt reads require `jobs:read` (owner-only, 404 `JOB_NOT_FOUND` otherwise) or `jobs:read_all`. | `TestAPI_AttemptEndpoints_NeverReturnLeaseMaterial` (`internal/api/attempt_redaction_test.go`), `TestAuth_CrossOwner` (`internal/api/auth_test.go`), `TestPostgresAuth_CrossOwnerAndRevocation` (`tests/integration/auth_pg_test.go`) |
| **SEC-070** | Low | Fixed for `MINICLOUD_AUTH_MODE=on` in V3-2c (PR #155 `35709ca`); `off` remains loopback-only | Node Registration and Telemetry (ADR-0022) | Node identity impersonation by known ID: under `on`, all node and worker routes require an approved MiniCloud-CA node mTLS certificate, `node_id` in path/body must match the certificate's URI SAN UUID, and worker IDs are bound to the registering node (403 `FORBIDDEN` / `WORKER_MISMATCH` otherwise). | `TestMTLS_CrossNodeBinding`, `TestEnroll_PendingNodeOnlyStatus` (`internal/api/enroll_test.go`), `TestEnrollE2E_RealBinariesPostgres` (`tests/integration/enroll_e2e_pg_test.go`) |
| **SEC-071** | Low | Fixed by C3b (merge `3434d1d`) for new jobs; existing rows remain (executed) | HTTP API JSON Decoding / Job Read | `POST /v1/jobs` accepted invalid UTF-8 inside `payload` (for example `\xff`), stored it byte for byte (in memory and as PostgreSQL `BYTEA`) and `GET /v1/jobs/{job_id}` returned it raw, so that response was not valid UTF-8 and not valid JSON (RFC 8259). Predates C3 (same on `98ad488`); `mc` and `mcbench` cope, strict clients (Python, JavaScript, `serde_json`, `json/v2`) fail. Found by the C3 audit (`reports/gemini/C3-audit.md` check 7). C3b: the submit path decodes with `jsontext.AllowInvalidUTF8(false)`, so invalid UTF-8 anywhere in the body is 400 `MALFORMED_JSON` and no job is stored. **Existing rows:** a job stored earlier with invalid UTF-8 still returns it; count them with the query in `reports/claude/C3b.md`. | `TestAPI_JSONDecodeCharacterization` rows `HandleSubmitJob_POST_v1_jobs/invalid_utf8_in_string` and `C3b_*` (`internal/api/json_decode_characterization_test.go`), `TestPostgresSubmit_InvalidUTF8NotStored` (`tests/integration/submit_utf8_pg_test.go`), `TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho` (`tests/abuse/oversize_worker_test.go`) |

---

## Detailed Findings (Medium and Above)

### SEC-001: Worker Mismatch Log Misattributed Assigned Worker ID

- **Finding**: When a worker attempted to commit results for an attempt assigned to a different worker, the coordinator logged the reporting worker's ID as `assigned_worker`.
- **Severity**: Medium
- **Affected Component**: Coordinator Service (`internal/coordinator/service.go` func `CommitResult`)
- **Preconditions**: A rogue or misconfigured worker attempts to commit results for an attempt currently leased by another active worker.
- **Reproduction Steps**:
  1. Dispatch attempt for job $J$ to worker $W_1$.
  2. Issue a commit request for that attempt from worker $W_2$.
  3. Inspect coordinator service structured logs.
- **Evidence**: In slice 3c review, test log inspection revealed `assigned_worker=rogue-worker reporting_worker=rogue-worker`, failing to identify that the job was assigned to `worker-1`.
- **Impact**: Audit logs were misleading during incident response, masking the identity of the legitimate worker that held the lease and misdiagnosing concurrency conflicts.
- **Root Cause**: `internal/coordinator/service.go` passed the incoming request's `workerID` to both `assigned_worker` and `reporting_worker` log fields when handling `ErrWorkerMismatch`.
- **Recommended Fix**: Return a typed `domain.WorkerMismatchError` carrying the actual assigned worker ID from repository storage to the service, and log the true assigned worker while keeping the HTTP API response generic to avoid leaking worker IDs to callers.
- **Regression Test**: `TestService_WorkerMismatch_Rejected` (`internal/coordinator/service_test.go`), `TestAPI_StaleAttemptRejection` (`internal/api/api_test.go`).
- **Status**: Confirmed, Fixed (Slice 3c).

---

### SEC-004: Unauthenticated HTTP API and Worker Endpoints

- **Finding**: All coordinator HTTP endpoints (`GET /healthz`, `GET /readyz`, `POST /v1/jobs`, `GET /v1/jobs/{id}`, `GET /v1/jobs/{id}/attempts`, `POST /v1/jobs/{id}/cancel`, `GET /v1/workers`, `POST /v1/workers/register`, `POST /v1/workers/{id}/heartbeat`, `POST /v1/workers/{id}/poll`, `POST /v1/jobs/{id}/attempts/{attempt_id}/result`) lack authentication and authorization.
- **Severity**: Medium
- **Affected Component**: HTTP API Server (`internal/api/server.go:52-66`)
- **Preconditions**: Network route accessibility to the coordinator listening port (port 8080).
- **Reproduction Steps**: (designed, not executed)
  1. Submit a job without authorization headers:
     ```bash
     curl -i -X POST http://127.0.0.1:8080/v1/jobs \
       -H "Content-Type: application/json" \
       -d '{"task_type":"echo","payload":{"message":"hello"}}'
     ```
  2. Register a worker with arbitrary ID and no credentials:
     ```bash
     curl -i -X POST http://127.0.0.1:8080/v1/workers/register \
       -H "Content-Type: application/json" \
       -d '{"id":"rogue-worker-1","version":"v0.1.0","total_slots":2,"supported_tasks":["echo"]}'
     ```
  3. Send worker heartbeat without authentication:
     ```bash
     curl -i -X POST http://127.0.0.1:8080/v1/workers/rogue-worker-1/heartbeat \
       -H "Content-Type: application/json" \
       -d '{"available_slots":2}'
     ```
  4. Poll for work as the unauthenticated worker:
     ```bash
     curl -i -X POST http://127.0.0.1:8080/v1/workers/rogue-worker-1/poll \
       -H "Content-Type: application/json"
     ```
- **Evidence**: Static inspection of `internal/api/server.go:50-67` confirms routes are registered on standard `http.ServeMux` without authentication middleware or token verification.
- **Impact**: Any actor who can send packets to the coordinator can submit arbitrary jobs, cancel active jobs, register fake workers, poll and starve work from legitimate workers, or submit forged task results (subject to lease token constraints).
- **Root Cause**: Architectural decision to defer authentication and TLS to Milestone V3 (ADR-0004) to keep V1 and V2 focused on core distributed state transitions, storage, and scheduling.
- **Recommended Fix**: For V1, strictly bind coordinator and database listeners to `127.0.0.1` by default (`internal/config/config.go:43`). In V3, introduce mutual TLS (mTLS) for worker communication and bearer token/API key authentication for client endpoints.
- **Regression Test**: `TestConfig_AuthMode_Address`, `TestAuth_EveryRouteNeedsACredential`, `TestAuth_TokenVectors`, `TestAuth_ScopeMatrix`, `TestMTLS_Vectors`, `TestEnrollE2E_RealBinariesPostgres`.
- **Status**: Fixed for `MINICLOUD_AUTH_MODE=on` (V3-2a PR #152 `8a1bb07`, V3-2b PR #154 `3d900a4`, V3-2c PR #155 `35709ca`); Accepted Risk for `MINICLOUD_AUTH_MODE=off` on loopback only (OD-40 A).

---

### SEC-014: POST /v1/jobs Accepts Negative or Out-of-Bound Numeric Parameters (max_attempts, timeout_seconds)

- **Finding**: `POST /v1/jobs` accepted `max_attempts = -5` and `timeout_seconds = -1` and returned `201 Created` in memory mode (observed by curl probe against live coordinator).
- **Severity**: Medium/Low
- **Affected Component**: Coordinator & API Handlers (`internal/coordinator/service.go` func `SubmitJob` (bounds `MinMaxAttempts`, `MaxMaxAttempts`, `MinTimeoutSeconds`, `MaxTimeoutSeconds`), `internal/api/handlers.go:138-158`, `internal/storage/postgres/repository.go` func `CreateJob`)
- **Preconditions**: Unauthenticated HTTP caller submits job creation payload with negative, zero, or out-of-bounds numeric fields.
- **Reproduction Steps**:
  1. Start coordinator in memory mode.
  2. Issue HTTP POST:
     ```bash
     curl -i -X POST http://127.0.0.1:8080/v1/jobs \
       -H "Content-Type: application/json" \
       -d '{"task_type":"echo","payload":{"message":"test"},"max_attempts":-5,"timeout_seconds":-1}'
     ```
  3. Observe HTTP `201 Created` with job created having `max_attempts: 3` and `timeout_seconds: 60` due to silent internal override.
  4. In PostgreSQL mode, issue the same request: observe unmapped SQLSTATE `23514` check constraint violation returned as an opaque HTTP 500 `INTERNAL_ERROR` instead of HTTP 400 `INVALID_REQUEST`.
- **Evidence**: Probe observation confirmed negative values were accepted in memory mode returning 201 Created. Static inspection showed coordinator used `if maxAttempts <= 0 { maxAttempts = 3 }`, silently masking invalid values while PostgreSQL enforced `chk_jobs_max_attempts` ($1..20$) and `chk_jobs_timeout` ($1..86400$), turning invalid client requests into HTTP 500 internal errors.
- **Impact**: Invalid values reach the retry logic planned for Phase 4. Under PostgreSQL storage, check constraint violations surfaced as opaque 500 internal server errors rather than actionable 400 client errors.
- **Root Cause**: The coordinator validated payload byte size and task type but did not validate numeric parameter boundaries, silently overriding non-positive numbers with defaults in memory mode while leaving upper bounds unvalidated until the database rejected them. Additionally, API request struct `SubmitJobRequest` used plain `int` rather than pointers (`*int`), preventing clean distinction between absent/null values (where defaults apply) and explicit zero or negative values.
- **Recommended Fix**:
  1. Validate `max_attempts` ($1..20$, default 3 when omitted or null) and `timeout_seconds` ($1..86400$, default 60 when omitted or null) at API and coordinator boundaries with typed `domain.ErrInvalidRequest` mapped to HTTP 400 `INVALID_REQUEST`.
  2. Map PostgreSQL check constraint violations (`chk_jobs_max_attempts` and `chk_jobs_timeout` under SQLSTATE `23514`) directly to typed `domain.ErrInvalidRequest` so check violations always map to HTTP 400 even if coordinator checks are bypassed.
- **Regression Tests**:
  - `TestAPI_SubmitJob_BoundaryValues` (`internal/api/api_test.go`)
  - `TestAPI_PostgresCheckConstraint_MapsToClientErrorNever500` (`internal/api/api_test.go`)
  - `TestPostgresRepository_Security_CheckConstraints_NumericBounds` (`internal/storage/postgres/security_test.go:809`)
- **Status**: Confirmed, Fixed (Slice 3d).

---

## Low and Informational Findings Notes

### SEC-002: Dispatch Precedence Discrepancy (In-Memory vs. Postgres)
- **Status**: Confirmed, Fixed (Slice 3c).
- **Detail**: In-memory repository checked worker health prior to checking job queue state during claim. If a worker became unhealthy while a dead/stale job was dequeued, the in-memory engine returned an error that caused the coordinator to release the dead job back to the queue instead of dropping and acknowledging it. Fixed in slice 3c to align in-memory precedence with PostgreSQL.
- **Regression Test**: `TestService_Claim_JobNotQueuedAndWorkerUnhealthy_DroppedAndAckedNeverReleased` (`internal/coordinator/service_test.go`), plus shared repository conformance tests (`internal/storage/storagetest/conformance.go`).

### SEC-003: Compose POSTGRES_PASSWORD Missing Fail-Fast Expansion
- **Status**: Informational, Confirmed, Fixed (Slice 3d).
- **Detail**: Confirmed by execution: `env -u POSTGRES_PASSWORD docker compose -f deployments/docker-compose.yml ps` emitted warning `The "POSTGRES_PASSWORD" variable is not set. Defaulting to a blank string.` and proceeded. Fixed by updating `deployments/docker-compose.yml:8` to `${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD in .env}` and passing `--env-file .env` explicitly in `Makefile` and integration test helpers. Execution without `.env` now fails fast with `required variable POSTGRES_PASSWORD is missing a value: set POSTGRES_PASSWORD in .env`. Note: `docs/testing-postgres.md` previously showed a stale snippet with fallback credentials, since corrected.
- **Verification Step**: Run `env -u POSTGRES_PASSWORD docker compose -f deployments/docker-compose.yml ps` without `--env-file` (assert exit code 1 with error message); run `make db-up`, `make db-down`, and integration tests with `--env-file .env` (assert clean exit code 0).

### SEC-005: AST SQL Concatenation Checker Coverage Overstatement
- **Status**: Confirmed, Fixed (Slice 3c follow-up).
- **Detail**: Process finding. Initial implementation of `TestPostgresRepository_Security_ASTCheck_NoDynamicSQLConcatenation` parsed only `repository.go`, covered only `Exec/Query/QueryRow`, and treated all AST identifier variables as safe. A variable constructed via `fmt.Sprintf` would pass. Fixed in slice 3c follow-up by scanning all non-test `.go` files in `internal/storage/postgres`, resolving identifiers to `const` declarations, and adding negative fixtures. Residual limit: SQL assembled across helper function boundaries returning dynamic strings is not detected.
- **Regression Test**: `TestPostgresRepository_Security_ASTCheck_NoDynamicSQLConcatenation` (`internal/storage/postgres/security_test.go:569`).

### SEC-006: In-Process Random Schema Name Assembly in Test Helpers
- **Status**: Informational, Open (inferred from code review, unconfirmed).
- **Detail**: `internal/storage/postgres/testhelper_test.go:52-61` uses `fmt.Sprintf("CREATE SCHEMA %s;", schemaName)`. This is safe because `schemaName` is generated in-process from random hex (`fmt.Sprintf("test_repo_%s", hex.EncodeToString(b))`), but dynamic SQL in test fixtures sets an inconsistent pattern. Recommended: validate generated name against `^[a-z0-9_]+$` before execution and sanitize using `pgx.Identifier{schemaName}.Sanitize()`.
- **Verification Step**: Run AST or regex scan over test helper schema creation statements.

### SEC-007: Unmapped Errors Fall Through to HTTP 400 with Internal Error String
- **Status**: Low, Fixed (Slice 3d).
- **Detail**: In `internal/api/handlers.go:19-75`, `mapDomainErrorToHTTP` now routes all unmapped errors to HTTP 500 `INTERNAL_ERROR` with an opaque `"internal server error"` message. Server-side structured logs sanitize connection URIs and credential parameters (`password=***`). Furthermore, JSON decoding errors in `HandleSubmitJob`, `HandleRegisterWorker`, `HandleWorkerHeartbeat`, and `HandleReportResult` return a fixed `"malformed JSON request body"` message, preventing decoder internals or input offsets from reaching clients.
- **Regression Test**: `TestAPI_UnmappedError_SimulatedDriverError_SanitizedInternalError500`, `TestAPI_OutageMapping_503RetryAfterOpaqueBody`, `TestAPI_SubmitJob_MalformedJSON_FixedMessage` (`internal/api/api_test.go`).

### SEC-008: No Character Set or Length Validation on Worker IDs and Route Parameters
- **Status**: Low, Fixed (Slice 3d).
- **Detail**: In `internal/api/handlers.go:27-39`, `isValidIdentifier` enforces that all worker IDs, route IDs (`{id}`, `{attempt_id}`), and report request worker IDs are bounded ($\le 128$ characters) and strictly match `^[a-zA-Z0-9_-]+$`. Requests with 100 KiB identifiers, control characters, newlines, or path traversal strings (`../../`) are rejected at the API boundary with HTTP 400 `INVALID_REQUEST`.
- **Regression Test**: `TestAPI_IdentifierValidation_NegativeCases` (`internal/api/api_test.go`).

### SEC-009: HTTP Server ReadHeaderTimeout Unset
- **Status**: Low, Fixed (Slice 3d).
- **Detail**: In `internal/api/server.go:15,42`, `DefaultReadHeaderTimeout` is explicitly configured to `2 * time.Second` on `http.Server`. Connections trickling request headers beyond the 2-second timeout window are aborted by the server.
- **Regression Test**: `TestAPI_Slowloris_ReadHeaderTimeout` (`internal/api/api_test.go`).

### SEC-010: Unbounded In-Memory Collections under Sustained Load
- **Status**: Low, Accepted Risk (V1) (unauthenticated API; closes with SEC-004 in V3).
- **Detail**: `internal/storage/inmemory.go:19-25` retains all jobs, attempts, workers, and events in Go maps and slices without eviction or size caps. `internal/queue/inmemory.go:18-24` maintains an unbounded slice. A high volume of submissions will consume heap memory indefinitely.
- **Verification Step**: `TestInMemoryRepository_MemoryExhaustion_Cap` (future test simulating 100,000 job submissions asserting memory cap or backpressure rejection).

### SEC-011: Database URL Accepted as CLI Argument in Migration Binary
- **Status**: Informational, Fixed (Slice 3d).
- **Detail**: In `cmd/migrate/main.go:16-33`, the migration CLI prioritizes the `MINICLOUD_DATABASE_URL` environment variable. The `-database-url` flag is marked deprecated and emits an explicit warning stating that passing credentials via command-line flags exposes them in the system process table.
- **Regression Test**: `TestMigrateCLI_ResolveDatabaseURL_EnvironmentVariable`, `TestMigrateCLI_ResolveDatabaseURL_DeprecatedFlagWarning`, `TestMigrateCLI_ResolveDatabaseURL_MissingURL` (`cmd/migrate/main_test.go:8-61`).

### SEC-012: Worker Execution Timeout Not Clamped Above
- **Status**: Informational, Confirmed, Fixed (Slice P4-09).
- **Detail**: In `internal/worker/client.go` func `ExecuteAndReport`, the worker previously converted `assignment.TimeoutSeconds` into a `time.Duration` without upper clamping, lower clamping, or duration overflow protection. Fixed in Slice P4-09 via `ClampExecutionTimeout` in `internal/worker/client.go`, clamping values above `MaxExecutionTimeoutSeconds` (86400 s) to `MaxExecutionTimeout`, values below 1 s to `MinExecutionTimeout` (1 s), and guarding against multiplication overflow for values exceeding `time.Duration` representation limits, with `slog.Warn` logging upon clamping.
- **Regression Test**: `TestClampExecutionTimeout`, `TestWorker_ExcessiveTimeoutClamped` (`internal/worker/timeout_test.go`).

### SEC-013: Monotonic Sequence Counter Exposed in Job and Attempt IDs
- **Status**: Informational, Open (inferred from code review, unconfirmed).
- **Detail**: `internal/coordinator/service.go` func `generateID` constructs IDs using `fmt.Sprintf("%s_%d_%s", prefix, seq, hex.EncodeToString(b))`. While the 48 bits of randomness prevent brute-force guessing, the sequence counter leaks total job submission volume since coordinator boot.
- **Verification Step**: `TestCoordinator_IDLeakage` (future test asserting whether sequential counters are exposed or replaced with opaque cryptographically random identifiers).

### SEC-015: Unbounded total_slots Upper Bound in Worker Registration
- **Status**: Low, Confirmed, Fixed (Slice 3d).
- **Detail**: In `POST /v1/workers/register` (`internal/coordinator/service.go` func `RegisterWorker`), `worker.TotalSlots` is validated to ensure it falls within `[1, 1024]`. Requests with `total_slots < 1` or `total_slots > 1024` return HTTP 400 `INVALID_REQUEST`. As defense-in-depth, PostgreSQL migration 000003 enforces `chk_workers_total_slots_range CHECK (total_slots >= 1 AND total_slots <= 1024)`.
- **Regression Test**: `TestAPI_RegisterWorker_SlotsUpperLimit` (`internal/api/api_test.go`), `TestPostgresRepository_Security_WorkerCheckConstraints` (`internal/storage/postgres/security_test.go:888`), `TestSchemaInvariants_SQLViolations/WorkerSlotsRange_RejectedByCheckConstraints` (`internal/storage/postgres/migrator_test.go:481`).
- **Update (V2-0b, ADR-0020)**: before ADR-0020 the round-robin pass ignored `total_slots` (one effective slot), so a large value did not attract reservations. A worker that declares `executes_concurrently` now gets `total_slots` assignable slots, so this bound also caps its reservations and claims; reservations are further capped at 8 per worker. The resulting abuse case is SEC-068.

### SEC-016: Unbounded version String Length in Worker Registration
- **Status**: Low, Confirmed, Fixed (Slice 3d).
- **Detail**: In `POST /v1/workers/register` (`internal/coordinator/service.go` func `RegisterWorker`), `worker.Version` length is bounded to at most 64 characters (`len(worker.Version) <= 64`). Empty version strings (`""`) are explicitly allowed (defaulting to unversioned worker). As defense-in-depth, PostgreSQL migration 000003 enforces `chk_workers_version_length CHECK (length(version) <= 64)` and SQLSTATE `22001` (string truncation) is mapped to HTTP 400 `INVALID_REQUEST`.
- **Regression Test**: `TestAPI_RegisterWorker_VersionLengthLimit` (`internal/api/api_test.go`), `TestPostgresRepository_Security_WorkerCheckConstraints` (`internal/storage/postgres/security_test.go:888`), `TestSchemaInvariants_SQLViolations/WorkerVersionLength_RejectedByCheckConstraint` (`internal/storage/postgres/migrator_test.go:507`).

### SEC-017: Unbounded Slice and Unvalidated Task Types in supported_tasks
- **Status**: Low, Confirmed, Fixed (Slice 3d).
- **Detail**: In `POST /v1/workers/register` (`internal/coordinator/service.go` func `RegisterWorker`), `worker.SupportedTasks` array length is bounded to at most 16 unique tasks (duplicates are deduplicated). Individual task names are validated to ensure they are 1..64 characters in length and match `^[a-z0-9_]{1,64}$`. Empty slices are allowed (worker registers with 0 tasks). Unknown-but-well-formed task names are accepted upon registration to support rolling worker fleet upgrades. As defense-in-depth, PostgreSQL migration 000003 enforces `chk_workers_supported_tasks_count CHECK (coalesce(cardinality(supported_tasks), 0) <= 16)`.
- **Regression Test**: `TestAPI_RegisterWorker_SupportedTasksAllowlist` (`internal/api/api_test.go`), `TestPostgresRepository_Security_WorkerCheckConstraints` (`internal/storage/postgres/security_test.go:888`), `TestSchemaInvariants_SQLViolations/WorkerSupportedTasksCount_RejectedByCheckConstraint` (`internal/storage/postgres/migrator_test.go:522`).

### SEC-018: Inaccuracies and Reconstructed Test Output in Slice 3d Progress Report
- **Finding**: The slice 3d follow-up progress report contained reconstructed test output with nonexistent test names, an invalid ADR citation, and an incorrect upper limit for worker supported tasks. Furthermore, an initial remediation attempt in the findings register contained a second-order failure by mapping some nonexistent names to other nonexistent names (`TestAPI_SubmitJob_Success`, `TestAPI_JobLifecycle`, `TestService_SubmitJob_Success`, `TestWorkerAgent_SingleJobSuccess`, `TestMigrator_AppliesAllMigrations`, `TestMigrator_ConcurrentRunners_AllMigrationsAppliedOnce`).
- **Severity**: Informational
- **Category**: Process / Reporting Integrity
- **Status**: Confirmed, Remediated (Slice 3d).
- **Preconditions**: Generating progress reports or remediation summaries from memory or inference rather than cross-checking against `go test -list '.*' ./...` and filesystem paths.
- **Evidence of Inaccuracies**:
  1. **Nonexistent test names cited in prior report and remediation**:
     - `TestAPI_JobLifecycle_InMemory` (does not exist (invented in an earlier report); actual real test asserting in-memory lifecycle: `TestInMemoryRepository_JobLifecycle` in `internal/storage/inmemory_test.go:15`)
     - `TestAPI_JobLifecycle` (does not exist (invented in an earlier report); initial remediation falsely listed as real name)
     - `TestAPI_SubmitJob_Success` (does not exist (invented in an earlier report); initial remediation falsely listed as real name)
     - `TestJob_Transitions` (does not exist (invented in an earlier report); actual real tests asserting transition matrix: `TestJob_TransitionTo` in `internal/domain/transition_test.go:79`, `TestJobTransitionMatrix_AllPairs` in `internal/domain/transition_test.go:10`)
     - `TestCoordinator_Service` (does not exist (invented in an earlier report); actual real tests asserting coordinator service behavior: `TestService_WorkerLiveness_ReaperAndRecovery` in `internal/coordinator/service_test.go`, `TestService_ClaimOutcome_WorkerLacksCapacityOrUnhealthy_Released` in `internal/coordinator/service_test.go`)
     - `TestService_SubmitJob_Success` (does not exist (invented in an earlier report); initial remediation falsely listed as real name)
     - `TestAgent_Run_SingleJobSuccess` (does not exist (invented in an earlier report); actual real integration/agent tests: `TestLocalCore_MultiProcessIntegration` in `tests/integration/local_core_test.go:25`, `TestAgent_Run_WorkerUnhealthy_KeepsPollingAndHeartbeating` in `internal/worker/client_test.go:114`)
     - `TestWorkerAgent_SingleJobSuccess` (does not exist (invented in an earlier report); initial remediation falsely listed as real name)
     - `TestAPI_WorkerRegistration_Limits` (does not exist (invented in an earlier report); actual real tests asserting worker registration limits: `TestAPI_RegisterWorker_SlotsUpperLimit` in `internal/api/api_test.go`, `TestAPI_RegisterWorker_VersionLengthLimit` in `internal/api/api_test.go`, `TestAPI_RegisterWorker_SupportedTasksAllowlist` in `internal/api/api_test.go`, `TestPostgresRepository_Security_WorkerCheckConstraints` in `internal/storage/postgres/security_test.go:888`)
     - `TestMigrator_ApplyAll_CleanDatabase` (does not exist (invented in an earlier report); actual real migration tests: `TestMigrator_FreshMigrate` in `internal/storage/postgres/migrator_test.go`, `TestMigrator_IdempotentReRun` in `internal/storage/postgres/migrator_test.go`)
     - `TestMigrator_AppliesAllMigrations` (does not exist (invented in an earlier report); initial remediation falsely listed as real name)
     - `TestMigrator_ConcurrentRunners_AllMigrationsAppliedOnce` (does not exist (invented in an earlier report); actual real test asserting serialized concurrent migrators: `TestMigrator_ConcurrentMigrators_ExactlyOneApplies` in `internal/storage/postgres/migrator_test.go`)
     - `TestAPI_ReadHeaderTimeout_SlowLorisProtection` (does not exist (invented in an earlier report); actual real test: `TestAPI_Slowloris_ReadHeaderTimeout` in `internal/api/api_test.go`)
     - `TestAPI_JobNumericBounds_Validation` (does not exist (invented in an earlier report); actual real test: `TestAPI_SubmitJob_BoundaryValues` in `internal/api/api_test.go`)
     - `TestAPI_WorkerID_ValidationBounds` (does not exist (invented in an earlier report); actual real test: `TestAPI_IdentifierValidation_NegativeCases` in `internal/api/api_test.go`)
     Verification: `go test -list '.*' ./...` verifies exactly 101 tests in the repository. Every real test cited above exists and was verified by opening the test implementation to confirm the assertions it makes.
  2. **Nonexistent ADR citation**: The report cited `docs/adr/0013-worker-registration-bounds-and-rejection-codes.md` (does not exist, nonexistent path cited in earlier report). The actual repository file is `docs/adr/0013-durable-dispatch-and-coordinator-recovery.md`.
  3. **Incorrect parameter limit**: The report claimed `supported_tasks` limit was `1..32`. The real limit enforced in domain validation and database constraint `chk_workers_supported_tasks_count` is `16` (`MaxWorkerSupportedTasks = 16`).
- **Second-Order Failure & Disclosure**:
  During the initial remediation of SEC-018, the remediation text itself introduced non-existent test names into the "real name" mappings (`TestAPI_SubmitJob_Success`, `TestAPI_JobLifecycle`, `TestService_SubmitJob_Success`, `TestWorkerAgent_SingleJobSuccess`, `TestMigrator_AppliesAllMigrations`) and claimed `TestMigrator_ConcurrentRunners_AllMigrationsAppliedOnce` was a verified real name when the actual test is `TestMigrator_ConcurrentMigrators_ExactlyOneApplies`. This second-order failure was discovered by the owner's verification scan comparing all cited names against `go test -list '.*' ./...`. Every non-existent name has been corrected, verified against active test source code, and explicitly labeled.
- **Impact**: Progress reports and audit registers failed to provide verifiable, reproducible audit records. Reconstructed outputs obscure test failures or skips.
- **Root Cause**: Summarizing test execution and mapping test names from model inference or memory instead of piping raw command output to disk and verifying with `go test -list '.*' ./...`.
- **Remediation & Enforced Protocol**:
  1. All test runs MUST be redirected to a temporary file (`> /tmp/<name>.log 2>&1`).
  2. Reports MUST paste directly from the redirected file (or its head/tail) alongside exact grep counts: `grep -cE '^--- (PASS|FAIL|SKIP)' /tmp/<name>.log`.
  3. No test output, test names, or logs may be summarized, retyped, or reconstructed.
  4. Standing rule: Every cited test name must come from `go test -list '.*' ./...` and every cited path must exist in the repository filesystem.

### SEC-019: Weak Positive Control in Pool Saturation Security Test
- **Finding**: In `TestSecurity_PartD_PoolExhaustion`, the positive control for pool saturation was a weak threshold asserting that at least 10 requests had latency $\ge 0.8 \times \text{holdDuration}$. Adversarial mutation testing revealed that commenting out `time.Sleep(holdDuration)` (releasing the table lock immediately) still passed the test because normal queuing delay of 500 requests contending for 10 connections resulted in >100 requests waiting >320ms even without lock contention.
- **Severity**: Informational
- **Category**: Test Quality / Verification Rigor
- **Status**: Confirmed by mutation, Fixed (Slice 3d).
- **Affected Component**: Integration Test Suite (`tests/integration/part_d_security_test.go:45`)
- **Remediation**:
  Replaced the weak count-based control with dual rigorous controls, both of which must hold:
  1. **Primary Proof (Database Lock-Wait Sampling)**: A background admin sampler queries `pg_stat_activity` every 25ms during the hold window filtered by the coordinator pool's unique `application_name = coord_pool_<schemaName>`, asserting the maximum number of connections observed with `wait_event_type = 'Lock'` is at least `pool_size - 2` (8 out of 10).
  2. **Secondary Proof (Relative Latency Margin)**: The test runs 3 baseline 500-request batches without the lock held to calculate the median max latency; the locked run's max latency must exceed the baseline median by at least `0.25 * holdDuration` (with requests pre-spawned on a start barrier and `holdDuration = 800ms`).
- **Mutation Verification**:
  - **Mutation (i)**: Commenting out `time.Sleep(holdDuration)` failed immediately on Primary Control (`observed maximum was 0 lock-waiters, threshold >= 8`).
  - **Mutation (ii)**: Setting `holdDuration = 1ms` failed immediately on Primary Control (`observed maximum was 0 lock-waiters, threshold >= 8`).
- **Regression Test**: `TestSecurity_PartD_PoolExhaustion` (`tests/integration/part_d_security_test.go:45`).

### SEC-020: Documentation Citation Drift and Nonexistent Citations
- **Finding**: Documentation files (`README.md`, `GEMINI.md`, `CHANGELOG.md`, `docs/**/*.md`) and progress reports accumulated citation drift over time, including absolute file URI schemes (`file:` triple slash), invalid relative paths to migrations (`migrations/` instead of `internal/storage/postgres/migrations/`), legacy API route prefixes (`/api` preceding `/v1`), and fabricated or nonexistent test names.
- **Severity**: Low
- **Category**: Documentation Integrity / Tooling
- **Status**: Confirmed, Remediated by Tooling (`docs/citation-check`).
- **Affected Component**: Documentation Verification Tooling (`tests/docs/citations_test.go`, `tests/docs/citation_allowlist.txt`, `Makefile: test-docs`).
- **Evidence**: Static AST-based and regex scanning revealed invalid file URI schemes in `README.md`, incorrect migration directory path in `docs/adr/0010-migrations-policy.md`, and 7 historical nonexistent test/path citations in `docs/security/findings.md`.
- **Root Cause**: Manual maintenance of documentation without automated test verification of repository paths, test identifiers, line anchors, ADR sequences, and API routes.
- **Remediation**:
  1. Standard library test `TestCitations` in `tests/docs/citations_test.go` enforcing Rules A–F:
     - Rule A: Repository paths must exist on disk.
     - Rule B: Line number anchors must be within bounds.
     - Rule C: Test function identifiers must exist in repository test suites parsed via `go/parser`.
     - Rule D: Forbidden local file URI schemes (`file:` triple slash) and legacy route prefixes (`/api` preceding `/v1`).
     - Rule E: ADR citations must reference valid ADR numbers with zero gap sequence.
     - Rule F: Allowlist (`tests/docs/citation_allowlist.txt`) format, non-empty reasons ($\ge 15$ chars), and strict non-staleness check.
  2. Integrated `make test-docs` target into Makefile and developer documentation.
- **Regression Test**: `TestCitations` (`tests/docs/citations_test.go:695`), `TestFixtures` (`tests/docs/citations_test.go:754`).

### SEC-021: Whole-Line Exemption Scoping in Documentation Citation Checker (Rule C)
- **Finding**: In the initial implementation of Rule C (`tests/docs/citations_test.go`), checking for exemption keywords (`proposed`, `future`, `planned`, `designed not executed`, `does not exist`, `nonexistent`, `invented`) was performed across the entire line. As a result, the presence of an exemption keyword anywhere on a line inadvertently exempted all test identifiers on that line, even fabricated names in unrelated clauses or table cells.
- **Severity**: Informational
- **Category**: Test Verification Rigor / Citation Scoping
- **Status**: Confirmed by owner mutation; remediated for unrelated names; residual limitation documented
- **Affected Component**: Documentation Citation Checker (`tests/docs/citations_test.go:478-534`)
- **Evidence (Executed Owner Mutation Suite)**:
  The owner executed an adversarial mutation suite in a throwaway worktree against `docs/security/test-plan.md:93` testing the tightened clause-scoping behavior across four cases:
  1. **Separate sentence**: Appending `"Verified by TestFab_One (nonexistent). This is planned."` failed with `[RuleC] cited test "TestFab_One" does not exist`.
  2. **Semicolon clause**: Appending `"Verified by TestFab_Two (nonexistent); coverage is planned."` failed with `[RuleC] cited test "TestFab_Two" does not exist`.
  3. **Different table cell**: Appending `"| TestFab_Three (nonexistent) | planned |"` failed with `[RuleC] cited test "TestFab_Three" does not exist`.
  4. **Same clause / self-labeled**: Appending `"Verified by TestFab_Four (planned)."` passed, confirming that attaching an exemption label to the identifier within the same clause permits it by design.
- **Root Cause**: Exemption regex matching was evaluated against the entire line buffer rather than scoping to the specific table cell or sentence clause attached to the identifier.
- **Remediation**:
  1. Tightened Rule C exemption scoping in `tests/docs/citations_test.go`:
     - Lines are segmented into clauses using delimiter regex `[|;]|\. |\.\t|<br\s*/?>`, cleanly isolating markdown table cells and distinct sentences.
     - Within each clause, test identifier names are stripped (`testIdentRe.ReplaceAllString(clause, "")`) before checking for exemption keywords, preventing test names containing substrings like `Nonexistent` from self-exempting.
     - An exemption keyword only exempts test names residing in the exact same clause or table cell.
  2. Added unit test fixtures in `TestFixtures`:
     - `RuleC_SeparateClause_Fail`: Asserts that `TestFabricated_Foo (nonexistent test); planned feature` in separate clauses fails because `TestFabricated_Foo` does not inherit `planned` across clause boundaries.
     - `RuleC_ProposedExemption_Pass`: Asserts that `TestLegitimate_Future (planned)` passes when the keyword is in the same clause.
- **Residual Limitation & Operational Policy**:
  A fabricated name that carries its own exemption label in the same clause still passes by design, because a label-based static exemption cannot distinguish a real future test from a fabricated one. The exemption is a documentation convention, not a proof of legitimacy; every "planned", "future", or "proposed" test name must be human-reviewed when a milestone slice claims coverage. The two genuine labeled future tests in use today are `TestCoordinator_IDLeakage` (future test) and `TestInMemoryRepository_MemoryExhaustion_Cap` (future test); a third, `TestWorker_ExcessiveTimeoutClamped`, now exists (`internal/worker/timeout_test.go`, SEC-012, Slice P4-09) and carries no label.
- **Regression Test**: `TestFixtures/RuleC_SeparateClause_Fail`, `TestFixtures/RuleC_ProposedExemption_Pass` (`tests/docs/citations_test.go:857-888`).

### SEC-022: Duplicate CancelJob Leaks Worker Slot Permanently via Premature Finalization
<!-- label: finding -->

- **Finding**: Calling `CancelJob` a second time on a job currently in `CANCEL_REQUESTED` falls through the `else` branch in both storage backends and moves the job directly to terminal `CANCELLED`. When the worker subsequently issues `CommitAttempt`, the commit is rejected with HTTP 409 `JOB_ALREADY_TERMINAL`, but neither backend closes the `RUNNING` attempt nor frees the worker slot. In PostgreSQL, `worker_capacity` counts active attempts (`PENDING` or `RUNNING`), so `available_slots` remains 0 permanently, exhausting fleet capacity across subsequent polls.
- **Severity**: Medium
- **Category**: State Transition Logic / Concurrency Defect / Resource Exhaustion
- **Status**: Fixed in slice 4a (executed): `TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot` failed on main for memory and PostgreSQL and passes after the fix; mutation proofs in `docs/agents/handoffs/P4-4a.md`
- **Affected Component**: In-Memory and PostgreSQL Repositories (`internal/storage/inmemory.go` func `CancelJob`, `internal/storage/postgres/repository.go` func `CancelJob`)
- **Preconditions**: A job is dispatched and actively executing on a worker (`RUNNING`); a first `CancelJob` transitions the job to `CANCEL_REQUESTED`; a second `CancelJob` request arrives before the worker completes or acknowledges cancellation.
- **Reproduction Steps**:
  1. Register a 1-slot worker; submit and dispatch an `echo` job so attempt 1 enters `RUNNING`.
  2. Issue a first cancellation request: `job.State` transitions to `CANCEL_REQUESTED`.
  3. Issue a second cancellation request for the same job: `job.State` transitions to `CANCELLED` via fallback `else` branch while attempt 1 remains `RUNNING`.
  4. Worker completes execution and issues late `CommitAttempt`: coordinator rejects with HTTP 409 `JOB_ALREADY_TERMINAL` and rolls back transaction.
  5. Check worker slots: `worker_capacity.available_slots` remains 0; next poll returns HTTP 503 `NO_WORKERS_AVAILABLE`.
- **Evidence**: **executed** (E1 from `docs/agents/reviews/P4-00-evidence.txt`), plus **confirmed by code reading**.
  ```
=== E1. SEC-022 probe (executed): MINICLOUD_REVIEW_PROBE=1 go test -race -count=1 -v -run TestReviewP400_SEC022 ./tests/review/  (test DB minicloud_claude_test; URL not printed)
=== RUN   TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot
=== RUN   TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/memory
2026/10/27 14:40:41 INFO worker registered worker_id=w_probe version=v1 slots=1 supported_tasks=[echo]
    sec022_probe_test.go:60: register worker (1 slot): HTTP 200 {"heartbeat_interval_seconds":2,"status":"REGISTERED"}
2026/10/27 14:40:41 INFO job submitted and queued job_id=job_1_1db394b06001 task_type=echo state=QUEUED max_attempts=3
2026/10/27 14:40:41 INFO job dispatched to worker job_id=job_1_1db394b06001 attempt_id=att_1_814035c62de7 attempt_no=1 worker_id=w_probe policy=fifo_pull reason="claimed by polling worker with capacity"
    sec022_probe_test.go:64: poll #1: HTTP 200 {"assignment":{"job_id":"job_1_1db394b06001","attempt_id":"att_1_814035c62de7","attempt_no":1,"lease_token":"1SQNQcJITZ0mqkU-Z4Ys88h6MlJWFLyimRSximPCcbU","task_type":"echo","payload":{"message":"probe"},"timeout_seconds":60}}
2026/10/27 14:40:41 INFO job cancellation requested job_id=job_1_1db394b06001 state=CANCEL_REQUESTED
    sec022_probe_test.go:74: cancel #1: HTTP 200 {"job_id":"job_1_1db394b06001","message":"cancellation processed","state":"CANCEL_REQUESTED"}
2026/10/27 14:40:41 INFO job cancellation requested job_id=job_1_1db394b06001 state=CANCELLED
    sec022_probe_test.go:76: cancel #2: HTTP 200 {"job_id":"job_1_1db394b06001","message":"cancellation processed","state":"CANCELLED"}
2026/10/27 14:40:41 WARN rejecting result for already-terminal job job_id=job_1_1db394b06001 attempt_id=att_1_814035c62de7
    sec022_probe_test.go:80: late worker commit: HTTP 409 {"error":{"code":"JOB_ALREADY_TERMINAL","message":"job is already in a terminal state"}}
    sec022_probe_test.go:83: job A after commit: HTTP 200 {"id":"job_1_1db394b06001","task_type":"echo","payload":{"message":"probe"},"state":"CANCELLED","priority":0,"max_attempts":3,"timeout_seconds":60,"current_attempt_id":"att_1_814035c62de7","created_at":"2026-10-27T09:10:41.112698084Z","updated_at":"2026-10-27T09:10:41.118406352Z"}
    sec022_probe_test.go:87: attempts of job A: HTTP 200 {"attempts":[{"id":"att_1_814035c62de7","job_id":"job_1_1db394b06001","attempt_no":1,"worker_id":"w_probe","lease_token_hash":"e621d9ebcf05dcd155deb64931a1c7b3a0ba544f5c7903a3c418cecce697bc35","state":"RUNNING","started_at":"2026-10-27T09:10:41.115900697Z","exit_code":0,"output":""}],"job_id":"job_1_1db394b06001"}
    sec022_probe_test.go:97: workers: HTTP 200 {"workers":[{"id":"w_probe","version":"v1","status":"HEALTHY","total_slots":1,"available_slots":0,"supported_tasks":["echo"],"last_heartbeat_at":"2026-10-27T09:10:41.109979741Z","registered_at":"2026-10-27T09:10:41.109979741Z"}]}
2026/10/27 14:40:41 INFO job submitted and queued job_id=job_2_9e0a0eef31cb task_type=echo state=QUEUED max_attempts=3
    sec022_probe_test.go:114: poll #2 (job job_2_9e0a0eef31cb queued): HTTP 503 {"error":{"code":"NO_WORKERS_AVAILABLE","message":"no healthy workers with available capacity"}}
    sec022_probe_test.go:119: INVARIANT VIOLATION: job job_1_1db394b06001 is CANCELLED but attempt att_1_814035c62de7 is still RUNNING
    sec022_probe_test.go:124: SLOT LEAK: idle 1-slot worker cannot claim queued job job_2_9e0a0eef31cb: HTTP 503 {"error":{"code":"NO_WORKERS_AVAILABLE","message":"no healthy workers with available capacity"}}
=== RUN   TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres
2026/10/27 14:40:41 INFO worker registered worker_id=w_probe version=v1 slots=1 supported_tasks=[echo]
    sec022_probe_test.go:60: register worker (1 slot): HTTP 200 {"heartbeat_interval_seconds":2,"status":"REGISTERED"}
2026/10/27 14:40:41 INFO job submitted and queued job_id=job_3_527689fa5dc1 task_type=echo state=QUEUED max_attempts=3
2026/10/27 14:40:41 INFO job dispatched to worker job_id=job_3_527689fa5dc1 attempt_id=att_job_3_527689fa5dc1_1 attempt_no=1 worker_id=w_probe policy=fifo_pull reason="claimed by polling worker with capacity"
    sec022_probe_test.go:64: poll #1: HTTP 200 {"assignment":{"job_id":"job_3_527689fa5dc1","attempt_id":"att_job_3_527689fa5dc1_1","attempt_no":1,"lease_token":"amvy56zuUB2APPA9-p0j_OlOHTyJ6bKD8JQrH9i0jK0","task_type":"echo","payload":{"message":"probe"},"timeout_seconds":60}}
2026/10/27 14:40:41 INFO job cancellation requested job_id=job_3_527689fa5dc1 state=CANCEL_REQUESTED
    sec022_probe_test.go:74: cancel #1: HTTP 200 {"job_id":"job_3_527689fa5dc1","message":"cancellation processed","state":"CANCEL_REQUESTED"}
2026/10/27 14:40:41 INFO job cancellation requested job_id=job_3_527689fa5dc1 state=CANCELLED
    sec022_probe_test.go:76: cancel #2: HTTP 200 {"job_id":"job_3_527689fa5dc1","message":"cancellation processed","state":"CANCELLED"}
2026/10/27 14:40:41 WARN rejecting result for already-terminal job job_id=job_3_527689fa5dc1 attempt_id=att_job_3_527689fa5dc1_1
    sec022_probe_test.go:80: late worker commit: HTTP 409 {"error":{"code":"JOB_ALREADY_TERMINAL","message":"job is already in a terminal state"}}
    sec022_probe_test.go:83: job A after commit: HTTP 200 {"id":"job_3_527689fa5dc1","task_type":"echo","payload":{"message":"probe"},"state":"CANCELLED","priority":0,"max_attempts":3,"timeout_seconds":60,"current_attempt_id":"att_job_3_527689fa5dc1_1","created_at":"2026-10-27T14:40:41.556294+05:30","updated_at":"2026-10-27T14:40:41.603219+05:30"}
    sec022_probe_test.go:87: attempts of job A: HTTP 200 {"attempts":[{"id":"att_job_3_527689fa5dc1_1","job_id":"job_3_527689fa5dc1","attempt_no":1,"worker_id":"w_probe","lease_token_hash":"d62a6acd3d483bba2f045158447fadde2998c5ec273800db26a59046a17bc3c2","state":"RUNNING","started_at":"2026-10-27T14:40:41.589419+05:30","exit_code":0,"output":""}],"job_id":"job_3_527689fa5dc1"}
    sec022_probe_test.go:97: workers: HTTP 200 {"workers":[{"id":"w_probe","version":"v1","status":"HEALTHY","total_slots":1,"available_slots":0,"supported_tasks":["echo"],"last_heartbeat_at":"2026-10-27T14:40:41.547834+05:30","registered_at":"2026-10-27T14:40:41.547834+05:30"}]}
    sec022_probe_test.go:109: SQL: worker_capacity.available_slots=0, active attempts on terminal jobs=1
2026/10/27 14:40:41 INFO job submitted and queued job_id=job_4_fda8c600b9b5 task_type=echo state=QUEUED max_attempts=3
    sec022_probe_test.go:114: poll #2 (job job_4_fda8c600b9b5 queued): HTTP 503 {"error":{"code":"NO_WORKERS_AVAILABLE","message":"no healthy workers with available capacity"}}
    sec022_probe_test.go:119: INVARIANT VIOLATION: job job_3_527689fa5dc1 is CANCELLED but attempt att_job_3_527689fa5dc1_1 is still RUNNING
    sec022_probe_test.go:124: SLOT LEAK: idle 1-slot worker cannot claim queued job job_4_fda8c600b9b5: HTTP 503 {"error":{"code":"NO_WORKERS_AVAILABLE","message":"no healthy workers with available capacity"}}
--- FAIL: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot (0.62s)
    --- FAIL: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/memory (0.02s)
    --- FAIL: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.60s)
FAIL
FAIL	github.com/BlaZe08-Dev/Minicloud/tests/review	0.646s
FAIL
  ```
  Code reading confirms:
  In the pre-fix implementation of `CancelJob` in `internal/storage/inmemory.go` and `internal/storage/postgres/repository.go`, cancellation evaluates:
  ```go
  if job.State == domain.StateQueued {
      targetState = domain.StateCancelled
      eventType = domain.JobEventCancelled
  } else if job.State == domain.StateRunning {
      targetState = domain.StateCancelRequested
      eventType = domain.JobEventCancelRequested
  } else {
      targetState = domain.StateCancelled
      eventType = domain.JobEventCancelled
  }
  ```
  Neither repository checks for `job.State == domain.StateCancelRequested`. Fallback `else` transitions the job to `StateCancelled`, which `internal/domain/transition.go:20` permits (`StateCancelRequested -> StateCancelled`).
  When worker completes, `CommitAttempt` returns `ErrJobAlreadyTerminal` (`internal/storage/postgres/repository.go` and `internal/storage/inmemory.go` func `CommitAttempt`) before modifying attempt state, rolling back the transaction. The attempt remains `RUNNING`, holding `available_slots = 0` in `worker_capacity` indefinitely.
- **Impact**: Fleet-wide worker slot exhaustion (Denial of Service). Any client reaching the unauthenticated API (SEC-004) can issue two cancellation requests per running job to permanently strand worker capacity. In PostgreSQL mode, this slot leak is durable across coordinator restarts.
- **Root Cause**:
  1. `CancelJob` omits explicit branch for `CANCEL_REQUESTED`, falling into the `else` branch and prematurely cancelling the job.
  2. `CommitAttempt` on a terminal job returns early without closing the attempt and freeing the worker slot.
- **Authorized Fix (Scheduled for Slice 4a)**:
  1. Handle duplicate cancel on `CANCEL_REQUESTED` as an idempotent no-op returning HTTP 200 with `state: "CANCEL_REQUESTED"` and message `"cancellation processed"` (same body as initial cancel, no status code change).
  2. In `CommitAttempt` on a terminal job, close the attempt strictly if still in `RUNNING` (set attempt state to `CANCELLED` if job is `CANCELLED`, or `LOST` otherwise) and release the worker capacity slot in the same transaction as the rejection, record a diagnostic event, and return HTTP 409 `JOB_ALREADY_TERMINAL` (the single stored result stands, an attempt already terminal is never overwritten, and the worker treats HTTP 409 as final without retry).
  3. The regression test is the audit probe `TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot` (audit probe, executed on `agent/claude/P4-00-review`; regression in slice 4a), to be cherry-picked from branch `agent/claude/P4-00-review` in slice 4a and moved into the normal test tree.
- **Regression Test**: `TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot` (audit probe, executed on `agent/claude/P4-00-review`; regression in slice 4a). Conformance test: `TestConformance_CancelJob_IdempotentCancelRequested` (planned test, since executed in slice 4a).

---

### SEC-023: TestMigrator_PreExistingInvalidRow_ValidationFails Missing _test Database Name Guard

- **Finding**: `TestMigrator_PreExistingInvalidRow_ValidationFails` had no `_test` database-name guard. If `MINICLOUD_TEST_DATABASE_URL` pointed at the dev database, it would create a schema there, run migrations and drop it; every other Postgres test helper refuses such names with `SAFETY VIOLATION`.
- **Severity**: Low
- **Category**: Test Safety Guardrails / Database Isolation
- **Status**: Resolved by P4-T1 (PR #26, merge 9fbbbcf); confirmed by code reading of the guard and the test
- **Affected Component**: PostgreSQL Migrator Tests (`internal/storage/postgres/migrator_test.go` func `TestMigrator_PreExistingInvalidRow_ValidationFails`)
- **Preconditions**: `MINICLOUD_TEST_DATABASE_URL` is set pointing to a database whose name does not end in `_test` (such as the development database `minicloud`).
- **Reproduction Steps**:
  1. Set `MINICLOUD_TEST_DATABASE_URL` pointing to a database name not ending in `_test` (e.g. `minicloud_noguard_probe`).
  2. Run `go test -v -race -run TestMigrator_PreExistingInvalidRow_ValidationFails ./internal/storage/postgres`.
  3. Observe that unlike other Postgres tests which fail immediately with `SAFETY VIOLATION: refusing to run test against database...`, this test attempts to connect directly to the database without validating the `_test` suffix.
- **Evidence**: Executed plus confirmed by code reading of `internal/storage/postgres/migrator_test.go` func `TestMigrator_PreExistingInvalidRow_ValidationFails`.
  When pointing tests at a database name not ending in `_test` (`minicloud_noguard_probe`), 23 `SAFETY VIOLATION` stops occurred across the suite, but `TestMigrator_PreExistingInvalidRow_ValidationFails` reached the connection step without a safety check:
  ```
  --- FAIL: TestMigrator_PreExistingInvalidRow_ValidationFails (0.01s)
      migrator_test.go:555: failed to connect to test database: failed to connect to `user=postgres database=minicloud_noguard_probe`: 127.0.0.1:5433 (127.0.0.1): server error: FATAL: database "minicloud_noguard_probe" does not exist (SQLSTATE 3D000)
  ```
- **Impact**: If `MINICLOUD_TEST_DATABASE_URL` pointed at the development database `minicloud`, the test would connect, create a `test_migrator_pre_existing_*` schema there, run migrations and drop it. While impact is limited to its own temporary schema, it breaks the invariant guardrail promised in `docs/testing-postgres.md`.
- **Root Cause**: `TestMigrator_PreExistingInvalidRow_ValidationFails` directly calls `pgx.Connect(ctx, testURL)` after checking `testURL == ""` without extracting the database name or asserting that `strings.HasSuffix(dbName, "_test")`.
- **Resolution**: Resolved by P4-T1 (PR #26, merge 9fbbbcf); confirmed by code reading of the guard and the test. `TestMigrator_PreExistingInvalidRow_ValidationFails` now parses `MINICLOUD_TEST_DATABASE_URL` with `pgx.ParseConfig` and asserts `isTestDatabaseName(cfg.Database)`, failing immediately with `SAFETY VIOLATION: refusing to run test against database...` if the name does not end in `_test`. Statically guarded by `TestEveryTestURLConsumerHasNameGuard` in `internal/storage/postgres/dbname_guard_test.go`.
- **Regression Test**: `TestMigrator_PreExistingInvalidRow_ValidationFails` (`internal/storage/postgres/migrator_test.go` func `TestMigrator_PreExistingInvalidRow_ValidationFails`).

---

### SEC-024: Evaluation of Terminal Job State Precedes Attempt Lease Token Check in CommitAttempt

- **Finding**: In `CommitAttempt`, evaluating job terminality (step 1 of 409 evaluation order) occurs before validating the worker's attempt lease token or worker ID (step 3). If a caller issues a result commit for an already-terminal job naming the active running attempt, the attempt is transitioned to `LOST` or `CANCELLED`, its worker slot is freed, and a `DIAGNOSTIC_LATE_RESULT` event is recorded, even if the commit request provided an invalid lease token or worker mismatch.
- **Severity**: Informational (within SEC-004 accepted risk)
- **Category**: Authorization / API Evaluation Order
- **Status**: Fixed in V3-2d (PR #153 `73c8d70`, ADR-0025 Section 6.6, AM-1; applies in `off` and `on` modes).
- **Affected Component**: In-Memory & PostgreSQL Repositories (`internal/storage/inmemory.go` func `CommitAttempt`, `internal/storage/postgres/repository.go` func `CommitAttempt`, `docs/adr/0014-lease-model-and-expiry.md`)
- **Preconditions**: A job has already reached a terminal state (`CANCELLED`, `SUCCEEDED`, `FAILED`), its current attempt is still `RUNNING`, and an unauthenticated caller submits a `CommitAttempt` request referencing that job and attempt.
- **Reproduction Steps**:
  1. Submit and dispatch a job to a worker. Transition the job to a terminal state (e.g. via cancellation).
  2. Issue `CommitAttempt` specifying the running attempt ID, but with an invalid lease token or unassigned worker ID.
  3. Observe that `CommitAttempt` returns HTTP 409 `JOB_ALREADY_TERMINAL`, transitions the running attempt to `CANCELLED`/`LOST`, frees the worker capacity slot, and records a `DIAGNOSTIC_LATE_RESULT` event before checking token validity.
- **Impact**: Bounded by SEC-004 (unauthenticated HTTP API). Because the job is already terminal, closing the stranded `RUNNING` attempt and freeing the worker slot prevents permanent cluster slot leaks (SEC-022 remediation). The stored result of the job is never overwritten, and diagnostic event insertion is idempotent (capped at 1 per attempt by a NOT EXISTS check under the job row lock in PostgreSQL and a loop check in memory; the partial unique index idx_job_events_unique_diagnostic_late_result is planned for migration 000004 in slice 4b).
- **Remediation**: Documented in `docs/adr/0014-lease-model-and-expiry.md` as an accepted evaluation order under SEC-004. In V3, when worker authentication/mTLS is introduced, token/credential validation will precede state inspection.
- **Verification / Regression Test**: `TestAudit_Point4a_CommitTerminalJob_WrongAttemptID_And_WrongToken` in `tests/review/audit_attacks_test.go` (audit probe executed on `agent/gemini/P4-4a-review`).

---

### SEC-025: Lease-Expired Check Preceding Token Check Discloses Sweep State

- **Finding**: In `CommitAttempt` and `RenewLease`, evaluating lease expiration occurs before validating the attempt lease token. Because PostgreSQL attempt IDs are deterministically generated as `att_<jobID>_<attemptNo>`, an unauthenticated caller with knowledge of a job ID can determine whether an attempt was swept and expired.
- **Severity**: Low (orchestrator decision; see docs/phase4-plan.md section 'Orchestrator decisions recorded for Phase 4 implementation'; sources: builder findings F-4b-1 [Informational] & F-4b-2 [Low], auditor finding F-4b-A4 [Informational]; bounded by SEC-004 accepted risk until V3)
- **Category**: Authorization / Information Disclosure
- **Status**: Fixed in V3-2d (PR #153 `73c8d70`) and V3-2c (PR #155 `35709ca`). `TestConformance_LeaseTokenFirst`, `TestMTLS_CrossNodeBinding`.
- **Affected Component**: In-Memory & PostgreSQL Repositories (`internal/storage/inmemory.go`, `internal/storage/postgres/leases.go`, `internal/storage/postgres/repository.go`)
- **Preconditions**: An unauthenticated network caller knows or guesses a `job_id` and targets attempt number 1 (`att_<jobID>_1`).
- **Impact**: Bounded by SEC-004. An attacker can observe when an attempt has transitioned to `LOST` by the sweeper, but cannot overwrite results or alter job state without a valid token.
- **Remediation**: At V3, implement cryptographic or random attempt IDs (SEC-013) and enforce authentication/token validation before revealing state.
- **Verification**: Confirmed by code reading during Slice P4-4b review (builder findings F-4b-1 & F-4b-2, auditor finding F-4b-A4). The 4b auditor reported executing a throwaway probe that was not preserved in any branch and was not independently reproduced.

---

### SEC-026: Sweeper Default Branch Skips Unexpected Job States Without Freeing Worker Slot

- **Finding**: In the lease sweeper logic (`applySweep` in `internal/storage/postgres/leases.go` and `sweepAttemptLocked` in `internal/storage/inmemory.go`), if an expired running attempt is found under a job in an unexpected state (`QUEUED`, `SUBMITTED`, or `RETRYING`), the `default:` branch returns `nil, nil` (counting `SkippedChanged`). The sweeper rolls back without marking the attempt `LOST` or releasing the allocated worker capacity slot.
- **Severity**: Informational (orchestrator decision; see docs/phase4-plan.md section 'Orchestrator decisions recorded for Phase 4 implementation'; sources: builder finding F-4b-3 [Low], auditor finding F-4b-A3 [Minor])
- **Category**: Storage / Sweeper Robustness
- **Status**: Open (confirmed by code reading in P4-4b review)
- **Affected Component**: In-Memory & PostgreSQL Repositories (`internal/storage/inmemory.go`, `internal/storage/postgres/leases.go`)
- **Preconditions**: A corrupted or inconsistent database state where a job is in `QUEUED`, `SUBMITTED`, or `RETRYING` while having an active `RUNNING` attempt whose lease expired. Unreachable through the normal state machine API.
- **Impact**: If reached via out-of-band database mutation, the attempt remains `RUNNING` and permanently occupies a worker slot.
- **Remediation**: In Slice 4d / Phase 4 follow-up, close any expired attempt under unexpected job states as `LOST` and release the worker capacity slot.
- **Verification**: Confirmed by code reading during P4-4b review (builder finding F-4b-3, auditor finding F-4b-A3).

---

### SEC-027: RenewLease Takes Job Row Lock Before Attempt Lease Token Check

- **Finding**: `POST /v1/jobs/{id}/attempts/{attempt_id}/renew` (`RenewLease`) locks the job row (`SELECT ... FOR UPDATE` in PostgreSQL or repo lock in memory) before validating the attempt lease token or worker ID.
- **Severity**: Low (orchestrator decision; see docs/phase4-plan.md section 'Orchestrator decisions recorded for Phase 4 implementation'; bounded by SEC-004 accepted risk until V3)
- **Category**: Denial of Service / Lock Contention
- **Status**: Fixed in V3-2d (PR #153 `73c8d70`, applies in `off` and `on` modes). `TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock` (`internal/storage/postgres/lease_token_first_lock_test.go`).
- **Affected Component**: In-Memory & PostgreSQL Repositories (`internal/storage/inmemory.go`, `internal/storage/postgres/leases.go`, `internal/api/handlers.go`)
- **Preconditions**: An unauthenticated network caller submits rapid renew requests referencing a valid job ID and attempt ID with invalid tokens.
- **Impact**: Unauthenticated requests acquire the row-level lock on the target job, momentarily serializing against legitimate worker renewals or result commits for that job.
- **Remediation**: Revisit at V3 together with SEC-024 when worker authentication/mTLS is introduced, placing token/credential verification prior to acquiring database row locks.
- **Verification**: Confirmed by code reading during P4-4c-a (builder finding F-4c-a-1 in P4-4c-a handoff, agreed by auditor in review).

---

### SEC-028: Outage and Startup Grace State is Process-Local

- **Finding**: The coordinator's lease sweeper startup grace period and database outage grace window are maintained in process-local memory. If multiple coordinator instances are run against the shared database, each maintains independent grace state.
- **Severity**: Informational (orchestrator decision; see docs/phase4-plan.md section 'Orchestrator decisions recorded for Phase 4 implementation'; source: builder finding F-4c-a-3 [Low] in P4-4c-a handoff, agreed by auditor in review)
- **Category**: Architecture / Multi-Coordinator Distributed State
- **Status**: Open (confirmed by code reading in P4-4c-a review)
- **Affected Component**: Coordinator Sweeper Service (`internal/coordinator/sweeper.go`)
- **Preconditions**: Multiple coordinator processes running against the same database (V3 roadmap).
- **Impact**: In V1, only a single coordinator process is supported (ADR-0004). With multiple coordinators, a newly started coordinator instance would be in startup grace while an existing coordinator is actively sweeping, or one coordinator could experience an outage window while another does not.
- **Remediation**: Revisit when multi-coordinator high availability is designed in future milestones, persisting sweeper grace state or electing an active sweeper leader.
- **Verification**: Confirmed by code reading during P4-4c-a (builder finding F-4c-a-3 in P4-4c-a handoff, agreed by auditor in review).

---

### SEC-059: renewalInterval Lacks Explicit Multiplication Overflow Guard on LeaseDurationSeconds
- **Severity**: Informational
- **Status**: Open (confirmed by code reading in Slice P4-09).
- **Affected Component**: Worker Client (`internal/worker/client.go` func `renewalInterval`)
- **Detail**: In `internal/worker/client.go` func `renewalInterval`, the renewal interval is computed via `min(max(time.Duration(a.LeaseDurationSeconds)*time.Second/3, MinRenewalInterval), DefaultRenewalInterval)` using constants `MinRenewalInterval = time.Second` (1 s) and `DefaultRenewalInterval = 10 * time.Second` (10 s). The returned interval is ALWAYS inside `[MinRenewalInterval, DefaultRenewalInterval]` (`[1s, 10s]`), even when the multiplication `time.Duration(a.LeaseDurationSeconds)*time.Second` overflows in 64-bit integer arithmetic; an overflow can only give a wrong in-bounds value (e.g. negative duration clamped up to `MinRenewalInterval` (1 s) rather than capped at `DefaultRenewalInterval` (10 s)).
- **Verification Step**: Add explicit integer overflow guard in `renewalInterval` or table-driven test for `math.MaxInt64` lease duration.

---

### SEC-060: pollWork Lacks io.LimitReader on Coordinator HTTP Response Body
- **Severity**: Low
- **Status**: Fixed (Slice P4-10).
- **Affected Component**: Worker Coordination Client (`internal/worker/client.go` func `pollWork`)
- **Detail**: In `internal/worker/client.go` func `pollWork`, both `json.NewDecoder(resp.Body).Decode` calls (decoding `errEnvelope` when `resp.StatusCode == http.StatusServiceUnavailable` (HTTP 503) and decoding `res.Assignment` on HTTP 200) were unbounded, reading directly from `resp.Body` without `io.LimitReader`. In contrast, other HTTP response paths in `internal/worker/client.go` already used `io.LimitReader`: `renewOnce` reads up to 64 KiB (`io.LimitReader(resp.Body, 64<<10)`) and `reportResult` reads up to 4096 bytes (`io.LimitReader(resp.Body, 4096)`). Fixed in Slice P4-10 by wrapping both decodes in `io.LimitReader(resp.Body, MaxPollResponseBytes)` with named constant `MaxPollResponseBytes = 6*executor.MaxPayloadSizeBytes + 64*1024` (448 KiB / 458752 bytes, accounting for writeJSON HTML escaping of task payloads up to 64 KiB).
- **Verification Step**: Tested in `TestPollWork_OversizedResponseRejected`, `TestPollWork_MaxLegalAssignmentAccepted`, `TestPollWork_MaxLegalAssignmentEscapedAccepted`, and `TestPollWork_NullAssignmentRejected` (`internal/worker/hardening_test.go`).

---

### SEC-061: Unvalidated JobID and AttemptID String Interpolation in Worker Request URLs
- **Severity**: Informational
- **Status**: Fixed (Slice P4-10).
- **Affected Component**: Worker Coordination Client (`internal/worker/client.go` func `renewOnce`, func `reportResult`)
- **Detail**: In `internal/worker/client.go` func `renewOnce` and func `reportResult`, the worker constructed request URLs using `fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/renew", a.cfg.CoordinatorURL, asg.JobID, asg.AttemptID)` and `fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/result", a.cfg.CoordinatorURL, jobID, attemptID)` without URL-escaping `asg.JobID` / `jobID` or `asg.AttemptID` / `attemptID`. Fixed in Slice P4-10 by escaping both identifiers with `url.PathEscape`.
- **Verification Step**: Tested in `TestWorker_URLPathEscaping_RenewAndReport` (`internal/worker/hardening_test.go`).

---

### SEC-062: Older Environment Helpers Silently Fall Back to Default on Malformed Value
- **Severity**: Low
- **Status**: Fixed in P4-16 (PR #46).
- **Affected Component**: Configuration / Environment (`internal/config/config.go` func `getIntEnv`, func `getDurationEnv`)
- **Detail**: The older environment variable parsing helpers in `internal/config/config.go` (`getIntEnv` and `getDurationEnv`) silently fell back to their `defaultVal` parameter when `os.Getenv(key)` returned a non-empty string that failed `strconv.Atoi` or `time.ParseDuration`. Typos in existing configuration variables (for example `MINICLOUD_PORT=8080a` or `MINICLOUD_HEARTBEAT_INTERVAL=5sec`) were silently discarded at startup, running the service with defaults rather than raising a startup configuration error.
- **Remediation**: Fixed in P4-16 (PR #46). `getIntEnv` and `getDurationEnv` now return `(value, error)`: unset or empty gives the default, a value that does not parse (overflow included) is an error. New `getPositiveIntEnv` and `getPositiveDurationEnv` also reject zero and negative values. `LoadCoordinatorConfig` and `LoadWorkerConfig` return the error, and `cmd/coordinator/main.go` and `cmd/worker/main.go` log it and exit with status 1.
- **Regression Tests**: `TestGetIntEnv_Table`, `TestGetPositiveIntEnv_Table`, `TestGetDurationEnv_Table`, `TestGetPositiveDurationEnv_Table`, `TestLoadCoordinatorConfig_OldVariablesRejectBadValue` and `TestLoadWorkerConfig_OldVariablesRejectBadValue` (`internal/config/env_helpers_test.go`); `TestStartup_BadEnvStopsProcess` (`tests/integration/startup_env_test.go`, real coordinator and worker binaries exit non-zero and name the variable). Source: `docs/agents/handoffs/P4-16.md`.

---

### SEC-063: Submit Endpoint Flood Under Unauthenticated API
- **Severity**: Low
- **Status**: Fixed in V3-2b & V3-2e (PR #154 `3d900a4`, PR #156 `f334c32`). Tests: `TestLimits_RateLimit_BurstRecoveryAndIsolation`, `TestLimits_OpenJobLimits_ClientAndGlobal` (`internal/api/limits_test.go`), `TestPostgres_OpenJobLimitRace_ClientStrict` (`internal/storage/postgres/limits_test.go`).
- **Affected Component**: HTTP API / Coordinator (`internal/api/handlers.go` func `HandleSubmitJob`, `internal/coordinator/assignment_loop.go`)
- **Detail**: The submit endpoint (`POST /v1/jobs`) is unauthenticated (SEC-004) so a client can flood it. In ADR-0017 note 26 (audit finding F-5c-1), an executed load run on PostgreSQL under `-race` with 8 polling workers showed that an unthrottled flood of 385 submits/s gave 6.6 passes/s, with worker poll latency p50 138 ms and p99 325 ms (paced submits at 2 x 10 submits/s ran with 22 ms p50 and 99 ms p99). Coalescing via a trigger channel buffer of one bounds passes by pass execution cost rather than submit arrival rate. No throttle is added in V1. Revisit after the V2 benchmark.
- **Verification Step**: Revisit after V2 benchmark generator (ADR-0017 note 26).

---

### SEC-064: Integer Shift Overflow in ComputeBackoffWithJitter (F-5c2-1)
- **Severity**: Medium
- **Status**: Fixed in P4-14 (PR #42).
- **Affected Component**: Worker Client (`internal/worker/client.go` func `ComputeBackoffWithJitter`)
- **Detail**: Audit finding F-5c2-1: `ComputeBackoffWithJitter` returned 0 s from 64 consecutive failures due to integer shift overflow (`multiplier := 1 << (failureCount - 1)`), so the work poll loop would poll in a tight loop after 90 to 180 s (1.5 to 3 minutes) of consecutive failures (poll constants base 200 ms, max 3 s, jitter 0.5 to 1.0, 16x cap: first 5 sleeps sum to 3.0–6.0 s, 58 capped sleeps at 1.5–3.0 s: 3.0 + 58×1.5 = 90 s, 6.0 + 58×3.0 = 180 s). In Go, shifting a 64-bit signed integer by 63 yields a negative integer, and shifting by 64 or more yields 0. This negative multiplier bypassed `if multiplier > 16`, causing backoff to calculate as 0 s.
- **Severity Reason**: In a sustained network or coordinator outage, `consecutiveFailures` in the poll loop increases indefinitely (64+ poll failures); the worker then enters a tight polling loop sleeping 0 s after 90 to 180 s (1.5 to 3 minutes) of consecutive poll failures, consuming 100% CPU on the worker process and hammering coordinator endpoints during outage recovery. The renewal loop has its own, separately computed figure (below); the two ranges are not combined.
- **Exposed Callers**:
  - Work poll loop (`Agent.Run`, both `ErrServiceUnavailable` and generic error branches in `internal/worker/client.go`, call sites at lines 197 and 202 on main at d7a397c): base `IdlePollInterval` (200 ms), cap `MaxPollBackoff` (3 s). Exposure 90 to 180 s, as derived above.
  - Lease renewal loop (`renewLoop`, call site `wait = min(ComputeBackoffWithJitter(failures, renewBackoffBase, interval), interval)` at line 549): base `renewBackoffBase` (1 s), cap `interval`, which `renewalInterval` clamps to [1 s, 10 s] (10 s for the default 30 s lease). Computed for `interval` = 10 s on the pre-fix function (confirmed by code reading, not executed): the first five sleeps are 1, 2, 4, 8 and 10 s scaled by jitter in [0.5, 1.0), 12.5 to 25 s in total, then 58 sleeps of 5 to 10 s, so the sleep reaches 0 s after 302.5 to 605 s of consecutive renewal failures at that interval. The figure depends on `interval`. The loop also stops when the attempt is declared lost or the task ends; that bound was not analysed here.
  - Result delivery (`deliverResult` in `internal/worker/client.go`) is not exposed: retries are bounded by `ResultDeliveryBudget = 60 * time.Second`, exhausting the budget after approximately 40 retries at fastest jitter, well before reaching 64 failures.
- **Remediation**: Fixed in P4-14 (PR #42) by introducing a pre-shift clamp on `failureCount`:
  ```go
  if failureCount > 5 {
      failureCount = 5
  }
  multiplier := 1 << (failureCount - 1)
  ```
  This guarantees `multiplier` is strictly in `{1, 2, 4, 8, 16}` for all `failureCount >= 1` up to `math.MaxInt`, preserving exact doubling growth for counts 1..5, capping at 16x without overflow, and guaranteeing backoff is strictly positive (`> 0`) and never exceeds `max`.
- **Regression Tests**: `TestComputeBackoffWithJitter_Table`, `TestComputeBackoffWithJitter_Property`, and `TestComputeBackoffWithJitter_CallerSettings` in `internal/worker/client_test.go`.

---

### SEC-065: Mixed Clocks Between Coordinator Process and Database (ADR-0017 Note 14)
- **Severity**: Low
- **Status**: Accepted Risk (V1) (confirmed by code reading); Revisited in V3-4e2 (`[Decided: V3-4e2]`, ADR-0027 AM-5).
- **Affected Component**: Coordinator Service & Storage (`internal/coordinator/service.go` func `SubmitJob`, `internal/storage/postgres/repository.go`)
- **Detail**: Mixed clocks (ADR-0017 implementation notes): `jobs.created_at` is stamped by the coordinator process clock while decisions use the database clock. In PostgreSQL, `jobs.not_before` is computed from the database clock (`CommitAttempt` and `SweepExpiredLeases` read `clock_timestamp()`), so only `created_at` mixes the clocks there. Harmless on one host; accepted for V1; requirement for V3 multi-machine operation. `[Decided: V3-4e2]` (ADR-0027 AM-5): revisited for V3-4; harmless while the coordinator and PostgreSQL share one machine; reopen if they are separated. No code change in V1 or V3-4.
- **Verification Step**: Revisit during V3 multi-machine coordinator implementation (ADR-0017 note 14).

---

### SEC-066: Raw Database Errors in Coordinator Logs
- **Severity**: Low (orchestrator decision: the leak is host, port, user and database name only, no credential, and needs access to the logs). The P4-22 handoff rated it "medium"; that rating was not adopted.
- **Status**: Fixed in P4-22 (PR #50). Evidence label: **executed** (red on the unfixed tree, `docs/agents/handoffs/P4-22-evidence/repro-red.log`).
- **Affected Component**: Coordinator logging (`internal/coordinator/assignment_loop.go`, `internal/coordinator/assignment.go`, `internal/coordinator/sweeper.go`, `internal/api/handlers.go`, `cmd/coordinator/main.go`)
- **Detail**: When the database was unreachable, the coordinator logged the full pgx v5 connect error (user, database, host, port and dial detail) at WARN from the lease sweeper ("lease sweeper tick failed"), the assignment pass ("assignment pass failed") and the poll-time pass refresh ("assignment pass refresh failed"), and at ERROR from the HTTP path ("database outage or connection failure", "readiness probe failed", "internal server error") and from startup. Anyone who can read coordinator logs (log shipping, shared terminals, CI artefacts) could learn the database host, port, user and name. The leak was not specific to `round_robin`: the sweeper runs under every policy and logged the same line; that `make test-outage` LeakScan passed before on `fifo_pull` is consistent with timing and is **inferred**, not verified.
- **Remediation**: Fixed in P4-22 (PR #50) at the log boundary with `internal/logsafe`: `logsafe.Class(err)` returns a label from a closed set, never error text, and every site above logs only that label. Error values, HTTP statuses, grace counting and retry classification are unchanged, because the 503 versus 500 decision reads the error text. The earlier regex sanitizer was removed.
- **Not covered**: `cmd/migrate` and worker log lines still print raw errors (open questions in the P4-22 handoff).
- **Regression Tests**: `TestLogsafe_Class_RealPgxConnectErrors`, `TestLogsafe_Class_ServerAndDomainErrors`, `TestLogsafe_Class_NeverEchoesInput` (`internal/logsafe/logsafe_test.go`); `TestLogSafe_AssignmentPassFailed_LogsClassOnly`, `TestLogSafe_AssignmentPassRefreshFailed_LogsClassOnly`, `TestLogSafe_LeaseSweeperTickFailed_LogsClassOnly` (`internal/coordinator/logsafe_sites_test.go`); `TestLogSafe_APISites_LogClassOnly_StatusUnchanged` (`internal/api/logsafe_sites_test.go`); `TestFault_DBOutage_RoundRobin_CoordinatorLogsNoDBDetail`, `TestFault_CoordinatorStartup_DBUnreachable_LogsNoDBDetail`, `TestFault_CoordinatorLogLeakScanner_PositiveControl` (`tests/faultinject/logleak_test.go`). The existing `TestSecurity_PartD_LeakScan` (`tests/integration/part_d_security_test.go`) is kept unchanged. Source: `docs/agents/handoffs/P4-22.md`.

---

### SEC-068: One Registration Can Hold Several Round-Robin Reservations (ADR-0020)
- **Severity**: Low (within SEC-004).
- **Status**: Fixed for `MINICLOUD_AUTH_MODE=on` in V3-2c (PR #155 `35709ca`); `off` remains loopback-only. Tests: `TestMTLS_Vectors`, `TestMTLS_CrossNodeBinding` (`internal/api/enroll_test.go`).
- **Affected Component**: Worker registration (`internal/api/handlers.go` func `HandleRegisterWorker`) and the round-robin pass (`internal/storage/inmemory_assignment.go`, `internal/storage/postgres/assignment.go`).
- **Preconditions**: network access to the unauthenticated API (SEC-004; the default bind is `127.0.0.1`).
- **Detail**: ADR-0020 makes a worker that declares `executes_concurrently` eligible while active attempts plus live reservations are below `total_slots`. One registration with 1024 declared slots can therefore take every round-robin decision left once honest workers are full. It holds at most `domain.MaxReservationsPerWorker` (8) live reservations; one that polls once and then stops makes at most 8 jobs lapse per accept window, and each job still reaches the lapse fallback within `MAX_LAPSES x (window + interval)`. A client that keeps polling claims its reservations and can hold up to `total_slots` attempts, each reaped to `LOST` after its lease and counted against `max_attempts`: the same exposure any poller already has under `fifo_pull`, and that many sybil registrations already had under `round_robin`.
- **Remediation**: bounded, not closed: the reservation cap (ADR-0020 Section 2.5), SEC-015, `max_attempts`. Closed by worker authentication (V3-2).
- **Regression Tests**: `TestConformance_Assign_ReservationCapPerWorker` (both repositories), `TestAbuse_Register_LargeDeclaredSlots_ReservationCap` (both backends), `TestAbuse_Register_ExecutesConcurrentlyNotBoolean_400`. Mutant "drop the bound" is killed by the first two (`docs/agents/handoffs/V2-0b-evidence/mutants/`).

---

### SEC-069: Attempt Listing Exposes Lease Token Hash and Output to Any Caller
- **Severity**: Informational (within SEC-004 accepted risk).
- **Status**: Fixed (C1 OD-28 `6dd1cc8` for `lease_token_hash`; V3-2b PR #154 `3d900a4` for `output` under `MINICLOUD_AUTH_MODE=on`). Tests: `TestAPI_AttemptEndpoints_NeverReturnLeaseMaterial`, `TestAuth_CrossOwner`, `TestPostgresAuth_CrossOwnerAndRevocation`.
- **Affected Component**: HTTP API / Attempt Serialization (`internal/domain/attempt.go:14,22`, `internal/api/handlers.go:251`).
- **Preconditions**: Network access to the unauthenticated HTTP API (SEC-004; default bind `127.0.0.1:8080`).
- **Detail**: `GET /v1/jobs/{id}/attempts` serializes `domain.Attempt` directly to JSON, exposing `lease_token_hash` and `output` to any caller. The raw lease token is generated via `domain.NewLeaseToken` with 32 bytes (256 bits) of cryptographic entropy from `crypto/rand` and hashed with SHA-256 (`domain.HashLeaseToken`). Because the raw token is never exposed and the SHA-256 pre-image is computationally infeasible to invert, exposing the hash does not permit unauthorized lease renewal or commit forgery. Task output exposure is bounded by the unauthenticated API model of V1 (SEC-004).
- **Remediation**: At V3 (V3-2 authentication and authorization scopes), restrict attempt details or redact `lease_token_hash` and output fields for unauthorized callers. `lease_token_hash` part fixed by C1 (OD-28; executed: `TestAPI_AttemptEndpoints_NeverReturnLeaseMaterial`, `TestPostgresAttemptEndpoints_NeverReturnLeaseMaterial`); output access stays with V3-2 (C2).
- **Verification**: Confirmed by code reading (`internal/domain/attempt.go`, `internal/api/handlers.go:251`, and `internal/domain/lease.go`).

---

### SEC-070: Node Identity Impersonation by Known ID (ADR-0022)
- **Severity**: Low (within SEC-004). Owner severity note (2026-11-20): Low while node reporting is controlled and the coordinator is local-only; reassess if remote unauthenticated node registration becomes possible.
- **Status**: Fixed for `MINICLOUD_AUTH_MODE=on` in V3-2c (PR #155 `35709ca`); `off` remains loopback-only. Tests: `TestMTLS_CrossNodeBinding`, `TestEnroll_PendingNodeOnlyStatus`, `TestEnrollE2E_RealBinariesPostgres`.
- **Affected Component**: Node registration, node telemetry and the optional `node_id` on worker registration (ADR-0022): `internal/api/nodes.go:27` (`HandleRegisterNode`), `internal/api/nodes.go:52` (`HandleNodeTelemetry`), `internal/api/handlers.go:342` (`HandleRegisterWorker`), and `internal/coordinator/nodes.go:50,90` (`RegisterNode`, `RecordNodeTelemetry`).
- **Preconditions**: the caller can reach the node routes. Under ADR-0022 Section 4.4 those routes are served only when the configured `MINICLOUD_HTTP_ADDR` is a loopback address, so this means a local process, a container with host networking, or a reverse proxy on the coordinator's machine (the stated limits of a loopback check). Node reporting is opt-in (`MINICLOUD_NODE_REPORTING_ENABLED`). The caller needs a node ID, which the local-only read views show.
- **Detail**: a node ID is a random UUID that identifies a machine; it is not a credential and knowing it does not prove a machine owns it (Identity, Observation and Authority are separate concepts, ADR-0022 Section 2). Until V3-2 an unauthenticated caller that has a node ID can register hardware for it (bounded by the field caps, the keep-10 history and the hardware rate limit), send telemetry for it (a forged `session_id` is always accepted; a forged high `seq` makes the honest worker's reports fail until it starts a new session, ADR-0022 T11) and attach a worker to it. Effects: a wrong inventory or sample, which refuses placements or, if V2-3 trusted an inflated total, over-commits the real machine; a rogue worker consuming a node's budget. Telemetry and headroom can only refuse a placement, never raise capacity (ADR-0022 Section 7.3). This is SEC-004 applied to node-scoped writes that later feed placement, in the same way SEC-068 is for reservations; it has its own entry so that remediation and tracking stay separate from the general missing-authentication finding.
- **Remediation**: bounded, not closed: the loopback-only node routes, field caps, the 10-record history and rate limit, and the fact that V2-1 itself does not place by resources. Closed by V3-2: bind the node UUID to an enrolled credential and require authentication and authorization before remote node-management endpoints are enabled.
- **Regression Tests**: executed (V2-1e, NODE-HARDEN): `TestAbuse_Node_ImpersonationByKnownID` (documents that the attack still works until V3-2) and `TestAbuse_Node_ForgedSequence` (`tests/abuse/nodes_test.go`), `TestAPI_NodeRoutes_NotServedWhenNotLocalOnly` and `TestAPI_RegisterWorker_NodeIDIgnoredWhenNotLocalOnly` (`internal/api/nodes_test.go`), and `TestConfig_NodeLocalOnly_Table` (`internal/config/node_config_test.go`).

---

### SEC-032: Half-Open Database Socket Causes Unbounded Request Hanging (F-4e-2)

- **Finding**: A half-open database connection (which accepts bytes from the coordinator but never answers) caused all coordinator HTTP API requests touching the database to hang indefinitely without bound.
- **Severity**: Medium
- **Category**: Availability / Denial of Service / Connection Lifecycle
- **Status**: Confirmed, Fixed (Slice 4e): `TestFault_DBOutage_HalfOpen` failed before the fix and passes after the fix (HTTP 503 `SERVICE_UNAVAILABLE` with `Retry-After: 1` returned after 8.0s; fast recovery 23ms to 115ms).
- **Affected Component**: HTTP API Server (`internal/api/handlers.go`, `internal/api/server.go`)
- **Preconditions**: A network partition or database host freeze leaves a TCP socket in a half-open state where the client can write request bytes but the database server never returns an answer.
- **Impact**: Coordinator handler goroutines servicing incoming client requests remain blocked indefinitely waiting for the database, leaking goroutines and preventing API clients from receiving responses across all endpoints.
- **Root Cause**: The coordinator HTTP request pipeline lacked an end-to-end context deadline on request handling.
- **Remediation**: Added `requestDeadlineMiddleware` in `internal/api/handlers.go` enforcing a default 8-second context deadline (`RequestTimeout = 8 * time.Second` in `internal/api/server.go`). Upon deadline expiry, the handler aborts execution and returns HTTP 503 `SERVICE_UNAVAILABLE` with `Retry-After: 1` and an opaque error body.
- **Regression Test**: `TestFault_DBOutage_HalfOpen` in `tests/faultinject/outage_test.go`.

---

### SEC-035: Lease Sweeper and Worker Reaper Loops Stall Indefinitely on Half-Open Database Connection (F-4e-5)

- **Finding**: The coordinator's background lease sweeper loop and worker reaper loop ran repository operations without per-iteration context deadlines. A single half-open database connection stalled both loops forever, preventing expired leases from being reclaimed and unhealthy workers from being detected until the coordinator process was restarted.
- **Severity**: High
- **Category**: Reliability / Liveness / Deadlock
- **Status**: Confirmed, Fixed (Slice 4e): `TestFault_Sweeper_ResumesAfterHalfOpenDatabase` stalled forever before the fix and resumes cleanly within 6.6s after database restoration after the fix.
- **Affected Component**: Coordinator Background Loops (`internal/coordinator/service.go`, `internal/coordinator/sweeper.go`)
- **Preconditions**: A half-open TCP socket between the coordinator and PostgreSQL.
- **Impact**: Complete failure of cluster fault recovery: expired attempts are never marked `LOST` or retried, dead worker slots are never reclaimed, and task execution stalls indefinitely across the entire fleet until manual restart.
- **Root Cause**: `LeaseSweeper.Run` in `internal/coordinator/sweeper.go` and `Service.StartReaper` in `internal/coordinator/service.go` invoked repository methods using the parent service context without per-tick deadlines.
- **Remediation**: Introduced `BackgroundCallTimeout = 8 * time.Second` in `internal/coordinator/service.go`. Both `LeaseSweeper.Run` in `internal/coordinator/sweeper.go` and `StartReaper` in `internal/coordinator/service.go` now wrap each loop iteration with `context.WithTimeout(ctx, BackgroundCallTimeout)`.
- **Regression Test**: `TestFault_Sweeper_ResumesAfterHalfOpenDatabase` in `tests/faultinject/outage_test.go`.

---

### SEC-051: Mid-Rune Truncation and JSON Expansion Triggers Worker Result Poison Loop (F-4e-21)

- **Finding**: Task output exceeding 64 KiB cut at an arbitrary byte boundary in the middle of a multi-byte UTF-8 rune resulted in invalid trailing UTF-8 bytes. During JSON marshaling, the Go standard library replaced each invalid byte with the 3-byte replacement character `\uFFFD`, expanding the payload beyond the coordinator's strict 64 KiB limit on the wire. The coordinator rejected the result with HTTP 400 `OUTPUT_TOO_LARGE`. The worker treated the 400 rejection as terminal, dropped the result, and stopped lease renewals. Consequently, the attempt remained `RUNNING` until lease expiry, was swept to `LOST`, and repeated across subsequent attempts until `max_attempts` was exhausted, transitioning the job to `FAILED` with 0 results stored.
- **Severity**: Medium
- **Category**: Data Integrity / Protocol Encoding / Retry Exhaustion
- **Status**: Confirmed, Fixed (Slice 4e): `TestAbuse_OversizeOutput_BuiltinEchoMidRuneTruncation` failed before the fix with 3 attempts `LOST` and passes after the fix with 1 attempt `COMPLETED` and valid truncated output.
- **Affected Component**: Executor and Worker Client (`internal/executor/truncate.go`, `internal/executor/executor.go`, `internal/worker/client.go`)
- **Preconditions**: A task (including the built-in `echo` task) produces output near or exceeding 64 KiB with multi-byte runes near the truncation boundary.
- **Impact**: Legitimate task outputs are rejected, worker compute is wasted across repeated lease expirations, and jobs fail permanently without storing any output or error details.
- **Root Cause**: `Registry.Execute` performed a raw byte slice truncation (`out[:limit]`) without respecting rune boundaries, causing byte expansion upon JSON encoding.
- **Remediation**: Implemented `ClampText` in `internal/executor/truncate.go`, which: (1) replaces raw NUL and invalid UTF-8 bytes with `\uFFFD`, (2) checks byte length against the limit, (3) cuts backward to a valid UTF-8 rune boundary if truncation is required, and (4) appends `\n[truncated]` while guaranteeing the total length does not exceed the limit. Applied to success and failure outputs in `internal/executor/executor.go` and `internal/worker/client.go`.
- **Regression Test**: `TestAbuse_OversizeOutput_BuiltinEchoMidRuneTruncation`, `TestAbuse_OversizeOutput_ErrorPathUncapped`, `TestClampText`.

---

### SEC-056: Raw NUL Bytes in Worker Output Trigger Result Rejection Poison Loop (F-4e-26)

- **Finding**: A task returning a raw NUL byte (`\x00`) in its output or error string bypassed initial UTF-8 checks (since NUL is technically valid UTF-8). However, the coordinator HTTP API strictly rejects NUL bytes in worker text fields with HTTP 400 `INVALID_REQUEST` (SEC-049). Prior to the fix, the worker treated this 400 rejection as terminal, dropped the result without renewing the lease, and caused all attempts to expire as `LOST` until retry exhaustion.
- **Severity**: Medium
- **Category**: Data Sanitization / Poison Loop
- **Status**: Confirmed, Fixed (Slice 4e): `TestAbuse_WorkerResult_NULByteInOutput` and `TestAbuse_WorkerResult_ErrorTextHostile` failed before the fix with attempts `LOST` and pass after the fix.
- **Affected Component**: Executor Truncation (`internal/executor/truncate.go`)
- **Preconditions**: A task execution emits raw NUL bytes in its stdout or error text.
- **Impact**: Any task emitting NUL bytes enters an unrecoverable poison loop, exhausting all retry attempts and failing the job with 0 results stored.
- **Root Cause**: `ClampText` initially only replaced invalid UTF-8 bytes, leaving valid ASCII control characters like NUL intact.
- **Remediation**: Updated `ClampText` in `internal/executor/truncate.go` to replace all raw NUL bytes (`\x00`) with `\uFFFD` in the same pass as invalid UTF-8 bytes, measuring length after replacement and before rune-safe truncation.
- **Regression Test**: `TestAbuse_WorkerResult_NULByteInOutput`, `TestAbuse_WorkerResult_ErrorTextHostile`, `TestClampText`.

---

### SEC-057: Worker Lacks Fallback Reporting on Deterministic Validation Rejection (F-4e-27)

- **Finding**: If the coordinator rejected a result report with a deterministic HTTP 400 validation error (such as `INVALID_REQUEST` or `OUTPUT_TOO_LARGE`), the worker client classified the 400 as non-retryable, stopped lease renewals, and abandoned the result. The attempt remained in `RUNNING` state until its lease expired, at which point the sweeper swept it to `LOST` and requeued it. The next worker picked up the job, executed the exact same task, produced the exact same rejected output, and the cycle repeated until `max_attempts` was exhausted.
- **Severity**: Medium
- **Category**: Worker Protocol / Distributed Error Recovery / Poison Loop
- **Status**: Confirmed, Fixed (Slice 4e): `TestWorker_ResultRejected400_SendsOneFallbackFailureReport` and `TestAbuse_WorkerResult_RejectedResultBecomesFailedJob` verify that the job immediately transitions to `FAILED` on attempt 1 without burning retries.
- **Affected Component**: Worker Client (`internal/worker/client.go` func `deliverResult`)
- **Preconditions**: A task result is rejected by coordinator validation with HTTP 400 `INVALID_REQUEST` or `OUTPUT_TOO_LARGE`.
- **Impact**: Complete waste of cluster compute and delayed failure reporting across all retry attempts for a deterministically invalid result.
- **Root Cause**: The worker had no fallback reporting mechanism to inform the coordinator of the execution failure when its primary result payload was rejected.
- **Remediation**: Added a fallback reporting mechanism in `internal/worker/client.go` function `deliverResult`. When a result is rejected with HTTP 400 and error code `INVALID_REQUEST` or `OUTPUT_TOO_LARGE`, the worker sends exactly one fallback failure report for the same attempt and lease (exit code 1, empty output, error class `PERMANENT`, error summary `result rejected by coordinator: HTTP 400 <code>`). Lease renewals continue until this fallback is delivered. If the fallback report is also rejected, the worker ceases delivery and exits without looping. `MALFORMED_JSON` is explicitly excluded from fallback triggers (SEC-058).
- **Regression Test**: `TestWorker_ResultRejected400_SendsOneFallbackFailureReport`, `TestWorker_ResultRejected400_FallbackAlsoRejected_NoLoop`, `TestAbuse_WorkerResult_RejectedResultBecomesFailedJob`.

---

## Part D Security Testing Verification Summary

The Part D security verification tests were implemented and executed against PostgreSQL on `milestone/3d-postgres-wiring`:

1. **Genuine Pool Saturation (`TestSecurity_PartD_PoolExhaustion` in `tests/integration/part_d_security_test.go:45`)**:
   - 500 concurrent HTTP requests (167 `POST /v1/jobs`, 167 `GET /readyz`, 166 `GET /v1/jobs/nonexistent`) against a 10-connection pool.
   - Genuinely saturates pool by holding an `ACCESS EXCLUSIVE` table lock on `jobs` for 800ms (`holdDuration`) across requests pre-spawned on a start barrier.
   - Asserts bounded latency, zero transport crashes, every response 2xx/4xx or opaque 503 with header `Retry-After: 1`, zero 500s, and immediate recovery (<2ms).
   - Primary proof: Admin sampling of `pg_stat_activity` every 25ms verified 10/10 connections reached `wait_event_type = 'Lock'` (threshold $\ge 8$).
   - Secondary proof: Locked run max latency exceeded 3-run unlocked baseline median by $\ge 0.25 \times \text{holdDuration}$ (200ms).
   - Validated by adversarial mutation testing: commenting out `time.Sleep(holdDuration)` and setting `holdDuration = 1ms` both produced definitive test failures. Consistently passes across `-count=5` clean runs.
2. **Slow Query Context Deadline (`TestSecurity_PartD_SlowQuery_ContextDeadline` in `tests/integration/part_d_security_test.go`)**:
   - PostgreSQL lock contention forcing `statement_timeout` under 200ms query deadline.
   - Outcome: PASSED. Returned HTTP 503 `SERVICE_UNAVAILABLE` with `Retry-After: 1` and opaque body `{"error":{"code":"SERVICE_UNAVAILABLE","message":"service temporarily unavailable"}}`; no hang, no 500.
3. **End-to-End SQL Injection Challenge (`TestSecurity_PartD_SQLInjection_EndToEnd` in `tests/integration/part_d_security_test.go`)**:
   - Injections across job payload, task_type, worker ID, version, and supported_tasks.
   - Outcome: PASSED. Neutralized as literal string data (201) or rejected at boundary (4xx); zero 5xx; 0 schema tables or columns altered.
4. **Outage Mid-Dispatch & Mid-Commit (`TestSecurity_PartD_Outage_MidDispatchAndMidCommit` in `tests/integration/part_d_security_test.go`)**:
   - Stopped database container mid-execution and restored it.
   - Outcome: PASSED. Worker backed off and committed cleanly after restore; 1 attempt, 1 result, 0 duplicate commits, 0 lost jobs, 0 partial rows.
5. **Real Base64URL Lease Token Leak Scan (`TestSecurity_PartD_LeakScan` in `tests/integration/part_d_security_test.go`)**:
   - Submits a job, registers a worker, polls to receive assignment, and extracts the real raw 32-byte base64url lease token (`domain.NewLeaseToken`).
   - Scans all captured client responses (from submit, poll, get, cancel, error) and coordinator logs across full outage cycle.
   - Asserts zero occurrences of connection strings, passwords, SQL fragments, database socket details (`:5433`, `:5432`), or the real raw base64url lease token string.
   - Coordinator's own listen address `addr=127.0.0.1:<coordPort>` is explicitly handled to distinguish coordinator listen logs from database host/port leaks.
   - Sub-test positive control (`PositiveControl_PlantedTokenDetected`): Plants a synthetic base64url lease token in a simulated log buffer and asserts that the leak scanner detects it and fails.
6. **Migrator Query Timeout Isolation (`TestMigrator_NotSubjectToCoordinatorQueryTimeout` in `internal/storage/postgres/migrator_test.go`)**:
   - Verifies that migration runner connections (`cmd/migrate` / `postgres.Migrator`) connect with unconstrained session timeouts (`statement_timeout = 0`, `lock_timeout = 0`).
   - Successfully executes a slow migration with `pg_sleep(0.6)` without cancellation, proving migration isolation from the coordinator's short query timeouts.

---

## V1 Security Gate results

Status: **executed**. The gate was run on `main` at `d7a397c` (after PR #50). The numbers below were supplied in the P4-19 task message; this docs task did not re-run them and adds no counts, iteration numbers or timings of its own. A skipped test is not a passed test, so PASS, SKIP and FAIL are reported separately.

| Command (on `main` at `d7a397c`) | PASS | SKIP | FAIL | Notes |
| :--- | ---: | ---: | ---: | :--- |
| `make test-outage CONFIRM=minicloud-postgres` | 3 | not reported | 0 | `TestSecurity_PartD_Outage_MidDispatchAndMidCommit`, `TestSecurity_PartD_LeakScan`, `TestPostgresWiring_DatabaseOutageAndRecovery` (real container stopped and started) |
| Unset-URL suite (`MINICLOUD_TEST_DATABASE_URL` unset) | 401 | 91 | 0 | database-backed tests skip when the URL is unset |
| `make test-security` | 75 | 0 | 0 | `tests/faultinject` and `tests/abuse` |
| `make test-db` | 163 | 0 | 0 | three runs |
| `make test-race` | 401 | 91 | 0 | 0 data races |

Findings closed or registered on the way to the gate: SEC-062 is Fixed in P4-16 (PR #46); SEC-066 is Fixed in P4-22 (PR #50), and `TestSecurity_PartD_LeakScan` passes in the outage run above. SEC-004 stays the accepted V1 gap; SEC-010, SEC-047, SEC-063 and SEC-065 are Accepted Risk (V1).

---

## Documentation Scan Allowlist

The following entries are permitted to appear in audit scans (`grep -rhoE 'Test[A-Z][A-Za-z0-9_]+'` and path checks) of documentation files:

### 1. Future Test Specifications
(`TestWorker_ExcessiveTimeoutClamped`, listed here until P4-09, now exists in `internal/worker/timeout_test.go` and was removed from this list.)

These test names do not yet exist in `go test -list '.*' ./...` because they represent designed verification steps for unmitigated findings (SEC-010 is Accepted Risk (V1), SEC-013 is open) scheduled for future phases:
- `TestInMemoryRepository_MemoryExhaustion_Cap`: Future verification test for SEC-010 (in-memory collection bounds).
- `TestCoordinator_IDLeakage`: Future verification test for SEC-013 (coordinator sequential ID exposure).

### 2. Historical Nonexistent Test Names in SEC-018
These names do not exist in the test suite and are cited exclusively within SEC-018 as documented negative examples of invented names from prior reports and earlier flawed remediation attempts:
- `TestAgent_Run_SingleJobSuccess` (does not exist (invented in an earlier report))
- `TestAPI_JobLifecycle` (does not exist (invented in an earlier report))
- `TestAPI_JobLifecycle_InMemory` (does not exist (invented in an earlier report))
- `TestAPI_JobNumericBounds_Validation` (does not exist (invented in an earlier report))
- `TestAPI_ReadHeaderTimeout_SlowLorisProtection` (does not exist (invented in an earlier report))
- `TestAPI_SubmitJob_Success` (does not exist (invented in an earlier report))
- `TestAPI_WorkerID_ValidationBounds` (does not exist (invented in an earlier report))
- `TestAPI_WorkerRegistration_Limits` (does not exist (invented in an earlier report))
- `TestCoordinator_Service` (does not exist (invented in an earlier report))
- `TestJob_Transitions` (does not exist (invented in an earlier report))
- `TestMigrator_AppliesAllMigrations` (does not exist (invented in an earlier report))
- `TestMigrator_ApplyAll_CleanDatabase` (does not exist (invented in an earlier report))
- `TestMigrator_ConcurrentRunners_AllMigrationsAppliedOnce` (does not exist (invented in an earlier report))
- `TestService_SubmitJob_Success` (does not exist (invented in an earlier report))
- `TestWorkerAgent_SingleJobSuccess` (does not exist (invented in an earlier report))

### 3. Nonexistent Path Citations in SEC-018
- `docs/adr/0013-worker-registration-bounds-and-rejection-codes.md`: Nonexistent file path cited exclusively in SEC-018 as documented disclosure of an invalid citation in a prior progress report. The real repository file is `docs/adr/0013-durable-dispatch-and-coordinator-recovery.md`.



