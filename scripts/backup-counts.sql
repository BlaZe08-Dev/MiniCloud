SELECT line FROM (
SELECT 'schema_version|' || max(version) FROM schema_migrations
UNION ALL SELECT 'jobs|' || count(*) FROM jobs
UNION ALL SELECT 'attempts|' || count(*) FROM attempts
UNION ALL SELECT 'results|' || count(*) FROM results
UNION ALL SELECT 'job_events|' || count(*) FROM job_events
UNION ALL SELECT 'api_clients|' || count(*) FROM api_clients
UNION ALL SELECT 'api_tokens|' || count(*) FROM api_tokens
UNION ALL SELECT 'nodes|' || count(*) FROM nodes
UNION ALL SELECT 'node_credentials|' || count(*) FROM node_credentials
UNION ALL SELECT 'audit_events|' || count(*) FROM audit_events
UNION ALL (SELECT 'jobs_state_' || state || '|' || count(*) FROM jobs GROUP BY state ORDER BY state)
) AS counts(line)
ORDER BY line COLLATE "C"
