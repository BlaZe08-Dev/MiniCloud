-- MiniCloud enrollment tokens and node credentials
-- Migration: 000014_enrollment_node_credentials.sql (task V3-2c; ADR-0025 Sections 6.2 to 6.4 and 10)
-- Forward-only (ADR-0010). Tables as ADR-0025 Section 10 row 000014. created_by references the admin
-- client that made the token. Enrollment inserts state 'pending'; approval sets 'approved' once (no
-- path back); renewal inserts 'approved'; rejection and revocation set revoked_at.
-- Lock impact (ADR-0004 amendment 2026-12-08): two CREATE TABLEs and one index on a new, empty table.
-- The foreign keys to nodes and api_clients take a SHARE ROW EXCLUSIVE lock on those two tables for
-- the moment of the migration; no existing table is rewritten or scanned. Migrations run at
-- coordinator startup before the listener opens, so no request waits.
-- Rollback is code-only: older coordinators never read the new tables.
CREATE TABLE enrollment_tokens (
    id           TEXT PRIMARY KEY,
    token_hash   BYTEA NOT NULL UNIQUE,
    node_id      TEXT NULL,
    created_by   TEXT NOT NULL REFERENCES api_clients(id),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    used_at      TIMESTAMPTZ NULL,
    used_by_node TEXT NULL,
    revoked_at   TIMESTAMPTZ NULL
);

CREATE TABLE node_credentials (
    serial             TEXT PRIMARY KEY,
    node_id            TEXT NOT NULL REFERENCES nodes(id),
    fingerprint_sha256 BYTEA NOT NULL UNIQUE,
    state              TEXT NOT NULL CHECK (state IN ('pending', 'approved')),
    approved_at        TIMESTAMPTZ NULL,
    approved_by        TEXT NULL,
    not_before         TIMESTAMPTZ NOT NULL,
    not_after          TIMESTAMPTZ NOT NULL,
    issued_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at         TIMESTAMPTZ NULL
);

CREATE INDEX idx_node_credentials_node ON node_credentials (node_id);
