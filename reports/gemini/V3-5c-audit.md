Task: V3-5c-audit
Branch: agent/gemini/V3-5c-audit
Work tip (last commit before this report): 94aa525
Date: 2026-12-22

# Review V3-5c
Commit reviewed: `c4598f7` (`origin/agent/claude/V3-5c`, merged with `origin/main` at `4ec5f13`)
Verdict: **APPROVE** (1 minor finding: `F-V3-5c-audit-1`; 0 blocker, 0 major)

## Handoff claims re-run
- `-race` on new/modified packages (`internal/metrics`, `internal/api`, `internal/coordinator`, `cmd/coordinator`, `tests/architecture`): all 5 passed.
- `flock ~/.minicloud-heavy.lock make test-db` (on `minicloud_gemini_test`): `DB_RC=0`, `PASS 419 SKIP 0 FAIL 0`.
- `flock ~/.minicloud-heavy.lock make test-security`: `SEC_RC=0`, `PASS 91 SKIP 0 FAIL 0`.
- `make gate`: `GATE_RC=0`, `PASS 1126 SKIP 264 FAIL 0`, `DB COVERAGE OK: 830 database skips, each in exactly one target`.

## Key audit checks
1. **Series (ADR-0028 Section 5.2):** Every series name, type, and label name matches real `/metrics` output in both `auth=off` and `auth=on` (`TestAudit_V35c_SeriesAndTypes`, `TestRegisterDBMetrics`).
2. **Access:** `metrics:read` reaches only `GET /metrics`; no token -> 401; wrong scope or node certificate -> 403; `admin` -> 200.
3. **No leaks, bounded labels:** `TestAudit_V35c_OddInputsNoLeaksOrGrowth` verified odd HTTP methods, URL-encoded traversal paths, 10 KiB / quote-newline task types, and bad tokens produce 0 leaks and 0 series growth. Caller-bounded labels (`code`, `op`, `task_type`) are properly bounded.
4. **No blocking, no races:** `TestAudit_V35c_RefreshTimeoutIsReal` verified the 2 s DB refresh timeout (~2.00 s) while concurrent scrapes/API calls stay fast; `TestAudit_V35c_PanicAndEarlyReturnCountOnce` verified panicking (500) and early-return (401, 429) paths count once.
5. **Hot-path cost (`AMD Ryzen 7 7445HS`, Go 1.27.4):**
   - `BenchmarkSubmitJob/no_metrics-12`: `184351 ns/op`, `12792 B/op`, `127 allocs/op`
   - `BenchmarkSubmitJob/with_metrics-12`: `169877 ns/op`, `12604 B/op`, `130 allocs/op` (+3 allocs/op)
   - `BenchmarkHeartbeat/no_metrics-12`: `63598 ns/op`, `9922 B/op`, `111 allocs/op`
   - `BenchmarkHeartbeat/with_metrics-12`: `65968 ns/op`, `10066 B/op`, `115 allocs/op` (+2.37 µs/op, +144 B/op, +4 allocs/op)
   - `BenchmarkMetricsScrape-12`: `265582 ns/op` (~0.27 ms), `143897 B/op`, `1150 allocs/op`
6. **`EXPLAIN (ANALYZE, BUFFERS)` on 100,000 jobs (`SELECT state, count(*) FROM jobs GROUP BY state`):**
   - `HashAggregate -> Seq Scan on jobs` (`shared hit=1429`), `Planning Time: 1.205 ms`, `Execution Time: 19.689 ms`. Acceptable at 100k rows (~20 ms every 15 s), though a full sequential scan scales linearly with table size.
7. **Behaviour unchanged elsewhere:** Confirmed by code reading of `enroll.go`, `auth.go`, `audit.go`, `handlers.go`, and `sweeper.go`.
8. **Findings:**
   - **F-V3-5c-audit-1** (minor, confirmed by code reading): `internal/coordinator/metrics.go:55` HELP text for `minicloud_attempts_finished_total` and `docs/protocol.md` Section 3.7 do not state that `CANCELLED` attempts closed by `CancelJob` are not counted (and cancelled jobs are visible in `minicloud_jobs`).

## Audit mutation proofs (in `~/mc-mut-gemini/v35c-audit`, restored & removed)
- **A1** (`metricsMiddleware` inside `recoveryMiddleware`): `TestAudit_V35c_PanicAndEarlyReturnCountOnce` failed.
- **A2** (2 s timeout removed in `refreshMetrics`): `TestAudit_V35c_RefreshTimeoutIsReal` hung past `-timeout 4s` and failed.
- **A3** (`GET /v1/workers` admits `metrics:read`): `TestMetricsRead_OnlyTheMetricsRoute` and `TestMetrics_AuthOnNeedsMetricsRead` failed.
- **A4** (`task_type` counted before `isValidTaskName` in `SubmitJobAs`): `TestAudit_V35c_OddInputsNoLeaksOrGrowth` failed.

## Tests added
- `internal/api/metrics_audit_test.go` (committed on `agent/gemini/V3-5c-audit` at `94aa525`).
- Review written to `docs/agents/reviews/V3-5c-audit.md` and entry added to `docs/agents/TASKS.md`.
