# ADR 0023: Resource-Aware Placement (V2-3)

## Status

**Status: Proposed (2026-12-03).** Written by task V2-3-ADR (branch `agent/claude/V2-3-ADR`, based on `origin/main` at `2d3f2fd`, after GATE-2 and V2-3-INPUTS were merged). Design only: no code, no migration file and no change to another ADR ships with this document. Every amendment to an accepted ADR is **proposed here** (Section 13) and applied only by the slice that implements it, after the owner accepts this ADR.

Builds on [ADR 0022](0022-node-capability-model.md) (node model, resource model of Section 7, the D-1 item of Section 16, the NODE-HARDEN amendment of Section 18), [ADR 0017](0017-assignment-round-robin.md) (round-robin pass, fairness S1, FIFO within a type), [ADR 0020](0020-round-robin-real-slots.md) (real slots, `A + R < S`), [ADR 0019](0019-worker-concurrency-semantics.md) (worker slots), [ADR 0015](0015-retry-policy-and-failure-classification.md) (retry budget), [ADR 0014](0014-lease-model-and-expiry.md) (leases), [ADR 0004](0004-version-boundaries-and-compatibility.md) and [ADR 0010](0010-migrations-policy.md) (additive `/v1`, forward-only migrations). Input brief: `reports/gemini/V2-3-INPUTS.md` (task V2-3-INPUTS).

### Labels

Every statement carries one label.

- **[Decided: source]**: an owner answer (OD-21, OD-22, OD-24 and the D-1 package, all 2026-12-03), an accepted ADR, or merged code (confirmed by code reading on `origin/main` at `2d3f2fd`). ADR-0022 says that after its acceptance a [Proposed] label in it means "designed and accepted, not yet implemented"; this ADR cites such text as **[Decided: ADR-0022 (accepted design)]**.
- **[Proposed]**: this ADR's design. Binding only after the owner accepts it.
- **[Owner question]**: a choice this ADR does not make. Each one is in the open values table (Section 15) with a recommendation.

No number in this ADR is a measurement. Every default proposed below is a placeholder, marked "placeholder, not measured", until the owner sets it or a benchmark replaces it.

## 1. Context

### 1.1 Owner answers this design is built on

| # | Answer | Label |
|---|---|---|
| A1 | **OD-21.** Capacity-only scoring (most free RAM/CPU headroom), with ties in ADR-0017 round-robin order. Speed comes later, once it is measured. | [Decided: OD-21, owner 2026-12-03, `docs/post-v1/OPEN_DECISIONS.md`] |
| A2 | **OD-22.** Measure first. No smoothing in the first V2-3 version: the latest fresh sample plus a fixed safety margin. A V2-3 benchmark measures flip-flopping, and smoothing is added only if needed. | [Decided: OD-22, owner 2026-12-03] |
| A3 | **OD-24.** Structured, optional, additive job requirement fields (for example `min_free_memory_mb`, `os`, `arch`). Labels may come later. | [Decided: OD-24, owner 2026-12-03] |
| A4 | **D-1 package.** A refusal is not a failure (no retry used); the job is requeued; the refusing worker is skipped for that job during a cool-down; a per-job refusal cap ends an unplaceable job with a clear reason; the slot is freed and an event is recorded. | [Decided: owner 2026-12-03, task V2-3-ADR] |
| A5 | **ADR-0022 Q5.** The worker makes the final decision before starting a job; the coordinator's telemetry is only an estimate. | [Decided: ADR-0022 Section 7.7, owner answer Q5] |
| A6 | **ADR-0022 Section 18.** Telemetry interval 10 s by default (1 s to 5 min), `expires_at = received_at + 3 x interval` on the database clock; stale means unknown, never unhealthy; hardware updates never invalidate existing reservations. | [Decided: ADR-0022 Section 18, NODE-HARDEN `35a1439`] |

### 1.2 What exists in the code today

| Fact | Where (confirmed by code reading at `2d3f2fd`) | Label |
|---|---|---|
| The assignment pass picks a worker per decision: an eligibility query, then `scheduler.NextAfterCursor`, then a re-check under the worker row lock. | `internal/storage/postgres/assignment.go` funcs `assignChooseWorker` and `assignLockAndRecheck`; in memory `internal/storage/inmemory_assignment.go` func `eligibleWorkersLocked` | [Decided: code] |
| The round-robin claim has an own arm and two fallback arms. | `internal/storage/postgres/assignment.go` func `claimTx`; in memory func `claimLocked` | [Decided: code] |
| `fifo_pull` claims the oldest dispatchable job the worker supports. | `internal/storage/postgres/repository.go` func `DispatchNextJob`; `internal/storage/inmemory.go` func `DispatchNextJob` | [Decided: code] |
| The retry budget is `attempt_no < max_attempts`, decided in four places. | `internal/domain/failure.go` func `ResolveFailure` (called from both `CommitAttempt` funcs), and the two sweepers: `internal/storage/postgres/leases.go` func `applySweep`, `internal/storage/inmemory.go` (sweep path) | [Decided: code] |
| A worker frees its slot in exactly one place, the deferred function of `runAttempt`, after `ExecuteAndReport` returns. | `internal/worker/client.go` func `runAttempt` | [Decided: code, ADR-0019 Section 2.3] |
| No `MINICLOUD_RESOURCE_*` setting is parsed anywhere. | `internal/config` has none | [Decided: code] |
| A v1.2.0 coordinator refuses to start only when the schema is **behind** its newest embedded migration (`currentVer < requiredVer`); a newer schema is accepted. | `cmd/coordinator/main.go` at tag `v1.2.0` (schema check on boot) | [Decided: code at `v1.2.0`] |
| No job field carries a resource request; no attempt carries a node; no attempt state means "declined". | `internal/api/handlers.go` type `SubmitJobRequest`; migration `000001_initial_schema.sql` (`chk_attempts_state`) | [Decided: code] |

## 2. Decision summary

| # | Question | Proposal |
|---|---|---|
| P1 | Requirement fields (OD-24) | One optional object `requirements` on `POST /v1/jobs`: `memory_mb` (MiB), `cpu_cores` (whole cores), `os`, `arch`. Absent means no requirement. Unknown keys inside it are rejected. (Section 4) |
| P2 | Safety margin (OD-22) | The margin **is** the ADR-0022 Section 7.7 reserve and CPU thresholds, read from the latest fresh sample with no smoothing. No new margin setting. (Section 5) |
| P3 | Double counting (D-1 Q6) | The telemetry test subtracts only demand that the sample cannot contain yet: attempts started after the sample, and live reservations. The worker subtracts nothing. (Section 5.3) |
| P4 | Stale telemetry (tension 3) | Fails closed for jobs with demand: no fresh sample, no placement on that node. Zero-demand jobs are untouched. (Section 3.3) |
| P5 | Placement choice (tension 4) | **Owner question.** Recommendation: capacity as a filter, then plain round-robin among the workers that pass (S1 and INV-4b unchanged). (Section 3.4) |
| P6 | FIFO within a type (tension 5) | A head job that no worker can take is skipped; newer jobs of the same type may be placed. INV-15 is amended to "the oldest job **that has an eligible worker**". (Section 3.5) |
| P7 | `fifo_pull` (tension 6) | `fifo_pull` applies the same requirement filter, admission, cool-down and decline. It still ignores the assignment columns (INV-12). (Section 3.6) |
| P8 | Decline (D-1) | New endpoint `POST /v1/jobs/{id}/attempts/{attempt_id}/decline`; new attempt state `DECLINED`; job `RUNNING -> QUEUED`; event `JOB_DECLINED`; no retry used; cool-down and cap derived from `DECLINED` attempt rows. (Section 7) |
| P9 | Migration | `000009`: requirement columns on `jobs`, node and demand snapshot on `attempts`, `jobs.assigned_node_id`, `DECLINED` in `chk_attempts_state`, `workers.checks_resources`, three partial indexes. A v1.2.0 coordinator still starts on it. (Section 9) |

## 3. The six tensions of the input brief

Each tension has options, a recommendation and the amendment it implies. The brief's numbering is kept.

### 3.1 Tension 1: speed and EMA smoothing in `NODE_CAPABILITIES.md` against OD-21 and OD-22

`docs/post-v1/NODE_CAPABILITIES.md` proposes scoring by "free capacity and measured speed", speed as a "median of N runs" and telemetry "smoothed with an exponential moving average plus hysteresis". OD-21 defers speed and OD-22 forbids smoothing in the first version. [Decided: both texts]

| Option | Effect | Fails when |
|---|---|---|
| A. Add pointers in `NODE_CAPABILITIES.md` to this ADR at each superseded row; keep the old text as history. | The reader of the old rows is sent to the current rule. History stays. | A reader skips the pointer. |
| B. Rewrite the rows. | One current text. | Loses the record of what was proposed and why it changed. |
| C. Leave both. | Nothing to do. | Two documents disagree; AGENTS.md section 4 says report and correct. |

**Recommendation: A** [Proposed]. This task adds the pointers (the only edit to `NODE_CAPABILITIES.md`). No ADR amendment is needed: those rows were never accepted.

### 3.2 Tension 2: ADR-0022 Section 7.7 headroom settings against OD-22's fixed safety margin

Covered in Section 5.1. Recommendation: the Section 7.7 settings **are** the fixed safety margin; no new setting. [Proposed]

### 3.3 Tension 3: stale telemetry

ADR-0022 Section 7.3 leaves open whether stale telemetry blocks placement or is ignored by its rule 3. `NODE_CAPABILITIES.md` says an expired record counts as unknown and unknown never passes a hard constraint. [Decided: both texts]

| Option | Effect | Fails when |
|---|---|---|
| A. **Fail closed.** A job with non-zero demand is not placed on a node whose telemetry is absent or stale. | Matches "unknown never passes" and OD-22's "latest **fresh** sample". The worker's own check stays a second line, not the only one. | A node's telemetry stops (worker crash, reporting off, coordinator restart before the first report): that node takes no demand jobs for up to 3 intervals (30 s by default) after reports resume. Zero-demand jobs are unaffected. |
| B. Ignore rule 3 when stale; rule 2 (static accounting against the hardware total) still applies. | Placement continues through a telemetry outage. | Another program on the node fills memory while telemetry is out; only the worker check stops the job. |
| C. Fail closed for scoring, ignore for admission. | Only matters if scores exist (tension 4 option B or C). | Same as B for admission. |

**Recommendation: A** [Proposed]. Reason: the worker check (Section 7) needs the coordinator to have filtered first, or every stale-telemetry node becomes a decline loop that burns the refusal cap. `os` and `arch` come from `node_hardware`, not telemetry, so they do not depend on freshness.

**Amendment:** ADR-0022 Section 7.3, second bullet: "stale or absent telemetry blocks placement of non-zero demand on that node (fail closed)". (Section 13, item AM-3)

### 3.4 Tension 4: capacity scoring against round-robin fairness (S1, INV-4b) — **owner question**

**The problem.** OD-21 ranks workers by free RAM/CPU headroom and uses round-robin only for ties. Headroom is a continuous value (bytes, milli-load), so two nodes almost never tie. The node with the most headroom wins every decision until its headroom drops below another node's. ADR-0017 Statement S1 ("no double selection while another eligible worker waits") and its property test INV-4b would then fail for every workload with more than one node. A second problem the brief did not list: a legacy worker (no node) has unknown headroom. If unknown scores lowest, a legacy worker would lose every zero-demand job to a node worker, which changes today's behaviour for every job submitted with the current API. [Decided: ADR-0017 Section 2.6 S1 and INV-4b; the analysis is Proposed]

The owner answered OD-21 before this was visible. This ADR therefore **does not decide** tension 4; it asks.

| Option | Mechanism | What it costs | Fails when |
|---|---|---|---|
| A. **Capacity as a filter, then round-robin.** A worker is eligible only if its node passes admission (Section 5) for the job. Among eligible workers, the ADR-0017 cursor rule picks, as today. No score. | S1 and INV-4b hold unchanged, because eligibility already varies per decision and S1 is stated over per-decision eligibility. No ADR-0017 amendment for fairness. Simplest. Does not prefer the emptiest node: two jobs may land on a fuller node while an emptier one waits its turn. | OD-21's "most free headroom" is not carried out; the owner's answer is replaced by a filter. Placement is spread by rotation, not by load. |
| B. **Banded score.** Compute each eligible worker's free fraction after placement on the job's demanded dimensions, cut it into `K` bands (for example quarters), keep only the top band, then apply the cursor rule inside it. Zero-demand jobs skip scoring (all workers in one band), so legacy workers keep today's share. | Carries out OD-21 coarsely. S1 holds **within the top band**: INV-4b is amended to define `E(t)` as the top band. Adds one setting (`K`) and one pure function. | A node near a band edge moves between bands with telemetry noise (the flip-flop OD-22 wants to measure). Fairness across bands is lost by design. |
| C. **Exact score, round-robin only on exact ties.** OD-21 as written. | Most direct reading of OD-21. | S1 and INV-4b are lost for demand jobs; INV-4b must be scoped to zero-demand jobs. The best node takes every job until it is full, then the next: packing by headroom order, with the most flip-flop under noise. |

**Recommendation: A for the first V2-3 version** [Proposed; **owner question OV-6**]. Reasons: it keeps an accepted, property-tested invariant; it needs no telemetry for ordering, so the OD-22 benchmark measures only admission churn, not ranking churn; and option B can be added later as a pure change inside the eligible set if the benchmark shows imbalance. If the owner keeps OD-21 as written, B is the recommended form, because C gives up S1 without a measured reason.

**Amendments:** option A: none for fairness; ADR-0017 Section 2.2 gains the admission predicates (AM-1). Option B: ADR-0017 Section 2.6 and INV-4b redefine `E(t)` as the top band (AM-1b). Option C: INV-4b scoped to zero-demand jobs (AM-1c).

### 3.5 Tension 5: strict FIFO within a type (INV-15) against unplaceable head jobs and cool-downs

**The problem.** ADR-0017 Section 2.5 says that once `E(t)` is empty, the rest of the type's batch waits; no job is passed over for a newer one. Today `E(t)` does not depend on the job. With requirements and cool-downs it does: the head job may need 64 GiB that no node has, or every worker that could take it may be in cool-down for it, while a newer 1 GiB job of the same type fits. [Decided: ADR-0017 Section 2.5 and INV-15; analysis Proposed]

| Option | Effect | Fails when |
|---|---|---|
| A. **Strict.** An unplaceable head blocks its type. | INV-15 unchanged. | One oversized job stops every job of its type indefinitely (head-of-line blocking). With a cool-down, every decline also blocks the whole type for the cool-down. |
| B. **Skip the unplaceable.** Eligibility is computed per job, `E(t, j)`. A candidate with empty `E(t, j)` is skipped and the pass goes on to the next candidate of the same type, still in `created_at, id` order. | Small jobs keep flowing. Among jobs that **can** be placed, FIFO order holds. | A large job can be overtaken indefinitely if small jobs keep the free capacity below its demand (starvation of large jobs). If the first `B` candidates of a type are all unplaceable, newer placeable jobs beyond the batch wait (the batch is read before eligibility is known). |
| C. **Skip, with aging.** As B, but after a job has waited past a threshold, newer jobs of its type that would use the capacity it needs are held back on the nodes where it could fit. | Bounds large-job starvation. | Needs a "would fit once freed" prediction and a new setting; complex; not needed before measurement. |

**Recommendation: B** [Proposed]. Starvation of large jobs and the batch limit are stated as known limits (Section 16) and measured by the flip-flop benchmark (Section 11). Option C is the follow-up if measured.

**Amendment AM-2 (ADR-0017 INV-15 and Section 2.5):** "In every pass, the oldest dispatchable unassigned job of type `t` **that has at least one eligible worker** is reserved. A job with no eligible worker is skipped, not blocking; jobs behind it in the same type may be reserved." The INV-15 property test gains jobs with unsatisfiable requirements.

### 3.6 Tension 6: `fifo_pull` with requirements and declines

`DispatchNextJob` ignores assignment columns (INV-12) and is the rollback policy (ADR-0017 Section 5.2). [Decided]

| Option | Effect | Fails when |
|---|---|---|
| A. **Same rules.** The fifo claim skips jobs whose requirements the worker's node does not meet, applies admission under the node lock, honours the cool-down, and the worker may decline. Still ignores assignment columns. | One placement rule for both policies. Rolling back to `fifo_pull` keeps the hard constraints. | The fifo claim now scans past jobs it cannot take (bounded, below). |
| B. **`fifo_pull` never claims jobs with requirements.** | Simple. | Switching policy to `fifo_pull` (the documented rollback) stops every requirement job. |
| C. **`fifo_pull` ignores requirements.** | Today's behaviour. | Breaks a hard constraint the client asked for; the worker check becomes the only guard. |

**Recommendation: A** [Proposed]. The scan is bounded: the claim reads at most `MINICLOUD_ASSIGNMENT_BATCH_LIMIT` candidates (`FOR UPDATE SKIP LOCKED`, `created_at, id` order) and returns 204 if none fits. INV-12 stays true as stated ("ignores assignment columns"); it gains a sibling invariant (INV-12r): "`fifo_pull` applies requirements, admission and cool-down exactly as the round-robin claim does".

## 4. Requirement fields (OD-24)

### 4.1 Shape

[Proposed; the "structured, optional, additive" direction is Decided: OD-24]

```json
POST /v1/jobs
{
  "task_type": "sha256_loop",
  "payload": {"iterations": 200000},
  "requirements": {
    "memory_mb": 2048,
    "cpu_cores": 1,
    "os": "linux",
    "arch": "amd64"
  }
}
```

| Field | Type, unit | Valid | Kind | Meaning |
|---|---|---|---|---|
| `requirements` | object | absent, `null`, or an object | — | Absent or `null`: no requirement, zero demand, today's behaviour. |
| `memory_mb` | integer, MiB | 1 to 2^31 - 1 | **demand** (reserved) | Memory reserved on the node for the attempt (ADR-0022 Section 7.2). |
| `cpu_cores` | integer, whole logical cores | 1 to 2^31 - 1 | **demand** (reserved) | Cores reserved on the node; compared with `cpu_logical_cores` and the load-average estimates of ADR-0022 Section 7.7. |
| `os` | string | `^[a-z0-9_]{1,32}$` (the `node_hardware.os` rule) | **constraint** (filter) | Must equal the node's current `node_hardware.os` (`runtime.GOOS`). |
| `arch` | string | `^[a-z0-9_]{1,32}$` | **constraint** (filter) | Must equal the node's current `node_hardware.arch`. |

Rules [Proposed]:

- **Why `memory_mb` and not the owner's example `min_free_memory_mb`.** "Min free" reads as a filter ("the node must show this much free"). A filter does not add up: two jobs that each need 4 GiB both pass on a node with 6 GiB free. ADR-0022 Section 7.2 defines demand as an amount that is **reserved** and summed into `reserved(node)`. The name should say that. The owner's example was an example; the name is open value OV-4.
- **Units.** MiB, as `MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB` already is; whole cores, as `MINICLOUD_RESOURCE_CPU_MIN_IDLE_CORES` already is. No fractions: the CPU signal is a load average (ADR-0022 Section 7.7), too coarse for millicores.
- **0 is invalid.** 0, a negative number, a non-integer, a string, or a value above the cap is 400 `INVALID_REQUEST`. "No requirement" has one spelling: leave the key out. (ADR-0022 Section 10: 0 is a measured value, not "unknown".)
- **Unknown keys inside `requirements` are rejected** with 400 `INVALID_REQUEST`. A typo (`"memroy_mb"`) would otherwise silently drop a hard constraint and place the job anywhere. This is stricter than the top level, where unknown fields are tolerated (OD-27); the difference is deliberate because every key here is a hard constraint. [Owner question OV-11]
- **Disk and GPU are not offered.** GPU fields are always unknown in V2 (ADR-0022 Q4), so any GPU requirement could never be placed; disk free has no reservation model yet. Adding them later is additive.
- **Requirements are immutable** after submit. Retries use the same values.
- **Demand without configuration.** If `memory_mb` is sent and the memory settings of ADR-0022 Section 7.7 are unset (or `cpu_cores` and the CPU settings), submit returns 400 `INVALID_REQUEST` naming the dimension, instead of accepting a job that can never be placed. `os` and `arch` need no setting.
- **Job view.** `GET /v1/jobs/{id}` echoes `requirements` (absent when none), so a client can see whether a coordinator honoured them (a v1.2.0 coordinator does not echo them; Section 9.3).
- **Poll response.** The `assignment` gains an additive `requirements` object and a `resource_check` object (Section 7.6) when the job has demand.

### 4.2 Compatibility of a validated new field

[Proposed; **owner question OV-12**] Today `POST /v1/jobs` with a `requirements` key returns 201: OD-27 tolerates unknown fields and the key is ignored. After V2-3, a malformed `requirements` returns 400. Strictly, a request that is accepted today starts failing. Every new validated request field has this property, and ADR-0004's additive rule has so far been read as allowing it (for example `max_attempts` validation). The AGENTS.md text of the OD-27 exception ("no other request that is valid today may start failing") could be read to forbid it. This ADR asks the owner to confirm that a new, validated, optional field is additive under ADR-0004, and records the answer in the CHANGELOG entry of the slice that adds it.

## 5. Admission and the safety margin (OD-22)

### 5.1 The margin is the Section 7.7 headroom (tension 2)

ADR-0022 Section 7.7 (accepted design) defines, per node:

```
memory reserve(n)      = max(MIN_FREE_RESERVE_MB, ceil(memory_total(n) x RESERVE_PERCENT / 100))
cpu thresholds         = MAX_UTILIZATION_PERCENT, MIN_IDLE_CORES
```

with no defaults, and "unset means not configured, so non-zero demand is refused".

| Option | Effect | Fails when |
|---|---|---|
| A. **The Section 7.7 values are the fixed safety margin.** They are fixed per node: they change only when the hardware total or the settings change, never with telemetry. No new setting. The owner can make the margin a plain constant by setting `RESERVE_PERCENT=0`. | No redesign of accepted settings; one margin, used by the coordinator and (sent in the assignment) by the worker. | The owner meant a single absolute number for every node and finds the percentage confusing. |
| B. Replace with one setting `MINICLOUD_RESOURCE_MEMORY_SAFETY_MARGIN_MB`. | Literal "fixed margin". | Rewrites accepted settings; a 2 GiB margin is 50% of a 4 GiB node and 1.5% of a 128 GiB node. |
| C. Keep Section 7.7 and add a second margin on top for telemetry. | Separate knobs for static accounting and telemetry. | Two margins nobody has measured; double the tuning. |

**Recommendation: A** [Proposed]. "Fixed" in OD-22 is read as "not adaptive and not smoothed", which A satisfies. The owner's example values (2048 MiB, 15%, 80%, 1 core) stay examples and are the benchmark's starting point, not defaults (ADR-0022 Section 7.7 decided "no defaults"). Open value OV-3.

### 5.2 Admission rule, as built

For job `j` with demand `d` (per dimension) and constraints, and a worker `w` on node `n` [Proposed, refining ADR-0022 Section 7.3]:

```
0. j has no requirement at all            -> admit (today's rules only; legacy workers included)
1. w has a node; n has a hardware row     -> else refuse (unknown)
2. constraints: os(n) = j.os, arch(n) = j.arch (when given)
3. w.checks_resources = true when d > 0   -> else refuse (Section 7.6)
4. static, per demanded dimension:
     memory:  reserved_mem(n) + d_mem  <= memory_total(n) - reserve(n)
     cpu:     reserved_cpu(n) + d_cpu  <= logical_cores(n) - MIN_IDLE_CORES
5. telemetry, per demanded dimension; telemetry must exist and be fresh (Section 3.3):
     memory:  memory_available(n) - reserve(n) - post_sample_mem(n) >= d_mem
     cpu:     100 x load_1m(n) / logical_cores(n) <= MAX_UTILIZATION_PERCENT
              and  logical_cores(n) - load_1m(n) - post_sample_cpu(n) - d_cpu >= MIN_IDLE_CORES
6. no cool-down for (j, w) is live (Section 7.2)
```

- `reserved(n)` is ADR-0022 Section 7.2 unchanged: demand snapshots of `PENDING`/`RUNNING` attempts with `attempts.node_id = n`, plus demand of jobs with a live reservation (`assigned_worker_id` set and `assignment_expires_at > now`) and `assigned_node_id = n`. [Decided: ADR-0022 (accepted design)]
- Rules 4 and 5 can only refuse. A measured value never raises capacity. [Decided: OD-09, ADR-0022 Q3 and Q5]
- An unset setting for a demanded dimension refuses (submit already rejects it, Section 4.1; this is the defence). [Decided: ADR-0022 Section 7.7]
- All comparisons are in integers: bytes converted to MiB by floor for `memory_available`, by ceiling for the reserve; load is `cpu_load_1m_milli`, so the CPU terms are computed in milli-cores. Rounding always favours refusal. [Proposed]

### 5.3 Not counting a running job twice (D-1 question 6)

`memory_available` (Linux `MemAvailable`, lowered by the cgroup headroom) already reflects memory that running attempts use. `reserved(n)` also counts those attempts. Subtracting all of `reserved(n)` from the sample would count them twice and refuse placements that fit. Subtracting nothing would miss attempts that were claimed after the sample was taken and have not allocated memory yet. [Decided: the question, ADR-0022 Section 16 D-1 (6); the answer is Proposed]

| Option | Effect | Fails when |
|---|---|---|
| A. **Subtract post-sample demand only.** `post_sample(n)` = demand of `PENDING`/`RUNNING` attempts on `n` with `started_at > node_telemetry.sampled_at`, plus demand of live reservations on `n`. Both times are on the database clock (`sampled_at = received_at - sample_age_ms`, ADR-0022 Section 3.3). | Each attempt is counted once: either the sample saw it or the subtraction does. | An attempt started before the sample but still ramping up its memory is counted by neither. The margin covers that ramp; the worker check is the second line. |
| B. Subtract all of `reserved(n)`. | Never under-counts. | Double-counts every running attempt; on a busy node, placements that fit are refused. |
| C. Subtract nothing (rule 5 only checks `available - reserve >= d`). | Simplest. | A burst of claims in one telemetry interval all see the same free memory; rule 4 is then the only bound. |

**Recommendation: A** [Proposed]. The worker check (Section 7.6) uses its own live sample and subtracts **nothing**: its sample already contains every attempt it runs, and attempts of other workers on the same node that started after the coordinator's check are rare inside one claim round trip and covered by the margin.

### 5.4 Where admission runs, and the lock order

[Proposed, following ADR-0022 Section 7.4 (accepted design)]

| Path | When | Locks |
|---|---|---|
| Assignment pass, per decision | Eligibility query computes rules 0 to 6 for every candidate worker (one CTE summing `reserved` and `post_sample` per node). The cursor picks. Then `nodes` `FOR NO KEY UPDATE` (with the pass's `lock_timeout`), then `workers` `FOR UPDATE`, re-read `workers.node_id`, re-run rules 1 to 6; on failure the worker joins the pass's existing `skipped` set and the next one is chosen. Sets `jobs.assigned_node_id = n` with `assigned_worker_id`. | `jobs -> nodes -> workers` |
| Own-arm claim | The reservation was admitted; demand moves from the job sum to the attempt sum in one transaction. If `jobs.assigned_node_id` differs from the worker's current node, the reservation is not honoured (cleared as a lapse, not counted). No new admission (the reservation already holds the capacity). | unchanged order, plus `nodes` before `workers` |
| Fallback-arm claim | Rules 0 to 6 under the node lock. | `jobs -> nodes -> workers -> attempts` |
| `fifo_pull` claim | Rules 0 to 6 under the node lock, per candidate, at most `B` candidates. | `jobs -> nodes -> workers -> attempts` |
| Decline, commit, sweep, cancel, renew | Release only (derived); never lock `nodes`. | unchanged |
| In memory | Same rules under `r.mu` (the repository mutex); conformance suite runs both backends. | — |

A zero-demand job without constraints never locks `nodes`, so today's paths keep today's cost.

## 6. Placement choice

Depends on the owner's answer to tension 4 (Section 3.4). Under the recommended option A, the choice is the ADR-0017 cursor rule over the per-job eligible set `E(t, j)` = workers that pass ADR-0017 Section 2.2, ADR-0020 `A + R < S` and `R < M`, and rules 0 to 6 of Section 5.2. Nothing else changes. [Proposed]

## 7. Worker decline (D-1)

The six questions of ADR-0022 Section 16 item D-1, answered inside the owner's package (A4).

### 7.1 Q1: state and endpoint

| Choice | Options | Recommendation |
|---|---|---|
| Attempt state | (a) new attempt state `DECLINED`; (b) reuse `CANCELLED` with a reason; (c) delete the attempt row | **(a) `DECLINED`** [Proposed; name is OV-5]. (b) makes a `CANCELLED` attempt on a job nobody cancelled. (c) breaks invariant 1 (each execution keeps its attempt ID and number) and erases the audit. `DECLINED` is terminal for the attempt and not active: `idx_attempts_active_per_job`, `worker_capacity` and `reserved(n)` all ignore it. |
| Job transition | (a) new edge `RUNNING -> QUEUED`; (b) existing edge `RUNNING -> RETRYING` with `not_before = now` | **(a)** [Proposed]. The owner said "requeued". `RETRYING` means "an attempt failed" and writes `JOB_RETRYING`; clients would read a decline as a failure. (a) adds one edge to `allowedTransitions` in `internal/domain/transition.go` and to the matrix in `docs/state-machine.md`; `chk_jobs_state` already allows `QUEUED`. `not_before` is cleared, assignment columns are already NULL (cleared at claim). |
| Job in `CANCEL_REQUESTED` | — | Decline moves it `CANCEL_REQUESTED -> CANCELLED` (existing edge), attempt `DECLINED`, event `JOB_CANCELLED` `{resolved_by: "worker_declined"}`. Cancel wins (ADR-0017 INV-8). |
| Endpoint | (a) new `POST /v1/jobs/{id}/attempts/{attempt_id}/decline`; (b) a new field on `/result` | **(a)** [Proposed]. With (b), a new worker that sends a decline to a coordinator that does not know the field would have it read as an ordinary result (`exit_code` 0 is the default): a silent success for a job that never ran. A new endpoint fails loudly (404) on an old coordinator. |

**Endpoint contract** [Proposed]:

```
POST /v1/jobs/{id}/attempts/{attempt_id}/decline
{ "lease_token": "...", "worker_id": "...", "reason": "memory" | "cpu" | "probe_unknown" }
```

- Authorisation exactly as `/result`: the attempt must be the job's current attempt, `RUNNING`, owned by `worker_id` (else 403 `WORKER_MISMATCH`), with a matching lease token (ADR-0014 accept-until-swept: allowed while `RUNNING` even past `lease_expires_at`).
- Rejections follow the existing 409 evaluation order of `docs/protocol.md` section 6.3, unchanged: `JOB_ALREADY_TERMINAL`, then `LEASE_EXPIRED`, then `STALE_ATTEMPT_REJECTED`. A decline writes no diagnostic event when rejected.
- 200 returns the job view. A repeated decline (lost response) finds the attempt `DECLINED`, not `RUNNING`, and gets 409 `STALE_ATTEMPT_REJECTED`, which the worker already treats as final: it frees the slot and reports nothing, which is the right outcome after a decline. No special replay rule is needed.
- 400 `INVALID_REQUEST` for an unknown `reason` or a malformed body; the body limit, strict JSON (OD-27) and identifier checks of the other attempt routes apply.

### 7.2 Q2: retry budget, cool-down and the refusal cap

- **No retry used.** `attempt_no` still increases (invariant 1: a declined attempt is a distinct attempt). The budget becomes **used attempts** = `attempt_no` minus the number of `DECLINED` attempts of the job. The four budget sites (Section 1.2) compare used attempts with `max_attempts`. `ResolveFailure` keeps its signature; its callers pass the used count. [Proposed; "no retry used" is Decided: A4]
- **Cool-down.** A worker `w` is not eligible for job `j` while a `DECLINED` attempt of `j` by `w` has `finished_at > now - MINICLOUD_PLACEMENT_DECLINE_COOLDOWN`. Derived from attempt rows, so no new table and no counter that can drift (the ADR-0022 Section 7.2 principle). Enforced by every path in Section 5.4 (rule 6). [Proposed; "skipped for that job during a cool-down" is Decided: A4]
- **Worker or node.** The package says the **worker** is skipped [Decided: A4]. Resources belong to the node (ADR-0022 Section 7.1), so a second worker on the same node will usually decline the same job for the same reason. This ADR keeps the decided worker scope and asks whether to widen it to the node (OV-8, recommended: node, because the decline reasons `memory` and `cpu` are node facts).
- **Refusal cap.** When the decline makes the job's `DECLINED` count reach `MINICLOUD_PLACEMENT_MAX_DECLINES`, the job goes `RUNNING -> FAILED` (existing edge) instead of `QUEUED`, with event `JOB_FAILED` `{reason: "declined_cap", declines: N, last_reason: "..."}` and the same result writes as the sweeper's exhausted path. Options weighed: a new terminal job state `UNPLACEABLE` (rejected: new `chk_jobs_state` value, new FSM state, clients that list states break, and a v1.2.0 coordinator would read an unknown state after rollback). [Proposed; "a per-job refusal cap ends an unplaceable job with a clear reason" is Decided: A4]
- **Starvation by a worker that declines everything.** The cool-down stops it from taking the same job again at once; other workers get the job; the cap bounds the total. A worker that declines every job costs each demand job at most one decline per cool-down. Zero-demand jobs cannot be declined (Section 7.6), so such a worker cannot touch them.

### 7.3 Q3: releasing node demand, and the event

- The decline transaction sets the attempt `DECLINED` with `finished_at = now`. `reserved(n)` sums only `PENDING`/`RUNNING` attempts, so the demand is released in that same transaction. No release step exists that could be skipped. [Proposed; derivation Decided: ADR-0022 Section 7.5 (accepted design)]
- The requeued job has no reservation (`assigned_worker_id` NULL), so it holds no job demand until the pass reserves it again, on admission.
- Lock order: `jobs -> workers -> attempts -> job_events` (the commit order; `nodes` is not locked on release).
- Event: one new type `JOB_DECLINED` in `internal/domain/events.go`, details `{attempt_id, attempt_no, worker_id, node_id, reason, declines, cooldown_until, from_state, to_state}` (all bounded values). At the cap, `JOB_DECLINED` then `JOB_FAILED`. [Proposed; name is OV-5]

### 7.4 Q4: slots (ADR-0019) and lapses and fallback (ADR-0020)

- **Slot.** The worker declines inside `ExecuteAndReport`, before executing, so `runAttempt`'s single deferred release frees the slot when the decline call returns. No new release site (ADR-0019 Section 2.3). In the database, `A(w)` drops by one in the decline transaction (`DECLINED` is not active). [Proposed]
- **Not a lapse.** A decline does not change `assignment_lapses` and does not count toward `MINICLOUD_ASSIGNMENT_MAX_LAPSES`. A lapse means "the worker did not come"; a decline means "the worker came and the machine could not take it". Mixing them would send a job to the fallback arms (any worker) after declines, which is the wrong direction. [Proposed]
- **Fallback arms.** Unchanged triggers. Both fallback arms apply rule 6 (cool-down) and admission, so a declining worker cannot take the job back through fallback during its cool-down.
- **Re-offer at once.** Prevented by rule 6 in the pass (the worker is not in `E(t, j)`) and in all claim arms.

### 7.5 Q6: double counting

Answered in Section 5.3 (the coordinator subtracts only post-sample demand; the worker subtracts nothing).

### 7.6 Q5: what the worker checks, with which inputs and settings

[Proposed; "the worker makes the final decision" is Decided: A5]

- **Only jobs with demand are checked.** A job with no `memory_mb` and no `cpu_cores` is never declined. `os` and `arch` are not re-checked: the coordinator compared them with the hardware row this worker's own binary reported.
- **Input.** One fresh call to the platform probe's `Telemetry` (`internal/platform/probe.go` interface `Probe`), the same source as the telemetry reports (`MemAvailable` lowered by cgroup headroom; `/proc/loadavg`). Not the last report: the point is a live value.
- **Settings.** The coordinator sends the values it used, in the assignment: `resource_check: {memory_reserve_mb, cpu_max_utilization_percent, cpu_min_idle_cores}` (the node's computed reserve, not the formula). The worker has no resource settings of its own, so the two sides cannot disagree by configuration. (Options weighed: worker-side settings, which can drift from the coordinator's; zero margin at the worker, which declines too late.)
- **Test.** memory: `live_available_mb - memory_reserve_mb >= memory_mb`; cpu: `100 x load_1m / logical_cores <= max_utilization` and `logical_cores - load_1m - cpu_cores >= min_idle_cores`. No `reserved` term (Section 5.3).
- **Unknown.** A probe error or a nil field for a demanded dimension declines with reason `probe_unknown` (unknown never passes a hard constraint). Because the coordinator fails closed on stale telemetry (Section 3.3), this happens only on a transient probe error.
- **Old coordinator.** A coordinator that does not know requirements never sends them, so the worker never declines against it. If a decline gets 404 or 405 (coordinator rolled back while the attempt was in flight), the worker reports a `TRANSIENT` failure on `/result` with error "declined: coordinator has no decline endpoint" rather than running a job the machine cannot hold. This uses one retry, which is the cost of the rollback.
- **Old workers.** A v1.2.0 worker does not know `requirements` and cannot decline. Placing demand on it would skip the decided worker check silently. So a worker is eligible for demand jobs only if it declares `"checks_resources": true` at registration (new optional boolean, same pattern as `executes_concurrently`, ADR-0020 Section 2.6; absent means false). Zero-demand jobs ignore it. [Proposed; OV-9]

## 8. `fifo_pull`

Covered by Section 3.6 (option A) and Section 5.4. Restated as the invariant INV-12r: under `fifo_pull`, a claim takes the oldest dispatchable job (order `created_at, id`, at most `B` candidates read) that the worker supports **and** whose rules 0 to 6 hold for the worker; it ignores assignment columns (INV-12, unchanged). [Proposed]

## 9. Migration `000009` and rollback

[Proposed; forward-only is Decided: ADR-0010. File (planned): internal/storage/postgres/migrations/000009_resource_placement.sql]

### 9.1 Statements, in order

1. `ALTER TABLE jobs ADD COLUMN req_memory_mb INTEGER, ADD COLUMN req_cpu_cores INTEGER, ADD COLUMN req_os VARCHAR(32), ADD COLUMN req_arch VARCHAR(32), ADD COLUMN assigned_node_id TEXT;` All nullable, no default, no table rewrite.
2. `chk_jobs_requirements`: `req_memory_mb IS NULL OR req_memory_mb > 0`, the same for `req_cpu_cores`, and `req_os`/`req_arch` NULL or `~ '^[a-z0-9_]{1,32}$'`. Added `NOT VALID`, then `VALIDATE` (every existing row is NULL).
3. `fk_jobs_assigned_node` `REFERENCES nodes(id) ON DELETE RESTRICT NOT VALID`, then `VALIDATE`.
4. `ALTER TABLE attempts ADD COLUMN node_id TEXT, ADD COLUMN demand_memory_mb INTEGER, ADD COLUMN demand_cpu_cores INTEGER;` plus `chk_attempts_demand` (NULL or > 0) and `fk_attempts_node` (`RESTRICT`), each `NOT VALID` then `VALIDATE`.
5. Replace `chk_attempts_state`: drop it and add it again with `'DECLINED'` added to the list, `NOT VALID`, then `VALIDATE`.
6. `ALTER TABLE workers ADD COLUMN checks_resources BOOLEAN NOT NULL DEFAULT false;` (a constant default: no rewrite on PostgreSQL 16).
7. Indexes:
   - `idx_attempts_node_active ON attempts (node_id) WHERE node_id IS NOT NULL AND state IN ('PENDING','RUNNING')` — the `reserved` sum.
   - `idx_jobs_assigned_node ON jobs (assigned_node_id) WHERE assigned_node_id IS NOT NULL` — the reservation half of `reserved`.
   - `idx_attempts_declined ON attempts (job_id, worker_id, finished_at) WHERE state = 'DECLINED'` — cool-down and decline count.
   Plain `CREATE INDEX` inside the migration transaction, as earlier migrations do; the tables are small in this deployment.

**Deliberately absent** [Proposed]:
- **No CHECK tying `assigned_node_id` to `assigned_worker_id`** (for example "node set only when worker set"). A v1.2.0 coordinator clears `assigned_worker_id` but does not know `assigned_node_id`; such a CHECK would make every v1.2.0 claim, cancel and revoke fail after a rollback. `reserved(n)` instead requires a live `assigned_worker_id`, so a stale `assigned_node_id` counts nothing.
- **No index on `node_telemetry.expires_at`.** Admission reads telemetry for one node by its primary key (`node_id`), and the eligibility CTE joins it by primary key. No query scans telemetry by expiry. Add it only if a measured query needs it.
- **No `jobs.decline_count` column and no `job_declines` table.** Both the count and the cool-down are derived from `DECLINED` attempt rows.

### 9.2 Does a v1.2.0 coordinator start on schema 9?

**Yes.** At tag `v1.2.0`, `cmd/coordinator/main.go` exits only when the current schema version is **below** the newest embedded migration (8); 9 is not below 8. The v1.2.0 migrator only verifies checksums of the migrations it embeds (1 to 8), which are unchanged. [Decided: code at `v1.2.0`, confirmed by code reading; runtime start on schema 9 is designed, not executed — slice V2-3b runs it (planned test `TestMigration000009_V120CoordinatorStarts`)]

### 9.3 What a v1.2.0 coordinator does on schema 9 (rollback is not fully inert)

| Effect | Why | Severity |
|---|---|---|
| Jobs with requirements are placed **without** requirements, on any worker, and never declined. | v1.2.0 does not read the columns or know the field. | The operator must know: a rollback drops hard constraints. Policy-level fallback (`fifo_pull`) does not help, because v1.2.0's `fifo_pull` also ignores them. |
| New submits with `requirements` are accepted and the key ignored (OD-27 unknown-field rule). The job view shows no `requirements`. | As above. | Visible to a client that checks the echo (Section 4.1). |
| Jobs with `DECLINED` attempts get fewer retries: v1.2.0 counts `attempt_no` against `max_attempts`. | Budget rule of Section 7.2 is new. | Bounded by the refusal cap; a job may fail one or more attempts early. |
| `DECLINED` attempts show in `GET /v1/jobs/{id}/attempts` as state `DECLINED`. | v1.2.0 reads the attempt state as a plain string (`domain.AttemptState(stateStr)` in `internal/storage/postgres/repository.go`, no validation on read). | Cosmetic. |
| Inserts by v1.2.0 into `jobs`, `attempts`, `workers` succeed. | Every new column is nullable or has a default; the new CHECKs accept NULL; `chk_attempts_state` is a superset. | None. |
| A stale `assigned_node_id` may remain on jobs v1.2.0 touched. | v1.2.0 never clears it. | None while v1.2.0 runs (nothing reads it). On roll-forward, `reserved` ignores it without a live `assigned_worker_id`, and the next reservation overwrites it. |

Operator step before rolling forward again: none required. Rollback of the in-memory backend loses everything, as for every earlier version.

## 10. Protocol changes (all additive to `/v1`)

[Proposed]

| Where | Change |
|---|---|
| `POST /v1/jobs` | Optional `requirements` (Section 4). |
| `GET /v1/jobs/{id}` | Echoes `requirements`; the attempt list shows `DECLINED` attempts. |
| `POST /v1/workers/register` | Optional `checks_resources` boolean; `GET /v1/workers` shows it. |
| `POST /v1/workers/{id}/poll` (200) | `assignment.requirements` and `assignment.resource_check` when the job has demand. |
| `POST /v1/jobs/{id}/attempts/{attempt_id}/decline` | New endpoint (Section 7.1). |
| Settings (coordinator) | `MINICLOUD_RESOURCE_*` of ADR-0022 Section 7.7 (now parsed); `MINICLOUD_PLACEMENT_DECLINE_COOLDOWN` (duration); `MINICLOUD_PLACEMENT_MAX_DECLINES` (integer). Startup error naming the key on an invalid value. |
| Field limits | New rows in `docs/security/field-limits.md` for every field above. |

## 11. The flip-flop benchmark (OD-22), designed only

[Proposed; "a V2-3 benchmark measures flip-flopping, and smoothing is added only if needed" is Decided: OD-22]

**Scenario `s6` in `cmd/mcbench`** (planned). One coordinator from `-bin-dir`, real PostgreSQL, loopback only (the node routes are local-only).

- **Simulated nodes and workers.** Real worker binaries on one machine all see the same `MemAvailable`, so they cannot show differing or oscillating nodes. `s6` therefore drives the protocol itself: it registers `N` nodes (`POST /v1/nodes/register`, fixed hardware: memory total, cores), registers one worker per node with `node_id` and `checks_resources: true`, posts **scripted telemetry** for each node at the coordinator-assigned interval, and runs a poll/decline/commit loop per worker that applies the Section 7.6 test to a **scripted live value**. The coordinator code under test is the real one.
- **Telemetry scripts.** (1) *Quiet:* free memory constant, well above the threshold. (2) *Noise below margin:* free memory with random noise of amplitude below `reserve`. (3) *Noise at the edge:* free memory oscillating around `reserve + d`. (4) *Step:* free memory drops below the threshold for one interval, then recovers. The worker's scripted live value follows the same script plus a fixed lag (one interval), to model the coordinator seeing an older sample than the worker.
- **Workload.** Jobs with `memory_mb` set so that each node fits a known number at once; a share of zero-demand jobs as control; submitted at a fixed rate.
- **What it measures** (per run, written to the JSON report with the environment block of ADR-0021):
  - *Verdict flips:* for a fixed reference demand, how often each node's admission verdict (rules 4 and 5) changes per minute.
  - *Placement switches:* for consecutive placements of the same demand class, how often the chosen node changes because a node entered or left the eligible set (not because of rotation).
  - *Decline rate:* declines per claim, by reason; refusal-cap failures; cool-down hits.
  - *Time to placement:* submit to `RUNNING`, p50/p95/p99, demand jobs and control jobs separately.
  - *Balance:* spread of `reserved / effective capacity` across nodes over time.
- **Pass/fail signals** (thresholds are owner values, OV-13; placeholders, not measured): smoothing is **not** needed if, in scripts 1 and 2, verdict flips are 0 and placement switches are only rotation; and in script 3, the decline rate stays below 5% of claims and no job that fits some node reaches the refusal cap. Smoothing **is** a candidate if script 2 shows any flip (the margin is too small for the noise) or script 3 shows declines above the threshold. A failed signal goes to the owner with the numbers; it does not change the design by itself.
- A second, real-worker run (real worker binaries, `sha256_loop` load, node reporting on) is the sanity check that the simulated loop matches real behaviour on one machine.

## 12. Threats

All endpoints stay unauthenticated until V3-2 (SEC-004, SEC-070). [Decided]

| # | Threat | Bound | Label |
|---|---|---|---|
| T-D1 | A rogue or buggy worker declines every demand job. | Cool-down per (job, worker); refusal cap per job; zero-demand jobs cannot be declined. A rogue worker can already fail jobs through `/result` (SEC-004 class). | [Proposed] |
| T-D2 | A caller declines another worker's attempt. | Same checks as `/result`: current attempt, owner `worker_id`, lease token. Abuse test (planned) `TestAbuse_Decline_WrongTokenOrWorker`. | [Proposed] |
| T-D3 | Fake telemetry (SEC-070, T1 of ADR-0022) hides load or fakes free memory. | Telemetry only refuses (rule 5 never admits past rule 4); a fake high value cannot exceed the hardware-based bound. A fake hardware total can (ADR-0022 T1, not solved before V3-2). | [Decided: ADR-0022 T1; bound Proposed] |
| T-D4 | Hostile `requirements` (huge numbers, wrong types, unknown keys, control characters in `os`). | Validation of Section 4.1; field-limit rows; abuse tests (planned) `TestAbuse_SubmitRequirements_Hostile`. | [Proposed] |
| T-D5 | Decline flood (many decline calls). | Each call needs a live attempt and its token; a repeat on a `DECLINED` attempt is rejected (409) and writes nothing. | [Proposed] |

## 13. Proposed amendments to accepted ADRs (not applied here)

Each is applied by the slice named, as an amendment section at the end of that ADR; earlier text is not rewritten. [Proposed]

| ID | ADR | Amendment | Slice |
|---|---|---|---|
| AM-1 | 0017 Section 2.2 | Eligibility gains rules 0 to 6 of Section 5.2 (per job). Under tension-4 option A, S1 and INV-4b are unchanged. | V2-3c |
| AM-1b / AM-1c | 0017 Section 2.6, INV-4b | Only if the owner picks tension-4 option B (top band) or C (zero-demand scope). | V2-3c |
| AM-2 | 0017 Section 2.5, INV-15 | Skip a job with no eligible worker (Section 3.5). | V2-3c |
| AM-3 | 0022 Section 7.3 | Stale telemetry fails closed for demand; rule 3 subtracts post-sample demand (Section 5.3). | V2-3c |
| AM-4 | 0022 Section 7.7 and Section 16 D-1 | The margin is the Section 7.7 reserve (Section 5.1); D-1 answered by Section 7 of this ADR. | V2-3a |
| AM-5 | 0015 Section 2 | Budget counts used attempts (`attempt_no` minus `DECLINED`); `DECLINED` is not a failure class. | V2-3d |
| AM-6 | 0020 Sections 2.3, 2.4 | A decline is not a lapse; fallback arms apply cool-down and admission. | V2-3c |
| AM-7 | 0017 INV-12 | Sibling invariant INV-12r for `fifo_pull` (Section 8). | V2-3c |
| AM-8 | 0014 Section 5 | The decline endpoint follows the accept-until-swept rule. | V2-3d |
| Docs | `docs/state-machine.md`, `docs/protocol.md`, `docs/schema.md`, `docs/security/field-limits.md` | `RUNNING -> QUEUED`, `DECLINED`, `JOB_DECLINED`; protocol and schema rows. | the slice that ships each change |

## 14. Implementation slices

Each slice needs an owner-approved task entry before code. Builder by AGENTS.md section 7 (Claude Code: migration, repository, locking, state machine). Every slice runs the full gates of AGENTS.md section 6, reports PASS/SKIP/FAIL counts, and gives a mutation proof for each new guard. Conformance tests run against both repositories. All tests named below are planned tests. [Proposed]

| Order | Slice | Scope | Test strategy |
|---|---|---|---|
| 1 | **V2-3a** domain and config | Requirement type and its validation; `DECLINED` attempt state; `JOB_DECLINED`; FSM edge `RUNNING -> QUEUED`; used-attempts budget function; pure admission functions (rules 4 and 5, post-sample term, integer rounding); parse `MINICLOUD_RESOURCE_*`, cool-down and cap settings. No storage, no API. | Table tests for every rule edge (exact fit admits, one MiB over refuses); property test "no telemetry value admits what rule 4 refuses" (1,000 iterations); config edge tests (`TestConfig_ResourceHeadroom_Validation`, planned, from ADR-0022 Section 14.4); mutants R11 to R13 of ADR-0022 Section 14.5. |
| 2 | **V2-3b** migration and storage of requirements | Migration `000009`; both repositories store requirements, `checks_resources`, snapshot `attempts.node_id` and demand at claim, `jobs.assigned_node_id` at reservation; `reserved(n)` derivation. No admission yet: placement unchanged. | Migration tests (fresh schema, last-migration pin, existing rows read NULL, CHECKs reject bad rows, `DECLINED` accepted); a v1.2.0 coordinator starts on schema 9 (planned `TestMigration000009_V120CoordinatorStarts`, run against the `v1.2.0` binary); conformance for snapshot and `reserved` (ADR-0022 Section 14.4 rows "Completion", "Failure", "Cancellation", "Lease expiry", "Claim moves demand", "Re-registration"). |
| 3 | **V2-3c** admission in every placement path | Rules 0 to 6 in the pass, own and fallback claims, `fifo_pull`; node lock order; cool-down predicate (reads `DECLINED` rows, none exist yet outside tests); amendments AM-1, AM-2, AM-3, AM-6, AM-7. | ADR-0022 Section 14.4 atomicity, lock-order and deadlock tests (`-race -count=50`); INV-4b property test unchanged and passing (option A); INV-15 property test with unsatisfiable jobs; INV-12r conformance; stale-telemetry fail-closed; legacy worker zero-demand unchanged; mutants R1 to R10. |
| 4 | **V2-3d** decline path and API | Decline endpoint and repository method (both backends); budget at the four sites; cap; `JOB_DECLINED`; submit and job-view `requirements`; register `checks_resources`; poll `requirements` and `resource_check`; worker check and decline call; docs (protocol, schema, state machine, field limits, CHANGELOG with the OV-12 answer); amendments AM-5, AM-8. | Conformance: decline frees demand and slot in one transaction, no retry used, cool-down blocks the same worker in pass and every claim arm, cap fails the job with the reason, `CANCEL_REQUESTED` decline cancels, repeat decline gets 409 and writes nothing; worker tests with a fake probe (decline below margin, run at exact fit, `probe_unknown`, 404 fallback); abuse tests for the new endpoint and the submit fields; mutation proofs for each guard. |
| 5 | **V2-3e** flip-flop benchmark | `mcbench s6` (Section 11); run it; report real numbers to the owner, who decides on smoothing (OD-22). | Unit tests for the scripts and the flip counter; the run itself is evidence, with the environment block. |

## 15. Open values for the owner

All recommendations are [Proposed]. "Placeholder, not measured" means the number has no measurement behind it.

| ID | Value | Recommendation | Reasoning |
|---|---|---|---|
| OV-1 | Cool-down length (`MINICLOUD_PLACEMENT_DECLINE_COOLDOWN`) | **60 s** (placeholder, not measured); valid 10 s to 1 h. | Longer than the telemetry expiry at the default interval (3 x 10 s = 30 s), so the coordinator has seen at least one new sample before it offers the job to the same worker again. Shorter would re-offer on the same data. |
| OV-2 | Refusal cap (`MINICLOUD_PLACEMENT_MAX_DECLINES`) | **5** (placeholder, not measured); valid 1 to 20 (the `max_attempts` range). | With a 60 s cool-down and several workers, 5 declines span minutes of changing load; with one worker, about 5 minutes. Same order as `MAX_LAPSES` = 3, slightly higher because a decline reflects real, changing pressure. |
| OV-3 | Safety margin | The ADR-0022 Section 7.7 settings are the margin (Section 5.1). No defaults; start the benchmark from the owner's example values (2048 MiB, 15%, 80%, 1 core). | Keeps one accepted set of settings; "fixed" read as "not smoothed". |
| OV-4 | Field names and units | Object `requirements` with `memory_mb` (MiB), `cpu_cores` (whole cores), `os`, `arch`. | Section 4.1: `min_free_memory_mb` reads as a filter that does not add up; demand is reserved. Units match the Section 7.7 settings. |
| OV-5 | State and event names | Attempt state `DECLINED`; job returns to `QUEUED`; event `JOB_DECLINED`; cap ends in `FAILED` with reason `declined_cap`. | Section 7.1 and 7.2: no new job state; one new attempt state and one event. |
| OV-6 | **Tension 4: scoring against fairness** | **Option A: capacity as a filter, then round-robin** for the first version; option B (banded) if the owner keeps OD-21 as written. | Section 3.4. OD-21 was answered before this conflict was visible; the owner must confirm or replace it. |
| OV-7 | Stale telemetry | Fail closed for demand (tension 3, option A). | Section 3.3. |
| OV-8 | Cool-down scope | Widen from the worker (decided) to the **node**. | Resources are node-owned; a second worker on the same node will decline for the same reason. Needs the owner because it changes the decided package. |
| OV-9 | `checks_resources` register field | Add it; demand jobs only go to workers that declare it. | Without it, a v1.2.0 worker with a node takes demand jobs and skips the decided worker check (A5). |
| OV-10 | FIFO within a type (tension 5) | Skip unplaceable heads (option B); large-job starvation is a known limit, measured by `s6`. | Section 3.5. |
| OV-11 | Unknown keys inside `requirements` | Reject with 400. | A typo must not silently drop a hard constraint. |
| OV-12 | Validated new field and the `/v1` rule | Confirm that a new optional validated field is additive under ADR-0004. | Section 4.2: today such a body is accepted with the key ignored. |
| OV-13 | Benchmark pass/fail thresholds | Flips 0 in scripts 1 and 2; decline rate < 5% and no cap failure for fitting jobs in script 3. | Section 11; placeholders, not measured. |
| OV-14 | Jobs no node can ever hold | No automatic failure in V2-3; they wait in `QUEUED` until cancelled or a node that fits registers. | Nodes join later; the refusal cap covers worker declines only. Submit-time rejection is possible only against current nodes, which change. |
| OV-15 | `cpu_cores` in the first version | Keep it. | Without it the accepted CPU settings of Section 7.7 have nothing to apply to. Dropping it is the smaller first version if the owner prefers. |

## 16. Consequences

- Jobs submitted without `requirements` (every job with the current API) keep today's placement, cost and fairness exactly; they never lock `nodes`, are never declined and are eligible on legacy workers. [Proposed]
- Placement of demand jobs follows one rule in both policies and both backends. Demand is derived from rows, so release has no separate step. [Proposed]
- **Known limits.** Large jobs can be overtaken indefinitely by smaller ones of the same type (tension 5, option B). If the first `B` candidates of a type are all unplaceable, newer placeable jobs of that type wait for them to leave the batch. A node whose telemetry stops takes no demand jobs until 3 intervals after reports resume. A job that no node can hold waits until cancelled. A rollback to v1.2.0 drops requirements silently. Before V3-2, node data is only as trustworthy as any local caller (SEC-070). [Proposed; SEC-070 Decided]
- Speed-based scoring and smoothing stay out until measured (OD-21, OD-22). [Decided]
