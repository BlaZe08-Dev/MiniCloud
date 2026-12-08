# ADR 0024: Docker Executor (V3-1)

## Status

**Proposed (2026-12-08; design only, not implemented).** Written by task V3-1-ADR (branch `agent/claude/V3-1-ADR`, based on `origin/main`). The owner accepts it by answering OD-30 to OD-35 (Section 15) and merging. Gemini audits it before acceptance.

Design only. This task ships no code, no migration and no setting. It changes no other ADR: every amendment to an accepted ADR or to `AGENTS.md` is **proposed here** (Section 13) and applied by the slice that implements it, after acceptance.

Builds on [ADR 0005](0005-docker-isolation-in-v3.md) (host safety invariant, "Known Gaps for V3 Container Executor"), [ADR 0018](0018-ai-assisted-workflow-dispatch.md) (owner decision D2, standing rules), [ADR 0022](0022-node-capability-model.md) (node model, worker task list), [ADR 0023](0023-resource-aware-placement.md) (`requirements.memory_mb`, admission, worker decline), [ADR 0019](0019-worker-concurrency-semantics.md) (slots), [ADR 0016](0016-cancellation-semantics.md) (cancellation), [ADR 0015](0015-retry-policy-and-failure-classification.md) (failure classes), [ADR 0014](0014-lease-model-and-expiry.md) (leases), [ADR 0004](0004-version-boundaries-and-compatibility.md) (additive `/v1`), [ADR 0002](0002-go-stdlib-http-for-initial-api.md) (stdlib first). Security inputs: [`docs/security/test-plan.md`](../security/test-plan.md) section 3.1 and [`docs/post-v1/SECURITY.md`](../post-v1/SECURITY.md).

### Labels

- **[Decided: source]**: an accepted ADR, `AGENTS.md`, or merged code (confirmed by code reading on `origin/main`).
- **[Measured]**: a fact executed on the owner's development machine on 2026-12-08; the real output is in `reports/claude/V3-1-ADR.md` section 1. **[Measured: FR1 Pn]** points to probe Pn of the same report's section "Fix round 1" (**[Measured: FR2 Pn]**: section "Fix round 2"; real containers from `busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec`). A measurement of one machine is not a promise about others.
- **[Decided-by-design]**: not optional once containers exist, because it follows from a Decided rule (cited). Changing it means changing that rule.
- **[Proposed]**: this ADR's choice, binding only after the owner accepts the ADR. **[Proposed; placeholder]** marks a number that is not measured.
- **[Owner question OD-n]**: a choice this ADR does not make (Section 15).
- A label on the first line of a section or table covers every statement in it that has no label of its own.

No number in this ADR is a performance measurement, except the one-machine timing of Section 1.3 P8.

## 1. Context

### 1.0 Problem and scope

[Decided: ADR-0005, `AGENTS.md` invariant 7] Today a worker runs only three in-process Go tasks (`echo`, `sleep`, `sha256_loop`, `internal/executor/executor.go`). Arbitrary programs must never run on the host. V3-1 adds the first way to run a client-chosen program: inside a Docker container, behind the existing executor interface, with CPU, memory, PID, runtime, output and disk limits, and failing closed when isolation cannot be established.

**Goals.** (1) A client submits a container job additively in `/v1`. (2) The worker runs it in a container with no network, no host files, no host secrets, no privileges, and hard resource limits. (3) Every exit path (success, failure, timeout, cancellation, lease loss, worker shutdown, worker crash) leaves no container behind. (4) If any isolation setting cannot be applied, the job does not run. (5) Escape and limit tests prove (2) to (4) and are the V3-1 gate evidence.

**Non-goals.** Image building, registries with credentials, volumes or host directories shared with jobs, artifacts and persistent workspaces (V4-1), image-aware placement across machines (V3-4), GPU access, network access (OD-33), MicroVMs or gVisor (ADR-0005 "Alternatives"), streaming logs (ADR-0005 gap 3 stays a gap: output stays one capped string), the D2 host exception itself (V4-2).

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

## 2. Decision summary

1. **[Proposed]** A new task type `container`, carried in the existing `task_type` and `payload` fields; no new `/v1` field, no migration. `requirements.memory_mb` is required for it and is the container's memory limit (Section 4).
2. **[Proposed]** Container jobs are off by default on both sides: the coordinator accepts `container` only when enabled, and a worker advertises `container` only after a startup self-check passes (Sections 4.4, 8). Who may submit them is OD-30.
3. **[Proposed; OD-31]** Images are named by digest, from an allowlist, pre-pulled by the operator; the worker never pulls.
4. **[Proposed]** The worker drives Docker with the `docker` CLI through `os/exec` with an argument array (no shell, absolute path), so no new dependency. The Docker access model (rootful `docker` group or rootless) is OD-32.
5. **[Decided-by-design]** Every container runs with no network, a read-only root filesystem, a size-capped `tmpfs` workspace, all capabilities dropped, `no-new-privileges`, the default seccomp and AppArmor profiles, a non-root UID, PID, memory (no swap), CPU and file limits, no host mounts, no Docker socket, no host environment, and the `none` log driver. Network access in V3 is OD-33.
6. **[Proposed]** Create, then inspect and verify every isolation setting, then start; the AppArmor profile, which Docker fills in only at start, is checked after the run and by the startup canary. A mismatch is fail-closed (Section 6.3).
7. **[Proposed]** One stop path for timeout, cancellation, lease loss and shutdown: `docker stop` with a short grace, then `docker kill`, then `docker rm -f`, with its own time budget. An orphan reaper removes labelled leftovers at worker start and after their deadline (Section 7).
8. **[Proposed]** A new decline reason `container_unavailable` hands a job back without using a retry when Docker or the image is not usable on this worker (Section 8.2).
9. **[Proposed]** Tests behind a `docker` build tag, run by `make test-docker`; slices V3-1a to V3-1e (Sections 11, 12).

## 3. Scope and trust

### 3.1 Whose workloads

[Owner question OD-30] Until V3-2 every endpoint is unauthenticated (SEC-004), bound to `127.0.0.1` by default. So "an API client" today means "anyone who can reach the coordinator's port on this machine". This ADR does not decide who may run container jobs; Section 15 OD-30 gives the options. Whatever the answer, the container settings in Section 6 are the same: they are designed for a workload that is **hostile**, not merely buggy.

### 3.2 What the container protects

[Proposed] With the Section 6 settings, a container job must not be able to:

| Asset | Protection |
|---|---|
| Host files and secrets | No bind mounts, no volumes, read-only image root, no host environment, no Docker socket; the job sees only the image and its own `tmpfs` |
| Other jobs | Each attempt has its own container, PID, mount, IPC and UTS namespaces and its own `tmpfs`; nothing is shared between attempts (ADR-0018 standing rule "one mutable workspace per attempt") |
| The host, the LAN and the internet | `--network none`: only a loopback interface |
| The worker and the host's resources | Memory without swap, PIDs, CPU quota, open files, `tmpfs` size, runtime (job timeout), output (64 KiB stored, rest discarded), no container log on host disk |
| The coordinator and database | No network, so no route to them; the job's only channel back is its capped stdout and stderr |
| Privilege | No capabilities, `no-new-privileges`, non-root UID, seccomp and AppArmor defaults, no devices |

### 3.3 What it does not protect

[Proposed] Stated plainly, as the roadmap does ("Docker is a strong boundary, not a perfect one", C6):

- **Kernel and runtime escapes.** A bug in the Linux kernel, runc, containerd or the Docker daemon that the default seccomp and AppArmor profiles do not block. The host kernel is shared. Mitigations are patching and, with OD-32 option B, rootless Docker, which turns a full escape into the rights of one unprivileged account instead of root.
- **Side channels.** CPU cache timing, Spectre-class leaks, `/proc` information the default masks leave readable (for example host CPU and memory totals), and timing of other jobs.
- **What the image does inside its own limits.** A malicious image runs malicious code; the container contains it, it does not prevent it. Image trust is OD-31.
- **Denial of service below the limits.** N concurrent jobs each within its limits can still slow the host (CPU contention, page cache, Docker daemon load). Slots (ADR-0019) and admission (ADR-0023) bound N, not the effect.
- **Docker daemon availability.** A job cannot stop the daemon through the container, but the daemon is shared with other containers on the machine (on the measured machine: `minicloud-postgres`).
- **At-least-once side effects.** With no network a job has no external side effects in V3-1; if OD-33 allows network later, retries may repeat them (`AGENTS.md` invariant 5).

### 3.4 Relation to ADR-0005 and D2

[Decided: ADR-0005 decision 2, `AGENTS.md` invariant 7] Until V3-1 passes its gate, only allowlisted in-process tasks run. V3-1 does not relax that for the host: a `container` job's program never runs on the host. The three in-process tasks stay as they are.

[Decided: ADR-0018 D2] D2 lets a registered AI CLI run **on the host** for the owner's own projects from V4-2, **after** the V3-1 isolation gate, and says any other user's or untrusted workload still requires Docker isolation. This ADR is that isolation. It does not change D2, and nothing in V3-1 runs on the host.

## 4. API and job model (additive `/v1`)

### 4.1 Request

[Proposed] A container job is an ordinary `POST /v1/jobs`:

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
| `image` | required; at most 255 bytes; printable ASCII with no space or other whitespace; must not start with `-`; must end in `@sha256:` plus 64 lowercase hex (OD-31 option A or B); must be in the configured allowlist (OD-31 option A) |
| `command` | required; 1 to 64 elements; each 1 to 4096 bytes; no NUL byte; valid UTF-8 |
| `env` | optional; at most 32 entries; name matches `^[A-Za-z_][A-Za-z0-9_]{0,63}$`; value at most 4096 bytes, no NUL byte, valid UTF-8 |
| `limits.cpus_milli` | optional, default 1000; 100 to 64000 |
| `limits.pids` | optional, default 256; 16 to 4096 |
| `limits.tmpfs_mb` | optional, default 16; 1 to 4096; **`tmpfs_mb + 8 < requirements.memory_mb`**: both `tmpfs` mounts (`/work` and the 8 MiB `/tmp`, Section 6.1) count against the container's memory limit [Measured: FR1 P3], so the program keeps at least the remainder |
| `requirements.memory_mb` | **required** for `container`; at least 32 for `container` (the general rule allows 1, E4); it is the container's `--memory`. Docker refuses below 6 MiB at `docker create` [Measured: FR1 P4]; 32 leaves room for the 16 MiB default `/work`, the 8 MiB `/tmp` and a small program |
| unknown payload fields | rejected (unlike `/v1` bodies, this payload is a new schema, so strict decoding breaks no existing client) |

The two rules that join `limits` and `requirements` cannot run in the task's `Validate`, which sees only the payload (E1). The coordinator checks them at submission, where it has both (`SubmitJobWithRequirements`, for `task_type` `container` only), and the worker checks them again before create (Section 7.7). The same check on both sides keeps a job that Docker would refuse from ever being stored.

`env` values are **not secret**. The payload is stored in PostgreSQL in plain text and the values appear on the `docker` command line (visible to local users in the process list). V3-1 has no job-secret mechanism; Section 6.4 covers host secrets.

### 4.3 The memory limit is the job's memory demand

[Proposed] `requirements.memory_mb` is both the ADR-0023 demand (admission, reservation, the worker's live check) and the container's hard `--memory` and `--memory-swap` (equal, so no swap). One number means the scheduler reserves exactly what the kernel enforces. Requiring it for `container` means every container job goes through admission; this needs the coordinator memory settings configured (E4), so a coordinator without them refuses container jobs with the existing 400. The `docker run` overhead outside the container (containerd shim, the CLI process) is a few MiB per attempt and not counted (inferred, not measured); V3-1d measures it.

### 4.4 Capability advertisement and old components

[Proposed] No new capability field. The worker adds `container` to its registered task list (E3) only after the self-check of Section 8.1 passes, so placement never sends a container job to a worker without working isolation. [Decided: E3 for the mechanism]

| Combination | Result |
|---|---|
| Old worker (no `container` in its list) | Never receives a container job; nothing changes |
| New worker, Docker unusable | Self-check fails, `container` not advertised, in-process tasks work as before |
| Old coordinator | Rejects `task_type: container` with the existing 400 unknown task type |
| New coordinator, container jobs disabled (default) | `container` is not in its registry, so 400 unknown task type, as today |
| No worker advertises `container` | The job waits in `QUEUED` like any job whose task type no worker supports today (it has `memory_mb`, so ADR-0023 Section 6.1 marks it unplaceable only for node reasons, not for task type) |

The coordinator registers the `container` validator only when a setting such as `MINICLOUD_CONTAINER_JOBS=enabled` is set (name and form decided in V3-1a). Off is the default and the fail-closed state.

## 5. Image policy

[Owner question OD-31] Options in Section 15. The design below assumes the recommendation (option A) and says what changes otherwise.

- **Digest, not tag.** [Proposed] A tag can be moved to different content by whoever controls the registry; a digest names exact bytes. Retries of one job then run the same image.
- **Allowlist.** [Proposed; OD-31 A] The same list of digests is configured on the coordinator (rejects at submit) and on the worker (checks again before create). Empty list means container jobs cannot pass validation.
- **Who pulls, and when.** [Proposed; OD-31 A] The operator pulls by hand (`docker pull <ref>@sha256:...`). The worker never pulls, so the job path has no pull timeouts, no registry outages, no partial pulls and no image disk growth caused by jobs. The worker's self-check lists which allowlisted images are present; before each run it checks the image is present (`docker image inspect`).
- **Missing image at run time.** [Proposed] Decline with `container_unavailable` (Section 8.2): another worker may have it, and the operator can pull it. The decline cap bounds the loop.
- **Registry credentials.** [Proposed] None in V3-1: nothing pulls. With OD-31 option B, anonymous pulls of public images only; credentials are a later decision.
- **Multi-machine.** With one machine (V3-1) the coordinator allowlist and the worker's present images agree by operation. Placing by image presence across machines is V3-4 work.

## 6. Isolation settings (defaults, fail closed)

### 6.1 The settings

[Decided-by-design: ADR-0005 gaps 2 and 5, `docs/post-v1/SECURITY.md` "Local process execution controls", roadmap V3-1 row] Every container gets all of these. No setting is configurable per job except the three `limits` and `memory_mb`. Flags are shown as `docker create` arguments.

| Concern | Setting |
|---|---|
| Network | `--network none` (OD-33 for anything else) |
| Root filesystem | `--read-only` |
| Workspace | `--tmpfs /work:rw,nosuid,nodev,size=<tmpfs_mb>m,mode=1777` and `--workdir /work`; also `--tmpfs /tmp:rw,nosuid,nodev,size=8m` [Proposed; placeholder]. Docker adds `noexec` to both [Measured: FR1 P7]; kept, so a job runs only programs that are in the image |
| Privilege | `--cap-drop ALL`, `--security-opt no-new-privileges`, no `--privileged`, no `--device`, no `--cap-add` |
| Kernel filters | default seccomp and AppArmor: no `seccomp=unconfined`, no `apparmor=unconfined`; the self-check requires both to be active (Section 8.1) |
| User | `--user 65534:65534` (nobody), always, whatever the image says |
| User namespace | rootless Docker or `userns-remap` maps container root to an unprivileged host UID; OD-32 decides which, if any |
| Memory | `--memory <memory_mb>m --memory-swap <memory_mb>m` (no swap); never `--oom-kill-disable` |
| CPU | `--cpus <cpus_milli/1000>` |
| PIDs | `--pids-limit <pids>` |
| Files | `--ulimit nofile=1024:1024 --ulimit core=0` [Proposed; placeholder] |
| Namespaces | `--ipc private`, default private PID and UTS; never `host` for any namespace; `--cgroupns private` |
| Init | `--init` (docker-init, measured present) reaps zombies and forwards the stop signal |
| Entrypoint | `--entrypoint ""` before the image name, always: clears any image `ENTRYPOINT`, so docker-init execs `command[0]` with the rest of `command` as arguments. Measured on busybox, which has no `ENTRYPOINT`: the command still runs under `--init` [Measured: FR2 P12]. The override on an image **with** an `ENTRYPOINT` is not measured; V3-1d tests it |
| Mounts | none besides the two `tmpfs`; never `-v`, `--mount type=bind` or `--volumes-from`; never the Docker socket |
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
   | `HostConfig.Binds`, `HostConfig.Mounts`, `HostConfig.VolumesFrom`, top-level `Mounts` | empty (`--tmpfs` mounts appear only in `HostConfig.Tmpfs`, not in `Mounts`) |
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

   **AppArmor is not checked here.** The top-level `AppArmorProfile` is `""` on a created container and becomes `docker-default` only when it starts [Measured: FR1 P5], so a pre-start check would refuse every job. The pre-start guarantee is the `SecurityOpt` row (nothing overrides the default profile) plus the self-check (Section 8.1 items 4 and 7). After the run, Section 7.2 step 6 reads `AppArmorProfile`; with OD-32 A (rootful, AppArmor active) anything but `docker-default` reports the job's result as usual (it ran with every other setting) and marks the capability broken as in step 3.
3. Any mismatch: `docker rm -f`, decline with `container_unavailable`, log the mismatching field names (never values from the payload), and mark this worker's container capability broken until restart: it declines every further container job. A mismatch on one job means the daemon or host changed, so continuing would be unsafe.
4. Only then `docker start --attach`.

The self-check (Section 8.1) runs the same create and verify once at startup without starting anything.

### 6.4 Environment and secrets

[Decided-by-design: `docs/post-v1/SECURITY.md` "Secret handling", ADR-0018 "provider credentials never leave their node"] No host secret reaches a container:

- The `docker` CLI is started with an explicit environment of only `PATH=/usr/bin:/bin` and, if configured, `DOCKER_HOST` (needed for rootless Docker). The worker's own environment (database URLs, tokens, `MINICLOUD_*`) is never inherited.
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

The worker touches **only** containers with `io.minicloud.managed=1`. Any other container on the daemon (on the measured machine `minicloud-postgres`) is never listed, stopped or removed by MiniCloud. [Decided-by-design: `AGENTS.md` hard rule 10]

A worker that advertises `container` must have an explicit `MINICLOUD_WORKER_ID` (E9), so its labels survive a restart and its reaper can find its own leftovers. Unset means the self-check fails. [Proposed]

### 7.2 Run

[Proposed] Inside `Execute(ctx, payload)` of the `container` task:

1. Validate the payload (E1 already did; the worker re-checks the image allowlist).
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
2. `docker stop --time <grace> mc-<attempt_id>` (SIGTERM to the init process, then SIGKILL by Docker after `grace`); grace 5 s [Proposed; placeholder]. It runs under its own context of `grace + 5 s`, so a hung `docker stop` is killed and reaped before step 3.
3. `docker kill mc-<attempt_id>` only if step 2 did not succeed **and** `docker inspect` does not show `State.Status` `exited` (or the inspect itself fails). A container that `docker stop` already ended is not killed again; "is not running" from `docker kill` counts as success.
4. `docker rm -f mc-<attempt_id>`.
5. Whole budget 20 s [Proposed; placeholder], a context that every step above runs under (step 2's context is a child of it). If it runs out (daemon hung), the running CLI process is killed and reaped, the worker logs it and returns, and the reaper (Section 7.6) removes the container later. `Execute` never returns while a `docker` child of this attempt is still running.

The whole process tree dies, because every process of the job is in the container's cgroup and PID namespace; killing the container's init kills them all. This satisfies "process-tree termination" without platform code. [Decided-by-design: roadmap V3-1 row]

Timing against the lease: the renewal loop keeps renewing while the task stops (E6), and a lost lease reports nothing. Cancellation resolves within ADR-0016's bound regardless (the lease sweeper ends `CANCEL_REQUESTED` even for an uncooperative task); the stop budget only decides how quickly the container's resources come back. [Decided: ADR-0016, ADR-0014]

### 7.5 Exit mapping to failure classes

[Proposed] (ADR-0015 classes; E7.) The rows are checked in this order; the first match wins.

| Outcome | Detected by | Exit code reported | Class |
|---|---|---|---|
| Timeout | job context deadline | 1 (as today) | TRANSIENT (as today, `ErrTaskTimeout`) |
| Cancelled | renewal `cancel_requested` | as today | cancel wins (ADR-0016) |
| Lease lost | renewal loop | nothing reported | `LEASE_EXPIRED` by the sweeper (as today) |
| Memory limit hit | `State.OOMKilled` true, **whatever `State.ExitCode` says**: an OOM-killed child under a surviving PID 1 leaves exit code 0 [Measured: FR1 P3], a killed PID 1 leaves 137 [Measured: FR1 P11] | 137 | OD-34 (recommendation: PERMANENT) |
| Daemon fails during the run | `State.Status` not `exited`, or `State.Error` not empty (the shape of a start that never ran the program, [Measured: FR1 P2] without `--init`) | 1 | UNKNOWN |
| Program exits 0 | `State.ExitCode == 0` | 0 | success |
| Command not in image, or not executable | `State.ExitCode` 127 or 126 **and** the stderr tail contains the docker-init line `[FATAL tini (<pid>)] exec <command[0]> failed:`, where `<command[0]>` is the payload's first `command` element: with the entrypoint cleared (Section 6.1) that is exactly what docker-init execs [Measured: FR2 P12]. With `--init`, `docker start` succeeds, `State.Error` is empty and only this line names the cause [Measured: FR1 P2] | 127 or 126 | PERMANENT |
| Any other exit 126 or 127 | for example `["sh","-c","missing"]` (`sh: missing: not found`, 127) or a program's own `exit 126` [Measured: FR1 P2] | the program's code | OD-35 (recommendation: UNKNOWN, as the next row) |
| Program exits non-zero | `State.ExitCode` | the program's code (1..255) | UNKNOWN (retryable, as any task failure today) |
| Invalid payload, image not allowed | `Validate` | 1 | PERMANENT (as today) |
| Image missing, daemon unreachable before start, verification mismatch | Sections 6.3, 8.2 | none: declined | not a failure (decline) |

A job can print a fake docker-init line itself; that only makes its own failure PERMANENT, which harms nobody else.

The earlier draft of this table said a missing command makes `docker start` fail with `State.Error` set. That is true only without `--init` [Measured: FR1 P2]; Section 6.1 always uses `--init`, so the audit (F-V3-1-ADR-audit-3) was right.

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

### 7.6 Orphan reaper

[Proposed] A container outlives its worker only if the worker dies without running Section 7.4 (SIGKILL, power loss, panic in the stop path). Then the container keeps running while the coordinator retries the job elsewhere after lease expiry: a duplicate run (allowed by at-least-once, `AGENTS.md` invariant 5) and unreserved resource use (ADR-0023 released the reservation). Two sweeps bound it:

1. **At worker start**, before advertising `container`: remove every container with `io.minicloud.managed=1` and `io.minicloud.worker_id=<own ID>`. With a stable worker ID (Section 7.1) a restarted worker cleans up after itself at once.
2. **Every 60 s** [placeholder], on every container worker: remove every managed container on this daemon whose `base + timeout_seconds + 2 x lease duration` is in the past, where `base` is `State.StartedAt` when the container has started and the top-level `Created` otherwise (Docker's clock and the worker's are the same host clock). A created-but-not-started container has `State.StartedAt` `0001-01-01T00:00:00Z` [Measured: FR1 P6]; using it would make every container in the create, verify, start window look expired, and a sibling's reaper would remove it mid-verify. With `Created`, that window is safe, and a worker that crashed between create and start still leaves a bounded orphan. The test is "`State.StartedAt` is the zero time" (equivalently `State.Status == "created"`), never a string compare against a local format. This catches a worker that never restarts, and leftovers of any worker on the node. The margin keeps a live attempt with a slow stop from being killed by a sibling.

The reaper lists with `docker ps --all --filter label=io.minicloud.managed=1`, so unmanaged containers are never seen (Section 7.1). Bound: an orphan lives at most until its worker restarts or its deadline plus margin plus 60 s.

## 8. Fail closed

### 8.1 Startup self-check

[Proposed] A worker configured for container jobs advertises `container` only if all pass; otherwise it logs which check failed (never secrets) and registers with its in-process tasks only:

1. `MINICLOUD_WORKER_ID` is set; node reporting is on (`memory_mb` needs the worker's live memory check, E4).
2. The configured `docker` binary exists at its absolute path.
3. `docker version` reaches the daemon; server API version at least 1.40 (the oldest the measured daemon accepts).
4. `docker info`: `CgroupVersion` 2; seccomp listed in `SecurityOptions`; with rootful Docker (OD-32 A, C, D), AppArmor or SELinux listed; with rootless Docker (OD-32 B), `rootless` listed instead of AppArmor (rootless Docker usually cannot load AppArmor profiles; not measured here, rootless is not set up), and the `cpu`, `memory` and `pids` controllers are delegated (measured: they are).
5. The OD-32 access model matches the configuration (for example `rootless` listed in `SecurityOptions` when rootless is required).
6. At least one allowlisted image is present.
7. Create a canary container named `mc-canary-<random hex>`, labelled `io.minicloud.managed=1` and `io.minicloud.worker_id=<own ID>` (no job or attempt labels), from a present allowlisted image with the full Section 6.1 settings and verify it (Section 6.3 step 2). Then start it with a `command` that cannot exist (for example `/minicloud-canary-does-not-exist`), so docker-init fails its exec and no image code runs (exit 127, [Measured: FR1 P2]), and require `AppArmorProfile == "docker-default"` under rootful Docker (not required under rootless, item 4). Remove it. Whether `AppArmorProfile` is filled in when docker-init's exec fails is not measured (P5 measured it for a command that ran); V3-1b confirms it, and uses a known command of the test image if not.
8. The startup reaper sweep (Section 7.6 item 1) succeeded. It runs **before** item 7 as well as here, so a canary left by a worker killed during an earlier self-check is removed by the next start; the label is what lets it find the canary. A sibling's deadline reaper treats a managed container without a valid `io.minicloud.timeout_seconds` label (the canary) as timeout 0, so its deadline is `base + 2 x lease duration`.

The worker does not re-register to withdraw `container` when Docker breaks later; it declines instead (Section 8.2), which needs no protocol change.

### 8.2 Decline reason `container_unavailable`

[Proposed] An additive value for the ADR-0023 decline endpoint, used when the job could not be started on this worker for a reason that is about the worker, not the job: daemon unreachable, image missing, verification mismatch, capability marked broken. The task returns `executor.DeclineError` before `docker start`, and `ExecuteAndReport` delivers it (Section 7.7). Like `probe_unknown`, its cool-down skips only the declining worker; like every decline it uses no retry, and the per-job decline cap ends a job no worker can start with `JOB_FAILED {reason: declined_cap}`. [Decided: E5 for the mechanism] An old coordinator would reject the unknown reason, but an old coordinator never hands out container jobs (Section 4.4).

## 9. Interplay with resource-aware placement and slots

- **Memory.** [Proposed] `memory_mb` is admitted, reserved and live-checked by ADR-0023 exactly as for any demand job, and the kernel enforces the same number (Section 4.3). The `tmpfs` is inside it.
- **CPU.** [Proposed] Slots (ADR-0019) remain the only concurrency control. There is no CPU admission (ADR-0023 OV-15: CPU later). The worker rejects `cpus_milli` above its logical CPU count times 1000 as PERMANENT. The sum over running containers may exceed the host's CPUs; that is contention, not a safety problem, because each container's quota caps it.
- **Disk.** [Proposed] Images are pulled by the operator (OD-31 A), the root filesystem is read-only, logs are off and the workspace is memory, so a job adds no host disk. Image storage under the Docker root directory is the operator's to manage; the self-check does not measure free disk in V3-1.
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

[Owner question OD-32] Whoever can use the Docker socket of a rootful daemon is root on the host: they can start a container that mounts `/`. A worker in group `docker` is therefore root-equivalent; a bug in the worker (or anyone who takes over the worker account) owns the machine. The measured machine is set up that way today (Section 1.2). Options in Section 15.

## 11. Testing plan (the V3-1 gate evidence)

### 11.1 How the tests run

[Proposed]

- Build tag `docker`; the normal suites do not compile them, so `go test ./...` and the gates are unchanged.
- `make test-docker` runs them; it is **heavy** (`AGENTS.md` section 5: proposed amendment AM-3) and takes the shared lock.
- Docker absent or unreachable under `make test-docker` is a **FAIL**, not a SKIP: the owner asked for these tests by running the target. (Without the target nothing runs, so nothing is skipped silently.)
- Test image: one small public image pinned by digest (for example busybox), pre-pulled by the owner; the target fails with the exact `docker pull` command if it is missing. Tests never pull.
- Every test container carries `io.minicloud.managed=1` and a per-run label `io.minicloud.test_run=<random>`; every test ends by asserting no container with its run label remains, and never touches anything else. `minicloud-postgres` is never stopped (Docker is not restarted by any test: daemon-down cases point `DOCKER_HOST` at a non-existent socket instead).
- End-to-end lifecycle tests that start a coordinator use the same own-database guard as `make test-db` (`minicloud_<agent>_test`, refusing `minicloud_test`).
- No host path is passed to Docker, so the snap `/tmp` limitation (if it ever applies again) does not affect the tests; test scratch files stay under the worktree anyway.

### 11.2 Escape probes (planned; each asserts the attack fails and the worker stays healthy)

| Probe | Attack inside the container | Expected |
|---|---|---|
| Host filesystem | read `/etc/shadow`, `/proc/1/root`, mount `proc` or a block device, find any host path | only image and `tmpfs` contents; mounts fail (no `CAP_SYS_ADMIN`) |
| Write barrier | write to `/`, `/usr`, `/etc` | `EROFS`; only `/work` and `/tmp` writable |
| Privilege escalation | `CapEff` in `/proc/self/status`; run a setuid-root binary of the test image; `unshare -U`; `NoNewPrivs` | `CapEff` 0, `NoNewPrivs` 1, the setuid binary still runs as UID 65534, user namespace creation fails or gives no host rights. Positive control: the test first finds a file with the setuid bit and owner root in the image (fails if there is none, instead of passing), and a control container without `--cap-drop ALL` and `no-new-privileges` (still non-root, no network) shows a non-zero `CapEff` or `NoNewPrivs` 0, so the reading itself is proven |
| Docker socket | look for `/var/run/docker.sock`; connect to `127.0.0.1:2375` | absent; refused (loopback only) |
| Network egress | list interfaces (`/proc/net/dev`); resolve a name; connect to a public IP and to the host's LAN address | `/proc/net/dev` lists only `lo`; DNS fails; connects fail. The interface list is the primary assertion, because a host without internet fails the connects for the wrong reason. Positive control: the same probe in a control container on the default bridge network lists `eth0` too |
| cgroup breakout | write `/sys/fs/cgroup/*`, `cgroup.procs`, `release_agent` | read-only or `EACCES` |
| Host processes and devices | `ps`; `mknod`; `/proc/sysrq-trigger`; `/dev` listing | only own processes; `mknod` fails; sysrq not writable; minimal `/dev` |
| Host environment | `env` | only image defaults and payload `env`; a planted marker variable in the worker's environment is absent (positive control: the test first proves the marker is set in the worker) |

### 11.3 Limit tests (planned)

| Test | Workload | Expected |
|---|---|---|
| OOM bomb | allocate past `memory_mb` | `OOMKilled`, class per OD-34; worker RSS and host free memory recover; other jobs unaffected |
| Fork bomb | fork until failure | stops at `pids`; container still killable within the stop budget; host process count rises by at most `pids` |
| CPU spin | spin on all cores with `cpus_milli` 500 | container CPU usage near 0.5 CPU (cgroup `cpu.stat`), not all cores |
| Disk fill | write to `/work` until error, small program, `tmpfs_mb + 8 < memory_mb` | `ENOSPC` at `tmpfs_mb`; Docker root directory size unchanged |
| `tmpfs` over memory | hold memory in a child process, then fill `/work` and `/tmp` so the total passes `memory_mb` | the writer is OOM-killed, not ENOSPC; mapped as an OOM (Section 7.5) even when the program's exit code is 0 [Measured: FR1 P3] |
| Output flood | write 1 GiB to stdout and stderr | stored output exactly 64 KiB with the marker; worker RSS bounded; no host log file |
| Oversized request | every Section 4.2 limit plus one | 400 at submission; nothing stored |

### 11.4 Lifecycle tests (planned)

Cancel mid-run (container gone within the stop budget, job `CANCELLED`); timeout (TRANSIENT, container gone); lease loss (renewals answered 409 or blocked: container gone, nothing reported); worker SIGTERM (drain stops containers); worker SIGKILL then restart (startup reaper removes the orphan); worker SIGKILL without restart (deadline reaper on a sibling removes it); reaper never touches an unmanaged container (positive control: a labelled container is removed in the same run); daemon unreachable (self-check fails, `container` not advertised); verification mismatch (simulated with a fake `docker` binary that drops a flag: decline and capability broken); command not found (PERMANENT).

### 11.5 Test-plan rows

The rows "Container Escape Probing", "Resource Limit Constraints" and "Filesystem Write Barrier" in `docs/security/test-plan.md` section 3.1 stay **designed, not executed** until V3-1e runs them; that slice updates them with test names and real output.

## 12. Slicing

[Proposed] Each slice is one build-and-audit task (`AGENTS.md` section 7). Builders follow the section 7 split.

| Slice | Content | Builder (proposed) |
|---|---|---|
| V3-1a | `container` payload schema and `Validate`; coordinator setting (off by default) and image allowlist; `memory_mb` required for `container`; 400 cases; no execution | Gemini |
| V3-1b | Docker CLI runner: create, verify, start, output caps, exit mapping; the Section 7.7 changes to `internal/executor` and `ExecuteAndReport`; worker settings (docker path, allowlist, worker ID check); self-check and `container` advertisement; decline reason `container_unavailable` | Claude Code |
| V3-1c | Stop path for timeout, cancel, lease loss and shutdown; cleanup on every path; startup and deadline reapers | Claude Code |
| V3-1d | `docker` build tag, `make test-docker`, escape, limit and lifecycle tests (Section 11), mutation proofs; overhead measurement (Section 4.3) | Claude Code builds, Gemini audits and adds attacks |
| V3-1e | OD-32 setup runbook (for example rootless Docker for a dedicated account), test-plan rows, gate evidence for V3-1 | Gemini |

V3-1a can merge alone (it only validates). V3-1b must not be enabled in a release before V3-1c, because without the stop path a cancelled job leaves a running container.

## 13. Proposed amendments (not applied here)

| ID | Target | Change |
|---|---|---|
| AM-1 | ADR-0023 Section 7.5 and `docs/protocol.md` | add decline reason `container_unavailable` (worker-scoped cool-down) |
| AM-2 | ADR-0015 | the Section 7.5 mapping, including the OD-34 and OD-35 answers |
| AM-3 | `AGENTS.md` section 5 | `make test-docker` is heavy; correct the snap line (Section 1.2) |
| AM-4 | `docs/security/field-limits.md` | the Section 4.2 caps |
| AM-5 | `docs/configuration.md` | the new coordinator and worker settings, with defaults off |
| AM-6 | `docs/security/test-plan.md` section 3.1 | test names, after V3-1e |

## 14. Threats and failure modes not covered elsewhere

| Threat | Handling |
|---|---|
| Daemon silently ignores an isolation flag | verify after create (Section 6.3) |
| Payload smuggles a flag (for example `command` element `--privileged`) | `command` goes after the image name, so Docker passes it to the program; flags before the image are built only by the worker; tested in V3-1d (planned test) |
| Image `ENTRYPOINT` changes what runs (the payload's `command` would become its arguments) | `--entrypoint ""` on every create and the `Config.Entrypoint` check (Sections 6.1, 6.3); on an image with an `ENTRYPOINT` tested in V3-1d |
| Image name injects a flag (starts with `-`) | the `image` rule rejects a leading `-` and any whitespace whatever the OD-31 answer (Section 4.2); with OD-31 A the allowlist rejects it too |
| Terminal escapes in output | stored as text; `mc` already strips escapes (SEC-048) |
| Container name clash with a leftover | removed before create (Section 7.2 step 3) |
| Reaper removes another system's container | label filter; tested with a positive control (Section 11.4) |
| Docker events or time skew | the deadline reaper reads Docker's `StartedAt` (or `Created` before start, Section 7.6) and the host clock, same machine |
| Worker account compromised | OD-32: root-equivalent with option A |

## 15. Owner questions

### OD-30: Who may run container jobs (trust scope)

- **A. Owner only, off by default until V3-2.** The coordinator setting is off by default; when the owner turns it on, anyone who can reach the coordinator port can submit, which with the `127.0.0.1` default means users of this machine. Consequence: usable now for the owner's own experiments; must not be turned on while the port is reachable from a network.
- **B. Any API client once enabled.** Same mechanism, but documented as safe for anyone's workload. Consequence: relies entirely on the Section 6 isolation and on SEC-004 being acceptable; any LAN exposure lets strangers run code (contained, but using your machine).
- **C. No container jobs before V3-2 authentication.** Build V3-1 and its tests, but the coordinator refuses `container` until authenticated clients exist. Consequence: safest; container jobs wait for V3-2.

Recommendation: **A**. It is the honest description of SEC-004 today, keeps the default safe, and lets V3-1 be tested end to end.

### OD-31: Image policy

- **A. Digest allowlist, pre-pulled by the operator, worker never pulls.** Consequence: no registry or network in the job path, no pull failures, image disk under your control; every new image is one config change and one `docker pull` by hand.
- **B. Any image by digest, pulled on demand.** Consequence: flexible; the daemon needs internet, pulls add timeouts, failure classes and disk growth, and any public image can run.
- **C. Any image by tag.** Consequence: easiest to use; a retry may run different code than the first attempt, and a moved tag runs content nobody reviewed.

Recommendation: **A** for V3-1. B can come later additively.

### OD-32: Docker access model

- **A. Rootful daemon, worker user in group `docker` (as measured today).** Consequence: works now with no setup; the worker is root-equivalent, so a worker bug or a taken-over worker account owns the machine.
- **B. Rootless Docker for a dedicated worker account.** Consequence: a container escape or a worker compromise gets only that account; one-time setup (`dockerd-rootless-setuptool.sh`, already installed); limits work because `cpu`, `memory` and `pids` are delegated (measured), but `io` and `cpuset` are not (not needed here); rootless networking is slower (irrelevant with no network); AppArmor is usually not applied under rootless Docker, so the AppArmor checks of Sections 6.3 and 8.1 give way to a `rootless` check and the user namespace becomes the main barrier besides seccomp (not measured here).
- **C. Rootful daemon with `userns-remap`.** Consequence: container root maps to an unprivileged host UID, but the socket is still root-equivalent; it is a daemon-wide change that also affects `minicloud-postgres` and its volume ownership.
- **D. A socket proxy that allows only the needed API calls.** Consequence: limits what a compromised worker can ask Docker to do; an extra component to run and audit, and its filter must understand create options to be meaningful.

Recommendation: **A** for the development slices V3-1a to V3-1d (test images only, owner-only per OD-30 A), and **B** before the V3-1 gate is claimed. This ADR does not change the Docker installation.

### OD-33: Network access for containers in V3

- **A. Never in V3 (`--network none` only).** Consequence: no exfiltration, no LAN access, no external side effects; jobs that need the network cannot run.
- **B. Opt-in per job, egress to the internet only, host and LAN blocked.** Consequence: useful (downloads, APIs); needs a dedicated bridge network plus firewall rules that block the host, the LAN and the metadata ranges, tested; retries may repeat external side effects.
- **C. Opt-in through an allowlisting proxy.** Consequence: only named destinations; another component, and the proxy is a new trust boundary.

Recommendation: **A**. "Network default-deny where practical" is fully met; B or C can be a later ADR with its own tests.

### OD-34: Failure class of an out-of-memory kill

- **A. PERMANENT.** Consequence: the same job with the same memory limit would very likely be killed again, so no retries are wasted; the client resubmits with more `memory_mb`. A rare non-deterministic OOM is not retried.
- **B. UNKNOWN (retryable, the default for task failures).** Consequence: consistent with other failures; typically burns all `max_attempts` on a job that cannot fit.

Recommendation: **A**.

### OD-35: Which exits 126 and 127 are PERMANENT

Exit 126 and 127 mean "not executable" and "not found" by shell convention, but with `--init` they arrive the same way whether docker-init could not start the command, a shell inside the job could not find a program, or the program chose that code [Measured: FR1 P2].

- **A. Only a docker-init exec failure.** Exit 126 or 127 with the docker-init `exec ... failed` line in stderr is PERMANENT; every other 126 or 127 is UNKNOWN like any non-zero exit. Consequence: a wrong `command[0]` fails once; a script that fails with 127 because of something transient is still retried; the worker reads the stderr tail it already keeps (Section 7.3).
- **B. Every exit 126 or 127.** Consequence: simplest rule; a job whose program uses 126 or 127 for its own reasons is never retried.
- **C. None.** All non-zero exits are UNKNOWN. Consequence: consistent with in-process tasks; a typo in `command[0]` burns every `max_attempts`.

Recommendation: **A**.

## 16. Consequences

- **Positive.** Client-chosen programs can run without touching the host; no new dependency, no migration, no new `/v1` field; container jobs reuse placement, admission, declines, leases and cancellation unchanged; the default stays off.
- **Negative.** Docker becomes a runtime dependency of container workers; with OD-32 A the worker account is root-equivalent; images must be pulled by hand (OD-31 A); output stays one 64 KiB string; Docker's isolation shares the host kernel (Section 3.3).
- **Open until measured.** Shim memory per attempt and start latency under load: V3-1d measures them. One idle run of create, inspect, `start -a` and rm took a median 221.5 ms on the measured machine [Measured: FR1 P8]; that is not a claim for any other machine or load.
