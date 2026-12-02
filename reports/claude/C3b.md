Task: C3b
Branch: agent/claude/C3b
Work tip (last commit before this report): b8a82fb
Date: 2026-12-03

# Handoff C3b

**Base:** origin/main `c844a4b` (Merge branch 'agent/gemini/C3-audit'), recorded at start.
**Branch / last commit:** `agent/claude/C3b` / `b8a82fb`.

## What changed (by package)
- `internal/api/handlers.go`: `decodeJSONBody` takes optional extra `jsonv2.Options`, appended after `DefaultOptionsV1()` and `AllowDuplicateNames(false)`. `HandleSubmitJob` passes `jsontext.AllowInvalidUTF8(false)`. The other six call sites are unchanged. The error mapping stays the fixed `400 MALFORMED_JSON "malformed JSON request body"`.
- `internal/api/json_decode_characterization_test.go`: the submit row `invalid_utf8_in_string` is flipped, and 4 submit rows are added.
- `tests/integration/submit_utf8_pg_test.go` (new): `TestPostgresSubmit_InvalidUTF8NotStored`. `tests/db-integration-tests.list` is regenerated with the Makefile command (one line added).
- `tests/abuse/oversize_worker_test.go`: `TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho` is rewritten under the same name. **This file is outside the owned list. The owner approved the scope extension in this session** (see Deviations).
- Rules: one AGENTS.md sentence (the proposed wording, verbatim) and the ADR-0004 amendment 2026-12-03 [Proposed until merged].
- Docs: `docs/protocol.md` (request body rules, payload UTF-8 sentence), the CHANGELOG `[Unreleased]` "Behaviour change", and `docs/security/findings.md` **SEC-071** (Low, fixed by C3b for new jobs; existing rows still return it).

## Design decisions and deviations
- **Mechanism: a path-specific option, not `utf8.Valid` on the raw body.** The handler already decodes through one helper, so adding the option reuses the decoder's own UTF-8 check. It covers every string: `task_type`, member names, ignored unknown fields and the raw `payload` (`json.RawMessage`; the rows below show this). It needs no second read of the body and no buffering. `utf8.Valid` would need the body read into memory first, and it would also reject bytes outside strings, which are already a JSON syntax error. Options are applied in order, so `AllowInvalidUTF8(false)` after `DefaultOptionsV1()` wins. The characterization rows prove this.
- **Deviation (owner-approved): `TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho`.** The first `make gate` on the branch failed: `PASS 600 SKIP 144 FAIL 1`, with `oversize_worker_test.go:284: submit: 400 {"error":{"code":"MALFORMED_JSON",...}}`. That test fed invalid UTF-8 to the echo task through the submit payload, and C3b closes that route by design. I stopped and asked, and the owner chose "Rewrite it, same name". The test now asserts that the submit is 400 `MALFORMED_JSON` and that 0 jobs are queued, with a positive control (the same body without the bad byte is accepted, 1 queued), on both backends. Because the name is kept, `tests/security-tests.list` is unchanged (84). The worker-output property it used to reach (invalid UTF-8 output becomes U+FFFD) is still guarded by `TestAbuse_WorkerResult_InvalidUTF8InOutput`, which uses a test task and passes on both backends.
- Not changed, per spec: the other six decode paths, and worker result output.

## Tests added or changed
| Test | What it guards | Mutation proof |
|---|---|---|
| `TestAPI_JSONDecodeCharacterization` row `HandleSubmitJob_POST_v1_jobs/invalid_utf8_in_string` (flipped 201 to 400) | `\xff` in `payload` is rejected | fails under the mutation (below) |
| new rows `C3b_invalid_utf8_in_task_type`, `C3b_invalid_utf8_in_unknown_field`, `C3b_invalid_utf8_in_payload_member_name` | rejection anywhere in the body | all three fail under the mutation |
| new row `valid_non_ascii_payload_kept` | `{"m":["é","日本"]}` is still 201 and byte-exact | positive control |
| `TestPostgresSubmit_InvalidUTF8NotStored` (`tests/integration/submit_utf8_pg_test.go`) | 400 and **0 jobs rows** in PostgreSQL for `\xff` in `payload` and in `task_type`; non-ASCII stored byte-exact | fails under the mutation |
| `TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho` (rewritten) | the closed submit route on memory and postgres | fails under the mutation on both backends |

## Verify (executed)

### 1. Row diff against the base (want map, `origin/main` vs HEAD)
Rows: 118 on base, 122 on HEAD. Diff:
```diff
9c9,13
< "HandleSubmitJob_POST_v1_jobs/invalid_utf8_in_string": "201  | task_type=\"echo\" payload={\"message\":\"bad\xffbyte\"} timeout_seconds=30 max_attempts=3",
---
> "HandleSubmitJob_POST_v1_jobs/invalid_utf8_in_string": "400 MALFORMED_JSON | no job",
> "HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_task_type": "400 MALFORMED_JSON | no job",
> "HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_unknown_field": "400 MALFORMED_JSON | no job",
> "HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_payload_member_name": "400 MALFORMED_JSON | no job",
> "HandleSubmitJob_POST_v1_jobs/valid_non_ascii_payload_kept": "201  | task_type=\"echo\" payload={\"m\":[\"é\",\"日本\"]} timeout_seconds=30 max_attempts=3",
```
The other six paths' invalid-UTF-8 rows, compared base against HEAD with `cmp`: `IDENTICAL`.
```
"HandleRegisterWorker_POST_v1_workers_register/invalid_utf8_in_string": "200  | id=\"worker-1\" version=\"bad�byte\" total_slots=2 node_id=\"abc00001-0000-4000-8000-000000000001\"",
"HandleRegisterWorker_POST_v1_workers_register/inner_node_id_invalid_utf8": "400 INVALID_REQUEST | no worker",
"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/invalid_utf8_in_string": "200  | last_heartbeat_at=\"2026-01-01T12:00:01Z\"",
"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/invalid_utf8_in_string": "200  | state=\"COMPLETED\" exit_code=0 output=\"bad�byte\"",
"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/invalid_utf8_in_string": "409 STALE_ATTEMPT_REJECTED | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
"HandleRegisterNode_POST_v1_nodes_register/invalid_utf8_in_string": "200  | display_name=\"bad�byte\" hardware.os=\"linux\" hardware.memory_total_bytes=1024",
"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/invalid_utf8_in_string": "400 INVALID_REQUEST | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
```

### 2. Mutation (throwaway worktree `~/mc-mut-claude`, removed afterwards)
Mutation:
```diff
diff --git a/internal/api/handlers.go b/internal/api/handlers.go
index d03b40e..7f00a42 100644
--- a/internal/api/handlers.go
+++ b/internal/api/handlers.go
@@ -213,7 +213,7 @@ func (h *Handler) HandleSubmitJob(w http.ResponseWriter, r *http.Request) {
 	var req SubmitJobRequest
 	// Invalid UTF-8 anywhere, including inside the raw payload, is rejected here only: payload is stored
 	// and echoed byte for byte, so accepting it made GET /v1/jobs/{id} invalid JSON (OD 2026-12-03, C3b).
-	if err := decodeJSONBody(r, &req, jsontext.AllowInvalidUTF8(false)); err != nil {
+	if err := decodeJSONBody(r, &req); err != nil {
 		writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")
 		return
 	}
```
`go test -count=1 -run TestAPI_JSONDecodeCharacterization ./internal/api/` (INFO lines filtered):
```
2026/12/03 00:41:53 WARN lease renewal rejected job_id=job_37_944109c215d5 attempt_id=att_1_6fa7b593848f reporting_worker=worker-1 reason="stale attempt: attempt ID or lease token does not match active attempt"
--- FAIL: TestAPI_JSONDecodeCharacterization (7.49s)
    --- FAIL: TestAPI_JSONDecodeCharacterization/HandleSubmitJob_POST_v1_jobs/invalid_utf8_in_string (0.00s)
        json_decode_characterization_test.go:368: HandleSubmitJob_POST_v1_jobs/invalid_utf8_in_string
             got: "201  | task_type=\"echo\" payload={\"message\":\"bad\xffbyte\"} timeout_seconds=30 max_attempts=3"
            want: "400 MALFORMED_JSON | no job"
    --- FAIL: TestAPI_JSONDecodeCharacterization/HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_task_type (0.00s)
        json_decode_characterization_test.go:368: HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_task_type
             got: "400 UNKNOWN_TASK_TYPE | no job"
            want: "400 MALFORMED_JSON | no job"
    --- FAIL: TestAPI_JSONDecodeCharacterization/HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_unknown_field (0.00s)
        json_decode_characterization_test.go:368: HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_unknown_field
             got: "201  | task_type=\"echo\" payload={\"message\":\"hi\"} timeout_seconds=30 max_attempts=3"
            want: "400 MALFORMED_JSON | no job"
    --- FAIL: TestAPI_JSONDecodeCharacterization/HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_payload_member_name (0.00s)
        json_decode_characterization_test.go:368: HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_payload_member_name
             got: "201  | task_type=\"echo\" payload={\"bad\xffbyte\":1} timeout_seconds=30 max_attempts=3"
            want: "400 MALFORMED_JSON | no job"
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/internal/api	7.498s
FAIL
```
`go test -count=1 -run TestPostgresSubmit_InvalidUTF8NotStored ./tests/integration/`:
```
--- FAIL: TestPostgresSubmit_InvalidUTF8NotStored (0.21s)
    submit_utf8_pg_test.go:51: payload: got 201 {"id":"job_1_6cc940cbfe91","task_type":"echo","payload":{"message":"bad�byte"},"state":"QUEUED","priority":0,"max_attempts":3,"timeout_seconds":60,"created_at":"2026-12-02T19:11:57.203505877Z","updated_at":"2026-12-02T19:11:57.203516296Z","assigned_worker_id":null,"assignment_expires_at":null,"assignment_lapses":0,"assignment_fallback_reason":null}
        , want 400 MALFORMED_JSON
    submit_utf8_pg_test.go:54: payload: 1 jobs rows after a rejected submit, want 0
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/tests/integration	0.218s
FAIL
```
Restored (`git checkout internal/api/handlers.go`), the same two commands:
```
ok  	github.com/BlaZe08-Dev/MiniCloud/internal/api	7.482s
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/integration	0.189s
```
Same mutation on `4d58c68`, for the rewritten abuse test:
```
--- FAIL: TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho (0.19s)
    --- FAIL: TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho/memory (0.00s)
        oversize_worker_test.go:287: [memory] submit with invalid UTF-8: 201 {"id":"job_1_c74fc1371819","task_type":"echo","payload":"a�b","state":"QUEUED","priority":0,"max_attempts":3,"timeout_seconds":60,"created_at":"2026-10-29T09:00:00Z","updated_at":"2026-12-02T19:22:12.310351712Z","assigned_worker_id":null,"assignment_expires_at":null,"assignment_lapses":0,"assignment_fallback_reason":null}, want 400 MALFORMED_JSON
    --- FAIL: TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho/postgres (0.19s)
        oversize_worker_test.go:287: [postgres] submit with invalid UTF-8: 201 {"id":"job_2_02e27a0e3dbb","task_type":"echo","payload":"a�b","state":"QUEUED","priority":0,"max_attempts":3,"timeout_seconds":60,"created_at":"2026-12-02T19:22:12.435860699Z","updated_at":"2026-12-02T19:22:12.435872402Z","assigned_worker_id":null,"assignment_expires_at":null,"assignment_lapses":0,"assignment_fallback_reason":null}, want 400 MALFORMED_JSON
FAIL
FAIL	github.com/BlaZe08-Dev/MiniCloud/tests/abuse	0.192s
FAIL
```
Restored:
```
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/abuse	0.188s
```

### 3. Live `curl` on a PostgreSQL-backed coordinator
The coordinator was built from HEAD and run on `minicloud_claude_test`, in a throwaway schema `c3b_live` (`search_path=c3b_live`, migrated with `migrate`: "Successfully applied 8 migration(s)."). The schema was dropped afterwards.
```
$ printf '{"task_type":"echo","payload":{"message":"bad\xffbyte"}}' | curl -sS -w "\nHTTP %{http_code}\n" -X POST --data-binary @- http://127.0.0.1:18431/v1/jobs
{"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}}

HTTP 400
$ psql: SELECT count(*) FROM c3b_live.jobs
0
$ printf '{"task_type":"echo","payload":{"m":["é","日本"]}}' | curl -sS -w "\nHTTP %{http_code}\n" -X POST --data-binary @- http://127.0.0.1:18431/v1/jobs
{"id":"job_1_6d46ccf79f0b","task_type":"echo","payload":{"m":["é","日本"]},"state":"QUEUED","priority":0,"max_attempts":3,"timeout_seconds":60,"created_at":"2026-12-02T19:27:42.806203304Z","updated_at":"2026-12-02T19:27:42.806210448Z","assigned_worker_id":null,"assignment_expires_at":null,"assignment_lapses":0,"assignment_fallback_reason":null}

HTTP 201
$ curl -sS http://127.0.0.1:18431/v1/jobs/job_1_6d46ccf79f0b | python3 -I -c 'import sys,json; d=json.loads(sys.stdin.buffer.read()); print(json.dumps(d["payload"],ensure_ascii=False).encode().hex())'
7b226d223a5b22c3a9222c22e697a5e69cac225d7d
$ curl -sS http://127.0.0.1:18431/v1/jobs/job_1_6d46ccf79f0b | grep -o '"payload":[^}]*}' | od -An -tx1
 22 70 61 79 6c 6f 61 64 22 3a 7b 22 6d 22 3a 5b
 22 c3 a9 22 2c 22 e6 97 a5 e6 9c ac 22 5d 7d 0a
$ psql: SELECT id, encode(payload,'hex') FROM c3b_live.jobs
job_1_6d46ccf79f0b|7b226d223a5b22c3a9222c22e697a5e69cac225d7d
$ expected hex of {"m":["é","日本"]}: 7b226d223a5b22c3a9222c22e697a5e69cac225d7d
```
Transcript note: the echoed `python3` command line leaves out `separators=(",",":")`, which the command that actually ran used. The `od` and `psql` lines are exact.

**Existing rows (positive control for the count query).** A coordinator built from base `c844a4b` stored a `\xff` job in the same schema. The C3b coordinator then served it:
```
== base coordinator (origin/main c844a4b) ==
{"id":"job_1_9edc8a2c233d","task_type":"echo","payload":{"message":"badM-^?byte"},"state":"QUEUED","priority":0,"max_attempts":3,"timeout_seconds":60,"created_at":"2026-12-02T19:28:07.168180278Z","updated_at":"2026-12-02T19:28:07.168193122Z","assigned_worker_id":null,"assignment_expires_at":null,"assignment_lapses":0,"assignment_fallback_reason":null}

HTTP 201
== C3b coordinator (4d58c68), same database ==
$ curl -sS http://127.0.0.1:18431/v1/jobs/job_1_9edc8a2c233d�byte"},"state":"QUEUED","priority":0,"max_attempts":3,"timeout_seconds":60,"created_at":"2026-12-02T19:28:07.168180278Z","updated_at":"2026-12-02T19:28:07.168193122Z","assigned_worker_id":null,"assignment_expires_at":null,"assignment_lapses":0,"assignment_fallback_reason":null} | grep -o '"payload":[^}]*}' | od -An -tx1
curl: (3) unmatched close brace/bracket in URL position 56:
http://127.0.0.1:18431/v1/jobs/job_1_9edc8a2c233d�byte"},"state":"QUEUED","priority":0,"max_attempts":3,"timeout_seconds":60,"created_at":"2026-12-02T19:28:07.168180278Z","updated_at":"2026-12-02T19:28:07.168193122Z","assigned_worker_id":null,"assignment_expires_at":null,"assignment_lapses":0,"assignment_fallback_reason":null}
                                                       ^
== read-only count query ==
SET
 invalid_utf8_jobs | all_jobs 
-------------------+----------
                 1 |        2
(1 row)

         id         
--------------------
 job_1_9edc8a2c233d
(1 row)
```
The GET step above failed in my script: the job ID extraction broke on the `\xff` byte. Re-run with the ID from the query:
```
== C3b coordinator (4d58c68), GET of the row stored by the base coordinator ==
$ curl -sS http://127.0.0.1:18431/v1/jobs/job_1_9edc8a2c233d | LC_ALL=C grep -o '"payload":[^}]*}' | od -An -tx1
$ curl -sS http://127.0.0.1:18431/v1/jobs/job_1_9edc8a2c233d | python3 -I -c 'import sys,json; json.loads(sys.stdin.buffer.read())'
UnicodeDecodeError: 'utf-8' codec can't decode byte 0xff in position 71: invalid start byte
```
The `od` line printed nothing, because grep treated the response as binary. The Python line shows that the old row is still returned with a raw 0xff, so it is not valid UTF-8 or JSON for strict clients. This matches the SEC-071 "existing rows" note.

### 4. Gates
`make gate` on `4d58c68`:
```
PASS 601 SKIP 144 FAIL 0
-- tail of .gate.log
--- PASS: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot (0.01s)
    --- PASS: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/memory (0.01s)
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.030s
GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
gate exit 0
```
`make test-db` and `make test-security` in the release-checklist subshell form (`( export MINICLOUD_TEST_DATABASE_URL="$(grep ... ~/MiniCloud-claude/.env ...)"; make test-db; make test-security )`), with counts:
```
testdb: PASS 227 SKIP 0 FAIL 0
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.260s
test-db exit 0
testsec: PASS 84 SKIP 0 FAIL 0
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/abuse	48.816s
test-security exit 0
```
`make test-outage` was not run, per spec. `b8a82fb` (after the gates) changes only the CHANGELOG and SEC-071 test citations; `make test-docs` was re-run on it: `ok  github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.613s`.

### 5. Commit order and diff stat
```
ded0bf9 docs(rules): AGENTS.md and ADR-0004 exception for invalid UTF-8 on job submit (C3b)
129f5c2 fix(api): reject invalid UTF-8 in POST /v1/jobs bodies (C3b)
231592e test(api,integration): flip submit invalid-UTF-8 row, add C3b rows and PostgreSQL not-stored test
eb91d01 docs(c3b): protocol UTF-8 rule, CHANGELOG behaviour change, SEC-071
4d58c68 test(abuse): InvalidUTF8ViaBuiltinEcho now pins the closed submit route (C3b, owner-approved scope extension)
b8a82fb docs(c3b): cite the rewritten abuse test in CHANGELOG and SEC-071
```
```
 AGENTS.md                                          |  1 +
 CHANGELOG.md                                       |  1 +
 .../0004-version-boundaries-and-compatibility.md   | 11 ++++
 docs/protocol.md                                   |  2 +-
 docs/security/findings.md                          |  1 +
 internal/api/handlers.go                           | 11 ++--
 internal/api/json_decode_characterization_test.go  | 13 +++-
 tests/abuse/oversize_worker_test.go                | 25 +++++---
 tests/db-integration-tests.list                    |  1 +
 tests/integration/submit_utf8_pg_test.go           | 75 ++++++++++++++++++++++
 10 files changed, 125 insertions(+), 16 deletions(-)
```
Every file is on the owned list except `tests/abuse/oversize_worker_test.go`, which the owner approved.

## Counting existing invalid-UTF-8 rows (read-only SQL)
`convert_from(payload,'UTF8')` raises an error on the first bad row instead of returning false, and PostgreSQL 16 has no boolean UTF-8 check for `bytea`. This query matches a strict UTF-8 grammar against the hex encoding. Every alternative consumes whole hex byte pairs from the start anchor, so byte alignment holds. It rejects overlong forms, surrogates (ED A0..BF), code points above U+10FFFF and truncated sequences:
```sql
SET default_transaction_read_only = on;
SELECT count(*) AS invalid_utf8_jobs
FROM jobs
WHERE encode(payload, 'hex') !~ '^(?:[0-7][0-9a-f]|(?:c[2-9a-f]|d[0-9a-f])[89ab][0-9a-f]|e0[ab][0-9a-f][89ab][0-9a-f]|(?:e[1-9a-ce-f])(?:[89ab][0-9a-f]){2}|ed[89][0-9a-f][89ab][0-9a-f]|f0(?:9[0-9a-f]|[ab][0-9a-f])(?:[89ab][0-9a-f]){2}|f[1-3](?:[89ab][0-9a-f]){3}|f48[0-9a-f](?:[89ab][0-9a-f]){2})*$';
```
**Proof that it works** (executed on `minicloud_claude_test`):
```
       label        |                    hex                     | regex_valid | expect 
--------------------+--------------------------------------------+-------------+--------
 ascii              | 7b226d223a226869227d                       | t           | t
 e-acute + CJK      | 7b226d223a5b22c3a9222c22e697a5e69cac225d7d | t           | t
 4-byte emoji       | f09f9880                                   | t           | t
 U+10FFFF           | f48fbfbf                                   | t           | t
 lone 0xff          | 22ff22                                     | f           | f
 overlong c0 af     | c0af                                       | f           | f
 overlong e0 80 af  | e080af                                     | f           | f
 surrogate ed a0 80 | eda080                                     | f           | f
 above U+10FFFF     | f4908080                                   | f           | f
 truncated e6 97    | e697                                       | f           | f
 lone continuation  | 80                                         | f           | f
 empty              |                                            | t           | t
(12 rows)

NOTICE:  mismatch 000154
NOTICE:  mismatch 002229
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 581400
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 007d
NOTICE:  mismatch 00
NOTICE:  mismatch 460013
NOTICE:  mismatch 0065
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 005c1f
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 2013007c
NOTICE:  mismatch 00
NOTICE:  mismatch 7df0b384ab00
NOTICE:  mismatch 0015
NOTICE:  mismatch 00c8b7d6bd71
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 5d317900
NOTICE:  mismatch 007e
NOTICE:  mismatch 00
NOTICE:  mismatch 2c5700
NOTICE:  mismatch 3600
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 3900
NOTICE:  mismatch 2300
NOTICE:  mismatch 0050
NOTICE:  mismatch 005f
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 0077
NOTICE:  mismatch 6c00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch dbbe00
NOTICE:  mismatch 5400
NOTICE:  mismatch 00
NOTICE:  mismatch 0009
NOTICE:  mismatch 2a00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 1100
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00c48f25
NOTICE:  mismatch 1300
NOTICE:  mismatch 470014
NOTICE:  mismatch 0057
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 004524
NOTICE:  mismatch 004a
NOTICE:  mismatch 00
NOTICE:  mismatch 006c
NOTICE:  mismatch 004a
NOTICE:  mismatch 6a003710
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 5600
NOTICE:  mismatch 7200
NOTICE:  mismatch 00
NOTICE:  mismatch c89f00
NOTICE:  mismatch 00eb94ab51
NOTICE:  mismatch 7500
NOTICE:  mismatch 007b
NOTICE:  mismatch dc9e00
NOTICE:  mismatch 0800
NOTICE:  mismatch 0069
NOTICE:  mismatch 0038
NOTICE:  mismatch 00
NOTICE:  mismatch 002215
NOTICE:  mismatch 00
NOTICE:  mismatch 6d3c00
NOTICE:  mismatch 00e380af
NOTICE:  mismatch c58e00
NOTICE:  mismatch 00
NOTICE:  mismatch 0073
NOTICE:  mismatch 2a2500
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch d8b500
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 79060060
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00085925
NOTICE:  mismatch d88600
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 0057
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 007139
NOTICE:  mismatch 00
NOTICE:  mismatch 7800
NOTICE:  mismatch 7a00
NOTICE:  mismatch 1f3a006d
NOTICE:  mismatch 600026c29911
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch d18f00
NOTICE:  mismatch 00
NOTICE:  mismatch 001433
NOTICE:  mismatch 0024
NOTICE:  mismatch 00
NOTICE:  mismatch 00
NOTICE:  mismatch 4800
NOTICE:  mismatch 4b00
NOTICE:  mismatch 00
NOTICE:  random byte strings: 200000, valid per PostgreSQL: 14154, regex mismatches: 132
DO
```
Interpretation: all 12 edge cases match the expectation. In the 200,000-string randomized cross-check against PostgreSQL's own validator (`convert(b,'UTF8','UTF8')`, which raises on invalid input), there were 132 disagreements, and every one contains a `00` byte. I checked this with awk: mismatches without a 00 byte = `0`. PostgreSQL refuses NUL in text, but NUL is valid UTF-8, and Go's `utf8.Valid` accepts it, so the regex follows the definition that matters for the JSON response. NUL can't be in a stored payload anyway, because the decoder rejects raw control characters in JSON strings.

**Count on my test DB** (read-only):
```
SET
     table_schema      
-----------------------
 c3b_live
 public
 test_sec_a280e6f9c054
 test_sec_cef69f064e60
(4 rows)

 invalid_utf8_jobs | all_jobs 
-------------------+----------
                 0 |     2508
(1 row)

 invalid_utf8_jobs | all_jobs 
-------------------+----------
                 0 |        1
(1 row)
```
The `c3b_live` row count here was taken before the base-coordinator job was added. With that job it was `1 | 2`, and the query returned the job's ID (above). The `test_sec_*` schemas are left over from test runs, and I did not count them.
**For the owner on a real DB:** run the query above as is, with `search_path` at the deployment schema (normally `public`).

## Known gaps / TODOs
- Existing rows with invalid UTF-8 are not rewritten or repaired. That would be a data migration and needs its own decision.
- The other six paths and worker output are unchanged on purpose (U+FFFD replacement).

## Open questions for the orchestrator
- `tests/abuse/oversize_worker_test.go` was edited with the owner's approval in-session. Please record the scope extension on the task entry (DOC-SYNC owns `docs/agents/TASKS.md`).

## Security review
- **Assumptions challenged:** does `AllowInvalidUTF8(false)` reach a `json.RawMessage` value, or does the raw copy bypass the check? Executed: yes, it reaches it (row `invalid_utf8_in_string` and row `C3b_invalid_utf8_in_payload_member_name`). Are ignored unknown fields checked? Executed: yes (`C3b_invalid_utf8_in_unknown_field`). Could the option leak to other paths? Executed: no. Their rows are byte-identical to the base, and the call sites are unchanged.
- **Attacks tried:** `\xff` in a payload string value, in a payload member name, in `task_type` and in an unknown field: all 400 and no job (executed). Overlong forms, surrogates and above-U+10FFFF sequences are covered by the decoder's UTF-8 check. I did not test them through the API one by one; this is **inferred** from the `jsontext` validation.
- **Not tested:** clients sending `\uD800`-style escaped lone surrogates. That is valid JSON text, and v1 decoding behaviour for it is unchanged by C3b.
- **Findings:** SEC-071 (Low): invalid UTF-8 in a stored payload made `GET /v1/jobs/{id}` invalid JSON. Fixed for new jobs by C3b (**executed**). Existing rows still return it (**executed**, base-coordinator control above).
