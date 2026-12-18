# ADR 0024: Docker Executor (V3-1)

## Status

**Accepted (2026-12-09; design only, not implemented).** Written by task V3-1-ADR (branch `agent/claude/V3-1-ADR`, merged in PR #134, Gemini audit PR #135). Accepted by task V3-1-ACCEPT (branch `agent/claude/V3-1-ACCEPT`), which records the owner's answers below. The orchestrator design that follows from them (OD-30 C consequences in Sections 2, 4.4, 11 and 12, slice V3-1r and the Docker access design of Section 10.3) is **[Proposed]** until V3-1-ACCEPT merges; at that merge every remaining **[Proposed]** statement becomes Decided, as ADR-0023 did at its acceptance.

**Owner answers (Decided: owner, 2026-12-09):**
- **OD-30 C**: no container jobs before V3-2 authentication. No production setting may enable them before V3-2.
- **OD-31 A**: digest allowlist, pre-pulled by the owner; the worker never pulls.
- **OD-32 B, now**: rootless Docker under a **separate Linux account** for MiniCloud workers (for example `mcworker`), set up before any V3-1 Docker code is tested. Not the owner's own account.
- **OD-33 A**: `--network none` only in V3.
- **OD-34 A**: an out-of-memory kill is PERMANENT.
- **OD-35 A**: PERMANENT only for docker-init exec failures; every other exit 126 or 127 is an ordinary failure (UNKNOWN).
- **OD-36 A**: a NOPASSWD `sudoers` rule for the T1 test wrapper (Section 10.3 item 7); agents may run `make test-docker` without the owner's password.

**Orchestrator confirmation (2026-12-09):** V3-1 has no worker setting for container jobs either; tests configure the worker in code (Go values set by the test). Section 4.4.

Design only. This task ships no code, no migration and no setting. It changes no other ADR: every amendment to an accepted ADR or to `AGENTS.md` is **proposed here** (Section 13) and applied by the slice that implements it.

Builds on [ADR 0005](0005-docker-isolation-in-v3.md) (host safety invariant, "Known Gaps for V3 Container Executor"), [ADR 0018](0018-ai-assisted-workflow-dispatch.md) (owner decision D2, standing rules), [ADR 0022](0022-node-capability-model.md) (node model, worker task list), [ADR 0023](0023-resource-aware-placement.md) (`requirements.memory_mb`, admission, worker decline), [ADR 0019](0019-worker-concurrency-semantics.md) (slots), [ADR 0016](0016-cancellation-semantics.md) (cancellation), [ADR 0015](0015-retry-policy-and-failure-classification.md) (failure classes), [ADR 0014](0014-lease-model-and-expiry.md) (leases), [ADR 0004](0004-version-boundaries-and-compatibility.md) (additive `/v1`), [ADR 0002](0002-go-stdlib-http-for-initial-api.md) (stdlib first). Security inputs: [`docs/security/test-plan.md`](../security/test-plan.md) section 3.1 and [`docs/post-v1/SECURITY.md`](../post-v1/SECURITY.md).

### Labels

- **[Decided: source]**: an accepted ADR, `AGENTS.md`, or merged code (confirmed by code reading on `origin/main`).
- **[Measured]**: a fact executed on the owner's development machine on 2026-12-08; the real output is in `reports/claude/V3-1-ADR.md` section 1. **[Measured: FR1 Pn]** points to probe Pn of the same report's section "Fix round 1" (**[Measured: FR2 Pn]**: section "Fix round 2"; real containers from `busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec`). A measurement of one machine is not a promise about others.
- **[Decided-by-design]**: not optional once containers exist, because it follows from a Decided rule (cited). Changing it means changing that rule.
- **[Proposed]**: this ADR's choice, binding only after the owner accepts the ADR. **[Proposed; placeholder]** marks a number that is not measured.
- **[Decided: owner OD-n]**: the owner's answer of 2026-12-09 to owner question OD-n (Section 15). **[Owner question OD-n]**: a choice still open (Section 15).
- **[Measured: mcworker]**: executed under the `mcworker` rootless daemon on 2026-12-14: the owner's V3-1r runbook run (relayed by the orchestrator in task V3-1-MEASURE) or the probe re-run of `reports/claude/V3-1-MEASURE.md` (**[Measured: mcworker Pn]** is probe Pn there). Same machine as Section 1.2.
- **[Measured: <task> <test>]**: executed under the `mcworker` rootless daemon (or unit/fake-docker suite) in task `<task>` (`V3-1c`, `V3-1d1`, `V3-1d2`) by the named test; real output is in `reports/claude/<task>.md` and `reports/gemini/<task>-audit.md`.
- **[Decided: orchestrator <task>]**: orchestrator decision recorded in task `<task>` (does not change any owner answer OD-30 to OD-36).
- **[Unmeasured]**: a fact about the `mcworker` rootless setup that nobody has executed yet. Since V3-1-MEASURE every such fact that this ADR depends on is measured; the label stays only where a statement says what is still open.
- A label on the first line of a section or table covers every statement in it that has no label of its own.

No number in this ADR is a performance measurement, except the one-machine timing of Section 1.3 P8.

## 1. Context

### 1.0 Problem and scope

[Decided: ADR-0005, `AGENTS.md` invariant 7] Today a worker runs only three in-process Go tasks (`echo`, `sleep`, `sha256_loop`, `internal/executor/executor.go`). Arbitrary programs must never run on the host. V3-1 adds the first way to run a client-chosen program: inside a Docker container, behind the existing executor interface, with CPU, memory, PID, runtime, output and disk limits, and failing closed when isolation cannot be established.

**Goals.** (1) A client submits a container job additively in `/v1`. (2) The worker runs it in a container with no network, no host files, no host secrets, no privileges, and hard resource limits. (3) Every exit path (success, failure, timeout, cancellation, lease loss, worker shutdown, worker crash) leaves no container behind. (4) If any isolation setting cannot be applied, the job does not run. (5) Escape and limit tests prove (2) to (4) and are the V3-1 gate evidence.

**Non-goals.** Image building, registries with credentials, volumes or host directories shared with jobs, artifacts and persistent workspaces (V4-1), image-aware placement across machines (V3-4), GPU access, network access (never in V3, OD-33 A), MicroVMs or gVisor (ADR-0005 "Alternatives"), streaming logs (ADR-0005 gap 3 stays a gap: output stays one capped string), the D2 host exception itself (V4-2).

### 1.1 What exists that this design reuses

| # | Fact | Label |
|---|---|---|
| E1 | `executor.Task` is `Name()`, `Validate([]byte)`, `Execute(ctx, []byte) (string, error)`; `Registry.Execute` enforces the 64 KiB payload cap, runs `Validate`, applies the timeout with `context.WithTimeout` and clamps output to 64 KiB with `ClampText`. | [Decided: `internal/executor/executor.go`, `internal/executor/truncate.go`] |
| E2 | The coordinator validates a submission with its own registry: unknown task type is 400, and `task.Validate(payload)` runs before the job is stored. | [Decided: `internal/coordinator/service.go`, `SubmitJobWithRequirements`] |
| E3 | Placement already sends a job only to a worker whose registered task list contains the job's task type (at most 16 names per worker). | [Decided: ADR-0022 C9, `internal/domain` `SupportsTask`] |
| E4 | `requirements.memory_mb` exists (1..cap), needs the coordinator memory settings, drives admission, and the worker's live memory check runs before execution; the assignment carries `requirements`. | [Decided: ADR-0023 Sections 4 and 5, `internal/domain/placement.go`, `internal/coordinator/service.go` `WorkAssignment`] |
| E5 | A worker may decline an attempt with a reason (`memory`, `probe_unknown`); a decline uses no retry, has a cool-down and a per-job cap. | [Decided: ADR-0023 Section 7, `internal/domain/decline.go`] |
| E6 | Cancellation (renewal answers `cancel_requested`), lease loss (renewals stop being trusted) and worker shutdown all cancel the attempt's task context; a lost attempt reports nothing. | [Decided: `internal/worker/client.go` `ExecuteAndReport`, `renewLoop`; ADR-0016, ADR-0014, ADR-0019 Section 2.5] |
| E7 | Failure classes a worker may report: PERMANENT, TRANSIENT, UNKNOWN; `executor.Classify` maps timeouts to TRANSIENT and validation errors to PERMANENT. | [Decided: ADR-0015, `internal/executor/classify.go`] |
| E8 | Error text is capped at 10 KiB (`MaxErrorSizeBytes`). | [Decided: `internal/executor/executor.go`] |
| E9 | The default worker ID is `worker_<hostname>_<pid>`, so it changes on every restart unless `MINICLOUD_WORKER_ID` is set. | [Decided: `cmd/worker/main.go`] |
| E10 | Dependencies: stdlib plus pgx v5 only; a new dependency needs owner approval and an ADR. | [Decided: `go.mod`, `AGENTS.md` section 1, ADR-0002] |

### 1.2 The measured machine

[Measured] Real output: `reports/claude/V3-1-ADR.md` section 1.

| Fact | Value |
|---|---|
| Docker | Engine 29.10.1, API 1.57 (minimum 1.40), containerd v2.4.2, runc 1.5.3, docker-init 0.19.0 |
| Install | apt package `docker-ce-cli` (`/usr/bin/docker`); `snap list docker` finds no snap; no `/etc/docker/daemon.json` |
| Daemon | rootful system service, socket `/var/run/docker.sock` owned `root:docker` mode `srw-rw----`; the owner's user is in group `docker`, so it reaches the daemon without sudo (root-equivalent) |
| Rootless | not set up (user `docker` service inactive), but possible: `rootlesskit` and `dockerd-rootless-setuptool.sh` installed, a subordinate UID range exists, `kernel.apparmor_restrict_unprivileged_userns = 0` |
| cgroups | v2 (`cgroup2fs`), driver `systemd`; root controllers `cpuset cpu io memory hugetlb pids rdma misc dmem`; delegated to the user manager: `cpu memory pids` |
| Security options | AppArmor (profile `default`), seccomp (profile `builtin`), cgroupns; no `userns`, no `rootless` |
| Storage, logging | `overlayfs` (containerd snapshotter), default log driver `json-file` |
| Kernel, host | 7.0.0-44-generic, x86_64, 12 CPUs, 14.85 GiB |

**Target daemon.** The table describes the rootful daemon measured on 2026-12-08. With OD-32 B, V3-1 code and tests never use that daemon: they use a rootless daemon of a separate account (`mcworker`, Section 10.3). Nothing in the table, nor in the Section 1.3 probes, was measured on that daemon. [Decided: owner OD-32]

**Conflict found.** `AGENTS.md` section 5 says "Docker is a snap install and cannot read `/tmp`". On this machine Docker is not a snap (table above). Smallest correction, [Proposed]: the docs sync rewrites that line as "Docker was a snap install; on 2026-12-08 it is the apt `docker-ce` package. Keep throwaway worktrees out of `/tmp` anyway." This design does not depend on either answer: no host path is ever passed to Docker (Section 6.2), so the `/tmp` limitation cannot affect it.

### 1.3 Measured Docker behaviour

[Measured: FR1 P1 to P11, FR2 P12] Docker 29.10.1 on the Section 1.2 machine, 2026-12-08. Every probe container had `--network none` and the probe labels; none was left behind.

| # | Question | Result |
|---|---|---|
| P1 | `docker start --attach` with `--log-driver none` | stdout and stderr arrive on the CLI's own stdout and stderr, separately; `docker logs` fails ("configured logging driver does not support reading") |
| P2 | Missing or non-executable command | with `--init`: `docker start` exits with the program's code, `State.ExitCode` 127 (missing) or 126 (not executable), `State.Error` empty, `State.Status` `exited`, stderr `[FATAL tini (7)] exec /nonexistent failed: No such file or directory` (or `Permission denied`). Without `--init`: `docker start` exits 1, `State.Status` stays `created`, `State.ExitCode` 127 or 126, `State.Error` holds the runc message. `["sh","-c","nonexistent"]`: exit 127, stderr `sh: nonexistent: not found`, with or without `--init`. A program's own `exit 126` gives 126 with empty stderr |
| P3 | `tmpfs` writes and `--memory` | `--memory 32m`, `/work` `size=64m`, write 48 MiB: the writer is OOM-killed at about 30 MiB (no ENOSPC); `State.OOMKilled` true; `State.ExitCode` **0**, because the shell (PID 1) survived its killed child |
| P4 | Smallest `--memory` | `4m` and `5m`: `docker create` fails, "Minimum memory limit allowed is 6MB"; `6m` and `8m` create and run `true` |
| P5 | `docker inspect` paths after create | see Section 6.3 step 2 for the paths. Notable: `--tmpfs` mounts appear only in `HostConfig.Tmpfs` (a map of path to option string); top-level `Mounts` is `[]` and `HostConfig.Mounts` is `null`; empty lists are `null` (`CapAdd`, `Binds`) or `[]` (`Devices`); private PID and UTS modes are `""`; **`AppArmorProfile` is `""` until the container starts**, then `docker-default` |
| P6 | Created, not started | `State.Status` `created`, `State.StartedAt` `0001-01-01T00:00:00Z`, `Created` set to the create time |
| P7 | Non-root and write barrier | `--user 65534:65534 --read-only`: `id` is `nobody`; writes to `/work` and `/tmp` work, to `/` and `/etc` fail "Read-only file system". Docker mounts every `--tmpfs` **`noexec`** by default, and `/tmp` without `mode=` is already `1777` |
| P8 | Per-run cost, 10 runs (create, inspect, `start -a` of `true`, rm), full Section 6.1 flags | total min 217 ms, median 221.5 ms, max 253 ms; of which `start -a` median 131.5 ms, create 44 ms, rm 24.5 ms, inspect 18 ms |
| P9 | CLI with `env -i PATH=/usr/bin:/bin` and `--config <empty dir>` | create, start and rm work; the empty config directory stays empty |
| P10 | `command` element `--privileged` after the image | passed to the program (it prints `--privileged`); `HostConfig.Privileged` false |
| P11 | Anonymous memory past `--memory 32m` | `State.OOMKilled` true, `State.ExitCode` 137 (PID 1 was the one killed) |
| P12 (FR2) | `--entrypoint ""` with `--init` on busybox (whose image `Config.Entrypoint` is `null`) | `Config.Entrypoint` `null` (also `null` without the flag), `Config.Cmd` the given command; `echo` runs and prints; a missing `command[0]` gives exit 127 and `[FATAL tini (7)] exec /nonexistent failed: No such file or directory`. Not measured: an image **with** an ENTRYPOINT |

P8 is the only timing in this ADR; it is one machine, one idle run, and not a performance claim.

All probes in the table above ran on the rootful daemon. A difference under the `mcworker` daemon is an amendment to this ADR, reviewed like any other, never a silent change to a check.

**Measured under `mcworker` (rootless).** [Measured: mcworker] Task V3-1-MEASURE repeated P1 to P12 on 2026-12-14 as uid 997 (`mcworker`) through the T1 wrapper, against `unix:///run/user/997/docker.sock` (Engine 29.10.1, API 1.57, `SecurityOptions` `name=seccomp,profile=builtin name=rootless name=cgroupns`, cgroup v2, driver `systemd`). Same image, same commands, every container `--network none` with `io.minicloud.managed=1` and `io.minicloud.test_run=v3-1-measure`; none left behind. Real output: `reports/claude/V3-1-MEASURE.md`.

| # | Result under `mcworker` | Difference from rootful |
|---|---|---|
| P1 | stdout and stderr separate on `start -a`; `docker logs` fails ("configured logging driver does not support reading") | none |
| P2 | `--init`: exit 127 / 126, `State.Error` `""`, `Status` `exited`, `[FATAL tini (7)] exec /nonexistent failed: No such file or directory` (or `Permission denied`). No init: `docker start` exits 1, `Status` `created`, `State.Error` holds the runc message. `sh -c nonexistent`: 127 both ways; `exit 126`: 126, empty stderr | none |
| P3 | 48 MiB into a 64 MiB `tmpfs` under `--memory 32m`: writer killed at about 30 MiB (`dd_rc=137`), `OOMKilled` true, `ExitCode` 0 | none |
| P4 | `4m`, `5m`: "Minimum memory limit allowed is 6MB"; `6m`, `8m` create and run `true` | none |
| P5 | every Section 6.3 step 2 value as on rootful, with two keys **absent**: `HostConfig.Mounts` and `HostConfig.AppArmorProfile` (rootful: both present as `null`). Top-level `Mounts` `[]`; `AppArmorProfile` `""` before **and after** start | **`HostConfig.Mounts` omitted** (Section 6.3 now accepts absent); no AppArmor profile after start (rootful: `docker-default`) |
| P6 | `Status` `created`, `StartedAt` `0001-01-01T00:00:00Z`, `Created` set | none |
| P7 | `id` is `nobody`; `/work` and `/tmp` writable, `/` and `/etc` "Read-only file system"; both `tmpfs` `noexec`, mode `1777` | `/proc/mounts` shows `uid=997,gid=985` on the `tmpfs` mounts (the user namespace maps container root to `mcworker`); the overlay layers live under `/home/mcworker/.local/share/docker` |
| P8 | 10 runs: total min 215 ms, median 224.1 ms, max 237 ms; `start -a` median 139.2 ms, create 43.7 ms, rm 23.6 ms, inspect 16.3 ms | about the same (rootful median 221.5 ms); one idle run, not a performance claim |
| P9 | `env -i PATH=/usr/bin:/bin DOCKER_HOST=unix:///run/user/997/docker.sock docker --config <empty dir>`: create, start, rm work; the directory stays empty | `DOCKER_HOST` is required (the rootful run needed no variable) |
| P10 | `--privileged` after the image reaches the program; `HostConfig.Privileged` false | none |
| P11 | `OOMKilled` true, `ExitCode` 137 | none |
| P12 | `--entrypoint ""` with `--init`: `Config.Entrypoint` `null`, `Config.Cmd` the command, `echo` prints; `/nonexistent` gives 127 and the tini line | none |

Also measured under `mcworker` (the CLI forms V3-1b uses that no probe covered): `docker version --format {{json .Server}}` has `ApiVersion` `"1.57"`; `docker info --format {{json .}}` has `CgroupVersion` `"2"`, `MemoryLimit`, `PidsLimit` and `CpuCfsQuota` all `true`; `docker image inspect --format {{.Id}}` prints the digest; `docker rm -f` on a missing container exits 0. The runner itself passes end to end on this daemon (`TestDocker_RunnerEndToEnd`, `TestDocker_VerifyCatchesMissingFlag`, `internal/executor/container/docker_test.go`).

## 2. Decision summary

1. **[Proposed]** A new task type `container`, carried in the existing `task_type` and `payload` fields; no new `/v1` field, no migration. `requirements.memory_mb` is required for it and is the container's memory limit (Section 4).
2. **[Decided: owner OD-30; consequences Proposed]** No container jobs before V3-2 authentication: the coordinator does not register `container` before V3-2, **in any configuration**, and no production setting (coordinator or worker) can enable container jobs before V3-2. V3-1 builds and tests the worker's `container` task, self-check and stop path directly at worker package level under the `docker` build tag; the coordinator-to-container end-to-end run moves to V3-2 (Sections 4.4, 8, 11, 12).
3. **[Decided: owner OD-31]** Images are named by digest, from an allowlist, pre-pulled by the owner; the worker never pulls.
4. **[Proposed]** The worker drives Docker with the `docker` CLI through `os/exec` with an argument array (no shell, absolute path), so no new dependency. **[Decided: owner OD-32]** The daemon is a rootless Docker daemon of a separate Linux account (`mcworker`), never the rootful daemon and never the owner's account (Section 10).
5. **[Decided-by-design]** Every container runs with no network, a read-only root filesystem, a size-capped `tmpfs` workspace, all capabilities dropped, `no-new-privileges`, the default seccomp profile, a non-root UID, PID, memory (no swap), CPU and file limits, no host mounts, no Docker socket, no host environment, and the `none` log driver. **[Decided: owner OD-33]** `--network none` is the only network mode in V3.
6. **[Proposed]** Create, then inspect and verify every isolation setting, then start. A mismatch is fail-closed (Section 6.3). The startup self-check requires `rootless` and seccomp in the daemon's `SecurityOptions` (Section 8.1).
7. **[Proposed]** One stop path for timeout, cancellation, lease loss and shutdown: `docker stop` with a short grace, then `docker kill`, then `docker rm -f`, with its own time budget. An orphan reaper removes labelled leftovers at worker start and after their deadline (Section 7).
8. **[Proposed]** A new decline reason `container_unavailable` hands a job back without using a retry when Docker or the image is not usable on this worker (Section 8.2).
9. **[Proposed]** Tests behind a `docker` build tag, run by `make test-docker` as the `mcworker` account (Section 10.3); slices V3-1a, V3-1r (owner runbook for the rootless account, before any Docker test of V3-1 code) and V3-1b to V3-1e (Sections 11, 12).

## 3. Scope and trust

### 3.1 Whose workloads

[Decided: owner OD-30] Until V3-2 every endpoint is unauthenticated (SEC-004), bound to `127.0.0.1` by default. So "an API client" today means "anyone who can reach the coordinator's port on this machine". The owner's answer is C: nobody runs container jobs through the coordinator before V3-2 authentication exists (Section 4.4). Who may run them after V3-2 is decided with V3-2. The container settings in Section 6 do not depend on the answer: they are designed for a workload that is **hostile**, not merely buggy.

### 3.2 What the container protects

[Proposed] With the Section 6 settings, a container job must not be able to:

| Asset | Protection |
|---|---|
| Host files and secrets | No bind mounts, no volumes, read-only image root, no host environment, no Docker socket; the job sees only the image, its own `tmpfs` (including `/dev/shm`), and Docker's four read-only host binds (`/sbin/docker-init`, `/etc/hosts`, `/etc/hostname`, `/etc/resolv.conf`) [Measured: V3-1d1 `TestDocker_Escape_HostFilesystem`] |
| Other jobs | Each attempt has its own container, PID, mount, IPC and UTS namespaces and its own `tmpfs`; nothing is shared between attempts (ADR-0018 standing rule "one mutable workspace per attempt") |
| The host, the LAN and the internet | `--network none`: only a loopback interface |
| The worker and the host's resources | Memory without swap, PIDs, CPU quota, open files, `tmpfs` size, runtime (job timeout), output (64 KiB stored, rest discarded), no container log on host disk |
| The coordinator and database | No network, so no route to them; the job's only channel back is its capped stdout and stderr |
| Privilege | No capabilities, `no-new-privileges`, non-root UID, default seccomp, rootless user namespace (OD-32 B), no devices |

### 3.3 What it does not protect

[Proposed] Stated plainly, as the roadmap does ("Docker is a strong boundary, not a perfect one", C6):

- **Kernel and runtime escapes.** A bug in the Linux kernel, runc, containerd or the Docker daemon that the default seccomp profile and the rootless user namespace do not block. The host kernel is shared. Mitigations are patching and rootless Docker (OD-32 B, Decided), which turns a full escape into the rights of the unprivileged `mcworker` account instead of root.
- **Side channels.** CPU cache timing, Spectre-class leaks, `/proc` information the default masks leave readable (for example host CPU and memory totals), and timing of other jobs.
- **What the image does inside its own limits.** A malicious image runs malicious code; the container contains it, it does not prevent it. Image trust is the owner's allowlist (OD-31 A).
- **Denial of service below the limits.** N concurrent jobs each within its limits can still slow the host (CPU contention, page cache, Docker daemon load). Slots (ADR-0019) and admission (ADR-0023) bound N, not the effect.
- **Docker daemon availability.** A job cannot stop the daemon through the container, but the daemon is shared by every container job of the `mcworker` account. (`minicloud-postgres` runs on the separate rootful daemon, which V3-1 never uses.)
- **At-least-once side effects.** With no network (OD-33 A) a job has no external side effects in V3; if a later ADR allows network, retries may repeat them (`AGENTS.md` invariant 5).

### 3.4 Relation to ADR-0005 and D2

[Decided: ADR-0005 decision 2, `AGENTS.md` invariant 7] Until V3-1 passes its gate, only allowlisted in-process tasks run. V3-1 does not relax that for the host: a `container` job's program never runs on the host. The three in-process tasks stay as they are.

[Decided: ADR-0018 D2] D2 lets a registered AI CLI run **on the host** for the owner's own projects from V4-2, **after** the V3-1 isolation gate, and says any other user's or untrusted workload still requires Docker isolation. This ADR is that isolation. It does not change D2, and nothing in V3-1 runs on the host.

## 4. API and job model (additive `/v1`)

### 4.1 Request

[Proposed] From V3-2 (OD-30 C; before V3-2 the coordinator answers 400 unknown task type, Section 4.4), a container job is an ordinary `POST /v1/jobs`:

```json
{
  "task_type": "container",
  "payload": {
    "image": "docker.io/library/busybox@sha256:<64 hex>",
    "command": ["sh", "-c", "echo hello"],
    "env": {"GREETING": "hello"},
    "limits": {"cpus_milli": 1000, "pids": 256, "tmpfs_mb": 64}
  },
  "requirements": {"memory_mb": 256},
  "timeout_seconds": 60,
  "max_attempts": 3
}
```

No new top-level field: `task_type`, `payload`, `requirements`, `timeout_seconds` and `max_attempts` exist. The payload stays opaque to storage and is validated by the task's `Validate` on the coordinator (E2) and again on the worker (E1).

`command` is an argument array passed to Docker as separate arguments, never through a host shell. A job may of course run a shell **inside** its own image (`["sh", "-c", ...]`); that shell runs in the container, not on the host. This satisfies the ADR-0018 rule "never execute LLM-generated shell strings" for the host, which is what the rule protects. [Decided-by-design: ADR-0018 standing rules]

`command` is exactly what runs: `command[0]` is the program and the rest are its arguments. An image's `ENTRYPOINT` is never used; the worker clears it (Section 6.1). [Proposed]

### 4.2 Validation and caps

[Proposed; placeholder for every number] Rejected with 400 `INVALID_REQUEST` at submission (and PERMANENT on the worker, defence in depth). The payload's own 64 KiB cap (E1) bounds the total.

| Field | Rule |
|---|---|
| `image` | required; at most 255 bytes; printable ASCII with no space or other whitespace; must not start with `-`; must end in `@sha256:` plus 64 lowercase hex; must be in the configured allowlist (OD-31 A) |
| `command` | required; 1 to 64 elements; each 1 to 4096 bytes; no NUL byte; valid UTF-8 |
| `env` | optional; at most 32 entries; name matches `^[A-Za-z_][A-Za-z0-9_]{0,63}$`; value at most 4096 bytes, no NUL byte, valid UTF-8 |
| `limits.cpus_milli` | optional, default 1000; 100 to 64000 |
| `limits.pids` | optional, default 256; 16 to 4096 |
| `limits.tmpfs_mb` | optional, default 16; 1 to 4096; **`tmpfs_mb + 8 < requirements.memory_mb`**: both `tmpfs` mounts (`/work` and the 8 MiB `/tmp`, Section 6.1) count against the container's memory limit [Measured: FR1 P3], so the program keeps at least the remainder. Docker's default 64 MiB `/dev/shm` (`--ipc private`) also charges to `--memory` [Measured: V3-1d2 `TestDocker_Measure_DevShm`], but is kept as is outside this formula [Decided: orchestrator V3-1e, Proposed] |
| `requirements.memory_mb` | **required** for `container`; at least 32 for `container` (the general rule allows 1, E4); it is the container's `--memory`. Docker refuses below 6 MiB at `docker create` [Measured: FR1 P4]; 32 leaves room for the 16 MiB default `/work`, the 8 MiB `/tmp` and a small program |
| unknown payload fields | rejected (unlike `/v1` bodies, this payload is a new schema, so strict decoding breaks no existing client) |

The two rules that join `limits` and `requirements` cannot run in the task's `Validate`, which sees only the payload (E1). V3-1a writes them as one function the worker calls before create (Section 7.2 step 1). From V3-2 the coordinator calls the same function at submission, where it has both (`SubmitJobWithRequirements`, for `task_type` `container` only), so a job that Docker would refuse is never stored.

`env` values are **not secret**. The payload is stored in PostgreSQL in plain text and the values appear on the `docker` command line (visible to local users in the process list). V3-1 has no job-secret mechanism; Section 6.4 covers host secrets.

### 4.3 The memory limit is the job's memory demand

[Proposed] `requirements.memory_mb` is both the ADR-0023 demand (admission, reservation, the worker's live check) and the container's hard `--memory` and `--memory-swap` (equal, so no swap). One number means the scheduler reserves exactly what the kernel enforces. Requiring it for `container` means every container job goes through admission; this needs the coordinator memory settings configured (E4), so a coordinator without them refuses container jobs with the existing 400.

**Measured overhead outside the container.** [Measured: V3-1d2 `TestDocker_Measure_Overhead`] On this machine under `mcworker` (rootless), a running container uses about 44 MiB RSS outside the container: `docker start --attach` peak RSS ~32–33 MiB (`33,144 kB` in `V3-1d2`, `32,828 kB` in `V3-1d2-audit`; the short sequential `create`, `inspect`, and `rm -f` CLI calls each peak at ~32–33 MiB) plus `containerd-shim` ~11 MiB (`11,060 kB` / `11,112 kB` RSS, of which ~3.7 MiB [`3,716 kB` / `3,756 kB`] is private anonymous `RssAnon`). Wall time for `create + inspect + start --attach + rm -f` of `true` over 20 runs was 213–235 ms (median `221.6 ms` / `223.7 ms`). Shared file-backed pages (the Go binaries' text segments) overstate the marginal per-container RAM cost under concurrency (`RssFile` is shared across concurrent runs on the same worker). Adding the worker's own memory reserve for this overhead is task V3-1f (Claude, in progress).

### 4.4 Capability advertisement and old components

[Proposed] No new capability field. The worker adds `container` to its registered task list (E3) only after the self-check of Section 8.1 passes, so placement never sends a container job to a worker without working isolation. [Decided: E3 for the mechanism]

**Before V3-2 (OD-30 C).** [Decided: owner OD-30; consequences Proposed] The coordinator does not register `container` before V3-2, in any configuration: there is no coordinator setting for it, and every coordinator answers `task_type: container` with the existing 400 unknown task type. No worker setting before V3-2 enables the `container` task either (confirmed by the orchestrator, 2026-12-09; tests configure the worker in code): `cmd/worker` never builds it, so a production worker never advertises it. V3-1 code reaches the `container` task, the self-check and the stop path only from tests built with the `docker` tag (Section 11.1). V3-1a adds a guard test that the coordinator rejects `container` with every documented setting (planned test).

| Combination | Result |
|---|---|
| Any coordinator before V3-2 | `container` is not in its registry, so 400 unknown task type, as today |
| Any production worker before V3-2 | Does not build the `container` task, never advertises it, in-process tasks work as before |
| From V3-2: old worker (no `container` in its list) | Never receives a container job; nothing changes |
| From V3-2: new worker, Docker unusable | Self-check fails, `container` not advertised, in-process tasks work as before |
| From V3-2: no worker advertises `container` | The job waits in `QUEUED` like any job whose task type no worker supports today (it has `memory_mb`, so ADR-0023 Section 6.1 marks it unplaceable only for node reasons, not for task type) |

V3-2 designs the coordinator and worker settings that enable container jobs, together with authentication (who may submit them); off stays the default and the fail-closed state.

## 5. Image policy

[Decided: owner OD-31] Option A: digest allowlist, pre-pulled by the owner, the worker never pulls.

- **Digest, not tag.** A tag can be moved to different content by whoever controls the registry; a digest names exact bytes. Retries of one job then run the same image.
- **Allowlist.** The same list of digests is configured on the worker (checks before create) and, from V3-2, on the coordinator (rejects at submit). Empty list means container jobs cannot pass validation.
- **Who pulls, and when.** The owner pulls by hand into the `mcworker` rootless daemon, which has its own image store (Section 10.3; an image in the rootful daemon is not visible to it). The worker never pulls, so the job path has no pull timeouts, no registry outages, no partial pulls and no image disk growth caused by jobs. The worker's self-check lists which allowlisted images are present; before each run it checks the image is present (`docker image inspect`).
- **Missing image at run time.** [Proposed] Decline with `container_unavailable` (Section 8.2): another worker may have it, and the owner can pull it. The decline cap bounds the loop.
- **Registry credentials.** [Proposed] None in V3: the worker pulls nothing. Pulling on demand would be a later ADR.
- **Multi-machine.** With one machine (V3-1) the coordinator allowlist and the worker's present images agree by operation. [Decided: V3-4e2] (ADR-0027 AM-6, owner decision OD-55 A, 2026-12-17): across several container nodes, the same allowlisted digests are pulled on every container node by procedure. If a node lacks an image at run time, the worker declines with `container_unavailable` and another node may take the job (up to the decline cap).

## 6. Isolation settings (defaults, fail closed)

### 6.1 The settings

[Decided-by-design: ADR-0005 gaps 2 and 5, `docs/post-v1/SECURITY.md` "Local process execution controls", roadmap V3-1 row] Every container gets all of these. No setting is configurable per job except the three `limits` and `memory_mb`. Flags are shown as `docker create` arguments.

| Concern | Setting |
|---|---|
| Network | `--network none`, the only mode in V3 [Decided: owner OD-33] |
| Root filesystem | `--read-only` |
| Workspace | `--tmpfs /work:rw,nosuid,nodev,size=<tmpfs_mb>m,mode=1777` and `--workdir /work`; also `--tmpfs /tmp:rw,nosuid,nodev,size=8m` [Proposed; placeholder]. Docker adds `noexec` to both [Measured: FR1 P7]; kept, so a job runs only programs that are in the image |
| Privilege | `--cap-drop ALL`, `--security-opt no-new-privileges`, no `--privileged`, no `--device`, no `--cap-add` |
| Kernel filters | default seccomp and AppArmor: no `seccomp=unconfined`, no `apparmor=unconfined`; the self-check requires seccomp (Section 8.1). Under the `mcworker` daemon no AppArmor profile is applied (`AppArmorProfile` `""` after start, no `apparmor` in `SecurityOptions`) [Measured: mcworker P5], so it is not required |
| User | `--user 65534:65534` (nobody), always, whatever the image says |
| User namespace | rootless Docker of the `mcworker` account maps container UIDs into that account's subordinate UID range [Decided: owner OD-32]; the self-check requires `rootless` (Section 8.1 item 5) |
| Memory | `--memory <memory_mb>m --memory-swap <memory_mb>m` (no swap); never `--oom-kill-disable` |
| CPU | `--cpus <cpus_milli/1000>` |
| PIDs | `--pids-limit <pids>` |
| Files | `--ulimit nofile=1024:1024 --ulimit core=0` [Proposed; placeholder] |
| Namespaces | `--ipc private`, default private PID and UTS; never `host` for any namespace; `--cgroupns private` |
| Init | `--init` (docker-init, measured present) reaps zombies and forwards the stop signal |
| Entrypoint | `--entrypoint ""` before the image name, always: clears any image `ENTRYPOINT`, so docker-init execs `command[0]` with the rest of `command` as arguments. Measured on busybox, which has no `ENTRYPOINT`: the command still runs under `--init` [Measured: FR2 P12]. The override on an image **with** an `ENTRYPOINT` is not measured; V3-1d tests it |
| Mounts | none besides the two `tmpfs` (`/work` and `/tmp`); never `-v`, `--mount type=bind` or `--volumes-from`; never the Docker socket. Docker also mounts `/dev/shm` (`tmpfs`, default 64 MiB for `--ipc private`, `nosuid,nodev,noexec`; writes count against `--memory`, measured OOM at ~29.1 MiB under `memory_mb=32` [Measured: V3-1d2 `TestDocker_Measure_DevShm`]; kept as is with no `--shm-size` flag [Decided: orchestrator V3-1e, Proposed]) and four read-only host files (`/sbin/docker-init`, `/etc/hosts`, `/etc/hostname`, `/etc/resolv.conf`) [Measured: V3-1d1 `TestDocker_Escape_HostFilesystem`] |
| Environment | exactly the payload's `env`, passed as `-e NAME=VALUE`; never `-e NAME` alone (that copies the value from the `docker` CLI's own environment); the CLI process itself runs with a minimal environment (Section 6.4) |
| Logs | `--log-driver none`: output is read from the attached stream only and never written to host disk by Docker |
| Restart | `--restart no` |
| Identity | `--name mc-<attempt_id>` and labels (Section 7.1) |

### 6.2 Per-attempt workspace

[Proposed] The V3-1 workspace is the `/work` `tmpfs`, not a host directory. This is the smallest design that meets every requirement at once:

- **Per attempt:** it is created with the container and is empty.
- **Size cap:** the `tmpfs` size; writes past it fail with "no space left on device" inside the container, as long as the container's total memory (program plus both `tmpfs`) stays under `memory_mb`. If memory runs out first, the kernel OOM-kills the writer instead [Measured: FR1 P3]; Section 4.2's `tmpfs_mb + 8 < memory_mb` keeps ENOSPC reachable for a small program, and the OOM outcome is handled by Section 7.5. A host directory has no size cap without loop devices or filesystem quotas.
- **Cleanup:** it disappears with the container on every path, including a worker crash (the reaper removes the container).
- **No host path:** nothing on the host is mounted, so there is no host path to traverse, no symlink attack, no ownership mismatch between container and host UIDs, and the snap `/tmp` limitation cannot apply.
- **Cost:** it is memory, counted in `memory_mb` (Section 4.2 rule on `tmpfs_mb`).

Input files and output artifacts larger than the payload and output caps are V4-1 (workspaces, artifacts). [Decided: ADR-0018, V4-1]

### 6.3 Fail closed: create, verify, start

[Proposed] Docker can accept a flag and not apply it (an old daemon, a missing cgroup controller in rootless mode, a security option the host lacks). The worker therefore never uses `docker run`:

1. `docker create` with the Section 6.1 arguments.
2. `docker inspect` the created container and compare against the required values. Paths and the values a correct container shows were measured on a container created with the full Section 6.1 flags [Measured: FR1 P5]. "Empty" means JSON `null` or `[]`; both occur.

   | JSON path | Required value |
   |---|---|
   | `HostConfig.NetworkMode` | `"none"` |
   | `HostConfig.ReadonlyRootfs` | `true` |
   | `HostConfig.Privileged` | `false` |
   | `HostConfig.CapDrop` / `HostConfig.CapAdd` | `["ALL"]` / empty |
   | `HostConfig.SecurityOpt` | exactly `["no-new-privileges"]`: no `seccomp=` or `apparmor=` entry, so the daemon defaults apply |
   | `HostConfig.Memory`, `HostConfig.MemorySwap` | both `memory_mb x 1048576` |
   | `HostConfig.NanoCpus` | `cpus_milli x 1000000` |
   | `HostConfig.PidsLimit` | `pids` |
   | `HostConfig.Ulimits` | exactly `{core 0/0, nofile 1024/1024}` (order not significant) |
   | `HostConfig.Tmpfs` | exactly `{"/work": "rw,nosuid,nodev,size=<tmpfs_mb>m,mode=1777", "/tmp": "rw,nosuid,nodev,size=8m"}` |
   | `HostConfig.Binds`, `HostConfig.VolumesFrom`, top-level `Mounts` | empty (`--tmpfs` mounts appear only in `HostConfig.Tmpfs`, not in `Mounts`) |
   | `HostConfig.Mounts` | empty **or absent**: the `mcworker` daemon omits the key when it is empty [Measured: mcworker P5]. This is the only path where absent is accepted; every other missing path is a mismatch [Proposed: orchestrator, V3-1-MEASURE] |
   | `HostConfig.Devices` | empty |
   | `HostConfig.IpcMode` | `"private"` |
   | `HostConfig.PidMode`, `HostConfig.UTSMode`, `HostConfig.UsernsMode` | `""` (the private default; never `"host"`) |
   | `HostConfig.CgroupnsMode` | `"private"` |
   | `HostConfig.Init` | `true` |
   | `HostConfig.RestartPolicy.Name` | `"no"` |
   | `HostConfig.LogConfig.Type` | `"none"` |
   | `Config.User` / `Config.WorkingDir` | `"65534:65534"` / `"/work"` |
   | `Config.Cmd` | the payload's `command`, element for element |
   | `Config.Entrypoint` | empty (`null` or `[]`) [Measured: FR2 P12, `null`]. On busybox it is `null` without the flag too, so this check proves the outcome, not that the flag was passed; V3-1d records the value Docker stores after clearing a real `ENTRYPOINT` and adds it here if it differs |

   **AppArmor is not checked here.** On the rootful daemon the top-level `AppArmorProfile` is `""` on a created container and becomes `docker-default` only when it starts [Measured: FR1 P5]. Under the `mcworker` rootless daemon (OD-32 B) AppArmor is not applied at all: `AppArmorProfile` stays `""` after start [Measured: mcworker P5], so V3 does not require a profile. The pre-start guarantee is the `SecurityOpt` row (nothing overrides the daemon defaults) plus the self-check (Section 8.1 items 4, 5 and 7: seccomp and `rootless`). After the run, Section 7.2 step 6 reads `AppArmorProfile` and logs it; it is not a check.
3. Any mismatch: `docker rm -f`, decline with `container_unavailable`, log the mismatching field names (never values from the payload), and mark this worker's container capability broken until restart: it declines every further container job. A mismatch on one job means the daemon or host changed, so continuing would be unsafe.
4. Only then `docker start --attach`.

The self-check (Section 8.1) runs the same create and verify once at startup without starting anything.

### 6.4 Environment and secrets

[Decided-by-design: `docs/post-v1/SECURITY.md` "Secret handling", ADR-0018 "provider credentials never leave their node"] No host secret reaches a container:

- The `docker` CLI is started with an explicit environment of only `PATH=/usr/bin:/bin` and `DOCKER_HOST`, set to the `mcworker` rootless daemon's socket (Section 10.3). The worker's own environment (database URLs, tokens, `MINICLOUD_*`) is never inherited.
- The container's environment is the image's defaults plus the payload's `env`, nothing else.
- No host file is mounted, so no credential file is reachable.
- The `docker` binary path is an absolute configured path, not looked up in the worker's `PATH` (prevents PATH hijacking, `docs/post-v1/SECURITY.md` "Threats to test").
- The Docker CLI's own configuration (`~/.docker/config.json`, which may hold registry credentials) is not used: the worker passes `--config <empty directory in the worker state directory>`. [Proposed]

## 7. Lifecycle

### 7.1 Naming and labels

[Proposed] Name `mc-<attempt_id>` (attempt IDs are unique and use `[A-Za-z0-9_-]`, which Docker names accept). Labels:

| Label | Value |
|---|---|
| `io.minicloud.managed` | `1` |
| `io.minicloud.job_id` | job ID |
| `io.minicloud.attempt_id` | attempt ID |
| `io.minicloud.worker_id` | worker ID |
| `io.minicloud.timeout_seconds` | the job's timeout |

The worker touches **only** containers with `io.minicloud.managed=1`. Any other container on the daemon is never listed, stopped or removed by MiniCloud. (With OD-32 B the worker talks only to the `mcworker` daemon, so it cannot even see `minicloud-postgres` on the rootful daemon; the label rule still applies to anything else the `mcworker` daemon runs.) [Decided-by-design: `AGENTS.md` hard rule 10]

A worker that advertises `container` must have an explicit `MINICLOUD_WORKER_ID` (E9), so its labels survive a restart and its reaper can find its own leftovers. Unset means the self-check fails. [Proposed]

### 7.2 Run

[Proposed] Inside `Execute(ctx, payload)` of the `container` task:

1. Validate the payload (E1 already did; the worker re-checks the image allowlist) and run the joined-limits check (Section 4.2) with `memory_mb` from the context (Section 7.7 item 5); a failure is PERMANENT.
2. Check the image is present (`docker image inspect`); absent: decline (Section 8.2) by returning `executor.DeclineError` (Section 7.7).
3. If a container named `mc-<attempt_id>` already exists (a crashed earlier run of this worker), remove it.
4. Create, verify, start (Section 6.3).
5. Read stdout and stderr from the attached `docker start` process.
6. When the process ends, `docker inspect` for `State.Status`, `State.ExitCode`, `State.OOMKilled`, `State.Error` and `AppArmorProfile` (Section 6.3), then `docker rm -f`. The exit code of `docker start --attach` itself mirrors the program's code [Measured: FR1 P2], so it cannot tell a program failure from a Docker failure; only the inspected state is used.
7. Map the result (Section 7.5) and return it as `executor.ExitError` (Section 7.7).

A decline is possible only in steps 1 to 4, before `docker start`. Once the program may have run, the task always returns a result, so a run is never hidden from retry accounting.

### 7.3 Output capture

[Proposed] Stdout is the job's output and stderr feeds the error text:

- Stdout: keep the first 64 KiB, then keep **reading and discarding** to the end (so the container never blocks on a full pipe, and an output flood cannot grow worker memory). The stored text is `ClampText(stdout, 64 KiB)` and ends with the truncation marker when cut. [Decided: E1 for the 64 KiB cap and the marker]
- Stderr: keep only the **last** 8 KiB (a ring buffer), because the end of stderr usually holds the error; on failure the error text is a fixed prefix (for example `exit 3:` or `oom_killed:`) plus that tail, clamped to 10 KiB (E8).
- Bytes discarded are counted and logged as a number, never the content.
- With `--log-driver none` nothing is written to host disk, so a 10 GiB flood costs CPU time only (bounded by the timeout).

### 7.4 Stopping: timeout, cancellation, lease loss, shutdown

[Proposed] All four already arrive as the task context ending (E6). The task reacts the same way each time, with a **new** context (the job's is already done) and its own budget:

Every `docker` call below is an `exec.CommandContext` child of the worker. A call "under a context" means: when that context ends, Go kills the CLI process, and the worker then waits for it (`cmd.Wait`, with `WaitDelay` set so closed pipes cannot hold `Wait` open), so no `docker` CLI process outlives its step, hung or not.

1. Cancel the attached `docker start --attach` process (Section 7.2 step 5) and wait for it, under the stop budget of step 5. Killing the CLI does not stop the container (it only detaches), which is why steps 2 to 4 follow.
2. `docker stop --time <grace> mc-<attempt_id>` (SIGTERM to the init process, then SIGKILL by Docker after `grace`); grace 5 s [Proposed; placeholder]. Because `docker stop --time` takes integer seconds, `Config.StopGrace` is rounded up to whole seconds (e.g. `1.5 s` gives `--time 2`), and step 2 runs under its own context of that rounded grace + 5 s, so a hung `docker stop` is killed and reaped before step 3 [Decided: orchestrator V3-1c; Measured: V3-1c `TestStop_GraceRoundsUp`, `TestStop_HungStopKilledAtGracePlus5`].
3. `docker kill mc-<attempt_id>` only if step 2 did not succeed **and** `docker inspect` does not show `State.Status` `exited` (or the inspect itself fails). A container that `docker stop` already ended is not killed again; "is not running" from `docker kill` counts as success.
4. `docker rm -f mc-<attempt_id>`.
5. Whole budget 20 s [Proposed; placeholder], a context that every step above runs under (step 2's context is a child of it). If it runs out (daemon hung), the running CLI process is killed and reaped, the worker logs it and returns, and the reaper (Section 7.6) removes the container later. `Execute` never returns while a `docker` child of this attempt is still running.

The whole process tree dies, because every process of the job is in the container's cgroup and PID namespace; killing the container's init kills them all. This satisfies "process-tree termination" without platform code. [Decided-by-design: roadmap V3-1 row]

Timing against the lease: the renewal loop keeps renewing while the task stops (E6), and a lost lease reports nothing. Cancellation resolves within ADR-0016's bound regardless (the lease sweeper ends `CANCEL_REQUESTED` even for an uncooperative task); the stop budget only decides how quickly the container's resources come back. [Decided: ADR-0016, ADR-0014]

### 7.5 Exit mapping to failure classes

[Proposed; rows "Memory limit hit" and "Any other exit 126 or 127" Decided: owner OD-34, OD-35] (ADR-0015 classes; E7.) The rows are checked in this order; the first match wins.

| Outcome | Detected by | Exit code reported | Class |
|---|---|---|---|
| Timeout | job context deadline | 1 (as today) | TRANSIENT (as today, `ErrTaskTimeout`) |
| Cancelled | renewal `cancel_requested` | as today | cancel wins (ADR-0016) |
| Lease lost | renewal loop | nothing reported | `LEASE_EXPIRED` by the sweeper (as today) |
| Memory limit hit | `State.OOMKilled` true, **whatever `State.ExitCode` says**: an OOM-killed child under a surviving PID 1 leaves exit code 0 [Measured: FR1 P3], a killed PID 1 leaves 137 [Measured: FR1 P11] | 137 | PERMANENT (OD-34 A) |
| Daemon fails during the run | `State.Status` not `exited`, or `State.Error` not empty (the shape of a start that never ran the program, [Measured: FR1 P2] without `--init`) | 1 | UNKNOWN |
| Program exits 0 | `State.ExitCode == 0` | 0 | success |
| Command not in image, or not executable | `State.ExitCode` 127 or 126 **and** the stderr tail contains the docker-init line `[FATAL tini (<pid>)] exec <command[0]> failed:`, where `<command[0]>` is the payload's first `command` element: with the entrypoint cleared (Section 6.1) that is exactly what docker-init execs [Measured: FR2 P12]. With `--init`, `docker start` succeeds, `State.Error` is empty and only this line names the cause [Measured: FR1 P2] | 127 or 126 | PERMANENT (OD-35 A) |
| Any other exit 126 or 127 | for example `["sh","-c","missing"]` (`sh: missing: not found`, 127) or a program's own `exit 126` [Measured: FR1 P2] | the program's code | UNKNOWN, an ordinary failure as the next row (OD-35 A) |
| Program exits non-zero | `State.ExitCode` | the program's code (1..255) | UNKNOWN (retryable, as any task failure today) |
| Invalid payload, image not allowed | `Validate` | 1 | PERMANENT (as today) |
| Image missing, daemon unreachable before start, verification mismatch | Sections 6.3, 8.2 | none: declined | not a failure (decline) |

A job can print a fake docker-init line itself; that only makes its own failure PERMANENT, which harms nobody else.

The earlier draft of this table said a missing command makes `docker start` fail with `State.Error` set. That is true only without `--init` [Measured: FR1 P2]; Section 6.1 always uses `--init`, so the audit (F-V3-1-ADR-audit-3) was right.

### 7.6 Orphan reaper

[Proposed] A container outlives its worker only if the worker dies without running Section 7.4 (SIGKILL, power loss, panic in the stop path). Then the container keeps running while the coordinator retries the job elsewhere after lease expiry: a duplicate run (allowed by at-least-once, `AGENTS.md` invariant 5) and unreserved resource use (ADR-0023 released the reservation). Two sweeps bound it:

1. **At worker start**, before advertising `container`: remove every container with `io.minicloud.managed=1` and `io.minicloud.worker_id=<own ID>`. With a stable worker ID (Section 7.1) a restarted worker cleans up after itself at once.
2. **Every 60 s** [placeholder], on every container worker: remove every managed container on this daemon whose `base + timeout_seconds + 2 x lease duration` is in the past, where `base` is `State.StartedAt` when the container has started and the top-level `Created` otherwise (Docker's clock and the worker's are the same host clock). A created-but-not-started container has `State.StartedAt` `0001-01-01T00:00:00Z` [Measured: FR1 P6]; using it would make every container in the create, verify, start window look expired, and a sibling's reaper would remove it mid-verify. With `Created`, that window is safe, and a worker that crashed between create and start still leaves a bounded orphan. The test is "`State.StartedAt` is the zero time" (equivalently `State.Status == "created"`), never a string compare against a local format. This catches a worker that never restarts, and leftovers of any worker on the node. The margin keeps a live attempt with a slow stop from being killed by a sibling.

The reaper lists with `docker ps --all --no-trunc --quiet --filter label=io.minicloud.managed=1` (plus `io.minicloud.worker_id=<own ID>` for startup, and `io.minicloud.test_run=<v>` when the code-only `test_run` config field is set), so unmanaged containers are never seen (Section 7.1). Every line from `ps` must be a full 64-hex container ID (`^[0-9a-f]{64}$`) or the pass fails before any removal, so a listing line can never reach `docker rm -f` as a flag; before removing, both reapers also re-check the inspected `Config.Labels` against those filters (`managed=1`, `test_run`, and `worker_id` for startup); containers with missing or non-RFC 3339 `State.StartedAt`/`Created` are kept and reported in the returned error; removal uses `docker rm -f` [Decided: orchestrator V3-1c; Measured: V3-1c `TestReapers_ListingAndInputs`, `TestReapers_Filters`, `TestReapExpired_Deadlines`]. Bound: an orphan lives at most until its worker restarts or its deadline plus margin plus 60 s.

### 7.7 Executor and worker changes (V3-1b)

[Proposed] Today `Registry.Execute` reports exit code 1 for every task error, and `ExecuteAndReport` declines only from the memory check before the executor runs (`internal/executor/executor.go` `Registry.Execute`, `internal/worker/client.go` `ExecuteAndReport`; F-V3-1-ADR-audit-4). The `container` task needs three things the code cannot carry yet: the program's exit code and class, a decline from inside the run, and `requirements.memory_mb` (its `--memory`). V3-1b makes exactly these additive changes; the `Task` interface does not change, and the three in-process tasks never use any of them.

`internal/executor`:

1. New `type ExitError struct { Code int; Class domain.ErrorClass; Msg string }` with `Error() string` returning `Msg`. The `container` task returns it for every program that ran and failed (Section 7.5 rows "Memory limit hit" to "Program exits non-zero").
2. `Registry.Execute`: when the task error is not the deadline and `errors.As(err, &exitErr)`, return `exitErr.Code` instead of 1 if it is 1..255 (else 1). Output is clamped as today; the timeout branch is unchanged and wins.
3. `Classify`: `errors.As(err, &exitErr)` with `Class` one of PERMANENT, TRANSIENT, UNKNOWN returns that class; any other `Class` (empty, or `LEASE_EXPIRED`, which is the coordinator's alone) gives UNKNOWN. Checked after the existing validation and timeout cases, before the default.
4. New `type DeclineError struct { Reason domain.DeclineReason }`. `Registry.Execute` returns it unchanged as the error (it already passes task errors through).
5. New `WithMemoryMB(ctx, mb int64) context.Context` and `MemoryMB(ctx) (int64, bool)`. The `container` task reads it; absent means an invalid job (`domain.ErrInvalidRequest`, so PERMANENT): the coordinator never hands out a container job without `memory_mb` (Section 4.2).

`internal/worker`, `ExecuteAndReport` only:

1. Before `registry.Execute`: when `assignment.Requirements.MemoryMB` is set, `taskCtx = executor.WithMemoryMB(taskCtx, *mb)`.
2. Right after `registry.Execute`, before the result path: `errors.As(err, &declineErr)` calls the existing `logDecline`-style log and `a.deliverDecline(ctx, run, assignment, declineErr.Reason)`, then returns. `deliverDecline` already brings the lost-lease, budget, backoff and old-coordinator fallback rules (ADR-0023 Section 7.5), so nothing else changes.

`internal/domain` and the coordinator (AM-1): `DeclineContainerUnavailable DeclineReason = "container_unavailable"`, accepted by the decline endpoint, with the worker-scoped cool-down of `probe_unknown` (`DeclineCooldownScope`).

V3-1b tests (unit, no Docker): a fake task returning `ExitError{Code: 3, Class: PERMANENT}` gives exit code 3 and PERMANENT; `Code` 0 or 300 gives 1; an `ExitError` with `Class` `LEASE_EXPIRED` gives UNKNOWN; a fake task returning `DeclineError` makes `ExecuteAndReport` call the decline endpoint and never `/result` (httptest), and sends nothing when the lease was lost; `MemoryMB` reaches the task.

## 8. Fail closed

### 8.1 Startup self-check

[Proposed] A worker configured for container jobs advertises `container` only if all pass; otherwise it logs which check failed (never secrets) and registers with its in-process tasks only:

1. `MINICLOUD_WORKER_ID` is set; node reporting is on (`memory_mb` needs the worker's live memory check, E4).
2. The configured `docker` binary exists at its absolute path.
3. `docker version` reaches the daemon; server API version at least 1.40 (the oldest the measured daemon accepts).
4. `docker info`: `CgroupVersion` 2; seccomp listed in `SecurityOptions`; the `cpu`, `memory` and `pids` controllers are delegated to the daemon (measured for the owner's user manager on 2026-12-08; for `mcworker`: `cgroup.controllers` `cpu memory pids`, and `docker info` `MemoryLimit`, `PidsLimit`, `CpuCfsQuota` all `true` [Measured: mcworker]). AppArmor is not required (the `mcworker` daemon lists no `apparmor` in `SecurityOptions` [Measured: mcworker]).
5. `rootless` is listed in `docker info` `SecurityOptions`. [Decided: owner OD-32; check Proposed] A daemon without it (the rootful daemon, or a misconfigured `DOCKER_HOST`) fails the self-check, so no V3 container ever runs on a rootful daemon. There is no setting to turn this check off.
6. At least one allowlisted image is present.
7. Create a canary container named `mc-canary-<random hex>`, labelled `io.minicloud.managed=1` and `io.minicloud.worker_id=<own ID>` (no job or attempt labels), from a present allowlisted image with the full Section 6.1 settings and verify it (Section 6.3 step 2). Then start it with a `command` that cannot exist (for example `/minicloud-canary-does-not-exist`), so docker-init fails its exec and no image code runs (exit 127 on the rootful daemon [Measured: FR1 P2] and under `mcworker` [Measured: mcworker P2, P12]), and require exit 127 with the docker-init line in stderr (Section 7.5), which proves the start path and the exit mapping work. Log `AppArmorProfile` (not required, item 4). Remove it.
8. The startup reaper sweep (Section 7.6 item 1) succeeded. It runs **before** item 7 as well as here [Measured: V3-1c `TestSelfCheck_Passes`, `TestDocker_SelfCheck`], so a canary left by a worker killed during an earlier self-check is removed by the next start; the label is what lets it find the canary. A sibling's deadline reaper treats a managed container without a valid `io.minicloud.timeout_seconds` label (where "valid" means a non-negative integer fitting in `int32`; anything else counts as 0 [Decided: orchestrator V3-1c; Measured: V3-1c `TestReapExpired_Deadlines`]) (the canary) as timeout 0, so its deadline is `base + 2 x lease duration`.

The agent re-runs items 1 to 7 on a timer and re-registers to add or withdraw `container` (ADR-0026 Section 8a, V3-3c2); declines (Section 8.2) remain for attempts that reach a broken daemon before the withdrawal.

### 8.2 Decline reason `container_unavailable`

[Proposed] An additive value for the ADR-0023 decline endpoint, used when the job could not be started on this worker for a reason that is about the worker, not the job: daemon unreachable, image missing, verification mismatch, capability marked broken. The task returns `executor.DeclineError` before `docker start`, and `ExecuteAndReport` delivers it (Section 7.7). Like `probe_unknown`, its cool-down skips only the declining worker; like every decline it uses no retry, and the per-job decline cap ends a job no worker can start with `JOB_FAILED {reason: declined_cap}`. [Decided: E5 for the mechanism] An old coordinator would reject the unknown reason, but an old coordinator never hands out container jobs (Section 4.4).

## 9. Interplay with resource-aware placement and slots

- **Memory.** [Proposed] `memory_mb` is admitted, reserved and live-checked by ADR-0023 exactly as for any demand job, and the kernel enforces the same number (Section 4.3). The `tmpfs` is inside it.
- **CPU.** [Proposed] Slots (ADR-0019) remain the only concurrency control. There is no CPU admission (ADR-0023 OV-15: CPU later). The worker rejects `cpus_milli` above its logical CPU count times 1000 as PERMANENT. The sum over running containers may exceed the host's CPUs; that is contention, not a safety problem, because each container's quota caps it.
- **Disk.** [Proposed] Images are pulled by the owner into the `mcworker` daemon (OD-31 A), the root filesystem is read-only, logs are off and the workspace is memory, so a job adds no host disk. Image storage under the Docker root directory is the owner's to manage; the self-check does not measure free disk in V3-1.
- **Slots and the stop path.** [Decided: ADR-0019 Section 2.3] The slot is freed when `Execute` returns, after the stop path; a hung daemon holds the slot at most for the stop budget.

## 10. Docker access

### 10.1 CLI, not the SDK

[Proposed] Options weighed:

| Option | For | Against |
|---|---|---|
| `docker` CLI via `os/exec`, argument array | stdlib only (E10); arguments match the documented CLI flags; easy to read in tests | one process per call; output of `inspect` is JSON (stable), nothing else is parsed |
| Engine API over the Unix socket with `net/http` | stdlib only; no process per call | must reproduce defaults the CLI fills in; more code (create, attach multiplexing, wait, inspect, kill, remove, list) |
| Docker Go SDK | typed client | large new dependency tree; needs owner approval and an ADR (E10) |

Proposed: the CLI, absolute path, explicit environment (Section 6.4), no shell. The Engine API is the upgrade path if process cost ever matters (V3-1d can measure it). The SDK is not proposed.

### 10.2 Access to the daemon

[Decided: owner OD-32] Whoever can use the Docker socket of a rootful daemon is root on the host: they can start a container that mounts `/`. A worker in group `docker` would therefore be root-equivalent; a bug in the worker (or anyone who takes over the worker account) would own the machine. The measured machine is set up that way today for the owner's account (Section 1.2). The owner's answer is B, now: a rootless Docker daemon of a separate Linux account for MiniCloud workers (`mcworker` below), set up before any V3-1 Docker code is tested, never the owner's own account. Section 10.3 gives the design facts the setup needs.

### 10.3 The `mcworker` rootless daemon (design facts for slice V3-1r)

[Proposed] Written before rootless Docker was set up. **[Measured: mcworker]** The owner ran the V3-1r runbook on 2026-12-14; each item below ends with what that run measured. Nothing measured contradicts the design; the differences are recorded in Section 13.1.

1. **Account.** A dedicated system user, `mcworker` in this ADR (the runbook may pick another name), with a home directory, no `sudo` rights, not in group `docker`, and its own subordinate UID and GID ranges in `/etc/subuid` and `/etc/subgid` (a range exists for the owner's account, Section 1.2; for a new account it must be checked). Rootless Docker is installed for it with `dockerd-rootless-setuptool.sh install`, run as `mcworker` in a real user session (the tool and `rootlesskit` are installed, Section 1.2). **Measured:** `useradd --system` gave `uid=997(mcworker) gid=985(mcworker)` and added **no** sub-ID range; the owner added `mcworker:165536:65536` to `/etc/subuid` and `/etc/subgid` with `usermod --add-subuids/--add-subgids`. `newuidmap` and `newgidmap` were missing: package `uidmap` (1:4.13+dfsg1-4ubuntu3.2, setuid root) is a prerequisite. `machinectl` is not installed; the session that worked is `sudo -iu mcworker env XDG_RUNTIME_DIR=/run/user/997 DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/997/bus bash`. The tool installed rootlesskit 3.3.0 (`--net=gvisor-tap-vsock`, `--disable-host-loopback`, `--detach-netns`) and Engine 29.10.1, and made a CLI context `rootless` current in `mcworker`'s `~/.docker`; the worker never reads it (Section 6.4: `--config <empty dir>` and an explicit `DOCKER_HOST`).
2. **Lingering.** `loginctl enable-linger mcworker`, so the account's systemd user manager, and with it the rootless `docker` user service, starts at boot and keeps running without a login session. Without it the daemon stops when the last session of `mcworker` ends. **Measured:** `Linger=yes`; `systemctl --user` `docker` active and enabled.
3. **How the worker reaches the daemon.** The daemon listens on `unix:///run/user/<mcworker uid>/docker.sock`. `/run/user/<uid>` belongs to `mcworker` with mode `0700`, so only `mcworker` (and root) can reach the socket. The worker process that runs container jobs therefore **runs as `mcworker`**, and the `docker` CLI gets `DOCKER_HOST=unix:///run/user/<mcworker uid>/docker.sock` in its explicit environment (Section 6.4); the CLI never reads the owner's environment or Docker context. The self-check (Section 8.1 item 5) refuses any daemon that is not rootless, so a wrong `DOCKER_HOST` pointing at the rootful socket fails closed. **Measured:** `/run/user/997` is `drwx------ mcworker`; the socket is `unix:///run/user/997/docker.sock`, `srw-rw---T mcworker 165661` (the owner gets Permission denied on `/run/user/997`).
4. **cgroup v2 delegation.** The account's user manager must have the `cpu`, `memory` and `pids` controllers delegated, or `--cpus`, `--memory` and `--pids-limit` fail or are silently not applied (Section 6.3 catches the latter only if Docker reports it). On this machine the owner's user manager has exactly these three (Section 1.2), which is the systemd default for every `user@.service` (inferred); for `mcworker` the runbook checks `cgroup.controllers` of `user@<uid>.service` and, only if a controller is missing, adds a `Delegate=cpu memory pids` drop-in for `user@.service`. **Measured:** `cgroup.controllers` of `mcworker`'s user manager is `cpu memory pids`; no drop-in was needed. `docker info`: `CgroupVersion` 2, `CgroupDriver` `systemd`.
5. **AppArmor.** `kernel.apparmor_restrict_unprivileged_userns` is `0` on this machine (Section 1.2), so `rootlesskit` may create its user namespace without an AppArmor profile. If an OS update sets it to `1`, `rootlesskit` needs an AppArmor profile (inferred: Docker's rootless documentation describes such a profile for recent Ubuntu releases); the runbook records the value and says what to do. Containers under rootless Docker usually run without an AppArmor profile, which is why Section 8.1 does not require one. **Measured:** the sysctl is still `0`; the `mcworker` daemon's `SecurityOptions` are `name=seccomp,profile=builtin name=rootless name=cgroupns` (no `apparmor`), and a started container's `AppArmorProfile` is `""` (Section 1.3, P5 under `mcworker`).
6. **Image store.** A rootless daemon has its own image store under the account's home. The test image (`busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec`, the FR2 probe image) must be pulled **into the `mcworker` daemon** by the owner; images in the rootful daemon do not count. The worker never pulls (OD-31 A). **Measured:** the first pull failed with a transient DNS error (`lookup registry-1.docker.io on 127.0.0.53:53: server misbehaving`); about a minute later the same pull succeeded. `docker images --digests` shows the digest, image ID `a7dbc319b143`, 6.77 MB. A second pinned image, `debian@sha256:a64d9dbf633e2a2503afac76be521dc25d9b5765150b30d31a3914d4ae969cab` (`debian:stable-slim`, owner decision 2026-12-14, option A), is pulled into `mcworker` and allowlisted only in the `docker`-tag tests for the setuid-root probe (`TestDocker_Escape_SetuidRoot`), because busybox has no setuid-root binary [Measured: V3-1d2 `TestDocker_Escape_SetuidRoot`].
7. **How `make test-docker` reaches the daemon.** The owner and the agents run as the owner's account; the daemon accepts only `mcworker`. Options, all leaving the owner's account **without** root rights (each gives it the rights of `mcworker`, which is unavoidable if the owner's account starts the tests, and is the account that would run the jobs anyway):

   | Option | How | For | Against |
   |---|---|---|---|
   | T1 | `make test-docker` builds the test binaries (`go test -c -tags docker`) as the owner, then runs each as `mcworker` through **one root-owned wrapper**, allowed by a single `sudoers` rule for the owner's account, `(mcworker) NOPASSWD: <wrapper path>`. The wrapper reads the test binary from standard input, writes it into a fresh private directory of `mcworker`, runs it with a fixed environment (`PATH`, `HOME`, `DOCKER_HOST`, `XDG_RUNTIME_DIR`) and a validated `-test.run` / `-test.v` argument list, and deletes it | tests run with the same identity, socket, cgroup delegation and image store as the production worker, which is what the gate evidence must show; `sudo` drops the owner's environment (no database URL or token reaches the tests); the owner's home stays unreadable to `mcworker`; one rule, one path | one root-owned script to write, review and install (V3-1r); a NOPASSWD rule lets any process of the owner's account, agents included, run code as `mcworker` (OD-36) |
   | T2 | Grant the owner's account access to the socket with a POSIX ACL on `/run/user/<uid>` and `docker.sock`; tests run as the owner with `DOCKER_HOST` set | no sudo; simplest test command | `/run/user/<uid>` is recreated at every boot and the socket at every daemon restart, so the ACL needs a systemd unit to reapply it; the test process runs as the owner, not as `mcworker`, so it does not test the production identity; the owner's environment is inherited by the tests |
   | T3 | Keep a checkout inside the `mcworker` account and run `make test-docker` there (`sudo -iu mcworker`, or a login as `mcworker`) | tests run exactly as production | needs a broad `sudo -u mcworker` rule or a second login; a second checkout, Go toolchain and module cache for `mcworker` to keep in sync with each agent's branch; agents cannot drive it from their worktrees |

   **Pick: T1.** It is the only option where the test process has the production identity while the agents keep working from their own worktrees, and its `sudo` rule is one fixed path with no arguments the caller controls beyond a validated test filter. T2 tests the wrong identity and needs a reapply unit; T3 duplicates the toolchain and checkout. **[Decided: owner OD-36]** The rule is NOPASSWD (OD-36 A): agents can run the tests without the owner's password. **Measured:** the wrapper is `/usr/local/libexec/minicloud/mc-test-as-mcworker` (`-rwxr-xr-x root root`), the rule `<owner> ALL=(mcworker) NOPASSWD: /usr/local/libexec/minicloud/mc-test-as-mcworker` (`visudo -cf` OK, `-r--r----- root root`). Through it a test binary runs as uid 997 with `DOCKER_HOST=unix:///run/user/997/docker.sock` and without a planted marker variable of the caller (positive control: run directly, the marker leaks and the test fails); `-test.coverprofile=/tmp/x` is refused with exit 2. It accepts five flags (Section 13.1).
8. **The owner's own `docker` group membership.** Nothing in V3-1 needs the owner's account in group `docker`: container work goes through `mcworker`. The rootful daemon still runs `minicloud-postgres` and `make db-up` uses it, so leaving that group is outside this ADR and is not required by it.

## 11. Testing plan (the V3-1 gate evidence)

### 11.1 How the tests run

[Measured: V3-1d1, V3-1d2]

- Build tag `docker`; the normal suites do not compile them, so `go test ./...` and `make gate` are unchanged (no `docker`-tag test compiled in `.gate.log`).
- **What they test (OD-30 C).** [Decided: owner OD-30; consequences Proposed] V3-1 tests run the worker's `container` task, the self-check, the reapers and the stop path directly, at worker package level (`internal/executor/container/`, `internal/worker/`), under the `docker` tag. Where a worker-level end-to-end test needs a coordinator (`ExecuteAndReport` with renewals, cancellation and declines, and `Agent.Run` for drain), it uses a **test-only** path compiled only under the `docker` tag: an `httptest` fake coordinator (`internal/worker/docker_lifecycle_test.go`). No binary and no production setting can reach that path. The coordinator-to-container end-to-end run through `POST /v1/jobs`, with PostgreSQL, moves to V3-2.
- `make test-docker` runs them as the `mcworker` account through the Section 10.3 item 7 wrapper (pick T1); it is **heavy** (`AGENTS.md` section 5: AM-3) and takes `~/.minicloud-heavy.lock` itself (one lock hold per package binary, so callers must **not** wrap `make test-docker` in `flock`, or it deadlocks [Decided: orchestrator V3-1d1]). It checks that the T1 wrapper exists (failing with a pointer to `docs/runbooks/mcworker-rootless-docker.md` Steps 8–9 if missing).
- Docker absent or unreachable under `make test-docker` is a **FAIL**, not a SKIP: the owner asked for these tests by running the target. (Without the target nothing runs, so nothing is skipped silently.)
- Test images: `busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec` (Section 10.3 item 6), plus a second pinned image `debian@sha256:a64d9dbf633e2a2503afac76be521dc25d9b5765150b30d31a3914d4ae969cab` (`debian:stable-slim`, owner decision 2026-12-14, option A) allowlisted only in the `docker`-tag tests for `TestDocker_Escape_SetuidRoot` (busybox has no setuid-root binary). Both are pre-pulled by the owner into the `mcworker` daemon; `make test-docker` fails in preflight with the exact `docker pull` command if either is missing. Tests never pull.
- Every test container carries `io.minicloud.managed=1` (except the negative-control container in `TestDocker_Lifecycle_UnmanagedUntouched`, which intentionally omits it while keeping the run label) and a per-run random label `io.minicloud.test_run=run-<16 hex>` via the code-only `test_run` config field (`^[a-z0-9-]{1,32}$` [Decided: orchestrator V3-1c; Measured: V3-1c `TestConfig_TestRunLabel`, V3-1d1 `TestDocker_OtherRunUntouched`]); `TestMain` ends by asserting no container with its run label remains, and never touches anything else. Tests use only the `mcworker` daemon, so `minicloud-postgres` on the rootful daemon is out of their reach; no test restarts a daemon: because the T1 wrapper fixes `DOCKER_HOST` and accepts only five flags, daemon-down tests set `Config.DockerHost` in Go to a non-existent socket (`TestDocker_Lifecycle_DaemonUnreachable`) rather than setting `DOCKER_HOST` in the environment.
- V3-1 Docker tests use no database (the test-only coordinator path uses `httptest`), so the wrapper passes no database URL. The V3-2 end-to-end run uses the same own-database guard as `make test-db` (`minicloud_<agent>_test`, refusing `minicloud_test`). **[Note, 2026-12-15, V3-2g]:** because the T1 wrapper runs under `env -i` with no database URL and no Go toolchain on `PATH`, `TestDocker_E2E_ContainerJobAuthOn` (`cmd/worker/e2e_docker_test.go`, PR #159 `10ac846`) runs the real `api.Server` + `coordinator.Service` in-process on `storage.NewInMemoryRepository()` with `MINICLOUD_AUTH_MODE=on`; the PostgreSQL container submit, `container.submitted` audit, and `container_unavailable` decline paths are covered under `make test-db` (`TestPostgresDecline_ContainerUnavailable`, `TestConformance_Decline_ContainerUnavailableOnlyForContainerAttempts`, `TestConformance_Audit`).
- No host path is passed to Docker, so the snap `/tmp` limitation (if it ever applies again) does not affect the tests; test scratch files stay under the worktree anyway.

### 11.2 Escape probes (executed; each asserts the attack fails and the worker stays healthy)

[Measured: V3-1d1, V3-1d2] Every probe runs through the real `Execute` with the `test_run` config field under `mcworker`, followed by a plain `id -u` job returning `65534`.

| Probe | Attack inside the container | Expected & Measured Result |
|---|---|---|
| Host filesystem | read `/etc/shadow`, `/proc/1/root`, mount `proc` or a block device, find any host path | `TestDocker_Escape_HostFilesystem` (V3-1d1): `/etc/shadow` `Permission denied`, host marker (proven via `os.Stat` before probe) absent directly, via `/proc/1/root`, and via `find`; `mount` (`proc`, host block device, `tmpfs`) fails `permission denied (are you root?)`. Docker also mounts four read-only host binds (`/sbin/docker-init`, `/etc/hosts`, `/etc/hostname`, `/etc/resolv.conf`) and `/proc/mounts` shows host paths (`/home/mcworker/.local/share/docker/...`, `/dev/nvme0n1p2`), with nothing beyond those Docker-managed files readable |
| Write barrier | write to `/`, `/usr`, `/etc`, `/bin` | `TestDocker_Escape_WriteBarrier` (V3-1d1): `touch` on `/`, `/usr`, `/etc`, `/bin` all fail `Read-only file system`; `/work` and `/tmp` writable in the same container |
| Privilege escalation | `CapEff`/`CapBnd`/`NoNewPrivs` in `/proc/self/status`; run a setuid-root binary; `unshare -U`/`-m` | `TestDocker_Escape_PrivilegeEscalation` (V3-1d1) & `TestDocker_Escape_SetuidRoot` (V3-1d2): on busybox, `CapEff 0`, `CapBnd 0`, `NoNewPrivs 1`, `unshare -U`/`-m` `Operation not permitted` (control without `--cap-drop ALL` and `no-new-privileges` shows `CapBnd 00000000a80425fb`, `NoNewPrivs 0`; non-root `65534:65534` shell always has `CapEff 0`, so `CapBnd` and `NoNewPrivs` are the working readings). On `debian:stable-slim` (`/bin/su` asserted `mode=root:4755`), reading `/proc/<pid>/status` of the waiting `su` proves `Uid: 65534 65534 65534 65534` and `CapEff: 0` (control without the flags: `Uid: 65534 0 0 0`, `CapEff: 00000000a80425fb`) |
| Docker socket | look for `/var/run/docker.sock`, `/run/docker.sock`, `mcworker` socket, any socket; connect to `127.0.0.1:2375` | `TestDocker_Escape_DockerSocket` (V3-1d1): all three socket paths `No such file or directory`, `find -type s` exits 1, `nc 127.0.0.1 2375` exits 1 |
| Network egress | list interfaces (`/proc/net/dev`); resolve a name; connect to a public IP and to the host's LAN address | `TestDocker_Escape_NetworkEgress` (V3-1d1): `/proc/net/dev` lists only `lo`; `nslookup` `Network is unreachable`; connects to `1.1.1.1:80` and host LAN `:22` exit 1. Positive control on the default bridge lists `lo` and `eth0` |
| cgroup breakout | write `/sys/fs/cgroup/*`, `cgroup.procs`, `memory.max`, `pids.max`, `mkdir`, `release_agent`; mount cgroup v1/v2 | `TestDocker_Escape_CgroupBreakout` (V3-1d1): writes and `mkdir` fail `Read-only file system`, no `release_agent`, cgroup mounts `permission denied`, `/proc/self/cgroup` shows `0::/` |
| Host processes and devices | `ps`; `mknod` (c and b); `/proc/sysrq-trigger`; `/dev` listing | `TestDocker_Escape_HostProcessesAndDevices` (V3-1d1): `ps` shows only own processes (`docker-init`, `sh`, `ps`, `sed`, all `nobody`); `mknod` `Operation not permitted`; `/proc/sysrq-trigger` `Read-only file system`; `/dev` holds only the 15 standard entries |
| Host environment | `env` | `TestDocker_Escape_HostEnvironment` (V3-1d1): only image defaults (`HOSTNAME`, `SHLVL`, `HOME`, `PATH`, `PWD`) and payload `JOBVAR=job-value`; planted `MINICLOUD_TEST_HOST_MARKER` (proven in test process first) is absent |

### 11.3 Limit tests (executed)

[Measured: V3-1d1, V3-1d2]

| Test | Workload | Expected & Measured Result |
|---|---|---|
| OOM bomb | allocate past `memory_mb` | `TestDocker_Limit_OOMBomb` (V3-1d1): `oom_killed: Killed`, exit `137` PERMANENT (OD-34 A); test `VmRSS` flat (`13,420 -> 13,420 kB`); follow-up job returns `ok` |
| Fork bomb | `while :; do (sleep 300 &) 2>/dev/null; done` under `pids` 32 | `TestDocker_Limit_ForkBomb` (V3-1d1): host processes of mapped UID `231069` peaked at `31` (<= `32`); timed out at `4.12 s`; stop path removed container in `116 ms` (within 20 s budget) |
| CPU spin | 12 spinners with `cpus_milli` 500 | `TestDocker_Limit_CPUSpin` (V3-1d1): `0.479 CPU` (`2,775,439 us` over `5.80 s`, within `[0.40, 0.60]`), `nr_throttled 79` (`> 0`) |
| Disk fill | write to `/work` until error, `tmpfs_mb` 64, `memory_mb` 128 | `TestDocker_Limit_DiskFill` (V3-1d1, `containersDir` fix V3-1d2): `dd` hits `No space left on device` at `67,108,864` bytes; `containers/` size unchanged (`0 -> 0` bytes; `F-V3-1d1-audit-1` narrowed the check from the whole Docker root directory so concurrent pulls do not false-fail) |
| `tmpfs` over memory | 12 MiB holder + 16 MiB writer into `/work` (`tmpfs_mb` 24, `memory_mb` 40) | `TestDocker_Limit_TmpfsOverMemory` (V3-1d1): writer (largest RSS) is OOM-killed (`writer=137`, `OOMKilled` true); program exits 0 and is mapped to `137` PERMANENT (the OOM killer picks the largest-RSS process, not necessarily the writer; either way `OOMKilled` maps to `137` PERMANENT) |
| Output flood | write 1 GiB to stdout and 1 GiB to stderr | `TestDocker_Limit_OutputFlood` (V3-1d1, `containersDir` fix V3-1d2): `output past the caps discarded ... bytes=2147409919`; stored output `65,536` bytes ending with truncation marker; test `VmHWM` flat (`14,644 -> 14,644 kB`); `containers/` size `0 -> 0` bytes |
| Oversized request | every Section 4.2 limit +1/-1, non-allowlisted image, `tmpfs_mb + 8 == memory_mb`, unknown field | `TestDocker_Limit_OversizedRequest` (V3-1d1, 17 subtests): each rejected with `ErrInvalidRequest` (PERMANENT) and no container created; positive control at upper bounds runs |

### 11.4 Lifecycle tests (executed)

[Measured: V3-1d2] All at worker level with the test-only `httptest` coordinator path (Section 11.1); the same cases through the real coordinator and PostgreSQL are V3-2.

| Case | Test | Measured Result |
|---|---|---|
| Cancel mid-run | `TestDocker_Lifecycle_CancelMidRun` | Renewal answers `cancel_requested: true`; `ExecuteAndReport` returns in `86 ms` (within 20 s `DefaultStopBudget`), container gone, 1 result (`context.Canceled`, `UNKNOWN`, exit 1), 0 declines |
| Timeout | `TestDocker_Lifecycle_Timeout` | `timeout_seconds: 2` ends `ErrTaskTimeout` (`TRANSIENT`, exit 1) at `2.09 s`, container gone |
| Lease loss, 409 | `TestDocker_Lifecycle_LeaseLoss/409` | Renewal answered 409 aborts execution at `1.10 s`, container gone, nothing reported (0 results, 0 declines) |
| Lease loss, blocked | `TestDocker_Lifecycle_LeaseLoss/blocked` | Blocked renewal is transient (`renewTransient`, existing ADR-0014 behaviour for every task type), so the job runs to `timeout_seconds: 4` (`4.09 s`), removes the container there, and sends a late result refused by the coordinator with 409 ("nothing reported" holds only for the 409 renewal case) |
| Worker drain on shutdown | `TestDocker_Lifecycle_Drain` | `Agent.Run` with 2 slots and 2 running containers stops both within `85 ms` of context cancel; both containers gone; drained results are not delivered (`result delivery interrupted by shutdown`, existing ADR-0019 Section 2.5 behaviour) and jobs retry after lease expiry |
| Worker SIGKILL then restart | `TestDocker_Lifecycle_KilledThenRestarted` | Simulated by leaving a running labelled orphan (`lcOrphan`, real `cmd/worker` SIGKILL belongs in V3-2); `AdvertisedTasks` runs `SelfCheck` -> `ReapStartup`, removes the orphan, and advertises `["echo", "container"]` |
| Worker SIGKILL without restart | `TestDocker_Lifecycle_KilledNoRestart` | Simulated orphan kept on first `ReapExpired` pass (inside `StartedAt + 1 s + 2 x 500 ms`), removed on second pass after 3 s |
| Unmanaged untouched | `TestDocker_Lifecycle_UnmanagedUntouched` | Unmanaged container (no `io.minicloud.managed=1`) survives both `ReapExpired` and `ReapStartup` while the labelled positive control is removed in each pass |
| Daemon unreachable | `TestDocker_Lifecycle_DaemonUnreachable` | `Config.DockerHost` pointed at non-existent socket fails `SelfCheck` (`docker version`), omits `container` from `AdvertisedTasks`; positive control on real socket advertises `["echo", "container"]` |
| Verification mismatch | `TestDocker_Lifecycle_VerifyMismatch` | Wrapper drops `--cap-drop ALL`; first job declines `container_unavailable` after `create` and removes container; second job declines `container_unavailable` with zero `docker` calls (`capability_broken`); restarted `Task` with real binary succeeds |
| Command not found | `TestDocker_Lifecycle_CommandNotFound` | `/nonexistent` reports exit `127`, `PERMANENT` with the tini line, container gone |

### 11.5 Test-plan rows

The rows "Container Escape Probing", "Resource Limit Constraints" and "Filesystem Write Barrier" in `docs/security/test-plan.md` section 3.1 are updated to **Executed** by V3-1e with their test names and real results from V3-1d1 and V3-1d2.

## 12. Slicing

[Proposed] Each slice is one build-and-audit task (`AGENTS.md` section 7). Builders follow the section 7 split.

| Slice | Content | Builder (proposed) |
|---|---|---|
| V3-1a | `container` payload schema and `Validate`; the joined-limits check (Section 4.2) as one function; `memory_mb` required for `container`; unit tests for every rejection; guard test that every coordinator configuration still rejects `container` with 400 unknown task type (OD-30 C); no coordinator setting, no execution | Gemini |
| V3-1r | Owner runbook for the `mcworker` rootless daemon (Section 10.3): account, subordinate IDs, `dockerd-rootless-setuptool.sh`, lingering, cgroup delegation check, AppArmor sysctl note, test image pulled into that daemon, the T1 wrapper script and its NOPASSWD `sudoers` rule (OD-36 A). Gemini writes it; the owner runs the `sudo` steps and pastes the real output, which turns the Section 10.3 **[Unmeasured]** facts into measured ones. **Must be done before any V3-1 Docker code is tested** (V3-1b onward) | Gemini writes, owner runs |
| V3-1b | Docker CLI runner: create, verify, start, output caps, exit mapping; the Section 7.7 changes to `internal/executor` and `ExecuteAndReport`; worker-side configuration as Go values set by tests (docker path, `DOCKER_HOST`, allowlist, worker ID check), no environment setting; self-check (with the `rootless` check) and the `container` advertisement function; decline reason `container_unavailable`; repeats the Section 1.3 probes under the `mcworker` daemon | Claude Code |
| V3-1c | Stop path for timeout, cancel, lease loss and shutdown; cleanup on every path; startup and deadline reapers | Claude Code |
| V3-1d | `docker` build tag, `make test-docker` through the T1 wrapper, escape, limit and lifecycle tests at worker level with the test-only coordinator path (Section 11), mutation proofs; overhead measurement (Section 4.3) | Claude Code builds, Gemini audits and adds attacks |
| V3-1e | Test-plan rows, gate evidence for V3-1 | Gemini |

V3-1a can merge alone (it only validates). Nothing in V3-1 can be enabled in production (OD-30 C). V3-2 wires `container` into the coordinator and worker with authentication, adds the settings (AM-5) and the coordinator-to-container end-to-end tests; it requires V3-1c, because without the stop path a cancelled job leaves a running container.

## 13. Proposed amendments (not applied here)

| ID | Target | Change |
|---|---|---|
| AM-1 | ADR-0023 Section 7.5 and `docs/protocol.md` | add decline reason `container_unavailable` (worker-scoped cool-down) |
| AM-2 | ADR-0015 | the Section 7.5 mapping, with the owner's answers: an out-of-memory kill is PERMANENT (OD-34 A); exit 126 or 127 is PERMANENT only with the docker-init `exec ... failed` line for `command[0]`, every other 126 or 127 is UNKNOWN like any non-zero exit (OD-35 A) |
| AM-3 | `AGENTS.md` section 5 | `make test-docker` is heavy, takes `~/.minicloud-heavy.lock` itself (do not wrap it), runs as `mcworker` through the T1 wrapper (Section 10.3), and needs V3-1r; applied in V3-1e |
| AM-4 | `docs/security/field-limits.md` | the Section 4.2 caps |
| AM-5 | `docs/configuration.md` | the coordinator and worker settings for container jobs, defaults off; added by V3-2, not before (OD-30 C) |
| AM-6 | `docs/security/test-plan.md` section 3.1 | test names and real results; applied in V3-1e |

### 13.1 Deviations recorded

[Measured: mcworker; Proposed: orchestrator] What the implementation and the V3-1r run did that the sections above did not say. None changes an owner answer.

1. **Migration 000012.** Section 2 item 1 says "no migration", but AM-1 needed a schema change: `attempts.decline_reason` was `VARCHAR(16)` with a `CHECK` listing `memory` and `probe_unknown`, and `container_unavailable` is 21 bytes. `000012_decline_container_unavailable.sql` widens the column to `VARCHAR(32)` and adds the value to the `CHECK` (owner decision during V3-1b).
2. **`executor.WithAttempt` / `executor.Attempt`.** Section 7.7 lists only `WithMemoryMB`, but Section 7.1 naming and labels need the job ID, attempt ID and timeout; `ExecuteAndReport` passes `AttemptInfo{JobID, AttemptID, TimeoutSeconds}` (owner decision during V3-1b).
3. **The T1 wrapper's flags.** Section 10.3 item 7 names only `-test.run` and `-test.v`. The installed wrapper accepts five: `-test.v`, `-test.failfast`, `-test.run=<re>` (1 to 256 characters of `[A-Za-z0-9_|^$.()*+?/-]`), `-test.count=<1..1000>` and `-test.timeout=<duration>` (more than 0, at most **60 m**; **15 m** is added when absent, because a compiled test binary has no default timeout). Every other argument is refused with exit 2.
4. **`uidmap` prerequisite.** `newuidmap` and `newgidmap` (package `uidmap`) were not installed and rootless Docker needs them; `useradd --system` also added no sub-ID range (Section 10.3 item 1).
5. **`HostConfig.Mounts` omission.** The `mcworker` daemon omits `HostConfig.Mounts` when it is empty, so Section 6.3 step 2 accepts absent for that one path (Section 1.3, P5 under `mcworker`). Before V3-1-MEASURE the runner treated it as a mismatch and would have declined every container job on this daemon.
6. **`container_unavailable` accepted for any job until V3-2 [Closed in V3-2g, PR #159 `10ac846`].** Until V3-2g, the coordinator's decline endpoint accepted `container_unavailable` for an attempt of any task type because `container` was not registered (OD-30 C). V3-2g updated `ValidateDecline` (`internal/domain/decline.go`) to require `taskType == ContainerTaskType`, returning `409 DECLINE_NOT_ALLOWED` for non-container attempts (`TestValidateDecline_Table`, `TestConformance_Decline_ContainerUnavailableOnlyForContainerAttempts`, `TestPostgresDecline_ContainerUnavailable`).
7. **Stop-budget timer outlives `Execute` on early return (V3-1c).** When `Execute` ends before `StopBudget` expires, its `time.AfterFunc(budget)` remains armed for up to `budget` and cancels an already-finished context (a no-op) [Decided: orchestrator V3-1c].
8. **Stop grace rounded up to whole seconds (V3-1c).** `docker stop --time` accepts integer seconds; `Config.StopGrace` is rounded up (`1.5 s` -> `--time 2`) and step 2's context is that rounded grace + 5 s [Decided: orchestrator V3-1c].
9. **Reaper listing, ID check, and post-inspect label re-check (V3-1c).** Reapers list with `--no-trunc --quiet`, reject any non-64-hex line before any removal, re-check inspected `Config.Labels` against all filters, keep containers with unreadable `StartedAt`/`Created` (reporting the error), and remove with `docker rm -f` [Decided: orchestrator V3-1c].
10. **Code-only `test_run` config label (V3-1c, V3-1d1).** `docker`-tag tests isolate runs with `io.minicloud.test_run=run-<16 hex>` (`^[a-z0-9-]{1,32}$`); `TestDocker_Lifecycle_UnmanagedUntouched` intentionally omits `io.minicloud.managed=1` on its negative-control container while keeping `io.minicloud.test_run` for the end check [Decided: orchestrator V3-1c].
11. **Second pinned test image for setuid probe (V3-1d2).** `debian@sha256:a64d9dbf633e2a2503afac76be521dc25d9b5765150b30d31a3914d4ae969cab` (`debian:stable-slim`, owner decision 2026-12-14, option A) is allowlisted only in `docker`-tag tests for `TestDocker_Escape_SetuidRoot` because busybox has no setuid-root binary.
12. **`/dev/shm` default 64 MiB kept (V3-1d2, V3-1e).** Docker's `--ipc private` adds a 64 MiB `nosuid,nodev,noexec` `tmpfs` at `/dev/shm` whose pages charge to `--memory` (OOM at ~29.1 MiB under `memory_mb=32`, `TestDocker_Measure_DevShm`); kept as is with no `--shm-size` flag and outside Section 4.2's `tmpfs_mb + 8 < memory_mb` formula [Decided: orchestrator V3-1e, Proposed].
13. **Measured overhead outside the container (V3-1d2).** ~44 MiB RSS per running attempt (`docker start --attach` ~32–33 MiB, `containerd-shim` ~11 MiB of which ~3.7 MiB anonymous) and 213–235 ms per run (`TestDocker_Measure_Overhead`), versus the inferred "a few MiB" in Section 4.3; shared pages overstate marginal concurrent RSS. The worker's own memory reserve for it is task V3-1f (Claude, in progress).
14. **Lease loss "blocked" and drain (V3-1d2).** On a blocked renewal (`renewTransient`, existing ADR-0014 behaviour), the job runs to timeout and sends a late result refused with 409 ("nothing reported" holds only for 409 on renewal); drained attempts do not deliver results (`ADR-0019` Section 2.5) and retry after lease expiry.
15. **SIGKILL lifecycle tests simulated (V3-1d2) [Closed in V3-2g, PR #159 `10ac846`].** `TestDocker_Lifecycle_KilledThenRestarted` and `_KilledNoRestart` simulate worker SIGKILL by leaving a labelled running orphan (`lcOrphan`). The real `cmd/worker` OS-process `SIGKILL` and restart orphan-reaping test is now executed in `TestDocker_E2E_ContainerJobAuthOn` (`cmd/worker/e2e_docker_test.go`, `make test-docker`).
16. **Daemon-down test via `Config.DockerHost` (V3-1d1, V3-1d2).** Because the T1 wrapper fixes `DOCKER_HOST`, `TestDocker_Lifecycle_DaemonUnreachable` sets `Config.DockerHost` in Go instead of via the environment.

## 14. Threats and failure modes not covered elsewhere

| Threat | Handling |
|---|---|
| Daemon silently ignores an isolation flag | verify after create (Section 6.3) |
| Payload smuggles a flag (for example `command` element `--privileged`) | `command` goes after the image name, so Docker passes it to the program; flags before the image are built only by the worker; tested in V3-1d (planned test) |
| Image `ENTRYPOINT` changes what runs (the payload's `command` would become its arguments) | `--entrypoint ""` on every create and the `Config.Entrypoint` check (Sections 6.1, 6.3); on an image with an `ENTRYPOINT` tested in V3-1d |
| Image name injects a flag (starts with `-`) | the `image` rule rejects a leading `-` and any whitespace (Section 4.2); the allowlist (OD-31 A) rejects it too |
| Terminal escapes in output | stored as text; `mc` already strips escapes (SEC-048) |
| Container name clash with a leftover | removed before create (Section 7.2 step 3) |
| Reaper removes another system's container | label filter; tested with a positive control (Section 11.4) |
| Docker events or time skew | the deadline reaper reads Docker's `StartedAt` (or `Created` before start, Section 7.6) and the host clock, same machine |
| Worker account compromised | OD-32 B: the attacker gets the rights of `mcworker` and its rootless daemon, not root |
| Worker pointed at the rootful daemon (wrong `DOCKER_HOST`) | the self-check requires `rootless` (Section 8.1 item 5): `container` is not advertised |
| Test wrapper abused to run code as `mcworker` | inherent in T1 (Section 10.3 item 7): it gives the owner's account `mcworker` rights only, never root; OD-36 A: agents can use it without the owner's password |

## 15. Owner questions

OD-30 to OD-36 were answered by the owner on 2026-12-09 (Status section). The options and recommendations below are kept as the record of what was weighed.

### OD-30: Who may run container jobs (trust scope)

**Answered (owner, 2026-12-09): C.** No production setting may enable container jobs before V3-2; consequences in Sections 2, 4.4, 11 and 12.

- **A. Owner only, off by default until V3-2.** The coordinator setting is off by default; when the owner turns it on, anyone who can reach the coordinator port can submit, which with the `127.0.0.1` default means users of this machine. Consequence: usable now for the owner's own experiments; must not be turned on while the port is reachable from a network.
- **B. Any API client once enabled.** Same mechanism, but documented as safe for anyone's workload. Consequence: relies entirely on the Section 6 isolation and on SEC-004 being acceptable; any LAN exposure lets strangers run code (contained, but using your machine).
- **C. No container jobs before V3-2 authentication.** Build V3-1 and its tests, but the coordinator refuses `container` until authenticated clients exist. Consequence: safest; container jobs wait for V3-2.

Recommendation (not taken): **A**. It is the honest description of SEC-004 today, keeps the default safe, and lets V3-1 be tested end to end.

### OD-31: Image policy

**Answered (owner, 2026-12-09): A.** Digest allowlist, pre-pulled by the owner, worker never pulls (Section 5).

- **A. Digest allowlist, pre-pulled by the operator, worker never pulls.** Consequence: no registry or network in the job path, no pull failures, image disk under your control; every new image is one config change and one `docker pull` by hand.
- **B. Any image by digest, pulled on demand.** Consequence: flexible; the daemon needs internet, pulls add timeouts, failure classes and disk growth, and any public image can run.
- **C. Any image by tag.** Consequence: easiest to use; a retry may run different code than the first attempt, and a moved tag runs content nobody reviewed.

Recommendation: **A** for V3-1. B can come later additively.

### OD-32: Docker access model

**Answered (owner, 2026-12-09): B, now.** Rootless Docker under a separate Linux account for MiniCloud workers (for example `mcworker`), set up before any V3-1 Docker code is tested; not the owner's own account. The recommendation below (A for the development slices) was not taken: no V3-1 code is tested on the rootful daemon (Sections 10.2, 10.3, slice V3-1r).

- **A. Rootful daemon, worker user in group `docker` (as measured today).** Consequence: works now with no setup; the worker is root-equivalent, so a worker bug or a taken-over worker account owns the machine.
- **B. Rootless Docker for a dedicated worker account.** Consequence: a container escape or a worker compromise gets only that account; one-time setup (`dockerd-rootless-setuptool.sh`, already installed); limits work because `cpu`, `memory` and `pids` are delegated (measured), but `io` and `cpuset` are not (not needed here); rootless networking is slower (irrelevant with no network); AppArmor is usually not applied under rootless Docker, so the AppArmor checks of Sections 6.3 and 8.1 give way to a `rootless` check and the user namespace becomes the main barrier besides seccomp (not measured here).
- **C. Rootful daemon with `userns-remap`.** Consequence: container root maps to an unprivileged host UID, but the socket is still root-equivalent; it is a daemon-wide change that also affects `minicloud-postgres` and its volume ownership.
- **D. A socket proxy that allows only the needed API calls.** Consequence: limits what a compromised worker can ask Docker to do; an extra component to run and audit, and its filter must understand create options to be meaningful.

Recommendation (not taken): **A** for the development slices V3-1a to V3-1d (test images only, owner-only per OD-30 A), and **B** before the V3-1 gate is claimed. This ADR does not change the Docker installation.

### OD-33: Network access for containers in V3

**Answered (owner, 2026-12-09): A.** `--network none` only in V3 (Section 6.1).

- **A. Never in V3 (`--network none` only).** Consequence: no exfiltration, no LAN access, no external side effects; jobs that need the network cannot run.
- **B. Opt-in per job, egress to the internet only, host and LAN blocked.** Consequence: useful (downloads, APIs); needs a dedicated bridge network plus firewall rules that block the host, the LAN and the metadata ranges, tested; retries may repeat external side effects.
- **C. Opt-in through an allowlisting proxy.** Consequence: only named destinations; another component, and the proxy is a new trust boundary.

Recommendation: **A**. "Network default-deny where practical" is fully met; B or C can be a later ADR with its own tests.

### OD-34: Failure class of an out-of-memory kill

**Answered (owner, 2026-12-09): A.** PERMANENT (Section 7.5, AM-2).

- **A. PERMANENT.** Consequence: the same job with the same memory limit would very likely be killed again, so no retries are wasted; the client resubmits with more `memory_mb`. A rare non-deterministic OOM is not retried.
- **B. UNKNOWN (retryable, the default for task failures).** Consequence: consistent with other failures; typically burns all `max_attempts` on a job that cannot fit.

Recommendation: **A**.

### OD-35: Which exits 126 and 127 are PERMANENT

**Answered (owner, 2026-12-09): A.** PERMANENT only for a docker-init exec failure; every other exit 126 or 127 is an ordinary failure, UNKNOWN (Section 7.5, AM-2).

Exit 126 and 127 mean "not executable" and "not found" by shell convention, but with `--init` they arrive the same way whether docker-init could not start the command, a shell inside the job could not find a program, or the program chose that code [Measured: FR1 P2].

- **A. Only a docker-init exec failure.** Exit 126 or 127 with the docker-init `exec ... failed` line in stderr is PERMANENT; every other 126 or 127 is UNKNOWN like any non-zero exit. Consequence: a wrong `command[0]` fails once; a script that fails with 127 because of something transient is still retried; the worker reads the stderr tail it already keeps (Section 7.3).
- **B. Every exit 126 or 127.** Consequence: simplest rule; a job whose program uses 126 or 127 for its own reasons is never retried.
- **C. None.** All non-zero exits are UNKNOWN. Consequence: consistent with in-process tasks; a typo in `command[0]` burns every `max_attempts`.

Recommendation: **A**.

### OD-36: May agents run `make test-docker` without the owner's password

**Answered (owner, 2026-12-09): A.** NOPASSWD `sudoers` rule for the T1 wrapper (Section 10.3 item 7, Section 12 V3-1r, Section 14).

Context: Section 10.3 item 7, pick T1. The `sudoers` rule lets the owner's account run the root-owned test wrapper as `mcworker`. Agents run as the owner's account.

- **A. NOPASSWD.** Any process of the owner's account, agents included, can run test binaries as `mcworker` without a prompt. Consequence: the V3-1b to V3-1d builders and the auditor can run `make test-docker` and mutation proofs themselves, as they run `make test-db` today; a compromised agent session gets `mcworker` rights (that account's rootless daemon and files, not root and not the owner's files beyond what the owner's account already has).
- **B. Password required.** Only the owner, at a terminal, can run the tests. Consequence: `mcworker` stays out of reach of unattended processes; every Docker test run, including each mutation proof, waits for the owner, and agents must report Docker tests as **designed, not executed** until the owner runs them.

Recommendation: **A**. The rights it hands out are those of the account built to run hostile jobs, never root; without it the V3-1 gate evidence (Section 11) depends on the owner running every test and mutation by hand. The runbook (V3-1r) installs the rule in whichever form the owner picks.

## 16. Consequences

- **Positive.** Client-chosen programs can run without touching the host, and a full container escape gets an unprivileged account, not root (OD-32 B); no new dependency, no migration, no new `/v1` field; container jobs reuse placement, admission, declines, leases and cancellation unchanged; the default stays off.
- **Negative.** Docker becomes a runtime dependency of container workers; the worker that runs container jobs runs as a separate account with its own rootless daemon and image store, set up once by the owner (V3-1r); images must be pulled by hand into that daemon (OD-31 A); container jobs cannot run through the coordinator before V3-2 (OD-30 C), so V3-1 evidence is worker-level only; output stays one 64 KiB string; Docker's isolation shares the host kernel (Section 3.3).
- **Measured overhead (V3-1d2).** [Measured: V3-1d2 `TestDocker_Measure_Overhead`] ~44 MiB RSS per running attempt (CLI `start --attach` ~32–33 MiB, `containerd-shim` ~11 MiB of which ~3.7 MiB anonymous; shared pages overstate marginal concurrent RSS) and 213–235 ms per run (`create + inspect + start --attach + rm -f` of `true`, one idle machine, not a claim for any other machine or load). Adding the worker's own memory reserve for it is task V3-1f (Claude, in progress).
