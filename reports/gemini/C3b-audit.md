Task: C3b-audit
Branch: agent/gemini/C3b-audit
Work tip (last commit before this report): 739d9d0
Date: 2026-12-03

# Review C3b
Commit reviewed: `739d9d0` (`origin/agent/claude/C3b`, base `c844a4b`)
Verdict: APPROVE

## Summary of Checks

1. **Rule width (read only):**
   - `AGENTS.md` (line 64):
     > Exception (owner decision 2026-12-03, ADR-0004 amendment): `POST /v1/jobs` may reject a body containing invalid UTF-8 (which RFC 8259 does not allow), only with an ADR record and a CHANGELOG "Behaviour change" entry; other endpoints keep replacing invalid UTF-8 with U+FFFD.
   - `docs/adr/0004-version-boundaries-and-compatibility.md` (Amendment 2026-12-03):
     > **Exception to section 2, item 1:** `POST /v1/jobs` may reject a body containing invalid UTF-8, only with an ADR record and a CHANGELOG "Behaviour change" entry. No other request that is valid today may start failing; `TestAPI_JSONDecodeCharacterization` keeps the other six paths' invalid-UTF-8 rows unchanged.
   - Both cover only `POST /v1/jobs`, only invalid UTF-8, require an ADR record and a CHANGELOG "Behaviour change" entry, and keep U+FFFD replacement on the other six decode paths and worker result output.

2. **Only the submit path is stricter (executed):**
   - `git grep -n "decodeJSONBody(" internal/api` shows 7 call sites (`internal/api/handlers.go`: lines 216, 389, 456, 517, 583; `internal/api/nodes.go`: lines 28, 58). Only `HandleSubmitJob` (`internal/api/handlers.go:216`) passes `jsontext.AllowInvalidUTF8(false)`.
   - `git diff c844a4b -- internal/api/json_decode_characterization_test.go` confirms only `HandleSubmitJob_POST_v1_jobs/invalid_utf8_in_string` flipped (201 -> `400 MALFORMED_JSON | no job`), plus 4 new submit rows (`C3b_invalid_utf8_in_task_type`, `C3b_invalid_utf8_in_unknown_field`, `C3b_invalid_utf8_in_payload_member_name`, `valid_non_ascii_payload_kept`). The other six paths' UTF-8 rows are untouched.

3. **Option order & OD-27 preservation (read only and executed):**
   - `decodeJSONBody` (`internal/api/handlers.go:111-112`) is unexported and appends `opts...` after `json.DefaultOptionsV1(), jsontext.AllowDuplicateNames(false)`. Passing `jsontext.AllowInvalidUTF8(false)` on submit does not alter duplicate-key or trailing-data rejection. (Note: as `decodeJSONBody` is unexported in `internal/api`, no external caller can pass `AllowDuplicateNames(true)`.)
   - `go test -v -count=1 -run TestAPI_JSONDecodeCharacterization/HandleSubmitJob_POST_v1_jobs ./internal/api/` passed all 23 subtests (`ok github.com/BlaZe08-Dev/MiniCloud/internal/api 1.111s`), including `OD27_trailing_second_value`, `OD27_trailing_garbage`, `OD27_duplicate_key`, `duplicate_key_case_variant`, `OD27_nested_duplicate_payload`, and `nested_duplicate_deep`.

4. **Abuse test rewrite (read only and executed):**
   - `TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho` in `tests/abuse/oversize_worker_test.go` keeps its exact name and `tests/security-tests.list` matches (line 37).
   - It asserts `400 MALFORMED_JSON` and `0` queued jobs for invalid UTF-8 on both `memory` and `postgres` backends, with a positive control (`1` queued job for valid `"ab"`).
   - `TestAbuse_WorkerResult_InvalidUTF8InOutput` remains intact and proves U+FFFD replacement of worker output.
   - Executed `go test -v -count=1 -run 'TestAbuse_WorkerResult_InvalidUTF8(ViaBuiltinEcho|InOutput)' ./tests/abuse/` with `MINICLOUD_TEST_DATABASE_URL`: both passed on `memory` and `postgres` (`ok github.com/BlaZe08-Dev/MiniCloud/tests/abuse 0.790s`).

5. **Mutation proof (executed, throwaway worktree `~/mc-mut-gemini`, removed afterwards):**
   - Removed `jsontext.AllowInvalidUTF8(false)` from `HandleSubmitJob` in `internal/api/handlers.go`.
   - `TestAPI_JSONDecodeCharacterization` failed on `invalid_utf8_in_string`, `C3b_invalid_utf8_in_task_type`, `C3b_invalid_utf8_in_unknown_field`, and `C3b_invalid_utf8_in_payload_member_name` (`FAIL github.com/BlaZe08-Dev/MiniCloud/internal/api 7.461s`).
   - `TestPostgresSubmit_InvalidUTF8NotStored` failed (`got 201 ... 1 jobs rows after a rejected submit, want 0`, `FAIL github.com/BlaZe08-Dev/MiniCloud/tests/integration 0.192s`).
   - `TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho` failed on both `memory` and `postgres` (`got 201 ... want 400 MALFORMED_JSON`, `FAIL github.com/BlaZe08-Dev/MiniCloud/tests/abuse 0.201s`).

6. **Live PostgreSQL coordinator checks (executed, throwaway schema `c3b_audit_live` on `minicloud_gemini_test`, dropped afterwards):**
   - `\xff` in `payload` -> `HTTP 400` (`MALFORMED_JSON`), `0` rows in `c3b_audit_live.jobs`.
   - `\xff` in ignored unknown field (`zz_note`) -> `HTTP 400` (`MALFORMED_JSON`).
   - Overlong encoding (`\xc0\xaf`) -> `HTTP 400` (`MALFORMED_JSON`).
   - Surrogate (`\xed\xa0\x80`) -> `HTTP 400` (`MALFORMED_JSON`).
   - Valid `{"m":["é","日本","😀"]}` -> `HTTP 201` (`job_1_69d344c8f729`); DB hex (`encode(payload, 'hex')`) and `GET /v1/jobs/job_1_69d344c8f729` payload hex both matched `7b226d223a5b22c3a9222c22e697a5e69cac222c22f09f9880225d7d` identically.

7. **Legacy-row query (executed):**
   - Read-only count query on `minicloud_gemini_test` (`public` schema): `invalid_utf8_jobs = 2 | all_jobs = 3`.
   - Inserted raw `\xff` row (`job_legacy_ff`, `decode('7b226d223a22ff227d', 'hex')`) into `c3b_audit_live.jobs`: query returned `invalid_utf8_jobs = 1 | all_jobs = 2`.
   - `GET /v1/jobs/job_legacy_ff` on the C3b coordinator returned the raw `\xff` byte, causing Python `json.loads` to raise `UnicodeDecodeError: 'utf-8' codec can't decode byte 0xff in position 57: invalid start byte` (expected and documented).
   - **Safety for real DB:** Safe to give to the owner. `SET default_transaction_read_only = on;` prevents any writes, and the `SELECT` takes only an `AccessShareLock` (no row or write locks). Note that it performs a sequential scan with regex evaluation over `jobs.payload`.

8. **Docs (read only):**
   - `docs/protocol.md` (line 12), `CHANGELOG.md` (line 11), and `docs/security/findings.md` (`SEC-071`) all accurately match the implementation, tests, and legacy-row behavior.

9. **Gates (executed):**
   - `env -u MINICLOUD_TEST_DATABASE_URL make gate`: `PASS 601 SKIP 144 FAIL 0` (exit 0).
   - `make test-db` (with `MINICLOUD_TEST_DATABASE_URL` from `.env`): `PASS 227 SKIP 0 FAIL 0` (exit 0).
   - `make test-security` (with `MINICLOUD_TEST_DATABASE_URL` from `.env`): `PASS 84 SKIP 0 FAIL 0` (exit 0).
   - `make test-outage` was not run, per spec.

## Handoff claims re-run
- Row diff and unchanged other 6 paths: re-run, match **yes**.
- Mutation proof (characterization, PG integration, abuse test): re-run, match **yes**.
- Live PostgreSQL coordinator checks + legacy-row query: re-run (plus overlong/surrogate/4-byte emoji), match **yes**.
- `make gate` (601/144/0), `make test-db` (227/0/0), `make test-security` (84/0/0): re-run, match **yes**.

## Findings
None.

## Attacks attempted that did NOT find issues
- Invalid UTF-8 (`\xff`) in `payload`, `task_type`, `payload` member name, and ignored unknown field on `POST /v1/jobs`: all rejected with `400 MALFORMED_JSON` and 0 rows stored.
- Overlong UTF-8 (`\xc0\xaf`) and UTF-8 surrogate (`\xed\xa0\x80`) in `payload` on `POST /v1/jobs`: both rejected with `400 MALFORMED_JSON`.
- Valid multi-byte UTF-8 (`"é"`, `"日本"`, `"😀"`): accepted with `201`, stored and returned byte-for-byte.
- Duplicate keys and trailing data on `POST /v1/jobs`: still rejected with `400 MALFORMED_JSON`.

## Tests added
None (audit only).
