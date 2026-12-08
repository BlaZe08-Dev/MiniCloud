-- MiniCloud decline reason container_unavailable
-- Migration: 000012_decline_container_unavailable.sql (task V3-1b; ADR-0024 Section 8.2, AM-1)
-- Forward-only (ADR-0010). 000009 made attempts.decline_reason VARCHAR(16) and limited it to
-- 'memory' and 'probe_unknown'; 'container_unavailable' is 21 bytes. Widen the column to 32 and add
-- the value to the CHECK; every other clause of chk_attempts_decline_reason is unchanged.
-- Rollback is code-only: older coordinators never write the new value.
ALTER TABLE attempts ALTER COLUMN decline_reason TYPE VARCHAR(32);

ALTER TABLE attempts DROP CONSTRAINT chk_attempts_decline_reason;
ALTER TABLE attempts ADD CONSTRAINT chk_attempts_decline_reason CHECK (
    (decline_reason IS NULL OR decline_reason IN ('memory', 'probe_unknown', 'container_unavailable'))
    AND ((decline_reason IS NOT NULL) = (state = 'DECLINED'))
    AND (decline_reason IS DISTINCT FROM 'memory' OR node_id IS NOT NULL)
) NOT VALID;
ALTER TABLE attempts VALIDATE CONSTRAINT chk_attempts_decline_reason;
