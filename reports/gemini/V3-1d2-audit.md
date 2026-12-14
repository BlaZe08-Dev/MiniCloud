Task: V3-1d2-audit
Branch: agent/gemini/V3-1d2-audit
Work tip (last commit before this report): 4cbe17f
Date: 2026-12-14

# Review V3-1d2

Commit reviewed: `e95e861` (work tip `f8eb77f` on `origin/agent/claude/V3-1d2`, base `origin/main` at `c4dcfd0`).
Verdict: **APPROVE**

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `make test-docker` | `make test-docker` | `rc=0`; `37` top-level PASS, `22` subtest PASS, `0` SKIP, `0` FAIL; both end checks printed `end check: no container with label io.minicloud.test_run=... remains` (`run-fdaa4237a45cd052` for `container`, `run-08a48130fe441e19` for `worker`) | yes |
| `go vet -tags docker ./...` | `go vet -tags docker ./...` | exit 0, empty output | yes |
| `make test-docs` | `make test-docs` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.733s` | yes |
| `make gate` | `make gate` | `PASS 928 SKIP 241 FAIL 0`, `DB COVERAGE OK: 674 database skips, each in exactly one target`, `GATE PASSED`; `TestDocker_` count in gate log = `0` | yes |
| OD-30 C guards | `go test -v ./tests/review -run Container` | `TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs` (14 subtests) and `TestGuard_OD30C_BinariesDoNotImportContainerPackage` PASS (`0.084s`) | yes |
| Mutation: Cancel mid-run | `renewCancel` without `cancelTask()` in `~/mc-mut-gemini/internal/worker/client.go` | `docker_lifecycle_test.go:288: ExecuteAndReport did not return within 30s`, `--- FAIL: TestDocker_Lifecycle_CancelMidRun (30.09s)`, `mut1_rc=1`, end check clean | yes |
| Mutation: Lease loss 409 | `renewLost` without `run.markLost()` in `~/mc-mut-gemini/internal/worker/client.go` | `docker_lifecycle_test.go:343: want at least one renewal and nothing reported, got renews 1 results [map[error:context canceled ...]] declines []`, `--- FAIL: TestDocker_Lifecycle_LeaseLoss/409 (1.16s)`, `mut2_rc=1`, end check clean | yes |
| Mutation: Verify mismatch | `t.broken.Store(true)` removed in `~/mc-mut-gemini/internal/executor/container/runner.go` | `docker_lifecycle_test.go:539: want a create in the first job and no docker call in the second`, `--- FAIL: TestDocker_Lifecycle_VerifyMismatch (0.33s)`, `mut3_rc=1`, end check clean | yes |
| Mutation: Setuid probe | `no-new-privileges` removed from `createArgs` and `verifyMismatches` in `~/mc-mut-gemini/internal/executor/container/runner.go` | `escape_docker_test.go:265: running su has UIDs [65534 0 0 0], want all 65534`, `escape_docker_test.go:268: want CapEff 0 (shell and su) and NoNewPrivs 1`, `--- FAIL: TestDocker_Escape_SetuidRoot (4.31s)`, `mut4_rc=1`, end check clean | yes |
| `F-V3-1d1-audit-1` 16 MiB stand-in | 16 MiB file written to `/home/mcworker/.local/share/docker/mc-mut-audit` after `before`/`disk` reading | A1 (`containersDir`): `TestDocker_Limit_DiskFill` (`0 -> 0`) and `TestDocker_Limit_OutputFlood` (`0 -> 0`) PASS (`A1_rc=0`); A2 (whole `docker` dir): both FAIL (`118104243 -> 134881459`, `changed by 16777216 bytes, want within 1 MiB`, `A2_rc=1`) | yes |

## Findings

None (no blockers, no majors, no minors).

## Detailed checks

1. **Test-only coordinator path (ADR-0024 Section 11.1, OD-30 C):**
   - `internal/worker/docker_lifecycle_test.go` is gated by `//go:build docker` (`package worker_test`). `lcCoord` (the `httptest` fake coordinator) and `reg.Register(task)` exist only in this `docker`-tag test file.
   - `grep -rn 'container' cmd/ internal/worker/ | grep -v '_test.go'` returned no matches (exit 1): nothing in non-test `cmd/` or `internal/worker/` code references or registers `container`.
   - `tests/review/container_disabled_guard_test.go` is unchanged and passing (`TestGuard_OD30C_ContainerRejectedInAllCoordinatorConfigs` and `TestGuard_OD30C_BinariesDoNotImportContainerPackage`).
   - `make gate` ran with `TestDocker_` count = 0 in the log (`PASS 928 SKIP 241 FAIL 0`).

2. **Lifecycle cases (ADR-0024 Section 11.4, `internal/worker/docker_lifecycle_test.go`):**
   - `TestDocker_Lifecycle_CancelMidRun`: asserts `ExecuteAndReport` returns within `DefaultStopBudget` after `cancel_requested: true`, container is gone (`!lcExists`), and 1 result with `context.Canceled` (0 declines) is sent.
   - `TestDocker_Lifecycle_Timeout`: asserts `timeout_seconds: 2` ends `TRANSIENT` (`ErrTaskTimeout`) and container is gone.
   - `TestDocker_Lifecycle_LeaseLoss/409`: asserts 409 `STALE_ATTEMPT_REJECTED` aborts execution, removes container, and reports 0 results and 0 declines.
   - `TestDocker_Lifecycle_LeaseLoss/blocked`: asserts blocked renewal (`<-req.Context().Done()`) lets the task run to `timeout_seconds: 4`, removes container, and sends 1 `TRANSIENT` result refused with 409.
   - `TestDocker_Lifecycle_Drain`: `Agent.Run` with 2 slots and 2 running `sleep 300` containers; cancelling `Run`'s context stops both containers within `DefaultStopBudget` and neither remains.
   - `TestDocker_Lifecycle_KilledThenRestarted`: `lcOrphan` starts a running container with Section 6.1 flags and `io.minicloud.managed=1`, `io.minicloud.worker_id=w_v3_1d2`, `io.minicloud.timeout_seconds=120`. `container.AdvertisedTasks` runs `SelfCheck` -> `ReapStartup`, removes the orphan, and advertises `["echo", "container"]`.
   - `TestDocker_Lifecycle_KilledNoRestart`: `lcOrphan` with `w_v3_1d2_dead` and `timeout=1`. Sibling `ReapExpired(500ms)` keeps it on the first pass (inside `StartedAt + 1s + 2*500ms`) and removes it on the second pass after 3s.
   - **SIGKILL simulation faithfulness:** When a real `worker` is SIGKILLed mid-run, its `docker start --attach` child detaches and `containerd-shim` keeps the container running with `io.minicloud.managed=1`, `worker_id`, `timeout_seconds`, and `State.StartedAt` set. `lcOrphan` reproduces this exact container state. (A SIGKILL between `create` and `start` leaves `State.Status == "created"` with zero `StartedAt`, which uses `Created` and is already covered in `reaper_test.go`; real `cmd/worker` SIGKILL belongs to V3-2.)
   - `TestDocker_Lifecycle_UnmanagedUntouched`: unmanaged container (`managed=false`, `timeout=0`) survives both `ReapExpired` and `ReapStartup` while the positive control (`managed=true`) is removed in each pass.
   - `TestDocker_Lifecycle_DaemonUnreachable`: non-existent `DOCKER_HOST` socket fails `SelfCheck` (`docker version`), omits `container` from `AdvertisedTasks`, while the positive control on the real socket advertises `["echo", "container"]`.
   - `TestDocker_Lifecycle_VerifyMismatch`: bash wrapper drops `--cap-drop ALL`; first job declines `container_unavailable` after `create` and removes the container; second job declines `container_unavailable` with zero `docker` calls; restarted `Task` with real `/usr/bin/docker` runs `id -u` and outputs `65534`.
   - `TestDocker_Lifecycle_CommandNotFound`: `/nonexistent` reports `exit_code: 127`, `error_classification: PERMANENT`, container gone.
   - **Vacuous-pass check:** None of the 10 lifecycle tests can pass vacuously; every test asserts positive side effects (container existed/running before action, or `create` called in first job, or `renews >= 2`, or positive control on real daemon) before or alongside the negative/cleanup assertions. Note that `TestDocker_Lifecycle_KilledNoRestart` relies on `lcOrphan` + first `ReapExpired` completing within 2s (`StartedAt + 1s + 2*500ms`), which is ample on a normal host (~0.3s) though sensitive to extreme host stalls.

3. **Blocked renewals (ADR-0014 and `internal/worker/client.go`):**
   - Confirmed by code reading (`internal/worker/client.go:675-723`, `758-791`, `971-1023`) and ADR-0014 (lines 52, 99, 235): `renewOnce` uses `context.WithTimeout(ctx, timeout)` and returns `renewTransient` on transport/timeout errors; `renewLoop` retries `renewTransient` with backoff without calling `run.markLost()` or `cancelTask()`. When the task subsequently finishes or times out, `deliverResult` sees `run.isLost() == false`, sends `POST /result`, and stops when the coordinator returns 409 (`isTerminalDelivery(409)`). This is existing worker behaviour for every task type, not a container-specific gap.

4. **Setuid probe (`TestDocker_Escape_SetuidRoot`):**
   - Precondition `mode=root:4755` on `/bin/su` in `debian@sha256:a64d9dbf...` is asserted first (`escape_docker_test.go:261-263`).
   - Real flags: `CapEff: 0000000000000000`, `NoNewPrivs: 1`, `suUid: 65534 65534 65534 65534`, `suCapEff: 0000000000000000`, `su=1`, `after=65534`.
   - Control (without `--cap-drop ALL` and `no-new-privileges`, still `--user 65534:65534`, `--network none`): `NoNewPrivs: 0`, `suUid: 65534 0 0 0`, `suCapEff: 00000000a80425fb`.
   - Mutation (removing `no-new-privileges` from `createArgs` and `verifyMismatches`): fails with `running su has UIDs [65534 0 0 0], want all 65534` and `want CapEff 0 (shell and su) and NoNewPrivs 1`.

5. **Measurements (`TestDocker_Measure_DevShm` and `TestDocker_Measure_Overhead`):**
   - `/dev/shm` re-run output: `mount: shm /dev/shm tmpfs rw,nosuid,nodev,noexec,relatime,size=65536k,uid=997,gid=985,inode64 0 0`, `max=33554432 before=2822144`, `dd=137`, `size=30707712 after=32784384`, `events: low 0 high 0 max 38 oom 1 oom_kill 1 oom_group_kill 0 sock_throttled 0`, `Execute: exit 137 class PERMANENT msg "oom_killed: "`.
   - Overhead re-run output: `containerd shim at 1.5 s of sleep 2: pid 472874: VmHWM: 11112 kB, VmRSS: 11112 kB, RssAnon: 3756 kB; docker start --attach peak RSS 32212 kB`; `create+inspect+start+rm over 20 runs: min 213.166178ms, median 223.689361ms, max 231.622125ms`; `docker CLI peak RSS over the runs (kB): create 32104, inspect 32432, start --attach 32828, rm -f 32456`.
   - **Shared-page fairness:** `ru_maxrss` (~32.8 MiB for `docker start --attach`) and `VmRSS` (~11.1 MiB for `containerd-shim`) count shared file-backed pages (`RssFile`, including the Go binaries' read-only text segments) alongside private anonymous pages (`RssAnon`, 3.7 MiB for the shim; not separated for the CLI). For a single container on an idle host those text pages are resident, but across N concurrent containers on the same worker the binary text pages are shared in the kernel page cache and only the private/anonymous pages scale with N. Thus ~44 MiB overstates the marginal per-container RAM cost under concurrency; Claude's report already notes this caveat for the shim.

6. **Claude's 8 ADR differences for V3-1e:**
   1. **11.4 lease loss "blocked":** Agree. Existing `renewTransient` behaviour sends a late result that the coordinator refuses with 409; the row should split 409 vs blocked.
   2. **11.1 / 10.3 item 6 test image:** Agree. `debian:stable-slim` (pinned by digest, allowlisted only in `docker`-tag tests) is needed for the setuid-root probe because busybox has no setuid-root binary.
   3. **11.2 privilege row reading:** Agree. Reading `/proc/<pid>/status` (`Uid` and `CapEff`) of the waiting `su` proves setuid suppression and gives a non-zero `CapEff` (`a80425fb`) in the control.
   4. **6.1 / 4.2 `/dev/shm`:** Agree. `/dev/shm` charges to `--memory` (OOM, not ENOSPC) and defaults to 64 MiB outside the `tmpfs_mb` rule; owner decision needed on `--shm-size` or reserve.
   5. **4.3 overhead:** Agree, with the shared-page caveat above (44 MiB single-container RSS / ~220 ms wall time vs "a few MiB"; marginal concurrent RSS is lower due to shared text pages).
   6. **11.4 SIGKILL rows:** Agree. `lcOrphan` accurately simulates the container state left by a mid-run worker SIGKILL; real `cmd/worker` SIGKILL belongs in V3-2.
   7. **11.1 `io.minicloud.managed=1`:** Agree. `TestDocker_Lifecycle_UnmanagedUntouched` intentionally omits it on the unmanaged test container while keeping `io.minicloud.test_run` for the end check.
   8. **11.4 drain:** Agree. Drained attempts' results are not delivered (`result delivery interrupted by shutdown`, ADR-0019 Section 2.5) and are retried after lease expiry.
