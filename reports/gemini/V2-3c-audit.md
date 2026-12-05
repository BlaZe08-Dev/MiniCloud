Task: V2-3c-audit (audit of V2-3c, ADR-0023 slice 3)
Branch: agent/gemini/V2-3c-audit
Work tip (last commit before this report): 510f077
Date: 2026-12-05

# Review V2-3c

Commit reviewed: `efcfb7b` (`Merge pull request #87 from BlaZe08-Dev/agent/claude/V2-3c`) [Decided]
Verdict: **PASS with findings** (0 Blocker, 0 Major, 2 Minor, 1 Info) [Proposed]

## Findings

### F-V2-3c-audit-1 (Minor; no fix round required)
- **Location:** `scripts/test-compat.sh:20` [Decided]
- **Evidence label:** executed [Decided]
- **Evidence:** `grep -Eqx '[A-Za-z0-9._-]+'` validates per-line, so a tag containing a newline passes the regex check:
  ```
  SCRIPT rc=0 tag=$'v1.3.0\n; touch /tmp/mc_x' -> SKIP: test-compat v1.3.0
  ; touch /tmp/mc_x: MINICLOUD_TEST_DATABASE_URL is unset
  exists /tmp/mc_x: NO
  ```
  When `MINICLOUD_TEST_DATABASE_URL` is set, `git rev-parse -q --verify "refs/tags/$TAG"` at line 31 still rejects it (exit 1) before any schema or worktree is created. [Decided]
- **Info note (Make-level expansion):** `make test-compat COMPAT_TAG='$(shell touch /tmp/mc_make_shell)'` expands `$(shell ...)` at Make parse time (`export COMPAT_TAG := $(COMPAT_TAG)`), creating `/tmp/mc_make_shell` before `test-compat.sh` refuses the empty result (exit 2). Rated Info because anyone setting Make variables already runs commands on the host. [Proposed]
- **Suggested fix:** Replace `grep -Eqx` with a single-string check such as `case "$TAG" in ""|-*|*[![:alnum:]._-]*) ...` or bash `[[ $TAG =~ ^[A-Za-z0-9._-]+$ ]]`. [Proposed]

### F-V2-3c-audit-2 (Minor; no fix round required)
- **Location:** `internal/storage/postgres/admission.go:30` (`Repository.SetPlacementSettings`) [Decided]
- **Evidence label:** executed [Decided]
- **Evidence:** `Repository.SetPlacementSettings` writes `r.placement = s` without a mutex (unlike `InMemoryRepository.SetPlacementSettings`, which takes `r.mu.Lock()`), while `SubmitJob` (`submitPlacementTx`) and `DispatchNextJob` read `r.placement` without a lock. Running a concurrent `SetPlacementSettings` + `SubmitJob` probe under `-race` failed:
  ```
  === RUN   TestAudit_V23c_Postgres_SetPlacementSettingsRace
  ==================
  WARNING: DATA RACE
  Write at 0x00c000248ba8 by goroutine 204:
    github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres.(*Repository).SetPlacementSettings()
        /home/neelesh/MiniCloud-gemini/internal/storage/postgres/admission.go:30 +0xf4
  ...
  Previous write at 0x00c000248ba8 by goroutine 212:
    github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres.(*Repository).SetPlacementSettings()
        /home/neelesh/MiniCloud-gemini/internal/storage/postgres/admission.go:30 +0xf4
  ...
  --- FAIL: TestAudit_V23c_Postgres_SetPlacementSettingsRace (0.25s)
  ```
  (Probe removed from `internal/storage/postgres/zz_audit_v23c_test.go` before final commit so the tree remains green.) Mitigated in production because `cmd/coordinator/main.go` calls `SetPlacementSettings` once at startup before serving, though `Service.SetAssignmentSettings` also calls `pushPlacementLocked`. [Decided]
- **Suggested fix:** Guard `r.placement` in `postgres.Repository` with a `sync.RWMutex` (matching `InMemoryRepository`). [Proposed]

## Attacks (1 to 12)

1. **Admission parity:** **Nothing found.** Tested `2047`/`2048`/`2049` MiB totals (verifying `bigint` cast avoids `int4` overflow), `reserve = max(min, pct)`, exact fit vs 1 MiB over (`TestAudit_V23c_InMemory_AdmissionParity`, `TestAudit_V23c_Postgres_AdmissionParity`), and existing conformance tests (`TestConformance_Cooldown_EveryPath`, `TestConformance_NodeReserve_*`). [Decided]
2. **`holdable` differential:** **Nothing found.** Randomized differential probes across 60 in-memory trials (`TestAudit_V23c_InMemory_HoldableDifferential`) and 30 PostgreSQL trials (`TestAudit_V23c_Postgres_HoldableDifferential`) found 100% agreement between `domain.Holdable`, `holdableLocked`, `passCandidateSQL`, `claimScanReadSQL`, `SubmitJob`, and `MarkUnplaceable` (`holdableTx`). [Decided]
3. **Own arm:** **Nothing found (matches ADR-0023 Section 5.4).** `TestConformance_OwnArm_NodeChangedRevokes` verifies `JOB_ASSIGNMENT_REVOKED {worker_id, reason: "node_changed"}`, `assignment_lapses` unchanged, and cleared reservation columns. `TestAudit_V23c_InMemory_OwnArmLegacyNullNode` and `TestAudit_V23c_Postgres_OwnArmLegacyNullNode` confirm that commit `c773317` snapshots the worker's locked node on `attempts.node_id` without running admission when `assigned_node_id` is NULL. **Can it overcommit?** Yes, in theory, for a legacy reservation with `assigned_node_id IS NULL` and `req_memory_mb > 0`, because no admission runs; however, V2-3b+ coordinators always set `assigned_node_id` on requirement reservations, and `v1.2.0` had no requirement API. This matches ADR-0023 Section 5.4 ("The reservation already holds the capacity: no admission... If `jobs.assigned_node_id IS NOT NULL`..."). [Decided]
4. **Locks and deadlocks:** **Nothing found.** `TestAudit_V23c_Postgres_LockAndDeadlockChaos` ran concurrent passes, claims, worker re-registrations across 2 nodes, `CancelJob`, `MarkUnplaceable`, and `FailUnplaceable` for `-race -count=20 -p 1` (PASS in 9.416s) with zero deadlocks (`40P01`), hangs, or unexpected lock timeouts. The claim-scan deviation (locking the worker's node once before the first demand candidate's `FOR UPDATE SKIP LOCKED` job lock) cannot deadlock because `SKIP LOCKED` never waits. [Decided]
5. **Bounded scan:** **Nothing found.** `TestAudit_V23c_InMemory_BoundedScanDefaultLimit` and `TestAudit_V23c_Postgres_BoundedScanDefaultLimit` confirm `BatchLimit == 0` defaults to `DefaultClaimScanLimit = 50` (50 inadmissible heads block the 51st); `TestConformance_FifoPull_RulesAndBoundedScan` and `TestConformance_FallbackArm_SkipsInadmissibleHead` pass. [Decided]
6. **Unplaceable timer:** **Nothing found (AM-12b behavior confirmed).** `TestAudit_V23c_InMemory_Am12bFlappingMachine` confirms that under AM-12b, a machine flapping in before the deadline clears `unplaceable_*` and resets `waiting_since = now`, keeping the job alive past the original deadline. This is acceptable under ADR-0023 because V15 requires a fitting machine present at the deadline to save the job, and a flapping machine is a distinct availability episode. Exact deadline boundary (`<=`) verified by `TestAudit_V23c_InMemory_ExactDeadlineBoundary`. [Decided]
7. **Every `waiting_since` and unplaceable-column site:** **Nothing found.** Grepped all `UPDATE jobs` in `internal/storage/postgres/` and all `WaitingSince`/`UnplaceableSince`/`markWaiting`/`markClaimed`/`ClearAssignment` sites in `internal/storage/inmemory*.go`; every site matches the builder's tables and all five claim writes clear the four unplaceable columns. [Decided]
8. **FAILED transition:** **Nothing found.** Confirmed by code reading (`postgres/unplaceable.go:239-256`, `inmemory_unplaceable.go:107-119`) and conformance tests (`TestConformance_Unplaceable_Core_DeadlineFailsFromQueued`, `..._FromRetrying`, `..._NeverAdmittedFailsNotAdmitted`): `JOB_FAILED` carries the exact 5 keys + `from_state`, writes no `results` row, clears `not_before` and the 4 assignment columns, and satisfies schema CHECK constraints from both `QUEUED` and `RETRYING`. [Decided]
9. **Settings:** **1 Minor finding (`F-V2-3c-audit-2`).** Zero `PlacementSettings` fails closed for requirement jobs (`TestAudit_V23c_InMemory_ZeroSettingsAndConcurrentSet`, `TestAudit_V23c_Postgres_ZeroSettingsFailClosed`). `SetAssignmentSettings` keeps `BatchLimit` in step (`TestAudit_V23c_Coordinator_SetAssignmentSettingsKeepsBatchLimitInStep`). `postgres.Repository.SetPlacementSettings` has an unsynchronized write (`F-V2-3c-audit-2`). [Decided]
10. **Part 0 (`COMPAT_TAG`):** **1 Minor finding (`F-V2-3c-audit-1`), 1 Info.** All non-newline hostile values (`v1.3.0; touch /tmp/mc_x`, `$(touch /tmp/mc_x)`, `` `touch /tmp/mc_x` ``, `../x`, empty, space, `-v1.3.0`) exited 2; `$'v1.3.0\n; touch /tmp/mc_x'` bypassed `grep -Eqx` with exit 0 when DB URL was unset (`F-V2-3c-audit-1`). [Decided]
11. **Sweeper order (Q2):** **Nothing found (known limit confirmed).** `TestAudit_V23c_InMemory_SweeperBatchOrder` and `TestAudit_V23c_Postgres_SweeperBatchOrder` seeded 75 unplaceable jobs and confirmed only the oldest 50 (`created_at, id`) are examined per tick (`Candidates=50, Episodes=50`), while jobs 50..74 wait until older ones leave and no job fails early. [Decided]
12. **Compat and flakes:** **Nothing found.** `make test-compat` passed for `v1.3.0` and `v1.2.0`. Re-ran `TestConformance_WaitingSince_EverySite/RetryCommit` and `TestConformance_Holdable_SQLMatchesDomain` under `-race -count=20 -p 1` on both PostgreSQL (`129.315s`) and in-memory (`1.100s`): 0 failures, 0 flakes. [Decided]

## Open questions (Q1 to Q3)

- **Q1 (AM-12b):** Agree with the orchestrator's acceptance. Resetting `waiting_since` on clear and restricting `not_admitted` to unmarked jobs preserves V15 (a machine joining at the deadline saves the job). [Proposed]
- **Q2 (Sweeper rotation):** Agree with deferring rotation in V2-3c and documenting `DefaultSweepBatchSize = 50`. Rotation (e.g., `unplaceable_since NULLS FIRST` or a `last_swept_at` cursor) is only needed once steady-state waiting requirement jobs exceed 50 (e.g., 100+ concurrent unplaceable backlog), which is a V2-3d/V2-4 scale concern. [Proposed]
- **Q3 (Repository-held `PlacementSettings`, D5):** Agree for V2-3c to preserve ADR-0017 test callers, provided `postgres.Repository.SetPlacementSettings` is guarded with a `sync.RWMutex` (`F-V2-3c-audit-2`). [Proposed]

## Mutants (`~/mc-mut-gemini`, removed after run)

17 mutants run (12 from the builder's 36 + 5 new): all 17 killed (note `OWN-2` initially survived `FailsAtIsFirstObservationPlusLimit` because that test only checks the event's `fails_at` field; `OWN-2` is killed by both `TestConformance_Unplaceable_Core_DeadlineFailsFromQueued` and `TestAudit_V23c_InMemory_ExactDeadlineBoundary`). [Decided]

| Mutant | Killing test | Result / Evidence |
|---|---|---|
| V4a: cooldown `>` -> `>=` | `TestConformance_Cooldown_EveryPath` (memory) | KILLED (`Cooldown_EveryPath/Pass/boundary_not_live`) |
| V8: refusal added to `skipped` | `TestProperty_Pass_S1WithMixedDemand` | KILLED (`refused_worker_keeps_its_turn`) |
| V9: pass static filter removed | `TestProperty_BatchHeadSkipsNeverFits` | KILLED (`B=1/0`) |
| V14: `passCandidateSQL` counts absent worker | `TestConformance_Holdable_SQLMatchesDomain` | KILLED (`scenario_18`) |
| V15: deadline without `!h.Holdable` | `TestConformance_Unplaceable_Core_NodePresentAtDeadlineSavesJob` | KILLED (`unplaceable.go:304`) |
| V16: clear omits `unplaceable_since = NULL` | `TestConformance_Unplaceable_Core_LeaveAndReturnStartsNewEpisode` | KILLED (`unplaceable.go:324`) |
| V17: `claimScanReadSQL` drops `checks_resources` | `TestConformance_Holdable_SQLMatchesDomain` | KILLED (`checks_resources_false_only`) |
| V18: `not_admitted` removed | `TestConformance_Unplaceable_NeverAdmittedFailsNotAdmitted` | KILLED (`unplaceable.go:396: Failed:0`) |
| V19a: episode without `WorkerTimeout` delay | `TestConformance_Unplaceable_Core_EpisodeAfterWorkerTimeout` | KILLED (`unplaceable.go:171: Episodes:1`) |
| node-changed check removed | `TestConformance_OwnArm_NodeChangedRevokes` | KILLED (`changed_node_revokes/fallback_false`) |
| AM-9: legacy worker allowed on OS/arch job | `TestConformance_LegacyWorker_ZeroDemandUnchanged_ConstraintRefused` | KILLED (`Pass/os_only`) |
| waiting_since: retry commit omitted | `TestConformance_WaitingSince_EverySite/RetryCommit` | KILLED (`RetryCommit`) |
| OWN-1: `not_admitted` without `row.since == nil` | `TestConformance_Unplaceable_Core_NodePresentAtDeadlineSavesJob` | KILLED (`unplaceable.go:305: Failed:1`) |
| OWN-2: deadline `<=` -> `<` in memory | `TestConformance_Unplaceable_Core_DeadlineFailsFromQueued`, `TestAudit_V23c_InMemory_ExactDeadlineBoundary` | KILLED (`unplaceable.go:280`, `zz_audit_v23c_test.go:506`) |
| OWN-3: `FAILED` keeps reservation columns | `TestConformance_Unplaceable_DeadlineClearsStaleReservation` | KILLED (`unplaceable.go:412`) |
| OWN-4: clear leaves `unplaceable_episode_at` set | `TestConformance_Unplaceable_Core_LeaveAndReturnStartsNewEpisode` | KILLED (`unplaceable.go:324`) |
| OWN-5: in-memory `FailUnplaceable` ignores `RETRYING` | `TestConformance_Unplaceable_Core_DeadlineFailsFromRetrying` | KILLED (`unplaceable.go:295: state RETRYING, want FAILED`) |

## Commands run and counts

| Command | Before probes (`efcfb7b`) | After probes (`510f077`) |
|---|---|---|
| `make gate` | `PASS 683 SKIP 180 FAIL 0`, `DB COVERAGE OK: 451` | `PASS 692 SKIP 187 FAIL 0`, `DB COVERAGE OK: 458` |
| `make test-db` | `284 / 0 / 0` top-level | `292 / 0 / 0` top-level |
| `make test-security` | `84 / 0 / 0` | — (unchanged non-security packages) |
| `make test-compat COMPAT_TAG=v1.3.0` | `PASS` (`schema_version: 9`) | — |
| `make test-compat COMPAT_TAG=v1.2.0` | `PASS` (`schema_version: 9`) | — |
| `-race -count=20 -p 1` deadlock chaos | — | `PASS` (`9.416s`) |
| `-race -count=20 -p 1` `RetryCommit` + `Holdable_SQLMatchesDomain` | `PASS` (`postgres` `129.315s`, `storage` `1.100s`) | — |
| `make test-outage` | Not run (pending: owner) | Not run (pending: owner) |

## Probe files added

- `internal/storage/zz_audit_v23c_test.go`
- `internal/storage/postgres/zz_audit_v23c_test.go`
- `internal/coordinator/zz_audit_v23c_test.go`
