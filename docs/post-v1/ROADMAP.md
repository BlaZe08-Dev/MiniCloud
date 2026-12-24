# MiniCloud Post-V1 Roadmap

Status: V2 and V3 are implemented (V2-4, Redis, is not built; the V3 gate and the `v1.5.0` tag are the owner's); V4 is planned and not implemented. Per-slice merge records are in [docs/roadmap.md](../roadmap.md). The proposed V4 slices, with the owner's list of 2026-12-23, are in [`V4_SLICES.md`](V4_SLICES.md); they refine the V4 rows below.

## Baseline

`v1.0.0` is released (tag on 166c719, 2026-11-15; code baseline d7a397c). V1 is frozen as the stable distributed job-execution baseline. New functionality is additive and must preserve existing job/attempt semantics.

This roadmap replaces the pack's original Gate 1 to Gate 9 sequence with the merged plan of the post-V1 integration spec (section 4, owner decision D1). Version boundaries other than the V4 addition are unchanged (ADR-0004, amended by ADR-0018). Slice names are proposals for the task board (`docs/agents/TASKS.md`).

## Merged roadmap

| Version | Slice | Scope | Exit criterion |
|---|---|---|---|
| V1.0.x | maintenance | the v1.0.1 list (minors F-5a-14/16/17, `GetWorker` not reading `last_poll_at`, in-memory F05/F06 mutation gap, `logsafe` in `cmd/migrate`, repo cleanup) | no behaviour change beyond the listed fixes |
| Gate 0 | PV-01 | documentation reconciliation and design freeze | `make test-docs` rc 0; hierarchy and links verified; no code touched |
| **V2** | V2-0 | **Worker concurrency truth.** ADR-0019; worker executes attempts concurrently. Merged in PR #57 and PR #58. | advertised capacity equals real concurrency; race tests; V1 worker protocol still compatible |
| V2 | V2-0b | **Round-robin uses every free slot.** ADR-0020; migration `000006`. Merged in PR #63 and PR #64. | under `round_robin` a worker with free slots is reserved work up to its capacity; no reservation beyond it; ADR-0017 invariants still pass |
| V2 | V2-1 | **Node and capability model (D3).** Additive forward-only migration `000007`+ (`000006` is taken by V2-0b, ADR-0020) with separate tables: `nodes` (identity only), `node_hardware` (versioned static inventory: OS, arch, CPU, RAM total, disk, GPU optional), `node_telemetry` (latest dynamic sample with `sampled_at`: CPU load, free RAM, free disk), and nullable `workers.node_id`. The `node_tools` table is designed in the V2-1 ADR but created in V4 (no empty unused table). Absent data means "unknown"; legacy workers (NULL node) stay eligible under the existing policies. Telemetry updates must not rewrite the hardware row. | stale telemetry is never treated as current; V1 workers register unchanged; hardware rows are not rewritten by telemetry |
| V2 | V2-2 | **Workload generator and benchmark harness.** ADR-0021; `cmd/mcbench`, `make bench`, baselines in `docs/benchmarks/`. Merged in PR #67 and PR #68. Follow-up slice V2-2b: measurement only (no production behaviour change) of the PostgreSQL path (queries per operation, transaction duration, pool acquire wait) and the coordinator service mutex (SEC-036: measured wait time, measured hold time, and derived estimates, never presented as measurements) [Proposed, measurement approved in principle 2026-12-01, not started]; C5 (narrowing the service mutex only if C4 measures material contention and correctness-preserving concurrency tests exist) [Conditional, not started]. | repeatable runs, recorded environment |
| V2 | V2-3 | **Resource-aware policy** plugged into the ADR-0017 assignment pass: hard constraints first, deterministic ranking, decision audit record. Proposed design (filter, score, round-robin tie-break): [`NODE_CAPABILITIES.md`](NODE_CAPABILITIES.md) section "Placement algorithm (proposed)"; owner inputs OD-21, OD-22, OD-24 answered 2026-12-03, V2-3 ADR next. Compared with `round_robin` and `fifo_pull` on p50/p95/p99, queue wait, throughput, fairness. | placement reproducible from recorded inputs; resource limits never violated in tests |
| V2 | V2-4 | Redis Streams versus the PostgreSQL baseline (ADR-0006) with broker-restart, network-drop and duplicate-delivery tests. PostgreSQL stays the source of truth. | benchmark report with real measurements; ADR recorded |
| V2 | gate | V2 security and fault gate. C1 (OD-28, merge `6dd1cc8`), C3 (OD-27, merge `9d62e3e`) and C3b (merge `3434d1d`) are done. | per `docs/security/test-plan.md` |
| **V3** | V3-1 | Docker executor with CPU, memory, PID and runtime limits (ADR-0005) | escape and limit tests. Also: network default-deny where practical, process-tree termination, per-attempt workspace, environment-variable allowlist, secret isolation, output and disk limits, fail closed when isolation can't be established, cleanup after success, failure, cancellation and timeout. Docker is a strong boundary, not a perfect one. (C6) |
| V3 | V3-2 | **Authentication**: API clients, node enrollment and identity, authorization scopes, transport security (mTLS candidate), audit events. Closes SEC-004. | an unauthenticated device cannot enroll, submit, inspect or execute. Also: credential revocation and rotation, per-client request and queue limits with 429/503 (SEC-047, SEC-063), cross-owner access tests, attempt output visible only to authorized callers (C2, SEC-069 part 2), telemetry bound to the authenticated node identity (SEC-070), lease-token verification before state inspection (SEC-024, SEC-025, SEC-027). (C7, C2) |
| V3 | V3-3 | **Node Agent evolution**: extend the worker runtime (no second daemon), keep the V1 worker protocol compatible | old and new workers coexist |
| V3 | V3-4 | Multi-machine networking and network fault tests. Remote execution stays disabled until V3-1 and V3-2 pass. | partitions and reconnects tested |
| V3 | V3-5 | Prometheus metrics, operational docs, reproducible release from a clean checkout. Metrics with bounded label cardinality, no payloads or secrets, including pool and database latency (C9). Backup procedure and a tested restore drill with a recorded result, designed to the RPO/RTO in OD-26 (C8; RPO 6 h per OD-26, RTO per OD-57, ADR-0028 AM-1). | clean-checkout setup from the README |
| V3 | gate | V3 isolation and authentication gate | per ADR-0012. Restore drill result recorded (C8, after OD-26). |
| **V4 (new)** | V4-0 | Design freeze: resolve the open decisions that block V4-1 (see [`OPEN_DECISIONS.md`](OPEN_DECISIONS.md)), contracts, threat model, test plan. Adapter contract carries the `job_id`-derived idempotency key (ADR-0015); V4-2 includes a kill-after-execute-before-commit adapter test (C10). | no open decision blocks V4-1 |
| V4 | V4-1 | **Workflow model, workspaces and artifacts** (single machine). Workflow parent plus task DAG, each runnable task mapped onto the existing job/attempt lifecycle; isolated per-attempt workspaces from immutable snapshots; local content-addressed artifact store with PostgreSQL metadata. Additive forward-only migration, lock-order analysis, ADR amendment. | no shared-directory mutation; stale artifact never accepted |
| V4 | V4-2 | **CLI adapter contract and one provider adapter** (provider chosen in V4-0). Single machine, restricted account (D2), read-only profile first, writes with approval, direct executable plus argument array, environment allowlist, process-tree cancellation, bounded logs. | adapter contract tests, no credential leakage, no shell strings |
| V4 | V4-3 | **Tool-aware placement**: create `node_tools` (adapter ID, CLI version, readiness enum, last probe time; never credentials) and add tool readiness and execution profile as hard constraints to the V2-3 policy | placement decisions explain themselves from recorded inputs |
| V4 | V4-4 | **Intelligence Dispatcher**: planner interface (provider-neutral), schema-validated DAG, plan preview and approval, replanning as a new immutable revision | untrusted planner output cannot bypass validation, auth, scheduler constraints or approval |
| V4 | V4-5 | Interfaces: additive `/v1` workflow and node endpoints, `mc workflow` commands, Go SDK, simple chat UI, explicit external-agent ingress (HTTP/CLI/SDK first, MCP optional) | all four interfaces share one backend and one authorization model |
| V4 | V4-6 | Multi-device AI execution demo (requires V3 gates), artifact transfer with checksum verification, node-loss and stale-result tests | demo survives a node loss and rejects stale results |
| V4 | gate | V4 security gate: prompt injection, malicious CLI output, workspace escape, replayed enrollment, partial side effects on retry | per the threat list in [`SECURITY.md`](SECURITY.md) |
| ~~Later~~ **V4** | HA | A second coordinator as a backup. The owner introduced the requirement on 2026-12-23, which ends the deferral of 2026-12-01. Active/standby with fencing, no Raft, database copy designed with it: [ADR-0032](../adr/0032-backup-coordinator-and-emergency-key.md) draft. | split-brain tests |

## How the pack's original gates map

Gate 0 = PV-01; Gate 1 = V3-2; Gate 2 = V2-1 (plus the `tools` part in V4-3); Gate 3 = V4-2; Gate 4 = V4-1; Gate 5 = V2-3 and V4-3; Gate 6 = V4-4; Gate 7 = V4-5 and V4-6; Gate 8 = V3-1, V3-5 and V2-4; Gate 9 = Later.

## Where this differs from the pack, and why

- The scheduler (pack Gate 5) moves before the adapters, because resource-aware scheduling is already a V2 deliverable and does not need AI tools.
- Isolation and authentication stay in V3, before remote execution, which matches the pack's own prerequisite. The pack's later position for Docker (its Gate 8) is not used.
- Redis evaluation and the benchmark harness stay in V2, not in the pack's late gate.
- The node model (pack Gate 2) comes before authentication (pack Gate 1) because V2 scheduling needs it. Node identity before authentication is therefore an open decision (OD-19) to answer in the V2-1 ADR; V3-2 later binds that identity to an authenticated enrollment.
- V2 starts with V2-0 (worker concurrency truth), which the pack did not list, because a resource-aware scheduler and a fair benchmark both need real concurrency semantics.

## Sequencing rule

Each slice needs an owner-approved task entry and, where listed, an ADR before code. Authentication and isolation (V3-1, V3-2) are prerequisites for remote execution and for any untrusted workload; AI CLI work on the host follows the trust model D2 in ADR-0018.
