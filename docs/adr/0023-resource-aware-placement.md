# ADR 0023: Resource-Aware Placement (V2-3)

## Status

**Accepted (2026-12-03, owner decision; merged in `d6e7b7d`, audit `fc62bac`; design only, not yet implemented).** At acceptance OV-5, OV-7, OV-9, OV-10 and OV-13 became Decided (row A15, Section 16). Written by task V2-3-ADR (branch `agent/claude/V2-3-ADR`, based on `origin/main` at `2d3f2fd`, after GATE-2 and V2-3-INPUTS were merged). Revision 2 applies an EGM review of revision 1 (eight fresh-context reviewers; the findings and what changed are in `reports/claude/V2-3-ADR.md`). Revision 3 (fix round 1) applies the owner's answers of 2026-12-03 to OV-1, OV-2, OV-3, OV-6, OV-8, OV-11, OV-14 and OV-15, and the orchestrator's decisions on OV-5, OV-7, OV-9, OV-10, OV-12 and OV-13 (Section 1.1, rows A7 to A15), then a follow-up EGM review. Revision 4 (fix round 2) applies the owner's answers of 2026-12-03 to OV-4 and OV-14a to OV-14e (rows A16 to A18): the episode delay, the timer reset and the timer start (Section 6.1.3). Revision 5 (fix rounds 3 and 4) records the owner's clarifications of OV-14c to OV-14e (Section 6.1.7), the orchestrator's decision on the timer start, and the fixes from the Gemini audit (`reports/gemini/V2-3-ADR-audit.md`): `not_admitted` in Sections 6.1.5 and 10, the `bigint` cast in Section 6.1.1, and AM-12. The review reports are kept in `reports/claude/V2-3-ADR-egm/`.

Design only. This task ships no code and no migration. It changes no other ADR: every amendment to an accepted ADR is **proposed here** (Section 14) and applied by the slice that implements it, after the owner accepts this ADR. The only other file this task edits is [`docs/post-v1/NODE_CAPABILITIES.md`](../post-v1/NODE_CAPABILITIES.md), where it adds pointers to the rows this ADR supersedes (Section 3.1).

Builds on [ADR 0022](0022-node-capability-model.md) (node model; resource model, Section 7; the D-1 item, Section 16; NODE-HARDEN, Section 18), [ADR 0017](0017-assignment-round-robin.md) (round-robin pass, fairness S1, FIFO within a type), [ADR 0020](0020-round-robin-real-slots.md) (real slots), [ADR 0019](0019-worker-concurrency-semantics.md) (worker slots), [ADR 0015](0015-retry-policy-and-failure-classification.md) (retry budget), [ADR 0014](0014-lease-model-and-expiry.md) (leases), [ADR 0004](0004-version-boundaries-and-compatibility.md) and [ADR 0010](0010-migrations-policy.md) (additive `/v1`, forward-only migrations). Input brief: [`reports/gemini/V2-3-INPUTS.md`](../../reports/gemini/V2-3-INPUTS.md).

### Labels

- **[Decided: source]**: an owner answer, an accepted ADR, or merged code (confirmed by code reading on `origin/main` at `2d3f2fd`). ADR-0022 says that after its acceptance a [Proposed] label in it means "designed and accepted, not yet implemented"; this ADR cites such text as **[Decided: ADR-0022 (accepted design)]**.
- **[Proposed]**: this ADR's design, binding only after the owner accepts it. **[Proposed; OV-n]** marks a proposed value the owner may change (Section 16).
- **[Owner question OV-n]**: a choice this ADR does not make. After revision 4 every OV row is answered: OV-5, OV-7, OV-9, OV-10 and OV-13 stayed Proposed until the owner merged the ADR (Decided at acceptance, merge `d6e7b7d`, row A15); Section 16 ends with what that merge decided.
- A label on the first line of a section or table covers every statement in it that has no label of its own. A statement with a Decided part and a Proposed part says which label covers which part.

No number in this ADR is a measurement. Every proposed number is marked "placeholder, not measured".

## 1. Context

### 1.0 Problem and scope

[Proposed] Today placement ignores node resources. The coordinator gives a job to any healthy worker that supports its task type and has a free slot, so a job that needs 8 GiB can land on a machine with 2 GiB free. ADR-0022 built the node model (hardware, telemetry) and designed reservations, but nothing uses them yet, and no job can say what it needs.

**Goals.** (1) A client can state a job's memory need and its OS and architecture, additively in `/v1`; a job that no current machine can hold is reported at once and fails after a time limit (OV-14). (2) The coordinator places such a job only on a node that has room, counting what MiniCloud already reserved there, and never on stale data. (3) The worker makes the final check before it starts, and can hand the job back without using a retry. (4) Jobs without requirements keep today's placement rules and fairness. (5) A benchmark measures whether placement flip-flops, so the owner can decide on smoothing with data.

**Non-goals.** Speed-based scoring (OD-21: later). Smoothing or hysteresis (OD-22: only if the benchmark shows a need). Disk, GPU and CPU requirements (Section 4.1; CPU later, additively, with a better signal: OV-15). Ranking workers by free capacity (OD-21 as amended by OV-6). Labels (OD-24: later). Preemption of running attempts (ADR-0022 Section 7.5). Authentication of node data (V3-2, SEC-070).

### 1.1 Owner answers this design is built on

| # | Answer | Label |
|---|---|---|
| A1 | **OD-21.** Originally: capacity-only scoring (most free RAM/CPU headroom), with ties in ADR-0017 round-robin order; speed later, once measured. **Amended 2026-12-03 by the owner (OV-6, row A7):** capacity is a filter, then round-robin; no ranking. | [Decided: OD-21 as amended, owner 2026-12-03, [`OPEN_DECISIONS.md`](../post-v1/OPEN_DECISIONS.md)] |
| A2 | **OD-22.** Measure first. No smoothing in the first V2-3 version: the latest fresh sample plus a fixed safety margin. A V2-3 benchmark measures flip-flopping, and smoothing is added only if needed. | [Decided: OD-22, owner 2026-12-03] |
| A3 | **OD-24.** Structured, optional, additive job requirement fields (for example `min_free_memory_mb`, `os`, `arch`). Labels may come later. | [Decided: OD-24, owner 2026-12-03] |
| A4 | **D-1 package.** A refusal is not a failure (no retry used); the job is requeued; the refusing worker is skipped for that job during a cool-down; a per-job refusal cap ends an unplaceable job with a clear reason; the slot is freed and an event is recorded. | [Decided: owner-approved task specification V2-3-ADR, 2026-12-03. Task specifications are private by owner rule since 2026-11-29 (AGENTS.md section 7 step 1), so no file in the repository records it. The input brief calls the same text an "orchestrator private decision"; the report of this task records the discrepancy.] |
| A5 | **ADR-0022 Q5.** The worker makes the final decision before starting a job; the coordinator's telemetry is only an estimate. Also Q5: no fixed reserve such as 1 GB for every machine; headroom is dynamic and OS-aware. | [Decided: ADR-0022 Section 7.7, owner answer Q5] |
| A6 | **ADR-0022 Section 18.** Telemetry interval 10 s by default (1 s to 5 min), `expires_at = received_at + 3 x interval` on the database clock; stale means unknown, never unhealthy; hardware updates never invalidate existing reservations. | [Decided: ADR-0022 Section 18, NODE-HARDEN `35a1439`] |
| A7 | **OV-6 (tension 4): option A.** Capacity and requirements are a filter (the job fits on the node with the safety margin), then plain ADR-0017 round-robin among the workers that pass. No ranking by free capacity. Jobs with no requirements behave exactly as today. | [Decided: owner, 2026-12-03] |
| A8 | **OV-3.** The margin does not adapt to telemetry; it scales per machine through the ADR-0022 Section 7.7 reserve settings (a percentage with a minimum). | [Decided: owner, 2026-12-03] |
| A9 | **OV-14.** A job that no current machine can hold: submit still returns 201 and says it is unplaceable now and why; `GET /v1/jobs/{id}` keeps showing the reason while it applies; one `JOB_UNPLACEABLE` event is recorded; if still unplaceable after a time limit (a setting, default 1 h, `0` = wait forever) it ends `FAILED` with reason `unplaceable`. A machine that fits and joins before the limit still runs it. | [Decided: owner, 2026-12-03; the definitions are Proposed, Section 6.1] |
| A10 | **OV-8.** After a `memory` decline the cool-down skips the whole node; after `probe_unknown`, only the worker. Amends the D-1 package (A4). | [Decided: owner, 2026-12-03] |
| A11 | **OV-15.** No CPU in the first version: only memory, `os` and `arch`. CPU comes later, additively, with a better signal. | [Decided: owner, 2026-12-03] |
| A12 | **OV-1, OV-2.** Cool-down 60 s and refusal cap 5, as settings. Starting defaults, not measured values. | [Decided: owner, 2026-12-03] |
| A13 | **OV-11.** Unknown keys inside `requirements` give 400. | [Decided: owner, 2026-12-03] |
| A14 | **OV-12.** The optional `requirements` field is an additive `/v1` change under ADR-0004. The one edge: a request that already sent a key named `requirements` (ignored until now) is now validated. | [Decided: orchestrator, 2026-12-03, within the owner's answers] |
| A15 | **OV-5, OV-7, OV-9, OV-10, OV-13.** The recommendations of this ADR are kept. | [Decided at acceptance, merge `d6e7b7d` (2026-12-03); proposed, kept by the orchestrator 2026-12-03] |
| A16 | **OV-4.** `requirements` with `memory_mb` (MiB), `os` and `arch`, as proposed. | [Decided: owner, 2026-12-03] |
| A17 | **OV-14a, OV-14b.** Reset: each unplaceable episode gets the full `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT`. One `JOB_UNPLACEABLE` event per episode, with a delay: an episode starts only after the job has been unholdable for one `MINICLOUD_WORKER_TIMEOUT`; a reason change inside an episode writes no event. The owner left the timer start to this ADR (Section 6.1.3). | [Decided: owner, 2026-12-03] |
| A18 | **OV-14c, OV-14d, OV-14e.** As proposed: a current machine is a hardware row plus a present worker, and stale telemetry does not disqualify; no extra limit for blocked-now jobs that are admitted from time to time; holdable-but-never-admitted jobs fail after the same limit with reason `not_admitted`. | [Decided: owner, 2026-12-03] |

### 1.2 How placement works today, and the terms used below

[Decided: ADR-0017, ADR-0020, code]

- **Pass and reservation.** A coordinator loop, the *assignment pass*, runs every second and after each submit. Per task type `t`, it reads up to `B` = `MINICLOUD_ASSIGNMENT_BATCH_LIMIT` (default 50) waiting jobs in `created_at, id` order and *reserves* each one to a worker: it sets `jobs.assigned_worker_id` and `assignment_expires_at` (the accept window, 5 s by default).
- **Eligible set and cursor.** `E(t)` is the set of workers that may take a job of type `t` at that moment: healthy, recent heartbeat and poll, supports `t`, and has room (below). The pass picks the first worker in `E(t)` after the per-type *cursor* (the worker picked last for `t`), in worker-ID order, wrapping. That is round-robin.
- **Room (ADR-0020).** For worker `w`: `A(w)` = its active (`PENDING`/`RUNNING`) attempts; `R(w)` = its live reservations; `S(w)` = its assignable slots (`total_slots` if it declared `executes_concurrently`, else 1); `M` = 8, the cap on live reservations. `w` has room when `A + R < S` and `R < M`.
- **Claim arms.** A polling worker first takes its own live reservation (the *own arm*). If it has none, it may take a *fallback* job: one whose reservation lapsed `MINICLOUD_ASSIGNMENT_MAX_LAPSES` times (default 3; the *lapses arm*), or one that has waited 30 s while the pass is silent (the *age arm*). A *lapse* is a reservation whose window ended without a claim; it does not use a retry.
- **Fairness S1 (ADR-0017 Section 2.6).** If decisions `d1 < d2` for type `t` both pick worker `y`, every other worker that was eligible at every decision in between was picked in between. The property test INV-4b checks it.
- **`fifo_pull`.** The other dispatch policy, and the rollback policy: the poll claims the oldest dispatchable job the worker supports. It ignores reservations (INV-12).

| Fact | Where (confirmed by code reading at `2d3f2fd`) |
|---|---|
| Per decision the pass runs an eligibility query, picks with `scheduler.NextAfterCursor`, then re-checks under the worker row lock inside a savepoint. A failed re-check drops the worker from that decision only; a lock timeout puts it in the pass-wide `skipped` set. When `E(t)` is empty, the PostgreSQL pass stops reading that type's batch (`break`); the in-memory pass continues. | `internal/storage/postgres/assignment.go` funcs `assignReserve`, `assignChooseWorker`, `assignLockAndRecheck`; `internal/storage/inmemory_assignment.go` funcs `AssignQueuedJobs`, `eligibleWorkersLocked` |
| The claim arms read one candidate (`LIMIT 1 FOR UPDATE SKIP LOCKED`); `fifo_pull` does the same. | `internal/storage/postgres/assignment.go` func `claimTx`; `internal/storage/postgres/repository.go` func `DispatchNextJob`; in memory `claimLocked`, `DispatchNextJob` |
| The retry budget is `attempt_no < max_attempts` (in `domain.ResolveFailure` and the two sweepers), and retry backoff is computed from `attempt_no`. Call sites: both `CommitAttempt` funcs, `internal/storage/postgres/leases.go` func `applySweep`, `internal/storage/inmemory.go` func `sweepAttemptLocked`. | `internal/domain/failure.go`, `internal/domain/retry.go` func `ComputeBackoff` |
| `CommitAttempt` (PostgreSQL) locks `jobs` then `attempts`; it takes no `workers` lock. | `internal/storage/postgres/repository.go` func `CommitAttempt` |
| A worker frees a slot in exactly one place, the deferred function of `runAttempt`. The worker's platform probe lives in the node goroutine only, and only when node reporting is enabled. | `internal/worker/client.go` func `runAttempt`; `internal/worker/node.go` |
| `DispatchJob(jobID, workerID)` is in the storage interface but has no production caller; the conformance suite uses it. | `internal/storage/repository.go`, `internal/storage/storagetest/conformance.go` |
| No `MINICLOUD_RESOURCE_*` setting is parsed. No job field carries a resource request; no attempt carries a node; no attempt state means "declined". | `internal/config`; `internal/api/handlers.go` type `SubmitJobRequest`; migration `000001_initial_schema.sql` (`chk_attempts_state`) |
| A v1.2.0 coordinator, at boot, only compares versions: it exits when the schema is **behind** its newest embedded migration (8). The migrate command verifies checksums of embedded migrations only. | `cmd/coordinator/main.go` at tag `v1.2.0` (read with `git show v1.2.0:cmd/coordinator/main.go`); `internal/storage/postgres/migrator.go` func `Migrate` |

## 2. Decision summary

[Proposed, except where a row names a Decided source]

| # | Question | Proposal |
|---|---|---|
| P1 | Requirement fields (OD-24) | Optional object `requirements` on `POST /v1/jobs`: `memory_mb` (MiB, reserved), `os`, `arch` (filters). No CPU field [Decided: OV-15, owner 2026-12-03]; unknown keys give 400 [Decided: OV-11]. (Section 4) |
| P2 | Safety margin (OD-22) | The ADR-0022 Section 7.7 reserve, applied to the latest fresh sample with no smoothing; it does not adapt to telemetry and scales per machine [Decided: OV-3, owner 2026-12-03]. (Section 5.1) |
| P3 | Double counting (D-1 Q6) | The telemetry test subtracts demand the sample may not show yet: attempts claimed within one telemetry interval before the sample or after it, and live reservations. The worker subtracts its own attempts claimed within one interval. (Section 5.3) |
| P4 | Stale telemetry (tension 3) | Fails closed for jobs with demand. (Section 3.3) |
| P5 | Placement choice (tension 4) | Capacity and requirements are a filter; plain ADR-0017 round-robin among the workers that pass; no ranking [Decided: OV-6 option A, owner 2026-12-03]. (Sections 3.4, 6) |
| P6 | FIFO within a type (tension 5) | A job that fits no node's hardware never enters the batch; a job that fits but is blocked now is skipped, and newer jobs may pass it. (Section 3.5) |
| P7 | `fifo_pull` and fallback arms (tension 6) | Same filter, admission, cool-down and decline; a bounded scan replaces `LIMIT 1`. (Section 3.6) |
| P8 | Decline (D-1) | New endpoint `.../decline`; attempt state `DECLINED`; job `RUNNING -> QUEUED`; event `JOB_DECLINED`; no retry and no backoff step used; cool-down and cap derived from `DECLINED` rows. Cool-down skips the node after `memory`, the worker after `probe_unknown` [Decided: OV-8]; 60 s and 5 as settings [Decided: OV-1, OV-2]. (Section 7) |
| P9 | Migration | `000009`: requirement columns, node and demand snapshots, `DECLINED` with a decline reason, the unplaceable columns, `workers.checks_resources`, four partial indexes. A v1.2.0 coordinator still starts on it. (Section 9) |
| P10 | Jobs no current machine can hold (OV-14) | 201 with an `unplaceable` reason; the reason stays on the job view while it applies; one `JOB_UNPLACEABLE` event per episode, an episode starting after one `MINICLOUD_WORKER_TIMEOUT` of being unholdable; `FAILED` with reason `unplaceable` after `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` (default 1 h, `0` = never), counted from the first unholdable observation and reset when the job becomes holdable [behaviour Decided: OV-14, OV-14a to OV-14e, owner 2026-12-03; timer start Decided (orchestrator, 2026-12-03); definitions Proposed]. Checked at submit and on every sweeper tick, against hardware totals and `os`/`arch` only. (Section 6.1) |

## 3. The six tensions of the input brief

### 3.1 Tension 1: speed and EMA smoothing in `NODE_CAPABILITIES.md` against OD-21 and OD-22

`NODE_CAPABILITIES.md` proposes scoring by "free capacity and measured speed", speed as a "median of N runs" and telemetry "smoothed with an exponential moving average plus hysteresis". OD-21 defers speed and OD-22 rules out smoothing in the first version. [Decided: both texts]

| Option | Effect | Fails when |
|---|---|---|
| A. Pointers in `NODE_CAPABILITIES.md` to this ADR at each superseded row; old text kept as history. | Readers of the old rows reach the current rule; history stays. | A reader skips the pointer. |
| B. Rewrite the rows. | One current text. | Loses the record of what was proposed. |
| C. Leave both. | No edit. | Two documents disagree (AGENTS.md section 4 says report and correct). |

**Recommendation: A** [Proposed]. This task adds the pointers. No ADR amendment: those rows were never accepted.

### 3.2 Tension 2: ADR-0022 Section 7.7 headroom settings against OD-22's fixed safety margin

Answered in Section 5.1 (a conflict between two decided inputs, settled by the owner on 2026-12-03, OV-3).

### 3.3 Tension 3: stale telemetry

ADR-0022 Section 7.3 leaves open whether stale telemetry blocks placement or is ignored by its rule 3 (the telemetry rule). `NODE_CAPABILITIES.md` says an expired record counts as unknown and unknown never passes a hard constraint. [Decided: both texts]

| Option | Effect | Fails when |
|---|---|---|
| A. **Fail closed.** No fresh sample, no demand placed on that node. | Matches "unknown never passes" and OD-22's "latest **fresh** sample". | Reports from a node stop (worker crash, reporting off): for up to 3 intervals after the last report (30 s by default) the old sample is still used; after that the node takes no demand jobs until its next report, which makes it fresh again at once. Zero-demand jobs are unaffected. |
| B. Ignore the telemetry rule when stale; the static rule against the hardware total still applies. | Placement continues through a telemetry outage. | Another program fills memory during the outage; only the worker check stops the job. |
| C. Fail closed for scoring, ignore for admission. | Only matters if scores exist (tension 4 B, C or D). | As B, for admission. |

**Recommendation: A** [Proposed; OV-7]. Without it, every node with stale telemetry turns into a decline loop that spends the refusal cap. `os` and `arch` come from `node_hardware`, not telemetry, so they do not depend on freshness. The weak side of A is the up-to-3-interval window after reports stop, when the coordinator still trusts the last sample; the worker check carries that window, and benchmark script 5 (Section 11) measures it.

**Amendment AM-3** (Section 14).

### 3.4 Tension 4: capacity scoring against round-robin fairness (OV-6, decided)

**The problem.** OD-21 ranks workers by free RAM/CPU headroom and uses round-robin only for ties. Headroom is a continuous value (bytes, milli-load), so two nodes almost never tie. The node with the most headroom then wins every decision until its headroom drops below another's. S1 and INV-4b would fail whenever two or more workers are eligible for a demand job and their nodes' headroom differs. A second problem: a legacy worker (no node) has unknown headroom; if unknown scores lowest, it loses every zero-demand job to node workers, which changes placement for every job submitted with today's API. [Decided: S1, INV-4b; the analysis is Proposed]

OD-21 was answered before this conflict with S1 was identified, so revision 2 asked the owner (OV-6). **The owner chose option A on 2026-12-03** [Decided: owner, row A7], and amended OD-21 in [`OPEN_DECISIONS.md`](../post-v1/OPEN_DECISIONS.md). The options are kept below as the record of what was weighed.

| Option | Mechanism | What it costs | Fails when |
|---|---|---|---|
| A. **Capacity as a filter, then round-robin.** A worker is eligible for job `j` only if its node passes admission (Section 5) for `j`. Among eligible workers the ADR-0017 cursor picks, as today. | S1 holds as stated, read over per-job eligibility `E(t, j)` (ADR-0017 Section 2.2 already defines eligibility "for job `j`"). No score function, no new setting. Does not prefer the emptiest node. | OD-21's "most free headroom" is not carried out. S1 promises nothing about load spread for demand jobs. |
| B. **Banded score.** Free fraction after placement on the demanded dimensions, cut into `K` bands; keep the top band; cursor inside it. Zero-demand jobs skip scoring. | Carries out OD-21 coarsely. S1 holds within the top band (INV-4b restated, AM-1b). One setting (`K`). | Nodes near a band edge move between bands with telemetry noise. Fairness across bands is lost. |
| C. **Exact score, round-robin only on exact ties.** OD-21 as written. Zero-demand jobs skip scoring, as in B, so legacy workers keep their share. | Most direct reading of OD-21. | S1 and INV-4b are lost for demand jobs (AM-1c scopes INV-4b to zero-demand jobs). The best node takes every job until full; most flip-flop under noise. |
| D. **Weighted rotation (stride scheduling).** Each worker has a per-type pass value; the decision picks the lowest pass value in `E(t, j)` and advances it by `1 / weight`, weight = node free fraction after placement (1 for zero-demand jobs, and when telemetry is stale). | Carries out OD-21 without band edges: a fuller node is picked less often, gradually. S1 becomes a weighted bound: a continuously eligible worker `z` is picked within `ceil(w_max / w_z)` picks of any other worker. | Per-(type, worker) state replaces the one cursor per type: restart, join (start at the current minimum) and cleanup rules; a larger ADR-0017 amendment; ordering depends on telemetry. |

**Decision: A** [Decided: OV-6, owner 2026-12-03]. It keeps an accepted, property-tested invariant (S1, INV-4b, read over `E(t, j)`); ordering needs no telemetry, so the OD-22 benchmark measures admission churn only. Jobs with no requirements see exactly today's eligibility and order. B, C and D are not designed further; any of them would be a new ADR, after `s6` shows imbalance.

**Downstream effect.** Section 6 states the rule. Section 11 measures admission churn and balance, not ranks. Slice V2-3c (Section 15) carries AM-1 only.

### 3.5 Tension 5: strict FIFO within a type (INV-15) against unplaceable head jobs and cool-downs

**The problem.** ADR-0017 Section 2.5 and its head-of-type guarantee (Section 2.1): once `E(t)` is empty, the rest of the type's batch waits; no job is passed over for a newer one. Today `E(t)` does not depend on the job. With requirements and cool-downs it does: the head job may need 64 GiB that no node has, or every worker that could take it may be in cool-down for it, while a newer 1 GiB job fits. [Decided: ADR-0017; analysis Proposed]

There are two kinds of unplaceable job, and they need different answers:
- **Never fits** (now): no current machine could hold it even when empty (wrong `os`/`arch`, or demand above `total - reserve` on every node). Section 6.1 defines this precisely as `holdable(j)` false; such a job is *unplaceable*.
- **Blocked now**: some node could hold it, but load, reservations or cool-downs block it at this moment.

| Option | Effect | Fails when |
|---|---|---|
| A. **Strict.** An unplaceable head blocks its type. | INV-15 unchanged. | One oversized job stops its type indefinitely. |
| B. **Skip.** The pass evaluates each candidate's own eligible set `E(t, j)`; a candidate with an empty set is skipped. | Fitting jobs keep flowing; FIFO holds among placeable jobs. | **Never-fits jobs fill the batch for good:** they are never reserved, so never lapse, never declined, never capped. `B` of them stop the type, zero-demand jobs included, and one unauthenticated client can submit them. Large jobs can also be overtaken indefinitely. |
| **B'. Skip, with a static filter in the candidate read.** As B, and the candidate query only returns a job with requirements if `holdable(j)` (Section 6.1) is true. Never-fits jobs stay waiting, marked unplaceable, until a machine that fits joins or the time limit fails them (OV-14), but take no batch slot. | Closes the batch stall. The predicate is one `EXISTS` over present workers and their nodes' current hardware rows, and uses no telemetry. A node joining or a hardware update changes which jobs appear, which is intended. | `B` blocked-now jobs can still fill the batch, for as long as they stay blocked: bounded by load release, the cool-down and the refusal cap. Large jobs can still be overtaken. |
| C'. **B' plus a node hold for aged heads (backfill).** When a skipped head job has waited past a threshold, the pass holds one node where it fits statically: `jobs.assigned_node_id = n` with no worker, counted in `reserved(n)` until it expires. Smaller jobs flow on other nodes and on `n` only while the hold still fits. | Bounds large-job starvation without a new predictor: "would fit once freed" is the static rule with nothing reserved. | Idle capacity on the held node; an aging threshold setting; a hold expiry rule; INV-15 worded around holds; `reserved` needs a hold term. |

**Recommendation: B'** [Proposed; OV-10, kept by the orchestrator 2026-12-03]. C' is the follow-up if the benchmark shows large-job starvation.

**Amendment AM-2** (Section 14): INV-15 and the head-of-type guarantee become "in every pass, the oldest dispatchable unassigned job of type `t` **that has at least one eligible worker** is reserved; a job with none is skipped; a job that fits no node's hardware is not a candidate". Keep today's early exit: when the job-independent part of eligibility (ADR-0017 Section 2.2 and ADR-0020 room) is empty for `t`, the pass stops reading `t`'s batch, as the PostgreSQL pass does today; the per-job rules run only when that part is non-empty.

### 3.6 Tension 6: `fifo_pull` and the fallback arms with requirements and declines

`DispatchNextJob` ignores assignment columns (INV-12) and is the rollback policy. The fallback arms read one candidate. [Decided]

| Option | Effect | Fails when |
|---|---|---|
| A. **Same rules, bounded scan.** The `fifo_pull` claim and both fallback arms apply the static filter (Section 3.5), admission and cool-down, and the worker may decline. They read candidate IDs without locks (static filter in SQL, `created_at, id` order, at most `B`), then lock them one at a time with `FOR UPDATE SKIP LOCKED` and re-check, stopping at the first that passes; 204 if none does. The worker's node is locked once per claim. | One placement rule for all paths. Rolling back to `fifo_pull` keeps hard constraints. At most one job row is locked at a time, as today. | The claim does up to `B` row locks and admission checks for a worker that fits nothing; cost not measured (Section 12). |
| B. Never claim jobs with requirements under `fifo_pull`. | Simple. | The documented rollback stops every requirement job. |
| C. Ignore requirements. | Today's behaviour. | Breaks a hard constraint the client asked for. |

**Recommendation: A** [Proposed]. The normative invariant is INV-12r (Section 8). The fallback arms change INV-14 (bounded liveness while the pass is silent): **AM-10** restates it as "the oldest claimable job **admissible for the polling worker**".

## 4. Requirement fields (OD-24)

### 4.1 Shape

[Proposed; "structured, optional, additive" is Decided: OD-24]

`POST /v1/jobs` gains an optional member:

```json
{
  "task_type": "sha256_loop",
  "payload": {"iterations": 200000},
  "requirements": {"memory_mb": 2048, "os": "linux", "arch": "amd64"}
}
```

| Field | Type, unit | Valid | Kind | Meaning |
|---|---|---|---|---|
| `requirements` | object | absent, `null`, or an object | — | Absent or `null`: no requirement, zero demand, today's behaviour. |
| `memory_mb` | integer, MiB | 1 to 2^31 - 1 | **demand** (reserved) | Memory reserved on the node for the attempt (ADR-0022 Section 7.2). |
| `os` | string | `^[a-z0-9_]{1,32}$` | **constraint** (filter) | Must equal the node's current `node_hardware.os` (the highest version). Validated by the existing `node_hardware` rule (`internal/domain/node.go` func `validateOSArch`, exported for reuse). |
| `arch` | string | same | **constraint** (filter) | Must equal the node's current `node_hardware.arch`. |

- **Why `memory_mb` and not the owner's example `min_free_memory_mb`** [Decided: OV-4, owner 2026-12-03]. "Min free" reads as a filter ("the node must show this much free"), and filters do not add up: two jobs that each need 4 GiB both pass on a node with 6 GiB free. ADR-0022 Section 7.2 defines demand as an amount that is **reserved** and summed into `reserved(node)`.
- **Units.** MiB, the unit of ADR-0022's designed `MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB`.
- **Error codes.** As today's handlers: a body that does not decode (wrong JSON type, for example `"memory_mb": "x"`) is 400 `MALFORMED_JSON`; a decoded value out of range, 0, or an unknown key inside `requirements` is 400 `INVALID_REQUEST`. "No requirement" has one spelling: leave the key out.
- **Unknown keys inside `requirements` are rejected** [Decided: OV-11, owner 2026-12-03; mechanism Proposed]: a typo (`"memroy_mb"`) would otherwise drop a hard constraint without notice. The top level keeps tolerating unknown members (OD-27). Mechanism: the handler decodes `requirements` as raw JSON with the existing decoder, then decodes that raw value a second time rejecting unknown members. Member names inside `requirements` match case-insensitively, like the rest of `/v1` (the existing decoder options), so `"Memory_MB"` is accepted as `memory_mb`.
- **Disk, GPU and CPU are not offered.** No CPU in the first version [Decided: OV-15, owner 2026-12-03]: its only signal is the kernel-smoothed one-minute load average; CPU comes later, additively, with a better signal. GPU fields are always unknown in V2 (ADR-0022 Q4), so a GPU requirement could never be placed; free disk has no reservation model. Adding any of them later is additive. Until then `cpu_cores` is an unknown key and gives 400.
- **Immutable** after submit. Retries use the same values.
- **Demand needs configuration.** If `memory_mb` is sent and the memory settings are not configured (Section 5.1), submit returns 400 `INVALID_REQUEST` naming the dimension. `os` and `arch` need no setting.
- **Job view.** `GET /v1/jobs/{id}` echoes `requirements` (absent when none), so a client can see whether the coordinator honoured them; a v1.2.0 coordinator does not echo them (Section 9.3).

### 4.2 Compatibility of a validated new field

[Decided: OV-12, orchestrator 2026-12-03, row A14] The optional `requirements` field is an additive `/v1` change under ADR-0004.

**The one edge.** Today `POST /v1/jobs` with a key named `requirements` returns 201 and ignores the key, because unknown top-level members are tolerated (OD-27) [Decided: code]. After V2-3 that key is validated, so a request that already sent a malformed `requirements` (for example a string, or an object with an unknown key) gets 400 where it got 201. A request that already sent a valid-looking one is now honoured instead of ignored, and may be reported unplaceable (Section 6.1). Every new validated request field has this property; the slice that adds the field records it in its CHANGELOG entry (V2-3d2).

## 5. Admission and the safety margin (OD-22)

### 5.1 The margin is the Section 7.7 headroom (tension 2)

ADR-0022 Section 7.7 (accepted design) defines, per node, with no defaults:

```
memory reserve(n) = max(MIN_FREE_RESERVE_MB, ceil(memory_total(n) x RESERVE_PERCENT / 100))
```

(it also defines CPU thresholds, which V2-3 does not parse: OV-15). Unset means not configured, so non-zero demand is refused. [Decided: ADR-0022 (accepted design)]

| Option | Effect | Fails when |
|---|---|---|
| A. **The Section 7.7 reserve is the safety margin.** It does not change with telemetry, only with the hardware total or the settings. No new setting. | One accepted set of settings, used by the coordinator and sent to the worker. | The owner meant one absolute number for every node. |
| B. Replace with one setting `MINICLOUD_RESOURCE_MEMORY_SAFETY_MARGIN_MB`. | Literal "fixed margin". | A5 (Q5) rejected exactly this: "no fixed reserve such as 1 GB for every machine". |
| C. Keep Section 7.7 and add a second margin for telemetry. | Separate knobs. | Two unmeasured margins. |

**Decision: A** [Decided: OV-3, owner 2026-12-03, row A8]. OD-22 says "a **fixed** safety margin"; Q5 (A5) says "no fixed reserve ... dynamic, OS-aware headroom". The owner confirmed the reading of revision 2: "fixed" means the margin does not adapt to telemetry and is not smoothed; "dynamic" means it scales per machine through the Section 7.7 settings (a percentage of the node's memory total, with a minimum). The owner's example values (2048 MiB, 15%) are the benchmark's starting point, not defaults.

**Settings parsed in V2-3** (ADR-0022 Section 7.7 names, unchanged) [Proposed]: `MINICLOUD_RESOURCE_MEMORY_STRATEGY` (only `dynamic`), `MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB`, `MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT`. The `MINICLOUD_RESOURCE_CPU_*` settings are not parsed in V2-3 (OV-15); setting them has no effect. Memory is **configured** when all three of its variables are set and valid; none set means not configured; some but not all set is a startup error that names the missing key.

### 5.2 Admission rule

For job `j` and a worker `w` on node `n`. The rules are numbered for this ADR; the mapping to ADR-0022 Section 7.3 is: its rule 1 (capacity known) is rule 1 here, its rule 2 (static) is rule 4, its rule 3 (telemetry) is rule 5; rules 0, 2, 3 and 6 are new. Only memory is a demanded dimension in V2-3 (OV-15). [Proposed, refining ADR-0022 Section 7.3; "filter, no ranking" is Decided: OV-6]

```
0. j has no requirements                    -> admit by today's rules only (legacy workers included)
1. w has a node; n has a current hardware row; if j has demand, memory_total_bytes is not NULL
                                                                                       else refuse
2. os(n) = j.os and arch(n) = j.arch, when given                                       else refuse
3. j has demand  =>  w.checks_resources = true                                         else refuse
4. static, memory:     reserved_mem(n) + d_mem  <=  memory_total(n) - reserve(n)
5. telemetry, memory:  n has fresh telemetry (expires_at > now) with memory_available not NULL, and
                       memory_available(n) - reserve(n) - recent_mem(n)  >=  d_mem     else refuse
6. no live cool-down for j on w or on n (Section 7.2)                                  else refuse
```

- A job with only `os`/`arch` has zero demand: rules 0 to 2 and 6 apply; rules 3 to 5 do not. Such a job cannot go to a legacy worker (its OS is unknown) — a tightening of ADR-0022 Section 7.3, which let legacy workers keep every zero-demand job (amendment AM-9).
- `reserved_mem(n)` is ADR-0022 Section 7.2 unchanged: demand snapshots of `PENDING`/`RUNNING` attempts with `attempts.node_id = n`, plus demand of jobs with a live reservation (`assigned_worker_id` set and `assignment_expires_at > now`) and `assigned_node_id = n`. [Decided: ADR-0022 (accepted design)]
- Rules 4 and 5 can only refuse. A measured value never raises capacity. [Decided: OD-09, ADR-0022 Q3 and Q5]
- **Arithmetic** (integers only, rounding always toward refusal): `memory_total` and `memory_available` are converted from bytes to MiB with floor; the reserve is computed in bytes, then rounded up to MiB. One pure function in `internal/domain` does it, used by the coordinator, the worker and the benchmark.
- **One decision function.** SQL returns inputs (sums, hardware row, telemetry row, cool-down rows), and the Go function decides. The rules are not written a second time in SQL, except the static candidate filter of Section 3.5, which only removes jobs the Go rules would refuse anyway.
- **CPU** is not checked: no job states a CPU demand in V2-3 (OV-15), and CPU telemetry is not read by admission. A later CPU dimension adds its own rows to rules 1, 4 and 5.

### 5.3 Not counting a running job twice (D-1 question 6)

`memory_available` (Linux `MemAvailable`, lowered by the cgroup v2 limit when one is set; ADR-0022 Section 6.3) reflects memory that running attempts already use. `reserved(n)` also counts those attempts. Subtracting all of `reserved(n)` from the sample counts them twice; subtracting nothing misses attempts that were claimed shortly before or after the sample and have not allocated memory yet. [Decided: the question, ADR-0022 Section 16 D-1 (6); the answer is Proposed]

| Option | Effect | Fails when |
|---|---|---|
| A. **Subtract recent demand.** `recent_mem(n)` = demand of `PENDING`/`RUNNING` attempts on `n` claimed after `sampled_at - interval(n)`, plus demand of live reservations on `n`. `interval(n)` is the node's telemetry interval (`nodes.telemetry_interval_ms`). Both times are database time. | An attempt is counted by the subtraction until it has had one full interval to allocate before a sample; after that the sample shows it. | A job that keeps growing for longer than one interval. Rule 4 still bounds MiniCloud's own demand; rule 5 only guards against use by other programs. |
| B. Subtract all of `reserved(n)`. | Never under-counts. | Double counts; on a busy node, placements that fit are refused. |
| C. Subtract nothing. | No subtraction term. | A burst of claims in one interval all see the same free memory; only rule 4 bounds it. |

**Recommendation: A** [Proposed]. `started_at` is the claim time (set by `clock_timestamp()` in the claim), not the allocation time, so the window of one interval covers the gap between claim, process start and allocation. The worker check (Section 7.5) subtracts only its **own** attempts claimed within one interval; attempts of other workers on the same node that start between the coordinator's check and the worker's check are not subtracted, and `s6` measures the decline rate that results.

### 5.4 Where admission runs, and the locks

[Proposed, following ADR-0022 Section 7.4 (accepted design): lock order `jobs -> nodes -> workers -> attempts -> results -> job_events`; `nodes` locked `FOR NO KEY UPDATE`, never `FOR UPDATE`, which does not conflict with the `FOR KEY SHARE` taken by foreign keys and by telemetry writes (`internal/storage/postgres/nodes.go`)]

| Path | What it does | Locks |
|---|---|---|
| Assignment pass, per decision | Job-independent eligibility first (today's query); if empty for `t`, stop reading `t` (early exit). Else the Go rules filter it to `E(t, j)`; the cursor picks. Inside the existing savepoint of `assignLockAndRecheck`: lock `nodes` row `n` (under the pass's `lock_timeout`), lock the worker, re-read `workers.node_id`. If it changed, roll back to the savepoint (releasing both locks) and drop the worker from this decision. Else re-run rules 1 to 6; on failure drop the worker from **this decision only** (as a failed re-check does today). Only a lock timeout puts the worker, or on a node lock timeout every worker of that node, in the pass-wide `skipped` set. On success set `jobs.assigned_node_id = n` with `assigned_worker_id`. | `jobs -> nodes -> workers` per decision |
| Own-arm claim | The reservation already holds the capacity: no admission. If `jobs.assigned_node_id IS NOT NULL` and differs from the worker's current node, the reservation is not honoured: clear the assignment columns and `assigned_node_id`, leave `assignment_lapses` unchanged, write `JOB_ASSIGNMENT_REVOKED {worker_id, reason: "node_changed"}`, and continue to the fallback arms in the same transaction. Snapshot `attempts.node_id` and demand from the reservation. | unchanged, plus `nodes` before `workers` for demand jobs |
| Fallback arms, `fifo_pull` | Bounded scan of Section 3.6; per candidate rules 0 to 6 under the worker's node lock (taken once). | `jobs -> nodes -> workers -> attempts` |
| `DispatchJob` (no production caller) | Snapshots node and demand like a claim; no admission. It exists for tests and the conformance suite. | unchanged |
| Decline, commit, sweep, cancel, renew | Release only (derived); never lock `nodes`. | unchanged |
| In memory | Same rules and the same Go function under the repository mutex. | — |

- **`assigned_node_id` is cleared wherever `assigned_worker_id` is cleared** (lapse, revoke, claim, cancel, the deadline failure), so it never outlives its reservation and `idx_jobs_assigned_node` stays small.
- **Node columns are written only for jobs with requirements.** A job with no `requirements` gets `jobs.assigned_node_id` NULL and `attempts.node_id` NULL, so the own-arm node check never applies to it. [Proposed]
- **Locks across decisions.** The pass keeps the locks of earlier decisions until it commits, so a later decision can request a node lock while holding another node's worker lock. Every pass lock wait runs under `lock_timeout` inside a savepoint, so a wait ends in a skip, not a hang. If PostgreSQL still reports a deadlock (`40P01`), the pass transaction aborts and the next tick runs it again; a pass writes nothing outside its transaction, so this is safe. A planned test covers it (Section 15.1).
- **Bounded claim scan, lock sequence** (fallback arms, `fifo_pull`). Read the candidate IDs without locks. Lock the first candidate job (`FOR UPDATE SKIP LOCKED`), then, only if it has demand, the worker's node (`FOR NO KEY UPDATE`, under `lock_timeout`), once per claim and held to commit. Each later candidate is locked with `SKIP LOCKED`, which never waits, so taking a job lock after the node lock cannot deadlock against `jobs -> nodes`. Each candidate runs in its own savepoint; a candidate that fails the re-check or admission is released by rolling back to it, so at most one job row stays locked besides the one claimed. A node lock timeout ends the scan with 204 for this poll.
- Jobs with no requirements never lock `nodes`. Constraint-only jobs (`os`/`arch`) read the current hardware row without locking `nodes`: `os` and `arch` hold no capacity, so there is nothing to serialise.

## 6. Placement choice

[Decided: OV-6 option A, owner 2026-12-03; the formulation is Proposed]

Capacity and requirements are a **filter**; the choice among the workers that pass is plain ADR-0017 round-robin. For job `j` of type `t`, `E(t, j)` = the workers that pass ADR-0017 Section 2.2, ADR-0020 room (`A + R < S`, `R < M`) and rules 0 to 6 of Section 5.2. The pass picks the first worker in `E(t, j)` after the cursor `c_t`, in worker-ID order, wrapping, exactly as ADR-0017 Section 2.3 does over `E(t)`. There is no score and no ranking by free capacity: a node with more free memory is not preferred.

- **Jobs with no requirements** pass rules 1 to 6 trivially (rule 0), so `E(t, j) = E(t)` and they are placed exactly as today, legacy workers included.
- **Fairness.** S1 and INV-4b hold as stated, read over `E(t, j)` (AM-1). A worker that fails the filter for one job is dropped from that decision only (Section 5.4), so it keeps its turn for the next job.
- **Load spread** for demand jobs comes only from rotation; `s6` reports the balance across nodes (Section 11). Any ranking is a later ADR, after measurement.

### 6.1 Jobs no current machine can hold (OV-14)

[Behaviour Decided: OV-14, owner 2026-12-03, row A9; OV-14a to OV-14e, owner 2026-12-03, rows A17 and A18; owner clarifications of OV-14c, OV-14d and OV-14e, 2026-12-03 10:24. Timer start: Decided (orchestrator), 2026-12-03 (Section 6.1.3). The other definitions are Proposed.]

**What the owner decided.** Submit still returns 201, and the reply says the job is unplaceable now and why. `GET /v1/jobs/{id}` keeps showing that reason while it applies, and one `JOB_UNPLACEABLE` event is recorded per episode. An episode starts only after the job has been unholdable for one `MINICLOUD_WORKER_TIMEOUT`, and a reason change inside an episode writes no event. If the job is still unplaceable after a time limit, it ends `FAILED` with reason `unplaceable`. The limit is a setting, default 1 h, `0` = wait forever, and resets: each episode gets the full limit. A machine that fits and joins before the limit still runs it. A job that is holdable but never admitted fails after the same limit with reason `not_admitted`; a blocked-now job that is admitted from time to time gets no extra limit.

#### 6.1.1 Definition: `holdable(j)`

Only jobs **with requirements** can be unplaceable. A job without `requirements` is never checked and never marked, whatever the cluster holds; it waits as today (row A7: "jobs with no requirements behave exactly as today").

A worker `w` is **present for type `t`** when `status = 'HEALTHY'`, `last_heartbeat_at > now - MINICLOUD_WORKER_TIMEOUT`, and `t` is in its supported tasks: the first two rows and the last row of ADR-0017 Section 2.2. The other rows (poll freshness, no active attempt, no reservation, free slots) are left out on purpose: a busy worker's machine can still hold the job once it is free.

`holdable(j)` is true when some worker `w` present for `j.task_type` has a node `n` such that, with **nothing reserved** on `n`:
1. `n` has a current hardware row (rule 1 of Section 5.2), and, if `j` has demand, `memory_total_bytes` is not NULL;
2. `os(n)` and `arch(n)` match `j` where given (rule 2);
3. if `j` has demand, `w.checks_resources = true` (rule 3);
4. if `j` has demand, memory is configured (Section 5.1) and `d_mem <= memory_total(n) - reserve(n)` (rule 4 with `reserved_mem(n) = 0`), with the integer arithmetic of Section 5.2.

**One definition, two evaluations.** The Go domain function is the reference: it returns `holdable` and, when false, the reason and `detail`. SQL evaluates only the boolean (in the candidate reads and the sweeper's selection) and returns no reason; the reserve expression in SQL is `GREATEST(min_mb::bigint * 1048576, ceil(total_bytes * pct / 100.0))` (the cast is required: as `int4`, `min_mb * 1048576` overflows from 2048 MiB) rounded up to MiB, the total floored to MiB, matching Section 5.2. The reason is computed in Go, only for jobs being marked. A planned conformance test (`TestConformance_Holdable_SQLMatchesDomain`) compares the SQL boolean with the Go function over random hardware, workers and requirements in both backends, including exact fit and 1 MiB over.

**Memory not configured.** If the coordinator runs without the memory settings (for example restarted without them while demand jobs wait), every demand job is not holdable with reason `not_configured`. Rule 1 of Section 5.2 already refuses demand in that case (Section 5.1). Raising the reserve at restart can likewise turn waiting jobs unplaceable; they fail after the limit unless the setting is restored.

A job with requirements is **unplaceable** when `holdable(j)` is false. Consequences of the definition:

- **Hardware totals, not free memory.** No telemetry value, reservation, active attempt or cool-down enters `holdable`. These change by the second and make a job *blocked now*, not unplaceable (Section 3.5).
- **Stale telemetry** does not count against a node: a node whose telemetry is stale still makes `j` holdable if its hardware row fits. Staleness is "unknown, never unhealthy" (row A6) and ends with the next report; rule 5 already keeps demand jobs off such a node meanwhile. [Decided: OV-14c]
- **Liveness and resources are separate signals** [Decided: OV-14c, owner clarification 2026-12-03]. The heartbeat establishes that a machine is live (presence, above); telemetry establishes what resources it has free. A live machine with stale telemetry is not classified as incapable: it still counts towards `holdable(j)`. It receives no reservation based on stale capacity data: **rule 5 of Section 5.2** refuses every job with demand unless the node has fresh telemetry (`expires_at > now`) with `memory_available` not NULL, and every path that reserves or claims a demand job runs rule 5 (Section 5.4; the own arm relies on the reservation, which rule 5 passed). Rule 5 does not apply to zero-demand jobs (`os`/`arch` only), which reserve no capacity.
- **A node with no present worker** does not count: its hardware row stays in the database after its workers stop, but no worker could run the job there. A worker that restarts within `MINICLOUD_WORKER_TIMEOUT` (heartbeat-based) does not interrupt presence. [Decided: OV-14c]
- **Legacy workers** (no node) and V2-3 workers registered with `checks_resources = false` never satisfy a demand job; legacy workers never satisfy an `os`/`arch` job either (rule 1). A cluster of only legacy workers therefore marks every job with requirements unplaceable at submit, with reason `no_node`, and fails it after the limit.
- **Same predicate as the batch filter.** The static candidate filter of Section 3.5 (option B') is `holdable(j)`, evaluated in SQL in the candidate read. Placement never reads the unplaceable columns below; they report, they do not decide.
- **Holdable is not admissible** (EGM review fix-round-1 blocker). `holdable` compares demand with `memory_total - reserve`; admission rule 5 compares it with `memory_available - reserve - recent`, and `memory_available` is always below the total (kernel, the worker itself, page cache in a cgroup). A job whose demand lies between the two is holdable for ever and admitted never: it is never marked, never declined, never capped, and passes the batch filter, so `B` such jobs would stall their type for good, reopening T-D6. Section 6.1.3 therefore bounds these jobs with the same limit (reason `not_admitted`) [Decided: OV-14e].

#### 6.1.2 The reason

The check computes the first failing stage over the present workers of the type, narrowing the set at each stage:

| Order | `reason` | Stage fails when | `detail` example (at most 256 bytes) |
|---|---|---|---|
| 0 | `not_configured` | The job has demand and the memory settings are not configured. | `memory settings are not configured on the coordinator` |
| 1 | `no_node` | No present worker for `t` has a node with a current hardware row (and, for a demand job, `checks_resources = true`). | `no worker for task type sha256_loop reports node hardware and checks resources` |
| 2 | `os` | None of those nodes has `os = j.os`. | `needs os windows; present nodes report linux, darwin` |
| 3 | `arch` | None of the remaining nodes has `arch = j.arch`. | `needs arch arm64; matching nodes report amd64` |
| 4 | `memory` | None of the remaining nodes passes item 4 of Section 6.1.1; a NULL memory total fails here, not at stage 1. | `needs 65536 MiB; largest matching node offers 14000 MiB after its reserve` |

`detail` lists at most four distinct values, sorted, and is built only from bounded, validated values (`os`/`arch` match `^[a-z0-9_]{1,32}$`, task types are validated at registration), so it carries no client-controlled free text.

#### 6.1.3 The timer

- **First observation.** `jobs.unplaceable_since` is set to database time (`clock_timestamp()`) by the first check that finds `holdable(j)` false: the submit transaction, or a later sweeper tick if the job was holdable at submit and the fitting machine left. The same check sets `unplaceable_reason` and `unplaceable_detail`, so the 201 reply and `GET /v1/jobs/{id}` show the reason at once, as the owner asked. A reason change refreshes the two columns and writes no event.
- **Episode start, after a delay** [Decided: OV-14b]. A sweeper tick starts the episode when `unplaceable_episode_at IS NULL`, `unplaceable_since <= now - MINICLOUD_WORKER_TIMEOUT`, and `holdable(j)` is still false under the row lock: it sets `jobs.unplaceable_episode_at` to database time and writes the one `JOB_UNPLACEABLE` event of the episode. Submit writes no event. Every check between the first observation and the episode start found the job unholdable, because a holdable result clears the columns (next item). So a worker whose heartbeat is late for less than one `MINICLOUD_WORKER_TIMEOUT` writes no event for its dependent jobs. The delay is one `MINICLOUD_WORKER_TIMEOUT` measured on database time; the sweeper sees it up to one sweeper interval late.
- **Reset** [Decided: OV-14a]. When a check finds `holdable(j)` true, it clears `unplaceable_since`, `unplaceable_reason`, `unplaceable_detail` and `unplaceable_episode_at`. This ends the episode, or a pending one before its event. If the machine leaves again, a new first observation starts a new delay and the full limit. A claim (own arm, fallback arms, `fifo_pull`, `DispatchJob`) also clears the four columns, so a job that runs never shows a stale reason.
- **Timer start: the first observation, not the episode start** [Decided: orchestrator, 2026-12-03, as this ADR proposed]. The limit counts from `unplaceable_since`. Reasons: (1) the owner's limit is how long a job may stay unplaceable, and the job is unplaceable from the first observation. The delay only filters heartbeat noise out of the event log, so it should not lengthen the wait by one `MINICLOUD_WORKER_TIMEOUT`. (2) `fails_at` is fixed at submit, so the 201 reply and every later `GET` show the same deadline; counting from the episode start would move it once, 10 s into the job's life. (3) The reset already protects jobs from flaps, because a holdable result clears `unplaceable_since`; counting from the episode start would add no protection.
- **Deadline.** A waiting job is failed when `unplaceable_since <= now - MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT`, its episode has started (`unplaceable_episode_at IS NOT NULL`), **and** `holdable(j)` is still false when re-evaluated under its row lock. A machine that fits and is present at that moment saves the job, so a machine that joins before the limit always runs it (subject to admission, like any job). Because the episode must have started first, a failure is always preceded by its `JOB_UNPLACEABLE` event. If `MINICLOUD_WORKER_TIMEOUT` is longer than the limit, the job therefore fails at the episode start, one `MINICLOUD_WORKER_TIMEOUT` after the first observation. The step order in Section 6.1.4 (start episodes, then fail) lets one tick do both.
- **Holdable but never admitted** [Decided: OV-14e and its owner clarification, 2026-12-03; mechanism Proposed]. `not_admitted` means the coordinator's admission check (rules 1 to 6 of Section 5.2) never passed for a job that is holdable, so the job was never offered to any machine: never reserved and never claimed. It is timed over the continuous never-admitted period, which `waiting_since` measures. Its reason is distinct from `unplaceable` (no present machine could hold the job at all) and from `declined_cap` (machines were offered the job and refused it); Section 6.1.7 lists all three. A new column `jobs.waiting_since` is set to database time when a job with requirements becomes waiting (submit, decline requeue, retry) and on every reservation or claim of it (admission passed, so the job is making progress). A waiting job with requirements whose `waiting_since <= now - limit` and which is holdable is failed with reason `not_admitted` and detail `not admitted on any present machine for <limit>`. This bounds the B1 stall of Section 6.1.1 and limit L-1 by the same setting; with limit `0` the stall is unbounded, which the owner accepts by choosing `0`. No delay and no episode apply: the job is holdable, so no `JOB_UNPLACEABLE` is written, and the `JOB_FAILED` event carries the reason.
- **Limit `0`.** The job is still marked and the event still written; it is never failed. `JOB_UNPLACEABLE` then has `timeout_s: 0` and no `fails_at`.
- **Blocked-now jobs that are admitted from time to time** [Decided: OV-14d]: no extra limit. Each reservation or claim moves `waiting_since`, so the `not_admitted` limit does not fire; only declines are capped (Section 7.2).
- **Placement limits are not execution limits** [Decided: OV-14d, owner clarification 2026-12-03]. The unplaceable limit, the `not_admitted` limit and the refusal cap bound how long a job may wait for, or be refused by, a machine. Limits on execution time are a separate policy. This ADR introduces no execution timeout; the existing per-job `timeout_seconds` (default 60, valid 1 to 86400, `internal/api/handlers.go`) is unchanged and is not read by any rule here.
- **Cancel** leaves the columns as they are; the job view shows `unplaceable` only while the job is `QUEUED` or `RETRYING`, or when it is `FAILED` with reason `unplaceable` or `not_admitted`.
- **Precision.** A job fails up to one sweeper interval (default 5 s) after its deadline; a machine that joins is seen by the next tick or the next pass, whichever comes first.
- **Rollback.** A v1.2.0 coordinator does not read or clear the columns; Section 9.3 covers the roll-forward case.

#### 6.1.4 Where the check runs, and its cost

| Where | What | Cost |
|---|---|---|
| Submit (`POST /v1/jobs`), jobs with requirements only | Inside the submit transaction, after the insert: evaluate `holdable(j)` and, if false, the reason; set the three columns. No `JOB_UNPLACEABLE` event: the sweeper writes it when the episode starts (Section 6.1.3). The 201 reply is the job view, so it carries the `unplaceable` field (Section 10). | One read query over present workers joined to their nodes' current hardware rows; no lock on `workers` or `nodes`. Jobs without requirements run no extra query. |
| Lease sweeper, every tick (`MINICLOUD_SWEEPER_INTERVAL`, default 5 s), under both dispatch policies | New repository calls after `SweepExpiredLeases`, in their own transactions, in the existing sweeper pattern (`internal/storage/postgres/leases.go`): read up to `domain.DefaultSweepBatchSize` candidate IDs without locks, oldest checked first; then per job, under `lock_timeout`, `SELECT ... FOR UPDATE SKIP LOCKED` with a `state IN ('QUEUED','RETRYING')` re-check, evaluate in Go, and write only if a value changes (`IS DISTINCT FROM`). Step 1, marking: record a first observation (set the three columns), start an episode once the delay has passed (set `unplaceable_episode_at`, write `JOB_UNPLACEABLE`), refresh reason/detail without an event, or clear all four columns. Step 2, deadline: fail per Section 6.1.3 and 6.1.5. **Errors** from these calls are logged and do not mark the tick failed, so they never open the outage grace window that suppresses lease reaping. **Both steps are skipped while the sweeper's grace state suppresses sweeping** (`SweepGraceState`, startup grace 30 s by default), because after a restart every heartbeat is stale until workers report again, and every job would otherwise be marked `no_node`. In memory: the same steps under the repository mutex. | Per tick at most `DefaultSweepBatchSize` jobs per step; the holdable work per job grows with present node-attached workers; not measured (S-4). Reads through `idx_jobs_waiting_requirements` (Section 9.1). |
| Assignment pass | Not used for this check. | — |

**Why the sweeper and not the pass.** The pass stops reading a type when no worker is eligible for it (early exit, Section 3.5), which is exactly when its jobs may be unplaceable, and it does not run under `fifo_pull`. The sweeper already runs every time-limit rule (leases), under both policies. Both steps lock one job row at a time with `SKIP LOCKED`: a row held by a pass, claim or cancel is skipped this tick and picked up later, and the state re-check means a concurrent claim or cancel wins.

#### 6.1.5 The `FAILED` transition

- **Edges.** `QUEUED -> FAILED` is **new**; `RETRYING -> FAILED` exists (`internal/domain/transition.go`). `docs/state-machine.md` Sections 2 and 3 gain the edge and its meaning ("unplaceable after the time limit"); ADR-0015 gains a second, non-attempt cause of `FAILED` (AM-11).
- **Writes, one transaction** (lock order `jobs -> job_events`): `jobs.state = 'FAILED'`, `updated_at = now`, and, as the cancel path does (`CancelJob`), `not_before`, `assigned_worker_id`, `assigned_at`, `assignment_expires_at` and `assigned_node_id` set to NULL, because `chk_jobs_assignment_shape` (migration 000005) allows assignment columns only on waiting jobs and a stale reservation can remain (for example after a switch to `fifo_pull`); the unplaceable columns kept so the view still shows why; for `not_admitted`, whose columns are NULL until then (the job is holdable), the same transaction sets `unplaceable_since = waiting_since`, `unplaceable_reason = 'not_admitted'` and `unplaceable_detail = 'not admitted on any present machine for <limit>'`, and leaves `unplaceable_episode_at` NULL (no episode; `chk_jobs_unplaceable` needs the three columns all set), so the view's `since` is the start of the never-admitted period and `fails_at` (`since` + the limit) is not after the failure time; no attempt row is created or changed (a `RETRYING` job's last attempt is already terminal); no `results` row, as on the sweeper's exhausted path; event `JOB_FAILED {reason, unplaceable_reason, detail, unplaceable_since, timeout_s}` with `reason` `"unplaceable"` or `"not_admitted"` (for `not_admitted`, `unplaceable_reason` is `"not_admitted"` and `unplaceable_since` is `waiting_since`) with `from_state`/`to_state` and no `attempt_id`, database time. This changes the shape of `JOB_FAILED` details (today `{attempt_no, error, error_class}`); `docs/state-machine.md` records both shapes.
- **No retry is used and none is left.** The budget is not involved: the failure is not an attempt outcome, so ADR-0015's failure classes do not apply.
- **Cancel wins** a race: the deadline step re-checks state under the row lock and skips a job that is no longer `QUEUED` or `RETRYING`.

#### 6.1.6 The owner's answers on the OV-14 details

[Decided: owner, 2026-12-03, rows A17 and A18; the timer start, which the owner left to this ADR, Decided by the orchestrator, 2026-12-03]

| ID | Question | Answer | Why it matters |
|---|---|---|---|
| OV-14a | Does the timer reset when a fitting machine appears and then leaves? | **Reset**: each episode gets the full limit. | Without reset, a job whose machine is up 50 minutes, then down, then up again could fail moments into the second outage. With reset, a machine that flaps faster than the limit keeps the job waiting indefinitely; it is not lost, because the job runs whenever that machine is present and admits it. |
| OV-14b | "One `JOB_UNPLACEABLE` event": one per job, or one per episode? | **One per episode, with a delay**: an episode starts after one `MINICLOUD_WORKER_TIMEOUT` of being unholdable; a reason change within an episode writes no event. | One per job hides a second episode from the event log. Without the delay, one late heartbeat on the only fitting worker would end and restart an episode for every dependent job. |
| — | Does the timer start at the first unholdable observation or at the episode start? | **First observation** [Decided: orchestrator, 2026-12-03] (Section 6.1.3). | The limit is not lengthened by the delay, and `fails_at` does not move after submit. |
| OV-14c | What counts as a current machine | Hardware row plus a present worker (heartbeat-based); stale telemetry does not disqualify. | Counting only nodes with fresh telemetry would fail jobs during ordinary 30 s telemetry gaps. A node whose telemetry stops for good while its worker keeps heartbeating keeps a demand job holdable but never admitted; OV-14e bounds that job. |
| OV-14d | Blocked-now jobs that are admitted from time to time | **No extra limit**: a job that is reserved or claimed now and then (so `waiting_since` moves) waits; only declines are capped (Section 7.2). | The owner's limit covers "no current machine can hold" only. |
| OV-14e | Holdable but never admitted (Section 6.1.1, the review blocker) | **Same limit, reason `not_admitted`**, counted by `waiting_since` (Section 6.1.3). | Without it, `B` such jobs stall their type for good (T-D6 reopened). |

#### 6.1.7 The three terminal placement reasons

[Decided: owner clarification of OV-14e, 2026-12-03; A4; OV-2; OV-14. Mechanisms Proposed.] Each ends the job `FAILED`, uses no retry, and is a separate `JOB_FAILED` reason.

| `JOB_FAILED` reason | What triggers it | Clock or counter that governs it |
|---|---|---|
| `unplaceable` | No present machine can hold the job: `holdable(j)` is false (hardware totals, `os`/`arch`, a present worker; Section 6.1.1), and still false under the row lock at the deadline. | Clock `unplaceable_since` (first unholdable observation; reset when the job becomes holdable or is claimed) against `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT`; the episode must have started (`unplaceable_episode_at`, one `MINICLOUD_WORKER_TIMEOUT` after the first observation). Checked by the sweeper (Section 6.1.3). |
| `not_admitted` | The job is holdable, but the coordinator's admission check never passed, so it was never offered to any machine (never reserved, never claimed). | Clock `waiting_since` (set when the job becomes waiting, moved by every reservation or claim) against `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT`. Checked by the sweeper (Section 6.1.3). |
| `declined_cap` | Machines were offered the job and refused it: the job's decline count reaches the cap. | Counter: the job's `DECLINED` attempts against `MINICLOUD_PLACEMENT_MAX_DECLINES` (default 5). Checked in the decline transaction (Section 7.2). |

With the limit `0`, `unplaceable` and `not_admitted` never fire; `declined_cap` does not depend on the limit.

## 7. Worker decline (D-1)

The six questions of ADR-0022 Section 16 item D-1, in their order, answered inside the owner's package (A4) as amended by OV-8 (row A10).

### 7.1 Q1: state and endpoint

[Proposed; the names are OV-5, kept by the orchestrator 2026-12-03 (row A15)]

| Choice | Options | Recommendation |
|---|---|---|
| Attempt state | (a) new attempt state `DECLINED`; (b) reuse `CANCELLED` with a reason; (c) delete the attempt row | **(a)**. (b) puts a `CANCELLED` attempt on a job nobody cancelled. (c) breaks invariant 1 (each execution keeps its attempt ID and number) and erases the audit. `DECLINED` is terminal for the attempt and not active: `idx_attempts_active_per_job`, `worker_capacity` and `reserved(n)` ignore it. |
| Job transition | (a) new edge `RUNNING -> QUEUED`; (b) existing `RUNNING -> RETRYING` with `not_before = now` | **(a)**. The owner said "requeued". `RETRYING` means "an attempt failed" and writes `JOB_RETRYING`; clients would read a decline as a failure. `chk_jobs_state` already allows `QUEUED`. |
| Job in `CANCEL_REQUESTED` | — | Decline moves it `CANCEL_REQUESTED -> CANCELLED` (existing edge); event `JOB_CANCELLED {resolved_by: "worker_declined"}`. Cancel wins (ADR-0017 INV-8). |
| Endpoint | (a) new `POST /v1/jobs/{id}/attempts/{attempt_id}/decline`; (b) a new field on `/result` | **(a)**. With (b), a coordinator that does not know the field reads the decline as an ordinary result (`exit_code` defaults to 0): a recorded success for a job that never ran. A new endpoint fails with 404 on an old coordinator. |
| Poll-time live values | Worker sends a live sample in each poll; claims use it, so declines become rare | **Deferred.** A4 decided the decline path. Poll-time values can be added later, additively, if `s6` shows a high decline rate. |

**Writes in the decline transaction** (lock order `jobs -> attempts -> job_events`, the order `CommitAttempt` uses; no `workers` or `nodes` lock):

| Row | Requeue case | Cap case (Section 7.2) | Cancel-requested case |
|---|---|---|---|
| `attempts` | `state = 'DECLINED'`, `decline_reason = <reason>`, `finished_at = now`, `error = 'declined: <reason>'`; `error_class`, `exit_code`, `output` stay NULL | same | same |
| `jobs` | `state = 'QUEUED'`, `not_before = NULL`, `updated_at = now`; `current_attempt_id` keeps pointing at the declined attempt until the next claim replaces it (as after a failure); `assignment_lapses` unchanged (it was reset at claim) | `state = 'FAILED'`, `updated_at = now` | `state = 'CANCELLED'`, `updated_at = now` |
| `results` | none | none (as the sweeper's exhausted path, which writes no `results` row) | none |
| `job_events`, in order | `JOB_DECLINED` | `JOB_DECLINED`, then `JOB_FAILED {reason: "declined_cap", declines, last_reason}` | `JOB_DECLINED`, then `JOB_CANCELLED {resolved_by: "worker_declined"}` |

**Endpoint contract:**

```
POST /v1/jobs/{id}/attempts/{attempt_id}/decline
{ "lease_token": "...", "worker_id": "...", "reason": "memory" | "probe_unknown" | "container_unavailable" }
```

- Authorisation exactly as `/result`: current attempt, `RUNNING`, owned by `worker_id` (else 403 `WORKER_MISMATCH`), matching lease token; allowed while `RUNNING` even past `lease_expires_at` (ADR-0014 accept-until-swept).
- Rejections follow the existing 409 order of `docs/protocol.md` section 6.3, unchanged: `JOB_ALREADY_TERMINAL`, then `LEASE_EXPIRED`, then `STALE_ATTEMPT_REJECTED`. As on `/result`, a decline on an already terminal job closes a still-`RUNNING` current attempt (`CANCELLED` if the job is `CANCELLED`, else `LOST`) through the same code path as `/result` and writes `DIAGNOSTIC_LATE_RESULT`; any other rejection writes nothing.
- A repeated decline after a lost response finds the attempt `DECLINED`: 409 `STALE_ATTEMPT_REJECTED` while the job is queued again, or 409 `JOB_ALREADY_TERMINAL` if the decline hit the cap or cancelled the job. The worker treats every 409 as final: it frees the slot and reports nothing, which matches the state after a decline.
- A decline of a job without `memory_mb` (or `container_unavailable` on a non-`container` attempt, ADR-0024 AM-1 / V3-2g) is rejected with 409 `DECLINE_NOT_ALLOWED` and writes nothing, so a buggy or rogue worker cannot spend the cap of a zero-demand or mismatched job; `chk_attempts_decline_reason` also requires `node_id` when `decline_reason = 'memory'`.
- 200 returns the job view. A malformed body is 400 `MALFORMED_JSON`; an unknown `reason` is 400 `INVALID_REQUEST`; the body limit, strict JSON (OD-27) and identifier checks of the other attempt routes apply.

### 7.2 Q2: retry budget, backoff, cool-down and the refusal cap

- **No retry used** [Decided: A4; mechanism Proposed]. `attempt_no` still increases (invariant 1). **Used attempts** = `attempt_no` minus the number of `DECLINED` attempts of the job. Both the budget test and the backoff use the used count: `ResolveFailure` and `ComputeBackoff` keep their signatures, and their call sites (Section 1.2) pass the used count. Otherwise a job declined four times and then failed once would wait as if on its fifth try.
- **Cool-down** [Decided: A4 "skipped for that job during a cool-down", scope amended by OV-8 (row A10), owner 2026-12-03; mechanism Proposed]. Let `D(j)` be the `DECLINED` attempts of job `j` with `finished_at > now - MINICLOUD_PLACEMENT_DECLINE_COOLDOWN`. Rule 6 refuses worker `w` on node `n` for `j` when `D(j)` contains:
  - an attempt with `decline_reason = 'memory'` and `node_id = n`: the **whole node** is skipped, every worker on it, because resources belong to the node (ADR-0022 Section 7.1);
  - an attempt with `decline_reason = 'probe_unknown'` or `'container_unavailable'` (ADR-0024 AM-1) and `worker_id = w`: **only that worker** is skipped, because the failure is in that worker's probe or container runtime, not in the machine's memory capacity.

  A `memory` decline always has a node: only a worker with `checks_resources = true`, which requires a node (Section 7.5), receives demand jobs, and the claim snapshots `attempts.node_id`. Derived from attempt rows: no new table, no counter that can drift. Enforced by rule 6 in every path of Section 5.4. A worker that moved to another node since its decline is judged by the node it is on now.
- **Settings** [Decided: OV-1, OV-2, owner 2026-12-03, as settings with these starting defaults, not measured values; ranges Decided at acceptance (merge `d6e7b7d`)]. `MINICLOUD_PLACEMENT_DECLINE_COOLDOWN`: duration, default **60 s**, valid 10 s to 1 h and at least 2 x `MINICLOUD_NODE_TELEMETRY_INTERVAL` (so the coordinator sees at least one new sample before the node is offered the job again). `MINICLOUD_PLACEMENT_MAX_DECLINES`: integer, default **5**, valid 1 to 20. An invalid value is a startup error naming the key.
- **Refusal cap** [Decided: A4; mechanism Proposed]. When this decline makes the job's `DECLINED` count reach `MINICLOUD_PLACEMENT_MAX_DECLINES`, the job goes `RUNNING -> FAILED` (existing edge) with the writes of Section 7.1. A new terminal job state `UNPLACEABLE` was weighed and rejected: a new `chk_jobs_state` value and FSM state, client code that lists states breaks, and a v1.2.0 coordinator would read an unknown state after rollback.
- **Two ways a job ends as unplaceable** [Decided: A4 and OV-14; mechanisms Proposed]. The cap can only count declines, and a worker can only decline a job it was given. A job that no current machine can hold is never given to a worker (Section 3.5), so it is never declined and never capped; Section 6.1 ends it instead, after the time limit, with `JOB_FAILED {reason: "unplaceable"}`. The two reasons stay distinct: `declined_cap` (machines that should fit kept refusing) and `unplaceable` (no machine could hold it).
- **A worker that declines everything** cannot take the same job again during the cool-down; other workers get it; the cap bounds the total. Zero-demand jobs are never declined (Section 7.5).

### 7.3 Q3: releasing node demand, and the event

- The decline sets the attempt `DECLINED`; `reserved(n)` sums only `PENDING`/`RUNNING` attempts, so the demand is released in that transaction. No separate release step exists that could be skipped. [Proposed; derivation Decided: ADR-0022 Section 7.5 (accepted design)]
- The requeued job has no reservation, so it holds no job demand until the pass reserves it again, after admission. [Proposed]
- New event type `JOB_DECLINED` in `internal/domain/events.go`, details `{attempt_id, attempt_no, worker_id, node_id, reason, cooldown_scope ("node" or "worker"), declines, cooldown_until, from_state, to_state}`, all bounded values. [Proposed; OV-5]

### 7.4 Q4: slots (ADR-0019) and lapses and fallback (ADR-0020)

[Proposed]

- **Slot.** The worker declines inside `ExecuteAndReport`, before executing, so `runAttempt`'s single deferred release frees the slot when the decline call returns. No new release site (ADR-0019 Section 2.3). In the database, `A(w)` drops by one in the decline transaction.
- **Not a lapse.** A decline does not change `assignment_lapses` and does not count toward `MINICLOUD_ASSIGNMENT_MAX_LAPSES`. A lapse means the worker did not come; a decline means it came and the machine could not take the job. The lapses arm widens the set of workers that may claim; after a decline the set must narrow.
- **Fallback arms** apply rule 6 and admission (Section 3.6), so a declining worker cannot take the job back through fallback during its cool-down.
- **Re-offer at once** is prevented by rule 6 in the pass and in every claim path.

### 7.5 Q5: what the worker checks, with which inputs and settings

[Proposed; "the worker makes the final decision" is Decided: A5]

- **Only jobs with demand are checked.** A job without `memory_mb` is never declined. `os` and `arch` are not re-checked: the coordinator compared them with the hardware row this worker's own binary reported.
- **Input.** A live call to the platform probe's `Telemetry` (`internal/platform/probe.go` interface `Probe`), the same source as the telemetry reports. The `Agent` owns a second probe instance for this (created with its existing `newProbe` seam), used by attempt goroutines under a mutex, because the node goroutine's probe is owned by that goroutine alone.
- **Settings.** The coordinator sends what it used, in the assignment: `resource_check: {memory_reserve_mb, telemetry_interval_ms}`. The worker has no resource settings, so the two sides cannot disagree by configuration. Worker-side settings (drift) and a zero margin at the worker (declines too late) were weighed and rejected.
- **Test.** `live_available_mb - memory_reserve_mb - own_recent_mb >= memory_mb`, where `own_recent_mb` is the demand of this worker's other attempts claimed within one `telemetry_interval_ms` (a worker with several slots may have just started jobs that have not allocated yet). Same domain function as the coordinator.
- **Reason.** A nil `memory_available_bytes` or a probe error gives `probe_unknown` (cool-down on this worker only); a failed test gives `memory` (cool-down on the node).
- **When.** After the renewal goroutine starts (so the lease cannot lapse during the call) and before the executor runs.
- **Decline delivery.** Retried on 5xx and network errors with the existing result-delivery budget and backoff (`deliverResult`). A 404 whose MiniCloud error code is in the worker's existing `recognizedNotFound` set means the job or attempt is gone: stop, as for `/result`. Any other 404, or a 405, means the coordinator has no decline endpoint (it was rolled back while the attempt was in flight): report a `TRANSIENT` failure on `/result` with error "declined: coordinator has no decline endpoint" rather than run a job the machine cannot hold. This uses one retry, the cost of the rollback.
- **Old workers.** A v1.2.0 worker cannot decline. A worker is eligible for demand jobs only if it registered with `"checks_resources": true` (new optional boolean, the `executes_concurrently` pattern of ADR-0020 Section 2.6; absent means false). A V2-3 worker sends `true` only while it is attached to a node and its probe reports `memory_available_bytes` (not the fallback probe of non-Linux builds); otherwise it sends `false`, and every demand job on such a host is refused by the coordinator instead of declined by the worker. [Proposed; OV-9, kept by the orchestrator 2026-12-03]

### 7.6 Q6: double counting

Answered in Section 5.3 (coordinator) and Section 7.5 (worker).

## 8. `fifo_pull`

**INV-12r** (the single normative text; AM-7) [Proposed]: under `fifo_pull`, a claim takes the oldest dispatchable job (order `created_at, id`, at most `B` candidates read, statically filtered, locked one at a time) that the worker supports **and** for which rules 0 to 6 of Section 5.2 hold for that worker. It ignores assignment columns (INV-12, unchanged).

## 9. Migration `000009` and rollback

[Proposed; forward-only is Decided: ADR-0010. File (planned): internal/storage/postgres/migrations/000009_resource_placement.sql]

### 9.1 Statements, in order

1. `ALTER TABLE jobs ADD COLUMN req_memory_mb INTEGER, ADD COLUMN req_os VARCHAR(32), ADD COLUMN req_arch VARCHAR(32), ADD COLUMN assigned_node_id TEXT, ADD COLUMN unplaceable_since TIMESTAMPTZ, ADD COLUMN unplaceable_reason VARCHAR(16), ADD COLUMN unplaceable_detail VARCHAR(256), ADD COLUMN unplaceable_episode_at TIMESTAMPTZ, ADD COLUMN waiting_since TIMESTAMPTZ;` (`detail` is at most 256 characters, ASCII by construction.) All nullable, no default, no table rewrite. No CPU column (OV-15).
2. `chk_jobs_requirements`: `req_memory_mb` NULL or > 0; `req_os`/`req_arch` NULL or `~ '^[a-z0-9_]{1,32}$'`. `chk_jobs_unplaceable`: the three unplaceable columns are all NULL or all set, `unplaceable_episode_at` is NULL when they are NULL (the episode delay, Section 6.1.3), and `unplaceable_reason IN ('not_configured','no_node','os','arch','memory','not_admitted')`. Each `NOT VALID`, then `VALIDATE` (every existing row is NULL), the pattern of migrations 000003 to 000008.
3. `fk_jobs_assigned_node` `REFERENCES nodes(id) ON DELETE RESTRICT NOT VALID`, then `VALIDATE`. `nodes.id` is `TEXT` (migration 000007), so the types match.
4. `ALTER TABLE attempts ADD COLUMN node_id TEXT, ADD COLUMN demand_memory_mb INTEGER, ADD COLUMN decline_reason VARCHAR(16);` with `chk_attempts_demand` (NULL or > 0), `chk_attempts_decline_reason` (`decline_reason` NULL or `IN ('memory','probe_unknown')`, set exactly when `state = 'DECLINED'`, and `node_id` not NULL when it is `'memory'`) and `fk_attempts_node` (`RESTRICT`), each `NOT VALID` then `VALIDATE`.
5. Replace `chk_attempts_state`: drop it and add it again with `'DECLINED'`, `NOT VALID`, then `VALIDATE`.
6. `ALTER TABLE workers ADD COLUMN checks_resources BOOLEAN NOT NULL DEFAULT false;` (constant default: no rewrite on PostgreSQL 16; the 000006 pattern).
7. Indexes (plain `CREATE INDEX` inside the migration transaction, as earlier migrations do):
   - `idx_attempts_node_active ON attempts (node_id, started_at) WHERE node_id IS NOT NULL AND state IN ('PENDING','RUNNING')` — `reserved` and `recent`.
   - `idx_jobs_assigned_node ON jobs (assigned_node_id) WHERE assigned_node_id IS NOT NULL` — the reservation half of `reserved`.
   - `idx_attempts_declined ON attempts (job_id, finished_at) WHERE state = 'DECLINED'` — decline count and both cool-down scopes (OV-8). A job has at most `MINICLOUD_PLACEMENT_MAX_DECLINES` (at most 20) such rows, so matching `node_id` (after `memory`) or `worker_id` (after `probe_unknown`) is a filter over those few rows, and one index serves both scopes.
   - `idx_jobs_waiting_requirements ON jobs (created_at, id) WHERE state IN ('QUEUED','RETRYING') AND (req_memory_mb IS NOT NULL OR req_os IS NOT NULL OR req_arch IS NOT NULL)` — the sweeper's unplaceable check (Section 6.1.4) and the static candidate filter. Its predicate uses only immutable requirement columns and the state, so it stays small: jobs without requirements never enter it. The episode delay needs no index of its own: the sweeper's episode-start and deadline tests (`unplaceable_episode_at IS NULL`, `unplaceable_since <= ...`) filter rows already read through this index.

**Not included:**
- **No CHECK tying `assigned_node_id` to `assigned_worker_id`.** A v1.2.0 coordinator clears `assigned_worker_id` but does not know `assigned_node_id`; such a CHECK would make every v1.2.0 claim, cancel and revoke fail after a rollback. `reserved(n)` requires a live `assigned_worker_id` instead, so a stale `assigned_node_id` counts nothing.
- **No index on `node_telemetry.expires_at`.** Admission reads telemetry by the primary key (`node_id`); no query scans by expiry. Freshness is the stored `expires_at > now`, not re-derived.
- **No `jobs.decline_count` column and no `job_declines` table.** Count and cool-down are derived from `DECLINED` attempt rows.

### 9.2 Does a v1.2.0 coordinator start on schema 9?

**Yes.** Boot: at tag `v1.2.0`, `cmd/coordinator/main.go` exits only when the current schema version is below its newest embedded migration (8); 9 is not below 8. Migrate: the v1.2.0 `migrate` command verifies the checksums of migrations 1 to 8 only (unchanged) and applies nothing. [Decided: code at `v1.2.0`, confirmed by code reading. Starting the old binary on schema 9 is designed, not executed: slice V2-3b runs it (Section 15.1).]

### 9.3 What a v1.2.0 coordinator does on schema 9 (rollback changes behaviour)

| Effect | Why | Impact |
|---|---|---|
| Jobs with requirements are placed **without** them, on any worker, never declined. | v1.2.0 does not read the columns or know the field. | A rollback drops hard constraints. `fifo_pull` does not help: v1.2.0's `fifo_pull` ignores them too. |
| New submits with `requirements` are accepted and the key ignored; the job view shows no `requirements`. | OD-27 unknown-member rule. | A client that checks the echo can tell. |
| Jobs with `DECLINED` attempts get fewer retries and longer backoff. | v1.2.0 counts `attempt_no`. | Bounded by the refusal cap. |
| `DECLINED` attempts show in `GET /v1/jobs/{id}/attempts`. | v1.2.0 reads the attempt state as a plain string (`domain.AttemptState(stateStr)` in `internal/storage/postgres/repository.go`). | A client that checks attempt states against a fixed list sees an unknown value. |
| Inserts by v1.2.0 into `jobs`, `attempts`, `workers` succeed. | New columns are nullable or defaulted; new CHECKs accept NULL; `chk_attempts_state` is a superset. | None. |
| A stale `assigned_node_id` may remain on jobs v1.2.0 touched. | v1.2.0 never clears it. | None: `reserved` ignores it without a live `assigned_worker_id`; the next reservation overwrites it. |
| Unplaceable jobs are no longer marked or failed; v1.2.0 places them anywhere, ignoring requirements. Their `unplaceable_*` columns stay as they were. `QUEUED -> FAILED` is never taken. | v1.2.0 does not read the columns. | **After rolling forward again**, a job whose `unplaceable_since` is older than the limit is failed at the first sweeper tick if it is still not holdable, although the rollback, not the cluster, made it wait. **Operator step before rolling forward**, if the rollback lasted longer than a small part of the limit: `UPDATE jobs SET unplaceable_since = NULL, unplaceable_reason = NULL, unplaceable_detail = NULL, unplaceable_episode_at = NULL, waiting_since = now() WHERE state IN ('QUEUED','RETRYING') AND (unplaceable_since IS NOT NULL OR waiting_since IS NOT NULL)`; the next tick re-marks and restarts the timers (a new episode, with its event, after the delay), and failed jobs keep their reason. |
| **After rolling forward again**, attempts that v1.2.0 claimed for jobs with requirements have no node or demand snapshot, so `reserved(n)` treats them as zero while they still run. | Snapshots are written only by V2-3 claims. | New demand can be admitted on top of them (rule 5 still sees their real memory use). **Operator step before rolling forward:** wait until `SELECT count(*) FROM attempts a JOIN jobs j ON j.id = a.job_id WHERE a.state = 'RUNNING' AND a.node_id IS NULL AND j.req_memory_mb IS NOT NULL` is 0, or accept the window. |

## 10. Protocol changes (all additive to `/v1`)

[Proposed]

| Where | Change |
|---|---|
| `POST /v1/jobs` | Optional `requirements` (Section 4). The 201 reply (the job view) carries `unplaceable` when the job cannot be held now (Section 6.1). |
| `GET /v1/jobs/{id}` | Echoes `requirements`. New optional member `unplaceable`, present from the first unholdable observation, while the three columns are set (also on a job that failed with reason `unplaceable` or `not_admitted`, so the view still says why; for `not_admitted`, `reason` is `not_admitted` and `since` is `waiting_since`, Section 6.1.5): `{"reason": "memory", "detail": "needs 65536 MiB; largest matching node offers 14000 MiB after its reserve", "since": "<RFC 3339>", "fails_at": "<RFC 3339>"}`; `since` is the first observation and `fails_at` = `since` + the limit, fixed until a reset (Section 6.1.3); `fails_at` is absent when the limit is `0`. Absent otherwise. A client that ignores unknown members sees no change. |
| `GET /v1/jobs/{id}/attempts` | Shows `DECLINED` attempts. |
| `POST /v1/workers/register` | Optional `checks_resources` boolean; `GET /v1/workers` shows it. |
| `POST /v1/workers/{id}/poll` (200) | `assignment.requirements` and `assignment.resource_check` when the job has demand. |
| `POST /v1/jobs/{id}/attempts/{attempt_id}/decline` | New endpoint (Section 7.1). |
| Job events | New `JOB_DECLINED`; new `JOB_UNPLACEABLE {reason, detail, since, timeout_s, fails_at}`, written once per episode by the sweeper after one `MINICLOUD_WORKER_TIMEOUT` of being unholdable, never by submit; new `resolved_by: "worker_declined"` on `JOB_CANCELLED`; new `reason: "declined_cap"`, `reason: "unplaceable"` and `reason: "not_admitted"` on `JOB_FAILED`; new `reason: "node_changed"` on `JOB_ASSIGNMENT_REVOKED`. |
| Job states | New edge `QUEUED -> FAILED` (`unplaceable` or `not_admitted` after the limit). No new state. |
| Coordinator settings | The three `MINICLOUD_RESOURCE_MEMORY_*` settings of Section 5.1. `MINICLOUD_PLACEMENT_DECLINE_COOLDOWN` (duration, default 60 s [Decided: OV-1]; valid 10 s to 1 h and at least 2 x `MINICLOUD_NODE_TELEMETRY_INTERVAL`). `MINICLOUD_PLACEMENT_MAX_DECLINES` (integer, default 5 [Decided: OV-2]; valid 1 to 20). `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` (duration, default 1 h [Decided: OV-14]; `0` = wait forever [Decided: OV-14]; otherwise valid 1 min to 168 h [Decided at acceptance (merge `d6e7b7d`): a value below a minute would fail jobs during an ordinary worker restart]). A job never fails before its episode has started, so the effective limit is at least one `MINICLOUD_WORKER_TIMEOUT` (Section 6.1.3). The defaults are starting values, not measured. An invalid value is a startup error naming the key. |
| Field limits | New rows in `docs/security/field-limits.md` for every field above. |

## 11. The flip-flop benchmark (OD-22), designed only

[Proposed; "a V2-3 benchmark measures flip-flopping, and smoothing is added only if needed" is Decided: OD-22]

**Scenario `s6` in `cmd/mcbench`** (planned). [Superseded by Section 24: built in V2-3e, `f6571a0`, and run on `cb13a81`.] One coordinator started from `-bin-dir`, real PostgreSQL, loopback only (node routes are local-only).

- **Simulated nodes and workers.** Real worker binaries on one machine all see the same `MemAvailable`, so they cannot show differing nodes. `s6` drives the protocol itself: it registers `N` nodes with fixed hardware, registers one worker per node with `node_id` and `checks_resources: true`, posts **scripted telemetry** at the coordinator-assigned interval, and runs a poll/decline/commit loop per worker that calls the **same domain function** as the worker (Section 5.2) on a **scripted live value**. The coordinator code under test is the real one.
- **Scripts.** (1) *Quiet:* free memory constant, well above the threshold. (2) *Noise below margin:* random noise of amplitude below `reserve`. (3) *Noise at the edge:* free memory oscillating around `reserve + d`. (4) *Step:* below the threshold for one interval, then back. (5) *Telemetry stops while load rises:* measures declines in the window before the sample goes stale (Section 3.3). The live value follows the script with a lag of one interval. Memory only (OV-15).
- **Workload.** Jobs with `memory_mb` sized so each node fits a known number at once; zero-demand control jobs; fixed submit rate; one run with `B` never-fitting jobs at the head of a type to check the static filter and the unplaceable marking (with a short `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT`).
- **Measures** (JSON report with the ADR-0021 environment block):
  - *Verdict flips:* how often each node's admission verdict (rules 4 and 5) for a fixed reference demand changes per minute.
  - *Placement switches:* how often the chosen node for consecutive placements of one demand class changes because a node entered or left the eligible set (not rotation). There are no ranks to measure (OV-6).
  - *Declines:* per claim, by reason; cap failures; cool-down hits.
  - *Time to placement:* submit to `RUNNING`, p50/p95/p99, demand and control jobs separately.
  - *Cost:* pass duration under backlog; time demand claims wait on the node lock; sweeper unplaceable-check duration against the number of waiting jobs with requirements.
  - *Balance:* spread of `reserved / effective capacity` across nodes.
- **Pass/fail signals** [Proposed; OV-13, kept by the orchestrator 2026-12-03; thresholds are placeholders, not measured]: smoothing is **not** needed if scripts 1 and 2 show no verdict flip and no placement switch beyond rotation, and script 3 keeps declines below 5% of claims with no cap failure for a job that fits some node. Smoothing **is** a candidate if script 2 shows any flip (margin too small for the noise) or script 3 exceeds the decline threshold. A failed signal goes to the owner with the numbers; it does not change the design by itself.
- **Real-worker run.** Real worker binaries with `sha256_loop` load and node reporting on; checks that the simulated loop matches real behaviour on one machine.

## 12. Threats, failure modes and limits

All endpoints stay unauthenticated until V3-2. [Decided: SEC-004, SEC-070]

| # | Risk | Bound or mitigation | Label |
|---|---|---|---|
| T-D1 | A rogue or buggy worker declines every demand job. | Cool-down per (job, node) after `memory`, per (job, worker) after `probe_unknown`; cap per job; zero-demand jobs cannot be declined. A rogue worker can already fail jobs through `/result` (SEC-004 class). | [Proposed] |
| T-D2 | A caller declines another worker's attempt. | Same checks as `/result`. Planned test `TestAbuse_Decline_WrongTokenOrWorker`. | [Proposed] |
| T-D3 | Fake telemetry (SEC-070; ADR-0022 T1) hides load or fakes free memory. | Telemetry only refuses; rule 5 never admits past rule 4. A fake hardware total can (ADR-0022 T1, open until V3-2). | [Decided: ADR-0022 T1; bound Proposed] |
| T-D4 | Hostile `requirements` (huge values, wrong types, unknown keys, control characters). | Section 4.1 validation; field-limit rows; planned test `TestAbuse_SubmitRequirements_Hostile`. | [Proposed] |
| T-D5 | Decline flood. | Each call needs a live attempt and its token; a repeat is rejected with 409 and writes nothing. | [Proposed] |
| T-D6 | **Head-of-type stall:** a client submits `B` jobs that fit no node, to block a type. | Static candidate filter (Section 3.5, option B'): such jobs never enter the batch. Planned test `TestProperty_BatchHeadSkipsNeverFits`. | [Proposed] |
| T-D7 | A client floods the queue with jobs that no machine can hold, to load the sweeper's check. | Each is a normal submit (same body limits); the check is one set-based statement per tick (S-4); with the default limit each job leaves after 1 h. A submit rate limit is not part of V2-3. | [Proposed] |
| L-1 | `B` blocked-now jobs fill a type's batch. | Bounded in time by load release, the cool-down, the cap, and for jobs never admitted by the unplaceable limit (`not_admitted`, OV-14e); unbounded with limit `0`. Measured by `s6`. | [Bound Decided: OV-14e; rest Proposed] |
| L-2 | Large jobs overtaken indefinitely by smaller ones of the same type. | Known limit; option C' (node hold) if `s6` shows it. | [Proposed] |
| L-3 | Node telemetry stops: up to 3 intervals of admission on an old sample, then no demand placement until the next report. | Worker check; `s6` script 5. | [Proposed] |
| L-4 | Jobs no current machine can hold wait up to the limit, then fail; with limit `0` they wait until cancelled. Blocked-now jobs that are admitted from time to time have no limit (OV-14d). A machine that flaps faster than the limit keeps a job waiting (OV-14a). Presence gaps shorter than one `MINICLOUD_WORKER_TIMEOUT` write no event (OV-14b). | Section 6.1. | [Decided: OV-14, OV-14a to OV-14e; timer start Decided (orchestrator, 2026-12-03)] |
| L-5 | Rollback to v1.2.0 drops requirements; roll-forward has a window of unsnapshotted attempts. | Section 9.3 operator step. | [Proposed] |
| S-1 | **Pass cost.** Per decision the pass adds reads of hardware, telemetry, `reserved` and cool-down for the job-independent eligible workers; worst case about `types x B x (1 + rechecks)` eligibility evaluations per pass, as today, each heavier. Early exit is kept (Section 3.5). The `holdable` candidate filter (Section 3.5) also runs per candidate read, so its cost grows with the number of waiting unplaceable jobs of the type (design critic, fix round 1). A pre-filter on `unplaceable_since IS NULL` is rejected: placement must not depend on the marking, which lags by up to one sweeper interval and is skipped under sweeper grace. | Not measured; `s6` reports pass duration under backlog, including a backlog of unplaceable jobs. The time limit bounds that backlog (1 h by default). | [Proposed] |
| S-2 | **Node lock contention.** A demand claim on node `n` waits while a pass that reserved on `n` is open (one pass duration). In a one-node setup with many workers, every demand claim waits behind the pass. Zero-demand claims never wait. | Not measured; `s6` reports claim wait time. | [Proposed] |
| S-3 | **Claim scan cost.** Fallback and `fifo_pull` claims for a worker that fits nothing do up to `B` row locks and admission checks per poll, each candidate read evaluating the `holdable` filter as in S-1. | Bounded by `B`; not measured. | [Proposed] |
| S-4 | **Unplaceable check cost.** Each sweeper tick evaluates `holdable(j)` for every waiting job with requirements: work grows with (those jobs) x (present node-attached workers). Submit adds one read for jobs with requirements. | Partial index `idx_jobs_waiting_requirements`; not measured; `s6` reports it. A per-tick row bound is the follow-up if measured. | [Proposed] |

## 13. Alternatives weighed elsewhere in this ADR

Options for each tension are in Section 3; for the margin in 5.1; double counting in 5.3; state, transition, endpoint, terminal state and poll-time values in 7.1 and 7.2; worker inputs in 7.5; schema shape in 9.1.

## 14. Proposed amendments to accepted ADRs (not applied here)

Each is applied by the slice named, as an amendment section at the end of that ADR. [Proposed]

| ID | ADR | Amendment | Slice |
|---|---|---|---|
| AM-1 | 0017 Sections 2.2, 2.3, 2.6, INV-4b | Eligibility gains rules 0 to 6 per job; S1 and INV-4b are restated over `E(t, j)` with the same guarantee; INV-4b's generator varies eligibility per job; a pass-level S1 test is added. (Option A, Decided: OV-6.) | V2-3c |
| AM-2 | 0017 Sections 2.1 (head-of-type), 2.5, INV-15 | Skip a job with no eligible worker; a job for which `holdable(j)` is false (Section 6.1.1) is not a candidate; early exit kept. | V2-3c |
| AM-3 | 0022 Section 7.3 | Stale telemetry fails closed for demand; the telemetry rule subtracts recent demand (Section 5.3). | V2-3c |
| AM-4 | 0022 Section 7.7 and Section 16 D-1 | The margin is the Section 7.7 reserve (Section 5.1, OV-3); only the memory settings are parsed in V2-3 (OV-15); the dimension-configured rule; D-1 answered by Section 7 here, with the node-scoped cool-down after `memory` (OV-8). | V2-3a |
| AM-5 | 0015 Section 2 | Budget and backoff use used attempts (`attempt_no` minus `DECLINED`); `DECLINED` is not a failure class. | V2-3d1 |
| AM-11 | 0015 Sections 1 and 2 | A second cause of `FAILED` that is not an attempt outcome: `unplaceable` after the time limit, from `QUEUED` (new edge) or `RETRYING`; no failure class, no budget use, no `results` row (Section 6.1.5). | V2-3c |
| AM-6 | 0020 Sections 2.3, 2.4 | A decline is not a lapse; fallback arms apply cool-down and admission with a bounded scan. | V2-3c |
| AM-7 | 0017 INV-12 | Sibling invariant INV-12r (Section 8). | V2-3c |
| AM-8 | 0014 Section 5 | The decline endpoint follows the accept-until-swept rule. | V2-3d1 |
| AM-9 | 0022 Section 7.3, last bullet | Legacy workers also cannot take constraint-only (`os`/`arch`) jobs. | V2-3c |
| AM-10 | 0017 INV-14 | Bounded fallback liveness counts jobs admissible for the polling worker. | V2-3c |
| AM-12 | `docs/state-machine.md` Section 6, invariants 2, 4 and 5 | Invariant 2: besides the attempt holding the lease, the unplaceable deadline (Section 6.1.5) and the refusal cap (Section 7.2) move a job to `FAILED` without an attempt outcome: the deadline involves no attempt, and the cap runs inside the decline of the active `RUNNING` attempt (which becomes `DECLINED`, not failed). Invariant 4: those two failures write no `results` row; the terminal outcome is the job state plus the `JOB_FAILED` event. Invariant 5: `max_attempts` bounds **used** attempts (Section 7.2); a job can have up to `max_attempts + MINICLOUD_PLACEMENT_MAX_DECLINES` attempt rows. | V2-3c (invariant 2 and 4, unplaceable), V2-3d1 (invariant 2 and 4, cap; invariant 5) |
| Docs | `docs/state-machine.md`, `docs/protocol.md`, `docs/schema.md`, `docs/security/field-limits.md` | `RUNNING -> QUEUED`, `QUEUED -> FAILED`, `DECLINED`, `JOB_DECLINED`, `JOB_UNPLACEABLE`; the `unplaceable` job-view member; protocol, schema and field-limit rows. | the slice that ships each change |

## 15. Implementation slices

Builder: Claude Code for every slice, as AGENTS.md section 7 assigns (each touches the migration, repository, locking or state machine), except the config parsing of V2-3a and the field-limit and docs rows, which may go to Gemini. Each slice needs an owner-approved task entry, the full gates of AGENTS.md section 6 with PASS/SKIP/FAIL counts, and a mutation proof for every new guard (break the code in a throwaway worktree, show the test fails, restore). Conformance tests run against both repositories. [Proposed]

| Order | Slice | Owner values needed first | Scope |
|---|---|---|---|
| 1 | **V2-3a** domain and config | OV-5 (accepted ADR) | Requirement type and validation (memory, `os`, `arch`); `DECLINED` and the decline reasons; `JOB_DECLINED`, `JOB_UNPLACEABLE`; edges `RUNNING -> QUEUED` and `QUEUED -> FAILED`; used-attempts function; the admission decision function (rules 1 to 6, recent demand, rounding); the `holdable` decision and reason function (Section 6.1); parsing of the memory, cool-down, cap and unplaceable-timeout settings; AM-4. No storage, no API. |
| 2 | **V2-3b** migration and snapshots | OV-9 (accepted ADR) | Migration `000009`; both repositories store requirements, `checks_resources` and `decline_reason`, snapshot `attempts.node_id` and demand at claim (and in `DispatchJob`), `jobs.assigned_node_id` at reservation; `reserved` and `recent` derivation. Placement unchanged. |
| 3 | **V2-3c** admission and unplaceable jobs | OV-7, OV-10 (accepted ADR) | Rules 0 to 6 and the `holdable` candidate filter in the pass, own arm (node check), fallback arms and `fifo_pull` (bounded scan); node locks; node- and worker-scoped cool-down predicate; the unplaceable check at submit (storage half) and in the sweeper, the episode delay, the timer and the `QUEUED -> FAILED` path; claims clear the unplaceable columns; AM-1, AM-2, AM-3, AM-6, AM-7, AM-9, AM-10, AM-11, AM-12 (unplaceable part). |
| 4 | **V2-3d1** decline in storage | — | Repository `DeclineAttempt` (both backends) with the Section 7.1 writes; used attempts at the budget and backoff sites; cap; AM-5, AM-8, AM-12 (cap and invariant 5). |
| 5 | **V2-3d2** API, worker and docs | — | Submit and job-view `requirements` and `unplaceable`; register `checks_resources`; poll `requirements` and `resource_check`; decline endpoint; worker probe, check and decline call; `docs/protocol.md`, `docs/schema.md`, `docs/state-machine.md`, `docs/security/field-limits.md`, CHANGELOG (with the OV-12 edge, Section 4.2). |
| 6 | **V2-3e** flip-flop benchmark | OV-13 (accepted ADR) | `mcbench s6` (Section 11); run it; real numbers to the owner, who decides on smoothing. [Superseded by Section 24: built in V2-3e, `f6571a0`. Superseded by Section 25: `BENCH-FIX-2`, `V2-3g`, and after-fix `s6` on `62ef868` update OV-13 to `"smoothing not needed by these signals"`; OD-22 stands.] |

Every owner value is answered (Section 16; OV-4 and OV-14a to OV-14e on 2026-12-03, rows A16 to A18). "Accepted ADR" means the value was Proposed here and became Decided when the owner merged the accepted ADR (Decided at acceptance, merge `d6e7b7d`, row A15); V2-3a and V2-3b needed only that.

### 15.1 Tests (all planned)

| Test | Guards | Slice |
|---|---|---|
| `TestAdmission_Table` (planned) | Every rule boundary: exact fit admits, 1 MiB over refuses; NULL hardware total, NULL `memory_available`, stale telemetry, missing `checks_resources`, `os`/`arch` mismatch all refuse; rounding toward refusal. | a |
| `TestAdmission_NeverAdmitsWhatStaticRefuses` (planned) | Property, 1,000 iterations: no telemetry value admits what rule 4 refuses (kills ADR-0022 mutant R11 at domain level). | a |
| `TestReserve_MaxOfMinAndPercent` (planned) | The larger of minimum and percentage applies (kills R12 at domain level). | a |
| `TestConfig_ResourceHeadroom_Validation` (planned) | Each variable at its edge and one past; partial configuration is a startup error; unset means not configured (R13). | a |
| `TestConfig_PlacementSettings_Validation` (planned) | Cool-down, cap and unplaceable-timeout ranges and defaults (60 s, 5, 1 h); timeout `0` accepted, 59 s refused; cool-down below 2 x telemetry interval refused. | a |
| `TestHoldable_Table` (planned) | Each reason stage in order (`no_node`, `os`, `arch`, `memory`); exact fit holdable, 1 MiB over not; NULL memory total not holdable; stale telemetry and full reservations do not change the verdict; legacy and `checks_resources = false` workers never satisfy demand; a busy present worker counts; `detail` within 256 bytes. | a |
| `TestUsedAttempts_BudgetAndBackoff` (planned) | N declines then one failure: retry allowed as on attempt 1, backoff equals `backoff(1)`. | a, then d1 at the four call sites |
| `TestMigration000009_FreshSchemaAndConstraints` (planned) | Columns, CHECKs (bad rows rejected, `DECLINED` accepted), FKs, indexes; last-migration pin moves to 9. | b |
| `make test-compat-v120` (planned target) | Builds `cmd/coordinator` at tag `v1.2.0` in a throwaway worktree under `~/mc-mut-claude`, migrates this worktree's test database to 9 with the new `migrate`, starts the old binary, asserts `/readyz`, runs one submit-claim-commit. Skipped without `MINICLOUD_TEST_DATABASE_URL`; not part of `make test-db`; run once per slice that changes the schema. | b |
| ADR-0022 Section 14.4 rows "Completion", "Failure", "Cancellation", "Lease expiry", "Coordinator restart", "Claim moves demand", "Live reservation blocks placement", "Re-registration (attempts)", "Re-registration (reservation)" | `reserved` derivation and snapshots (mutants R2, R3, R9). | b |
| `TestConformance_ZeroDemandWritesNoNodeColumns` (planned) | A job without requirements gets NULL node columns, and its reservation to a worker with a node is honoured. | b |
| ADR-0022 Section 14.4 rows "Atomicity", "Atomicity (PostgreSQL)", "Lock order", "Lock order (hierarchy)", "Re-registration race", "Unknown", "Telemetry never guarantees", "Hardware shrink", "Headroom (memory)" and "Headroom never raises" ("Headroom (CPU)" is out: OV-15) | Admission under the node lock (mutants R1, R4 to R8, R10 to R12). | c |
| `TestPostgresRepository_Pass_NodeLocksAcrossDecisions_NoDeadlock` (planned) | Two decisions on different nodes, a concurrent claim, and a re-registration that moves a worker between the nodes; no `40P01` escapes, the pass either commits or retries next tick. `-race -count=50`. | c |
| `TestProperty_Pass_S1WithMixedDemand` (planned) | The real pass (both backends) with demand and zero-demand jobs keeps S1 over `E(t, j)`; an admission failure never removes a worker from later decisions. | c |
| `TestProperty_BatchHeadSkipsNeverFits` (planned) | `B` never-fitting heads, then a fitting job: the fitting job is reserved in the same pass (INV-15 as amended). | c |
| `TestConformance_FifoPull_RulesAndBoundedScan` (planned) | INV-12r; returns 204 after `B` refusals; locks one job row at a time; a concurrent poller can take a job the first skipped. | c |
| `TestConformance_FallbackArm_SkipsInadmissibleHead` (planned) | INV-14 as amended. | c |
| `TestConformance_OwnArm_NodeChangedRevokes` (planned) | Node mismatch: `JOB_ASSIGNMENT_REVOKED {reason: "node_changed"}`, lapses unchanged, falls through to fallback. | c |
| `TestConformance_LegacyWorker_ZeroDemandUnchanged_ConstraintRefused` (planned) | Zero-demand jobs keep today's eligibility on legacy workers; `os`/`arch` jobs do not. | c |
| `TestConformance_Holdable_SQLMatchesDomain` (planned) | The SQL boolean equals the Go `holdable` over random inputs, both backends, with exact-fit and 1 MiB-over rows. | c |
| `TestConformance_Unplaceable_*` (one per case) (planned) | Also: holdable-but-never-admitted fails with `not_admitted`; the deadline clears a stale reservation; steps skipped under sweeper grace; a step error does not fail the tick. | c |
| `TestConformance_Unplaceable_Core_*` (one per case) (planned) | Submit marks and writes no event; the sweeper writes one `JOB_UNPLACEABLE` once the job has been unholdable for one `MINICLOUD_WORKER_TIMEOUT`, and none if it becomes holdable before; a reason change writes no event; `fails_at` equals the first observation plus the limit; with the limit shorter than the delay the job fails right after its event; zero-requirement jobs never marked; a node joining clears the mark before the deadline and the job runs; the deadline fails with `JOB_FAILED {reason: "unplaceable"}` from `QUEUED` and from `RETRYING`; a node present at the deadline saves the job; leave-and-return starts a new episode with one new event; limit `0` never fails; a concurrent cancel wins; a claim clears the columns. | c |
| `TestConformance_Decline_*` (one per case) (planned) | Demand and slot released in one transaction; no retry used; after `memory`, the cool-down blocks every worker of the node, and after `probe_unknown` only the declining worker, in the pass and every claim path; cap fails the job with `declined_cap` (and not one decline earlier); `CANCEL_REQUESTED` decline cancels; repeat decline gets 409 and writes nothing; decline is not a lapse. | d1 |
| `TestAPI_SubmitRequirements_*`, `TestAbuse_SubmitRequirements_Hostile`, `TestAbuse_Decline_WrongTokenOrWorker` (planned) | Field validation, error codes, unknown keys inside `requirements` (including `cpu_cores`), case-insensitive names; 201 with `unplaceable` and its fields; endpoint authorisation and 409 order. | d2 |
| `TestWorker_ResourceCheck_*` (fake probe) (planned) | Declines below margin; runs at exact fit; `probe_unknown`; own recent attempts subtracted; unrecognised 404 falls back to a `TRANSIENT` result; recognised 404 stops; `checks_resources` false without a node or with the fallback probe. | d2 |
| `TestMCBench_S6_Scripts`, `TestMCBench_S6_FlipCounter` (planned) | Benchmark scripts and counters. | e |

### 15.2 New mutants to kill (all planned)

| # | Mutation | Must fail |
|---|---|---|
| V1 | Recent window uses `started_at > sampled_at` (no interval), or subtracts all of `reserved`, or nothing | `TestAdmission_Table` (recent-demand cases) (planned) |
| V2 | Stale telemetry ignored instead of refusing | `TestAdmission_Table` (planned) |
| V3 | `checks_resources` not required for demand | `TestAdmission_Table` (planned) |
| V4 | Cool-down `>` becomes `>=`, or cool-down ignored in one claim path | `TestConformance_Decline_*` (cool-down case) (planned) |
| V5 | Cap off by one | `TestConformance_Decline_*` (cap case) (planned) |
| V6 | Budget or backoff uses raw `attempt_no` at any of the four sites | `TestUsedAttempts_BudgetAndBackoff` (planned) |
| V7 | Decline increments `assignment_lapses` | `TestConformance_Decline_*` (not-a-lapse case) (planned) |
| V8 | Admission failure added to the pass-wide `skipped` set | `TestProperty_Pass_S1WithMixedDemand` (planned) |
| V9 | Static candidate filter removed | `TestProperty_BatchHeadSkipsNeverFits` (planned) |
| V10 | `fifo_pull` scan unbounded, or locks all candidates at once | `TestConformance_FifoPull_RulesAndBoundedScan` (planned) |
| V11 | Unknown keys inside `requirements` tolerated | `TestAPI_SubmitRequirements_*` (planned) |
| V12 | Own-arm node check applied when `assigned_node_id` is NULL | `TestConformance_ZeroDemandWritesNoNodeColumns` (planned) |
| V13 | Cool-down after `memory` scoped to the worker instead of the node, or after `probe_unknown` widened to the node | `TestConformance_Decline_*` (cool-down scope cases) (planned) |
| V14 | `holdable` reads telemetry or reservations, or counts a node with no present worker | `TestHoldable_Table` (planned) |
| V15 | Deadline step fails a job without re-checking `holdable` under the row lock | `TestConformance_Unplaceable_*` (node present at the deadline) (planned) |
| V16 | Timer not reset when the job becomes holdable | `TestConformance_Unplaceable_*` (leave-and-return case) (planned) |
| V17 | SQL holdable drops `checks_resources` or the reserve ceiling | `TestConformance_Holdable_SQLMatchesDomain` (planned) |
| V18 | `not_admitted` deadline removed | `TestConformance_Unplaceable_*` (never-admitted case) (planned) |
| V19 | Episode starts without the `MINICLOUD_WORKER_TIMEOUT` delay, or the deadline fails a job whose episode has not started | `TestConformance_Unplaceable_Core_*` (delay and short-limit cases) (planned) |

## 16. Values and their decisions

"Placeholder, not measured" means no measurement stands behind the number. Status at acceptance (merge `d6e7b7d`, 2026-12-03); before it, after fix round 4, revision 5: **Decided (owner)** is an owner answer; **Decided (orchestrator)** is an orchestrator decision within the owner's answers; **Proposed, kept** became Decided when the owner merged the accepted ADR (Decided at acceptance, merge `d6e7b7d`, row A15).

| ID | Value | Status | Value now | Sections |
|---|---|---|---|---|
| OV-1 | Cool-down length | **Decided (owner), 2026-12-03** | Setting `MINICLOUD_PLACEMENT_DECLINE_COOLDOWN`, default 60 s, a starting default, not measured. Range (10 s to 1 h, at least 2 x telemetry interval) Decided at acceptance, merge `d6e7b7d` (default amended: Section 18). | 7.2, 10 |
| OV-2 | Refusal cap | **Decided (owner), 2026-12-03** | Setting `MINICLOUD_PLACEMENT_MAX_DECLINES`, default 5, a starting default, not measured. Range (1 to 20) Decided at acceptance, merge `d6e7b7d`. | 7.2, 10 |
| OV-3 | Safety margin | **Decided (owner), 2026-12-03** | The ADR-0022 Section 7.7 reserve; does not adapt to telemetry; scales per machine. | 5.1 |
| OV-4 | Field names and units | **Decided (owner), 2026-12-03** | `requirements` with `memory_mb` (MiB), `os`, `arch`. | 4.1 |
| OV-5 | State and event names | **Decided at acceptance (merge `d6e7b7d`, 2026-12-03)**; proposed, kept by the orchestrator 2026-12-03 | Attempt state `DECLINED`; job back to `QUEUED`; event `JOB_DECLINED`; cap ends in `FAILED` with `declined_cap`. | 7.1, 7.3 |
| OV-6 | Tension 4 | **Decided (owner), 2026-12-03: option A** | Capacity and requirements filter; plain round-robin among those that pass; no ranking. OD-21 amended. | 3.4, 6 |
| OV-7 | Stale telemetry | **Decided at acceptance (merge `d6e7b7d`, 2026-12-03)**; proposed, kept by the orchestrator 2026-12-03 | Fail closed for demand. | 3.3 |
| OV-8 | Cool-down scope | **Decided (owner), 2026-12-03** | Node after `memory`; worker after `probe_unknown`. Amends A4. | 7.2, 9.1 |
| OV-9 | `checks_resources` | **Decided at acceptance (merge `d6e7b7d`, 2026-12-03)**; proposed, kept by the orchestrator 2026-12-03 | Add it. | 7.5 |
| OV-10 | FIFO within a type | **Decided at acceptance (merge `d6e7b7d`, 2026-12-03)**; proposed, kept by the orchestrator 2026-12-03 | Option B' (`holdable` filter, then skip); C' if measured. | 3.5 |
| OV-11 | Unknown keys inside `requirements` | **Decided (owner), 2026-12-03** | 400 `INVALID_REQUEST`. | 4.1 |
| OV-12 | Validated new field and the `/v1` rule | **Decided (orchestrator), 2026-12-03** | Additive under ADR-0004; the one edge is noted. | 4.2 |
| OV-13 | Benchmark thresholds | **Decided at acceptance (merge `d6e7b7d`, 2026-12-03)**; proposed, kept by the orchestrator 2026-12-03 | No flip in scripts 1 and 2; declines < 5% and no cap failure for fitting jobs in script 3. Placeholders, not measured. | 11 |
| OV-14 | Jobs no current machine can hold | **Decided (owner), 2026-12-03** | 201 with the reason; reason on the job view; one `JOB_UNPLACEABLE` event per episode (OV-14b); `FAILED` with `unplaceable` after `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` (default 1 h, `0` = never). Setting name and range (1 min to 168 h) Decided at acceptance, merge `d6e7b7d`. | 6.1, 9, 10 |
| OV-14a | Timer reset | **Decided (owner), 2026-12-03** | Reset: each episode gets the full limit. The timer starts at the first unholdable observation [Decided (orchestrator), 2026-12-03, Section 6.1.3]. | 6.1.3, 6.1.6 |
| OV-14b | One event per job or per episode | **Decided (owner), 2026-12-03** | One per episode, starting after one `MINICLOUD_WORKER_TIMEOUT` of being unholdable; a reason change writes no event. | 6.1.3, 6.1.4, 6.1.6, 9.1 |
| OV-14c | What counts as a current machine | **Decided (owner), 2026-12-03** | Hardware row plus a present worker; stale telemetry does not disqualify. Clarified 2026-12-03: heartbeat establishes liveness, telemetry establishes resource availability; a live machine with stale telemetry gets no demand reservation (rule 5, Section 5.2). | 6.1.1, 6.1.6 |
| OV-14d | Time limit for blocked-now jobs that are sometimes admitted | **Decided (owner), 2026-12-03** | None. Clarified 2026-12-03: placement and refusal limits are separate from execution-duration limits; no execution timeout is added; `timeout_seconds` is unchanged. | 6.1.3, 6.1.6 |
| OV-14e | Holdable but never admitted | **Decided (owner), 2026-12-03** | Same limit, reason `not_admitted`. Clarified 2026-12-03: admission never passed (never offered to any machine), timed by `waiting_since`; distinct from `unplaceable` and `declined_cap`. | 6.1.1, 6.1.3, 6.1.6, 6.1.7 |
| OV-15 | CPU in the first version | **Decided (owner), 2026-12-03** | No CPU: memory, `os`, `arch` only. CPU later, additively, with a better signal. | 4.1, 5 |

**Values decided at acceptance.** No OV row needs an owner answer. What was still Proposed before the merge, and became Decided with it (Decided at acceptance, merge `d6e7b7d`, 2026-12-03):
- OV-5, OV-7, OV-9, OV-10 and OV-13 (row A15).
- The setting name `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` and its valid range (1 min to 168 h); the valid ranges of the cool-down (10 s to 1 h, at least 2 x telemetry interval) and of the cap (1 to 20) (Section 10).
- The OV-13 benchmark thresholds are placeholders, not measured; `s6` replaces them with data (Section 11).

## 17. Consequences

- Jobs submitted without `requirements` (every job with today's API) are placed by the same rules and with the same fairness as today; they never lock `nodes`, are never declined, and stay eligible on legacy workers. Their extra query cost inside the shared pass is not measured (S-1). [Proposed]
- Placement of demand jobs follows one decision function in every path and both backends. Demand is derived from rows, so release has no separate step. [Proposed]
- Limits L-1 to L-5 and costs S-1 to S-3 (Section 12) are accepted for the first version and measured by `s6`. [Proposed]
- Placement of demand jobs is a filter followed by round-robin; no node is preferred for having more free memory. [Decided: OV-6]
- A job with requirements that no current machine can hold is reported at submit and fails after one hour by default, instead of waiting silently. Its `JOB_UNPLACEABLE` event is written once per episode, after one `MINICLOUD_WORKER_TIMEOUT`, so a late heartbeat adds nothing to the event log. [Decided: OV-14, OV-14a to OV-14e; timer start Decided (orchestrator, 2026-12-03); definitions Proposed, Section 6.1]
- Speed-based scoring, capacity ranking, smoothing and CPU requirements stay out until measured. [Decided: OD-21 as amended, OD-22, OV-15]
- Before V3-2, any local process can post node data (SEC-070), and placement built on it inherits that. [Decided: ADR-0022 Section 17]

## 18. Amendment 2026-12-03: cool-down default (owner decision during V2-3a)

- When `MINICLOUD_PLACEMENT_DECLINE_COOLDOWN` is unset, the default is `max(60 s, 2 × MINICLOUD_NODE_TELEMETRY_INTERVAL)`.
- An explicit value must be `10 s` to `1 h` and at least `2 ×` the interval.
- Why: with a flat `60 s` default, a valid telemetry interval above `30 s` would stop the coordinator from starting after an upgrade.
- Applied in `internal/config/config.go`, V2-3a merge `76083d2`.

## 19. Amendment 2026-12-05: rollback target and the own-arm node (V2-3b decisions D1 and 1)

- **Rollback target (D1) [Decided: orchestrator decision D1 of the V2-3b task spec, not the owner's PV-01 decision D1; reports/claude/V2-3b.md]:** The rollback target is the latest release, not a fixed tag. The check is `make test-compat COMPAT_TAG=<tag>` (default: the latest release, `v1.3.0` on 2026-12-03). It builds `cmd/coordinator` and `cmd/migrate` at the tag in a throwaway worktree under `~/mc-mut-claude`. In a new schema of the builder's own test database, the old `migrate` brings the schema to the tag's version and this tree's `migrate` to 9. The old `migrate` is then run again and must apply nothing. The old coordinator must answer `GET /readyz` 200 and complete one submit-claim-commit. Skipped without `MINICLOUD_TEST_DATABASE_URL`; not part of `make test-db`. Executed in V2-3b for `v1.3.0` and `v1.2.0`: both pass.
- **Section 15.1 [Decided: orchestrator decision D1 of the V2-3b task spec, not the owner's PV-01 decision D1; reports/claude/V2-3b.md]:** The row `make test-compat-v120` (planned target) is replaced by `make test-compat COMPAT_TAG=<tag>` (default the latest release), run for the latest release and for `v1.2.0` once per slice that changes the schema. Implemented in V2-3b.
- **Section 9.2 [Decided: V2-3b compat runs, `reports/claude/V2-3b.md`]:** The sentence "Starting the old binary on schema 9 is designed, not executed" is superseded by the result above. Section 9.2's text is unchanged.
- **The own-arm node [Decided: orchestrator decision, 2026-12-05]:** Until V2-3c, a claim snapshots the worker's current node. From V2-3c, an own-arm claim snapshots the reservation's node (Section 5.4), with the node-changed revoke. Section 5.4's text is unchanged.

## 20. Amendment 2026-12-05: V2-3c results

- **AM-12b (Section 6.1.3) [Decided: orchestrator, 2026-12-05; shipped in V2-3c, merge `efcfb7b`, audit `1d16453`]:** A marking check that finds a marked job holdable again clears its unplaceable columns and sets `waiting_since = now`; `not_admitted` applies only to a job whose unplaceable columns are clear. Reason: ADR-0023 V15 (a machine that joins before the unplaceable deadline gets a full limit to admit the job). Section 6.1.3's text is unchanged.
- **Sweeper order, no rotation in V2-3c (Section 6.1.3) [Decided: orchestrator, 2026-12-05; shipped in V2-3c, merge `efcfb7b`, audit `1d16453`]:** Each sweeper step examines at most `DefaultSweepBatchSize` = 50 jobs per tick, ordered `created_at, id`. With more than 50 waiting jobs with requirements, the newest are not marked until older ones leave. Nothing fails early. Rotation is a possible later change. Section 6.1.3's text is unchanged.
- **Repository-held `PlacementSettings` (D5) [Decided: orchestrator, 2026-12-05; shipped in V2-3c, merge `efcfb7b`, audit `1d16453`]:** `SubmitJob` and `DispatchNextJob` keep their signatures; their placement inputs arrive through `storage.PlacementConfigurable.SetPlacementSettings`, called once at startup (and by `Service.SetAssignmentSettings`). Zero settings fail closed for requirement jobs. (Open Minor finding `F-V2-3c-audit-2`: `postgres.Repository.SetPlacementSettings` writes `r.placement` without a lock; scheduled for V2-3d1 Part 0.)
- **Own-arm claim of a reservation with `assigned_node_id` NULL (Section 5.4) [Decided: orchestrator, 2026-12-05; shipped in V2-3c, commit `c773317`, merge `efcfb7b`, audit `1d16453`]:** The attempt's `node_id` is the worker's node read under its row lock, no admission, as in memory. Only reservations made before V2-3b or by a pre-V2-3b coordinator can be NULL with requirements. Section 5.4's text is unchanged.
- **Known gaps from V2-3c [Decided: `reports/claude/V2-3c.md`, merge `efcfb7b`]:** Sweeper cost with many jobs with requirements (S-4) was not measured; there is no metric for the sweeper steps (the coordinator logs step results only when something changed); decline requeue as a `waiting_since` site and the decline path are V2-3d1.

## 21. Amendment 2026-12-06: V2-3d1 results

- **Late-result rule (Section 7.1) [Decided: orchestrator, 2026-12-06; shipped in V2-3d1, merge `8472e1e`, audit `522d8f2`]:** `DeclineAttempt` writes nothing for a `LOST` attempt (`ErrLeaseExpired`) or for a replayed decline on a terminal job; only a still-`RUNNING` current attempt of a terminal job is closed with `DIAGNOSTIC_LATE_RESULT` (Section 7.1 as written). A replayed decline cannot grow `job_events`. Section 7.1's text is unchanged.
- **Event row states [Decided: orchestrator, 2026-12-06; shipped in V2-3d1, merge `8472e1e`, audit `522d8f2`]:** The `from_state` and `to_state` columns of the `JOB_DECLINED` row are the job's state before and after the decline transaction; in the cap case `JOB_DECLINED` and `JOB_FAILED` both read `RUNNING -> FAILED`, in the cancel case `CANCEL_REQUESTED -> CANCELLED`. No consumer assumes a chain. The `JOB_DECLINED` details still carry `from_state` and `to_state`.
- **Decline cap count and null `node_id` (Section 7.2) [Decided: orchestrator, 2026-12-06; shipped in V2-3d1, merge `8472e1e`, audit `522d8f2`]:** The cap counts every `DECLINED` attempt of the job across workers, with no time window (Section 7.2 as written). `node_id` in the `JOB_DECLINED` details is JSON `null` for a `probe_unknown` decline by an attempt without a node. Section 7.2's text is unchanged.
- **Cool-down boundary (V4) [Decided: orchestrator, 2026-12-06; shipped in V2-3d1, merge `8472e1e`, audit `522d8f2`]:** The cool-down `>` against `>=` boundary is proved on the in-memory repository only; both backends call `domain.Admit`.
- **Interface and settings [Decided: orchestrator, 2026-12-06; shipped in V2-3d1, merge `8472e1e`, audit `522d8f2`]:** `DeclineAttempt` is a method of `storage.Repository`; its settings (`MaxDeclines`, `Cooldown`) arrive per call in `storage.DeclineParams`, filled by the caller in V2-3d2. `postgres.Repository` guards `placement` with an `RWMutex` (`F-V2-3c-audit-2` fixed).
- **Flaky integration test [Decided: orchestrator, 2026-12-06, owner's 1000-run check]:** `TestWorkerLeaseE2E_DeliveryBudgetExhaustedThenLeaseExpiryReclaimsJob` (`tests/integration`) is a pre-existing flake (`884c6b0` failed 18 of 1000, `8472e1e` failed 9 of 1000; earlier: 1 in builder's gate run, 1 of 50 in audit on `8472e1e`, 0 of 100 in audit on `884c6b0`, 0 of 15 in builder's isolated runs; cause not established). Recorded in the known-flake list in `docs/PROJECT_STATE.md`; a fix is a separate small task (`FLAKY`).
- **Measured query cost [Decided: audit attack 12, one run on one machine, `reports/gemini/V2-3d1-audit.md`]:** On 10,000 jobs and 100,000 attempts (30 `DECLINED`), the declined-count query used `Index Only Scan using idx_attempts_declined`, 0.066 ms with 3 `DECLINED` and 0.062 ms with none. This is a measurement of one run, not a load test.
- **Known gaps from V2-3d1 [Decided: `reports/claude/V2-3d1.md`, `reports/gemini/V2-3d1-audit.md`]:** No HTTP endpoint, `Service` method, worker probe or decline call yet (V2-3d2). `cmd/mc/failure.go:20` and `tests/internal/sectest/invariants.go:40` count `DECLINED` attempts as used (scheduled for V2-3d2). Open Minor audit findings `F-V2-3d1-audit-1` (no length cap in `scripts/test-compat.sh` tag check), `F-V2-3d1-audit-2` and `F-V2-3d1-audit-3` (`storagetest/decline.go` test gaps, two surviving audit mutants) are scheduled for V2-3d2 Part 0.

## 22. Amendment 2026-12-06: V2-3d2a results

- **Submit `requirements` (Section 4.1) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2a, merge `a9802eb`, audit `dc3e033`]:** `requirements` is decoded in two passes (`decodeRequirements`, `internal/api/handlers.go`): pass 1 is tolerant of unknown members (a wrong type, duplicate name or invalid UTF-8 gives 400 `MALFORMED_JSON`), and pass 2 rejects unknown members (400 `INVALID_REQUEST`, message naming `memory_mb`, `os` and `arch`). `Requirements.Validate` runs first and gives 400 `INVALID_REQUEST` for range, `os` and `arch`; `memory_mb` while the memory settings are unset is 400 `INVALID_REQUEST` (nothing written). OV-12 edge: a request that already sent a malformed `requirements` member (ignored before, since the top level tolerates unknown members) now gets 400 where it got 201. Section 4.1's text is unchanged.
- **Job view and `unplaceable.detail` (Section 6.1.2) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2a, merge `a9802eb`, audit `dc3e033`]:** `JobResponse` (`internal/api/jobview.go`) embeds `domain.Job` and adds `requirements` and `unplaceable {reason, detail, since, fails_at}`. `unplaceable` is shown only for `QUEUED`, `RETRYING` or `FAILED` with both columns set; `fails_at` = `since` + the limit in force now, omitted when the limit is `0` and on `FAILED` jobs. A job without placement data serializes byte-identically to before. `unplaceable.detail` stays on the public job routes (Section 6.1.2 and OV-14); the node routes exist only when local-only, and exposure is bounded (audit attack 6: at most 4 OS or arch values and 1 memory figure; no `node_id`). Section 6.1.2's text is unchanged.
- **Decline endpoint and unknown attempt (Section 7.1) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2a, merge `a9802eb`, audit `dc3e033`]:** `POST /v1/jobs/{id}/attempts/{attempt_id}/decline` is always served; reasons are `memory` and `probe_unknown`; 200 returns the job view of Section 6.1.2 (`QUEUED`, `FAILED` or `CANCELLED`); `DECLINE_NOT_ALLOWED` is 409; an unknown attempt of an existing job returns 409 `STALE_ATTEMPT_REJECTED` (as `/result`; `ATTEMPT_NOT_FOUND` is unreachable in practice). Section 7.1's text is unchanged.
- **Poll assignment and node snapshot (Sections 5.4, 7.5) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2a, merge `a9802eb`, audit `dc3e033`]:** `WorkAssignment` gains `requirements` (a `*domain.Requirements` copy rather than a separate `RequirementsView` type; identical JSON) and `resource_check {memory_reserve_mb, telemetry_interval_ms}` only for a job with `memory_mb` (no default reserve is invented). One builder (`assignmentLocked`) serves `PollWork` and the round-robin pass. Both repositories return `NodeID` and `DemandMemoryMB` on the claimed attempt (`DispatchNextJob` and `ClaimForPoll` in PostgreSQL fixed), and PostgreSQL `DeclineAttempt` returns the full `Requirements` on the job. A `GetNode` read failure (or missing memory total) after the claim committed returns a bare 500 (not 404 `NODE_NOT_FOUND`, so a polling worker does not see a node error for a node it never named), and the lease sweeper reclaims the undelivered attempt as `LOST` (`LEASE_EXPIRED`), costing one used attempt (audit attack 5b). Sections 5.4 and 7.5's text is unchanged.
- **Workers `checks_resources` (Section 7.5) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2a, merge `a9802eb`, audit `dc3e033`]:** `checks_resources` is always present in `GET /v1/workers` (in both local-only and non-local-only shapes); `POST /v1/workers/register` accepts it (absent, `null` and `false` are stored `false`; a non-boolean is 400 `MALFORMED_JSON`; re-registering without it resets it to `false`). A worker with `checks_resources: true` and no `node_id` never receives a demand job under either `fifo_pull` or `round_robin` (audit attack 7). Section 7.5's text is unchanged.
- **Settings, locking and test pitfall [Decided: orchestrator, 2026-12-06; shipped in V2-3d2a, merge `a9802eb`, audit `dc3e033`]:** `Service.SetMaxDeclines` (1 to 20) and `applyPlacementConfig` in `cmd/coordinator/main.go` wire `MINICLOUD_PLACEMENT_MAX_DECLINES` to the service (before V2-3d2a the cap was parsed but never reached the service). `Service.settingsMu` (`sync.RWMutex`) guards the placement settings and the unplaceable limit: writers take `s.mu` then `settingsMu`, while request-path readers (`UnplaceableTimeout`, submit memory check, `DeclineAttempt` copy) take `settingsMu.RLock()` only (audit attack 8: 60 s `-race` lock-order test, 6,834+ ops, no deadlock). Note: a repository wrapper embedding `storage.Repository` hides `PlacementConfigurable`, so test spies must forward `SetPlacementSettings` explicitly (builder difference 7).
- **Old wire (`v1.3.0`, `v1.2.0`) [Decided: `reports/claude/V2-3d2a.md`, `reports/gemini/V2-3d2a-audit.md`]:** `make test-compat` passes for `v1.3.0` and `v1.2.0` on schema 9; a `v1.3.0` worker and `mc` ran against the new coordinator on PostgreSQL (register, heartbeat, poll, `echo`, `sleep` renewal, cancel all passed; audit attack 10).
- **Known behaviour (`F-V2-3d2a-audit-1`, Minor) [Decided: orchestrator, 2026-12-06; no fix]:** Member names in every JSON body, `requirements` included, match case-insensitively with Unicode simple folding (`{"o\u017f":"linux"}` is accepted as `os`) because the shared decoder uses `json.DefaultOptionsV1()` (`internal/api/handlers.go`, `decodeBody` and `decodeRequirements`); this is v1 behaviour of the whole API, not specific to this slice, and both decode passes fold the same way.
- **Known gaps and open follow-ups [Decided: `reports/claude/V2-3d2a.md`, `reports/claude/V2-3d2a-fix1.md`, `reports/gemini/V2-3d2a-audit.md`]:**
  - The worker half (probe, final check, `checks_resources: true` and decline call) is V2-3d2b (in progress); decline for `os`/`arch`, `mc` flags and `mcbench s6` (V2-3e) remain out of scope. [Superseded by Section 23: the worker half merged in V2-3d2b, 94562bc.]
  - Restart edge: a coordinator restarted from local-only to non-local-only while a worker that has not re-registered keeps its old `node_id` can still show node-derived `detail` on the public job routes.
  - `POST /v1/jobs` still waits on `s.mu` through `DefaultMaxAttempts()` (pre-existing from before V2-3d2a); making `DefaultMaxAttempts` lock-free is a `[Proposed]` follow-up. [Superseded by Section 23, item 1: fixed in V2-3d2b Part 0.]
  - The extra `GetNode` read per demand poll (single-row read per node after the claim) was not measured under load; `tests/internal/sectest` tests the `UsedAttempts` helper rather than `CheckInvariants` end-to-end; the sweeper reclamation probe calls the repository `SweepExpiredLeases` directly rather than the `Service` sweeper tick; `own-4-not-before-kept` in `storagetest/decline.go` is unreachable from real states (a claim clears `not_before`) and is kept as defence in depth via `PlacementHarness.SetNotBefore`.
  - Scheduled audit test additions (scheduled for the V2-3d2b fix round, `reports/claude/V2-3d2b-fix1.md`; not yet merged): `F-V2-3d2a-audit-2` (Minor: `HandleDecline`'s `isValidIdentifier(req.WorkerID)` untested, mutant survived) and `F-V2-3d2a-audit-3` (Info: `RETRYING` view without a reason untested, mutant survived). [Superseded by Section 23: merged in V2-3d2b (fix round 1).]

## 23. Amendment 2026-12-06: V2-3d2b results

- **Part 0, `DefaultMaxAttempts` (`internal/coordinator/service.go`) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2b, merge `94562bc`, audit `258c13a`]:** `DefaultMaxAttempts()` reads under `settingsMu.RLock()`. Writers (`SetDefaultMaxAttempts`) take `s.mu` and then `settingsMu`, like the other placement settings. `POST /v1/jobs` no longer waits behind a slow poll. Guarded by `TestService_JobViewAndDecline_DoNotWaitOnTheServiceLock` (mutant M26 killed). This closes the V2-3d2a known gap in Section 22.
- **One memory rule for both sides (`internal/domain/placement.go`) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2b, merge `94562bc`, audit `258c13a`]:** `MemoryFits(availableBytes, reserveMB, recentMB, demandMB int64) bool` is `FloorMiB(availableBytes) - reserveMB - recentMB >= demandMB`; it returns false for a negative `availableBytes` or for `reserveMB` or `recentMB` below `0` or above `2^40` MiB. `Admit` rule 5 and `WorkerMemoryCheck(*int64, ...) (bool, DeclineReason)` both call it. A nil `availableBytes` gives `probe_unknown`; a failed `MemoryFits` gives `memory`. The audit ran a differential test over 1,000,000 random inputs against an independent `math/big` model with zero differences. Sections 5.2 and 7.5's text is unchanged.
- **Registration (`internal/worker/client.go`, `internal/worker/resource_check.go`) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2b, merge `94562bc`, audit `258c13a`]:** `postRegister` sends `"checks_resources"`. It is `true` only when the worker is attached to a node (`nodeID != nil`) and one live probe read (bounded to `2 s`, under `checkMu`) returns a non-nil memory value. When it is `false` while attached, the worker logs a warning with a `cause` of `probe_unavailable`, `probe_busy`, `probe_error` or `memory_unknown`; the raw error text is never logged. Section 7.5's text is unchanged.
- **Final check (`finalCheck` in `ExecuteAndReport`, `internal/worker/resource_check.go`) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2b, merge `94562bc`, audit `258c13a`]:** Runs after the lease renewal goroutine starts and before the executor. It is skipped, with no probe call, when the job has no `memory_mb`. A missing or out-of-range `resource_check` (`memory_reserve_mb` outside `0..2^40`, `telemetry_interval_ms` outside `1..3,600,000` ms, or `demand` below `1`) gives `probe_unknown`. `ownRecent` (`recentMB`) is the summed demand of this worker's other recorded attempts received within the last `telemetry_interval_ms`; the record is made under the same `checkMu` hold as the check and removed on every exit path (`forgetCheck`). A probe that hangs is abandoned at `2 s`, and subsequent checks fail at once (`probe_busy` / `probe_unknown`) until the call returns. Section 7.5's text is unchanged.
- **Decline delivery (`deliverDecline`, `internal/worker/resource_check.go`) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2b, merge `94562bc`, audit `258c13a`]:** Reuses the result delivery budget, backoff, lost-lease and shutdown rules. `200` is done. Any `409` or `403`, and a `404` with a recognised error code, are final. A `404` with another code, a `405`, or a `400` other than `MALFORMED_JSON` gives one `TRANSIENT` failure on `/result` (exit code `1`, empty output, error `declined: coordinator has no decline endpoint` or `declined: rejected by coordinator (HTTP 400)`). A `400 MALFORMED_JSON`, `5xx`, `408`, `429` and transport errors are retried until the budget ends. Any other `4xx` is final and silent (the lease expires and the job is reclaimed). Section 7.5's text is unchanged.
- **Test-only seam (`internal/worker/client.go`) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2b, merge `94562bc`, audit `258c13a`]:** `Agent.SetProbeFactory` exists for tests only (call before `Run`, like `SetClock`).
- **`DECLINE_NOT_ALLOWED` clarification (Section 22 note) [Decided: shipped in V2-3d2a, `a9802eb`]:** `POST /v1/jobs/{id}/attempts/{attempt_id}/decline` returns `409 DECLINE_NOT_ALLOWED` both for a job without `requirements.memory_mb` and for a `memory` decline by an attempt that has no `node_id` (`internal/domain/errors.go`, `internal/domain/decline.go`, `internal/api/handlers.go`, `internal/storage/repository.go`).
- **Old coordinators (`v1.3.0`, `v1.2.0`) [Decided: `reports/gemini/V2-3d2b-audit.md`, `reports/claude/V2-3d2b-fix2.md`, merge `258c13a`]:** A worker built from `94562bc` registers with HTTP `200` against real `v1.3.0` and `v1.2.0` coordinators built from the tags (`reports/gemini/V2-3d2b-audit.md`; the earlier audit finding of an HTTP `400` was not reproducible and was withdrawn) and runs an `echo` job to `SUCCEEDED` on both tags (`reports/claude/V2-3d2b-fix2.md`). `make test-compat` passes for both tags.
- **Audit result (`reports/gemini/V2-3d2b-audit.md`, PR #97, merge `258c13a`) [Decided: orchestrator, 2026-12-06]:** Verdict: PASS with minor follow-ups. 15 attacks; none found a blocking problem. Findings: `F-V2-3d2b-audit-1` (register `400` against old coordinators) not reproducible, withdrawn; `F-V2-3d2b-audit-2` Minor (no test asserted the escaped decline path; mutant `A6` survived); `F-V2-3d2b-audit-3` Minor (same `attempt_id` delivered twice at once: when the first copy ended, `forgetCheck` removed its single map entry while the second still ran, so a concurrent attempt undercounted `recent_mib`); `F-V2-3d2b-audit-4` Info (`Agent.httpClient` has no `CheckRedirect` policy: a `307` or `308` forwards `lease_token` to the redirect target; identical on `/result` since before this slice, adds no reachable party beyond the coordinator, accepted with no fix, hardening belongs with V3 authentication). Surviving mutants: `M25` (removing `checkMu` was not caught reliably at `<= 50` runs) and `A6` (`url.PathEscape`, same as finding 2); `A8` (a log-only `expired` difference) accepted. Orchestrator decision: `F-V2-3d2b-audit-2`, `F-V2-3d2b-audit-3` and `M25` go to fix round 2 (merged: see the fix round 2 bullet). Also merged in `94562bc` (fix round 1, `reports/claude/V2-3d2b-fix1.md`): `G5` (`TestAPI_DeclineAndResult_InvalidWorkerID`) and `G4b` (`TestAPI_JobView_UnplaceableNeedsBothColumns`), closing `F-V2-3d2a-audit-2` and `-3`.
- **Fix round 2 (`reports/claude/V2-3d2b-fix2.md`, PR #98, merge `0a94405`) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2b fix round 2]:**
  - `F-V2-3d2b-audit-2`: `TestWorker_Decline_Delivery` now runs each row with ids `job/1`/`att/1` and `job 1%`/`att 1%` and asserts the escaped request path (`r.URL.EscapedPath()`); removing `url.PathEscape` for either id fails it.
  - `F-V2-3d2b-audit-3`: `checkRecord` gains `copies`. A second copy of a running attempt id adds a copy and keeps one demand; `forgetCheck` removes a copy and deletes the record at zero. Production change: `internal/worker/resource_check.go` only (16 lines added, 4 removed). Tests `TestWorker_Check_DuplicateAttempt_StillCounted` and `TestWorker_Check_DuplicateAttempt_RecordRemovedOnEveryExit`. The audit probe 5a was flipped to the fixed behaviour (`duplicate_attempt_no_undercount`).
  - `M25`: `TestWorker_Check_CheckMu_Barrier` fails 100 of 100 runs with the check lock removed (with and without `-race`) and passes 100 of 100 on the real code.
  - Numbers: `make gate` 806/224/0 with `DB COVERAGE OK: 562` (Claude, at its work tip `c20aac3`; the report commit on top adds nothing). `make test-db`, `make test-security` and `make test-compat` were measured at the earlier round-2 tip `7c0243a` (338/0/0, 84/0/0, pass) and not rerun after the merge.
- **Numbers [Decided: measured]:** Builder at `94562bc` (PR #96): `make gate` `791/221/0`, `DB COVERAGE OK: 559`, `make test-db` `338/0/0`, `make test-security` `84/0/0`, `make test-compat` PASS (`v1.3.0`, `v1.2.0`); owner `make test-outage CONFIRM=minicloud-postgres` `3/0/0` on `d175676` (same tree as `94562bc`). Audit at `258c13a` (PR #97, tree identical to `0738ff8`; code/tests identical to `e607a52`): `make gate` `803/224/0` (`DB COVERAGE OK: 562`, +12 passing and +3 skipped DB tests from audit probes), `make test-db` `341/0/0` and `make test-security` `84/0/0` (measured at `d7f859d` before `e607a52` added one non-database test), `make test-compat` PASS (`v1.3.0`, `v1.2.0`).

## 24. Amendment 2026-12-06: V2-3e results and the head-of-line stall

- **The `s6` benchmark as built (V2-3e, PR #99 `f6571a0`, audit PR #101 `25c78d1`, BENCH-FIX-1 PR #102 `cb13a81`) [Decided]:** `mcbench -scenario s6` runs the real coordinator binary over HTTP against PostgreSQL with `MINICLOUD_RESOURCE_MEMORY_STRATEGY=dynamic`, the two reserve settings and `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT`. It registers `N` simulated nodes (`-nodes`) and one `checks_resources: true` worker per node, posts scripted `memory_available_bytes` at `-node-interval`, and runs a poll/check/decline/hold loop calling `domain.WorkerMemoryCheck` on a scripted live value. It executes scripts 1 to 5 (quiet, noise below reserve, noise at the edge, one-interval dip, telemetry stops while live falls), an unplaceable run (`-never-fit` > 0), and a `-real` real-worker run (`sha256_loop`, no scripts or signals). The audit (`25c78d1`) verdict is **APPROVE** (no blocker; findings `F-V2-3e-audit-1` Minor `CheckOutDir` does not resolve symlinks, `F-V2-3e-audit-2` Minor pre-existing no signal trap / orphan coordinator, `F-V2-3e-audit-3` Info `heldSet` has no copy counter, `F-V2-3e-audit-4` Info script 3 `AvailMB` not clamped to node memory and `ExceedsDeclines(0,0)` is false; all accepted with no fix round, F-1 and F-2 deferred to `BENCH-FIX-2` [planned; `[Superseded by Section 25: BENCH-FIX-2 merged in PR #105]`]). `BENCH-FIX-1` (`cb13a81`) fixes `idle_check` to `"overridden"` when `-max-load` exceeds `1.0`.
- **The `s6` results (`docs/benchmarks/s6-sim-20261206-cb13a81.*` and `docs/benchmarks/s6-real-20261206-cb13a81.*`) [Decided: measured on `main` `cb13a81`, clean worktree, Ryzen 7 7445HS, 12 logical cores, PostgreSQL 16.16]:**
  - Settings: 3 nodes, one simulated worker per node (12 slots each), node memory 4096 MiB, reserve 410 MiB (usable 3686 MiB), job 512 MiB held 2 s, submit 2 demand + 2 control jobs/s, 120 s per script, `-node-interval 2s`, seed 1, load before 0.65/0.61/0.78. Note: thresholds are placeholders, not a performance claim.
  - Scripts 1 and 2 (quiet, noise below reserve): 0 verdict flips, 0 declines, 0 failed jobs; placement switches are all rotation.
  - Script 3 (noise at the edge): verdict flips per node 40/33/42 over 130 s; 13 declines of 123 claims (10.6%, above the placeholder 5%); 0 cap failures; 21 jobs `FAILED`; 173 jobs cancelled at the end.
  - Script 4 (one-interval dip): 4/2/2 flips; 4 declines of 240 claims; 0 `FAILED`.
  - Script 5 (telemetry stops): 18 declines of 139 claims, all while the sample was still fresh; 14 `FAILED`; 163 cancelled.
  - Unplaceable run: 5 never-fit jobs marked at submit, `FAILED` after 60.9 s; none claimed; normal jobs behind them placed in 22.7 ms median.
  - Time to placement (scripts 1, 2, 4): about 20 to 23 ms median, p95 30 to 38 ms.
  - `-real` run: 480 jobs, 0 declined, 0 failed, 0 cancelled; placement p50 about 110 ms (demand) and 118 ms (control), p95 about 206 and 209 ms; no memory pressure on that machine, so it does not test the edge.
  - Not measured (the API does not show them): cool-down hits, the three coordinator cost series, decline reasons in the `-real` run.
- **OV-13 verdict and OD-22 outcome [Decided]:** OV-13 verdict is `"smoothing is a candidate"` only because script 3 declines (10.6%) are above the placeholder 5%. `[Superseded by Section 25: after V2-3g, the kept s6 run on 62ef868 prints "smoothing not needed by these signals".]` **OD-22 (2026-12-06) [Decided: owner]:** no smoothing now. The owner chose to investigate and fix the head-of-line stall first, and revisit smoothing only if a later benchmark shows flip-flopping after the fix.
- **Head-of-line stall finding and investigation (`V2-3f-investigate`, PR #103 `b88da34`, `reports/gemini/V2-3f-investigate.md`) [Decided]:**
  - Zero-demand control jobs began to wait when the number of waiting demand jobs reached about 50: in script 3 from about 44 s (waits of 4 s, then up to about 39 s), in script 5 from about 88 s (about 38 s). Control jobs submitted late were never placed (60 of 240 in script 3, 52 of 240 in script 5).
  - Cause: both candidate reads take at most `B` rows (default 50) in `created_at, id` order, so `B` blocked demand jobs hide everything behind them (Section 3.5 option B' names this weakness). Reproduced on PostgreSQL at `K = 49, 50, 51` and with `B = 50` and `500`. In production the limit that ends it defaults to 1 hour (`MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT`), against 1 minute in the benchmark.
  - The `FAILED` demand jobs in scripts 3 and 5 failed with reason `not_admitted` after the 1-minute limit (60.0 to 75.0 s in dry runs); none by the decline cap.
  - 16 `HTTP 503 NO_WORKERS_AVAILABLE` poll errors were seen once in script 5 of the first simulated run (overwritten file; 0 in the second kept run); cause unproven (`[Proposed]`: slots taken by reservations).
- **Planned fix (`V2-3g`, planned) [Decided: owner, mechanism orchestrator; not built yet]:** The head-of-line stall will be fixed before the V2 release via a backfill read for jobs with no requirements (`V2-3g`, planned). `[Superseded by Section 25: V2-3g built in PR #107 (133fcc4) and audited in PR #108 (62ef868).]`

## 25. Amendment 2026-12-06: V2-3g stall fix, BENCH-FIX-2, and after-fix s6 benchmark

- **`BENCH-FIX-2` (PR #105 `64a11cf`, audit PR #106 `921af73`) [Decided]:**
  - Refuses to overwrite an existing result file, names `s6 -real` results `s6-real-<date>-<commit7>` (simulated `s6` stays `s6-<date>-<commit7>`; `s1` to `s5` unchanged), traps `SIGINT`/`SIGTERM` to stop the coordinator and workers, remove temporary directories and write no result, and resolves symlinks in `CheckOutDir` (`cmd/mcbench`).
  - Audit (`reports/gemini/BENCH-FIX-2-audit.md`, **APPROVE**): real-binary `SIGINT`, `SIGTERM`, startup signal, two `SIGINT`s, `kill -9` on coordinator, overwrite cases, symlink guard, and `SIGTERM`-ignoring worker all clean; 9 mutants killed, 4 audit tests added (`cmd/mcbench/zz_audit_benchfix2_test.go`). Two Info findings: `F-BENCH-FIX-2-audit-1` (a `.md` created between the free-check and the write leaves an orphan `.json`; builder listed as known gap) and `F-BENCH-FIX-2-audit-2` (`s6 -real` can end with `get node: HTTP 404` near startup; cause unproven — `[Proposed]` a Ctrl-C landing before the node registered or a normal startup race; safe, cleans up, writes nothing).
- **`V2-3g` backfill read (PR #107 `133fcc4`, audit PR #108 `62ef868`, `reports/claude/V2-3g.md`) [Decided]:**
  - Mechanism: the round-robin pass (per task type), the `fifo_pull` claim scan, and both fallback arms (lapse and age via `claimScanTx`) run **one** second read when the first bounded read returned exactly `B` rows (default 50) and nothing in it could be reserved or claimed. The second read uses the same filters, order, and `LIMIT B`, plus `req_memory_mb IS NULL AND req_os IS NULL AND req_arch IS NULL`, and takes the first job passing the existing rules. The in-memory repository (`internal/storage/inmemory_assignment.go`) has the same backfill. No new setting, index, or migration. `[Superseded by Section 26: V2-3h (PR #111, migration 000010) added idx_jobs_dispatch_no_req and V2-3i (PR #113, migration 000011) added idx_jobs_dispatch_waiting.]`
  - Limit kept: a demand job (memory, OS, or arch) behind `B` blocked demand jobs stays hidden; zero-requirement jobs stay FIFO among themselves.
  - Orchestrator decisions on the builder's four questions: keep the in-memory backfill (parity when no database is set); accept the one-line edit of the `V2-3f` entry in `docs/agents/TASKS.md`; keep one reservation per type per pass; keep the arm predicate in the second claim read.
  - Builder (`6c36d14`): `make gate` `849/224/0`, `DB COVERAGE OK: 619`; 25 mutants, 24 killed, 1 survivor (`M18`). Acceptance dry runs (Claude, seed 1, dirty): script 3 control p95 `231.8 ms`, script 5 `167.8 ms`, 0 never assigned in both.
- **`V2-3g-audit` (`reports/gemini/V2-3g-audit.md`, tip `af27236`, PR #108 `62ef868`) [Decided]:**
  - Verdict: **APPROVE WITH FINDINGS** (0 Critical, 0 Major, 2 Minor, 2 Info); 11 audit tests (10 PostgreSQL in `internal/storage/postgres/zz_audit_v23g_test.go`, 1 in-memory in `internal/storage/zz_audit_v23g_test.go`), 9 mutants killed; healthy paths send the same statement counts (`passEmpty` 7, `pollEmpty` 5, `passClaim` 17, `pollClaim` 15).
  - `F-V2-3g-audit-1` (Minor): the second read has no index on `(req_memory_mb, req_os, req_arch)` and did a `Seq Scan` at 5,000 and 50,000 queued blocked demand jobs (execution `0.448 ms` then `3.357 ms` for pass; `0.512 ms` then `3.693 ms` for claim; real `AssignQueuedJobs` `79.3 ms` then `70.3 ms`, `DispatchNextJob` `67.5 ms` then `58.7 ms` on a table holding only those rows; a table with much finished-job history was not measured). Gemini proposed a partial index (`CREATE INDEX idx_jobs_dispatch_no_req ...`, not added). **Orchestrator decision:** no index and no migration now; the numbers show no problem; add the large-history measurement to the V2 gate; add the index as slice `V2-3h` (`[Proposed]`) only if it shows real slowdown. `[Superseded by Section 26: V2-3h-measure showed slowdown against 1,000,000 finished rows, so V2-3h (PR #111, migration 000010) added idx_jobs_dispatch_no_req.]`
  - `F-V2-3g-audit-2` (Minor): the pass backfill reserves one job per type per pass (30 no-requirement jobs behind a full blocked window took 31 passes). **Orchestrator decision:** keep; switch to filling the window (`[Proposed]`: revisit) only if a larger benchmark shows slow draining.
  - `F-V2-3g-audit-3` (Info): `M18` (arm predicate dropped from `claimScanBackfillSQL`) is not harmless (50+ zero-demand jobs not on the arm ahead of one on it make the read miss it); `TestAudit_V23g_M18_ArmPredicateInBackfill` kills it. **Decided:** keep the predicate.
  - `F-V2-3g-audit-4` (Info): a node-lock timeout in `claimScanTx` returns `ErrNoQueuedJobs` before any backfill, identical to before `V2-3g`.
- **After-fix `s6` benchmark (`docs/benchmarks/s6-sim-20261206-62ef868.*`) [Decided: owner's single run on `62ef868`, clean worktree (`dirty=false`), seed 1, 3 nodes, 4096 MiB, reserve 410 MiB, `-node-interval 2s`, 2026-12-06T12:44:13Z to 12:55:50Z, load before `0.52/0.32/0.30`, after `0.74/0.78/0.66`, idle check passed (`max-load 1.00`)]:**
  - Hand-renamed from `s6-20261206-62ef868.*` to `s6-sim-20261206-62ef868.*` to sit next to the kept `s6-sim-20261206-cb13a81.*` pair. The `-real` run was not repeated.
  - Script 3 control: `N=236`, p50 `107.9 ms`, p95 `229.6 ms`, p99 `326.5 ms`, max `358.5 ms` (before on `cb13a81`: `N=176`, p50 `7891.9 ms`, p95 `41225.1 ms`; 60 never placed before, 0 after).
  - Script 5 control: `N=236`, p50 `38.9 ms`, p95 `153.6 ms`, p99 `207.6 ms`, max `223.2 ms` (before: `N=184`, p50 `30.0 ms`, p95 `37904.8 ms`; 52 never placed before, 0 after).
  - Script 3 demand: `N=106`, p50 `42841.4 ms`, p95 `64956.9 ms` (before: `N=109`, p50 `43625.4 ms`, p95 `63122.2 ms`).
  - Script 5 demand: `N=128`, p95 `31.5 ms` (before: `N=128`, p95 `33.5 ms`).
  - Script 3 declines: `5 of 115 (4.3%)` (before: `13 of 123 (10.6%)`); flips per node `41, 35, 42` (before: `40, 33, 42`).
  - Script 5 declines: `18 of 139` (all while the sample was fresh; identical to before).
  - Scripts 1 and 2: 0 flips, 0 declines, 0 failed; script 4: `4 of 240` declines, flips `4, 2, 2`; script 3: 26 jobs `FAILED`, 107 cancelled; script 5: 15 `FAILED`, 100 cancelled; unplaceable run: 5 never-fit jobs failed at about `61.3 s`, 0 claimed, normal demand jobs p95 `30.8 ms`.
- **OV-13 verdict update and OD-22 [Decided]:**
  - Harness verdict: `"smoothing not needed by these signals"` (signal (b): `5 of 115` is under the 5% placeholder).
  - **Orchestrator note [Decided]:** the thresholds are placeholders; the drop from `13 of 123` to `5 of 115` is from the code change (the two earlier runs gave identical counts) but its cause was not investigated, and `4.3%` is close to the line. **OD-22 stands:** no smoothing now.
  - **Still open and out of scope for `V2-3g`:** script 3 demand jobs wait long and 26 end `FAILED not_admitted` (script design and the 1-minute benchmark limit; production default is 1 hour).

## 26. Amendment 2026-12-08: Dispatch indexes (`V2-3h` and `V2-3i`) and owner decisions

- **Owner decisions [Decided: owner]:**
  - **2026-12-06:** V2 is released without Redis. V2-4 (Redis) is a separate decision after the release. The `docs/security/test-plan.md` Redis rows do not apply to the V2 release.
  - **2026-12-08:** the slow `fifo_pull` first read is fixed before the V2 release (became `V2-3i`).
- **`V2-3h-measure` (`reports/gemini/V2-3h-measure.md`, PR #110 `19a01e6`) [Decided]:**
  - Why: with 1,000,000 finished + 50,000 blocked queued jobs, the `V2-3g` second reads walked finished rows (`passBackfillSQL` `4.638 ms`, `claimScanBackfillSQL` `160.689 ms`, medians at host load `1.0` to `1.5`).
  - Rule (orchestrator): the second read is acceptable without an index only if it costs no more than the first read at the same shape; it failed, so an index was added.
- **`V2-3h` (`idx_jobs_dispatch_no_req`, migration `000010_dispatch_no_req_index.sql`, PR #111 `f551393`, `reports/claude/V2-3h.md`) [Decided]:**
  - Change: `CREATE INDEX idx_jobs_dispatch_no_req ON jobs (created_at ASC, id ASC) WHERE state IN ('QUEUED','RETRYING') AND req_memory_mb IS NULL AND req_os IS NULL AND req_arch IS NULL;` No query change.
  - Builder (`7a375c5`): empty-handed `DispatchNextJob` at that shape dropped `368.6 ms` -> `199.7 ms` (load `0.90` to `0.99`). Migrations run in one transaction, so plain `CREATE INDEX`; build about `66 ms` on 1,050,000 rows; writes to `jobs` wait while it builds.
  - Audit (`reports/gemini/V2-3h-audit.md`, PR #112 `86081e6`, **APPROVE WITH FINDINGS**): reproduced `368.6` -> `208.8 ms`; planner picks the index without hints from 1,000 queued; no other query regressed; rollback by `DROP INDEX` keeps `V2-3g` correct; 6 of 6 mutants killed. Findings: `F-V2-3h-audit-1` (Minor: write lock during build `94 ms`, a concurrent insert waited `76 ms`, and `42P07` if the index already exists: accepted, documented); `F-V2-3h-audit-2` (Minor: the current coordinator refuses to start on an older schema, clean exit: accepted, it is the project's schema rule — roll back by dropping the index, not the schema); `F-V2-3h-audit-3` (Info: the index stays `19.33 MiB` after 500,000 jobs churn and `VACUUM`, `REINDEX` shrinks it: accepted); `F-V2-3h-audit-4` (Info: builder's shape C Go numbers not reproduced; noise). Full-lifecycle write cost `+9.2%` was measured at unequal loads (`0.99` vs `1.39`) and is not reliable (orchestrator).
- **`V2-3i` (`idx_jobs_dispatch_waiting`, migration `000011_dispatch_waiting_index.sql`, PR #113 `3f7cdbd`, `reports/claude/V2-3i.md`) [Decided]:**
  - Why (`V2-3h-audit` attack 4): the `fifo_pull` first read (`claimScanReadSQL`, from `V2-3c`, unchanged by `V2-3g` and `V2-3h`) walked `idx_jobs_created_at` through every finished job: about `143` to `154 ms` at `10,000` to `100,000` queued with `1,000,000` finished.
  - Rule (orchestrator): at every queue size `Q`, the median read time with `1,000,000` finished must be at most twice its time with `0` finished.
  - Change: `CREATE INDEX idx_jobs_dispatch_waiting ON jobs (created_at ASC, id ASC) WHERE state IN ('QUEUED','RETRYING');` No query change. `idx_jobs_dispatch_no_req` is still needed (`[Proposed]` by builder: without it the `fifo_pull` second read is about 100 times slower).
  - Builder (`68894a6`): ratios `0.97`, `0.89`, `0.92`, `1.47`, `0.53` at `Q = 50, 1,000, 10,000, 50,000, 100,000`; `Q = 10,000`: `141.5 ms` -> `0.190 ms` (load `0.66`); empty `fifo_pull` poll at `Q = 50,000`: `207 ms` -> `55 ms`; bulk insert of `100,000`: `+3.4%`; build about `63 ms`. One broken measurement run was discarded and re-done.
  - Audit (`reports/gemini/V2-3i-audit.md`, PR #114 `47a48d7`, **APPROVE**, no findings): ratios `1.55`, `1.64`, `1.48`, `0.70`, `1.49` (all at most 2); `Q = 10,000`: `149.540 ms` -> `0.332 ms` (load `0.95`); empty `DispatchNextJob` at `Q = 50,000`: `221.9` -> `56.1 ms`; second reads still use `idx_jobs_dispatch_no_req`; `10,000` future-`RETRYING` or other-type jobs ahead: still fast and FIFO; schema `10` -> `11` on `1,050,000` rows `106 ms`; 5 of 5 mutants killed. Bulk insert of `100,000`: `+16.0%` (`715` -> `829 ms`, loads `0.96` and `0.93`), larger than the builder's `+3.4%`; both small per job (orchestrator note).
- **Release note to carry [Decided]:** migrations `000010` and `000011` build indexes with a plain `CREATE INDEX`, which blocks writes to `jobs` while it builds; run `migrate` with the coordinator stopped or at a quiet moment.
