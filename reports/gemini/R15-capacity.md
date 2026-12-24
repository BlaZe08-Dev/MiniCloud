Task: R15-CAPACITY
Branch: agent/gemini/R15-capacity
Work tip (last commit before this report): 75b4393
Date: 2026-12-24

# Handoff R15-CAPACITY

Branch / last commit: `agent/gemini/R15-capacity` (from `origin/main` `fea111f`, Merge PR #195 `agent/gemini/risk-register-1`), work tip `75b4393` (`e8d647a` test, `75b4393` docs).

**Test files and documents only.** Zero product code changed; did not touch `cmd/mc`, `internal/api`, storage, or migrations.

## What changed (by package)

- `cmd/worker/e2e_docker_test.go` (minimal helper changes; `TestDocker_E2E_ContainerJobAuthOn` unchanged in meaning):
  - Exposed `svc *coordinator.Service` and optional `slots int` (defaulting to `1` via `max(e.slots, 1)`) on `e2eEnv`.
  - Factored `newE2EEnvWithRepo(t, repo, svcRepo)` so `newE2EEnv(t)` remains a wrapper using `storage.NewInMemoryRepository()` for both auth/audit and `coordinator.Service`.
- `cmd/worker/capacity_docker_test.go` (new file, build tag `docker`):
  - Adds `TestDocker_E2E_MemoryCapacity` with subtests `Limited` and `Control`, reusing the `e2e_docker_test.go` helpers (real `cmd/worker` process, `MINICLOUD_AUTH_MODE=on`, mTLS, throwaway CA, rootless `mcworker` daemon, pinned `busybox` digest).
  - Sets `MINICLOUD_WORKER_SLOTS=5` (`> K=2`, asserted via `e.repo.GetWorker(ctx, e2eWorkerID).TotalSlots`) so worker slots are never the bottleneck.
  - Submits `N=5` `sleep 5` container jobs (`requirements.memory_mb=128`, `timeout_seconds=60`, `max_attempts=1`) and samples running containers from Docker every 100 ms using `e2eLeft(true)`.
  - Uses `capRepo` (embedding `*storage.InMemoryRepository`, overriding `RegisterNode` and `RecordNodeTelemetry`) to supply fixed `MemoryTotalBytes` and `MemoryAvailableBytes` while keeping the real coordinator setting `MinFreeReserveMB=64`:
    - `Limited`: `416 MiB` (`64 + 2*(128+48)` -> `offer=352 MiB`). Coordinator admission (`domain.Admit`, demand `128 MiB` without overhead) fits `2*128=256 <= 352` and blocks `3*128=384 > 352`; counting `ContainerOverheadMB=48`, `2*176=352 <= 352 < 3*176=528`.
    - `Control`: `1072 MiB` (`64 + 5*(128+48) + 128` -> `offer=1008 MiB`), fitting all 5 jobs simultaneously.
  - Asserts:
    1. `Limited` reaches `maxRunning == 2` in Docker and never exceeds `K=2`; `Control` reaches `maxRunning > 2` (observed `5` in all runs).
    2. Waiting jobs are observed in `QUEUED` while `K=2` containers run (`sawQueuedWhileAtCap=true`), with `0` retries consumed (`domain.UsedAttempts(len(atts), declined) == 1`, `totalDeclines=0` with `capRepo`; also explains the worker-decline path below).
    3. All 5 jobs end `SUCCEEDED` with `COMPLETED` attempt, `exit_code == 0` (no OOM), and the 3rd job's `started_at` is strictly after the 1st job's `finished_at`.
    4. Zero leftover containers (`e2eLeft(false) == ""` per subtest and in `TestMain`).
- `docs/runbooks/owner-session.md`:
  - Section 2 ("How to go back") now warns that root-owned copies stop the service, specifies exact owner and mode for every restored file (`internal/worker/enroll.go:317,323`, `internal/platform/nodeid.go:141`, and `docs/runbooks/coordinator.md` Sections 1 and 3):
    - Mint `/home/blazeee/.minicloud` (`blazeee:blazeee`, `0700`): `node.key` (`0600`), `node.crt` (`0644`); `/home/blazeee/minicloud/ca.crt` (`blazeee:blazeee`, `0644`).
    - Zorin worker `/var/lib/minicloud-worker` (`minicloud:minicloud`, `0700`): `node.key` (`0600`), `node.crt` (`0644`).
    - Zorin coordinator `/etc/minicloud/tls` (`root:minicloud`, `0750`): stop `minicloud-coordinator` first, replace `ca.key`/`server.key` (`minicloud:minicloud`, `0400`) and `ca.crt`/`server.crt` (`root:minicloud`, `0640`), then start `minicloud-coordinator` again and verify `/readyz`.
- `docs/security/risk-register.md`:
  - Updated `R-15` from `OPEN` to `VALIDATED` with executed evidence and updated summary counts (`VALIDATED: 16 -> 17`, `OPEN: 12 -> 11`).
- `docs/agents/TASKS.md`:
  - Appended `R15-CAPACITY` entry at the end of the file (parallel rule).

## Design decisions and deviations from the design doc (with reasons)

1. **Telemetry given by the test (`capRepo`) instead of live `/proc/meminfo` + `MinFreeReserveMB`:**
   - First draft used real `SetPlacementSettings` (`MinFreeReserveMB = availMiB - 455`) against live host `/proc/meminfo`. With `job_mem=128 MiB` and `ContainerOverheadMB=48` (`workerDemand=176 MiB`), the midpoint between `2*176=352` and `3*176=528` has only `+-88 MiB` tolerance (adjusted to `455` for container startup drop).
   - That draft passed **5/5 standalone runs** (`endAvail` deltas: `-26`, `+57`, `+32`, `-98`, `+89 MiB`; `maxRunning=2`, `totalDeclines=3..4`), and its `HostOverheadMB()` mutation failed (`exit 1`, `maxRunning=3`, `totalDeclines=0`).
   - However, in the full `make test-docker` run (`/tmp/r15-test-docker.log`), live desktop `MemAvailable` rose by **`+129 MiB`** between Wave 1 and Wave 2 (`6788 -> 6917 MiB`), pushing headroom from `455` to `584 MiB` (`>= 3*176=528`), so Wave 2 legitimately ran 3 containers (`maxRunning=3`, `FAIL`).
   - Because `+-88 MiB` is smaller than this laptop's observed `+-129 MiB` desktop jitter, the final committed test uses `capRepo` to supply deterministic node telemetry (`416 MiB` / `1072 MiB`) while keeping real `MinFreeReserveMB=64`, real `domain.Admit`, real `coordinator.Service`, real `api.Server`, mTLS, real `cmd/worker` process, and rootless Docker.
2. **What the code does if a worker declines (`DeclineAttempt`):**
   - Coordinator admission (`domain.Admit`, `internal/domain/placement.go:309`) does **not** add `ContainerOverheadMB` (by V3-1f design; only `internal/worker/resource_check.go:144` adds `Task.HostOverheadMB()`).
   - When the worker declines a claimed attempt for memory, `DeclineAttempt` (`internal/storage/inmemory_decline.go:14`) transitions the job `RUNNING -> QUEUED`, records the attempt as `DECLINED` (`error: "declined: memory"`), does not consume a retry (`domain.UsedAttempts(attemptNo, declined) = attemptNo - declined`), and places a per-job node cooldown (`placementCooldown`, `>= 2 * TelemetryInterval` and `>= 10s`).
   - With `capRepo`, coordinator admission itself caps concurrency at `K=2`, so jobs 3..5 wait in `QUEUED` with `0` attempts and `0` declines (`totalDeclines=0`). Worker-side `ContainerOverheadMB=48` remains deterministically guarded with fake probes by `TestWorker_Check_ContainerOverhead` (`internal/worker/resource_check_overhead_test.go:37`) and `TestDocker_Overhead_FinalCheck` (`internal/worker/docker_lifecycle_test.go:679`).
3. **Note on `docs/runbooks/owner-session.md` citation:**
   - The task text mentioned `coordinator.md` Section 2 and 3; in `docs/runbooks/coordinator.md`, the `install` commands for `/etc/minicloud/tls` ownership/mode are in **Section 1** and **Section 3**, so `owner-session.md` cites `Sections 1 and 3`.

## Tests added (name, file, what property it guards, mutation proof)

| Test | File | Property guarded | Mutation proof |
|---|---|---|---|
| `TestDocker_E2E_MemoryCapacity/Limited` | `cmd/worker/capacity_docker_test.go` | Under real `cmd/worker`, auth on, mTLS, rootless `mcworker`, 5 slots (`> K=2`), `offer=352 MiB` (`2*(128+48)`), N=5 `sleep 5` `128 MiB` jobs: max 2 containers in Docker (and 2 reached), waiting jobs stay `QUEUED` with 0 attempts consumed, all 5 `SUCCEEDED` (`exit=0`), 3rd starts after 1st finishes, no leftovers | Throwaway worktree `~/mc-mut-gemini`, `internal/domain/placement.go:314`: `d := req.DemandMB()` -> `d := int64(0)`: **FAIL** (`exit 1`, `maxRunning=3`, `sawQueuedWhileAtCap=false`). Earlier live-`/proc/meminfo` draft mutation (`internal/worker/resource_check.go:144` ignoring `HostOverheadMB()`): **FAIL** (`exit 1`, `maxRunning=3`, `totalDeclines=0`). |
| `TestDocker_E2E_MemoryCapacity/Control` | `cmd/worker/capacity_docker_test.go` | Same 5 jobs and 5 slots with `offer=1008 MiB` reaches `> K=2` concurrent containers (`maxRunning=5`) with `0` declines | Positive control for `Limited` |

## Commands run + real output

### Preflight and environment
- Branch `agent/gemini/R15-capacity` created from `origin/main` (`fea111f`).
- Preflight OK: `minicloud_gemini_test`, `go version go1.27.4 linux/amd64`.
- Host memory at start: `total_mib=15205 avail_mib=6754`.

### Earlier live-`/proc/meminfo` draft (5/5 standalone PASS, 1 flake in `make test-docker` motivated `capRepo`)
- Standalone runs 1–5 (`/tmp/r15-run-{1..5}.log`):
  - Run 1: `avail=6760 reserve=6305 headroom=455 maxRunning=2 sawQueuedWhileAtCap=true (queued=3) totalDeclines=3 endAvail=6734 MiB (delta -26 MiB)` — `CONTROL maxRunning=5` — `PASS (30.38s)`
  - Run 2: `avail=6660 reserve=6205 headroom=455 maxRunning=2 sawQueuedWhileAtCap=true (queued=3) totalDeclines=3 endAvail=6717 MiB (delta +57 MiB)` — `CONTROL maxRunning=5` — `PASS`
  - Run 3: `avail=6689 reserve=6234 headroom=455 maxRunning=2 sawQueuedWhileAtCap=true (queued=3) totalDeclines=4 endAvail=6721 MiB (delta +32 MiB)` — `CONTROL maxRunning=5` — `PASS (37.43s)`
  - Run 4: `avail=6725 reserve=6270 headroom=455 maxRunning=2 sawQueuedWhileAtCap=true (queued=3) totalDeclines=4 endAvail=6627 MiB (delta -98 MiB)` — `CONTROL maxRunning=5` — `PASS (37.42s)`
  - Run 5: `avail=6381 reserve=5926 headroom=455 maxRunning=2 sawQueuedWhileAtCap=true (queued=2) totalDeclines=4 endAvail=6470 MiB (delta +89 MiB)` — `CONTROL maxRunning=5` — `PASS (37.32s)`
- Live-`/proc/meminfo` mutation (`internal/worker/resource_check.go:144`, `o > 0 && false`):
```
MUTATION EXIT=1
    capacity_docker_test.go:89: samples=113 maxRunning=3 [mc-att_2_f582070b1e79 mc-att_1_40f818e77b45 mc-att_3_bbcaa7b8f26c] sawQueuedWhileAtCap=false (queued=0) totalDeclines=0 endAvail=6945 MiB (delta -39 MiB)
    capacity_docker_test.go:89: exceeded K=2 concurrent containers in Docker: maxRunning=3 (first over-cap at 2026-12-24T15:04:41.349225411+05:30: [mc-att_2_f582070b1e79 mc-att_1_40f818e77b45 mc-att_3_bbcaa7b8f26c])
--- FAIL: TestDocker_E2E_MemoryCapacity (11.91s)
    --- FAIL: TestDocker_E2E_MemoryCapacity/Limited (11.91s)
```
- Flake observed in first `make test-docker` (`/tmp/r15-test-docker.log`, `PASS 43 SKIP 0 FAIL 1`):
```
    capacity_docker_test.go:89: samples=182 maxRunning=3 [mc-att_8_729fd0a95eb5 mc-att_7_b8da7cc2a4bf mc-att_6_ce49acb615c3] sawQueuedWhileAtCap=true (queued=3) totalDeclines=3 endAvail=6917 MiB (delta +129 MiB)
    capacity_docker_test.go:89: exceeded K=2 concurrent containers in Docker: maxRunning=3 (first over-cap at 2026-12-24T15:15:41.125535834+05:30: [mc-att_8_729fd0a95eb5 mc-att_7_b8da7cc2a4bf mc-att_6_ce49acb615c3])
```

### Final deterministic `capRepo` test — 5 consecutive runs (verbatim summary lines)
```
=== DET RUN 1 ===
worker ID (container label io.minicloud.worker_id) w-e2e-ef566c3d262abccf, image docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
    capacity_docker_test.go:114: LIMITED: total=416 MiB avail=416 MiB reserve=64 MiB offer=352 MiB (fits 2*128=256 and 2*176=352; blocks 3*128=384 and 3*176=528)
    capacity_docker_test.go:114: samples=170 maxRunning=2 [mc-att_1_989f89aaa94a mc-att_2_efbd49a9ab77] sawQueuedWhileAtCap=true (queued=3) totalDeclines=0
    capacity_docker_test.go:114: ordering OK: 1st finished 2026-12-24T09:47:23.274280632Z, 3rd started 2026-12-24T09:47:23.424116766Z (gap 149.836134ms)
    capacity_docker_test.go:117: CONTROL: total=1072 MiB avail=1072 MiB reserve=64 MiB offer=1008 MiB (fits 5 jobs of 176 MiB)
    capacity_docker_test.go:117: samples=58 maxRunning=5 [mc-att_5_cbf3bd2bf17c mc-att_1_927e02339041 mc-att_2_beb9e13f0ea1 mc-att_4_181d9f2512e0 mc-att_3_b1e954eb7a53] sawQueuedWhileAtCap=false (queued=0) totalDeclines=0
--- PASS: TestDocker_E2E_MemoryCapacity (24.06s)
    --- PASS: TestDocker_E2E_MemoryCapacity/Limited (17.63s)
    --- PASS: TestDocker_E2E_MemoryCapacity/Control (6.43s)
end check: no container with label io.minicloud.worker_id=w-e2e-ef566c3d262abccf remains
=== DET RUN 2 ===
worker ID (container label io.minicloud.worker_id) w-e2e-20ce163dd3dd545b, image docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
    capacity_docker_test.go:114: LIMITED: total=416 MiB avail=416 MiB reserve=64 MiB offer=352 MiB (fits 2*128=256 and 2*176=352; blocks 3*128=384 and 3*176=528)
    capacity_docker_test.go:114: samples=169 maxRunning=2 [mc-att_2_7a87422260f2 mc-att_1_4a5713592752] sawQueuedWhileAtCap=true (queued=3) totalDeclines=0
    capacity_docker_test.go:114: ordering OK: 1st finished 2026-12-24T09:47:47.47501049Z, 3rd started 2026-12-24T09:47:47.639836491Z (gap 164.826001ms)
    capacity_docker_test.go:117: CONTROL: total=1072 MiB avail=1072 MiB reserve=64 MiB offer=1008 MiB (fits 5 jobs of 176 MiB)
    capacity_docker_test.go:117: samples=58 maxRunning=5 [mc-att_2_2affa8aa3b87 mc-att_5_68b3d06ff35f mc-att_1_daae3ae2964f mc-att_4_87e9cda422ae mc-att_3_50392a4fdb2d] sawQueuedWhileAtCap=false (queued=0) totalDeclines=0
--- PASS: TestDocker_E2E_MemoryCapacity (23.95s)
    --- PASS: TestDocker_E2E_MemoryCapacity/Limited (17.53s)
    --- PASS: TestDocker_E2E_MemoryCapacity/Control (6.42s)
end check: no container with label io.minicloud.worker_id=w-e2e-20ce163dd3dd545b remains
=== DET RUN 3 ===
worker ID (container label io.minicloud.worker_id) w-e2e-185ab3e7f89f6de0, image docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
    capacity_docker_test.go:114: LIMITED: total=416 MiB avail=416 MiB reserve=64 MiB offer=352 MiB (fits 2*128=256 and 2*176=352; blocks 3*128=384 and 3*176=528)
    capacity_docker_test.go:114: samples=167 maxRunning=2 [mc-att_2_b6cbc3be9a94 mc-att_1_4f24c91d8d4b] sawQueuedWhileAtCap=true (queued=3) totalDeclines=0
    capacity_docker_test.go:114: ordering OK: 1st finished 2026-12-24T09:48:11.345739611Z, 3rd started 2026-12-24T09:48:11.397470316Z (gap 51.730705ms)
    capacity_docker_test.go:117: CONTROL: total=1072 MiB avail=1072 MiB reserve=64 MiB offer=1008 MiB (fits 5 jobs of 176 MiB)
    capacity_docker_test.go:117: samples=58 maxRunning=5 [mc-att_3_5f7b565a957e mc-att_5_b6024d2067b6 mc-att_1_1ef45f81dde5 mc-att_2_5d07c5709b4a mc-att_4_a1f1ac6103b8] sawQueuedWhileAtCap=false (queued=0) totalDeclines=0
--- PASS: TestDocker_E2E_MemoryCapacity (23.68s)
    --- PASS: TestDocker_E2E_MemoryCapacity/Limited (17.24s)
    --- PASS: TestDocker_E2E_MemoryCapacity/Control (6.44s)
end check: no container with label io.minicloud.worker_id=w-e2e-185ab3e7f89f6de0 remains
=== DET RUN 4 ===
worker ID (container label io.minicloud.worker_id) w-e2e-cdaba6fa1ae40af7, image docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
    capacity_docker_test.go:114: LIMITED: total=416 MiB avail=416 MiB reserve=64 MiB offer=352 MiB (fits 2*128=256 and 2*176=352; blocks 3*128=384 and 3*176=528)
    capacity_docker_test.go:114: samples=169 maxRunning=2 [mc-att_2_2bd14c9f2d5d mc-att_1_d40deb1b6c3a] sawQueuedWhileAtCap=true (queued=3) totalDeclines=0
    capacity_docker_test.go:114: ordering OK: 1st finished 2026-12-24T09:48:35.393989999Z, 3rd started 2026-12-24T09:48:35.561820453Z (gap 167.830454ms)
    capacity_docker_test.go:117: CONTROL: total=1072 MiB avail=1072 MiB reserve=64 MiB offer=1008 MiB (fits 5 jobs of 176 MiB)
    capacity_docker_test.go:117: samples=58 maxRunning=5 [mc-att_5_151e3d8f0a51 mc-att_2_5cb6d4d656e8 mc-att_3_fa886321b178 mc-att_4_130e915621f5 mc-att_1_4d53f0fde1b2] sawQueuedWhileAtCap=false (queued=0) totalDeclines=0
--- PASS: TestDocker_E2E_MemoryCapacity (23.98s)
    --- PASS: TestDocker_E2E_MemoryCapacity/Limited (17.54s)
    --- PASS: TestDocker_E2E_MemoryCapacity/Control (6.44s)
end check: no container with label io.minicloud.worker_id=w-e2e-cdaba6fa1ae40af7 remains
=== DET RUN 5 ===
worker ID (container label io.minicloud.worker_id) w-e2e-ebe35fb4b9038502, image docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
    capacity_docker_test.go:114: LIMITED: total=416 MiB avail=416 MiB reserve=64 MiB offer=352 MiB (fits 2*128=256 and 2*176=352; blocks 3*128=384 and 3*176=528)
    capacity_docker_test.go:114: samples=169 maxRunning=2 [mc-att_1_cfc6d02fe11e mc-att_2_3f5bc80045d2] sawQueuedWhileAtCap=true (queued=3) totalDeclines=0
    capacity_docker_test.go:114: ordering OK: 1st finished 2026-12-24T09:48:59.506452615Z, 3rd started 2026-12-24T09:48:59.695318891Z (gap 188.866276ms)
    capacity_docker_test.go:117: CONTROL: total=1072 MiB avail=1072 MiB reserve=64 MiB offer=1008 MiB (fits 5 jobs of 176 MiB)
    capacity_docker_test.go:117: samples=58 maxRunning=5 [mc-att_2_7878fc775c6d mc-att_3_19222553587a mc-att_4_6facc953f274 mc-att_1_309beba21b4e mc-att_5_f353ebecb3f9] sawQueuedWhileAtCap=false (queued=0) totalDeclines=0
--- PASS: TestDocker_E2E_MemoryCapacity (23.99s)
    --- PASS: TestDocker_E2E_MemoryCapacity/Limited (17.55s)
    --- PASS: TestDocker_E2E_MemoryCapacity/Control (6.44s)
end check: no container with label io.minicloud.worker_id=w-e2e-ebe35fb4b9038502 remains
```

### Mutation proof (throwaway worktree `~/mc-mut-gemini`, removed afterward)
```
diff --git a/internal/domain/placement.go b/internal/domain/placement.go
index fb55919..503f638 100644
--- a/internal/domain/placement.go
+++ b/internal/domain/placement.go
@@ -311,7 +311,7 @@ func Admit(in AdmissionInput) (bool, AdmissionRefusal) {
 	if req.IsEmpty() {
 		return true, RefusalNone // rule 0: today's rules only
 	}
-	d := req.DemandMB()
+	d := int64(0) // MUTATION: ignore demand
 	demand := req.MemoryMB != nil
 	n := in.Worker.Node
 
MUTATION EXIT=1
    capacity_docker_test.go:114: LIMITED: total=416 MiB avail=416 MiB reserve=64 MiB offer=352 MiB (fits 2*128=256 and 2*176=352; blocks 3*128=384 and 3*176=528)
    capacity_docker_test.go:114: samples=113 maxRunning=3 [mc-att_3_69c95e907436 mc-att_1_5d9594a586c1 mc-att_2_df8cfa3cc836] sawQueuedWhileAtCap=false (queued=0) totalDeclines=0
    capacity_docker_test.go:114: exceeded K=2 concurrent containers in Docker: maxRunning=3 (first over-cap at 2026-12-24T15:19:20.35043328+05:30: [mc-att_3_69c95e907436 mc-att_1_5d9594a586c1 mc-att_2_df8cfa3cc836])
--- FAIL: TestDocker_E2E_MemoryCapacity (12.00s)
    --- FAIL: TestDocker_E2E_MemoryCapacity/Limited (12.00s)
end check: no container with label io.minicloud.worker_id=w-e2e-44f60c9a1eb6feac remains
MUTATION PROOF OK (exit 1)
```

### Final `make test-docker`
```
make test-docker EXIT=0
PASS 44 SKIP 0 FAIL 0
ok:     go version go1.27.4
== ./internal/executor/container/: running as mcworker
PASS
end check: no container with label io.minicloud.test_run=run-fe834a2fd010e115 remains
== ./internal/worker/: running as mcworker
PASS
end check: no container with label io.minicloud.test_run=run-2c5e3619e9068f71 remains
== ./cmd/worker/: running as mcworker
PASS
end check: no container with label io.minicloud.worker_id=w-e2e-6c85b823bd419630 remains
```

### Product code diff, `gofmt`, `make gate`, and `make test-docs`
```
=== product code diff ===
PRODUCT DIFF EMPTY
=== gofmt ===
GOFMT OK
=== make gate ===
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 847 database skips, each in exactly one target
PASS 1241 SKIP 277 FAIL 0
DB COVERAGE OK: 847 database skips, each in exactly one target
GATE PASSED (277 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
=== make test-docs ===
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	1.236s
```

## Known gaps / TODOs

- No product bugs found; `R-15` is now `VALIDATED`.
- `make test-db` was not run because this task touched no persistence/database code (test files and docs only).
- `TestDocker_E2E_MemoryCapacity` uses `InMemoryRepository` (via `e2e_docker_test.go`, since `cmd/worker` docker-tag tests receive no DB URL under the T1 wrapper). PostgreSQL admission conformance stays covered by `TestConformance_NodeReserve_TwoWorkersOneNode_NoOvercommit` (`internal/storage/postgres/placement_test.go:275`).

## Open questions for the orchestrator

- None.

## Security review

- **Assumptions challenged:**
  - Whether worker slots (`5`) could mask memory-capacity enforcement — disproved by asserting `w.TotalSlots == 5 > K=2` and by the `Control` run reaching `maxRunning=5` with `0` declines (**executed**).
  - Whether `domain.Admit` actually prevents overcommit under real Docker concurrency — validated by `Limited` (`maxRunning=2`, `queued=3`) and the `d := int64(0)` mutation failing with `maxRunning=3` (**executed**).
  - Whether live desktop `MemAvailable` is stable enough for a tight capacity assertion — disproved by our real `make test-docker` run showing `+129 MiB` drift in <15 s, allowing 3 containers (**executed**).
  - Whether `docs/runbooks/owner-session.md` Section 2 could leave root-owned TLS/node keys breaking service restart — fixed with explicit owners, modes, and coordinator stop/start (**confirmed by code reading** against `internal/worker/enroll.go:317,323`, `internal/platform/nodeid.go:141`, and `docs/runbooks/coordinator.md` Sections 1 and 3).
- **Attacks / negative cases tried:**
  - Over-submitting `N=5` concurrent `128 MiB` container jobs against a `352 MiB` offer (`Limited`) — capped at 2, no OOM, no leftovers (**executed**).
  - Removing `demand` in `domain.Admit` (`d := int64(0)`) — caught (`maxRunning=3`, `exit 1`) (**executed**).
  - Removing `HostOverheadMB()` in `internal/worker/resource_check.go:144` (earlier live-`/proc/meminfo` draft) — caught (`maxRunning=3`, `exit 1`) (**executed**).
- **Not tested:**
  - Multi-node aggregate capacity under real Docker (Mint has no rootless Docker yet; tracked as `R-27`).
  - PostgreSQL-backed coordinator with real Docker (T1 wrapper passes no database URL).
- **Findings:**
  - None in product code. Minor test-design finding (already resolved in this branch): live host `MemAvailable` fluctuated by `-98..+129 MiB` during 20–30 s tests on this desktop (**executed**), so `TestDocker_E2E_MemoryCapacity` uses deterministic `capRepo` telemetry.
