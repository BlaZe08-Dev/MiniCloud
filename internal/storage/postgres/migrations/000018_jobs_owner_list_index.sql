-- MiniCloud indexes for GET /v1/jobs (a client's own jobs, newest first)
-- Migration: 000018_jobs_owner_list_index.sql (task V4-S1; owner decision 2026-12-24, measured plans in
-- reports/claude/V4-S1-commands.md)
-- Forward-only (ADR-0010). Without them a client with few jobs, or a filter on a rare state, reads the
-- whole jobs table. The first serves the plain list, the second the list with a state filter; both give
-- the (created_at DESC, id DESC) order, so a page needs no sort. `owner_client_id IS NOT NULL` keeps the
-- planner from using them for dispatch queries (the 000013 lesson) and jobs without an owner out of them.
-- Lock impact (ADR-0004 amendment 2026-12-08): plain CREATE INDEX (the migrator runs all pending
-- migrations in one transaction, so CONCURRENTLY is not possible); each holds a SHARE lock on jobs (reads
-- continue, writes wait) until the transaction commits. Run cmd/migrate with the coordinator stopped.
-- Rollback is code-only: the indexes stay and older coordinators ignore them.
CREATE INDEX idx_jobs_owner_created
  ON jobs (owner_client_id, created_at DESC, id DESC)
  WHERE owner_client_id IS NOT NULL;

CREATE INDEX idx_jobs_owner_state_created
  ON jobs (owner_client_id, state, created_at DESC, id DESC)
  WHERE owner_client_id IS NOT NULL;
