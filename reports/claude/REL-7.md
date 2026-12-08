Task: REL-7 (prepare release v1.4.0; the owner tags and publishes)
Branch: agent/claude/REL-7
Work tip (last commit before this report): f17edcc
Date: 2026-12-08

# Handoff REL-7

Branch / last commit: `agent/claude/REL-7`, based on `origin/main` `ee44780` (the FLAKY-5-audit merge, PR #120; `reports/gemini/FLAKY-5-audit.md` exists), work tip `f17edcc`. Builder: Claude Code (Opus 5.5). go1.27.4. Test DB `minicloud_claude_test`.
Everything below is **executed** unless it carries another label. Gate logs are in `~/gates-rel7/`, outside the repository and not committed. I did not tag, push a tag, publish a release, merge or open a PR. I did not run `make test-outage` (the owner's step at release time).

## Summary
- All six items are done, each in its own commit, plus three small follow-ups: a notes link fix, the baseline counts, and a checklist `&&` fix.
- **Gates** on `607193f` (the code is the same at the tip): `make gate` `PASS 857 SKIP 239 FAIL 0`, `DB COVERAGE OK: 660`; `make test-db` 366/0/0; `make test-security` 84/0/0; `make test-compat` passes for `v1.3.0` and `v1.2.0`; `make test-stress` passes 6 of 6 subtests (294.6 s, load 0.99 before and 0.87 after).
- **Live check:** every behaviour statement in the notes matches the built v1.4.0 binaries. Where a statement is a change, the published v1.3.0 binaries show the old behaviour. The rows are below (C1).
- **Dry run:** both builds gave the same tarball, SHA-256 `55a07e18…`, and byte-identical binaries. All four binaries stamp `v1.4.0` on their `mod` line, and only the worker carries the string. The local tag was deleted afterwards: `git tag -l v1.4.0` and `git ls-remote --tags origin v1.4.0` are both empty.
- **Rollback:** the published v1.3.0 coordinator and worker (its `SHA256SUMS.txt` checks OK) started on schema 11 and ran jobs, including a job with requirements that v1.4.0 had stored. Rolling forward to v1.4.0 worked, and so did running v1.4.0 with both dispatch indexes dropped.
- **Ready to tag:** yes, once the owner runs `make test-outage` and agrees with the open questions below. None of them blocks the release.

## Commits
```
63541ab chore(version): v1.4.0 (REL-7 item 1)
7ef0a6e docs(changelog): [1.4.0] - 2026-12-08 from [Unreleased]; add V2-3a/b/c/d1, V2-3g, V2-3h, V2-3i, BENCH-FIX-2, GATE-3, FLAKY-5 (REL-7 item 2)
c3744e9 docs(release): v1.4.0 notes, checked live against v1.4.0 and the published v1.3.0 (REL-7 item 3)
2196206 docs(release): checklist v1.4.0 examples; Step 1 adds make test-compat COMPAT_TAG=v1.3.0 and make test-stress (REL-7 item 4)
70deb9c docs(adr): ADR-0004 2.2 amendment, what idempotent and non-blocking migrations mean in practice (REL-7 item 5)
f44a2f4 docs(status): v1.4.0 prepared, not yet tagged; owner decisions and post-release queue; ... (REL-7 item 6)
607193f docs(release): v1.4.0 notes point to docs/configuration.md for the settings (REL-7 item 3)
2cee778 docs(status): REL-7 baseline counts (REL-7 item 6)
f17edcc docs(release): checklist Step 1 chains the database gates with && (REL-7 item 4)
```

## What changed, per item
1. **`internal/version/version.go`:** `var Version = "v1.4.0"`.
2. **`CHANGELOG.md`:** `[Unreleased]` is renamed `[1.4.0] - 2026-12-08`, with a new empty `[Unreleased]` above it and a summary paragraph.
   - I checked it against `git log --merges v1.3.0..origin/main`.
   - **Already listed:** V2-3d2a, V2-3d2b, V2-3e, BENCH-FIX-1, the V2-3d1 Part 0 fixes, the OV-12 edge, the submit lock fix, and V2-3f-investigate (as a known limitation).
   - **Added, because they were missing:**
     - Added: V2-3a (settings and domain), V2-3b (`000009` and `make test-compat`), V2-3c (admission and unplaceable jobs), V2-3d1 (decline in storage), V2-3h (`000010`), V2-3i (`000011`) and GATE-3 (`make test-stress`).
     - Changed: BENCH-FIX-2.
     - Fixed: V2-3g (the stall fix) and FLAKY-5 (`sampleMemory`).
   - **Known limitations:** the old "stall, fix planned" entry is replaced by the limits that remain: the `round_robin` pass rule, demand jobs behind a blocked window, long waits under oscillating memory, index bloat, and no Redis.
   - **Not added**, because they are docs-only, test-only or CI-only, as REL-5 also did: REL-6, CHECKLIST-1, FLAKY-4 (test only), WORKFLOW-1 (CI workflow trigger), README-1, DOC-SYNC-10 to 18, V2-3h-measure (measurement), and the audit merges. Their PRs are cited where they belong to a listed slice.
3. **`docs/release/v1.4.0-notes.md`** (new, modelled on v1.3.0):
   - Sections: what is new, upgrade with the index warning, rollback, the `round_robin` behaviour, and known limits. There are no gate numbers.
   - **Wording change from 108b:** 108b said "one pass per submitted job". The code (`internal/coordinator/service.go:112-115,321-324`) uses a channel with a buffer of one and a non-blocking send, so a burst of submits shares one extra pass. The notes say that.
   - **Schema:** v1.3.0 is at schema `8`. `git show v1.3.0` has no `000009`, and the published v1.3.0 `migrate` printed `Successfully applied 8 migration(s).` (C3).
   - **Index warning:** it covers `000009` as well, because `000009` also builds two indexes on `jobs` with a plain `CREATE INDEX` (`idx_jobs_assigned_node`, `idx_jobs_waiting_requirements`).
4. **`docs/release/RELEASE_CHECKLIST.md`:**
   - Step 1 adds `make test-compat COMPAT_TAG=v1.3.0` and `uptime && make test-stress && uptime` inside the idle-agent `.env` subshell. The comment says "about 10 minutes" (as specified; this run took 4 min 55 s), "every agent idle" and "load below 1.0".
   - Examples are updated to `v1.4.0` in Step 2, Step 3 (`RELEASE_TAG`) and Step 4 (the `mod` line).
   - The follow-up `f17edcc` chains the new lines with `&&`, so a failing `make test-db` stops the subshell, as the old line did.
   - No other step changed. See open question 5.
5. **ADR-0004:** a dated amendment under Section 2.2, item 2, below the original sentence, which is left unchanged.
   - Idempotent means `schema_migrations` is written in the same transaction (`migrator.go:195-223`), so a re-run applies nothing.
   - Non-blocking means a plain `CREATE INDEX` may briefly hold a `SHARE` lock that makes writes wait.
   - It cites `000001`, `000004`, `000005`, `000007`, `000009`, `000010` and `000011`.
   - From now on, a migration that builds an index must say so in its header comment and in the release notes.
   - **Added beyond the spec, in brackets:** `000002` also rebuilds `idx_attempts_active_per_job` on `attempts` the same way (`000002_schema_hardening.sql:7-10`). `grep -l "CREATE.*INDEX"` finds it. See open question 2.
6. **Status docs:**
   - **`docs/PROJECT_STATE.md` §0:**
     - The date is now 2026-12-08.
     - New bullets: "Release prepared (v1.4.0)", the owner decisions, and the post-release queue (Proposed order, as in 108b).
     - Current milestone, current task (REL-7, plus the merges since v1.3.0 that were missing), Known flakes (what FLAKY-5 fixed) and the baseline are updated.
     - §1 has the milestone and release lines.
     - The repeated "V2 remaining: the V2 gate ..." sentence (twice here, three times in the roadmap) now says the gate is merged, `v1.4.0` is prepared and not yet tagged, and points to the queue.
   - **`docs/roadmap.md`:** lines 6, 29 and 39, plus the queue on line 6.
   - **`docs/agents/TASKS.md`:**
     - GATE-3 (#117 `a76cff8`), GATE-3-followups (#118 `66e834e`), FLAKY-5 (#119 `0462522`), FLAKY-5-audit (#120 `ee44780`) and FLAKY-5-investigate (#116 `6e89147`) moved to Done, with PR and merge commit.
     - Their entries moved to Done task details; only the status line changed.
     - One REL-7 row and entry in Active.
   - **`docs/security/test-plan.md` §2.2:** "Submission Burst & Saturation" and "Worker Saturation Stress" are now Executed, citing `tests/stress/stress_test.go`, `make test-stress` and `reports/claude/GATE-3.md`. The burst row says the goroutine count was not measured (GATE-3: the coordinator exposes none). I left the load-generator row unchanged (open question 4).
   - **`README.md`:** not changed. Line 68 ("v1.3.0 released") is still true while v1.4.0 is only prepared, and the badge must stay until the tag exists. Line 69 is stale but is not a release or schema statement (open question 3).

## C1: live check of every behaviour statement in the notes
Setup:
- v1.4.0 is built from this branch: `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X .../internal/version.Version=v1.4.0"`, and the worker contains `v1.4.0` once.
- v1.3.0 and v1.2.0 are the published tarballs, downloaded with `gh release download`. `sha256sum -c SHA256SUMS.txt` gives `minicloud-v1.3.0-linux-amd64.tar.gz: OK` and `minicloud-v1.2.0-linux-amd64.tar.gz: OK`. The v1.3.0 sum is `2ebd6725…df38d`, the same as `docs/release/v1.3.0-notes.md`.
- Scripts are kept in my scratchpad, not committed.

**C1a: API, in-memory coordinator, `fifo_pull`, `MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT=1m`, the same script against both versions:**
```
### v1.4.0
| case | request | HTTP | response (first 150 bytes) |
|---|---|---|---|
| 1 requirements accepted | POST /v1/jobs os=linux | 201 | requirements member: "requirements":{"os":"linux"} |
| 2 memory_mb without memory settings | POST /v1/jobs | 400 | {"error":{"code":"INVALID_REQUEST","message":"invalid request payload or parameters: requirements.memory_mb needs the coordinator memory settings (MIN |
| 3 malformed requirements (OV-12) | POST /v1/jobs | 400 | {"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}} |
| 4 unplaceable at submit | POST /v1/jobs os=windows | 201 | "unplaceable":{"reason":"no_node","detail":"no worker for task type echo reports node hardware","since":"2026-12-08T08:38:23.77675808Z","fails_at":"20 |
| 5 cancel an unplaceable job | POST cancel, GET | 200 | "state":"CANCELLED" |
| 6 checks_resources in GET /v1/workers | register true, GET | 200 | "checks_resources":true |
| 7 poll hands out | POST poll | 200 | job=the zero-requirement job |
| 8 decline a job without memory_mb | POST decline | 409 | {"error":{"code":"DECLINE_NOT_ALLOWED","message":"decline not allowed: the job has no memory demand or the attempt has no node"}} |

waiting 80 s for the unplaceable limit (1m) ...
| 9 unplaceable job after 1m limit | GET /v1/jobs/{id} | 200 | "state":"FAILED" "unplaceable":{"reason":"no_node","detail":"no worker for task type echo reports node hardware","since":"2026-12-08T08:38:23.77675808 |

coordinator ERROR lines: 0
      1 "msg":"unplaceable sweep: jobs failed at the placement time limit"
      1 "msg":"unplaceable sweep: marked"

### v1.3.0
| case | request | HTTP | response (first 150 bytes) |
|---|---|---|---|
| 1 requirements accepted | POST /v1/jobs os=linux | 201 | requirements member: absent |
| 2 memory_mb without memory settings | POST /v1/jobs | 201 | {"id":"job_2_2495b34615f4","task_type":"echo","payload":{},"state":"QUEUED","priority":0,"max_attempts":3,"timeout_seconds":60,"created_at":"2026-12-0 |
| 3 malformed requirements (OV-12) | POST /v1/jobs | 201 | {"id":"job_3_9e327ecad43e","task_type":"echo","payload":{},"state":"QUEUED","priority":0,"max_attempts":3,"timeout_seconds":60,"created_at":"2026-12-0 |
| 4 unplaceable at submit | POST /v1/jobs os=windows | 201 | unplaceable absent |
| 5 cancel an unplaceable job | POST cancel, GET | 200 | "state":"CANCELLED" |
| 6 checks_resources in GET /v1/workers | register true, GET | 200 | checks_resources absent |
| 7 poll hands out | POST poll | 200 | job=job_2_2495b34615f4 |
| 8 decline a job without memory_mb | POST decline | 404 | 404 page not found |

waiting 80 s for the unplaceable limit (1m) ...
| 9 unplaceable job after 1m limit | GET /v1/jobs/{id} | 200 | "state":"QUEUED"  |

coordinator ERROR lines: 0
```
Every row matches the notes:
- `requirements` is accepted and returned (v1.3.0 ignores it).
- `memory_mb` without memory settings gets 400 `INVALID_REQUEST`.
- A malformed `requirements` member gets 400 (OV-12).
- An impossible requirement is returned with `unplaceable` and is `FAILED` after the limit (v1.3.0 leaves it `QUEUED`).
- It can still be cancelled.
- `checks_resources` is in `GET /v1/workers`.
- The decline endpoint exists and refuses a zero-demand job with 409 `DECLINE_NOT_ALLOWED` (404 on v1.3.0).

**C1b: `round_robin` passes.** In-memory coordinator, 12 workers × 1 slot, 120 `sleep` jobs of 50 ms submitted at once, timed until all 120 `result successfully committed`. Load 1.04 before and 1.31 after.
```
v1.4.0 round_robin: submit 0.09s, all 120 done after 9.16s
v1.3.0 round_robin: submit 0.09s, all 120 done after 9.24s
v1.4.0 fifo_pull: submit 0.09s, all 120 done after 0.59s
v1.3.0 fifo_pull: submit 0.09s, all 120 done after 0.59s
v1.4.0 interval=200ms round_robin: submit 0.09s, all 120 done after 2.60s
```
- **Match:** about "total free slots" (12) per 1 s interval with no new submissions, so very short jobs drain much slower than with `fifo_pull`, and lowering the interval helps.
- The notes' example (about 70 s against about 8 s for 1,200 jobs) is GATE-3's measurement, and today's `make test-stress` gave the same shape: `slots1/round_robin 73.97s`, `slots1/fifo_pull 6.92s`.
- The notes say v1.3.0 has the same pass rule, and this table shows it. The statement that it "shows more in v1.4.0 because `POST /v1/jobs` no longer waits behind a pass" comes from `reports/gemini/GATE-3-followups.md` investigation 2: on PostgreSQL `s1`, v1.3.0 ran at 63.2 jobs/s and `origin/main` at 14.3. The in-memory run above does not show that difference. **[Proposed]** Its submit path never waited on the pass.

**C1c: PostgreSQL upgrade, write wait, refuse, rollback, drop index** (scratch database `minicloud_rel7_scratch`, created and dropped; the URL was built from `.env` inside the script and never printed). This is also check C3.
```
== 0. create minicloud_rel7_scratch
NOTICE:  database "minicloud_rel7_scratch" does not exist, skipping
created
== 1. v1.3.0 migrate (published)
Successfully applied 8 migration(s).
schema version: 8
== 2. v1.4.0 coordinator on schema 8 (must refuse)
coordinator c140-old-schema exited rc=1
"msg":"database schema is behind required version","current":8,"required":11
== 3. v1.4.0 migrate
Successfully applied 3 migration(s).
schema version: 11
indexes: idx_jobs_dispatch_no_req idx_jobs_dispatch_waiting
== 3b. an index build on jobs makes a write wait (held CREATE INDEX, then an UPDATE with lock_timeout 1s)
  ERROR:  canceling statement due to lock timeout
  LINE 1: SET lock_timeout = '1s'; UPDATE jobs SET updated_at = update...
                                          ^
  write returned after 1.06s
  same write after the build ended: ok in 0.08s
== 4. v1.4.0 coordinator + v1.3.0 worker (upgrade order)
coordinator c140 ready: {"status":"ready"}
job job_1_f521a49236d5 -> SUCCEEDED
requirements job job_2_19df67cb4dfd under v1.4.0: QUEUED "unplaceable":{"reason":"no_node"
      1 "version":"v1.3.0" 
== 5. ROLLBACK: v1.3.0 coordinator + worker (published) on schema 11
Database is already up to date. 0 migrations applied.
coordinator c130 ready: {"status":"ready"}
job job_1_0fedde74ba79 -> SUCCEEDED
job job_2_19df67cb4dfd -> SUCCEEDED
  (v1.3.0 ignores requirements: the os=linux job ran on a worker with no node)
== 6. ROLL FORWARD: v1.4.0
Database is already up to date. 0 migrations applied.
coordinator c140b ready: {"status":"ready"}
job job_1_5d1e7b15dbcd -> SUCCEEDED
== 7. drop both dispatch indexes, v1.4.0 again (round_robin, then fifo_pull)
dropped
schema version: 11
coordinator c140c ready: {"status":"ready"}
job job_1_74a6bb004bc5 -> SUCCEEDED
coordinator c140d ready: {"status":"ready"}
job job_1_2ef02dc080b6 -> SUCCEEDED
rows: jobs=6 attempts=6 states=SUCCEEDED:6
c130 ERROR=0  c140b ERROR=0  c140c ERROR=0  c140d ERROR=0  c140 ERROR=0  c140-old-schema ERROR=1  w130b ERROR=0  w130 ERROR=0  w140c ERROR=0  w140d ERROR=0  w140 ERROR=0  
== 8. drop minicloud_rel7_scratch
dropped
exists after drop: 0
```

**C1d: statements checked by tests, not by `curl`.** Run against `minicloud_claude_test`; all PASS:

| Statement in the notes | Test (executed today) |
|---|---|
| Stall fix: zero-requirement jobs flow behind a full blocked window | `TestBackfill_V23g_HeadOfLine_ZeroDemandClaimed` PASS (7.27 s); the `TestBackfill_V23g_*` set is in `make test-db` (366/0/0) |
| Known limit: demand jobs behind a full window stay hidden | `TestBackfill_V23g_DemandJobsNotOvertaken` PASS (5.86 s) |
| Admission in every placement path; a declined attempt uses no attempt; cool-down; cap; cancel wins | `TestConformance_Decline_*` (17), `TestConformance_Unplaceable_*`, `TestAudit_V23c_InMemory_AdmissionParity`: PASS, and in `make gate` / `make test-db` |
| `sampleMemory` fix | `TestWorker_Check_BackToBackProbeNeverBusy` PASS (0.02 s) |
| `make test-stress` exists and passes | the gate run below |
| `mcbench -scenario s6` exists, not in v1.3.0 | confirmed by code reading: `cmd/mcbench` on this tree has s6 and `git show v1.3.0` predates V2-3e; `mcbench` is not in the tarball (dry run contents) |
| Index build about 0.1 s on about one million rows; indexes do not shrink | **not re-measured**: taken from the V2-3h and V2-3i reports and audits (63 to 106 ms; `F-V2-3h-audit-3`, 19.33 MiB). The write wait itself is executed in C1c step 3b |
| Long waits under oscillating memory, `not_admitted` | **not re-run**: the after-fix s6 run on `62ef868` (ADR-0023 Section 25) |
| No Redis transport | true by construction (no Redis code); owner decision 2026-12-06 |

## C2: checklist dry run, Steps 3 and 4, `RELEASE_TAG=v1.4.0`
- On tip `607193f`, with a clean tree (`status lines: 0`, so no `+dirty`).
- Tag: `git tag -a v1.4.0 -m "MiniCloud v1.4.0: minor release"`, local only.
- Each build ran in a new `mktemp -d /tmp/rel7-dry-XXXXXX` with its own empty `GOCACHE`. The second build also ran under `umask 077`.
- Tools: GNU tar 1.35, gzip 1.12.
```
base: /tmp/rel7-dry-0I3gZ8  tip: 607193f  status lines: 0  tar: tar (GNU tar) 1.35  gzip: gzip 1.12
-- sha256sum -c SHA256SUMS.txt
minicloud-v1.4.0-linux-amd64.tar.gz: OK
-- SHA256SUMS.txt (1 line)
55a07e18078d7a345273c2d9a4c9fe78e78a572532ea92d8622afb64c495e578  minicloud-v1.4.0-linux-amd64.tar.gz
-- tar -tvzf
drwxr-xr-x 0/0               0 2026-12-08 14:15 minicloud-v1.4.0-linux-amd64/
-rw-r--r-- 0/0            5922 2026-12-08 14:15 minicloud-v1.4.0-linux-amd64/README.md
-rwxr-xr-x 0/0        11935904 2026-12-08 14:15 minicloud-v1.4.0-linux-amd64/coordinator
-rwxr-xr-x 0/0         6725792 2026-12-08 14:15 minicloud-v1.4.0-linux-amd64/mc
-rwxr-xr-x 0/0        10092704 2026-12-08 14:15 minicloud-v1.4.0-linux-amd64/migrate
-rwxr-xr-x 0/0         7004320 2026-12-08 14:15 minicloud-v1.4.0-linux-amd64/worker
-- go version -m (go and mod lines)
minicloud-v1.4.0-linux-amd64/coordinator: go1.27.4
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.4.0	
minicloud-v1.4.0-linux-amd64/worker: go1.27.4
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.4.0	
minicloud-v1.4.0-linux-amd64/mc: go1.27.4
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.4.0	
minicloud-v1.4.0-linux-amd64/migrate: go1.27.4
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.4.0	
-- strings <bin> | grep -cx v1.4.0
coordinator 0
worker 1
mc 0
migrate 0
-- mc help (first line)
MiniCloud CLI (mc)
-- binary sha256
92c36f02c532e36e04b10b54d8f59ff7c9efc3235bad86cb87658307565b5ab3  coordinator
731fd14d3992e5cd524d6bd33e10cf0461f29937f870a73ccf64347a76a7c3cc  worker
a972e9d8784ba8add423c1580fce5cf4d1f0f411c76a0bc3154364a5ac3cca68  mc
ea5a8ba91e745ef41d598337e7f4e35e1214f6b691df339379c23e718caac070  migrate
53f760c0d43917900a574db7dd5719d3a78241f1b938ffc95b2517dbfac35c77  README.md
-- worker version via GET /v1/workers
"version":"v1.4.0"
```
Second build (fresh `GOCACHE`, `umask 077`):
```
-- SHA256SUMS.txt (1 line)
55a07e18078d7a345273c2d9a4c9fe78e78a572532ea92d8622afb64c495e578  minicloud-v1.4.0-linux-amd64.tar.gz
-- binary sha256
92c36f02c532e36e04b10b54d8f59ff7c9efc3235bad86cb87658307565b5ab3  coordinator
731fd14d3992e5cd524d6bd33e10cf0461f29937f870a73ccf64347a76a7c3cc  worker
a972e9d8784ba8add423c1580fce5cf4d1f0f411c76a0bc3154364a5ac3cca68  mc
ea5a8ba91e745ef41d598337e7f4e35e1214f6b691df339379c23e718caac070  migrate
53f760c0d43917900a574db7dd5719d3a78241f1b938ffc95b2517dbfac35c77  README.md
```
- **Match:** the tarball SHA-256 (`55a07e18…e578`) and all five file checksums are identical across the two builds, so the REL-5 fix makes the tarball reproducible. The `umask` does not leak into the modes.
- The second build's `GET /v1/workers` probe printed nothing, because the script's 2 s `curl` missed it. Its coordinator log shows `"msg":"worker registered","worker_id":"wdry","version":"v1.4.0"`.
- The dry-run artifacts are from a branch commit, not `main`, so they are not the release artifacts. The owner's build on the `main` merge commit will have a different checksum.
- After both builds:
```
Deleted tag 'v1.4.0' (was a4d2417)
tag -l: []  ls-remote: []
```
`git tag -l v1.4.0` and `git ls-remote --tags origin v1.4.0` are both empty. Both build directories were removed.

## C3: rollback
See C1c.
- The published v1.3.0 `migrate` applied nothing on schema 11.
- The v1.3.0 coordinator was ready and the v1.3.0 worker ran a new job, and also ran the `os=linux` job that v1.4.0 had marked unplaceable (`no_node`). No constraint error appeared, and ERROR lines were 0.
- Rolling forward, v1.4.0 `migrate` applied nothing, and the v1.4.0 coordinator and worker ran a job.
- v1.2.0 on schema 11: `make test-compat COMPAT_TAG=v1.2.0` PASS (below).

## Gates
Logs are in `~/gates-rel7/`. They ran one after the other, with `MINICLOUD_TEST_DATABASE_URL` from `~/MiniCloud-claude/.env` (`minicloud_claude_test`) for the database targets.
```
tip 607193f status: 0 changed
gate rc=0
  ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
  PASS 857 SKIP 239 FAIL 0
  GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
test-db rc=0          test-db PASS 366 SKIP 0 FAIL 0 DATA_RACE 0
test-security rc=0    test-security PASS 84 SKIP 0 FAIL 0 DATA_RACE 0
compat v1.3.0 rc=0    PASS: test-compat v1.3.0 (schema minicloud_claude_test.compat_v1_3_0_677636 at this tree's latest migration)
compat v1.2.0 rc=0    PASS: test-compat v1.2.0 (schema minicloud_claude_test.compat_v1_2_0_678214 at this tree's latest migration)
stress uptime before:  14:23:39 up 18:04,  1 user,  load average: 0.99, 1.07, 1.32
--- PASS: TestStress_Burst (176.66s)
    --- PASS: TestStress_Burst/round_robin (136.39s)
    --- PASS: TestStress_Burst/fifo_pull (40.27s)
--- PASS: TestStress_WorkerSaturation (117.88s)
    --- PASS: TestStress_WorkerSaturation/slots1/round_robin (73.97s)
    --- PASS: TestStress_WorkerSaturation/slots1/fifo_pull (6.92s)
    --- PASS: TestStress_WorkerSaturation/slots2/round_robin (30.06s)
    --- PASS: TestStress_WorkerSaturation/slots2/fifo_pull (6.93s)
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/stress	294.556s
test-stress rc=0
stress uptime after:  14:28:34 up 18:08,  1 user,  load average: 0.87, 0.77, 1.10
```
- The gate count 857 is the earlier baseline 855 plus FLAKY-5's `TestWorker_Check_BackToBackProbeNeverBusy` and FLAKY-5-audit's goroutine-leak test.
- The commits after `607193f` change only `docs/PROJECT_STATE.md` and `docs/release/RELEASE_CHECKLIST.md`, which the docs tests cover. I did not re-run the gate after them.
- `make test-outage` was not run.

## Open questions for the owner and orchestrator
1. **Release date:** CHANGELOG and notes say 2026-12-08. Change both if the tag is later.
2. **ADR-0004 list:** the spec's list leaves out `000002`, which also rebuilt an index (on `attempts`). I added it in brackets. Remove the bracket if it is not wanted. `000001` to `000009` do not state the lock in their comments; the amendment applies the rule from now on and does not edit old files.
3. **README line 69** still says "V2-3 in progress ... `V2-3g` stall fix [planned] ... `V2-4` and V2 gate remain". It is stale, but it is not a release or schema statement, so I did not touch it. Fix it in REL-8, the release-record task, together with the badge.
4. **Test plan load-generator row** (§2.2, "Plain Go Load Generator") is left as "designed, not executed". `mcbench` (V2-2) and the results in `docs/benchmarks/` may count as evidence, but that is the orchestrator's call.
5. **Checklist:** I found no wrong step. Step 4.3's `mod ... v1.4.0` holds only on a clean tree; a `+dirty` suffix means the tree was not clean, which Step 1 already checks. Optional idea: also run `make test-compat COMPAT_TAG=v1.2.0`. It passed here, but the checklist names only the latest release.
6. **TASKS Active** still lists DOC-SYNC-18 (PR #115 `340061b`), REL-6 (`2c30a90`) and DOC-SYNC-17 (PR #109 `05310d7`), although all three are merged. They were not in my list, so I left them.

## Security review
- **Assumptions challenged, all executed:**
  - "rollback needs no SQL": C3.
  - "the index build blocks writes": C1c step 3b.
  - "the old coordinator handles rows with requirements and unplaceable columns": C3, which shows the `os=linux` job claimed by v1.3.0 with no constraint error.
  - "the new coordinator refuses an old schema cleanly": C1c step 2.
- **Rollback cost, as the notes say:** while v1.3.0 runs, requirements are ignored, so a job with requirements may run on a machine that does not fit it.
- **Findings:** none. No secret or `.env` value is in a committed file or in this report; the scratch database URL was derived inside the script and never printed.
