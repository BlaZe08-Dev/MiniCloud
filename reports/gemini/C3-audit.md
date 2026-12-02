Task: C3-audit
Branch: agent/gemini/C3-audit
Work tip (last commit before this report): 5cf7e49
Date: 2026-12-03

# Review C3

Commit reviewed: `5cf7e49` (base `98ad488`, commits `7f76008`, `947a126`, `7c143e4`, `b88205a`, `211df50`, `64f1930`, `5cf7e49`)
Verdict: APPROVE

## Checks

### 1. Rule width (read only)
- `AGENTS.md:63`:
  `Exception (owner decision for OD-27, 2026-12-02; ADR-0004 amendment): `/v1` may reject a request body that is not exactly one JSON value with unique member names (trailing data, duplicate names including names equal under the existing case-insensitive matching, or trailing content past the body limit), only with an owner decision in an ADR and a CHANGELOG "Behaviour change" entry; no other request that is valid today may start failing.`
- `docs/adr/0004-version-boundaries-and-compatibility.md:72-80`:
  `## Amendment 2026-12-02: request bodies must be exactly one JSON value with unique names (OD-27, C3) [Proposed until merged]`
  `- **Exception to section 2, item 1:** `/v1` may reject a request body that is not exactly one JSON value with unique member names (trailing data, duplicate names including names equal under the existing case-insensitive matching, or trailing content past the body limit). It needs an owner decision in an ADR and a CHANGELOG "Behaviour change" entry. No other request that is valid today may start failing; C3 proves this with the characterization matrix in `internal/api/json_decode_characterization_test.go`.`
- **Result:** No widening words. Both texts match the approved wording (one JSON value, unique names including case-equal names under existing case-insensitive matching, trailing content past the limit, owner decision in an ADR + CHANGELOG entry, and "no other request that is valid today may start failing").

### 2. Coverage (executed)
Command:
```bash
git grep -n "NewDecoder\|json.Unmarshal\|UnmarshalRead" -- internal/api ':!*_test.go'
```
Output:
- `internal/api/handlers.go:106` (doc comment on `decodeJSONBody`)
- `internal/api/handlers.go:111`: `return jsonv2.UnmarshalRead(r.Body, v, json.DefaultOptionsV1(), jsontext.AllowDuplicateNames(false))`
- `internal/api/handlers.go:412`: `if err := json.Unmarshal(req.RawNodeID, &id); err != nil {`

All seven request-body decode paths (`internal/api/handlers.go:213, 386, 453, 514, 580` and `internal/api/nodes.go:28, 58`) call `decodeJSONBody`. The remaining `json.Unmarshal` at `internal/api/handlers.go:412` decodes `req.RawNodeID` (`json.RawMessage`), which was already extracted and validated by `decodeJSONBody(r, &req)` (unique names and single-value EOF already enforced), into a `string` when `h.localOnly` is true, returning a fixed `400 INVALID_REQUEST` (`"node_id must be a string"`) on error.

### 3. Errors (read only and executed)
- **Read only:** Every `decodeJSONBody` caller (`internal/api/handlers.go:214, 387, 454, 515, 581`; `internal/api/nodes.go:29, 59`) returns `writeError(w, http.StatusBadRequest, "MALFORMED_JSON", "malformed JSON request body")`. No decoder text, byte offsets, or Go type names are forwarded.
- **Executed:** Started `./bin/coordinator` on `127.0.0.1:18081` (`MINICLOUD_STORAGE_DRIVER=postgres`, `minicloud_gemini_test`) and ran `curl` for seven failure kinds on `POST /v1/jobs`:
  1. `trailing_value` (`{"task_type":"echo","payload":{"a":1}}{"x":2}`): `{"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}}` `HTTP=400`
  2. `duplicate_key` (`{"task_type":"echo","task_type":"echo","payload":{"a":1}}`): `{"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}}` `HTTP=400`
  3. `case_variant_duplicate` (`{"task_type":"echo","Task_Type":"echo","payload":{"a":1}}`): `{"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}}` `HTTP=400`
  4. `nested_duplicate_payload` (`{"task_type":"echo","payload":{"a":1,"a":2}}`): `{"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}}` `HTTP=400`
  5. `syntax_error` (`{"task_type":`): `{"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}}` `HTTP=400`
  6. `type_mismatch` (`{"task_type":123,"payload":{}}`): `{"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}}` `HTTP=400`
  7. `padded_past_1MiB` (valid JSON + `1048586` trailing spaces): `{"error":{"code":"MALFORMED_JSON","message":"malformed JSON request body"}}` `HTTP=400`

### 4. Row diff (executed)
- Base `98ad488` (`~/mc-mut-gemini`): `go test -v ./internal/api -run TestAPI_JSONDecodeCharacterization` -> `PASS 1 FAIL 0` (114 rows in `characterizationWant`).
- Branch `5cf7e49`: `go test -v ./internal/api -run TestAPI_JSONDecodeCharacterization` -> `PASS 1 FAIL 0` (118 rows in `characterizationWant`).
- Map diff of `characterizationWant` (`98ad488` -> `5cf7e49`):
  - **0 removed**.
  - **4 added** (fix round 1): `HandleSubmitJob_POST_v1_jobs/OD27_nested_duplicate_payload`, `HandleSubmitJob_POST_v1_jobs/nested_case_variant_payload_kept`, `HandleSubmitJob_POST_v1_jobs/nested_duplicate_deep`, `HandleRegisterNode_POST_v1_nodes_register/nested_hardware_case_variant_duplicate`.
  - **37 changed**: the 36 OD-27 rows (`OD27_trailing_second_value` x7, `OD27_trailing_garbage` x7, `OD27_duplicate_key` x7, `duplicate_key_case_variant` x7, `oversized_trailing_whitespace` x7, `OD27_inner_node_id_duplicate_key` x1) all flipped to `400 MALFORMED_JSON`, plus `HandleSubmitJob_POST_v1_jobs/invalid_utf8_in_string` whose observation format changed in fix round 1 (`64f1930`) from `pick(...)` (which ran `json.Unmarshal` into `any` and replaced `\xff` with `\ufffd` in the test observer) to reading `payload` raw (`json.RawMessage`), preserving `201` and revealing the stored `\xff` byte.

### 5. Mutations (executed, throwaway worktree `~/mc-mut-gemini`, removed afterwards)
All three mutations were killed by `TestAPI_JSONDecodeCharacterization`:
- **(a) `AllowDuplicateNames(true)`** in `internal/api/handlers.go:111`:
  `FAIL` — `nested_hardware_case_variant_duplicate`, `HandleNodeTelemetry.../OD27_duplicate_key`, `HandleNodeTelemetry.../duplicate_key_case_variant` (and earlier paths) failed with `200` instead of `400 MALFORMED_JSON`.
- **(b) Bypass helper on `HandleSubmitJob`** (`internal/api/handlers.go:213`, replaced `decodeJSONBody(r, &req)` with `json.NewDecoder(r.Body).Decode(&req)`):
  `FAIL` — `oversized_trailing_whitespace`, `OD27_nested_duplicate_payload`, `nested_duplicate_deep` failed with `201` instead of `400 MALFORMED_JSON`.
- **(c) Drop trailing check on `HandleRenewLease`** (`internal/api/handlers.go:580`, replaced `decodeJSONBody(r, &req)` with `json.NewDecoder(r.Body).Decode(&req)`):
  `FAIL` — `OD27_duplicate_key`, `duplicate_key_case_variant`, `oversized_trailing_whitespace` failed with `200` instead of `400 MALFORMED_JSON`.

### 6. PostgreSQL byte-exact (executed)
Against `./bin/coordinator` on `minicloud_gemini_test`:
- Submitted `POST /v1/jobs` with `payload` `{  "a" : 1 , "A" : 2  }` -> created `job_1_b04621057097`.
- **Database (`jobs.payload` `BYTEA`):** `SELECT encode(payload, 'escape') FROM jobs WHERE id = 'job_1_b04621057097'` returned `{  "a" : 1 , "A" : 2  }` (exact bytes as sent).
- **`GET /v1/jobs/job_1_b04621057097`:** returned `"payload":{"a":1,"A":2}`. Note (minor): `writeJSON` (`jsonv2.Marshal` with `DefaultOptionsV1()`) compacts insignificant JSON whitespace when marshaling `json.RawMessage`, while preserving both case-variant keys (`"a"` and `"A"`), their order, and raw string bytes.
- Nested duplicate (`{"a":1,"a":2}`) and trailing value (`{"a":1}{"x":2}`) both returned `400 MALFORMED_JSON` (see Check 3).

### 7. Invalid UTF-8 inside `payload` (executed + read only)
- **Confirmed on `98ad488` and `5cf7e49`, on both `memory` and `postgres`:**
  Submitting `{"task_type":"echo","payload":{"message":"bad\xffbyte"}}` returns `201`, stores `bad\xffbyte` raw, and `GET /v1/jobs/{id}` returns raw `bad\xffbyte` (`b"bad\xffbyte" in raw == True`). Python `raw.decode("utf-8")` fails with `UnicodeDecodeError: 'utf-8' codec can't decode byte 0xff in position 71: invalid start byte` on both backends and both commits.
- **Clients affected (read only):**
  - `mc` (`cmd/mc/main.go:157-161`): uses `encoding/json` v1 `json.Unmarshal(body, &domain.Job)` where `Payload` is `json.RawMessage`; does not break.
  - `mcbench` (`cmd/mcbench/client.go:78-84`): uses `encoding/json` v1 `json.Unmarshal(data, &struct{ State string })`; skips `payload` and does not break.
  - **Clients that break:** strict UTF-8 / RFC 8259 JSON consumers (Python `r.read().decode("utf-8")`, JS `response.json()` / `JSON.parse`, Rust `serde_json`, Go `encoding/json/v2` without `AllowInvalidUTF8`).
- **Options assessment:**
  - **(a) Leave it and document it:** Zero `/v1` compatibility risk (preserves `AGENTS.md` OD-27 "no other request that is valid today may start failing"); already documented in `docs/protocol.md:12`. Downside: `GET /v1/jobs/{id}` can return non-UTF-8 bytes to strict clients.
  - **(b) Reject at submit:** **Conflicts with `AGENTS.md` `/v1` compatibility rule and the OD-27 exception** ("no other request that is valid today may start failing"); would require a new owner decision, ADR-0004 amendment, and CHANGELOG entry.
  - **(c) Replace at submit (with U+FFFD):** Keeps submit `201`, but mutates stored `payload` bytes (and `\xff` -> `\ufffd` expands 1 byte to 3 bytes, which could push a 64 KiB payload over `MaxPayloadSizeBytes`). Needs an owner decision.
  - **(d) Escape on output:** Preserves stored bytes in Postgres/memory and makes HTTP responses valid UTF-8, but `GET /v1/jobs/{id}` would no longer return the exact stored `payload` bytes (diverging from `docs/protocol.md:12`).
- **Recommendation:** **(a) Leave it and document it** for C3 (already done in `docs/protocol.md:12`). If strict UTF-8 HTTP responses are desired later, track it as a separate post-C3 owner decision.

### 8. Docs (read only)
- `docs/protocol.md:10-12`: Request Body Rules and 1 MiB limit match the code, including duplicates at every depth, case-variant duplicates on documented fields/structs vs `{"a":1,"A":2}` accepted in `payload`, and the corrected `payload` UTF-8 sentence ("Invalid UTF-8 in a string is replaced with U+FFFD, except inside `payload`, where the bytes are stored and returned unchanged.").
- `CHANGELOG.md:11`: `[Unreleased]` Behaviour change entry matches code and fix round 1.
- `docs/security/findings.md:50-51`: SEC-038 and SEC-039 accurately marked `Fixed by C3 (OD-27) [Proposed until merged]` with matching test names.
- `docs/security/test-plan.md:104-108`: Section 2.3 rows accurately updated to `Executed (C3)` with matching test names and row names.

### 9. Gates (executed)
- `make gate`: `PASS 601 SKIP 143 FAIL 0` (exit 0; `gofmt`, `go vet`, `go build`, `make test-docs`, `env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...`).
- `make test-db` (`minicloud_gemini_test`): `PASS 226 SKIP 0 FAIL 0` (exit 0).
- `make test-security` (`minicloud_gemini_test`): `PASS 84 SKIP 0 FAIL 0` (exit 0).

## Findings
None (no blocker or major findings).
