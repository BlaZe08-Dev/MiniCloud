# Runbook: Remote Worker on a Second Machine (In-Process, Manual Start)

This runbook sets up a remote MiniCloud worker on a second Linux machine (`machine 2`, e.g. Linux Mint) talking to the coordinator on `machine 1` over TLS 1.3 with node mTLS ([ADR-0027](../adr/0027-multi-machine.md) Sections 3, 4.3, 5.3 item 2, and 8; owner decisions OD-52 A+B, OD-53 A, OD-56 C).

**Scope and guarantees:**
- **In-process tasks only** (`echo`, `sleep`, `sha256_loop`) on machine 2 (OD-53 A). Container jobs (`mcworker` / rootless Docker) are not part of this first setup.
- **Started by hand** in a terminal on machine 2 (OD-56 C). The `systemd` unit is a later slice (`V3-4e`).
- **PostgreSQL stays on `127.0.0.1:5433` on machine 1.** Never expose Postgres to the LAN or copy a database URL or `.env` to machine 2.
- **Never copy** `ca.key`, `server.key`, an API bearer token (`mct_...`), or `.env` to machine 2. Machine 2 receives only the static `worker` binary, `ca.crt`, and a single-use enrollment token (`mce_...`, mode `0600`).
- **No secrets in commands:** replace `<m1-ip>`, `<m2-ip>`, and paths with your real values; never paste real tokens into logs or docs.

**Change and privilege legend:**
- `[Changes router]` — modifies your router's DHCP reservation table.
- `[Changes machine 1]` / `[Changes machine 2]` — writes files or config on that machine.
- `[Needs sudo]` — requires root privileges (`sudo`) on that machine.
- `[Not run: needs machine 2]` — cannot be executed on machine 1 alone; run on machine 2.

---

## Part 1: Machine 1 (Coordinator)

Run these steps on machine 1 from the repository root (`~/MiniCloud`).

### Step 1: Reserve LAN addresses in the router `[Changes router]`

Router web UIs differ, so follow your router's DHCP / LAN settings:
1. Find the MAC address of the Wi-Fi (or Ethernet) interface on **machine 1** and **machine 2** (`ip link show`).
2. Open your router's admin page -> **LAN / DHCP Server -> Address Reservation** (or **Static Leases**).
3. Add a reservation for **machine 1** (example: `192.168.1.20`) and **machine 2** (example: `192.168.1.30`). Machine 2's address must be reserved because machine 1's firewall rule names it (ADR-0027 Section 4.3 item 1).
4. Reconnect Wi-Fi on each laptop (or renew DHCP) and confirm with `ip -4 addr show` that each machine received its reserved address.

### Step 2: Check machine 1's clock (read-only)

Both machines must have synchronized clocks before issuing certificates or enrolling (ADR-0027 Section 5.3 item 2):

```bash
timedatectl
```

**Expected output:**
```text
               Local time: ...
           Universal time: ...
                 RTC time: ...
                Time zone: ...
System clock synchronized: yes
              NTP service: active
          RTC in local TZ: no
```

Confirm `System clock synchronized: yes`.

### Step 3: Set coordinator bind address and `MINICLOUD_AUTH_MODE=on` `[Changes machine 1]`

Bind the coordinator to machine 1's reserved LAN IP (not `0.0.0.0`, and not `127.0.0.1`), with `MINICLOUD_AUTH_MODE=on` and `MINICLOUD_STORAGE_DRIVER=postgres` (ADR-0027 Sections 3.2 and 4.1).

If `MINICLOUD_AUTH_MODE=off` is used with a non-loopback `MINICLOUD_HTTP_ADDR`, the coordinator refuses to start (`internal/config/config.go:506`).

In your coordinator environment (use a dedicated directory such as `~/.config/minicloud-tls` for TLS files, never commit them):

```bash
export MINICLOUD_STORAGE_DRIVER=postgres
export MINICLOUD_DATABASE_URL="postgres://<user>:<password>@127.0.0.1:5433/minicloud?sslmode=disable"
export MINICLOUD_AUTH_MODE=on
export MINICLOUD_HTTP_ADDR="<m1-ip>:8443"

export MINICLOUD_TLS_CLIENT_CA_FILE="$HOME/.config/minicloud-tls/ca.crt"
export MINICLOUD_CA_KEY_FILE="$HOME/.config/minicloud-tls/ca.key"
export MINICLOUD_TLS_CERT_FILE="$HOME/.config/minicloud-tls/server.crt"
export MINICLOUD_TLS_KEY_FILE="$HOME/.config/minicloud-tls/server.key"
```

### Step 4: Initialize CA and issue the server certificate including `mc-coord` `[Changes machine 1]`

Build the binaries on machine 1 first (`make build`), then initialize the CA (skip `ca init` if you already have a MiniCloud CA) and issue the server certificate with **every** name that may be used (`<m1-ip>`, `mc-coord`, and `127.0.0.1`):

```bash
make build
mkdir -p -m 0700 "$HOME/.config/minicloud-tls"
./bin/coordinator ca init
./bin/coordinator ca issue-server --host <m1-ip> --host mc-coord --host 127.0.0.1
```

If a server certificate already exists and you are adding `mc-coord`, add `--force` to `issue-server` and restart the coordinator afterwards.

**Expected output:**
```text
MiniCloud CA created
  certificate: /home/<user>/.config/minicloud-tls/ca.crt
  key:         /home/<user>/.config/minicloud-tls/ca.key (mode 0600, keep it on this machine)
  fingerprint: sha256:<hex>
server certificate issued for <m1-ip>, mc-coord, 127.0.0.1
  certificate: /home/<user>/.config/minicloud-tls/server.crt
  key:         /home/<user>/.config/minicloud-tls/server.key (mode 0600)
  fingerprint: sha256:<hex>
```

### Step 5: Bootstrap the admin client (if not already done) `[Changes machine 1]`

With `MINICLOUD_DATABASE_URL` set and the schema migrated (`./bin/migrate`):

```bash
./bin/migrate
./bin/coordinator admin bootstrap --name owner
```

Save the printed `mct_...` token into a mode `0600` file on machine 1 (for example `$HOME/.config/minicloud-tls/admin.tok`, never in the repo and never copied to machine 2).

### Step 6: Configure the firewall on machine 1 `[Changes machine 1]` `[Needs sudo]`

Allow **only** machine 2's reserved IP (`<m2-ip>`) to reach TCP port `8443`. First inspect the current firewall state (read-only):

```bash
sudo ufw status verbose
```

If `ufw` is inactive and you enable it, make sure any existing rules you need (such as SSH if you use it) are allowed before enabling. Default incoming policy should be `deny`:

```bash
sudo ufw default deny incoming
sudo ufw allow from <m2-ip> to any port 8443 proto tcp
sudo ufw enable   # only if ufw was inactive
sudo ufw status numbered
```

**Expected output:**
```text
Status: active
Logging: on (low)
Default: deny (incoming), allow (outgoing), disabled (routed)
...
[ 1] 8443/tcp                   ALLOW IN    <m2-ip>
```

**To undo this rule later:**
```bash
sudo ufw status numbered
sudo ufw delete <rule-number>
```

### Step 7: Start the coordinator and verify `MINICLOUD_AUTH_MODE=on`

Start the coordinator on machine 1:

```bash
./bin/coordinator
```

In a second terminal on machine 1, point `mc` at the coordinator and verify `/readyz` and auth enforcement:

```bash
export MINICLOUD_COORDINATOR_URL="https://<m1-ip>:8443"
export MINICLOUD_CA_FILE="$HOME/.config/minicloud-tls/ca.crt"
export MINICLOUD_TOKEN_FILE="$HOME/.config/minicloud-tls/admin.tok"

curl -s --cacert "$MINICLOUD_CA_FILE" "$MINICLOUD_COORDINATOR_URL/readyz"
echo
curl -s -o /dev/null -w "%{http_code}\n" --cacert "$MINICLOUD_CA_FILE" "$MINICLOUD_COORDINATOR_URL/v1/workers"
./bin/mc workers
```

**Expected output:**
- `/readyz` prints `{"status":"ready"}`.
- Unauthenticated `GET /v1/workers` prints `401`.
- `./bin/mc workers` prints `Registered Workers (0 total):` (with no auth error).

### Step 8: Build the static worker binary `[Changes machine 1]`

Build a `CGO_ENABLED=0` static `linux/amd64` worker binary so machine 2 does not need a matching glibc version (ADR-0027 Section 8.1 item 2, G8):

```bash
make build-worker-static
file bin/worker
go version -m bin/worker | grep -E 'CGO_ENABLED|GOOS|GOARCH'
sha256sum bin/worker "$HOME/.config/minicloud-tls/ca.crt"
```

**Expected output:**
```text
bin/worker: ELF 64-bit LSB executable, x86-64, version 1 (SYSV), statically linked, ...
	build	CGO_ENABLED=0
	build	GOARCH=amd64
	build	GOOS=linux
```

### Step 9: Create a single-use enrollment token `[Changes machine 1]`

Create a 1-hour enrollment token on machine 1 and write **only** the `mce_...` token line to a temporary file with mode `0600`:

```bash
./bin/mc admin enroll-token create --expires 1h
```

**Expected output:**
```text
enrollment token et_<id>, single use, expires <timestamp>; shown once, give it to the node in a 0600 file
mce_<secret>
```

Save the `mce_<secret>` line to `/tmp/enroll.tok` (`chmod 0600 /tmp/enroll.tok`) for transfer to machine 2, and delete `/tmp/enroll.tok` from machine 1 once copied.

---

## Part 2: Machine 2 (Remote Worker) `[Not run: needs machine 2]`

### Step 10: Preflight checks on machine 2 (read-only) `[Not run: needs machine 2]`

Verify Linux distribution, architecture, glibc version (informational — the static binary does not depend on it), clock sync, free disk, and that no HTTP proxy variables are set (ADR-0027 Section 8.1 item 1, G11):

```bash
cat /etc/os-release
uname -m
ldd --version | head -n 1
timedatectl
df -h "$HOME"
env | grep -i proxy || echo "no proxy env set"
```

**Expected output:**
- `uname -m` prints `x86_64`.
- `timedatectl` shows `System clock synchronized: yes`.
- `env | grep -i proxy` prints `no proxy env set` (if any proxy is set, unset it before running `worker` so TLS traffic is not intercepted or redirected).

### Step 11: Copy files to machine 2 and verify SHA-256 sums `[Changes machine 2]` `[Not run: needs machine 2]`

On machine 2, create a directory for MiniCloud and copy **only** `worker`, `ca.crt`, and `enroll.tok` (via `scp` or USB stick):

```bash
mkdir -p -m 0700 "$HOME/minicloud"
scp <user>@<m1-ip>:~/MiniCloud/bin/worker "$HOME/minicloud/worker"
scp <user>@<m1-ip>:~/.config/minicloud-tls/ca.crt "$HOME/minicloud/ca.crt"
scp <user>@<m1-ip>:/tmp/enroll.tok "$HOME/minicloud/enroll.tok"
chmod 0755 "$HOME/minicloud/worker"
chmod 0644 "$HOME/minicloud/ca.crt"
chmod 0600 "$HOME/minicloud/enroll.tok"
sha256sum "$HOME/minicloud/worker" "$HOME/minicloud/ca.crt"
```

Compare the `sha256sum` output against Step 8 on machine 1. Delete `/tmp/enroll.tok` on machine 1.

### Step 12: Add `mc-coord` to `/etc/hosts` on machine 2 `[Changes machine 2]` `[Needs sudo]` `[Not run: needs machine 2]`

Add machine 1's reserved LAN IP as `mc-coord` in `/etc/hosts` (OD-52 A+B). Note that with `CGO_ENABLED=0`, Go's pure-Go resolver reads `/etc/hosts` directly:

```bash
grep -q 'mc-coord' /etc/hosts || printf '%s\tmc-coord\n' '<m1-ip>' | sudo tee -a /etc/hosts
getent hosts mc-coord
```

**Expected output:**
```text
<m1-ip>       mc-coord
```

### Step 13: Confirm PostgreSQL on machine 1 is NOT reachable from machine 2 (read-only) `[Not run: needs machine 2]`

```bash
timeout 2 bash -c 'cat < /dev/null > /dev/tcp/<m1-ip>/5433' && echo "UNEXPECTED: 5433 reachable" || echo "OK: 5433 refused/unreachable"
```

**Expected output:**
`OK: 5433 refused/unreachable` (connection refused or timed out).

### Step 14: Enroll machine 2 and approve on machine 1 `[Changes machine 2]` `[Not run: needs machine 2]`

On **machine 2**, run `worker enroll`. This creates `~/.minicloud/` (mode `0700`), generates `node.key` (mode `0600`, never leaves machine 2), sends the CSR with the one-time token, and prints the node ID and certificate fingerprint:

```bash
export MINICLOUD_COORDINATOR_URL="https://mc-coord:8443"
export MINICLOUD_CA_FILE="$HOME/minicloud/ca.crt"

"$HOME/minicloud/worker" enroll --token-file "$HOME/minicloud/enroll.tok" --display-name mint-1
rm -f "$HOME/minicloud/enroll.tok"
```

**Expected output:**
```text
enrolled node <node_id> (pending until approved: mc admin node approve <node_id>)
certificate fingerprint sha256:<fp>
```

On **machine 1**, compare the fingerprint and approve the node:

```bash
./bin/mc admin node list
./bin/mc admin node approve <node_id> --fingerprint sha256:<fp>
```

**Expected output:**
```text
node approved: <node_id> sha256:<fp>
```

### Step 15: Start the worker by hand on machine 2 `[Not run: needs machine 2]`

Set `MINICLOUD_WORKER_ID` explicitly (for example `mint-1`) so drain and status commands can track it across restarts (ADR-0027 Section 8.1 item 5):

```bash
export MINICLOUD_COORDINATOR_URL="https://mc-coord:8443"
export MINICLOUD_CA_FILE="$HOME/minicloud/ca.crt"
export MINICLOUD_WORKER_ID="mint-1"

"$HOME/minicloud/worker"
```

**Expected output:** JSON log lines on stdout including `"msg":"starting MiniCloud worker process...","worker_id":"mint-1"` and no fatal error.

### Step 16: Verify `HEALTHY` and run a smoke-test job from machine 1

On **machine 1**:

```bash
./bin/mc workers
./bin/mc submit --task sleep --payload '{"duration_ms":200}'
./bin/mc get <job_id>
```

**Expected output:**
```text
Registered Workers (1 total):
WORKER ID   STATUS    AVAILABLE/TOTAL   LAST HEARTBEAT   TASKS
mint-1      HEALTHY   4/4               <HH:MM:SS>       [echo sleep sha256_loop]
```
And `mc get <job_id>` shows `State: SUCCEEDED`, `Exit Code: 0`, `Output: {"slept_ms":200}`.

### Step 17: Stop the worker `[Not run: needs machine 2]`

Press `Ctrl-C` (or send `SIGTERM`) in machine 2's worker terminal. The worker logs `"received termination signal, stopping worker agent"` and exits `0`.

---

## Part 3: Upgrade (ADR-0026 Drain Runbook)

Follow [ADR-0026](../adr/0026-node-agent-evolution.md) Section 7.5 (also summarized in [configuration.md](../configuration.md#worker-drain-and-upgrade-runbook)):

1. **On machine 1 — drain and wait until idle:**
   ```bash
   ./bin/mc admin worker drain mint-1 --wait
   ```
   Expected output: `worker drained: mint-1` followed by `worker drained and idle: mint-1`.
2. **On machine 2 — stop the worker:** press `Ctrl-C` (`SIGTERM`). `[Not run: needs machine 2]`
3. **On machine 1 — build the new static binary:** `make build-worker-static`.
4. **On machine 2 — keep a backup and replace the binary:** `[Changes machine 2]` `[Not run: needs machine 2]`
   ```bash
   cp "$HOME/minicloud/worker" "$HOME/minicloud/worker.prev"
   scp <user>@<m1-ip>:~/MiniCloud/bin/worker "$HOME/minicloud/worker.new"
   chmod 0755 "$HOME/minicloud/worker.new"
   mv "$HOME/minicloud/worker.new" "$HOME/minicloud/worker"
   ```
5. **On machine 2 — start with the same `MINICLOUD_WORKER_ID=mint-1`.** The worker re-registers and stays `DRAINING` across the restart. `[Not run: needs machine 2]`
6. **On machine 1 — undrain and verify:**
   ```bash
   ./bin/mc admin worker undrain mint-1
   ./bin/mc workers
   ```
   Expected output: `worker undrained: mint-1`, then `mint-1` shows `HEALTHY`. Remove `worker.prev` on machine 2 once verified.

---

## Part 4: Uninstall

1. **On machine 1 — drain and revoke:**
   ```bash
   ./bin/mc admin worker drain mint-1 --wait
   ```
2. **On machine 2 — stop the worker** (`Ctrl-C` / `SIGTERM`). `[Not run: needs machine 2]`
3. **On machine 1 — revoke the node certificate:**
   ```bash
   ./bin/mc admin node revoke <node_id>
   ```
   Expected output: `node revoked: <node_id>`. (The database keeps the node's history.)
4. **On machine 2 — remove state, CA, binary, and hosts entry:** `[Changes machine 2]` `[Needs sudo for /etc/hosts]` `[Not run: needs machine 2]`
   ```bash
   rm -rf "$HOME/.minicloud" "$HOME/minicloud"
   sudo sed -i '/[[:space:]]mc-coord$/d' /etc/hosts
   ```
5. **On machine 1 — remove the firewall rule:** `[Changes machine 1]` `[Needs sudo]`
   ```bash
   sudo ufw status numbered
   sudo ufw delete <rule-number>
   ```

---

## Part 5: What If (Troubleshooting)

| Symptom / Event | What happens | Recovery |
|---|---|---|
| **Machine 1's LAN IP changed** | Coordinator fails to bind on old IP (or worker cannot reach `mc-coord`). | Update `MINICLOUD_HTTP_ADDR` and restart coordinator on machine 1. Update `<m1-ip> mc-coord` in `/etc/hosts` on machine 2 (`sudo`). Because `mc-coord` is in the server cert SANs, **no** certificate reissue is needed (ADR-0027 Section 3.3). |
| **Wi-Fi turned off (on machine 1 or 2)** | Heartbeats stop; after `MINICLOUD_WORKER_TIMEOUT` (10 s) worker becomes `UNHEALTHY`; after `MINICLOUD_LEASE_DURATION` (30 s) running attempts are swept and retried. A partitioned worker keeps running its attempt until it hears `409` after reconnect. | Turn Wi-Fi back on. The worker reconnects automatically with backoff (ADR-0027 Section 6). |
| **Laptop slept / suspended** | Elapsed-time tickers pause while suspended. On wake, if the lease expired, the coordinator rejects late commits with `409`. If machine 2 slept longer than the node cert lifetime (or clock drifted), TLS fails. | Verify `timedatectl` shows synchronized clocks on both machines. If the worker was marked `OFFLINE`/`UNHEALTHY`, it re-registers on wake; if its node cert expired, re-enroll with `--force`. |
| **Server or node certificate expired** | TLS handshake fails (`certificate has expired or is not yet valid`); worker cannot connect. | **Server cert:** on machine 1 run `coordinator ca issue-server --host <m1-ip> --host mc-coord --host 127.0.0.1 --force` and restart coordinator (workers need no change). **Node cert:** create a node-bound token `mc admin enroll-token create --node <node_id> --expires 1h`, copy to machine 2, run `worker enroll --token-file ... --force`, and approve if needed. |
