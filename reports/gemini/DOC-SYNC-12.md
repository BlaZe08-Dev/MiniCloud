Task: DOC-SYNC-12 (docs sync after V2-3c and its audit)
Branch: agent/gemini/DOC-SYNC-12
Work tip (last commit before this report): ee58970
Date: 2026-12-05

# DOC-SYNC-12: Documentation Sync After V2-3c and Audit

Base commit: `1d16453` (`Merge pull request #88 from BlaZe08-Dev/agent/gemini/V2-3c-audit`). [Decided]

## Files Changed and Conventions Used

1. `docs/adr/0023-resource-aware-placement.md`: Appended `## 20. Amendment 2026-12-05: V2-3c results` after Section 19, matching Section 19's style (bold lead, `[Decided: ...]` label, "Section X's text is unchanged"). Recorded orchestrator decisions 1 to 4 (AM-12b, sweeper order without rotation, repository-held `PlacementSettings` D5, and own-arm claim of a reservation with `assigned_node_id` NULL) and the V2-3c known gaps from `reports/claude/V2-3c.md`. Sections 1 to 19 are unchanged.
2. `docs/adr/0017-assignment-round-robin.md`: Appended `## Amendment 2026-12-05 (V2-3c)` at the end with AM-1, AM-2, AM-7, and AM-10, adjusting the label to `[Decided: shipped in V2-3c, merge efcfb7b, audited]`. Original text is unchanged.
3. `docs/adr/0020-round-robin-real-slots.md`: Appended `## Amendment 2026-12-05 (V2-3c)` at the end with AM-6 (`[Decided: shipped in V2-3c, merge efcfb7b, audited]`). Original text is unchanged.
4. `docs/adr/0022-node-capability-model.md`: Appended `## 20. Amendment 2026-12-05: AM-3 and AM-9 from ADR-0023 (V2-3c)` at the end, following Section 19's numbered amendment convention. Original text is unchanged.
5. `docs/adr/0015-retry-policy-and-failure-classification.md`: Appended `## Amendment 2026-12-05 (V2-3c)` at the end with AM-11 (`[Decided: shipped in V2-3c, merge efcfb7b, audited]`). Original text is unchanged.
6. `docs/state-machine.md`: Appended `## Amendment 2026-12-05 (V2-3c)` at the end with AM-12 (unplaceable part, `[Decided: shipped in V2-3c, merge efcfb7b, audited]`). Original text is unchanged.
7. `docs/agents/TASKS.md`: Moved `V2-3c` from Active to Done (`PR #87, merge commit efcfb7b, audit PR #88, merge commit 1d16453 (PASS with findings); builder: Claude Code; auditor: Gemini`), released the `internal/storage` and `internal/storage/storagetest` holds (`Released by V2-3c (merge commit efcfb7b)`), and added no `V2-3d1` entry.
8. `docs/PROJECT_STATE.md`: Updated Current milestone, Current implementation task (`none active; V2-3d1 (decline in storage) is next, not started`), Merged since `v1.3.0` (adding V2-3c, `F-V2-3b-audit-1` fixed in V2-3c Part 0 `097a024`, and the `V2-3c` audit dispositions for `F-V2-3c-audit-1`, `F-V2-3c-audit-2`, and the Info note), and Current baseline (`main` at `1d16453`). Kept earlier baselines and `Next migration number: 000010`.
9. `README.md`: Updated the Living status & roadmap line to reflect V2-3 slices a, b, c merged and audited (`2026-12-05`) and V2-3d1, V2-3d2, V2-3e remaining.
10. `docs/roadmap.md`: Updated status lines in Sections 1 and 2a to reflect V2-3a to V2-3c merged and audited (`2026-12-05`) and V2-3d1, V2-3d2, V2-3e remaining.
11. `docs/configuration.md`: Left unchanged. Checked for `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT`, `MINICLOUD_PLACEMENT_DECLINE_COOLDOWN`, `MINICLOUD_ASSIGNMENT_BATCH_LIMIT`, and `MINICLOUD_RESOURCE_MEMORY_*`; none of them had "not called in production yet" or similar text in `docs/configuration.md`.

## Sources for Numbers in `docs/PROJECT_STATE.md`

- `make gate` `692/187/0` with `DB COVERAGE OK: 458` (`main` at `1d16453`): `reports/gemini/V2-3c-audit.md` ("Commands run and counts", "After probes (`510f077`)") and `~/Downloads/72_DOC-SYNC-12_gemini.md` (Change 4); also verified by running `make gate` on this branch.
- `make test-db` `292/0/0`: `reports/gemini/V2-3c-audit.md` ("Commands run and counts", "After probes (`510f077`)") and `~/Downloads/72_DOC-SYNC-12_gemini.md` (Change 4).
- `make test-security` `84/0/0`: `reports/claude/V2-3c.md` ("Commands run + real output"), `reports/gemini/V2-3c-audit.md` ("Commands run and counts"), and `~/Downloads/72_DOC-SYNC-12_gemini.md` (Change 4).
- `make test-outage CONFIRM=minicloud-postgres` `3/0/0`: `~/Downloads/72_DOC-SYNC-12_gemini.md` (Change 4, owner run on `b6b489d`, identical to `efcfb7b`).
- `make test-compat` passes for `v1.3.0` and `v1.2.0` on schema `9`: `reports/claude/V2-3c.md` ("Commands run + real output"), `reports/gemini/V2-3c-audit.md` ("Commands run and counts"), and `~/Downloads/72_DOC-SYNC-12_gemini.md` (Change 4).
- `36 of 36` builder mutants killed: `reports/claude/V2-3c.md` ("Mutation proof").
- `17 of 17` audit mutants killed: `reports/gemini/V2-3c-audit.md` ("Mutants").
- Next migration number `000010`: `docs/PROJECT_STATE.md` and `~/Downloads/72_DOC-SYNC-12_gemini.md` (Change 4).

## Commands Run and Real Output

`make test-docs`:
```text
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.673s
```

`env -u MINICLOUD_TEST_DATABASE_URL make gate`:
```text
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.673s
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 458 database skips, each in exactly one target
PASS 692 SKIP 187 FAIL 0
-- tail of .gate.log
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.028s
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 458 database skips, each in exactly one target
GATE PASSED (187 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

## Diff Stat (`git diff --stat origin/main...ee58970`)

```text
 README.md                                                |  2 +-
 docs/PROJECT_STATE.md                                    |  6 +++---
 docs/adr/0015-retry-policy-and-failure-classification.md |  6 ++++++
 docs/adr/0017-assignment-round-robin.md                  |  9 +++++++++
 docs/adr/0020-round-robin-real-slots.md                  |  6 ++++++
 docs/adr/0022-node-capability-model.md                   |  7 +++++++
 docs/adr/0023-resource-aware-placement.md                |  8 ++++++++
 docs/agents/TASKS.md                                     | 12 +++---------
 docs/roadmap.md                                          |  6 +++---
 docs/state-machine.md                                    |  6 ++++++
 10 files changed, 52 insertions(+), 16 deletions(-)
```

## Open Questions

None.
