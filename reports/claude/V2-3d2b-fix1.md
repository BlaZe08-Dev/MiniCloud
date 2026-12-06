# V2-3d2b fix round 1 (Claude)

**Branch** `agent/claude/V2-3d2b`. **Tip** this report's commit, on top of `9dfc189` (TASKS entry), which is on top of `297e8aa` (merge of `origin/main` at `242fab0`, DOC-SYNC-14). **Final `make gate` on `9dfc189`:** PASS 791 / SKIP 221 / FAIL 0, `DB COVERAGE OK: 559`. **test-db** 338/0/0, **test-security** 84/0/0 (first run, no flake), **test-compat** v1.3.0 and v1.2.0 PASS. All three ran on `7c0c0b6` (the `dc3e033` merge); the later merges changed docs only (see "Numbers"). **Mutants:** 9, all KILLED. **Open questions:** 1 (B8, the 12000 ms value).

Labels: **[Decided]** = fixed by 80/79c or the orchestrator, or measured; **[Proposed]** = my choice.

## Commits

- `af02c4a` fix(worker): other 4xx decline answers are final, 400 MALFORMED_JSON is retried, checks_resources=false logs its cause
- `ac6b7d7` test(api): invalid worker_id on /decline and /result is refused before the repository; the unplaceable member needs both columns
- `7c0c0b6` Merge `origin/main` (`dc3e033`, V2-3d2a audit) into the branch. No conflicts.
- `297e8aa` Merge `origin/main` (`242fab0`, DOC-SYNC-14) into the branch. No conflicts, docs only.
- `9dfc189` docs(tasks): V2-3d2b Active entry
- this report

## A. Other 4xx answers to a decline are final [Decided]

`internal/worker/resource_check.go` `deliverDecline`: a new case after the handled answers. Any 400..499 that is not 408 or 429 logs once ("coordinator refused the decline (final)", with job id, attempt id, status and code) and returns. Nothing more is sent and there is no `/result`. The lease then expires, as after a budget expiry.

- Test: `TestWorker_Decline_Delivery` gains rows for 401, 413 and 422 (one request, executor 0, no `/result`). The new `TestWorker_Decline_RetriedAnswers` covers 408 and 429: the first request fails, the second gets 200, so two requests and no `/result`.
- Mutant: 422 is excluded from the final case, so it is retried until the budget. **KILLED**:
  ```
  --- FAIL: TestWorker_Decline_Delivery/422_UNPROCESSABLE (2.57s)
      resource_check_test.go:503: declines 26 executions 0, want 1 and 0
  ```

## B. 400 `MALFORMED_JSON` is retried [Decided]

`deliverDecline`: a 400 whose code is `MALFORMED_JSON` matches an empty case before the 400 fallback, so it falls through to the retry path. This is the same rule as `isValidationRejection`. Every other 400 still takes the fallback.

- Test: a `TestWorker_Decline_RetriedAnswers` row (400 `MALFORMED_JSON`, then 200) expects two requests and no `/result`. New `TestWorker_Decline_Delivery` row: a 400 with an empty body takes the fallback. The existing row covers 400 `INVALID_REQUEST`.
- Mutant: the `MALFORMED_JSON` case is removed, so the answer takes the fallback. **KILLED**:
  ```
  --- FAIL: TestWorker_Decline_RetriedAnswers/400_MALFORMED_JSON (0.00s)
      resource_check_test.go:572: declines 1 results 1 executions 0, want 2, 0, 0
  ```

## C. Why `checks_resources` is false [Decided]

`checksResources` now logs one `slog.Warn` per registration when it is attached and the answer is false: "registering with checks_resources=false; the coordinator will not place jobs with memory_mb on this worker", with `worker_id` and `cause`. To tell `probe_busy` apart, `errProbeUnavailable` is split into `errProbeUnavailable` (no probe) and `errProbeBusy` (the previous call has not returned). The causes map like this:

- `probe_unavailable`: no probe.
- `probe_busy`: the previous call has not returned.
- `probe_error`: any other error, including the 2 s timeout and a panic.
- `memory_unknown`: no error but nil memory.

The raw error text is never logged. With no node, nothing is logged. No re-registration was added.

- Test: `TestWorker_Register_ChecksResources_FalseLogsCause` checks each cause once, with no raw error text (the probe error is `secret-probe-text` and must not appear). True logs nothing, and no node logs nothing. For `probe_busy`, a hanging probe is used: the first registration gives `probe_error` after the 2 s timeout, and the second gives `probe_busy`.
- Mutant: the log is removed. **KILLED**:
  ```
  --- FAIL: TestWorker_Register_ChecksResources_FalseLogsCause/probe_error (0.00s)
      resource_check_test.go:883: causes [], want [probe_error]; logs {"level":"INFO","msg":"worker successfully registered with coordinator","worker_id":"w1"}
  ... memory_unknown, probe_unavailable likewise
  --- FAIL: TestWorker_Register_ChecksResources_FalseLogsCause/probe_busy (2.00s)
      resource_check_test.go:896: causes [], want [probe_error probe_busy]; ...
  ```

## D. `SetProbeFactory` comment [Decided]

The comment now says "(tests only; call before Run)", like `SetClock`. It is a comment-only change, so there is no mutant.

## 79c G5: invalid worker id on `/decline` and `/result` [Decided]

New test: `TestAPI_DeclineAndResult_InvalidWorkerID` in `internal/api/requirements_test.go`. It uses a real job, attempt and lease token obtained by registering, submitting and polling. Each invalid id is sent on both routes:

- empty
- 129 bytes
- a slash
- a space
- `\u0001`
- the raw byte `\xff`
- `é`

`isValidIdentifier` allows only ASCII `[A-Za-z0-9_-]` up to 128 bytes. Each request must get 400 `INVALID_REQUEST`, with zero repository calls and an unchanged event count. As a control, a 128-byte id reaches the repository (403, one call). `declineSpyRepo` now counts `CommitAttempt` as well as `DeclineAttempt`. The existing `TestAPI_Decline_RefusedBeforeTheRepository` is unchanged and still passes.

- Mutant 1: the check is removed from `HandleDecline` only. **KILLED**: every value gives `403 WORKER_MISMATCH` on `/decline`, and `requirements_test.go:476: 7 refused requests reached the repository`.
- Mutant 2: the check is removed from `HandleReportResult` only. **KILLED**: every value gives `403 WORKER_MISMATCH` on `/result`, and `7 refused requests reached the repository`.

## 79c G4b: unplaceable view needs both columns [Decided]

New test: `TestAPI_JobView_UnplaceableNeedsBothColumns` in `jobview_internal_test.go`. It builds jobs by hand for QUEUED, RETRYING and FAILED:

- since only: no member.
- reason only: no member.
- both set: the member is present with reason and since. QUEUED and RETRYING carry `fails_at`; FAILED does not.

- Mutant 1: `(reason != nil || state == RETRYING) && since != nil`. **KILLED**: `--- FAIL ... panic: runtime error: invalid memory address or nil pointer dereference` at `jobview.go:37` (RETRYING, since only).
- Mutant 2: the since condition is dropped. **KILLED**: the same nil dereference at `jobview.go:37` (reason only).

Both mutants are killed by a panic rather than an assertion. That is still a failing test, because the function dereferences the column that the dropped condition guarded.

## 79c B8: `telemetry_interval_ms` source [Decided: measured]

No test change. The shared wire case `wirePoll` in `internal/storage/storagetest/wire.go` already registers its node with a **7000 ms** interval, which is not the 10000 default, and asserts `telemetry_interval_ms == 7000` exactly. It runs on the memory backend (`internal/api/wire_test.go`) and on PostgreSQL (`internal/storage/postgres/wire_test.go`).

- Mutant: `TelemetryIntervalMS: domain.DefaultTelemetryInterval.Milliseconds()` in `coordinator/assignment.go`. **KILLED** on both backends:
  ```
  --- FAIL: TestAPI_Poll_ResourceCheck_FifoPull / _RoundRobin
      wire.go:690: resource_check map[memory_reserve_mb:1024 telemetry_interval_ms:10000], want memory_reserve_mb 1024 and telemetry_interval_ms 7000
  --- FAIL: TestPostgres_Wire_Poll_ResourceCheck_FifoPull / _RoundRobin
      wire.go:690: (same)
  ```
- [Proposed] I left 7000 in place and did not change it to 12000. The case lives in `storagetest/wire.go`, which is not in the owned files, and 7000 already differs from the default. See the open question.

## Numbers

Baseline: the V2-3d2b report at `fb917f9`/`80cd804`, on `a9802eb`, was 779 / 217 / 0, coverage 555, test-db 333, security 84. The audit merge `dc3e033` adds 8 PASS, 4 SKIP, 4 coverage and 5 test-db (765 − 757, 220 − 216, 558 − 554, 337 − 332). The orchestrator's expectation of 787 / 221, 559 and 338 is therefore that sum.

| Target | Expected | Real (merged tip) | Difference |
|---|---|---|---|
| `make gate` | 787 / 221 / 0 + new | **791 / 221 / 0** | +4: the four new top-level tests (`Decline_RetriedAnswers`, `Register_ChecksResources_FalseLogsCause`, `DeclineAndResult_InvalidWorkerID`, `JobView_UnplaceableNeedsBothColumns`); new table rows are subtests |
| DB COVERAGE | 559 | **559** | none (no new DB test) |
| `make test-db` | 338 | **338 / 0 / 0** | none |
| `make test-security` | 84 | **84 / 0 / 0** | none; `TestFault_OutageRecovery_RateWindow/postgres` passed on the first run, so no rerun was needed |
| `make test-compat` v1.3.0, v1.2.0 | pass | **PASS, PASS** | none |

Where each target ran:

- `make gate` ran on `7c0c0b6` and again on the final `9dfc189`, with the same numbers both times.
- test-db, test-security and test-compat ran on `7c0c0b6`, one after the other, never in parallel.
- Between `7c0c0b6` and `9dfc189` only docs changed: DOC-SYNC-14 and the TASKS entry, with no `.go`, Makefile, scripts, tests or migrations. I did not rerun those three targets on `9dfc189`.

`-race -count=20` passed:

- `internal/worker`: all `TestWorker_Decline_*` and `TestWorker_Register_ChecksResources*`.
- `internal/api`: the two G5 tests, G4b and `TestAPI_Poll_ResourceCheck_*`.
- `internal/storage/postgres`: `TestPostgres_Wire_Poll_ResourceCheck_*`.

## TASKS.md [Decided: owner message]

DOC-SYNC-14 was reported merged (`242fab0`). I added the V2-3d2b Active row and section, following the V2-3d2a pattern. The hold table has no row for `internal/worker`, `internal/platform` or my other paths; the `api`/`coordinator`/`domain`/`storage` rows already read "none, released by V2-3d2a". So there was no hold to release, and I added none, because the branch is finished. Status: "in progress (built; fix round 1 done; awaiting merge and audit)".

## Decided myself [Proposed]

- The split of `errProbeUnavailable` into two errors is the smallest way to tell `probe_busy` from `probe_unavailable`. `finalCheck` still treats both as `probe_unknown`.
- The final-4xx log message says the lease will expire and the job will be reclaimed, mirroring the budget-expiry message.
- B8 keeps 7000 ms (see above).
- G5 adds `é` (valid UTF-8, not allowed) and the 128-byte control on top of the listed values.

## Open questions

1. B8: is the existing 7000 ms case enough, or should `storagetest/wire.go` change to 12000? The change is outside my owned files.

## Not checked

- `make test-outage` (not run, per 80).
- test-db, test-security and test-compat on the final docs-only tip `9dfc189` (they ran on `7c0c0b6`, which has the same code).
- A real `/proc` probe at registration (fake probes only).
