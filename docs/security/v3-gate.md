# V3 gate: what it must prove, and what is open

Written by task V3-GATE-PLAN (2026-12-23) against `main` at `15621e4`, updated after the gate run and release (`POST-RELEASE-1.5.0`, 2026-12-24). **V3 gate: passed on `0165f8a` (2026-12-24)** — steps 1 to 12 recorded in [2026-12-24-v3-gate-run.md](../runs/2026-12-24-v3-gate-run.md).

**Status words**

- **met**: the evidence is a recorded run or a merged document, and later code does not change it.
- **run again**: the evidence exists and passed, but on an older commit. It must pass once more on the release commit.
- **open**: evidence is missing, incomplete, or not merged.

**How the tests were checked.** Every test named here was found in the source and matched to the `make` target that runs it (`go test -list`, the two list files in `tests/`, and the `Makefile`) [executed]. The tests themselves were not run for this task. In `make gate` the database tests are skipped, and a skip is not evidence; `scripts/check-db-coverage.sh` makes the gate fail if a skipped database test runs in no other target. The real-Docker tests need the `docker` build tag and run only in `make test-docker`.

## 1. Summary

The V3 gate passed on `0165f8a` (2026-12-24). B1 to B6 are closed:

| # | Open item | Row |
|---|---|---|
| B1 | Closed: V3-5k (per-address limits) and its audit are merged (PR #190) | G-32 |
| B2 | Closed: the README setup ran in full from a clean clone, after five errors in it were fixed | G-28 |
| B3 | Closed: the `v1.4.0` rollback run passed on schema 17. A rollback loses authentication and TLS; see the row | G-34 |
| B4 | Closed: `docs/runbooks/coordinator-compromised.md` and its tested SQL exist and were rehearsed on one machine | G-31 |
| B5 | Closed: README, `AGENTS.md`, the threat model and the test plan are updated (V3-GATE-DOCS, V3-GATE-G1) | G-35, Section 3 |
| B6 | Closed: steps 1 to 12 of Section 6 passed on `0165f8a` (steps 1 to 9 by Claude Code; steps 10 to 12 by the owner on 2026-12-24, `make test-outage` 3/0/0, both laptops upgraded and short check run, `make release` and `make verify-release` passed for `v1.5.0`): `docs/runs/2026-12-24-v3-gate-run.md` | Section 6 |

B4 and B5 are not named in the roadmap's gate row. They are commitments of accepted ADRs; the owner kept B4 before the release (Section 8, answer 4).

## 2. Gate conditions

### 2.1 Isolation (V3-1)

Sources: `docs/roadmap.md` section 2a (V3-1 row) and section 6 item 3; ADR-0024 Section 11; `docs/security/test-plan.md` section 3.1. The real-Docker tests run in `make test-docker`; others name their target. Gate run on `0165f8a` (`docs/runs/2026-12-24-v3-gate-run.md`): `make test-docker` 42 passed, 0 skipped, 0 failed; `make gate` 1233/277/0; `make test-db` 431/0/0.

| ID | Condition | Evidence today | Status |
|---|---|---|---|
| G-01 | Escape probes fail: host files, privileges, setuid, Docker socket, cgroup, host processes and devices | `TestDocker_Escape_HostFilesystem`, `TestDocker_Escape_PrivilegeEscalation`, `TestDocker_Escape_SetuidRoot`, `TestDocker_Escape_DockerSocket`, `TestDocker_Escape_CgroupBreakout`, `TestDocker_Escape_HostProcessesAndDevices` | met |
| G-02 | Read-only root filesystem | `TestDocker_Escape_WriteBarrier` | met |
| G-03 | No network by default | `TestDocker_Escape_NetworkEgress` | met |
| G-04 | Memory, CPU and process limits | `TestDocker_Limit_OOMBomb`, `TestDocker_Limit_TmpfsOverMemory`, `TestDocker_Limit_CPUSpin`, `TestDocker_Limit_ForkBomb`, `TestDocker_Limit_OversizedRequest` | met |
| G-05 | Output and disk limits | `TestDocker_Limit_OutputFlood`, `TestDocker_Limit_DiskFill` | met |
| G-06 | Only the payload's environment reaches the job; no host secret does | `TestDocker_Escape_HostEnvironment`; `TestExecute_WorkerEnvNotInherited`, `TestValidate_EnvRules` (`make gate`) | met |
| G-07 | Each attempt has its own workspace, which goes with the container | `/work` is a new `tmpfs` per container (ADR-0024 Section 6.1); writes shown by `TestDocker_Escape_WriteBarrier`. No test checks that attempt 2 cannot see attempt 1's files [confirmed by reading the ADR, not tested]. *Note (2026-12-24, post-`v1.5.0`):* `TestDocker_AttemptIsolation_KilledAttemptFilesInvisible` (`internal/executor/container/isolation_attempt_docker_test.go`) was added and executed as `mcworker` (`PASS`, 1.19s; killed attempt 1 files in `/work`, `/tmp`, and `/dev/shm` were absent in attempt 2). | met, disclose |
| G-08 | Process tree ends, and cleanup after success, failure, cancel and timeout | `TestDocker_RunnerEndToEnd`, `TestDocker_Lifecycle_CommandNotFound`, `TestDocker_Lifecycle_CancelMidRun`, `TestDocker_Lifecycle_Timeout`, `TestDocker_StopIgnoresSIGTERM`; orphans: `TestDocker_StartupReaper`, `TestDocker_DeadlineReaper` | met |
| G-09 | Refuse when isolation cannot be set up | `TestDocker_VerifyCatchesMissingFlag`, `TestDocker_Lifecycle_VerifyMismatch`, `TestDocker_Lifecycle_DaemonUnreachable`; `TestSelfCheck_Failures`, `TestVerify_GoodPasses_EachMutationFails` (`make gate`) | met |
| G-10 | Containers run only behind authentication, with real binaries and a real SIGKILL | `TestDocker_E2E_ContainerJobAuthOn`; `TestContainer_SubmitScope`, `TestConfig_ContainerJobs_Coordinator`, `TestGuard_OD30C_WorkerBuildsContainerTaskOnlyWithMTLSAndSetting` (`make gate`); `TestPostgresDecline_ContainerUnavailable` (`make test-db`) | met |

### 2.2 Authentication (V3-2)

Sources: `docs/roadmap.md` V3-2 row and section 6 item 3; ADR-0025 Section 11; `docs/security/test-plan.md` section 3.2.

| ID | Condition | Evidence today | Target | Status |
|---|---|---|---|---|
| G-11 | A device without a credential cannot enroll, submit, inspect or execute | `TestAuth_EveryRouteNeedsACredential`, `TestMTLS_Vectors`, `TestEnroll_TokenVectors`, `TestEnroll_PendingNodeOnlyStatus` | `make gate` | met |
| | the same with real binaries | `TestEnrollE2E_RealBinariesPostgres` | `make test-db` | met |
| G-12 | Worker mTLS with negative vectors: foreign, expired, revoked, wrong node | `TestTLS_Handshake`, `TestMTLS_Vectors`, `TestMTLS_CrossNodeBinding` | `make gate` | met |
| G-13 | API tokens with negative vectors, and scopes | `TestAuth_TokenVectors`, `TestAuth_ScopeMatrix`, `TestAuth_AdminRoutes` | `make gate` | met |
| G-14 | Revocation and rotation | `TestEnroll_RevokeAndRejection`, `TestWorker_RevokedStops`, `TestEnroll_RenewKeepsApprovalReKeyNeedsApproval` (`make gate`); `TestPostgresAuth_CrossOwnerAndRevocation` (`make test-db`) | both | met |
| G-15 | Another client's job, attempts and output stay hidden (C2, SEC-069) | `TestAuth_CrossOwner` (`make gate`); `TestPostgresAuth_CrossOwnerAndRevocation` (`make test-db`) | both | met |
| G-16 | Request and queue limits answer 429 or 503 (SEC-047, SEC-063) | `TestLimits_RateLimit_BurstRecoveryAndIsolation`, `TestLimits_OpenJobLimits_ClientAndGlobal`, `TestLimits_WriteError_RetryAfter` (`make gate`); `TestPostgres_OpenJobLimitRace_ClientStrict`, `TestPostgres_OpenJobLimit_GlobalBounded` (`make test-db`). V3-5k merged; all green on `0165f8a` | both | met |
| G-17 | Telemetry is tied to the authenticated node (SEC-070) | `TestMTLS_CrossNodeBinding` | `make gate` | met |
| G-18 | The lease token is checked before any state is revealed (SEC-024, SEC-025, SEC-027) | `TestConformance_LeaseTokenFirst`, `TestLeaseTokenFirst_WrongCredentialsTakeNoJobLock` | `make test-db` | met |
| G-19 | Audit trail, and no secret in logs or tables | `TestAudit_EveryActionThroughTheAPI`, `TestAudit_AuthFailureLogSampled` (`make gate`); `TestConformance_Audit`, `TestAuditLeakScan_V32FlowRealBinariesPostgres` (`make test-db`) | both | met |
| G-20 | `off` works on loopback only; keys and redirects are handled safely | `TestConfig_AuthMode_Address`, `TestAuditHTTPAddr_OffCannotBeBypassed`, `TestReadKeyFile_Modes`, `TestClientTransport_RefusesRedirect`, `TestAPIToken_FileModeChecked` | `make gate` | met |

### 2.3 Old and new workers, and several machines (V3-3, V3-4)

Sources: `docs/roadmap.md` V3-3 and V3-4 rows; ADR-0026 Section 11; ADR-0027 Section 9.

| ID | Condition | Evidence today | Status |
|---|---|---|---|
| G-21 | Old and new workers coexist | `make test-mixed-fleet`: PASS in 54 s, no `SKIP`, on `0165f8a` (`docs/runs/2026-12-24-v3-gate-run.md`) | met |
| G-22 | Drain, worker-ID lock, capability refresh | `TestDrain_AdminRoutes`, `TestWorker_WorkerIDLock_InRun`, `TestContainerRefresh_HysteresisAndReporting` (`make gate`); `TestConformance_WorkerDrain`, `TestDrainRacingClaims` (`make test-db`); `TestDocker_Lifecycle_CapabilityRefresh`, `TestDocker_Lifecycle_AgentDrain` (`make test-docker`); all passed on `0165f8a` | met |
| G-23 | Partitions and reconnects on one machine over mTLS (ADR-0027 Section 9.1) | `TestFault_TLS_PartitionShort_AttemptSurvives`, `TestFault_TLS_PartitionLong_RetryAndLate409`, `TestFault_TLS_CoordinatorRestartDuringPartition`, `TestFault_TLS_FlappingLink`, `TestFault_TLS_SlowLink`, `TestFault_TLS_ServerNameChange`, `TestFault_TLS_WorkerFrozen` (`make test-security`); `TestWorker_CertRenew_ClockJump`, `TestWorker_CertRenew_NoHotLoop` (`make gate`); all passed on `0165f8a` | met |
| G-24 | T0 to T5 have one recorded passing run on two real machines (ADR-0027 Section 9.2) | `docs/runs/2026-12-18-two-machine.md`: T0, T1, T2, T5a, T5b pass; T3 passed on try 2 and T4 on try 3. The owner accepted the run on 2026-12-18 | met |
| | Short check after V3-5h2 (PR #187) and V3-5k (PR #190) | Owner run on `0165f8a` (2026-12-24, `docs/runs/2026-12-24-v3-gate-run.md`): both laptops upgraded; 4 `sleep` jobs `SUCCEEDED` on attempt 1 (Mint jobs 2 and 4; `zorin-1` inferred 1 and 3); Mint Wi-Fi off 60 s and on again, reconnected, `active`, `mint-1` `HEALTHY`, no `per-address limits` line in coordinator log. The `UNHEALTHY` state during the cut was not seen | met, disclose |
| G-25 | Suspend (T6) | T6b passed on try 2. T6a **failed**; accepted by the owner as a hardware limit of Mint. Not part of the ADR-0027 exit claim | met, disclose |

### 2.4 Operations (V3-5)

Sources: `docs/roadmap.md` V3-5 and gate rows; the gate sentence in ADR-0028 Section 8.

| ID | Condition | Evidence today | Status |
|---|---|---|---|
| G-26 | Restore drill recorded, inside the 1 hour goal (C8) | `docs/runs/2026-12-23-restore-drill.md`: PASS in 4.176 s with a real dump from Mint, schema 17. It covers the restore only, on a 55 KB dump, and row counts were not compared (`--no-counts`) | met, disclose |
| | The scripts themselves | `TestRestoreDrill_PassesAndCleansUp`, `TestRestoreDrill_BadChecksumStops` (`make gate`); `TestRestoreDrill_RealOwnTestDatabase`, `TestBackupScript_RealDumpOwnTestDatabase` (`make test-db`); all passed on `0165f8a` | met |
| G-27 | Metrics with bounded labels, no payloads or secrets, with pool and database times (C9); V3-5c merged | PR #182. `TestMetrics_SeriesBoundedUnderManyIDs`, `TestMetrics_NoPayloadTokenSecretOrPathLeaks`, `TestMetrics_AuthOnNeedsMetricsRead`, `TestMetrics_ScrapeNeverBlocksTheAPI` (`make gate`); `TestPostgres_QueryObserverAndJobStateCounts` (`make test-db`); all passed on `0165f8a` | met |
| G-28 | Setup from the README in a clean clone, recorded | `docs/runs/2026-12-24-v3-gate-run.md` step 9 on `0165f8a`: run 2 passed every step with a complete log (`make gate` 1233/277/0) | met |
| G-29 | Reproducible release | `make release` and `make verify-release` passed on `v1.5.0` (`0165f8a`, Go `go1.27.4`, owner run 2026-12-24; tarball SHA-256 `82ceaec515470f38ef3b3e3d5dc90a773a44cd0b20941ccf499a01a71fcdbdcb`) | met |
| G-30 | Kolkata part of the two-place run recorded | `docs/runs/2026-12-23-two-places.md`: every Kolkata row PASS. Durgapur is not a gate condition by ADR-0028 Section 8, and the owner confirmed it as final (answer 6) | met |
| G-31 | V3-5d content complete, including the "coordinator compromised" runbook with SQL tested on an agent database | `docs/runbooks/coordinator-compromised.md`, `scripts/revoke-all-credentials.sql`; `TestRevokeAllSQL_NoOldCredentialWorks`, `TestRevokeAllSQL_RefusesOtherSchemaVersion`, `TestRevokeAllSQL_WaitsForOpenTransaction`, `TestRevokeAllSQL_WaitsForCheckedTransaction`, `TestRevokeAllSQL_LateRequestsRefused`, `TestRevokeAllSQL_DeadlockAllOrNothing`, `TestRevokeAllSQL_MatchesSchema` (`make test-db`, passed on `0165f8a`); rehearsed with real binaries (`docs/runs/2026-12-23-v3-gate-g1.md`). The owner steps on Zorin and Mint are `[Not run]` | met, disclose |
| G-32 | V3-5h, V3-5i, V3-5j and V3-5k merged | V3-5h1 (PR #186), V3-5h2 (PR #187), V3-5i (PR #180), V3-5j (PR #183) are merged. V3-5k and its audit are merged (PR #190) | met |
| | Tests of the merged slices | `TestMultiAddr_BothAnswerAndStopClosesBoth`, `TestFailover_NoMoveAfterRequestSent`, `TestAuditRead_OnlyTheAuditRoute`, `TestAuditPull_PagingRestoreAndReset`, `TestDistrust_RunningAgentSendsNothingMore` (`make gate`); `TestFault_TLS_URLSwitchDuringJob` (`make test-security`); `TestAuditAfterID_LateCommitNotSkipped` (`make test-db`); all passed on `0165f8a` | met |
| | Owner check of `worker distrust` on Mint (slice row V3-5j) | Owner run on 2026-12-24 (`docs/runs/2026-12-24-v3-gate-run.md`): tried with the real binary on a **copy** of Mint's state directory; marker and `distrusted-cas` written, `node.key` and `node.crt` deleted in the copy, start refused with exit 78; real directory unchanged and service stayed `active`. Full re-enrollment not tried | met, disclose |

### 2.5 Rules for every gate (ADR-0012, release checklist, open decisions)

| ID | Condition | Evidence today | Status |
|---|---|---|---|
| G-33 | No unfixed High or Critical finding | `docs/security/findings.md`: every entry that is not fixed is Low or Informational. SEC-004 (Medium) stays an accepted risk for `off` on loopback only; V3-5k and its audit are merged (PR #190) | met |
| G-34 | The latest release still runs on the new schema (rollback) | `make test-compat COMPAT_TAG=v1.4.0` passed on `0165f8a`, schema 11 to 17 (`docs/runs/2026-12-24-v3-gate-run.md`). It tests with authentication off. `v1.4.0` ignores `MINICLOUD_AUTH_MODE=on` and serves plain HTTP without authentication, so a rollback must first bind to loopback (`docs/release/RELEASE_CHECKLIST.md` Step 1) | met, disclose |
| G-35 | Documents state the truth | Updated in V3-GATE-DOCS, V3-GATE-G1, V3-RELEASE-DOCS and POST-RELEASE-1.5.0 | met |
| G-36 | No invented numbers | Unmeasured numbers are labelled in the ADRs; Section 4 lists them | met |
| G-37 | Every slice report has a security review | Checked by search: `reports/claude/V3-1d2.md` is the only V3 code-slice builder report without one. It added tests only, and it has an audit | met, disclose |
| G-38 | Database outage and stress suites | `make test-outage` (3/0/0, 11.545 s, owner run) and `make test-stress` (2 tests / 6 subtests, 0/0) both passed on `0165f8a` (`docs/runs/2026-12-24-v3-gate-run.md`) | met |
| G-39 | Open decisions for V3 are recorded as answered | OD-26, OD-57 to OD-66, OD-06 (V3-2) and OD-13 (V3-1 container jobs) are marked answered in `docs/post-v1/OPEN_DECISIONS.md` (2026-12-23); OD-25 and OD-29 stay open; cross-reference added for OD-30..46 and OD-52..56 | **met** |

## 3. Amendments that are not applied

Each AM-n was compared with its target file [confirmed by reading]. Not listed means applied, or nothing to do.

| Amendment | What is missing | Proposal |
|---|---|---|
| ADR-0024 AM-1 | `docs/protocol.md` and ADR-0023 updated with `container_unavailable` | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0024 AM-2 | ADR-0015 updated with OOM and exit 126/127 rules | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0024 AM-3 | `AGENTS.md` section 5 already documents `make test-docker` and `flock` | applied |
| ADR-0024 AM-4 | `docs/security/field-limits.md` updated with container payload & limits table | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0025 AM-2 | `AGENTS.md` section 2 updated (`off` on loopback only) | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0025 AM-3 | ADR-0022 Section 4.4 updated with `on` mode rule | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0025 AM-6 (part) | `docs/schema.md` updated with migrations `000012`–`000017` and lock order | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0025 AM-9 | `docs/security/threat-model.md` updated for `on` boundaries, Docker isolation, and rate limiting | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0027 AM-1 | `docs/security/test-plan.md` "Network Partition / Split-Brain" updated with `TestFault_TLS_PartitionShort_AttemptSurvives`, `TestFault_TLS_PartitionLong_RetryAndLate409` (and 5 sibling `tests/faultinject/tls_realproc_test.go` tests) and 409-on-heal text | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0027 AM-2 (part) | `docs/fault-injection-plan.md` updated with F7 (T6b machine 1 sleeps) | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0028 AM-1 | `docs/post-v1/ROADMAP.md` and `docs/roadmap.md` updated (`RPO 6 h per OD-26, RTO per OD-57`) | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0028 AM-4 (part) | `docs/security/threat-model.md` and `docs/security/test-plan.md` updated with backup & restore rows | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0028 AM-8 (part) | `docs/PROJECT_STATE.md` updated to `v1.5.0` released, next V4-0 | applied (2026-12-24, POST-RELEASE-1.5.0) |
| ADR-0028 AM-9, AM-10 | ADR-0027 Sections 1 and 3.2 updated for `0.0.0.0:8443` + `ufw` and Tailscale/loopback | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0028 AM-11 | `docs/runbooks/remote-worker.md` updated with notes for `0.0.0.0:8443`, per-interface `ufw`, and `mc-coord` two-place `/etc/hosts` | applied (2026-12-23, V3-GATE-DOCS) |
| ADR-0028 AM-15 | Applied in V3-GATE-G1 (2026-12-23) | done |
| ADR-0028 AM-16 | Applied on the V3-5k branch (`agent/gemini/V3-5k-audit`) | applied (with V3-5k) |

ADR-0026: AM-1 to AM-7 are all applied.

Rows of the test plan that belong to no amendment but still say "designed, not executed": Go native fuzzing, the 1 MiB body row, and three V1 robustness rows in its section 1.4. They are V1 rows and do not block V3. Proposal: disclose, or remove the ones that other tests now cover. *Note (2026-12-24, post-`v1.5.0`):* Go native fuzzing now has five executed targets covering decoders and address/URL parsers (`FuzzDecodeJSONBody`, `FuzzDecodeRequirements`, `FuzzDecodeAndValidate`, `FuzzParseHTTPAddrs`, `FuzzParseCoordinatorURLs`; `2m` each, 0 crashes), not the full HTTP API; see `docs/security/test-plan.md` Section 1.1.

## 4. Numbers and steps a V3 release would still carry

"Disclose" means one line in the release notes. A wrong value here costs comfort, not safety, unless the row says otherwise.

| Where | What is not measured or not run | Proposal |
|---|---|---|
| V3-5k settings (ADR-0028 Section 18.4) | 64 connections per address, 20 failures, 1 minute window, 5 minute ban, 100000 table entries | disclose: a busy office behind one address needs higher values |
| ADR-0024 Sections 4.2, 6.1, 7.4, 7.6 | Payload limits, 8 MB `/tmp`, 1024 open files, 5 s stop grace, 20 s stop budget, 60 s reaper. The limits are enforced and tested; the values are choices | disclose |
| ADR-0025 Sections 3.6, 4.3, 6 and 9 | Certificate lifetimes 5 years, 1 year, 90 days; 5 minute clock margin; enrollment token 1 hour; 24 hour minimum audit retention; 10 s log interval | disclose the lifetimes, because users must renew |
| ADR-0025 Section 5.3 | Updated with code reality (no cache built; direct DB reads, Section 18) | fixed (2026-12-23, V3-GATE-DOCS) |
| ADR-0025 Section 8 | Updated with V3-2e measured defaults (`DefaultRateLimitRPS=200`, etc., Section 18) | fixed (2026-12-23, V3-GATE-DOCS) |
| ADR-0026 Section 8a | Recheck every 5 minutes (30 s to 1 hour), withdraw after 2 failures | disclose |
| ADR-0027 Section 5.3 | 60 s clock difference, used only by the two-machine test script | nothing to do |
| ADR-0028 Sections 3.4, 4.5, 5.2, 20.1, 20.2, 21 | How many backups to keep, drill every 3 months, 15 s metrics refresh, histogram ranges, mover every 10 minutes, audit pull every 5 minutes, distrust check every second | disclose |
| ADR-0028 Section 20.5 | 3 to 6 hours to rebuild after a hacked coordinator: an estimate | disclose; never quote as a result |
| `docs/configuration.md` | `MINICLOUD_NODE_MAX_COUNT` 10000 | disclose |
| `docs/runbooks/restore.md` Parts B, C, D | Real restore, lost admin token and new machine: never run by the owner | disclose (answer 9) |
| `docs/runbooks/worker-distrust.md` | The owner steps on Mint | tried on a copy of Mint's state directory on 2026-12-24 (marker, `distrusted-cas`, deleted keys, exit 78); real directory unchanged, service stayed `active`; live service and full re-enrollment not tried (answer 7) |
| `docs/runbooks/remote-worker.md` Steps 17 and later | Labels updated: Step 17, Part 3 upgrade, and two-machine test marked run (2026-12-18 / 2026-12-23); removal steps keep `[Not run]` | fixed (2026-12-23, V3-GATE-DOCS) |
| `docs/runbooks/two-place-network.md`, `docs/runbooks/metrics.md` | Durgapur, and a job over Tailscale | disclose |
| V3-5h2 | IPv6 coordinator addresses in a URL list are not tested | disclose |

## 5. Known limits: are they written down for users?

| Limit | Where a user finds it today | To do |
|---|---|---|
| No failover coordinator: if it is off, nothing is scheduled. Two coordinators on one database are not supported (SEC-028) | `docs/runbooks/coordinator.md` Section 7 (added 2026-12-23, V3-GATE-DOCS) and release notes of `v1.1.0`–`v1.3.0` | written in `coordinator.md`; repeat in release notes |
| A lost CA key means a new CA and enrolling every worker again | `docs/runbooks/restore.md` step D7 | written; repeat in the release notes |
| A stolen second machine holds readable backups (jobs, output, token digests). They are not encrypted, by the owner's choice (OD-60). A stolen Zorin also holds `ca.key` and the live database | `docs/runbooks/backup.md` ("Known limit: unencrypted backups on a stolen machine", added 2026-12-23, V3-GATE-DOCS) and ADR-0028 Sections 3.6, 20.6 | written in `backup.md`; repeat in release notes |
| A public address and a botnet: per-address limits do not stop many addresses, or an attacker behind a developer's address | `docs/runbooks/remote-access.md` (merged with V3-5k, PR #190) | written in `remote-access.md`; repeat in release notes |
| T6a: Mint restarts instead of waking from sleep | `docs/runbooks/remote-worker.md` (section on the two-machine test) and the run record | written; one line in the release notes |
| Durgapur not run | `docs/runbooks/two-place-network.md`, `docs/runbooks/metrics.md`, the run record | written; one line in the release notes |

## 6. Proposed gate run

**Completed on `0165f8a` (2026-12-23 to 2026-12-24):** all 12 steps passed; recorded in [2026-12-24-v3-gate-run.md](../runs/2026-12-24-v3-gate-run.md).

Start only when Section 1 has no open item, on one commit of `main` with a clean tree and all agents idle. If a step fails, stop: a fix makes a new commit, and the run starts again from step 1.

Export the agent's own `MINICLOUD_TEST_DATABASE_URL` first, never on the command line. Steps 5 and 6 take the lock themselves; **do not wrap them in `flock`**.

| # | Command | Who | Mint? | Time in earlier reports |
|---|---|---|---|---|
| 1 | `git status --short` (empty) and `git rev-parse HEAD`; write the commit down | agent | no | seconds |
| 2 | `flock ~/.minicloud-heavy.lock make gate` | agent | no | about 1 min (53 s on 2026-12-23, this task) |
| 3 | `flock ~/.minicloud-heavy.lock make test-db` | agent | no | about 6.5 min (V3-3c2: 336 + 8 + 34 + 2 s) |
| 4 | `flock ~/.minicloud-heavy.lock make test-security` | agent | no | about 5.5 min (V3-5h2: 281 + 49 s) |
| 5 | `make test-docker` (skips must be 0) | agent, needs the `mcworker` account on Zorin | no | not recorded; note it this time |
| 6 | `make test-mixed-fleet` (must not print `SKIP`) | agent | no | about 1 min (47 to 54 s) |
| 7 | `flock ~/.minicloud-heavy.lock make test-compat COMPAT_TAG=v1.4.0` (must not print `SKIP`) | agent | no | 4 s (V3-GATE-G1) |
| 8 | `uptime`, `flock ~/.minicloud-heavy.lock make test-stress`, `uptime`; load below 1.0 at the start | agent, browser and IDE closed | no | 3.5 to 5 min |
| 9 | README "From a clean checkout" in a new clone, with the isolated second instance, including the PostgreSQL job and `make gate` | **owner**, or an agent (answer 2) | no | 68 s, `make gate` included (V3-GATE-G1) |
| 10 | `make test-outage CONFIRM=minicloud-postgres`, last: it stops the shared database container | **owner** | no | not recorded |
| 11 | Upgrade both machines to the release commit and run the short check (answer 3): one job on each, Mint's Wi-Fi off and on once, Mint not banned | **owner** | **yes** | full two-machine script: about 42 min of prompts on 2026-12-18 (09:13 to 09:54), without the setup |
| 12 | After the owner tags: `make release TAG=<tag>` and `make verify-release TAG=<tag>` | **owner** | no | not recorded |

**Estimate:** steps with a recorded time add up to about 18 to 19 minutes (steps 2, 3, 4, 6 and 8; steps 7 and 9 add about 1 minute), plus about 42 minutes if the full two-machine test is repeated. Steps 5, 10 and 12 have no recorded time, so there is no honest total. Reserve half a day for one clean pass including Mint; that reservation is a guess, not a measurement.

The restore drill does not have to run again if no migration is added after `000017` (ADR-0028 Section 4.5).

**Record the result** in a new file under `docs/runs/`, with the commit, the counts, the skips and the time of every step.

## 7. Release preparation (done by V3-RELEASE-DOCS and V3-RELEASE-DOCS-audit)

**Status:** `V3-RELEASE-DOCS` and `V3-RELEASE-DOCS-audit` (2026-12-23) completed the items below (`CHANGELOG.md` `[1.5.0]`, `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `README.md`, `internal/version/version.go`, `Makefile`, `docs/release/v1.5.0-notes.md`, `docs/release/RELEASE_CHECKLIST.md`, `AGENTS.md`, `docs/agents/TASKS.md`). `V3-GATE-RUN` and `POST-RELEASE-1.5.0` (2026-12-24) closed B6, recorded the laptop upgrade/short check, and recorded the published `v1.5.0` release on `0165f8a`.

**CHANGELOG.** `[Unreleased]` ends at V3-3. Missing (added to `[1.5.0]`):

- V3-1f: a container job needs 48 MiB more free memory than its `memory_mb`. **Behaviour change.**
- V3-4: certificate renewal survives sleep and clock jumps (V3-4a), fault tests over mTLS (V3-4b), `make build-worker-static` and the remote-worker runbook (V3-4c), the two-machine script (V3-4d), the worker systemd unit (V3-4e).
- V3-5a, V3-5a2 and V3-5b: backup, copy to a second machine, mover, restore drill, restore runbook.
- V3-5c: `GET /metrics` and the scope `metrics:read`.
- V3-5d: coordinator and local worker units, runbook index.
- V3-5e: `make release`, `make verify-release`, compose settings for a second instance.
- V3-5h1: **behaviour changes.** `MINICLOUD_HTTP_ADDR` takes a list; every address must bind or startup fails; with `off` every address must be loopback; if one listener fails later, the coordinator shuts down within 10 s and exits with an error; the start and bind-failure log lines changed.
- V3-5h2: `MINICLOUD_COORDINATOR_URL` takes an ordered list of `https` URLs, with 3 s per connection attempt; `mcbench` refuses a list.
- V3-5i: scope `audit:read`, `after_id` on the audit route, the audit puller.
- V3-5j: `worker distrust`; a distrusted worker exits with 78 and does not restart.
- V3-5k (merged, PR #190): **behaviour changes.** Per-address connection limit and ban, on by default with `on`; a full `MINICLOUD_MAX_CONNS` closes new connections instead of making them wait; loopback and exempt addresses no longer count; an empty port, or port 0 in a list, refuses startup; an allowlist range with host bits set is refused; `MINICLOUD_MAX_CONNS` of 100000 or more needs a larger `MINICLOUD_LIMIT_TABLE_MAX`.

**`docs/PROJECT_STATE.md`.** Current task (still "next V3-5"), current baseline (still `6d61d90`), release entry, V3-5 record.

**`docs/roadmap.md`.** V3-1 row ("V3-1f in progress": it is merged, PR #150), V3-5 row (slices, and "blocked until OD-26"), gate row, "V3–V4 planned".

**`README.md`.** The security boundary paragraph, the release badge and status, links to the runbooks, the known limits of Section 5.

**Also.** `internal/version/version.go`; release notes with upgrade and rollback steps for schema 11 to 17; `docs/release/RELEASE_CHECKLIST.md` (`COMPAT_TAG=v1.4.0`, `make test-docker`, `make test-mixed-fleet`, the drill rule, new tag examples) and the `COMPAT_TAG` default in the `Makefile`; the ADR range in `AGENTS.md`; finished tasks still under Active in `docs/agents/TASKS.md`.

## 8. Questions for the owner

Answered by the orchestrator on 2026-12-23; answer 1 is the owner's own.

1. **`v1.5.0`.**
2. **Yes**, with the isolated second instance of V3-5e: other project name, container, volume and port. Never `minicloud-postgres` or port 5433. Everything created is removed afterwards.
3. **The short check**, together with the upgrade of both laptops: one job on each, Mint's Wi-Fi off and on once, and Mint is not banned.
4. **Yes, before the release.** Done in V3-GATE-G1.
5. **The proposed wording:** "runs jobs in locked-down containers, only from images the owner approved".
6. **Yes, final.** Durgapur does not block the release.
7. **On a copy.** The owner tries `worker distrust` on Mint on a **copy** of the worker's state directory: real binary and real machine, no new CA. The release notes say that a distrust with a full re-enrollment was not tried.
8. **Yes.** OD-06 and OD-13 are answered by V3-2 and V3-1. OD-25 and OD-29 stay open.
9. **Yes**, disclosed in the release notes.
10. **Yes**, marked as starting values.

The questions as they were asked:

1. **Which version number does this release get?** I suggest `v1.5.0`. `make release` refuses `v2.0.0` and higher with today's module path.
2. **May the clean-checkout test create a second PostgreSQL container and volume on Zorin?** It uses other names and another port, so your real database is not touched. Without it, the README setup stays unproven.
3. **Must the two-machine test run again on the release version?** The recorded run is older than two changes to how workers connect. I suggest a short check: upgrade both machines, run one job on each, turn Mint's Wi-Fi off and on once, and check that Mint is not banned. The full test takes about 42 minutes plus setup.
4. **Must the "coordinator was hacked" runbook be finished before the release?** I suggest yes. You asked for this protection, and today only the "stop trusting it" half can be followed.
5. **What may the release say about containers?** I suggest: "runs jobs in locked-down containers, only from images the owner approved". I would not write "safe for any untrusted code".
6. **Is it final that Durgapur does not block the release?** The design says so, but only as a proposal.
7. **Will you try `worker distrust` once on Mint before the release?** It has only been tested by program tests. Afterwards Mint must be enrolled again with a new CA, so all workers and clients need the new CA file. If that is too much, we say in the release notes that it was not tried on a real machine.
8. **May we mark the old questions about node login (OD-06) and the sandbox (OD-13) as answered by V3-2 and V3-1?** And may the questions about a non-Linux machine (OD-25) and the target size (OD-29) stay open after this release?
9. **Is it fine to release while three restore procedures were never tried by you?** They are: replacing the real database, a lost admin token, and a completely new machine. I suggest yes, with a line in the release notes.
10. **Are the untested default limits of V3-5k acceptable for the release?** I suggest yes, marked as starting values.
