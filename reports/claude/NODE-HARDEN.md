Task: NODE-HARDEN
Branch: agent/claude/NODE-HARDEN
Work tip: beb606f
Date: 2026-12-01

# NODE-HARDEN final report (builder: Claude Code, auditor: Gemini)

NODE-HARDEN is built on `agent/claude/NODE-HARDEN`, with base origin/main 67aaf49. Each part is a separate commit, and every commit passed `make gate`. Everything is pushed. I did not merge, open a PR or create a tag.

| Part | Commit | Gate at that commit (PASS / SKIP / FAIL) |
|---|---|---|
| A, coordinator-assigned interval and expiry | 862b8d0 | 590 / 141 / 0 |
| B, the worker follows the assigned interval, F-AUDIT-1/2, AUD-1 | cf114d4 | 597 / 141 / 0 |
| C, hardware change window | 0b7d07e | 598 / 142 / 0 |
| D, `display_name` rejects Cc/Cf/Zl/Zp | 87fb5ac | 598 / 142 / 0 |
| E0, mcbench s5 sets the interval on the coordinator | 336b34f | 599 / 142 / 0 |
| E, docs | beb606f | 599 / 142 / 0 |

## What changed, by part

### A. Coordinator-assigned telemetry interval
- `internal/domain/node.go`:
  - `DefaultTelemetryInterval` 10 s, `Min` 1 s, `Max` 5 min.
  - `TelemetryStaleMultiplier = 3` (:85).
  - `ValidateTelemetryInterval` (:89) and `TelemetryExpiresAt` (:98).
  - `NodeView.TelemetryIntervalMS`, plus `NodeTelemetryView.ExpiresAt` and `Stale`.
- `internal/storage/postgres/migrations/000008_node_telemetry_interval.sql`:
  - `nodes.telemetry_interval_ms` INTEGER NOT NULL DEFAULT 10000, CHECK 1000..300000.
  - `node_telemetry.expires_at` NOT NULL, CHECK `expires_at > received_at`.
  - Existing rows are backfilled as `received_at + 3 × 10 s`.
- Repositories:
  - Memory (`internal/storage/inmemory_nodes.go:178`) and PostgreSQL (`internal/storage/postgres/nodes.go:216`) compute `expires_at` from the interval stored **before** the reply, then store the current interval.
  - `stale` is `now >= expires_at` (`inmemory_nodes.go:280`; in PostgreSQL, `clock_timestamp() >= expires_at`).
- `internal/storage/repository.go`: the signatures of `RegisterNode` and `RecordNodeTelemetry` carry the interval (an approved extra file).
- Coordinator and API:
  - `internal/coordinator/nodes.go:38` adds `SetNodeTelemetryInterval`; `RecordNodeTelemetry` (:90) returns the current interval.
  - `internal/api/nodes.go:47,68`: both 200 replies carry `telemetry_interval_ms`.
- `internal/config/config.go:233`: bounds error. `cmd/coordinator/main.go` wires the setting.

### B. The worker follows the assigned interval
- `internal/worker/node.go`:
  - Line 73: one info line when the env key is set; the worker continues.
  - `takeInterval` (:159) accepts only 1000..300000 ms. Otherwise it keeps the last valid value and logs one warning.
  - The worker sends no telemetry before the first valid value.
  - Line 265, F-AUDIT-2: `telT` is stopped on re-attach.
- `internal/config/config.go:356`: `NodeTelemetryIntervalSet`. The worker no longer parses the key.
- `internal/worker/client.go`: AUD-1 comment only. `git diff` shows no non-comment line changed in this file.

### C. Hardware change window
- `internal/domain/node.go`:
  - `HardwareChangeLimit` (:473), `HardwareChangePolicy`, `HardwareVersionTime`.
  - `DefaultHardwareMaxChanges = 3`, `DefaultHardwareChangeWindow = 60m`, `MaxHardwareMaxChanges = 9`.
  - `NodeLastSeenRefresh = 60s` (:450). The removed `HardwareUpdateLimit` is gone.
- Both repositories call it under the per-node lock:
  - Memory: `inmemory_nodes.go:136`, under the mutex.
  - PostgreSQL: `postgres/nodes.go:141`. It reads the kept history (`LIMIT 10`) after `FOR NO KEY UPDATE`.
  - The `last_seen_at` throttle now uses `NodeLastSeenRefresh` (`inmemory_nodes.go:125`, `postgres/nodes.go:134`).
- `internal/coordinator/nodes.go:21`: `SetNodeSettings(maxChanges, window, maxCount)` validates 1..9 and positive values.
- `internal/config/config.go:221`:
  - If `MINICLOUD_NODE_HARDWARE_MIN_INTERVAL` is present at all, startup fails and the error names both new keys.
  - `MINICLOUD_NODE_HARDWARE_MAX_CHANGES` must be 1..9 and `MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW` must be 1m..24h.

### D. `display_name`
- `internal/domain/node.go:232`: `unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)` returns 400 `INVALID_REQUEST`.

### E0. mcbench
- `cmd/mcbench/main.go:192`: new `coordinatorEnv`. `-node-interval` now sets `MINICLOUD_NODE_TELEMETRY_INTERVAL` on the coordinator and is removed from the worker environment.
- The flag and its `-poll` check are unchanged. `docs/benchmarks/` is untouched.

### E. Docs
- **ADR-0022 Section 18** (`docs/adr/0022-node-capability-model.md:820`), marked [Proposed]. It contains:
  - The owner's Part A decisions, quoted and cited as "owner decision, 2026-11-30".
  - The SEC-070 sentence, verbatim.
  - The `display_name` rule.
  - No contract bump.
  - `nodeLastSeenRefresh`.
  - "Binding constraint for the V2-3 ADR" (:889).
  - Section 16 marks OD-23 answered by prepending one sentence; the original text is kept.
- `docs/protocol.md` section 7:
  - 7.1: the field, the 429 rule and the `display_name` rule.
  - 7.2: the ACK body and `expires_at`.
  - 7.4: `telemetry_interval_ms`, `expires_at` and `stale`.
  - 7.6: worker behaviour.
  - New 7.7 settings table (:634).
  - F-AUDIT-3 was already closed there: 7.6 already stated the 1 s floor for `Retry-After: 0` and the first report on attach. No change was needed.
- Settings tables I found and updated: `README.md` (Configuration table), `docs/security/field-limits.md` (section 4 table), `docs/protocol.md` 7.7 and `.env.example`. The ADR-0022 section 9 table (`:534-535`) is superseded by Section 18 and was not rewritten.
- `CHANGELOG.md` [Unreleased]: one entry per part.
- `docs/security/findings.md`: one sentence appended to the SEC-070 row; the status is unchanged.
- `docs/agents/TASKS.md`:
  - NODE-HARDEN is active and GO-127 is Done (0510405 / 67aaf49).
  - The stale "Move to Go 1.27" item is removed and the go.mod/go.sum row is fixed.
  - NODE-HARDEN is removed from "Planned before v1.2.0"; REL-3 stays.
  - The migration row now says NODE-HARDEN holds 000008.
  - The two Proposed items this task covers (F-AUDIT-1/2 and Unicode in `display_name`) are marked "[Taken by NODE-HARDEN]".

## Tests added or changed
- **A:**
  - `TestDomain_TelemetryInterval`.
  - Conformance on both backends: `TestConformance_Node_TelemetryIntervalAssigned`, `TestConformance_Node_Telemetry_ExpiryUsesPreviousInterval`, `TestConformance_Node_Telemetry_StaleAfterThreeIntervals`.
  - `TestInMemoryRepository_Node_StaleExactlyAtExpiresAt`, `TestAPI_Node_TelemetryIntervalAssignedAndExpiry`, `TestConfig_NodeTelemetryInterval_Coordinator`.
  - `TestMigrator_Migration000008_FreshSchema` and `TestMigrator_Migration000008_UpgradeFrom000007_WithExistingRows`.
- **B:**
  - `TestWorker_FollowsAssignedTelemetryInterval`, `TestWorker_NoValidIntervalNoTelemetry`, `TestWorker_TelemetryIntervalEnvIgnored`.
  - `TestWorker_ReattachStopsOldTelemetryTimer` (F-AUDIT-2).
  - F-AUDIT-1: `TestWorker_RegisterKeepsReattachedNode` (b), `TestWorker_NodeErrorCodeSanitized` (c), `TestWorker_NodeResponseReadIsBounded` (d), and the "zero is floored at 1 s" case in `TestWorker_Node429_RegistersWithNodeIDAndRetriesAfter` (e).
- **C:**
  - `TestDomain_HardwareChangeLimit` replaces `TestDomain_HardwareUpdateLimit`. It covers:
    - the boundary at exactly the window, and ±1 ns around it;
    - version 1 inside the window;
    - pruned history (versions 16..25);
    - Retry-After rounding: 0.5 s → 1 s, and 29:59.25 → 30:00;
    - a lowered setting.
  - The rate-limit conformance cases are rewritten for the window.
  - New `TestConformance_Node_HardwareChangeLimit_Concurrent` on both backends: 16 parallel changed registrations accept exactly versions 2, 3 and 4.
  - `TestConfig_NodeIntervals_Validation` is rewritten. It checks that the old key fails with the values "60s", "" and "garbage", and checks the bounds of the new keys.
  - `TestAPI_RegisterNode_RateLimited_429RetryAfter` now expects Retry-After 3569, then 429 at minus 1 s, then version 5.
  - `TestAbuse_Node_HardwareChurnBounded` is rewritten:
    - 3 changes are accepted per window, and 5 refused alternations per round get whole-second Retry-After values.
    - The unchanged body is never limited.
    - The 10-row bound check is kept.
- **D:**
  - `TestNodeRegistration_Validate_Table` gains 10 rows.
  - `TestAbuse_Node_HostileStrings` is extended with U+202E, U+200B, U+FEFF, U+2028, U+2029 and a ZWJ sequence, on new and known nodes.
  - It also checks that `Büro-Server` and `東京ノード` are still accepted.
- **E0:** `TestCoordinatorEnv_CarriesNodeInterval`.

## Counts, base versus tip

| Run | Base 67aaf49 | Tip beb606f | Change |
|---|---|---|---|
| `make gate` (top-level PASS / SKIP / FAIL) | 583 / 136 / 0 | 599 / 142 / 0 | PASS +16 (A +7, B +7, C +1 memory concurrency wrapper, E0 +1; D extended existing tests). SKIP +6 (A +5 PostgreSQL-only tests that skip without a DB, C +1 PostgreSQL concurrency wrapper) |
| `make test-db` (PASS) | 438 | 450 | +12 (A +11: 3 conformance wrappers, 2 migration tests and their subtests; C +1) |
| `make test-security` (PASS) | 240 | 240 | 0. No new top-level test (the `SECURITY_TEST_LIST` guard). HostileStrings and HardwareChurnBounded were extended in place; their subtest count is unchanged |
| `make test-outage CONFIRM=minicloud-postgres` | not run at base | rc=0, 4 PASS, 0 FAIL | tip only |

Race runs at the tip (`go test -race -count=20`):

| Target | Result |
|---|---|
| `./internal/worker/ -run Node` | ok |
| `./internal/storage/... -run Node` | ok (`storage` and `storage/postgres` 209 s) |
| `./tests/abuse/ -run Node_` | ok (274 s) |

## Migration 000008
- **Tests:**
  - Fresh schema: `TestMigrator_Migration000008_FreshSchema` checks the columns, both CHECKs as validated, the edge values, and that `expires_at` is NOT NULL.
  - At 000007 with existing nodes, hardware, telemetry and a worker on a node: `TestMigrator_Migration000008_UpgradeFrom000007_WithExistingRows` checks:
    - existing values are unchanged;
    - both nodes have interval 10000;
    - `expires_at - received_at = 00:00:30`;
    - the checksums of migrations 1..7 are unchanged;
    - a re-run applies 0 migrations.
  - Both pass in `make test-db`.
- **Live:**
  - `./bin/migrate` on my test DB `minicloud_claude_test`, which was at 000007 with node rows from earlier s5 runs, printed "Successfully applied 1 migration(s)".
  - Afterwards there were 18 telemetry rows older than the migration, and 18 of 18 had `expires_at = received_at + 30 s`.

## End to end
Setup: coordinator on PostgreSQL (`minicloud_claude_test`, 127.0.0.1:18091) and 2 workers with node reporting on. Read from `GET /v1/nodes/{id}`. Trimmed transcript:

```
== Phase 1: coordinator at 2s
node 025b3a3c interval_ms=2000 received_at=…26:27.190735Z expires_at-received_at=6.000s stale=False gap_since_previous=2.002s
node aacb242d interval_ms=2000 received_at=…26:27.18763Z  expires_at-received_at=6.000s stale=False gap_since_previous=2.002s
== Phase 2: restart the coordinator at 20s (workers keep running)
node 025b3a3c interval_ms=20000 received_at=…26:37.202016Z expires_at-received_at=6.000s  stale=False gap_since_previous=2.003s   <- first report after restart: told 20 s, judged by the previous 2 s
node 025b3a3c interval_ms=20000 received_at=…26:57.205615Z expires_at-received_at=60.000s stale=False gap_since_previous=20.004s  <- next report follows 20 s
node 025b3a3c interval_ms=20000 received_at=…27:17.208535Z expires_at-received_at=60.000s stale=False gap_since_previous=20.003s
== Phase 3: restart the coordinator at 2s
node 025b3a3c interval_ms=2000 received_at=…27:37.211532Z expires_at-received_at=60.000s stale=False gap_since_previous=20.003s   <- report sent on the 20 s rhythm, judged by 20 s
node 025b3a3c interval_ms=2000 received_at=…27:39.216543Z expires_at-received_at=6.000s  stale=False gap_since_previous=2.005s
== Phase 4: a worker runs a job, then is frozen (SIGSTOP); stale vs status, lease and job
job job_1_cc34a0f20207 RUNNING on e2e-w1 (node 44d76fd6)
SIGSTOP e2e-w1                         (right after a report at 18:29:25.368699Z)
node 44d76fd6 … stale=False | worker status=HEALTHY | job state=RUNNING attempt state=RUNNING lease_expires_at=…23:59:54.169787+05:30   (5 more rows like this, one per second)
node 44d76fd6 … stale=True  | worker status=HEALTHY | job state=RUNNING attempt state=RUNNING lease_expires_at=…23:59:54.169787+05:30   (about 6 s after the last report; 3 rows)
SIGCONT e2e-w1
job job_1_cc34a0f20207 final state=SUCCEEDED, attempts=1, attempt states=['COMPLETED']
node 44d76fd6 interval_ms=2000 … stale=False gap_since_previous=2.004s
```

In phase 4, `stale` became true about 6 s (3 × 2 s) after the last report. The worker's status, the job, the attempt and the lease did not change, and the job finished in one attempt.

I froze the worker with SIGSTOP for about 9 s rather than stopping it for longer. That keeps the window below `MINICLOUD_WORKER_TIMEOUT` (10 s) and the 30 s lease. A worker stopped for longer is marked by heartbeat liveness, which is the V1 rule and is independent of `stale`. The run was done at 2 s, not 20 s, for the same reason.

## Short s5 run (E0)
Command: `make bench SCENARIO=s5 BENCH_OUT=<scratchpad> BENCH_ARGS="-node-interval 2s -poll 200ms -duration 60s -load none -max-load 8"`.

| Series | N | p50 | p95 | max |
|---|---|---|---|---|
| `s5_gap_pooled` | 57 | 2002.507 ms | 2003.628 ms | 2006.803 ms |

There were 0 failed reads. The output was deleted afterwards.

Two caveats:
- `-max-load 8` was passed because the load average was 3.7 from other sessions. The default abort is 1.0.
- The result file is labelled `87fb5ac`, because the binaries were built at that HEAD with the E0 change in the working tree. That code is identical to 336b34f.

## Mutants
I ran the mutants in the throwaway worktree `~/mc-mut-claude-mut`. That worktree and the base worktree `~/mc-mut-claude-base` are both removed. Every mutant was caught (a test failed).

| # | Mutant | Caught by |
|---|---|---|
| M1a | expiry uses the new interval (memory) | `TestConformance_Node_Telemetry_ExpiryUsesPreviousInterval` |
| M1b | expiry uses the new interval (PostgreSQL, with DB) | `TestConformance_Node_Telemetry_ExpiryUsesPreviousInterval` |
| M2 | multiplier 2 | `TestDomain_TelemetryInterval`, `…ExpiryUsesPreviousInterval`, `TestInMemoryRepository_Node_StaleExactlyAtExpiresAt`, `TestAPI_Node_TelemetryIntervalAssignedAndExpiry` |
| M3 | version 1 counted | `TestDomain_HardwareChangeLimit`, three rate-limit conformance tests |
| M4 | window boundary `>=` | `TestDomain_HardwareChangeLimit` |
| M5 | Retry-After rounded down | `TestDomain_HardwareChangeLimit`, `TestConformance_Node_RateLimit_ErrorCarriesRetryAfter` |
| M6 | worker accepts an out-of-bounds interval | `TestWorker_FollowsAssignedTelemetryInterval`, `TestWorker_NoValidIntervalNoTelemetry` |
| M7 | `telT` not stopped on re-attach | `TestWorker_ReattachStopsOldTelemetryTimer` |
| M8 | Cf rune accepted | `TestNodeRegistration_Validate_Table`, `TestAbuse_Node_HostileStrings` |
| M9 | old `MIN_INTERVAL` silently ignored | `TestConfig_NodeIntervals_Validation` |
| M10 | worker fails instead of logging when the key is set | `TestWorker_TelemetryIntervalEnvIgnored` |
| M11 | s5 interval not on the coordinator | `TestCoordinatorEnv_CarriesNodeInterval` |
| M12 | F-AUDIT-1(b): CAS replaced by an unconditional `Swap(nil)` | `TestWorker_RegisterKeepsReattachedNode` |
| M13 | F-AUDIT-1(c): `safeCode` returns its input | `TestWorker_NodeErrorCodeSanitized` |
| M14 | F-AUDIT-1(d): no 64 KiB `LimitReader` | `TestWorker_NodeResponseReadIsBounded` |
| M15 | F-AUDIT-1(e): no 1 s Retry-After floor | `TestWorker_Node429_RegistersWithNodeIDAndRetriesAfter` |

Notes on two mutants:
- M13's first form did not compile (`go vet` reported unreachable code), so it did not count. I reran it as a separate function that returns its input.
- M11 removes the coordinator line. It does not also add the key to the worker, because the unit test covers only the coordinator environment.

## Final checks
- `git diff --stat origin/main` lists 38 files. All are owned or approved:
  - the 5 approved extra files (repository.go, service.go, postgres/nodes_test.go, tests/integration/node_reporting_test.go, docs/security/field-limits.md);
  - `migration_000007_test.go`, approved in session;
  - test-support files of owned packages (`inmemory_export_test.go`, `worker/export_test.go`, `coordinator/nodes_test.go`);
  - `README.md` for its settings table.
- `git grep -n "MiniCloud-private"` produced no output (rc=1).

## Open questions and points for the auditor
1. **Worker env key.** The owner's review proposed a startup failure; the task spec says log and continue. The owner chose the spec in session. This is recorded in ADR Section 18.2.
2. **Decisions file.** The owner decisions file asks to be committed as `docs/agents/handoffs/V2-OD23-owner-decisions.md`. That path is not in the owned files, so it was **not committed**. Its Part A is quoted in ADR Section 18.1 instead.
3. **Retry-After formula.** Retry-After uses the `MAX_CHANGES`-th newest counted change. When exactly `MAX_CHANGES` changes are counted, that is the "oldest counted change" in the spec; the two differ only after the setting was lowered. Documented in 18.3.
4. **"One warning".** The worker logs one warning per run of the same bad value. A different bad value warns again.
5. **Workers that got a 429.** A worker whose registration got 429 holds no interval until a registration succeeds, so it sends no telemetry in the meantime. This matches "no telemetry before the first valid value".
6. **Where `nodes.telemetry_interval_ms` is written.** Telemetry writes it only when it changed. Registration writes it with the node row.
7. **Exported constant.** `nodeLastSeenRefresh` is exported as `domain.NodeLastSeenRefresh`, because both repositories need it. The ADR names both.
8. **Benchmarks README.** `docs/benchmarks/README.md:20` still says s5 sets the interval on the workers. That file is out of scope and was not changed.

## Not verified
- `make test-outage` was not run at the base. It was run at the tip only.
- The end-to-end run did not stop a worker for longer than the worker timeout, for the reason given above.
- The s5 run was short (60 s) and ran under a load average of about 3.7. It confirms the wiring, not the measurement.
