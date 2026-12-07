-- MiniCloud dispatch index for jobs without requirements
-- Migration: 000010_dispatch_no_req_index.sql (task V2-3h; measured by V2-3h-measure)
-- Forward-only (ADR-0010). Adds one partial index so the V2-3g second reads (passBackfillSQL and
-- claimScanBackfillSQL) walk only waiting jobs without requirements, not every finished job.
-- Plain CREATE INDEX: the migrator runs all pending migrations in one transaction, so CONCURRENTLY
-- is not possible; the build holds a SHARE lock on jobs (writes to jobs wait until it commits).
-- Rollback is code-only: the index stays and older coordinators ignore it.
CREATE INDEX idx_jobs_dispatch_no_req
  ON jobs (created_at ASC, id ASC)
  WHERE state IN ('QUEUED', 'RETRYING')
    AND req_memory_mb IS NULL
    AND req_os IS NULL
    AND req_arch IS NULL;
