Task: NODE-HARDEN-AUDIT
Branch: agent/gemini/NODE-HARDEN-audit
Work tip (last commit before this report): 5cdfd1c
Date: 2026-12-01

# NODE-HARDEN Independent Audit Report

Audit target: `origin/agent/claude/NODE-HARDEN` at `5cdfd1c` (parts A `862b8d0`, B `cf114d4`, C `0b7d07e`, D `87fb5ac`, E0 `336b34f`, E `beb606f`, report `5cdfd1c`). Base: `origin/main` `67aaf49`.
Toolchain: `go version go1.27.4 linux/amd64` (`make go-version` ok). Test database: `minicloud_gemini_test`.

## 1. Verdict

**Verdict: merge as is** (executed + read).

All OD-23 owner decisions, the hardware change window concurrency guard, interval assignment and expiry semantics, worker validation and F-AUDIT-1/2 fixes, migration `000008`, `display_name` Unicode category filtering, and ADR-0022 Section 18 are implemented and verified. No blocker or major findings.

## 2. Findings Table

| ID | Severity | File:line | What is wrong | Impact | Evidence | Smallest fix |
|---|---|---|---|---|---|---|
| F-NH-1 | Info | `docs/benchmarks/README.md:20` | States `s5` sets `MINICLOUD_NODE_TELEMETRY_INTERVAL` on each worker instead of the coordinator. | Stale documentation only; `cmd/mcbench/main.go:192` wires it on the coordinator. | read (`docs/benchmarks/README.md:20`, `cmd/mcbench/main.go:192`) | Update `docs/benchmarks/README.md:20` in the next docs task. |
| F-NH-2 | Info | `docs/schema.md:484-491` | Section 7 documents migration `000007` only and omits migration `000008` (`nodes.telemetry_interval_ms`, `node_telemetry.expires_at`). | Stale documentation only; migration SQL and tests are in place. | read (`docs/schema.md:484-491`, `internal/storage/postgres/migrations/000008_node_telemetry_interval.sql`) | Add migration `000008` summary to `docs/schema.md` in the next docs task. |

## 3. Gate Numbers (Base vs Tip)

`make test-outage` was not run (per task instruction).

| Gate | Base `67aaf49` (top-level / with subtests) | Tip `5cdfd1c` (top-level / with subtests) | Evidence |
|---|---|---|---|
| `make gate` | PASS 583 / SKIP 136 / FAIL 0 | PASS 599 / SKIP 142 / FAIL 0 | executed |
| `make test-db` | 212 / 0 / 0 (438 / 0 / 0) | 218 / 0 / 0 (450 / 0 / 0) | executed |
| `make test-security` | 84 / 0 / 0 (240 / 0 / 0) | 84 / 0 / 0 (240 / 0 / 0) | executed |

Race stress runs at tip (`go test -race -count=20`, executed):
- `./internal/worker/ -run Node`: PASS (`5.850s`, `WORKER_RC=0`)
- `./internal/storage/... -run Node`: PASS (`internal/storage` `1.146s`, `internal/storage/postgres` `220.620s`, `STORAGE_RC=0`)
- `./tests/abuse/ -run Node_`: PASS (`275.496s`, `ABUSE_RC=0`)

## 4. Audit Checklist Verification

- **0. Scope & forbidden strings (executed):** `git diff --name-only origin/main...HEAD` lists the 38 owned and approved files (including `repository.go`, `service.go`, `postgres/nodes_test.go`, `tests/integration/node_reporting_test.go`, `docs/security/field-limits.md`, and `migration_000007_test.go`). `git grep -n -i "MiniCloud-private" -- ':!reports/'` and `git grep -n "Downloads/" -- ':!reports/'` produced no output.
- **1. Concurrency (executed + read):**
  - Probe `TestAuditProbe_Concurrency20_InMemory` and `TestAuditProbe_Concurrency20_Postgres` (20 parallel registrations of one node with distinct hardware, `-race -count=20` in `~/mc-mut-gemini-nh`, removed afterwards): `PROBE_RC=0` (all 20 iterations passed; exactly 3 accepted per window, 17 returned `ErrNodeRateLimited`, kept history = 4 <= 10).
  - PostgreSQL lock path (`internal/storage/postgres/nodes.go:60-158`): `SELECT display_name, last_seen_at, telemetry_interval_ms FROM nodes WHERE id = $1 FOR NO KEY UPDATE;` (:61), `SELECT clock_timestamp();` (:67), hardware history `SELECT ... LIMIT $2` (:79-81), `domain.HardwareChangeLimit` (:141), `insertHardware` (:150), and `DELETE ... WHERE node_id = $1 AND version <= $2` (:154) all execute inside one transaction under `FOR NO KEY UPDATE`.
  - In-memory lock path (`internal/storage/inmemory_nodes.go:86-144`): `r.mu.Lock()` (:86) guards the clock read, history slice, `domain.HardwareChangeLimit` (:136), append, and `MaxHardwareHistory` trim (:141-143).
- **2. Window arithmetic (executed + read):** `domain.HardwareChangeLimit` (`internal/domain/node.go:473-496`) ignores version 1 (`h.Version >= 2`), excludes `reported_at == now - window` (`h.ReportedAt.After(cutoff)`, matching ADR-0022 Section 18.3), computes `Retry-After` from `changes[len(changes)-p.MaxChanges].Add(p.Window)` rounded up to whole seconds with a `1s` floor, and uses the database clock (`clock_timestamp()`) in PostgreSQL. Verified with `TestAuditProbe_WindowArithmetic` (`PROBE_RC=0`).
- **3. Interval and expiry (read):**
  - `RecordNodeTelemetry` computes `expires_at` from the interval stored **before** the reply (`prevIntervalMS` in `internal/storage/postgres/nodes.go:187,216`; `n.interval` in `internal/storage/inmemory_nodes.go:178`), then stores `telemetryInterval`.
  - `POST /v1/nodes/register` (`internal/api/nodes.go:47`) and `POST /v1/nodes/{node_id}/telemetry` (`internal/api/nodes.go:68`) both return `telemetry_interval_ms` from the current coordinator setting.
  - `stale` flips at `now >= expires_at` (`!now.Before(t.expiresAt)` in `internal/storage/inmemory_nodes.go:280`; `clock_timestamp() >= expires_at` in `internal/storage/postgres/nodes.go:364`).
  - `git grep -n -E 'node_telemetry|NodeTelemetry|\.Stale\b|\.ExpiresAt\b' internal/` confirms nothing in leases, requeue, worker health, or scheduling reads node `stale` or `expires_at`.
- **4. Worker (read):**
  - `internal/worker/node.go:71-74` logs one info line and continues when `MINICLOUD_NODE_TELEMETRY_INTERVAL` is set.
  - `takeInterval` (`internal/worker/node.go:159-174`) accepts only `1000..300000` ms, keeps `n.interval` otherwise, and logs one warning per distinct bad value (`!n.badSeen || n.badMS != body.TelemetryIntervalMS`).
  - No telemetry is sent before a valid interval (`n.interval == 0`, guarded at `node.go:259,267,373`).
  - F-AUDIT-2: `n.stop(&n.telT)` in `apply()` (`internal/worker/node.go:266`), guarded by `TestWorker_ReattachStopsOldTelemetryTimer`.
  - F-AUDIT-1: (b) `TestWorker_RegisterKeepsReattachedNode`, (c) `TestWorker_NodeErrorCodeSanitized`, (d) `TestWorker_NodeResponseReadIsBounded`, (e) `TestWorker_Node429_RegistersWithNodeIDAndRetriesAfter`.
- **5. Migration 000008 & index observation (executed + read):**
  - `internal/storage/postgres/migrations/000008_node_telemetry_interval.sql` is forward-only, adds `nodes.telemetry_interval_ms` (`DEFAULT 10000`, `CHECK 1000..300000` validated), adds `node_telemetry.expires_at` nullable, backfills `received_at + 3 * n.telemetry_interval_ms * interval '1 millisecond'`, sets `NOT NULL`, and adds `CHECK (expires_at > received_at)` validated.
  - Covered in `make test-db` by `TestMigrator_Migration000008_FreshSchema` and `TestMigrator_Migration000008_UpgradeFrom000007_WithExistingRows` (`internal/storage/postgres/migration_000008_test.go`).
  - **Observation for owner (not a finding):** `node_telemetry.expires_at` has no index. Because `node_telemetry` has one row per node, a small cluster scan is cheap, whereas a V2-3 "fresh nodes" query filtering `WHERE expires_at > clock_timestamp()` across many nodes would benefit from an index on `(expires_at)` at the cost of an extra index write on every telemetry upsert.
- **6. `display_name` (executed + read):** `ValidateDisplayName` (`internal/domain/node.go:232`) rejects `unicode.Cc`, `unicode.Cf`, `unicode.Zl`, `unicode.Zp`. `TestAbuse_Node_HostileStrings` (`tests/abuse/nodes_test.go:245-316`) verifies `U+202E`, `U+200B`, `U+FEFF`, `U+2028`, `U+2029`, and a ZWJ emoji sequence are rejected with 400 `INVALID_REQUEST` without echoing, while `Büro-Server` and `東京ノード` are accepted.
- **7. ADR-0022 Section 18 (read):** Marked `[Proposed]` (`docs/adr/0022-node-capability-model.md:820`), quotes the owner's Part A decisions and the SEC-070 sentence verbatim (`:828-860`), includes the V2-3 binding constraint in Section 18.6 (`:889-891`) and Section 16 (`:807`), and leaves earlier sections unrewritten (`git diff origin/main -- docs/adr/0022-node-capability-model.md` only prepends the answered note to OD-23 in Section 16).

## 5. Mutant Table (Executed)

Executed in throwaway worktree `~/mc-mut-gemini-nh` (removed afterwards). All 8 mutants were killed (`MUT_RC=1`, `RESTORE_RC=0`).

| # | Mutant | Target test | Mutant RC | Restore RC | Status |
|---|---|---|---|---|---|
| M1b | `postgres/nodes.go:216`: `RecordNodeTelemetry` uses `telemetryInterval` instead of `prevIntervalMS` | `TestConformance_Node_Telemetry_ExpiryUsesPreviousInterval` | 1 | 0 | Killed |
| M3 | `domain/node.go:477`: `HardwareChangeLimit` counts `h.Version >= 1` | `TestDomain_HardwareChangeLimit` | 1 | 0 | Killed |
| M4 | `domain/node.go:477`: `HardwareChangeLimit` uses `!h.ReportedAt.Before(cutoff)` (`>=`) | `TestDomain_HardwareChangeLimit` | 1 | 0 | Killed |
| M7 | `worker/node.go:266`: `n.stop(&n.telT)` removed in `apply()` | `TestWorker_ReattachStopsOldTelemetryTimer` | 1 | 0 | Killed |
| M8 | `domain/node.go:232`: `unicode.Cf` removed from `ValidateDisplayName` | `TestNodeRegistration_Validate_Table` | 1 | 0 | Killed |
| M12 | `worker/client.go:392`: `CompareAndSwap` replaced by `Swap(nil) != nil` | `TestWorker_RegisterKeepsReattachedNode` | 1 | 0 | Killed |
| A1 | `postgres/nodes.go:61`: `FOR NO KEY UPDATE` removed from `RegisterNode` | `TestConformance_Node_HardwareChangeLimit_Concurrent` (`-count=5`) | 1 | 0 | Killed |
| A2 | `storage/inmemory_nodes.go:178`: `RecordNodeTelemetry` uses `telemetryInterval` instead of `n.interval` | `TestConformance_Node_Telemetry_ExpiryUsesPreviousInterval` | 1 | 0 | Killed |
