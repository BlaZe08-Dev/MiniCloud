Task: DOC-SYNC-3
Branch: agent/gemini/DOC-SYNC-3
Work tip (last commit before this report): 74c9856
Date: 2026-11-29

# DOC-SYNC-3 Final Report

## Changes Made (with sources checked)

1. `docs/agents/TASKS.md`:
   - Moved `REL-2` (PR #72, `588fcfd`), `V2-1a` (PR #77, `abd6190`; audit PR #78, `0c62e08`), `V2-1b` (PR #79, `e0abb28`; audit PR #80, `411ea09`), `V2-1c` (PR #81, `331c241`; audit PR #82, `612e0f3`), `DEV-HOOKS-1` (merge commit `448616e`, including flock serialization `b13d95f`), and `V2-1d` (PR #83, `872034c`; audit PR #84, `65246d9`) out of Active into Done, plus `V2-1-ADR` (PRs #73–#76) for completeness. Source: `git log --merges --oneline -n 15 origin/main`.
   - Updated the `V2-1` parent row and detail section to show `V2-1a` to `V2-1d` merged and `V2-1e` not started.
   - Added active row and detail section for `DEV-GOPIN-1` ("the quality gate refuses the wrong Go version (tooling only)", builder Claude Code, auditor owner review, branch `agent/claude/DEV-GOPIN-1`, in progress, owner-approved 2026-11-29, with owned files).
   - Updated `Next migration number` from `000007` to `000008` (`000007_node_capability_model.sql` merged in V2-1b PR #79).
   - Added `## Not started, not approved` with five `[Proposed]` items: (a) V2-1e node abuse tests (ADR-0022 sections 14.3 and 15); (b) V2-1d audit follow-ups F-AUDIT-1 and F-AUDIT-2 citing `reports/gemini/V2-1d-audit.md`; (c) flaky `TestLocalCore_MultiProcessIntegration` under load (passed 10/10 on rerun, `owner observation 2026-11-24`, since `reports/claude/DEV-HOOKS-1.md` does not mention it); (d) move to Go 1.27 (`reports/claude/V2-1d.md`, `reports/gemini/V2-1d-audit.md` Point 0, needs ADR-0009 amendment); (e) OD-23 measurement run (ADR-0022 section 16).

2. `docs/roadmap.md`:
   - Updated line 6 to state `v1.1.0` (`b55a1d8`), that `V2-0`, `V2-0b`, `V2-2`, and `V2-1a` to `V2-1d` are merged, and that `V2-1e` and later are planned.
   - Updated section 2a status sentence and the `V2-1` row the same way without changing scope or exit criteria.

3. `docs/PROJECT_STATE.md`:
   - Updated section 0 (`Current milestone` and `Current implementation task`) and section 1 (`Current Milestone`) to reflect `V2-1a` to `V2-1d` merged, `V2-1e` not started, `DEV-GOPIN-1` in progress, and `000008` as next migration number.

4. `CHANGELOG.md`:
   - Added `[Unreleased]` entries for `V2-1a`, `V2-1b` (migration `000007`), `V2-1c` (node API routes), `V2-1d` (worker node reporting with `MINICLOUD_NODE_REPORTING_ENABLED`, `MINICLOUD_NODE_STATE_DIR`, `MINICLOUD_NODE_TELEMETRY_INTERVAL`), and `DEV-HOOKS-1` (`make gate`, `scripts/gate.sh`, `flock` in `b13d95f`, `.claude/` hooks), matching `git log` and reports.

5. `docs/protocol.md` (section 7.6):
   - Clarified in `POST /v1/nodes/register` that `Retry-After` is floored to 1 s so `Retry-After: 0` waits 1 s (`internal/worker/node.go:30-31`, `internal/worker/node.go:145-151`).
   - Clarified in `POST /v1/nodes/{node_id}/telemetry` that the first report is sent right after attach, not after one interval (`internal/worker/node.go:236`).

## Verification (executed)

1. Go version:
```
go version go1.22.2 linux/amd64
```

2. `make test-docs`:
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/Minicloud/tests/docs	0.834s
```

3. `make gate`:
```
./scripts/gate.sh
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
PASS 574 SKIP 136 FAIL 0
```

4. `git log --merges --oneline -n 15 origin/main`:
```
65246d9 (origin/main, origin/HEAD, main) Merge pull request #84 from BlaZe08-Dev/agent/gemini/V2-1d-audit
872034c Merge pull request #83 from BlaZe08-Dev/agent/claude/V2-1d
448616e Merge branch 'agent/claude/setup-hooks'
612e0f3 Merge pull request #82 from BlaZe08-Dev/agent/gemini/V2-1c-audit
331c241 Merge pull request #81 from BlaZe08-Dev/agent/claude/V2-1c
411ea09 Merge pull request #80 from BlaZe08-Dev/agent/claude/V2-1b-audit
e0abb28 Merge pull request #79 from BlaZe08-Dev/agent/claude/V2-1b
0c62e08 Merge pull request #78 from BlaZe08-Dev/agent/gemini/V2-1a-audit
abd6190 Merge pull request #77 from BlaZe08-Dev/agent/claude/V2-1a
82c175a Merge pull request #76 from BlaZe08-Dev/agent/gemini/V2-1-ADR-audit2
291b7e6 Merge pull request #75 from BlaZe08-Dev/agent/claude/V2-1-ADR-fix3
17ba5c1 Merge pull request #74 from BlaZe08-Dev/agent/gemini/V2-1-ADR-audit
bce148d Merge pull request #73 from BlaZe08-Dev/agent/claude/V2-1-ADR
588fcfd Merge pull request #72 from BlaZe08-Dev/agent/gemini/REL-2
b55a1d8 (tag: v1.1.0) Merge pull request #71 from BlaZe08-Dev/agent/gemini/REL-1
```

5. `git diff --stat origin/main` (before report commit):
```
 CHANGELOG.md          |  7 +++++++
 docs/PROJECT_STATE.md |  6 +++---
 docs/agents/TASKS.md  | 41 ++++++++++++++++++++++++++++-------------
 docs/protocol.md      |  4 ++--
 docs/roadmap.md       |  6 +++---
 5 files changed, 43 insertions(+), 21 deletions(-)
```

## Stale Text Found in Out-of-Scope Files (not edited)

- `docs/post-v1/README.md:5`: states "Nothing in this directory is implemented." Smallest fix: change to note that V2-0, V2-0b, V2-2, and V2-1a to V2-1d are merged on `main`, and V2-1e onward remain design-only.
- `docs/post-v1/ROADMAP.md:3`: states "V2-0 and V2-0b are merged; every row after V2-0b is planned; none is implemented." Smallest fix: update to state V2-0, V2-0b, V2-2, and V2-1a to V2-1d are merged, and V2-1e onward are planned.
- `README.md:41`: states "V2-0 ... and V2-0b ... are merged; next milestone is V2-1. The post-V1 direction is design only and nothing in it is implemented". Smallest fix: update to state V2-2 and V2-1a to V2-1d are merged, and V2-1e is not started.

## Not Verified

- `make test-db` and `make test-outage` were not run (docs-only task; 136 skipped tests in `make gate` are the DB-gated tests when `MINICLOUD_TEST_DATABASE_URL` is unset).
