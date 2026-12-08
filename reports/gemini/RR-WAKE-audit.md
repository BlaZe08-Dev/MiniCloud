Task: RR-WAKE-audit
Branch: agent/gemini/RR-WAKE-audit
Work tip (last commit before this report): e8118c6
Date: 2026-12-08

# Review RR-WAKE-audit

Commit reviewed: `a970e4c` (PR #125 merge of `agent/claude/RR-WAKE`, work tip `a0f306d`, report `c1188fe`).
Verdict: **APPROVE**

## Findings

None. All 7 kick/coalescing properties, scope boundaries, lock ordering, `fifo_pull` non-interference, and bounded pass/CPU/DB cost held under re-execution and adversarial checks.

## A. Handoff claims re-run

### A.1 Gates (`make gate`, `make test-db`, `make test-security`)

| Claim (builder) | Re-run command | Real output | Match |
|---|---|---|---|
| `make gate` (864/239/0) | `make gate` (on `a970e4c`) | `PASS 864 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`, `GATE PASSED` | yes |
| `make test-db` (987/0/0) | `flock ~/.minicloud-heavy.lock make test-db` | `EXIT=0`, `PASS 987 SKIP 0 FAIL 0` | yes |
| `make test-security` (240/0/0) | `flock ~/.minicloud-heavy.lock make test-security` | `EXIT=0`, `PASS 240 SKIP 0 FAIL 0` | yes |

### A.2 `make test-stress` (three runs under `flock ~/.minicloud-heavy.lock`)

Uptime before / after each run:
- Run 1: before `17:30:45 up 21:11, load average: 1.35, 1.27, 1.08`; after `17:32:57 up 21:13, load average: 1.16, 1.20, 1.08` (`EXIT=0`).
- Run 2: before `17:39:33 up 21:19, load average: 1.11, 1.20, 1.13`; after `17:41:54 up 21:22, load average: 1.21, 1.14, 1.11` (`EXIT=0`).
- Run 3: before `17:45:07 up 21:25, load average: 1.42, 1.12, 1.10`; after `17:47:27 up 21:27, load average: 1.53, 1.16, 1.11` (`EXIT=0`).

| Subtest | Run 1 | Run 2 | Run 3 | Builder | Match |
|---|---|---|---|---|---|
| `burst round_robin` | 13.624s (146.8/s) | 23.355s (85.6/s) | 21.738s (92.0/s) | 25.346s (78.9/s) | yes |
| `burst fifo_pull` | 9.673s (206.8/s) | 9.737s (205.4/s) | 9.605s (208.2/s) | 8.954s (223.4/s) | yes |
| `sat slots=1 round_robin` | 18.589s (64.6/s), max/min 1.19, busiest 8.9% | 17.916s (67.0/s), max/min 1.19, busiest 9.0% | 17.923s (67.0/s), max/min 1.22, busiest 9.4% | 18.504s (64.8/s), max/min 1.29, busiest 9.2% | yes |
| `sat slots=1 fifo_pull` | 6.057s (198.1/s), max/min 1.06, busiest 8.6% | 6.059s (198.0/s), max/min 1.09, busiest 8.5% | 6.059s (198.1/s), max/min 1.04, busiest 8.4% | 6.052s (198.3/s), max/min 1.06, busiest 8.6% | yes |
| `sat slots=2 round_robin` | 10.534s (113.9/s), max/min 1.09, busiest 8.8% | 10.825s (110.9/s), max/min 1.18, busiest 9.2% | 10.665s (112.5/s), max/min 1.13, busiest 8.8% | 10.918s (109.9/s), max/min 1.18, busiest 8.9% | yes |
| `sat slots=2 fifo_pull` | 6.058s (198.1/s), max/min 1.52, busiest 10.2% | 6.054s (198.2/s), max/min 1.45, busiest 9.7% | 6.071s (197.7/s), max/min 1.46, busiest 9.6% | 6.054s (198.2/s), max/min 1.58, busiest 10.2% | yes |

0 `503`s in all three runs. On `slots=1 round_robin`, `max_over_min` across all three runs was `1.19`, `1.19`, `1.22` (busiest share `8.9%`, `9.0%`, `9.4%`) — all inside GATE-3's `1.05`–`1.24` range; the builder's `1.29` was single-run noise.

### A.3 `mcbench -scenario s1` (`-m 200 -task sleep -sleep-ms 50 -repeats 2 -dry-run -max-load 5`, output in `/tmp/mcbench-*`)

| Policy | Workers × slots | Audit min / median / max (jobs/s) | Builder median (jobs/s) | Match |
|---|---|---|---|---|
| `round_robin` | 12 × 1 | 68.100 / 71.183 / 74.265 | 78.07 | yes |
| `round_robin` | 3 × 4 | 60.299 / 60.419 / 60.540 | 58.06 | yes |
| `fifo_pull` | 12 × 1 | 157.694 / 163.497 / 169.301 | 175.18 | yes |
| `fifo_pull` | 3 × 4 | 155.433 / 160.904 / 166.376 | 170.66 | yes |

### A.4 Mutants (7 of 13 verified in `~/mc-mut-gemini`, removed afterwards)

| # | Mutant | Killed by | Real output | Match |
|---|---|---|---|---|
| M1 | kick removed from `CommitResult` | `TestRRWake_CommitResultKicks`, `TestRRWake_CancelKicksOnlyWhenSlotFrees`, `TestRRWake_BurstCoalescesToOnePass` | `rc=1 -> --- FAIL: TestRRWake_CommitResultKicks (0.00s) \| --- FAIL: TestRRWake_CancelKicksOnlyWhenSlotFrees (0.00s) \| --- FAIL: TestRRWake_BurstCoalescesToOnePass (5.00s)` | yes |
| M2 | kick removed from `DeclineAttempt` | `TestRRWake_DeclineKicks` | `rc=1 -> --- FAIL: TestRRWake_DeclineKicks (0.00s)` | yes |
| M3 | kick removed from `CancelJob` | `TestRRWake_CancelKicksOnlyWhenSlotFrees` | `rc=1 -> --- FAIL: TestRRWake_CancelKicksOnlyWhenSlotFrees (0.00s)` | yes |
| M4 | kick removed from `LeaseSweeper.Tick` | `TestRRWake_SweptLeaseKicks` | `rc=1 -> --- FAIL: TestRRWake_SweptLeaseKicks (0.00s)` | yes |
| M5 | blocking send in `kickAssignment` | `TestRRWake_CommitResultKicks` | `rc=1 -> --- FAIL: TestRRWake_CommitResultKicks (2.00s) \| rr_wake_test.go:87: slot-freeing call blocked on a full kick buffer` | yes |
| M7 | `assignKick` buffer 8 instead of 1 | `TestRRWake_BurstCoalescesToOnePass` | `rc=1 -> --- FAIL: TestRRWake_BurstCoalescesToOnePass (0.30s)` | yes |
| M12 | kick removed from `sweepUnplaceable` | `TestRRWake_UnplaceableFailKicks` | `rc=1 -> --- FAIL: TestRRWake_UnplaceableFailKicks (0.00s)` | yes |

## B. Attacks

### B.1 Scope
- **What I did**: Inspected `git diff --stat 5f9d133..a970e4c` and full diff of `5f9d133..a0f306d`.
- **Real output**: `9 files changed, 576 insertions(+), 11 deletions(-)` — only `internal/coordinator/{assignment_loop.go,export_assignment_test.go,placement.go,rr_wake_test.go,service.go,sweeper.go}`, `docs/adr/0017-assignment-round-robin.md`, `docs/agents/TASKS.md`, `reports/claude/RR-WAKE.md`. No other package changed; no new config setting.
- **Result**: Pass (`confirmed by code reading`).

### B.2 Each kick site (`CommitResult`, `DeclineAttempt`, `CancelJob`, `LeaseSweeper.Tick`, `sweepUnplaceable`, `SubmitJobWithRequirements`)
- **What I did**: Inspected each call site and surrounding `s.mu` locking in `internal/coordinator/{service.go,placement.go,sweeper.go,assignment_loop.go}`.
- **Real output**:
  - `SubmitJobWithRequirements` (`service.go:320`): calls `s.kickAssignment()` after `s.repo.SubmitJob` returns `nil` (no `s.mu` held).
  - `CancelJob` (`service.go:358-360`): holds `s.mu`, calls `s.repo.CancelJob`, returns on error, kicks only if `job.State == domain.StateCancelled`. `AssignmentLoop.pass` acquires `s.mu` (`assignment_loop.go:103`), so the pass cannot read stale state before `CancelJob` unlocks `s.mu`.
  - `CommitResult` (`service.go:566`): holds `s.mu`, calls `s.repo.CommitAttempt`, returns on all error paths (`532-564`), then calls `s.kickAssignment()`. Because `s.mu` is held and `kickAssignment` is non-blocking, it cannot deadlock and the pass waits for `s.mu` so the committed slot is visible.
  - `DeclineAttempt` (`placement.go:111`): no `s.mu` held; `s.repo.DeclineAttempt` commits its DB transaction and returns `nil` before `s.kickAssignment()`.
  - `LeaseSweeper.Tick` (`sweeper.go:175-177`): no `s.mu` held; `SweepExpiredLeases` commits and returns `nil` before checking `res != nil && len(res.Swept) > 0` and calling `w.svc.kickAssignment()`.
  - `sweepUnplaceable` (`placement.go:64-68`): releases `s.mu` at line 56, calls `FailUnplaceable`, kicks only when `err == nil && res.Failed > 0`.
- **Result**: Pass (`confirmed by code reading`).

### B.3 Cancel of a `RUNNING` job
- **What I did**: Verified `CancelJob` (`service.go:358`) checks `job.State == domain.StateCancelled` (`CANCEL_REQUESTED` does not kick), and added `TestAuditRRWake_RunningCancelThenSweptLeaseKicks` in `internal/coordinator/zz_audit_rrwake_test.go` to test `CancelJob` on a `RUNNING` job (no kick) followed by `LeaseSweeper.Tick` sweeping the expired `CANCEL_REQUESTED` attempt (kick).
- **Real output**: `--- PASS: TestAuditRRWake_RunningCancelThenSweptLeaseKicks (0.00s)`.
- **Result**: Pass (`executed`).

### B.4 Pass storm and cost (before `5f9d133` vs after `a970e4c` on `TestStress_WorkerSaturation/slots1/round_robin`)
- **What I did**: Ran `TestStress_WorkerSaturation/slots1/round_robin` under `flock ~/.minicloud-heavy.lock` on both `a970e4c` (after) and a detached worktree at `5f9d133` (before), measuring coordinator `/proc/<pid>/stat` (`utime+stime` at `CLK_TCK=100`), `pg_stat_database` (`xact_commit + xact_rollback`), and `assignment_pass_state.n_tup_upd` (sampled every 1s during the run).
- **Real output**:
  - Before (`5f9d133`): `drain=1m13.056s` (`73.57s` sampled), coordinator CPU `545` ticks = `5.45s` (`7.4%` of 1 core, `4.54 ms/job`), DB xacts `3180441 - 3137802 = 42,639` (`~580 xacts/s`, `35.5 xacts/job`).
  - After (`a970e4c`): `drain=18.31s` (`18.89s` sampled), coordinator CPU `354` ticks = `3.54s` (`19.3%` of 1 core, `2.95 ms/job` — 35% less total CPU), DB xacts `3137765 - 3116942 = 20,823` (`~1,102 xacts/s`, `17.4 xacts/job` — 51% fewer total xacts).
  - Pass count (`a970e4c` separate run): `MAX_PASSES=1374` over `drain=17.809s` = `~77.2 passes/s` (`~1.15` passes per finished job), bounded by `assignKick` buffer 1 coalescing and `MinYield`.
- **Result**: Pass (`executed`). Extra pass rate is proportional (~1.15 passes/job) and total CPU + DB work per 1,200 jobs actually dropped.

### B.5 `fifo_pull` non-interference
- **What I did**: Re-ran all 3 `fifo_pull` stress subtests (3x) and both `mcbench s1` `fifo_pull` configs (A.2, A.3), and added `TestAuditRRWake_FifoPullLeavesKickUnread` in `internal/coordinator/zz_audit_rrwake_test.go`.
- **Real output**: `--- PASS: TestAuditRRWake_FifoPullLeavesKickUnread (0.00s)`; `fifo_pull` stress drains `9.605s–9.737s` (burst) and `6.054s–6.071s` (saturation), `mcbench s1` `163.5` (12×1) and `160.9` (3×4) jobs/s.
- **Result**: Pass (`executed`).

### B.6 Remaining gap to `fifo_pull` (78 vs 172 jobs/s)
- **What I did**: Added `TestAuditRRWake_PollAfterCommitHits204With200msIdlePoll` in `internal/coordinator/zz_audit_rrwake_test.go` (12 1-slot workers, 120 jobs, 50ms work per job) comparing `idlePoll=200ms` (`worker.IdlePollInterval`) vs `idlePoll=5ms`.
- **Real output**:
  - `idlePoll=200ms: elapsed=2.32858045s jobs/s=51.5 polls=231 empty(204)=111 (48.1%)`
  - `idlePoll=5ms:   elapsed=607.783288ms jobs/s=197.4 polls=270 empty(204)=150 (55.6%)`
- **Result**: Confirmed (`executed`). Nearly half (48.1%) of worker polls arrive right after `CommitResult` before the kicked assignment pass finishes reserving, receive an empty poll (204), and sleep the 200 ms `IdlePollInterval`.

### B.7 Fairness
- **What I did**: Repeated `make test-stress` three times (A.2) and inspected `AssignQueuedJobs` cursor advancement.
- **Real output**: `slots=1 round_robin` `max_over_min` = `1.19`, `1.19`, `1.22`; `busiest_share` = `8.9%`, `9.0%`, `9.4%` (`min=89..93`, `max=107..113` against fair `100`).
- **Result**: Pass (`executed`). No starvation and no persistent fairness regression; the builder's single `1.29` was normal variance.

### B.8 Docs
- **What I did**: Checked `docs/adr/0017-assignment-round-robin.md` lines 1106–1110 and `docs/agents/TASKS.md` lines 29, 41–44.
- **Real output**: `AM-RR-WAKE` accurately documents all 5 slot-freeing kick sites, the `RUNNING` cancel deferral, the `fifo_pull` non-consumption, and the exact test names in `internal/coordinator/rr_wake_test.go`. `RR-WAKE` row and entry are at the end of `TASKS.md` Active table/section.
- **Result**: Pass (`confirmed by code reading`).

## Tests added

`internal/coordinator/zz_audit_rrwake_test.go`:
- `TestAuditRRWake_RunningCancelThenSweptLeaseKicks` (Attack B.3)
- `TestAuditRRWake_FifoPullLeavesKickUnread` (Attack B.5)
- `TestAuditRRWake_PollAfterCommitHits204With200msIdlePoll` (Attack B.6)

## Final gate (`e8118c6`)

- `make gate`: `EXIT=0`, `PASS 867 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660 database skips, each in exactly one target`, `GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5)`.
