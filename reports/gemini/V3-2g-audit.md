Task: V3-2g-audit
Branch: agent/gemini/V3-2g-audit
Work tip (last commit before this report): eac0890
Date: 2026-12-15

# Review V3-2g

Commit reviewed: `53f4035` (`origin/agent/claude/V3-2g`, work tip `70f69b6`), with `origin/main` (`06a5e69`) merged at `0ee2eef` and `V3-2g-audit` row/entry added at `eac0890`.
Verdict: APPROVE

## Handoff claims re-run

| Claim | Command | Real output (summary) | Match |
|---|---|---|---|
| `gofmt`, `go vet ./...`, `go vet -tags docker ./...`, `go build ./...`, `make test-docs` | `gofmt -l .`, `go vet ./...`, `go vet -tags docker ./...`, `go build ./...`, `make test-docs` | All exit 0; `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 1.514s` (and `1.490s` after `TASKS.md` edit) | yes |
| `make gate` | `make gate` | `PASS 1022 SKIP 258 FAIL 0`, `DB COVERAGE OK: 799 database skips, each in exactly one target` | yes |
| `make test-security` | `flock ~/.minicloud-heavy.lock make test-security` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/abuse 58.582s`, `PASS 84 SKIP 0 FAIL 0` | yes |
| `make test-docker` (all 3 packages including `TestDocker_E2E_ContainerJobAuthOn`) | `make test-docker` | `PASS 40 SKIP 0 FAIL 0`; `e2e_docker_test.go:388: job job_1_a7c94c3f6a4b SUCCEEDED, attempt output "hello-from-container\n"`, `e2e_docker_test.go:440: worker SIGKILLed; orphan mc-att_2_6540c16c1a82 still running`, `e2e_docker_test.go:449: restarted worker's startup reaper removed mc-att_2_6540c16c1a82` | yes |
| `make test-db` (only `TestAudit_V23g_CoordinatorRepeatsAndDrain` fails; rest pass) | `flock ~/.minicloud-heavy.lock make test-db` + remaining `tests/integration` and `tests/review` steps | `DB_PACKAGES`: `PASS 383 SKIP 0 FAIL 1` (`TestAudit_V23g_CoordinatorRepeatsAndDrain`: `claimed=28, want 30`, known FLAKY-6); `tests/integration` + `tests/review` DB steps: `PASS 27 SKIP 0 FAIL 0` | yes |
| Mutation proofs (4 re-run: coordinator gate, scope before validation, worker mTLS gate, decline task-type check) | Python mutator in `~/mc-mut-gemini` (`go test -race -count=1`) | 4 of 4 killed, restored 4 of 4 pass | yes |

## Verification checklist (167_V3-2g-audit_gemini.md)

1. **Coordinator gate (confirmed by code reading + executed):**
   - `internal/coordinator/tasks.go` (`NewTaskRegistry`) registers `&container.Task{Config: container.Config{AllowedImages: slices.Clone(allowedImages)}}` only when `authOn && containerEnabled`. `cmd/coordinator/main.go` calls `coordinator.NewTaskRegistry(cfg.AuthMode == config.AuthModeOn, cfg.ContainerJobsEnabled, cfg.ContainerImages)`.
   - `internal/config/config.go` (`LoadCoordinatorConfig`) refuses `MINICLOUD_CONTAINER_JOBS_ENABLED=true` when `cfg.AuthMode != AuthModeOn`. `TestConfig_ContainerJobs_Coordinator` verifies `off_true_refused`, `off_TRUE_refused`, `auth_unset_true_refused`, and positive control `on_true_valid`.
   - `tests/review/container_disabled_guard_test.go` (`TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs`) tests 13 coordinator configs x (`off_setting_false`, `off_setting_true`, `on_setting_false`) -> `400 UNKNOWN_TASK_TYPE`, plus `on_setting_true_positive_control` -> `201`.

2. **Scope (confirmed by code reading + executed):**
   - `internal/api/handlers.go` (`HandleSubmitJob`) checks `if p := principalFrom(r.Context()); p != nil && req.TaskType == storage.ContainerTaskType && !p.Has(storage.ScopeContainerSubmit)` right after `decodeJSONStrict` and before `req.TaskType == ""` and `s.SubmitJobAs(...)`.
   - `internal/api/container_test.go` (`TestContainer_SubmitScope`) verifies invalid payloads without `container:submit` return `403 FORBIDDEN` (not `400`), `container:submit` without `jobs:submit` returns `403 FORBIDDEN`, and `storage.DefaultClientScopes` (`internal/storage/auth.go`) does not include `container:submit`.
   - `container.submitted` audit row is written only for accepted jobs (`TestContainer_SubmitScope` and `internal/storage/storagetest/audit.go:208`).
   - `internal/executor/container/container.go` (`ValidateRequirements` -> `ResolveLimits`) enforces `requirements.memory_mb != nil`, `memory_mb >= 32` (`MinMemoryMB`), and `tmpfs_mb + 8 < memory_mb` (`TmpfsReserveMB`), matching ADR-0024 Section 4.2.

3. **Worker gate (confirmed by code reading + executed):**
   - `internal/worker/container.go` (`ContainerTask`) returns `nil` unless `cfg.ContainerEnabled && strings.HasPrefix(cfg.CoordinatorURL, "https://") && nodeCert`.
   - `internal/config/config.go` (`loadWorkerContainer`) reads and validates `MINICLOUD_WORKER_DOCKER_PATH` (default `/usr/bin/docker`, absolute clean path), `MINICLOUD_WORKER_DOCKER_HOST` (`unix://<absolute clean path>`), and `MINICLOUD_WORKER_CONTAINER_IMAGES` (comma-separated digest allowlist via `container.ValidateImageRef`) only when `MINICLOUD_WORKER_CONTAINER_ENABLED=true`. `TestConfig_ContainerJobs_Worker` covers relative/unclean/empty paths, unset/tcp/relative/bare/unclean hosts, and unset/empty/tag/empty-entry/leading-dash allowlists.
   - `startContainer` calls `container.AdvertisedTasks(ctx, t, nil, nodeReporting)` and registers `container` in `a.registry` only if `AdvertisedTasks` includes `container`. `TestWorker_ContainerTaskBuiltOnlyWithMTLSAndSetting` confirms a built task failing self-check is neither registered nor advertised.
   - Deadline reaper wiring (`internal/worker/container.go`): `Agent.Run` calls `defer a.startContainer(ctx, node != nil)()`, which starts a goroutine using `a.clock.NewTimer(ContainerReapInterval)` (`60s`) calling `t.ReapExpired(ctx, a.reapLease())` (at least `domain.DefaultLeaseDuration`, `30s`) and returns `func() { stop(); <-done }`, ensuring clean shutdown with no goroutine leak. Verified by `TestReviewWorker_TimersGoThroughClock`.
   - Gap for `MINICLOUD_WORKER_ID` unset in `cmd/worker/main.go`: recorded as `F-V3-2g-audit-1` below.

4. **Decline (confirmed by code reading + executed):**
   - `internal/domain/decline.go` (`ValidateDecline`) takes `taskType` and returns `ErrDeclineNotAllowed` (`409 DECLINE_NOT_ALLOWED`) when `reason == DeclineContainerUnavailable && taskType != ContainerTaskType`. Both `internal/storage/inmemory_decline.go` and `internal/storage/postgres/decline.go` pass `job.TaskType`.
   - Inspected `internal/storage/storagetest/decline.go` and `tests/integration/decline_container_unavailable_pg_test.go`: `CooldownContainerUnavailableBlocksOnlyTheWorker` was updated to submit a `container` job (instead of `echo`) with no weakened assertions; `ContainerUnavailableOnlyForContainerAttempts` and `TestPostgresDecline_ContainerUnavailable` assert `409 DECLINE_NOT_ALLOWED` with no DB/attempt/job mutation on `echo` attempts and acceptance on `container` attempts.

5. **Guards (confirmed by code reading + executed):**
   - `TestGuard_OD30C_WorkerBuildsContainerTaskOnlyWithMTLSAndSetting` (`tests/review/container_disabled_guard_test.go`) tests the 2x6x2 matrix (`ContainerEnabled` x 6 URL forms x `nodeCert`) and requires `built == 1`. Mutating `ContainerTask` to drop `!nodeCert` kills the test (`M3-worker-gate`).

6. **End to end (confirmed by code reading + executed):**
   - `cmd/worker/e2e_docker_test.go` (`TestDocker_E2E_ContainerJobAuthOn`) re-executes the test binary with `MC_E2E_WORKER_MAIN=1` to run the real `cmd/worker` `main()` OS process for both `worker enroll` and the worker daemon, approves the node credential, submits a busybox job by digest with `container:submit` -> `SUCCEEDED` (`"hello-from-container\n"`), checks `container.submitted` audit row, verifies negative controls `403 FORBIDDEN` (no scope) and `400 UNKNOWN_TASK_TYPE` (`off` coordinator + startup refusal), `SIGKILL`s the real worker mid-`sleep 300`, confirms the orphan container keeps running, and restarts the real worker to verify the startup reaper removes the orphan before registering `container`.
   - Nothing is mocked that should not be under the T1 wrapper (which passes no DB URL and forbids `go build` as `mcworker`).
   - What in-memory coordinator leaves untested: end-to-end `POST /v1/jobs` (`task_type: container`) + `api.WithAuth` + PostgreSQL + real `mcworker` Docker daemon in one run. However, the individual PostgreSQL paths are covered under `make test-db`: `container.submitted` audit persistence in `internal/storage/storagetest/audit.go` (run against `postgres.Repository`), `POST /v1/jobs` (`task_type: container`) + `coordinator.NewTaskRegistry(true, true, ...)` + `DeclineAttempt` (`container_unavailable` accepted on `container`, `409` on `echo`) in `TestPostgresDecline_ContainerUnavailable`, and `ContainerUnavailableOnlyForContainerAttempts` in `internal/storage/postgres/decline_test.go`.

7. **Settings names (confirmed by code reading):**
   - `MINICLOUD_CONTAINER_JOBS_ENABLED`, `MINICLOUD_CONTAINER_IMAGES`, `MINICLOUD_WORKER_CONTAINER_ENABLED`, `MINICLOUD_WORKER_DOCKER_PATH`, `MINICLOUD_WORKER_DOCKER_HOST`, `MINICLOUD_WORKER_CONTAINER_IMAGES` are consistent across `internal/config/config.go`, tests, error messages, and `cmd/worker/e2e_docker_test.go`.

8. **Mutation proofs (4 re-run, executed in `~/mc-mut-gemini`, removed afterwards):**
   ```
   === M1-coord-gate (authOn dropped) ===
   mutated rc=1 (want != 0): ['--- FAIL: TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs (0.16s)', '    --- FAIL: TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs/off_setting_true/default_fifo_pull_admission_off (0.00s)', '    --- FAIL: TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs/off_setting_true/default_fifo_pull_admission_on (0.00s)', '    --- FAIL: TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs/off_setting_true/explicit_fifo_pull_admission_off (0.00s)']
   restored rc=0 (want 0)
   === M2-scope-check (scope check disabled) ===
   mutated rc=1 (want != 0): ['--- FAIL: TestContainer_SubmitScope (0.01s)', 'FAIL', 'FAIL\tgithub.com/BlaZe08-Dev/MiniCloud/internal/api\t0.038s', 'FAIL']
   restored rc=0 (want 0)
   === M3-worker-gate (nodeCert check dropped) ===
   mutated rc=1 (want != 0): ['--- FAIL: TestGuard_OD30C_WorkerBuildsContainerTaskOnlyWithMTLSAndSetting (0.00s)', 'FAIL', 'FAIL\tgithub.com/BlaZe08-Dev/MiniCloud/tests/review\t0.049s', 'FAIL']
   restored rc=0 (want 0)
   === M4-decline-type (container_unavailable allowed on non-container) ===
   mutated rc=1 (want != 0): ['--- FAIL: TestValidateDecline_Table (0.00s)', 'FAIL', 'FAIL\tgithub.com/BlaZe08-Dev/MiniCloud/internal/domain\t0.009s', 'FAIL']
   restored rc=0 (want 0)
   ```

## Findings

- **F-V3-2g-audit-1 (minor, confirmed by code reading):** `cmd/worker/main.go` lines 91–97 disable `cfg.ContainerEnabled` with a warning when `MINICLOUD_WORKER_ID` is unset (so the `worker_<hostname>_<pid>` fallback does not bypass `SelfCheck` item 1 with an unstable ID that would break startup orphan reaping). This branch is inline in `main()` and has no automated test (also noted in `reports/claude/V3-2g.md` Known gaps). Suggested fix (non-blocking, follow-up): extract worker-ID + container-disable resolution into a small helper in `cmd/worker` or `internal/config` and add a unit test.

## Attacks attempted that did NOT find issues

- Submitting invalid `container` payloads (not allowlisted, no `memory_mb`, unknown field `privileged`, wrong JSON types) without `container:submit` -> all `403 FORBIDDEN` (`TestContainer_SubmitScope`).
- Submitting `container` in `off` mode with `MINICLOUD_CONTAINER_JOBS_ENABLED=true` -> refused at config load (`TestConfig_ContainerJobs_Coordinator`) and `400 UNKNOWN_TASK_TYPE` at registry level (`TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs`).
- Building worker container task over `http://`, `HTTPS://`, `httpss://`, missing scheme, or without node cert -> `nil` (`TestGuard_OD30C_WorkerBuildsContainerTaskOnlyWithMTLSAndSetting`).
- Hostile worker Docker settings (`tcp://`, relative/unclean `MINICLOUD_WORKER_DOCKER_PATH` or `MINICLOUD_WORKER_DOCKER_HOST`, tag/leading-dash/empty allowlist entries) -> refused at startup (`TestConfig_ContainerJobs_Worker`).
- Declining an `echo` attempt with `container_unavailable` -> `409 DECLINE_NOT_ALLOWED` with no DB or in-memory mutation (`TestConformance_Decline_ContainerUnavailableOnlyForContainerAttempts`, `TestPostgresDecline_ContainerUnavailable`).

## Tests added

None (audit-only).

## Commands run + real output

`make test-docs` (after `TASKS.md` edit):
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	1.490s
```

`make gate`:
```
PASS 1022 SKIP 258 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	2.968s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 799 database skips, each in exactly one target
GATE PASSED (258 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

`flock ~/.minicloud-heavy.lock make test-security`:
```
PASS 84 SKIP 0 FAIL 0
    --- PASS: TestAbuse_WorkerVersion_InvalidUTF8_StoredAsReplacement/postgres (0.36s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/abuse	58.582s
```

`make test-docker`:
```
PASS 40 SKIP 0 FAIL 0
    e2e_docker_test.go:388: job job_1_a7c94c3f6a4b SUCCEEDED, attempt output "hello-from-container\n"
    e2e_docker_test.go:440: worker SIGKILLed; orphan mc-att_2_6540c16c1a82 still running
    e2e_docker_test.go:449: restarted worker's startup reaper removed mc-att_2_6540c16c1a82
--- PASS: TestDocker_E2E_ContainerJobAuthOn (4.84s)
PASS
end check: no container with label io.minicloud.worker_id=w-e2e-e6b25e0b50932dd6 remains
```

`flock ~/.minicloud-heavy.lock make test-db`:
```
2332-=== RUN   TestAudit_V23g_CoordinatorRepeatsAndDrain
2333-    zz_audit_v23g_test.go:190: claimed=28, want 30
2334:--- FAIL: TestAudit_V23g_CoordinatorRepeatsAndDrain (10.97s)
PASS 383 SKIP 0 FAIL 1
```
Remaining `make test-db` steps (`tests/integration` with `tests/db-integration-tests.list` and `tests/review` `-run '/^postgres$'` under `flock ~/.minicloud-heavy.lock`):
```
PASS 27 SKIP 0 FAIL 0
--- PASS: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot (0.69s)
    --- PASS: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.69s)
=== RUN   TestReviewWorker_TimersGoThroughClock
--- PASS: TestReviewWorker_TimersGoThroughClock (0.03s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	2.250s
```
