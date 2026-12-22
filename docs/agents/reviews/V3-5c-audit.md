# Review V3-5c
Commit reviewed: `c4598f7` (`origin/agent/claude/V3-5c`, merged with `origin/main` at `4ec5f13`)
Verdict: APPROVE (1 minor finding: `F-V3-5c-audit-1`; 0 blocker, 0 major)

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| New packages `-race` pass (`internal/metrics`, `internal/api`, `internal/coordinator`, `cmd/coordinator`, `tests/architecture`) | `go test -race -count=1 ./internal/metrics/... ./internal/api/... ./internal/coordinator/... ./cmd/coordinator/... ./tests/architecture/...` | `ok` on all 5 packages (`internal/metrics` 1.016s, `internal/api` 20.258s, `internal/coordinator` 7.711s, `cmd/coordinator` 3.112s, `tests/architecture` 1.071s) | Yes |
| `make test-db` passes | `flock ~/.minicloud-heavy.lock make test-db` (on `minicloud_gemini_test`) | `DB_RC=0`, `PASS 419 SKIP 0 FAIL 0` | Yes |
| `make test-security` passes | `flock ~/.minicloud-heavy.lock make test-security` | `SEC_RC=0`, `PASS 91 SKIP 0 FAIL 0` | Yes |

## Spec Checklist (ADR-0028 Section 5, Section 18.4, F-6, spec 223)

1. **Series (Section 5.2 table vs real `/metrics`, `auth=off` and `auth=on`):**
   - Verified by `TestAudit_V35c_SeriesAndTypes` (non-DB series in both `off` and `on`) and `TestRegisterDBMetrics` (the 5 `minicloud_db_pool_*` and `minicloud_db_query_duration_seconds` series).
   - Every series name, type (`gauge`, `counter`, `histogram`), and label name matches ADR-0028 Section 5.2.
2. **Access (`metrics:read`):**
   - Verified by `TestMetricsRead_OnlyTheMetricsRoute`, `TestMetrics_AuthOnNeedsMetricsRead`, and `TestMetrics_NodeCertificateForbidden`.
   - `metrics:read` reaches only `GET /metrics`; no token -> 401; wrong scope or node certificate -> 403; `admin` -> 200.
3. **No leaks, bounded labels:**
   - Verified by `TestAudit_V35c_OddInputsNoLeaksOrGrowth`: odd HTTP methods (`DELETE`, `PUT`, `PATCH`, `OPTIONS`, `PROPFIND`), encoded/traversal paths (`/%2e%2e/etc/passwd`, `/v1/jobs/job%2Fid_SENTINEL_A`), 10 KiB task types, quote/newline task types, and bad tokens produce 0 leaks and 0 series growth.
   - Caller-bounded labels: `code` is bounded by `codeLabel` to `100`–`599` or `other`; `op` is hardcoded repository method names checked against `reflect.TypeOf(repo).MethodByName` in `TestPostgres_QueryObserverAndJobStateCounts`; `task_type` is counted in `SubmitJobAs` only after `isValidTaskName` and `executorReg.Get` accept it.
4. **No blocking, no races:**
   - `-race` passes on all packages.
   - Hung DB: `TestAudit_V35c_RefreshTimeoutIsReal` confirms the 2 s `metricsRefreshTimeout` is real (~2.00 s) while concurrent scrapes and API requests finish immediately from memory (`TestMetrics_ScrapeNeverBlocksTheAPI`).
   - Failing DB: `lastRefresh` is updated before the reads, preventing scrape storms from retrying a failing DB; gauges retain their last values (stale up to 15 s or until recovery), which is acceptable for cached operational gauges when paired with `/readyz` and `minicloud_db_query_duration_seconds`.
   - Panic & early-return paths: `TestAudit_V35c_PanicAndEarlyReturnCountOnce` confirms a panicking handler (500 via `recoveryMiddleware`) and early-return paths (401 in `authMiddleware`, 429 in `HandleSubmitJob`) are each counted once.
5. **Hot-path cost (measured on `AMD Ryzen 7 7445HS`, Go 1.27.4, `flock ~/.minicloud-heavy.lock go test -bench='^Benchmark(SubmitJob|Heartbeat|MetricsScrape)$' -benchmem -run='^$' ./internal/api/...`):**
   - `BenchmarkSubmitJob/no_metrics-12`: `184351 ns/op`, `12792 B/op`, `127 allocs/op`
   - `BenchmarkSubmitJob/with_metrics-12`: `169877 ns/op`, `12604 B/op`, `130 allocs/op` (+3 allocs/op; overall latency dominated by HTTP + in-memory store growth)
   - `BenchmarkHeartbeat/no_metrics-12`: `63598 ns/op`, `9922 B/op`, `111 allocs/op`
   - `BenchmarkHeartbeat/with_metrics-12`: `65968 ns/op`, `10066 B/op`, `115 allocs/op` (+2.37 µs/op, +144 B/op, +4 allocs/op)
   - `BenchmarkMetricsScrape-12`: `265582 ns/op` (~0.27 ms), `143897 B/op`, `1150 allocs/op`
6. **`SELECT state, count(*) FROM jobs GROUP BY state` every 15 s:**
   - `EXPLAIN (ANALYZE, BUFFERS)` on 100,000 jobs in `minicloud_gemini_test`:
     `HashAggregate (cost=2929.00..2929.06 rows=6 width=16) (actual time=19.648..19.650 rows=6 loops=1)` -> `Seq Scan on jobs (cost=0.00..2429.00 rows=100000 width=8) (actual time=0.007..8.039 rows=100000 loops=1)`, `Buffers: shared hit=1429`, `Planning Time: 1.205 ms`, `Execution Time: 19.689 ms`.
   - Acceptable at 100k rows (~20 ms every 15 s), though it is a full sequential scan and will scale linearly with table size/dead tuples or cold disk reads.
7. **Behaviour unchanged elsewhere:**
   - Confirmed by code reading of `internal/api/enroll.go`, `internal/api/auth.go`, `internal/api/audit.go`, `internal/api/handlers.go`, and `internal/coordinator/sweeper.go`: no response body, status code, or log text changed.
8. **Two builder choices:**
   - Two per-address series exist now at 0: accepted; `docs/protocol.md` Section 3.7 documents `always 0 until V3-5k`.
   - `CANCELLED` attempts not counted in `minicloud_attempts_finished_total`: see `F-V3-5c-audit-1` below.

## Findings

- **F-V3-5c-audit-1** | **minor** | `internal/coordinator/metrics.go:55`, `docs/protocol.md:250` | **confirmed by code reading**
  - Evidence: `minicloud_attempts_finished_total` HELP text says `"Attempts that reached an end state through a result, a decline or the lease sweeper."` and `docs/protocol.md` Section 3.7 lists `minicloud_attempts_finished_total{outcome}` without noting that `CANCELLED` attempts closed by `CancelJob` are not counted (and cancelled jobs are visible in `minicloud_jobs`).
  - Suggested fix: update the HELP string in `internal/coordinator/metrics.go` and the `minicloud_attempts_finished_total` note in `docs/protocol.md` Section 3.7 to state explicitly that `CANCELLED` attempts are not counted (see `minicloud_jobs{state="CANCELLED"}` instead).

## Attacks attempted that did NOT find issues
- Odd HTTP methods (`DELETE`, `PUT`, `PATCH`, `OPTIONS`, `PROPFIND`) on `/metrics` and `/v1/jobs/{id}`
- URL-encoded traversal paths (`/%2e%2e/etc/passwd`, `/v1/jobs/job%2Fid_SENTINEL_A`)
- 10 KiB and quote/newline `task_type` values on `POST /v1/jobs`
- Malformed `Authorization` header with sentinel token
- Hung DB during concurrent scrape storm (`TestAudit_V35c_RefreshTimeoutIsReal`)
- Panicking handler recovered by `recoveryMiddleware` (`TestAudit_V35c_PanicAndEarlyReturnCountOnce`)

## Audit Mutation Proofs (in throwaway worktree `~/mc-mut-gemini/v35c-audit`, restored & removed)
- **A1** (`metricsMiddleware` placed inside `recoveryMiddleware` in `internal/api/server.go`): `TestAudit_V35c_PanicAndEarlyReturnCountOnce` failed (`no sample minicloud_http_requests_total{route="GET /readyz",code="500"}`).
- **A2** (`metricsRefreshTimeout` removed in `internal/coordinator/metrics.go`): `TestAudit_V35c_RefreshTimeoutIsReal` hung past `-timeout 4s` and failed.
- **A3** (`GET /v1/workers` also admits `metrics:read` in `internal/api/server.go`): `TestMetricsRead_OnlyTheMetricsRoute` and `TestMetrics_AuthOnNeedsMetricsRead` failed.
- **A4** (`s.metrics.submissions.Inc(taskType)` moved before `isValidTaskName` in `internal/coordinator/service.go`): `TestAudit_V35c_OddInputsNoLeaksOrGrowth` failed (`leak found in /metrics` for 10 KiB and `bad\nquote` task types).

## Tests added
- Branch `agent/gemini/V3-5c-audit`: `internal/api/metrics_audit_test.go` (`TestAudit_V35c_SeriesAndTypes`, `TestAudit_V35c_OddInputsNoLeaksOrGrowth`, `TestAudit_V35c_RefreshTimeoutIsReal`, `TestAudit_V35c_PanicAndEarlyReturnCountOnce`, `BenchmarkSubmitJob`, `BenchmarkHeartbeat`, `BenchmarkMetricsScrape`). All pass under `-race`.
