Task: REL-4
Branch: agent/gemini/REL-4
Work tip (last commit before this report): 9b4bf2c
Date: 2026-12-01

# Handoff REL-4

Branch / last commit: `agent/gemini/REL-4` / `9b4bf2c`

## What changed (by file, with source)

- `docs/PROJECT_STATE.md` (sections 0 and 1):
  - Updated section 0 heading date to `2026-12-01`.
  - Updated `Release` line to record `v1.2.0` (annotated tag `v1.2.0`, message `MiniCloud v1.2.0: minor release`, commit `ab7c9217cbb39de0965d60208e821d4e973cd059`, REL-3 merge `1f32a25`, audit merge `ab7c921`, date `2026-12-01`, release page `https://github.com/BlaZe08-Dev/MiniCloud/releases/tag/v1.2.0`, assets `minicloud-v1.2.0-linux-amd64.tar.gz` at `13737069` bytes with SHA-256 `faeb3d3559e804a8696ef06a702a31036f84b76937be2a1eb8a2f6abebdc91e6` and `SHA256SUMS.txt` at `102` bytes, build flags `go1.27.4`, `CGO_ENABLED=0`, `-trimpath`, `-ldflags "-s -w -X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=v1.2.0"` with only `worker` carrying the version string, and owner gate counts on `ab7c921`).
  - Kept the full `v1.1.0` text as `Historical release (v1.1.0)` before `Historical release (v1.0.0)`.
  - Updated `Current milestone` to `v1.2.0` released, next `DOC-HARDEN-1` (owner-approved 2026-12-01, docs only, starts after REL-4 merges), then `V2-3` (blocked on its ADR and owner answers OD-21, OD-22, OD-24, D-1), keeping the V2-1 slice list.
  - Updated `Current implementation task` to `REL-4` and added `REL-3 (merge commit 1f32a25, audit merge commit ab7c921)` to the merged list.
  - Added `Current baseline` entry for `main` at `ab7c921` (`v1.2.0`) with both top-level and subtest counts from the owner logs (`/tmp/rel-race.log`, `/tmp/rel-db.log`, `/tmp/rel-sec.log`, `/tmp/rel-outage.log`), plus the `agent/gemini/REL-4` branch counts (`make gate` 599/142/0, `make test-db` 218/0/0, `make test-security` 84/0/0).
  - Updated section 1 `Current Milestone` and `Release` to match section 0.
- `README.md`:
  - Updated release badge (line 13) from `v1.1.0` to `v1.2.0` (URL, badge text, alt text).
  - Updated `Current release` table row to `v1.2.0 · pre-production`.
  - Updated `Status` section `Release` bullet to `v1.2.0` (tag `v1.2.0`, `2026-12-01`, commit `ab7c921`), keeping the `v1.2.0` summary wording and links to `CHANGELOG.md` and `docs/release/v1.2.0-notes.md`, and removed the `Prepared, not yet released` bullet.
  - Added three rows to the Settings table before `MINICLOUD_NODE_TELEMETRY_INTERVAL`, verified against `internal/config/config.go`, `internal/platform/nodeid.go`, `internal/coordinator/nodes.go`, `internal/api/handlers.go`, `internal/config/node_config_test.go`, and `internal/api/nodes_test.go`:
    - `MINICLOUD_NODE_REPORTING_ENABLED` (default `false`, Worker, `getStrictBoolEnv`)
    - `MINICLOUD_NODE_STATE_DIR` (default `""` / `~/.minicloud`, Worker, absolute + `0700`, ignored with a warning when reporting is off)
    - `MINICLOUD_NODE_MAX_COUNT` (default `10000`, Coordinator, soft ceiling, HTTP 429 `NODE_LIMIT_REACHED` without `Retry-After` for new node IDs at ceiling, existing nodes still register and report telemetry, citing `TestAPI_RegisterNode_NodeLimitReached`)
- `docs/roadmap.md`:
  - Line 6: replaced `` `v1.2.0` is prepared (REL-3) and not yet tagged. `` with `` `v1.2.0` is released (tag on `ab7c921`, 2026-12-01). ``
- `docs/release/v1.2.0-notes.md`:
  - Line 40: replaced raw U+2028 and U+2029 characters with literal `\u2028` and `\u2029` using `sed`.
- `docs/agents/TASKS.md`:
  - Moved `REL-3` from Active to Done (`done: merge commit 1f32a25, audit merge commit ab7c921; released as v1.2.0 (tag on ab7c921, 2026-12-01)`) and updated the `Done task details` move note.
  - Added `REL-4` to Active (`in progress (owner-approved 2026-11-30)`, auditor `orchestrator review`) and removed the `Planned` REL-4 bullet.

## Design decisions and deviations from the design doc

None. Docs-only release recording task. All facts were verified by command execution before writing.

## Tests added

None (docs-only task; no `.go` files edited).

## Commands run + real output

### Preflight and setup (executed)
```text
worktree: /home/neelesh/MiniCloud-gemini
test URL: postgres://***@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable
test DB:  minicloud_gemini_test
preflight OK
ok:     go version go1.27.4
```

### Verify 1: Tag and commit (executed)
```text
$ git cat-file -p v1.2.0 | head -5
object ab7c9217cbb39de0965d60208e821d4e973cd059
type commit
tag v1.2.0
tagger BlaZe08-Dev <205468883+BlaZe08-Dev@users.noreply.github.com> 1796128505 +0530

$ git rev-list -n1 v1.2.0
ab7c9217cbb39de0965d60208e821d4e973cd059
```

### Verify 2: Published release assets (executed)
```text
$ rm -rf /tmp/rel4-check && gh release download v1.2.0 -D /tmp/rel4-check && (cd /tmp/rel4-check && sha256sum -c SHA256SUMS.txt && stat -c '%n %s' *)
minicloud-v1.2.0-linux-amd64.tar.gz: OK
minicloud-v1.2.0-linux-amd64.tar.gz 13737069
SHA256SUMS.txt 102
```

### Verify 3 & 4: `make test-docs` and `make gate` after final edits (executed)
```text
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.612s

$ make gate > /tmp/rel4-gate-final.log 2>&1 && tail -15 /tmp/rel4-gate-final.log
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
PASS 599 SKIP 142 FAIL 0
-- tail of .gate.log
--- PASS: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot (0.02s)
    --- PASS: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/memory (0.02s)
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.038s
GATE PASSED (142 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

### Verify 5: `make test-db` and `make test-security` on `minicloud_gemini_test` (executed)
```text
test-db: PASS 218 SKIP 0 FAIL 0
test-sec: PASS 84 SKIP 0 FAIL 0
```
(`make test-outage` not run, per task spec.)

### Owner logs subtest counts (executed)
```text
/tmp/rel-race.log: PASS 1693 SKIP 263 FAIL 0
/tmp/rel-db.log: PASS 450 SKIP 0 FAIL 0
/tmp/rel-sec.log: PASS 240 SKIP 0 FAIL 0
/tmp/rel-outage.log: PASS 4 SKIP 0 FAIL 0
```

### Verify 6: U+2028/U+2029 check on `docs/release/v1.2.0-notes.md` (executed)
```text
$ grep -cP '\x{2028}|\x{2029}' docs/release/v1.2.0-notes.md
0
```

### Verify 7: Merge commits on `origin/main` (executed)
```text
$ git log --merges --oneline origin/main | head -20
ab7c921 Merge branch 'agent/gemini/REL-3-audit'
1f32a25 Merge branch 'agent/claude/REL-3'
c3ffd72 Merge branch 'agent/gemini/NODE-HARDEN-audit'
35a1439 Merge branch 'agent/claude/NODE-HARDEN'
67aaf49 Merge branch 'agent/gemini/GO-127-audit'
0510405 Merge branch 'agent/claude/GO-127'
c8cb10e Merge branch 'agent/claude/MOD-PATH'
5aa4b5c Merge branch 'agent/gemini/V2-OD23-audit'
5e59429 Merge branch 'agent/claude/V2-OD23'
e54a83f Merge branch 'agent/gemini/DOC-SYNC-4'
f71b488 Merge branch 'agent/gemini/V2-1e-audit'
43a1f3c Merge branch 'agent/claude/V2-1e'
6109c02 Merge branch 'agent/gemini/DOC-SYNC-3'
bd3dee0 Merge branch 'agent/claude/DEV-GOPIN-1'
65246d9 Merge pull request #84 from BlaZe08-Dev/agent/gemini/V2-1d-audit
872034c Merge pull request #83 from BlaZe08-Dev/agent/claude/V2-1d
448616e Merge branch 'agent/claude/setup-hooks'
612e0f3 Merge pull request #82 from BlaZe08-Dev/agent/gemini/V2-1c-audit
331c241 Merge pull request #81 from BlaZe08-Dev/agent/claude/V2-1c
411ea09 Merge pull request #80 from BlaZe08-Dev/agent/claude/V2-1b-audit
```

### Verify 8: Diff stat against `origin/main` (executed)
```text
$ git diff --stat origin/main
 README.md                    | 10 ++++++----
 docs/PROJECT_STATE.md        | 15 ++++++++-------
 docs/agents/TASKS.md         | 21 ++++++++++++---------
 docs/release/v1.2.0-notes.md |  2 +-
 docs/roadmap.md              |  2 +-
 5 files changed, 28 insertions(+), 22 deletions(-)
```

## Known gaps / TODOs / Stale text found elsewhere

- `docs/PROJECT_STATE.md` line 12 (in section 0, under V1.0.x maintenance list, outside the items assigned to REL-4) still says: `Also observed by PV-01: the worker registers with a hard-coded "version": "v0.1.0".` That was fixed in `V1x-03` (PR #70, `internal/version`). Smallest fix (not applied here): mark it resolved in `V1x-03` or remove that sentence from the maintenance list.

## Open questions for the orchestrator

None.

## Security review

- **Assumptions challenged:**
  - Verified that the `v1.2.0` release tarball downloaded from GitHub matches the published `SHA256SUMS.txt` (`sha256sum -c` passed, **executed**).
  - Verified that the three new `README.md` settings rows (`MINICLOUD_NODE_REPORTING_ENABLED`, `MINICLOUD_NODE_STATE_DIR`, `MINICLOUD_NODE_MAX_COUNT`) match `internal/config/config.go`, `internal/platform/nodeid.go`, `internal/coordinator/nodes.go`, `internal/api/handlers.go`, and their unit/API tests (`TestConfig_NodeReportingEnabled_StrictParse`, `TestConfig_NodeStateDir_MustBeAbsolute`, `TestConfig_NodeMaxCount_Validation`, `TestAPI_RegisterNode_NodeLimitReached`) (**confirmed by code reading**).
  - Verified that no raw U+2028/U+2029 characters remain in `docs/release/v1.2.0-notes.md` (`grep -cP` returned `0`, **executed**).
- **Attacks tried / not applicable:** Docs-only task; no code or runtime boundary modified. `make test-security` (84/0/0, **executed**) and `make test-docs` (0.612s, **executed**) pass on `agent/gemini/REL-4`.
- **Not tested:** `make test-outage` (excluded per task spec).
- **Findings:** None.
