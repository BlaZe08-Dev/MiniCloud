Task: REL-5 (prepare release v1.3.0; the owner tags and publishes)
Branch: agent/claude/REL-5
Work tip (last commit before this report): c1c96e2
Date: 2026-12-03

# Handoff REL-5

Branch / last commit: `agent/claude/REL-5`, based on `origin/main` `fc62bac`, work tip `c1c96e2`. Builder: Claude Code (Opus 5.5). Auditor: Gemini (`agent/gemini/REL-5-audit`). go1.27.4. Preflight: test DB `minicloud_claude_test`, `preflight OK`.
Everything below is **executed** unless it carries another label. Gate logs are in `~/gates-rel5/`, outside the repository and not committed. I did not tag, publish a release, merge or open a PR. I did not run `make test-outage` (that is the owner's step at release time).

## Summary
- All six build items are done, with one commit each and a follow-up baseline commit.
- **Gates:** `make gate` passed on the tip: `PASS 601 SKIP 144 FAIL 0`, `DB COVERAGE OK`. `make test-db` passed 227/0/0 and `make test-security` 84/0/0.
- **Dry run:** the checklist dry run with `v1.3.0` produced four go1.27.4 binaries, and only the worker carries `v1.3.0`. **Two builds gave byte-identical binaries**, but the tarball checksum is not reproducible (details under V2).
- **Live `curl`:** every behaviour change in the notes was checked against v1.3.0 and the published v1.2.0, and all 16 rows match the notes.
- **Rollback:** the published v1.2.0 (its `SHA256SUMS.txt` checked) started and ran jobs on a database written by v1.3.0, and rolling forward to v1.3.0 worked.

## Commits
```
0a050f8 chore(version): v1.3.0 (REL-5 item 1)
41d99d1 docs(changelog): [1.3.0] - 2026-12-03 from [Unreleased]; add C4 and ADR-0023 (REL-5 item 2)
66a35eb docs(release): v1.3.0 notes from NEXT-notes, checked live; delete NEXT-notes (REL-5 item 3)
bc6c3de docs(release): checklist uses make gate, an idle agent's .env, v1.3.0 examples (REL-5 item 4)
d7c4693 docs(adr): ADR-0023 accepted at merge d6e7b7d; OV-5/7/9/10/13 Decided at acceptance (REL-5 item 5)
68a8cc0 docs(status): v1.3.0 prepared, not yet tagged; REL-5 active; C4 part 1, REL-5-PREP, V2-3-ADR done (REL-5 item 6)
c1c96e2 docs(status): REL-5 baseline counts (REL-5 item 6)
```

## What changed, per item
1. **`internal/version/version.go`:** `var Version = "v1.3.0"`. `version_test.go` checks the format only, so I left it unchanged.
2. **`CHANGELOG.md`:** a new empty `[Unreleased]` above `## [1.3.0] - 2026-12-03`, with a summary paragraph in the `[1.2.0]` style.
   - **Completeness check** against `git log --merges v1.2.0..origin/main` and REL-5-PREP §2:
     - C1, C3, C3b, GATE-1 and GATE-2 were already listed.
     - **Added, because they were missing:** C4 part 1 (`make bench-db`, `36e0c84`; the test name `TestBenchDB` was checked with `go test -tags benchdb -list`) and ADR-0023 accepted (`d6e7b7d`, design only).
     - Not added: docs-only and test-only merges, as REL-5-PREP §2 lists them.
   - **One edit to existing entry text:** I removed ` [Proposed until merged]` from the three ADR-0004 amendment citations. ADR-0004 lines 66, 74 and 83 already say `Status: Accepted (... merged in ...)`. Gemini noted this label in REL-5-PREP §2 and left it.
3. **`docs/release/v1.3.0-notes.md`:** made with `git mv` from `NEXT-notes.md`, then rewritten, so `NEXT-notes.md` is deleted.
   - DRAFT status removed; release date 2026-12-03; it points to `[1.3.0]`. Highlights now include C4 and ADR-0023.
   - **Checked against the code** (confirmed by code reading):
     - seven `decodeJSONBody` call sites (`internal/api/handlers.go:216,389,456,517,583`, `internal/api/nodes.go:28,58`);
     - the options at `handlers.go:112`;
     - the `AttemptResponse` fields at `handlers.go:300-313`;
     - the GATE files exist;
     - no `lease_token_hash` reader under `cmd/` or `internal/worker`;
     - the `"node_id":null` correction at `v1.2.0-notes.md:58`.
   - **Two claims corrected or narrowed from the draft:**
     - The 1 MiB boundary is stated exactly, because the live test showed it: 1048576 bytes accepted, 1048577 rejected.
     - "Check strict clients" now says that `mc` forwards a user payload as given (`cmd/mc/main.go:103` marshals a `json.RawMessage`), so that payload must follow the rules too.
   - **Upgrade section:** no migration (`migrate` prints `Database is already up to date. 0 migrations applied.`); replace the binaries, coordinator first. A v1.2.0 worker against a v1.3.0 coordinator was verified (V4b).
   - **Rollback section:** now states what was executed, including that v1.3.0 hides `lease_token_hash` on attempts written by v1.2.0 after rolling forward.
4. **`docs/release/RELEASE_CHECKLIST.md`:**
   - Step 1: `make gate` replaces the manual list (gofmt, vet, build, `go clean -testcache`, test-docs, unset `go test -v`, `make test-race`). The gate runs `-race -count=1` and `check-db-coverage.sh`.
   - The subshell comment now says "an idle agent's `.env`" and names both agents' files.
   - The counting note says that `make gate` prints the counts.
   - Version examples: `v1.3.0` in steps 2 and 3, and the pseudo-version example `v1.2.1-0.<date>-<commit>` in step 4 (the dry run below shows exactly that prefix).
5. **ADR-0023:**
   - The status line now reads `Accepted (2026-12-03, owner decision; merged in d6e7b7d, audit fc62bac; design only, not yet implemented)` and names the five OVs.
   - The Section 16 status sentence and the five OV rows (OV-5, OV-7, OV-9, OV-10, OV-13) now say "Decided at acceptance (merge `d6e7b7d`, 2026-12-03)".
   - No design text changed (`git diff origin/main -- docs/adr/0023-resource-aware-placement.md` touches lines 5, 681, 689, 691, 693, 694 and 697 only).
6. **Status docs:**
   - **`docs/PROJECT_STATE.md` §0:** a new "Release prepared (v1.3.0)" bullet; the milestone, current task and merged lists are updated; the baseline uses this branch's counts. §1 has the milestone and release lines.
   - **`README.md`:**
     - The table row and Status line say v1.3.0 is prepared, not yet tagged.
     - The badge stays at v1.2.0, because a v1.3.0 link would 404 until the tag exists; REL-6 changes it.
     - The "Next: V2-3" line points to ADR-0023, and a `make bench-db` line is added, because README documents make targets.
   - **`docs/roadmap.md`:** lines 6, 29 and 39.
   - **`docs/agents/TASKS.md`:**
     - REL-5 is Active, with an entry.
     - V2-3-ADR, REL-5-PREP, C4 part 1 and DOC-SYNC-9 are in Done; DOC-SYNC-9 was still listed as Active although merged in `b08b238`.
     - The V2-3-ADR and DOC-SYNC-9 entries moved to Done task details.
     - FLAKY-4 and C4 part 2 are under "Not started" as owner-approved and queued, and the old C4 candidate line now says that part 1 is done.

## V1: gates
Run on this branch (the DB suites ran at `68a8cc0`; after that commit, only `docs/PROJECT_STATE.md` changed). `make test-db` and `make test-security` ran in the checklist subshell form with `~/MiniCloud-claude/.env` (`minicloud_claude_test`).
```
$ make gate            (tip c1c96e2)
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
GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
rc=0
```
```
test-db rc=0
test-db.log PASS 227 SKIP 0 FAIL 0 DATA_RACE 0
test-security rc=0
test-security.log PASS 84 SKIP 0 FAIL 0 DATA_RACE 0
```
An earlier `make gate` run at `d7c4693` also passed (601/144/0). Docs were being edited during that run, so I re-ran the gate on the tip.

## V2: checklist dry run (`RELEASE_TAG=v1.3.0`, output in `/tmp`, no tag)
Checklist steps 3 and 4, at `68a8cc0`. The tree had the owner's untracked `Claude outputs/` directory, so the `mod` line says `+dirty`, and these artifacts are not the release artifacts.
```
-- sha256sum -c SHA256SUMS.txt
minicloud-v1.3.0-linux-amd64.tar.gz: OK
-- SHA256SUMS.txt (1 line)
6014174946dce257843ab0c81e6a251091701bce1ea08929f3a1ef19f2a5c8de  minicloud-v1.3.0-linux-amd64.tar.gz
-- tar -tzf
minicloud-v1.3.0-linux-amd64/
minicloud-v1.3.0-linux-amd64/worker
minicloud-v1.3.0-linux-amd64/README.md
minicloud-v1.3.0-linux-amd64/coordinator
minicloud-v1.3.0-linux-amd64/migrate
minicloud-v1.3.0-linux-amd64/mc
-- sizes
/tmp/minicloud-v1.3.0-linux-amd64.tar.gz 13738663
/tmp/minicloud-v1.3.0-linux-amd64/coordinator 11747488
/tmp/minicloud-v1.3.0-linux-amd64/mc 6725792
/tmp/minicloud-v1.3.0-linux-amd64/migrate 10084512
/tmp/minicloud-v1.3.0-linux-amd64/README.md 33605
/tmp/minicloud-v1.3.0-linux-amd64/worker 6979744
-- go version -m
/tmp/minicloud-v1.3.0-linux-amd64/coordinator: go1.27.4
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/coordinator
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.2.1-0.20261203085354-68a8cc0e322c+dirty
/tmp/minicloud-v1.3.0-linux-amd64/worker: go1.27.4
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/worker
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.2.1-0.20261203085354-68a8cc0e322c+dirty
/tmp/minicloud-v1.3.0-linux-amd64/mc: go1.27.4
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/mc
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.2.1-0.20261203085354-68a8cc0e322c+dirty
/tmp/minicloud-v1.3.0-linux-amd64/migrate: go1.27.4
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/migrate
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.2.1-0.20261203085354-68a8cc0e322c+dirty
-- strings <bin> | grep -cx v1.3.0 (and v1.2.0)
coordinator v1.3.0=0 v1.2.0=0
worker v1.3.0=1 v1.2.0=0
mc v1.3.0=0 v1.2.0=0
migrate v1.3.0=0 v1.2.0=0
-- mc help (first line)
MiniCloud CLI (mc)
-- sha256 of each binary
c3324f6282786a9c939d76fd5e1f774d0749fcc57a6ab6f31eec8ec1e6c9ab9c  coordinator
a462693a9523172c76962911d478d070f6221146434498c316cc43be580a3009  worker
e6982a695968012c20c758861c867b1ec13482e76f4b43133ca3eedb151592a5  mc
94e685fc2bc6b6599a6c9bc2b57cd6c84a627829c75ddbda5817dd4c9bdf3441  migrate
bef07ac73fe39a5c48cca26bd896b72e14c37dfe0a275c63c4148b6ca977ba46  README.md
```
**Second build:** the same script with a fresh, empty `GOCACHE`, so it could not reuse the first build's outputs:
```
coordinator identical
worker identical
mc identical
migrate identical
README.md identical
build1/minicloud-v1.3.0-linux-amd64.tar.gz build2/minicloud-v1.3.0-linux-amd64.tar.gz differ: byte 188, line 1
tarball differs
binary sha256 lines identical
b839658770879c0e417252d0ab178d31a77c2af9984746f81742af6feb602a24  minicloud-v1.3.0-linux-amd64.tar.gz
```
- **The binaries are byte-identical.**
- **The tarball is not:** the uncompressed tar streams differ as well (`11e1735e...` against `b07f4772...`), and the entries carry the build time as mtime.
  - Cause (**inferred**): per-second file mtimes, and the gzip header time.
  - Effect: `SHA256SUMS.txt` is specific to the owner's own build. That is expected under the current checklist, and it is not a defect.
  - Possible later fix, **not made** because it is outside this task: `tar --sort=name --mtime=<commit time> --owner=0 --group=0` and `gzip -n`.

## V3: live `curl` table (in-memory coordinator, `MINICLOUD_STORAGE_DRIVER=memory`)
- v1.3.0 is the coordinator built from this branch.
- v1.2.0 is the published tarball. `sha256sum -c SHA256SUMS.txt` printed `minicloud-v1.2.0-linux-amd64.tar.gz: OK`, and the worker reports go1.27.4 and `v1.2.0`.
- The script is the same for both and is kept in my scratchpad, not committed. Row 5 uses a `sleep` job that only worker `w5` supports, because under v1.2.0 the duplicate-name registrations are accepted and those idle workers would otherwise take round-robin reservations.

v1.3.0:
```
| case | request | HTTP | response (first 120 bytes) |
|---|---|---|---|
| 1 trailing value (submit) | POST /v1/jobs | 400 | {"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}} |
| 1 trailing value (register) | POST /v1/workers/register | 400 | {"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}} |
| 1 trailing whitespace within 1 MiB | POST /v1/jobs | 201 | {"id":"job_1_717f2760e23c","task_type":"echo","payload":{},"state":"QUEUED","priority":0,"max_attempts":3,"timeout_secon |
| 2 duplicate in payload | POST /v1/jobs | 400 | {"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}} |
| 2 case-duplicate documented field | POST /v1/workers/register | 400 | {"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}} |
| 2 a and A inside payload | POST /v1/jobs | 201 | {"id":"job_2_0131d1e42231","task_type":"echo","payload":{"a":1,"A":2},"state":"QUEUED","priority":0,"max_attempts":3,"ti |
| 2 unknown field still ignored | POST /v1/jobs | 201 | {"id":"job_3_4f6054697a0c","task_type":"echo","payload":{},"state":"QUEUED","priority":0,"max_attempts":3,"timeout_secon |
| 3 padded to 1048577 bytes | POST /v1/jobs | 400 | {"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}} |
| 3 padded to 1048576 bytes | POST /v1/jobs | 201 | {"id":"job_4_037bcc8a1b5f","task_type":"echo","payload":{},"state":"QUEUED","priority":0,"max_attempts":3,"timeout_secon |
| 4 raw 0xff in payload (submit) | POST /v1/jobs | 400 | {"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}} |
| 4 raw 0xff in ignored member name (submit) | POST /v1/jobs | 400 | {"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}} |
| 4 valid non-ASCII (submit) | POST /v1/jobs | 201 | {"id":"job_5_2cdb30720642","task_type":"echo","payload":{"m":["é","日本"]},"state":"QUEUED","priority":0,"max_attempt |
| 4 raw 0xff on another path (register) | POST /v1/workers/register | 200 | {"heartbeat_interval_seconds":2,"status":"REGISTERED"} |
| 4 register stored U+FFFD | GET /v1/workers | - | "id":"w-u","version":"v�1" |
| 5 attempts listing | GET /v1/jobs/job_6_1e3489ada2fa/attempts | 200 | keys: attempt_no attempts exit_code id job_id lease_expires_at output started_at state worker_id  |
| 5 lease material in listing | grep -c lease_token | - | 0 |

coordinator ERROR log lines: 0
```
v1.2.0 (same requests; status column):
```
| 1 trailing value (submit) | 201 |
| 1 trailing value (register) | 200 |
| 1 trailing whitespace within 1 MiB | 201 |
| 2 duplicate in payload | 201 |
| 2 case-duplicate documented field | 200 |
| 2 a and A inside payload | 201 |
| 2 unknown field still ignored | 201 |
| 3 padded to 1048577 bytes | 201 |
| 3 padded to 1048576 bytes | 201 |
| 4 raw 0xff in payload (submit) | 201 |
| 4 raw 0xff in ignored member name (submit) | 201 |
| 4 valid non-ASCII (submit) | 201 |
| 4 raw 0xff on another path (register) | 200 |
| 4 register stored U+FFFD | - |
| 5 attempts listing | 200 |
| 5 lease material in listing | - |

coordinator ERROR log lines: 0
```
v1.2.0 row 5 in full:
```
| 5 attempts listing | GET /v1/jobs/job_11_3c18da3cd83f/attempts | 200 | keys: attempt_no attempts exit_code id job_id lease_expires_at lease_token_hash output started_at state worker_id  |
| 5 lease material in listing | grep -c lease_token | - | 1 |
```
- Every row matches the notes. Rows 1 to 4 return 400 on v1.3.0, and the same requests return 201 or 200 on v1.2.0.
- The boundary and still-valid rows behave the same on both releases: trailing whitespace, `a`/`A` in `payload`, an unknown field, exactly 1048576 bytes, valid non-ASCII, and U+FFFD on register.
- `lease_token_hash` appears on v1.2.0 only.
- The job IDs on v1.3.0 (`job_4` then `job_5` around the two rejected UTF-8 submits) agree with "stores no job", but this alone does not prove it (**inferred**). `TestPostgresSubmit_InvalidUTF8NotStored` covers it.

## V4: rollback and roll-forward (scratch database `minicloud_rel5_scratch`, created and dropped)
- v1.3.0 is coordinator, worker and migrate built with the release flags at `41d99d1`; the Go code is the same as the tip.
- v1.2.0 is the published tarball (checked above). Postgres driver, 127.0.0.1:18480, default settings, node reporting off.
```
== 0. create minicloud_rel5_scratch
NOTICE:  database "minicloud_rel5_scratch" does not exist, skipping
DROP DATABASE
CREATE DATABASE
== 1. v1.3.0 migrate
Successfully applied 8 migration(s).
schema version: 8
== 2. v1.3.0 coordinator + worker
coordinator v130 ready: {"status":"ready"}
job job_1_86081b4afa28 -> SUCCEEDED
trailing-data submit under v1.3.0: HTTP 400
attempts of job_1_86081b4afa28 contain lease_token_hash: 0
GET /v1/workers versions:       1 "version":"v1.3.0" 
== 3. ROLLBACK: v1.2.0 (published tarball) on the same database
v1.2.0 migrate: Database is already up to date. 0 migrations applied.
coordinator v120 ready: {"status":"ready"}
old v1.3.0 job job_1_86081b4afa28 under v1.2.0: SUCCEEDED
job job_1_d28a04ae2690 -> SUCCEEDED
job job_2_29a6c55289ef -> RUNNING
cancel HTTP 200
job job_2_29a6c55289ef -> SUCCEEDED
trailing-data submit under v1.2.0 (protection lost): HTTP 201
attempts of job_1_d28a04ae2690 contain lease_token_hash (protection lost): 1
GET /v1/workers versions:       1 "version":"v1.2.0"       1 "version":"v1.3.0" 
coordinator v1.2.0 ERROR lines: 0; worker v1.2.0 ERROR lines: 0
== 4. ROLL FORWARD: v1.3.0 again
v1.3.0 migrate: Database is already up to date. 0 migrations applied.
coordinator v130b ready: {"status":"ready"}
job job_1_00d0664a79e3 -> SUCCEEDED
old job job_1_86081b4afa28: SUCCEEDED
old job job_1_d28a04ae2690: SUCCEEDED
old job job_2_29a6c55289ef: SUCCEEDED
attempts of job_1_d28a04ae2690 (written by v1.2.0) contain lease_token_hash under v1.3.0: 0
coordinator ERROR lines: v130=0 v130b=0
rows: jobs=5 attempts=4 workers=3 schema=8
== 5. drop minicloud_rel5_scratch
DROP DATABASE
exists after drop: 0
```
- The v1.2.0 coordinator started on the schema 8 database that v1.3.0 wrote. It read the v1.3.0 job and ran new jobs, with 0 ERROR lines from coordinator and worker.
- v1.2.0's own `migrate` did nothing.
- The roll-forward read every v1.2.0 job, and v1.3.0 hides `lease_token_hash` on attempts that v1.2.0 wrote.
- **Cancel row:** `cancel HTTP 200`, then `SUCCEEDED`. I asked v1.2.0 to cancel an 8 s `sleep` while it was RUNNING. This is the documented behaviour (ADR-0016 §1.3): RUNNING goes to `CANCEL_REQUESTED`, and the worker learns of the cancel only at its 10 s renewal, so a valid completion before that wins. REL-3 got `CANCELLED` with a different timing. It is not a regression, and the notes do not claim a cancel result for rollback.

V4b, a v1.2.0 worker against a v1.3.0 coordinator (in-memory), for the upgrade order in the notes:
```
v1.3.0 coordinator + v1.2.0 worker: job job_1_40d8200d85a6 -> "state":"SUCCEEDED"
workers: "version":"v1.2.0"
ERROR lines coord=0 worker=0
```

## V5: `git diff --stat origin/main` (before this report)
```
 CHANGELOG.md                              | 12 +++-
 README.md                                 |  9 +--
 docs/PROJECT_STATE.md                     | 11 ++--
 docs/adr/0023-resource-aware-placement.md | 14 ++---
 docs/agents/TASKS.md                      | 30 ++++++----
 docs/release/NEXT-notes.md                | 90 ------------------------------
 docs/release/RELEASE_CHECKLIST.md         | 24 ++++----
 docs/release/v1.3.0-notes.md              | 91 +++++++++++++++++++++++++++++++
 docs/roadmap.md                           |  6 +-
 internal/version/version.go               |  2 +-
 10 files changed, 152 insertions(+), 137 deletions(-)
```
All 10 are owned files. This report adds `reports/claude/REL-5.md`.

## Tests added
None. This task changes docs and one version string.

## Known gaps / not verified
- `make test-outage`: not run (the owner runs it at release time).
- The dry-run artifacts come from a `+dirty` tree (the owner's untracked `Claude outputs/`), so they are not release artifacts. The tarball checksum also changes from build to build (V2).
- Rollback ran with one coordinator and one worker at a time. Not tried: a job running across the version switch, `fifo_pull`, and node reporting.
- The legacy-data SQL query in the notes was not re-run; it is unchanged from C3b and its audit.
- The README badge still says v1.2.0, on purpose (item 6).

## Open questions for the orchestrator
1. **FLAKY-4:** no description exists in the repository or the spec, so the TASKS entry is a placeholder ("spec is private"). Please supply the title.
2. **ADR-0023 conditional wording:** these still say "Proposed ... becomes Decided when the owner merges", which is true as history but reads as pending:
   - line 15 (Labels);
   - row A15 (line 48);
   - the Section 16 intro clause;
   - "Values still open" (lines 706 to 709), which also lists the setting name and ranges of `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT`, the cool-down and the cap.

   The spec limited me to the status lines and the OV table, so I left them. Should those values also count as Decided at acceptance?
3. **`docs/roadmap.md` line 39** still describes V2-3 as "deterministic ranking ... filter-and-score". I added that ADR-0023 supersedes the ranking (OV-6) and left the rest of the row's design summary unchanged.
4. **Reproducible tarball** (V2): adopt the `tar`/`gzip -n` flags in the checklist? Owner decision.

## Security review
- **Assumptions challenged:**
  - "every rejection in the notes is real": executed for both releases (V3);
  - "rolling back is safe without SQL": executed (V4);
  - "first-party clients are unaffected": the worker was executed in V4 and V4b; `mc` was confirmed by code reading, and the notes now flag user payloads passed through `mc`;
  - "`-X` sets the version": executed (the worker string).
- **Attacks:** none new. The curl table exercises SEC-038, SEC-039, SEC-071 and the SEC-069 hash part on both versions; all are closed in v1.3.0 and open in v1.2.0, as the notes' rollback section says.
- **Findings:** none. No secret or `.env` value is in any committed file; the scratch database URL was derived from `.env` inside the script and never printed. SEC-004, SEC-069 (output part) and SEC-070 are unchanged.

## Fix round 1
Date: 2026-12-03. Work tip before this section: `61ccf6b`. The inputs were the orchestrator's answers to my three open questions, plus an owner approval for three README corrections. Everything below is **executed** unless it carries another label. I did not tag or merge to `main`, and I did not run `make test-outage`.

### Commits
```
45c7c53 Merge origin/main into agent/claude/REL-5 (REL-5 fix round 1)
16265b5 docs(adr): ADR-0023 conditional lines read as history; ranges and timeout name decided at acceptance (REL-5 fix 1)
a5d4a18 docs(tasks): FLAKY-4 entry (REL-5 fix 1)
fbab87f docs(release): reproducible tarball step in the checklist (REL-5 fix 1)
61ccf6b docs(readme): V2-3 ADR status and OV-6 placement wording, owner-approved (REL-5 fix 1)
```

### 1. Merge of `origin/main` (`1327190`)
- **Merge commit:** `45c7c53` (`--no-ff`, no rebase). It brought in `1802926`, `19fc9a1`, `fc940b4`, `8cc741e`, `406a2a9` and `1327190`. Those commits change only `README.md`, `.github/workflows/cli-walkthrough.yml`, `assets/readme/minicloud-cli.gif` and `scripts/render_cli_walkthrough.py`. `docs/roadmap.md` and `docs/PROJECT_STATE.md` did not change on `main`, so my wording there stands. The roadmap clarification `19fc9a1` is in README's Roadmap section.
- **One conflict, unlike the spec's `merge-tree` note.** The conflict was in `README.md`, in the Status "Release" bullet: the owner rewrote the same line that REL-5 item 6 had changed.
- **Resolution:** I kept the owner's bullet verbatim and put one clause in front of it: "v1.3.0 prepared, not yet tagged (REL-5, 2026-12-03): the C1, C3 and C3b `/v1` security fixes, no migration; [notes]". My earlier "Next: V2-3 ..." sentence is dropped in favour of the owner's text.
- My other README lines merged cleanly: the "Current release" table row and the `make bench-db` line.
- The walkthrough GIF, its renderer and the workflow are untouched (they are not in `git diff --stat origin/main` above).

### 2. Contradictions in the owner's text, and the owner's approval
Before the approval I found three places where the owner's new README text contradicts the release facts. I changed nothing until the approval:
1. In Status, "its ADR is in progress": ADR-0023 is accepted (merge `d6e7b7d`).
2. In Roadmap (intro, `19fc9a1`), "V2-3 ADR work is in progress": the same fact. The V2 bullet's "its ADR is in progress after the owner decisions" also repeats it.
3. In the Roadmap V2 bullet, "deterministic ranking": ADR-0023 OV-6 (option A) is a filter, then round-robin, with no ranking.

**Owner approval (2026-12-03, in this session, verbatim):** "Owner approval: in README.md, correct only the three contradictions you listed: V2-3 ADR status → "ADR-0023 accepted (2026-12-03, merge d6e7b7d); V2-3 implementation not started" in Status and in Roadmap, and "deterministic ranking" → "a resource filter, then round-robin (ADR-0023 OV-6)". Keep all other owner text unchanged, and record this approval in the fix-round report."

**Applied in `61ccf6b`:** three README lines changed. Every other word of the owner's text is unchanged.
```
Status (line 40)
  before: owner inputs OD-21, OD-22 and OD-24 have been answered, and its ADR is in progress.
  after:  owner inputs OD-21, OD-22 and OD-24 have been answered; ADR-0023 accepted (2026-12-03, merge `d6e7b7d`); V2-3 implementation not started.
Roadmap intro (line 384)
  before: V2-3 ADR work is in progress
  after:  ADR-0023 accepted (2026-12-03, merge `d6e7b7d`); V2-3 implementation not started
Roadmap V2 bullet (line 387)
  before: hard constraints, deterministic ranking and auditable placement decisions; its ADR is in progress after the owner decisions.
  after:  hard constraints, a resource filter, then round-robin (ADR-0023 OV-6) and auditable placement decisions; ADR-0023 accepted (2026-12-03, merge `d6e7b7d`); V2-3 implementation not started.
`git diff --stat 45c7c53 61ccf6b -- README.md`: README.md | 6 +++---
```

**Not changed (not in the approval):** the README's other wording about C1/C3/C3b as "V2 security/fault follow-ups" or "security and compatibility follow-ups". It is a framing choice, not a contradiction of the release facts.

### 3. The three answers
- **FLAKY-4** (`a5d4a18`): the TASKS "Not started" entry now names the test and its location, `TestPostgresWiring_BurstConcurrentJobs_WithMidRunCoordinatorRestart` (`tests/integration/postgres_wiring_test.go:495`; name checked with `go test -list`, line checked with `grep -n`). It also gives the symptom (51 attempts for 50 jobs, 32.7 s instead of about 3 s, once, in C4 part 1 F-1), "passed on rerun", builder Claude Code, test first.
- **ADR-0023** (`16265b5`): these lines now read as history, with "Decided at acceptance, merge `d6e7b7d`":
  - line 15 (Labels);
  - row A15 (line 48);
  - line 622 (Section 15);
  - the Section 16 intro clause;
  - the Section 16 value cells of OV-1, OV-2 and OV-14, for the cool-down range, the cap range, and the timeout setting name and range;
  - the old "Values still open" paragraph, now "Values decided at acceptance".

  No design text changed. **Left as is, outside the allowed lines:** Section 7.2 (line 445, "ranges Proposed") and the Section 10 settings row (line 540) still carry the old labels inside design text. That is for a later ADR-owning task if wanted.
- **Reproducible tarball** (`fbab87f`):
  - Checklist step 3.2 now builds the tarball with `SOURCE_DATE_EPOCH="$(git log -1 --format=%ct)"` (in the repository), then `tar --sort=name --owner=0 --group=0 --numeric-owner --mode='u+rwX,go+rX,go-w' --mtime="@${SOURCE_DATE_EPOCH}" -cf - <dir> | gzip -n > <tarball>`.
  - A note says it needs GNU tar 1.28 or later.
  - I added the fixed modes because the first REL-5 dry run showed that the builder's umask decides the file modes.

### 4. Reproducibility (executed)
- **Script:** checklist steps 3.1 to 3.3 at `fbab87f`, each run in a fresh `mktemp -d /tmp/rel5-repro-XXXXXX` with its own empty `GOCACHE` inside it, so the four binaries were rebuilt from source each time.
- **Second run:** also under `umask 077`, to show that the fixed modes take effect.
- **Tools:** `tar (GNU tar) 1.35`, `gzip 1.12`, go1.27.4.
- The tree had the owner's untracked `Claude outputs/`, so the binaries are stamped `+dirty`, the same in both runs.
- Both build directories were removed afterwards.
```
base: /tmp/rel5-repro-7UGm6E  umask: 0002  SOURCE_DATE_EPOCH: 1796288657  built at: 09:04:41
minicloud-v1.3.0-linux-amd64.tar.gz: OK
45251f531c495270da0fa40e6a515efb485ed6a1783f1cffec38a23d817e507c  minicloud-v1.3.0-linux-amd64.tar.gz
drwxr-xr-x 0/0               0 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/
-rw-r--r-- 0/0           34685 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/README.md
-rwxr-xr-x 0/0        11747488 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/coordinator
-rwxr-xr-x 0/0         6725792 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/mc
-rwxr-xr-x 0/0        10084512 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/migrate
-rwxr-xr-x 0/0         6979744 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/worker

base: /tmp/rel5-repro-leRcKD  umask: 0077  SOURCE_DATE_EPOCH: 1796288657  built at: 09:04:51
minicloud-v1.3.0-linux-amd64.tar.gz: OK
45251f531c495270da0fa40e6a515efb485ed6a1783f1cffec38a23d817e507c  minicloud-v1.3.0-linux-amd64.tar.gz
drwxr-xr-x 0/0               0 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/
-rw-r--r-- 0/0           34685 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/README.md
-rwxr-xr-x 0/0        11747488 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/coordinator
-rwxr-xr-x 0/0         6725792 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/mc
-rwxr-xr-x 0/0        10084512 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/migrate
-rwxr-xr-x 0/0         6979744 2026-12-03 14:34 minicloud-v1.3.0-linux-amd64/worker
```
- **Both SHA-256 values are `45251f531c495270da0fa40e6a515efb485ed6a1783f1cffec38a23d817e507c`.** The two runs were built 10 s apart with umask `0002` and `0077`.
- Every entry has owner `0/0`, mode 0755 or 0644, and mtime 14:34 local (the commit time `1796288657`).
- This checksum belongs to `fbab87f` plus a dirty tree. The owner's clean `main` merge gives a different, but again reproducible, value, because `README.md` and the commit stamp differ. `README.md` changed after this run (`61ccf6b`).
- **Inferred, not tested:** a different gzip version could compress differently. An auditor reproducing the owner's checksum should use GNU gzip (1.12 here) and go1.27.4.

### 5. Gates (on the merged branch)
`make gate`, `make test-db` and `make test-security` (subshell form, `~/MiniCloud-claude/.env`, `minicloud_claude_test`) ran at `fbab87f`, after the merge and the three fixes:
```
ok:     go version go1.27.4
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 265 database skips, each in exactly one target
PASS 601 SKIP 144 FAIL 0
GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
gate rc=0
test-db rc=0
test-db.log PASS 227 SKIP 0 FAIL 0 DATA_RACE 0
test-security rc=0
test-security.log PASS 84 SKIP 0 FAIL 0 DATA_RACE 0
```
Then, after the README commit, I re-ran `make gate` on the tip `61ccf6b`. README is not read by `test-db` or `test-security`.
```
ok:     go version go1.27.4
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 265 database skips, each in exactly one target
PASS 601 SKIP 144 FAIL 0
GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
rc=0
```

### 6. `git diff --stat origin/main` (`1327190`, before this section)
```
 CHANGELOG.md                              |  12 +-
 README.md                                 |   9 +-
 docs/PROJECT_STATE.md                     |  11 +-
 docs/adr/0023-resource-aware-placement.md |  28 +-
 docs/agents/TASKS.md                      |  30 +-
 docs/release/NEXT-notes.md                |  90 ------
 docs/release/RELEASE_CHECKLIST.md         |  32 +--
 docs/release/v1.3.0-notes.md              |  91 ++++++
 docs/roadmap.md                           |   6 +-
 internal/version/version.go               |   2 +-
 reports/claude/REL-5.md                   | 444 ++++++++++++++++++++++++++++++
 11 files changed, 609 insertions(+), 146 deletions(-)
```
All of these are REL-5 owned files, plus the report. The merge commit adds nothing beyond `main`'s own files.

### Still open
- ADR-0023 lines 445 and 540 (item 3).
- `make test-outage` is the owner's step at release time.
- **Security review:** no new attack surface; docs, checklist and a merge only. The tarball step runs no new code. SEC-004, SEC-069 (output part) and SEC-070 are unchanged. Findings: none.
