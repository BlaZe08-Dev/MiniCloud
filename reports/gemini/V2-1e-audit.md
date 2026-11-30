Task: V2-1e-AUDIT (independent audit of V2-1e node abuse tests)
Branch: agent/gemini/V2-1e-audit
Work tip (last commit before this report): c339b15
Date: 2026-11-30

# V2-1e Independent Audit Report

**Verdict: merge as is**

Audited target: `origin/agent/claude/V2-1e` at `c339b15` (base `origin/main` at `6109c02`). Go: `go1.22.2` (`make go-version` ok, executed). Preflight: `minicloud_gemini_test`, `preflight OK` (executed).

## Findings

No findings.

| ID | Severity | file:line | What is wrong | Impact | Evidence | Smallest fix |
|---|---|---|---|---|---|---|
| — | — | — | None | — | — | — |

## Scope, Spec Match, and TASKS.md

- **Scope** (executed): `git diff --stat origin/main...HEAD` lists only `docs/agents/TASKS.md`, `reports/claude/V2-1e.md`, `tests/abuse/nodes_test.go`, and `tests/security-tests.list`. No production `.go` file and no `tests/internal/sectest` change.
- **Spec match** (read): The four tests in `tests/abuse/nodes_test.go` match ADR-0022 Section 14.3 and Section 13 (T1, T3, T4, T11). `TestAbuse_Node_ForgedSequence` (T11, line 143) and `TestAbuse_Node_ImpersonationByKnownID` (T1, SEC-070, line 192) both state in their doc comments that they pin documented limits until V3-2 and must not be "fixed" by weakening assertions.
- **NUL byte path** (read): In the shipped code, `HandleRegisterNode` (`internal/api/nodes.go:27-38`) calls `h.coord.RegisterNode`, which calls `reg.Validate()` (`internal/coordinator/nodes.go:44`) before any repository call. `NodeRegistration.Validate()` (`internal/domain/node.go:316-330`) checks `ValidateDisplayName` (`unicode.IsControl`, which rejects `\x00`), `ValidateAgentVersion` (`strings.IndexByte(s, 0)`), and `NodeHardware.Validate()` (`validateOSArch` and `validateModel`, which require printable ASCII). A NUL byte is therefore rejected with 400 `INVALID_REQUEST` and cannot reach PostgreSQL while validation stands.
- **TASKS.md diff** (executed): `git diff origin/main...HEAD -- docs/agents/TASKS.md` matches `git log --merges origin/main` (`bd3dee0` DEV-GOPIN-1, `6109c02` DOC-SYNC-3) and adds only the V2-1, V2-1e, DEV-GOPIN-1, and DOC-SYNC-3 rows plus the V2-1e entry.

## Quality Gates and Repeat Run (executed)

| Check | Result | Builder |
|---|---|---|
| `make gate` | `PASS 578 SKIP 136 FAIL 0` (`.gate.log`) | `578/136/0` |
| `make test-security` | `PASS 84 SKIP 0 FAIL 0`, `FALSE-GREEN=0` | `84/0/0`, 0 |
| `make test-db` | `PASS 212 SKIP 0 FAIL 0` | `212/0/0` |
| `go test -race -count=20 -v -run '^TestAbuse_Node_' ./tests/abuse/` (`minicloud_gemini_test`) | `EXIT=0 PASS=80 SUBPASS=160 FAIL=0 RACE=0` (`146.441s`) | `80/160/0`, 0 races (`144.978s`) |

## Mutants (executed)

Executed in throwaway worktree `~/mc-mut-gemini-v21e` at `c339b15` (removed afterwards).

| # | Mutation | Test run | Result with mutant | After restore |
|---|---|---|---|---|
| M1 | `internal/storage/inmemory_nodes.go:160` & `internal/storage/postgres/nodes.go:191`: reject new session when one exists | `TestAbuse_Node_ForgedSequence` | FAIL memory + postgres (`nodes_test.go:174: got 409 TELEMETRY_OUT_OF_ORDER`) | PASS |
| M2 | `internal/coordinator/nodes.go`: known ID returns `NodeRateLimitedError` | `TestAbuse_Node_ImpersonationByKnownID` | FAIL memory + postgres (`nodes_test.go:214: got 429 RATE_LIMITED`) | PASS |
| M3 | `internal/domain/node.go:202`: disable `unicode.IsControl` check in `ValidateDisplayName` | `TestAbuse_Node_HostileStrings` | FAIL memory (`ansi_clear: got 200`) + postgres (`nul: got 500 INTERNAL_ERROR`, `sqlstate_22021`) | PASS |
| M4 | `internal/domain/node.go:250`: disable printable-ASCII loop in `validateModel` | `TestAbuse_Node_HostileStrings` | FAIL memory (`escape_only: got 200`) + postgres (`nul: got 500 INTERNAL_ERROR`, `sqlstate_22021`) | PASS |
| M5 | `internal/storage/inmemory_nodes.go:133` & `internal/storage/postgres/nodes.go:139`: prune keeps 11 | `TestAbuse_Node_HardwareChurnBounded` | FAIL postgres (`nodes_test.go:319: node_hardware rows = 11, want 10`); memory subtest passes (documented gap) | PASS |
| M6 | `internal/domain/node.go:413`: `HardwareUpdateLimit` returns `0, false` | `TestAbuse_Node_HardwareChurnBounded` | FAIL memory + postgres (`nodes_test.go:298: alternation #0 inside interval: got 200, want 429`) | PASS |
| A1 | `internal/api/server.go:99`: disable `s.localOnly` gate on node routes | `TestAbuse_Node_*` | FAIL all 4 tests on memory + postgres (`got 404 404 page not found`) | PASS |
| A2 | `internal/storage/inmemory_nodes.go:129` & `internal/storage/postgres/nodes.go:128`: 429 writes hardware row before returning error | `TestAbuse_Node_HardwareChurnBounded` | FAIL memory + postgres (`nodes_test.go:303: unchanged inside interval: got 429, want 200`) | PASS |
| A3 | `internal/storage/inmemory_nodes.go:161` & `internal/storage/postgres/nodes.go:197`: 409 updates `memory_available_bytes` before returning error | `TestAbuse_Node_ForgedSequence` | FAIL memory + postgres (`nodes_test.go:169: a rejected report changed the stored sample to 1005`) | PASS |

Restore check after all mutants: `go test -run '^TestAbuse_Node_' ./tests/abuse/` passed (`ok ... 6.903s`, executed).

## Timing on PostgreSQL Under CPU Load (executed)

Ran `go test -count=20 -v -run '^TestAbuse_Node_HardwareChurnBounded$' ./tests/abuse/` against `minicloud_gemini_test` while running 12 `yes > /dev/null &` processes (`nproc` = 12, killed afterwards).

- Load average: `4.31 3.55 2.92` at start -> `15.39 7.87 4.56` at end.
- Result: `RC=0 PASS=20 SUBPASS=40 FAIL=0` (`115.704s`).

## Coverage-Gap Probes (executed)

Executed via throwaway probe test in `~/mc-mut-gemini-v21e` (not committed):

1. `gpu_model` hostile inputs (`ansi`, `nul`, `nl`): rejected with `400 INVALID_REQUEST` on memory and postgres.
2. Non-ASCII printable text (`é`, `\u00e9`) in `cpu_model` and `gpu_model`: rejected with `400 INVALID_REQUEST` on memory and postgres.
3. `U+202E` (RLO) and `U+200B` (ZWSP) in `display_name`: accepted with `200 REGISTERED` on memory and postgres.
   - **Observation for owner** (not a finding; matches ADR-0022 Section 9 "valid UTF-8, no control characters, no NUL", since `unicode.IsControl` is false for `Cf` format runes): `cmd/mc/sanitize.go` (`sanitize`, lines 60–69) escapes both `U+202E` and `U+200B` via `!unicode.IsPrint(r)` (`TestSanitize` in `cmd/mc`, executed: `PASS`; note `mc` does not yet have a `nodes` subcommand, and `sanitizeJSON` leaves them untouched). Go's `slog.NewTextHandler` quotes them as `\u202e` and `\u200b` (`contains raw RLO=false, raw ZWSP=false`, executed).
