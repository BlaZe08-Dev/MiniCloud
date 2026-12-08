Task: DOC-SYNC-19
Branch: agent/gemini/DOC-SYNC-19
Work tip (last commit before this report): 4252510
Date: 2026-12-08

# Handoff DOC-SYNC-19

Branch / last commit: `agent/gemini/DOC-SYNC-19` / `4252510` (work tip before this report)

What changed (docs only):
- `AGENTS.md`: removed `claude2` references (worktree `~/MiniCloud-claude2`, test database `minicloud_claude2_test` and its `CREATE DATABASE` SQL, the two-Claude-agents sentence in section 7, and the "other Claude agent may audit" rule), recording the dated owner decision (`2026-12-08`). Kept the "Heavy runs (one at a time)" subsection (adding "Take the lock per command, never around a batch or a script", Decided: orchestrator, 2026-12-08) and the `TASKS.md` append-at-the-end rule.
- `docs/configuration.md`: updated the `MINICLOUD_ASSIGNMENT_INTERVAL` row to note that with RR-WAKE the loop also runs when a worker slot frees, so the interval now matters mainly as the fallback timer, citing ADR-0017's RR-WAKE amendment (`AM-RR-WAKE`).
- `CHANGELOG.md` (`[Unreleased]`): added `Changed` entry for `round_robin` waking on freed worker slots (RR-WAKE, PR #125 `a970e4c`, audit PR #126 `a3e88b1`) and `Fixed (tests)` entry for `Pdeathsig` in `sectest.StartProc`, the six timing-sensitive tests, and `F-FLAKY-5-audit-1` (TEST-HYGIENE-1, PR #127 `d1a837a`, audit PR #128 `01f06ec`).
- `docs/PROJECT_STATE.md`: recorded `RR-WAKE` (with the `v1.4.0` -> Gemini audit numbers and 200 ms `IdlePollInterval` remaining gap) and `TEST-HYGIENE-1` as done and audited; updated the post-release queue (`WORKER-REPOLL` next, follow-ups `F-TH1-audit-1` and `F-TH1-audit-3`, `C4 part 2`, `V2-4` owner decision, `V3`); recorded the return to one Claude Code builder plus Gemini; updated the current baseline (`01f06ec`) and merged PR list.
- `docs/roadmap.md`: updated the post-release queue in Section 1 to reflect `RR-WAKE` and `TEST-HYGIENE-1` done/audited, `WORKER-REPOLL` next, and the follow-up queue (`F-TH1-audit-1`, `F-TH1-audit-3`, `C4 part 2`, `V2-4` owner decision, `V3`).
- `docs/agents/TASKS.md`: moved `AGENTS-1` (PR #124 `5f9d133`), `RR-WAKE` (PR #125 `a970e4c`), `RR-WAKE-audit` (PR #126 `a3e88b1`), `TEST-HYGIENE-1` (PR #127 `d1a837a`), and `TEST-HYGIENE-1-audit` (PR #128 `01f06ec`) to `Done`; added the `DOC-SYNC-19` row and entry at the end of `Active`.
- `docs/release/v1.4.0-notes.md`: untouched.

Design decisions and deviations from the design doc (with reasons):
- None. All changes record decided facts and existing ADR/audit/report contents.

Tests added:
- None (docs-only task).

Commands run + real output:
- `make test-docs`:
```text
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.721s
```
- `make gate`:
```text
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 868 SKIP 239 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.034s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 660 database skips, each in exactly one target
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

Known gaps / TODOs:
- None.

Open questions for the orchestrator:
- None.

Security review:
- Docs-only change; no code, configuration defaults, or test assertions modified. `make test-docs` (`TestCitations`) and `make gate` executed with 0 failures.
