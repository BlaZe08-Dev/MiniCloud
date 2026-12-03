Task: V2-3-ADR
Branch: agent/claude/V2-3-ADR
Work tip (last commit before this report): 050b0e9
Date: 2026-12-03

# Handoff V2-3-ADR

Branch / last commit: `agent/claude/V2-3-ADR`, work tip `050b0e9`. Base: origin/main `2d3f2fd` (GATE-2 and
V2-3-INPUTS merged), as instructed.

## What changed

Design only. No code, no migration, no other docs. `git diff --stat origin/main` (executed):

```
 docs/adr/0023-resource-aware-placement.md | 558 ++++++++++++++++++++++++++++++
 docs/post-v1/NODE_CAPABILITIES.md         |   4 +
 2 files changed, 562 insertions(+)
```

- `docs/adr/0023-resource-aware-placement.md` (new, Status: Proposed). Commits `ecc354e` (draft) and
  `050b0e9` (revision after the EGM review). Every statement is labelled Decided (with its source) or
  Proposed; owner choices are labelled "Owner question OV-n".
- `docs/post-v1/NODE_CAPABILITIES.md`: two pointer blockquotes only (speed and EMA smoothing superseded
  by OD-21/OD-22; tension 4 open in ADR-0023 Section 3.4; freshness rule in Section 3.3). The old text is
  kept as history.
- Amendments to ADR-0014, 0015, 0017, 0020 and 0022 are proposed in ADR-0023 Section 14 (AM-1 to AM-10),
  each with the slice that applies it. None is applied.

## Coverage map (tensions and ADR-0022 Section 16 D-1 questions)

| Item | ADR-0023 section | Outcome |
|---|---|---|
| Tension 1: speed/EMA in `NODE_CAPABILITIES.md` vs OD-21/OD-22 | 3.1 | Pointers, history kept (done in this task) |
| Tension 2: Section 7.7 headroom vs OD-22 "fixed margin" | 3.2, 5.1 | The 7.7 reserve is the margin; reading of "fixed" vs Q5 goes to the owner (OV-3) |
| Tension 3: stale telemetry | 3.3 | Fail closed for jobs with demand (OV-7) |
| Tension 4: capacity scoring vs S1/INV-4b | 3.4 | **Owner question OV-6.** Options A-D; recommended A (filter, then round-robin) |
| Tension 5: strict FIFO (INV-15) vs unplaceable heads | 3.5 | B': static-fit filter in the candidate read, then skip (OV-10); C' node hold deferred |
| Tension 6: `fifo_pull` | 3.6, 8 | Same rules with a bounded scan; INV-12r; fallback arms too (AM-10) |
| D-1 Q1: state and endpoint | 7.1 | Attempt `DECLINED`, job `RUNNING -> QUEUED`, new `.../decline` endpoint |
| D-1 Q2: retry budget, cool-down, cap | 7.2 | Used attempts = `attempt_no` - declines (budget and backoff); cool-down and cap derived from `DECLINED` rows |
| D-1 Q3: release and event | 7.3 | Derived release in the decline transaction; event `JOB_DECLINED` |
| D-1 Q4: slots, lapses, fallback | 7.4 | Existing single slot release; not a lapse; fallback applies cool-down |
| D-1 Q5: worker inputs and settings | 7.5 | Live probe; coordinator sends the settings it used; `checks_resources` |
| D-1 Q6: double counting | 5.3 (7.6 points there) | Subtract demand claimed within one telemetry interval, plus live reservations |
| OD-24 fields | 4 | `requirements {memory_mb, os, arch}`; `cpu_cores` only if CPU kept (OV-15) |
| OD-22 margin and benchmark | 5.1, 11 | `MINICLOUD_RESOURCE_*` reserve; `mcbench s6` designed, not built |
| Migration `000009` and rollback | 9 | Forward-only; v1.2.0 starts on schema 9 (code reading); rollback effects table |
| Slices and tests | 15, 15.1, 15.2 | V2-3a, b, c, d1, d2, e; planned tests and mutants per slice |
| Open values | 16 | OV-1 to OV-15 |

## Open questions for the owner (ADR-0023 Section 16)

| ID | Question | Recommendation |
|---|---|---|
| OV-6 | Tension 4: how to reconcile OD-21 capacity scoring with S1 fairness | A: capacity as a filter, then round-robin (D, weighted rotation, if OD-21 must be carried out now) |
| OV-3 | OD-22 "fixed safety margin" vs Q5 "no fixed reserve" | The Section 7.7 reserve, read as "not adaptive" (fixed) and "scaled to the machine" (dynamic) |
| OV-8 | Cool-down per worker (as A4 says) or per node | Node for `memory`/`cpu`, worker for `probe_unknown` |
| OV-14 | Jobs no node can hold | Wait in `QUEUED` until cancelled; the cap applies to declines only |
| OV-15 | CPU in the first version | Drop it (load average is kernel-smoothed) |
| OV-12 | Is a new validated optional field additive under ADR-0004? | Yes; record it in the CHANGELOG |
| OV-1, OV-2 | Cool-down, refusal cap | 60 s (at least 2 x telemetry interval), 5. Placeholders, not measured |
| OV-4, OV-5, OV-7, OV-9, OV-10, OV-11, OV-13 | Names, stale rule, `checks_resources`, FIFO option, unknown keys, benchmark thresholds | As in Section 16 |

## Errors and gaps in the input brief (`reports/gemini/V2-3-INPUTS.md`)

- It calls the D-1 package an "orchestrator private decision"; the task specification says it was approved
  by the owner. Task specifications are private (AGENTS.md section 7 step 1), so the ADR cites the task
  specification and notes the discrepancy (ADR-0023 table 1.1, row A4).
- It misses that capacity scoring would also move zero-demand jobs away from legacy workers (unknown
  headroom), which changes placement for every job submitted with today's API (ADR-0023 Section 3.4).
- It misses the batch-head stall: with OD-24 filters and option "skip", `B` jobs that fit no node never
  lapse, are never declined, and block their type for good (ADR-0023 Section 3.5, T-D6).
- It misses that backoff, not only the retry budget, uses the raw `attempt_no` and would grow with declines
  (ADR-0023 Section 7.2).
- It does not note that OD-22's "fixed margin" and Q5's "no fixed reserve" can be read as conflicting (OV-3).

## EGM steps run

The EGM skills (`egm-draft`, `egm-review`, plugin 0.1.1) were not in the Skill list of this session, so I
followed their SKILL.md files by hand. `egm-bootstrap` was not run.

- **egm-draft**: followed its drafting steps (context gathering, structure, labels) without its interactive
  approval gates, since the task is autonomous and the owner had already given the inputs. Result: commit
  `ecc354e`.
- **egm-review**: the uninterrupted preset, with the eight reviewer agents dispatched directly on the draft
  (fresh context each): comprehension, structural, style, zoom-out, inventive catalyst, design critic,
  implementation readiness, codebase details. Two (design critic, codebase details) hit an HTTP 429 rate
  limit and were resumed after the reset; both completed. The intermediate zoom-out pass on the revised
  document (Stage 8) was **not** run.

### What the review changed (revision `050b0e9`)

- **Blocker (zoom-out, design critic, catalyst):** jobs that fit no node took batch slots for good. Added the
  static-fit candidate filter (Section 3.5 option B'), threat T-D6 and a property test; stated that A4's
  "unplaceable" is read as "declined the cap number of times" (OV-14).
- **Blocker (implementation readiness):** node snapshot columns are written only for jobs with
  requirements; the own-arm node check applies only when `assigned_node_id` is set, revokes with
  `node_changed` and falls through to fallback.
- Pass mechanics: an admission failure drops the worker from one decision only (not the pass-wide
  `skipped` set); node and worker locks inside the existing re-check savepoint; cross-decision deadlock
  handled by `lock_timeout` and pass retry, with a planned test; early exit kept.
- Fallback arms and `fifo_pull` use a bounded scan that locks one row at a time (AM-10 for INV-14).
- Backoff uses used attempts too (AM-5); the four call sites are named.
- CPU: recommend a memory-only first version (OV-15); recent-demand window of one telemetry interval;
  the worker subtracts its own recent attempts.
- Margin: the OD-22 vs Q5 conflict goes to the owner (OV-3).
- Cool-down at least 2 x the telemetry interval; stale-window direction corrected; cap arithmetic corrected.
- Roll-forward window for v1.2.0-era attempts without a node snapshot, with an operator query (Section 9.3).
- API and worker details: error codes split (`MALFORMED_JSON` vs `INVALID_REQUEST`); strict decode of
  `requirements` only; the agent's own probe; 404 vs route-missing on decline; decline writes listed row by
  row; `DispatchJob` snapshots without admission.
- Structure: Problem/Goals/Non-goals section; glossary of A, R, S, M, `E(t, j)`, arms and lapses; threats
  section with limits and scalability rows; ADR-0022 rule numbers mapped; tension 4 option D (weighted
  rotation) and tension 5 option C' (node hold) added; tests and mutants tables per slice; slice V2-3d split
  into d1 (storage) and d2 (API, worker, docs).
- Rejected review finding: the design critic said `idx_attempts_active_per_job` covers `RUNNING` only.
  Migration 000002 made it `PENDING`/`RUNNING`; the ADR text was already correct.

## Commands run and real output

```
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.620s
```

The first run after the revision failed with 35 RuleC citation errors (planned test names in table cells
without "planned" in the same cell). Fixed by marking each such cell "(planned)"; the second run above passed.

The v1.2.0 boot check (Section 9.2) was confirmed by reading `git show v1.2.0:cmd/coordinator/main.go`;
starting the old binary on schema 9 is designed, not executed (slice V2-3b runs it). No Go build or test
gates were run: the change is docs only.

## Known gaps

- EGM Stage 8 (zoom-out on the revised document) was not run; the revision itself was not re-reviewed.
- Every number in the ADR is a placeholder, not measured.
- The pass and claim costs of admission (S-1 to S-3) are not measured; `s6` is designed to measure them.

## Security review

- Assumptions challenged: that a decline cannot be forged (same token and worker checks as `/result`,
  T-D2); that hostile `requirements` are bounded (Section 4.1, T-D4); that a client cannot stall a type with
  jobs no node can hold (found false in the draft, fixed by the static filter, T-D6); that telemetry can only
  refuse (rule 5 never admits past rule 4, T-D3); that rollback to v1.2.0 is safe (it starts and inserts
  succeed, but hard constraints are dropped: Section 9.3). All designed, not executed.
- Not tested: nothing was executed beyond `make test-docs`; all planned abuse tests are listed in
  Section 15.1.
- Findings: none against the current system. Node data is still unauthenticated (SEC-070, ADR-0022 T1);
  placement built on it inherits that (inferred).

## Fix round 1

Date 2026-12-03. Commits `fa7a6bd` (owner answers applied) and `51a3b5a` (EGM review fixes), on top of
`2824f01`. Design only; no code, no migration.

### Owner and orchestrator answers, and where they landed

| Answer | Decision | ADR-0023 sections changed |
|---|---|---|
| OV-6 (tension 4) | Owner: option A. Filter, then plain round-robin; no ranking | 1.1 (A1 amended, A7), 2 (P5), 3.4, 6, 11, 14 (AM-1 only; AM-1b/c/d removed), 15, 16, 17; `OPEN_DECISIONS.md` OD-21 row; `NODE_CAPABILITIES.md` pointer |
| OV-3 | Owner: the 7.7 reserve; not adaptive; scales per machine | 1.1 (A8), 2 (P2), 3.2, 5.1, 16 |
| OV-14 | Owner: 201 plus reason, reason on GET, one `JOB_UNPLACEABLE`, `FAILED` `unplaceable` after a limit (1 h, `0` = never) | 1.0, 1.1 (A9), 2 (P10), 3.5, **new 6.1**, 7.2, 9.1, 9.3, 10, 12 (L-4, T-D7, S-4), 14 (AM-11), 15, 16, 17 |
| OV-8 | Owner: node after `memory`, worker after `probe_unknown` | 1.1 (A10), 2 (P8), 5.2 rule 6, 7.1, 7.2, 7.3, 7.5, 9.1 (`decline_reason`, one index for both scopes), 12 (T-D1), 14 (AM-4), 15 |
| OV-15 | Owner: no CPU | 1.0, 1.1 (A11), 2 (P1), 4.1, 5.1, 5.2, 7.1, 7.5, 9.1, 11, 15.1, 16 |
| OV-1, OV-2 | Owner: 60 s and 5, as settings, starting defaults | 1.1 (A12), 2 (P8), 7.2, 10, 16 |
| OV-11 | Owner: 400 | 1.1 (A13), 2 (P1), 4.1, 16 |
| OV-12 | Orchestrator: additive under ADR-0004; the edge noted | 1.1 (A14), 4.2, 15 (V2-3d2 CHANGELOG), 16 |
| OV-5, OV-7, OV-9, OV-10, OV-13 | Orchestrator: kept as Proposed | 1.1 (A15), 3.3, 3.5, 7.1, 7.5, 11, 16 |

OV-14 is defined in Section 6.1:
- **No current machine can hold the job.** `holdable(j)` is false. It uses hardware totals, `os` and `arch`, and needs a
  present worker for the task type (HEALTHY with a fresh heartbeat; poll and room are not checked). Telemetry,
  reservations and cool-downs play no part.
- **Stale telemetry** does not stop a node from counting.
- **Legacy workers and workers with `checks_resources = false`** never satisfy demand. A legacy-only cluster marks
  every job with requirements `no_node`.
- **Timer.** `unplaceable_since` uses database time. It resets when the job becomes holdable, and a claim clears it.
- **Where the check runs.** At submit (jobs with requirements only), and in the lease sweeper under both policies.
  It does not run in the assignment pass, which exits early exactly when jobs are unplaceable and does not run under
  `fifo_pull`.
- **Transition.** New edge `QUEUED -> FAILED`. It uses no retry budget and writes no `results` row (AM-11 to
  ADR-0015 and `docs/state-machine.md`).

The new setting is `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` (`0`, or 1 min to 168 h).

The D-1 and tension coverage map above still resolves: section numbers 3.1 to 3.6, 5.1 to 5.4, 7.1 to 7.6, 9, 11,
15 and 16 are unchanged; Section 6.1 is new.

### EGM follow-up review

The EGM skills are `disable-model-invocation` and could not be loaded through the Skill tool. I followed
`egm-review/SKILL.md` (plugin 0.1.1) by hand. Four fresh-context reviewers ran in parallel through the plugin's
agent types:
- Stage 8, intermediate zoom-out on the full file, given the round-0 Stage 5 reports. This is the step skipped in
  round 0.
- Stage 7, design critic on Sections 1 to 14.
- Stage 9, implementation readiness and codebase details on Section 15 onwards, plus the changed Sections 6.1, 7.2,
  9 and 10.

Stage 6 (comprehension) and the Stage 7 structural and style reviewers were not re-run. The reviewers are read-only,
so I saved their reports myself in the session scratchpad (`egm/intermediate_zoom_out_report.md`,
`critic_design_r3.md`, `implementation_readiness_r3.md`, `codebase_details_r3.md`). They are not in the repository.
The codebase reviewer confirmed every code claim in the revision (transitions, sweeper and loop start-up by policy,
setting defaults, the submit reply and event order, column types).

| Reviewer | Blocker | Major | Nit |
|---|---|---|---|
| Stage 8 zoom-out | 0 | 3 | 5 |
| Stage 7 design critic | 1 | 8 | 8 |
| Stage 9 implementation readiness | 0 | 15 | 7 |
| Stage 9 codebase details | 0 | 5 | 6 |

**Blocker fixed (design critic B1).** Some jobs are holdable but are never admitted: their demand fits
`memory_total - reserve` but never `memory_available - reserve`. Such a job was never marked, never declined and
never capped, and it passed the batch filter, so `B` of them stalled their type for good (T-D6 reopened). The fix: a
`waiting_since` column, reset on every reservation or claim, and the same time limit fails these jobs with reason
`not_admitted`. This is new owner question OV-14e; L-1 is restated.

**Majors also fixed, because they were factual errors or would break a slice:**
- **Marking locks.** "Marking takes no lock" was false (three reviewers). Both sweeper steps now follow the existing
  sweeper pattern: a bounded batch, one row at a time with `SKIP LOCKED`, a state re-check, and a write only when a
  value changes. They run in their own transactions after the lease sweep. Their errors do not fail the tick, and
  they are skipped under sweeper grace, which prevents spurious `no_node` marks after a restart.
- **The `FAILED` write** now clears the assignment and backoff columns. Without that it could violate
  `chk_jobs_assignment_shape` (000005).
- **`holdable` in SQL and Go.** Go is the reference and computes the reason; SQL computes only the boolean. A parity
  conformance test and mutant V17 cover the match.
- **Memory not configured** gives the reason `not_configured`.
- **OV-4 (field names)** was never answered but the ADR claimed it was. It is now listed as open, and V2-3a depends on
  it.
- **Assignment column clearing.** `assigned_node_id` is cleared wherever `assigned_worker_id` is.
- **Declines.** A decline of a job without demand is rejected (409 `DECLINE_NOT_ALLOWED`), and a `memory` decline
  must have a node (CHECK).
- **Job view.** `unplaceable` shows only on waiting jobs and on jobs that failed for this reason. The roll-forward
  operator statement is scoped to waiting jobs.

**Listed, not fixed (Major unless marked):**
- Implementation readiness:
  - M3: three ADR-0022 §14.4 test rows are assigned to slice b but need slice c.
  - M4: the cool-down guard ships in c, but its tests are in d1. c needs tests that seed `DECLINED` rows directly.
  - M5, M6: no storage-interface signatures and no per-slice file lists. The slice task entries should carry them.
  - M8: the normative `detail` templates and the rule for more than four values.
  - M14, M15: missing per-path tests and mutants (claim-clears per path, `<=` deadline boundary, wire tests for
    `checks_resources` and `resource_check`, transition-matrix test).
  - Nits N1 to N7: V2-3a has two builders; the state-machine doc slice; V4 mutant timing; "rules 0 to 6" in row a;
    `no_node` detail when no worker supports the type; deadline `lock_timeout`.
- Design critic:
  - M2: the cost of the static filter in every pass and poll grows with the unplaceable backlog. An
    `unplaceable_since IS NULL` pre-filter would help. Not yet in S-1 or S-3.
  - M5: presence flaps on heartbeat jitter. Noted in OV-14b; hysteresis is the follow-up.
  - M7: `docs/state-machine.md` invariants 2, 4 and 5 need restating (attempt rows can reach
    `max_attempts + MAX_DECLINES`).
  - M8: the exact lock sequence of the bounded claim scan (node lock after the first job lock, one savepoint per
    candidate).
  - Nits N4 to N8: cap test `>=`; effective cool-down minimum of 20 s at the default interval; lowering the timeout at
    restart; `requirements: {}`.
- Zoom-out:
  - N1: the reason refresh write path.
  - N4: the 1 min timeout floor against `MINICLOUD_WORKER_TIMEOUT`.
  - N5: test tables are slice-level detail.
- Codebase details:
  - M3: how `unplaceable` and `fails_at` reach the 201 reply (`domain.Job` fields, `RETURNING`).
  - N2 to N6: migration precedent wording; `idx_jobs_waiting_requirements` does not serve the per-type pass read;
    `idx_attempts_declined` may be redundant; `DispatchJob` uses `CURRENT_TIMESTAMP`; `JOB_FAILED` details shape.

### Still open for the owner

| ID | Question | Proposal |
|---|---|---|
| OV-4 | Field name `memory_mb` instead of the example `min_free_memory_mb` | `memory_mb` (reserved demand, MiB) |
| OV-14a | Does the timer reset when a fitting machine appears and leaves? | Reset |
| OV-14b | One `JOB_UNPLACEABLE` event per job or per episode? | Per episode (flaps on heartbeat jitter; hysteresis if needed) |
| OV-14c | What counts as a current machine | Hardware row plus a present worker; stale telemetry still counts |
| OV-14d | A limit for blocked-now jobs that are admitted from time to time | None |
| OV-14e | Holdable but never admitted (the review blocker) | Same limit, reason `not_admitted` |

### Verify

```
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.657s

$ git diff --stat 2824f01..51a3b5a
 docs/adr/0023-resource-aware-placement.md | 320 +++++++++++++++++++++---------
 docs/post-v1/NODE_CAPABILITIES.md         |   4 +-
 docs/post-v1/OPEN_DECISIONS.md            |   2 +-
 3 files changed, 228 insertions(+), 98 deletions(-)
```

The diff touches only owned files. This report commit adds `reports/claude/V2-3-ADR.md`. No Go gates were run,
because the change is docs only.

## Fix round 2

Date 2026-12-03. Commits `7bd449d` (ADR-0023 revision 4) and `02ef5b1` (review evidence), on top of `63f054b`.
Design only; no code, no migration.

### Owner answers, and where they landed

| Answer | Decision | ADR-0023 sections changed |
|---|---|---|
| OV-4 | `requirements.memory_mb` (MiB), `os`, `arch` | 1.1 (A16), 4.1, 15, 16 |
| OV-14a | Reset: each episode gets the full limit | 1.1 (A17), 6.1, 6.1.3, 6.1.6, 12 (L-4), 16 |
| OV-14b | One `JOB_UNPLACEABLE` per episode; an episode starts after one `MINICLOUD_WORKER_TIMEOUT` of being unholdable; a reason change writes no event | 1.1 (A17), 2 (P10), 6.1.3, 6.1.4, 6.1.6, 9.1, 9.3, 10, 12 (L-4), 15, 15.1, 15.2 (V19), 16, 17 |
| OV-14c, OV-14d, OV-14e | Recommendations accepted | 1.1 (A18), 6.1, 6.1.1, 6.1.3, 6.1.6, 12 (L-1, L-4), 16 |

**Timer start (left to the ADR): the first unholdable observation, not the episode start** (Section 6.1.3).
- The limit is how long a job may stay unplaceable. The delay only keeps heartbeat noise out of the event log, so it
  should not add one `MINICLOUD_WORKER_TIMEOUT` to the wait.
- `fails_at` is fixed at submit, so the 201 reply and every later `GET` show the same deadline.
- The reset already protects against flaps: a holdable result clears `unplaceable_since`.

**How the delay works.**
- Submit, or the first sweeper tick that finds the job unholdable, sets `unplaceable_since`, the reason and the
  detail. The job view shows the reason at once, as OV-14 asks. Submit no longer writes `JOB_UNPLACEABLE`.
- A later sweeper tick starts the episode when `unplaceable_since <= now - MINICLOUD_WORKER_TIMEOUT` and the job is
  still unholdable under its row lock. It sets the new column `jobs.unplaceable_episode_at` and writes the one event.
- A holdable result, or a claim, clears all four columns. This ends the episode, or a pending one before its event.
- The deadline fails only a job whose episode has started, so the event always comes first. If
  `MINICLOUD_WORKER_TIMEOUT` is longer than the limit, the effective limit is the delay. This also answers zoom-out
  N4 from fix round 1.

**§9 changes.** New column `unplaceable_episode_at TIMESTAMPTZ`. `chk_jobs_unplaceable` keeps it NULL while the other
three are NULL. No new index: the episode and deadline tests filter rows the sweeper already reads through
`idx_jobs_waiting_requirements`. The roll-forward operator `UPDATE` also clears the new column.

Every OV row is now Decided except OV-5, OV-7, OV-9, OV-10 and OV-13, which stay Proposed until the owner merges the
ADR. Values still open (all Proposed, Section 16):
- The timer start.
- The setting name `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` and its range (1 min to 168 h).
- The ranges of the cool-down and the cap.
- The OV-13 thresholds, which are placeholders until `s6` runs.

### Review evidence

All twelve report files from the session scratchpad are now in `reports/claude/V2-3-ADR-egm/`, unchanged: the four
fix-round-1 reports (reviewed `fa7a6bd`) and the eight round-0 reports (reviewed `ecc354e`). The `README.md` there
gives the reviewer, the reviewed commit and the finding counts for each file. Each file is a summary that the
orchestrating session wrote from the reviewer's reply, not the reply verbatim. No reviewer ran on revision 4.

### Unfixed blockers and majors from fix round 1

No blocker was left unfixed. These design-level majors are now fixed in the ADR:
- **Design critic M5** (presence flaps make episodes churn): fixed by the OV-14b delay.
- **Design critic M7** (`docs/state-machine.md` invariants 2, 4 and 5 become false): new AM-12 in Section 14 restates
  them. Invariant 2 gains the two non-attempt `FAILED` causes. Invariant 4 says those causes write no `results` row.
  Invariant 5 bounds used attempts, and a job can have up to `max_attempts + MAX_DECLINES` attempt rows. Assigned to
  V2-3c and V2-3d1.
- **Design critic M8** (lock sequence of the bounded claim scan): Section 5.4 now states it. The first job lock comes
  first, then the node lock, once per claim. Later candidates use `SKIP LOCKED`, which never waits, so they cannot
  deadlock against `jobs -> nodes`. Each candidate gets its own savepoint, and a node lock timeout means 204.
- **Design critic M2** (the cost of the `holdable` filter grows with the unplaceable backlog): S-1 and S-3 now state
  this cost. They also say why the `unplaceable_since IS NULL` pre-filter is rejected: placement must not depend on
  the marking, which lags by a tick and is skipped under grace. `s6` measures the cost, and the time limit bounds the
  backlog.
- **Implementation readiness M1 and M2** (OV-4 and OV-14a to OV-14c unanswered): answered, and removed from the
  prerequisites in Section 15.

These stay listed for the implementation slices, because they are slice-level detail:
- **Implementation readiness:** M3, M4, M5, M6, M8, M14 and M15, plus nits N1 to N7.
- **Codebase details:** M3 (how `unplaceable` reaches the 201 reply), plus nits N2 to N6.
- **Design critic:** nits N4 to N8.
- **Zoom-out:** nits N1 and N5.

The list in "EGM follow-up review" above gives the details.

### Verify

```
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.650s
```

No Go gates were run, because the change is docs only.

## Fix round 3

Date 2026-12-03. Commit `5a41db5` (ADR-0023), on top of `b391cf3`. It records the owner's clarifications of
2026-12-03 10:24 and one orchestrator decision. As instructed, only Sections 6.1 and 16 changed, and no EGM review
was run, because the Gemini audit comes next.

| Item | Decision | Where in ADR-0023 |
|---|---|---|
| OV-14c clarification | The heartbeat establishes liveness, and telemetry establishes resource availability. A live machine with stale telemetry still counts as able to hold the job. It gets no demand reservation, because **rule 5 of Section 5.2** refuses demand without fresh telemetry, in every reserve and claim path. | 6.1.1 (new bullet), 16 (OV-14c row) |
| OV-14d clarification | Placement and refusal limits are separate from execution-duration limits. No execution timeout is added, and the per-job `timeout_seconds` is unchanged. | 6.1.3 (new bullet), 16 (OV-14d row) |
| OV-14e clarification | `not_admitted` means that admission never passed for a holdable job, so the job was never offered to any machine. It is timed by `waiting_since` and is distinct from `unplaceable` and `declined_cap`. | 6.1.3, new 6.1.7 (the table of the three terminal reasons: trigger, and the clock or counter that governs each), 16 (OV-14e row) |
| Timer start (orchestrator) | The unplaceable timer starts at the first observation. This is now **Decided**. | 6.1 header, 6.1.3, 6.1.6, 16 (OV-14a row, the list of values still open) |

The new table is Section 6.1.7, not 6.1.6. That way the existing references to Section 6.1.6 still point to the right
place.

**Labels left stale on purpose.** The task allowed changes to Sections 6.1 and 16 only, so three summary lines
outside them still call the timer start "Proposed": P10 in Section 2, L-4 in Section 12 and the OV-14 bullet in
Section 17. Section 16 is authoritative. The next edit of the ADR should align these lines.

### Verify

```
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.648s
```

No Go gates were run, because the change is docs only.

## Fix round 4

Date 2026-12-03. Commit `628c94d` (ADR-0023, revision 5), on top of `69495e2`. It applies the Gemini audit
(`reports/gemini/V2-3-ADR-audit.md` on `origin/agent/gemini/V2-3-ADR-audit`, `8ba84b0`; verdict: changes required,
no blockers). No EGM review was run.

| Audit item | Fix | Where in ADR-0023 |
|---|---|---|
| F1: `not_admitted` missing where `FAILED` reasons are listed | `JOB_FAILED` lists `not_admitted` next to `declined_cap` and `unplaceable`. The job view keeps `unplaceable` on a job that failed with `unplaceable` or `not_admitted`. The `QUEUED -> FAILED` edge names both reasons. The `JOB_FAILED` details carry `reason` `"unplaceable"` or `"not_admitted"`. | 10 (job view, events, job states), 6.1.5 |
| F1: columns on a `not_admitted` failure | The failing transaction sets `unplaceable_since = waiting_since`, `unplaceable_reason = 'not_admitted'` and the detail, and leaves `unplaceable_episode_at` NULL. This satisfies `chk_jobs_unplaceable` (all three set, episode column allowed NULL). The deadline fires only when `waiting_since <= now - limit`, so the view's `fails_at` (`since` + limit) is never after the failure time. The event's `unplaceable_since` is the same value. | 6.1.5, 10 |
| F2: `int4` overflow | `min_mb::bigint * 1048576`, with a note on why. It was the only MiB-to-bytes expression: Section 9.1 has no byte arithmetic, and Section 9.3 queries compare columns and timestamps only. The Go side (Section 5.2) is already integer bytes in one domain function. | 6.1.1 |
| Wording drift | P10, L-4 and the Section 17 bullet now say the timer start is Decided (orchestrator, 2026-12-03). The Status line adds revision 5 (fix rounds 3 and 4). The Section 16 header reads "after fix round 4, revision 5". | Status, 2, 12, 16, 17 |
| AM-12 nit (a) | The cap runs inside the decline of the active `RUNNING` attempt, which becomes `DECLINED`. Only the deadline involves no attempt. | 14 |

Not changed: AM-12 nit (b). `max_attempts + MINICLOUD_PLACEMENT_MAX_DECLINES` is kept as a safe upper bound on
attempt rows. The task listed only nit (a).

### Verify

```
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.641s
```

`grep -n not_admitted` on the ADR shows the reason in Sections 6.1.5 (line 370), 6.1.7 (394, 397), 9 (493) and 10
(533, 538, 539). No Go gates were run, because the change is docs only.
