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
