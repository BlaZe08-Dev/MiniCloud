Task: V2-3d2a-audit
Branch: agent/gemini/V2-3d2a-audit
Work tip (last commit before this report): a743e59
Date: 2026-12-06

**Summary.** Verdict: **PASS with findings** (2 Minor, 1 Info; no Blocker or Major findings, no fix round required unless the orchestrator chooses to tighten V1 Unicode key folding on `requirements`). Audited `a9802eb` (V2-3d2a merge on `origin/main`) across all 14 attacks, D1–D6, and 20 mutants in `~/mc-mut-gemini`. Added 3 probe files (`internal/api/zz_audit_v23d2a_test.go`, `internal/coordinator/zz_audit_v23d2a_test.go`, `internal/storage/postgres/zz_audit_v23d2a_test.go`). **Counts before probes (`a9802eb`):** `make gate` PASS 757 / SKIP 216 / FAIL 0 (`DB COVERAGE OK: 554`); `make test-db` 332/0/0; `make test-security` 84/0/0 (after 1 flake rerun of `TestFault_OutageRecovery_RateWindow/postgres`); `make test-compat` PASS (`v1.3.0`, `v1.2.0`). **Counts after probes (`a743e59`):** `make gate` PASS 765 / SKIP 220 / FAIL 0 (`DB COVERAGE OK: 558`); `make test-db` 337/0/0; `make test-security` 84/0/0; `make test-compat` PASS (`v1.3.0`, `v1.2.0`); `-race -count=20` PASS on all new probes; 60 s concurrent lock-order `-race` test PASS (`60.01s`, 6834+ ops). **Not tested:** `make test-outage` (owner-only). Labels: **[Decided]** = measured, seen in code, or fixed by ADR/spec; **[Proposed]** = recommendation.

## Findings

- **F-V2-3d2a-audit-1** (Severity: Minor, Needs fix round: No — orchestrator decision): `decodeRequirements` (`internal/api/handlers.go:222`) uses `json.DefaultOptionsV1()`, which matches struct field names using Go's `strings.EqualFold`. As a result, `{"o\u017f":"linux"}` (Unicode long-s `ſ`, U+017F) is accepted with HTTP 201 and stored as `requirements.os = "linux"` instead of being rejected as an unknown member. **[Decided]** Evidence (failing probe kept out of commit per audit spec):
  ```
  === RUN   TestAuditV23d2a_Attack1_TwoPassDecodeDifferential/unicode_fold_long-s_oſ
  2026/12/06 06:19:22 INFO job submitted and queued job_id=job_3_a46a79460598 task_type=echo state=QUEUED max_attempts=3
      zz_audit_v23d2a_test.go:123: status=201 (body={"id":"job_3_a46a79460598",...,"requirements":{"os":"linux"},...}), want 400 (code=INVALID_REQUEST)
  ```
- **F-V2-3d2a-audit-2** (Severity: Minor, Needs fix round: No): Mutant `G5-handle-decline-skips-worker-id` survived `TestAPI_Decline_Rejections` because `TestAPI_Decline_Rejections` tests worker mismatch (403 `WORKER_MISMATCH`) rather than an invalid `worker_id` identifier (400 `INVALID_REQUEST`), so skipping `isValidIdentifier(req.WorkerID)` in `HandleDecline` reaches the repository and returns 403 instead of 400. Production code in `internal/api/handlers.go:672` is correct. **[Decided]**
- **F-V2-3d2a-audit-3** (Severity: Info, Needs fix round: No): Mutant `G4-unplaceable-on-retrying-no-reason` survived `TestAPI_JobView_ByteIdenticalWithoutPlacement` because no test constructs a `RETRYING` job with `UnplaceableSince != nil` and `UnplaceableReason == nil` (unreachable from valid states). **[Decided]**

## Attacks 1 to 14 (one result line each)

1. **Two-pass decode differential:** 17/18 cases matched spec (`MEMORY_MB`/`Memory_Mb`/escaped `\u006demory_mb` accepted; duplicate case-fold, `os`+`o\u017f`, Kelvin-sign `mem\u212ary_mb`, `1e3`, `512.0`, `-0`, `0512`, `1e999`, `1e20`, trailing data rejected with 0 jobs created; top-level `memory_mb` ignored); 1 finding (`{"o\u017f":"linux"}` accepted as `os: "linux"`, see `F-V2-3d2a-audit-1`). **[Decided]**
2. **Job view byte identity and leaks:** `TestAuditV23d2a_Attack2_JobViewByteIdentityAndLeaks` passed; `GET /v1/jobs/{id}` bytes matched `jsonv2.Marshal` (`DefaultOptionsV1`, `EscapeForHTML(false)`, `EscapeForJS(false)`) across `QUEUED`, `RUNNING`, `CANCEL_REQUESTED`, `CANCELLED`, `SUCCEEDED`, with zero hidden fields (`assigned_node_id`, `waiting_since`, `unplaceable_episode_at`, `unplaceable`, `requirements`) leaked. **[Decided]**
3. **`unplaceable` lifecycle:** `TestAuditV23d2a_Attack3_UnplaceableLifecycle` passed; verified transitions `no_node` -> `os` -> `memory` -> cleared, `fails_at` tracking live limit changes (`since + 1h` -> `since + 2h`), UTC timestamps, and `detail` <= 256 ASCII bytes. **[Decided]**
4. **Decline authorization matrix (both backends):** `TestAuditV23d2a_Attack4_DeclineAuthMatrix` (memory) and `TestPostgres_AuditV23d2a_Attack4_DeclineAuthMatrix` (PostgreSQL) passed; all auth/malformed/mismatch cases matched `/result` status/code with 0 events written, AM-8 expired-before-sweep accepted, swept `LOST` returned 409 `LEASE_EXPIRED` with 0 events, and 100x concurrent replay produced 1 `200` and 99 `409` with 1 event. **[Decided]**
5. **Poll `resource_check`:** (a) `TestPostgres_AuditV23d2a_Attack5_PollResourceCheck` verified `memory_reserve_mb == ReserveMB(8192 MiB) = 1024`, `telemetry_interval_ms == 12000`, and DB attempt `node_id`/`demand_memory_mb` across `fifo_pull`, `round_robin` own arm, `round_robin` `lapses` fallback, and `age` fallback; (b) undelivered attempt on node-read failure returns bare 500, is reclaimed by `SweepExpiredLeases` as `LOST` (`LEASE_EXPIRED`), and costs 1 used attempt (`UsedAttempts` excludes only `DECLINED`), reachable only by local-only node-route callers; (c) `os`-only job omits `requirements` and `resource_check`. **[Decided]**
6. **Non-local-only exposure:** `TestAuditV23d2a_Attack6_NonLocalOnlyExposure` (memory) and `TestPostgres_AuditV23d2a_Attack6_NonLocalOnlyExposure` (PostgreSQL) passed; `GET /v1/nodes` is 404, `GET /v1/workers` strips `node_id`, and `201`/`GET /v1/jobs/{id}`/`poll`/`decline` never leak `node_id`; exposure is bounded to at most 4 OS/arch values and 1 memory figure in `unplaceable.detail`. **[Decided]**
7. **`checks_resources` registration:** `TestAuditV23d2a_Attack7_ChecksResourcesRegistration` passed; non-booleans and duplicates return 400 `MALFORMED_JSON`, re-registering without the field resets it to `false`, and a worker with `checks_resources: true` and no `node_id` never receives a demand job under either `fifo_pull` or `round_robin`. **[Decided]**
8. **Locks:** (a) `git diff b7016e3..a9802eb -- internal/coordinator/` confirms `SetMaxDeclines` (startup setter) is the only new `s.mu` taker; (b) `TestAuditV23d2a_Attack8_ConcurrentLockOrder` passed for `60.01s` under `-race` with `MINICLOUD_AUDIT_60S=1` (`6834+` ops, no deadlock, no race); (c) writers take `s.mu` then `settingsMu`, and lock-free readers take `settingsMu.RLock` only. **[Decided]**
9. **Cap and cool-down wiring:** `TestPostgres_AuditV23d2a_Attack9_CapAndCooldownWiring` passed; `LoadCoordinatorConfig` and `SetMaxDeclines` both reject `0`, `21`, `-1`, real HTTP declines on PostgreSQL fail at cap `1`, `2`, and `20`, and `JOB_DECLINED.details.cooldown_until` reflects the configured `7m` cool-down. **[Decided]**
10. **Old wire (`v1.3.0`):** Built `v1.3.0` `worker` and `mc` from tag `v1.3.0` in a throwaway worktree and ran against the new coordinator on PostgreSQL; `register`, `heartbeat`, `poll`, `echo` completion (`SUCCEEDED`), `sleep` renewal, and `cancel` (`CANCELLED`) all succeeded. **[Decided]**
11. **Count sites:** Static search across `cmd/`, `tests/`, `internal/api/`, `internal/coordinator/`, `internal/domain/` found no other `len(attempts)` budget calculation (`cmd/mc/main.go:246` is total display only; `internal/api/handlers.go:323` is slice preallocation). **[Decided]**
12. **Logs:** `TestAuditV23d2a_Attack12_Logs` passed; captured `slog` JSON logs never contained the lease token or raw invalid IDs, and logged valid `job_id` as a structured attribute. **[Decided]**
13. **Decline as a lock-contention lever:** Under 200 concurrent bad-token requests against the same job and attempt on PostgreSQL (`fifo_pull`), `CancelJob` / `CommitResult` latencies were `83.7ms/14.9ms`, `80.6ms/22.1ms`, `106.5ms/8.7ms` (against `/result` storm) vs `86.4ms/72.4ms`, `70.2ms/21.2ms`, `80.7ms/6.8ms` (against `/decline` storm); decline is not worse than `/result`. **[Decided]**
14. **Test-compat tag cap:** `scripts/test-compat.sh` exited 0 (SKIP) for 63 and 64 ASCII chars, and exited 2 for 65 chars, 5000 chars, 64 multibyte chars (128 bytes under `LC_ALL=C`), newline, CR, tab, and leading `-`. **[Decided]**

## Mutants (`~/mc-mut-gemini`, removed after run)

| Mutant | Result | Output / Note |
|---|---|---|
| `B1-unknown-key-accepted` | KILLED | `--- FAIL: TestAPI_Submit_Requirements_Rejected (0.01s)` |
| `B2-wrong-type-mapped-invalid` | KILLED | `--- FAIL: TestAPI_Submit_Requirements_Rejected (0.01s)` |
| `B3-unplaceable-on-cancelled` | KILLED | `--- FAIL: TestAPI_JobView_CancelledAfterMarkedShowsNothing (0.00s)` |
| `B4-fails-at-on-failed` | KILLED | `--- FAIL: TestAPI_JobView_FailedUnplaceable (0.00s)` |
| `B5-fails-at-from-now` | KILLED | `--- FAIL: TestAPI_JobView_FailsAtFromSinceAndLimitZero (0.00s)` |
| `B6-requirements-missing-assignment` | KILLED | `--- FAIL: TestAPI_Poll_ResourceCheck_FifoPull (0.00s)` |
| `B7-reserve-without-percent` | KILLED | `--- FAIL: TestAPI_Poll_ResourceCheck_FifoPull (0.00s)` |
| `B8-telemetry-from-default` | Note | `7000` matched test node's `7s`; builder used `10000` (`DefaultNodeTelemetryInterval`) |
| `B9-decline-not-allowed-500` | KILLED | `--- FAIL: TestAPI_Decline_ZeroDemandNotAllowed (0.00s)` |
| `B10-reason-validation-removed` | KILLED | `--- FAIL: TestAPI_Decline_RefusedBeforeTheRepository (0.00s)` |
| `B11-SetMaxDeclines-not-called` | KILLED | `--- FAIL: TestMain_ApplyPlacementConfig_CapReachesTheRepository (0.00s)` |
| `B12-checks-resources-dropped` | KILLED | `--- FAIL: TestAPI_Register_ChecksResources_StoredAndListed (0.00s)` |
| `B13-pg-claim-no-node-snapshot` | KILLED | `--- FAIL: TestPostgres_Wire_Poll_ResourceCheck_FifoPull (0.25s)` |
| `B14-UnplaceableTimeout-takes-s-mu` | KILLED | `--- FAIL: TestService_JobViewAndDecline_DoNotWaitOnTheServiceLock (1.00s)` |
| `G1-decodeReq-skip-pass2-len1` | KILLED | `--- FAIL: TestAPI_Submit_Requirements_Rejected (0.01s)` |
| `G2-Validate-skipped-os` | KILLED | `--- FAIL: TestAPI_Submit_Requirements_Rejected (0.01s)` |
| `G3-resource-check-on-os-only` | KILLED | `--- FAIL: TestAPI_Poll_ResourceCheck_FifoPull (0.00s)` |
| `G4-newJobResponse-mutates-job` | KILLED | `--- FAIL: TestAPI_JobView_Reasons (0.00s)` |
| `G4b-unplaceable-on-retrying-no-reason` | SURVIVED | See `F-V2-3d2a-audit-3` (unreachable state) |
| `G5-handle-decline-skips-worker-id` | SURVIVED | See `F-V2-3d2a-audit-2` (falls through to 403 `WORKER_MISMATCH`) |
| `G6-tag-cap-ge` | KILLED | `--- FAIL: TestCompatScript_TagLengthCap (0.00s)` |

## Orchestrator decisions D1–D6

- **D1:** Agree. `unplaceable.detail` is required by ADR-0023 Section 6.1.2/OV-14 and never leaks `node_id` (Attack 6). **[Decided]**
- **D2:** Agree. `fails_at = since + current_timeout`, omitted when timeout is 0 or job is `FAILED` (Attack 3). **[Decided]**
- **D3:** Agree. Bare 500 on post-claim node-read failure avoids leaking node existence and `SweepExpiredLeases` reclaims it as `LOST` (`LEASE_EXPIRED`), costing 1 used attempt; only local-only callers can mutate nodes (Attack 5b). **[Decided]**
- **D4:** Agree. Returning 409 `STALE_ATTEMPT_REJECTED` for an unknown attempt of an existing job matches `/result` (Attack 4). **[Decided]**
- **D5:** Agree. `DefaultMaxAttempts()` pre-existed V2-3d2a; no new request path takes `s.mu` (Attack 8a). **[Decided]**
- **D6:** Agree. Workers with `checks_resources: true` and no `node_id` are excluded from demand jobs under both `fifo_pull` and `round_robin` (Attack 7). **[Decided]**

## Commands and real output

Baseline on `a9802eb`:
- `make gate`: `PASS 757 SKIP 216 FAIL 0`, `DB COVERAGE OK: 554 database skips, each in exactly one target`.
- `make test-db`: `DB_EXIT=0`, `DB PASS 332 SKIP 0 FAIL 0`.
- `make test-security`: run 1 had `SEC PASS 83 SKIP 0 FAIL 1` (`TestFault_OutageRecovery_RateWindow/postgres` known timing flake); rerun passed `SEC2_EXIT=0`, `SEC2 PASS 84 SKIP 0 FAIL 0`.
- `make test-compat` (`v1.3.0`, `v1.2.0` with URL exported): both `PASS`.

After probes (`a743e59`):
- `go test -race -count=20 -run 'TestAuditV23d2a_' ./internal/api/ ./internal/coordinator/` and `TestPostgres_AuditV23d2a_` `./internal/storage/postgres/`: all `ok` (`13.860s`, `21.173s`, `36.886s`).
- `MINICLOUD_AUDIT_60S=1 go test -v -race -run 'TestAuditV23d2a_Attack8_' ./internal/coordinator/`: `--- PASS: TestAuditV23d2a_Attack8_ConcurrentLockOrder (60.01s)`.
- `make gate`: `PASS 765 SKIP 220 FAIL 0`, `DB COVERAGE OK: 558 database skips, each in exactly one target`.
- `make test-db`: `DB_EXIT=0 DB PASS 337 SKIP 0 FAIL 0` (note: an earlier run while `make test-security` ran concurrently hit `AssignmentPassLockID` contention on 2 tests; sequential run passed 337/0/0).
- `make test-security`: `SEC_EXIT=0 SEC PASS 84 SKIP 0 FAIL 0`.
- `make test-compat`: `PASS: test-compat v1.3.0`, `PASS: test-compat v1.2.0`.
- `make test-outage`: not run (owner-only).
