Task: V3-1c-audit
Branch: agent/gemini/V3-1c-audit
Work tip (last commit before this report): f9454d0
Date: 2026-12-14

# Review V3-1c

Commit reviewed: `34393f5` (code tip `9519a10`, branch `agent/claude/V3-1c`).
Verdict: **APPROVE**

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `cmd/`, `internal/worker/`, `Makefile`, `docs/adr/` untouched | `git diff --stat origin/main..9519a10 -- cmd/ internal/worker/ Makefile docs/adr/` | Empty output | Yes |
| OD-30 C guards pass | `go test -v ./tests/review/ -run TestGuard_OD30C` | `TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs` (14 subtests) PASS, `TestGuard_OD30C_BinariesDoNotImportContainerPackage` PASS (`ok github.com/BlaZe08-Dev/MiniCloud/tests/review 0.086s`) | Yes |
| `make test-docs` passes | `make test-docs` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.819s` (on `f9454d0`) | Yes |
| `make gate` passes | `make gate` | `PASS 928 SKIP 241 FAIL 0`, `DB COVERAGE OK: 674 database skips, each in exactly one target`, `GATE PASSED` (on `f9454d0`) | Yes |
| `go test -race -count=3 ./internal/executor/container/` passes | `go test -race -count=3 ./internal/executor/container/` | `ok github.com/BlaZe08-Dev/MiniCloud/internal/executor/container 34.956s` (on `f9454d0`) | Yes |
| Real-Docker `TestDocker_*` suite passes via T1 wrapper | `go test -c -tags docker -o /tmp/v31c-audit-docker.test ./internal/executor/container/ && sudo -n -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.v -test.run='^TestDocker_' < /tmp/v31c-audit-docker.test` | All 9 `TestDocker_*` tests PASS (output below) | Yes |

Real wrapper output (`TestDocker_*` on `9519a10`):

```
=== RUN   TestDocker_RunnerEndToEnd
=== RUN   TestDocker_RunnerEndToEnd/id
    docker_test.go:106: stdout "uid=65534(nobody) gid=65534(nobody) groups=65534(nobody)\n" stderr "" AppArmorProfile ""
=== RUN   TestDocker_RunnerEndToEnd/exit3
    docker_test.go:106: stdout "before\n" stderr "" AppArmorProfile ""
=== RUN   TestDocker_RunnerEndToEnd/missing
    docker_test.go:106: stdout "" stderr "[FATAL tini (7)] exec /nonexistent failed: No such file or directory\n" AppArmorProfile ""
--- PASS: TestDocker_RunnerEndToEnd (1.01s)
    --- PASS: TestDocker_RunnerEndToEnd/id (0.33s)
    --- PASS: TestDocker_RunnerEndToEnd/exit3 (0.34s)
    --- PASS: TestDocker_RunnerEndToEnd/missing (0.34s)
=== RUN   TestDocker_VerifyCatchesMissingFlag
    docker_test.go:151: HostConfig.Mounts present: false
--- PASS: TestDocker_VerifyCatchesMissingFlag (0.13s)
=== RUN   TestDocker_StopOnTimeout
    docker_test.go:217: Execute returned after 2.085539673s: code 1 err task execution timed out
--- PASS: TestDocker_StopOnTimeout (2.18s)
=== RUN   TestDocker_StopOnCancel
    docker_test.go:265: Execute returned 86.288652ms after the cancel: err context canceled
--- PASS: TestDocker_StopOnCancel (2.16s)
=== RUN   TestDocker_StopIgnoresSIGTERM
    docker_test.go:273: Execute returned 3.093803547s after the cancel: err context canceled
--- PASS: TestDocker_StopIgnoresSIGTERM (5.16s)
=== RUN   TestDocker_DeadlineReaper
time=2026-12-14T13:58:01.964+05:30 level=INFO msg="INFO container: deadline reaper removed containers count=2"
    docker_test.go:318: second pass: removed 2, err <nil>
--- PASS: TestDocker_DeadlineReaper (4.19s)
=== RUN   TestDocker_StartupReaper
time=2026-12-14T13:58:02.431+05:30 level=INFO msg="INFO container: startup reaper removed containers count=1"
    docker_test.go:337: startup reaper: removed 1, err <nil>
--- PASS: TestDocker_StartupReaper (0.44s)
=== RUN   TestDocker_SelfCheck
time=2026-12-14T13:58:02.846+05:30 level=INFO msg="INFO container self-check: canary AppArmor profile apparmor_profile=\"\""
--- PASS: TestDocker_SelfCheck (0.37s)
=== RUN   TestDocker_ZZEndCheck
    docker_test.go:363: docker ps -a --filter label=io.minicloud.test_run=v3-1c: "" err <nil>
    docker_test.go:363: docker ps -a --filter label=io.minicloud.managed=1: "" err <nil>
--- PASS: TestDocker_ZZEndCheck (0.03s)
PASS
```

## Check summary

1. **Stop path (ADR-0024 7.4):** Verified by code reading (`internal/executor/container/runner.go` lines 438-476, 550-567) and mutation proofs (below). Order is: (1) `startAttached` runs under `ctx`, so `ctx` end kills `docker start --attach` and waits for it under `WaitDelay = 2 s`; (2) `docker stop --time <graceSec>` under `graceSec + 5 s` (`stopSlack`); (3) `docker kill` only when `stop` failed and `inspect` does not report `State.Status == "exited"` (or `inspect` fails), with `"is not running"` treated as success; (4) `docker rm -f`; (5) one fresh `StopBudget` (`20 s` default) armed via `context.AfterFunc(ctx, func() { time.AfterFunc(t.stopBudget(), endBudget) })`. Only `t.docker` (`exec.CommandContext` + `cmd.WaitDelay = cliWaitDelay` + `cmd.Run()`) spawns `docker` processes; there are no bare `exec.Command` calls and no `go func` goroutines in `internal/executor/container/`.
2. **Real-daemon re-run & throwaway fork+SIGTERM test:** Re-ran all `TestDocker_*` tests via T1 wrapper (output above). Throwaway test `TestAuditDocker_ForksChildrenAndIgnoresTERM` ran `sh -c 'trap "" TERM; sleep 300 & sleep 300 & wait'` under `StopGrace = 3s`, cancelled at `1.5s`, returned `context.Canceled` in `4.612545949s`, removed the container, left no child processes (`assertNoChildren`), and `pgrep -u mcworker -f "docker (start|stop|kill)"` exited 1.
3. **Reapers (ADR-0024 7.6):** Verified `reapDeadline` (`StartedAt` if non-zero, else `Created`; missing/invalid/negative/non-int32 `io.minicloud.timeout_seconds` = 0; `+ 2 * lease`), `listManaged` (`--filter label=io.minicloud.managed=1`, plus `io.minicloud.test_run` when `Config.TestRun` is set, plus `io.minicloud.worker_id` for `ReapStartup`), `containerIDRE` (`^[0-9a-f]{64}$`) rejecting non-ID lines before any `rm`, and `ownedBy` re-checking inspected `Config.Labels`. Throwaway real-daemon test `TestAuditDocker_StartupReaperTestRunIsolation` proved `ReapStartup` with `TestRun = "v3-1c-audit"` and `WorkerID = "w_v3_1c_audit"` did not remove a managed container with `TestRun = "v3-1c-audit-other"` and the same `WorkerID`.
4. **`Config.TestRun`:** Confirmed code-only (no `os.Getenv` or `flag.` reads for `TestRun`), validated by `testRunRE` (`^[a-z0-9-]{1,32}$`) in `configErr()`, checked by `Execute`, `SelfCheck`, `ReapStartup`, and `ReapExpired`. Cannot inject flags or extra `--filter`/`--label` terms.
5. **Self-check order (`9519a10`):** `SelfCheck` runs `ReapStartup` (item 8) before `canary` (item 7), matching ADR-0024 8.1 item 8; verified by `TestSelfCheck_Passes`, `TestSelfCheck_Failures/startup_reaper_fails`, and `TestDocker_SelfCheck`.
6. **Guards:** `TestGuard_OD30C_*` unchanged and passing; `cmd/` untouched.
7. **Claude's report decisions & open questions:**
   - Design decisions 1-11 are sound and well-reasoned. Grace rounding up to whole seconds, 64-hex ID validation, post-inspect label re-check, and keeping unreadable times with error reporting are good defensive choices.
   - Orchestrator decisions noted: `9519a10` kept; per-run random `test_run` label deferred to V3-1d; ADR wording suggestions deferred to V3-1e.

## Findings

- **F-V3-1c-audit-1** (minor, `internal/executor/container/stop_test.go:171-187`, **executed**): `TestExecute_CancelRunsStopPath` does not bound elapsed time, so mutating `startAttached(ctx, name)` to `startAttached(context.WithoutCancel(ctx), name)` still passed `TestExecute_CancelRunsStopPath` in `10.023s` (waiting out the fake `start`'s `SleepMS: 10_000`). `TestExecute_HungDaemonEndsAtBudget` catches this mutation by timing out. Suggested fix (optional, non-blocking): assert `time.Since(start) < 5*time.Second` in `TestExecute_CancelRunsStopPath`.

## Attacks and mutation proofs attempted

1. **Stop-path step mutations in throwaway worktree `~/mc-mut-gemini`** (one at a time, restored after each):
   - `M-Step1`: `startAttached(context.WithoutCancel(ctx), name)` -> `TestExecute_CancelRunsStopPath` passed (`10.023s`, see `F-V3-1c-audit-1`), `TestExecute_HungDaemonEndsAtBudget` **FAIL** (`panic: test timed out after 10s`).
   - `M-Step2`: skip `docker stop` -> `TestStop_Steps` **FAIL** (`calls [rm], want [stop rm]`).
   - `M-Step3`: skip `docker kill` when running -> `TestStop_Steps` **FAIL** (`calls [stop inspect rm], want [stop inspect kill rm]`).
   - `M-Step4`: skip `docker rm -f` -> `TestStop_Steps` **FAIL** (`calls [stop], want [stop rm]`).
   - `M-Step5`: remove `context.AfterFunc` budget bound -> `TestExecute_HungDaemonEndsAtBudget` **FAIL** (`panic: test timed out after 12s`).
   - Restored: `ok github.com/BlaZe08-Dev/MiniCloud/internal/executor/container 2.358s`.
2. **Throwaway real-Docker tests via T1 wrapper** (`TestAuditDocker_`, not committed, file removed after run):
   ```
   === RUN   TestAuditDocker_ForksChildrenAndIgnoresTERM
       audit_throwaway_docker_test.go:42: Execute returned after 4.612545949s with err context canceled
       audit_throwaway_docker_test.go:61: pgrep exited 1 (no lingering docker start|stop|kill process)
   --- PASS: TestAuditDocker_ForksChildrenAndIgnoresTERM (4.72s)
   === RUN   TestAuditDocker_StartupReaperTestRunIsolation
       audit_throwaway_docker_test.go:82: ReapStartup with TestRun=v3-1c-audit: removed 0, err <nil>
   --- PASS: TestAuditDocker_StartupReaperTestRunIsolation (0.17s)
   PASS
   ```
3. **Final daemon end check via T1 wrapper** (`TestDocker_ZZEndCheck`):
   ```
   === RUN   TestDocker_ZZEndCheck
       docker_test.go:363: docker ps -a --filter label=io.minicloud.test_run=v3-1c: "" err <nil>
       docker_test.go:363: docker ps -a --filter label=io.minicloud.managed=1: "" err <nil>
   --- PASS: TestDocker_ZZEndCheck (0.03s)
   PASS
   ```

## Tests added

None committed (throwaway `docker`-tag tests were run and removed; `~/mc-mut-gemini` removed).
