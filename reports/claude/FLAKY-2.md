# FLAKY-2 final report (Claude Code)

Base: origin/main `e496ad7`. Branch `agent/claude/FLAKY-2`. Test-only change.

## Decided (executed)
- **Before fix** (`-race -count=200 -run '^TestLogSafe_'`): coordinator 1 failure
  (`TestLogSafe_LeaseSweeperTickFailed_LogsClassOnly`: `logs contain "6543"` inside `"time":"...047696543+05:30"`);
  api 0; logsafe 0. Note: logsafe tests are named `TestLogsafe_`, so `^TestLogSafe_` matches none there ("no tests to run");
  I re-ran with `^TestLogsafe_` count=200: ok.
- **Cause:** `NewJSONHandler(buf, nil)` puts a nanosecond `"time"` in every line, and the scan covers the whole line.
- **Fix:** `ReplaceAttr: dropTime` (drops top-level `slog.TimeKey` only) in each capture; the scan is unchanged.

| Capture | Status |
|---|---|
| `internal/coordinator/logsafe_sites_test.go:64` | fixed |
| `internal/api/logsafe_sites_test.go:53` | fixed (scan includes `"6543"`) |
| `internal/logsafe/logsafe_test.go:161` (`logLine`) | fixed (scan includes `"6543"`) |
| `internal/coordinator/service_test.go:236` | not exposed: scans only for the random lease token, not a fixed short string (not an owned file) |
| `internal/worker/node_test.go:99` | not examined: not an owned file and not in step 1's packages |

## Verification (executed)
- After fix, `-race -count=500`: coordinator `^TestLogSafe_` ok; api `^TestLogSafe_` ok; logsafe `^TestLogsafe_` ok (0 failures).
- Positive controls (throwaway `"leak", err.Error()` added to the log call, reverted after): coordinator
  `SECURITY LEAK: logs contain "leakuser"`; api `SECURITY LEAK: logs contain "jobs_secret"`; logsafe
  `log line leaks "leakuser"` (logsafe_test.go:295).
- `make gate`: `PASS 599 SKIP 142 FAIL 0`.
- `git diff --stat origin/main`: only the three owned test files (plus this report in its own commit).

## Found, NOT fixed (needs your decision; Proposed)
`go test -race -count=20 ./internal/coordinator ./internal/api ./internal/logsafe` failed once in api:
`TestAPI_ListNodes_SummaryOmitsSensitiveFields` (`internal/api/nodes_test.go:430`): `job events contain "851"`, matched
inside the random job ID `job_400_d851caa47217`. Same class of flake (short digit string vs random hex). It is not an
owned file, so I stopped. In that run coordinator and logsafe were ok. Suggested fix: a follow-up task using a secret
that cannot occur in random hex IDs, or a boundary-aware match.

## Fix round 1

**Decided**
- `internal/api/nodes_test.go`: `containsSecret` helper; all-digit entries (`17179869184`, `9126805504`, `851`) match only as a whole number (`\b..\b`), non-numeric entries keep `strings.Contains`. Applied to summary, `/v1/workers` and job-event scans. Fixture value 851 unchanged.
- `internal/worker/node_test.go`: `ntLogs` now uses `dropTime` (Level Debug kept) and the forbidden scan uses the same `containsSecret`.
- Which worker change is needed: `dropTime` is the needed one. Those logs carry a nanosecond time and no random IDs (fixed worker `w1`, fake clock), so the chance match is `424242`/`424243`/`7777777` inside the fractional seconds; a trailing-zero-trimmed fraction can still end on those digits, so `\b` alone does not fully exclude it. The whole-number match is belt-and-braces. I did not show the worker test failing before the change (not reproduced).

**Proposed**
- Any new "must not contain" list with a short numeric needle should go through a whole-number match and a time-free handler.

**Sweep** (negative checks, needle all digits <= 6 or 1-4 hex-like chars)
| Location | Verdict |
|---|---|
| internal/api/nodes_test.go (sensitive list, `851`) | exposed, fixed |
| internal/worker/node_test.go:948 (`424242`, `424243`, `7777777`) | exposed, fixed |
| internal/coordinator/logsafe_sites_test.go:26 (`6543`) | fixed in round 0 |
| tests/integration/postgres_wiring_test.go:450 (`5433`) | not exposed: body is a fixed 503 error envelope, no timestamp or random ID |
| tests/abuse/abuse_test.go `leakNeedles` | not exposed: non-hex words/paths; extra secrets are tokens/passwords or `cpu-a`/`cpu-b` |
| internal/api/api_test.go:628 (`408`) | not a negative secret check (positive pass condition on a raw HTTP head, no IDs) |
| internal/storage/postgres/migrator_test.go (`23505`, `23514`, `22001`) | not exposed: positive `||` checks on SQLSTATE in error text |

**Verify**
1. Before: `-race -count=500` on `TestAPI_ListNodes_SummaryOmitsSensitiveFields`: 2 failures. After `-count=2000`: `ok  github.com/BlaZe08-Dev/MiniCloud/internal/api  11.138s`.
2. Positive control: appended `{"cpu_load_1m_milli":851,"x":1}` to the marshalled job events: `--- FAIL ... job events contain "851"`. Reverted.
3. `go test -race -count=200 -run TestWorker_Node ./internal/worker`: `ok  ... 39.821s`.
4. Run twice, `-race -count=20 ./internal/coordinator ./internal/api ./internal/logsafe ./internal/worker`: both runs all `ok` (coordinator 48.490s/51.281s, api 71.035s/71.664s, logsafe 7.957s/7.954s, worker 247.415s/247.777s).
5. `make gate`: `PASS 599 SKIP 142 FAIL 0`.
6. `git diff --stat origin/main`: api/logsafe_sites_test.go, api/nodes_test.go, coordinator/logsafe_sites_test.go, logsafe/logsafe_test.go, worker/node_test.go, reports/claude/FLAKY-2.md (all owned).
