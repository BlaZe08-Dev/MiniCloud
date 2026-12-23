# MiniCloud Architecture Specification

## 1. System Mission and Philosophy
MiniCloud is a distributed job execution platform designed to make state transitions, worker coordination, failure handling, and recovery semantics clear, testable, and measurable.

The architecture emphasizes:
- **Correctness before scale:** Strict state invariants and clear consistency models take precedence over throughput.
- **Modular monolith control plane:** Component boundaries are defined by Go interfaces without premature microservice decomposition.
- **Separation of concerns:** Business rules are isolated from transport, storage, and execution technologies.

---

## 2. Logical Components and Ownership Boundaries

Each component has strictly defined responsibilities and explicit negative constraints ("Must NOT Own"):

| Component | Package / Path | Responsibilities | Must NOT Own |
|---|---|---|---|
| **CLI** | `cmd/mc` | Submit jobs, query status/attempts, list workers (commands `submit`, `get`, `attempts`, `workers`; cancellation is an HTTP API call, `mc` has no cancel command). Formats output for humans/scripts. | Scheduling logic or direct storage/DB access. |
| **Migrator CLI** | `cmd/migrate` | Forward-only database migration runner executing embedded SQL under transaction advisory lock (`pg_advisory_xact_lock`). | Arbitrary down migrations or runtime workload scheduling. |
| **HTTP API** | `internal/api` | Request validation, payload size limits, HTTP contract mapping, response serialization, route handling. | Long-running task execution or background recovery loops. |
| **Coordinator** | `internal/coordinator` | Orchestration, lifecycle transition coordination, dispatch management, lease verification, recovery scan. | Direct user workload execution. |
| **Scheduler** | `internal/scheduler` | Evaluates worker health and capacity, selects worker by policy (deterministic round-robin baseline; since P4-17 the default dispatch policy is `round_robin` and `fifo_pull` is selectable). | Authoritative truth about job states or storage mutations. |
| **Worker Agent** | `cmd/worker`, `internal/worker` | Independent OS process: registers, sends periodic heartbeats, auto-re-registers on 404 `WORKER_NOT_FOUND`, polls/claims work, invokes executor, reports result. | Global authoritative job state or direct database access. |
| **Executor** | `internal/executor` | Executes approved allowlisted tasks (`echo`, `sleep`, `sha256_loop`), enforces execution timeouts and output caps. | Scheduling decisions or worker registration logic. |
| **Storage** | `internal/storage` | Repository interface and concurrent-safe storage abstraction with atomic operations (`SubmitJob`, `DispatchJob`, `CommitAttempt`, `CancelJob`), SHA-256 hashed lease tokens, dynamic capacity derivation (in-memory for Slice 3a; PostgreSQL in Slice 3c), and forward-only schema migrations (`internal/storage/postgres`). | Transient queue delivery mechanics. |
| **Queue / Transport** | `internal/queue` | Dispatch transport abstraction (in-memory channel/poll in Milestone 1; Redis Streams evaluation in V2-4). Not on the V1.0.0 production dispatch path; see section 6. | The only copy of accepted job state. |
| **Observability** | `internal/metrics` (Prometheus text 0.0.4, `GET /metrics`) + `internal/logsafe` | Structured logging with `log/slog` inside each package; `internal/logsafe` maps storage and network errors to fixed error classes before they reach logs (SEC-066); `internal/metrics` exposes bounded-label Prometheus series (`GET /metrics`, V3-5c). | Business state authority or control plane decisions. |

---

## 3. Package Structure and Boundaries

```text
minicloud/
├── cmd/
│   ├── coordinator/        # Coordinator daemon entry point
│   ├── mc/                 # Operator/Developer CLI
│   ├── mcbench/            # Benchmark generator CLI (V2-2)
│   ├── migrate/            # Migration CLI entry point
│   └── worker/             # Worker process entry point
├── internal/
│   ├── domain/             # Core entities (Job, Attempt, Worker, Node), states, transition rules (no external deps)
│   ├── storage/            # Repository interface, in-memory implementation & postgres package (migrations/migrator)
│   ├── queue/              # Dispatch transport interface & in-memory queue (Redis Streams in V2)
│   ├── executor/           # Task interface, allowlist registry (echo, sleep, sha256_loop), resource limits
│   ├── scheduler/          # Scheduler interface & deterministic round-robin implementation
│   ├── coordinator/        # Orchestrator coordinating storage, scheduling, queue, and attempt tracking
│   ├── api/                # net/http server, routes, request validation, structured error responses
│   ├── worker/             # Worker agent client loop: register, heartbeat, poll/claim, execute, report
│   ├── logsafe/            # Fixed error classes for log lines (no raw database or network error text)
│   ├── platform/           # Platform probes and host capability detection
│   ├── version/            # Build and release version metadata
│   └── config/             # Environment variable parsing and startup validation
├── tests/
│   ├── abuse/              # Abuse and input-hardening tests
│   ├── architecture/       # Package boundary and dependency invariant tests
│   ├── docs/               # Documentation citation and consistency checker
│   ├── faultinject/        # Fault-injection tests
│   ├── integration/        # End-to-end integration tests with multiple processes
│   └── review/             # Review probe tests
└── docs/                   # Architecture, state machine, protocol, ADRs
```

### Architecture Rule on Domain Independence
`internal/domain` must remain completely independent of:
- `net/http` or web frameworks
- Database drivers (`database/sql`, `pgx`)
- Transport systems (Redis, gRPC)
- Container runtimes (Docker)

All state transitions, attempt validations, and invariant checks live in `internal/domain` and are tested with fast, pure Go unit tests.

### Database Row Locking Order Invariant (Slice 3c)
To guarantee mathematical deadlock prevention across all concurrent multi-table transactions in PostgreSQL (`internal/storage/postgres`), row-level locks (`SELECT ... FOR UPDATE`) are ALWAYS acquired in this strict, non-negotiable order:
1. `jobs`
2. `workers`
3. `attempts`
4. `results` (insert-only)
5. `job_events` (insert-only)

Atomic operations (`DispatchJob`, `DispatchNextJob`, `CommitAttempt`, `CancelJob`) strictly follow this ordering. Locking rows in reverse or mixed order (e.g., workers before jobs) is strictly prohibited. For `DispatchNextJob`, an unlocked pre-check of the worker validates worker existence, health, and capacity to preserve error precedence (SEC-002) without taking locks; candidate job rows are locked first (`SELECT ... FOR UPDATE SKIP LOCKED`), followed by locking the worker row (`FOR UPDATE`) to recheck capacity and health before creating the attempt.

This hierarchy is empirically verified under extreme contention by the mixed-operations stress test (`TestPostgresRepository_Concurrency_MixedOperationsStress` in `internal/storage/postgres/concurrency_test.go`), where 60 concurrent goroutines execute `DispatchJob`, `DispatchNextJob`, `CommitAttempt`, `CancelJob`, and `ReapStaleWorkers` across overlapping jobs and workers behind a synchronizing start barrier, as well as `TestPostgresRepository_Concurrency_DispatchNextJob_StartBarrier` (10 workers polling 40 jobs simultaneously), proving zero deadlocks, exactly-once dispatch, and zero invariant violations across repeated runs with `-race`.

### Approximate FIFO Dispatch Semantics (Slice 3d)
In PostgreSQL mode (`NewPostgresService`), when using the selectable `fifo_pull` policy (the default dispatch policy since P4-17 is `round_robin`), job dispatch uses `ORDER BY created_at ASC, id ASC` with `FOR UPDATE SKIP LOCKED`.
- `created_at` records transaction start time (`NOW()`), so transactions that start in one order may commit in another.
- The `id` tie-breaker is a textual sort (e.g. `job_10_...` sorts before `job_9_...`).
Consequently, dispatch order under `fifo_pull` is **approximate FIFO**. Under concurrency, multiple workers polling simultaneously may claim jobs slightly out of arrival order due to row lock contention and `SKIP LOCKED`. Strict arrival ordering is guaranteed only for single-worker sequential polls. Under concurrency, the system strictly guarantees **exactly-once dispatch, zero loss, and zero duplicates** (see ADR-0013).

### Database Connection Pool Timeouts and Migration Separation (Slice 3d)
In PostgreSQL mode, the coordinator initializes connection pooling via `pgxpool.Pool` and configures session-level runtime parameters on every pooled connection (`poolCfg.ConnConfig.RuntimeParams`):
- `statement_timeout`: bounds maximum single-statement execution time (default: `5s`, configured via `MINICLOUD_DB_QUERY_TIMEOUT`).
- `lock_timeout`: bounds maximum duration a transaction waits to acquire table or row locks (default: `5s`, configured via `MINICLOUD_DB_QUERY_TIMEOUT`).

If a query exceeds `statement_timeout` or waits longer than `lock_timeout`, PostgreSQL cancels the statement with SQLSTATE `57014` (`query_canceled`) or `55P03` (`lock_not_available`). The coordinator API error mapper maps these cancellation codes into HTTP 503 `SERVICE_UNAVAILABLE` with header `Retry-After: 1` and an opaque, sanitized JSON body (`{"error":{"code":"SERVICE_UNAVAILABLE","message":"service temporarily unavailable"}}`), preventing slow queries or lock contention from exhausting connection pool capacity (SEC-008). Operators can tune `MINICLOUD_DB_QUERY_TIMEOUT` if legitimate queries require more headroom.

In contrast, schema migrations executed by `cmd/migrate` / `postgres.Migrator` connect via dedicated `pgx.Conn` connections and are **not** subject to the coordinator's connection pool or its query timeouts (`statement_timeout = 0`, `lock_timeout = 0`). This ensures that large DDL changes, table rewriting, or `VALIDATE CONSTRAINT` operations run without premature cancellation. Verified by `TestMigrator_NotSubjectToCoordinatorQueryTimeout`.

---

## 4. End-to-End Data Flow

Historical note (PV-01): the diagram below is the Phase 2 queue-driven flow. The queue steps (enqueue, claim, ack) no longer run in V1.0.0; section 6 describes the production path.

```mermaid
sequenceDiagram
    autonumber
    actor Client as CLI / Client
    participant API as HTTP API
    participant Coord as Coordinator
    participant Queue as Queue (Transport)
    participant Store as Repository (Storage)
    participant Sched as Scheduler
    participant Worker as Worker Process
    participant Exec as Task Executor

    Client->>API: POST /v1/jobs (task_type, payload, timeout)
    API->>API: Validate schema, bounds & task type
    API->>Store: Create Job (State: SUBMITTED -> QUEUED)
    API->>Queue: Enqueue Delivery Signal (JobID, TaskType)
    API-->>Client: 201 Created (job_id, state: QUEUED)

    Worker->>API: POST /v1/workers/register (worker_id, capacity)
    API->>Store: Upsert Worker (status: HEALTHY)
    
    loop Heartbeat
        Worker->>API: POST /v1/workers/{id}/heartbeat
        API->>Store: Update last_heartbeat_at
    end

    Worker->>API: POST /v1/workers/{id}/poll (claim work)
    API->>Coord: Request Next Assignment for Worker
    Coord->>Queue: Claim Item(supported_tasks)
    Queue-->>Coord: Queue Item (job_id, task_type)
    Coord->>Store: Atomic DispatchJob(worker_id, job_id, supported_tasks)
    Note over Coord,Store: Verifies job QUEUED, worker HEALTHY, task supported,<br/>worker capacity (derived from active attempts);<br/>creates attempt with SHA-256 hashed lease token
    Coord-->>Worker: 200 OK (JobAttempt: job_id, attempt_id, raw_lease_token, task_type, payload)

    Worker->>Exec: RunTask(ctx, payload) with max_runtime & output limits
    Exec-->>Worker: TaskResult (exit_code, output, error)

    Worker->>API: POST /v1/jobs/{id}/attempts/{attempt_id}/result (lease_token, outcome)
    API->>Coord: Commit Attempt Result
    Coord->>Store: Atomic CommitAttempt(job_id, attempt_id, worker_id, lease_token, outcome)
    Note over Coord,Store: Verifies attempt RUNNING, worker_id matches, and constant-time<br/>SHA-256 lease token hash match; sets terminal state,<br/>creates result and event records, frees active slot
    alt Valid Attempt (ACCEPTED)
        Coord->>Queue: Ack Queue Delivery
        Coord-->>Worker: 200 OK (Accepted)
    else Stale / Invalid Attempt (No Ack)
        Coord-->>Worker: 409 Conflict / 403 Forbidden / 404 Not Found
    end
```

---

## 5. Deployment Progression
- **Stage A (Milestone 1):** In-process storage, single coordinator, 2+ independent worker processes on one host over HTTP.
- **Stage B (Milestone 2):** Enhanced independent worker lifecycle, heartbeats, worker liveness/reaper, and dispatch-transport queue interface.
- **Stage C (Phase 3):** PostgreSQL durable storage and restart recovery (Slice 3a in-memory repository atomicity, hashed tokens, dynamic capacity, and worker auto-re-registration complete; Slices 3b–3e PostgreSQL implementation).
- **Stage D (Phase 4):** Leases, timeouts, and automatic retry/requeue failure recovery, followed by the hard-gated Assignment-Based Round-Robin slice.
- **Stage E (Phase 6 / V2):** Redis Streams dispatch transport evaluation against PostgreSQL baseline (ADR-0006).
- **Stage F (V3):** Docker executor isolation with CPU/memory/PID limits (ADR-0005) and multi-machine network deployment with mutual TLS.

---

## 6. Post-V1 Extension

### Production dispatch path in V1.0.0 (confirmed by code reading, PV-01)
- **`round_robin` (default since P4-17):** the coordinator assignment loop (`internal/coordinator/assignment*.go`) calls the repository assignment pass (`storage.AssignmentRepository`; PostgreSQL in `internal/storage/postgres/assignment.go`), which reserves jobs for workers with the pure ADR-0017 rule `scheduler.NextAfterCursor` / `scheduler.CursorSet`; workers claim their reservation on poll ([ADR 0017](adr/0017-assignment-round-robin.md)).
- **`fifo_pull`:** a polling worker claims the next eligible job through `repo.DispatchNextJob` ([ADR 0011](adr/0011-postgres-dispatch-and-recovery.md)).
- **Not on the production path:** `internal/scheduler.RoundRobinScheduler` is constructed in `cmd/coordinator/main.go` and injected into the service, but no production code calls `SelectWorker`. `internal/queue` is imported by no production package (see the [ADR 0008](adr/0008-dispatch-transport-queue-interface.md) implementation note).
- **Worker concurrency:** in V1.0.0 the worker executed one assignment at a time while advertising `available_slots` equal to `TotalSlots`. Slice V2-0 ([ADR-0019](adr/0019-worker-concurrency-semantics.md), merged in PR #57/#58 and released in `v1.1.0`) replaced this with a bounded pool of `TotalSlots` concurrent attempts and reports `available_slots` as `TotalSlots` minus the running attempts; V2-0b ([ADR-0020](adr/0020-round-robin-real-slots.md), merged in PR #63/#64, released in `v1.1.0`) enabled `round_robin` to reserve up to `total_slots` (capped at 8) for workers declaring `executes_concurrently`.

### Extension
The post-V1 direction ([ADR 0018](adr/0018-ai-assisted-workflow-dispatch.md)) adds layers on top of this core without changing it: V2 node and capability model (`V2-1`, merged and released in `v1.2.0` with `NODE-HARDEN`), resource-aware placement (`V2-3`, released in `v1.4.0`), and benchmark harness (`V2-2`); V3 isolation (`V3-1`), authentication and mTLS (`V3-2`), Node Agent evolution (`V3-3`), multi-machine networking (`V3-4`), and operations (`V3-5`); V4 workflows, workspaces, artifacts, CLI adapters, the Intelligence Dispatcher and interfaces. A node is a separate identity entity; hardware inventory, telemetry and installed tools live in separate tables; a worker is the execution agent and CLI tools are never workers (decision D3). Full design: [docs/post-v1/ARCHITECTURE.md](post-v1/ARCHITECTURE.md). V1, V2 (except V2-4 Redis), and V3 are implemented; V2-4 and V4 remain design only.
