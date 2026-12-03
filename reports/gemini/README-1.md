Task: README-1
Branch: agent/gemini/README-1
Work tip (last commit before this report): 82d3efb
Date: 2026-12-03

# Handoff README-1

- **[Decided]** Base commit: `origin/main` at `b8d9dc1` (`Merge branch 'agent/gemini/WORKFLOW-1'`).
- **[Decided]** Branch / last work commit: `agent/gemini/README-1` at `82d3efb`.

## Line Counts

- **[Decided]** Before: `421 README.md`
- **[Decided]** After: `80 README.md` (target: under ~100 lines)

## What Changed (by file)

- **[Decided]** `assets/readme/minicloud-lifecycle.svg`, `assets/readme/minicloud-states.svg`, `assets/readme/minicloud-recovery.svg`, `assets/readme/minicloud-verify.svg`: copied byte-for-byte from `~/Downloads` (`sha256sum` verified against spec).
- **[Decided]** `docs/quickstart.md`: new doc holding `At a glance`, `In-Memory Mode (Primary Quick Start)`, and `PostgreSQL Mode (Durable Persistence)` moved from `README.md`.
- **[Decided]** `docs/configuration.md`: new doc holding `Configuration`, `CLI Usage`, `HTTP routes (summary)`, and `Security` moved from `README.md`.
- **[Decided]** `docs/development.md`: new doc holding `What Works Today`, `Architecture`, `Project Layout`, `Testing` (`Make Targets`, `Test Guardrails and Warnings`), and `Development Workflow` moved from `README.md`.
- **[Decided]** `README.md`: replaced long text with the concise 80-line landing page in the specified 11-item order, embedding the 4 new animated SVGs alongside `minicloud-flow.svg` and `minicloud-cli.gif`.

## Section Move Table (Check 2)

| Removed README section | Destination file & heading | `grep` proof (executed) |
|---|---|---|
| `At a glance` | `docs/quickstart.md` — `## At a glance` | `9:\| Control plane \| Coordinator HTTP API, worker registration and heartbeats \|` |
| `What Works Today` | `docs/development.md` — `## What Works Today` | `9:- **Coordinator Daemon (\`cmd/coordinator\`):** HTTP control plane managing job submissions, worker registrations, heartbeat tracking, and dispatching attempts. Supports in-memory and PostgreSQL storage backends.` |
| `Architecture` | `docs/development.md` — `## Architecture` | `29:- **PostgreSQL 16 (\`deployments/docker-compose.yml\`):** Durable source of truth for jobs, attempts, workers, execution results, and audit events.` |
| `Quick Start` (1. In-Memory Mode) | `docs/quickstart.md` — `## 1. In-Memory Mode (Primary Quick Start)` | `25:Port-busy advice: If port 8080 is busy ...` |
| `Quick Start` (2. PostgreSQL Mode) | `docs/quickstart.md` — `## 2. PostgreSQL Mode (Durable Persistence)` | `131:docker compose --env-file .env -f deployments/docker-compose.yml config -q` |
| `Configuration` | `docs/configuration.md` — `## Configuration` | `24:\| \`MINICLOUD_ASSIGNMENT_ACCEPT_WINDOW\` \| \`5s\` \| Coordinator \| \`internal/config/config.go\` \| Assignment accept window before reservation lapses (valid range 5s..30s) \|` |
| `CLI Usage` | `docs/configuration.md` — `## CLI Usage` | `61:  mc submit --task <type> --payload <json> [--timeout <sec>] [--max-attempts <num>]` |
| `HTTP API` | `docs/configuration.md` — `## HTTP routes (summary)` (and `docs/protocol.md`) | `82:- \`GET /readyz\` - Readiness probe verifying database reachability via \`repo.Ping\` (returns HTTP 200 or HTTP 503 \`SERVICE_UNAVAILABLE\`).` |
| `Project Layout` | `docs/development.md` — `## Project Layout` | `38:│   ├── mcbench/                # Benchmark generator CLI (V2-2)` |
| `Testing` (`Make Targets`) | `docs/development.md` — `### Make Targets` | `77:- \`make test-security\`: Runs the 84-test security and adversarial test suite ...` |
| `Testing` (`Test Guardrails and Warnings`) | `docs/development.md` — `### Test Guardrails and Warnings` | `93:- **Container Interruption Warning:** With \`MINICLOUD_TEST_DATABASE_URL\` set in your environment...` |
| `Security` | `docs/configuration.md` — `## Security` | `106:Security documentation and risk tracking are maintained in [security/findings.md](security/findings.md) and [security/threat-model.md](security/threat-model.md). In V1, coordinator and worker HTTP endpoints are unauthenticated (accepted risk SEC-004), mitigated by default binding to localhost (\`127.0.0.1\`). ...` |
| `Development Workflow` | `docs/development.md` — `## Development Workflow` | `97:MiniCloud uses an agent-pair engineering workflow governed by [AGENTS.md](../AGENTS.md). ...` |
| `Roadmap` | Already in `docs/roadmap.md` (linked from `README.md` `## Status` and `## Documentation`) | — |
| `Documentation Index` | Compressed into `README.md` `## Documentation` | — |

## Link and Anchor Results (Checks 3 & 4)

- **[Decided]** Relative links in `README.md`, `docs/quickstart.md`, `docs/configuration.md`, and `docs/development.md` (Check 3): all 52 relative markdown/image links resolved to existing paths (`OK`), `0 MISSING`.
- **[Decided]** README heading anchors (Check 4): `grep -rn "README.md#" --include="*.md" . | grep -v '^./reports'` returned `NO HITS` (no doc link fixes needed).

## SHA-256 Verification (Check 5)

```text
0853ce91ee46cc27ed04d5c8b52f638340cf4da557ff41ffa22fed820035736b  assets/readme/minicloud-flow.svg
f15660cd7add44f811b2d43313b095a04a3bd5ef21ed4272c63c288c3142f248  assets/readme/minicloud-lifecycle.svg
7b291687a287e3bb5b1eaad99f2d5cfdef987829bffd9385aa1ac61f75dc23c3  assets/readme/minicloud-recovery.svg
524a44f6edba621be743de04ac26230e201d1fe15dc652bc456f06e897803d70  assets/readme/minicloud-states.svg
41a122789bc16e8b12559524fd489754236d36f499dbf6be9bf269eaf1f25a6b  assets/readme/minicloud-verify.svg
```

All four new SVGs match the required hashes byte for byte.

## False / Stale Statements Found in Old README

- **[Decided]** Old `README.md:404` (`Documentation Index`) stated: `Architecture Decision Records (ADR-0001 through ADR-0022).` On `main`, `docs/adr/0023-resource-aware-placement.md` (`ADR-0023`) already exists and is accepted (`d6e7b7d`). Left unedited in moved prose per rules; compressed `README.md` `## Documentation` links to `docs/adr/` without a range.

## Commands Run + Real Output (Check 6 & Check 7)

- **[Decided]** `make test-docs`:
```text
go test ./tests/docs
--- FAIL: TestCitations (0.70s)
    --- FAIL: TestCitations/RuleB_LineAnchors (0.27s)
        citations_test.go:768: docs/agents/reviews/DOC-AUDIT-1.md:34: [RuleB] line citation README.md:178 exceeds file line count (80)
        citations_test.go:768: docs/agents/reviews/DOC-AUDIT-1.md:34: [RuleB] line citation README.md:178 exceeds file line count (80)
        citations_test.go:768: docs/agents/reviews/DOC-AUDIT-1.md:123: [RuleB] line citation README.md:178 exceeds file line count (80)
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.704s
make: *** [Makefile:26: test-docs] Error 1
```
- **[Decided]** `make gate`:
```text
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
FAILED: make test-docs
FAILED: env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 265 database skips, each in exactly one target
PASS 600 SKIP 144 FAIL 2
```
  (The 2 failures are `TestCitations` and its subtest `TestCitations/RuleB_LineAnchors` in `tests/docs`; all 600 other top-level tests passed, 144 DB tests skipped as expected when `MINICLOUD_TEST_DATABASE_URL` is unset.)
- **[Decided]** `git diff --stat origin/main` (before report commit):
  Only `README.md`, `assets/readme/minicloud-{lifecycle,recovery,states,verify}.svg`, `docs/configuration.md`, `docs/development.md`, and `docs/quickstart.md` were added/modified.

## Visual Check (Check 8)

- **[Decided]** Not executed in this session: the `browser` subagent could not connect to Chrome (`Could not find DevToolsActivePort for chrome at /home/neelesh/.config/google-chrome/DevToolsActivePort`, ENOENT). Branch `agent/gemini/README-1` is pushed to `origin` for visual inspection on GitHub (`https://github.com/BlaZe08-Dev/MiniCloud/blob/agent/gemini/README-1/README.md`).

## Open Questions / Blockers for the Orchestrator

- **[Proposed]** `make test-docs` (`TestCitations/RuleB_LineAnchors`) fails because the historical review record `docs/agents/reviews/DOC-AUDIT-1.md:34,123` cites `README.md:178`, which exceeds the new 80-line `README.md`. Both `docs/agents/reviews/DOC-AUDIT-1.md` (immutable historical review) and `tests/docs/*` are outside `README-1`'s owned files. Should a follow-up or owner-approved edit add `docs/agents/reviews/DOC-AUDIT-1.md` -> `README.md:178` to `tests/docs/citation_allowlist.txt` (or exempt `docs/agents/reviews/` from `RuleB_LineAnchors`)?

## Security Review

- **Assumptions challenged:** Checked that the `[!IMPORTANT]` security boundary block (`SEC-004`, `127.0.0.1:8080` default bind) remained verbatim in `README.md` (**confirmed by code reading**). Verified that all four new SVGs matched their exact SHA-256 digests from the task spec (**executed**).
- **Attacks tried / not tested:** No Go code or runtime paths changed; database/security suites (`make test-db`, `make test-security`, `make test-outage`) were not run since no Go or SQL files were touched (**not tested**).
- **Findings:** None.

---

## Fix round 1

- **[Decided]** Rebased `agent/gemini/README-1` onto `origin/main` at `76083d2` (`Merge branch 'agent/claude/V2-3a'`). Work tip before this report update: `10bd3db`.
- **[Decided]** Annotated the historical `README.md:178` citations in `docs/agents/reviews/DOC-AUDIT-1.md` (lines 34 and 123, 3 occurrences) to `` `README.md` line 178 (as of DOC-AUDIT-1; that sample moved to `docs/quickstart.md` in README-1) ``; nothing else in that file was changed.
- **[Decided]** Checked the moved `mc attempts` sample in `docs/quickstart.md`: the `CLASS` column fix (DA-10) **is present** (`NO   ATTEMPT ID           WORKER     STATE       CLASS   EXIT   STARTED`, line 114).
- **[Decided]** Visual check (Check 8): skipped browser check per orchestrator instruction; owner will inspect the branch `README.md` on GitHub.

### Fix round 1 verification (`executed`)

1. `grep -n "README.md" docs/agents/reviews/DOC-AUDIT-1.md`:
```text
34:| **DA-10** | Minor | `README.md` line 178 (as of DOC-AUDIT-1; that sample moved to `docs/quickstart.md` in README-1) | `./bin/mc attempts` sample output header has columns `NO ATTEMPT ID WORKER STATE EXIT STARTED`. | CLI command output includes `CLASS` column: `NO ATTEMPT ID WORKER STATE CLASS EXIT STARTED`. | executed | Add `CLASS` column to the sample output in `README.md` line 178 (as of DOC-AUDIT-1; that sample moved to `docs/quickstart.md` in README-1). |
57:  - Ports: Coordinator default `127.0.0.1:8080` matches `internal/config/config.go:42` and `README.md:9,89`. Postgres container `127.0.0.1:5433` matches `deployments/docker-compose.yml:6` and `docs/testing-postgres.md`.
86:- **Markdown Links:** Checked 178 relative markdown links across all docs. In all live documentation (`README.md`, `AGENTS.md`, `CHANGELOG.md`, `docs/*.md`, `docs/post-v1/*.md`, `docs/adr/*.md`, `docs/security/*.md`), zero broken links found. (7 relative link targets with missing `../../` prefixes were found strictly in frozen review records `P0-03-round2.md` and `P0-03-round3.md`).
99:  - Found 30 occurrences of `Proposed` / `[Proposed]`. None of these proposed designs is claimed as currently implemented in `README.md`, `docs/roadmap.md`, or `docs/PROJECT_STATE.md`. All are clearly qualified with "planned, not started / none is implemented".
123:- **Finding:** In `./bin/mc attempts` sample output, `README.md` line 178 (as of DOC-AUDIT-1; that sample moved to `docs/quickstart.md` in README-1) shows `NO ATTEMPT ID WORKER STATE EXIT STARTED`, but actual CLI output includes the `CLASS` column: `NO ATTEMPT ID WORKER STATE CLASS EXIT STARTED` (DA-10).
```

2. `make test-docs`:
```text
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.698s
```

3. `make gate`:
```text
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 265 database skips, each in exactly one target
PASS 611 SKIP 144 FAIL 0
```

4. `git diff --stat origin/main` (before committing this report update):
```text
 README.md                             | 389 +++-------------------------------
 assets/readme/minicloud-lifecycle.svg |   1 +
 assets/readme/minicloud-recovery.svg  |   1 +
 assets/readme/minicloud-states.svg    |   1 +
 assets/readme/minicloud-verify.svg    |   1 +
 docs/agents/reviews/DOC-AUDIT-1.md    |   4 +-
 docs/configuration.md                 | 106 +++++++++
 docs/development.md                   |  97 +++++++++
 docs/quickstart.md                    | 154 ++++++++++++++
 reports/gemini/README-1.md            | 106 +++++++++
 10 files changed, 493 insertions(+), 367 deletions(-)
```
