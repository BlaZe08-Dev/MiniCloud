# MiniCloud PostgreSQL Database Schema Specification

## 1. Overview & Architectural Role

In MiniCloud V1 Phase 3, PostgreSQL serves as the authoritative, durable system of record for all jobs, execution attempts, registered workers, execution results, and lifecycle audit events.

### Core Database Design Principles
1. **Invariants Enforced in SQL:** Rather than relying exclusively on application memory checks, critical distributed system invariants (such as at most one active attempt per job, single terminal result, and non-overlapping attempt numbers) are enforced by database schema constraints and partial unique indexes.
2. **Bounded Row Storage:** In accordance with MiniCloud's bounded resource invariant, all variable-length fields (`payload`, `output`, `error`) have explicit `CHECK` constraints enforcing hard length limits. Unbounded blobs (`TEXT` or `BYTEA` without length checks) are strictly prohibited.
3. **Database Clock Authority & Transaction Timestamp Semantics:**
   - In PostgreSQL, `now()` and `CURRENT_TIMESTAMP` return the **start time of the current transaction**, which remains frozen across all statements within that transaction block.
   - Where sub-statement execution freshness inside a multi-statement transaction matters (e.g., audit event recording or precise dispatch duration logging), the schema and queries use **`clock_timestamp()`**.
   - All lease tracking, heartbeat evaluations, and timeout checks stay strictly on database time. Clock drift between worker nodes or coordinator processes cannot corrupt lease or heartbeat validity.
4. **Dynamic Capacity Derivation (No Counter Drift):** Storing mutable integer counters (`available_slots`) that are incremented on commit and decremented on dispatch is vulnerable to counter drift during coordinator crashes, dropped connections, or worker reaps. MiniCloud derives available capacity directly from active running attempts in SQL.
5. **Audit Immutability:** Execution attempts, audit events, and committed results are append-only. Foreign keys prevent accidental orphaned data or cascading deletions during normal operations.

---

## 2. Entity-Relationship Model

```mermaid
erDiagram
    jobs ||--o{ attempts : "has history of"
    jobs ||--o| results : "has at most one"
    jobs ||--o{ job_events : "generates audit stream"
    workers ||--o{ attempts : "executes"
    attempts ||--o| results : "produces"

    jobs {
        text id PK
        varchar task_type
        bytea payload
        varchar state
        int max_attempts
        int timeout_seconds
        text current_attempt_id
        timestamptz created_at
        timestamptz updated_at
    }

    attempts {
        text id PK
        text job_id FK
        int attempt_no
        text worker_id FK
        char lease_token_hash
        varchar state
        timestamptz started_at
        timestamptz finished_at
        int exit_code
        text output
        text error
    }

    results {
        text job_id PK, FK
        text attempt_id FK
        int exit_code
        text output
        text error
        timestamptz committed_at
    }

    workers {
        text id PK
        varchar version
        int total_slots
        varchar status
        text[] supported_tasks
        timestamptz registered_at
        timestamptz last_heartbeat_at
    }

    job_events {
        bigserial id PK
        text job_id FK
        text attempt_id FK
        varchar event_type
        varchar from_state
        varchar to_state
        jsonb details
        timestamptz created_at
    }
```

---

## 3. Detailed Table Definitions & SQL DDL

### 3.1 Table: `jobs`
The root entity representing submitted computational work.

```sql
CREATE TABLE jobs (
    id TEXT PRIMARY KEY,
    task_type VARCHAR(64) NOT NULL,
    payload BYTEA NOT NULL,
    state VARCHAR(32) NOT NULL,
    max_attempts INTEGER NOT NULL DEFAULT 3,
    timeout_seconds INTEGER NOT NULL DEFAULT 60,
    current_attempt_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

    -- Size bounds (Invariant: bounded payload 64 KiB)
    CONSTRAINT chk_jobs_payload_size 
        CHECK (octet_length(payload) <= 65536),

    -- Valid FSM states
    CONSTRAINT chk_jobs_state 
        CHECK (state IN (
            'SUBMITTED', 'QUEUED', 'RUNNING', 
            'CANCEL_REQUESTED', 'CANCELLED', 
            'SUCCEEDED', 'FAILED', 'RETRYING', 'DEAD_LETTER'
        )),

    -- Logical constraints
    CONSTRAINT chk_jobs_max_attempts 
        CHECK (max_attempts > 0 AND max_attempts <= 20),
    CONSTRAINT chk_jobs_timeout 
        CHECK (timeout_seconds > 0 AND timeout_seconds <= 86400)
);

-- Indexes for dispatch and querying
CREATE INDEX idx_jobs_dispatch 
    ON jobs (created_at ASC) 
    WHERE state = 'QUEUED';

CREATE INDEX idx_jobs_task_dispatch 
    ON jobs (task_type, created_at ASC) 
    WHERE state = 'QUEUED';

CREATE INDEX idx_jobs_created_at 
    ON jobs (created_at DESC);
```

### 3.2 Table: `workers` & Dynamic Capacity View
Tracks registered worker processes and static capacity.

```sql
CREATE TABLE workers (
    id TEXT PRIMARY KEY,
    version VARCHAR(64) NOT NULL,
    total_slots INTEGER NOT NULL,
    status VARCHAR(32) NOT NULL,
    supported_tasks TEXT[] NOT NULL,
    registered_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

    CONSTRAINT chk_workers_slots 
        CHECK (total_slots > 0),
    CONSTRAINT chk_workers_status 
        CHECK (status IN ('HEALTHY', 'UNHEALTHY', 'DRAINING', 'TERMINATED'))
);

-- Index for background reaper sweep
CREATE INDEX idx_workers_liveness 
    ON workers (last_heartbeat_at ASC) 
    WHERE status = 'HEALTHY';

-- Dynamic Capacity View: Derives available slots from active non-terminal (PENDING, RUNNING) attempts (Hardened in 000002)
-- Eliminates counter drift caused by coordinator crashes, transaction rollbacks, or dead workers.
CREATE VIEW worker_capacity AS
SELECT 
    w.id,
    w.version,
    w.total_slots,
    w.status,
    w.supported_tasks,
    w.registered_at,
    w.last_heartbeat_at,
    GREATEST(0, w.total_slots - COUNT(a.id) FILTER (WHERE a.state IN ('PENDING', 'RUNNING')))::integer AS available_slots
FROM workers w
LEFT JOIN attempts a ON a.worker_id = w.id
GROUP BY w.id;
```

### 3.3 Table: `attempts`
Represents an individual execution attempt assigned to a worker under a specific lease.

```sql
CREATE TABLE attempts (
    id TEXT PRIMARY KEY,
    job_id TEXT NOT NULL REFERENCES jobs(id) ON DELETE RESTRICT,
    attempt_no INTEGER NOT NULL,
    worker_id TEXT NOT NULL REFERENCES workers(id) ON DELETE RESTRICT,
    lease_token_hash CHAR(64) NOT NULL,
    state VARCHAR(32) NOT NULL,
    started_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    finished_at TIMESTAMPTZ,
    exit_code INTEGER,
    output TEXT,
    error TEXT,

    -- Monotonic attempt numbering per job
    CONSTRAINT chk_attempts_attempt_no 
        CHECK (attempt_no > 0),

    -- Distinct attempt sequence per job
    CONSTRAINT uq_attempts_job_attempt_no 
        UNIQUE (job_id, attempt_no),

    -- Valid attempt states
    CONSTRAINT chk_attempts_state 
        CHECK (state IN ('PENDING', 'RUNNING', 'COMPLETED', 'FAILED', 'TIMED_OUT', 'CANCELLED', 'LOST')),

    -- Bounded output and error size (Invariant: bounded output 64 KiB, error 10 KiB)
    CONSTRAINT chk_attempts_output_size 
        CHECK (output IS NULL OR octet_length(output) <= 65536),
    CONSTRAINT chk_attempts_error_size 
        CHECK (error IS NULL OR octet_length(error) <= 10240)
);

-- CRITICAL DISTRIBUTED INVARIANT: At most one active non-terminal (PENDING, RUNNING) attempt per job (Hardened in 000002)
CREATE UNIQUE INDEX idx_attempts_active_per_job 
    ON attempts (job_id) 
    WHERE state IN ('PENDING', 'RUNNING');

CREATE INDEX idx_attempts_job_id 
    ON attempts (job_id, attempt_no ASC);

CREATE INDEX idx_attempts_worker_liveness 
    ON attempts (worker_id, state);
```

### 3.4 Table: `results`
Holds the definitive, final committed outcome for a completed or failed job.

```sql
CREATE TABLE results (
    job_id TEXT PRIMARY KEY REFERENCES jobs(id) ON DELETE RESTRICT,
    attempt_id TEXT NOT NULL REFERENCES attempts(id) ON DELETE RESTRICT,
    exit_code INTEGER NOT NULL,
    output TEXT NOT NULL,
    error TEXT NOT NULL,
    committed_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,

    -- Bounded output and error size
    CONSTRAINT chk_results_output_size 
        CHECK (octet_length(output) <= 65536),
    CONSTRAINT chk_results_error_size 
        CHECK (octet_length(error) <= 10240)
);

CREATE INDEX idx_results_committed_at 
    ON results (committed_at DESC);
```

### 3.5 Table: `job_events`
Immutable, append-only lifecycle event stream for auditing and debugging.

```sql
CREATE TABLE job_events (
    id BIGSERIAL PRIMARY KEY,
    job_id TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    attempt_id TEXT REFERENCES attempts(id) ON DELETE SET NULL,
    event_type VARCHAR(64) NOT NULL,
    from_state VARCHAR(32),
    to_state VARCHAR(32),
    details JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX idx_job_events_job_timeline 
    ON job_events (job_id, created_at ASC);

CREATE INDEX idx_job_events_type 
    ON job_events (event_type, created_at DESC);
```

---

## 4. Invariants Enforced Directly in SQL

| Invariant | Implementation in Schema | Violation Behavior |
|---|---|---|
| **At most one active attempt per job** | `CREATE UNIQUE INDEX idx_attempts_active_per_job ON attempts (job_id) WHERE state IN ('PENDING', 'RUNNING');` | Database rejects concurrent dispatch with `SQLSTATE 23505` (unique constraint violation). |
| **No Capacity Counter Drift** | `worker_capacity` view deriving `available_slots = total_slots - count(attempts WHERE state IN ('PENDING', 'RUNNING'))`. | Capacity is physically derived from active attempts; zero counter drift across restarts or crashes. |
| **Exactly one committed result per job** | `PRIMARY KEY (job_id)` on `results` table with foreign key to `jobs(id)`. | Stale or duplicate commits fail immediately at the database layer. |
| **Monotonically unique attempt numbers** | `CONSTRAINT uq_attempts_job_attempt_no UNIQUE (job_id, attempt_no)`. | Attempt numbers for a job can never duplicate or collide. |
| **Bounded Payload (64 KiB)** | `CHECK (octet_length(payload) <= 65536)`. | Rejects oversized payloads at SQL insert time. |
| **Bounded Output (64 KiB)** | `CHECK (octet_length(output) <= 65536)`. | Prevents rogue worker output buffer exhaustion in storage. |
| **Bounded Error Summary (10 KiB)** | `CHECK (octet_length(error) <= 10240)`. | Prevents massive stack traces or core dumps from ballooning database size. |
| **Database-Authoritative Timestamps** | `CURRENT_TIMESTAMP` for transaction boundaries; `clock_timestamp()` for event sequencing. | Eliminates worker/coordinator clock skew vulnerability. |
| **Token Privacy** | `lease_token_hash CHAR(64)` storing SHA-256 digest. | Database dumps never reveal live bearer credentials. |

---

## 5. Phase 4 and Post-Phase 4 Migrations (`000004` and `000005`)

*Status: Merged (Migration `000004` merged in Slice 4b; Migration `000005` merged in Slice 5b)*

### 5.1 Migration `000004_leases_retries_cancellation.sql`

To support attempt leases, retry backoff scheduling, structured failure classification, and cooperative cancellation without downtime, Migration `000004_leases_retries_cancellation.sql` added forward-only schema enhancements:

```sql
-- Step 1: Add lease_expires_at to attempts
-- Added with a safe default for existing historical rows, then constraint tightened.
ALTER TABLE attempts 
    ADD COLUMN lease_expires_at TIMESTAMPTZ NOT NULL 
    DEFAULT (CURRENT_TIMESTAMP + INTERVAL '30 seconds');

-- Tighten column constraint: drop default so subsequent inserts must explicitly specify lease_expires_at
ALTER TABLE attempts 
    ALTER COLUMN lease_expires_at DROP DEFAULT;

-- Step 2: Add failure classification and error tracking to attempts
ALTER TABLE attempts 
    ADD COLUMN error_class VARCHAR(32),
    ADD COLUMN last_error TEXT;

-- Enforce check constraints with NOT VALID then VALIDATE to avoid exclusive lock contention
ALTER TABLE attempts 
    ADD CONSTRAINT chk_attempts_error_class 
    CHECK (error_class IS NULL OR error_class IN ('PERMANENT', 'TRANSIENT', 'UNKNOWN', 'LEASE_EXPIRED')) 
    NOT VALID;
ALTER TABLE attempts VALIDATE CONSTRAINT chk_attempts_error_class;

ALTER TABLE attempts 
    ADD CONSTRAINT chk_attempts_last_error_size 
    CHECK (last_error IS NULL OR octet_length(last_error) <= 10240) 
    NOT VALID;
ALTER TABLE attempts VALIDATE CONSTRAINT chk_attempts_last_error_size;

-- Step 3: Add retry backoff and cancellation tracking to jobs
ALTER TABLE jobs 
    ADD COLUMN not_before TIMESTAMPTZ,
    ADD COLUMN cancel_requested_at TIMESTAMPTZ;

-- Step 4: Index for high-performance coordinator lease expiry sweeper
CREATE INDEX idx_attempts_lease_expiry 
    ON attempts (lease_expires_at ASC) 
    WHERE state = 'RUNNING';

-- Step 5: Index for retry-eligible job dispatch
CREATE INDEX idx_jobs_retrying_dispatch 
    ON jobs (not_before ASC, created_at ASC) 
    WHERE state = 'RETRYING';

-- Step 6: Partial unique index to arbitrate ON CONFLICT DO NOTHING for diagnostic late results (SEC-004 bound)
CREATE UNIQUE INDEX idx_job_events_unique_diagnostic_late_result 
    ON job_events (job_id, (details->>'attempt_id')) 
    WHERE event_type = 'DIAGNOSTIC_LATE_RESULT';
```

### 5.2 Migration `000005_assignment_round_robin.sql`

To support assignment-based round-robin dispatch ([ADR-0017](adr/0017-assignment-round-robin.md)), Migration `000005_assignment_round_robin.sql` added forward-only schema enhancements:

```sql
-- Step 1: assignment columns on jobs
ALTER TABLE jobs
    ADD COLUMN assigned_worker_id          TEXT REFERENCES workers(id) ON DELETE SET NULL,
    ADD COLUMN assigned_at                 TIMESTAMPTZ,
    ADD COLUMN assignment_expires_at       TIMESTAMPTZ,
    ADD COLUMN assignment_lapses           INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN assignment_fallback_reason  VARCHAR(16);

-- Step 2: check constraints for assignment shape, lapses, and fallback reason
ALTER TABLE jobs
    ADD CONSTRAINT chk_jobs_assignment_shape CHECK (
        (assigned_worker_id IS NULL AND assigned_at IS NULL AND assignment_expires_at IS NULL)
        OR (assigned_worker_id IS NOT NULL AND assigned_at IS NOT NULL
            AND assignment_expires_at IS NOT NULL
            AND assignment_expires_at >= assigned_at
            AND state IN ('QUEUED', 'RETRYING'))
    ) NOT VALID;
ALTER TABLE jobs VALIDATE CONSTRAINT chk_jobs_assignment_shape;

ALTER TABLE jobs
    ADD CONSTRAINT chk_jobs_assignment_lapses CHECK (assignment_lapses >= 0) NOT VALID;
ALTER TABLE jobs VALIDATE CONSTRAINT chk_jobs_assignment_lapses;

ALTER TABLE jobs
    ADD CONSTRAINT chk_jobs_fallback_reason CHECK (
        assignment_fallback_reason IS NULL OR assignment_fallback_reason IN ('lapses', 'age')
    ) NOT VALID;
ALTER TABLE jobs VALIDATE CONSTRAINT chk_jobs_fallback_reason;

-- Step 3: worker poll freshness tracking
ALTER TABLE workers
    ADD COLUMN last_poll_at TIMESTAMPTZ;

-- Step 4: per-task-type round-robin cursors
CREATE TABLE assignment_cursor (
    task_type      VARCHAR(64) PRIMARY KEY,
    last_worker_id TEXT REFERENCES workers(id) ON DELETE SET NULL,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Step 5: assignment pass heartbeat singleton
CREATE TABLE assignment_pass_state (
    singleton         BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    last_completed_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO assignment_pass_state (singleton) VALUES (TRUE);

-- Step 6: indexes for dispatch by type, assigned worker claims, and assignment expiry
CREATE INDEX idx_jobs_dispatch_by_type
    ON jobs (task_type, created_at ASC, id ASC)
    WHERE assigned_worker_id IS NULL AND state IN ('QUEUED', 'RETRYING');

CREATE INDEX idx_jobs_assigned_worker
    ON jobs (assigned_worker_id, created_at ASC, id ASC)
    WHERE assigned_worker_id IS NOT NULL;

CREATE INDEX idx_jobs_assignment_expiry
    ON jobs (assignment_expires_at ASC)
    WHERE assigned_worker_id IS NOT NULL;
```

### Canonical State Names & Schema Alignment
- **Canonical Attempt States**: Migration `000001_initial_schema.sql:97` already defines `chk_attempts_state` with `CHECK (state IN ('PENDING', 'RUNNING', 'COMPLETED', 'FAILED', 'TIMED_OUT', 'CANCELLED', 'LOST'))`. No schema migration is required for attempt states. (Migration `000009` later adds `DECLINED`, Section 9.)
- **State Reconciliation & Mapping**:
  - `LOST`: Worker lease expired without renewal (replaces legacy domain `EXPIRED`). Written by sweeper transaction.
  - `TIMED_OUT`: Attempt exceeded cumulative `timeout_seconds`. Reserved attempt state in schema; not written by V1 coordinator or worker (worker executor timeout reports `FAILED` with execution timeout error in V1).
  - `CANCELLED`: Canonical double-L spelling across both job and attempt states. Written by sweeper (expired lease on a `CANCEL_REQUESTED` job) or commit on an already-terminal `CANCELLED` job closing a `RUNNING` attempt.

### Sweeper Lock Order, Candidate Selection, and Correctness Re-Check
In accordance with ADR-0014, the sweeper evaluates candidate attempts and executes per-candidate atomic transitions under strict lock ordering:

1. **Candidate Scan (Unlocked Read)**:
   ```sql
   SELECT a.id, a.job_id, a.worker_id
   FROM attempts a
   WHERE a.state = 'RUNNING'
     AND a.lease_expires_at < clock_timestamp()
   ORDER BY a.lease_expires_at ASC
   LIMIT 50;
   ```
   *Why Candidate Scan is Unlocked*: The candidate scan performs an unlocked read against `idx_attempts_lease_expiry` to avoid holding long-lived transaction locks across batch queries. An advisory pre-check before scanning may skip the pass if grace is known to be active, but the authoritative check occurs inside the locks.

2. **Per-Candidate Lock Acquisition Order (`jobs -> workers -> attempts`)**:
   For each candidate, the sweeper begins an isolated transaction and acquires row locks in canonical order using `SKIP LOCKED` on jobs and plain `FOR UPDATE` under `lock_timeout` on workers and attempts:
   ```sql
   -- Step 1: Lock parent job row
   SELECT id, state, max_attempts FROM jobs WHERE id = $1 FOR UPDATE SKIP LOCKED;

   -- Step 2: Lock assigned worker row
   SELECT id FROM workers WHERE id = $1 FOR UPDATE;

   -- Step 3: Lock attempt row and execute correctness re-check
   SELECT id, state, lease_expires_at FROM attempts WHERE id = $1 FOR UPDATE;
   ```

3. **Lock Failure Handling**:
   - On Step 1: If the parent job row cannot be locked immediately (e.g. concurrent commit, renewal, or cancel), `FOR UPDATE SKIP LOCKED` returns 0 rows. The sweeper skips that candidate cleanly without mutating state, rolls back the transaction, and re-evaluates the candidate on the subsequent sweeper tick.
   - On Steps 2 and 3: Worker and attempt rows are locked with plain `FOR UPDATE` under PostgreSQL `lock_timeout` (default 5s). If a timeout occurs, the transaction rolls back cleanly on timeout error and retries next tick. `SKIP LOCKED` and `NOWAIT` are never combined.

4. **Re-Check Inside the Locks (Correctness Invariants)**:
   Under exclusive row locks, the sweeper performs the single authoritative correctness re-check:
   - `attempts.state == 'RUNNING'`: Ensures the worker has not already committed.
   - `attempts.lease_expires_at < clock_timestamp()`: Ensures a concurrent renewal has not extended the lease.
   - **Grace Conditions**: Ensures the coordinator is not within `MINICLOUD_STARTUP_GRACE_PERIOD` (30s after startup) or `MINICLOUD_OUTAGE_GRACE_WINDOW` (30s after database recovery). The only authoritative grace check is this one inside the transaction lock; any earlier check is advisory.
   If any condition is not met, the transaction rolls back cleanly with zero mutation.

5. **Sweeper State Resolution Rules**:
   - **Terminal Job (`SUCCEEDED`, `FAILED`, `CANCELLED`)**: If the parent job is already terminal (for example, if a race occurred or a job was cancelled while the worker was running), the sweeper closes the `RUNNING` attempt without modifying the job state: sets attempt `state = 'CANCELLED'` if `jobs.state == 'CANCELLED'`, or `state = 'LOST'` otherwise. The job state remains strictly unchanged, worker capacity is freed, and a diagnostic job event is recorded (`event_type: 'LEASE_EXPIRED'`).
   - **`CANCEL_REQUESTED` Job**: The sweeper closes the attempt as `CANCELLED`, transitions the job to `CANCELLED` (terminal), frees the worker slot, and records a `JOB_CANCELLED` event.
   - **`RUNNING` Job**:
     - If `attempt_no < max_attempts`: Sets attempt `state = 'LOST'`, `error_class = 'LEASE_EXPIRED'`, sets `jobs.not_before` for exponential backoff with jitter, transitions the job to `RETRYING`, frees the worker slot, and records `LEASE_EXPIRED` and `JOB_RETRYING` events.
     - If `attempt_no >= max_attempts`: Sets attempt `state = 'LOST'`, `error_class = 'LEASE_EXPIRED'`, transitions the job to `FAILED` (terminal), frees the worker slot, and records `LEASE_EXPIRED` and `JOB_FAILED` events.

### Startup and Outage Grace Mechanisms
To protect Phase 3 surviving-worker commit guarantees across coordinator restarts and database outages (`TestPostgresWiring_CoordinatorRestartRecovery`, `TestSecurity_PartD_Outage_MidDispatchAndMidCommit`), the coordinator sweeper suppresses reaping passes for 30 seconds following startup (`MINICLOUD_STARTUP_GRACE_PERIOD`) or database outage restoration (`MINICLOUD_OUTAGE_GRACE_WINDOW`). Both periods must be >= lease duration (default 30s).
The sweeper opens an outage grace window of MINICLOUD_OUTAGE_GRACE_WINDOW (30 s) at the first successful tick after either (a) any failed sweeper tick, or (b) a database-time gap over 3x the sweep interval between consecutive successful ticks. A lock timeout or SKIP LOCKED skip on a single candidate is not a failed tick. After a window ends, a cooldown of the same length (30 s) begins, during which no new window opens and reaping proceeds, so suppression of reaping never exceeds one window length. The only authoritative grace check is the one inside the sweeper transaction lock.

### Operational Invariants & Rollback Policy
- **Forward-Only**: In accordance with [ADR 0010: Database Migrations Policy and Runner Architecture](adr/0010-migrations-policy.md), MiniCloud strictly employs forward-only migrations; no down migrations are supported.
- **Zero Lock Contention**: Constraint addition uses `NOT VALID` followed by `VALIDATE CONSTRAINT` ensuring table rewrites and exclusive table locks are avoided during coordinator execution (ADR-0013).

## 6. Migration `000006_worker_executes_concurrently.sql` (V2-0b)

*Status: merged (PR #63, #64), released in `v1.1.0`; [ADR-0020](adr/0020-round-robin-real-slots.md) Section 2.6.*

```sql
ALTER TABLE workers
    ADD COLUMN executes_concurrently BOOLEAN NOT NULL DEFAULT FALSE;
```

Stores the optional register field `executes_concurrently`. Existing rows read `FALSE` (one assignable slot) until the worker re-registers; `UpsertWorker` writes it on every registration. The `worker_capacity` view is unchanged; `GetWorker` and `ListWorkers` read the column with a subquery. Tests: `TestMigrator_Migration000006_FreshSchema`, `TestMigrator_Migration000006_UpgradeFrom000005_WithExistingRows`. **Rollback note:** after a code rollback the column stays and the old coordinator ignores it, so a v1.0.0 worker that re-registers under the old coordinator keeps a stored `TRUE`. Before rolling forward again, run `UPDATE workers SET executes_concurrently = false;` (workers that are still running send `true` again on their next register), or restart all workers. At the time of V2-0b the next free migration number was `000007` (taken by V2-1b, and `000008` by NODE-HARDEN; next free is `000009`).

## 7. Migration `000007_node_capability_model.sql` (V2-1b, served by V2-1c)

Tables as the migration builds them ([ADR-0022](adr/0022-node-capability-model.md) Sections 3 and 12). Every measurement column is nullable: NULL means unknown, never zero. Forward-only; rollback is code-only and the tables and column stay.

- **`nodes`**: `id TEXT PRIMARY KEY` (`chk_nodes_id_uuid`: lowercase version 4 UUID), `display_name VARCHAR(64) NOT NULL DEFAULT ''` (`chk_nodes_display_name`: `octet_length <= 64` and no `[[:cntrl:]]` character), `created_at`, `last_seen_at` (`TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP`).
- **`node_hardware`**: primary key `(node_id, version)`, `node_id` references `nodes(id) ON DELETE RESTRICT`. Columns: `contract_version SMALLINT`, `agent_version VARCHAR(64)` (`chk_node_hardware_agent_version`: `octet_length <= 64`), `os`, `arch` `VARCHAR(32)` (`chk_node_hardware_os_arch`: `^[a-z0-9_]{1,32}$`), `cpu_model`, `gpu_model` `VARCHAR(128)` (`chk_node_hardware_models`: printable ASCII `^[ -~]{1,128}$` when not NULL), `cpu_logical_cores`, `cpu_physical_cores`, `gpu_count` `INTEGER` (`chk_node_hardware_counts`: cores 1..2147483647, `gpu_count` 0..2147483647, logical >= physical when both known), `memory_total_bytes`, `disk_total_bytes`, `gpu_vram_total_bytes` `BIGINT` (`chk_node_hardware_bytes`: 0..9007199254740991), `content_hash CHAR(64)`, `reported_at`. `chk_node_hardware_version`: `version > 0`. The newest 10 versions per node are kept (`domain.MaxHardwareHistory`).
- **`node_telemetry`**: one row per node (`node_id` primary key, references `nodes(id) ON DELETE RESTRICT`). `contract_version`, `session_id` (`chk_node_telemetry_session`: lowercase version 4 UUID), `seq BIGINT` (`chk_node_telemetry_seq`: 1..9007199254740991), `received_at TIMESTAMPTZ DEFAULT clock_timestamp()`, `sampled_at` (`chk_node_telemetry_sample_order`: `sampled_at <= received_at`), `cpu_load_1m_milli INTEGER` (`chk_node_telemetry_load`: `>= 0`), `memory_available_bytes`, `disk_free_bytes` `BIGINT` (`chk_node_telemetry_bytes`: 0..9007199254740991).
- **`workers.node_id`**: nullable `TEXT`, no default; foreign key `fk_workers_node` to `nodes(id) ON DELETE RESTRICT` (added `NOT VALID`, then validated); partial index `idx_workers_node ON workers (node_id) WHERE node_id IS NOT NULL`. `node_id` is rewritten by every worker registration and is not an accounting key. The `worker_capacity` view does not select it.

Reads (`GetNode`, `ListNodes`) run in one read-only `REPEATABLE READ` transaction. `ListNodes` selects the page of node IDs first (`id > $1 ORDER BY id LIMIT $2`) and loads hardware, telemetry and worker IDs only for those IDs. Writes: registration takes the node row `FOR NO KEY UPDATE`; telemetry takes it `FOR KEY SHARE`. The lock order of the existing tables is unchanged.

## 8. Migration `000008_node_telemetry_interval.sql` (NODE-HARDEN)

*Status: merged (`35a1439`); [ADR-0022](adr/0022-node-capability-model.md) Section 18, OD-23. Forward-only; rollback is code-only and the columns stay (verified with a v1.1.0 coordinator and worker on a schema 8 database, REL-3).*

- **`nodes.telemetry_interval_ms`**: `INTEGER NOT NULL DEFAULT 10000`, the interval last assigned to the node; `chk_nodes_telemetry_interval`: `BETWEEN 1000 AND 300000` (1 s to 5 min, added `NOT VALID`, then validated). The constant default adds the column without rewriting rows.
- **`node_telemetry.expires_at`**: `TIMESTAMPTZ NOT NULL`, `received_at + 3 x` the interval the node was following when it sent the report (computed by the repository from the interval stored before the reply). Added nullable, existing rows backfilled from `nodes.telemetry_interval_ms` (10 s for every existing node, so `received_at + 30 s`), then set `NOT NULL`; `chk_node_telemetry_expiry`: `expires_at > received_at` (added `NOT VALID`, then validated).

`stale` in `GET /v1/nodes/{id}` is `clock_timestamp() >= expires_at` (PostgreSQL) and is not stored. Tests: `TestMigrator_Migration000008_FreshSchema`, `TestMigrator_Migration000008_UpgradeFrom000007_WithExistingRows`. At the time of NODE-HARDEN the next free migration number was `000009` (taken by V2-3b).

## 9. Migration `000009_resource_placement.sql` (V2-3b)

*Status: on branch `agent/claude/V2-3b`, not yet merged; [ADR-0023](adr/0023-resource-aware-placement.md) Section 9.1. Forward-only; rollback is code-only and the columns stay. Every new column is nullable or has a constant default, so no table is rewritten; every constraint is added `NOT VALID`, then validated. A v1.3.0 and a v1.2.0 coordinator start on schema 9 and run a submit-claim-commit (`make test-compat COMPAT_TAG=<tag>`).*

- **`jobs` requirements** (immutable after submit): `req_memory_mb INTEGER` (MiB, demand), `req_os VARCHAR(32)`, `req_arch VARCHAR(32)` (constraints); `chk_jobs_requirements`: `req_memory_mb` NULL or `> 0`, `req_os` and `req_arch` NULL or `^[a-z0-9_]{1,32}$`. All NULL means no requirement; an empty `requirements` object is stored the same way. No CPU column (OV-15).
- **`jobs.assigned_node_id`** `TEXT`: the node a round-robin reservation was made against, written with `assigned_worker_id` and only for a job with requirements, and cleared by every statement that clears `assigned_worker_id` (lapse, unhealthy revoke, own-arm and fallback claim, `DispatchJob`, `DispatchNextJob`, cancel of a queued job). Foreign key `fk_jobs_assigned_node` to `nodes(id) ON DELETE RESTRICT`. No CHECK ties it to `assigned_worker_id`: an older coordinator clears only `assigned_worker_id`, and a reservation counts only while `assigned_worker_id` is set and `assignment_expires_at > now`.
- **`jobs` unplaceable state**: `unplaceable_since TIMESTAMPTZ`, `unplaceable_reason VARCHAR(16)`, `unplaceable_detail VARCHAR(256)`, `unplaceable_episode_at TIMESTAMPTZ`, `waiting_since TIMESTAMPTZ`; `chk_jobs_unplaceable`: the first three all NULL or all set, `unplaceable_episode_at` NULL while they are NULL, `unplaceable_reason IN ('not_configured','no_node','os','arch','memory','not_admitted')`. Stored and read as plain fields; nothing sets them before V2-3c.
- **`attempts` snapshots**: `node_id TEXT` (foreign key `fk_attempts_node` to `nodes(id) ON DELETE RESTRICT`) and `demand_memory_mb INTEGER` (`chk_attempts_demand`: NULL or `> 0`), written once in the claim transaction (every claim path and `DispatchJob`) and only for a job with requirements: the claiming worker's current node, read under its row lock, and the job's memory demand. Never updated afterwards.
- **`attempts.decline_reason`** `VARCHAR(16)`; `chk_attempts_decline_reason`: NULL or `IN ('memory','probe_unknown')`, set exactly when `state = 'DECLINED'`, and `node_id` not NULL when it is `'memory'`. `chk_attempts_state` is dropped and added again with `'DECLINED'` (a superset). Nothing writes `DECLINED` before V2-3d1.
- **`workers.checks_resources`** `BOOLEAN NOT NULL DEFAULT false`, written by every registration (the register field and `GET /v1/workers` shipped in V2-3d2a; the worker half shipped in V2-3d2b); `GetWorker` and `ListWorkers` read it with a subquery, as `executes_concurrently`. The `worker_capacity` view is unchanged.
- **Indexes** (plain `CREATE INDEX` inside the migration transaction): `idx_attempts_node_active ON attempts (node_id, started_at) WHERE node_id IS NOT NULL AND state IN ('PENDING','RUNNING')`; `idx_jobs_assigned_node ON jobs (assigned_node_id) WHERE assigned_node_id IS NOT NULL`; `idx_attempts_declined ON attempts (job_id, finished_at) WHERE state = 'DECLINED'`; `idx_jobs_waiting_requirements ON jobs (created_at, id) WHERE state IN ('QUEUED','RETRYING') AND (req_memory_mb IS NOT NULL OR req_os IS NOT NULL OR req_arch IS NOT NULL)`.

`reserved(node)` and `recent(node)` are derived, never stored (ADR-0022 Section 7.2, ADR-0023 Section 5.3): `NodeSnapshot` reads, in one read-only `REPEATABLE READ` transaction, the node's current hardware row, telemetry row and `telemetry_interval_ms`, the `demand_memory_mb` and `started_at` of its `PENDING`/`RUNNING` attempts by `attempts.node_id`, and the summed `req_memory_mb` of its live reservations by `jobs.assigned_node_id`. It never reads `workers.node_id`, so a re-registration cannot move demand. V2-3b takes no `nodes` lock and changes no lock order; placement is unchanged until V2-3c. Tests: `TestMigration000009_FreshSchemaAndConstraints`, `TestMigration000009_UpgradeFromPopulated000008`. At the time of V2-3b the next free migration number was `000010` (taken by V2-3h).

## 10. Migration `000010_dispatch_no_req_index.sql` (V2-3h)

*Status: on branch `agent/claude/V2-3h`, not yet merged. Forward-only; rollback is code-only and the index stays (an older coordinator ignores it). Decision: orchestrator, from the V2-3h-measure report (`reports/gemini/V2-3h-measure.md`).*

- **Index** (plain `CREATE INDEX` inside the migration transaction; the migrator runs every pending migration in one transaction, so `CONCURRENTLY` is not possible): `idx_jobs_dispatch_no_req ON jobs (created_at ASC, id ASC) WHERE state IN ('QUEUED','RETRYING') AND req_memory_mb IS NULL AND req_os IS NULL AND req_arch IS NULL`.
- **Use**: the two V2-3g second reads for jobs without requirements, `passBackfillSQL` (round-robin pass) and `claimScanBackfillSQL` (`fifo_pull` scan and both fallback arms), read waiting jobs without requirements in `(created_at, id)` order from this index instead of walking every finished job through `idx_jobs_created_at`. The first reads (`passCandidateSQL`, `claimScanReadSQL`) are unchanged.
- **Cost**: every insert or update of a `QUEUED`/`RETRYING` job without requirements writes one index entry; finished jobs and jobs with requirements are outside the predicate. Migration `000010` builds `idx_jobs_dispatch_no_req` with a plain `CREATE INDEX`, which blocks writes to `jobs` while it builds (about 66 ms on 1,050,000 rows in the V2-3h test, `reports/claude/V2-3h.md`); run it with the coordinator stopped or at a quiet moment.

Tests: `TestMigration000010_UpgradeFrom000009AddsIndex` (exact definition, checksums, re-run), `TestMigration000010_SecondReadsUseIndex` (both second reads plan `Index Scan using idx_jobs_dispatch_no_req` with sequential and bitmap scans off; fails if the predicate stops being implied by a query). At the time of V2-3h the next free migration number was `000011` (taken by V2-3i).

## 11. Migration `000011_dispatch_waiting_index.sql` (V2-3i)

*Status: on branch `agent/claude/V2-3i`, not yet merged. Forward-only; rollback is code-only and the index stays (an older coordinator ignores it). Decision: owner (fix before the V2 release) and orchestrator (decision rule), from V2-3h-audit attack 4 (`reports/gemini/V2-3h-audit.md`).*

- **Index** (plain `CREATE INDEX` inside the migration transaction; the migrator runs every pending migration in one transaction, so `CONCURRENTLY` is not possible): `idx_jobs_dispatch_waiting ON jobs (created_at ASC, id ASC) WHERE state IN ('QUEUED','RETRYING')`.
- **Use**: the poll's first read, `claimScanReadSQL` (`fifo_pull` scan and both fallback arms), reads waiting jobs in `(created_at, id)` order from this index instead of walking every finished job through `idx_jobs_created_at`. No query changed. `idx_jobs_dispatch_no_req` (`000010`) stays: the V2-3g second reads still use it.
- **Cost**: every insert or update of a `QUEUED`/`RETRYING` job writes one index entry; finished jobs are outside the predicate. Migration `000011` builds `idx_jobs_dispatch_waiting` with a plain `CREATE INDEX`, which blocks writes to `jobs` while it builds (about 63 ms on 1,050,000 rows in the V2-3i test, `reports/claude/V2-3i.md`); run it with the coordinator stopped or at a quiet moment.

Tests: `TestMigration000011_UpgradeFrom000010AddsIndex` (exact `pg_get_indexdef`, checksums of `000001` to `000010`, re-run), `TestMigration000011_FirstReadUsesIndex` (`claimScanReadSQL` for `fifo_pull`, the lapse arm and the age arm plans `Index Scan using idx_jobs_dispatch_waiting` with sequential and bitmap scans off; fails if the predicate stops being implied by the query). The next free migration number is `000012`.

---

## 12. Migration `000012_decline_container_unavailable.sql` (V3-1b, ADR-0024 AM-1)

Forward-only (`ADR-0010`). Widens `attempts.decline_reason` from `VARCHAR(16)` to `VARCHAR(32)` (because `'container_unavailable'` is 21 bytes) and replaces `chk_attempts_decline_reason` to allow `'memory'`, `'probe_unknown'`, or `'container_unavailable'`, preserving the `state = 'DECLINED'` and `memory -> node_id IS NOT NULL` invariants. Rollback is code-only: older coordinators never write the new value.

## 13. Migration `000013_api_clients_tokens.sql` (V3-2b, ADR-0025 AM-6)

Forward-only (`ADR-0010`). Adds authentication and job-ownership tables for `MINICLOUD_AUTH_MODE=on`:

- **`api_clients`**: `id TEXT PRIMARY KEY`, `name TEXT NOT NULL UNIQUE`, `scopes TEXT[] NOT NULL`, `created_at TIMESTAMPTZ NOT NULL DEFAULT now()`, `disabled_at TIMESTAMPTZ NULL`.
- **`api_tokens`**: `id TEXT PRIMARY KEY`, `client_id TEXT NOT NULL REFERENCES api_clients(id)`, `token_hash BYTEA NOT NULL UNIQUE`, `created_at TIMESTAMPTZ NOT NULL DEFAULT now()`, `expires_at TIMESTAMPTZ NOT NULL`, `revoked_at TIMESTAMPTZ NULL`.
- **`jobs.owner_client_id`**: `TEXT NULL REFERENCES api_clients(id)`.
- **`idx_jobs_owner_open`**: partial index `ON jobs (owner_client_id) WHERE owner_client_id IS NOT NULL AND state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED')` for per-client open-job counting without interfering with dispatch queries.

## 14. Migration `000014_enrollment_node_credentials.sql` (V3-2c, ADR-0025 AM-6)

Forward-only (`ADR-0010`). Adds node enrollment and mTLS credential tables:

- **`enrollment_tokens`**: `id TEXT PRIMARY KEY`, `token_hash BYTEA NOT NULL UNIQUE`, `node_id TEXT NULL`, `created_by TEXT NOT NULL REFERENCES api_clients(id)`, `created_at TIMESTAMPTZ NOT NULL DEFAULT now()`, `expires_at TIMESTAMPTZ NOT NULL`, `used_at TIMESTAMPTZ NULL`, `used_by_node TEXT NULL`, `revoked_at TIMESTAMPTZ NULL`.
- **`node_credentials`**: `serial TEXT PRIMARY KEY`, `node_id TEXT NOT NULL REFERENCES nodes(id)`, `fingerprint_sha256 BYTEA NOT NULL UNIQUE`, `state TEXT NOT NULL CHECK (state IN ('pending', 'approved'))`, `approved_at TIMESTAMPTZ NULL`, `approved_by TEXT NULL`, `not_before TIMESTAMPTZ NOT NULL`, `not_after TIMESTAMPTZ NOT NULL`, `issued_at TIMESTAMPTZ NOT NULL DEFAULT now()`, `revoked_at TIMESTAMPTZ NULL`.
- **`idx_node_credentials_node`**: `ON node_credentials (node_id)`.

*(Note: migration number `000015` is unused/skipped and must not be reused.)*

## 15. Migration `000016_open_jobs_index.sql` (V3-2e, ADR-0025 AM-6)

Forward-only (`ADR-0010`). Adds partial index `idx_jobs_open ON jobs (id) WHERE state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED') AND id <> ''` for global open-job counting (`CountOpenJobs(nil)` and `SubmitJob` global cap) without matching dispatch queries in a `BitmapAnd`.

## 16. Migration `000017_audit_events.sql` (V3-2f, ADR-0025 AM-6)

Forward-only (`ADR-0010`). Adds `audit_events` (`id BIGSERIAL PRIMARY KEY`, `at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()`, `actor_kind TEXT NOT NULL`, `actor_id TEXT NOT NULL`, `event TEXT NOT NULL`, `target TEXT NOT NULL`, `details JSONB NOT NULL DEFAULT '{}'`), with `idx_audit_events_at ON audit_events (at)` for `GET /v1/admin/audit` (newest first) and retention sweeps (oldest first).

*(Note on migrations `000013`, `000016`, and `000017`: their header comments say migrations run at coordinator startup; in fact the coordinator never runs migrations and exits if the schema is behind — run `cmd/migrate` instead. The migration files are left unchanged so existing database checksums stay valid.)*

**Lock order (updated for V2-3c / V3, ADR-0022 Section 7.4, ADR-0025 Section 10 / AM-6):** `jobs -> nodes -> workers -> attempts -> results -> job_events -> audit_events` (`nodes` is locked `FOR NO KEY UPDATE` only for jobs with memory demand, `internal/storage/postgres/admission.go`). Auth/enrollment tables (`api_clients`, `api_tokens`, `enrollment_tokens`, `node_credentials`) are read without locks on the request path; enrollment locks only `enrollment_tokens` and `nodes`, never `jobs` or `attempts`.

## 17. Migration `000018_jobs_owner_list_index.sql` (V4-S1)

Forward-only (`ADR-0010`). Adds two partial indexes on `jobs`, both `WHERE owner_client_id IS NOT NULL`, for `GET /v1/jobs` ([protocol.md](protocol.md) Section 3.8). Decision: owner, 2026-12-24.

- **`idx_jobs_owner_created`** `(owner_client_id, created_at DESC, id DESC)`: the plain list.
- **`idx_jobs_owner_state_created`** `(owner_client_id, state, created_at DESC, id DESC)`: the list with `state`.

Measured with 1,000,000 jobs (single runs, warm cache; `reports/claude/V4-S1-commands.md`): without them a client with few or no jobs read the whole table (65 to 70 ms), with them it took under 0.1 ms, and a `state` that no job has took under 0.1 ms for every client. One case stays slow: a client that owns a large share of all jobs but none of the recent ones (400,000 old jobs) took 131 ms, because PostgreSQL picks `idx_jobs_created_at` and walks past the newer jobs of others. They take 57 MB and 71 MB next to a 313 MB table, and an insert of 20,000 rows took 695 ms instead of about 620 ms. Plain `CREATE INDEX`: it blocks writes to `jobs` while it builds (about 1 s for the second index), so run `cmd/migrate` with the coordinator stopped. A `v1.5.0` coordinator ignores the indexes. Jobs without an owner (`MINICLOUD_AUTH_MODE=off`) use `idx_jobs_created_at`.
