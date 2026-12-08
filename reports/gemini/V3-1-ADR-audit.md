# Review V3-1-ADR
Task: V3-1-ADR-audit
Branch: agent/gemini/V3-1-ADR-audit
Work tip (last commit before this report): 6f31a8c
Date: 2026-12-08

Commit reviewed: `7146fd5` (ADR `52be240`, `docs/agents/TASKS.md` `a82ae47`, handoff `7146fd5`)
Verdict: **CHANGES REQUIRED** (accept after fixes)

Design review only: no ADR or production files were edited, and only read-only Docker commands were run (`docker version`, `docker info`, `docker inspect minicloud-postgres`, `snap list docker`).

---

## Findings

### F-V3-1-ADR-audit-1 (Major) — Reaper race on zero `State.StartedAt`
- **Section:** ADR-0024 Section 7.6 item 2 ("Every 60 s").
- **Evidence (confirmed by code reading / Docker inspect behaviour):** Section 7.6 item 2 computes the container deadline as `State.StartedAt + timeout_seconds + 2 x lease duration`. Between `docker create` (Section 6.3 step 1) and `docker start` (Section 6.3 step 4) — while the worker is running `docker inspect` to verify isolation — the container has not started yet, so Docker sets `State.StartedAt` to the zero timestamp (`0001-01-01T00:00:00Z`). Adding `timeout_seconds + 2 * lease` yields a year-0001 timestamp, which is always in the past. A sibling worker's 60 s reaper running in that window will treat the newly created container as expired and `docker rm -f` it mid-verify.
- **Suggested fix:** Use `Created` (or `State.StartedAt` when non-zero, falling back to `Created`) for the deadline calculation. `Created` is set by Docker at `docker create` time, so a container in `create -> inspect -> start` is never expired, while a container whose worker crashed between `create` and `start` is still bounded and reaped.

### F-V3-1-ADR-audit-2 (Major) — Missing minimum `memory_mb` and `tmpfs_mb` default/headroom conflict
- **Sections:** ADR-0024 Sections 4.2, 4.3, 6.1.
- **Evidence (confirmed by code reading + Docker docs):**
  1. `domain.Requirements.Validate()` (`internal/domain/placement.go:64`) allows `requirements.memory_mb` down to `1`. Docker's resource-constraints docs (`https://docs.docker.com/engine/containers/resource_constraints/#memory`) specify a minimum of `6m` (6 MiB) for `--memory`. Passing `1..5` passes submission validation and fails at `docker create`.
  2. Section 4.2 sets `limits.tmpfs_mb` default to `64` and requires `tmpfs_mb < requirements.memory_mb`. Any `container` job with `requirements.memory_mb <= 64` and omitted `limits.tmpfs_mb` fails validation.
  3. Section 6.1 also mounts a second `tmpfs` at `/tmp` with `size=8m` (`8 MiB`), which also counts against `--memory`, but Section 4.2 only requires `tmpfs_mb < memory_mb` without reserving those 8 MiB.
- **Suggested fix:** State an explicit minimum `requirements.memory_mb` for `container` (e.g. `32` MiB, safely above Docker's `6m` minimum and `/tmp`), lower the default `limits.tmpfs_mb` (e.g. `16` MiB), and require `tmpfs_mb + 8 < memory_mb` (or reserve the 8 MiB `/tmp` explicitly).

### F-V3-1-ADR-audit-3 (Major) — `State.Error` and `docker start` failure for exit 126/127 do not hold with `--init`
- **Sections:** ADR-0024 Sections 6.1, 7.5.
- **Evidence (confirmed by Docker docs):** Section 6.1 mandates `--init` (`docker-init` / `tini` as PID 1). With `--init`, `runc` starts `/sbin/docker-init` successfully, so `docker start` does not fail to launch PID 1 and `State.Error` in `docker inspect` remains `""` (empty). Instead, `docker-init` attempts `execvp` on the missing or non-executable command, writes `[FATAL tini (...)] exec <cmd> failed: No such file or directory` (or `Permission denied`) to **stderr**, and exits with `127` or `126`.
- **Suggested fix:** Update Section 7.5 to detect `126`/`127` from `State.ExitCode` (and/or stderr), not `State.Error`. Also note that a shell inside `command` (e.g. `["sh", "-c", "missing"]`) also exits `127`; decide whether any `126`/`127` exit is `PERMANENT` or only `tini` exec failures.

### F-V3-1-ADR-audit-4 (Major) — `Registry.Execute` and `ExecuteAndReport` cannot return `container` exit codes or `container_unavailable` declines
- **Sections:** ADR-0024 Sections 1.0, 7.2, 7.5, 8.2, 12 (V3-1b).
- **Evidence (confirmed by code reading):**
  1. `Registry.Execute` (`internal/executor/executor.go:100-108`) hardcodes `exitCode = 1` whenever `task.Execute` returns `err != nil`. There is no way for `Task.Execute(ctx, payload) (string, error)` to surface `State.ExitCode` (`1..255`, `137`, `126`, `127`) as Section 7.5 requires.
  2. `Agent.ExecuteAndReport` (`internal/worker/client.go:900-923`) only calls `deliverDecline` from `finalCheck` (memory check). After `a.registry.Execute(...)`, it always calls `deliverResult`, never `deliverDecline`. A `container` task cannot currently trigger `container_unavailable` (daemon down, missing image, verify mismatch) from inside `Task.Execute`.
- **Suggested fix:** Explicitly note in Sections 7.2 / 8.2 / 12 (V3-1b) that `executor` / `ExecuteAndReport` needs a small additive error or result-carrier convention (e.g. a typed exit-code error and a typed decline error) so `container` can return `State.ExitCode` and trigger `deliverDecline` without changing the `Task` interface signature (or by extending `Registry.Execute`).

### F-V3-1-ADR-audit-5 (Minor) — `docker inspect` verification paths and missing Section 6.1 flags (plus rootless AppArmor note)
- **Sections:** ADR-0024 Sections 6.3 step 2, 8.1 item 4, 15 (OD-32 B).
- **Evidence (executed `docker inspect minicloud-postgres`):**
  1. In `docker inspect`, `Binds`, `ReadonlyRootfs`, `CapDrop`, `CapAdd`, `SecurityOpt`, `Privileged`, `Memory`, `MemorySwap`, `NanoCpus`, `PidsLimit`, `Devices`, `IpcMode`, `PidMode`, `UsernsMode`, and `LogConfig.Type` are all under `HostConfig.*`, whereas `Mounts` is top-level (containing `{"Type": "tmpfs", ...}` for `--tmpfs` mounts) and `AppArmorProfile` is top-level. Section 6.3 step 2 should use exact paths so a builder does not look for `HostConfig.Mounts`.
  2. Section 6.1 mandates `--init`, `--cgroupns private`, `--ulimit nofile=1024:1024 --ulimit core=0`, `--restart no`, and `tmpfs` options (`nosuid,nodev,size=...`), but Section 6.3 step 2 does not check `HostConfig.Init`, `HostConfig.CgroupnsMode`, `HostConfig.Ulimits`, `HostConfig.RestartPolicy.Name`, or `HostConfig.Tmpfs`.
  3. Under OD-32 B (rootless Docker), AppArmor is typically inactive (`AppArmorProfile` empty and `apparmor` absent from `SecurityOptions`), which would fail Section 6.3 step 2 and Section 8.1 item 4 unless gated on rootful mode.
- **Suggested fix:** Use exact JSON paths in Section 6.3 step 2, add `Init`, `CgroupnsMode`, `Ulimits`, `RestartPolicy.Name`, and `Tmpfs` to the verify check, and note the rootless AppArmor difference for OD-32 B.

### F-V3-1-ADR-audit-6 (Minor) — Digest check does not reject leading `-` in `image`
- **Sections:** ADR-0024 Sections 4.2, 14.
- **Evidence (confirmed by code reading of ADR):** Section 14 states "Image name injects a flag (starts with `-`) | digest format check rejects it". Section 4.2 only specifies "at most 255 bytes; printable ASCII; must end in `@sha256:` plus 64 lowercase hex", which `-x@sha256:<64 hex>` satisfies. Under OD-31 A the allowlist blocks it, but under OD-31 B it would not.
- **Suggested fix:** Add "must not start with `-` and must contain no whitespace" to Section 4.2's `image` rule.

### F-V3-1-ADR-audit-7 (Minor) — Missing positive controls in Section 11.2 and canary labels in Section 8.1
- **Sections:** ADR-0024 Sections 8.1 item 7, 11.2.
- **Evidence (confirmed by code reading of ADR):**
  1. In Section 11.2, only `Host environment` states a positive control. `Network egress` should explicitly assert `/proc/net/dev` (or `ip link`) shows only `lo` so a host without internet cannot false-pass; `Privilege escalation` (setuid) needs a known setuid binary or explicit `CapEff`/`NoNewPrivs` check.
  2. Section 8.1 item 7 does not state that the startup canary container carries `io.minicloud.managed=1` and `io.minicloud.worker_id=<own ID>`. Running step 8 (startup reaper) *after* step 7, or labelling the canary with those labels, ensures a SIGKILL during self-check does not leak the canary.
- **Suggested fix:** Add positive controls to Section 11.2 and specify canary labels (and/or sweep order) in Section 8.1.

---

## A. Facts against code (`origin/main` / base `8c2bc4d`, E1–E10)

Every `[Decided: source]` claim in Section 1.1 matches `origin/main`:

| # | Claim | Verified location (file & line) | Match |
|---|---|---|---|
| E1 | `executor.Task` (`Name`, `Validate`, `Execute`); 64 KiB payload cap, `Validate`, `context.WithTimeout`, `ClampText` 64 KiB | `internal/executor/executor.go:14,17,30-34,80-109`; `internal/executor/truncate.go:15-40` | Yes |
| E2 | Coordinator validates with own registry; unknown task type 400; `task.Validate(payload)` before store | `internal/coordinator/service.go:258-275` (`SubmitJobWithRequirements`) | Yes |
| E3 | Placement matches worker's `SupportedTasks` (`SupportsTask`), max 16 names per worker | `internal/domain/worker.go:41-48`; `internal/coordinator/service.go:232,405-406` | Yes |
| E4 | `requirements.memory_mb` (1..cap), requires coordinator memory settings; `WorkAssignment` carries `Requirements` and `ResourceCheck` | `internal/domain/placement.go:23,55-66`; `internal/coordinator/service.go:43-70,288-295` | Yes |
| E5 | Decline reasons (`memory`, `probe_unknown`), no retry, cool-down, per-job cap | `internal/domain/placement.go:104-115`; `internal/domain/decline.go:29-50,86-94` | Yes |
| E6 | Cancellation (`cancel_requested`), lease loss, shutdown cancel task context; lost attempt reports nothing | `internal/worker/client.go:758-791` (`renewLoop`), `864-924` (`ExecuteAndReport`) | Yes |
| E7 | Failure classes `PERMANENT`, `TRANSIENT`, `UNKNOWN`; `executor.Classify` mapping | `internal/executor/classify.go:20-33` | Yes |
| E8 | Error text capped at 10 KiB (`MaxErrorSizeBytes`) | `internal/executor/executor.go:20` | Yes |
| E9 | Default worker ID `worker_<hostname>_<pid>` unless `MINICLOUD_WORKER_ID` set | `cmd/worker/main.go:30-33` | Yes |
| E10 | Dependencies: stdlib + `pgx/v5` only | `go.mod:1-13` | Yes |

---

## B. Facts against the machine (Section 1.2)

Re-ran the read-only commands on this host (executed):
- `docker version`: Client & Server `29.10.1`, API `1.57` (min `1.40`), containerd `v2.4.2`, runc `1.5.3`, docker-init `0.19.0`. Matches.
- `docker info`: Storage `overlayfs`, Logging `json-file`, Cgroup Driver `systemd`, Cgroup Version `2`, Init Binary `docker-init`, Security Options `apparmor`, `seccomp`, `cgroupns`, Kernel `7.0.0-44-generic`, OS `Zorin OS 18.2`, 12 CPUs, 14.85 GiB. Matches.
- `dpkg -S /usr/bin/docker`: `docker-ce-cli: /usr/bin/docker`; `snap list docker`: `error: no matching snaps installed`. Matches (`AGENTS.md` section 5 snap line conflict confirmed).
- `ls -l /var/run/docker.sock`: `srw-rw---- 1 root docker 0 Dec  7 20:19 /var/run/docker.sock`; `id -nG` includes `docker`. Matches.
- `stat -fc %T /sys/fs/cgroup`: `cgroup2fs`; root controllers `cpuset cpu io memory hugetlb pids rdma misc dmem`; user manager (`user@1000.service`) `Delegate=yes`, `DelegateControllers=cpu memory pids`. Matches.
- `which rootlesskit dockerd-rootless-setuptool.sh`: `/usr/bin/rootlesskit`, `/usr/bin/dockerd-rootless-setuptool.sh`. Matches.

---

## C. Orchestrator review points

1. **Reaper race (7.6 item 2):** **Confirmed** — see **F-V3-1-ADR-audit-1** above. Using `Created` (or `StartedAt` when non-zero, else `Created`) fixes it.
2. **Smallest memory (4.2, 4.3):** **Confirmed** — see **F-V3-1-ADR-audit-2** above. A stated minimum `memory_mb` (above Docker's `6m` minimum and `/tmp`) and a smaller default `tmpfs_mb` (plus reserving the 8 MiB `/tmp` `tmpfs`) are needed.
3. **Docker behaviour claims:**
   - **(a) `docker start --attach` with `--log-driver none`:** **Confirmed** by Docker docs (`https://docs.docker.com/engine/logging/configure/`): `--log-driver none` disables stored logs (`docker logs`), while interactive/attached `docker start --attach` still streams stdout and stderr.
   - **(b) Exit 126/127 and `State.Error` with `--init`:** **Refuted** — see **F-V3-1-ADR-audit-3** above.
   - **(c) `tmpfs` pages count against cgroup v2 memory limit:** **Confirmed** by Docker docs (`https://docs.docker.com/engine/storage/tmpfs/`): `tmpfs` data counts against `--memory` and triggers OOM kill (137) when exceeded.
   - **(d) `docker inspect` field names (compared against `docker inspect minicloud-postgres`):** **Partially inaccurate** — see **F-V3-1-ADR-audit-5** above.

---

## D. Design gaps & owner questions check

- **Exit paths (7.4, 7.6):** Aside from F-1 (reaper race) and F-7 (canary labels), Section 7.4's stop path should explicitly cancel/kill a hung `docker stop` child process when moving to `docker kill` (step 2), and skip `docker kill` if `docker stop` already reports the container is not running.
- **Payload-to-CLI injection:** `env` (`-e NAME=VALUE` with `os/exec` argv and minimal CLI env) and `command` (after `<image>`) are safe; `image` needs the leading-`-` guard noted in F-6. Also note that if an allowlisted image defines an `ENTRYPOINT`, `command` is appended as arguments to it unless `--entrypoint ""` is passed.
- **Contradictions with existing ADRs / code:** F-4 (`Registry.Execute` / `ExecuteAndReport` vs exit codes and declines); `AGENTS.md` section 5 snap line already noted in ADR Section 1.2 / AM-3; no contradictions with ADR-0014, 0016, 0019, 0022, or ADR-0018 D2.
- **Test plan (Section 11):** See **F-V3-1-ADR-audit-7**.
- **Owner questions OD-30 to OD-34:** Options are fair and consequences are honest. One missing detail for OD-32 B (rootless Docker): the owner should know that rootless Docker typically has no AppArmor support (`AppArmorProfile` empty), which requires relaxing the AppArmor check in Sections 6.3 and 8.1 when running rootless (F-5).

---

## Handoff claims re-run & quality gates

- Handoff `reports/claude/V3-1-ADR.md` machine measurements (Section 1): re-run, **match: yes**.
- Handoff `make test-docs` and `make gate` re-run on work tip `6f31a8c` (executed):
  - `make test-docs`: `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.712s`
  - `make gate`:
```
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 874 SKIP 239 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.035s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 660 database skips, each in exactly one target
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
- `make test-db`: not run (design-only task, no persistence change).
- Attacks attempted that did NOT find issues: host-env inheritance via `-e NAME` (blocked by `NAME=VALUE` validation + minimal CLI env), `command` flag smuggling (placed after `IMAGE`), `renewLoop` stopping during container stop (`defer stopRenew()` runs after `Execute` returns).
- Tests added: none (design review only).


---

## Fix round 1 check

Task: V3-1-ADR-audit fix round 1 check (Claude branch `origin/agent/claude/V3-1-ADR` tip `c658966`, merged into `agent/gemini/V3-1-ADR-audit` at `392e4ff`)
Branch: agent/gemini/V3-1-ADR-audit
Work tip (last commit before this report): 392e4ff
Date: 2026-12-08

Verdict: **CHANGES REQUIRED (accept after fixes)** — all 7 original findings (`F-V3-1-ADR-audit-1` to `-7`) are fixed; 2 new **Minor** findings (`F-V3-1-ADR-audit-8`, `F-V3-1-ADR-audit-9`) are raised from the two open notes.

Design review only: no ADR or production files were edited, and no Docker commands were run.

### 1. Original findings status (`F-V3-1-ADR-audit-1` to `-7`)

| Finding | Status | Evidence in `docs/adr/0024-docker-executor.md` |
|---|---|---|
| F-V3-1-ADR-audit-1 (Major — reaper race on zero `State.StartedAt`) | **Fixed** | Section 7.6 item 2: deadline base is `State.StartedAt` when started (`!= 0001-01-01T00:00:00Z`), else top-level `Created` (confirmed by P6); Section 14 row updated. |
| F-V3-1-ADR-audit-2 (Major — minimum `memory_mb` and `tmpfs_mb` headroom) | **Fixed** | Section 4.2: `requirements.memory_mb >= 32` for `container` (citing P4: Docker refuses `< 6m`), `limits.tmpfs_mb` default lowered to `16`, cross-field rule `tmpfs_mb + 8 < requirements.memory_mb` checked by coordinator (`SubmitJobWithRequirements`) and worker; Section 6.2 and Section 11.3 updated. |
| F-V3-1-ADR-audit-3 (Major — `State.Error` and `126`/`127` with `--init`) | **Fixed** | Section 7.5 rewritten as an ordered table separating daemon failure (`State.Status != "exited"` or `State.Error != ""`) from `docker-init` exec failure (`126`/`127` + `[FATAL tini (<pid>)] exec <command[0]> failed:` in stderr tail -> `PERMANENT`), with other `126`/`127` routed to new OD-35; Section 7.2 step 6 relies only on inspected state. |
| F-V3-1-ADR-audit-4 (Major — `Registry.Execute` / `ExecuteAndReport` exit codes & declines) | **Fixed** | New Section 7.7 specifies additive `executor.ExitError`, `executor.DeclineError`, `executor.WithMemoryMB`/`MemoryMB`, `Registry.Execute`/`Classify` updates, `ExecuteAndReport` decline handling, and `DeclineContainerUnavailable` for V3-1b, leaving `Task` unchanged; referenced by Sections 7.2, 8.2, and 12. |
| F-V3-1-ADR-audit-5 (Minor — `docker inspect` paths, missing 6.1 flags, rootless AppArmor) | **Fixed** | Section 6.3 step 2 now has an exact JSON path table (including `Init`, `CgroupnsMode`, `Ulimits`, `RestartPolicy.Name`, `Tmpfs`, `Config.Cmd`, and empty `Mounts`), AppArmor is moved to post-run (Section 7.2 step 6) and started canary (Section 8.1 item 7), and rootless AppArmor differences are noted in Section 8.1 item 4 and OD-32 B. |
| F-V3-1-ADR-audit-6 (Minor — leading `-` in `image`) | **Fixed** | Section 4.2 `image` rule now rejects whitespace and any leading `-` regardless of OD-31; Section 14 row updated. |
| F-V3-1-ADR-audit-7 (Minor — positive controls & canary labels) | **Fixed** | Section 11.2 adds `/proc/net/dev` (`lo` vs bridge `eth0`) and setuid-root + control-container `CapEff`/`NoNewPrivs` positive controls; Section 8.1 items 7–8 label the canary `io.minicloud.managed=1` and `io.minicloud.worker_id=<own ID>`, run the startup reaper before item 7 as well as at item 8, and treat missing `timeout_seconds` as 0 in the deadline reaper. |

### 2. Claude's two corrections to the original audit

1. **`--tmpfs` is NOT in top-level `Mounts` (only `HostConfig.Tmpfs`):** **Accepted.** Claude's P5 probe output (`reports/claude/V3-1-ADR.md`) shows `"Mounts": []`, `"HostConfig.Mounts": null`, and `"HostConfig.Tmpfs": {"/tmp": "rw,nosuid,nodev,size=8m", "/work": "rw,nosuid,nodev,size=64m,mode=1777"}`. Our earlier extrapolation from `minicloud-postgres` (which uses bind/volume mounts, not `--tmpfs`) was inaccurate.
2. **OOM kill can end with exit code `0` (P3):** **Accepted.** Claude's P3 probe output (`reports/claude/V3-1-ADR.md`) shows `dd` inside `sh -c ...` OOM-killed (`dd_rc=137`) while PID 1 (`sh`) survived and exited `0`, producing `OOMKilled=true` and `ExitCode=0`. Checking `State.OOMKilled` before `State.ExitCode` in Section 7.5 is required.

### 3. Review of new ADR sections

- **Section 1.3 (Measured Docker behaviour, P1–P11):** Accurate against `reports/claude/V3-1-ADR.md` probe outputs; P8 is properly caveated as one idle machine.
- **Section 7.5 (Ordered exit table):** Ordering is sound (Timeout -> Cancelled -> Lease lost -> `State.OOMKilled` -> Daemon failure -> `ExitCode == 0` -> `docker-init` exec failure -> other `126`/`127` per OD-35 -> other non-zero -> `Validate` -> pre-start decline).
- **Section 7.7 (Executor and worker changes for V3-1b):** Clean, additive design; passing `requirements.memory_mb` via `WithMemoryMB`/`MemoryMB` closes a real gap. Editorial nit: `### 7.7` appears before `### 7.6` in `docs/adr/0024-docker-executor.md`.
- **After-start AppArmor check (Sections 6.3, 7.2 step 6) & started canary (Section 8.1 item 7):** Correctly addresses P5 (`AppArmorProfile` is `""` before start). The ADR and `reports/claude/V3-1-ADR.md` FR1.5 honestly note that `AppArmorProfile` on a `docker-init` exec-failure canary is not yet measured and will be confirmed in V3-1b (falling back to a known test-image command if needed).
- **OD-35 (Which exits 126 and 127 are PERMANENT):** Options A, B, C are fair with honest consequences; Recommendation A is well-reasoned.

### 4. New findings (from Claude's two open notes)

#### F-V3-1-ADR-audit-8 (Minor) — Image `ENTRYPOINT` interaction with `command` is unspecified
- **Sections:** `docs/adr/0024-docker-executor.md` Sections 4.2, 6.1, 6.3 step 2, 7.5.
- **Evidence (confirmed by code reading of ADR):** `docker create ... <image> <command...>` appends `command` as arguments to the image's `ENTRYPOINT` if the image defines one, rather than executing `command[0]` directly. Section 6.3 step 2 verifies `Config.Cmd` against `command` but does not check `Config.Entrypoint`, Section 6.1 does not pass `--entrypoint ""`, and Section 7.5's `docker-init` check assumes `command[0]` is what `docker-init` execs (`[FATAL tini (<pid>)] exec <command[0]> failed:`).
- **Suggested fix:** Either pass `--entrypoint ""` in Section 6.1 and verify `Config.Entrypoint` is empty in Section 6.3 step 2 (so `command[0]` is always the executable), or explicitly state in Sections 4.2/6.1/6.3 that image `ENTRYPOINT` is preserved and `command` supplies `Cmd` arguments to it (and adjust Section 7.5's `<command[0]>` wording).

#### F-V3-1-ADR-audit-9 (Minor) — Section 7.4 does not require killing/reaping hung `docker stop` (and `docker start --attach`) CLI processes
- **Section:** `docs/adr/0024-docker-executor.md` Section 7.4.
- **Evidence (confirmed by code reading of ADR):** Section 7.4 step 2 states "If the stop call itself has not returned within grace + 5 s: `docker kill mc-<attempt_id>`", and step 4 sets a 20 s total budget. It does not state that the hung `docker stop` child process (and `docker start --attach` if the daemon is hung) must be killed and reaped (e.g. via `exec.CommandContext` sub-budget and `cmd.Wait()`/`WaitDelay`) before proceeding or returning, nor that `docker kill` is skipped/ignored when `docker stop` already exited the container.
- **Suggested fix:** State in Section 7.4 that `docker stop` runs under a `grace + 5 s` sub-context so Go kills and reaps the hung CLI process before running `docker kill` (skipping `docker kill` if the container is already stopped), and that `docker start --attach` is likewise cancelled/reaped within the 20 s stop budget.

### 5. Gates (executed on `392e4ff`)

- `make test-docs`:
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.728s
```
- `make gate`:
```
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
make test-docs
env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 875 SKIP 239 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.049s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 660 database skips, each in exactly one target
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
