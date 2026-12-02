Task: C3-PROBE
Branch: agent/claude/C3-PROBE
Work tip (last commit before this report): 7f8cc1e
Date: 2026-12-02

# Handoff C3-PROBE

Branch / last commit: `agent/claude/C3-PROBE`, base `origin/main` `9573195`, work tip `7f8cc1e` (test), then this report.

## What changed (by package)
- `internal/api/json_decode_characterization_test.go` (new, test only): `TestAPI_JSONDecodeCharacterization`, 114 subtests (7 paths x 15 rows, plus `number_as_string` on 6 paths, plus 3 rows for the inner `node_id` decode). No production code, docs or Makefile changed.

## Step 1: toolchain facts (executed, verbatim)
```
$ go version
go version go1.27.4 linux/amd64
$ go env GOEXPERIMENT

(empty line above = no experiment flag set)
$ go list -f "{{.ImportPath}} {{len .GoFiles}} files" encoding/json/v2 encoding/json/jsontext
encoding/json/v2 13 files
encoding/json/jsontext 11 files
$ grep -n "JSONv2:" $GOROOT/src/internal/buildcfg/exp.go
87:		JSONv2:                true,
$ go list -f "{{.GoFiles}}" encoding/json
[v2_decode.go v2_encode.go v2_indent.go v2_inject.go v2_options.go v2_scanner.go v2_stream.go]
$ head -5 decode.go / v2_decode.go build tags
/usr/local/go/src/encoding/json/v2_stream.go:5://go:build goexperiment.jsonv2
/usr/local/go/src/encoding/json/decode.go:8://go:build !goexperiment.jsonv2
/usr/local/go/src/encoding/json/v2_decode.go:5://go:build goexperiment.jsonv2
$ grep -n (v1 Unmarshal / NewDecoder / Decode on v2)
111:	return jsonv2.Unmarshal(data, v, DefaultOptionsV1())
47:	dec.opts = DefaultOptionsV1()
48:	dec.dec = jsontext.NewDecoder(r, dec.opts)
78:	b, err := dec.dec.ReadValue()
90:	return jsonv2.Unmarshal(b, v, dec.opts)
```
Facts (Decided, executed):
- go1.27.4, `GOEXPERIMENT` empty. JSONv2 is a **baseline** experiment (`internal/buildcfg/exp.go:87`, `JSONv2: true`), so `encoding/json/v2` and `encoding/json/jsontext` build with no flag. `internal/api/handlers.go` already imports both and `go build ./...` passes.
- v1 `encoding/json` **runs on v2** in this release: only the `v2_*.go` files build. `Unmarshal` is `jsonv2.Unmarshal(data, v, DefaultOptionsV1())` (`$GOROOT/src/encoding/json/v2_decode.go:111`). `NewDecoder` sets `DefaultOptionsV1()` and wraps a `jsontext.Decoder` (`v2_stream.go:47-48`). `Decode` calls `dec.dec.ReadValue()` and then `jsonv2.Unmarshal(b, v, dec.opts)` (`v2_stream.go:78`, `:90`). `ReadValue` reads one value and never looks past it, so trailing data is ignored.
- Options, all present (`go doc` executed): `jsontext.AllowDuplicateNames(v bool)`, `jsontext.AllowInvalidUTF8(v bool)` (invalid bytes become U+FFFD), `json/v2.MatchCaseInsensitiveNames(v bool)` (its doc says it **also affects duplicate detection**: `"foo"` and `"Foo"` that match one field count as duplicates), `json/v2.RejectUnknownMembers(v bool)`, and `encoding/json.DefaultOptionsV1()`. Per its doc and `jsonopts/options.go:61`, `DefaultOptionsV1()` sets `MatchCaseInsensitiveNames`, `AllowDuplicateNames` and `AllowInvalidUTF8` to true, and does not set `RejectUnknownMembers`.
- Other APIs found (step 3 candidate C): `jsonv2.UnmarshalRead` (doc: "The input must be a single JSON value… consumes the entirety of io.Reader until io.EOF"), `jsonv2.UnmarshalDecode`, and `jsontext.Value.IsValid(opts...)`, which checks duplicates and UTF-8 and ignores every other option.
- The nesting limit is `maxNestingDepth = 10000` (`$GOROOT/src/encoding/json/jsontext/state.go:53`).

## The seven decode paths (confirmed by code reading at 9573195)
| # | site | handler | route |
|---|---|---|---|
| 1 | handlers.go:203 | HandleSubmitJob | POST /v1/jobs |
| 2 | handlers.go:376 (+ inner `json.Unmarshal(req.RawNodeID, &id)` at :402) | HandleRegisterWorker | POST /v1/workers/register |
| 3 | handlers.go:443 | HandleWorkerHeartbeat | POST /v1/workers/{id}/heartbeat |
| 4 | handlers.go:504 | HandleReportResult | POST /v1/jobs/{id}/attempts/{attempt_id}/result |
| 5 | handlers.go:570 | HandleRenewLease | POST /v1/jobs/{id}/attempts/{attempt_id}/renew |
| 6 | nodes.go:29 | HandleRegisterNode | POST /v1/nodes/register |
| 7 | nodes.go:59 | HandleNodeTelemetry | POST /v1/nodes/{node_id}/telemetry |

Every path maps any decode error to the fixed `400 MALFORMED_JSON "malformed JSON request body"`, so decoder error text does not reach clients today.

## Step 2: characterization baseline (executed; every row passes today)
Each subtest builds a fresh in-memory environment (`newNodeEnv(t, true)`), sends a real HTTP request through `api.NewServer(...).Handler()` (so the 1 MiB `MaxBytesReader` middleware applies), and pins `"<status> <code> | <stored result read back through the GET API>"`.

Today's behaviour, the same on all 7 paths unless stated:
| row | today |
|---|---|
| baseline | accepted, stored |
| OD27_trailing_second_value `{..}{..}` | **accepted**, first value stored |
| OD27_trailing_garbage `{..}x` | **accepted**, first value stored |
| trailing_whitespace | accepted |
| OD27_duplicate_key | **accepted, last value wins** (submit timeout 45→30, worker version, result output, renew worker_id, node display_name, telemetry cpu_load). Heartbeat: the repository ignores `available_slots` (`storage/inmemory.go:333`), so which value wins cannot be seen; the row pins only that the call stored (`last_heartbeat_at`). |
| duplicate_key_case_variant (`"VERSION":..,"version":..`) | accepted, last value wins (the exact-case value is last) |
| unknown_field | accepted, ignored |
| case_different_key (`Task_Type`, `ID`, …) | **accepted**: names match case-insensitively |
| invalid_utf8_in_string | accepted, bytes stored as U+FFFD (`"bad�byte"`). The status then depends on the field: renew `409 STALE_ATTEMPT_REJECTED` (lease_token no longer matches), telemetry `400 INVALID_REQUEST` (session_id format), heartbeat accepted (the bad bytes are in an unknown member) |
| null_required_field | decodes to the zero value; then handler validation: `400 INVALID_REQUEST` (submit, worker, result, renew, node), `400 UNSUPPORTED_CONTRACT_VERSION` (telemetry), **accepted on heartbeat** (`available_slots: null` → 0) |
| empty_body | 400 MALFORMED_JSON |
| oversized_body (> `api.MaxRequestSizeBytes` = 1 MiB, `internal/api/server.go:14`) | 400 MALFORMED_JSON (SEC-043, unchanged) |
| oversized_trailing_whitespace (valid body + 1 MiB of spaces) | **accepted**: the decoder stops after the first value and never reaches the limit |
| deep_nesting_10000 (in an unknown member) | accepted |
| deep_nesting_10001 | 400 MALFORMED_JSON (jsontext max depth) |
| number_as_string | 400 MALFORMED_JSON (skipped on renew, because `RenewLeaseRequest` has no numeric field) |
| inner_node_id_invalid_utf8 (path 2) | 400 INVALID_REQUEST (decoded to U+FFFD, then `ValidateNodeID` fails) |
| inner_node_id_number_as_string_type (path 2, `node_id: 7`) | 400 INVALID_REQUEST "node_id must be a string" |
| OD27_inner_node_id_duplicate_key (path 2) | accepted, last `node_id` wins |

All expectations are pinned verbatim in `characterizationWant` (test file line 350).

Mutation proof (executed in a throwaway worktree `~/mc-mut-claude`, removed afterwards): I replaced only the SubmitJob decode (handlers.go:203) with candidate C. Exactly the expected rows failed, and no others:
```
--- FAIL: TestAPI_JSONDecodeCharacterization (7.43s)
    --- FAIL: TestAPI_JSONDecodeCharacterization/HandleSubmitJob_POST_v1_jobs/OD27_trailing_second_value (0.00s)
    --- FAIL: TestAPI_JSONDecodeCharacterization/HandleSubmitJob_POST_v1_jobs/OD27_trailing_garbage (0.00s)
    --- FAIL: TestAPI_JSONDecodeCharacterization/HandleSubmitJob_POST_v1_jobs/OD27_duplicate_key (0.00s)
    --- FAIL: TestAPI_JSONDecodeCharacterization/HandleSubmitJob_POST_v1_jobs/oversized_trailing_whitespace (0.51s)
FAIL
```

## Step 3: candidate comparison (executed with a throwaway program `zz_c3probe/`, deleted, not committed)
The program used the same matrix and the real request types (`api.SubmitJobRequest`, a copy of the unexported `registerWorkerRequest`, `api.HeartbeatRequest`, `api.ReportResultRequest`, `api.RenewLeaseRequest`, `domain.NodeRegistration`, `domain.NodeTelemetryReport`). Each body went through `http.MaxBytesReader(…, 1 MiB)`. "same" means the same accept or reject result as today and, when accepted, a byte-identical re-marshalled value (for path 2 this includes the inner `node_id` decode).
- **A**: today's decoder plus `dec.Token()` must return `io.EOF`.
- **B1**: `jsonv2.UnmarshalRead(r, v, JoinOptions(json.DefaultOptionsV1(), jsontext.AllowDuplicateNames(false)))`. `AllowInvalidUTF8` and case-insensitive matching come from `DefaultOptionsV1`, and the trailing-data check is built in.
- **B2**: `jsontext.NewDecoder(r, opts)` plus `jsonv2.UnmarshalDecode` plus `ReadToken() == io.EOF`, with the same options.
- **C**: `io.ReadAll`, then `jsontext.Value(b).IsValid(AllowDuplicateNames(false), AllowInvalidUTF8(true))`, then v1 `json.Unmarshal(b, v)`, which already rejects trailing data.

Full candidate-by-row table (verbatim program output):

| path | row | today | A | B1 | B2 | C |
|---|---|---|---|---|---|---|
| SubmitJob 203 | baseline | accept | same | same | same | same |
| SubmitJob 203 | OD27_trailing_second_value | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| SubmitJob 203 | OD27_trailing_garbage | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| SubmitJob 203 | trailing_whitespace | accept | same | same | same | same |
| SubmitJob 203 | OD27_duplicate_key | accept | **NOT REJECTED** | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| SubmitJob 203 | duplicate_key_case_variant | accept | same | **UNINTENDED** | **UNINTENDED** | same |
| SubmitJob 203 | unknown_field | accept | same | same | same | same |
| SubmitJob 203 | case_different_key | accept | same | same | same | same |
| SubmitJob 203 | invalid_utf8_in_string | accept | same | same | same | same |
| SubmitJob 203 | null_required_field | accept | same | same | same | same |
| SubmitJob 203 | empty_body | reject | same | same | same | same |
| SubmitJob 203 | oversized_body | reject | same | same | same | same |
| SubmitJob 203 | oversized_trailing_whitespace | accept | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** |
| SubmitJob 203 | deep_nesting_10000 | accept | same | same | same | same |
| SubmitJob 203 | deep_nesting_10001 | reject | same | same | same | same |
| SubmitJob 203 | number_as_string | reject | same | same | same | same |
| RegisterWorker 376(+402) | baseline | accept | same | same | same | same |
| RegisterWorker 376(+402) | OD27_trailing_second_value | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| RegisterWorker 376(+402) | OD27_trailing_garbage | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| RegisterWorker 376(+402) | trailing_whitespace | accept | same | same | same | same |
| RegisterWorker 376(+402) | OD27_duplicate_key | accept | **NOT REJECTED** | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| RegisterWorker 376(+402) | duplicate_key_case_variant | accept | same | **UNINTENDED** | **UNINTENDED** | same |
| RegisterWorker 376(+402) | unknown_field | accept | same | same | same | same |
| RegisterWorker 376(+402) | case_different_key | accept | same | same | same | same |
| RegisterWorker 376(+402) | invalid_utf8_in_string | accept | same | same | same | same |
| RegisterWorker 376(+402) | null_required_field | accept | same | same | same | same |
| RegisterWorker 376(+402) | empty_body | reject | same | same | same | same |
| RegisterWorker 376(+402) | oversized_body | reject | same | same | same | same |
| RegisterWorker 376(+402) | oversized_trailing_whitespace | accept | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** |
| RegisterWorker 376(+402) | deep_nesting_10000 | accept | same | same | same | same |
| RegisterWorker 376(+402) | deep_nesting_10001 | reject | same | same | same | same |
| RegisterWorker 376(+402) | number_as_string | reject | same | same | same | same |
| RegisterWorker 376(+402) | inner_node_id_invalid_utf8 | accept | same | same | same | same |
| RegisterWorker 376(+402) | inner_node_id_number_as_string_type | accept | same | same | same | same |
| RegisterWorker 376(+402) | OD27_inner_node_id_duplicate_key | accept | **NOT REJECTED** | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| WorkerHeartbeat 443 | baseline | accept | same | same | same | same |
| WorkerHeartbeat 443 | OD27_trailing_second_value | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| WorkerHeartbeat 443 | OD27_trailing_garbage | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| WorkerHeartbeat 443 | trailing_whitespace | accept | same | same | same | same |
| WorkerHeartbeat 443 | OD27_duplicate_key | accept | **NOT REJECTED** | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| WorkerHeartbeat 443 | duplicate_key_case_variant | accept | same | **UNINTENDED** | **UNINTENDED** | same |
| WorkerHeartbeat 443 | unknown_field | accept | same | same | same | same |
| WorkerHeartbeat 443 | case_different_key | accept | same | same | same | same |
| WorkerHeartbeat 443 | invalid_utf8_in_string | accept | same | same | same | same |
| WorkerHeartbeat 443 | null_required_field | accept | same | same | same | same |
| WorkerHeartbeat 443 | empty_body | reject | same | same | same | same |
| WorkerHeartbeat 443 | oversized_body | reject | same | same | same | same |
| WorkerHeartbeat 443 | oversized_trailing_whitespace | accept | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** |
| WorkerHeartbeat 443 | deep_nesting_10000 | accept | same | same | same | same |
| WorkerHeartbeat 443 | deep_nesting_10001 | reject | same | same | same | same |
| WorkerHeartbeat 443 | number_as_string | reject | same | same | same | same |
| ReportResult 504 | baseline | accept | same | same | same | same |
| ReportResult 504 | OD27_trailing_second_value | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| ReportResult 504 | OD27_trailing_garbage | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| ReportResult 504 | trailing_whitespace | accept | same | same | same | same |
| ReportResult 504 | OD27_duplicate_key | accept | **NOT REJECTED** | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| ReportResult 504 | duplicate_key_case_variant | accept | same | **UNINTENDED** | **UNINTENDED** | same |
| ReportResult 504 | unknown_field | accept | same | same | same | same |
| ReportResult 504 | case_different_key | accept | same | same | same | same |
| ReportResult 504 | invalid_utf8_in_string | accept | same | same | same | same |
| ReportResult 504 | null_required_field | accept | same | same | same | same |
| ReportResult 504 | empty_body | reject | same | same | same | same |
| ReportResult 504 | oversized_body | reject | same | same | same | same |
| ReportResult 504 | oversized_trailing_whitespace | accept | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** |
| ReportResult 504 | deep_nesting_10000 | accept | same | same | same | same |
| ReportResult 504 | deep_nesting_10001 | reject | same | same | same | same |
| ReportResult 504 | number_as_string | reject | same | same | same | same |
| RenewLease 570 | baseline | accept | same | same | same | same |
| RenewLease 570 | OD27_trailing_second_value | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| RenewLease 570 | OD27_trailing_garbage | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| RenewLease 570 | trailing_whitespace | accept | same | same | same | same |
| RenewLease 570 | OD27_duplicate_key | accept | **NOT REJECTED** | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| RenewLease 570 | duplicate_key_case_variant | accept | same | **UNINTENDED** | **UNINTENDED** | same |
| RenewLease 570 | unknown_field | accept | same | same | same | same |
| RenewLease 570 | case_different_key | accept | same | same | same | same |
| RenewLease 570 | invalid_utf8_in_string | accept | same | same | same | same |
| RenewLease 570 | null_required_field | accept | same | same | same | same |
| RenewLease 570 | empty_body | reject | same | same | same | same |
| RenewLease 570 | oversized_body | reject | same | same | same | same |
| RenewLease 570 | oversized_trailing_whitespace | accept | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** |
| RenewLease 570 | deep_nesting_10000 | accept | same | same | same | same |
| RenewLease 570 | deep_nesting_10001 | reject | same | same | same | same |
| RegisterNode nodes.go:29 | baseline | accept | same | same | same | same |
| RegisterNode nodes.go:29 | OD27_trailing_second_value | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| RegisterNode nodes.go:29 | OD27_trailing_garbage | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| RegisterNode nodes.go:29 | trailing_whitespace | accept | same | same | same | same |
| RegisterNode nodes.go:29 | OD27_duplicate_key | accept | **NOT REJECTED** | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| RegisterNode nodes.go:29 | duplicate_key_case_variant | accept | same | **UNINTENDED** | **UNINTENDED** | same |
| RegisterNode nodes.go:29 | unknown_field | accept | same | same | same | same |
| RegisterNode nodes.go:29 | case_different_key | accept | same | same | same | same |
| RegisterNode nodes.go:29 | invalid_utf8_in_string | accept | same | same | same | same |
| RegisterNode nodes.go:29 | null_required_field | accept | same | same | same | same |
| RegisterNode nodes.go:29 | empty_body | reject | same | same | same | same |
| RegisterNode nodes.go:29 | oversized_body | reject | same | same | same | same |
| RegisterNode nodes.go:29 | oversized_trailing_whitespace | accept | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** |
| RegisterNode nodes.go:29 | deep_nesting_10000 | accept | same | same | same | same |
| RegisterNode nodes.go:29 | deep_nesting_10001 | reject | same | same | same | same |
| RegisterNode nodes.go:29 | number_as_string | reject | same | same | same | same |
| NodeTelemetry nodes.go:59 | baseline | accept | same | same | same | same |
| NodeTelemetry nodes.go:59 | OD27_trailing_second_value | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| NodeTelemetry nodes.go:59 | OD27_trailing_garbage | accept | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| NodeTelemetry nodes.go:59 | trailing_whitespace | accept | same | same | same | same |
| NodeTelemetry nodes.go:59 | OD27_duplicate_key | accept | **NOT REJECTED** | REJECT (OD-27) | REJECT (OD-27) | REJECT (OD-27) |
| NodeTelemetry nodes.go:59 | duplicate_key_case_variant | accept | same | **UNINTENDED** | **UNINTENDED** | same |
| NodeTelemetry nodes.go:59 | unknown_field | accept | same | same | same | same |
| NodeTelemetry nodes.go:59 | case_different_key | accept | same | same | same | same |
| NodeTelemetry nodes.go:59 | invalid_utf8_in_string | accept | same | same | same | same |
| NodeTelemetry nodes.go:59 | null_required_field | accept | same | same | same | same |
| NodeTelemetry nodes.go:59 | empty_body | reject | same | same | same | same |
| NodeTelemetry nodes.go:59 | oversized_body | reject | same | same | same | same |
| NodeTelemetry nodes.go:59 | oversized_trailing_whitespace | accept | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** | **UNINTENDED** |
| NodeTelemetry nodes.go:59 | deep_nesting_10000 | accept | same | same | same | same |
| NodeTelemetry nodes.go:59 | deep_nesting_10001 | reject | same | same | same | same |
| NodeTelemetry nodes.go:59 | number_as_string | reject | same | same | same | same |

```

unintended-or-missed per candidate: map[A:15 B1:14 B2:14 C:7]

error texts today:
  empty_body: EOF
  oversized_body: http: request body too large
  deep_nesting_10001: exceeded max depth
  number_as_string: json: cannot unmarshal string into Go struct field SubmitJobRequest.timeout_seconds of type int

error texts A:
  OD27_trailing_second_value: A: unexpected data after top-level value
  OD27_trailing_garbage: invalid character 'x' looking for beginning of value
  empty_body: EOF
  oversized_body: http: request body too large
  oversized_trailing_whitespace: http: request body too large
  deep_nesting_10001: exceeded max depth
  number_as_string: json: cannot unmarshal string into Go struct field SubmitJobRequest.timeout_seconds of type int

error texts B1:
  OD27_trailing_second_value: invalid character '{' after top-level value
  OD27_trailing_garbage: invalid character 'x' after top-level value
  OD27_duplicate_key: duplicate object member name
  duplicate_key_case_variant: duplicate object member name
  OD27_inner_node_id_duplicate_key: duplicate object member name
  empty_body: unexpected end of JSON input
  oversized_body: http: request body too large
  oversized_trailing_whitespace: http: request body too large
  deep_nesting_10001: exceeded max depth
  number_as_string: json: cannot unmarshal string into Go struct field SubmitJobRequest.timeout_seconds of type int

error texts B2:
  OD27_trailing_second_value: B2: unexpected data after top-level value
  OD27_trailing_garbage: jsontext: invalid character 'x' at start of value after offset 69
  OD27_duplicate_key: duplicate object member name
  duplicate_key_case_variant: duplicate object member name
  OD27_inner_node_id_duplicate_key: duplicate object member name
  empty_body: EOF
  oversized_body: http: request body too large
  oversized_trailing_whitespace: jsontext: read error: http: request body too large
  deep_nesting_10001: exceeded max depth
  number_as_string: json: cannot unmarshal string into Go struct field SubmitJobRequest.timeout_seconds of type int

error texts C:
  OD27_trailing_second_value: invalid character '{' after top-level value
  OD27_trailing_garbage: invalid character 'x' after top-level value
  OD27_duplicate_key: C: invalid JSON (duplicate member name)
  OD27_inner_node_id_duplicate_key: C: invalid JSON (duplicate member name)
  empty_body: unexpected end of JSON input
  oversized_body: http: request body too large
  oversized_trailing_whitespace: http: request body too large
  deep_nesting_10001: exceeded max depth
  number_as_string: json: cannot unmarshal string into Go struct field SubmitJobRequest.timeout_seconds of type int
```

(The table counts "unintended or not rejected" cells, so A's 15 includes its 7 missed `OD27_duplicate_key` rows and the missed inner duplicate.)

Results per candidate (Decided, executed):
- **A** does not reject duplicates (8 OD-27 rows missed). Unintended change: oversized_trailing_whitespace x7.
- **B1 / B2** reject all OD-27 rows. Unintended changes: oversized_trailing_whitespace x7, and **duplicate_key_case_variant x7 is rejected**, because `MatchCaseInsensitiveNames` (set by the v1 defaults) makes `VERSION` and `version` duplicates. No option keeps case-insensitive matching while excluding case variants from duplicate detection (go doc, quoted above).
- **C** rejects all OD-27 rows. Its only unintended change is oversized_trailing_whitespace x7. Case variants keep v1 last-wins.
- **oversized_trailing_whitespace is changed by every candidate**: any trailing-data check has to read past the first value, and a body over 1 MiB then hits `MaxBytesReader`. No candidate has zero unintended changes.
- Error text: the handlers write the fixed `MALFORMED_JSON` message today. If the shared helper keeps that, none of the texts above reach clients. B2's `jsontext: invalid character 'x' at start of value after offset 69` and the v1 type errors (`Go struct field SubmitJobRequest.timeout_seconds`) contain offsets and Go type names, so they must **not** be passed through (SEC-024 class).

## Step 4: recommendation (Proposed)
**Candidate C**. It has the fewest unintended changes (1 row kind, which all candidates share), keeps v1 semantics for everything else, including case-variant last-wins, and uses only stdlib already in the build. Cost: one `io.ReadAll` (bounded by 1 MiB) and two passes over the body.

Shared helper sketch (signature only; C3 would put it in `internal/api`):
```go
// decodeJSONBody decodes exactly one JSON value from r.Body into v with v1 semantics,
// rejecting trailing data and exact-duplicate member names (OD-27). Callers map any
// error to 400 MALFORMED_JSON with the fixed message; the error text is never sent.
func decodeJSONBody(r *http.Request, v any) error
```
It replaces the 7 `json.NewDecoder(r.Body).Decode(&x)` calls. The inner `json.Unmarshal(req.RawNodeID, &id)` at handlers.go:402 can stay: by then the outer pass has validated the whole body, including duplicates inside `node_id`.

Rows C3 would flip, all to `400 MALFORMED_JSON` with nothing stored:
- `*/OD27_trailing_second_value`, `*/OD27_trailing_garbage`, `*/OD27_duplicate_key` on all 7 paths, plus `HandleRegisterWorker…/OD27_inner_node_id_duplicate_key` (22 rows);
- `*/oversized_trailing_whitespace` on all 7 paths (7 rows), **only if the owner accepts it** (see questions);
- outside this file: `TestAbuse_TrailingDuplicateUnknownFields` (`tests/abuse/abuse_test.go:110`) asserts today's accept-and-last-wins for trailing and duplicate data (SEC-038/039) and must flip in C3 too.

## Commands run + real output
- Verify 2: `go test -race -count=3 -run 'Characterization' ./internal/api -v | grep -c -- '--- PASS'` → `345` (3 x (114 subtests + 1 parent)); `--- FAIL` count `0`; `ok  github.com/BlaZe08-Dev/MiniCloud/internal/api 31.142s`.
- Verify 4: `make gate`:
```
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
PASS 601 SKIP 143 FAIL 0
GATE PASSED (143 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
  Against the 600/143/0 baseline, +1 PASS: the gate counts top-level `^--- PASS` only, and my one new top-level test adds that 1 (its 114 subtests are indented). SKIP and FAIL are unchanged. My first gate run failed only on `gofmt -l .` (my new file). I fixed it with `gofmt -w` before committing, and the run above is the rerun.
- Verify 5: `git diff --stat origin/main` (before this report): `internal/api/json_decode_characterization_test.go | 465 +++`, 1 file. After this commit the report file is added as well.
- `make test-db`: not run. The task needs no database and touches no persistence.

## Known gaps / TODOs
- Heartbeat duplicate-key "which value wins" cannot be observed through storage (the in-memory repository ignores `available_slots`). The decode-level last-wins behaviour is shown on the other 6 paths and on heartbeat in the candidate program.
- I did not check Postgres-backed storage of the U+FFFD strings. The in-memory repository was the only backend used.

## Open questions for the orchestrator / owner
1. **Case-variant duplicates**: OD-27 says "reject duplicate keys". Should `{"version":"a","VERSION":"b"}` be rejected? Under v1 case-insensitive matching it sets the same field twice (a smuggling vector similar to SEC-039). C keeps today's last-wins; B rejects it. If the owner wants it rejected, B1 becomes the recommendation and the 7 `duplicate_key_case_variant` rows flip as well.
2. **oversized_trailing_whitespace**: every candidate rejects a valid body followed by enough whitespace to cross 1 MiB. That arguably matches the documented 1 MiB limit better than today, but it is a change OD-27 did not name. Should it be accepted as part of C3?

## Security review
- Assumptions challenged (executed): that v2 needs an experiment flag (it doesn't); that `DefaultOptionsV1` keeps case-insensitive matching while duplicates are rejected (it does, but duplicate detection then becomes case-insensitive too); that a trailing-data check is free under `MaxBytesReader` (it isn't: oversized_trailing_whitespace).
- Attacks tried (all in `TestAPI_JSONDecodeCharacterization`): trailing value or garbage smuggling, exact and case-variant duplicate keys, invalid UTF-8, 1 MiB+ bodies and trailers, nesting at 10000/10001, null and wrong-type fields, inner `node_id` duplicate and invalid UTF-8.
- Findings: none new. SEC-038/039 are reconfirmed on all 7 paths (executed). Note (inferred, Informational): `available_slots: null` and a missing `available_slots` are both accepted as 0 on heartbeat, which is existing behaviour.
- Not tested: Postgres backend, the `mc` CLI and worker clients against a stricter server (first-party clients send single, duplicate-free objects; confirmed by code reading only of `json.Marshal` use, not executed).
