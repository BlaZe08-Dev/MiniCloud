Task: V2-3d2b-audit
Branch: agent/gemini/V2-3d2b-audit
Work tip (last commit before this report): e607a52
Date: 2026-12-06

**Summary.** Verdict: **PASS (with minor follow-ups)** — follow-up reproduction with a recording proxy and controls established that `F-V2-3d2b-audit-1` is **(C) not reproducible** (`[Decided]`). On `94562bc` (V2-3d2b merge), the core memory check (`MemoryFits`, `WorkerMemoryCheck`, `Admit` rule 5), `checkMu` serialization, 2 s hung-probe abandon/recovery, `deliverDecline` status/retry/budget/fallback matrix, Part 0 `DefaultMaxAttempts` lock separation, PostgreSQL two-worker admission, and rolling-upgrade registration against real `v1.3.0` and `v1.2.0` coordinators all passed (`[Decided]`). Two minor findings (`F-V2-3d2b-audit-2`, `F-V2-3d2b-audit-3`) and surviving mutant `M25` are scheduled for fix round 2 (`reports/claude/V2-3d2b-fix2.md`); `A8` is accepted (log-only difference); `F-V2-3d2b-audit-4` is Info, pre-existing. Baseline gates on `94562bc`: `make gate` 791/221/0 (`DB COVERAGE OK: 559`), `make test-db` 338/0/0, `make test-security` 84/0/0, `make test-compat` v1.3.0/v1.2.0 PASS. After adding our 3 probe files (`d7f859d`): `make gate` 802/224/0 (`DB COVERAGE OK: 562`), `make test-db` 341/0/0, `make test-security` 84/0/0, `make test-compat` PASS. After adding `TestAudit_V23d2b_Attack11_RegisterBodyWithV130Decoder` (`e607a52`): `make gate` 803/224/0 (`DB COVERAGE OK: 562`).

## Verdict

**PASS (with minor follow-ups)** — `F-V2-3d2b-audit-1` is **(C) not reproducible** (no Blocker remains; `v1.3.0` and `v1.2.0` coordinators both accept `worker-94562bc` with `"checks_resources": false` and `true`). `F-V2-3d2b-audit-2`, `F-V2-3d2b-audit-3`, and `M25` are scheduled for fix round 2 (`reports/claude/V2-3d2b-fix2.md`).

## Findings

- **F-V2-3d2b-audit-1** | **Not reproducible (C) — withdrawn from Blocker** | `internal/worker/client.go` (`postRegister`) | **[Decided / executed]**
  - **Code reading correction:** `v1.3.0:internal/api/handlers.go:112` (`decodeJSONBody`) uses `json.DefaultOptionsV1()` and `jsontext.AllowDuplicateNames(false)` — unknown members are ignored, NOT rejected (`DisallowUnknownFields()` is not set anywhere in `v1.3.0` or `v1.2.0`; `v1.2.0:internal/api/handlers.go:344` uses `json.NewDecoder(r.Body).Decode(&req)`, which also ignores unknown members). The earlier report sentence claiming `decodeJSONBody` sets `DisallowUnknownFields()` was wrong.
  - **Follow-up reproduction & controls (tags `v1.3.0` = `459ff4f31cee765ce8b5b626593db60b3c71c585`, `v1.2.0` = `ab7c9217cbb39de0965d60208e821d4e973cd059`, clean detached worktrees, `minicloud_gemini_test`):**
    - Recording proxy (`POST /v1/workers/register` against `coordinator-v1.3.0`): `worker-94562bc` (`id="compat-probe-94562bc"`) sent `{"available_slots":4,"checks_resources":false,"executes_concurrently":true,"id":"compat-probe-94562bc","supported_tasks":["echo","sleep","sha256_loop"],"total_slots":4,"version":"v1.3.0"}` and received `HTTP 200` `{"heartbeat_interval_seconds":2,"status":"REGISTERED"}` (coordinator log: `msg="worker registered" worker_id="compat-probe-94562bc"`).
    - Controls against `v1.3.0` coordinator: `worker-a9802eb`, `worker-dc3e033`, `worker-94562bc`, and `worker-v1.3.0` (`id="compat-probe-v130"`) all registered with `HTTP 200`. `curl` replays with `"checks_resources":false`, `"checks_resources":true`, and without `checks_resources` all returned `HTTP 200`.
    - Controls against `v1.2.0` coordinator: `worker-94562bc` (`id="compat-probe-94562bc"`) and `curl` with `"checks_resources":false` both returned `HTTP 200` `{"heartbeat_interval_seconds":2,"status":"REGISTERED"}`.
    - What differed in a 400 case: when `MINICLOUD_WORKER_ID` contains a dot (e.g. `compat-probe-v1.3.0` in our first control), `v1.3.0` returns `HTTP 400` `{"error":{"code":"INVALID_REQUEST","message":"invalid worker id"}}` because `isValidIdentifier` rejects `.`. The original audit run's 400 was not captured with its request/response body and is not reproducible for `"checks_resources"`.
  - **Probe test added:** `TestAudit_V23d2b_Attack11_RegisterBodyWithV130Decoder` in `internal/worker/zz_audit_v23d2b_test.go` (`e607a52`) tests the real `worker.Agent` register body (`checks_resources_false` and `checks_resources_true`) against `v1.3.0`'s `json.DefaultOptionsV1()` + `jsontext.AllowDuplicateNames(false)` decoder and passes (`[Decided]`).

- **F-V2-3d2b-audit-2** | **Minor** | `internal/worker/resource_check_test.go` (`TestWorker_Decline_Delivery`) | **[Decided / executed]**
  - **Evidence:** Auditor mutant `A6` (removing `url.PathEscape` in `declineOnce`) **survived** `TestWorker_Decline_Delivery` because the test does not assert `r.URL.EscapedPath()` equals `/v1/jobs/job%2F1/attempts/att%2F1/decline`.
  - **Status:** scheduled for fix round 2 (`reports/claude/V2-3d2b-fix2.md`).

- **F-V2-3d2b-audit-3** | **Minor** | `internal/worker/resource_check.go:147-164` (`finalCheck` / `forgetCheck`) | **[Decided / executed]**
  - **Evidence:** In `TestAudit_V23d2b_Attack5_CheckedBookkeeping/duplicate_attempt_undercount_precise`, when two copies of the same `attempt_id` (`att-dup`, 600 MiB) run concurrently on a 1000 MiB worker and copy 1 finishes first, `forgetCheck` deletes the single map entry while copy 2 is still running. A concurrent `att-other` (600 MiB) then sees `recent_mib=0` and runs alongside copy 2 (window = remaining runtime of copy 2 up to `telemetry_interval_ms`).
  - **Status:** scheduled for fix round 2 (`reports/claude/V2-3d2b-fix2.md`).

- **F-V2-3d2b-audit-4** | **Info** | `internal/worker/client.go:188-190` (`Agent.httpClient`) | **[Decided / executed]**
  - **Evidence:** `Agent.httpClient` has no `CheckRedirect` policy (`&http.Client{Timeout: 15 * time.Second}`). In Attack 6b, `307`/`308` redirects forward the `POST` body including `lease_token` to a second listener. Tested against `a9802eb` `/result`: identical pre-existing behaviour (`method=POST hasToken=true bodyLen=125` on 307/308; `GET` with `bodyLen=0` on 301/302). Not new in V2-3d2b.
  - **Needs fix round:** No (pre-existing); the coordinator is trusted for placement and already receives the token; a redirect adds no party that a hostile coordinator could not already reach.

## Attacks (1 to 15)

1. **One memory test, three callers:** Nothing found (`TestAudit_V23d2b_Attack1_OneMemoryTestThreeCallers`, `0.60s`): 0 mismatches across all boundary Cartesian products, 1,000,000 random inputs vs `math/big` reference, `WorkerMemoryCheck`, and `Admit` rule 5 vs `a9802eb` inline formula. [Decided / executed]
2. **Hostile `resource_check` and `requirements`:** Nothing found (`TestAudit_V23d2b_Attack2_HostileJSONAssignments`, `0.06s`): 23 JSON wire cases; wrong types (`"1"`, `1e30`, `bool`) and 5 MiB `requirements` fail JSON decode / `MaxPollResponseBytes` cleanly; out-of-range `memory_mb` / `resource_check` fail closed as `probe_unknown` with 0 probe calls; duplicate members decode last-wins (`memory`, 0 execs); 0 panics, 0 wraps. [Decided / executed]
3. **Check, lease and renewal races:** Nothing found (`TestAudit_V23d2b_Attack3_CheckLeaseRenewalRacesAndLeak`, `0.43s`): `/renew` 409 while decline is in flight stops delivery cleanly (0 execs, 0 `/result`, <=1 decline); 1,000 mixed attempts leak 0 goroutines and 0 `checked` entries. [Decided / executed]
4. **Probe misbehaviour:** Nothing found (`TestAudit_V23d2b_Attack4_ProbeMisbehaviour`, `2.06s`): error+value -> `probe_unknown`; panic at registration -> `checks_resources=false`; 2.5 s hang -> abandoned at 2 s (`probe_unknown`), immediate fail while hung, recovers after return; negative available bytes -> `memory` (`DeclineMemory`), which agrees with ADR-0023 Section 7.5 ("a failed test gives `memory`") and `MemoryFits`. [Decided / executed]
5. **`checked` bookkeeping:** **Minor (`F-V2-3d2b-audit-3`)** (`TestAudit_V23d2b_Attack5_CheckedBookkeeping`, `3.23s`): 10,000 mixed attempts leak 0 entries, but duplicate `attempt_id` delivery undercounts `recent_mib=0` once copy 1 finishes while copy 2 still runs. [Decided / executed]
6. **Decline delivery matrix & redirects:** **Info (`F-V2-3d2b-audit-4`)** (`TestAudit_V23d2b_Attack6_DeclineMatrixAndRedirects`, `0.54s`): full 200..599 status sweep matches E1/E2 (note: 201..299 retry, only 200 is accepted); `httpClient` has no `CheckRedirect` policy so 307/308 forward `lease_token` (pre-existing on `a9802eb` `/result` too). [Decided / executed]
7. **Registration and `checks_resources`:** Nothing found (`TestAudit_V23d2b_Attack7_RegistrationLockAndProbeTiming`, `1.90s`): slow 1.9 s probe holds `register` (`a.mu`) for `1.902s`, while `availableSlots` + `SendHeartbeatForTest` complete in `1.010ms` without waiting. [Decided / executed]
8. **Locks and Part 0:** Nothing found (`TestPostgresAudit_V23d2b_Attack8_Part0AndLocks`, `60.56s` with `MINICLOUD_AUDIT_60S=1`): 60 s concurrent submit/read/settings-writer/poll/renew/commit under `-race` with deadlock watchdog passed; lock order `s.mu` then `settingsMu` verified in `internal/coordinator/*.go`; `DefaultMaxAttempts` reads under `settingsMu.RLock()`. [Decided / executed]
9. **Two workers, one node, same instant:** Nothing found (`TestPostgresAudit_V23d2b_Attack9_TwoWorkersOneNodeSameInstant`, `164.76s` for 200 iters with `MINICLOUD_AUDIT_200=1`): `overcommitted=0 (maxActive>1)` across all 200 iterations on PostgreSQL; coordinator admission (`reserved + recent`) serialized the two 600 MiB jobs on 988 MiB usable memory. [Decided / executed]
10. **The real Linux probe:** Nothing found (`TestPostgresAudit_V23d2b_Attack10_RealLinuxProbe`, `0.77s`): real `platform.NewProbe` against PostgreSQL sets `checks_resources=true` and runs 1 MiB job to `SUCCEEDED`; against `httptest` with `overDemand=7224 MiB` (`MemAvailable=6712 MiB` in `/proc/meminfo`), declines `memory` with `available_mib=6712`. Container without `MemAvailable` not reproduced (host has `MemAvailable`). [Decided / executed]
11. **Old coordinators:** Nothing found (`F-V2-3d2b-audit-1` is **(C) not reproducible**): real `v1.3.0` (`459ff4f3`) and `v1.2.0` (`ab7c9217`) coordinators both accept `worker-94562bc` (with `"checks_resources": false` and `true`) with `HTTP 200` `{"heartbeat_interval_seconds":2,"status":"REGISTERED"}`; `TestAudit_V23d2b_Attack11_RegisterBodyWithV130Decoder` (`0.41s`) passes against `v1.3.0`'s `json.DefaultOptionsV1()` + `jsontext.AllowDuplicateNames(false)` decoder. [Decided / executed]
12. **Logs:** Nothing found (`TestAudit_V23d2b_Attack12_LogsSafety`, `0.00s`): distinctive lease token and probe panic secret never appear in `slog` JSON output; hostile codes filtered by `safeCode`. [Decided / executed]
13. **Delivery budget, backoff and fallback timing:** Nothing found (`TestAudit_V23d2b_Attack13_BudgetAndFallbackRenewal`, `0.04s`): 404 fallback `/result` with 503 retry keeps lease renewal running (`renews >= 1`, `results >= 2`). [Decided / executed]
14. **Check ordering and the slot:** Nothing found (`TestAudit_V23d2b_Attack14_NSlotsSimultaneousDemand`, `0.00s`): 6 simultaneous 300 MiB assignments on 1000 MiB worker -> at most 3 execute, remainder decline `memory`. [Decided / executed]
15. **Test seams:** Confirmed by code reading (`TestAudit_V23d2b_Attack15_ZeroValueAgentSeams`): zero-value `Agent` without `NewAgent` has `now == nil` (panics at `ExecuteAndReport` line 844) and `checked == nil` (`finalCheck` recovers nil-map write as `probe_unknown`); `SetProbeFactory` is documented "call before Run". [Confirmed by code reading / executed]

## Mutant table (`~/mc-mut-gemini`, removed after run)

| # | Mutant | Killing test | Result |
|---|---|---|---|
| M01 | `MemoryFits` `>=` -> `>` | `TestDomain_MemoryFits_BoundaryThroughAdmit` | KILLED |
| M04 | `Admit` rule 5 bypasses `MemoryFits` | `TestDomain_MemoryFits_BoundaryThroughAdmit` | KILLED |
| M05 | `WorkerMemoryCheck` nil -> `memory` | `TestDomain_WorkerMemoryCheck_Table` | KILLED |
| M09 | `finalCheck` moved before renewal | `TestWorker_Decline_RenewalRunsWhileRetrying` | KILLED |
| M10 | executor runs after decline | `TestWorker_Check_Decisions` | KILLED |
| M12 | 409 retried in `deliverDecline` | `TestWorker_Decline_Delivery/409_JOB_ALREADY_TERMINAL` | KILLED |
| M13 | 404 unrecognised code final silently | `TestWorker_Decline_Delivery` | KILLED |
| M16 | budget removed (`ctx.Done()`) | `TestWorker_Decline_BudgetExpiryStops` | KILLED |
| M17 | lost lease still sends | `TestWorker_Decline_LostLeaseSendsNothing` | KILLED |
| M25 | `checkMu` removed (`-count=20` and `-count=50`) | `TestWorker_Check_OwnRecent_TwoArrivingTogether` | SURVIVED (probabilistic at <=50); scheduled for fix round 2 (`reports/claude/V2-3d2b-fix2.md`) |
| M26 | `DefaultMaxAttempts` takes `s.mu` | `TestService_JobViewAndDecline_DoNotWaitOnTheServiceLock` | KILLED |
| Fix-422 | 422 excluded from final 4xx case | `TestWorker_Decline_Delivery/422_UNPROCESSABLE` | KILLED |
| Fix-MALFORMED_JSON | 400 `MALFORMED_JSON` takes fallback | `TestWorker_Decline_RetriedAnswers/400_MALFORMED_JSON` | KILLED |
| Fix-LogRemoved | `checks_resources=false` log removed | `TestWorker_Register_ChecksResources_FalseLogsCause` | KILLED |
| A1 | `probeBusy` never reset | `TestWorker_Check_ProbeHangs` | KILLED |
| A2 | `ownRecent` window `>=` instead of `>` | `TestWorker_Check_OwnRecent_Window` | KILLED (10s timeout) |
| A3 | `forgetCheck` deletes by `JobID` | `TestWorker_Check_RecordRemovedOnEveryExit` | KILLED |
| A4 | `deliverDecline` retries 403 | `TestWorker_Decline_Delivery` | KILLED |
| A5 | fallback `/result` exit code 0 | `TestWorker_Decline_Delivery` | KILLED |
| A6 | `declineOnce` omits `url.PathEscape` | `TestWorker_Decline_Delivery` | SURVIVED (`F-V2-3d2b-audit-2`) |
| A8 | `deliveryBudget` `expired` always false | `TestWorker_Decline_BudgetExpiryStops` | SURVIVED (accepted, log-only difference) |

## Orchestrator decisions E1 to E7

- **E1 (Agree):** 404 without recognised code, 405, and 400 (non-`MALFORMED_JSON`) emit one `TRANSIENT` `/result` and never run the job. Verified in `TestAudit_V23d2b_Attack6_DeclineMatrixAndRedirects`.
- **E2 (Agree):** Other 4xx (not 408/429) are final and silent; 5xx, 408, 429, 400 `MALFORMED_JSON`, and transport errors retry until `ResultDeliveryBudget`.
- **E3 (Agree):** Demand job with missing or out-of-range `resource_check` fails closed as `probe_unknown` with 0 probe calls; non-demand job makes 0 probe calls.
- **E4 (Agree):** `checks_resources` is computed once per registration and logs `cause` on failure while attached.
- **E5 (Agree):** `ownRecent` counts only this worker's active passing attempts within one interval; Attack 9 (200 iterations on PostgreSQL) confirmed coordinator admission prevents simultaneous overcommit between two workers on one node.
- **E6 (Agree):** Hung probe is abandoned at 2 s and subsequent checks fail fast (`probe_unknown` / `probe_busy`) until it returns.
- **E7 (Agree):** Hostile coordinator cannot crash the worker or make it run what it would refuse; rolling-upgrade registration against real `v1.3.0` and `v1.2.0` coordinators succeeds with `HTTP 200` (`F-V2-3d2b-audit-1` not reproducible). [Decided / executed]

## Counts and commands (all executed)

| Check | Baseline (`94562bc`) | With probes (`d7f859d`) | With Attack 11 probe (`e607a52`) |
|---|---|---|---|
| `make gate` | PASS 791 / SKIP 221 / FAIL 0 (`DB COVERAGE OK: 559`) | PASS 802 / SKIP 224 / FAIL 0 (`DB COVERAGE OK: 562`) | PASS 803 / SKIP 224 / FAIL 0 (`DB COVERAGE OK: 562`) |
| `make test-db` | PASS 338 / SKIP 0 / FAIL 0 | PASS 341 / SKIP 0 / FAIL 0 | — |
| `make test-security` | PASS 84 / SKIP 0 / FAIL 0 | PASS 84 / SKIP 0 / FAIL 0 | — |
| `make test-compat` (`v1.3.0`, `v1.2.0`) | PASS, PASS | PASS, PASS | — |
| `-race -count=20` new probes | — | `internal/domain` 13.382s, `internal/worker` 169.452s, `tests/integration` 111.732s (all PASS) | — |

Not tested: `make test-outage` (owner-only per spec); container without `/proc/meminfo` `MemAvailable`.
