# Handoff V3-1-ADR
Task: V3-1-ADR (design the Docker executor; design only, no code)
Branch: agent/claude/V3-1-ADR (based on origin/main at 8c2bc4d)
Work tip (last commit before this report): a82ae47
Date: 2026-12-08

What changed: `docs/adr/0024-docker-executor.md` (new, Status Proposed) in `52be240`; V3-1-ADR row and entry at the end of the Active table and section of `docs/agents/TASKS.md` in `a82ae47`. No code, no migration, no setting. The Docker installation was not changed: only read-only commands were run (below), no container was started.

## 1. Measured on this machine (executed)

Command list and real output, redirected to a file and pasted unchanged except: the `docker info` `Name:` and `ID:` lines and the user name in the `id -nG` line are replaced with `[redacted]` / `[user]` (private host details).

```
$ docker version
Client: Docker Engine - Community
 Version:           29.10.1
 API version:       1.57
 Go version:        go1.27.4
 Git commit:        c48360f
 Built:             Tue Nov 24 19:44:17 2026
 OS/Arch:           linux/amd64
 Context:           default

Server: Docker Engine - Community
 Engine:
  Version:          29.10.1
  API version:      1.57 (minimum version 1.40)
  Go version:       go1.27.4
  Git commit:       54cd494
  Built:            Tue Nov 24 19:44:40 2026
  OS/Arch:          linux/amd64
  Experimental:     false
 containerd:
  Version:          v2.4.2
  GitCommit:        b7a25261e029d68978bbf290df0a62fc819b3c51
 runc:
  Version:          1.5.3
  GitCommit:        v1.5.3-0-g46365c62
 docker-init:
  Version:          0.19.0
  GitCommit:        de40ad0

$ docker info
Client: Docker Engine - Community
 Version:    29.10.1
 Context:    default
 Debug Mode: false
 Plugins:
  buildx: Docker Buildx (Docker Inc.)
    Version:  v0.39.1
    Path:     /usr/libexec/docker/cli-plugins/docker-buildx
  compose: Docker Compose (Docker Inc.)
    Version:  v5.8.1
    Path:     /usr/libexec/docker/cli-plugins/docker-compose

Server:
 Containers: 1
  Running: 1
  Paused: 0
  Stopped: 0
 Images: 3
 Server Version: 29.10.1
 Storage Driver: overlayfs
  driver-type: io.containerd.snapshotter.v1
 Logging Driver: json-file
 Cgroup Driver: systemd
 Cgroup Version: 2
 Plugins:
  Volume: local
  Network: bridge host ipvlan macvlan null overlay
  Log: awslogs fluentd gcplogs gelf journald json-file local splunk syslog
 CDI spec directories:
  /etc/cdi
  /var/run/cdi
 Swarm: inactive
 Runtimes: io.containerd.runc.v2 runc
 Default Runtime: runc
 Init Binary: docker-init
 containerd version: b7a25261e029d68978bbf290df0a62fc819b3c51
 runc version: v1.5.3-0-g46365c62
 init version: de40ad0
 Security Options:
  apparmor
   Profile: default
  seccomp
   Profile: builtin
  cgroupns
 Kernel Version: 7.0.0-44-generic
 Operating System: Zorin OS 18.2
 OSType: linux
 Architecture: x86_64
 CPUs: 12
 Total Memory: 14.85GiB
 Name: [redacted]
 ID: [redacted]
 Docker Root Dir: /var/lib/docker
 Debug Mode: false
 Experimental: false
 Insecure Registries:
  127.0.0.0/8
  ::1/128
 Live Restore Enabled: false
 Firewall Backend: iptables
  EnableUserlandProxy: true
  UserlandProxyPath: /usr/bin/docker-proxy


$ id -nG
[user] adm cdrom sudo dip plugdev users lpadmin sambashare docker

$ ls -l /var/run/docker.sock
srw-rw---- 1 root docker 0 Dec  7 20:19 /var/run/docker.sock

$ dpkg -S /usr/bin/docker
docker-ce-cli: /usr/bin/docker

$ snap list docker
error: no matching snaps installed

$ ls -l /snap/bin/docker
ls: cannot access '/snap/bin/docker': No such file or directory

$ cat /etc/docker/daemon.json
cat: /etc/docker/daemon.json: No such file or directory

$ systemctl is-active docker
active

$ systemctl --user is-active docker
inactive

$ docker context ls
NAME        DESCRIPTION                               DOCKER ENDPOINT               ERROR
default *   Current DOCKER_HOST based configuration   unix:///var/run/docker.sock   

$ uname -r
7.0.0-44-generic

$ stat -fc %T /sys/fs/cgroup
cgroup2fs

$ cat /sys/fs/cgroup/cgroup.controllers
cpuset cpu io memory hugetlb pids rdma misc dmem

$ cat /sys/fs/cgroup/cgroup.subtree_control
cpuset cpu io memory hugetlb pids rdma misc dmem

$ cat /sys/fs/cgroup/user.slice/user-1000.slice/user@1000.service/cgroup.controllers
cpu memory pids

$ systemctl show user@1000.service -p Delegate -p DelegateControllers
Delegate=yes
DelegateControllers=cpu memory pids

$ sysctl kernel.apparmor_restrict_unprivileged_userns
kernel.apparmor_restrict_unprivileged_userns = 0

$ cat /proc/sys/user/max_user_namespaces
53584

$ grep -c . /etc/subuid
1

$ which rootlesskit dockerd-rootless-setuptool.sh
/usr/bin/rootlesskit
/usr/bin/dockerd-rootless-setuptool.sh

```

Read from it:
- Docker 29.10.1 (API 1.57, minimum 1.40), apt package `docker-ce-cli`, **not a snap** (`snap list docker`: no snap; `/snap/bin/docker` absent). Conflict with `AGENTS.md` section 5 ("Docker is a snap install and cannot read `/tmp`"); ADR-0024 Section 1.2 proposes the one-line correction (AM-3) and the design passes no host path to Docker, so it does not depend on the answer.
- Rootful daemon; socket `root:docker` 0660; the owner's user is in group `docker`, so it reaches the daemon without sudo (root-equivalent).
- Rootless not set up but possible: `rootlesskit` and `dockerd-rootless-setuptool.sh` installed, a subuid range, `apparmor_restrict_unprivileged_userns = 0`; the user manager has `cpu memory pids` delegated (enough for `--memory`, `--cpus`, `--pids-limit`).
- cgroup v2, systemd driver; seccomp `builtin` and AppArmor `default` active; no userns-remap.
- Kernel 7.0.0-44-generic, 12 CPUs, 14.85 GiB.

## 2. Design in one page (ADR-0024)

- **Job model:** new task type `container` in the existing `task_type` and `payload` fields (image by digest, `command` argument array, `env`, `limits` for CPU, PIDs, `tmpfs` size). `requirements.memory_mb` is required and is the container's hard memory limit, so ADR-0023 admission reserves exactly what the kernel enforces. No new `/v1` field, no migration.
- **Off by default, both sides:** the coordinator registers the `container` validator only when enabled; a worker adds `container` to its existing task list only after a startup self-check (Docker reachable, cgroup v2, seccomp and AppArmor active, explicit `MINICLOUD_WORKER_ID`, an allowlisted image present, a canary created and verified). Old workers never get container jobs (placement already matches task types); old coordinators reject the type.
- **Isolation (fixed, not per job):** `--network none`, `--read-only`, `tmpfs` workspace `/work` (size-capped, counted in memory, gone with the container: no host directory, so no path attacks and no `/tmp` issue), `--cap-drop ALL`, `no-new-privileges`, default seccomp and AppArmor, `--user 65534:65534`, memory without swap, `--cpus`, `--pids-limit`, file ulimits, private namespaces, `--init`, no mounts, no socket, only payload env, `--log-driver none` (an output flood never reaches host disk).
- **Fail closed:** `docker create`, then `docker inspect` and compare every isolation field, then start. A mismatch removes the container, declines the job, and marks the worker's container capability broken until restart.
- **Docker access:** the `docker` CLI through `os/exec` with an argument array, absolute path, minimal environment, empty CLI config dir. No new dependency (SDK not proposed).
- **Lifecycle:** name `mc-<attempt_id>`, labels `io.minicloud.*`; stdout first 64 KiB kept and the rest drained, stderr last 8 KiB into the 10 KiB error text; one stop path for timeout, cancel, lease loss and shutdown (`docker stop` with grace, `docker kill`, `docker rm -f`, own budget); reaper at worker start (own worker ID) and every 60 s (deadline from Docker's `StartedAt` + timeout + 2 leases); MiniCloud only ever touches labelled containers (`minicloud-postgres` is safe).
- **Failure classes:** non-zero exit UNKNOWN, timeout TRANSIENT, command not found PERMANENT, OOM per OD-34; image missing, daemon down or verification mismatch is a new decline reason `container_unavailable` (no retry used, decline cap bounds it).
- **Tests:** `docker` build tag, `make test-docker` (heavy, FAIL not SKIP when Docker is absent, never pulls, never restarts Docker, per-run labels and leftover checks, own-database guard); escape probes, limit tests and lifecycle tests listed in Section 11.
- **Slices:** V3-1a validation and setting (Gemini), V3-1b runner and self-check (Claude), V3-1c stop path and reapers (Claude), V3-1d test suite (Claude, Gemini audits), V3-1e OD-32 runbook and gate evidence (Gemini).

## 3. Owner questions (ADR-0024 Section 15)

- **OD-30 who may run container jobs:** A owner only, off by default until V3-2 / B any API client once enabled / C none before V3-2. Recommendation **A**.
- **OD-31 image policy:** A digest allowlist, pre-pulled, worker never pulls / B any image by digest, pulled on demand / C any image by tag. Recommendation **A**.
- **OD-32 Docker access:** A rootful + `docker` group (today) / B rootless for a dedicated account / C rootful + userns-remap / D socket proxy. Recommendation **A for slices V3-1a to V3-1d, B before the V3-1 gate**.
- **OD-33 network in V3:** A never / B opt-in egress-only bridge / C allowlisting proxy. Recommendation **A**.
- **OD-34 OOM kill class:** A PERMANENT / B UNKNOWN (retryable). Recommendation **A**.

## 4. Commands run (executed)

`make test-docs` (output file pasted unchanged):
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.746s
```
`make gate` (status lines, pasted unchanged):
```
ok:     go version go1.27.4
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 874 SKIP 239 FAIL 0
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.035s
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
`make test-db` not run: docs only, no persistence change.

## 5. Known gaps, open risks, questions

- Nothing was executed against Docker beyond the read-only commands in section 1; every container behaviour in the ADR is **designed, not executed** (or **inferred** where stated, for example the per-attempt overhead of a few MiB).
- The decline reason `container_unavailable` needs an additive change to ADR-0023 and `docs/protocol.md` (AM-1).
- The deadline reaper lets an orphan of a worker that never restarts run until its timeout plus margin (up to the 24 h maximum timeout); it is a duplicate run and unreserved resource use. Accepted as at-least-once, but the owner should know.
- With OD-32 A the worker account is root-equivalent; the development slices should use test images only.
- Conflict for the docs sync: `AGENTS.md` section 5 snap line (section 1 above).
- OD numbers: OD-30 to OD-34 are taken from the brief; the docs sync copies them to `docs/post-v1/OPEN_DECISIONS.md` and should check no other task used them meanwhile.

## 6. Security review

- Assumptions challenged: that Docker applies every flag (answered by create-inspect-verify); that `-e NAME` is harmless (it copies the CLI's environment, so only `NAME=VALUE` is allowed and the CLI gets a minimal environment); that the default `json-file` log driver is fine (an output flood would fill host disk, so `none`); that a host workspace is needed (replaced by `tmpfs`); that worker IDs are stable (they are not by default, `cmd/worker/main.go`, so container workers require `MINICLOUD_WORKER_ID`); that the reaper can scan all containers (it would see `minicloud-postgres`, so it filters by label).
- Not tested: everything in ADR-0024 Section 11 (planned).
- Findings: none new in code (design only). Documentation conflict above, **confirmed by executed commands**.

## 7. Final message to the owner

ADR-0024 (Docker executor, V3-1) is written as Proposed; design only, nothing in the Docker installation changed. A container job is a new `container` task type in the existing fields, with `requirements.memory_mb` as its hard memory limit; it is off by default; every container has no network, a read-only image, a memory-backed scratch folder, no privileges and hard limits; the worker checks every isolation setting after creating the container and refuses to start it if one is missing; one stop path plus a label-based reaper cleans up on every exit. Measured: Docker here is the apt package, not a snap (AGENTS.md section 5 is out of date), rootful, and your user is in the `docker` group (root-equivalent); rootless is possible. Gates: `make test-docs` ok, `make gate` passed (874 pass, 239 skip, 0 fail).

Your questions:
- OD-30 who may run container jobs: recommend owner only, off by default until V3-2 authentication.
- OD-31 images: recommend a digest allowlist, pulled by hand, the worker never pulls.
- OD-32 Docker access: recommend today's `docker` group for development slices, rootless Docker before the V3-1 gate.
- OD-33 network: recommend none in V3.
- OD-34 out-of-memory kill: recommend PERMANENT (no retry).

Branch `agent/claude/V3-1-ADR`, work tip `a82ae47`, report in the next commit. Gemini audits next.


---

## Fix round 1

Task: V3-1-ADR fix round 1 (audit `reports/gemini/V3-1-ADR-audit.md` on `origin/agent/gemini/V3-1-ADR-audit`, tip `3f2dbc9`, verdict CHANGES REQUIRED). Branch `agent/claude/V3-1-ADR`, from `7146fd5`, `origin/main` merged first (`7bf0904`; `docs/agents/TASKS.md` conflict: both sides kept, nothing else changed). Date 2026-12-08. Only the ADR, the TASKS.md entry and this report changed; no Go code, no Makefile, no tests, no migration.

### FR1.1 Findings

| Finding | Result | Commit | What changed and why |
|---|---|---|---|
| F-V3-1-ADR-audit-1 (Major, reaper race) | **Fixed**; audit right | `452a49a` | Section 7.6 item 2: deadline base is `State.StartedAt` once started, else top-level `Created`. P6 measured `StartedAt` = `0001-01-01T00:00:00Z` and `Status` `created` after create, so the old rule would have removed containers mid-verify. Section 14 row updated. |
| F-V3-1-ADR-audit-2 (Major, memory minimum) | **Fixed**; audit right | `4282e12` | Section 4.2: `memory_mb` at least 32 for `container` (P4: Docker refuses below 6 MiB, "Minimum memory limit allowed is 6MB"); `tmpfs_mb` default 16 (was 64); rule `tmpfs_mb + 8 < memory_mb` (P3: `tmpfs` pages count against `--memory`). The cross-field check runs in the coordinator at submission (the task's `Validate` sees only the payload) and again on the worker. Section 6.2 and Section 11.3: past memory the writer is OOM-killed, not ENOSPC; new limit test. |
| F-V3-1-ADR-audit-3 (Major, 126/127 with `--init`) | **Fixed**; audit right, the ADR was wrong | `2300ef7` | P2: with `--init`, `docker start` succeeds, `State.Error` is `""`, exit 127/126, stderr `[FATAL tini (7)] exec ... failed: ...`; `State.Error` is set only without `--init`. Section 7.5 rewritten as an ordered table: OOM first, then daemon failure (`State.Status` not `exited` or `State.Error` set), success, docker-init exec failure (PERMANENT), other 126/127 (OD-35), other non-zero (UNKNOWN). Section 7.2 step 6: the CLI exit code mirrors the program's code (P2), so only the inspected state is used. **New owner question OD-35** (which 126/127 are PERMANENT; the task named this as the missing question). AM-2 names OD-35. |
| F-V3-1-ADR-audit-4 (Major, exit code and decline) | **Fixed** (design only) | `bee178d` | New Section 7.7: `executor.ExitError{Code, Class, Msg}` read by `Registry.Execute` (code 1..255, else 1) and `Classify` (`LEASE_EXPIRED` or empty gives UNKNOWN); `executor.DeclineError{Reason}` passed through and turned into `deliverDecline` by `ExecuteAndReport` right after `registry.Execute`; `executor.WithMemoryMB`/`MemoryMB` context helpers so the task gets `requirements.memory_mb` (its `--memory`), which the audit did not raise but the task cannot work without. Decline only before `docker start`. `Task` interface unchanged. Unit tests for V3-1b listed. Sections 7.2, 8.2 and the V3-1b slice row point to it. |
| F-V3-1-ADR-audit-5 (Minor, inspect paths) | **Fixed**, with one correction to the audit | `fdacea0`, `a7e7376` | Section 6.3 step 2 is now a table of exact JSON paths and required values, all measured in P5, including `Init`, `CgroupnsMode`, `Ulimits`, `RestartPolicy.Name`, `Tmpfs`, `Config.Cmd`. **Audit correction:** `--tmpfs` mounts do **not** appear in top-level `Mounts` (P5: `Mounts` is `[]`, `HostConfig.Mounts` `null`); they appear only in `HostConfig.Tmpfs`. **New fact the audit and the ADR both missed:** `AppArmorProfile` is `""` until start, then `docker-default` (P5), so the old pre-start check would have refused every job. AppArmor is now checked after the run (Section 7.2 step 6) and by a started canary (Section 8.1 item 7, docker-init exec of a missing command so no image code runs; whether the profile is filled in on that path is not measured, V3-1b confirms). Rootless note added to Section 8.1 item 4 and OD-32 B (not measured; rootless is not set up). Section 6.1: Docker mounts `--tmpfs` `noexec` (P7), kept. Decision summary item 6 updated. |
| F-V3-1-ADR-audit-6 (Minor, leading `-`) | **Fixed**; audit right | `d125f75` | Section 4.2 `image`: no whitespace, must not start with `-`, whatever OD-31 says. Section 14 row updated. |
| F-V3-1-ADR-audit-7 (Minor, positive controls, canary) | **Fixed**; audit right | `53a7cda` | Section 11.2: network egress asserts `/proc/net/dev` lists only `lo` (control: default bridge shows `eth0`); privilege escalation first finds a setuid-root file in the image (fails if none) and proves the `CapEff`/`NoNewPrivs` reading in a control container. Section 8.1: canary named `mc-canary-<random hex>` with `io.minicloud.managed=1` and `io.minicloud.worker_id`; startup reaper runs before the canary too; a label-only canary (no timeout label) gets timeout 0 in the deadline reaper. |

Also changed: `6ab5a4f` adds ADR Section 1.3 "Measured Docker behaviour" (P1 to P11, `[Measured: FR1 Pn]` label defined in the Labels list) and replaces "Open until measured" with the one-machine P8 number. OD-30 to OD-34 are unchanged and still open.

Gemini's other claims checked against Part 2: P1 (attach with `--log-driver none` streams both, separately): audit right. P3 (`tmpfs` counts against `--memory`): audit right, but the outcome is an OOM kill of the writer with `OOMKilled` true and possibly exit code **0** (P3), not necessarily 137; Section 7.5 now checks `OOMKilled` before the exit code. P10 (flag smuggling): audit right, `Privileged` false.

### FR1.2 Part 2 results (real containers)

Image pulled once: `docker pull busybox:1.37`, digest `sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec`; afterwards only `busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec`. Image kept for V3-1d. Every container `--network none`, labels `io.minicloud.managed=1` and `io.minicloud.test_run=v3-1-probe`, name `mc-probe-<n>`. Scripts in `~/mc-docker-probe/`, deleted at the end. No sudo, no daemon change, `minicloud-postgres` untouched.

| # | Result (Docker 29.10.1, this machine, 2026-12-08) | ADR or audit contradicted? |
|---|---|---|
| P1 | stdout and stderr separate on `start -a`; `docker logs` errors | no |
| P2 | `--init`: exit 127/126, `State.Error` `""`, tini line on stderr, `docker start` rc = program code. No init: `docker start` rc 1, `Status` `created`, `State.Error` set. `sh -c nonexistent`: 127 both ways | **ADR wrong** (Section 7.5); audit right |
| P3 | 48 MiB into 64 MiB `tmpfs` under `--memory 32m`: writer killed at ~30 MiB, `OOMKilled` true, `ExitCode` 0 | ADR rule incomplete (fixed); audit's "137" not always true |
| P4 | 4m, 5m refused ("Minimum memory limit allowed is 6MB"); 6m, 8m run | ADR lacked a minimum (fixed) |
| P5 | paths in ADR Section 6.3; `Mounts` `[]` with `--tmpfs`; `AppArmorProfile` `""` before start | **ADR wrong** (AppArmor pre-start); **audit wrong** (`Mounts` holds tmpfs) |
| P6 | `Status` `created`, `StartedAt` zero, `Created` set | ADR wrong (Section 7.6); audit right |
| P7 | nobody; `/work`, `/tmp` writable; `/`, `/etc` EROFS; `--tmpfs` is `noexec` | no (noexec now stated) |
| P8 | total min 217 / median 221.5 / max 253 ms (10 runs) | no claim before |
| P9 | `env -i PATH=/usr/bin:/bin` + empty `--config`: create, start, rm work | no |
| P10 | `--privileged` after image reaches the program; `Privileged` false | no |
| P11 | `OOMKilled` true, `ExitCode` 137 | no |

### FR1.3 Probe commands and real output

Probe script (`~/mc-docker-probe/probes.sh`, run as `bash ~/mc-docker-probe/probes.sh 2>&1 | tee ~/mc-docker-probe/probes.log`):

```bash
#!/bin/bash
# V3-1-ADR fix round 1, Part 2 probes. Every container: --network none, probe labels, name mc-probe-<n>.
cd "$(dirname "$0")"
IMG=busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
L=(--network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe)
n=0
run() { echo "\$ $*"; "$@"; echo "[rc=$?]"; }
st() { docker inspect "$1" --format 'ExitCode={{.State.ExitCode}} Error={{printf "%q" .State.Error}} OOMKilled={{.State.OOMKilled}} Status={{.State.Status}}'; }
nm() { n=$((n+1)); N=mc-probe-$n; }

echo "=== P1 attach with --log-driver none"
nm; run docker create --name $N "${L[@]}" --log-driver none $IMG sh -c 'echo to-stdout; echo to-stderr >&2'
echo "\$ docker start -a $N >p1.out 2>p1.err"; docker start -a $N >p1.out 2>p1.err; echo "[rc=$?]"
echo "p1.out: $(cat p1.out)"; echo "p1.err: $(cat p1.err)"
run docker logs $N
docker rm -f $N >/dev/null

echo "=== P2 missing / non-executable command"
p2() { # $1 label, rest: create args after name/labels
  local lab=$1; shift; nm
  echo "--- $lab"
  run docker create --name $N "${L[@]}" --log-driver none "$@"
  echo "\$ docker start -a $N"; docker start -a $N >p2.out 2>p2.err; echo "[rc=$?]"
  echo "stdout: $(cat p2.out)"; echo "stderr: $(cat p2.err)"; st $N
  docker rm -f $N >/dev/null
}
p2 "nonexistent, --init"     --init $IMG /nonexistent
p2 "nonexistent, no init"    $IMG /nonexistent
p2 "non-executable, --init"  --init $IMG /etc/passwd
p2 "non-executable, no init" $IMG /etc/passwd
p2 "sh -c nonexistent, --init" --init $IMG sh -c nonexistent
p2 "sh -c nonexistent, no init" $IMG sh -c nonexistent
p2 "sh -c 'exit 126', --init" --init $IMG sh -c 'exit 126'

echo "=== P3 tmpfs writes vs --memory"
nm; run docker create --name $N "${L[@]}" --log-driver none --memory 32m --memory-swap 32m --tmpfs /work:rw,size=64m $IMG sh -c 'dd if=/dev/zero of=/work/f bs=1M count=48; echo dd_rc=$?; ls -l /work/f'
echo "\$ docker start -a $N"; docker start -a $N; echo "[rc=$?]"; st $N
docker rm -f $N >/dev/null

echo "=== P4 smallest --memory"
for m in 4m 5m 6m 8m; do nm; run docker create --name $N "${L[@]}" --memory $m $IMG true; docker rm -f $N >/dev/null 2>&1; done
echo "--- 6m and 8m actually start?"
for m in 6m 8m; do nm; docker create --name $N "${L[@]}" --log-driver none --memory $m --memory-swap $m $IMG true >/dev/null; echo "\$ docker start -a $N (memory $m)"; docker start -a $N; echo "[rc=$?]"; st $N; docker rm -f $N >/dev/null; done

echo "=== P5/P6 full ADR 6.1 flag set, created not started"
nm; P5=$N
run docker create --name $P5 "${L[@]}" --read-only \
  --tmpfs /work:rw,nosuid,nodev,size=64m,mode=1777 --workdir /work --tmpfs /tmp:rw,nosuid,nodev,size=8m \
  --cap-drop ALL --security-opt no-new-privileges --user 65534:65534 \
  --memory 256m --memory-swap 256m --cpus 1 --pids-limit 256 \
  --ulimit nofile=1024:1024 --ulimit core=0 --ipc private --cgroupns private --init \
  --log-driver none --restart no $IMG sh -c 'echo hello'
docker inspect $P5 > p5.json
jq '.[0] | {
 "HostConfig.NetworkMode":.HostConfig.NetworkMode, "HostConfig.ReadonlyRootfs":.HostConfig.ReadonlyRootfs,
 "HostConfig.CapDrop":.HostConfig.CapDrop, "HostConfig.CapAdd":.HostConfig.CapAdd,
 "HostConfig.SecurityOpt":.HostConfig.SecurityOpt, "HostConfig.Privileged":.HostConfig.Privileged,
 "HostConfig.Memory":.HostConfig.Memory, "HostConfig.MemorySwap":.HostConfig.MemorySwap,
 "HostConfig.NanoCpus":.HostConfig.NanoCpus, "HostConfig.PidsLimit":.HostConfig.PidsLimit,
 "HostConfig.Binds":.HostConfig.Binds, "HostConfig.Mounts":.HostConfig.Mounts, "Mounts":.Mounts,
 "HostConfig.Tmpfs":.HostConfig.Tmpfs, "HostConfig.Devices":.HostConfig.Devices,
 "HostConfig.IpcMode":.HostConfig.IpcMode, "HostConfig.PidMode":.HostConfig.PidMode,
 "HostConfig.UTSMode":.HostConfig.UTSMode, "HostConfig.UsernsMode":.HostConfig.UsernsMode,
 "HostConfig.CgroupnsMode":.HostConfig.CgroupnsMode, "HostConfig.Init":.HostConfig.Init,
 "HostConfig.Ulimits":.HostConfig.Ulimits, "HostConfig.RestartPolicy":.HostConfig.RestartPolicy,
 "HostConfig.LogConfig":.HostConfig.LogConfig, "HostConfig.VolumesFrom":.HostConfig.VolumesFrom,
 "Config.User":.Config.User, "Config.WorkingDir":.Config.WorkingDir, "Config.Entrypoint":.Config.Entrypoint, "Config.Cmd":.Config.Cmd,
 "AppArmorProfile":.AppArmorProfile, "HostConfig.AppArmorProfile":.HostConfig.AppArmorProfile,
 "Created":.Created, "State.Status":.State.Status, "State.StartedAt":.State.StartedAt, "State.FinishedAt":.State.FinishedAt }' p5.json
echo "--- P5 start it once (canary sanity)"; echo "\$ docker start -a $P5"; docker start -a $P5; echo "[rc=$?]"
docker inspect $P5 --format 'after start: AppArmorProfile={{.AppArmorProfile}} StartedAt={{.State.StartedAt}}'
docker rm -f $P5 >/dev/null

echo "=== P7 non-root + read-only write barrier (ADR /tmp flags, no mode on /tmp)"
nm; run docker create --name $N "${L[@]}" --log-driver none --user 65534:65534 --read-only \
  --tmpfs /work:rw,nosuid,nodev,size=16m,mode=1777 --workdir /work --tmpfs /tmp:rw,nosuid,nodev,size=8m $IMG sh -c '
  id; for p in /work/a /tmp/a /a /etc/a; do if echo x > $p 2>/tmp/e || echo x > $p 2>/work/e; then echo "write $p: ok"; else echo "write $p: FAIL $(cat /work/e 2>/dev/null)"; fi; done
  ls -ld /work /tmp; grep -E "/work|/tmp" /proc/mounts'
echo "\$ docker start -a $N"; docker start -a $N 2>&1; echo "[rc=$?]"
docker rm -f $N >/dev/null

echo "=== P9 minimal env + empty config"
nm
run env -i PATH=/usr/bin:/bin docker --config $PWD/emptycfg create --name $N "${L[@]}" --log-driver none $IMG echo p9-ok
run env -i PATH=/usr/bin:/bin docker --config $PWD/emptycfg start -a $N
run env -i PATH=/usr/bin:/bin docker --config $PWD/emptycfg rm $N
echo "emptycfg contents after: $(ls -A emptycfg)"

echo "=== P10 flag smuggling after image"
nm; run docker create --name $N "${L[@]}" --log-driver none $IMG echo --privileged
echo "\$ docker start -a $N"; docker start -a $N; echo "[rc=$?]"
docker inspect $N --format 'HostConfig.Privileged={{.HostConfig.Privileged}} Config.Cmd={{json .Config.Cmd}}'
docker rm -f $N >/dev/null

echo "=== P11 OOM kill (anonymous memory past --memory 32m)"
nm; run docker create --name $N "${L[@]}" --log-driver none --memory 32m --memory-swap 32m $IMG sh -c 'x=$(head -c 64000000 /dev/zero | tr "\0" a); echo len=${#x}'
echo "\$ docker start -a $N"; docker start -a $N; echo "[rc=$?]"; st $N
docker rm -f $N >/dev/null
```

Pull:

```
$ docker pull busybox:1.37
Digest: sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
Status: Downloaded newer image for busybox:1.37
docker.io/library/busybox:1.37
$ docker image inspect busybox:1.37 --format '{{index .RepoDigests 0}} {{.Id}}'
busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
```

Output of the probe script (P1 to P7, P9 to P11):

```
=== P1 attach with --log-driver none
$ docker create --name mc-probe-1 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c echo to-stdout; echo to-stderr >&2
44722c592314941ed3b2c62d328499c3d108d29e91b6ff3e75f06b0708e46cf8
[rc=0]
$ docker start -a mc-probe-1 >p1.out 2>p1.err
[rc=0]
p1.out: to-stdout
p1.err: to-stderr
$ docker logs mc-probe-1
Error response from daemon: configured logging driver does not support reading
[rc=1]
=== P2 missing / non-executable command
--- nonexistent, --init
$ docker create --name mc-probe-2 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none --init busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec /nonexistent
e930b2b5b78f4bca30d7b108a4aabf0c10860b40cb155854b32e962a6185a3c0
[rc=0]
$ docker start -a mc-probe-2
[rc=127]
stdout: 
stderr: [FATAL tini (7)] exec /nonexistent failed: No such file or directory
ExitCode=127 Error="" OOMKilled=false Status=exited
--- nonexistent, no init
$ docker create --name mc-probe-3 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec /nonexistent
fb9f43a8abe438efbb3ae359f519e286653c3475bc85d04028cbc3ac1d9881d0
[rc=0]
$ docker start -a mc-probe-3
[rc=1]
stdout: 
stderr: Error response from daemon: failed to create task for container: failed to create shim task: OCI runtime create failed: runc create failed: unable to start container process: error during container init: exec: "/nonexistent": stat /nonexistent: no such file or directory
ExitCode=127 Error="failed to create task for container: failed to create shim task: OCI runtime create failed: runc create failed: unable to start container process: error during container init: exec: \"/nonexistent\": stat /nonexistent: no such file or directory" OOMKilled=false Status=created
--- non-executable, --init
$ docker create --name mc-probe-4 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none --init busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec /etc/passwd
1b9f318c0cb7dbdf73c94d9c36f87bde5fd66ad9027eeb9c4f19394ea7b6ed42
[rc=0]
$ docker start -a mc-probe-4
[rc=126]
stdout: 
stderr: [FATAL tini (7)] exec /etc/passwd failed: Permission denied
ExitCode=126 Error="" OOMKilled=false Status=exited
--- non-executable, no init
$ docker create --name mc-probe-5 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec /etc/passwd
e9a7246667617010874b88ab93c4d12345c2afff60a7375c339cde691ef5d882
[rc=0]
$ docker start -a mc-probe-5
[rc=1]
stdout: 
stderr: Error response from daemon: failed to create task for container: failed to create shim task: OCI runtime create failed: runc create failed: unable to start container process: error during container init: exec: "/etc/passwd": permission denied
ExitCode=126 Error="failed to create task for container: failed to create shim task: OCI runtime create failed: runc create failed: unable to start container process: error during container init: exec: \"/etc/passwd\": permission denied" OOMKilled=false Status=created
--- sh -c nonexistent, --init
$ docker create --name mc-probe-6 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none --init busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c nonexistent
6b51d72031e49eb63b9f7f6e0fa4c6a30237d7be54b471d8aa5efc30aaa3de75
[rc=0]
$ docker start -a mc-probe-6
[rc=127]
stdout: 
stderr: sh: nonexistent: not found
ExitCode=127 Error="" OOMKilled=false Status=exited
--- sh -c nonexistent, no init
$ docker create --name mc-probe-7 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c nonexistent
196b757535e1961add75182a9fa75dc739620ccb60f4306439b3bff0d0576fc2
[rc=0]
$ docker start -a mc-probe-7
[rc=127]
stdout: 
stderr: sh: nonexistent: not found
ExitCode=127 Error="" OOMKilled=false Status=exited
--- sh -c 'exit 126', --init
$ docker create --name mc-probe-8 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none --init busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c exit 126
8e9bdde5b537ee9de84f30e0ed6d9d68c70624b8f849029333c26ce41263953b
[rc=0]
$ docker start -a mc-probe-8
[rc=126]
stdout: 
stderr: 
ExitCode=126 Error="" OOMKilled=false Status=exited
=== P3 tmpfs writes vs --memory
$ docker create --name mc-probe-9 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none --memory 32m --memory-swap 32m --tmpfs /work:rw,size=64m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c dd if=/dev/zero of=/work/f bs=1M count=48; echo dd_rc=$?; ls -l /work/f
2c160c03b5905a975bbbf99b87ea9c0e2e37b412cf94a801b54a06e50f5c7b31
[rc=0]
$ docker start -a mc-probe-9
Killed
dd_rc=137
-rw-r--r--    1 root     root      31375360 Dec  8 18:06 /work/f
[rc=0]
ExitCode=0 Error="" OOMKilled=true Status=exited
=== P4 smallest --memory
$ docker create --name mc-probe-10 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --memory 4m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec true
Error response from daemon: Minimum memory limit allowed is 6MB
[rc=1]
$ docker create --name mc-probe-11 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --memory 5m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec true
Error response from daemon: Minimum memory limit allowed is 6MB
[rc=1]
$ docker create --name mc-probe-12 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --memory 6m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec true
d26dc5d1bd1f76df5564e0c01fa8cce1b0ae7e122227d6a82bf84373c913a48a
[rc=0]
$ docker create --name mc-probe-13 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --memory 8m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec true
3ca3e10af8e298a718ce9a1cba696c675c2e294ffd3f6466ab15cddd2bc2dbe5
[rc=0]
--- 6m and 8m actually start?
$ docker start -a mc-probe-14 (memory 6m)
[rc=0]
ExitCode=0 Error="" OOMKilled=false Status=exited
$ docker start -a mc-probe-15 (memory 8m)
[rc=0]
ExitCode=0 Error="" OOMKilled=false Status=exited
=== P5/P6 full ADR 6.1 flag set, created not started
$ docker create --name mc-probe-16 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --read-only --tmpfs /work:rw,nosuid,nodev,size=64m,mode=1777 --workdir /work --tmpfs /tmp:rw,nosuid,nodev,size=8m --cap-drop ALL --security-opt no-new-privileges --user 65534:65534 --memory 256m --memory-swap 256m --cpus 1 --pids-limit 256 --ulimit nofile=1024:1024 --ulimit core=0 --ipc private --cgroupns private --init --log-driver none --restart no busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c echo hello
063b848ffdc7c1e00488afcb438f68a2de95a36de9a2de083a3c83492520bdd6
[rc=0]
{
  "HostConfig.NetworkMode": "none",
  "HostConfig.ReadonlyRootfs": true,
  "HostConfig.CapDrop": [
    "ALL"
  ],
  "HostConfig.CapAdd": null,
  "HostConfig.SecurityOpt": [
    "no-new-privileges"
  ],
  "HostConfig.Privileged": false,
  "HostConfig.Memory": 268435456,
  "HostConfig.MemorySwap": 268435456,
  "HostConfig.NanoCpus": 1000000000,
  "HostConfig.PidsLimit": 256,
  "HostConfig.Binds": null,
  "HostConfig.Mounts": null,
  "Mounts": [],
  "HostConfig.Tmpfs": {
    "/tmp": "rw,nosuid,nodev,size=8m",
    "/work": "rw,nosuid,nodev,size=64m,mode=1777"
  },
  "HostConfig.Devices": [],
  "HostConfig.IpcMode": "private",
  "HostConfig.PidMode": "",
  "HostConfig.UTSMode": "",
  "HostConfig.UsernsMode": "",
  "HostConfig.CgroupnsMode": "private",
  "HostConfig.Init": true,
  "HostConfig.Ulimits": [
    {
      "Name": "core",
      "Hard": 0,
      "Soft": 0
    },
    {
      "Name": "nofile",
      "Hard": 1024,
      "Soft": 1024
    }
  ],
  "HostConfig.RestartPolicy": {
    "Name": "no",
    "MaximumRetryCount": 0
  },
  "HostConfig.LogConfig": {
    "Type": "none",
    "Config": {}
  },
  "HostConfig.VolumesFrom": null,
  "Config.User": "65534:65534",
  "Config.WorkingDir": "/work",
  "Config.Entrypoint": null,
  "Config.Cmd": [
    "sh",
    "-c",
    "echo hello"
  ],
  "AppArmorProfile": "",
  "HostConfig.AppArmorProfile": null,
  "Created": "2026-12-08T18:06:39.554411246Z",
  "State.Status": "created",
  "State.StartedAt": "0001-01-01T00:00:00Z",
  "State.FinishedAt": "0001-01-01T00:00:00Z"
}
--- P5 start it once (canary sanity)
$ docker start -a mc-probe-16
hello
[rc=0]
after start: AppArmorProfile=docker-default StartedAt=2026-12-08T18:06:39.615168103Z
=== P7 non-root + read-only write barrier (ADR /tmp flags, no mode on /tmp)
$ docker create --name mc-probe-17 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none --user 65534:65534 --read-only --tmpfs /work:rw,nosuid,nodev,size=16m,mode=1777 --workdir /work --tmpfs /tmp:rw,nosuid,nodev,size=8m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c 
  id; for p in /work/a /tmp/a /a /etc/a; do if echo x > $p 2>/tmp/e || echo x > $p 2>/work/e; then echo "write $p: ok"; else echo "write $p: FAIL $(cat /work/e 2>/dev/null)"; fi; done
  ls -ld /work /tmp; grep -E "/work|/tmp" /proc/mounts
fcf36c2da0e99aa6c53ad198c6dafb52c598f8a5c4c20ae19d45a02b73787506
[rc=0]
$ docker start -a mc-probe-17
uid=65534(nobody) gid=65534(nobody) groups=65534(nobody)
write /work/a: ok
write /tmp/a: ok
sh: can't create /a: Read-only file system
sh: can't create /a: Read-only file system
write /a: FAIL 
sh: can't create /etc/a: Read-only file system
sh: can't create /etc/a: Read-only file system
write /etc/a: FAIL 
drwxrwxrwt    2 root     root            80 Dec  8 18:06 /tmp
drwxrwxrwt    2 root     root            60 Dec  8 18:06 /work
overlay / overlay ro,relatime,lowerdir=/var/lib/containerd/io.containerd.snapshotter.v1.overlayfs/snapshots/136/fs:/var/lib/containerd/io.containerd.snapshotter.v1.overlayfs/snapshots/107/fs,upperdir=/var/lib/containerd/io.containerd.snapshotter.v1.overlayfs/snapshots/137/fs,workdir=/var/lib/containerd/io.containerd.snapshotter.v1.overlayfs/snapshots/137/work,nouserxattr 0 0
tmpfs /tmp tmpfs rw,nosuid,nodev,noexec,relatime,size=8192k,inode64 0 0
tmpfs /work tmpfs rw,nosuid,nodev,noexec,relatime,size=16384k,inode64 0 0
[rc=0]
=== P9 minimal env + empty config
$ env -i PATH=/usr/bin:/bin docker --config /home/neelesh/mc-docker-probe/emptycfg create --name mc-probe-18 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec echo p9-ok
6762e75ed2310f77dcc107002cda4939254157651542d2d15d7ab5ea74440e2c
[rc=0]
$ env -i PATH=/usr/bin:/bin docker --config /home/neelesh/mc-docker-probe/emptycfg start -a mc-probe-18
p9-ok
[rc=0]
$ env -i PATH=/usr/bin:/bin docker --config /home/neelesh/mc-docker-probe/emptycfg rm mc-probe-18
mc-probe-18
[rc=0]
emptycfg contents after: 
=== P10 flag smuggling after image
$ docker create --name mc-probe-19 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec echo --privileged
48662b7f3ff41914675fbfca16059beb7138ed8ec3f4f55d8493566226d86dce
[rc=0]
$ docker start -a mc-probe-19
--privileged
[rc=0]
HostConfig.Privileged=false Config.Cmd=["echo","--privileged"]
=== P11 OOM kill (anonymous memory past --memory 32m)
$ docker create --name mc-probe-20 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none --memory 32m --memory-swap 32m busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec sh -c x=$(head -c 64000000 /dev/zero | tr "\0" a); echo len=${#x}
fda096ea3294f8282c61acd7ce45909c51416f8822f9967c58c11b0d0bee35e4
[rc=0]
$ docker start -a mc-probe-20
[rc=137]
ExitCode=137 Error="" OOMKilled=true Status=exited
```

P8 (`~/mc-docker-probe/p8.sh`), one heavy-lock hold for the whole loop:

```bash
#!/bin/bash
IMG=busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
L=(--network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe)
ms() { echo $(( ($(date +%s%N) - $1) / 1000000 )); }
for i in $(seq 1 10); do
  N=mc-probe-p8-$i
  t0=$(date +%s%N)
  docker create --name $N "${L[@]}" --read-only --tmpfs /work:rw,nosuid,nodev,size=64m,mode=1777 --workdir /work --tmpfs /tmp:rw,nosuid,nodev,size=8m --cap-drop ALL --security-opt no-new-privileges --user 65534:65534 --memory 256m --memory-swap 256m --cpus 1 --pids-limit 256 --ulimit nofile=1024:1024 --ulimit core=0 --ipc private --cgroupns private --init --log-driver none --restart no $IMG true >/dev/null; c=$(ms $t0)
  t1=$(date +%s%N); docker inspect $N >/dev/null; in=$(ms $t1)
  t2=$(date +%s%N); docker start -a $N; s=$(ms $t2)
  t3=$(date +%s%N); docker rm $N >/dev/null; r=$(ms $t3)
  echo "run $i create=${c}ms inspect=${in}ms start_a=${s}ms rm=${r}ms total=$(ms $t0)ms"
done
```

```
$ flock ~/.minicloud-heavy.lock bash p8.sh
run 1 create=70ms inspect=19ms start_a=133ms rm=24ms total=253ms
run 2 create=46ms inspect=19ms start_a=131ms rm=23ms total=226ms
run 3 create=43ms inspect=19ms start_a=125ms rm=23ms total=217ms
run 4 create=42ms inspect=19ms start_a=134ms rm=24ms total=226ms
run 5 create=40ms inspect=17ms start_a=132ms rm=25ms total=221ms
run 6 create=45ms inspect=19ms start_a=125ms rm=25ms total=221ms
run 7 create=39ms inspect=16ms start_a=132ms rm=25ms total=220ms
run 8 create=43ms inspect=17ms start_a=128ms rm=26ms total=222ms
run 9 create=43ms inspect=15ms start_a=129ms rm=24ms total=219ms
run 10 create=45ms inspect=17ms start_a=135ms rm=26ms total=229ms
--- totals sorted
217 219 220 221 221 222 226 226 229 253
```

Step medians from the same 10 runs: create 44 ms, inspect 18 ms, `start -a` 131.5 ms, rm 24.5 ms. One machine, idle, not a performance claim.

End check (after deleting `~/mc-docker-probe/`):

```
$ docker ps -a --filter label=io.minicloud.test_run=v3-1-probe
CONTAINER ID   IMAGE     COMMAND   CREATED   STATUS    PORTS     NAMES
$ docker ps --filter name=minicloud-postgres
CONTAINER ID   IMAGE                COMMAND                  CREATED       STATUS                    PORTS                      NAMES
b27e5f0bf291   postgres:16-alpine   "docker-entrypoint.s…"   2 weeks ago   Up 10 minutes (healthy)   127.0.0.1:5433->5432/tcp   minicloud-postgres
$ docker image ls busybox
REPOSITORY   TAG       DIGEST                                                                    IMAGE ID       CREATED       SIZE
busybox      1.37      sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec   a7dbc319b143   2 years ago   6.77MB
$ ls -d ~/mc-docker-probe
ls: cannot access '/home/neelesh/mc-docker-probe': No such file or directory
```

### FR1.4 Gates (executed, on `8da696a`)

```
$ make test-docs
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.706s
$ make gate   (tail)
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 875 SKIP 239 FAIL 0
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

`make test-db` not run (design only, no persistence change).

### FR1.5 Open after this round

- OD-30 to OD-35 open for the owner (OD-35 new).
- Not measured: `AppArmorProfile` after a docker-init exec failure (the Section 8.1 canary path); rootless Docker AppArmor behaviour (rootless not set up). V3-1b and V3-1e cover them.
- Gemini Section D notes not raised as findings and not changed: `docker stop` child kill before `docker kill`, and an image `ENTRYPOINT` with `command` appended (Section 6.3 now checks `Config.Cmd`; `Config.Entrypoint` is left as the image sets it).


---

## Fix round 2

Task: V3-1-ADR fix round 2 (audit section "Fix round 1 check" on `origin/agent/gemini/V3-1-ADR-audit`, tip `db3e188`: all of F-1 to F-7 fixed, two new Minor findings, one nit). Branch `agent/claude/V3-1-ADR` from `c658966`; `origin/main` (`bf5c537`) already contained, no merge needed. Date 2026-12-09. OD-30 to OD-35 stay open.

### FR2.1 Fixes

| Finding | Commit | What changed |
|---|---|---|
| F-V3-1-ADR-audit-8 (ENTRYPOINT) | `1d7f0db` | Orchestrator choice applied: `command` is exactly what runs. Section 4.1 states it; Section 6.1 new row `--entrypoint ""` on every create; Section 6.3 step 2 new row `Config.Entrypoint` empty (`null` or `[]`), with the caveat that on busybox it is `null` without the flag too; Section 7.5 says `<command[0]>` is what docker-init execs because the entrypoint is cleared; Section 14 new threat row; Section 1.3 new row P12 and label `[Measured: FR2 Pn]`. The override on an image **with** an `ENTRYPOINT` is stated as not measured (V3-1d tests it). |
| F-V3-1-ADR-audit-9 (hung CLI processes) | `05b806e` | Section 7.4 rewritten: every `docker` call is an `exec.CommandContext` child that is killed and waited for (`cmd.Wait` with `WaitDelay`) when its context ends; step 1 cancels and reaps the attached `docker start` (which only detaches, so stop follows); `docker stop` under its own `grace + 5 s` child context; `docker kill` only if stop failed and inspect does not show `exited` ("is not running" counts as success); `rm -f`; all under the 20 s budget; `Execute` never returns with a `docker` child still running. Design only. |
| Nit (7.7 before 7.6) | `dab776d` | Section 7.6 moved before 7.7; numbers unchanged, so every cross-reference stays valid. |

### FR2.2 Probe P12 (real containers, kept image only)

No pull. Image `busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec`. Probe rules of fix round 1 (`--network none`, both labels, `mc-probe-<n>`, scripts in `~/mc-docker-probe/`, removed after).

Result: busybox has no `ENTRYPOINT` (`null`). With `--entrypoint ""` and `--init`, `Config.Entrypoint` is `null`, `Config.Cmd` is the given command, and the command runs (prints, exit 0). A missing `command[0]` under the same flags gives exit 127, `State.Error` `""`, and `[FATAL tini (7)] exec /nonexistent failed: No such file or directory`. Without the flag `Config.Entrypoint` is also `null`, so on this image the inspect check cannot show the flag was passed. No ADR or audit statement was contradicted.

Script (`~/mc-docker-probe/p12.sh`, run as `bash ~/mc-docker-probe/p12.sh 2>&1 | tee ~/mc-docker-probe/p12.log`):

```bash
#!/bin/bash
IMG=busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
L=(--network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe)
run() { echo "\$ $*"; "$@"; echo "[rc=$?]"; }
ins() { docker inspect "$1" --format 'Config.Entrypoint={{json .Config.Entrypoint}} Config.Cmd={{json .Config.Cmd}} HostConfig.Init={{.HostConfig.Init}}'; }
echo "=== image's own entrypoint"
run docker image inspect $IMG --format 'Config.Entrypoint={{json .Config.Entrypoint}} Config.Cmd={{json .Config.Cmd}}'
echo "=== P12a no --entrypoint (baseline)"
run docker create --name mc-probe-21 "${L[@]}" --log-driver none --init $IMG echo baseline
ins mc-probe-21; run docker start -a mc-probe-21; docker rm -f mc-probe-21 >/dev/null
echo "=== P12b --entrypoint \"\" with --init"
run docker create --name mc-probe-22 "${L[@]}" --log-driver none --init --entrypoint "" $IMG echo cleared-entrypoint-runs
ins mc-probe-22; run docker start -a mc-probe-22
docker inspect mc-probe-22 --format 'ExitCode={{.State.ExitCode}} Error={{printf "%q" .State.Error}}'
docker rm -f mc-probe-22 >/dev/null
echo "=== P12c --entrypoint \"\" with --init, missing command[0]"
run docker create --name mc-probe-23 "${L[@]}" --log-driver none --init --entrypoint "" $IMG /nonexistent arg1
ins mc-probe-23; echo "\$ docker start -a mc-probe-23"; docker start -a mc-probe-23; echo "[rc=$?]"
docker inspect mc-probe-23 --format 'ExitCode={{.State.ExitCode}} Error={{printf "%q" .State.Error}}'
docker rm -f mc-probe-23 >/dev/null
```

Output:

```
=== image's own entrypoint
$ docker image inspect busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec --format Config.Entrypoint={{json .Config.Entrypoint}} Config.Cmd={{json .Config.Cmd}}
Config.Entrypoint=null Config.Cmd=["sh"]
[rc=0]
=== P12a no --entrypoint (baseline)
$ docker create --name mc-probe-21 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none --init busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec echo baseline
863377f6a352509698abc6cde79ce43a53a48440f2c714695e0c7794900d530c
[rc=0]
Config.Entrypoint=null Config.Cmd=["echo","baseline"] HostConfig.Init=true
$ docker start -a mc-probe-21
baseline
[rc=0]
=== P12b --entrypoint "" with --init
$ docker create --name mc-probe-22 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none --init --entrypoint  busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec echo cleared-entrypoint-runs
f9d7e8aaf7395fadf48ebec0b32031052a2f79c00c96aa3b0680ec23293fcd30
[rc=0]
Config.Entrypoint=null Config.Cmd=["echo","cleared-entrypoint-runs"] HostConfig.Init=true
$ docker start -a mc-probe-22
cleared-entrypoint-runs
[rc=0]
ExitCode=0 Error=""
=== P12c --entrypoint "" with --init, missing command[0]
$ docker create --name mc-probe-23 --network none --label io.minicloud.managed=1 --label io.minicloud.test_run=v3-1-probe --log-driver none --init --entrypoint  busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec /nonexistent arg1
f6cc7d66cd9d7c6fd24a10e767619e082683b9ff2bd9cb9f3c1deeaaab716300
[rc=0]
Config.Entrypoint=null Config.Cmd=["/nonexistent","arg1"] HostConfig.Init=true
$ docker start -a mc-probe-23
[FATAL tini (7)] exec /nonexistent failed: No such file or directory
[rc=127]
ExitCode=127 Error=""
```

End check (after deleting `~/mc-docker-probe/`):

```
$ docker ps -a --filter label=io.minicloud.test_run=v3-1-probe
CONTAINER ID   IMAGE     COMMAND   CREATED   STATUS    PORTS     NAMES
$ docker ps --filter name=minicloud-postgres
CONTAINER ID   IMAGE                COMMAND                  CREATED       STATUS                    PORTS                      NAMES
b27e5f0bf291   postgres:16-alpine   "docker-entrypoint.s…"   2 weeks ago   Up 55 minutes (healthy)   127.0.0.1:5433->5432/tcp   minicloud-postgres
$ ls -d ~/mc-docker-probe
ls: cannot access '/home/neelesh/mc-docker-probe': No such file or directory
```

### FR2.3 Gates (executed, on `effc916`)

```
$ make test-docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.716s
$ make gate
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 660 database skips, each in exactly one target
PASS 875 SKIP 239 FAIL 0
GATE PASSED (239 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

`make test-db` not run (design only).

### FR2.4 Open

- `--entrypoint ""` on an image with an `ENTRYPOINT`, and the `Config.Entrypoint` value Docker stores then: V3-1d.
- From fix round 1, still open: `AppArmorProfile` after a docker-init exec failure (canary path), rootless AppArmor behaviour.
