Task: DOC-AUDIT-2
Branch: agent/gemini/DOC-AUDIT-2
Work tip (last commit before this report): 98ad488ca14af333580f36558a3381665f9c866d
Date: 2026-12-03

# DOC-AUDIT-2: Read-Only Docs Drift Audit After v1.2.0

Audited on `origin/main` at `98ad488` (C3-PROBE merged; C3 in progress on Claude's branch, so findings in C3-touched areas are marked **C3 may change this**).

## Findings

| ID | File:Line | Stale Text | Evidence | Severity | Smallest Fix |
|---|---|---|---|---|---|
| DA2-01 | `README.md:298-305` | HTTP API section lists only `/healthz`, `/readyz`, `/v1/jobs*`, `/v1/workers*` | `grep -rn "HandleFunc" internal/api/` shows `internal/api/server.go:100-103` (`POST /v1/nodes/register`, `POST /v1/nodes/{node_id}/telemetry`, `GET /v1/nodes`, `GET /v1/nodes/{node_id}`) | wrong | Add a **Node Routes (V2-1, local-only)** subsection listing the 4 node routes |
| DA2-02 | `README.md:308-333` | Project Layout omits `cmd/mcbench`, `internal/logsafe`, `internal/platform`, `internal/version`, `tests/abuse`, `tests/faultinject` | `ls -la internal/ tests/` and `ls cmd/` show all 6 directories present | stale | Add the missing directories to the Project Layout tree |
| DA2-03 | `README.md:346` | `"Runs the 75-test security and adversarial test suite"` | `wc -l tests/security-tests.list` outputs `84 tests/security-tests.list` | wrong | Update `75-test` to `84-test` |
| DA2-04 | `README.md:365` | `"V1 is released; V2 to V4 are planned:"` | `git log --oneline b55a1d8..HEAD` and `README.md:40` show V2-0, V2-0b, V2-1, V2-2 merged and `v1.2.0` released (`ab7c921`) | stale | Change to `"V1 is released; V2 is partly implemented (V2-0, V2-0b, V2-1, V2-2); V2-3+ to V4 are planned:"` |
| DA2-05 | `README.md:385` | `"Architecture Decision Records (ADR-0001 through ADR-0016)."` | `ls docs/adr/` shows `0001` through `0022` | stale | Update `ADR-0016` to `ADR-0022` |
| DA2-06 | `AGENTS.md:138` | `"docs/adr/ (0001–0018; ...)"` | `ls docs/adr/` shows `0001` through `0022` | stale | Update `0001–0018` to `0001–0022` |
| DA2-07 | `AGENTS.md:139` | `"Post-V1 direction (design only, V2/V3/V4)"` | `git log --oneline b55a1d8..HEAD` shows V2-0, V2-0b, V2-1, V2-2 merged | stale | Change to `"Post-V1 direction (V2 partly implemented; V2-3+, V3, V4 design only)"` |
| DA2-08 | `AGENTS.md:323` | `"make test-db (reads the URL from .env)."` | `Makefile:73-80` (`RESOLVE_DB_URL` / `tests/require-own-db.sh`): exported `MINICLOUD_TEST_DATABASE_URL` first, then make variable, then `.env` | wrong | Update to `"resolves MINICLOUD_TEST_DATABASE_URL from exported env, then make variable, then .env (refusing minicloud_test unless ALLOW_SHARED_DB=1)"` |
| DA2-09 | `CLAUDE.md:5`, `GEMINI.md:5` | `"Post-V1 direction (design only, nothing implemented)"` | `git log --oneline b55a1d8..HEAD` shows V2-0, V2-0b, V2-1, V2-2 merged | stale | Change to `"Post-V1 direction (V2-0/V2-0b/V2-1/V2-2 implemented; rest design only)"` |
| DA2-10 | `docs/architecture.md:34-55` | Package Structure tree omits `cmd/mcbench`, `internal/platform`, `internal/version`, `tests/abuse`, `tests/docs`, `tests/faultinject`, `tests/review` | `ls -la internal/ tests/` and `ls cmd/` show all 7 directories present | stale | Add the missing directories to the Package Structure tree |
| DA2-11 | `docs/architecture.md:167, 170` | `"Slice V2-0 (ADR-0019, on agent/claude/V2-0, not yet in a release)"`, `"until V2-0b"`, and `"Nothing in this section beyond the V1.0.0 production path is implemented."` | `git log --oneline b55a1d8..HEAD` shows V2-0, V2-0b, V2-1, V2-2 merged and released in `v1.1.0`/`v1.2.0` | stale | Update lines 167 and 170 to reflect V2-0, V2-0b, V2-1, V2-2 as implemented and released |
| DA2-12 | `docs/protocol.md:199, 227` | `GET /v1/workers` response and `POST /v1/workers/register` request show `"worker_id": "worker-1"` | `internal/domain/worker.go:9, 22, 24`: `Worker.ID` has tag `json:"id"`, plus `executes_concurrently` and `node_id` (when local-only) | wrong | Change `"worker_id"` to `"id"` in both examples and include `executes_concurrently` in `GET /v1/workers` example |
| DA2-13 | `docs/protocol.md:187` | Cites `internal/api/handlers.go:267` for `HandleCancelJob` | `grep -n "HandleCancelJob" internal/api/handlers.go` -> `310:func (h *Handler) HandleCancelJob` | cosmetic | Update line reference to `:310` (or `func HandleCancelJob`) |
| DA2-14 | `docs/protocol.md:576` | `"unknown JSON fields are ignored" are the same as everywhere in /v1` without noting C3-PROBE / OD-27 **(C3 may change this)** | `internal/api/json_decode_characterization_test.go:1-6` (C3-PROBE) characterizes trailing values and duplicate keys on the 7 decode paths pending C3 | stale | Note OD-27 / C3-PROBE status once C3 lands **(C3 may change this)** |
| DA2-15 | `docs/state-machine.md:77, 149` | `AttemptPending` (`PENDING`) described as `repo.AssignJob (planned; post-Phase 4 Round-Robin)` / `Staged for post-Phase 4 Assignment-Based Round-Robin slice` | `internal/storage/postgres/assignment.go` implements ADR-0017 assignment-based round-robin | stale | Update `PENDING` description to reflect implemented ADR-0017 round-robin assignment |
| DA2-16 | `docs/state-machine.md:78-80` | Cites `repository.go:634`, `:873`, `:946` for `DispatchJob`, `DispatchNextJob`, `CommitAttempt` | `grep -n` in `internal/storage/postgres/repository.go` -> `610`, `816`, `1060` | cosmetic | Update line numbers to `:610`, `:816`, `:1060` |
| DA2-17 | `docs/state-machine.md:98-102` | Declares `AttemptCanceled = AttemptCancelled` and `AttemptExpired = AttemptLost` aliases in `internal/domain/state.go` (contradicting line 124) | `grep -n "AttemptCanceled\|AttemptExpired" internal/domain/state.go` returns 0 matches | wrong | Remove the alias block at lines 98–102 (matches line 124 and code) |
| DA2-18 | `docs/schema.md:482` | `"The next free migration number is 000007 (V2-1)."` | `ls internal/storage/postgres/migrations/` shows `000007` and `000008` present (line 502 says `000009`) | stale | Update line 482 to `000009` (or note `000007` and `000008` were subsequently taken) |
| DA2-19 | `docs/schema.md:497` | Cites `ADR-0022 Section 18 [Proposed]` | `git log --oneline b55a1d8..HEAD` shows NODE-HARDEN (`35a1439`) merged and released in `v1.2.0` | stale | Drop `[Proposed]` or note it is implemented by NODE-HARDEN |
| DA2-20 | `docs/roadmap.md:27` | Heading `"## 2a. Merged V2/V3/V4 Roadmap (post-V1, planned)"` | `git log --oneline b55a1d8..HEAD` shows V2-0, V2-0b, V2-1, V2-2 merged | stale | Change `(post-V1, planned)` to `(post-V1: V2-0 to V2-2 merged, rest planned)` |
| DA2-21 | `docs/roadmap.md:41` | V2 gate row: `"Includes C1 (OD-28) and C3 (OD-27) once separately authorized (not started, not authorized)."` **(C3 may change this)** | `git log --oneline b55a1d8..HEAD` shows C1 merged (`6dd1cc8`) and C3-PROBE merged (`98ad488`) | stale | Mark C1 merged (`6dd1cc8`) and C3-PROBE merged (`98ad488`) / C3 in progress **(C3 may change this)** |
| DA2-22 | `docs/PROJECT_STATE.md:8, 9, 11, 23` | Sections 0 & 1 list `DOC-HARDEN-1` as "Next", `DOC-SYNC-5` as "Current implementation task", and `main` at `7b4eaf9` | `git log --oneline b55a1d8..HEAD` shows `DOC-HARDEN-1`, `DOC-SYNC-5`, `FLAKY-3`, `C1`, `DOC-SYNC-6`, `GATE-1`, and `C3-PROBE` (`98ad488`) merged | stale | Sync sections 0 & 1 to `main` at `98ad488` and the merged tasks |
| DA2-23 | `docs/post-v1/CURRENT_BASELINE.md:35, 53, 69, 73` | States migrations are `000001`–`000005`, `"until slice V2-0b"`, `"No separate node-capability registry exists in V1"`, and omits node routes from HTTP API routes | `ls internal/storage/postgres/migrations/` (`000001`–`000008`) and `internal/api/server.go:100-103` | stale | Update migration list (`000001`–`000008`), note V2-0b/V2-1/V2-2 are merged, and list the 4 node routes |
| DA2-24 | `docs/post-v1/ROADMAP.md:23` | V2 gate row: `"Includes C1 (OD-28) and C3 (OD-27) once separately authorized (not started, not authorized)."` **(C3 may change this)** | `git log --oneline b55a1d8..HEAD` shows C1 merged (`6dd1cc8`) and C3-PROBE merged (`98ad488`) | stale | Mark C1 merged (`6dd1cc8`) and C3-PROBE merged (`98ad488`) / C3 in progress **(C3 may change this)** |
| DA2-25 | `docs/post-v1/ARCHITECTURE.md:3, 128, 168` | Line 3: `"Nothing below is implemented in V1.0.0."`; lines 128, 168: `"the next free number is 000007"` | `ls internal/storage/postgres/migrations/` shows `000007` and `000008` merged; next is `000009` | stale | Note V2-0, V2-0b, V2-1, V2-2 are implemented and update next free migration to `000009` |
| DA2-26 | `docs/post-v1/NODE_CAPABILITIES.md:3, 119, 155` | Line 3: `"Status: designed, not executed."`; line 119: `"values open, OD-23"`; line 155: future tense `"fixes it"` for V2-0 | `git log --oneline b55a1d8..HEAD` shows V2-0, V2-1, NODE-HARDEN (OD-23 telemetry) merged | stale | Update status to note V2-1 and V2-0 are implemented and OD-23 telemetry values are decided/implemented in ADR-0022 Section 18 |
| DA2-27 | `docs/post-v1/NODE_CAPABILITIES.md:125, 129`, `docs/post-v1/SECURITY.md:112` | Cites `assignment.go:387, 476` and `client.go:74` (`ComputeBackoffWithJitter`) | `grep -n` shows `assignment.go:391, 480` and `client.go:78` | cosmetic | Update line numbers to `:391`, `:480`, and `:78` |
| DA2-28 | `docs/post-v1/WORKFLOW_MODEL.md:98` | `"the next free number is 000007 (000006 is taken by V2-0b, ADR-0020), expected to be taken by V2-1."` | `ls internal/storage/postgres/migrations/` shows `000007` and `000008` merged | stale | Update next free migration number to `000009` |
| DA2-29 | `docs/post-v1/OPEN_DECISIONS.md:53` | OD-27: `"Implementation gated on the executed go1.27.4 probe across seven decode paths"` without noting C3-PROBE is merged **(C3 may change this)** | `git show 7f8cc1e --stat` (`98ad488`) shows `C3-PROBE` merged | stale | Note `C3-PROBE` (`7f8cc1e`) is executed and merged **(C3 may change this)** |
| DA2-30 | `docs/security/field-limits.md:4` | Lists only `(migrations 000001, 000002, 000003, 000004, 000005)` | `ls internal/storage/postgres/migrations/` shows `000001`–`000008` | stale | Add `000006, 000007, 000008` |
| DA2-31 | `docs/security/test-plan.md:104-108` | Section 2.3 Request Hardening marks all 5 C3 rows `**Planned, not authorized**` **(C3 may change this)** | `git show 7f8cc1e --stat` (`98ad488`) shows `C3-PROBE` merged; C3 is in progress | stale | Update status to reflect `C3-PROBE` executed / C3 in progress **(C3 may change this)** |
| DA2-32 | `docs/security/threat-model.md:112` | States `supported_tasks` names are validated to `^[a-zA-Z0-9_-]+$` | `internal/storage/postgres/migrations/000003_worker_limits.sql:6` and `internal/coordinator/service.go:323` enforce `^[a-z0-9_]{1,64}$` | wrong | Change regex to `^[a-z0-9_]{1,64}$` |
| DA2-33 | `docs/security/threat-model.md:40, 49` | Cites `internal/config/config.go:43` for `127.0.0.1:8080` | `grep -n "127.0.0.1:8080" internal/config/config.go` -> `182` | cosmetic | Update line citation to `:182` |
| DA2-34 | `docs/security/threat-model.md:128, 130-133` | Phase 4 Threat Model Addendum rows list `Status: designed-not-executed` / `designed, not implemented` | `docs/security/test-plan.md` Section 1.4 shows Phase 4 tests executed | stale | Update Status to `executed` / `covered by a named test` referencing Section 1.4 of `test-plan.md` |
| DA2-35 | `docs/security/findings.md:50-51` | `SEC-038` and `SEC-039`: `"implementation not authorized yet"` **(C3 may change this)** | `git show 7f8cc1e --stat` (`98ad488`) shows `C3-PROBE` merged; C3 is in progress | stale | Update to reflect `C3-PROBE` merged / C3 in progress **(C3 may change this)** |
| DA2-36 | `docs/security/findings.md:81` | `SEC-069` cites `internal/api/handlers.go:251` for `HandleListAttempts` | `grep -n "HandleListAttempts" internal/api/handlers.go` -> `258` | cosmetic | Update line citation to `:258` |
| DA2-37 | `docs/adr/0004-version-boundaries-and-compatibility.md:66` | OD-28 amendment: `"Status: Proposed until the owner merges C1."` | `git log --oneline b55a1d8..HEAD` shows C1 merged (`6dd1cc8`) | stale | Update to `"Status: Accepted (C1 merged in 6dd1cc8)."` |
| DA2-38 | `docs/adr/0009-postgres-persistence-and-driver.md:91, 93` | `"Amendment 2026-11-30: Go 1.27.4 (GO-127) [Proposed]"` / `"Status: Proposed. It takes effect when the owner merges GO-127."` | `go.mod:3` (`go 1.27.4`), `git log --oneline b55a1d8..HEAD` (`0510405`) | stale | Update to Accepted / effective (GO-127 merged in `0510405`) |
| DA2-39 | `docs/adr/0014-lease-model-and-expiry.md:266` | OD-28 amendment: `"Status: Proposed until the owner merges C1."` | `git log --oneline b55a1d8..HEAD` shows C1 merged (`6dd1cc8`) | stale | Update to `"Status: Accepted (C1 merged in 6dd1cc8)."` |
| DA2-40 | `docs/adr/0019-worker-concurrency-semantics.md:4` | Status says `"awaiting merge"` | `git log --oneline b55a1d8..HEAD` / `docs/PROJECT_STATE.md:8` show V2-0 merged (PR #57, #58) and released in `v1.1.0` | stale | Update Status to note merged (PR #57, #58) and released in `v1.1.0` |
| DA2-41 | `docs/adr/0020-round-robin-real-slots.md:4, 281` | Status says `"awaiting audit and merge"`; line 281 says `[Proposed]` | `git log --oneline b55a1d8..HEAD` shows V2-0b merged (PR #63, #64) and released in `v1.1.0` | stale | Update Status to note merged (PR #63, #64) and released in `v1.1.0`; mark line 281 Decided |
| DA2-42 | `docs/adr/0022-node-capability-model.md:5-7, 820-822` | Status says `"no Go code, no migration file and no test exists for anything in this ADR yet"` and `OD-23 (values)` is open; Section 18 says `[Proposed] ... stays Proposed until the owner merges it` | `git log --oneline b55a1d8..HEAD` shows V2-1a–e and NODE-HARDEN (`35a1439`) merged and released in `v1.2.0` | stale | Update Status and Section 18 to reflect V2-1a–e and NODE-HARDEN (`35a1439`) merged in `v1.2.0` |

## Summary

- **Total findings:** 42 (`wrong`: 5, `stale`: 32, `cosmetic`: 5)
- **By file:**
  - `README.md`: 5 (DA2-01, DA2-02, DA2-03, DA2-04, DA2-05)
  - `AGENTS.md`: 3 (DA2-06, DA2-07, DA2-08)
  - `CLAUDE.md` / `GEMINI.md`: 1 (DA2-09)
  - `docs/architecture.md`: 2 (DA2-10, DA2-11)
  - `docs/protocol.md`: 3 (DA2-12, DA2-13, DA2-14)
  - `docs/state-machine.md`: 3 (DA2-15, DA2-16, DA2-17)
  - `docs/schema.md`: 2 (DA2-18, DA2-19)
  - `docs/roadmap.md`: 2 (DA2-20, DA2-21)
  - `docs/PROJECT_STATE.md`: 1 (DA2-22)
  - `docs/post-v1/CURRENT_BASELINE.md`: 1 (DA2-23)
  - `docs/post-v1/ROADMAP.md`: 1 (DA2-24)
  - `docs/post-v1/ARCHITECTURE.md`: 1 (DA2-25)
  - `docs/post-v1/NODE_CAPABILITIES.md` (+ `SECURITY.md`): 2 (DA2-26, DA2-27)
  - `docs/post-v1/WORKFLOW_MODEL.md`: 1 (DA2-28)
  - `docs/post-v1/OPEN_DECISIONS.md`: 1 (DA2-29)
  - `docs/security/field-limits.md`: 1 (DA2-30)
  - `docs/security/test-plan.md`: 1 (DA2-31)
  - `docs/security/threat-model.md`: 3 (DA2-32, DA2-33, DA2-34)
  - `docs/security/findings.md`: 2 (DA2-35, DA2-36)
  - `docs/adr/0004-version-boundaries-and-compatibility.md`: 1 (DA2-37)
  - `docs/adr/0009-postgres-persistence-and-driver.md`: 1 (DA2-38)
  - `docs/adr/0014-lease-model-and-expiry.md`: 1 (DA2-39)
  - `docs/adr/0019-worker-concurrency-semantics.md`: 1 (DA2-40)
  - `docs/adr/0020-round-robin-real-slots.md`: 1 (DA2-41)
  - `docs/adr/0022-node-capability-model.md`: 1 (DA2-42)

## Unverified

- **Live HTTP `curl` against an in-memory coordinator:** Not executed in this read-only audit; API routes, JSON tags, and decode behaviour were verified by reading `internal/api/server.go`, `internal/api/handlers.go`, `internal/domain/worker.go`, and `internal/api/json_decode_characterization_test.go`.
- **`docs/testing-postgres.md:10, 20` (`Docker 29.8.0`, `Docker Compose v5.5.1`, `/home/blazeee/MiniCloud`):** Host-specific historical environment details not re-verified on this host.
