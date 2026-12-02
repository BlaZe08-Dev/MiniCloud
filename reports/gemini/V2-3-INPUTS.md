Task: V2-3-INPUTS
Branch: agent/gemini/V2-3-INPUTS
Work tip (last commit before this report): accb26b
Date: 2026-12-03

# V2-3 Design Inputs Brief (Read-Only Analysis)

This brief collects every already-decided constraint, code plug-in point, D-1 mapping, OD-22 measurement hook, cross-document tension/gap, and open owner value for the V2-3 (resource-aware placement) ADR. Nothing here designs V2-3 or proposes values.

## 0. Owner Answers to Build On (Decided, 2026-12-03)

- **OD-21** (`docs/post-v1/OPEN_DECISIONS.md:47`, **[Decided]**): capacity-only scoring (most free RAM/CPU headroom), with ties in ADR-0017 round-robin order. Speed comes later, once it is measured.
- **OD-22** (`docs/post-v1/OPEN_DECISIONS.md:48`, **[Decided]**): measure first. No smoothing in the first V2-3 version: the latest fresh sample plus a fixed safety margin. A V2-3 benchmark measures flip-flopping, and smoothing is added only if needed.
- **OD-24** (`docs/post-v1/OPEN_DECISIONS.md:50`, **[Decided]**): structured, optional, additive job requirement fields (for example `min_free_memory_mb`, `os`, `arch`). Labels may come later.
- **D-1 package** (orchestrator private decision, quoted from task spec, **[Decided]**): a refusal is not a failure (no retry used); the job is requeued; the refusing worker is skipped for that job during a cool-down; a per-job refusal cap ends an unplaceable job with a clear reason; the slot is freed and an event is recorded.

---

## 1. Binding Constraints

### 1.1 ADR-0022 (`docs/adr/0022-node-capability-model.md`)

- **§7.0 Identity, Observation, Authority** (`docs/adr/0022-node-capability-model.md:364-370`, **[Decided]**): Identity (node ID), Observation (hardware capacity total + telemetry free-resource estimate), and Authority (authentication, absent before V3-2) stay separate. No code path before V3-2 may treat a UUID, hardware value, or telemetry value as a credential.
- **§7.1 Ownership** (`docs/adr/0022-node-capability-model.md:372-375`, **[Decided]**): Slots belong to the worker (`ADR-0020` §§2.1, 2.5); CPU, RAM, disk, and GPU belong to the node and are shared by its workers (`OD-09`).
- **§7.2 Capacity, demand, and derived `reserved`** (`docs/adr/0022-node-capability-model.md:377-398`):
  - Effective capacity is hardware total minus dynamic, OS-aware headroom (`:379`, **[Decided]**).
  - `reserved(node, dim)` is derived, never stored as a counter (`:381-389`, **[Proposed]**): sum of demand snapshots of `PENDING`/`RUNNING` attempts with `attempts.node_id = node`, plus sum of demand of jobs with a live round-robin reservation (`assignment_expires_at > database now`) with `jobs.assigned_node_id = node`.
  - Node ID is a snapshot (`attempts.node_id`, `jobs.assigned_node_id`), never a join to `workers.node_id`, because worker re-registration rewrites `workers.node_id` (`:391-395`, **[Proposed]**). Both snapshot columns, demand snapshot columns, and OD-24 job fields are added by the V2-3 migration (`:394`, **[Proposed]**).
- **§7.3 Admission rule** (`docs/adr/0022-node-capability-model.md:399-410`):
  - For every dimension with `demand > 0`: (1) capacity is known, (2) `reserved(n) + d <= effective_capacity(n)`, and (3) fresh telemetry does not show less free resource than `d + headroom(n)` (`:401-405`, **[Proposed]**).
  - Headroom and telemetry can only refuse a placement, never allow one that rule 2 refuses and never raise capacity (`:407`, **[Decided]**).
  - Stale or absent telemetry is never used as a guarantee (`:408`, **[Decided]**); whether stale telemetry fails closed or is ignored by rule 3 is open for V2-3 (`:408`, **[Proposed]**).
  - Legacy workers (no node) cannot take non-zero-demand jobs; zero-demand jobs keep existing eligibility (`:410`, **[Proposed]**).
- **§7.4 Atomic reservation** (`docs/adr/0022-node-capability-model.md:412-419`):
  - Atomicity is **[Decided]** (`OD-09`); mechanism is **[Proposed]**: lock order `jobs -> nodes -> workers -> attempts -> results -> job_events`, locking `nodes` with `FOR NO KEY UPDATE` (never `FOR UPDATE`) and re-reading `workers.node_id` after locking `workers` (`:416-418`). In-memory uses the repository/service mutex (`:419`).
- **§7.5 Release and reconciliation paths** (`docs/adr/0022-node-capability-model.md:421-446`, **[Proposed]** mechanism; cited state-changing code is **[Decided]**):
  - Because `reserved(n)` is derived from attempt and job rows, demand is released in the same transaction that moves an attempt out of `PENDING`/`RUNNING` (completion, failure, late terminal commit, sweeper `LOST`/`CANCELLED`) or clears `jobs.assigned_worker_id`/`assigned_node_id` (cancel on `QUEUED`/`RETRYING`, pass revoke/lapse).
  - Marking a worker `UNHEALTHY` does **not** release its attempts' node demand until leases are swept (`:430`).
  - Worker re-registration with another node does not move existing demand (`:432`).
  - Hardware capacity drop below `reserved(n)` does not preempt running attempts; new demand is refused until `reserved(n)` drops (`:433`).
- **§7.7 Capacity model and headroom configuration** (`docs/adr/0022-node-capability-model.md:452-486`):
  - Dynamic OS-aware headroom, no fixed reserve (`:454`, **[Decided]**).
  - Six `MINICLOUD_RESOURCE_*` env vars specified with no defaults (`:473-484`, **[Proposed]**; "example starting values, not universal defaults" **[Decided]**).
  - "The worker makes the final decision before starting a job" (`:486`, **[Decided]**).
- **§16 Item D-1 — six questions quoted in full** (`docs/adr/0022-node-capability-model.md:809`, direction **[Decided]**, mechanism **[Proposed]** / open for V2-3):
  > "(1) what state does a claimed attempt reach when the worker declines, and which endpoint or field reports the decline; (2) does a decline consume a retry (`max_attempts`, ADR-0015) or not, and how is a worker that declines every job kept from starving a job; (3) how does a decline release node demand, given that demand is derived from the attempt row (Section 7.5), and which event does it write; (4) how does it interact with ADR-0019 (slots and concurrency: the slot is freed) and ADR-0020 (does a decline count as a lapse toward `MINICLOUD_ASSIGNMENT_MAX_LAPSES` and the fifo fallback, and how is the job kept from being re-offered to the same worker at once); (5) which input and which settings the worker uses for its own check, since the coordinator's telemetry is only an estimate; (6) how the coordinator's headroom test and the worker's final test avoid counting the same running job twice (`MemAvailable` already reflects running jobs, `reserved` also counts them)."
- **§18 OD-23 Amendment (NODE-HARDEN)** (`docs/adr/0022-node-capability-model.md:820-891`, **[Decided]** / implemented):
  - Coordinator-assigned telemetry interval (`MINICLOUD_NODE_TELEMETRY_INTERVAL`, default `10s`, range `1s`..`5m`, `:864`).
  - Constant multiplier `3` (`:868`); `expires_at = received_at + 3 * interval` on database/repository clock (`:840, :867`).
  - Stale (`now >= expires_at`) means unknown, never unhealthy; telemetry expiry never drives lease expiry, requeue, or worker status (`:854, :869`).
  - §18.6 Binding constraint for V2-3 (`:889-891`): hardware updates must not silently invalidate existing reservations; when capacity drops below reserved, existing reservations are kept and new placements on that node are refused until capacity covers reservations again.

### 1.2 ADR-0017 (`docs/adr/0017-assignment-round-robin.md`, **[Decided]**)

- **Separate assignment pass** (`docs/adr/0017-assignment-round-robin.md:192-200`): runs on `MINICLOUD_ASSIGNMENT_INTERVAL` (default `1s`) and after submit; revokes up to `MINICLOUD_ASSIGNMENT_BATCH_LIMIT` (`50`) expired/unhealthy reservations, then reserves per task type in `created_at, id` order (`:282`).
- **Advisory lock** (`:205, :468`): `pg_try_advisory_xact_lock(key)` is the first statement; if false, the pass skips immediately and writes nothing (`INV-22`, `:739`).
- **Lapse counting** (`:83-84, :379, :406`): `assignment_lapses` increments on accept-window expiry when outside grace (`INV-9`, `:725`) and worker is still `HEALTHY`; lapses do not consume `max_attempts` (`INV-7a`, `:722`). Fallback opens at `assignment_lapses >= MINICLOUD_ASSIGNMENT_MAX_LAPSES` (default `3`, `INV-7b`, `:723`) or on age + pass-silence (`INV-14`, `INV-16`, `:731, :733`).
- **Invariants (`INV-1`..`INV-24`)** (`:714-741`):
  - `INV-1`: at most one `RUNNING` attempt per job.
  - `INV-2` / `INV-2b`: assignment creates no attempt; every state-changing path clears assignment columns.
  - `INV-3`: own live reservation preferred; no poll claims another worker's live reservation.
  - `INV-4` / `INV-4b` / `INV-5`: per-type cursor (`assignment_cursor`), no double selection while another eligible worker waits (S1), survives restart.
  - `INV-6`: expired reservations revoked within one interval.
  - `INV-7a` / `INV-7b` / `INV-9`: lapses do not consume `max_attempts`, bounded by `MAX_LAPSES`, grace suppresses lapse counting.
  - `INV-8`: cancel wins over assignment.
  - `INV-10` / `INV-10b`: `INV-10` replaced by `INV-10r` (ADR-0020); `INV-10b` requires re-check under worker row lock.
  - `INV-11` / `INV-12` / `INV-13`: only fresh, healthy, polling workers eligible; `fifo_pull` ignores assignment columns; lock order `jobs -> workers -> attempts`.
  - `INV-14`..`INV-24`: age-arm liveness and pass-silence gate, per-type batch/head-of-type (`B`), poll timing (`MinAcceptWindow > MaxPollBackoff + margin`), event candidate cap (`10`), restart/outage refresh, repeat yield (`MIN_YIELD`) and progress-only repeat, `pg_try_advisory_xact_lock` skip, single-flight rate-limited refresh.

### 1.3 ADR-0019 (`docs/adr/0019-worker-concurrency-semantics.md`, **[Decided]**)

- **Slots and concurrency** (`docs/adr/0019-worker-concurrency-semantics.md:31-42, :58-76, :126`):
  - `TotalSlots` = `MINICLOUD_WORKER_SLOTS` (default `4`, validated `1..1024`).
  - Poll loop acquires a semaphore token (`cap = TotalSlots`) **before** `pollWork` (`:42, :59`).
  - Token is released once: either by the poll loop on no-assignment, or by the attempt goroutine's single `defer` after `ExecuteAndReport` returns (`:60-63`).
  - `available_slots = TotalSlots - running` is reported on registration and heartbeats (`:36`).

### 1.4 ADR-0020 (`docs/adr/0020-round-robin-real-slots.md`, **[Decided]**)

- **Real slots (`INV-10r`)** (`docs/adr/0020-round-robin-real-slots.md:56-66, :134`):
  - `S(w) = total_slots` if `executes_concurrently`, else `1`; `M = domain.MaxReservationsPerWorker = 8` (`:59-60, :148`).
  - Worker is eligible while `A(w) + R(w) < S(w)` and `R(w) < M` (`:64`), where `A(w)` is `PENDING`/`RUNNING` attempts and `R(w)` is live reservations (`assignment_expires_at > now`).
  - `ClaimForPoll` re-checks `total_slots - A > 0` on own arm and `A + R < S` on fallback arms under the worker row lock (`:124-128`).
- **Lapses and fallback** (`:107, :118-122`): `MINICLOUD_ASSIGNMENT_MAX_LAPSES` stays per job; fallback arms (`lapses`, `age`) are claimable by any eligible polling worker with `A + R < S`.

### 1.5 ADR-0015 (`docs/adr/0015-retry-policy-and-failure-classification.md`, **[Decided]**)

- **Retries and `max_attempts`** (`docs/adr/0015-retry-policy-and-failure-classification.md:58-98, :135-146`):
  - `max_attempts` range `1..20`, default `3` (`:81`).
  - Allowed `error_class` values: `PERMANENT`, `TRANSIENT`, `UNKNOWN`, `LEASE_EXPIRED` (`:59`).
  - `TRANSIENT`, `UNKNOWN`, and `LEASE_EXPIRED` consume 1 attempt of `max_attempts` (`:67, :70, :73, :83`); if `attempt_no < max_attempts`, job transitions to `RETRYING` with `jobs.not_before` backoff; otherwise `FAILED` (`:50-52, :98`).
  - `idx_attempts_active_per_job` enforces at most one active (`PENDING`/`RUNNING`) attempt per job (`:142-146`).

### 1.6 ADR-0014 (`docs/adr/0014-lease-model-and-expiry.md`, **[Decided]**)

- **Leases** (`docs/adr/0014-lease-model-and-expiry.md:34-45, :51-53, :85, :111-112`):
  - `lease_expires_at` is set on database clock (`MINICLOUD_LEASE_DURATION`, default `30s`, `:36-45, :51`).
  - Symmetric Accept-Until-Swept Rule: renewals and commits succeed while `attempts.state == 'RUNNING'` even if `lease_expires_at` has elapsed, until the sweeper marks the attempt `LOST` (`:85`).
  - Lock order: `jobs -> workers -> attempts -> results -> job_events` (`:112`).

### 1.7 `docs/state-machine.md` (**[Decided]**)

A "declined" outcome touches:
- **Job states and transition matrix** (`docs/state-machine.md:10-38`, `internal/domain/transition.go:4-33`):
  - Claiming a job moves it to `RUNNING` (`QUEUED -> RUNNING` or `RETRYING -> RUNNING`).
  - Currently `RUNNING` may transition **only** to `SUCCEEDED`, `RETRYING`, `FAILED`, or `CANCEL_REQUESTED` (`docs/state-machine.md:32`, `internal/domain/transition.go:13-18`). `RUNNING -> QUEUED` is currently **invalid**.
  - `CANCEL_REQUESTED` may transition only to `CANCELLED`, `SUCCEEDED`, or `FAILED` (`docs/state-machine.md:33`, `internal/domain/transition.go:19-23`).
- **Attempt states** (`docs/state-machine.md:70-96`, `internal/domain/state.go:20-29`, `000001_initial_schema.sql:96-97`):
  - Canonical `chk_attempts_state` values: `PENDING`, `RUNNING`, `COMPLETED`, `FAILED`, `TIMED_OUT`, `CANCELLED`, `LOST`. There is no `DECLINED` attempt state today.
  - `idx_attempts_active_per_job` (`000002_schema_hardening.sql:7-8`) allows at most one attempt per job with `state IN ('PENDING', 'RUNNING')`. Moving the declined attempt out of `RUNNING` is required before a new attempt can be dispatched.
- **Audit events (`job_events`)** (`docs/state-machine.md:155-171`, `internal/domain/events.go:9-31`):
  - Current vocabulary has `JOB_SUBMITTED`, `JOB_QUEUED`, `JOB_DISPATCHED`, `LEASE_EXPIRED`, `JOB_RETRYING`, `JOB_CANCEL_REQUESTED`, `JOB_CANCELLED`, `JOB_COMPLETED`, `JOB_FAILED`, `JOB_ASSIGNED`, `JOB_ASSIGNMENT_LAPSED`, `JOB_ASSIGNMENT_REVOKED`, `DIAGNOSTIC_LATE_RESULT`. No decline event exists yet.

### 1.8 `AGENTS.md` Compatibility and Migration Rules (**[Decided]**)

- **`/v1` additive-only rule and its three exceptions** (`AGENTS.md:60-64`):
  - `/v1` API changes must be additive-only (`ADR-0004`).
  - Recorded exceptions (all require owner decision in an ADR and a `CHANGELOG.md` "Behaviour change" entry):
    1. `OD-28` (`2026-12-01`): removing an undocumented field exposing internal security material (`lease_token_hash`).
    2. `OD-27` (`2026-12-02`): rejecting request bodies that are not a single JSON value with unique member names.
    3. `2026-12-03`: rejecting invalid UTF-8 in `POST /v1/jobs` bodies.
- **Migrations** (`AGENTS.md:60-61`, `docs/agents/TASKS.md:15`):
  - Forward-only migrations (`ADR-0010`).
  - `internal/storage/postgres/migrations/` currently contains `000001` through `000008` (`000008_node_telemetry_interval.sql`); the next free migration number is **`000009`**.

---

## 2. Where V2-3 Plugs Into the Code

- **Assignment pass (choose / lock / recheck):**
  - PostgreSQL: `internal/storage/postgres/assignment.go:252-385` (`assignReserve`), `:386-441` (`assignChooseWorker` — queries `workers` for `HEALTHY`, `supported_tasks`, heartbeat/poll freshness, `A + R < S`, `R < MaxReservationsPerWorker`, sorts IDs, calls `scheduler.NextAfterCursor`), `:454-497` (`assignLockAndRecheck` — takes `SELECT id FROM workers WHERE id = $1 FOR UPDATE` inside a savepoint and re-runs the eligibility predicate).
  - In-memory: `internal/storage/inmemory_assignment.go:56-82` (`eligibleWorkersLocked`), `:112-235` (`AssignQueuedJobs` — runs under `r.passMu.TryLock()` and `r.mu.Lock()`, selects candidates per type at `:178-189`, picks worker via `eligibleWorkersLocked` + `r.cursors.Select` at `:191-206`).
- **Round-robin claim:**
  - PostgreSQL: `internal/storage/postgres/assignment.go:563-735` (`claimTx` — Arm 1 own live reservation `:577-587`, Arm 2 fallback `:593-608`, locks `workers` `FOR UPDATE` `:636`, checks `totalSlots - activeWorkerAttempts > 0` `:661`, checks `domain.HasFallbackRoom` for fallback `:664-675`, inserts `RUNNING` attempt `:700-708`, updates `jobs` `:718-724`).
  - In-memory: `internal/storage/inmemory_assignment.go:240-360` (`ClaimForPoll` and `claimLocked`).
- **`fifo_pull` claim (`DispatchNextJob`):**
  - PostgreSQL: `internal/storage/postgres/repository.go:816-930+` (`DispatchNextJob` — unlocked pre-check on `worker_capacity` `:818-844`, selects next `QUEUED` or due `RETRYING` job `FOR UPDATE SKIP LOCKED` `:855-884`, locks `workers` `FOR UPDATE` `:892-903`, re-checks task support and `attempts` count `:915-930+`).
  - In-memory: `internal/storage/inmemory.go:538-620` (`DispatchNextJob` — checks worker health and `computeAvailableSlotsLocked` `:542-553`, scans `r.jobOrder` in FIFO order `:556-566`, transitions job to `RUNNING` and inserts `RUNNING` attempt `:575-613`).
- **How node telemetry is read today (freshness, `expires_at`):**
  - PostgreSQL: `internal/storage/postgres/nodes.go:239-248` (`GetNode`) and `:276-409` (`loadNodeViews`, `REPEATABLE READ` read-only tx); telemetry query at `:363-366` selects `expires_at` and computes `stale` via `clock_timestamp() >= expires_at`.
  - In-memory: `internal/storage/inmemory_nodes.go:186-194` (`GetNode`) and `:255-288` (`nodeViewLocked`); computes `Stale: !now.Before(t.expiresAt)` at `:280` on `r.clock.Now()`.
  - Domain contract: `internal/domain/node.go:85` (`TelemetryStaleMultiplier = 3`), `:96-99` (`TelemetryExpiresAt`), `:516-524` (`NodeTelemetryView` with `ExpiresAt` and `Stale`).
- **`MINICLOUD_RESOURCE_*` settings:**
  - **None exist in Go code today** (`internal/`, `cmd/`, `tests/` have zero matches). They exist only as `[Proposed]` specifications in `docs/adr/0022-node-capability-model.md:473-484`.
- **Job submit request type:**
  - `SubmitJobRequest` in `internal/api/handlers.go:205-210` (`TaskType`, `Payload`, `TimeoutSeconds`, `MaxAttempts`), decoded in `HandleSubmitJob` (`:212-250`) via `decodeJSONBody(r, &req, jsontext.AllowInvalidUTF8(false))` (`:216`).

---

## 3. ADR-0022 §16 D-1 Questions Mapped to Code and Owner Answers

| D-1 Question (`ADR-0022 §16:809`) | Existing Code / States / Events / Counters / Settings Touched | Addressed by Owner Answer (2026-12-03) | Remaining Gaps for V2-3 ADR |
|---|---|---|---|
| **(1) Attempt state on decline; endpoint or field that reports it** | `internal/domain/state.go:20-29` (`AttemptState`), `000001_initial_schema.sql:96-97` (`chk_attempts_state`), `000002_schema_hardening.sql:7-8` (`idx_attempts_active_per_job`), `internal/domain/transition.go:13-23` (`StateRunning`, `StateCancelRequested`), `internal/worker/client.go:554-625` (`ReportResult` / `POST /v1/jobs/{id}/attempts/{attempt_id}/result`), `internal/api/handlers.go` (result/attempt routes). | **D-1 package:** "a refusal is not a failure... the job is requeued... the slot is freed and an event is recorded." | Exact attempt state name; whether decline uses a new endpoint or a new field/outcome on `/result`; whether `RUNNING -> QUEUED` (or `RETRYING`) is added to `allowedTransitions`; behaviour if `job.State == CANCEL_REQUESTED` when declined. |
| **(2) Consume `max_attempts` or not; anti-starvation for a worker that declines every job** | `internal/domain/job.go` (`MaxAttempts`), `attempts.attempt_no` (`uq_attempts_job_attempt_no`, `000001_initial_schema.sql:92-93`), `internal/storage/postgres/repository.go:1236-1264` & `inmemory.go:720` (`CommitAttempt`). | **D-1 package:** "a refusal is not a failure (no retry used)... the refusing worker is skipped for that job during a cool-down; a per-job refusal cap ends an unplaceable job with a clear reason." | Does `attempt_no` still increment (monotonic per `000001_initial_schema.sql:92`) while `max_attempts` budget is not consumed (e.g. counting non-declined attempts)? Exact terminal state (`FAILED` vs `REJECTED` vs other) and reason when refusal cap is hit; cool-down length and refusal cap value. |
| **(3) How decline releases node demand (`reserved` derived from attempts) and which event is written** | `ADR-0022 §7.2, §7.5`, `internal/domain/events.go:9-31` (`JobEventType`), `docs/state-machine.md:155-171`. | **D-1 package:** "the job is requeued... an event is recorded." | Moving the attempt out of `PENDING`/`RUNNING` in the decline transaction automatically releases attempt-held node demand (per `ADR-0022 §7.5`), and requeuing without a reservation holds no job-reservation demand. Exact `JobEventType` name and JSON details payload are open. |
| **(4) Interaction with ADR-0019 (slots) and ADR-0020 (lapses, `MAX_LAPSES`, fifo fallback, re-offer suppression)** | `internal/worker/client.go:340-358` (`runAttempt` deferred `<-sem`), `internal/storage/postgres/assignment.go:252-385, 563-622`, `internal/storage/inmemory_assignment.go:112-235, 240-300`, `jobs.assignment_lapses`, `MINICLOUD_ASSIGNMENT_MAX_LAPSES`, `internal/storage/postgres/repository.go:816` (`DispatchNextJob`). | **D-1 package:** "the slot is freed... the refusing worker is skipped for that job during a cool-down." | Worker already frees its slot when `ExecuteAndReport` returns (`runAttempt` defer). Open: does a decline increment `assignment_lapses` toward `MAX_LAPSES` or use a separate per-job refusal counter; how cool-down is stored (per `(job_id, worker_id)` or `(job_id, node_id)`) and enforced across `assignChooseWorker`, `ClaimForPoll` fallback arms, and `DispatchNextJob` (`fifo_pull`). |
| **(5) Which input and settings the worker uses for its own check** | `internal/worker/probe*` (platform probe), `internal/config` (worker config; no `MINICLOUD_RESOURCE_*` settings exist yet). | **OD-22:** "No smoothing in the first V2-3 version: the latest fresh sample plus a fixed safety margin." **OD-24:** structured optional job requirement fields. | Which probe measurements the worker reads at claim/start time; whether worker uses the same `MINICLOUD_RESOURCE_*` / safety-margin settings as the coordinator (passed via config or poll response) or its own; what happens if worker probe fails or returns unknown. |
| **(6) Avoiding double-counting the same running job (`MemAvailable` + `reserved`)** | `internal/domain/node.go` (`MemoryAvailableBytes`, `CPULoad1mMilli`), `ADR-0022 §7.7` (`:466-467, :486`). | **OD-22:** latest fresh sample plus fixed safety margin. | Not directly answered by OD-21/OD-22/OD-24/D-1: how the coordinator (with `MemAvailable` + `reserved`) and the worker (with live local `MemAvailable` + local running attempts) avoid double-counting a job that is already reflected in `MemAvailable` and still counted in `reserved`. |

---

## 4. Measurement Hooks for OD-22 (`cmd/mcbench`, `docs/benchmarks/`)

- **What exists today:**
  - `cmd/mcbench` runs real HTTP/Postgres benchmarks on `127.0.0.1` with mandatory `Environment` validation (`cmd/mcbench/report.go:13-67`), nearest-rank percentile `Stats` (`p50`, `p95`, `p99`, `min`, `max`), and warm-up exclusion (`cmd/mcbench/report.go:69-83`).
  - Existing scenarios (`docs/benchmarks/README.md:15-21`): `s1` (throughput, jobs/s, max concurrent attempts), `s2` (poll 204/200 and submit latency), `s3` (`sha256_loop` attempt duration), `s4` (burst time-to-first-claim and drain), `s5` (`cmd/mcbench/s5.go:37-114`, polls `GET /v1/nodes/{id}` to measure `received_at` gaps, `sample_age_ms`, and missing telemetry under `none` or `jobs` load).
- **What a "placement flip-flop" benchmark would need that does not exist yet:**
  - Multi-node / multi-worker resource-differentiated topology setup (distinct `node_id`s with controllable or oscillating memory/CPU telemetry pressure).
  - Workload generator capable of submitting jobs with OD-24 resource requirements and inducing fluctuating memory/CPU headroom across nodes near admission/scoring boundaries.
  - Per-job / per-worker placement-stability metrics and series (e.g., assignment count per job, worker-switch / flip-flop count across retries or requeues, decline rate, cool-down hit count, and unplaceable/refusal-cap termination count).
  - Side-by-side comparison mode (no-smoothing latest sample + fixed margin vs candidate smoothing/hysteresis) to decide whether smoothing is needed (`OD-22`).

---

## 5. Tensions and Gaps

1. **Speed & EMA smoothing in `NODE_CAPABILITIES.md` vs 2026-12-03 OD-21 / OD-22:**
   - `docs/post-v1/NODE_CAPABILITIES.md:110` proposes scoring by "free capacity and measured speed", `:117` proposes "median of N runs", and `:118` proposes "exponential moving average plus hysteresis".
   - `docs/post-v1/OPEN_DECISIONS.md:47-48` (**[Decided]** 2026-12-03) explicitly defers speed ("capacity-only scoring... Speed comes later, once it is measured") and rejects smoothing in the first V2-3 version ("No smoothing in the first V2-3 version: the latest fresh sample plus a fixed safety margin").
2. **`ADR-0022 §7.7` headroom formula/settings vs `OD-22` fixed safety margin:**
   - `docs/adr/0022-node-capability-model.md:466-467, 475-484` specifies `MINICLOUD_RESOURCE_MEMORY_STRATEGY=dynamic` (`max(min_free_reserve, ceil(total * percent / 100))`) and `MINICLOUD_RESOURCE_CPU_STRATEGY=pressure_aware` with no defaults.
   - `OD-22` (`docs/post-v1/OPEN_DECISIONS.md:48`) specifies "the latest fresh sample plus a fixed safety margin". The V2-3 ADR must reconcile whether the fixed safety margin uses `MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB` (with `RESERVE_PERCENT=0`) or introduces/replaces settings.
3. **Stale telemetry behaviour in `ADR-0022 §7.3` vs `NODE_CAPABILITIES.md` and `OD-21`:**
   - `docs/adr/0022-node-capability-model.md:408` leaves open whether stale telemetry blocks placement (fail closed) or is ignored by admission rule 3.
   - `docs/post-v1/NODE_CAPABILITIES.md:119` states "An expired record counts as unknown. Unknown fails a hard constraint and never passes it", and `OD-21` scores by free RAM/CPU headroom. The V2-3 ADR must decide how stale telemetry affects both admission and scoring.
4. **`ADR-0017` fairness (`INV-4b` / S1) vs `OD-21` capacity-only scoring:**
   - `docs/post-v1/NODE_CAPABILITIES.md:137` states "The ADR-0017 invariants (INV-1 onward) must still hold; V2-3 does not change them without an ADR amendment."
   - Under `OD-21` ("most free RAM/CPU headroom, with ties in ADR-0017 round-robin order"), a node with strictly more headroom wins repeatedly over an eligible node with less headroom, which violates `ADR-0017` Statement S1 / `INV-4b` across unequal-capacity workers unless `INV-4b` is amended to apply within the tied top-scoring set.
5. **`ADR-0017 §2.5` strict FIFO within a type vs `OD-24` / `D-1`:**
   - `docs/adr/0017-assignment-round-robin.md:285` states that within one task type, if `E(t)` is empty, no job is passed over in favour of a newer one (`INV-15`).
   - With `OD-24` requirements and `D-1` worker cool-downs, a head-of-type job may have no eligible worker (or all currently eligible workers in cool-down) while a newer job of the same `task_type` is placeable. Whether V2-3 allows skipping unplaceable/cooled-down head jobs (and how `INV-15` is amended) is a gap.
6. **`fifo_pull` (`DispatchNextJob`) under `OD-24` and `D-1`:**
   - `DispatchNextJob` (`internal/storage/postgres/repository.go:816`, `internal/storage/inmemory.go:538`) ignores assignment columns (`ADR-0017 INV-12`). The V2-3 ADR must specify how `OD-24` filtering, `ADR-0022 §7.3-7.4` atomic node admission, and `D-1` cool-down/refusal cap apply to `fifo_pull` claims.

---

## 6. Open Values for the Owner

The following values remain open for owner decision (no proposals made):
- Cool-down length (duration a refusing worker is skipped for that job under `D-1`)
- Per-job refusal cap (number of refusals before an unplaceable job ends under `D-1`)
- Safety-margin size (for `OD-22` latest fresh sample + fixed safety margin)
- Job requirement field names and units (for `OD-24` structured optional fields)
- Name of the "declined" attempt state and/or `job_events` event type (for `D-1`)
