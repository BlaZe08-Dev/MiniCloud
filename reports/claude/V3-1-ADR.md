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
