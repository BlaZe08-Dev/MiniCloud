Task: DOC-SYNC-15
Branch: agent/gemini/DOC-SYNC-15
Work tip (last commit before this report): c73e407
Date: 2026-12-06

Completed DOC-SYNC-15 (docs only) on `agent/gemini/DOC-SYNC-15` from `origin/main` (`258c13a`), work tip `c73e407`.

## Files changed (9 files)

1. `docs/adr/0023-resource-aware-placement.md`
   - Section 22 "Known gaps": appended `[Superseded by Section 23: ...]` marks to the three superseded bullets (worker half `94562bc`, `DefaultMaxAttempts` Part 0 fix, and V2-3d2a audit test additions `G5`/`G4b` in fix round 1 `94562bc` verified in `reports/claude/V2-3d2b-fix1.md` and `internal/api/requirements_test.go` / `internal/api/jobview_internal_test.go`). Sections 1–21 untouched.
   - Added Section 23 "Amendment 2026-12-06: V2-3d2b results" covering Part 0 `DefaultMaxAttempts`, `MemoryFits`/`WorkerMemoryCheck`, registration `checks_resources`, `finalCheck`, `deliverDecline`, `SetProbeFactory`, the `DECLINE_NOT_ALLOWED` clarification, `v1.3.0`/`v1.2.0` compatibility, the audit result (`258c13a`), pending fix round 2 (`agent/claude/V2-3d2b-fix2`) / V2-3e, and the measured numbers.
2. `docs/agents/TASKS.md`
   - Moved `V2-3d2b` from Active to Done with PR #96 (`94562bc`), audit PR #97 (`258c13a`, PASS with minor follow-ups), and the note that fix round 2 is pending on `agent/claude/V2-3d2b-fix2`. Added no other entry.
3. `docs/PROJECT_STATE.md`
   - Updated "Current milestone" and "Current implementation task" for `V2-3d2b` (`94562bc` / `258c13a`) and remaining work (`V2-3d2b` fix round 2, `V2-3e`, release, `V2-4`, V2 gate).
   - Prepended the `258c13a` baseline to "Current baseline" (`803/224/0`, `DB COVERAGE OK: 562`, `make test-db` `341/0/0`, `make test-security` `84/0/0`, `make test-compat` PASS for `v1.3.0` and `v1.2.0`, `make test-outage` `3/0/0` on `d175676`, builder `94562bc` `791/221/0`, `DB COVERAGE OK: 559`, `338/0/0`, `84/0/0`), preserving the earlier-baseline chain.
   - Fixed the garbled V2-3d2a baseline phrase to: "the audit added 8 passing tests to `make gate` (757 to 765), 4 skipped database tests (216 to 220; `DB COVERAGE` 554 to 558) and 5 tests to `make test-db` (332 to 337)" (verified against `reports/gemini/V2-3d2a-audit.md`).
4. `docs/roadmap.md`
   - Updated status lines (Sections 1, 2a intro, and V2-3 row) to record V2-3a–V2-3d2b merged and audited (2026-12-06), with V2-3d2b fix round 2, V2-3e, a release, V2-4 and the V2 gate remaining.
5. `README.md`
   - Updated the living status line to record slices a–d2b merged and audited (2026-12-06) and V2-3d2b fix round 2, V2-3e, a release, V2-4 and the V2 gate remaining.
6. `CHANGELOG.md`
   - Added the V2-3d2b Added bullet (`checks_resources`, `finalCheck`, `deliverDecline`, old coordinator compatibility) and Fixed bullet (`DefaultMaxAttempts` under `settingsMu`), and corrected the V2-3d2a `DECLINE_NOT_ALLOWED` wording to include `memory` declines by attempts without `node_id`.
7. `docs/protocol.md`
   - Corrected `DECLINE_NOT_ALLOWED` wording in the error table (Section 5) and Section 8.1.
   - Updated stale "not yet shipped" notes in Sections 3.1, 4.1, and 8.1, added a pointer from Section 4.1 to Section 8.2, and added Section 8.2 "Worker behaviour (V2-3d2b) `[Decided]`" with the registration, final check, and decline delivery table.
8. `docs/configuration.md`
   - Added the six `MINICLOUD_PLACEMENT_*` and `MINICLOUD_RESOURCE_MEMORY_*` rows after `MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW` (with `MaxMemoryMinFreeReserveMB` computed as `8589934591` = `(2^53 - 1) / 2^20`) and the explanatory paragraph after the table.
   - Verified `MINICLOUD_RESOURCE_CPU_` in `internal/config/config.go:73` is only a comment ("not parsed (OV-15)"), not a real setting, so it was not added.
9. `docs/schema.md`
   - Fixed the stale phrase on line 513 ("the worker half arrives in V2-3d2b" -> "the worker half shipped in V2-3d2b").

## Stale-text sweep: hits left alone (with reasons)

- `docs/adr/0023-resource-aware-placement.md` Sections 1–21 (including `checks_resources` in Section 15 / 17 / 20 and "(planned)" test tables): historical design spec; 84a instructs not to edit Sections 1–21.
- `docs/adr/0023-resource-aware-placement.md` Section 22 (`760`, `765`, `769`): historical V2-3d2a amendment record; 84a/84b instruct not to rewrite Section 22 and only append the three `[Superseded by Section 23: ...]` marks.
- `docs/agents/TASKS.md` lines 146–158 (Done entries for V2-3d2a, V2-3d1, V2-3b): historical task records describing each slice's own scope at the time it ran.
- `docs/protocol.md` lines 232, 238, 266, 712 (`checks_resources`): describe the shipped wire contract and point to Section 8.2.

## Verification against code

All items in 84b were confirmed against `internal/coordinator/service.go`, `internal/api/handlers.go`, `internal/domain/placement.go`, `internal/domain/errors.go`, `internal/domain/node.go`, `internal/worker/client.go`, `internal/worker/resource_check.go`, `internal/config/config.go`, `reports/claude/V2-3d2b-fix1.md`, `reports/gemini/V2-3d2a-audit.md`, and `reports/gemini/V2-3d2b-audit.md`. No discrepancies found. Every commit hash cited (`258c13a`, `94562bc`, `d175676`, `0738ff8`, `e607a52`, `d7f859d`, `242fab0`) was verified with `git cat-file -t`.

## Gate output (`make gate` on `c73e407`)

```
EXIT=0
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 562 database skips, each in exactly one target
PASS 803 SKIP 224 FAIL 0
```

## Round 2

- **Base merged:** `origin/main` at `f6571a0` (includes V2-3d2b fix round 2 PR #98 `0a94405` and V2-3e PR #99 `f6571a0`; merge commit `edd4f42`, work tip `b3348c4`). V2-3e is not described beyond "built" (unaudited).
- **Changes (6 files):**
  1. `docs/adr/0023-resource-aware-placement.md` (Section 23):
     - Updated the "Old coordinators (`v1.3.0`, `v1.2.0`)" bullet to cite both `reports/gemini/V2-3d2b-audit.md` (HTTP 200 register) and `reports/claude/V2-3d2b-fix2.md` (`echo` job to `SUCCEEDED` on both tags).
     - Updated the "Audit result" bullet to end with `(merged: see the fix round 2 bullet)`.
     - Replaced the "Pending (not merged)" bullet with "Fix round 2 (`reports/claude/V2-3d2b-fix2.md`, PR #98, merge `0a94405`) [Decided: orchestrator, 2026-12-06; shipped in V2-3d2b fix round 2]" covering `F-V2-3d2b-audit-2`, `F-V2-3d2b-audit-3`, `M25`, and Claude's reported numbers (`806/224/0`, `DB COVERAGE OK: 562` at `c20aac3`; `338/0/0`, `84/0/0`, `make test-compat` pass at `7c0243a`).
  2. `docs/agents/TASKS.md`: resolved merge conflict keeping `V2-3e` in Active (not re-adding `V2-3d2b` to Active) and updated the `V2-3d2b` Done row to `fix round 2: PR #98, merge commit 0a94405`.
  3. `docs/PROJECT_STATE.md`: updated "Current milestone" and "Current implementation task" to record fix round 2 merged (`0a94405`) and `V2-3e` (`mcbench s6`, built), a release, `V2-4` and the V2 gate remaining; prepended the `0a94405` baseline (`806/224/0`, `562`, `341/0/0`, `84/0/0` at `d7f859d` with `git diff --stat d7f859d 0a94405 -- tests/*.list tests/integration` empty, `make test-compat` pass at `7c0243a`, outage `3/0/0`) ahead of `258c13a`.
  4. `README.md` and `docs/roadmap.md`: removed `V2-3d2b fix round 2` from the remaining lists; left `V2-3e` as remaining.
  5. `CHANGELOG.md`: added the `[Unreleased]` Fixed bullet for duplicate delivery of one attempt id (V2-3d2b fix round 2, PR #98).
- **Gate output (`make gate` on `b3348c4`):**

```
EXIT=0
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 562 database skips, each in exactly one target
PASS 821 SKIP 224 FAIL 0
```
