-- MiniCloud dispatch index for every waiting job
-- Migration: 000011_dispatch_waiting_index.sql (task V2-3i; problem found by V2-3h-audit attack 4)
-- Forward-only (ADR-0010). Adds one partial index so the poll's first read (claimScanReadSQL, used by
-- fifo_pull and both fallback arms) walks only waiting jobs in (created_at, id) order, not every
-- finished job through idx_jobs_created_at.
-- Plain CREATE INDEX: the migrator runs all pending migrations in one transaction, so CONCURRENTLY
-- is not possible; the build holds a SHARE lock on jobs (writes to jobs wait until it commits).
-- Rollback is code-only: the index stays and older coordinators ignore it.
CREATE INDEX idx_jobs_dispatch_waiting
  ON jobs (created_at ASC, id ASC)
  WHERE state IN ('QUEUED', 'RETRYING');
