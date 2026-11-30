Task: GO-127-AUDIT (independent audit of the Go 1.27.4 move)
Branch: agent/gemini/GO-127-audit
Work tip (last commit before this report): 9798ffd (work up to 1e38691)
Date: 2026-11-30

# GO-127 Independent Audit

Audit target: `origin/agent/claude/GO-127` at `9798ffd` (base `origin/main` `c8cb10e`).
Auditor: Gemini. Builder: Claude Code.

## Verdict: merge as is

All quality gates (`make gate`, `make test-db`, `make test-security`), `govulncheck ./...`, `go mod verify`, the map-order probe, the `mc` U+2028/U+2029 probe, and all four mutants passed/caught as expected. No blocker or major findings. One minor stale-comment finding (`internal/worker/client.go:51-53`) is recorded below for the follow-up doc-sync task.

## Findings

| ID | Severity | Location | What is wrong | Impact | Evidence | Smallest fix |
|---|---|---|---|---|---|---|
| AUD-1 | Minor (stale comment) | `internal/worker/client.go:51-53` | Comment says "U+2028 and U+2029 are still escaped by encoding/json in plain string fields only (such as error messages), where each expands 2x". Under GO-127, `writeJSON` disables `EscapeForJS` for all fields, so plain string fields also send U+2028/U+2029 raw. | None on runtime behaviour (`MaxPollResponseBytes` remains a safe upper bound); comment is inaccurate after GO-127. | read (`internal/worker/client.go:48-57`, `internal/api/handlers.go:97`) | Update the comment in `internal/worker/client.go:51-53` in the follow-up cleanup task. |

## Verification details

### 0. Scope
- `git diff --stat origin/main...HEAD` (executed): touches 12 files (`CHANGELOG.md`, `README.md`, `docs/adr/0009-postgres-persistence-and-driver.md`, `docs/agents/TASKS.md`, `docs/release/RELEASE_CHECKLIST.md`, `docs/security/findings.md`, `go.mod`, `go.sum`, `internal/api/escape_test.go`, `internal/api/handlers.go`, `reports/claude/GO-127.md`, `tests/abuse/transport_test.go`), matching the task scope.

### 1. Map key order
- **Source check (read):** In go1.27.4 (`$(go env GOROOT)/src/encoding/json/`):
  - `v2_options.go:216,233-234`: `DefaultOptionsV1()` returns `&jsonopts.DefaultOptionsV1` and documents `jsonv2.Deterministic` as enabled.
  - `internal/jsonopts/options.go:61-66`: `DefaultOptionsV1` sets `Values: uint64(jsonflags.DefaultV1Flags)`.
  - `internal/jsonflags/flags.go:57`: `DefaultV1Flags` includes `Deterministic`.
- **Probe (executed in throwaway worktree `~/mc-mut-gemini-go127`, deleted afterwards):** `TestAudit_WriteJSON_MapKeyOrderDeterministic` encoded a 10-key `map[string]any` (with a nested map) through `writeJSON` 1,000 times (`go test -v -race -count=1 ./internal/api -run TestAudit_WriteJSON_MapKeyOrderDeterministic`). All 1,000 iterations were byte-identical and sorted (`{"alpha":"a","bravo":2.5,"charlie":{"inner_a":2,"inner_z":1},"delta":"d","echo":"e","mike":true,"victor":false,"x_ray":[3,2,1],"yankee":null,"zulu":1}`).

### 2. Root causes
- **U+2028/U+2029 in `json.RawMessage` under v1-on-v2 (read):**
  - `src/encoding/json/v2_stream.go:181-185`: `Encoder.SetEscapeHTML(on)` toggles only `jsontext.EscapeForHTML(on)`.
  - `src/encoding/json/v2_options.go:222-224`: `DefaultOptionsV1` enables both `jsontext.EscapeForHTML` and `jsontext.EscapeForJS`.
  - `src/encoding/json/jsontext/options.go:102-106`: `PreserveRawStrings` documents that raw values still respect `EscapeForHTML` and `EscapeForJS`.
  - `src/encoding/json/v2_stream.go:190`: `RawMessage = jsontext.Value`. Thus U+2028/U+2029 are escaped even with `SetEscapeHTML(false)`.
- **ServeMux 307 redirect (read):** `src/net/http/server.go:2747,2763,2772` returns `StatusTemporaryRedirect` (307) for trailing-slash and `cleanPath` redirects (Go 1.26+).
- **500 header values limit (read):** `src/net/http/server.go:940,949-954,1050` enforces `DefaultMaxHeaderValueCount = 500` via `readRequestLimit(c.bufr, int64(c.server.maxHeaderValueCount()))`.
- **Abuse tests (executed):** `make test-security` passed 84/0/0; 307 and 431 still reject/redirect the abusive inputs without accepting anything new.

### 3. `json.RawMessage` API response paths (read)
All stored `json.RawMessage` response paths go through `writeJSON` (`internal/api/handlers.go:93-102`):
- `POST /v1/jobs` (`HandleSubmitJob`, `internal/api/handlers.go:238`) returning `domain.Job` (`Payload json.RawMessage` at `internal/domain/job.go:19`).
- `GET /v1/jobs/{id}` (`HandleGetJob`, `internal/api/handlers.go:255`) returning `domain.Job`.
- `POST /v1/workers/{id}/poll` (`HandlePollWork`, `internal/api/handlers.go:443`) returning `coordinator.WorkAssignment` (`Payload json.RawMessage` at `internal/coordinator/service.go:49`).
(`SubmitJobRequest.Payload` at `internal/api/handlers.go:196` and `registerWorkerRequest.RawNodeID` at `internal/api/handlers.go:339` are request-only.)

### 4. `mc` text and JSON output with U+2028/U+2029
- **Code check (read):** `cmd/mc/sanitize.go:60-69` escapes non-printable runes (`unicode.IsPrint(r) == false`, which includes U+2028/U+2029) as `\u2028` / `\u2029` (also covered by `cmd/mc/sanitize_test.go:97-99`).
- **Probe (executed in throwaway worktree `~/mc-mut-gemini-go127`, deleted afterwards):** `TestAudit_MC_U2028_TextAndJSON` fetched a `writeJSON`-encoded job whose `result.output` was `"before\u2028middle\u2029after"`:
  - `mc` text output (`handleGet`): `Output:     before\u2028middle\u2029after` (no raw U+2028/U+2029).
  - `mc` `sanitizeJSON`: valid JSON, unmarshals cleanly.

### 5. Gates with go1.27.4 (executed)
| Gate | Result | Counts (PASS / SKIP / FAIL / RACE) |
|---|---|---|
| `make gate` (DB URL unset, `-race`) | exit 0 | 583 / 136 / 0 / 0 |
| `make test-db` (`minicloud_gemini_test`) | exit 0 | 212 / 0 / 0 / 0 |
| `make test-security` (`minicloud_gemini_test`) | exit 0 | 84 / 0 / 0 / 0 |

(`make test-outage` was not run, per instructions; builder reported 3/0/0.)

### 6. Toolchain mismatch with go1.22.2 (executed)
Running `make gate` with `/opt/go1.22.2/bin` in `PATH` exited with code 2:
```
GO VERSION MISMATCH: go.mod wants go1.27.4, but /opt/go1.22.2/bin/go reports go1.22.2
see docs/adr/0009-postgres-persistence-and-driver.md (Toolchain guardrail)
make: *** [Makefile:30: go-version] Error 1
```

### 7. Mutants (executed in throwaway worktree `~/mc-mut-gemini-go127`, deleted afterwards)
| Mutant | Result | Failing tests |
|---|---|---|
| (a) `json.NewEncoder` + `SetEscapeHTML(false)` | Caught | `TestAPI_PollPayloadIsNotHTMLEscaped` (`U+2028`, `U+2029`, `mixed`), `TestAPI_ListNodes_SummaryOmitsSensitiveFields` |
| (b) Remove `jsontext.EscapeForJS(false)` | Caught | `TestAPI_PollPayloadIsNotHTMLEscaped` (`U+2028`, `U+2029`, `mixed`) |
| (c) Remove `jsontext.EscapeForHTML(false)` | Caught | `TestAPI_PollPayloadIsNotHTMLEscaped` (`less-than`, `greater-than`, `ampersand`, `mixed`), `TestAPI_PollPayloadMaxSizeBoundary`, `TestAPI_ResponseWireChangeIsJSONEquivalent`, `TestAPI_ErrorBodyIsNotHTMLEscaped` |
| (d) Drop `json.DefaultOptionsV1()` | Caught | `TestAPI_RegisterNode_Validation`, `TestAPI_RegisterWorker_NodeIDIgnoredWhenNotLocalOnly` |

Restore check after mutants: `go test -race -count=1 ./internal/api/` passed (`ok github.com/BlaZe08-Dev/MiniCloud/internal/api 4.508s`).

### 8. `govulncheck ./...` (executed with go1.27.4)
```
No vulnerabilities found.
```

### 9. Dependencies (executed & read)
- `go.mod`: `go 1.27.4`, `github.com/jackc/pgx/v5 v5.13.0`, `pgpassfile v1.0.0`, `pgservicefile v0.0.0-20240606120523-5a60cdf6a761`, `puddle/v2 v2.2.4`, `golang.org/x/sync v0.25.0`, `golang.org/x/text v0.44.0`. Matches `reports/claude/GO-127.md`.
- `go mod verify`: `all modules verified`.
- `go mod why -m golang.org/x/crypto`: `(main module does not need module golang.org/x/crypto)`.
- `grep -rn "golang.org/x/crypto" go.mod go.sum internal/ cmd/ tests/`: no references.

### 10. ADR-0009 amendment (read)
`docs/adr/0009-postgres-persistence-and-driver.md:91-98` adds `## Amendment 2026-11-30: Go 1.27.4 (GO-127) [Proposed]` with `Status: Proposed`, leaving lines 1-90 untouched.

### 11. Stale text for the next task (do not fix here)
- `docs/post-v1/CURRENT_BASELINE.md:14`: `Go version declared in go.mod: 1.22.2`
- `docs/agents/TASKS.md:398`: `- [Proposed] Move to Go 1.27: ...` under "Not started, not approved"
- `docs/agents/TASKS.md`: `Reserved shared touch points` row for `go.mod` / `go.sum`
- `internal/worker/client.go:51-53`: comment stating U+2028/U+2029 are still escaped in plain string fields
- `scripts/check-go-version.sh:6`: comment example referencing `go 1.22` / `go1.22.2` (harmless example, optional)
