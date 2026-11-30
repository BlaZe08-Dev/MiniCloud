-- MiniCloud coordinator-assigned telemetry interval and telemetry expiry
-- Migration: 000008_node_telemetry_interval.sql (ADR-0022 amendment of 2026-11-30, OD-23, task NODE-HARDEN)
-- Forward-only (ADR-0010). nodes.telemetry_interval_ms is the interval last assigned to the node
-- (default 10 s, bounds 1 s to 5 min). node_telemetry.expires_at is received_at + 3 x the interval the
-- node was following when it sent the report; existing rows are backfilled from the node's interval,
-- which is the 10 s default for every existing node. A constant default adds the column without
-- rewriting existing rows. Rollback is code-only: the columns stay.

-- 1. nodes.telemetry_interval_ms.
ALTER TABLE nodes ADD COLUMN telemetry_interval_ms INTEGER NOT NULL DEFAULT 10000;
ALTER TABLE nodes ADD CONSTRAINT chk_nodes_telemetry_interval
    CHECK (telemetry_interval_ms BETWEEN 1000 AND 300000) NOT VALID;
ALTER TABLE nodes VALIDATE CONSTRAINT chk_nodes_telemetry_interval;

-- 2. node_telemetry.expires_at: added nullable, backfilled, then NOT NULL.
ALTER TABLE node_telemetry ADD COLUMN expires_at TIMESTAMPTZ;
UPDATE node_telemetry t
SET expires_at = t.received_at + 3 * n.telemetry_interval_ms * interval '1 millisecond'
FROM nodes n
WHERE n.id = t.node_id;
ALTER TABLE node_telemetry ALTER COLUMN expires_at SET NOT NULL;
ALTER TABLE node_telemetry ADD CONSTRAINT chk_node_telemetry_expiry
    CHECK (expires_at > received_at) NOT VALID;
ALTER TABLE node_telemetry VALIDATE CONSTRAINT chk_node_telemetry_expiry;
