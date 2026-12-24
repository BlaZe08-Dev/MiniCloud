# Runbook: `mcworker` Rootless Docker Daemon and Test Wrapper

This runbook sets up a dedicated rootless Docker daemon under a separate system user (`mcworker`) and installs the T1 test wrapper (`mc-test-as-mcworker`) and its `sudoers` rule ([ADR-0024](../adr/0024-docker-executor.md) Sections 10.3, 12, OD-32 B, OD-36 A).

**Guarantees throughout:**
- The existing **rootful Docker daemon** (`/var/run/docker.sock`) and **`minicloud-postgres`** container are **not modified, restarted, or stopped** by any step in this runbook.
- `mcworker` has **no `sudo` rights**, is **not in group `docker`**, and cannot read the owner's home directory or `.env` files.
- The `sudoers` rule allows the owner's account to run **only** `/usr/local/libexec/minicloud/mc-test-as-mcworker` as `mcworker` (no root access, no other user, no other command).

**Trust boundary:** A container is not a virtual machine; it shares the host kernel. Rootless Docker under `mcworker` reduces privilege if an escape happens, but does not provide a separate kernel boundary. Run only work you or your organization trust — MiniCloud is not made for code from hostile strangers.

Run these steps from the repository root (`~/MiniCloud`). Where a step says **Paste back**, copy the exact command output for the orchestrator so the measured facts can be recorded in ADR-0024 Section 10.3.

---

## Step 1: Preflight (read-only)

Verify your current account, that rootful Docker and `minicloud-postgres` are healthy, and that the host prerequisites (`kernel.apparmor_restrict_unprivileged_userns`, `dockerd-rootless-setuptool.sh`, `rootlesskit`, `uidmap` / `newuidmap` / `newgidmap`) are present. Safe to re-run.

```bash
id
docker info --format 'ServerVersion={{.ServerVersion}} CgroupVersion={{.CgroupVersion}} SecurityOptions={{.SecurityOptions}}'
docker ps --filter name=minicloud-postgres --format '{{.Names}} {{.Status}}'
uname -r
sysctl kernel.apparmor_restrict_unprivileged_userns
for c in dockerd-rootless-setuptool.sh rootlesskit newuidmap newgidmap; do command -v "$c" || echo "missing: $c"; done  # one check per name: a single "command -v a b || echo" did not report two missing names on 2026-12-14
```

**Expected output:**
- `id` shows your owner account (in `sudo`, `docker`, etc.).
- `docker info` shows `ServerVersion=29.10.1` (or newer), `CgroupVersion=2`, and `SecurityOptions` including `apparmor` and `seccomp`.
- `minicloud-postgres` shows `Up ... (healthy)`.
- `sysctl kernel.apparmor_restrict_unprivileged_userns` prints `0` (if `1`, `rootlesskit` needs an AppArmor profile per Docker's rootless docs before Step 4).
- `/usr/bin/dockerd-rootless-setuptool.sh` and `/usr/bin/rootlesskit` are found; if `newuidmap`/`newgidmap` are missing, Step 3b installs `uidmap`.

> **Paste back:** the full output of Step 1.

---

## Step 2: Create `mcworker` and check subordinate ID ranges

Create a dedicated system user `mcworker` with a home directory and `/bin/bash` login shell (needed for the rootless setup session), **not** in `sudo` or `docker`. Check `/etc/subuid` and `/etc/subgid` so `mcworker` gets a non-overlapping 65,536-ID range. Safe to re-run (guards check if `mcworker` already exists). Rootful Docker and `minicloud-postgres` are untouched.

First, inspect existing subordinate ID ranges:

```bash
cat /etc/subuid
echo "---"
cat /etc/subgid
```

Create `mcworker` if it does not exist yet:

```bash
if id mcworker >/dev/null 2>&1; then
  echo "mcworker already exists"
else
  sudo useradd --system --create-home --home-dir /home/mcworker --shell /bin/bash mcworker
fi
id mcworker
```

Check whether `mcworker` already has `/etc/subuid` and `/etc/subgid` entries; if missing, add a non-overlapping 65,536-ID range (adjust `<START>` to be `>=` the highest `start + count` printed above, e.g. `165536` if only `100000:65536` exists):

```bash
grep '^mcworker:' /etc/subuid /etc/subgid || true
```

If nothing was printed, pick `<START>` above all existing `start + count` values and run:

```bash
# Example if highest existing range ends at 165536:
# START=165536
# END=$((START + 65535))
# sudo usermod --add-subuids "${START}-${END}" --add-subgids "${START}-${END}" mcworker
```

Verify `mcworker` is not in `sudo` or `docker` and has non-overlapping ranges:

```bash
id mcworker
grep '^mcworker:' /etc/subuid /etc/subgid
```

**Expected output:**
- `id mcworker` shows `uid=<uid>(mcworker) gid=<gid>(mcworker) groups=<gid>(mcworker)` (no `sudo`, no `docker`).
- `grep '^mcworker:' /etc/subuid /etc/subgid` shows `mcworker:<START>:65536` in both files, with no overlap against any other line in `/etc/subuid` or `/etc/subgid`.

> **Paste back:** `id mcworker` and `grep '^mcworker:' /etc/subuid /etc/subgid` (plus `cat /etc/subuid /etc/subgid` if needed to confirm no overlap).

---

## Step 3: Enable systemd lingering for `mcworker`

Enable lingering so `mcworker`'s `systemd --user` manager and rootless `docker.service` start at boot and stay running after setup sessions exit. Safe to re-run. Rootful Docker and `minicloud-postgres` are untouched.

```bash
sudo loginctl enable-linger mcworker
loginctl show-user mcworker -p Linger
```

**Expected output:**
- `Linger=yes`

> **Paste back:** the output of `loginctl show-user mcworker -p Linger`.

---

## Step 3b: Install `uidmap` (`newuidmap`/`newgidmap`) as the owner

`dockerd-rootless-setuptool.sh install` requires `newuidmap` and `newgidmap` from the `uidmap` package (both are setuid-root by design; installing `uidmap` does not touch rootful Docker or `minicloud-postgres`). Safe to re-run.

```bash
sudo apt-get update && sudo apt-get install -y uidmap
ls -l /usr/bin/newuidmap /usr/bin/newgidmap
```

**Expected output:**
- `/usr/bin/newuidmap` and `/usr/bin/newgidmap` exist with `-rwsr-xr-x` (`root:root`).

> **Paste back:** the `ls -l /usr/bin/newuidmap /usr/bin/newgidmap` output.

---

## Step 4: Install rootless Docker AS `mcworker` in a real user session

`dockerd-rootless-setuptool.sh install` and `systemctl --user` require a real systemd user session (`XDG_RUNTIME_DIR` and `DBUS_SESSION_BUS_ADDRESS`). Plain `sudo -iu mcworker` does **not** set those variables or connect to the user D-Bus. `machinectl` is often **not installed** on Zorin OS and Ubuntu desktops (package `systemd-container`); on the 2026-12-14 run it was missing. Use option B first: `sudo -iu mcworker` with `XDG_RUNTIME_DIR` and `DBUS_SESSION_BUS_ADDRESS` exported, which works because Step 3 enabled lingering and started `user@<uid>.service`. This is the option that worked on 2026-12-14.

Option B (works without `machinectl`; used on 2026-12-14). First check that the user bus exists. `/run/user/<uid>` is `drwx------ mcworker`, so a plain `ls` as the owner gives "Permission denied"; check it as `mcworker`:

```bash
MC_UID=$(id -u mcworker)
sudo -u mcworker ls -l "/run/user/${MC_UID}/bus"   # expect: srw-rw-rw- ... mcworker ... bus
sudo -iu mcworker env XDG_RUNTIME_DIR="/run/user/${MC_UID}" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/${MC_UID}/bus" bash
```

Option A (only if `command -v machinectl` prints a path; creates a full `systemd-logind` session):

```bash
sudo machinectl shell mcworker@
```

Inside the `mcworker` session, run:

```bash
dockerd-rootless-setuptool.sh install
systemctl --user enable --now docker
systemctl --user status docker --no-pager
```

*(Stay in the `mcworker` session for Steps 5–7, or note that Steps 5–7 run as `mcworker`.)*

**Expected output:**
- `dockerd-rootless-setuptool.sh install` succeeds and prints the rootless `DOCKER_HOST=unix:///run/user/<uid>/docker.sock`. It also creates a Docker CLI context `rootless` in `mcworker`'s `~/.docker` and makes it current. That is harmless: the worker and the tests set `DOCKER_HOST` explicitly and the worker passes `--config <empty dir>`.
- `systemctl --user status docker` shows `Active: active (running)`.
- Rootful Docker and `minicloud-postgres` remain untouched.

> **Paste back:** the output of `dockerd-rootless-setuptool.sh install` and `systemctl --user status docker --no-pager`.

---

## Step 5: Verify rootless daemon, socket, and cgroup v2 delegation as `mcworker`

Run these checks **as `mcworker`** (safe to re-run; rootful Docker and `minicloud-postgres` untouched):

```bash
MC_UID=$(id -u)
DOCKER_HOST="unix:///run/user/${MC_UID}/docker.sock" docker info --format 'SecurityOptions={{.SecurityOptions}} CgroupVersion={{.CgroupVersion}} CgroupDriver={{.CgroupDriver}}'
ls -ld "/run/user/${MC_UID}" "/run/user/${MC_UID}/docker.sock"
cat "/sys/fs/cgroup/user.slice/user-${MC_UID}.slice/user@${MC_UID}.service/cgroup.controllers"
```

**Expected output:**
- `SecurityOptions` includes `rootless` and `seccomp`; `CgroupVersion=2`; `CgroupDriver=systemd`.
- `/run/user/<uid>` is `drwx------` (`0700`) owned by `mcworker`; `/run/user/<uid>/docker.sock` is `srw-rw----` (or `srw-------`) owned by `mcworker`.
- `cgroup.controllers` includes **`cpu`**, **`memory`**, and **`pids`**.

**If any of `cpu`, `memory`, or `pids` is missing** from `cgroup.controllers`, exit to the owner shell and add the systemd delegation drop-in (ADR-0024 Section 10.3 item 4), then re-check `cgroup.controllers` as `mcworker`:

```bash
sudo mkdir -p /etc/systemd/system/user@.service.d
sudo tee /etc/systemd/system/user@.service.d/delegate.conf >/dev/null <<'EOF'
[Service]
Delegate=cpu memory pids
EOF
sudo systemctl daemon-reload
sudo systemctl restart "user@$(id -u mcworker).service"
```

> **Paste back:** the output of `docker info`, `ls -ld`, and `cat .../cgroup.controllers` (and whether the `Delegate=` drop-in was needed).

---

## Step 6: Pull the pinned test image INTO the `mcworker` daemon

The `mcworker` rootless daemon has its own image store under `/home/mcworker/.local/share/docker`. Images in the rootful daemon are separate and untouched. Run **as `mcworker`** (safe to re-run):

```bash
DOCKER_HOST="unix:///run/user/$(id -u)/docker.sock" docker pull \
  busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
DOCKER_HOST="unix:///run/user/$(id -u)/docker.sock" docker images --digests
```

**Transient DNS failure:** on 2026-12-14 the first pull failed with `lookup registry-1.docker.io on 127.0.0.53:53: server misbehaving`. About a minute later `getent hosts registry-1.docker.io` resolved and the same pull succeeded. If you see this error, wait, check `getent hosts registry-1.docker.io`, and re-run the same pull command (it is safe to repeat).

**Expected output:**
- Pull completes with digest `sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec`.
- `docker images --digests` lists `busybox` with that digest.

> **Paste back:** the output of `docker images --digests`.

---

## Step 7: Smoke container as `mcworker` with the full ADR-0024 Section 6.1/6.3 create-inspect-start flow

Create one container **as `mcworker`** with every isolation flag from ADR-0024 Section 6.1 plus `--entrypoint ""` and the managed/test labels, inspect every ADR-0024 Section 6.3 isolation field before starting it, then start, remove, and verify no container remains (safe to re-run; rootful Docker and `minicloud-postgres` untouched):

```bash
export DOCKER_HOST="unix:///run/user/$(id -u)/docker.sock"

docker rm -f mc-smoke-v3-1r 2>/dev/null || true
docker create \
  --name mc-smoke-v3-1r \
  --label io.minicloud.managed=1 \
  --label io.minicloud.test_run=v3-1r \
  --network none \
  --read-only \
  --tmpfs /work:rw,nosuid,nodev,size=16m,mode=1777 \
  --workdir /work \
  --tmpfs /tmp:rw,nosuid,nodev,size=8m \
  --cap-drop ALL \
  --security-opt no-new-privileges \
  --user 65534:65534 \
  --memory 32m \
  --memory-swap 32m \
  --cpus 0.5 \
  --pids-limit 64 \
  --ulimit nofile=1024:1024 \
  --ulimit core=0 \
  --ipc private \
  --cgroupns private \
  --init \
  --log-driver none \
  --restart no \
  --entrypoint "" \
  busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec \
  id

docker inspect --format 'NetworkMode={{.HostConfig.NetworkMode}} ReadonlyRootfs={{.HostConfig.ReadonlyRootfs}} Privileged={{.HostConfig.Privileged}}
CapDrop={{json .HostConfig.CapDrop}} CapAdd={{json .HostConfig.CapAdd}} SecurityOpt={{json .HostConfig.SecurityOpt}}
Memory={{.HostConfig.Memory}} MemorySwap={{.HostConfig.MemorySwap}} NanoCpus={{.HostConfig.NanoCpus}} PidsLimit={{.HostConfig.PidsLimit}}
Ulimits={{json .HostConfig.Ulimits}} Tmpfs={{json .HostConfig.Tmpfs}}
Binds={{json .HostConfig.Binds}} HostMounts={{json .HostConfig.Mounts}} VolumesFrom={{json .HostConfig.VolumesFrom}} Mounts={{json .Mounts}} Devices={{json .HostConfig.Devices}}
IpcMode={{.HostConfig.IpcMode}} PidMode={{.HostConfig.PidMode}} UTSMode={{.HostConfig.UTSMode}} UsernsMode={{.HostConfig.UsernsMode}} CgroupnsMode={{.HostConfig.CgroupnsMode}}
Init={{.HostConfig.Init}} RestartPolicy={{.HostConfig.RestartPolicy.Name}} LogType={{.HostConfig.LogConfig.Type}}
User={{.Config.User}} WorkingDir={{.Config.WorkingDir}} Entrypoint={{json .Config.Entrypoint}} Cmd={{json .Config.Cmd}}' mc-smoke-v3-1r

docker start -a mc-smoke-v3-1r
docker rm mc-smoke-v3-1r
docker ps -a --filter label=io.minicloud.test_run=v3-1r
```

Exit the `mcworker` session after this step (`exit`).

**Why `{{json ...}}`:** the rootless daemon **omits** the `HostConfig.Mounts` key when it is empty (measured 2026-12-14). A plain `{{.HostConfig.Mounts}}` then fails the whole template with `map has no entry for key "Mounts"`. `{{json .HostConfig.Mounts}}` prints `null` for an absent key, the same as for a present `null`. `json` also prints lists exactly, so `null` and `[]` can be told apart.

**Expected output:**
- `docker inspect` shows:
  - `NetworkMode=none`, `ReadonlyRootfs=true`, `Privileged=false`
  - `CapDrop=["ALL"]`, `CapAdd=null`, `SecurityOpt=["no-new-privileges"]`
  - `Memory=33554432`, `MemorySwap=33554432`, `NanoCpus=500000000`, `PidsLimit=64`
  - `Ulimits=[{"Hard":0,"Name":"core","Soft":0},{"Hard":1024,"Name":"nofile","Soft":1024}]`; `Tmpfs={"/tmp":"rw,nosuid,nodev,size=8m","/work":"rw,nosuid,nodev,size=16m,mode=1777"}`
  - `Binds=null`, `HostMounts=null` (the key is absent), `VolumesFrom=null`, `Mounts=[]`, `Devices=[]`: each `null` or `[]`, never a non-empty list
  - `IpcMode=private`, `PidMode=`, `UTSMode=`, `UsernsMode=`, `CgroupnsMode=private`
  - `Init=true`, `RestartPolicy=no`, `LogType=none`
  - `User=65534:65534`, `WorkingDir=/work`, `Entrypoint=null`, `Cmd=["id"]`

  (This exact output was measured under `mcworker` on 2026-12-14 by task V3-1-MEASURE, with the same flags and the label `io.minicloud.test_run=v3-1-measure`.)
- `docker start -a` prints `uid=65534(nobody) gid=65534(nobody) groups=65534(nobody)`.
- `docker ps -a --filter label=io.minicloud.test_run=v3-1r` prints only the header line (no leftover container).

> **Paste back:** the output of `docker inspect`, `docker start -a`, and `docker ps -a`.

---

## Step 8: Install the T1 test wrapper (as the owner)

From the repository root (as your owner account), install `scripts/mcworker/mc-test-as-mcworker` into a root-owned directory with mode `0755` (`root:root`). Safe to re-run. Rootful Docker and `minicloud-postgres` are untouched.

```bash
sudo install -d -o root -g root -m 0755 /usr/local/libexec/minicloud
sudo install -o root -g root -m 0755 scripts/mcworker/mc-test-as-mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker
ls -ld /usr/local/libexec/minicloud /usr/local/libexec/minicloud/mc-test-as-mcworker
```

**Expected output:**
- `/usr/local/libexec/minicloud` is `drwxr-xr-x` `root root`.
- `/usr/local/libexec/minicloud/mc-test-as-mcworker` is `-rwxr-xr-x` `root root`.

> **Paste back:** the `ls -ld` output.

---

## Step 9: Install the `sudoers` rule (as the owner)

Render `scripts/mcworker/minicloud-mcworker.sudoers` with your login name (`$(id -un)`), **always validate with `sudo visudo -cf` before installing**, and install it to `/etc/sudoers.d/minicloud-mcworker` with mode `0440`. Never edit `/etc/sudoers` directly. Safe to re-run. Rootful Docker and `minicloud-postgres` are untouched.

```bash
TMP_SUDOERS="$(mktemp)"
sed "s/^<owner> /$(id -un) /" scripts/mcworker/minicloud-mcworker.sudoers > "${TMP_SUDOERS}"
sudo visudo -cf "${TMP_SUDOERS}"
sudo install -o root -g root -m 0440 "${TMP_SUDOERS}" /etc/sudoers.d/minicloud-mcworker
rm -f "${TMP_SUDOERS}"
sudo ls -l /etc/sudoers.d/minicloud-mcworker
```

**What this rule allows:**
- Your owner account can run **only** `/usr/local/libexec/minicloud/mc-test-as-mcworker` as `mcworker` without a password (ADR-0024 OD-36 A).

**What this rule does NOT allow:**
- **No root access** (`ALL=(mcworker)`, never `ALL=(ALL)` or `ALL=(root)`).
- **No other target user**.
- **No other command**, shell, or arbitrary binary path.

**Expected output:**
- `visudo -cf` prints `<tmpfile>: parsed OK`.
- `/etc/sudoers.d/minicloud-mcworker` is `-r--r-----` (`0440`) `root root`.

> **Paste back:** the `visudo -cf` and `ls -l` output.

---

## Step 10: Wrapper smoke test (as the owner)

Build a tiny temporary Go test binary that prints `id -u`, `DOCKER_HOST`, `MC_LEAK_MARKER`, and `docker version` (via the CLI), then pipe it into the installed wrapper with `MC_LEAK_MARKER=1` exported in the owner's environment. Also verify a disallowed flag (`-test.coverprofile`) is rejected with exit 2. Safe to re-run. Rootful Docker and `minicloud-postgres` are untouched.

```bash
SMOKE_DIR="$(mktemp -d)"
cat > "${SMOKE_DIR}/go.mod" <<'EOF'
module mcworkersmoke
go 1.27
EOF
cat > "${SMOKE_DIR}/smoke_test.go" <<'EOF'
package smoke_test

import (
	"os"
	"os/exec"
	"testing"
)

func TestWrapperSmoke(t *testing.T) { // temporary smoke test (does not exist in repo)
	uidOut, err := exec.Command("id", "-u").CombinedOutput()
	if err != nil {
		t.Fatalf("id -u: %v (%s)", err, uidOut)
	}
	t.Logf("uid=%s", string(uidOut))
	t.Logf("DOCKER_HOST=%q", os.Getenv("DOCKER_HOST"))
	if v, ok := os.LookupEnv("MC_LEAK_MARKER"); ok {
		t.Fatalf("MC_LEAK_MARKER leaked into wrapper: %q", v)
	}
	t.Logf("MC_LEAK_MARKER=absent")

	verOut, err := exec.Command("docker", "version", "--format", "Client={{.Client.Version}} Server={{.Server.Version}}").CombinedOutput()
	if err != nil {
		t.Fatalf("docker version: %v (%s)", err, verOut)
	}
	t.Logf("docker version: %s", string(verOut))
}
EOF

(cd "${SMOKE_DIR}" && go test -c -o "${SMOKE_DIR}/smoke.test" .)

# Positive control: running directly as owner with MC_LEAK_MARKER=1 must FAIL and report the leak.
rc=0
MC_LEAK_MARKER=1 "${SMOKE_DIR}/smoke.test" -test.v || rc=$?
echo "positive control exit=${rc}"

# Through the wrapper: MC_LEAK_MARKER must be absent and uid must be mcworker.
MC_LEAK_MARKER=1 sudo -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.v < "${SMOKE_DIR}/smoke.test"

# Disallowed flag must be rejected with exit 2.
rc=0
sudo -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.coverprofile=/tmp/x < /dev/null || rc=$?
echo "disallowed flag exit=${rc}"

rm -rf "${SMOKE_DIR}"
```

**Expected output:**
- Positive control prints `FAIL` with `MC_LEAK_MARKER leaked into wrapper: "1"` and `positive control exit=1`.
- Wrapper run prints `PASS` with `uid=<mcworker uid>`, `DOCKER_HOST="unix:///run/user/<mcworker uid>/docker.sock"`, `MC_LEAK_MARKER=absent`, and `docker version: Client=... Server=...`.
- `disallowed flag exit=2` with `error: disallowed argument: -test.coverprofile=/tmp/x`.
- Rootful Docker and `minicloud-postgres` are still running and untouched (`docker ps --filter name=minicloud-postgres`).

> **Paste back:** the full output of Step 10.

---

## Step 11: Undo (tear down `mcworker` and the wrapper)

Only run this if you want to remove the `mcworker` setup completely. Rootful Docker and `minicloud-postgres` remain untouched throughout.

```bash
sudo rm -f /etc/sudoers.d/minicloud-mcworker
sudo rm -f /usr/local/libexec/minicloud/mc-test-as-mcworker
sudo rmdir /usr/local/libexec/minicloud 2>/dev/null || true
sudo rmdir /usr/local/libexec 2>/dev/null || true

# Uninstall rootless Docker as mcworker (use sudo -u, not sudo -iu, so sh -c survives quoting):
MC_UID=$(id -u mcworker)
sudo -u mcworker env XDG_RUNTIME_DIR="/run/user/${MC_UID}" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/${MC_UID}/bus" \
  sh -c 'systemctl --user disable --now docker || true; dockerd-rootless-setuptool.sh uninstall || true'

# Stop lingering and terminate mcworker's user manager/processes before userdel:
sudo loginctl disable-linger mcworker || true
sudo loginctl terminate-user mcworker || true
pgrep -u mcworker || true   # expect nothing before userdel
sudo userdel -r mcworker

# If Step 5 added the Delegate= drop-in, remove it and reload systemd:
if [ -f /etc/systemd/system/user@.service.d/delegate.conf ]; then
  sudo rm -f /etc/systemd/system/user@.service.d/delegate.conf
  sudo rmdir /etc/systemd/system/user@.service.d 2>/dev/null || true
  sudo systemctl daemon-reload
fi

# Verify teardown:
id mcworker 2>&1 || true
grep '^mcworker:' /etc/subuid /etc/subgid || true
sudo ls -la /etc/sudoers.d
```

*(Optional: if you no longer need `uidmap`, remove it with `sudo apt-get remove -y uidmap`.)*
