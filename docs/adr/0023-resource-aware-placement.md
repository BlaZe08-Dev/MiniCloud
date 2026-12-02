# ADR 0023: Resource-Aware Placement (V2-3)

## Status

**Proposed (2026-12-03).** Written by task V2-3-ADR (branch `agent/claude/V2-3-ADR`, based on `origin/main` at `2d3f2fd`, after GATE-2 and V2-3-INPUTS were merged). Revision 2 applies an EGM review of revision 1 (eight fresh-context reviewers; the findings and what changed are in `reports/claude/V2-3-ADR.md`).

Design only. This task ships no code and no migration. It changes no other ADR: every amendment to an accepted ADR is **proposed here** (Section 14) and applied by the slice that implements it, after the owner accepts this ADR. The only other file this task edits is [`docs/post-v1/NODE_CAPABILITIES.md`](../post-v1/NODE_CAPABILITIES.md), where it adds pointers to the rows this ADR supersedes (Section 3.1).

Builds on [ADR 0022](0022-node-capability-model.md) (node model; resource model, Section 7; the D-1 item, Section 16; NODE-HARDEN, Section 18), [ADR 0017](0017-assignment-round-robin.md) (round-robin pass, fairness S1, FIFO within a type), [ADR 0020](0020-round-robin-real-slots.md) (real slots), [ADR 0019](0019-worker-concurrency-semantics.md) (worker slots), [ADR 0015](0015-retry-policy-and-failure-classification.md) (retry budget), [ADR 0014](0014-lease-model-and-expiry.md) (leases), [ADR 0004](0004-version-boundaries-and-compatibility.md) and [ADR 0010](0010-migrations-policy.md) (additive `/v1`, forward-only migrations). Input brief: [`reports/gemini/V2-3-INPUTS.md`](../../reports/gemini/V2-3-INPUTS.md).

### Labels

- **[Decided: source]**: an owner answer, an accepted ADR, or merged code (confirmed by code reading on `origin/main` at `2d3f2fd`). ADR-0022 says that after its acceptance a [Proposed] label in it means "designed and accepted, not yet implemented"; this ADR cites such text as **[Decided: ADR-0022 (accepted design)]**.
- **[Proposed]**: this ADR's design, binding only after the owner accepts it. **[Proposed; OV-n]** marks a proposed value the owner may change (Section 16).
- **[Owner question OV-n]**: a choice this ADR does not make (OV-6, OV-8, and the conflicts in OV-3 and OV-14).
- A label on the first line of a section or table covers every statement in it that has no label of its own. A statement with a Decided part and a Proposed part says which label covers which part.

No number in this ADR is a measurement. Every proposed number is marked "placeholder, not measured".

## 1. Context

### 1.0 Problem and scope

[Proposed] Today placement ignores node resources. The coordinator gives a job to any healthy worker that supports its task type and has a free slot, so a job that needs 8 GiB can land on a machine with 2 GiB free. ADR-0022 built the node model (hardware, telemetry) and designed reservations, but nothing uses them yet, and no job can say what it needs.

**Goals.** (1) A client can state a job's memory need and its OS and architecture, additively in `/v1`. (2) The coordinator places such a job only on a node that has room, counting what MiniCloud already reserved there, and never on stale data. (3) The worker makes the final check before it starts, and can hand the job back without using a retry. (4) Jobs without requirements keep today's placement rules and fairness. (5) A benchmark measures whether placement flip-flops, so the owner can decide on smoothing with data.

**Non-goals.** Speed-based scoring (OD-21: later). Smoothing or hysteresis (OD-22: only if the benchmark shows a need). Disk and GPU requirements (Section 4.1). Labels (OD-24: later). Preemption of running attempts (ADR-0022 Section 7.5). Automatic failure of jobs that no node can hold (OV-14). Authentication of node data (V3-2, SEC-070).

### 1.1 Owner answers this design is built on

| # | Answer | Label |
|---|---|---|
| A1 | **OD-21.** Capacity-only scoring (most free RAM/CPU headroom), with ties in ADR-0017 round-robin order. Speed comes later, once it is measured. | [Decided: OD-21, owner 2026-12-03, [`OPEN_DECISIONS.md`](../post-v1/OPEN_DECISIONS.md)] |
| A2 | **OD-22.** Measure first. No smoothing in the first V2-3 version: the latest fresh sample plus a fixed safety margin. A V2-3 benchmark measures flip-flopping, and smoothing is added only if needed. | [Decided: OD-22, owner 2026-12-03] |
| A3 | **OD-24.** Structured, optional, additive job requirement fields (for example `min_free_memory_mb`, `os`, `arch`). Labels may come later. | [Decided: OD-24, owner 2026-12-03] |
| A4 | **D-1 package.** A refusal is not a failure (no retry used); the job is requeued; the refusing worker is skipped for that job during a cool-down; a per-job refusal cap ends an unplaceable job with a clear reason; the slot is freed and an event is recorded. | [Decided: owner-approved task specification V2-3-ADR, 2026-12-03. Task specifications are private by owner rule since 2026-11-29 (AGENTS.md section 7 step 1), so no file in the repository records it. The input brief calls the same text an "orchestrator private decision"; the report of this task records the discrepancy.] |
| A5 | **ADR-0022 Q5.** The worker makes the final decision before starting a job; the coordinator's telemetry is only an estimate. Also Q5: no fixed reserve such as 1 GB for every machine; headroom is dynamic and OS-aware. | [Decided: ADR-0022 Section 7.7, owner answer Q5] |
| A6 | **ADR-0022 Section 18.** Telemetry interval 10 s by default (1 s to 5 min), `expires_at = received_at + 3 x interval` on the database clock; stale means unknown, never unhealthy; hardware updates never invalidate existing reservations. | [Decided: ADR-0022 Section 18, NODE-HARDEN `35a1439`] |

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

[Proposed]

| # | Question | Proposal |
|---|---|---|
| P1 | Requirement fields (OD-24) | Optional object `requirements` on `POST /v1/jobs`: `memory_mb` (MiB, reserved), `os`, `arch` (filters). `cpu_cores` only if the owner keeps CPU in the first version (OV-15, recommended: not). (Section 4) |
| P2 | Safety margin (OD-22) | The ADR-0022 Section 7.7 reserve, applied to the latest fresh sample with no smoothing. Conflicts with A5's "no fixed reserve" depending on how "fixed" is read: owner confirms (OV-3). (Section 5.1) |
| P3 | Double counting (D-1 Q6) | The telemetry test subtracts demand the sample may not show yet: attempts claimed within one telemetry interval before the sample or after it, and live reservations. The worker subtracts its own attempts claimed within one interval. (Section 5.3) |
| P4 | Stale telemetry (tension 3) | Fails closed for jobs with demand. (Section 3.3) |
| P5 | Placement choice (tension 4) | **Owner question OV-6.** Recommendation: capacity as a filter, then plain round-robin. (Section 3.4) |
| P6 | FIFO within a type (tension 5) | A job that fits no node's hardware never enters the batch; a job that fits but is blocked now is skipped, and newer jobs may pass it. (Section 3.5) |
| P7 | `fifo_pull` and fallback arms (tension 6) | Same filter, admission, cool-down and decline; a bounded scan replaces `LIMIT 1`. (Section 3.6) |
| P8 | Decline (D-1) | New endpoint `.../decline`; attempt state `DECLINED`; job `RUNNING -> QUEUED`; event `JOB_DECLINED`; no retry and no backoff step used; cool-down and cap derived from `DECLINED` rows. (Section 7) |
| P9 | Migration | `000009`: requirement columns, node and demand snapshots, `DECLINED`, `workers.checks_resources`, three partial indexes. A v1.2.0 coordinator still starts on it. (Section 9) |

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

Answered in Section 5.1 (including a conflict between two decided inputs that the owner must settle, OV-3).

### 3.3 Tension 3: stale telemetry

ADR-0022 Section 7.3 leaves open whether stale telemetry blocks placement or is ignored by its rule 3 (the telemetry rule). `NODE_CAPABILITIES.md` says an expired record counts as unknown and unknown never passes a hard constraint. [Decided: both texts]

| Option | Effect | Fails when |
|---|---|---|
| A. **Fail closed.** No fresh sample, no demand placed on that node. | Matches "unknown never passes" and OD-22's "latest **fresh** sample". | Reports from a node stop (worker crash, reporting off): for up to 3 intervals after the last report (30 s by default) the old sample is still used; after that the node takes no demand jobs until its next report, which makes it fresh again at once. Zero-demand jobs are unaffected. |
| B. Ignore the telemetry rule when stale; the static rule against the hardware total still applies. | Placement continues through a telemetry outage. | Another program fills memory during the outage; only the worker check stops the job. |
| C. Fail closed for scoring, ignore for admission. | Only matters if scores exist (tension 4 B, C or D). | As B, for admission. |

**Recommendation: A** [Proposed; OV-7]. Without it, every node with stale telemetry turns into a decline loop that spends the refusal cap. `os` and `arch` come from `node_hardware`, not telemetry, so they do not depend on freshness. The weak side of A is the up-to-3-interval window after reports stop, when the coordinator still trusts the last sample; the worker check carries that window, and benchmark script 5 (Section 11) measures it.

**Amendment AM-3** (Section 14).

### 3.4 Tension 4: capacity scoring against round-robin fairness — owner question OV-6

**The problem.** OD-21 ranks workers by free RAM/CPU headroom and uses round-robin only for ties. Headroom is a continuous value (bytes, milli-load), so two nodes almost never tie. The node with the most headroom then wins every decision until its headroom drops below another's. S1 and INV-4b would fail whenever two or more workers are eligible for a demand job and their nodes' headroom differs. A second problem: a legacy worker (no node) has unknown headroom; if unknown scores lowest, it loses every zero-demand job to node workers, which changes placement for every job submitted with today's API. [Decided: S1, INV-4b; the analysis is Proposed]

OD-21 was answered before this conflict with S1 was identified. This ADR does not decide tension 4; it asks.

| Option | Mechanism | What it costs | Fails when |
|---|---|---|---|
| A. **Capacity as a filter, then round-robin.** A worker is eligible for job `j` only if its node passes admission (Section 5) for `j`. Among eligible workers the ADR-0017 cursor picks, as today. | S1 holds as stated, read over per-job eligibility `E(t, j)` (ADR-0017 Section 2.2 already defines eligibility "for job `j`"). No score function, no new setting. Does not prefer the emptiest node. | OD-21's "most free headroom" is not carried out. S1 promises nothing about load spread for demand jobs. |
| B. **Banded score.** Free fraction after placement on the demanded dimensions, cut into `K` bands; keep the top band; cursor inside it. Zero-demand jobs skip scoring. | Carries out OD-21 coarsely. S1 holds within the top band (INV-4b restated, AM-1b). One setting (`K`). | Nodes near a band edge move between bands with telemetry noise. Fairness across bands is lost. |
| C. **Exact score, round-robin only on exact ties.** OD-21 as written. Zero-demand jobs skip scoring, as in B, so legacy workers keep their share. | Most direct reading of OD-21. | S1 and INV-4b are lost for demand jobs (AM-1c scopes INV-4b to zero-demand jobs). The best node takes every job until full; most flip-flop under noise. |
| D. **Weighted rotation (stride scheduling).** Each worker has a per-type pass value; the decision picks the lowest pass value in `E(t, j)` and advances it by `1 / weight`, weight = node free fraction after placement (1 for zero-demand jobs, and when telemetry is stale). | Carries out OD-21 without band edges: a fuller node is picked less often, gradually. S1 becomes a weighted bound: a continuously eligible worker `z` is picked within `ceil(w_max / w_z)` picks of any other worker. | Per-(type, worker) state replaces the one cursor per type: restart, join (start at the current minimum) and cleanup rules; a larger ADR-0017 amendment; ordering depends on telemetry. |

**Recommendation: A for the first V2-3 version** [Proposed; Owner question OV-6]. It keeps an accepted, property-tested invariant; ordering needs no telemetry, so the OD-22 benchmark measures admission churn only; B or D can be added later inside the eligible set if the benchmark shows imbalance. If the owner wants OD-21 carried out now, D removes the conflict better than B; C gives up S1 without a measured reason.

**Downstream effect of the choice.** Sections 5 and 7 do not depend on it. Section 11 measures rank or band changes if B, C or D is chosen. Slice V2-3c (Section 15) carries AM-1 (A), AM-1b (B), AM-1c (C) or AM-1d (D).

### 3.5 Tension 5: strict FIFO within a type (INV-15) against unplaceable head jobs and cool-downs

**The problem.** ADR-0017 Section 2.5 and its head-of-type guarantee (Section 2.1): once `E(t)` is empty, the rest of the type's batch waits; no job is passed over for a newer one. Today `E(t)` does not depend on the job. With requirements and cool-downs it does: the head job may need 64 GiB that no node has, or every worker that could take it may be in cool-down for it, while a newer 1 GiB job fits. [Decided: ADR-0017; analysis Proposed]

There are two kinds of unplaceable job, and they need different answers:
- **Never fits**: no registered node's hardware could hold it even when empty (wrong `os`/`arch`, or demand above `total - reserve` on every node).
- **Blocked now**: some node could hold it, but load, reservations or cool-downs block it at this moment.

| Option | Effect | Fails when |
|---|---|---|
| A. **Strict.** An unplaceable head blocks its type. | INV-15 unchanged. | One oversized job stops its type indefinitely. |
| B. **Skip.** The pass evaluates each candidate's own eligible set `E(t, j)`; a candidate with an empty set is skipped. | Fitting jobs keep flowing; FIFO holds among placeable jobs. | **Never-fits jobs fill the batch for good:** they are never reserved, so never lapse, never declined, never capped. `B` of them stop the type, zero-demand jobs included, and one unauthenticated client can submit them. Large jobs can also be overtaken indefinitely. |
| **B'. Skip, with a static filter in the candidate read.** As B, and the candidate query only returns a demand job if some node with a current hardware row passes the static checks of Section 5.2 with nothing reserved (rules 1, 2 and the hardware half of rule 4). Never-fits jobs stay `QUEUED` (OV-14) but take no batch slot. | Closes the batch stall. The predicate is cheap (one `EXISTS` over current hardware rows) and uses only job and hardware data. A node joining or a hardware update changes which jobs appear, which is intended. | `B` blocked-now jobs can still fill the batch, for as long as they stay blocked: bounded by load release, the cool-down and the refusal cap. Large jobs can still be overtaken. |
| C'. **B' plus a node hold for aged heads (backfill).** When a skipped head job has waited past a threshold, the pass holds one node where it fits statically: `jobs.assigned_node_id = n` with no worker, counted in `reserved(n)` until it expires. Smaller jobs flow on other nodes and on `n` only while the hold still fits. | Bounds large-job starvation without a new predictor: "would fit once freed" is the static rule with nothing reserved. | Idle capacity on the held node; an aging threshold setting; a hold expiry rule; INV-15 worded around holds; `reserved` needs a hold term. |

**Recommendation: B'** [Proposed; OV-10]. C' is the follow-up if the benchmark shows large-job starvation.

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
| `cpu_cores` | integer, whole logical cores | 1 to 2^31 - 1 | **demand** (reserved) | **Only if the owner keeps CPU in the first version** (OV-15, recommended: drop). |

- **Why `memory_mb` and not the owner's example `min_free_memory_mb`** [Proposed; OV-4]. "Min free" reads as a filter ("the node must show this much free"), and filters do not add up: two jobs that each need 4 GiB both pass on a node with 6 GiB free. ADR-0022 Section 7.2 defines demand as an amount that is **reserved** and summed into `reserved(node)`.
- **Units.** MiB, the unit of ADR-0022's designed `MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB`.
- **Error codes.** As today's handlers: a body that does not decode (wrong JSON type, for example `"memory_mb": "x"`) is 400 `MALFORMED_JSON`; a decoded value out of range, 0, or an unknown key inside `requirements` is 400 `INVALID_REQUEST`. "No requirement" has one spelling: leave the key out.
- **Unknown keys inside `requirements` are rejected** [Proposed; OV-11]: a typo (`"memroy_mb"`) would otherwise drop a hard constraint without notice. The top level keeps tolerating unknown members (OD-27). Mechanism: the handler decodes `requirements` as raw JSON with the existing decoder, then decodes that raw value a second time rejecting unknown members. Member names inside `requirements` match case-insensitively, like the rest of `/v1` (the existing decoder options), so `"Memory_MB"` is accepted as `memory_mb`.
- **Disk and GPU are not offered.** GPU fields are always unknown in V2 (ADR-0022 Q4), so a GPU requirement could never be placed; free disk has no reservation model. Adding them later is additive.
- **Immutable** after submit. Retries use the same values.
- **Demand needs configuration.** If `memory_mb` is sent and the memory settings are not configured (Section 5.1), submit returns 400 `INVALID_REQUEST` naming the dimension. `os` and `arch` need no setting.
- **Job view.** `GET /v1/jobs/{id}` echoes `requirements` (absent when none), so a client can see whether the coordinator honoured them; a v1.2.0 coordinator does not echo them (Section 9.3).

### 4.2 Compatibility of a validated new field

[Owner question OV-12] Today `POST /v1/jobs` with a `requirements` key returns 201 and ignores the key, because unknown members are tolerated (OD-27) [Decided: code]. After V2-3, a malformed `requirements` returns 400 [Proposed]. Strictly, a request accepted today starts failing. Every new validated request field has this property. The AGENTS.md text of the OD-27 exception ("no other request that is valid today may start failing") could be read to forbid it. The owner confirms whether a new, validated, optional field is additive under ADR-0004; the answer goes into the CHANGELOG entry of the slice that adds the field.

## 5. Admission and the safety margin (OD-22)

### 5.1 The margin is the Section 7.7 headroom (tension 2)

ADR-0022 Section 7.7 (accepted design) defines, per node, with no defaults:

```
memory reserve(n) = max(MIN_FREE_RESERVE_MB, ceil(memory_total(n) x RESERVE_PERCENT / 100))
```

and the CPU thresholds `MAX_UTILIZATION_PERCENT` and `MIN_IDLE_CORES`. Unset means not configured, so non-zero demand is refused. [Decided: ADR-0022 (accepted design)]

| Option | Effect | Fails when |
|---|---|---|
| A. **The Section 7.7 reserve is the safety margin.** It does not change with telemetry, only with the hardware total or the settings. No new setting. | One accepted set of settings, used by the coordinator and sent to the worker. | The owner meant one absolute number for every node. |
| B. Replace with one setting `MINICLOUD_RESOURCE_MEMORY_SAFETY_MARGIN_MB`. | Literal "fixed margin". | A5 (Q5) rejected exactly this: "no fixed reserve such as 1 GB for every machine". |
| C. Keep Section 7.7 and add a second margin for telemetry. | Separate knobs. | Two unmeasured margins. |

**Recommendation: A** [Proposed; Owner question OV-3]. **Conflict between two decided inputs:** OD-22 says "a **fixed** safety margin"; Q5 (A5) says "no fixed reserve ... dynamic, OS-aware headroom". This ADR reads "fixed" in OD-22 as "not adaptive and not smoothed" and Q5's "dynamic" as "scaled to the machine and applied to what the OS reports". Option A satisfies both readings; only the owner can confirm them. The owner's example values (2048 MiB, 15%, 80%, 1 core) are the benchmark's starting point, not defaults.

**Settings parsed in V2-3** (ADR-0022 Section 7.7 names, unchanged) [Proposed]: `MINICLOUD_RESOURCE_MEMORY_STRATEGY` (only `dynamic`), `MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB`, `MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT`; and, only if CPU is kept (OV-15), `MINICLOUD_RESOURCE_CPU_STRATEGY` (only `pressure_aware`), `MINICLOUD_RESOURCE_CPU_MAX_UTILIZATION_PERCENT`, `MINICLOUD_RESOURCE_CPU_MIN_IDLE_CORES`. A dimension is **configured** when all three of its variables are set and valid; none set means not configured; some but not all set is a startup error that names the missing key.

### 5.2 Admission rule

For job `j` and a worker `w` on node `n`. The rules are numbered for this ADR; the mapping to ADR-0022 Section 7.3 is: its rule 1 (capacity known) is rule 1 here, its rule 2 (static) is rule 4, its rule 3 (telemetry) is rule 5; rules 0, 2, 3 and 6 are new. [Proposed, refining ADR-0022 Section 7.3]

```
0. j has no requirements                    -> admit by today's rules only (legacy workers included)
1. w has a node; n has a current hardware row; for each demanded dimension its total is known
                                            (memory: memory_total_bytes not NULL)     else refuse
2. os(n) = j.os and arch(n) = j.arch, when given                                       else refuse
3. j has demand  =>  w.checks_resources = true                                         else refuse
4. static, memory:     reserved_mem(n) + d_mem  <=  memory_total(n) - reserve(n)
5. telemetry, memory:  n has fresh telemetry (expires_at > now) with memory_available not NULL, and
                       memory_available(n) - reserve(n) - recent_mem(n)  >=  d_mem     else refuse
6. no live cool-down for (j, w) (Section 7.2)                                          else refuse
```

- A job with only `os`/`arch` has zero demand: rules 0 to 2 and 6 apply; rules 3 to 5 do not. Such a job cannot go to a legacy worker (its OS is unknown) — a tightening of ADR-0022 Section 7.3, which let legacy workers keep every zero-demand job (amendment AM-9).
- `reserved_mem(n)` is ADR-0022 Section 7.2 unchanged: demand snapshots of `PENDING`/`RUNNING` attempts with `attempts.node_id = n`, plus demand of jobs with a live reservation (`assigned_worker_id` set and `assignment_expires_at > now`) and `assigned_node_id = n`. [Decided: ADR-0022 (accepted design)]
- Rules 4 and 5 can only refuse. A measured value never raises capacity. [Decided: OD-09, ADR-0022 Q3 and Q5]
- **Arithmetic** (integers only, rounding always toward refusal): `memory_total` and `memory_available` are converted from bytes to MiB with floor; the reserve is computed in bytes, then rounded up to MiB. One pure function in `internal/domain` does it, used by the coordinator, the worker and the benchmark.
- **One decision function.** SQL returns inputs (sums, hardware row, telemetry row, cool-down rows), and the Go function decides. The rules are not written a second time in SQL, except the static candidate filter of Section 3.5, which only removes jobs the Go rules would refuse anyway.
- **CPU** (only if OV-15 keeps it): rule 1 needs `cpu_logical_cores`; rule 4: `reserved_cpu(n) + d_cpu <= logical_cores(n) - MIN_IDLE_CORES`; rule 5: utilization `100 x load_1m / logical_cores <= MAX_UTILIZATION_PERCENT` and `logical_cores - max(load_1m, reserved_cpu(n)) - d_cpu >= MIN_IDLE_CORES`, in milli-cores. `max` instead of a subtraction because the one-minute load average is smoothed by the kernel and shows a new process only over minutes, so no "recent" window fits it.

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

- **Node columns are written only for jobs with requirements.** A job with no `requirements` gets `jobs.assigned_node_id` NULL and `attempts.node_id` NULL, so the own-arm node check never applies to it. [Proposed]
- **Locks across decisions.** The pass keeps the locks of earlier decisions until it commits, so a later decision can request a node lock while holding another node's worker lock. Every pass lock wait runs under `lock_timeout` inside a savepoint, so a wait ends in a skip, not a hang. If PostgreSQL still reports a deadlock (`40P01`), the pass transaction aborts and the next tick runs it again; a pass writes nothing outside its transaction, so this is safe. A planned test covers it (Section 15.1).
- Jobs with no requirements never lock `nodes`. Constraint-only jobs (`os`/`arch`) read the current hardware row without locking `nodes`: `os` and `arch` hold no capacity, so there is nothing to serialise.

## 6. Placement choice

Depends on OV-6 (Section 3.4). Under the recommended option A: the ADR-0017 cursor rule over `E(t, j)` = workers that pass ADR-0017 Section 2.2, ADR-0020 room (`A + R < S`, `R < M`) and rules 0 to 6 of Section 5.2. [Proposed]

## 7. Worker decline (D-1)

The six questions of ADR-0022 Section 16 item D-1, in their order, answered inside the owner's package (A4).

### 7.1 Q1: state and endpoint

[Proposed; OV-5 for the names]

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
| `attempts` | `state = 'DECLINED'`, `finished_at = now`, `error = 'declined: <reason>'`; `error_class`, `exit_code`, `output` stay NULL | same | same |
| `jobs` | `state = 'QUEUED'`, `not_before = NULL`, `updated_at = now`; `current_attempt_id` keeps pointing at the declined attempt until the next claim replaces it (as after a failure); `assignment_lapses` unchanged (it was reset at claim) | `state = 'FAILED'`, `updated_at = now` | `state = 'CANCELLED'`, `updated_at = now` |
| `results` | none | none (as the sweeper's exhausted path, which writes no `results` row) | none |
| `job_events`, in order | `JOB_DECLINED` | `JOB_DECLINED`, then `JOB_FAILED {reason: "declined_cap", declines, last_reason}` | `JOB_DECLINED`, then `JOB_CANCELLED {resolved_by: "worker_declined"}` |

**Endpoint contract:**

```
POST /v1/jobs/{id}/attempts/{attempt_id}/decline
{ "lease_token": "...", "worker_id": "...", "reason": "memory" | "cpu" | "probe_unknown" }
```

- Authorisation exactly as `/result`: current attempt, `RUNNING`, owned by `worker_id` (else 403 `WORKER_MISMATCH`), matching lease token; allowed while `RUNNING` even past `lease_expires_at` (ADR-0014 accept-until-swept).
- Rejections follow the existing 409 order of `docs/protocol.md` section 6.3, unchanged: `JOB_ALREADY_TERMINAL`, then `LEASE_EXPIRED`, then `STALE_ATTEMPT_REJECTED`. As on `/result`, a decline on an already terminal job closes a still-`RUNNING` current attempt (`CANCELLED` if the job is `CANCELLED`, else `LOST`) through the same code path as `/result` and writes `DIAGNOSTIC_LATE_RESULT`; any other rejection writes nothing.
- A repeated decline after a lost response finds the attempt `DECLINED`: 409 `STALE_ATTEMPT_REJECTED` while the job is queued again, or 409 `JOB_ALREADY_TERMINAL` if the decline hit the cap or cancelled the job. The worker treats every 409 as final: it frees the slot and reports nothing, which matches the state after a decline.
- 200 returns the job view. A malformed body is 400 `MALFORMED_JSON`; an unknown `reason` is 400 `INVALID_REQUEST`; the body limit, strict JSON (OD-27) and identifier checks of the other attempt routes apply.

### 7.2 Q2: retry budget, backoff, cool-down and the refusal cap

- **No retry used** [Decided: A4; mechanism Proposed]. `attempt_no` still increases (invariant 1). **Used attempts** = `attempt_no` minus the number of `DECLINED` attempts of the job. Both the budget test and the backoff use the used count: `ResolveFailure` and `ComputeBackoff` keep their signatures, and their call sites (Section 1.2) pass the used count. Otherwise a job declined four times and then failed once would wait as if on its fifth try.
- **Cool-down** [Decided: A4 "skipped for that job during a cool-down"; mechanism Proposed]. Worker `w` is not eligible for job `j` while a `DECLINED` attempt of `j` by `w` has `finished_at > now - MINICLOUD_PLACEMENT_DECLINE_COOLDOWN`. Derived from attempt rows: no new table, no counter that can drift. Enforced by rule 6 in every path of Section 5.4.
- **Worker or node** [Owner question OV-8]. A4 skips the **worker**. Resources belong to the node (ADR-0022 Section 7.1), so a second worker on the same node will usually decline for the same reason. Recommended: widen to the node for reasons `memory` and `cpu`, keep the worker for `probe_unknown`.
- **Refusal cap** [Decided: A4; mechanism Proposed]. When this decline makes the job's `DECLINED` count reach `MINICLOUD_PLACEMENT_MAX_DECLINES`, the job goes `RUNNING -> FAILED` (existing edge) with the writes of Section 7.1. A new terminal job state `UNPLACEABLE` was weighed and rejected: a new `chk_jobs_state` value and FSM state, client code that lists states breaks, and a v1.2.0 coordinator would read an unknown state after rollback.
- **What "unplaceable" covers** [Owner question OV-14]. A4 says the cap "ends an unplaceable job". The cap can only count declines, and a worker can only decline a job it was given. A job that no node can hold is never given to a worker (Section 3.5), so it is never declined and never capped: it waits in `QUEUED` until cancelled or until a node that fits registers. This ADR therefore reads A4's "unplaceable" as "declined `MAX_DECLINES` times". If the owner meant to end never-fitting jobs too, OV-14 lists the options.
- **A worker that declines everything** cannot take the same job again during the cool-down; other workers get it; the cap bounds the total. Zero-demand jobs are never declined (Section 7.5).

### 7.3 Q3: releasing node demand, and the event

- The decline sets the attempt `DECLINED`; `reserved(n)` sums only `PENDING`/`RUNNING` attempts, so the demand is released in that transaction. No separate release step exists that could be skipped. [Proposed; derivation Decided: ADR-0022 Section 7.5 (accepted design)]
- The requeued job has no reservation, so it holds no job demand until the pass reserves it again, after admission. [Proposed]
- New event type `JOB_DECLINED` in `internal/domain/events.go`, details `{attempt_id, attempt_no, worker_id, node_id, reason, declines, cooldown_until, from_state, to_state}`, all bounded values. [Proposed; OV-5]

### 7.4 Q4: slots (ADR-0019) and lapses and fallback (ADR-0020)

[Proposed]

- **Slot.** The worker declines inside `ExecuteAndReport`, before executing, so `runAttempt`'s single deferred release frees the slot when the decline call returns. No new release site (ADR-0019 Section 2.3). In the database, `A(w)` drops by one in the decline transaction.
- **Not a lapse.** A decline does not change `assignment_lapses` and does not count toward `MINICLOUD_ASSIGNMENT_MAX_LAPSES`. A lapse means the worker did not come; a decline means it came and the machine could not take the job. The lapses arm widens the set of workers that may claim; after a decline the set must narrow.
- **Fallback arms** apply rule 6 and admission (Section 3.6), so a declining worker cannot take the job back through fallback during its cool-down.
- **Re-offer at once** is prevented by rule 6 in the pass and in every claim path.

### 7.5 Q5: what the worker checks, with which inputs and settings

[Proposed; "the worker makes the final decision" is Decided: A5]

- **Only jobs with demand are checked.** A job without `memory_mb` (or `cpu_cores`) is never declined. `os` and `arch` are not re-checked: the coordinator compared them with the hardware row this worker's own binary reported.
- **Input.** A live call to the platform probe's `Telemetry` (`internal/platform/probe.go` interface `Probe`), the same source as the telemetry reports. The `Agent` owns a second probe instance for this (created with its existing `newProbe` seam), used by attempt goroutines under a mutex, because the node goroutine's probe is owned by that goroutine alone.
- **Settings.** The coordinator sends what it used, in the assignment: `resource_check: {memory_reserve_mb, telemetry_interval_ms}` (plus `logical_cores`, `cpu_max_utilization_percent`, `cpu_min_idle_cores` if CPU is kept). The worker has no resource settings, so the two sides cannot disagree by configuration. Worker-side settings (drift) and a zero margin at the worker (declines too late) were weighed and rejected.
- **Test.** `live_available_mb - memory_reserve_mb - own_recent_mb >= memory_mb`, where `own_recent_mb` is the demand of this worker's other attempts claimed within one `telemetry_interval_ms` (a worker with several slots may have just started jobs that have not allocated yet). Same domain function as the coordinator.
- **Reason precedence.** A nil probe field or a probe error for a demanded dimension gives `probe_unknown`; otherwise the first failing dimension in the order memory, cpu.
- **When.** After the renewal goroutine starts (so the lease cannot lapse during the call) and before the executor runs.
- **Decline delivery.** Retried on 5xx and network errors with the existing result-delivery budget and backoff (`deliverResult`). A 404 whose MiniCloud error code is in the worker's existing `recognizedNotFound` set means the job or attempt is gone: stop, as for `/result`. Any other 404, or a 405, means the coordinator has no decline endpoint (it was rolled back while the attempt was in flight): report a `TRANSIENT` failure on `/result` with error "declined: coordinator has no decline endpoint" rather than run a job the machine cannot hold. This uses one retry, the cost of the rollback.
- **Old workers.** A v1.2.0 worker cannot decline. A worker is eligible for demand jobs only if it registered with `"checks_resources": true` (new optional boolean, the `executes_concurrently` pattern of ADR-0020 Section 2.6; absent means false). A V2-3 worker sends `true` only while it is attached to a node and its probe reports `memory_available_bytes` (not the fallback probe of non-Linux builds); otherwise it sends `false`, and every demand job on such a host is refused by the coordinator instead of declined by the worker. [OV-9]

### 7.6 Q6: double counting

Answered in Section 5.3 (coordinator) and Section 7.5 (worker).

## 8. `fifo_pull`

**INV-12r** (the single normative text; AM-7) [Proposed]: under `fifo_pull`, a claim takes the oldest dispatchable job (order `created_at, id`, at most `B` candidates read, statically filtered, locked one at a time) that the worker supports **and** for which rules 0 to 6 of Section 5.2 hold for that worker. It ignores assignment columns (INV-12, unchanged).

## 9. Migration `000009` and rollback

[Proposed; forward-only is Decided: ADR-0010. File (planned): internal/storage/postgres/migrations/000009_resource_placement.sql]

### 9.1 Statements, in order

1. `ALTER TABLE jobs ADD COLUMN req_memory_mb INTEGER, ADD COLUMN req_os VARCHAR(32), ADD COLUMN req_arch VARCHAR(32), ADD COLUMN assigned_node_id TEXT;` (plus `req_cpu_cores INTEGER` if OV-15 keeps CPU). All nullable, no default, no table rewrite.
2. `chk_jobs_requirements`: `req_memory_mb` NULL or > 0; `req_os`/`req_arch` NULL or `~ '^[a-z0-9_]{1,32}$'`. `NOT VALID`, then `VALIDATE` (every existing row is NULL), the pattern of migrations 000003 to 000008.
3. `fk_jobs_assigned_node` `REFERENCES nodes(id) ON DELETE RESTRICT NOT VALID`, then `VALIDATE`. `nodes.id` is `TEXT` (migration 000007), so the types match.
4. `ALTER TABLE attempts ADD COLUMN node_id TEXT, ADD COLUMN demand_memory_mb INTEGER;` (plus `demand_cpu_cores`), with `chk_attempts_demand` (NULL or > 0) and `fk_attempts_node` (`RESTRICT`), each `NOT VALID` then `VALIDATE`.
5. Replace `chk_attempts_state`: drop it and add it again with `'DECLINED'`, `NOT VALID`, then `VALIDATE`.
6. `ALTER TABLE workers ADD COLUMN checks_resources BOOLEAN NOT NULL DEFAULT false;` (constant default: no rewrite on PostgreSQL 16; the 000006 pattern).
7. Indexes (plain `CREATE INDEX` inside the migration transaction, as earlier migrations do):
   - `idx_attempts_node_active ON attempts (node_id, started_at) WHERE node_id IS NOT NULL AND state IN ('PENDING','RUNNING')` — `reserved` and `recent`.
   - `idx_jobs_assigned_node ON jobs (assigned_node_id) WHERE assigned_node_id IS NOT NULL` — the reservation half of `reserved`.
   - `idx_attempts_declined ON attempts (job_id, worker_id, finished_at) WHERE state = 'DECLINED'` — cool-down and decline count. If OV-8 widens the cool-down to the node, the key is `(job_id, node_id, finished_at)` instead; the slice that writes the migration needs the OV-8 answer first (Section 15).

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
| **After rolling forward again**, attempts that v1.2.0 claimed for jobs with requirements have no node or demand snapshot, so `reserved(n)` treats them as zero while they still run. | Snapshots are written only by V2-3 claims. | New demand can be admitted on top of them (rule 5 still sees their real memory use). **Operator step before rolling forward:** wait until `SELECT count(*) FROM attempts a JOIN jobs j ON j.id = a.job_id WHERE a.state = 'RUNNING' AND a.node_id IS NULL AND j.req_memory_mb IS NOT NULL` is 0, or accept the window. |

## 10. Protocol changes (all additive to `/v1`)

[Proposed]

| Where | Change |
|---|---|
| `POST /v1/jobs` | Optional `requirements` (Section 4). |
| `GET /v1/jobs/{id}` | Echoes `requirements`. |
| `GET /v1/jobs/{id}/attempts` | Shows `DECLINED` attempts. |
| `POST /v1/workers/register` | Optional `checks_resources` boolean; `GET /v1/workers` shows it. |
| `POST /v1/workers/{id}/poll` (200) | `assignment.requirements` and `assignment.resource_check` when the job has demand. |
| `POST /v1/jobs/{id}/attempts/{attempt_id}/decline` | New endpoint (Section 7.1). |
| Job events | New `JOB_DECLINED`; new `resolved_by: "worker_declined"` on `JOB_CANCELLED`; new `reason: "declined_cap"` on `JOB_FAILED`; new `reason: "node_changed"` on `JOB_ASSIGNMENT_REVOKED`. |
| Coordinator settings | The `MINICLOUD_RESOURCE_*` settings of Section 5.1; `MINICLOUD_PLACEMENT_DECLINE_COOLDOWN` (duration, default 60 s, placeholder, not measured; valid 10 s to 1 h and at least 2 x `MINICLOUD_NODE_TELEMETRY_INTERVAL`); `MINICLOUD_PLACEMENT_MAX_DECLINES` (integer, default 5, placeholder, not measured; valid 1 to 20). An invalid value is a startup error naming the key. |
| Field limits | New rows in `docs/security/field-limits.md` for every field above. |

## 11. The flip-flop benchmark (OD-22), designed only

[Proposed; "a V2-3 benchmark measures flip-flopping, and smoothing is added only if needed" is Decided: OD-22]

**Scenario `s6` in `cmd/mcbench`** (planned). One coordinator started from `-bin-dir`, real PostgreSQL, loopback only (node routes are local-only).

- **Simulated nodes and workers.** Real worker binaries on one machine all see the same `MemAvailable`, so they cannot show differing nodes. `s6` drives the protocol itself: it registers `N` nodes with fixed hardware, registers one worker per node with `node_id` and `checks_resources: true`, posts **scripted telemetry** at the coordinator-assigned interval, and runs a poll/decline/commit loop per worker that calls the **same domain function** as the worker (Section 5.2) on a **scripted live value**. The coordinator code under test is the real one.
- **Scripts.** (1) *Quiet:* free memory constant, well above the threshold. (2) *Noise below margin:* random noise of amplitude below `reserve`. (3) *Noise at the edge:* free memory oscillating around `reserve + d`. (4) *Step:* below the threshold for one interval, then back. (5) *Telemetry stops while load rises:* measures declines in the window before the sample goes stale (Section 3.3). The live value follows the script with a lag of one interval. If CPU is kept, (6) a CPU step up then decay.
- **Workload.** Jobs with `memory_mb` sized so each node fits a known number at once; zero-demand control jobs; fixed submit rate; one run with `B` never-fitting jobs at the head of a type to check the static filter.
- **Measures** (JSON report with the ADR-0021 environment block):
  - *Verdict flips:* how often each node's admission verdict (rules 4 and 5) for a fixed reference demand changes per minute.
  - *Placement switches:* how often the chosen node for consecutive placements of one demand class changes because a node entered or left the eligible set (not rotation). If OV-6 is B, C or D: band or rank changes per node per minute.
  - *Declines:* per claim, by reason; cap failures; cool-down hits.
  - *Time to placement:* submit to `RUNNING`, p50/p95/p99, demand and control jobs separately.
  - *Cost:* pass duration under backlog; time demand claims wait on the node lock.
  - *Balance:* spread of `reserved / effective capacity` across nodes.
- **Pass/fail signals** [Proposed; OV-13; thresholds are placeholders, not measured]: smoothing is **not** needed if scripts 1 and 2 show no verdict flip and no placement switch beyond rotation, and script 3 keeps declines below 5% of claims with no cap failure for a job that fits some node. Smoothing **is** a candidate if script 2 shows any flip (margin too small for the noise) or script 3 exceeds the decline threshold. A failed signal goes to the owner with the numbers; it does not change the design by itself.
- **Real-worker run.** Real worker binaries with `sha256_loop` load and node reporting on; checks that the simulated loop matches real behaviour on one machine.

## 12. Threats, failure modes and limits

All endpoints stay unauthenticated until V3-2. [Decided: SEC-004, SEC-070]

| # | Risk | Bound or mitigation | Label |
|---|---|---|---|
| T-D1 | A rogue or buggy worker declines every demand job. | Cool-down per (job, worker); cap per job; zero-demand jobs cannot be declined. A rogue worker can already fail jobs through `/result` (SEC-004 class). | [Proposed] |
| T-D2 | A caller declines another worker's attempt. | Same checks as `/result`. Planned test `TestAbuse_Decline_WrongTokenOrWorker`. | [Proposed] |
| T-D3 | Fake telemetry (SEC-070; ADR-0022 T1) hides load or fakes free memory. | Telemetry only refuses; rule 5 never admits past rule 4. A fake hardware total can (ADR-0022 T1, open until V3-2). | [Decided: ADR-0022 T1; bound Proposed] |
| T-D4 | Hostile `requirements` (huge values, wrong types, unknown keys, control characters). | Section 4.1 validation; field-limit rows; planned test `TestAbuse_SubmitRequirements_Hostile`. | [Proposed] |
| T-D5 | Decline flood. | Each call needs a live attempt and its token; a repeat is rejected with 409 and writes nothing. | [Proposed] |
| T-D6 | **Head-of-type stall:** a client submits `B` jobs that fit no node, to block a type. | Static candidate filter (Section 3.5, option B'): such jobs never enter the batch. Planned test `TestProperty_BatchHeadSkipsNeverFits`. | [Proposed] |
| L-1 | `B` blocked-now jobs fill a type's batch. | Bounded in time by load release, the cool-down and the cap. Measured by `s6`. | [Proposed] |
| L-2 | Large jobs overtaken indefinitely by smaller ones of the same type. | Known limit; option C' (node hold) if `s6` shows it. | [Proposed] |
| L-3 | Node telemetry stops: up to 3 intervals of admission on an old sample, then no demand placement until the next report. | Worker check; `s6` script 5. | [Proposed] |
| L-4 | Jobs no node can hold wait in `QUEUED` until cancelled. | OV-14. | [Owner question OV-14] |
| L-5 | Rollback to v1.2.0 drops requirements; roll-forward has a window of unsnapshotted attempts. | Section 9.3 operator step. | [Proposed] |
| S-1 | **Pass cost.** Per decision the pass adds reads of hardware, telemetry, `reserved` and cool-down for the job-independent eligible workers; worst case about `types x B x (1 + rechecks)` eligibility evaluations per pass, as today, each heavier. Early exit is kept (Section 3.5). | Not measured; `s6` reports pass duration under backlog. | [Proposed] |
| S-2 | **Node lock contention.** A demand claim on node `n` waits while a pass that reserved on `n` is open (one pass duration). In a one-node setup with many workers, every demand claim waits behind the pass. Zero-demand claims never wait. | Not measured; `s6` reports claim wait time. | [Proposed] |
| S-3 | **Claim scan cost.** Fallback and `fifo_pull` claims for a worker that fits nothing do up to `B` row locks and admission checks per poll. | Bounded by `B`; not measured. | [Proposed] |

## 13. Alternatives weighed elsewhere in this ADR

Options for each tension are in Section 3; for the margin in 5.1; double counting in 5.3; state, transition, endpoint, terminal state and poll-time values in 7.1 and 7.2; worker inputs in 7.5; schema shape in 9.1.

## 14. Proposed amendments to accepted ADRs (not applied here)

Each is applied by the slice named, as an amendment section at the end of that ADR. [Proposed]

| ID | ADR | Amendment | Slice |
|---|---|---|---|
| AM-1 | 0017 Sections 2.2, 2.3, 2.6, INV-4b | Eligibility gains rules 0 to 6 per job; S1 and INV-4b are restated over `E(t, j)` with the same guarantee; INV-4b's generator varies eligibility per job; a pass-level S1 test is added. (Option A.) | V2-3c |
| AM-1b, 1c, 1d | 0017 Section 2.6, INV-4b | Only if OV-6 picks B (top band), C (zero-demand scope) or D (weighted bound). | V2-3c |
| AM-2 | 0017 Sections 2.1 (head-of-type), 2.5, INV-15 | Skip a job with no eligible worker; never-fits jobs are not candidates; early exit kept. | V2-3c |
| AM-3 | 0022 Section 7.3 | Stale telemetry fails closed for demand; the telemetry rule subtracts recent demand (Section 5.3). | V2-3c |
| AM-4 | 0022 Section 7.7 and Section 16 D-1 | The margin is the Section 7.7 reserve (Section 5.1); the dimension-configured rule; D-1 answered by Section 7 here. | V2-3a |
| AM-5 | 0015 Section 2 | Budget and backoff use used attempts (`attempt_no` minus `DECLINED`); `DECLINED` is not a failure class. | V2-3d1 |
| AM-6 | 0020 Sections 2.3, 2.4 | A decline is not a lapse; fallback arms apply cool-down and admission with a bounded scan. | V2-3c |
| AM-7 | 0017 INV-12 | Sibling invariant INV-12r (Section 8). | V2-3c |
| AM-8 | 0014 Section 5 | The decline endpoint follows the accept-until-swept rule. | V2-3d1 |
| AM-9 | 0022 Section 7.3, last bullet | Legacy workers also cannot take constraint-only (`os`/`arch`) jobs. | V2-3c |
| AM-10 | 0017 INV-14 | Bounded fallback liveness counts jobs admissible for the polling worker. | V2-3c |
| Docs | `docs/state-machine.md`, `docs/protocol.md`, `docs/schema.md`, `docs/security/field-limits.md` | `RUNNING -> QUEUED`, `DECLINED`, `JOB_DECLINED`; protocol, schema and field-limit rows. | the slice that ships each change |

## 15. Implementation slices

Builder: Claude Code for every slice, as AGENTS.md section 7 assigns (each touches the migration, repository, locking or state machine), except the config parsing of V2-3a and the field-limit and docs rows, which may go to Gemini. Each slice needs an owner-approved task entry, the full gates of AGENTS.md section 6 with PASS/SKIP/FAIL counts, and a mutation proof for every new guard (break the code in a throwaway worktree, show the test fails, restore). Conformance tests run against both repositories. [Proposed]

| Order | Slice | Owner values needed first | Scope |
|---|---|---|---|
| 1 | **V2-3a** domain and config | OV-1, OV-2, OV-3, OV-5, OV-15 | Requirement type and validation; `DECLINED`; `JOB_DECLINED`; edge `RUNNING -> QUEUED`; used-attempts function; the admission decision function (rules 1 to 6, recent demand, rounding); settings parsing; AM-4. No storage, no API. |
| 2 | **V2-3b** migration and snapshots | OV-4, OV-5, OV-8, OV-9, OV-15 | Migration `000009`; both repositories store requirements and `checks_resources`, snapshot `attempts.node_id` and demand at claim (and in `DispatchJob`), `jobs.assigned_node_id` at reservation; `reserved` and `recent` derivation. Placement unchanged. |
| 3 | **V2-3c** admission in every placement path | OV-6, OV-7, OV-8, OV-10 | Rules 0 to 6 and the static filter in the pass, own arm (node check), fallback arms and `fifo_pull` (bounded scan); node locks; cool-down predicate; AM-1 (or 1b/1c/1d), AM-2, AM-3, AM-6, AM-7, AM-9, AM-10. |
| 4 | **V2-3d1** decline in storage | OV-2, OV-5 | Repository `DeclineAttempt` (both backends) with the Section 7.1 writes; used attempts at the budget and backoff sites; cap; AM-5, AM-8. |
| 5 | **V2-3d2** API, worker and docs | OV-11, OV-12 | Submit and job-view `requirements`; register `checks_resources`; poll `requirements` and `resource_check`; decline endpoint; worker probe, check and decline call; `docs/protocol.md`, `docs/schema.md`, `docs/state-machine.md`, `docs/security/field-limits.md`, CHANGELOG (with the OV-12 answer). |
| 6 | **V2-3e** flip-flop benchmark | OV-13 | `mcbench s6` (Section 11); run it; real numbers to the owner, who decides on smoothing. |

### 15.1 Tests (all planned)

| Test | Guards | Slice |
|---|---|---|
| `TestAdmission_Table` (planned) | Every rule boundary: exact fit admits, 1 MiB over refuses; NULL hardware total, NULL `memory_available`, stale telemetry, missing `checks_resources`, `os`/`arch` mismatch all refuse; rounding toward refusal. | a |
| `TestAdmission_NeverAdmitsWhatStaticRefuses` (planned) | Property, 1,000 iterations: no telemetry value admits what rule 4 refuses (kills ADR-0022 mutant R11 at domain level). | a |
| `TestReserve_MaxOfMinAndPercent` (planned) | The larger of minimum and percentage applies (kills R12 at domain level). | a |
| `TestConfig_ResourceHeadroom_Validation` (planned) | Each variable at its edge and one past; partial configuration is a startup error; unset means not configured (R13). | a |
| `TestConfig_PlacementSettings_Validation` (planned) | Cool-down and cap ranges; cool-down below 2 x telemetry interval refused. | a |
| `TestUsedAttempts_BudgetAndBackoff` (planned) | N declines then one failure: retry allowed as on attempt 1, backoff equals `backoff(1)`. | a, then d1 at the four call sites |
| `TestMigration000009_FreshSchemaAndConstraints` (planned) | Columns, CHECKs (bad rows rejected, `DECLINED` accepted), FKs, indexes; last-migration pin moves to 9. | b |
| `make test-compat-v120` (planned target) | Builds `cmd/coordinator` at tag `v1.2.0` in a throwaway worktree under `~/mc-mut-claude`, migrates this worktree's test database to 9 with the new `migrate`, starts the old binary, asserts `/readyz`, runs one submit-claim-commit. Skipped without `MINICLOUD_TEST_DATABASE_URL`; not part of `make test-db`; run once per slice that changes the schema. | b |
| ADR-0022 Section 14.4 rows "Completion", "Failure", "Cancellation", "Lease expiry", "Coordinator restart", "Claim moves demand", "Live reservation blocks placement", "Re-registration (attempts)", "Re-registration (reservation)" | `reserved` derivation and snapshots (mutants R2, R3, R9). | b |
| `TestConformance_ZeroDemandWritesNoNodeColumns` (planned) | A job without requirements gets NULL node columns, and its reservation to a worker with a node is honoured. | b |
| ADR-0022 Section 14.4 rows "Atomicity", "Atomicity (PostgreSQL)", "Lock order", "Lock order (hierarchy)", "Re-registration race", "Unknown", "Telemetry never guarantees", "Hardware shrink", "Headroom (memory)", "Headroom never raises", and "Headroom (CPU)" if CPU is kept | Admission under the node lock (mutants R1, R4 to R8, R10 to R12). | c |
| `TestPostgresRepository_Pass_NodeLocksAcrossDecisions_NoDeadlock` (planned) | Two decisions on different nodes, a concurrent claim, and a re-registration that moves a worker between the nodes; no `40P01` escapes, the pass either commits or retries next tick. `-race -count=50`. | c |
| `TestProperty_Pass_S1WithMixedDemand` (planned) | The real pass (both backends) with demand and zero-demand jobs keeps S1 over `E(t, j)`; an admission failure never removes a worker from later decisions. | c |
| `TestProperty_BatchHeadSkipsNeverFits` (planned) | `B` never-fitting heads, then a fitting job: the fitting job is reserved in the same pass (INV-15 as amended). | c |
| `TestConformance_FifoPull_RulesAndBoundedScan` (planned) | INV-12r; returns 204 after `B` refusals; locks one job row at a time; a concurrent poller can take a job the first skipped. | c |
| `TestConformance_FallbackArm_SkipsInadmissibleHead` (planned) | INV-14 as amended. | c |
| `TestConformance_OwnArm_NodeChangedRevokes` (planned) | Node mismatch: `JOB_ASSIGNMENT_REVOKED {reason: "node_changed"}`, lapses unchanged, falls through to fallback. | c |
| `TestConformance_LegacyWorker_ZeroDemandUnchanged_ConstraintRefused` (planned) | Zero-demand jobs keep today's eligibility on legacy workers; `os`/`arch` jobs do not. | c |
| `TestConformance_Decline_*` (one per case) (planned) | Demand and slot released in one transaction; no retry used; cool-down blocks the same worker in the pass and every claim path; cap fails the job with `declined_cap` (and not one decline earlier); `CANCEL_REQUESTED` decline cancels; repeat decline gets 409 and writes nothing; decline is not a lapse. | d1 |
| `TestAPI_SubmitRequirements_*`, `TestAbuse_SubmitRequirements_Hostile`, `TestAbuse_Decline_WrongTokenOrWorker` (planned) | Field validation, error codes, unknown keys inside `requirements`, case-insensitive names; endpoint authorisation and 409 order. | d2 |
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

## 16. Open values for the owner

"Placeholder, not measured" means no measurement stands behind the number.

| ID | Value | Recommendation | Reasoning |
|---|---|---|---|
| OV-1 | Cool-down length | **60 s** (placeholder, not measured); valid 10 s to 1 h and at least 2 x the telemetry interval (startup error otherwise). Alternative: an event-driven cool-down that lasts until the node has sent a sample newer than the decline (for `memory`/`cpu`), with a floor. | The cool-down only helps if the coordinator sees a new sample before it offers the job to the same worker again; a new sample arrives every interval, so the floor is tied to the interval. 60 s covers 6 samples at the default 10 s. |
| OV-2 | Refusal cap | **5** (placeholder, not measured); valid 1 to 20. | With one worker and a 60 s cool-down, 5 declines take at least 4 minutes. With several workers they can come within one telemetry interval, so the cap, not the cool-down, bounds a job's life in that case. |
| OV-3 | Safety margin | The ADR-0022 Section 7.7 reserve (Section 5.1). **Owner confirms** the reading of OD-22 "fixed" against Q5 "no fixed reserve". | Two decided inputs read differently; only the owner settles it. |
| OV-4 | Field names and units | `requirements` with `memory_mb` (MiB), `os`, `arch`. | `min_free_memory_mb` reads as a filter that does not add up; demand is reserved. |
| OV-5 | State and event names | Attempt state `DECLINED`; job back to `QUEUED`; event `JOB_DECLINED`; cap ends in `FAILED` with `declined_cap`. | No new job state; one attempt state; one event type. |
| OV-6 | **Tension 4** | **Owner question.** Recommended: option A (filter, then round-robin); D if OD-21 must be carried out now. | Section 3.4. |
| OV-7 | Stale telemetry | Fail closed for demand. | Section 3.3. |
| OV-8 | Cool-down scope | **Owner question.** Recommended: node for `memory`/`cpu`, worker for `probe_unknown`. | Resources are node-owned; changes the decided package, so the owner decides. Changes one index (Section 9.1). |
| OV-9 | `checks_resources` | Add it. | Without it a v1.2.0 worker with a node takes demand jobs and skips the decided worker check (A5). |
| OV-10 | FIFO within a type | Option B' (static filter, then skip); C' (node hold) if measured. | Section 3.5. |
| OV-11 | Unknown keys inside `requirements` | Reject with 400. | A typo must not drop a hard constraint. |
| OV-12 | Validated new field and the `/v1` rule | Confirm it is additive under ADR-0004. | Section 4.2. |
| OV-13 | Benchmark thresholds | No flip in scripts 1 and 2; declines < 5% and no cap failure for fitting jobs in script 3. | Placeholders, not measured. |
| OV-14 | Jobs no node can hold | **Owner question.** Recommended: they wait in `QUEUED` until cancelled; the cap applies to declines only. Alternatives: reject at submit when no current node could hold the job (nodes change later), or fail a queued job after a time limit with reason `unplaceable`. | A4's "ends an unplaceable job" read narrowly (Section 7.2). |
| OV-15 | CPU in the first version | **Drop it**: memory, `os` and `arch` only. | The CPU signal is a one-minute load average, smoothed by the kernel, which conflicts with OD-22's "no smoothing" and with the recent-demand rule. CPU can be added later, additively, with a better signal. If kept, Section 5.2's CPU rules apply. |

## 17. Consequences

- Jobs submitted without `requirements` (every job with today's API) are placed by the same rules and with the same fairness as today; they never lock `nodes`, are never declined, and stay eligible on legacy workers. Their extra query cost inside the shared pass is not measured (S-1). [Proposed]
- Placement of demand jobs follows one decision function in every path and both backends. Demand is derived from rows, so release has no separate step. [Proposed]
- Limits L-1 to L-5 and costs S-1 to S-3 (Section 12) are accepted for the first version and measured by `s6`. [Proposed]
- Speed-based scoring and smoothing stay out until measured. [Decided: OD-21, OD-22]
- Before V3-2, any local process can post node data (SEC-070), and placement built on it inherits that. [Decided: ADR-0022 Section 17]
