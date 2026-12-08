Task: AGENTS-1
Branch: agent/gemini/AGENTS-1
Work tip (last commit before this report): 00985d3
Date: 2026-12-08

# Handoff AGENTS-1
Branch / last commit: `agent/gemini/AGENTS-1` / `00985d3` (`docs(agents): add claude2 and parallel work rules (AGENTS-1)`)
What changed (by package):
- `AGENTS.md`:
  - Section 5 (Environment): added `~/MiniCloud-claude2` to the worktrees list and `minicloud_claude2_test` to the per-worktree test databases list; added subsection `### Heavy runs (one at a time)` (`Decided: orchestrator, 2026-12-08`) requiring `flock ~/.minicloud-heavy.lock <command>` for heavy runs (`make test-db`, `make test-security`, `make test-stress`, `make test-compat`, `make bench`, `make bench-db`, `go test` with `-count` above 20, timing measurements), listing non-heavy commands, forbidding lock deletion/bypass, and keeping `make test-outage` owner-only with all agents idle.
  - Section 7 (Who builds what & step 1): updated to document the two independent Claude Code agents (`claude` in `~/MiniCloud-claude`, `agent/claude/<id>`, `reports/claude/`; `claude2` in `~/MiniCloud-claude2`, `agent/claude2/<id>`, `reports/claude2/`), each assigned a different file area with one task owning a file at a time; Gemini audits by default, or the orchestrator may name the other Claude agent for a test-only or docs-only task; the builder never audits its own task. Added the parallel `docs/agents/TASKS.md` rule in step 1 (append new rows/entries only at the end of a table/section, never reorder or reflow, keep both sides on merge conflict).
  - Section 9 (Per-worktree test database): added `minicloud_claude2_test` (`~/MiniCloud-claude2`) to the names list and idempotent `CREATE DATABASE` SQL block, and noted in one line that the `.env` update and preflight commands already work for any agent (`claude`, `claude2`, `gemini`).
- `CLAUDE.md`: checked (`8` lines, navigation only pointing to `AGENTS.md`); no change needed for a second Claude worktree.
- `docs/agents/TASKS.md`:
  - Added the `AGENTS-1` row and entry at the end of `## Active`.
  - Verified `FLAKY-4` merged in `2411342` (`Merge branch 'agent/claude/FLAKY-4'`); added its row at the end of `## Done` and replaced the stale `[Owner-approved 2026-12-03, queued, not started] FLAKY-4` line in `## Not started, not approved` with a `[Done by FLAKY-4, merge commit 2411342; see Done table]` pointer.

Design decisions and deviations from the design doc (with reasons):
- None. All rules follow the orchestrator's `111_AGENTS-1_gemini.md` spec (Decided: owner/orchestrator, 2026-12-08).

Tests added (name, file, what property it guards, mutation proof):
- None (docs-only task).

Commands run + real output (gofmt, vet, build, test-docs, test -race counts, test-db):
- Preflight:
  `worktree: /home/neelesh/MiniCloud-gemini`, `test DB: minicloud_gemini_test`, `preflight OK`
- `git log --oneline --grep FLAKY-4 -n 10`:
  `2411342 Merge branch 'agent/claude/FLAKY-4'`
- `make test-docs` (on `00985d3`):
  ```
  go test ./tests/docs
  ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.703s
  ```
- `make gate` (on `00985d3`):
  ```
  ./scripts/gate.sh
  ok:     go version go1.27.4
  ok:     gofmt -l .
  ok:     go vet ./...
  ok:     go build ./...
  ok:     make test-docs
  ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
  ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
  PASS 857 SKIP 239 FAIL 0
  DB COVERAGE OK: 660 database skips, each in exactly one target
  GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
  ```
- `make test-db`: not run (docs-only task; no Go or SQL changes).

Known gaps / TODOs:
- None.

Open questions for the orchestrator:
- None.

Security review (assumptions challenged, attacks tried, not tested, findings with evidence labels):
- Docs-only change; no code, SQL, or runtime behaviour changed (confirmed by code reading / `git diff --stat`: `AGENTS.md`, `docs/agents/TASKS.md`).
- Database preflight and `make gate` executed with `PASS 857 SKIP 239 FAIL 0` and `DB COVERAGE OK: 660` (executed).
