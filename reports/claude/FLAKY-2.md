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
