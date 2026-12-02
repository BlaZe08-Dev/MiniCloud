Task: DOC-SYNC-8
Branch: agent/gemini/DOC-SYNC-8
Work tip (last commit before this report): 813d6ab2cea2c1e686af90692b9571028cc3ea42
Date: 2026-12-03

# Handoff DOC-SYNC-8

Branch / last commit: `agent/gemini/DOC-SYNC-8` / `813d6ab2cea2c1e686af90692b9571028cc3ea42` (base: `origin/main` at `0d78974`)

## What changed (by file)

- `AGENTS.md` (DA2-06, DA2-07, DA2-08 lines only): updated ADR range to `0001–0022`, post-V1 direction to `V2 partly implemented; V2-3+, V3, V4 design only`, and `make test-db` URL rule to the GATE-1 rule (`MINICLOUD_TEST_DATABASE_URL` resolved from exported env, then make variable, then `.env`, refusing `minicloud_test` unless `ALLOW_SHARED_DB=1`).
- `docs/protocol.md` (DA2-12, DA2-13, DA2-14):
  - DA2-13: replaced stale `internal/api/handlers.go:267` with `internal/api/handlers.go` func `HandleCancelJob`.
  - DA2-12: updated `GET /v1/workers` response example and `POST /v1/workers/register` request example to use `"id"` instead of `"worker_id"`, and added `supported_tasks`, `executes_concurrently`, and `node_id` (with local-only note) to the `GET /v1/workers` example.
  - DA2-14: cross-referenced section 1's C3/OD-27 request body rules in section 7 (`Node Routes`).
- `docs/adr/0004-version-boundaries-and-compatibility.md` (status lines only, DA2-37): marked C1 (`6dd1cc8`), C3 (`9d62e3e`), and C3b (`3434d1d`) amendments as `Accepted` and removed `[Proposed until merged]`.
- `docs/security/findings.md` (DA2-35, DA2-36): dropped `[Proposed until merged]` on `SEC-038` and `SEC-039` (citing `9d62e3e`) and `SEC-071` (citing `3434d1d`); replaced stale `internal/api/handlers.go:251` in `SEC-069` with `internal/api/handlers.go` func `HandleListAttempts`.
- `docs/post-v1/OPEN_DECISIONS.md` (DA2-29 + V2-3 owner answers): recorded 2026-12-03 owner answers for `OD-21`, `OD-22`, and `OD-24`; added `Implemented by C3 (9d62e3e); invalid UTF-8 on submit by C3b (3434d1d)` to `OD-27` (leaving "By slice" unchanged).
- `docs/agents/TASKS.md`: moved `DOC-SYNC-7` (`f8d96c2`), `C3` (`9d62e3e`, audit `c844a4b`), and `C3b` (`3434d1d`, audit `0d78974`, noting the owner-approved abuse-test scope extension for `TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho`) to Done; removed the old `C3` entry under "Not started, not approved"; set Active to `DOC-SYNC-8` and `GATE-2`; added `V2-3 ADR` under "Not started, not approved".
- `docs/PROJECT_STATE.md` (sections 0 and 1): updated current tasks (`DOC-SYNC-8` and `GATE-2`), merged-since-`v1.2.0` list (`DOC-SYNC-7`, `C3`, `C3b`), new first baseline (`0d78974`, `make gate` `601/144/0`, `make test-db` `227/0/0`, `make test-security` `84/0/0`), and next milestone (`V2-3`).
- `docs/roadmap.md` and `docs/post-v1/ROADMAP.md` (DA2-21, DA2-24 + V2-3): updated V2 gate row to show `C1` (`6dd1cc8`), `C3` (`9d62e3e`), and `C3b` (`3434d1d`) done; updated `V2-3` row to note owner inputs (`OD-21`, `OD-22`, `OD-24`) answered 2026-12-03 and ADR next.

## Design decisions and deviations from the design doc (with reasons)

None. Docs-only sync task; no `.go`, `.sql`, `Makefile`, `scripts/`, `tests/*.list`, or `docs/testing-postgres.md` files touched.

## Tests added (name, file, what property it guards, mutation proof)

None (docs-only task).

## Verification of the 13 deferred DA2 IDs (executed)

| ID | Status | Command & real output |
|---|---|---|
| DA2-06 | Fixed | `ls docs/adr/ \| wc -l && ls docs/adr/ \| tail -3` -> `22`, `0020-round-robin-real-slots.md`, `0021-benchmark-harness.md`, `0022-node-capability-model.md` |
| DA2-07 | Fixed | `git log --merges --oneline origin/main \| head -12` -> V2-0, V2-0b, V2-1, V2-2, C1, C3, C3b merged |
| DA2-08 | Fixed | `grep -n "RESOLVE_DB_URL =" Makefile` -> `80:RESOLVE_DB_URL = ALLOW_SHARED_DB="$${ALLOW_SHARED_DB:-$(ALLOW_SHARED_DB)}" tests/require-own-db.sh $@ "$(MINICLOUD_TEST_DATABASE_URL)"` |
| DA2-12 | Fixed | `grep -n 'json:"' internal/domain/worker.go` -> `9: ID string \`json:"id"\``, `22: ExecutesConcurrently bool \`json:"executes_concurrently"\``, `27: NodeID *string \`json:"node_id,omitempty"\``; plus live `curl` below |
| DA2-13 | Fixed | `grep -n "func (h \*Handler) HandleCancelJob" internal/api/handlers.go` -> `323:func (h *Handler) HandleCancelJob(w http.ResponseWriter, r *http.Request) {` |
| DA2-14 | Fixed | `grep -n "Request Body Rules" docs/protocol.md` -> line `12` (added by C3/C3b); section 7 line `581` now cross-references section 1 |
| DA2-21 | Fixed | `git log --merges --oneline origin/main \| grep -E "6dd1cc8\|9d62e3e\|3434d1d"` -> `3434d1d` (C3b), `9d62e3e` (C3), `6dd1cc8` (C1) |
| DA2-24 | Fixed | Same as DA2-21 (`docs/post-v1/ROADMAP.md`) |
| DA2-29 | Fixed | `git log --merges --oneline origin/main \| grep -E "98ad488\|9d62e3e\|3434d1d"` -> `98ad488` (C3-PROBE), `9d62e3e` (C3), `3434d1d` (C3b) |
| DA2-31 | Already fixed by C3 | `grep -n "Executed" docs/security/test-plan.md` -> lines 104–108 all marked `**Executed** (C3)` on `0d78974` |
| DA2-35 | Fixed | C3 added `Fixed by C3 (OD-27) [Proposed until merged]` on `SEC-038`/`SEC-039`; DOC-SYNC-8 removed `[Proposed until merged]` and cited `9d62e3e` (and `3434d1d` on `SEC-071`) |
| DA2-36 | Fixed | `grep -n "func (h \*Handler) HandleListAttempts" internal/api/handlers.go` -> `271:func (h *Handler) HandleListAttempts(w http.ResponseWriter, r *http.Request) {` |
| DA2-37 | Fixed | `git log --merges --oneline origin/main \| grep -E "6dd1cc8\|9d62e3e\|3434d1d"` -> `6dd1cc8` (C1), `9d62e3e` (C3), `3434d1d` (C3b) |

### DA2-12 live `curl` output (executed against local in-memory coordinator on `127.0.0.1:18089`)

```text
=== POST /v1/workers/register ===
{"heartbeat_interval_seconds":2,"status":"REGISTERED"}

=== GET /v1/workers ===
{"workers":[{"id":"worker-1","version":"v0.1.0","status":"HEALTHY","total_slots":4,"available_slots":4,"supported_tasks":["echo","sleep","sha256_loop"],"last_heartbeat_at":"2026-12-02T19:52:01.063474476Z","registered_at":"2026-12-02T19:52:01.063474476Z","executes_concurrently":true,"node_id":null}]}
```

## Commands run + real output

`git log --merges --oneline origin/main | head -12`:
```text
0d78974 Merge branch 'agent/gemini/C3b-audit'
3434d1d Merge branch 'agent/claude/C3b'
c844a4b Merge branch 'agent/gemini/C3-audit'
9d62e3e Merge branch 'agent/claude/C3'
f8d96c2 Merge branch 'agent/gemini/DOC-SYNC-7'
ee69611 Merge branch 'agent/gemini/DOC-AUDIT-2'
98ad488 Merge branch 'agent/claude/C3-PROBE'
fa19988 Merge branch 'agent/gemini/GATE-1-audit'
dcbe292 Merge branch 'agent/claude/GATE-1'
9573195 Merge branch 'agent/gemini/DOC-SYNC-6'
f2a3251 Merge branch 'agent/gemini/C1-audit'
6dd1cc8 Merge branch 'agent/claude/C1'
```

`make test-docs`:
```text
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.632s
```

`make gate` (full log `/tmp/doc-sync-8-gate.log`):
```text
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
PASS 601 SKIP 144 FAIL 0
```

`git diff --stat origin/main`:
```text
 AGENTS.md                                           |  6 +++---
 docs/PROJECT_STATE.md                               |  8 ++++----
 .../0004-version-boundaries-and-compatibility.md    | 12 ++++++------
 docs/agents/TASKS.md                                | 21 +++++++++++----------
 docs/post-v1/OPEN_DECISIONS.md                      |  8 ++++----
 docs/post-v1/ROADMAP.md                             |  4 ++--
 docs/protocol.md                                    | 14 +++++++++-----
 docs/roadmap.md                                     |  4 ++--
 docs/security/findings.md                           |  8 ++++----
 9 files changed, 45 insertions(+), 40 deletions(-)
```

## Known gaps / TODOs

None.

## Open questions for the orchestrator

None.

## Security review (assumptions challenged, attacks tried, not tested, findings with evidence labels)

- **Assumptions challenged:** verified `docs/protocol.md` worker JSON field names (`id`, `executes_concurrently`, `node_id`) against `internal/domain/worker.go`, `internal/api/handlers.go`, and a live in-memory coordinator `curl` rather than assuming `worker_id` was accepted or returned.
- **Attacks tried:** none applicable (docs-only task; no `.go` or `.sql` code changed).
- **Not tested:** `make test-db` and `make test-security` were not re-run because no Go, SQL, or test files changed (owner baseline on `0d78974`: `make test-db` 227/0/0, `make test-security` 84/0/0).
- **Findings:** none (all verified claims are **executed**).
