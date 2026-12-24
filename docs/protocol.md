# MiniCloud Communication Protocol Specification

## 1. Overview
MiniCloud uses HTTP/1.1 with JSON payloads for both the public Client API and the internal Coordinator <-> Worker protocol. All communication is strictly pull-based for workers (see [ADR 0003](adr/0003-pull-based-worker-protocol.md)).

---

## 2. Global Protocol Rules & Limits

- **Content-Type:** `application/json` required for all request and response bodies.
- **Maximum Request Body Size:** 1 MiB (hard server limit via `http.MaxBytesReader`). The limit covers the whole body, including anything after the JSON value: a valid value padded past 1 MiB is rejected (C3, OD-27).
- **Request Body Rules (C3, OD-27, [ADR 0004](adr/0004-version-boundaries-and-compatibility.md) amendment 2026-12-02):** every `/v1` request body must be exactly one JSON value (whitespace after it is allowed; a second value or any other trailing data is not) whose objects have unique member names at every depth, including inside `payload` (for example `"payload":{"a":1,"a":2}` is rejected). Names that differ only in case count as duplicates for documented fields and their nested objects (such as `hardware` or `requirements`), because those names still match case-insensitively with Unicode simple folding via `json.DefaultOptionsV1()` (known v1 behaviour, `F-V2-3d2a-audit-1`: e.g. `{"o\u017f":"linux"}` is accepted as `os`); inside `payload`, which is free-form and stored byte for byte as sent, `{"a":1,"A":2}` is two different names and is accepted. Unknown fields are ignored at the top level (but rejected inside `requirements`). `POST /v1/jobs` rejects a body with invalid UTF-8 anywhere, including inside `payload` (C3b, ADR 0004 amendment 2026-12-03); valid non-ASCII text in `payload` is stored and returned byte for byte. On the other endpoints, invalid UTF-8 in a string is replaced with U+FFFD. A job stored before C3b with invalid UTF-8 in `payload` still returns those bytes. Any violation, like any other decode failure, answers 400 `MALFORMED_JSON` with the fixed message `malformed JSON request body`.
- **Maximum Task Payload Size:** 64 KiB.
- **Maximum Task Output Size:** 64 KiB (clamped via `ClampText`).
- **Maximum Attempt Error Text Size:** 10 KiB (10,240 bytes clamped via `ClampText`).
- **ClampText Semantics:** Task outputs and error strings are clamped defensively using `ClampText` (`internal/executor/truncate.go`). Any raw NUL (`\x00`) bytes and invalid UTF-8 byte sequences are replaced with `\uFFFD` (Unicode Replacement Character, 3 bytes in UTF-8). String length is measured after byte replacement; if it exceeds the limit (64 KiB for output, 10 KiB for error text), it is cut backward to the nearest valid UTF-8 rune boundary and suffixed with `\n[truncated]` such that the final total byte length does not exceed the limit.
- **Default Server Timeouts & Deadlines:**
  - Read Timeout: 5s
  - Write Timeout: 10s
  - Idle Timeout: 60s
  - Read Header Timeout: 2s (mitigating Slowloris delays)
  - Request Timeout (`RequestTimeout`): 8s context deadline enforced across all HTTP API requests (`requestDeadlineMiddleware` in `internal/api/handlers.go`). Requests that block on database queries or locks for >8s are aborted and return HTTP 503 `SERVICE_UNAVAILABLE` with `Retry-After: 1` and an opaque error body. Documented limit (F-4e-3 / SEC-033): After a half-open database partition heals, pgx connection recovery may take up to ~15s due to internal `asyncClose` cleanup.
  - Background Call Timeout (`BackgroundCallTimeout`): 8s context deadline per iteration on background sweeper ticks and worker reaper iterations (`internal/coordinator/service.go`), preventing hung database connections from blocking background maintenance indefinitely.
- **Work-Poll Database Cost:** A work poll dispatch costs approximately 20 client-to-database network round trips (flights) when claiming a job, an empty poll costs 4 round trips, and a job submission costs 5 round trips. On networks with latency >400ms per round trip, polling operations approach the 8s request deadline.
- **At-Least-Once Execution & Idempotency ([ADR 0015](adr/0015-retry-policy-and-failure-classification.md)):** MiniCloud provides at-least-once execution, never exactly-once execution for external side effects. A job can run more than once after a crash or lost lease; its effects outside MiniCloud must be safe to repeat, for example by using the job ID as an idempotency key.
- **Structured Error Format:** All non-2xx responses return a standardized JSON error envelope:
```json
{
  "error": {
    "code": "INVALID_STATE_TRANSITION",
    "message": "cannot transition job from SUCCEEDED to RUNNING",
    "details": null
  }
}
```

---

## 3. Client API Endpoints

### 3.1 `POST /v1/jobs` — Submit Job
Submits a computational job for asynchronous execution.

**Request:**
```json
{
  "task_type": "sha256_loop",
  "payload": {
    "iterations": 10000,
    "input": "minicloud-benchmark"
  },
  "max_attempts": 3,
  "timeout_seconds": 30
}
```

**Response (201 Created):** the same job view as `GET /v1/jobs/{job_id}` (Section 3.2), for a job that has just been queued.
```json
{
  "id": "job_01j7xyz...",
  "task_type": "sha256_loop",
  "payload": {"iterations": 10000, "input": "minicloud-benchmark"},
  "state": "QUEUED",
  "priority": 0,
  "max_attempts": 3,
  "timeout_seconds": 30,
  "created_at": "2026-10-19T22:00:00Z",
  "updated_at": "2026-10-19T22:00:00Z",
  "assigned_worker_id": null,
  "assignment_expires_at": null,
  "assignment_lapses": 0,
  "assignment_fallback_reason": null
}
```

The 201 body carries the four assignment fields of Section 3.2 at their unset values (ADR-0017 Section 5.1, note 5c-2.4): `assigned_worker_id` `null`, `assignment_expires_at` `null`, `assignment_lapses` `0`, `assignment_fallback_reason` `null`. It never carries the internal `assigned_at`.

**Errors:**
- `400 Bad Request`: `UNKNOWN_TASK_TYPE`, `PAYLOAD_TOO_LARGE`, `INVALID_TIMEOUT`, `MALFORMED_JSON`, `INVALID_REQUEST`.

**Placement `requirements` (V2-3d2a, [ADR-0023](adr/0023-resource-aware-placement.md), `[Decided]`):**
Submit accepts an optional `requirements` object (`memory_mb` integer in MiB, `1`..`2147483647`; `os` and `arch` strings matching `^[a-z0-9_]{1,32}$`; an empty `{}` is valid and stored as no requirements). `requirements` is decoded in two passes (`decodeRequirements`): pass 1 is tolerant of unknown members (wrong type, duplicate name or invalid UTF-8 gives `400 MALFORMED_JSON`), and pass 2 rejects unknown members (`400 INVALID_REQUEST`, `"requirements has an unknown member; known members are memory_mb, os and arch"`). `Requirements.Validate` gives `400 INVALID_REQUEST` for range, `os` and `arch`; `memory_mb` while the coordinator memory settings are unset is `400 INVALID_REQUEST` (nothing written). A worker with `checks_resources: true` and an attached `node_id` receives demand jobs and performs the final check (Section 8.2).

Example (201 with `unplaceable`, real output):
```json
POST /v1/jobs {"task_type":"echo","payload":{"message":"x"},"max_attempts":5,"requirements":{"memory_mb":100000}}
201 {"id":"job_1_c54f835cdd1d","task_type":"echo","payload":{"message":"x"},"state":"QUEUED","priority":0,"max_attempts":5,"timeout_seconds":60,"created_at":"2026-12-01T12:00:01Z","updated_at":"...","assigned_worker_id":null,"assignment_expires_at":null,"assignment_lapses":0,"assignment_fallback_reason":null,"requirements":{"memory_mb":100000},"unplaceable":{"reason":"memory","detail":"needs 100000 MiB; largest matching node offers 3072 MiB after its reserve","since":"2026-12-01T12:00:01Z","fails_at":"2026-12-01T13:00:01Z"}}
```
A holdable job's reply has `requirements` and no `unplaceable`; a job without requirements has neither member. Error examples:
```text
{"requirements":{"memroy_mb":5}}   400 {"error":{"code":"INVALID_REQUEST","message":"requirements has an unknown member; known members are memory_mb, os and arch"}}
{"requirements":{"memory_mb":"x"}} 400 {"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}}
{"requirements":{"memory_mb":0}}   400 INVALID_REQUEST (range, os, arch: Requirements.Validate)
memory_mb with memory settings unset 400 INVALID_REQUEST
```

---

### 3.2 `GET /v1/jobs/{job_id}` — Get Job Details
Fetches current state, timestamps, and latest attempt summary.

**Response (200 OK):**
```json
{
  "id": "job_01j7xyz...",
  "task_type": "sha256_loop",
  "state": "SUCCEEDED",
  "current_attempt_id": "att_01j7abc...",
  "max_attempts": 3,
  "created_at": "2026-10-19T22:00:00Z",
  "updated_at": "2026-10-19T22:00:05Z",
  "result": {
    "exit_code": 0,
    "output": "{\"hash\":\"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855\"}",
    "error": ""
  },
  "assigned_worker_id": null,
  "assignment_expires_at": null,
  "assignment_lapses": 0,
  "assignment_fallback_reason": "lapses"
}
```

**Assignment fields (ADR-0017 Section 5.1, additive).** The job view always carries these four keys, under either dispatch policy:

| Field | Type | Value |
|---|---|---|
| `assigned_worker_id` | string or `null` | The worker holding a live reservation of the job (`round_robin` only); `null` when no reservation is held. A registered worker ID, so at most 128 characters of `[A-Za-z0-9_-]`. |
| `assignment_expires_at` | RFC 3339 timestamp or `null` | End of the accept window of that reservation; `null` exactly when `assigned_worker_id` is `null`. |
| `assignment_lapses` | integer | Counted lapses since the last claim, `0` when none; reset to `0` by every claim. |
| `assignment_fallback_reason` | `"lapses"`, `"age"` or `null` | Set by a `round_robin_fallback` claim and never cleared afterwards (history); `null` until such a claim. |

The internal reservation time (`assigned_at`) is not part of the view.

**Placement fields (V2-3d2a, [ADR-0023](adr/0023-resource-aware-placement.md), `[Decided]`):** the job view (`JobResponse`) adds two optional (`omitempty`) members; a job without placement data serializes byte-identically to before.

| Field | Type | Value |
|---|---|---|
| `requirements` | object (omitted when unset) | `{memory_mb, os, arch}` (each `omitempty`). |
| `unplaceable` | object (omitted when unset) | `{reason, detail, since, fails_at}`. Shown only for `QUEUED`, `RETRYING` or `FAILED` when both unplaceable columns are set (`unplaceable_since` and `unplaceable_reason`). `fails_at` equals `since` plus the `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` in force now, and is omitted when the limit is `0` and on `FAILED` jobs. `unplaceable.detail` is served on the public job routes (bounded: at most 4 OS or arch values and 1 memory figure; no `node_id`). |

**Errors:**
- `404 Not Found`: `JOB_NOT_FOUND`.

---

### 3.3 `GET /v1/jobs/{job_id}/attempts` — List Job Attempts
Returns the complete attempt history for a job.

**Response (200 OK):**
```json
{
  "job_id": "job_01j7xyz...",
  "attempts": [
    {
      "id": "att_01j7abc...",
      "attempt_no": 1,
      "worker_id": "worker-1",
      "state": "COMPLETED",
      "started_at": "2026-10-19T22:00:01Z",
      "finished_at": "2026-10-19T22:00:04Z",
      "exit_code": 0,
      "error": ""
    }
  ]
}
```

Every attempt object has exactly these fields: `id`, `job_id`, `attempt_no`, `worker_id`, `state`, `started_at`, `exit_code`, `output`, plus `lease_expires_at`, `finished_at`, `error` and `error_class` when set (`omitempty`). Lease material is never returned: neither `lease_token_hash` nor `lease_token` appears in any attempt response (OD-28, ADR-0014 amendment). The raw lease token goes only to the claiming worker in the poll reply.

On failed, lost, or timed-out attempts, the attempt object also exposes `error_class` (`"PERMANENT"`, `"TRANSIENT"`, `"UNKNOWN"`, or `"LEASE_EXPIRED"`). For successful attempts (`exit_code == 0`), `error_class` is omitted (`omitempty`). A declined attempt has `"state":"DECLINED","exit_code":0,"output":"","error":"declined: memory"` (or `"declined: probe_unknown"`, `"declined: container_unavailable"`) and no `error_class` (`[Decided]`).

---

### 3.4 `POST /v1/jobs/{job_id}/cancel` — Cancel Job
Requests cancellation of a queued, retrying, or running job.

**Response (200 OK — Queued or Retrying Job Cancelled Immediately):**
```json
{
  "job_id": "job_01j7xyz...",
  "state": "CANCELLED",
  "message": "cancellation processed"
}
```

**Response (200 OK — Running Job Cancellation Requested):**
```json
{
  "job_id": "job_01j7xyz...",
  "state": "CANCEL_REQUESTED",
  "message": "cancellation processed"
}
```

**Response (200 OK — Duplicate Cancellation on Running Job):**
A duplicate cancel on a job in `CANCEL_REQUESTED` returns HTTP 200 with the exact same response body as the first cancellation request, without modifying job or attempt state:
```json
{
  "job_id": "job_01j7xyz...",
  "state": "CANCEL_REQUESTED",
  "message": "cancellation processed"
}
```

**Errors:**
- `400 Bad Request`: `INVALID_REQUEST` (invalid job ID format or length).
- `404 Not Found`: `JOB_NOT_FOUND`.
- `409 Conflict`: `JOB_ALREADY_TERMINAL` (job is already in a terminal state: `SUCCEEDED`, `FAILED`, or `CANCELLED`).
- `503 Service Unavailable`: `SERVICE_UNAVAILABLE` (database connection failure, lock timeout, or coordinator outage; includes `Retry-After: 1` header).

*Note on Cancel Status Codes (Unchanged from Today):* In Milestone 1–3 and continuing through Phase 4, the cancellation handler (`internal/api/handlers.go` func `HandleCancelJob`) unconditionally returns HTTP 200 `OK` with `{"job_id": "...", "state": "...", "message": "cancellation processed"}` for all valid jobs (`QUEUED`, `RETRYING`, `RUNNING`, or duplicate cancels on `CANCEL_REQUESTED`). Cancel status codes are completely unchanged from today: every successful cancel returns HTTP 200 `OK`. There is no HTTP 202 `Accepted`, no ADR-0004 compatibility exception, and no `duplicate` response field.

---

### 3.5 `GET /v1/workers` — List Workers
Returns all registered workers with health status and available capacity.

**Response (200 OK):**
```json
{
  "workers": [
    {
      "id": "worker-1",
      "version": "v0.1.0",
      "status": "HEALTHY",
      "total_slots": 4,
      "available_slots": 3,
      "supported_tasks": ["echo", "sleep", "sha256_loop"],
      "last_heartbeat_at": "2026-10-19T22:00:10Z",
      "registered_at": "2026-10-19T21:55:00Z",
      "executes_concurrently": true,
      "checks_resources": false,
      "node_id": null
    }
  ]
}
```
(`checks_resources` is always present in both local-only and non-local-only shapes (`[Decided]`); `node_id` is included as a string or `null` when the coordinator is local-only, and omitted otherwise.)

---

### 3.6 `GET /healthz` & `GET /readyz` — Health Probes
- `GET /healthz`: Process liveness (returns `{"status":"ok"}`).
- `GET /readyz`: Coordinator readiness (returns `{"status":"ready"}`).

### 3.7 `GET /metrics` — Prometheus Metrics (V3-5c, [ADR-0028](adr/0028-operations-backup-metrics.md) Section 5)
- Prometheus text exposition format `0.0.4` (`Content-Type: text/plain; version=0.0.4; charset=utf-8`, `Cache-Control: no-store`), on the coordinator's existing listener; no new port.
- **Access:** `MINICLOUD_AUTH_MODE=off`: open, like every route (the coordinator is loopback-only, OD-40 A). `on`: a bearer token with `metrics:read` or `admin`; no credential `401 UNAUTHENTICATED`, any other scope or a node certificate `403 FORBIDDEN`. `metrics:read` reaches no other route.
- **Series** (ADR-0028 Section 5.2): `minicloud_build_info`, `minicloud_http_requests_total{route,code}`, `minicloud_http_request_duration_seconds{route}`, `minicloud_auth_failures_total{kind,reason}`, `minicloud_rate_limited_total{limit}` (`submit_rate`, `client_open_jobs`, `global_open_jobs`), `minicloud_address_limited_total{reason}` and `minicloud_limit_table_evictions_total{kind}` (`conns`, `banned`, `cap` (`MINICLOUD_MAX_CONNS` is full); `idle`, `expired_ban`, `active_ban`; ADR-0028 Section 18.4), `minicloud_jobs{state}`, `minicloud_workers{status}`, `minicloud_job_submissions_total{task_type}`, `minicloud_attempts_finished_total{outcome}` (attempts of cancelled jobs are not counted; see `minicloud_jobs{state="CANCELLED"}`), `minicloud_leases_expired_total`, `minicloud_assignment_pass_duration_seconds`, `minicloud_db_pool_conns{state}`, `minicloud_db_pool_acquires_total{result}`, `minicloud_db_pool_acquire_seconds_total`, `minicloud_db_pool_empty_acquire_wait_seconds_total`, `minicloud_db_query_duration_seconds{op}`, `minicloud_db_ping_duration_seconds`, `go_goroutines`, `go_memstats_heap_alloc_bytes`, `process_start_time_seconds`. The `minicloud_db_*` pool and query series exist only with the PostgreSQL driver.
- **Labels are closed sets:** `route` is the registered pattern (for example `GET /v1/jobs/{id}`), never the raw path; anything unknown is `other`. No label carries a job, attempt, worker, node, client or token ID, an address, a payload, an output or an error message.
- `minicloud_jobs`, `minicloud_workers` and `minicloud_db_ping_duration_seconds` are read from the database at most every 15 s and served from memory in between; a scrape never waits for another scrape's refresh.

### 3.8 `GET /v1/jobs?limit=&state=&after=&all=` — List Jobs (V4-S1)
Lists the caller's own jobs, newest first. Read-only; additive.

**Whose jobs:**
- With `MINICLOUD_AUTH_MODE=on` it needs `jobs:read`, and own means submitted by the client of the token. An `admin` token also gets only its own jobs.
- With `off` there are no clients, and own means submitted without a client. Jobs that clients submitted earlier, while the mode was `on`, are not shown.
- `all=true` lists every job and needs `jobs:read_all` or `admin`; everyone else, and everyone with `off`, gets `403 FORBIDDEN`. `false` is the default.
- Without `all=true` nothing in the response tells that other jobs exist: there is no total, and a cursor made from another client's job ID gives the same answer as one made up.

**Query:**
- `limit`: 1 to 200, default 50.
- `state`: one job state, in capitals, such as `QUEUED` or `SUCCEEDED`.
- `after`: the `next_cursor` of the page before. Order is `created_at` descending, then `id` descending, so jobs with the same time keep one order and no job is repeated or left out between pages. A job submitted while you page is newer than the cursor and does not appear.

**Response (200 OK):** no payload and no result; read those with `GET /v1/jobs/{job_id}`.
```json
{
  "jobs": [
    {"id": "job_4_cc36fcb7c9f5", "task_type": "echo", "state": "SUCCEEDED", "created_at": "2026-12-24T09:06:45Z", "updated_at": "2026-12-24T09:06:46Z"}
  ],
  "next_cursor": null
}
```
`next_cursor` is a string when the page is full (the next page may then be empty) and `null` otherwise. Treat it as opaque.

**Errors:** `400 INVALID_REQUEST` (a value outside the rules above), `401 UNAUTHENTICATED`, `403 FORBIDDEN`, `503 SERVICE_UNAVAILABLE`. A coordinator before V4-S1 answers `405`.

**Cost:** an owner's list uses the indexes of migration `000018` ([schema.md](schema.md) Section 17). With `off`, or with `all=true`, a `state` that few jobs have reads the whole table (about 60 ms with 1,000,000 jobs). So does, in the worst case, the list of a client that owns a large share of all jobs but none of the recent ones (131 ms). Measured in `reports/claude/V4-S1-commands.md`.

---

## 4. Coordinator <-> Worker Protocol

### 4.1 `POST /v1/workers/register` — Worker Registration
Invoked when a worker starts up.

**Request:**
```json
{
  "id": "worker-1",
  "version": "v0.1.0",
  "total_slots": 4,
  "supported_tasks": ["echo", "sleep", "sha256_loop"],
  "executes_concurrently": true
}
```

`executes_concurrently` (optional boolean, additive since V2-0b, [ADR-0020](adr/0020-round-robin-real-slots.md) Section 2.6): `true` means the worker executes up to `total_slots` attempts at once, so the `round_robin` pass may reserve it up to `total_slots` jobs (at most 8 live reservations). Absent or `false` means one assignable slot, which is what the v1.0.0 and V2-0 workers, which do not send it, get. A non-boolean value is rejected with 400 `MALFORMED_JSON`. Each registration rewrites the stored value. `GET /v1/workers` shows it.

`checks_resources` (optional boolean, additive since V2-3d2a, [ADR-0023](adr/0023-resource-aware-placement.md), `[Decided]`): absent, `null` and `false` are stored `false`; a non-boolean is rejected with `400 MALFORMED_JSON`; re-registering without it resets it to `false`. `GET /v1/workers` always includes it. A worker with `checks_resources: true` and no `node_id` never receives a demand job under either `fifo_pull` or `round_robin`. See Section 8.2 for how the worker computes `checks_resources` and handles the final check and decline delivery.

**Response (200 OK):**
```json
{
  "status": "REGISTERED",
  "heartbeat_interval_seconds": 2
}
```

---

### 4.2 `POST /v1/workers/{worker_id}/heartbeat` — Heartbeat
Invoked periodically by the worker (default: every 2 seconds).

**Request:**
```json
{
  "available_slots": 3
}
```
*Note on Available Slots (Informational):* The `available_slots` field in the heartbeat request is accepted for `/v1` protocol compatibility (any integer value accepted without validation) but ignored by both in-memory and PostgreSQL coordinator backends; capacity is dynamically derived from active `RUNNING` attempts to guarantee zero counter drift (ADR-0011, SEC-055, Informational).

**Response (200 OK):**
```json
{
  "status": "ACK"
}
```
*Note:* Heartbeats are strictly dedicated to worker node liveness and do not carry task cancellation arrays (ADR-0016).

**Response while drained (200 OK, V3-3b, [ADR-0026](adr/0026-node-agent-evolution.md) Section 5.2):** `{"draining":true,"status":"ACK"}`. The `draining` key is present only while an admin has drained the worker (Section 9.2); for every other worker the body is byte-identical to the one above. A heartbeat keeps `DRAINING` (it restores `HEALTHY` only from `UNHEALTHY`). A client that does not know the key ignores it.

---

### 4.3 `POST /v1/workers/{worker_id}/poll` — Claim / Poll Work
Worker polls for an eligible task assignment.

**Response (200 OK — Work Available):**
```json
{
  "assignment": {
    "job_id": "job_01j7xyz...",
    "attempt_id": "att_01j7abc...",
    "attempt_no": 1,
    "lease_token": "lease_sec_991823...",
    "task_type": "sha256_loop",
    "payload": {
      "iterations": 10000,
      "input": "minicloud-benchmark"
    },
    "timeout_seconds": 30
  }
}
```

**Response (204 No Content):**
No queued work available for this worker (`NO_QUEUED_JOBS`). A `DRAINING` worker (drained by an admin, Section 9.2) always gets 204, whether or not work is queued: it gets no new attempt until it is undrained (V3-3b, ADR-0026 Section 5.2).

**Response (503 Service Unavailable — Worker Unhealthy):**
```json
{
  "error": {
    "code": "WORKER_UNHEALTHY",
    "message": "worker is marked UNHEALTHY; heartbeats required before polling",
    "details": null
  }
}
```
*Note (Phase 2 correction):* A poll from an `UNHEALTHY` worker does **not** count as liveness telemetry and returns HTTP 503 `WORKER_UNHEALTHY` until a heartbeat restores `HEALTHY` status. Worker clients handle `WORKER_UNHEALTHY` explicitly by continuing their heartbeat and polling loops without terminating.

---

### 4.4 `POST /v1/jobs/{job_id}/attempts/{attempt_id}/result` — Report Outcome
Worker reports task completion or failure.

**Request (Success):**
```json
{
  "lease_token": "lease_sec_991823...",
  "worker_id": "worker-1",
  "exit_code": 0,
  "output": "{\"hash\":\"e3b0c442...\"}",
  "error": ""
}
```

**Request (Failure with Error Classification):**
```json
{
  "lease_token": "lease_sec_991823...",
  "worker_id": "worker-1",
  "exit_code": 1,
  "output": "",
  "error": "syntax error in input payload",
  "error_classification": "PERMANENT"
}
```
*Note:* `error_classification` is only supplied when `exit_code != 0` or an execution fault occurred; success is `AttemptCompleted` and does not carry an error classification (ADR-0015).

**Response (200 OK — Accepted):**
```json
{
  "status": "COMMITTED",
  "job_state": "SUCCEEDED"
}
```
*Note:* A worker marked `UNHEALTHY` during execution still has its result accepted if `attempt_id`, `lease_token`, and `worker_id` match.

**Response (403 Forbidden — Worker Mismatch):**
```json
{
  "error": {
    "code": "WORKER_MISMATCH",
    "message": "worker mismatch: reporting worker is not assigned to attempt",
    "details": null
  }
}
```
*Note:* Permanent error. Worker clients treat 403 as non-retryable and abort immediately.

**Response (409 Conflict — Stale Attempt Rejected):**
```json
{
  "error": {
    "code": "STALE_ATTEMPT_REJECTED",
    "message": "attempt att_01j7abc is no longer active for job job_01j7xyz",
    "details": null
  }
}
```
*Note:* Permanent error. When an attempt lease has expired and been reaped to `LOST`, late results are strictly rejected and never committed to `results`. Worker clients treat 409 as non-retryable and must not loop.

**Response (400 Bad Request — Validation Rejection & Worker Fallback):**
When the coordinator rejects a result report with HTTP 400 and error code `INVALID_REQUEST` or `OUTPUT_TOO_LARGE`:
- The worker sends exactly **one fallback failure report** for the same attempt and lease: exit code 1, empty output, error class `PERMANENT`, and error summary `result rejected by coordinator: HTTP 400 <code>`.
- The worker's renewal goroutine continues renewing the lease until fallback delivery completes.
- If accepted, the job transitions to `FAILED` immediately on attempt 1, recording a single result row and preventing a poison loop of repeated lease expiries.
- If the fallback report itself receives an HTTP 400 or other terminal rejection, the worker halts delivery and exits with status 1.
- *Exclusion of `MALFORMED_JSON`*: When the coordinator answers 400 `MALFORMED_JSON`, no fallback report is sent. Because the worker always marshals valid JSON via `json.Marshal`, a malformed JSON response indicates transport-level corruption. The worker drops the result, the lease expires and is reaped to `LOST`, and the task re-runs safely (at-least-once).

**Response (409 Conflict — Ambiguous Commit Replay / Job Already Terminal):**
When a worker retries a commit whose original request succeeded in the database but whose response was dropped or delayed across a network partition, the coordinator returns HTTP 409 `JOB_ALREADY_TERMINAL`. The single stored result from the initial commit stands, no duplicate result rows or attempt records are created, and the retry is safe and idempotent (SEC-031, Informational).

---

## 5. Compatibility Policy

### 5.1 Additive-Only Evolution within `/v1`
All changes to the MiniCloud HTTP API and Worker Protocol within the `/v1` namespace must be strictly backwards-compatible:
1. **Request Schemas:** New fields added to requests must be optional. Omitting a newly introduced field must preserve existing behavior.
2. **Response Schemas:** New fields may be added to responses. Clients and workers must ignore unrecognized fields.
3. **No Field Removal:** Existing request/response fields cannot be renamed, removed, or have their types/semantics altered.
4. **Status Codes:** Existing endpoint status code semantics cannot be changed without an API major version bump.

### 5.2 Deprecation Process
If an endpoint or parameter is planned for removal or replacement:
1. An ADR must document the deprecation rationale, migration path, and timeline.
2. The endpoint or parameter will be marked deprecated in `docs/protocol.md` and `CHANGELOG.md`.
3. The coordinator will log deprecation warnings when deprecated features are accessed.
4. Deprecated functionality will remain fully operational until the next major API version (`/v2`).

### 5.3 Breaking Changes & Version Migration
Any change that cannot be expressed additively requires:
1. An approved Architecture Decision Record (ADR).
2. A new URL namespace prefix (`/v2/...`).
3. Parallel coexistence during a migration window where the coordinator serves both `/v1` and `/v2` endpoints.

---

## 6. Phase 4 Protocol Extensions & Compatibility Matrix

*Status: Accepted by Owner (2026-10-26, ADR-0014, ADR-0015, ADR-0016)*

### 6.1 `POST /v1/jobs/{job_id}/attempts/{attempt_id}/renew` — Attempt Lease Renewal
Invoked periodically by the executing worker (default: every 10 seconds) to extend its lease. This is the **sole downstream delivery channel** for cooperative cancellation requests.

**Request:**
```json
{
  "worker_id": "worker-1",
  "lease_token": "lease_sec_991823..."
}
```

**Response (200 OK — Renewed):**
```json
{
  "status": "RENEWED",
  "lease_expires_at": "2026-10-26T20:30:00Z",
  "cancel_requested": false
}
```

**Response (200 OK — Cancellation Requested, Lease Not Extended):**
```json
{
  "status": "RENEWED",
  "lease_expires_at": "2026-10-26T20:30:00Z",
  "cancel_requested": true
}
```
*Note on Cancellation Delivery:* When `cancel_requested` is true, the renewal response returns the current expiry without extending `lease_expires_at`. The worker cancels the task execution context cooperatively via `context.Context`, ceases further renewals, and reports its result outcome. If an uncooperative task ignores context cancellation, the lease expires within at most one lease duration (30 seconds default) from the last renewal, and the coordinator sweeper reaps the attempt, moving the job to `CANCELLED` (never `RETRYING`). Worst-case delivery latency is bounded by exactly **one renewal interval (10 seconds default)**. (Accepted by owner).

**Response (403 Forbidden — Worker Mismatch):**
```json
{
  "error": {
    "code": "WORKER_MISMATCH",
    "message": "worker mismatch: reporting worker is not assigned to attempt",
    "details": null
  }
}
```

**Response (409 Conflict — Stale Attempt / Lease Expired):**
```json
{
  "error": {
    "code": "LEASE_EXPIRED",
    "message": "attempt lease expired and was marked lost by sweeper",
    "details": null
  }
}
```
*Note on Symmetric Accept-Until-Swept Rule:* While `attempts.state == 'RUNNING'`, renewals (`POST /renew`) and commits (`POST /result`) are accepted even if `lease_expires_at` has elapsed on database time (for example during sweeper grace periods or ticker intervals). Renewal extends the lease from current database time (`clock_timestamp() + lease_duration`), except on a `CANCEL_REQUESTED` job, where the renewal returns the current expiry unchanged without extending the lease. HTTP 409 Conflict (`LEASE_EXPIRED` / `STALE_ATTEMPT_REJECTED` / `JOB_ALREADY_TERMINAL`) is returned only once the attempt has already been swept to `LOST` by the coordinator lease sweeper or the job has reached a terminal state.
The sweeper opens an outage grace window of MINICLOUD_OUTAGE_GRACE_WINDOW (30 s) at the first successful tick after either (a) any failed sweeper tick, or (b) a database-time gap over 3x the sweep interval between consecutive successful ticks. A lock timeout or SKIP LOCKED skip on a single candidate is not a failed tick. After a window ends, a cooldown of the same length (30 s) begins, during which no new window opens and reaping proceeds, so suppression of reaping never exceeds one window length. The only authoritative grace check is the one inside the sweeper transaction lock.

*Worker Renewal Response Handling:*
- **200 OK (`cancel_requested: true`)**: The worker initiates cooperative task cancellation via `context.Context`, stops renewing the lease, and reports the finished outcome via `POST /result`.
- **403 Forbidden (`WORKER_MISMATCH`) or 409 Conflict (`JOB_ALREADY_TERMINAL`, `LEASE_EXPIRED`, `STALE_ATTEMPT_REJECTED`)**: Terminal rejection. The worker immediately halts task execution, aborts context, frees its execution slot, and **does not report a result** to the coordinator.
- **404 Not Found**: The worker inspects the response body error code:
  - *Recognized code* (`JOB_NOT_FOUND`, `ATTEMPT_NOT_FOUND`, `WORKER_NOT_FOUND`): Terminal rejection. The worker halts execution, aborts context, and does not report a result.
  - *Unrecognized code or missing envelope* (e.g. HTTP 404 from older coordinator lacking the renew route): Treated as endpoint missing. The worker logs a warning once, disables further renewals for that attempt, keeps running the task to completion, and reports the result normally via `POST /result`.
- **400 Bad Request (`INVALID_REQUEST`, `WORKER_TASK_UNSUPPORTED`)**: The worker logs an error, disables further renewals for that attempt, keeps running the task to completion, and reports the result normally.
- **5xx / Transport / Connection Error**: Transient failure. The worker logs the error, continues task execution, and retries lease renewal on the next interval until the lease expires.

---

### 6.2 Additive Changes to Existing Endpoints

#### `POST /v1/workers/{worker_id}/heartbeat` Response
The heartbeat response remains dedicated strictly to node liveness (`{"status": "ACK"}`). Cancellation requests are not delivered via heartbeats (ADR-0016). Since V3-3b a drained worker's response also carries `"draining": true` (Section 4.2).

#### `POST /v1/workers/{worker_id}/poll` Assignment Expansion
The assignment payload expands additively with lease metadata:
```json
{
  "assignment": {
    "job_id": "job_01j7xyz...",
    "attempt_id": "att_01j7abc...",
    "attempt_no": 1,
    "lease_token": "lease_sec_991823...",
    "lease_expires_at": "2026-10-26T20:30:00Z",
    "lease_duration_seconds": 30,
    "task_type": "sha256_loop",
    "payload": {
      "iterations": 10000,
      "input": "minicloud-benchmark"
    },
    "timeout_seconds": 30
  }
}
```

*Dispatch policy fields (ADR-0017 Section 5.1, additive)*:
Every 200 poll response carries `assignment.policy`, the path that claimed the job: `"fifo_pull"` under the `fifo_pull` policy; `"round_robin"` for a claim of the worker's own reservation; `"round_robin_fallback"` for a claim by a fallback arm. `assignment.fallback_reason` is present only on a `round_robin_fallback` claim, with the value `"lapses"` (the job reached `MINICLOUD_ASSIGNMENT_MAX_LAPSES`) or `"age"` (the age arm of ADR-0017 Section 3.2); on any other claim the key is absent. Both values are fixed strings chosen by the coordinator (at most 20 bytes), never client input. Under `round_robin`, a 204 means no job reserved to this worker and no fallback job; the wire form is unchanged.
```json
{
  "assignment": {
    "job_id": "job_01j7xyz...",
    "policy": "round_robin_fallback",
    "fallback_reason": "lapses"
  }
}
```
(Other assignment keys as above, omitted here.)

*Placement fields (V2-3d2a, [ADR-0023](adr/0023-resource-aware-placement.md), `[Decided]`)*:
For a job with `memory_mb`, the assignment adds `requirements` (`{memory_mb, os, arch}`) and `resource_check` (`{memory_reserve_mb, telemetry_interval_ms}`):
```json
...,"policy":"fifo_pull","requirements":{"memory_mb":512,"os":"linux"},"resource_check":{"memory_reserve_mb":1024,"telemetry_interval_ms":10000}
```
A job with only `os` or `arch`, or no requirements, omits both members (byte-identical to before).

*Worker Execution Timeout Clamping (SEC-012)*:
The worker clamps the coordinator-supplied `timeout_seconds` to `[1, 86400]` seconds (`MaxExecutionTimeoutSeconds = coordinator.MaxTimeoutSeconds`). If `timeout_seconds` exceeds 86400 s or integer overflow bounds, it is clamped to 86400 s (24 hours). If `timeout_seconds` is less than 1, it is clamped to 1 s (tasks must have a bounded positive execution deadline). A warning is logged whenever clamping occurs. The worker bounds the poll response size and escapes path IDs.

#### `POST /v1/jobs/{job_id}/attempts/{attempt_id}/result` Request Expansion
The report result payload accepts an optional `error_classification` field when reporting a non-zero exit code or execution fault:
```json
{
  "lease_token": "lease_sec_991823...",
  "worker_id": "worker-1",
  "exit_code": 1,
  "output": "",
  "error": "syntax error in input payload",
  "error_classification": "PERMANENT"
}
```
*Allowed `error_classification` values:* `"PERMANENT"`, `"TRANSIENT"`, `"UNKNOWN"` (defaults to `"UNKNOWN"` if omitted on failure). Omitted on successful runs (exit code 0). Note that `"LEASE_EXPIRED"` is an internal failure class assigned exclusively by the coordinator sweeper upon lease expiration and is not accepted in worker result submissions (rejected with HTTP 400 `INVALID_REQUEST`).

---

### 6.3 Standardized Error Code Additions & HTTP 409 Conflict Evaluation Order
When processing attempt results (`POST /result`) and lease renewals (`POST /renew`), conflicting states and validation failures are evaluated in strict priority order:

| Priority | Condition | HTTP Status | Error Code | Diagnostic Event Written? | Worker Action |
|---|---|---|---|:---:|---|
| 0 | Pre-lock credential check (`ADR-0025` Section 6.6, `AM-1`, V3-2d): target job missing -> `404 JOB_NOT_FOUND`; unknown or foreign attempt ID -> `409 STALE_ATTEMPT_REJECTED`; lease token digest mismatch (constant-time) -> `409 STALE_ATTEMPT_REJECTED`; `worker_id` mismatch -> `403 WORKER_MISMATCH` | 404 / 409 / 403 | `JOB_NOT_FOUND` / `STALE_ATTEMPT_REJECTED` / `WORKER_MISMATCH` | No | Final: Worker halts execution, frees capacity slot, does not report result (nothing written; job row not locked) |
| 1 | Target Job is already in a terminal state (`SUCCEEDED`, `FAILED`, `CANCELLED`) | 409 Conflict | `JOB_ALREADY_TERMINAL` | Yes on commit (`DIAGNOSTIC_LATE_RESULT`); None on renew | Final: Worker halts execution, frees capacity slot, does not report result |
| 2 | Attempt state is `LOST` (swept by coordinator lease sweeper) | 409 Conflict | `LEASE_EXPIRED` | Yes on commit (`DIAGNOSTIC_LATE_RESULT`); None on renew | Final: Worker halts execution, frees capacity slot, does not report result |
| 3 | Attempt state is not `RUNNING`, attempt superseded, lease token mismatch, or unknown attempt ID (`domain.ErrStaleAttempt`) | 409 Conflict | `STALE_ATTEMPT_REJECTED` | No | Final: Worker halts execution, frees capacity slot, does not report result |
| 4 | Reporting worker ID does not match assigned worker | 403 Forbidden | `WORKER_MISMATCH` | No | Final: Worker halts execution, does not report result |
| 5 | Reporting worker does not exist | 404 Not Found | `WORKER_NOT_FOUND` | No | Final: Worker halts execution, does not report result |
| 6 | Target job does not exist | 404 Not Found | `JOB_NOT_FOUND` | No | Final: Worker halts execution, does not report result |
| — | Decline not allowed (`POST /decline` on a job without `memory_mb` demand, `memory` decline by an attempt with no `node_id`, or `container_unavailable` on a non-`container` attempt) | 409 Conflict | `DECLINE_NOT_ALLOWED` | No | Final: Worker does not decline zero-demand or non-matching jobs |

*Note on V3-2d Priority 0 (`ADR-0025` Section 6.6, AM-1)*: Since V3-2d (in both `off` and `on` modes), `CommitAttempt`, `RenewLease`, and `DeclineAttempt` verify the job exists, the attempt belongs to that job, the lease token matches (constant-time), and `worker_id` matches **before** locking the `jobs` row or evaluating Priorities 1–3. Consequently, a wrong token on a terminal job or `LOST` attempt, or an unknown/foreign attempt ID on a terminal job, now returns `409 STALE_ATTEMPT_REJECTED` with nothing written and no `DIAGNOSTIC_LATE_RESULT` (the sweeper closes any still-`RUNNING` attempt at lease expiry); a right token with a wrong `worker_id` on a terminal, `LOST`, superseded, or closed attempt returns `403 WORKER_MISMATCH` with nothing written. Valid requests and unknown job IDs preserve their exact prior answers.

*Note on Diagnostic Events and Renewal Rejections*: Renewal rejections (`POST /renew`) write no event to `job_events` under any circumstance (confirmed by code reading in `internal/storage/postgres/leases.go` func `RenewLease` and `internal/storage/inmemory.go` func `RenewLease`); diagnostic events (`DIAGNOSTIC_LATE_RESULT`) are written exclusively on result commits (`POST /result`). An unknown attempt ID on renew under a real job returns 409 `STALE_ATTEMPT_REJECTED` (Priority 3), not 404 `ATTEMPT_NOT_FOUND`, exactly as for commit (orchestrator decision; see `docs/phase4-plan.md` section "Orchestrator decisions recorded for Phase 4 implementation" and test `TestAPI_RenewLease_SuccessAndStaleRejection`). Row 6 (`JOB_NOT_FOUND`) applies only when the target job itself does not exist.

*Worker Action on Renewal Responses*:
- **403 Forbidden or 409 Conflict**: Any 403 or 409 response to a renewal means the lease is lost and the worker aborts: it halts execution immediately, cancels context, marks the attempt lost, frees its capacity slot, and suppresses result delivery.
- **404 Not Found**: Treated as lease lost only when the response body carries a recognised error code (`JOB_NOT_FOUND`, `ATTEMPT_NOT_FOUND`, `WORKER_NOT_FOUND`), causing the worker to abort and suppress the result. Otherwise (an unrecognised or empty 404 body, indicating an older coordinator lacking the `/renew` route), the worker logs a warning once, stops renewing, runs to completion, and delivers the outcome via `POST /result`.
- **400 Bad Request**: Stops renewals without aborting the task; the worker runs to completion and delivers the outcome via `POST /result`.
- **Transient Errors (5xx, Network)**: Retried with jittered backoff starting from 1 s and capped at the renewal interval (`renewLoop` in `internal/worker/client.go`) until context ends or the lease lapses.

*Terminal Job Result Rejection Behavior (D-R3-02)*: When a commit (including a retry of a commit that already succeeded) on an already-terminal job is rejected with 409 `JOB_ALREADY_TERMINAL`, the stored result from the initial commit is the single stored result; the retry is rejected; and the worker treats the 409 as final. The repository closes the attempt only if it is still `RUNNING` (and it is the job's current attempt); otherwise no attempt is modified (an attempt already `COMPLETED`, `FAILED`, `CANCELLED` or `LOST` is never overwritten). If the attempt was `RUNNING`, it sets attempt `state = 'CANCELLED'` if `jobs.state == 'CANCELLED'`, or `state = 'LOST'` otherwise, frees the worker capacity slot, and records a diagnostic event (`DIAGNOSTIC_LATE_RESULT`). (Known gap: replaying an identical commit as HTTP 200 is a possible future improvement, not Phase 4).

*Commit Outcomes on `CANCEL_REQUESTED` (D-R3-06, D-R4-03)*:
When committing a result on a job in `CANCEL_REQUESTED`:
- A success commit (exit code 0 and empty error) transitions attempt to `COMPLETED` and job to `SUCCEEDED`, recording `JOB_COMPLETED`, matching today's verified behavior in `internal/storage/inmemory.go` func `CommitAttempt` and `internal/storage/postgres/repository.go` func `CommitAttempt` (permitted by `internal/domain/transition.go` table `allowedTransitions`).
- A failed commit (non-zero exit code or error string) transitions attempt to `FAILED` and job to `CANCELLED`, recording `JOB_CANCELLED` (cancel intent wins, never `RETRYING` or `FAILED`).
- If the lease expires before commit, the sweeper reaps the attempt as `CANCELLED` and job as `CANCELLED`, recording `JOB_CANCELLED`.

The worker treats all 409 Conflict and 403 Forbidden codes as final terminal rejections. Legacy or redundant codes (`ATTEMPT_NOT_RUNNING`, `JOB_CANCELLED`) are deprecated and consolidated into `JOB_ALREADY_TERMINAL` (when job is terminal) or `STALE_ATTEMPT_REJECTED` (when attempt is not running).

---

### 6.4 Backwards Compatibility Matrix & Deployment Policy

#### Deployment Rule (Accepted by Owner)
Since V3-3 ([ADR-0026](adr/0026-node-agent-evolution.md) Section 5.4, owner OD-48 B), a `v1.4.0` worker is supported against the V3-3 coordinator when `MINICLOUD_AUTH_MODE=off`; when `MINICLOUD_AUTH_MODE=on` it is refused (401 `UNAUTHENTICATED`, no node certificate) with a sampled `warn` diagnostic log line (`"worker request without a node certificate (pre-V3-2 worker?)"`). Mixed-fleet coexistence (`v1.4.0` and V3-2 workers alongside V3-3 agents) is verified by `make test-mixed-fleet` (`scripts/test-mixed-fleet.sh`).

| Client / Worker Combination | Behavior & Compatibility Guarantee |
|---|---|
| **Old Worker (Phase 1–3) vs New Coordinator (Phase 4)** | **Unsupported for tasks longer than lease duration (30 s)**: Old workers do not call `/renew`. Tasks completing within the initial 30s lease commit successfully. Tasks running > 30s expire, are marked `LOST` by the sweeper, and receive HTTP 409 `LEASE_EXPIRED` or `STALE_ATTEMPT_REJECTED` on late commit. Furthermore, because `/renew` is the single cancellation delivery channel, old workers never receive cooperative cancellation requests; cancelled jobs resolve only through sweeper expiry or worker commit. Coordinator and workers must deploy together in V1. |
| **New Worker (Phase 4) vs Old Coordinator (Phase 1–3)** | **Graceful Degradation**: New worker attempts `POST /renew`. On an old coordinator lacking the endpoint, a 404 response without a recognized error envelope is returned. The new worker logs a single compatibility warning, disables periodic renewal for that attempt, and falls back to Phase 3 run-to-completion behavior, reporting the outcome via `POST /result`. New worker handles static `{"status": "ACK"}` heartbeat response without errors. |

---

## 7. Node Routes (V2-1c, ADR-0022)

Additive within `/v1`. The four node routes are **registered only when the coordinator is local-only** (Section 7.5). Otherwise they do not exist and the router's normal 404 for an unknown route applies. The body limit (1 MiB), the request body rules (section 1: single JSON value, unique member names, unknown JSON fields ignored; C3, OD-27), and the JSON error envelope are the same as everywhere in `/v1`. A node ID is a lowercase RFC 9562 version 4 UUID in canonical form, and it is validated before any repository call, in the body and in the path.

### 7.1 `POST /v1/nodes/register`

**Request:** `node_id`, `display_name` (0..64 bytes, valid UTF-8, no rune in the Unicode categories Cc, Cf, Zl or Zp: controls, bidi overrides, zero-width characters, U+FEFF, U+2028/U+2029; so an emoji sequence joined by U+200D is refused), `contract_version` (must be `1`), `agent_version` (0..64 bytes, no NUL) and `hardware` (`os`, `arch` and the optional `cpu_model`, `cpu_logical_cores`, `cpu_physical_cores`, `memory_total_bytes`, `disk_total_bytes`, `gpu_count`, `gpu_model`, `gpu_vram_total_bytes`). An absent or `null` measurement is unknown (stored NULL); `0` is a measured zero. Limits: `docs/security/field-limits.md` section 4.

**Response (200 OK):** `{"status":"REGISTERED","node_id":"...","hardware_version":3,"telemetry_interval_ms":10000}`. Idempotent per `node_id`. A new hardware version is created only when the hardware content hash changed; at most the newest 10 versions are kept. `telemetry_interval_ms` is the telemetry interval the coordinator assigns (`MINICLOUD_NODE_TELEMETRY_INTERVAL`, default 10 s, 1 s..5 min); it is stored for the node.

| Status | Code | When |
|---|---|---|
| 400 | `MALFORMED_JSON` | the body cannot be decoded, including a value of the wrong JSON type (a string where a number is expected, a fraction or an integer beyond 64 bits) |
| 400 | `INVALID_REQUEST` | a bad node ID, string or out-of-range value |
| 400 | `UNSUPPORTED_CONTRACT_VERSION` | `contract_version` is absent or not in the supported set |
| 429 | `RATE_LIMITED` | the hardware changed and the node already has `MINICLOUD_NODE_HARDWARE_MAX_CHANGES` (default 3) changed versions with `reported_at` inside the last `MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW` (default 60 min), on the repository clock. Version 1 never counts; an unchanged hash is never limited. `Retry-After` is whole seconds until enough changes have left the window, rounded up, at least 1. The body is opaque (no stored hardware) and nothing is written. |
| 429 | `NODE_LIMIT_REACHED` | the node does not exist and the node count is at or above `MINICLOUD_NODE_MAX_COUNT`. **No `Retry-After` header.** Existing nodes still register and update. |

The node ceiling is **soft**: the count check and the insert are not one transaction, so concurrent registrations of new IDs may overshoot it by at most the number of concurrent requests.

### 7.2 `POST /v1/nodes/{node_id}/telemetry`

**Request:** `contract_version` (1), `session_id` (UUID, required), `seq` (1..2^53-1, required), `sample_age_ms` (0..2^31-1, default 0) and the optional `cpu_load_1m_milli`, `memory_available_bytes`, `disk_free_bytes`. `sampled_at` is the repository (database) receive time minus `sample_age_ms`; no client clock is used. A `sample_age_ms` that would put `sampled_at` before the node's `created_at` is rejected with 400 `INVALID_REQUEST`. This is enforced by storage on the database clock (in memory, the injected clock), in the same transaction as the write and with the same time value that is stored, so a coordinator clock that lags or leads never causes a rejection. Order of outcomes: unknown node 404 `NODE_NOT_FOUND` first; then this rule (400); then the session and sequence rule (409 `TELEMETRY_OUT_OF_ORDER`). A rejected report writes nothing.

**Response (200 OK):** `{"status":"ACK","telemetry_interval_ms":10000}`, the current assigned interval, so a changed coordinator setting reaches a running node within one report. An accepted report stores `expires_at = received_at + 3 x` the interval stored for the node before this reply (the one the node was following), on the database clock; then the node's stored interval becomes the current setting. A rejected report changes neither.

| Status | Code | When |
|---|---|---|
| 400 | `MALFORMED_JSON`, `INVALID_REQUEST`, `UNSUPPORTED_CONTRACT_VERSION` | as in 7.1, plus a missing or invalid `session_id` or `seq` |
| 404 | `NODE_NOT_FOUND` | the node has not registered (first report or any `seq`; never 409 or 500) |
| 409 | `TELEMETRY_OUT_OF_ORDER` | same session and `seq` not greater than the stored one. Opaque body; the stored sample is not touched. |

### 7.3 `GET /v1/nodes?limit=&after=`

Summary only, ordered by `node_id` ascending. `limit` is 1..500 (default 100); `after` is a canonical node ID and only IDs greater than it are returned. Anything else is 400 `INVALID_REQUEST` (an empty `limit=` or `after=` included). Both defaults are placeholders, not measured.

**Response (200 OK):** `{"nodes":[{"node_id","display_name","os","arch","hardware_version","worker_count","telemetry_age_ms"}],"next_cursor":"<last node_id>"|null}`. `next_cursor` is the last `node_id` of the page when the page is full (more may follow; the next page can still be empty), otherwise `null`. `os`, `arch` and `hardware_version` are `null` for a node without hardware; `telemetry_age_ms` is `null` without telemetry. It is display only: the coordinator clock minus the stored `received_at`.

### 7.4 `GET /v1/nodes/{node_id}`

The full view: `node_id`, `display_name`, `created_at`, `last_seen_at`, `telemetry_interval_ms` (the interval last assigned to the node), `hardware` (`version`, `contract_version`, `agent_version`, `reported_at` and the hardware fields, or `null`), `telemetry` (`contract_version`, `received_at`, `sampled_at`, `expires_at`, `stale` and the three values, or `null`) and `worker_ids`. `stale` is true when the database clock is at or past `expires_at`, that is after 3 assigned intervals without an accepted report. Stale telemetry is unknown, not a sign that the node is unhealthy: it never changes a worker's status, a lease or a job. It carries neither `session_id` nor `seq`. Unknown values are JSON `null`, never `0`. This is the only response that carries the sensitive fields: `cpu_model`, `gpu_model`, the core and GPU counts, `memory_total_bytes`, `disk_total_bytes`, `gpu_vram_total_bytes`, `agent_version` and every telemetry value. 404 `NODE_NOT_FOUND` for an unknown node.

### 7.5 The local-only rule and its honest limits

At startup the coordinator decides once, from `MINICLOUD_HTTP_ADDR`, whether it is local-only: true if and only if the host part is a literal loopback IP address (`net.IP.IsLoopback`). An empty host, `0.0.0.0`, `[::]`, any other IP, any host name (`localhost` included) and an unparsable address are not local-only. The boolean is logged once, kept for the process lifetime, never recomputed per request and never read from a header. There is no override setting.

When not local-only: the four routes return 404; `GET /v1/workers` has no `node_id` key (the V1 shape); `POST /v1/workers/register` ignores `node_id` completely, whatever its JSON type, and stores NULL.

When local-only: `GET /v1/workers` shows `node_id` on every worker, a string or `null`. `POST /v1/workers/register` takes `node_id` absent or `null` as NULL; a string must be a valid node ID of a registered node, else 400 `INVALID_REQUEST`; any other JSON type is 400 `INVALID_REQUEST`.

This is a network restriction, not authentication. Anything that reaches the loopback address passes (every local process, a container with host networking, a port forward). A reverse proxy on the same machine defeats it, because the coordinator cannot see that the client is remote. The check reads the configured address, not the sockets actually opened. A UUID is not proof of identity, so a caller who can reach the routes can impersonate a node. Under `MINICLOUD_AUTH_MODE=on` (V3-2c, AM-3), node routes are served on any address to authenticated nodes with matching mTLS certificates; under `off`, non-loopback `MINICLOUD_HTTP_ADDR` is refused at startup (OD-40 A).

### 7.6 Worker node reporting (V2-1d)

Opt-in: with `MINICLOUD_NODE_REPORTING_ENABLED` not `true` the worker sends no node request and its `POST /v1/workers/register` body has no `node_id` key (a state directory setting alone is not consent). With it on, the worker resolves its state directory and node ID before any request (a failure stops the worker), registers its node once synchronously, then registers itself, carrying `node_id` only while attached. Every later node call runs in a background goroutine; the job loop and heartbeat never wait for it. `display_name` is always `""`.

`POST /v1/nodes/register` outcomes: 200 attached. 429 `RATE_LIMITED` attached, and the registration is sent again after `Retry-After` (whole seconds; absent, invalid or negative is 60 s, placeholder not measured; floored to 1 s, so `Retry-After: 0` waits 1 s; at most 24 h). 404, any 400 and 429 `NODE_LIMIT_REACHED`: legacy for the life of the process, one log line, no further node request. 5xx, transport error, timeout or anything else: stay detached and retry after a jittered backoff (1 s to 30 s, placeholders).

`POST /v1/workers/register` carrying `node_id` answered 400: register again at once without it, detach, then register the node and the worker again (one fallback per failure).

`POST /v1/nodes/{node_id}/telemetry` at the interval the coordinator assigns (`telemetry_interval_ms` in the 200 of either node route; the worker has no setting for it: `MINICLOUD_NODE_TELEMETRY_INTERVAL` in the worker environment is ignored with one info line). The worker accepts a value only within 1 s..5 min; anything else keeps the last valid interval and logs one warning. No telemetry is sent before the first valid value. One report at a time, first report sent right after attach (not after one interval), then one per interval (a new value applies from the next report), `seq` from 1 and +1 per attempt, a failed report is never resent. 200 next after the interval. 409 `TELEMETRY_OUT_OF_ORDER` new `session_id`, `seq` 1. 404 detach and register the node and the worker again. 400 log the code and go on. 5xx, transport error or timeout wait the longer of the interval and the failure backoff.

### 7.7 Node settings (NODE-HARDEN, ADR-0022 Section 18)

| Setting | Process | Default and bounds |
|---|---|---|
| `MINICLOUD_NODE_TELEMETRY_INTERVAL` | coordinator | `10s`, `1s`..`5m`; assigned to every node. Set on a worker it is ignored (one info line). |
| `MINICLOUD_NODE_HARDWARE_MAX_CHANGES` | coordinator | `3`, integer `1`..`9`: changed hardware versions per node per window |
| `MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW` | coordinator | `60m`, `1m`..`24h`: the rolling window |
| `MINICLOUD_NODE_HARDWARE_MIN_INTERVAL` | removed | present at all, the coordinator refuses to start; the error names the two settings above |

Out-of-range or unparsable values are startup errors naming the key. The contract version stays `1`.

---

## 8. Placement Decline Endpoint (V2-3d2a, [ADR-0023](adr/0023-resource-aware-placement.md))

### 8.1 `POST /v1/jobs/{job_id}/attempts/{attempt_id}/decline` — Decline Attempt `[Decided]`

Always served (not local-only gated). Used by a worker whose final pre-execution check or container setup refuses a job (`memory`, `probe_unknown`, or `container_unavailable`). See Section 8.2 for the worker's final check and decline delivery behaviour.

**Request:**
```json
{
  "lease_token": "lease_sec_991823...",
  "worker_id": "worker-1",
  "reason": "memory"
}
```
Allowed `reason` values: `"memory"`, `"probe_unknown"`, or `"container_unavailable"` (container attempts only; worker-scoped cool-down, ADR-0024 AM-1).

**Response (200 OK):** returns the job view of Section 3.2 (`QUEUED`, `FAILED` on `declined_cap`, or `CANCELLED` if `CANCEL_REQUESTED`).

**Errors:**
- `400 Bad Request`: `INVALID_REQUEST` (invalid `job_id`/`attempt_id`/`worker_id`, empty or unknown `reason`, NUL) or `MALFORMED_JSON`.
- `403 Forbidden`: `WORKER_MISMATCH` (`worker_id` does not match the assigned worker).
- `404 Not Found`: `JOB_NOT_FOUND`.
- `409 Conflict`: `JOB_ALREADY_TERMINAL`, `LEASE_EXPIRED`, `STALE_ATTEMPT_REJECTED` (including an unknown `attempt_id` of an existing job, as `/result`), `DECLINE_NOT_ALLOWED` (job has no `memory_mb` demand, `memory` decline by an attempt with no `node_id`, or `container_unavailable` on a non-`container` attempt).

### 8.2 Worker behaviour (V2-3d2b) `[Decided]`

- **Registration (`checks_resources`):** `POST /v1/workers/register` sends `"checks_resources"`. It is `true` only when the worker is attached to a node (`node_id != nil`) and one live probe read (bounded to `2 s`, under `checkMu`) returns a non-nil memory value. When it is `false` while attached, the worker logs a warning with a `cause` of `probe_unavailable`, `probe_busy`, `probe_error` or `memory_unknown`; the raw error text is never logged.
- **Final check (`finalCheck`):** Runs after the lease renewal goroutine starts and before the executor. It is skipped, with no probe call, when the job has no `requirements.memory_mb`. A missing or out-of-range `resource_check` (`memory_reserve_mb` outside `0..2^40`, `telemetry_interval_ms` outside `1..3,600,000` ms, or `demand` below `1`) gives `probe_unknown`. Otherwise, `WorkerMemoryCheck` runs `MemoryFits(available, reserve, ownRecent, demand)`: a nil or failing probe (including a `2 s` timeout/hang) gives `probe_unknown`, and a failed `MemoryFits` gives `memory`. `ownRecent` is the summed demand of this worker's other active recorded attempts received within the last `telemetry_interval_ms`; the record is made under the same `checkMu` hold and removed on every exit path.
- **Decline delivery (`deliverDecline`):** Reuses the result delivery budget, backoff, lost-lease and shutdown rules. The job is never run.

| Coordinator answer | Worker action |
|---|---|
| `200 OK` | Done; return without running the job |
| `409 Conflict`, `403 Forbidden`, or `404 Not Found` with a recognised error code | Final; return without running the job |
| `404 Not Found` with another code, `405 Method Not Allowed`, or `400 Bad Request` other than `MALFORMED_JSON` | Emit one `TRANSIENT` failure on `/result` (exit code `1`, empty output, error `declined: coordinator has no decline endpoint` or `declined: rejected by coordinator (HTTP 400)`) |
| `400 MALFORMED_JSON`, `5xx`, `408 Request Timeout`, `429 Too Many Requests`, or transport error | Retry with backoff until the result delivery budget expires |
| Any other `4xx` | Final and silent (the lease expires and the job is reclaimed) |

---

## 9. Authentication, Transport Security & Limits (V3-2, [ADR-0025](adr/0025-authentication-and-transport-security.md))

When `MINICLOUD_AUTH_MODE=off` (default), plain HTTP is served on loopback addresses only (`127.0.0.1` or `[::1]`; non-loopback is refused at startup, OD-40 A), and no credential middleware or admin/enroll routes are registered. When `MINICLOUD_AUTH_MODE=on`, the coordinator requires PostgreSQL, serves TLS 1.3 (`VerifyClientCertIfGiven`, MiniCloud `ClientCAs`) behind `LimitListener`, and enforces credentials on every route except `GET /healthz` and `GET /readyz`.

### 9.1 Auth Headers, mTLS, and Route Access
- **API Client Bearer Tokens (OD-37 A):** Clients send `Authorization: Bearer mct_<43 base64url chars>`. Missing, malformed, unknown, expired, or revoked tokens, and tokens of disabled clients, receive a uniform `401 UNAUTHENTICATED` JSON body with `WWW-Authenticate: Bearer` and `Connection: close`.
- **Node mTLS Certificates (OD-38 C, OD-45 A):** Workers and nodes present a MiniCloud-CA ECDSA P-256 client certificate whose URI SAN is `minicloud:node:<uuid>`. Expired or foreign-CA certificates fail at the TLS handshake; revoked or unknown certificates receive `401 UNAUTHENTICATED` in middleware before any handler runs (`AM-7`).
- **Pending Gate (OD-39 D):** A valid `pending` node certificate may only call `GET /v1/enroll/status`; every other route (including worker, node, and `POST /v1/enroll/renew`) returns `403 NODE_PENDING_APPROVAL`.
- **Scopes & Ownership (OD-41 B, OD-46 A):** Client routes check scopes (`jobs:submit`, `jobs:read` / `jobs:read_all`, `jobs:cancel` / `jobs:cancel_all`, `cluster:read`, `audit:read`, `metrics:read`, `admin`; missing scope returns `403 FORBIDDEN`). Cross-owner `GET /v1/jobs/{id}`, `GET /v1/jobs/{id}/attempts`, and `POST /v1/jobs/{id}/cancel` return `404 JOB_NOT_FOUND` (indistinguishable from a missing job) unless the caller holds `jobs:read_all` / `jobs:cancel_all` / `admin`.
- **Cross-Node Binding (SEC-070):** Approved node certificates may only call worker and node write routes (`POST /v1/workers/register`, `heartbeat`, `poll`, `result`, `renew`, `decline`, `POST /v1/nodes/register`, `POST /v1/nodes/{node_id}/telemetry`). Mismatched `node_id` returns `403 FORBIDDEN`; a worker ID bound to another node returns `403 WORKER_MISMATCH`. Node certificates on client/admin routes and bearer tokens on node routes return `403 FORBIDDEN`.

### 9.2 Enrollment, Approval, and Admin Routes (`on` mode only)
- `POST /v1/enroll` — Open to callers presenting a valid one-time `mce_` enrollment token and an ECDSA P-256 CSR (`CheckSignature()` verified; subject and SANs set by coordinator). Returns `201 Created` with `state: "pending"`, signed certificate PEM, SHA-256 fingerprint, and `not_after`.
- `GET /v1/enroll/status` — Node mTLS (`pending` or `approved`). Returns `200 OK` `{"node_id":"...","state":"pending"|"approved"}`.
- `POST /v1/enroll/renew` — Approved node mTLS + new ECDSA P-256 CSR. Returns `200 OK` with a new `approved` certificate.
- **Admin Client & Token Routes (`admin` scope):** `POST /v1/admin/clients`, `GET /v1/admin/clients`, `POST /v1/admin/clients/{id}/disable`, `POST /v1/admin/tokens` (sets `Cache-Control: no-store`, prints raw `mct_` token once), `GET /v1/admin/tokens`, `POST /v1/admin/tokens/{id}/revoke`.
- **Admin Enrollment, Node & Audit Routes (`admin` scope, except `GET /v1/admin/audit` which accepts `audit:read` or `admin`):** `POST /v1/admin/enroll-tokens`, `POST /v1/admin/enroll-tokens/{id}/revoke`, `GET /v1/admin/nodes/credentials`, `POST /v1/admin/nodes/{node_id}/approve` (requires `fingerprint_sha256` matching the pending credential), `POST /v1/admin/nodes/{node_id}/revoke`, `GET /v1/admin/audit?since=<duration>&limit=<1..1000>&after_id=<0..>` (without `after_id`: newest first; with `after_id`: events with `id > after_id`, oldest first; AM-14).
- **Admin Worker Drain Routes (`admin` scope, V3-3b, [ADR-0026](adr/0026-node-agent-evolution.md) Section 7.2, OD-49 A):** `POST /v1/admin/workers/{id}/drain` and `POST /v1/admin/workers/{id}/undrain`, no body. `200 OK` `{"draining":true|false,"worker_id":"<id>"}`; `404 WORKER_NOT_FOUND` for an unknown worker. Drain sets the worker `DRAINING` from any status; undrain sets a `DRAINING` worker `HEALTHY`. Both are idempotent: a call that changes nothing is `200` and writes no audit row; a change writes `worker.drained` or `worker.undrained` (target the worker ID, details `node_id` when known) in the same transaction. A drained worker gets no new attempt (poll `204`, no reservation, no placement; its reservations are revoked without counting a lapse), while its running attempts renew, report and decline as before: nothing is cancelled. The drain survives re-registration and heartbeats (OD-50 B); only undrain clears it. The worker is drained and idle when `GET /v1/workers` shows `"status":"DRAINING"` and `available_slots == total_slots`. These routes do not exist with `MINICLOUD_AUTH_MODE=off` (router `404`).

### 9.3 New Error Codes, `Retry-After`, and `Connection: close`
| HTTP Status | Error Code | When Returned |
|---|---|---|
| `401 Unauthorized` | `UNAUTHENTICATED` | Missing/invalid/expired/revoked bearer token, disabled client, missing/revoked/unknown node cert, or invalid/used/expired/revoked/mismatched `mce_` token (`WWW-Authenticate: Bearer`, `Connection: close`) |
| `403 Forbidden` | `FORBIDDEN` | Valid principal lacks required scope, wrong principal kind for route, or `node_id` mismatch on node routes |
| `403 Forbidden` | `NODE_PENDING_APPROVAL` | `pending` node certificate calling any route other than `GET /v1/enroll/status` |
| `403 Forbidden` | `WORKER_MISMATCH` | Worker ID bound to a different node's certificate (also pre-lock attempt worker mismatch in V3-2d) |
| `404 Not Found` | `CLIENT_NOT_FOUND` / `TOKEN_NOT_FOUND` / `ENROLL_TOKEN_NOT_FOUND` | Missing admin client, API token, or enrollment token ID |
| `409 Conflict` | `CLIENT_EXISTS` / `CLIENT_DISABLED` | Duplicate client name or issuing a token for a disabled client |
| `409 Conflict` | `NODE_ALREADY_ENROLLED` | Unbound enrollment token used for a node UUID with an active credential |
| `409 Conflict` | `NODE_NOT_PENDING` | `approve` called when no pending credential matches `fingerprint_sha256` |
| `429 Too Many Requests` | `RATE_LIMITED` | Per-client `POST /v1/jobs` token bucket exhausted (`Retry-After: 1`) |
| `429 Too Many Requests` | `QUEUE_LIMIT` | Per-client open-job cap reached (`Retry-After: 1`) |
| `503 Service Unavailable` | `QUEUE_FULL` | Global open-job cap reached (`Retry-After: 1`) |

- **`Retry-After` Rules:** `writeError` sets `Retry-After: 1` (when not already set) on `503 SERVICE_UNAVAILABLE`, `503 QUEUE_FULL`, `429 RATE_LIMITED` (the refill time of one token at integer `rps >= 1`), and `429 QUEUE_LIMIT`. `429 NODE_LIMIT_REACHED` has no `Retry-After`; `429 RATE_LIMITED` on `POST /v1/nodes/register` uses the computed `Retry-After` from `writeNodeError`.
- **Old-worker diagnostic (V3-3b, ADR-0026 Section 9, OD-48 B):** a `401` on a worker route (`/v1/workers/...`) for a request that presented no client certificate also logs one `warn` line `worker request without a node certificate (pre-V3-2 worker?)` with the route pattern, the remote address and a count, sampled like every authentication-failure line (at most one per 10 s). The response is the unchanged `401`. A pre-V3-2 worker cannot work with `on`; it is refused and changes nothing.
- **`Connection: close`:** Set on `GET /healthz`, `GET /readyz`, and `401 UNAUTHENTICATED` responses so unauthenticated callers and probes cannot hold connection slots via HTTP keep-alive.
- **Closed without an answer:** the coordinator closes a new connection at accept, before TLS and any HTTP answer, when `MINICLOUD_MAX_CONNS` is full, or when its source address has too many open connections or is banned after failed authentications (ADR-0028 Section 18.4). A client sees a connection error; the worker retries with backoff.
