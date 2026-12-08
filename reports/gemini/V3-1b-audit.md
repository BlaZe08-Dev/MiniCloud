Task: V3-1b-audit
Branch: agent/gemini/V3-1b-audit
Work tip (last commit before this report): 5c0dbf9
Date: 2026-12-09

# Review V3-1b

Commit reviewed: `3c72f98` (`origin/agent/claude/V3-1b`; work tip `9fac0e4`)
Verdict: APPROVE

No blocker or major findings. Every `docker create` flag, verify-after-create path, exit-mapping precedence rule, executor/worker `DeclineError`/`ExitError` path, migration `000012` constraint, and OD-30 C guard matches ADR-0024 and the recorded owner decisions. Four minor observations and one orchestrator design-gap recommendation are recorded below.

## Handoff claims re-run

| Claim | Command | Real output (summary) | Match |
|---|---|---|---|
| `make test-docs` | `make test-docs` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.763s` | yes |
| `make gate` | `make gate` | `PASS 918 SKIP 241 FAIL 0`, `DB COVERAGE OK: 674 database skips, each in exactly one target`, `GATE PASSED` | yes |
| `make test-db` | `flock ~/.minicloud-heavy.lock make test-db` | `PASS 387 SKIP 0 FAIL 0` (`postgres` 219.800s, `coordinator` 7.652s, `integration` 19.993s, `review` 1.597s; `TestMigration000012_UpgradeAddsContainerUnavailable` 0.27s, `TestPostgresDecline_ContainerUnavailable` 0.28s, `TestConformance_Decline_CooldownContainerUnavailableBlocksOnlyTheWorker` 3.39s) | yes |
| OD-30 C guards | `go test -v -run TestGuard_OD30C ./tests/review/` | `PASS` (`TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs` 14 subtests, `TestGuard_OD30C_BinariesDoNotImportContainerPackage`) | yes |
| `tests/review/` and `cmd/` untouched | `git diff 9a599ee..HEAD -- tests/review/ cmd/` | empty output, exit 0 | yes |
| No env var reads in container pkg | `grep -rnE "Getenv\|LookupEnv\|os\.Environ" internal/executor/container/` | matches only in `fakedocker_test.go` and `runner_test.go` | yes |

## Audit checks (1–9)

### 1. Flags (ADR-0024 Section 6.1 & 7.1)
- **Confirmed by code reading** (`internal/executor/container/runner.go` `createArgs`):
  - Identity & labels: `create --name mc-<attempt_id>` followed by `--label io.minicloud.managed=1`, `io.minicloud.job_id`, `io.minicloud.attempt_id`, `io.minicloud.worker_id`, `io.minicloud.timeout_seconds`.
  - Isolation flags: `--network none`, `--read-only`, `--tmpfs /work:rw,nosuid,nodev,size=<tmpfs_mb>m,mode=1777`, `--workdir /work`, `--tmpfs /tmp:rw,nosuid,nodev,size=8m`, `--cap-drop ALL`, `--security-opt no-new-privileges`, `--user 65534:65534`, `--memory <memory_mb>m`, `--memory-swap <memory_mb>m`, `--cpus <d.ddd>`, `--pids-limit <pids>`, `--ulimit nofile=1024:1024`, `--ulimit core=0`, `--ipc private`, `--cgroupns private`, `--init`, `--entrypoint ""`, `--log-driver none`, `--restart no`.
  - Env: sorted keys, always `--env NAME=VALUE` (never `--env NAME`).
  - Image & command: `s.image` followed by `s.command...`.
- **Attack tests executed** in throwaway worktree `~/mc-mut-gemini` (`TestAudit_FlagSmugglingAttacks`):
  - Leading `-` in `image` rejected (`image must not start with '-'`).
  - Env names `A=B`, `-e`, `--privileged` rejected (`must match ^[A-Za-z_][A-Za-z0-9_]{0,63}$`).
  - `privileged_command` (`command: ["--privileged", "-v", "/:/host", "--net=host"]`):
    `["create" "--name" "mc-att_audit" "--label" "io.minicloud.managed=1" "--network" "none" "--read-only" "--tmpfs" "/work:rw,nosuid,nodev,size=16m,mode=1777" "--workdir" "/work" "--tmpfs" "/tmp:rw,nosuid,nodev,size=8m" "--cap-drop" "ALL" "--security-opt" "no-new-privileges" "--user" "65534:65534" "--memory" "64m" "--memory-swap" "64m" "--cpus" "1.000" "--pids-limit" "256" "--ulimit" "nofile=1024:1024" "--ulimit" "core=0" "--ipc" "private" "--cgroupns" "private" "--init" "--entrypoint" "" "--log-driver" "none" "--restart" "no" "docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec" "--privileged" "-v" "/:/host" "--net=host"]`
  - `env_with_equals_and_newline` (`command: ["-c", "echo hi"]`, `env: {"A": "x=y\n--privileged", "B": "-v /:/host"}`):
    `["create" "--name" "mc-att_audit" "--label" "io.minicloud.managed=1" "--network" "none" "--read-only" "--tmpfs" "/work:rw,nosuid,nodev,size=16m,mode=1777" "--workdir" "/work" "--tmpfs" "/tmp:rw,nosuid,nodev,size=8m" "--cap-drop" "ALL" "--security-opt" "no-new-privileges" "--user" "65534:65534" "--memory" "64m" "--memory-swap" "64m" "--cpus" "1.000" "--pids-limit" "256" "--ulimit" "nofile=1024:1024" "--ulimit" "core=0" "--ipc" "private" "--cgroupns" "private" "--init" "--entrypoint" "" "--log-driver" "none" "--restart" "no" "--env" "A=x=y\n--privileged" "--env" "B=-v /:/host" "docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec" "-c" "echo hi"]`

### 2. Verify (ADR-0024 Section 6.3)
- **Confirmed by code reading** (`runner.go` `verifyMismatches`, `ulimitsOK`, `tmpfsOK`): all 29 paths in ADR-0024 Section 6.3 step 2 are checked; missing fields fail closed; `createAndVerify` mismatch sets `t.broken.Store(true)`, runs deferred `docker rm -f`, and declines with `container_unavailable` (and subsequent jobs decline immediately without calling `docker`).
- **Mutation proof executed** in `~/mc-mut-gemini`: commented out each of the 29 checks in `verifyMismatches` one at a time and ran `go test -run TestVerify_GoodPasses_EachMutationFails ./internal/executor/container/`:
  - `Summary: 29/29 killed; restored rc=0` (every single check caused `rc=1` when removed, and `rc=0` when restored).

### 3. Exit mapping (ADR-0024 Section 7.5)
- **Confirmed by code reading and executed tests** (`runner.go` `mapExit`, `executor.go` `Registry.Execute`, `classify.go` `Classify`):
  - `mapExit` checks `State.OOMKilled == true` first (returns `137`, `PERMANENT`), even when `ExitCode == 0` or `Status != "exited"`.
  - Next checks incomplete state (`!okOOM || ...`) and daemon failure (`status != "exited" || stErr != ""`) -> `1`, `UNKNOWN`.
  - Next `code == 0` -> `nil`.
  - Next `(code == 126 || code == 127) && tiniExecFailed(stderrTail, command0)` (using `regexp.QuoteMeta(command0)` + trailing ` failed:`) -> `code`, `PERMANENT`.
  - Other 126/127 and all other non-zero -> `code`, `UNKNOWN`.
  - `Registry.Execute`: `execCtx.Err() == context.DeadlineExceeded` wins over `ExitError`; `ExitError.Code` outside `1..255` maps to `1`.
  - `Classify`: `ErrInvalidRequest`/`ErrUnknownTaskType`/`ErrPayloadTooLarge` -> `PERMANENT`; `ErrTaskTimeout`/`DeadlineExceeded` -> `TRANSIENT`; `ExitError.Class` of `PERMANENT`/`TRANSIENT`/`UNKNOWN` passes through; `LEASE_EXPIRED` or anything else -> `UNKNOWN`.

### 4. Executor / worker (ADR-0024 Section 7.7)
- **Confirmed by code reading and executed tests** (`internal/worker/client.go` `ExecuteAndReport`, `internal/worker/task_decline_test.go`):
  - `ExecuteAndReport` attaches `WithMemoryMB` (when `Requirements.MemoryMB != nil`) and `WithAttempt` (`JobID`, `AttemptID`, clamped `TimeoutSeconds`).
  - When `registry.Execute` returns `*executor.DeclineError`, `ExecuteAndReport` logs and calls `a.deliverDecline` and returns immediately (never `/result`).
  - `deliverDecline` sends nothing after a lost lease (`TestWorker_TaskDecline_LostLeaseSendsNothing`).
  - In-process tasks (`echo.go`, `sleep.go`, `sha256.go`) and their tests are untouched.

### 5. Migration 000012
- **Confirmed by code reading and executed tests** (`internal/storage/postgres/migrations/000012_decline_container_unavailable.sql`, `migration_000012_test.go`):
  - Forward-only, widens `attempts.decline_reason` from `VARCHAR(16)` to `VARCHAR(32)`, drops and re-adds `chk_attempts_decline_reason` with `NOT VALID` + `VALIDATE CONSTRAINT`, keeping all three CHECK clauses (`IN ('memory', 'probe_unknown', 'container_unavailable')`, `(decline_reason IS NOT NULL) = (state = 'DECLINED')`, `decline_reason IS DISTINCT FROM 'memory' OR node_id IS NOT NULL`).
  - Pre-existing `probe_unknown` rows stay valid (`TestMigration000012_UpgradeAddsContainerUnavailable` passes).
  - Lock impact: see `F-V3-1b-audit-4` below.

### 6. Design gap (orchestrator): decline endpoint accepts `container_unavailable` for any demand job
- See `F-V3-1b-audit-1` below. Recommendation: **leave as-is for V3-1b** (and optionally restrict to `task_type == "container"` in V3-2).

### 7. Early end without V3-1c
- **Confirmed by code reading** (`runner.go` `Execute`, `docker`, `remove`):
  - `defer t.remove(name)` is registered before `createAndVerify` and runs `docker rm -f` under a fresh `context.WithTimeout(context.Background(), budget)` (`DefaultCleanupBudget = 20s`).
  - Every `docker` invocation uses `exec.CommandContext` + `cmd.Run()` with `cmd.WaitDelay = 2s`, so when the job context ends (timeout or cancel), Go sends `SIGKILL` to the `docker` CLI child and `cmd.Run()` reaps it before `Execute` returns.
  - With the fake, no path leaves a container or a `docker` child process behind (`TestExecute_TimeoutRemovesContainer`, `TestExecute_CancelBeforeStartIsNotDecline`). (Under a real daemon hung past 20s, `remove` logs a warning and V3-1c's reaper cleans up later.)

### 8. Guards
- `tests/review/` and `cmd/` are untouched (`git diff 9a599ee..HEAD -- tests/review/ cmd/` is empty).
- `TestGuard_OD30C_*` passes (`go test -v -run TestGuard_OD30C ./tests/review/`).
- Production code in `internal/executor/container/` reads no environment variables.

### 9. Claude's report questions
1. **Section 9 `cpus_milli` above logical CPUs × 1000**: Agree with deferring to V3-1c or a small follow-up; Section 9 was outside V3-1b's scope and `runtime.NumCPU()` in `Task.Execute` is self-contained.
2. **AM-1 docs (`docs/protocol.md` and ADR-0023 Section 7.5) + ADR-0024 updates for migration `000012` and `WithAttempt`**: Agree a doc-sync task (or V3-1e) should update `docs/protocol.md`, ADR-0023 Section 7.5, and ADR-0024 Sections 2, 7.7, and 13 (AM-1) since those files were outside V3-1b's ownership.
3. **Changed V3-1a stub test (`TestExecuteStub_ReturnsPermanentError` -> `TestExecute_InvalidPayloadIsPermanent`)**: Reasonable and expected; the stub was replaced by the real `Execute` and the new test still asserts `PERMANENT` before any `docker` call.
4. **Files outside the list**: Verified `git diff --stat 9a599ee..HEAD` (27 files); all are within V3-1b's owned files in `docs/agents/TASKS.md`.
5. **First commit (`8b2a53e`) not building alone**: Confirmed minor commit-ordering nit (`F-V3-1b-audit-2`); branch tip builds and passes all gates.

## Findings

- **F-V3-1b-audit-1** — **minor** (orchestrator design question) — `internal/api/handlers.go` (`HandleDecline`), `internal/storage/postgres/decline.go` — **confirmed by code reading**
  - **Evidence:** The decline endpoint checks `reason.Valid()` and whether the job has `memory_mb` (ADR-0023 Section 7.1), so it accepts `container_unavailable` for any demand job (e.g. `echo` with `requirements.memory_mb`, as exercised by `tests/integration/decline_container_unavailable_pg_test.go:64-71`). A buggy worker declining a non-container demand job with `container_unavailable` cools itself down for that job and spends the job's decline cap.
  - **Recommendation:** **Leave as-is for V3-1b** (do not fix here). Two reasons: (1) before V3-2, `container` is not registered on the coordinator (OD-30 C), so restricting `container_unavailable` to `task_type == "container"` today would break `TestPostgresDecline_ContainerUnavailable` unless it used a test-only coordinator; (2) any worker on a demand job can already achieve the exact same worker-scoped cool-down and cap spend using `probe_unknown` (and node-scoped using `memory`). In V3-2 (when `container` is registered and worker auth arrives), optionally reject `container_unavailable` with 409 `DECLINE_NOT_ALLOWED` when `job.TaskType != "container"` as hygiene against buggy workers.

- **F-V3-1b-audit-2** — **minor** — commit `8b2a53e` (`internal/executor/exit_test.go`) — **confirmed by code reading**
  - **Evidence:** `8b2a53e` references `domain.DeclineContainerUnavailable`, which was added in the next commit (`309ad92`), so `8b2a53e` does not build in isolation. Branch tip `9fac0e4` / `3c72f98` builds and passes all gates.
  - **Suggested fix:** None required if merged as a PR; note for commit hygiene.

- **F-V3-1b-audit-3** — **minor** — `internal/executor/container/selfcheck.go` / `runner.go` (`Config.configErr`) — **confirmed by code reading**
  - **Evidence:** `Config.configErr` checks `filepath.IsAbs(c.ConfigDir)`, but `SelfCheck` does not verify that `ConfigDir` exists or is empty (ADR-0024 Section 6.4 specifies an empty directory so no `~/.docker/config.json` credentials are read).
  - **Suggested fix:** In V3-1c or V3-2 when wiring `ConfigDir` in production, verify `ConfigDir` exists as a directory and contains no `config.json`.

- **F-V3-1b-audit-4** — **minor** (ADR-0004 amendment lock note) — `internal/storage/postgres/migrations/000012_decline_container_unavailable.sql` — **confirmed by code reading**
  - **Evidence:** `ALTER TABLE attempts ALTER COLUMN decline_reason TYPE VARCHAR(32)` and `ALTER TABLE attempts DROP CONSTRAINT chk_attempts_decline_reason` acquire `ACCESS EXCLUSIVE` on `attempts` (followed by `SHARE ROW EXCLUSIVE` for `ADD CONSTRAINT ... NOT VALID` and `SHARE UPDATE EXCLUSIVE` for `VALIDATE CONSTRAINT`). Widening `VARCHAR(16)` to `VARCHAR(32)` is a metadata-only change in PostgreSQL (no table rewrite), so the lock is sub-millisecond once acquired, though it still queues behind any in-flight queries on `attempts`.
  - **Suggested fix:** None; forward-only and minimal. Record in migration notes if desired.

## Attacks attempted that did NOT find issues
- Flag smuggling via `image` starting with `-`, `env` names with `=` or leading `-`, `command` elements `["--privileged", "-v", "/:/host", "--net=host"]`, and `env` values with `=` and `\n`: all either rejected by `DecodeAndValidate` or placed safely after `image` / inside `--env NAME=VALUE` (`TestAudit_FlagSmugglingAttacks` in `~/mc-mut-gemini`, removed afterwards).
- Verify-after-create bypass: mutating each of the 29 checks in `verifyMismatches` one at a time killed all 29/29 mutants (`TestVerify_GoodPasses_EachMutationFails` in `~/mc-mut-gemini`, removed afterwards).

## Tests added
- None on branch (audit probes and 29/29 verify mutation proofs ran in throwaway worktree `~/mc-mut-gemini`, which was removed with `git worktree remove --force ~/mc-mut-gemini && git worktree prune`).
