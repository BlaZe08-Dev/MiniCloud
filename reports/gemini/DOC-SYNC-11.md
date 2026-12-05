Task: DOC-SYNC-11 (record V2-3b and its audit, the D1 amendment, and a release-checklist step; docs only)
Branch: agent/gemini/DOC-SYNC-11
Work tip (last commit before this report): bc8a297
Date: 2026-12-05

# Handoff DOC-SYNC-11

Every statement is labelled **[Decided]** (fixed by the task spec, owner/orchestrator decisions, source reports, or observed tool output) or **[Proposed]** (a formatting or wording choice by the builder). Builder: Gemini. Reviewer: orchestrator. Base: `origin/main` at `07cecde` (V2-3b-audit merge, PR #85).

## Branch / last commit

- Branch: `agent/gemini/DOC-SYNC-11`, based on `origin/main` at `07cecde` (`Merge pull request #85 from BlaZe08-Dev/agent/gemini/V2-3b-audit`). [Decided]
- Work tip before this report: `bc8a297` (`docs: sync V2-3b, V2-3b-audit, ADR-0023 D1 amendment, and release checklist (DOC-SYNC-11)`). [Decided]

## What changed (by file)

1. `docs/PROJECT_STATE.md` (Section 0 only):
   - Recorded V2-3b (`2e5c21e`, ADR-0023 slice 2: migration `000009`, node and demand snapshots, `NodeSnapshot`, `make test-compat COMPAT_TAG=<tag>`; placement unchanged; 39 of 39 mutants killed) and V2-3b-audit (`07cecde`: **PASS with findings**). [Decided]
   - Copied both audit findings and their dispositions from `reports/gemini/V2-3b-audit.md` and the task spec: `F-V2-3b-audit-1` (`Makefile:161` unquoted `$(COMPAT_TAG)` shell injection, open and scheduled to be fixed in V2-3c, Part 0; orchestrator decision 2026-12-05 rating it Minor while the audit rated it Major) and `F-V2-3b-audit-2` (test coverage gaps in `NodeSnapshot`, closed by the audit's own probe tests merged in `07cecde`). [Decided]
   - Recorded `DOC-SYNC-10` (`5a63711`) and `V2-3b` (`2e5c21e`, audit `07cecde`) in the merged lists, updated `Next migration number: 000010`, and recorded that V2-3c (Claude, admission and unplaceable jobs) is owner-approved and not started (starts after DOC-SYNC-11 is merged). [Decided]
   - Updated the current baseline to `main` at `07cecde`: `make gate` `639/155/0` with `DB COVERAGE OK: 307` (explaining the `+2 PASS` and `+3 SKIP` / `+3 DB COVERAGE` difference from `637/152/0` and `304` on `2e5c21e` due to the 5 audit probe tests in `internal/storage/zz_audit_v23b_test.go` and `internal/storage/postgres/zz_audit_v23b_test.go`), plus V2-3b's `make test-db` `242/0/0`, `make test-security` `84/0/0`, `make test-outage CONFIRM=minicloud-postgres` `3/0/0`, and `make test-compat` passing for `v1.3.0` and `v1.2.0` on schema 9. [Decided]
2. `docs/adr/0023-resource-aware-placement.md`:
   - Appended Section 19 (`## 19. Amendment 2026-12-05: rollback target and the own-arm node (V2-3b decisions D1 and 1)`) after Section 18, recording Rollback target (D1), Section 15.1, Section 9.2 supersession, and the own-arm node orchestrator decision, each labelled `[Decided]` with its source. No other ADR text was changed. [Decided]
3. `docs/release/RELEASE_CHECKLIST.md`:
   - Added Step 1 item 3 (`Run schema compatibility check (when the schema version increased)`) for `make test-compat COMPAT_TAG=<latest release>`. [Proposed by the orchestrator; owner did not object]
4. `docs/agents/TASKS.md`:
   - Released V2-3b's shared touch-point holds (`Next migration number` -> `none`, next is `000010`; `internal/storage` -> `none`; `internal/storage/storagetest` -> `none`). [Decided]
   - Moved `V2-3b` from `Active` to `Done` (`merge commit 2e5c21e, audit merge commit 07cecde (PASS with findings); builder: Claude Code; auditor: Gemini`) and moved its detail block to `Done task details`. Did not add a `V2-3c` entry. [Decided]
5. `README.md`:
   - Updated only the living status line to `V2-3 in progress (slices a, b merged)`. [Decided]
6. `docs/roadmap.md`:
   - Updated only the V2-3 row to record `V2-3b` merged (`2e5c21e`, audit `07cecde`) and `V2-3c` (owner-approved, not started) to `V2-3e` planned. [Decided]

## Design decisions and deviations from the design doc

None. Docs-only sync task; all edits follow the task spec and source reports (`reports/claude/V2-3b.md` and `reports/gemini/V2-3b-audit.md`). [Decided]

## Diffs for ADR-0023 and RELEASE_CHECKLIST.md

```diff
diff --git a/docs/adr/0023-resource-aware-placement.md b/docs/adr/0023-resource-aware-placement.md
index fb02705..2cd0fd8 100644
--- a/docs/adr/0023-resource-aware-placement.md
+++ b/docs/adr/0023-resource-aware-placement.md
@@ -724,3 +724,10 @@ Every owner value is answered (Section 16; OV-4 and OV-14a to OV-14e on 2026-12-
 - An explicit value must be `10 s` to `1 h` and at least `2 ×` the interval.
 - Why: with a flat `60 s` default, a valid telemetry interval above `30 s` would stop the coordinator from starting after an upgrade.
 - Applied in `internal/config/config.go`, V2-3a merge `76083d2`.
+
+## 19. Amendment 2026-12-05: rollback target and the own-arm node (V2-3b decisions D1 and 1)
+
+- **Rollback target (D1) [Decided: owner decision D1, `reports/claude/V2-3b.md`]:** The rollback target is the latest release, not a fixed tag. The check is `make test-compat COMPAT_TAG=<tag>` (default: the latest release, `v1.3.0` on 2026-12-03). It builds `cmd/coordinator` and `cmd/migrate` at the tag in a throwaway worktree under `~/mc-mut-claude`. In a new schema of the builder's own test database, the old `migrate` brings the schema to the tag's version and this tree's `migrate` to 9. The old `migrate` is then run again and must apply nothing. The old coordinator must answer `GET /readyz` 200 and complete one submit-claim-commit. Skipped without `MINICLOUD_TEST_DATABASE_URL`; not part of `make test-db`. Executed in V2-3b for `v1.3.0` and `v1.2.0`: both pass.
+- **Section 15.1 [Decided: owner decision D1, `reports/claude/V2-3b.md`]:** The row `make test-compat-v120` (planned target) is replaced by `make test-compat COMPAT_TAG=<tag>` (default the latest release), run for the latest release and for `v1.2.0` once per slice that changes the schema. Implemented in V2-3b.
+- **Section 9.2 [Decided: V2-3b compat runs, `reports/claude/V2-3b.md`]:** The sentence "Starting the old binary on schema 9 is designed, not executed" is superseded by the result above. Section 9.2's text is unchanged.
+- **The own-arm node [Decided: orchestrator decision, 2026-12-05]:** Until V2-3c, a claim snapshots the worker's current node. From V2-3c, an own-arm claim snapshots the reservation's node (Section 5.4), with the node-changed revoke. Section 5.4's text is unchanged.
diff --git a/docs/release/RELEASE_CHECKLIST.md b/docs/release/RELEASE_CHECKLIST.md
index 70ccb75..b71e37b 100644
--- a/docs/release/RELEASE_CHECKLIST.md
+++ b/docs/release/RELEASE_CHECKLIST.md
@@ -29,6 +29,8 @@ This checklist documents the procedure for producing official MiniCloud releases
      make test-outage CONFIRM=minicloud-postgres                  # run last with every agent idle
      ```
    - `make gate` prints the top-level `PASS`/`SKIP`/`FAIL` counts; for the database targets, count top-level lines starting with `--- PASS`, `--- SKIP`, and `--- FAIL`.
+3. **Run schema compatibility check (when the schema version increased):**
+   - For a release whose schema version is higher than the latest released tag's, run `make test-compat COMPAT_TAG=<latest release>` (in the same subshell with an idle agent's `MINICLOUD_TEST_DATABASE_URL`) and record the result.
 
 ---
 
```

## Tests added

None (docs-only task). [Decided]

## Commands run + real output

- **Preflight & environment** (executed):
  - `worktree: /home/neelesh/MiniCloud-gemini`, `test DB: minicloud_gemini_test`, `preflight OK`, `go version go1.27.4 linux/amd64`.
- **`make test-docs`** (executed after all edits):
  ```
  go test ./tests/docs
  ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.673s
  ```
- **`make gate`** (executed on base `07cecde` and again after all edits; identical results):
  ```
  ok:     go version go1.27.4
  ok:     gofmt -l .
  ok:     go vet ./...
  ok:     go build ./...
  ok:     make test-docs
  ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
  ok:     DB COVERAGE OK: 307 database skips, each in exactly one target
  PASS 639 SKIP 155 FAIL 0
  GATE PASSED (155 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
  ```
  Difference from `637/152/0` (`DB COVERAGE OK: 304` on `2e5c21e`): `+2 PASS` (`internal/storage/zz_audit_v23b_test.go`) and `+3 SKIP` / `+3 DB COVERAGE` (`internal/storage/postgres/zz_audit_v23b_test.go`) from the five V2-3b-audit probe tests merged in `07cecde`. [Decided]
- **`git diff --stat origin/main`** (at `bc8a297`, before this report):
  ```
   README.md                                 |  2 +-
   docs/PROJECT_STATE.md                     |  8 ++++----
   docs/adr/0023-resource-aware-placement.md |  7 +++++++
   docs/agents/TASKS.md                      | 22 +++++++++++-----------
   docs/release/RELEASE_CHECKLIST.md         |  2 ++
   docs/roadmap.md                           |  2 +-
   6 files changed, 26 insertions(+), 17 deletions(-)
  ```

## Known gaps / TODOs

None. [Decided]

## Open questions for the orchestrator

None. [Decided]

## Security review

- **Assumptions challenged:**
  - *Did any edited documentation introduce broken paths, stale line numbers, nonexistent test names, `file:` URI schemes, or out-of-scope file changes?* Checked by `make test-docs` (exit 0, `0.673s`), `make gate` (exit 0, `PASS 639 SKIP 155 FAIL 0`, `DB COVERAGE OK: 307`), and `git diff --stat origin/main` (only the 6 owned files before this report). [Decided: executed]
  - *Are V2-3b-audit security findings accurately recorded without silent omission?* `F-V2-3b-audit-1` (`Makefile:161` unquoted `$(COMPAT_TAG)` shell injection, open for V2-3c Part 0) and `F-V2-3b-audit-2` (closed by merged audit probes) are both recorded in `docs/PROJECT_STATE.md` Section 0 with their exact dispositions. [Decided: confirmed by code reading]
- **Attacks tried:** Citation checker (`make test-docs`), full quality gate (`make gate`), and diff scope check (`git diff --stat origin/main`). [Decided: executed]
- **Not tested:** `make test-db`, `make test-security`, and `make test-outage` (not re-run; no code, SQL, or test files were modified). [Decided]
- **Findings:** None. [Decided]

---

## Fix round 1

Date: 2026-12-05. Work tip before this report update: `67307ea`. [Decided]

Note: the `[Decided: owner decision D1, reports/claude/V2-3b.md]` label shown in the earlier ADR-0023 diff above is the superseded one; `67307ea` replaces it as shown below. [Decided]

### Changes (diffs from `aaf0238` to `67307ea`)

1. **ADR-0023 Section 19 D1 decision labels (`docs/adr/0023-resource-aware-placement.md` lines 730–731):**

```diff
diff --git a/docs/adr/0023-resource-aware-placement.md b/docs/adr/0023-resource-aware-placement.md
index 2cd0fd8..4b0b23e 100644
--- a/docs/adr/0023-resource-aware-placement.md
+++ b/docs/adr/0023-resource-aware-placement.md
@@ -727,7 +727,7 @@ Every owner value is answered (Section 16; OV-4 and OV-14a to OV-14e on 2026-12-
 
 ## 19. Amendment 2026-12-05: rollback target and the own-arm node (V2-3b decisions D1 and 1)
 
-- **Rollback target (D1) [Decided: owner decision D1, `reports/claude/V2-3b.md`]:** The rollback target is the latest release, not a fixed tag. The check is `make test-compat COMPAT_TAG=<tag>` (default: the latest release, `v1.3.0` on 2026-12-03). It builds `cmd/coordinator` and `cmd/migrate` at the tag in a throwaway worktree under `~/mc-mut-claude`. In a new schema of the builder's own test database, the old `migrate` brings the schema to the tag's version and this tree's `migrate` to 9. The old `migrate` is then run again and must apply nothing. The old coordinator must answer `GET /readyz` 200 and complete one submit-claim-commit. Skipped without `MINICLOUD_TEST_DATABASE_URL`; not part of `make test-db`. Executed in V2-3b for `v1.3.0` and `v1.2.0`: both pass.
-- **Section 15.1 [Decided: owner decision D1, `reports/claude/V2-3b.md`]:** The row `make test-compat-v120` (planned target) is replaced by `make test-compat COMPAT_TAG=<tag>` (default the latest release), run for the latest release and for `v1.2.0` once per slice that changes the schema. Implemented in V2-3b.
+- **Rollback target (D1) [Decided: orchestrator decision D1 of the V2-3b task spec, not the owner's PV-01 decision D1; reports/claude/V2-3b.md]:** The rollback target is the latest release, not a fixed tag. The check is `make test-compat COMPAT_TAG=<tag>` (default: the latest release, `v1.3.0` on 2026-12-03). It builds `cmd/coordinator` and `cmd/migrate` at the tag in a throwaway worktree under `~/mc-mut-claude`. In a new schema of the builder's own test database, the old `migrate` brings the schema to the tag's version and this tree's `migrate` to 9. The old `migrate` is then run again and must apply nothing. The old coordinator must answer `GET /readyz` 200 and complete one submit-claim-commit. Skipped without `MINICLOUD_TEST_DATABASE_URL`; not part of `make test-db`. Executed in V2-3b for `v1.3.0` and `v1.2.0`: both pass.
+- **Section 15.1 [Decided: orchestrator decision D1 of the V2-3b task spec, not the owner's PV-01 decision D1; reports/claude/V2-3b.md]:** The row `make test-compat-v120` (planned target) is replaced by `make test-compat COMPAT_TAG=<tag>` (default the latest release), run for the latest release and for `v1.2.0` once per slice that changes the schema. Implemented in V2-3b.
 - **Section 9.2 [Decided: V2-3b compat runs, `reports/claude/V2-3b.md`]:** The sentence "Starting the old binary on schema 9 is designed, not executed" is superseded by the result above. Section 9.2's text is unchanged.
 - **The own-arm node [Decided: orchestrator decision, 2026-12-05]:** Until V2-3c, a claim snapshots the worker's current node. From V2-3c, an own-arm claim snapshots the reservation's node (Section 5.4), with the node-changed revoke. Section 5.4's text is unchanged.
```

2. **Removed stale V2-3c start clause (`docs/PROJECT_STATE.md` lines 9–10):**

```diff
diff --git a/docs/PROJECT_STATE.md b/docs/PROJECT_STATE.md
index 67bd904..5f0c430 100644
--- a/docs/PROJECT_STATE.md
+++ b/docs/PROJECT_STATE.md
@@ -9,2 +9,2 @@
-... and V2-3c (admission and unplaceable jobs) is owner-approved and not started (starts after DOC-SYNC-11 is merged).
-- **Current implementation task:** none active; V2-3c (Claude, admission and unplaceable jobs) is owner-approved and not started (starts after DOC-SYNC-11 is merged). ...
+... and V2-3c (admission and unplaceable jobs) is owner-approved and not started.
+- **Current implementation task:** none active; V2-3c (Claude, admission and unplaceable jobs) is owner-approved and not started. ...
```

### Verification (fix round 1)

- **`make test-docs`** (executed after fix1 edits):
  ```
  go test ./tests/docs
  ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.796s
  ```
- **`make gate`** (executed after fix1 edits):
  ```
  ok:     go version go1.27.4
  ok:     gofmt -l .
  ok:     go vet ./...
  ok:     go build ./...
  ok:     make test-docs
  ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
  ok:     DB COVERAGE OK: 307 database skips, each in exactly one target
  PASS 639 SKIP 155 FAIL 0
  GATE PASSED (155 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
  ```
