Task: V2-3-ADR-audit
Branch: agent/gemini/V2-3-ADR-audit
Work tip (last commit before this report): 69495e2
Date: 2026-12-03

# Review V2-3-ADR: ADR-0023 resource-aware placement (audit)

Commit reviewed: `69495e2` (ADR-0023 at `5a41db5`)
Verdict: **CHANGES REQUIRED** (no blockers; one minor design/protocol omission around `not_admitted` in Sections 6.1.5 and 10, plus the three known stale "Proposed" labels on the timer start).

## 1. Fidelity to decided inputs (read only)

Every owner and orchestrator answer in the audit brief appears in `docs/adr/0023-resource-aware-placement.md` with the right scope:
- **OD-21 (amended by OV-6):** Section 1.1 A1, A7; Section 3.4; Section 6; Section 16 OV-6.
- **OD-22:** Section 1.1 A2; Section 5.1; Section 11; Section 16.
- **OD-24:** Section 1.1 A3; Section 4.1.
- **D-1 package:** Section 1.1 A4; Section 7.
- **OV-6 (filter, then round-robin; no ranking):** Section 1.1 A7; Section 3.4; Section 6; Section 16 OV-6.
- **OV-3 (per-machine, non-adaptive margin):** Section 1.1 A8; Section 5.1; Section 16 OV-3.
- **OV-14 (201 with reason, GET shows it, one event per episode with one-worker-timeout delay, `FAILED unplaceable` after `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT`, default 1 h, `0` = never):** Section 1.1 A9; Section 6.1; Section 10; Section 16 OV-14.
- **OV-14a (reset):** Section 1.1 A17; Section 6.1.3; Section 6.1.6; Section 16 OV-14a.
- **OV-14c, d, e (with 10:24 clarifications):** Section 1.1 A18; Section 6.1.1; Section 6.1.3; Section 6.1.6; Section 6.1.7; Section 16 OV-14c/d/e.
- **OV-8 (node-scoped cool-down for `memory`, worker-scoped for `probe_unknown`):** Section 1.1 A10; Section 7.2; Section 16 OV-8.
- **OV-15 (no CPU):** Section 1.1 A11; Section 4.1; Section 5.1; Section 5.2; Section 16 OV-15.
- **OV-1/2 (60 s and 5):** Section 1.1 A12; Section 7.2; Section 10; Section 16 OV-1/2.
- **OV-11 (unknown keys give 400):** Section 1.1 A13; Section 4.1; Section 16 OV-11.
- **OV-4 (`memory_mb`):** Section 1.1 A16; Section 4.1; Section 16 OV-4.
- **OV-12 (additive `/v1`):** Section 1.1 A14; Section 4.2; Section 16 OV-12.
- **Timer start at first observation (orchestrator):** Section 6.1 header; Section 6.1.3; Section 6.1.6; Section 16 OV-14a.
- **OV-5, 7, 9, 10, 13 Proposed until merge:** Section 1.1 A15; Section 16.

### Wording drift found
1. **Known timer-start label drift (nit):** P10 (Section 2), L-4 (Section 12), and the OV-14 bullet (Section 17) still label the timer start as "Proposed", contradicting Section 6.1.3 and Section 16 OV-14a (`Decided: orchestrator, 2026-12-03`).
2. **Revision header (nit):** `Status` and Section 16 still say `Revision 4 (fix round 2)` / `Status after fix round 2` after fix round 3 (`5a41db5`).

## 2. Revision 4 and fix round 3 design (read only)

- **Episode delay and `jobs.unplaceable_episode_at`:** Sound. `chk_jobs_unplaceable` enforces `unplaceable_episode_at IS NULL` when `unplaceable_since IS NULL`. Short presence gaps (< `MINICLOUD_WORKER_TIMEOUT`) are cleared on recovery without writing `JOB_UNPLACEABLE`.
- **Timer starting at first observation vs "an event before failure":** Sound. Even when `MINICLOUD_WORKER_TIMEOUT > MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` (e.g., 90 s vs 60 s), Step 2 requires `unplaceable_episode_at IS NOT NULL`, and Step 1 runs before Step 2 in each sweeper tick, so `JOB_UNPLACEABLE` always precedes `JOB_FAILED {reason: "unplaceable"}`.
- **Reset (OV-14a):** Sound. Becoming holdable or being claimed clears all four `unplaceable_*` columns.
- **`not_admitted` clock (`waiting_since`) and what moves it:** Sound. Set on submit, decline requeue, retry, reservation, and claim. Note that if a job is holdable at `t=0`, unholdable `t=10m..40m`, and holdable again `t=40m..60m`, `waiting_since` remains `t=0` and it fails with `not_admitted` at `t=60m` (consistent with 1 h total without admission).
- **Three-reasons table (Section 6.1.7):** Clear and mutually exclusive (`unplaceable`, `not_admitted`, `declined_cap`).
- **AM-12 (`docs/state-machine.md` invariants):** Consistent with `docs/state-machine.md` Section 6. Two nits: (a) saying neither `unplaceable` nor `declined_cap` "involves an attempt" is slightly imprecise for `declined_cap`, which runs inside `DeclineAttempt` on the active `RUNNING` attempt; (b) the exact max attempt rows is `max_attempts + MINICLOUD_PLACEMENT_MAX_DECLINES - 1` (the ADR's `max_attempts + MINICLOUD_PLACEMENT_MAX_DECLINES` is a safe upper bound).
- **Claim-scan lock order (Section 5.4) and deadlock argument:** Sound and consistent with ADR-0022 Section 7.4 (`jobs -> nodes -> workers`). In the bounded scan, taking `nodes` after the first `SKIP LOCKED` job and using `SKIP LOCKED` on subsequent candidates prevents waiting for a job lock while holding `nodes`. In the pass, `40P01` aborts and retries on the next tick safely.
- **Sweeper locking, restart grace, lease reaping first:** Sound and matches `internal/coordinator/sweeper.go` (`SweepGraceState` suppresses sweeping; errors on the new steps do not mark the tick failed so lease reaping is never suppressed).

### Design / protocol findings
- **F1 (Minor — Sections 6.1.5, 6.1.3, 10):** `not_admitted` is omitted from Section 10 ("Job events" lists only `declined_cap` and `unplaceable` on `JOB_FAILED`; `GET /v1/jobs/{id}` says "failed for this reason" singular instead of `unplaceable` or `not_admitted`) and from Section 6.1.5's `JOB_FAILED` payload example. Additionally, Section 6.1.5 says the unplaceable columns are "set for `not_admitted` too" to satisfy `chk_jobs_unplaceable`, but does not specify what `unplaceable_since` is set to: if set to `now`, `GET /v1/jobs/{id}`'s `unplaceable.fails_at = since + limit` would point into the future on an already-`FAILED` job.
  - *Smallest fix:* In Section 10, add `not_admitted` to the `JOB_FAILED` reasons and `GET /v1/jobs/{id}` description; in Section 6.1.5, note that `not_admitted` sets `unplaceable_since = waiting_since` (and `unplaceable_reason = 'not_admitted'`, `unplaceable_detail = ...`) and writes `JOB_FAILED {reason: "not_admitted", ...}`.

## 3. `/v1` compatibility (read only)

Additive under AGENTS.md and ADR-0004 (with the OV-12 edge documented in Section 4.2). v1.1.0 and v1.2.0 clients and workers continue to work (`requirements` and `unplaceable` are optional; `checks_resources` defaults to `false`).

## 4. Migration `000009` (read + executed)

- **Forward-only & constraints:** All new columns are nullable or have a constant default (`checks_resources BOOLEAN NOT NULL DEFAULT false`); all CHECKs and FKs are added `NOT VALID` and then `VALIDATE`d.
- **v1.2.0 coordinator compatibility (confirmed by code reading):** `git show v1.2.0:cmd/coordinator/main.go` lines 182–190 exit only when `currentVer < requiredVer` (8), so schema 9 starts cleanly.
- **SQL syntax check (executed):** Loaded migrations `000001`–`000008` into a throwaway schema `audit_v2_3_test` on `minicloud_gemini_test`, executed every SQL statement from Section 9.1, the reserve expression from Section 6.1.1, and both operator queries from Section 9.3 under `psql -v ON_ERROR_STOP=1`, then dropped `audit_v2_3_test`. All statements succeeded.
- **F2 (Nit — Section 6.1.1):** In `GREATEST(min_mb * 1048576, ceil(total_bytes * pct / 100.0))`, if `min_mb` is passed as PostgreSQL `int4` (`INTEGER`), `2048 * 1048576` (`2147483648`) overflows `int4`. Slice V2-3c must cast `min_mb::bigint * 1048576` in SQL.

## 5. D-1 decline mechanism (read only)

- No retry used (`ResolveFailure` and `ComputeBackoff` receive used attempts = `attempt_no - DECLINED` count).
- Cap of 5 (`MINICLOUD_PLACEMENT_MAX_DECLINES`) transitions `RUNNING -> FAILED` (`declined_cap`).
- Node-scoped cool-down (60 s) for `memory` and worker-scoped for `probe_unknown`, both served by `idx_attempts_declined ON attempts (job_id, finished_at) WHERE state = 'DECLINED'`.
- Demand and worker slot released in one transaction (attempt becomes `DECLINED`; `runAttempt` deferred release frees the slot).
- Does not touch `assignment_lapses`; fallback arms apply rule 6.
- Double counting avoided via `recent_mem(n)` (coordinator) and `own_recent_mb` (worker).
- `checks_resources` defaults to `false` so legacy and v1.2.0 workers never receive demand jobs.

## 6. Implementation slices (read only)

Slices `V2-3a` through `V2-3e` are well-ordered, reviewable, cover both backends with conformance tests, include abuse tests (`TestAbuse_Decline_WrongTokenOrWorker`, `TestAbuse_SubmitRequirements_Hostile`), and specify 19 mutation checks (`V1`–`V19`). Nothing blocks slice 1 (`V2-3a`) or slice 2 (`V2-3b`, migration `000009`).

## 7. Review evidence (read only)

Checked `reports/claude/V2-3-ADR-egm/` (12 reports) and `reports/claude/V2-3-ADR.md`.
Five majors marked fixed and verified in ADR-0023:
1. Design critic B1 (holdable-but-never-admitted stall) -> fixed in Sections 6.1.1, 6.1.3, 6.1.7 (`waiting_since`, `not_admitted`).
2. Design critic M5 (presence flaps churning episodes) -> fixed in Sections 6.1.3, 9.1 (`MINICLOUD_WORKER_TIMEOUT` delay, `unplaceable_episode_at`).
3. Design critic M7 (`docs/state-machine.md` invariants 2, 4, 5) -> fixed in Section 14 (AM-12).
4. Design critic M8 (bounded claim-scan lock sequence) -> fixed in Section 5.4 (`SKIP LOCKED` + per-candidate savepoints).
5. Marking locks (three reviewers) -> fixed in Section 6.1.4 (one row at a time, `SKIP LOCKED`, `lock_timeout`, sweeper grace).

Majors left for the slices: Implementation readiness M3, M4 (test placement across slices b/c), M5, M6, M8 (storage signatures, per-slice file lists, `detail` templates for >4 values), and Codebase details M3 (`domain.Job` fields / `RETURNING` for 201 `unplaceable`). None of these block ADR acceptance; they belong in the slice task specs.

## 8. Citations & gates (executed)

- `go build ./...`: exited 0.
- `make test-docs`: `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.824s`.
- Spot-checked 10 code citations in `internal/storage/postgres/assignment.go` (`assignReserve`, `assignChooseWorker`, `assignLockAndRecheck`, `claimTx`), `internal/storage/inmemory_assignment.go` (`AssignQueuedJobs`, `eligibleWorkersLocked`, `claimLocked`), `internal/storage/inmemory.go` (`DispatchNextJob`), `internal/storage/postgres/repository.go` (`DispatchNextJob`, `CommitAttempt`, `CancelJob`), `internal/domain/failure.go` (`ResolveFailure`), `internal/domain/retry.go` (`ComputeBackoff`), `internal/storage/postgres/leases.go` (`RenewLease`, `applySweep`), `internal/worker/client.go` (`runAttempt`, `ExecuteAndReport`, `deliverResult`, `recognizedNotFound`), `internal/domain/node.go` (`validateOSArch`), `internal/platform/probe.go` (`Probe`), and `internal/domain/transition.go` — all matched.
