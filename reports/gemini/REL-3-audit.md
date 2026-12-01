Task: REL-3-AUDIT (independent audit of the v1.2.0 release preparation)
Branch: agent/gemini/REL-3-audit
Work tip (last commit before this report): 903538d
Date: 2026-12-01

# Review REL-3: Independent Audit of v1.2.0 Release Preparation

- **Commit reviewed:** `903538d` (`origin/agent/claude/REL-3`, work `d1b5f21..dbfd103`, base `origin/main` `c3ffd72`)
- **Verdict:** **APPROVE — ready for the owner to merge and run the checklist.**
- **Go version:** `go1.27.4` (`make go-version`, executed)
- **Database preflight:** `minicloud_gemini_test`, `preflight OK` (executed)
- **Scope (`git diff --stat origin/main...HEAD`):** 14 files (the 13 files listed by the builder plus `reports/claude/REL-3.md`). The only non-doc code change is `internal/version/version.go` (`v1.2.0`); `scripts/check-go-version.sh` has a 1-line comment update. No other `.go`, `.sql`, test, or config change (executed).
- **Private data check (`git grep -n -i -E 'MiniCloud-private|Downloads/' -- ':!reports/'`):** no output (executed).

## Findings

| ID | Severity | File:Line | What is wrong | Impact | Evidence | Smallest fix |
|---|---|---|---|---|---|---|
| — | — | — | No blocker, major, or minor findings in REL-3's owned files. | — | (executed / read) | — |

## Release Notes Accuracy (`docs/release/v1.2.0-notes.md`)

Every setting name, default, bound, route, status code, and behaviour in `docs/release/v1.2.0-notes.md` matches the codebase on `agent/gemini/REL-3-audit`:

| Claim in `v1.2.0-notes.md` | Code / file verification | Evidence |
|---|---|---|
| `MINICLOUD_NODE_REPORTING_ENABLED` (default `false`, opt-in `true`) | `internal/config/config.go` (`LoadWorkerConfig`, `getStrictBoolEnv`) | (read) |
| `MINICLOUD_NODE_STATE_DIR` (absolute, default `~/.minicloud`, mode `0700`, refuses group/other access without changing it) | `internal/config/config.go` (`LoadWorkerConfig`), `internal/platform/nodeid.go` (`DefaultStateDir`, `LoadOrCreateNodeID`), `internal/platform/nodeid_unix.go` (`checkDirAccess`: `perm&0o077 != 0`, `chmodNewDir`: `0o700`) | (read) |
| `MINICLOUD_NODE_TELEMETRY_INTERVAL` (coordinator default `10s`, `1s`..`5m`; sent in every node reply; worker-side ignored with one info line) | `internal/domain/node.go` (`DefaultTelemetryInterval = 10 * time.Second`, `MinTelemetryInterval = time.Second`, `MaxTelemetryInterval = 5 * time.Minute`), `internal/config/config.go` (`LoadCoordinatorConfig`), `internal/api/nodes.go` (`HandleRegisterNode`, `HandleNodeTelemetry`), `internal/worker/node.go` (`startNode` logs one `slog.Info`, `takeInterval`) | (read) |
| Stale telemetry: expires 3 intervals after received; `GET /v1/nodes/{id}` shows `telemetry.expires_at` and `telemetry.stale` | `internal/domain/node.go` (`TelemetryStaleMultiplier = 3`, `TelemetryExpiresAt`, `NodeTelemetryView`), `internal/api/nodes.go` (`HandleGetNode`) | (read) |
| Hardware change window: `MINICLOUD_NODE_HARDWARE_MAX_CHANGES` (default `3`, `1`..`9`), `MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW` (default `60m`, `1m`..`24h`), 429 `RATE_LIMITED` + `Retry-After`, unchanged hardware never limited | `internal/domain/node.go` (`DefaultHardwareMaxChanges = 3`, `MaxHardwareMaxChanges = MaxHardwareHistory - 1` = `9`, `DefaultHardwareChangeWindow = 60 * time.Minute`, `MinHardwareChangeWindow = time.Minute`, `MaxHardwareChangeWindow = 24 * time.Hour`, `HardwareChangeLimit`), `internal/config/config.go` (`LoadCoordinatorConfig`), `internal/api/nodes.go` (`writeNodeError`) | (read) |
| Local-only node routes (`POST /v1/nodes/register`, `POST /v1/nodes/{node_id}/telemetry`, `GET /v1/nodes`, `GET /v1/nodes/{node_id}`) only when `MINICLOUD_HTTP_ADDR` is loopback (default `127.0.0.1:8080`) | `internal/config/config.go` (`IsLocalOnlyAddr`, `LoadCoordinatorConfig`), `internal/api/server.go` (`registerRoutes`: `if s.localOnly`) | (read) |
| Go 1.27.4 & dependencies (`pgx v5.13.0`, `puddle v2.2.4`, `x/sync v0.25.0`, `x/text v0.44.0`, no `x/crypto`); module path `github.com/BlaZe08-Dev/MiniCloud` | `go.mod` lines 1–13 | (read) |
| Explicit JSON escaping (`writeJSON` turns off HTML and JS escaping, U+2028/U+2029 raw in plain strings) | `internal/api/handlers.go` (`writeJSON`: `jsontext.EscapeForHTML(false), jsontext.EscapeForJS(false)`) | (read) |
| Benchmark `make bench` scenario `s5`, 4 recorded results in `docs/benchmarks/` | `cmd/mcbench/main.go`, `docs/benchmarks/s5-*.md` (4 `.md` + 4 `.json` files) | (read) |
| Quality gate tooling (`make gate`, `scripts/check-go-version.sh`) | `Makefile`, `scripts/check-go-version.sh` | (read) |
| Migrations `000007` and `000008`; coordinator refuses schema behind required version (`current 6, required 8`) | `cmd/coordinator/main.go` line 188 (`"database schema is behind required version"`) | (read, executed) |
| Worker registration optional `node_id` (ignored unless local-only); `GET /v1/workers` omits `node_id` when nil | `internal/api/handlers.go` (`HandleRegisterWorker`: `if h.localOnly`), `internal/domain/worker.go` (`NodeID *string` with `json:"node_id,omitempty"`) | (read) |
| `display_name` refuses Unicode Cc, Cf, Zl, Zp with 400 `INVALID_REQUEST` | `internal/domain/node.go` (`ValidateDisplayName`: `unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)`) | (read) |
| Inferred rollback sentence ("`stale: true` until its worker reports again (inferred; ...)") | `docs/release/v1.2.0-notes.md` line 37 stays labelled `inferred` (and was also directly observed in the rollback test below) | (read, executed) |

## CHANGELOG `[1.2.0]` Audit

- Empty `## [Unreleased]` sits above `## [1.2.0] - 2026-12-01` (read).
- Checked `git log --merges --oneline b55a1d8..origin/main` (26 merge commits covering REL-2, V2-1-ADR, V2-1a..V2-1e, DEV-HOOKS-1, DEV-GOPIN-1, DOC-SYNC-3, DOC-SYNC-4, V2-OD23, MOD-PATH, GO-127, NODE-HARDEN). Every merged task is represented, including the previously missing `V2-OD23` `s5` entry; nothing is invented (read).
- Confirmed there is no `### Fixed` section: no entry fixes `v1.1.0` behaviour (`F-AUDIT-2` fixed unreleased `V2-1d` timer code) (read).

## Checklist Dry Run and Reproducibility (Executed)

Built from a clean checkout of `agent/gemini/REL-3-audit` (`git status` empty) into `/tmp/rel3-audit-dryrun` and rebuilt into `/tmp/rel3-audit-dryrun2` (no tag, no release; temp dirs removed afterwards):

```
minicloud-v1.2.0-linux-amd64.tar.gz: OK
6f1647adafce4f4cbb267ed2bcdf86554f5c7a96bb9729982c21b50a94a404f8  minicloud-v1.2.0-linux-amd64.tar.gz
-rw-rw-r-- 1 neelesh neelesh 13737025 Dec  1 17:47 minicloud-v1.2.0-linux-amd64.tar.gz

minicloud-v1.2.0-linux-amd64/:
-rwxrwxr-x 1 neelesh neelesh 11747488 Dec  1 17:47 coordinator
-rwxrwxr-x 1 neelesh neelesh  6725792 Dec  1 17:47 mc
-rwxrwxr-x 1 neelesh neelesh 10084512 Dec  1 17:47 migrate
-rw-rw-r-- 1 neelesh neelesh    30890 Dec  1 17:47 README.md
-rwxrwxr-x 1 neelesh neelesh  6979744 Dec  1 17:47 worker
```

- `go version -m` reports `go1.27.4` for all four binaries (`coordinator`, `worker`, `mc`, `migrate`), with `mod github.com/BlaZe08-Dev/MiniCloud v1.1.1-0.20261201081534-903538dfdf16` (clean, no `+dirty`).
- `strings <bin> | grep -cx v1.2.0`: `coordinator` 0, `worker` 1, `mc` 0, `migrate` 0.
- `GET /v1/workers` reports `"version":"v1.2.0"`.
- **Reproducibility:** all four binaries (`coordinator`, `worker`, `mc`, `migrate`) were **byte-identical** (`cmp -s` and `sha256sum`) across two clean builds:
  - `coordinator`: `bf683cabb89200fbc5e27f98006c2af4ec436f7d488b7945bae7ea733da8c243`
  - `worker`: `a08ae61ddbd5104692c3d85073f655c04a83372b8aba7783315c1267b554b749`
  - `mc`: `0fba7bfc6e5009b31981f80f7563861190f3f8960461d0959de3836f2953b4a3`
  - `migrate`: `3d86cd6432855c65527185d33b8425c73c9980818c71aa65447e0217ef9fc65f`

## Rollback and Upgrade Transcripts (Executed, Trimmed)

Published `v1.1.0` tarball downloaded via `gh release download v1.1.0` and verified (`minicloud-v1.1.0-linux-amd64.tar.gz: OK`). Scratch databases `minicloud_rel3audit_scratch` and `minicloud_rel3audit_upgrade` were dropped afterwards.

### Rollback (`minicloud_rel3audit_scratch`)
```
--- Step 1: Migrate scratch DB to schema 8 with v1.2.0 migrate ---
Successfully applied 8 migration(s).
--- Step 2: v1.2.0 coordinator + worker (node reporting on, interval 2s) ---
GET /v1/workers: {"workers":[{"id":"w-rel3audit","version":"v1.2.0",...,"node_id":"da2f367e-6ace-48ed-8235-484ce435cdca"}]}
GET /v1/nodes: {"next_cursor":null,"nodes":[{"node_id":"da2f367e-6ace-48ed-8235-484ce435cdca","display_name":"","os":"linux","arch":"amd64","hardware_version":1,"worker_count":1,"telemetry_age_ms":995}]}
v1.2.0 echo job job_1_7b5c648ba834: "state":"SUCCEEDED"
--- Step 4: Published v1.1.0 coordinator + worker on schema 8 DB ---
v1.1.0 GET /v1/nodes: HTTP 404
v1.1.0 echo job job_1_e2aadadc355b: "state":"SUCCEEDED"
v1.1.0 cancel sleep job job_2_43576cd66657: {"job_id":"job_2_43576cd66657","message":"cancellation processed","state":"CANCEL_REQUESTED"}
--- Step 5: Roll forward to v1.2.0 (after 7s, > 3x2s expiry) ---
GET /v1/nodes/da2f367e-6ace-48ed-8235-484ce435cdca BEFORE worker restarts: "stale":true
GET /v1/nodes/da2f367e-6ace-48ed-8235-484ce435cdca RIGHT AFTER worker restarts (0.2s): "stale":false
v1.2.0 echo job job_1_fca201055437: "state":"SUCCEEDED"
```

### Upgrade (`minicloud_rel3audit_upgrade`)
```
--- Step 1: v1.1.0 migrate ---
Successfully applied 6 migration(s).
--- Step 2: v1.1.0 coordinator, queued job ---
Queued job on v1.1.0: job_1_0727e7cbf72f ("state":"QUEUED")
--- Step 3: v1.2.0 coordinator BEFORE migrate ---
v1.2.0 coordinator exit code before migrate: 1
{"level":"ERROR","msg":"database schema is behind required version","current":6,"required":8}
--- Step 4: v1.2.0 migrate ---
Successfully applied 2 migration(s).
--- Step 5: v1.2.0 coordinator + worker ---
Queued job after upgrade: job_1_0727e7cbf72f ("state":"SUCCEEDED")
```

## Gates on This Branch (Executed)

Counts reported as top-level (`^--- X`) and with subtests (`^\s*--- X`):

| Command | Exit | Top-level PASS / SKIP / FAIL | With-subtests PASS / SKIP / FAIL | Data races |
|---|---|---|---|---|
| `make gate` | 0 | 599 / 142 / 0 | 1693 / 263 / 0 | 0 |
| `make test-db` | 0 | 218 / 0 / 0 | 450 / 0 / 0 | 0 |
| `make test-security` | 0 | 84 / 0 / 0 | 240 / 0 / 0 | 0 |

`make test-outage` was not run (builder ran it: 3/0/0).

## `AGENTS.md` `[Proposed]` Change (Read)

Confirmed `38f184e` only moves handoff/audit output to `reports/` (noting specs/decision logs stay private since 2026-11-29) and keeps the section 8 formats unchanged. Two points for the owner to decide:
1. **Audit branch suffix:** section 7 step 3 still names the auditor branch `agent/<auditor>/<task-id>-review`, while every task since V2-1 has used `-audit` (e.g. `agent/gemini/REL-3-audit`).
2. **Fix-round report files:** the new text says follow-ups go into separate `reports/<builder>/<TASK-ID>-roundN.md` files, while recent tasks appended a "Fix round N" section to the same report (e.g. `reports/claude/DEV-GOPIN-1.md`).

## Stale Docs Check (Read)

- **Builder edits verified:** `docs/roadmap.md`, `docs/schema.md` (Section 6 + new Section 8 for `000008`), `docs/benchmarks/README.md` (`s5` interval on coordinator), `docs/post-v1/CURRENT_BASELINE.md` (Go `go1.27.4` and pgx `v5.13.0`), `scripts/check-go-version.sh` (line 6 comment), `docs/PROJECT_STATE.md` (sections 0 and 1), and `README.md` (Status).
- **Still stale elsewhere (outside REL-3's owned files):**
  - `README.md` settings table (around lines 246–248) is missing `MINICLOUD_NODE_REPORTING_ENABLED`, `MINICLOUD_NODE_STATE_DIR`, and `MINICLOUD_NODE_MAX_COUNT`.
  - `docs/security/findings.md` SEC-070 summary row (line 82) and detail (line 649) still say `(ADR-0022, planned)` / `once node reporting exists (V2-1, not built yet)` / `Planned tests only, none exist yet`.
