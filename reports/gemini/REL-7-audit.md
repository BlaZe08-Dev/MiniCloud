Task: REL-7-audit (audit the v1.4.0 release preparation before the owner tags)
Branch: agent/gemini/REL-7-audit
Work tip (last commit before this report): e0a2fe9
Date: 2026-12-08

# Review REL-7: Independent Audit of v1.4.0 Release Preparation

- **Commit reviewed:** `b4b72b4` (`origin/agent/claude/REL-7`, work tip `f17edcc` + `reports/claude/REL-7.md`).
- **Verdict:** **APPROVE** — ready to merge, run `make test-outage`, and tag `v1.4.0`.
- **Go version:** `go1.27.4` (**executed**)
- **Database preflight:** `minicloud_gemini_test`, `preflight OK` (**executed**)

## Findings

| ID | Severity | Location | Evidence label | What is wrong | Smallest fix |
|---|---|---|---|---|---|
| — | — | — | **executed** / **confirmed by code reading** | No blocker, major, or minor findings (`F-REL-7-audit-N`: none). | — |

## Check 1: Scope

- **What I did:** Ran `git diff --stat origin/main origin/agent/claude/REL-7` and inspected `internal/version/version.go`.
- **Real output:**
```
 CHANGELOG.md                                       |  20 +-
 docs/PROJECT_STATE.md                              |  18 +-
 .../0004-version-boundaries-and-compatibility.md   |   3 +
 docs/agents/TASKS.md                               |  66 +++--
 docs/release/RELEASE_CHECKLIST.md                  |  11 +-
 docs/release/v1.4.0-notes.md                       |  42 +++
 docs/roadmap.md                                    |   6 +-
 docs/security/test-plan.md                         |   4 +-
 internal/version/version.go                        |   2 +-
 reports/claude/REL-7.md                            | 318 +++++++++++++++++++++
 10 files changed, 442 insertions(+), 48 deletions(-)
```
  `internal/version/version.go:9` is `var Version = "v1.4.0"`.
- **Result:** PASS. Exactly the 10 files in `reports/claude/REL-7.md`; `internal/version/version.go` is the only non-doc change.

## Check 2: Release Notes (`docs/release/v1.4.0-notes.md`) Against Facts

- **What I did:** Verified every PR number against `git log v1.3.0..origin/agent/claude/REL-7 --merges --oneline`, every migration name and schema version against `git ls-tree --name-only v1.3.0 internal/storage/postgres/migrations/` and `internal/storage/postgres/migrations/`, every setting name and default against `docs/configuration.md`, checked for gate numbers with `grep`, and checked cited reports (`reports/claude/GATE-3.md`, `reports/gemini/GATE-3-followups.md`, `reports/gemini/V2-3h-audit.md`).
- **Real output:**
  - PR numbers in notes: `#87` (V2-3c), `#90` (V2-3d1), `#93` (V2-3d2a), `#96` (V2-3d2b), `#99` (V2-3e), `#105` (BENCH-FIX-2), `#107` (V2-3g), `#111` (V2-3h), `#113` (V2-3i), `#117` (GATE-3), `#119` (FLAKY-5) — all match `git log --merges`.
  - Schema versions: `v1.3.0` has migrations `000001`..`000008` (8); current branch adds `000009_resource_placement.sql`, `000010_dispatch_no_req_index.sql`, `000011_dispatch_waiting_index.sql` (11).
  - Settings: `MINICLOUD_RESOURCE_MEMORY_STRATEGY`, `MINICLOUD_PLACEMENT_DECLINE_COOLDOWN` (`unset`, `max(60s, 2 × MINICLOUD_NODE_TELEMETRY_INTERVAL)`, which is `60s` at the default `10s` telemetry interval), `MINICLOUD_PLACEMENT_MAX_DECLINES` (`5`), `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT` (`1h`, `0` waits forever), `MINICLOUD_ASSIGNMENT_INTERVAL` (`1s`, `100ms`..`10s`), `MINICLOUD_DISPATCH_POLICY` (`fifo_pull`), `MINICLOUD_ASSIGNMENT_BATCH_LIMIT` (`50`) — all match `docs/configuration.md`.
  - Gate numbers: `grep -rn -E '\b(855|857|239|660|366|84|601|144|265|227)\b' docs/release/v1.4.0-notes.md` returned `No gate numbers found`.
  - `F-V2-3h-audit-3` (`19.33 MiB`) confirmed in `reports/gemini/V2-3h-audit.md:42-46`.
- **Result:** PASS. No mismatches.

## Check 3: Live Spot Checks (Built `v1.4.0` vs Published `v1.3.0`)

- **What I did:** Downloaded `v1.3.0` via `gh release download v1.3.0` (`sha256sum -c SHA256SUMS.txt` -> `minicloud-v1.3.0-linux-amd64.tar.gz: OK`), built `v1.4.0` from this branch (`CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=v1.4.0"`), and ran 8 live checks (6 in-memory HTTP API checks + 2 PostgreSQL schema/rollback checks on scratch database `minicloud_rel7audit_scratch`, dropped afterwards).
- **Real output:**
  1. `POST /v1/jobs` with `requirements.os=linux`:
     - v1.4.0: `HTTP 201`, `"requirements":{"os":"linux"}` and `"unplaceable":{"reason":"no_node",...}`
     - v1.3.0: `HTTP 201`, `requirements` and `unplaceable` absent
  2. `POST /v1/jobs` with `requirements.memory_mb=128` without memory settings:
     - v1.4.0: `HTTP 400`, `{"error":{"code":"INVALID_REQUEST","message":"invalid request payload or parameters: requirements.memory_mb needs the coordinator memory settings (MINICLOUD_RESOURCE_MEMORY_*), which are not configured"}}`
     - v1.3.0: `HTTP 201` (ignored `requirements`)
  3. `POST /v1/jobs` with malformed `requirements:"bad"` (OV-12):
     - v1.4.0: `HTTP 400`, `{"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}}`
     - v1.3.0: `HTTP 201`
  4. `POST /v1/jobs` with unplaceable `requirements.os=windows` + `POST /v1/jobs/{id}/cancel`:
     - v1.4.0: `HTTP 201` (`"unplaceable":{"reason":"no_node",...}`), then `HTTP 200` (`"state":"CANCELLED"`)
  5. `POST /v1/workers/register` with `checks_resources:true` + `GET /v1/workers`:
     - v1.4.0: `HTTP 200`, `"checks_resources":true` present in `GET /v1/workers`
     - v1.3.0: `HTTP 200`, `checks_resources` absent in `GET /v1/workers`
  6. Poll zero-requirement job + `POST /v1/jobs/{id}/attempts/{attempt_id}/decline`:
     - v1.4.0: `HTTP 409`, `{"error":{"code":"DECLINE_NOT_ALLOWED","message":"decline not allowed: the job has no memory demand or the attempt has no node"}}`
     - v1.3.0: `HTTP 404`, `404 page not found`
  7. `v1.4.0` coordinator on schema 8 (after `v1.3.0` `migrate` printed `Successfully applied 8 migration(s).`):
     - `v1.4.0 coordinator exit code: 1`, `{"time":"2026-12-08T14:44:03.596804176+05:30","level":"ERROR","msg":"database schema is behind required version","current":8,"required":11}`
  8. `v1.3.0` `migrate`, `coordinator`, and `worker` on schema 11 (after `v1.4.0` `migrate` printed `Successfully applied 3 migration(s).`):
     - `v1.3.0` `migrate`: `Database is already up to date. 0 migrations applied.`
     - `v1.3.0` echo job on schema 11: `"state":"SUCCEEDED"`, `"output":"{\"echo\":{\"msg\":\"rollback-ok\"}}"`
     - Scratch DB dropped afterwards (`DROP DATABASE`).
- **Result:** PASS.

## Check 4: `CHANGELOG.md` `[1.4.0]`

- **What I did:** Compared `CHANGELOG.md` `[1.4.0]` against `git log v1.3.0..origin/agent/claude/REL-7 --merges --oneline`.
- **Real output:** Every non-doc, non-test-only, non-CI-only merge since `v1.3.0` (`V2-3a`..`V2-3i`, `V2-3d2b-fix2`, `BENCH-FIX-1`, `BENCH-FIX-2`, `GATE-3`, `FLAKY-5`) is listed under `[1.4.0]` with its PR/merge commit; docs-only, test-only (`FLAKY-4`), measurement-only (`V2-3h-measure`, `V2-3f-investigate`, `FLAKY-5-investigate`, cited in their parent entries), and CI-only (`WORKFLOW-1`) merges are omitted or cited as in `REL-5`. No line in `[1.4.0]` lacks a merge.
- **Result:** PASS.

## Check 5: `docs/release/RELEASE_CHECKLIST.md`

- **What I did:** Checked `Makefile` targets (`test-compat`, `test-stress`) and ran the Step 1 chained subshell (without `make test-outage`) using `MINICLOUD_TEST_DATABASE_URL` from `~/MiniCloud-gemini/.env`.
- **Real output:** `Makefile:159` (`test-stress: go-version`), `Makefile:172-173` (`export COMPAT_TAG := $(COMPAT_TAG)`, `test-compat: go-version`). Step 1 chained subshell exited `0` (`Step 1 chained subshell rc=0`).
- **Result:** PASS.

## Check 6: Dry Run of Steps 3 and 4 (`RELEASE_TAG=v1.4.0`)

- **What I did:** Created local annotated tag `v1.4.0` on `agent/gemini/REL-7-audit`, built two clean tarballs outside the repo with separate `GOCACHE` directories (the second with `umask 077`), compared checksums, inspected `tar -tvzf`, `go version -m`, `strings`, and `mc help`, then deleted the local tag.
- **Real output:**
```
=== Build 1 SHA256SUMS ===
minicloud-v1.4.0-linux-amd64.tar.gz: OK
22d597e23ede436a7e3ea8374ecd4266d4cec35708cfbf812ac9ee8d36952d44  minicloud-v1.4.0-linux-amd64.tar.gz
=== Build 2 SHA256SUMS ===
minicloud-v1.4.0-linux-amd64.tar.gz: OK
22d597e23ede436a7e3ea8374ecd4266d4cec35708cfbf812ac9ee8d36952d44  minicloud-v1.4.0-linux-amd64.tar.gz
=== cmp tarballs ===
TARBALLS BYTE-IDENTICAL
=== go version -m (go and mod lines) ===
/tmp/rel7audit-b1-Jy3uRi/minicloud-v1.4.0-linux-amd64/coordinator: go1.27.4
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.4.0	
/tmp/rel7audit-b1-Jy3uRi/minicloud-v1.4.0-linux-amd64/worker: go1.27.4
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.4.0	
/tmp/rel7audit-b1-Jy3uRi/minicloud-v1.4.0-linux-amd64/mc: go1.27.4
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.4.0	
/tmp/rel7audit-b1-Jy3uRi/minicloud-v1.4.0-linux-amd64/migrate: go1.27.4
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.4.0	
=== strings | grep -cx v1.4.0 ===
coordinator 0
worker 1
mc 0
migrate 0
=== mc help (first line) ===
MiniCloud CLI (mc)
Deleted tag 'v1.4.0' (was 2683d22)
=== tag checks ===
git tag -l v1.4.0: []
git ls-remote --tags origin v1.4.0: []
```
- **Result:** PASS.

## Check 7: ADR-0004 Amendment (`docs/adr/0004-version-boundaries-and-compatibility.md`)

- **What I did:** Inspected `git diff origin/main origin/agent/claude/REL-7 -- docs/adr/0004-version-boundaries-and-compatibility.md` and ran `grep -rn "CREATE.*INDEX" internal/storage/postgres/migrations/`.
- **Real output:** Original sentence ("Schema migrations must be idempotent and non-blocking.") is unchanged; amendment added below it. All 8 cited migrations (`000001`, `000002`, `000004`, `000005`, `000007`, `000009`, `000010`, `000011`) contain `CREATE INDEX` or `CREATE UNIQUE INDEX`.
- **Result:** PASS.

## Check 8: Status Docs

- **What I did:** Checked `docs/PROJECT_STATE.md`, `docs/roadmap.md`, and `docs/security/test-plan.md`.
- **Real output:** `docs/PROJECT_STATE.md` and `docs/roadmap.md` state `v1.4.0` is prepared, not yet tagged; owner decisions and post-release queue are recorded; `docs/security/test-plan.md` §2.2 stress rows cite `tests/stress/stress_test.go`, `make test-stress`, and `reports/claude/GATE-3.md`, all of which exist.
- **Result:** PASS.

## Check 9: Gates on This Branch

- **What I did:** Ran `make gate`, `make test-db`, `make test-security`, `make test-compat COMPAT_TAG=v1.3.0`, and `make test-stress` (against `minicloud_gemini_test`). Did not run `make test-outage`.
- **Real output:**
```
make gate rc=0
PASS 857 SKIP 239 FAIL 0
DB COVERAGE OK: 660 database skips, each in exactly one target

test-db rc=0
PASS 366 SKIP 0 FAIL 0 DATA_RACE 0

test-security rc=0
PASS 84 SKIP 0 FAIL 0 DATA_RACE 0

test-compat rc=0
PASS: test-compat v1.3.0 (schema minicloud_gemini_test.compat_v1_3_0_712501 at this tree's latest migration)

test-stress rc=0
--- PASS: TestStress_Burst (93.22s)
    --- PASS: TestStress_Burst/round_robin (52.42s)
    --- PASS: TestStress_Burst/fifo_pull (40.80s)
--- PASS: TestStress_WorkerSaturation (114.28s)
    --- PASS: TestStress_WorkerSaturation/slots1/round_robin (74.12s)
    --- PASS: TestStress_WorkerSaturation/slots1/fifo_pull (7.00s)
    --- PASS: TestStress_WorkerSaturation/slots2/round_robin (26.13s)
    --- PASS: TestStress_WorkerSaturation/slots2/fifo_pull (7.03s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/stress	207.515s
```
- **Result:** PASS.
