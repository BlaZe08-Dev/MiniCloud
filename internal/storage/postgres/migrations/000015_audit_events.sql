-- MiniCloud audit events
-- Migration: 000015_audit_events.sql (task V3-2f; ADR-0025 Sections 9.2 and 10)
-- Forward-only (ADR-0010). audit_events holds the admin and security events of Section 9.1, written in
-- the same transaction as the change each records. No code path updates a row; the only delete is the
-- retention sweep, and only when MINICLOUD_AUDIT_RETENTION is set (OD-44 C). The job_events actor of
-- Section 9.1 is a details key (actor_client_id), not a column, so job_events is not altered.
-- Lock impact (ADR-0004 amendment 2026-12-08): one CREATE TABLE and one index on that new, empty table;
-- no existing table is locked, rewritten or scanned. Migrations run at coordinator startup before the
-- listener opens, so no request waits.
-- Rollback is code-only: older coordinators never read the new table.
CREATE TABLE audit_events (
    id         BIGSERIAL PRIMARY KEY,
    at         TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    actor_kind TEXT NOT NULL,
    actor_id   TEXT NOT NULL,
    event      TEXT NOT NULL,
    target     TEXT NOT NULL,
    details    JSONB NOT NULL DEFAULT '{}'
);

-- Serves GET /v1/admin/audit (newest first) and the retention delete (oldest first).
CREATE INDEX idx_audit_events_at ON audit_events (at);
