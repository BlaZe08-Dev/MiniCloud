# MiniCloud State Machine & Lifecycle Specification

## 1. Overview
The job and attempt lifecycles in MiniCloud are governed by a formal finite state machine (FSM). All transitions are validated centrally by `internal/domain` rules. Any transition attempt outside the allowed transition matrix must be rejected with a typed error (`domain.ErrInvalidRequest` or `domain.NewInvalidTransitionError`).

---

## 2. Job States

| State | Classification | Meaning | Allowed Next States |
|---|---|---|---|
| `SUBMITTED` | Ephemeral / Initial | Job has passed schema validation and been recorded by the API. | `QUEUED`, `REJECTED` |
| `QUEUED` | Active / Pending | Job is waiting in the scheduling pool for an eligible worker. | `RUNNING`, `CANCELLED` |
| `RUNNING` | Active / In-Flight | An attempt has been dispatched and accepted by a worker under a lease. | `SUCCEEDED`, `RETRYING`, `FAILED`, `CANCEL_REQUESTED` |
| `CANCEL_REQUESTED` | Active / Draining | Cancellation was requested while an attempt was running; awaiting the worker's commit or lease expiry. | `CANCELLED`, `SUCCEEDED`, `FAILED` |
| `RETRYING` | Active / Backoff | An attempt failed or timed out, and the job is waiting out exponential backoff before becoming eligible for re-dispatch. | `RUNNING`, `FAILED`, `CANCELLED` |
| `SUCCEEDED` | **Terminal** | A valid attempt result has been committed to durable storage. | *None* |
| `FAILED` | **Terminal** | Execution failed permanently, or maximum attempt budget was exhausted. | *None* |
| `CANCELLED` | **Terminal** | Job was cancelled before execution started, or running attempt confirmed cooperative cancellation / expired. | *None* |
| `REJECTED` | **Terminal** | Job submission was rejected before acceptance (e.g., unsupported task type, invalid payload bounds). | *None* |

---

## 3. Job Transition Matrix

The table below defines whether a transition from `Current State` (rows) to `Target State` (columns) is permitted:

| From \ To | `SUB` | `QUE` | `RUN` | `CAN_REQ` | `RET` | `SUC` | `FAI` | `CAN` | `REJ` |
|---|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|:---:|
| **`SUBMITTED`** | — | **YES** | NO | NO | NO | NO | NO | NO | **YES** |
| **`QUEUED`** | NO | — | **YES** | NO | NO | NO | NO | **YES** | NO |
| **`RUNNING`** | NO | NO | — | **YES** | **YES** | **YES** | **YES** | NO | NO |
| **`CANCEL_REQUESTED`** | NO | NO | NO | — | NO | **YES** | **YES** | **YES** | NO |
| **`RETRYING`** | NO | NO | **YES** | NO | — | NO | **YES** | **YES** | NO |
| **`SUCCEEDED`** | NO | NO | NO | NO | NO | — | NO | NO | NO |
| **`FAILED`** | NO | NO | NO | NO | NO | NO | — | NO | NO |
| **`CANCELLED`** | NO | NO | NO | NO | NO | NO | NO | — | NO |
| **`REJECTED`** | NO | NO | NO | NO | NO | NO | NO | NO | — |

*Note: In the domain FSM (`internal/domain/transition.go:4-33`), the diagonal is strictly `—` (no self-transitions). A duplicate cancel on `CANCEL_REQUESTED` is handled in the repository `CancelJob` under row lock as an idempotent no-op (a second cancel on `CANCEL_REQUESTED` returns the job unchanged without invoking an FSM state transition). Terminal states (`SUCCEEDED`, `FAILED`, `CANCELLED`, `REJECTED`) are strictly immutable. No transition away from a terminal state is permitted under any circumstances.*

### Current Code Behavior vs Phase 4 Behavior Changes
- **Verified Current Cancellation Behavior**:
  Before slice 4a (baseline at f6c7ec8), cancellation behaved identically in `internal/storage/inmemory.go` func `CancelJob` and `internal/storage/postgres/repository.go` func `CancelJob`:
  1. Terminal job -> `domain.ErrJobAlreadyTerminal`.
  2. `QUEUED` -> `CANCELLED` (event `JOB_CANCELLED`).
  3. `RUNNING` -> `CANCEL_REQUESTED` (event `JOB_CANCEL_REQUESTED`), with the active attempt untouched.
  4. Any other non-terminal state (including `CANCEL_REQUESTED`, and `RETRYING` once it existed) fell through to `CANCELLED` (event `JOB_CANCELLED`). Slice 4a replaced this branch: duplicate cancel on `CANCEL_REQUESTED` is an idempotent no-op and `RETRYING` cancels immediately.
  5. Workers learn nothing today (heartbeats carry static `{"status":"ACK"}`).
- **Correction of Prior Misdescription**: Prior design drafts incorrectly claimed that cancelling a `RUNNING` job moved it directly to `CANCELLED` and marked the attempt `FAILED`. That description was false. The code already sets `CANCEL_REQUESTED` on first call for `RUNNING` jobs and leaves the attempt in `RUNNING`.
- **Phase 4 Behavior Changes Introduced**:
  1. **Idempotent Duplicate Cancel on `CANCEL_REQUESTED`**: Before slice 4a, a second cancel on `CANCEL_REQUESTED` moves the job prematurely to `CANCELLED` while the worker may still be executing. Under Phase 4, the repository performs an idempotent duplicate-cancel no-op under row lock returning the job in `CANCEL_REQUESTED` unchanged (API returns HTTP 200 with state `CANCEL_REQUESTED`, identical response body as the first cancel). The domain transition matrix is unchanged by this (`CANCEL_REQUESTED -> CANCEL_REQUESTED` remains invalid in the FSM).
  2. **Cancellation during `RETRYING`**: Cancelling a job in `RETRYING` stays an immediate transition to `CANCELLED`, clearing `not_before` and aborting scheduled retries.
  3. **Running Attempt Resolution via Lease / Commit Path**: The worker discovers cancellation via the renewal response (`cancel_requested: true`, unextended `lease_expires_at`). The worker cancels the task context, ceases renewals, and still reports its result. If the task ignores cancellation, the lease expires within one lease duration (30 s); the sweeper closes the attempt as `CANCELLED` and the job becomes `CANCELLED` (never `RETRYING`). Any commit on `CANCEL_REQUESTED` closes the attempt with the reported outcome (`COMPLETED` on success, `FAILED` on error/cancel) and moves the job: success moves `CANCEL_REQUESTED -> SUCCEEDED` (today's behavior in `internal/storage/inmemory.go` func `CommitAttempt` and `internal/storage/postgres/repository.go` func `CommitAttempt`, permitted by `internal/domain/transition.go:21`); failure moves `CANCEL_REQUESTED -> CANCELLED` (behavior change from today: today `internal/storage/inmemory.go` func `CommitAttempt` and `internal/storage/postgres/repository.go` func `CommitAttempt` move the job to `FAILED`; in Phase 4 cancel wins, never `RETRYING` or `FAILED`). The coordinator requires no special cancel acknowledgement wire signal.
  4. **Direct `RETRYING -> RUNNING` via Pull Dispatch**: Blueprint conceptual diagrams describe `RETRYING -> QUEUED` when a retry backoff timer elapses. In MiniCloud's implementation, transitioning `RETRYING -> RUNNING` directly via `repo.DispatchNextJob` (`SELECT ... FOR UPDATE SKIP LOCKED` where `(state = 'QUEUED' OR (state = 'RETRYING' AND not_before <= clock_timestamp()))`) eliminates unnecessary intermediate database writes and polling loops while preserving full auditability via `JobEventDispatched` (`from_state: 'RETRYING'`, `to_state: 'RUNNING'`). (Accepted by owner).

---

## 4. Attempt Lifecycle, State Machine & State Naming Reconciliation

### Reconciling Domain Constants and Database Schema Values
There was an initial naming mismatch between the domain constants and PostgreSQL schema constraints:
- Historically, `internal/domain/state.go` defined:
  `AttemptPending = "PENDING"`, `AttemptRunning = "RUNNING"`, `AttemptCompleted = "COMPLETED"`, `AttemptFailed = "FAILED"`, `AttemptExpired = "EXPIRED"`, `AttemptCanceled = "CANCELED"`.
- PostgreSQL schema CHECK constraint `chk_attempts_state` (`000001_initial_schema.sql:97`) defines:
  `CHECK (state IN ('PENDING', 'RUNNING', 'COMPLETED', 'FAILED', 'TIMED_OUT', 'CANCELLED', 'LOST'))`.

### Canonical State Names, Writing Code Paths & Migration Plan
MiniCloud establishes the schema values as the canonical state names across the system:
- **Canonical Attempt States**: `PENDING`, `RUNNING`, `COMPLETED`, `FAILED`, `TIMED_OUT`, `CANCELLED`, `LOST`.
- **Spelling Alignment**: Uses double-L `CANCELLED` across both job and attempt states (`domain.StateCancelled`, `domain.AttemptCancelled`).

#### Complete Mapping Table: Domain Constants to Schema Values

| Domain Constant (`internal/domain/state.go`) | Constant Value | Schema Enum (`chk_attempts_state`) | Writing Code Path | State Transition Trigger |
|---|---|---|---|---|
| `AttemptPending` | `"PENDING"` | `PENDING` | Reserved in domain/schema (checked in active-attempt guards; ADR-0017 round-robin reserves on `jobs.reserved_for_worker_id` and `ClaimForPoll` inserts attempts directly in `RUNNING`) | Reserved pre-assignment state (not written by current dispatch) |
| `AttemptRunning` | `"RUNNING"` | `RUNNING` | `repo.DispatchJob`, `repo.DispatchNextJob`, and `repo.ClaimForPoll` (`internal/storage/postgres/repository.go`, `internal/storage/postgres/assignment.go`) | Worker claims job via pull or assigned dispatch |
| `AttemptCompleted` | `"COMPLETED"` | `COMPLETED` | `repo.CommitAttempt` (`internal/storage/postgres/repository.go`) | Worker reports exit code 0 and empty error |
| `AttemptFailed` | `"FAILED"` | `FAILED` | `repo.CommitAttempt` (`internal/storage/postgres/repository.go`) | Worker reports non-zero exit code or task error |
| `AttemptTimedOut` (reserved) | `"TIMED_OUT"` | `TIMED_OUT` | Reserved state in schema; not written in V1 | Reserved; worker executor timeout reports `FAILED` with execution timeout |
| `AttemptCancelled` | `"CANCELLED"` | `CANCELLED` | Coordinator Sweeper / `repo.CommitAttempt` | Sweeper reaps attempt on CANCEL_REQUESTED job, or commit on terminal CANCELLED job closes running attempt |
| `AttemptLost` | `"LOST"` | `LOST` | Coordinator Sweeper (ADR-0014) | Lease expires without renewal (`lease_expires_at < clock_timestamp()`) |

#### Code & API Mapping Plan
Slice 4a updated `internal/domain/state.go` to declare:
```go
const (
    AttemptPending   AttemptState = "PENDING"
    AttemptRunning   AttemptState = "RUNNING"
    AttemptCompleted AttemptState = "COMPLETED"
    AttemptFailed    AttemptState = "FAILED"
    AttemptTimedOut  AttemptState = "TIMED_OUT"
    AttemptCancelled AttemptState = "CANCELLED"
    AttemptLost      AttemptState = "LOST"
)
```
Note: `AttemptCanceled` and `AttemptExpired` were removed in slice 4a (no compatibility aliases exist in `internal/domain/state.go`).

In-memory attempt state validation: In Slice 4a, the in-memory repository validated attempt states against canonical attempt states (preventing typos like `"CANCELED"` from being stored in memory tests).

#### Migration Impact
Database migration `000001_initial_schema.sql:97` already defined `chk_attempts_state` with `CHECK (state IN ('PENDING', 'RUNNING', 'COMPLETED', 'FAILED', 'TIMED_OUT', 'CANCELLED', 'LOST'))`. Therefore, zero database schema migrations or data backfills are required.

#### Verification Proof: No Stored Rows or API Output Contain Old Spellings
A codebase-wide inspection confirms that no stored rows or API outputs ever used `"EXPIRED"` or single-L `"CANCELED"`, as verified by the following historical grep queries prior to reconciliation in slice 4a:
```text
$ grep -rn '"EXPIRED"' internal/
internal/domain/state.go (line 26 at initial audit):	AttemptExpired   AttemptState = "EXPIRED"

$ grep -rn '"CANCELED"' internal/
internal/domain/state.go (line 27 at initial audit):	AttemptCanceled  AttemptState = "CANCELED"

$ grep -rn 'AttemptExpired' internal/
internal/domain/state.go (line 26 at initial audit):	AttemptExpired   AttemptState = "EXPIRED"

$ grep -rn 'AttemptCanceled' internal/
internal/domain/state.go (line 27 at initial audit):	AttemptCanceled  AttemptState = "CANCELED"
```
Reconciliation in slice 4a removed both unused constants. Neither constant was ever referenced in repository queries, database inserts, or API serialization routines. All persistence layers write canonical strings exclusively.

### Attempt Lifecycle Diagram

```text
               [Dispatch Job: repo.DispatchNextJob]
                                │
                                ▼
                            (RUNNING) ──[Worker renews: /renew]──► (RUNNING)
                           /    │    \           │
                          /     │     \          │ (lease_expires_at extended)
                         /      │      \         ▼
      [Success Outcome] /       │       \ [Lease Expired / Worker Vanished]
                       /        │        \
                      ▼         │         ▼
                 (COMPLETED)    │       (LOST)
                                │
          ┌─────────────────────┴─────────────────────┐
          ▼                                           ▼
   [Task Failure / Worker Cancelled]           [Lease Expired on Cancelled Job]
          │                                           │
          ▼                                           ▼
       (FAILED)                                  (CANCELLED)
```

- `PENDING`: Reserved pre-assignment state (checked in active-attempt queries alongside `RUNNING`). ADR-0017 assignment-based round-robin reserves jobs on the `jobs` row (`reserved_for_worker_id`) and `ClaimForPoll` inserts the attempt directly in `RUNNING`.
- `RUNNING`: Initial state upon pull dispatch. Holds an active lease (`lease_expires_at`). Under the **Symmetric Accept-Until-Swept Rule**, renewals (`POST /renew`) and commits (`POST /result`) are accepted while `state == 'RUNNING'` even if `lease_expires_at` has passed on database time; renewal extends the lease from current database time (`clock_timestamp() + lease_duration`) (except on a CANCEL_REQUESTED job, where the renewal returns the current expiry unchanged without extending the lease). HTTP 409 Conflict (`LEASE_EXPIRED` / `domain.ErrLeaseExpired`) is returned only after the attempt has been swept to `LOST` by the coordinator sweeper.
- `COMPLETED`: Terminal attempt success (exit code 0, empty error).
- `FAILED`: Terminal attempt execution failure (non-zero exit code or application error).
- `TIMED_OUT`: Reserved for future phase; not written in V1 (worker executor timeout reports `FAILED` with execution timeout error).
- `CANCELLED`: Attempt closed by the coordinator sweeper when lease expires on a CANCEL_REQUESTED job, or by CommitAttempt on an already-terminal CANCELLED job closing a RUNNING attempt.
- `LOST`: Worker lease expired without renewal and swept by the coordinator sweeper. Consumes 1 attempt of `max_attempts`. Any subsequent commit or renewal attempt is rejected with HTTP 409 Conflict (`LEASE_EXPIRED`) and `domain.ErrLeaseExpired`.

---

## 5. Lifecycle Audit Events (`job_events`)

Phase 4 defines the complete audit event vocabulary stored in `job_events`:

| Event Type | Actor | Trigger | Details JSON Payload |
|---|---|---|---|
| `JOB_SUBMITTED` | Client / API | Job accepted via `POST /v1/jobs`. | `{"task_type": "...", "max_attempts": 3}` |
| `JOB_QUEUED` | Coordinator | Job placed into scheduling pool. | `{}` |
| `JOB_DISPATCHED` | Worker / Poller | Job claimed via `repo.DispatchNextJob` or `repo.ClaimAssignedJob`. | `{"worker_id": "...", "attempt_no": 1, "policy": "round_robin"}` |
| `LEASE_EXPIRED` | Sweeper | Coordinator swept expired attempt. | `{"attempt_id": "...", "worker_id": "...", "expired_at": "..."}` |
| `JOB_RETRYING` | Coordinator | Retryable failure scheduled for backoff. | `{"attempt_no": 1, "not_before": "...", "backoff_seconds": 2.5}` |
| `JOB_CANCEL_REQUESTED` | Client / API | Client requested cancellation for running job. | `{"requested_at": "..."}` |
| `JOB_CANCELLED` | Worker / Sweeper | Cancellation confirmed or resolved. | `{"resolved_by": "worker_exit|lease_sweeper"}` |
| `JOB_COMPLETED` | Worker | Worker committed successful result. | `{"worker_id": "...", "exit_code": 0}` |
| `JOB_FAILED` | Worker / Sweeper | Worker committed permanent error or budget exhausted. | `{"worker_id": "...", "exit_code": 1, "error": "..."}` |
| `DIAGNOSTIC_LATE_RESULT` | Worker | Expired worker attempted commit after lease lapse. | `{"reporting_worker": "...", "attempt_id": "...", "rejected": true}` |

*Note on Lease Renewals*: A renewal records no event in `job_events`, and rejected renewals write nothing (preventing unbounded audit table growth; confirmed by code reading in `internal/storage/postgres/leases.go` func `RenewLease` and `internal/storage/inmemory.go` func `RenewLease`).

---

## 6. Critical Distributed Invariants

1. **Unique Identity:** A job has a stable immutable ID across all retries. Each execution has a distinct `attempt_id` and monotonic `attempt_no`.
2. **Commit Authority:** Only the attempt matching the job's current `attempt_id` while still in `RUNNING` state (not yet swept to `LOST`) and presenting the matching `lease_token` can transition the job to `SUCCEEDED` or `FAILED`.
3. **Stale Result Rejection:** If an old worker returns a result after its lease expired and was swept to `LOST`, the coordinator rejects the commit with `domain.ErrLeaseExpired` (HTTP 409 Conflict, `LEASE_EXPIRED`). Expired attempts are never resurrected.
4. **Single Terminal Commit:** Exactly one terminal outcome is recorded per job in `results`. Once a job reaches `SUCCEEDED`, `FAILED`, `CANCELLED`, or `REJECTED`, all subsequent outcome reports are ignored or logged as diagnostics.
5. **Bounded Execution:** Maximum attempts are bounded by `max_attempts` (1..20, default 3). Exceeding `max_attempts` transitions the job permanently to `FAILED`.
6. **Lease Expiry Semantics:** A lease expiration proves that the coordinator stopped trusting the worker; it does not prove the worker process halted. Hence, subsequent result reporting by that worker is safely blocked by lease token and attempt state mismatch.
7. **Database Clock Authority:** All lease expiration evaluations, worker heartbeats, and retry `not_before` times evaluate strictly on database time (`clock_timestamp()`).

## Amendment 2026-12-05 (V2-3c)

Applied by task V2-3c ([ADR-0023](adr/0023-resource-aware-placement.md), merge `efcfb7b`, audit `1d16453`). The text above is unchanged and is read with this point.

- **AM-12, unplaceable part (Section 6) [Decided: shipped in V2-3c, merge `efcfb7b`, audited]:** Invariant 2: besides the attempt holding the lease, the unplaceable deadline moves a `QUEUED` or `RETRYING` job to `FAILED` with no attempt involved. Invariant 4: that failure writes no `results` row; the outcome is the job state and the `JOB_FAILED` event.

## Amendment 2026-12-06 (V2-3d1)

Applied by task V2-3d1 ([ADR-0023](adr/0023-resource-aware-placement.md), merge `8472e1e`, audit `522d8f2`). The text above is unchanged and is read with this point.

- **AM-12, cap part (Section 6) [Decided: shipped in V2-3d1, merge `8472e1e`, audited]:** Invariant 2: the refusal cap moves a `RUNNING` job to `FAILED` inside the decline of the active attempt, which becomes `DECLINED`, not failed. Invariant 4: that failure writes no `results` row; the outcome is the job state plus `JOB_FAILED {reason: declined_cap, declines, last_reason}`. Invariant 5: `max_attempts` bounds **used** attempts; a job can have up to `max_attempts + MINICLOUD_PLACEMENT_MAX_DECLINES` attempt rows.
