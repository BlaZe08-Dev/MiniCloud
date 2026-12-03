# MiniCloud NEXT Release Notes (DRAFT, not released)

> **Status:** DRAFT, not released. Target version (proposed `v1.3.0`; see recommendation) and release date are decided by the repository owner.

Written for a `v1.2.0` user. No database migration is required since schema `000008`. The runtime changes in this release are three security fixes in the `/v1` HTTP API made under narrow owner-approved exceptions to the additive-only compatibility policy ([ADR 0004](../adr/0004-version-boundaries-and-compatibility.md)), plus quality-gate tooling improvements.

## Highlights
- **No lease material in attempt listings (C1, OD-28, SEC-069 hash part):** `GET /v1/jobs/{job_id}/attempts` no longer returns `lease_token_hash`, using an explicit `AttemptResponse` allowlist. Raw `lease_token` values are likewise never returned in attempt responses.
- **Strict `/v1` JSON request-body decoding (C3, OD-27, SEC-038, SEC-039):** all seven `/v1` JSON decode paths now share one strict decoder (`encoding/json/v2` with `DefaultOptionsV1()` and `AllowDuplicateNames(false)`), rejecting trailing data, duplicate member names at any depth, and bodies padded past 1 MiB with `400 MALFORMED_JSON`.
- **Valid UTF-8 required on job submission (C3b, SEC-071):** `POST /v1/jobs` now rejects invalid UTF-8 anywhere in the request body (including inside `payload`) with `400 MALFORMED_JSON` and stores no job, preventing invalid-JSON responses from `GET /v1/jobs/{job_id}`.
- **Quality-gate improvements (GATE-1, GATE-2):** `make test-db` shares `make test-security`'s own-database guard (`tests/require-own-db.sh`) and runs all non-outage DB tests (`tests/db-integration-tests.list`); `make gate` enforces DB test coverage (`scripts/check-db-coverage.sh`) so every skipped DB test runs in exactly one target.

## Behaviour changes visible to v1.2.0 users

Each change below is recorded under `## [Unreleased]` in [CHANGELOG.md](../../CHANGELOG.md).

1. **Trailing data after a JSON request body -> `400 MALFORMED_JSON`** (CHANGELOG `[Unreleased]` -> `Changed`, C3 / OD-27):
   - Previously, the Go JSON decoder stopped after the first JSON value and ignored trailing data. Now all seven `/v1` decode paths (`POST /v1/jobs`, `POST /v1/workers/register`, `POST /v1/workers/{id}/heartbeat`, `POST /v1/jobs/{id}/attempts/{attempt_id}/result`, `POST /v1/jobs/{id}/attempts/{attempt_id}/renew`, `POST /v1/nodes/register`, `POST /v1/nodes/{id}/telemetry`) read to EOF and reject trailing values or tokens. Trailing whitespace within the 1 MiB limit remains valid.
   - Example (rejected with `400 MALFORMED_JSON`):
     ```json
     {"task_type":"echo","payload":{"message":"hi"}} {"extra":1}
     ```

2. **Duplicate member names at any depth -> `400 MALFORMED_JSON`** (CHANGELOG `[Unreleased]` -> `Changed`, C3 / OD-27):
   - Previously, the last duplicate key won. Now duplicate member names are rejected at every depth, including inside `payload`.
   - For documented fields and their nested objects (e.g. `hardware`), names that differ only in case also count as duplicates because `/v1` matches them case-insensitively. Inside the free-form `payload` (stored byte-for-byte), `"a"` and `"A"` are distinct names and remain accepted. Unknown fields are still ignored.
   - Examples (rejected with `400 MALFORMED_JSON`):
     ```json
     {"task_type":"echo","payload":{"a":1,"a":2}}
     ```
     ```json
     {"id":"worker-1","version":"v1","VERSION":"v2","total_slots":1,"supported_tasks":["echo"]}
     ```
   - Still accepted (`201 Created`):
     ```json
     {"task_type":"echo","payload":{"a":1,"A":2}}
     ```

3. **Valid JSON body padded past 1 MiB -> `400 MALFORMED_JSON`** (CHANGELOG `[Unreleased]` -> `Changed`, C3 / OD-27):
   - Previously, a valid JSON value followed by whitespace padding past the 1 MiB (`1048576` bytes) `http.MaxBytesReader` limit could be accepted because the decoder stopped before reading the padding. Now all seven decode paths read to EOF and reject any body whose total size exceeds 1 MiB.
   - Example (rejected with `400 MALFORMED_JSON`):
     ```text
     {"task_type":"echo","payload":{}}   ... (padded with spaces past 1048576 bytes)
     ```

4. **Invalid UTF-8 in `POST /v1/jobs` request bodies -> `400 MALFORMED_JSON`** (CHANGELOG `[Unreleased]` -> `Changed`, C3b / SEC-071):
   - Previously, invalid UTF-8 bytes inside `payload` were stored raw and echoed by `GET /v1/jobs/{job_id}`, producing invalid JSON. Now `POST /v1/jobs` rejects invalid UTF-8 anywhere in its body (`task_type`, member names, ignored unknown fields, or `payload`) with `400 MALFORMED_JSON` and stores no job. Valid non-ASCII UTF-8 (e.g. `{"m":["é","日本"]}`) is unchanged and stored byte-for-byte. The other six decode paths still replace invalid UTF-8 in decoded strings with U+FFFD.
   - Example (rejected with `400 MALFORMED_JSON`, raw `\xff` byte in payload):
     ```text
     {"task_type":"echo","payload":{"message":"bad\xffbyte"}}
     ```

5. **`GET /v1/jobs/{job_id}/attempts` no longer returns `lease_token_hash`** (CHANGELOG `[Unreleased]` -> `Changed`, C1 / OD-28 / SEC-069):
   - Previously, attempt objects serialized `domain.Attempt` directly, exposing `lease_token_hash`. Now `HandleListAttempts` uses `AttemptResponse` and omits `lease_token_hash` (and `lease_token`). Every attempt object has `id`, `job_id`, `attempt_no`, `worker_id`, `state`, `started_at`, `exit_code`, `output`, plus `lease_expires_at`, `finished_at`, `error`, and `error_class` when set (`omitempty`). First-party clients (`mc`, `mcbench`, `worker`) do not read `lease_token_hash`.

*Note on `v1.2.0` release notes correction (2026-12-03):* `v1.2.0-notes.md` was corrected to note that in the default local-only configuration, `GET /v1/workers` includes `"node_id": null` for workers that report no node (`node_id` is omitted only when the coordinator is not local-only). That behaviour is unchanged from `v1.2.0`.

## Upgrade steps
1. **No database migration required:** schema version remains `8` (`000008_node_telemetry_interval.sql`).
2. **Replace the binaries:** stop the `v1.2.0` `worker` and `coordinator` processes, replace `coordinator`, `worker`, `mc`, and `migrate` with the new binaries, and restart `coordinator` then `worker`.
3. **Check strict clients / payloads:** ensure any external client calling `/v1` sends single-value JSON with unique keys (within 1 MiB) and that `POST /v1/jobs` callers send valid UTF-8.

## Rollback to v1.2.0
Because there is no schema change since `v1.2.0`, rolling back is safe:
1. Stop the new `worker` and `coordinator` processes.
2. Start the `v1.2.0` `coordinator` and `worker` binaries against the same database.

**Protections lost on rollback to `v1.2.0`:**
- Request bodies with trailing JSON values, duplicate member names, or trailing whitespace past 1 MiB are accepted again (`SEC-038`, `SEC-039`).
- `POST /v1/jobs` accepts invalid UTF-8 inside `payload` again, which can store rows that cause `GET /v1/jobs/{job_id}` to emit invalid JSON (`SEC-071`).
- `GET /v1/jobs/{job_id}/attempts` returns `lease_token_hash` again (`SEC-069` hash part).

## Legacy data (jobs stored with invalid UTF-8 before C3b)
Jobs stored before C3b with invalid UTF-8 in `payload` are **not** rewritten or deleted; `GET /v1/jobs/{job_id}` continues to return their stored bytes.

To count any pre-existing `jobs` rows with non-UTF-8 `payload` bytes in PostgreSQL, run this read-only query (from `reports/claude/C3b.md`, verified safe by Gemini's C3b audit):
```sql
SET default_transaction_read_only = on;
SELECT count(*) AS invalid_utf8_jobs
FROM jobs
WHERE encode(payload, 'hex') !~ '^(?:[0-7][0-9a-f]|(?:c[2-9a-f]|d[0-9a-f])[89ab][0-9a-f]|e0[ab][0-9a-f][89ab][0-9a-f]|(?:e[1-9a-ce-f])(?:[89ab][0-9a-f]){2}|ed[89][0-9a-f][89ab][0-9a-f]|f0(?:9[0-9a-f]|[ab][0-9a-f])(?:[89ab][0-9a-f]){2}|f[1-3](?:[89ab][0-9a-f]){3}|f48[0-9a-f](?:[89ab][0-9a-f]){2})*$';
```

## Known limitations
- **Attempt output exposure (SEC-069 output part):** while `lease_token_hash` is removed from `GET /v1/jobs/{job_id}/attempts`, attempt `output` remains readable by any caller within `SEC-004` until authentication and authorization are added in `V3-2` (`C2`).
- **Node identity has no authentication (SEC-070):** anyone who can reach the node routes and knows a node ID can report for it; mitigated by local-only loopback binding until `V3-2`.
- **Node routes only in a local-only configuration:** with a non-loopback `MINICLOUD_HTTP_ADDR`, node routes are not served and node reporting is unavailable.
- **Telemetry is advisory (OD-09):** telemetry is never a capacity guarantee, and no scheduler uses it yet (`V2-3` is not in this release).
- **Single machine only:** one coordinator, workers on the same host; multi-machine operation is `V3`.
- **Unauthenticated endpoints (SEC-004):** unchanged from `v1.2.0`, mitigated by the `127.0.0.1` bind default.
