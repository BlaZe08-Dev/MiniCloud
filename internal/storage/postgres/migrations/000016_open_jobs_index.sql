-- MiniCloud partial index for global open-job count
-- Migration: 000016_open_jobs_index.sql (task V3-2e fix round 1; ADR-0025 Section 8.1)
-- Forward-only (ADR-0010). Adds one partial index so CountOpenJobs(nil) and the SubmitJob
-- global open-job check walk only non-terminal jobs instead of sequentially scanning all
-- finished jobs. The `id <> ''` conjunct (always true for every job) prevents the planner
-- from matching this index in a BitmapAnd on dispatch queries (V2-3h/V2-3i ordered scans).
-- Lock impact (ADR-0004 amendment 2026-12-08): plain CREATE INDEX (the migrator runs all
-- pending migrations in one transaction, so CONCURRENTLY is not possible); it builds on the
-- existing jobs table and holds a SHARE lock on jobs (reads continue, writes wait) until the
-- transaction commits; the build time depends on table size. Migrations run at coordinator
-- startup before the listener opens, so no request waits.
-- Rollback is code-only: the index stays and older coordinators ignore it.
CREATE INDEX idx_jobs_open
  ON jobs (id)
  WHERE state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED') AND id <> '';
