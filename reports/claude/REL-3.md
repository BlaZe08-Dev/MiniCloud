Task: REL-3 (prepare release v1.2.0: version, changelog, notes, rollback proof, stale docs)
Branch: agent/claude/REL-3
Work tip (last commit before this report): dbfd103
Date: 2026-12-01

# REL-3 final report

Base: origin/main `c3ffd72`. Builder: Claude Code (Opus 5.5). Auditor: Gemini (next). go1.27.4. Preflight: test DB `minicloud_claude_test`, `preflight OK`.
Everything below is **executed** unless it is labelled otherwise. Gate logs are in `~/gates-rel3/`, outside the repository and not committed. I did not tag, publish a release, push a tag, merge or open a PR.

## Summary
- All six items are built, one commit each, plus two follow-up commits: a release-notes fix and the checklist commit from V2.
- **Rollback (V3) works.** The published v1.1.0 coordinator and worker ran on a schema 8 database written by v1.2.0: submit, run, cancel, transient retry and lost-lease retry all worked. Rolling forward to v1.2.0 also worked. The upgrade (V4) works.
- V2 found two checklist steps that no longer worked as written, and I fixed both (list below). Only the worker reports a version at all: coordinator, mc and migrate contain no version string. "Each binary reports v1.2.0" is therefore true only for the worker.

## Commits
```
d1b5f21 chore(version): v1.2.0 (REL-3 item 1)
c160b26 docs(changelog): [1.2.0] - 2026-12-01 from [Unreleased] (REL-3 item 2)
e96b9c9 docs(release): v1.2.0 notes for v1.1.0 users, rollback as verified (REL-3 item 3)
225c1e7 docs: stale V2-1, Go 1.22 and s5 text; schema 000008; README status v1.2.0 prepared (REL-3 item 4)
260e73e docs(release): v1.2.0 notes name the node state directory default and mode check (REL-3 item 3)
2896707 docs(tasks): REL-3 active; NODE-HARDEN done; REL-4 planned (REL-3 item 5)
38f184e docs(agents): [Proposed] handoffs and audits go into reports/; specs stay private (REL-3 item 6)
dba56e3 docs(release): checklist for v1.2.0: -X with the new module path, notes path, version check (REL-3 V2)
dbfd103 docs(status): v1.2.0 prepared; REL-3 current; baseline c3ffd72 with counts both ways (REL-3 item 4)
```

## What changed, per item
1. **`internal/version/version.go`** is now `v1.2.0`. `version_test.go` checks only the format, not the value, so I left it unchanged.
2. **`CHANGELOG.md`** has a new empty `[Unreleased]` and `## [1.2.0] - 2026-12-01`.
   - The section starts with a summary paragraph and the **"Breaking for Go importers"** note.
   - The entries are grouped as Added (node model in slice order, s5, DEV-HOOKS-1, DEV-GOPIN-1), Changed (NODE-HARDEN B to E, stdlib behaviour), Changed (breaking for importers) (MOD-PATH), and Security (Go 1.27.4, dependencies, SEC-067 hardening).
   - Entry text is unchanged. `diff` of the sorted entry lines before and after shows exactly one added line.
   - That added line is the **missing V2-OD23 s5 entry**: s5 was merged in `5e59429` and had no changelog line.
   - There is **no Fixed section**: no entry fixes v1.1.0 behaviour. F-AUDIT-2 fixed code that was never released.
3. **`docs/release/v1.2.0-notes.md`** (new) follows the v1.1.0 structure and is written for a v1.1.0 user (no `MIN_INTERVAL`). It covers highlights, upgrade steps (migrations 000007 and 000008 first, then the coordinator, then workers, then go1.27.4), rollback limited to what V3 proved, behaviour changes and known limitations.
   - The behaviour changes include the extra items the reports list: the worker-side `MINICLOUD_NODE_TELEMETRY_INTERVAL` is ignored, the optional worker `node_id`, and the `display_name` rule.
   - Commit 260e73e adds the default `~/.minicloud` and the `0700` check. My first V3 run hit that check (output under V3).
4. **Stale docs:**
   - `docs/roadmap.md`: lines 6, 29 and 37 (V2-1e and NODE-HARDEN merged; V2-3 next; v1.2.0 prepared).
   - `docs/benchmarks/README.md`: the s5 interval is set on the coordinator, and the result files are unchanged.
   - `docs/schema.md`:
     - New section 8 for migration 000008: columns, constraints and backfill, the real test names (checked with `go test -list`), and next free migration `000009`.
     - Section 6 still said "on branch agent/claude/V2-0b"; it now says merged and released in v1.1.0.
   - `docs/post-v1/CURRENT_BASELINE.md`:
     - Line 14 as specified.
     - Also line 15 (pgx `v5.7.1` at the baseline, `v5.13.0` since GO-127), the same kind of stale fact.
   - `scripts/check-go-version.sh` line 6 comment: the example is now `go 1.27`/`go1.27.4`.
   - `docs/PROJECT_STATE.md` sections 0 and 1: milestone, current task, and a new first baseline entry with the counts from V1.
   - `README.md` Status: v1.2.0 prepared. It also corrects the old claim that V2-0, V2-0b and V2-2 were "merged and unreleased"; they shipped in v1.1.0.
5. **`docs/agents/TASKS.md`:**
   - REL-3 is active, with an entry.
   - NODE-HARDEN is in Done (35a1439 / c3ffd72), and its entry moved to Done details.
   - REL-4 is under "Planned".
   - The reserved migration row now reads "none, next free 000009".
6. **`AGENTS.md` [Proposed]** (commit 38f184e): section 7 steps 1 to 4 and section 8 now say the following. The formats are unchanged and no other rule changed.
   - Specs and decision logs are private since 2026-11-29.
   - The handoff goes into `reports/<builder>/<TASK-ID>.md`, and follow-ups go in `-roundN`.
   - The review goes into `reports/<auditor>/<TASK-ID>-audit.md`.
   - The existing `docs/agents/handoffs/` and `docs/agents/reviews/` files are historical.
   - **Left as is, owner to decide:** step 3 still names the audit branch `agent/<auditor>/<task-id>-review`, but practice is `-audit` (for example `agent/gemini/NODE-HARDEN-audit`). The spec said to change no other rule.

## V1 gates
The gates ran at tip `38f184e` in checklist order (log `~/gates-rel3/`). During the run, the uncommitted `RELEASE_CHECKLIST.md` edit was in the worktree (docs only). `make test-docs` was re-run after every later commit and printed `ok` each time.
```
ok:     go version go1.27.4          (check-go-version rc=0)
gofmt: []    vet rc=0    build rc=0    go clean -testcache rc=0    make test-docs ok (rc=0)
```

Counts: "top-level" greps `^--- X`; "with subtests" greps `^\s*--- X`.

| Run | rc | top-level PASS / SKIP / FAIL | with subtests PASS / SKIP / FAIL | DATA RACE |
|---|---|---|---|---|
| `env -u MINICLOUD_TEST_DATABASE_URL go test -v -count=1 ./...` | 0 | 599 / 142 / 0 | 1693 / 263 / 0 | 0 |
| `env -u MINICLOUD_TEST_DATABASE_URL make test-race` | 0 | 599 / 142 / 0 | 1693 / 263 / 0 | 0 |
| `make test-db` | 0 | 218 / 0 / 0 | 450 / 0 / 0 | 0 |
| `make test-security` | 0 | 84 / 0 / 0 | 240 / 0 / 0 | 0 |
| `make test-outage CONFIRM=minicloud-postgres` (owner approved in this session) | 0 | 3 / 0 / 0 | 4 / 0 / 0 | n/a |

These match the NODE-HARDEN gate (599 / 142 / 0).

## V2: release dry run (no tag, no release)
I ran the checklist steps 2 to 4 commands with `RELEASE_TAG=v1.2.0`. `DIST_DIR` was a scratchpad directory outside the repository, not `/tmp`.
```
version.go: var Version = "v1.2.0"
minicloud-v1.2.0-linux-amd64.tar.gz: OK                      (sha256sum -c SHA256SUMS.txt)
af5c8b37160a85a28122cbc9c4149d0fa8a2bb27eaee82e2afa77e2ff23fc7c9  minicloud-v1.2.0-linux-amd64.tar.gz
SHA256SUMS.txt lines: 1
minicloud-v1.2.0-linux-amd64.tar.gz  13736871 bytes
coordinator 11747488   mc 6725792   migrate 10084512   worker 6979744   README.md 30890
tar -tzf: minicloud-v1.2.0-linux-amd64/{worker,README.md,coordinator,migrate,mc}
go version -m: all four go1.27.4
strings <bin> | grep -cx v1.2.0: coordinator 0, worker 1, mc 0, migrate 0   (no "v1.1.0" in any)
dist worker registered with a dist coordinator, GET /v1/workers: "version":"v1.2.0"
```
The tree was dirty during the build (the checklist edit and the owner's untracked `Claude outputs/`), so the checksum above is not the release checksum. The owner builds the real one on a clean `main`.

**What I changed in `docs/release/RELEASE_CHECKLIST.md`:**
- Step 3 build flags are now `-s -w -X github.com/BlaZe08-Dev/MiniCloud/internal/version.Version=${RELEASE_TAG}`, with the new module path; the old path silently does nothing.
- `RELEASE_TAG` example: `v1.2.0`.
- Dropped the stale claim that the mc size equals v1.0.0. go1.27.4 binaries are larger: mc is 6,725,792 bytes against 5,132,440.
- Step 2 example: `v1.2.0`.
- Step 4 version check. I first wrote "`go version -m` shows the `-ldflags`", but the dry run showed that **with `-trimpath` Go does not record `-ldflags`**, so I replaced it:
  - the worker string check;
  - `GET /v1/workers`;
  - a note that coordinator, mc and migrate carry no version;
  - a note that the `mod` line shows a pseudo-version (`v1.1.1-0.20261201080650-38f184e60333+dirty`) because the tag is created after the build.
- Step 5: the notes file is `docs/release/${RELEASE_TAG}-notes.md` (it was hard-coded to v1.1.0).

## V3: rollback proof
- **Binaries:**
  - v1.1.0 is the published tarball, downloaded with `gh release download v1.1.0`. `sha256sum -c SHA256SUMS.txt` printed `minicloud-v1.1.0-linux-amd64.tar.gz: OK`, and its binaries are `go1.22.2`, module `.../Minicloud`.
  - v1.2.0 is built from c160b26 with the release flags. The code is identical to the tip; only docs changed after d1b5f21.
- **Database:** scratch database `minicloud_rel3_scratch`, coordinator on 127.0.0.1:18480 with the postgres driver, `MINICLOUD_LEASE_DURATION=5s`, startup grace `5s`.
- **First attempt failed because of my own setup:** the node state directory was `0775`. The v1.2.0 worker refused:
  ```
  "msg":"worker agent terminated with error","err":"MINICLOUD_NODE_REPORTING_ENABLED is true but the node identity cannot be loaded: node state directory .../nodestate has permissions 0775; group and other access must be off (0700); refusing, not changing it"
  ```
  I used `0700` and re-ran. The run before that one also failed on my setup: a `sleep` of 20000 ms is over the 10000 ms maximum. The transcript below is the clean run.

Transcript (trimmed; `$SP` is the scratchpad):
```
== 1. v1.2.0 migrate
Successfully applied 8 migration(s).
schema version: 8
== 2. v1.2.0 coordinator + worker, node reporting on
job job_1_d89deacfac57 -> SUCCEEDED
GET /v1/nodes: {"next_cursor":null,"nodes":[{"node_id":"d9e706ce-b94a-40eb-88ff-a4e2008f04d8",...,"hardware_version":1,"worker_count":1,"telemetry_age_ms":3723}]}
GET /v1/workers (v1.2.0):       1 "version":"v1.2.0"
rows: nodes=1 node_telemetry=1 workers_with_node=1
== 3. ROLLBACK: v1.1.0 coordinator + worker (published tarball) on schema 8
coordinator $SP/v110/minicloud-v1.1.0-linux-amd64 ready
old v1.2.0 job job_1_d89deacfac57 under v1.1.0: state SUCCEEDED
GET /v1/workers (v1.1.0): HTTP 200; versions:       1 "version":"v1.1.0"       1 "version":"v1.2.0"
GET /v1/nodes under v1.1.0: HTTP 404
-- submit + run
job job_1_31b2c8d3bff4 -> SUCCEEDED
-- cancel
job job_2_6cab3f057e9c -> RUNNING
cancel HTTP 200
job job_2_6cab3f057e9c -> CANCELLED
-- retry (sleep 3000 ms, timeout 1 s, max_attempts 2: transient timeout twice)
job job_3_194a0403eb04 -> FAILED
attempts: "attempt_no":1 "state":"FAILED" "error_class":"TRANSIENT" "attempt_no":2 "state":"FAILED" "error_class":"TRANSIENT"
-- retry after a lost lease (worker killed mid-job, new worker)
job job_4_917824634323 -> RUNNING
job job_4_917824634323 -> SUCCEEDED
attempts: "attempt_no":1 "state":"LOST" "error_class":"LEASE_EXPIRED" "attempt_no":2 "state":"COMPLETED"
coordinator v1.1.0 log lines with level:ERROR: 0
== 4. ROLL FORWARD: v1.2.0 coordinator + worker again (same node state dir)
job job_1_16bec8835807 -> SUCCEEDED
old job job_1_d89deacfac57: SUCCEEDED
old job job_1_31b2c8d3bff4: SUCCEEDED
old job job_2_6cab3f057e9c: CANCELLED
old job job_3_194a0403eb04: FAILED
old job job_4_917824634323: SUCCEEDED
GET /v1/nodes/d9e706ce-...: "telemetry_interval_ms":10000 "stale":false
rows: nodes=1 workers=4
== 5. drop minicloud_rel3_scratch
DROP DATABASE
exists after drop:      0
```

V3b uses a fixed `MINICLOUD_WORKER_ID=w-fixed` across v1.2.0, then v1.1.0, then v1.2.0, then v1.2.0 with reporting off. The script is the same kind, and the same database was recreated and then dropped (`exists after drop: 0`).
```
v1.2.0 reporting on:   workers row: w-fixed|fa5a260e-dee6-42f5-b048-5888ff32067d|t
v1.1.0:                workers row: w-fixed|fa5a260e-dee6-42f5-b048-5888ff32067d|t   (GET /v1/workers: "version":"v1.1.0", no node_id field)
v1.2.0 reporting on:   workers row: w-fixed|fa5a260e-...|t ; node hardware "version":1, telemetry "stale":false, "worker_ids":["w-fixed"]
v1.2.0 reporting off:  workers row: w-fixed||t
```

**Result:** everything I tried works.
- The one quirk: a v1.1.0 worker that re-registers under the same ID keeps the stored `workers.node_id`, because v1.1.0 does not know the column. v1.1.0 never reads it, and v1.2.0 resets the column on the next registration.
- The release notes state this, along with "do not roll the schema back" and "no SQL step needed".
- No v1.0.0-style `executes_concurrently` caveat applies: v1.1.0 already writes that column.

**Observed, not new:** job ID prefixes restart per coordinator process (`job_1_...` after each restart). IDs stay unique through the random suffix, and v1.1.0 behaves the same. No action.

## V4: upgrade proof (scratch database `minicloud_rel3_scratch`, created and dropped)
```
== 1. v1.1.0 migrate
Successfully applied 6 migration(s).
schema version: 6
== 2. v1.1.0 coordinator + worker: run jobs, then leave two queued
job job_1_ae1f4aeb8f48 -> SUCCEEDED
job job_2_db2796c67fc6 -> FAILED
queued: job_3_d568325e0e26 QUEUED, job_4_d913321addd8 QUEUED
== 3. v1.2.0 coordinator BEFORE migrating (expected refusal)
exit 1
{"level":"ERROR","msg":"database schema is behind required version","current":6,"required":8}
== 4. v1.2.0 migrate
Successfully applied 2 migration(s).
schema version: 8
== 5. v1.2.0 coordinator; old v1.1.0 worker first (coordinator upgraded before workers)
job job_3_d568325e0e26 -> SUCCEEDED
job job_4_d913321addd8 -> SUCCEEDED
old job job_1_ae1f4aeb8f48: SUCCEEDED
old job job_2_db2796c67fc6: FAILED
versions in GET /v1/workers:       2 "version":"v1.1.0"
job job_1_899a06906f9e -> SUCCEEDED
== 6. v1.2.0 worker, node reporting on
job job_2_5e9dd509e28a -> SUCCEEDED
job job_3_c0d970251548 -> FAILED
attempts: "attempt_no":1 "state":"FAILED" "error_class":"TRANSIENT" "attempt_no":2 "state":"FAILED" "error_class":"TRANSIENT"
GET /v1/nodes: {"next_cursor":null,"nodes":[{"node_id":"e704f260-...","hardware_version":1,"worker_count":1,"telemetry_age_ms":2547}]}
worker v1.2.0 errors: 0; coordinator errors: 0
DROP DATABASE
exists after drop:      0
```

## V5: `git diff --stat origin/main` (before this report)
```
 AGENTS.md                         | 24 ++++++++++++------
 CHANGELOG.md                      | 23 +++++++++++------
 README.md                         |  2 +-
 docs/PROJECT_STATE.md             |  8 +++---
 docs/agents/TASKS.md              | 22 +++++++++++------
 docs/benchmarks/README.md         |  2 +-
 docs/post-v1/CURRENT_BASELINE.md  |  4 +--
 docs/release/RELEASE_CHECKLIST.md | 18 +++++++-------
 docs/release/v1.2.0-notes.md      | 52 +++++++++++++++++++++++++++++++++++++++
 docs/roadmap.md                   |  6 ++---
 docs/schema.md                    | 11 ++++++++-
 internal/version/version.go       |  2 +-
 scripts/check-go-version.sh       |  2 +-
 13 files changed, 130 insertions(+), 46 deletions(-)
```
All 13 are owned files. This report adds `reports/claude/REL-3.md`.

## Leftovers found
I ran `git grep` for `1.22`, `BlaZe08-Dev/Minicloud` and `MIN_INTERVAL`, excluding handoffs, reviews, reports and benchmark JSON.

**Fixed (live):** CURRENT_BASELINE lines 14 and 15, the check-go-version comment, roadmap lines 6/29/37, the README status, and schema.md section 6.

**Left alone, intentional:** each of these says the old setting or path "is removed" or records the rename.
- `.env.example:41`, `README.md:248`, `docs/protocol.md:641`, `docs/security/field-limits.md:110`;
- CHANGELOG lines 14, 29 and 36;
- `internal/config` code and tests.

**Left alone, historical:**
- CHANGELOG entries in 1.1.0 and older (lines 53, 189, 217, 266);
- `docs/PROJECT_STATE.md` lines 173, 202, 216 and 240 (Phase 3 records);
- `docs/roadmap.md:71` (Phase 3 plan);
- ADR-0002 (Go 1.22 ServeMux history);
- ADR-0009 lines 56 to 75, which the dated amendment supersedes;
- ADR-0022 lines 223, 501, 534, 679 and 799, original text that Section 18 [Proposed] supersedes;
- recorded environments in `docs/benchmarks/*.md` (`go1.22.2`);
- `docs/security/findings.md:406` (archived test output);
- `internal/api/escape_test.go:294` (a comment about go1.22 behaviour).

**Stale but not owned (not changed; for a later docs task):**
- `README.md` Configuration table has no rows for `MINICLOUD_NODE_REPORTING_ENABLED`, `MINICLOUD_NODE_STATE_DIR` or `MINICLOUD_NODE_MAX_COUNT`. They are in `.env.example:42-47` and `docs/protocol.md`. I own only the README Status section.
- `docs/security/findings.md:82`, the SEC-070 summary row, still says "once node reporting exists (V2-1, not built yet)".

## Not verified / gaps
- Only the published v1.1.0 tarball was used for V3. I did not build v1.1.0 from the tag with go1.27.4.
- V3/V4 ran with one coordinator and one worker at a time. Not tried: a running job across the version switch, and `fifo_pull`.
- The release-note statement that a node shows `stale: true` after roll-forward until its worker reports is **inferred**. In the run, the worker reported at startup.
- The V2 tarball and checksum come from a dirty tree and are not release artifacts.
- No security finding is new. SEC-004 and SEC-070 are unchanged.

## Security review
- **Assumptions challenged:**
  - "a v1.1.0 coordinator works on schema 8": executed, it does;
  - "the node link survives a rollback": executed, it does, and it is harmless;
  - "the `-X` path works": executed through the worker string and `GET /v1/workers`.
- **Attacks:** none new. This task changes docs and one version string.
- **Findings:** none.

## Fix round 1
Owner decisions 2026-12-01 17:42 plus the REL-3 audit (`agent/gemini/REL-3-audit`, 2854aa7: approve, no findings). Docs only; no tag, no push of a tag.

What changed:
1. `AGENTS.md` section 7 step 3: auditor branch is `agent/<auditor>/<task-id>-audit` (was `-review`). [Proposed]: takes effect when the owner merges.
2. `AGENTS.md` section 7 step 4 and the report-file rule: builder fix rounds are an appended "Fix round N" section in `reports/<builder>/<TASK-ID>.md`. Suffix sentence now: `-audit`, `-recheck`. No other rule changed. [Proposed]
3. `docs/release/v1.2.0-notes.md`: the "(inferred; ...)" parenthetical is replaced by the executed statement from the audit. Nothing else in the notes changed.

The "Not verified / gaps" bullet above about `stale: true` being inferred is now superseded by item 3 (the audit executed it).

Verify (executed):
- `make test-docs`: rc 0.
- `make gate`: GATE PASSED; PASS/SKIP/FAIL = 599/142/0 (599 top-level PASS lines in `.gate.log`; 142 skipped as the gate prints).
- `git diff 903538d --stat` (before this report): `AGENTS.md` and `docs/release/v1.2.0-notes.md` only; with this report, only the three allowed files.
- `git grep -n -E '\-review\b|roundN' AGENTS.md`: no output, no remaining contradicting rule text.

