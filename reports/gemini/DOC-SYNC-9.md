Task: DOC-SYNC-9
Branch: agent/gemini/DOC-SYNC-9
Work tip (last commit before this report): 8050ca3
Date: 2026-12-03

# Handoff DOC-SYNC-9

Branch / last commit: `agent/gemini/DOC-SYNC-9` / `8050ca3`

What changed (by package):
- `docs/agents/TASKS.md`:
  - Moved `DOC-SYNC-8` (`accb26b`) and `GATE-2` (`8b03e51`, orchestrator review: no audit) from Active to Done, and added `V2-3-INPUTS` (`2d3f2fd`, Gemini, orchestrator review) to Done.
  - Updated Active to list `V2-3-ADR` (Claude Code, auditor Gemini, in progress: drafted, fix round 1 applies 2026-12-03 owner answers) and `DOC-SYNC-9`.
  - Removed the `V2-3 ADR (...; draft next)` bullet from "Not started, not approved".
- `docs/PROJECT_STATE.md` (sections 0 and 1):
  - Updated the current milestone and current implementation task to `DOC-SYNC-9` and `V2-3-ADR` (in progress).
  - Added `DOC-SYNC-8` (`accb26b`), `GATE-2` (`8b03e51`), and `V2-3-INPUTS` (`2d3f2fd`) to the "Merged since `v1.2.0`" and "Merged since `v1.1.0`" lists.
  - Added a new first baseline entry at `2d3f2fd` with the owner's gate (`PASS 601 SKIP 144 FAIL 0`, `ok: DB COVERAGE OK: 265 database skips, each in exactly one target`), `make test-db` (`227/0/0`), and `make test-security` (`84/0/0`).
- `docs/release/v1.2.0-notes.md`:
  - Appended `## Correction (2026-12-03)` without modifying any published text, clarifying that in the default local-only configuration `GET /v1/workers` includes `node_id` on every worker (`null` when no node is reported) and omits it only when the coordinator is not local-only, citing `internal/api/handlers.go` (`workerWithNodeID`, tag `` `json:"node_id"` `` without `omitempty`) and pasting the live `curl` output.

Design decisions and deviations from the design doc (with reasons):
- None. In `docs/agents/TASKS.md` and `docs/PROJECT_STATE.md`, the in-progress ADR is referred to as `V2-3-ADR` rather than `ADR-0023` because `TestCitations/RuleE_ADRCitations` fails if `ADR-0023` is cited before `docs/adr/0023-*.md` exists on `main`.

Tests added (name, file, what property it guards, mutation proof):
- None (docs-only task).

Commands run + real output (gofmt, vet, build, test-docs, test -race counts, test-db):

1. `git log --merges --oneline origin/main | head -8`:
```text
2d3f2fd Merge branch 'agent/gemini/V2-3-INPUTS'
8b03e51 Merge branch 'agent/claude/GATE-2'
accb26b Merge branch 'agent/gemini/DOC-SYNC-8'
0d78974 Merge branch 'agent/gemini/C3b-audit'
3434d1d Merge branch 'agent/claude/C3b'
c844a4b Merge branch 'agent/gemini/C3-audit'
9d62e3e Merge branch 'agent/claude/C3'
f8d96c2 Merge branch 'agent/gemini/DOC-SYNC-7'
```

2. Live `curl` against a local in-memory coordinator (`MINICLOUD_STORAGE_DRIVER=memory MINICLOUD_HTTP_ADDR=127.0.0.1:18080 go run ./cmd/coordinator`):
```text
{"heartbeat_interval_seconds":2,"status":"REGISTERED"}

{"workers":[{"id":"wk-test-1","version":"","status":"HEALTHY","total_slots":1,"available_slots":1,"supported_tasks":["echo"],"last_heartbeat_at":"2026-12-03T04:41:38.499978775Z","registered_at":"2026-12-03T04:41:38.499978775Z","executes_concurrently":false,"node_id":null}]}
```

3. `make test-docs` and `make gate`:
```text
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.766s
make gate exit: 0
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 265 database skips, each in exactly one target
PASS 601 SKIP 144 FAIL 0
-- tail of .gate.log
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.038s
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 265 database skips, each in exactly one target
GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

4. `git diff --stat origin/main`:
```text
 docs/PROJECT_STATE.md        |  8 ++++----
 docs/agents/TASKS.md         | 19 ++++++++++---------
 docs/release/v1.2.0-notes.md |  7 +++++++
 3 files changed, 21 insertions(+), 13 deletions(-)
```

Known gaps / TODOs:
- None.

Open questions for the orchestrator:
- None.

Security review (assumptions challenged, attacks tried, not tested, findings with evidence labels):
- **Confirmed by code reading:** `internal/api/handlers.go:344-373` (`workerWithNodeID` with `NodeID *string` tagged `` `json:"node_id"` `` without `omitempty`) renders `"node_id":null` for local-only workers without a node, and omits `node_id` when `h.localOnly` is false.
- **Executed:** Live `curl` against local in-memory coordinator on `127.0.0.1:18080` confirmed `"node_id":null` in `GET /v1/workers` after registering a worker without `node_id`; `make test-docs` and `make gate` passed.
- **Not tested:** `make test-db` and `make test-security` (docs-only task; no Go or SQL files modified).
- **Findings:** None.
