-- Revokes every credential in a MiniCloud database, for docs/runbooks/coordinator-compromised.md step 6
-- (ADR-0028 Section 20.4). Run it with the coordinator stopped, on the restored database:
--   docker exec -i minicloud-postgres sh -c 'psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d minicloud' < scripts/revoke-all-credentials.sql
-- One transaction: it revokes everything or nothing. It deletes no row, does not touch the job history,
-- and a second run changes nothing. Each change gets the audit event the API would have written.
--
-- Written for schema version 17 and refuses any other. When a migration is added, check whether it adds
-- a credential, then raise the version here (TestRevokeAllSQL_MatchesSchema fails until you do).
BEGIN;
SET LOCAL lock_timeout = '10s';

DO $$
DECLARE v integer;
BEGIN
    IF to_regclass('schema_migrations') IS NULL THEN
        RAISE EXCEPTION 'REFUSED: this is not a MiniCloud database (no schema_migrations table); nothing was changed';
    END IF;
    SELECT max(version) INTO v FROM schema_migrations;
    IF v IS DISTINCT FROM 17 THEN
        RAISE EXCEPTION 'REFUSED: the database is at schema version %, this file is for version 17; nothing was changed', coalesce(v, 0)
            USING HINT = 'Run ./bin/migrate from the same checkout as this file, then run this file again.';
    END IF;
END $$;

-- Waits for every open transaction that has read or written one of these tables, then blocks new ones.
-- ACCESS EXCLUSIVE, because a weaker lock does not wait for a plain SELECT: a renewal that had already
-- checked its old certificate could add a valid new one after this file. It cannot stop a request that
-- was authenticated before this file and first uses these tables after it (a new client or enrollment
-- token), so the coordinator must be stopped. On a deadlock or lock timeout nothing is changed.
LOCK TABLE api_clients, api_tokens, enrollment_tokens, node_credentials IN ACCESS EXCLUSIVE MODE;
-- auditInsertLockID (internal/storage/postgres/audit.go): audit ids become visible in order.
SELECT pg_advisory_xact_lock(x'4d434175646974'::bigint) AS audit_lock;

WITH clients AS (
    UPDATE api_clients SET disabled_at = now() WHERE disabled_at IS NULL RETURNING id
), tokens AS (
    UPDATE api_tokens SET revoked_at = now() WHERE revoked_at IS NULL RETURNING id, client_id
), enroll AS (
    UPDATE enrollment_tokens SET revoked_at = now() WHERE revoked_at IS NULL RETURNING id
), creds AS (
    UPDATE node_credentials SET revoked_at = now() WHERE revoked_at IS NULL RETURNING node_id, state, not_after
), events (event, target, details) AS (
    SELECT 'client.disabled', id, '{}'::jsonb FROM clients
    UNION ALL SELECT 'token.revoked', id, jsonb_build_object('client_id', client_id) FROM tokens
    UNION ALL SELECT 'enroll_token.revoked', id, '{}' FROM enroll
    UNION ALL SELECT 'node.revoked', node_id, jsonb_build_object('credentials_revoked', count(*), 'was_pending',
        coalesce(bool_and(state = 'pending') FILTER (WHERE not_after > now()), false)) FROM creds GROUP BY node_id
)
INSERT INTO audit_events (actor_kind, actor_id, event, target, details)
SELECT 'cli', 'scripts/revoke-all-credentials.sql', event, target, details FROM events ORDER BY event, target;

-- now() is the start of this transaction, so it marks exactly the rows changed above.
SELECT 'api_clients' AS credential, count(*) AS total, count(*) FILTER (WHERE disabled_at = now()) AS revoked_now,
       count(*) FILTER (WHERE disabled_at IS NULL) AS still_valid FROM api_clients
UNION ALL
SELECT 'api_tokens', count(*), count(*) FILTER (WHERE revoked_at = now()), count(*) FILTER (WHERE revoked_at IS NULL) FROM api_tokens
UNION ALL
SELECT 'enrollment_tokens', count(*), count(*) FILTER (WHERE revoked_at = now()), count(*) FILTER (WHERE revoked_at IS NULL) FROM enrollment_tokens
UNION ALL
SELECT 'node_credentials', count(*), count(*) FILTER (WHERE revoked_at = now()), count(*) FILTER (WHERE revoked_at IS NULL) FROM node_credentials;
COMMIT;
