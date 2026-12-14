-- MiniCloud API clients, bearer tokens and job ownership
-- Migration: 000013_api_clients_tokens.sql (task V3-2b; ADR-0025 Sections 5.2, 7.2 and 10)
-- Forward-only (ADR-0010). Tables and index as ADR-0025 Section 10 row 000013, with one change: the
-- partial index also requires owner_client_id IS NOT NULL. With the ADR's predicate alone the planner
-- used it for the dispatch query (state IN ('QUEUED','RETRYING') implies the predicate) in a BitmapAnd
-- and dropped the ordered scan of idx_jobs_dispatch_waiting (TestAudit_V23h/V23i_PlannerUsesIndexWithoutHints
-- failed). The open-job count it serves (owner_client_id = $1) still implies the narrower predicate,
-- and a job with no owner never counts toward a client's cap.
-- Lock impact (ADR-0004 amendment 2026-12-08): the two CREATE TABLEs touch no existing table.
-- ALTER TABLE jobs ADD COLUMN ... NULL without a default is a catalog-only change but takes an
-- ACCESS EXCLUSIVE lock on jobs for that moment. The partial index on jobs is a plain CREATE INDEX
-- (the migrator runs in one transaction, so CONCURRENTLY is not possible): it builds on an existing
-- table and holds a SHARE lock on jobs (reads continue, writes wait) until the transaction commits;
-- the build time depends on the table size and is not measured. Migrations run at coordinator
-- startup before the listener opens, so no request waits.
-- Rollback is code-only: older coordinators never read the new tables or column.
CREATE TABLE api_clients (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    scopes      TEXT[] NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    disabled_at TIMESTAMPTZ NULL
);

CREATE TABLE api_tokens (
    id          TEXT PRIMARY KEY,
    client_id   TEXT NOT NULL REFERENCES api_clients(id),
    token_hash  BYTEA NOT NULL UNIQUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked_at  TIMESTAMPTZ NULL
);

ALTER TABLE jobs ADD COLUMN owner_client_id TEXT NULL REFERENCES api_clients(id);

CREATE INDEX idx_jobs_owner_open
  ON jobs (owner_client_id)
  WHERE owner_client_id IS NOT NULL AND state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED');
