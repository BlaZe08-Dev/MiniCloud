-- MiniCloud resource-aware placement
-- Migration: 000009_resource_placement.sql (ADR-0023 Section 9.1, task V2-3b)
-- Forward-only (ADR-0010). Adds the job requirement columns, the node and demand snapshots, the
-- DECLINED attempt state with its reason, the unplaceable columns, workers.checks_resources and four
-- partial indexes. Every new column is nullable or has a constant default, so no table is rewritten.
-- Constraints are added NOT VALID and then validated, as in 000003 to 000008. Not included
-- (ADR-0023 Section 9.1): no CHECK tying assigned_node_id to assigned_worker_id (a v1.2.0 or v1.3.0
-- coordinator clears only assigned_worker_id), no index on node_telemetry.expires_at, no decline
-- counter column or table. Rollback is code-only: the columns stay (Sections 9.2 and 9.3).

-- 1. Job requirement, reservation-node and unplaceable columns. No CPU column (OV-15).
ALTER TABLE jobs
    ADD COLUMN req_memory_mb INTEGER,
    ADD COLUMN req_os VARCHAR(32),
    ADD COLUMN req_arch VARCHAR(32),
    ADD COLUMN assigned_node_id TEXT,
    ADD COLUMN unplaceable_since TIMESTAMPTZ,
    ADD COLUMN unplaceable_reason VARCHAR(16),
    ADD COLUMN unplaceable_detail VARCHAR(256),
    ADD COLUMN unplaceable_episode_at TIMESTAMPTZ,
    ADD COLUMN waiting_since TIMESTAMPTZ;

-- 2. Requirement values, and the unplaceable columns all NULL or all set (episode only when set).
ALTER TABLE jobs ADD CONSTRAINT chk_jobs_requirements CHECK (
    (req_memory_mb IS NULL OR req_memory_mb > 0)
    AND (req_os IS NULL OR req_os ~ '^[a-z0-9_]{1,32}$')
    AND (req_arch IS NULL OR req_arch ~ '^[a-z0-9_]{1,32}$')
) NOT VALID;
ALTER TABLE jobs VALIDATE CONSTRAINT chk_jobs_requirements;

ALTER TABLE jobs ADD CONSTRAINT chk_jobs_unplaceable CHECK (
    ((unplaceable_since IS NULL AND unplaceable_reason IS NULL AND unplaceable_detail IS NULL)
     OR (unplaceable_since IS NOT NULL AND unplaceable_reason IS NOT NULL AND unplaceable_detail IS NOT NULL))
    AND (unplaceable_since IS NOT NULL OR unplaceable_episode_at IS NULL)
    AND (unplaceable_reason IS NULL
         OR unplaceable_reason IN ('not_configured', 'no_node', 'os', 'arch', 'memory', 'not_admitted'))
) NOT VALID;
ALTER TABLE jobs VALIDATE CONSTRAINT chk_jobs_unplaceable;

-- 3. The reservation's node. nodes.id is TEXT (000007); node rows are never deleted.
ALTER TABLE jobs ADD CONSTRAINT fk_jobs_assigned_node
    FOREIGN KEY (assigned_node_id) REFERENCES nodes(id) ON DELETE RESTRICT NOT VALID;
ALTER TABLE jobs VALIDATE CONSTRAINT fk_jobs_assigned_node;

-- 4. Attempt node and demand snapshots, and the decline reason.
ALTER TABLE attempts
    ADD COLUMN node_id TEXT,
    ADD COLUMN demand_memory_mb INTEGER,
    ADD COLUMN decline_reason VARCHAR(16);

ALTER TABLE attempts ADD CONSTRAINT chk_attempts_demand CHECK (
    demand_memory_mb IS NULL OR demand_memory_mb > 0
) NOT VALID;
ALTER TABLE attempts VALIDATE CONSTRAINT chk_attempts_demand;

ALTER TABLE attempts ADD CONSTRAINT chk_attempts_decline_reason CHECK (
    (decline_reason IS NULL OR decline_reason IN ('memory', 'probe_unknown'))
    AND ((decline_reason IS NOT NULL) = (state = 'DECLINED'))
    AND (decline_reason IS DISTINCT FROM 'memory' OR node_id IS NOT NULL)
) NOT VALID;
ALTER TABLE attempts VALIDATE CONSTRAINT chk_attempts_decline_reason;

ALTER TABLE attempts ADD CONSTRAINT fk_attempts_node
    FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE RESTRICT NOT VALID;
ALTER TABLE attempts VALIDATE CONSTRAINT fk_attempts_node;

-- 5. chk_attempts_state gains DECLINED (a superset of 000001's list).
ALTER TABLE attempts DROP CONSTRAINT chk_attempts_state;
ALTER TABLE attempts ADD CONSTRAINT chk_attempts_state CHECK (
    state IN ('PENDING', 'RUNNING', 'COMPLETED', 'FAILED', 'TIMED_OUT', 'CANCELLED', 'LOST', 'DECLINED')
) NOT VALID;
ALTER TABLE attempts VALIDATE CONSTRAINT chk_attempts_state;

-- 6. Whether the worker makes the final resource check (constant default: no rewrite, as 000006).
ALTER TABLE workers ADD COLUMN checks_resources BOOLEAN NOT NULL DEFAULT false;

-- 7. Partial indexes.
-- reserved(n) and recent(n): active attempts on a node.
CREATE INDEX idx_attempts_node_active ON attempts (node_id, started_at)
    WHERE node_id IS NOT NULL AND state IN ('PENDING', 'RUNNING');
-- The reservation half of reserved(n).
CREATE INDEX idx_jobs_assigned_node ON jobs (assigned_node_id)
    WHERE assigned_node_id IS NOT NULL;
-- Decline count and both cool-down scopes (OV-8).
CREATE INDEX idx_attempts_declined ON attempts (job_id, finished_at)
    WHERE state = 'DECLINED';
-- The sweeper's unplaceable check and the static candidate filter: waiting jobs with requirements.
CREATE INDEX idx_jobs_waiting_requirements ON jobs (created_at, id)
    WHERE state IN ('QUEUED', 'RETRYING')
      AND (req_memory_mb IS NOT NULL OR req_os IS NOT NULL OR req_arch IS NOT NULL);
