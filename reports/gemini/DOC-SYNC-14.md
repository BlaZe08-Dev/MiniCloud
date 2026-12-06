Task: DOC-SYNC-14 (docs sync after V2-3d2a and its audit)
Branch: agent/gemini/DOC-SYNC-14
Work tip (last commit before this report): 13a5614
Date: 2026-12-06

Base: `origin/main` at `dc3e033` (`Merge pull request #94 from BlaZe08-Dev/agent/gemini/V2-3d2a-audit`). Docs only; no `.go`, `.sql`, `Makefile`, script or test file was edited.

## Files changed and conventions used

- `docs/adr/0023-resource-aware-placement.md`: appended `## 22. Amendment 2026-12-06: V2-3d2a results` after Section 21, using the style of Sections 20 and 21 (bold lead, `[Decided: ...]` label, "Section X's text is unchanged", earlier sections and Status/Section 15 untouched). Recorded orchestrator decisions 1–9, builder ADR differences 1–7 (with Section 4.1 and 7.1 clarifications inside Section 22 itself, `[Decided: shipped in V2-3d2a, merge a9802eb, audit dc3e033]`), known behaviour `F-V2-3d2a-audit-1`, known gaps and open follow-ups, and scheduled test additions `F-V2-3d2a-audit-2`/`-3` (V2-3d2b fix round, not yet merged).
- `docs/protocol.md`: documented as `[Decided]` the `F-V2-3d2a-audit-1` case-folding/Unicode simple folding note in Section 2 (`json.DefaultOptionsV1()`), `POST /v1/jobs` `requirements` (shape, limits, two-pass decode errors, real 201 and error examples, and note that `V2-3d2b` is not yet shipped so demand jobs are held back) in Section 3.1, `GET /v1/jobs/{job_id}` `requirements` and `unplaceable` in Section 3.2, `DECLINED` attempt shape in Section 3.3, `checks_resources` in `GET /v1/workers` (Section 3.5) and `POST /v1/workers/register` (Section 4.1), poll `requirements` and `resource_check` in Section 6.2, `409 DECLINE_NOT_ALLOWED` in Section 6.3, and `POST /v1/jobs/{job_id}/attempts/{attempt_id}/decline` in Section 8.1.
- `docs/schema.md`: updated the `workers.checks_resources` bullet in Section 9 (where the field was already listed) to record that the register field and `GET /v1/workers` shipped in V2-3d2a and the worker half arrives in V2-3d2b.
- `docs/configuration.md`: left unchanged. It does not currently list `MINICLOUD_PLACEMENT_MAX_DECLINES` or any placement fields, and the task rule is not to invent new sections where nothing lists fields.
- `CHANGELOG.md`: added `[Unreleased]` `Added`, `Changed` (OV-12 edge), and `Fixed` (`MINICLOUD_PLACEMENT_MAX_DECLINES` wiring, `mc`/`sectest` used-attempts counts, and V2-3d1 Part 0 fixes) entries from the builder's V2-3d2a text, without V2-3d2b worker text.
- `docs/agents/TASKS.md`: moved `V2-3d2a` from `Active` to `Done` (PR #93 `a9802eb`, audit PR #94 `dc3e033`, PASS with findings) and `Done task details`, and released its holds (`internal/domain`, `internal/storage`, `internal/storage/storagetest`, `internal/api`, `internal/coordinator`, `cmd`) as "Released by V2-3d2a (merge commit `a9802eb`)". No V2-3d2b entry added.
- `docs/PROJECT_STATE.md`: updated current milestone, current implementation task (`V2-3d2b` in progress), current baseline on `dc3e033`, and known flakes (including `make test-db` + `make test-security` `AssignmentPassLockID` concurrency note); kept next migration number `000010` and earlier baselines.
- `README.md` and `docs/roadmap.md`: updated status lines only (`V2-3d2a` merged and audited 2026-12-06; `V2-3d2b` and `V2-3e` remain; split wording fixed).
- `docs/agents/handoffs/P4-22-evidence/investigation.md`: fixed two drifted line citations.

## Citations changed

Checked `docs/agents/handoffs/**/*.md` for `assignment.go:<line>` and `service.go:<line>` citations. Changed in `docs/agents/handoffs/P4-22-evidence/investigation.md`:
- Line 41: `internal/coordinator/assignment.go:245` -> `internal/coordinator/assignment.go:241` (code at line 241: `slog.Warn("assignment pass refresh failed", logsafe.Err(err))`)
- Line 54: `internal/coordinator/service.go:547` -> `internal/coordinator/service.go:586` (code at line 586: `slog.Warn("lease renewal rejected",`)

## Sources of numbers in `docs/PROJECT_STATE.md`

- `make gate` `765/220/0` (`DB COVERAGE OK: 558`), `make test-db` `337/0/0`, `make test-security` `84/0/0` (1 flake rerun of `TestFault_OutageRecovery_RateWindow/postgres`), `make test-compat` (`v1.3.0`, `v1.2.0`), 8 passing audit tests, 4 database tests, 1 count of 5 in `make test-db`, 18 of 20 audit mutants killed (2 survived), and `AssignmentPassLockID` concurrent-run observation: `reports/gemini/V2-3d2a-audit.md` (measured at work tip `a743e59`, identical code/tests to `dc3e033`).
- `make test-outage CONFIRM=minicloud-postgres` `3/0/0` (owner, on `0111376`), builder `make gate` `757/216/0` (`DB COVERAGE OK: 554`), `make test-db` `332/0/0`, `make test-security` `84/0/0`, 34 builder mutants + 4 fix-round mutants killed: `reports/claude/V2-3d2a.md`, `reports/claude/V2-3d2a-fix1.md`, and task brief `81_DOC-SYNC-14_gemini.md`.

## Commands run + real output

`make test-docs`:
```text
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.776s
```

`make gate`:
```text
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 558 database skips, each in exactly one target
PASS 765 SKIP 220 FAIL 0
-- tail of .gate.log
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.029s
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 558 database skips, each in exactly one target
GATE PASSED (220 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
GATE_EXIT=0
```

## Diff stat (`origin/main`..`13a5614` plus this report)

```text
 CHANGELOG.md                                       | 14 +++++
 README.md                                          |  2 +-
 docs/PROJECT_STATE.md                              |  8 +--
 docs/adr/0023-resource-aware-placement.md          | 17 ++++++
 docs/agents/TASKS.md                               | 24 ++++----
 .../handoffs/P4-22-evidence/investigation.md       |  4 +-
 docs/protocol.md                                   | 68 ++++++++++++++++++++--
 docs/roadmap.md                                    |  6 +-
 docs/schema.md                                     |  2 +-
 9 files changed, 118 insertions(+), 27 deletions(-)
```
Plus `reports/gemini/DOC-SYNC-14.md` committed alone.

## Open questions

- `docs/configuration.md` does not yet have a table row for `MINICLOUD_PLACEMENT_MAX_DECLINES` (or the other `MINICLOUD_PLACEMENT_*` / `MINICLOUD_RESOURCE_MEMORY_*` settings from V2-3a) or a route entry for `POST /v1/jobs/{id}/attempts/{attempt_id}/decline` in its summary; left untouched per "Do not invent new sections where nothing lists fields". Should a later doc-sync add the V2-3 settings rows to `docs/configuration.md`?
