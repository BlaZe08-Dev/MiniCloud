# Runbook: Remote Worker on a Second Machine (In-Process, Manual Start)

This runbook sets up a remote MiniCloud worker on a second Linux machine (machine 2) talking to the coordinator on machine 1 over TLS 1.3 with node mTLS ([ADR-0027](../adr/0027-multi-machine.md) Sections 3, 4.3, 5.3 item 2, and 8; owner decisions OD-52 A+B, OD-53 A, OD-56 C).

**Scope and guarantees:**
- **In-process tasks only** (`echo`, `sleep`, `sha256_loop`) on machine 2 (OD-53 A). Both machines have Docker and Tailscale installed; this setup uses neither.
- **Started by hand** in a terminal on machine 2 (OD-56 C). After the two-machine run passed (2026-12-18, `docs/runs/2026-12-18-two-machine.md`), [Part 6](#part-6-run-the-worker-as-a-systemd-service-v3-4e) installs it as a `systemd` service instead (slice `V3-4e`).
- **PostgreSQL stays on `127.0.0.1:5433` on machine 1.** Never expose Postgres to the LAN or copy a database URL or `.env` to machine 2.
- **Never copy** `ca.key`, `server.key`, an API bearer token (`mct_...`), or `.env` to machine 2. Machine 2 receives only the static worker binary, `ca.crt`, and a single-use enrollment token (`mce_...`, mode `0600`).
- **Never clone machine 2's disk after the worker's first start.** The copy would share its node identity (ADR-0027 Section 4.3 item 6).
- **Never paste tokens** into a command line, a log or a document. The commands below write them straight to `0600` files.

**Values used in the commands.** The commands are written with the owner's real values. If a value changes, replace it everywhere:

| Placeholder | Value | What it is |
|---|---|---|
| `<m1-ip>` | `192.168.1.25` | machine 1 (Zorin, coordinator, named `mc-coord`), interface `wlo1`, user `neelesh` |
| `<m2-ip>` | `192.168.1.14` | machine 2 (Mint 22.3, glibc 2.39, `x86_64`), interface `wlp2s0`, user `blazeee` |

**Terminals.** Each step names the terminal it runs in:

| Terminal | Machine | Used for |
|---|---|---|
| **T1** | machine 1 | setup, then the running coordinator |
| **T2** | machine 1 | firewall, build and `mc` commands |
| **T3** | machine 2 | everything on machine 2, then the running worker |

**Change and privilege legend:**
- `[Changes router]` — modifies your router's DHCP reservation table.
- `[Changes machine 1]` / `[Changes machine 2]` — writes files or config on that machine.
- `[Needs sudo]` — requires root privileges (`sudo`) on that machine.
- `[Not run: needs machine 2]` — cannot be executed on machine 1 alone.

---

## Before you start

- [ ] You are at machine 1's own keyboard, not connected over SSH or Tailscale. Step 6 turns on a firewall.
- [ ] `~/MiniCloud` on machine 1 is on an up-to-date `main` that has this runbook: `grep -c worker-static ~/MiniCloud/Makefile` prints a number above 0.
- [ ] PostgreSQL is running on machine 1:
  ```bash
  docker ps --filter name=minicloud-postgres --format '{{.Names}} {{.Status}}'
  ```
  Expected: `minicloud-postgres Up ... (healthy)`. **Only if it is missing or not healthy**, run `make db-up` in `~/MiniCloud`. It may recreate the container, which disconnects everything that uses the database for a moment; the data is in a volume and stays.
- [ ] Both laptops are on the same Wi-Fi network, and both addresses are reserved in the router (Step 1).
- [ ] Machine 1 reaches machine 2: `ping -c 3 192.168.1.14` (`<m2-ip>`) shows `0% packet loss`. On the owner's Wi-Fi, 35 to 56 ms is normal.
- [ ] Machine 2 reaches machine 1: `ping -c 3 192.168.1.25` (`<m1-ip>`) shows `0% packet loss`.
- [ ] Three terminals are open: T1 and T2 on machine 1, T3 on machine 2.

---

## Part 1: Machine 1 (Coordinator)

### Step 1: Reserve LAN addresses in the router `[Changes router]`

Router web UIs differ, so follow your router's DHCP / LAN settings. On the owner's Airtel/Nokia router the admin page needs `https://` and a login; if you cannot reach it, set a manual address with `nmcli` instead (below).
1. Find the MAC address of the Wi-Fi interface: `ip link show wlo1` on machine 1, `ip link show wlp2s0` on machine 2.
2. Open your router's admin page -> **LAN / DHCP Server -> Address Reservation** (or **Static Leases**).
3. Reserve `192.168.1.25` (`<m1-ip>`) for machine 1 and `192.168.1.14` (`<m2-ip>`) for machine 2. Machine 2's address must be reserved because machine 1's firewall rules name it (ADR-0027 Section 4.3 item 1).
4. Reconnect Wi-Fi on each laptop and confirm:

```bash
ip -br -4 addr show wlo1      # machine 1: expect 192.168.1.25/24
ip -br -4 addr show wlp2s0    # machine 2: expect 192.168.1.14/24
```

**Without the router: a manual address with `nmcli`** `[Changes machine 1 or 2]`. Used in the 2026-12-18 run for T7. Pick a free address outside the router's DHCP pool if you know it; `<conn>` is the connection name, `<router>` usually `192.168.1.1`:

```bash
nmcli -g GENERAL.CONNECTION device show wlo1      # prints <conn>; wlp2s0 on machine 2
nmcli connection modify "<conn>" ipv4.method manual ipv4.addresses 192.168.1.25/24 ipv4.gateway <router> ipv4.dns <router>
nmcli connection up "<conn>"
```

Back to DHCP:

```bash
nmcli connection modify "<conn>" ipv4.method auto ipv4.addresses '' ipv4.gateway '' ipv4.dns ''
nmcli connection up "<conn>"
```

A manual address is not known to the router, which may later lease the same address to another device; a reservation does not have that risk.

### Step 2: Check machine 1's clock (read-only) — T1

Both machines must have synchronized clocks before issuing certificates or enrolling (ADR-0027 Section 5.3 item 2):

```bash
timedatectl | grep -E 'synchronized|NTP'
```

**Expected output:**
```text
System clock synchronized: yes
              NTP service: active
```

### Step 3: Write the two settings files — T1 `[Changes machine 1]`

The coordinator binds to machine 1's LAN address (not `0.0.0.0`, and not `127.0.0.1`), with `MINICLOUD_AUTH_MODE=on` and `MINICLOUD_STORAGE_DRIVER=postgres` (ADR-0027 Sections 3.2 and 4.1). With `MINICLOUD_AUTH_MODE=off` on a non-loopback `MINICLOUD_HTTP_ADDR`, the coordinator refuses to start (`internal/config/config.go:506`).

The files hold paths and addresses, no secrets: the database URL is read from `~/MiniCloud/.env` when the file is loaded, so the password never reaches your shell history.

```bash
mkdir -p -m 0700 "$HOME/.config/minicloud-tls"

cat > "$HOME/.config/minicloud-tls/coordinator.env" <<'END'
export MINICLOUD_STORAGE_DRIVER=postgres
export MINICLOUD_DATABASE_URL="$(grep -E '^MINICLOUD_DATABASE_URL=' "$HOME/MiniCloud/.env" | cut -d= -f2-)"
export MINICLOUD_AUTH_MODE=on
export MINICLOUD_HTTP_ADDR="192.168.1.25:8443"
export MINICLOUD_TLS_CLIENT_CA_FILE="$HOME/.config/minicloud-tls/ca.crt"
export MINICLOUD_CA_KEY_FILE="$HOME/.config/minicloud-tls/ca.key"
export MINICLOUD_TLS_CERT_FILE="$HOME/.config/minicloud-tls/server.crt"
export MINICLOUD_TLS_KEY_FILE="$HOME/.config/minicloud-tls/server.key"
END

cat > "$HOME/.config/minicloud-tls/mc.env" <<'END'
export MINICLOUD_COORDINATOR_URL="https://192.168.1.25:8443"
export MINICLOUD_CA_FILE="$HOME/.config/minicloud-tls/ca.crt"
export MINICLOUD_TOKEN_FILE="$HOME/.config/minicloud-tls/admin.tok"
END
```

*(For a two-place or `systemd` setup with a local worker, [Coordinator](coordinator.md) binds `0.0.0.0:8443` with per-interface `ufw` rules instead of a single LAN IP, and `mc.env` uses `https://127.0.0.1:8443`; see [ADR-0028](../adr/0028-operations-backup-metrics.md) AM-11.)*

Load `coordinator.env` in T1 now. Do this again in every new terminal that runs `./bin/coordinator` or `./bin/migrate`:

```bash
cd ~/MiniCloud
. "$HOME/.config/minicloud-tls/coordinator.env"
[ -n "$MINICLOUD_DATABASE_URL" ] && echo "database URL loaded"
```

**Expected output:** `database URL loaded`.

### Step 4: Initialize CA and issue the server certificate including `mc-coord` — T1 `[Changes machine 1]`

Build the binaries, initialize the CA (skip `ca init` if you already have a MiniCloud CA), and issue the server certificate with **every** name that may be used:

```bash
make build
./bin/coordinator ca init
./bin/coordinator ca issue-server --host 192.168.1.25 --host mc-coord --host 127.0.0.1
```

If a server certificate already exists and you are adding a name, add `--force` to `issue-server` and restart the coordinator afterwards.

**Expected output** (after the build lines):
```text
MiniCloud CA created
  certificate: /home/neelesh/.config/minicloud-tls/ca.crt
  key:         /home/neelesh/.config/minicloud-tls/ca.key (mode 0600, keep it on this machine)
  fingerprint: sha256:<hex>
server certificate issued for 192.168.1.25, mc-coord, 127.0.0.1
  certificate: /home/neelesh/.config/minicloud-tls/server.crt
  key:         /home/neelesh/.config/minicloud-tls/server.key (mode 0600)
  fingerprint: sha256:<hex>
```

### Step 5: Migrate the database and bootstrap the admin client — T1 `[Changes machine 1]`

The admin token goes straight into a `0600` file and is not shown. `set -C` stops the command from overwriting an existing token file:

```bash
./bin/migrate
(umask 077; set -C; ./bin/coordinator admin bootstrap --name owner > "$HOME/.config/minicloud-tls/admin.tok")
stat -c '%a %s %n' "$HOME/.config/minicloud-tls/admin.tok"
```

**Expected output:** `Successfully applied <n> migration(s).` (or `Database is already up to date. 0 migrations applied.`), then a line starting with `600` and a size above 0.

- `cannot overwrite existing file`: you already have a token file. Keep it and go on.
- `an enabled admin client already exists`: the database already has an admin, so use that admin's token. This run left an empty `admin.tok`; delete it before saving the right token there.

### Step 6: Configure the firewall on machine 1 — T2 `[Changes machine 1]` `[Needs sudo]`

Only machine 2 (`<m2-ip>`) may reach two ports on machine 1: `8443` for the coordinator, and `22` for the `scp` in Step 11. **Order matters: add the allow rules first, enable the firewall last.** Once enabled, every other incoming LAN connection is refused, SSH from other devices included. If another device needs SSH to machine 1, add its own rule before `ufw enable`.

**6a. Record the state now.** The undo depends on it:

```bash
sudo ufw status verbose | tee "$HOME/.config/minicloud-tls/ufw-before.txt"
grep '^DEFAULT_INPUT_POLICY' /etc/default/ufw | tee -a "$HOME/.config/minicloud-tls/ufw-before.txt"
```

**Expected output on the owner's machine 1** (firewall off; `DROP` means incoming is denied once it is on):
```text
Status: inactive
DEFAULT_INPUT_POLICY="DROP"
```

**6b. Add the rules, then enable:**

```bash
sudo ufw default deny incoming
sudo ufw allow from 192.168.1.14 to any port 22 proto tcp
sudo ufw allow from 192.168.1.14 to any port 8443 proto tcp
sudo ufw enable
sudo ufw status numbered
```

*(When binding `0.0.0.0:8443` across LAN and Tailscale, restrict each rule by interface as well as source address — e.g. `sudo ufw allow in on <lan-iface> from 192.168.1.14 to any port 8443 proto tcp` and a matching Tailscale rule; see [Two-place network](two-place-network.md) and [ADR-0028](../adr/0028-operations-backup-metrics.md) AM-11.)*

If a rule prints `Skipping adding existing rule`, it was there before. Do not delete that one in the undo. If `ufw` was already active, `ufw enable` changes nothing.

**Expected output of the last command:**
```text
Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 22/tcp                     ALLOW IN    192.168.1.14
[ 2] 8443/tcp                   ALLOW IN    192.168.1.14
```

**To undo Step 6 later** (back to the state in `ufw-before.txt`):

```bash
cat "$HOME/.config/minicloud-tls/ufw-before.txt"
sudo ufw delete allow from 192.168.1.14 to any port 8443 proto tcp
sudo ufw delete allow from 192.168.1.14 to any port 22 proto tcp
```

**Only if `ufw-before.txt` says `Status: inactive`**, finish by turning the firewall off again:

```bash
sudo ufw disable
```

`sudo ufw status verbose` must now match `ufw-before.txt`. If `ufw-before.txt` shows `DEFAULT_INPUT_POLICY="ACCEPT"`, also run `sudo ufw default allow incoming`; if it shows `"REJECT"`, run `sudo ufw default reject incoming`.

### Step 7: Start the coordinator and verify `MINICLOUD_AUTH_MODE=on` — T1, then T2

In **T1**, start the coordinator and leave it running (`Ctrl-C` stops it):

```bash
./bin/coordinator
```

In **T2**, load the `mc` settings. **Do this again in every new terminal on machine 1 before any `./bin/mc` command**, also for a later upgrade or uninstall. Without it `mc` tries `127.0.0.1:8080` and prints `connection refused`:

```bash
cd ~/MiniCloud
. "$HOME/.config/minicloud-tls/mc.env"
```

Then verify `/readyz` and auth enforcement:

```bash
curl -s --cacert "$MINICLOUD_CA_FILE" "$MINICLOUD_COORDINATOR_URL/readyz"
curl -s -o /dev/null -w "%{http_code}\n" --cacert "$MINICLOUD_CA_FILE" "$MINICLOUD_COORDINATOR_URL/v1/workers"
./bin/mc workers
```

**Expected output:**
```text
{"status":"ready"}
401
Registered Workers (0 total):
WORKER ID   STATUS   AVAILABLE/TOTAL   LAST HEARTBEAT   TASKS
```

`401` is correct: that request had no token.

### Step 8: Build the static worker binary — T2 `[Changes machine 1]`

Build a `CGO_ENABLED=0` static `linux/amd64` worker so machine 2's glibc version does not matter (ADR-0027 Section 8.1 item 2, G8). It is written to `bin/worker-static`, so `make build` never replaces it:

```bash
make build-worker-static
file bin/worker-static
go version -m bin/worker-static | grep -E 'CGO_ENABLED|GOOS|GOARCH'
sha256sum bin/worker-static "$HOME/.config/minicloud-tls/ca.crt"
```

**Expected output** (after the build lines, followed by the two sums):
```text
bin/worker-static: ELF 64-bit LSB executable, x86-64, version 1 (SYSV), statically linked, ...
	build	CGO_ENABLED=0
	build	GOARCH=amd64
	build	GOOS=linux
```

Keep the two sums on screen for Step 11.

### Step 9: Create a single-use enrollment token — T2 `[Changes machine 1]`

The token is valid for 1 hour and goes straight into a `0600` file:

```bash
(umask 077; ./bin/mc admin enroll-token create --expires 1h > "$HOME/.config/minicloud-tls/enroll.tok")
stat -c '%a %s %n' "$HOME/.config/minicloud-tls/enroll.tok"
```

**Expected output** (the `mce_...` token itself is not shown):
```text
enrollment token et_<id>, single use, expires <timestamp>; shown once, give it to the node in a 0600 file
600 <size> /home/neelesh/.config/minicloud-tls/enroll.tok
```

---

## Part 2: Machine 2 (Remote Worker)

### Step 10: Preflight checks on machine 2 (read-only) — T3 (run 2026-12-18, passed)

Check the distribution, architecture, glibc version (informational — the static binary does not depend on it), clock, free disk, `curl`, and that no HTTP proxy is set (ADR-0027 Section 8.1 item 1, G11):

```bash
cat /etc/os-release
uname -m
ldd --version | head -n 1
timedatectl | grep -E 'synchronized|NTP'
df -h "$HOME"
command -v curl || echo "curl missing: sudo apt install curl"
env | grep -i proxy || echo "no proxy env set"
```

**Expected output:**
- `uname -m` prints `x86_64`.
- `timedatectl` shows `System clock synchronized: yes`.
- The last line is `no proxy env set`. If a proxy is set, unset it in T3 before going on, so worker traffic is not sent through it.

### Step 11: Copy files to machine 2 and verify SHA-256 sums — T3 `[Changes machine 2]` (run 2026-12-18, passed)

Copy **only** the static worker, `ca.crt` and `enroll.tok`. `scp` from machine 2 needs an SSH server on machine 1 (`systemctl is-active ssh` prints `active`; it was there in the 2026-12-18 run). Each `scp` asks for `neelesh`'s password on machine 1; the first one also asks you to accept machine 1's host key:

```bash
mkdir -p -m 0700 "$HOME/minicloud"
scp neelesh@192.168.1.25:MiniCloud/bin/worker-static "$HOME/minicloud/worker"
scp neelesh@192.168.1.25:.config/minicloud-tls/ca.crt "$HOME/minicloud/ca.crt"
(umask 077; scp neelesh@192.168.1.25:.config/minicloud-tls/enroll.tok "$HOME/minicloud/enroll.tok")
chmod 0755 "$HOME/minicloud/worker"
chmod 0644 "$HOME/minicloud/ca.crt"
chmod 0600 "$HOME/minicloud/enroll.tok"
sha256sum "$HOME/minicloud/worker" "$HOME/minicloud/ca.crt"
```

Both sums must equal those of Step 8. A USB stick works too; then delete the token from the stick afterwards.

Now delete machine 1's copy of the token, in **T2**:

```bash
rm -f "$HOME/.config/minicloud-tls/enroll.tok"
```

### Step 12: Add `mc-coord` to `/etc/hosts` and write the worker settings — T3 `[Changes machine 2]` `[Needs sudo]` (run 2026-12-18, passed)

Machine 2 reaches machine 1 by the name `mc-coord` (OD-52 A+B). The static worker uses Go's own resolver, which reads `/etc/hosts`. In a two-place setup (OD-63 A), `/etc/hosts` keeps **two** `mc-coord` lines—home Wi-Fi first and Tailscale second—so nothing is edited when travelling (the one exception is case F3 in [Two-place network](two-place-network.md#3-mint-etchosts-order-wi-fi-first-tailscale-second-owner-setup)). The command below adds only the first (Wi-Fi) line; see [Two-place network Section 3](two-place-network.md#3-mint-etchosts-order-wi-fi-first-tailscale-second-owner-setup) for adding the second (Tailscale) line:

```bash
grep -q 'mc-coord' /etc/hosts || printf '%s\tmc-coord\n' '192.168.1.25' | sudo tee -a /etc/hosts
getent hosts mc-coord
```

**Expected output of the last command:**
```text
192.168.1.25    mc-coord
```

If it shows another address, an old line is still there; edit it with `sudo nano /etc/hosts`.

Set an explicit `MINICLOUD_WORKER_ID`, so drain and status commands can follow the worker across restarts (ADR-0027 Section 8.1 item 5). The file holds no secrets:

```bash
cat > "$HOME/minicloud/worker.env" <<'END'
export MINICLOUD_COORDINATOR_URL="https://mc-coord:8443"
export MINICLOUD_CA_FILE="$HOME/minicloud/ca.crt"
export MINICLOUD_WORKER_ID="mint-1"
END
. "$HOME/minicloud/worker.env"
```

Load `worker.env` again in every new terminal on machine 2 before running the worker.

### Step 13: Check that 8443 is reachable and PostgreSQL is not (read-only) — T3 (run 2026-12-18, passed)

Run both. The second result proves something only if the first one works:

```bash
curl -sS -m 10 --cacert "$MINICLOUD_CA_FILE" "$MINICLOUD_COORDINATOR_URL/readyz"
timeout 2 bash -c 'cat < /dev/null > /dev/tcp/mc-coord/5433' 2>/dev/null && echo "UNEXPECTED: 5433 reachable" || echo "OK: 5433 refused/unreachable"
```

**Expected output:**
```text
{"status":"ready"}
OK: 5433 refused/unreachable
```

If the first command fails, stop here. The enrollment token is still unused:
- **Timeout:** firewall rule (Step 6), or the laptops are on different networks.
- **Connection refused:** the coordinator is not running in T1 (Step 7).
- **Could not resolve host:** hosts file (Step 12).
- **Certificate error:** wrong `ca.crt`, a missing name in the certificate (Step 4), or a wrong clock (Step 10).

### Step 14: Enroll machine 2 and approve on machine 1 — T3, then T2 `[Changes machine 2]` (run 2026-12-18, passed)

In **T3**, enroll. This creates `~/.minicloud/` (mode `0700`) and `node.key` (mode `0600`, never leaves machine 2), and sends a signing request with the one-time token:

```bash
"$HOME/minicloud/worker" enroll --token-file "$HOME/minicloud/enroll.tok" --display-name mint-1 && rm -f "$HOME/minicloud/enroll.tok"
```

**Expected output:**
```text
enrolled node <node_id> (pending until approved: mc admin node approve <node_id>)
certificate fingerprint sha256:<fp>
```

In **T2**, approve with the node ID and the fingerprint **shown in T3**:

```bash
./bin/mc admin node list
./bin/mc admin node approve <node_id> --fingerprint sha256:<fp>
```

The command shows the fingerprint and asks. Compare it with T3, then type `y` and press Enter. Enter alone means no, and prints `Error: not approved`:
```text
node <node_id> (mint-1)
certificate fingerprint sha256:<fp>
Approve only if this is the fingerprint the worker printed. Approve? [y/N] y
node approved: <node_id> sha256:<fp>
```

### Step 15: Start the worker by hand on machine 2 — T3 (run 2026-12-18, passed)

```bash
. "$HOME/minicloud/worker.env"
"$HOME/minicloud/worker"
```

**Expected output:** JSON log lines that include `"msg":"worker successfully registered with coordinator","worker_id":"mint-1"`. Leave it running.

### Step 16: Verify `HEALTHY` and run a smoke-test job — T2 (run 2026-12-18, passed)

```bash
./bin/mc workers
./bin/mc submit --task sleep --payload '{"duration_ms":200}'
```

**Expected output:**
```text
Registered Workers (1 total):
WORKER ID   STATUS    AVAILABLE/TOTAL   LAST HEARTBEAT   TASKS
mint-1      HEALTHY   4/4               <HH:MM:SS>       [echo sleep sha256_loop]
Job Submitted Successfully!
  ID:           <job_id>
  ...
```

Then, with that job ID:

```bash
./bin/mc get <job_id>
```

It shows `State: SUCCEEDED`, `Exit Code: 0` and `Output: {"slept_ms":200}`.

### Step 17: Stop the worker — T3 `(run 2026-12-18, passed)`

Press `Ctrl-C` in T3. The worker logs `"received termination signal, stopping worker agent"`, then `"worker process exited cleanly"`, and exits `0`.

---

## Part 3: Upgrade (ADR-0026 Drain Runbook)

Follow [ADR-0026](../adr/0026-node-agent-evolution.md) Section 7.5 (also summarized in [configuration.md](../configuration.md#worker-drain-and-upgrade-runbook)). The coordinator must be running (T1). Update `~/MiniCloud` to the version you want first.

1. **T2 — load the settings, drain, and wait until idle:**
   ```bash
   cd ~/MiniCloud
   . "$HOME/.config/minicloud-tls/mc.env"
   ./bin/mc admin worker drain mint-1 --wait
   ```
   Expected output: `worker drained: mint-1` followed by `worker drained and idle: mint-1`.
2. **T3 — stop the worker:** press `Ctrl-C`. `(drain/upgrade/restart ran 2026-12-18, 2026-12-23, and 2026-12-24)`
3. **T2 — build the new static binary:**
   ```bash
   make build-worker-static
   sha256sum bin/worker-static
   ```
4. **T3 — keep a backup and replace the binary:** `[Changes machine 2]` `(run 2026-12-18, 2026-12-23, and 2026-12-24, passed)`
   ```bash
   cp "$HOME/minicloud/worker" "$HOME/minicloud/worker.prev"
   scp neelesh@192.168.1.25:MiniCloud/bin/worker-static "$HOME/minicloud/worker.new"
   chmod 0755 "$HOME/minicloud/worker.new"
   sha256sum "$HOME/minicloud/worker.new"
   ```
   Only if the sum equals the one in T2:
   ```bash
   mv "$HOME/minicloud/worker.new" "$HOME/minicloud/worker"
   ```
5. **T3 — start it again as in Step 15.** `worker.env` keeps the same worker ID, so the worker re-registers and stays `DRAINING` across the restart. `(run 2026-12-18, 2026-12-23, and 2026-12-24, passed)`
6. **T2 — undrain and verify:**
   ```bash
   ./bin/mc admin worker undrain mint-1
   ./bin/mc workers
   ```
   Expected output: `worker undrained: mint-1`, then `mint-1` shows `HEALTHY`. Run the smoke test of Step 16 again. After it passes, remove `worker.prev` on machine 2.

---

## Part 4: Uninstall

1. **T2 — load the settings, drain, and find the node ID:**
   ```bash
   cd ~/MiniCloud
   . "$HOME/.config/minicloud-tls/mc.env"
   ./bin/mc admin worker drain mint-1 --wait
   ./bin/mc admin node list
   ```
2. **T3 — stop the worker** (`Ctrl-C`, or, with the service of Part 6, its uninstall there first). `[Not run: needs machine 2]`
3. **T2 — revoke the node certificate:**
   ```bash
   ./bin/mc admin node revoke <node_id>
   ```
   Expected output: `node revoked: <node_id>`. (The database keeps the node's history.)
4. **T3 — remove state, CA, binary, and hosts entry:** `[Changes machine 2]` `[Needs sudo for /etc/hosts]` `[Not run: needs machine 2]`
   ```bash
   rm -rf "$HOME/.minicloud" "$HOME/minicloud"
   sudo sed -i '/[[:space:]]mc-coord$/d' /etc/hosts
   ```
5. **T2 — restore the firewall:** run "To undo Step 6 later" in [Step 6](#step-6-configure-the-firewall-on-machine-1--t2-changes-machine-1-needs-sudo). `[Changes machine 1]` `[Needs sudo]`

---

## Run the Two-Machine Test

`scripts/test-two-machine.sh` runs steps T0 to T9 of [ADR-0027](../adr/0027-multi-machine.md) Section 9.2. You need both laptops next to each other. The script itself needs about 7 minutes (measured in a rehearsal on one machine); your own actions come on top, and T7 (the router) takes the longest. Start it on machine 1. It prints every action for you ("turn Wi-Fi off on the Mint laptop"), checks the result in the database, and prints PASS or FAIL. It never logs in to machine 2 and never changes a network setting. `(run 2026-12-18, passed: [2026-12-18-two-machine.md](../runs/2026-12-18-two-machine.md))`

**Before you start:**
- Steps 1 and 6 (addresses, firewall) and the `mc-coord` line of Step 12 are done. The other steps are not needed: the test brings its own certificates, tokens and worker.
- Your own coordinator is stopped (`Ctrl-C` in T1), because the test uses port 8443 too. Your own worker on machine 2 is stopped as well.
- The worktree you run it from has its own test database in `.env` (`~/MiniCloud-claude` has one; `~/MiniCloud` is refused) and no uncommitted changes.

```bash
cd ~/MiniCloud-claude
./scripts/test-two-machine.sh --dry-run    # shows every step; changes nothing
./scripts/test-two-machine.sh
```

- **Keep Wi-Fi off until it says NOW.** In the 2026-12-18 run, T4 failed twice because Wi-Fi on machine 1 was switched on again 1 to 4 s after it was switched off (`journalctl -u NetworkManager` shows both `radio-control` lines); the script now says `address back` when that happens.
- **When it says NOW, act at once.** The worker on machine 2 keeps a finished result for only 60 seconds while it is cut off. If a step fails because you were too slow, type `again`.
- T2 to T9 can be skipped with `skip`. A run with a skipped step ends with `RESULT: INCOMPLETE`, not `PASS`. T7 changes machine 1's address (router reservation, or `nmcli` as in Step 1) and puts it back.
- **T6a needs suspend on machine 2.** A laptop used as a server may have suspend masked (`systemctl status suspend.target` shows `masked`); then Suspend does nothing, or, as on the Mint laptop on 2026-12-18 after unmasking, the laptop may reboot instead of resuming (`uptime -s` shows the reboot; `m2.sh slept` prints 0). Unmask only for the test (`sudo systemctl unmask sleep.target suspend.target`) and mask again afterwards (`sudo systemctl mask sleep.target suspend.target`).
- The log stays in `~/minicloud-runs/two-machine-<time>/`. At the end, stop the worker on machine 2 and run `rm -rf ~/minicloud-test` there.

---

## Part 5: What If (Troubleshooting)

Commands on machine 1 need `mc.env` (for `mc`) or `coordinator.env` (for `coordinator`) loaded first, as in Steps 3 and 7.

| Symptom / Event | What happens | Recovery |
|---|---|---|
| **Machine 1's LAN IP changed** | The coordinator fails to bind to the old IP, or the worker cannot reach `mc-coord`. | **Machine 1:** change the address in `coordinator.env`, load the file and restart the coordinator. **Machine 2:** change the `mc-coord` line in `/etc/hosts` (`sudo`). The worker needs **no** new certificate, because it uses the name (ADR-0027 Section 3.3). **`mc` on machine 1** uses the IP, and the new one is not in the certificate (`x509: certificate is valid for ...`): add a `<m1-ip> mc-coord` line with the new address to machine 1's `/etc/hosts`, set the URL in `mc.env` to `https://mc-coord:8443`, and load the file. |
| **Machine 2's LAN IP changed** | Machine 1's firewall drops its traffic; connections time out. | Restore the router reservation, or add the two rules of Step 6b for the new address and delete the old ones. |
| **Wi-Fi turned off (on machine 1 or 2)** | Heartbeats stop; after `MINICLOUD_WORKER_TIMEOUT` (10 s) worker becomes `UNHEALTHY`; after `MINICLOUD_LEASE_DURATION` (30 s) running attempts are swept and retried. A partitioned worker keeps running its attempt until it hears `409` after reconnect. | Turn Wi-Fi back on. The worker reconnects automatically with backoff (ADR-0027 Section 6). |
| **Laptop slept / suspended** | Elapsed-time tickers pause while suspended. On wake, if the lease expired, the coordinator rejects late commits with `409`. If machine 2 slept longer than the node cert lifetime (or clock drifted), TLS fails. | Check that `timedatectl` shows synchronized clocks on both machines. The worker recovers with its next heartbeats. If its node certificate expired, see the last row. |
| **Machine 2 lost or stolen** | Its node certificate still works until it is revoked. | On machine 1, at once: `./bin/mc admin node list`, then `./bin/mc admin node revoke <node_id>`. Its next request gets `401` (ADR-0027 Section 4.3 item 5). Then delete its firewall rules (Step 6 undo, the two `delete` lines). |
| **Server certificate expired** (1 year) | TLS handshake fails (`certificate has expired or is not yet valid`); neither `mc` nor the worker can connect. | On machine 1: `./bin/coordinator ca issue-server --host 192.168.1.25 --host mc-coord --host 127.0.0.1 --force`, then restart the coordinator. Workers need no change. |
| **Node certificate expired** (90 days without renewal) | TLS handshake fails; the worker keeps retrying. | Stop the worker. Repeat Step 9 with `--node <node_id>` added to `enroll-token create`, and copy the token as in Step 11. On machine 2 run the Step 14 `enroll` command with `--force` added. Approve it as in Step 14: a new certificate always starts `pending`. Then start the worker. |

---

## Part 6: Run the Worker as a systemd Service (V3-4e)

The unit file is [`deployments/systemd/minicloud-worker.service`](../../deployments/systemd/minicloud-worker.service) (ADR-0027 Section 8.1 item 7, OD-56 C). It runs the worker as `blazeee` with the settings of Step 12, starts it at boot after `network-online.target`, and restarts it 30 s after an error exit, at most 5 starts in 10 minutes. Why the limit: a revoked node and a failed first registration both exit with status 1, so a revoked worker would otherwise restart forever. A late network needs no restart: an approved worker retries `GET /v1/enroll/status` until the coordinator answers (`internal/worker/enroll.go` `waitApproved`). Exit status 78 (`worker distrust`, [worker-distrust.md](worker-distrust.md)) is never restarted (`RestartPreventExitStatus=78`). A stop (`systemctl stop`, or the worker's own clean exit) is not restarted (run 2026-12-18, passed; see [the run record](../runs/2026-12-18-two-machine.md#systemd-service-checks-v3-4e-runbook-part-6)).

**Wi-Fi at boot.** The worker can only connect at boot if the Wi-Fi connection comes up before anyone logs in. That holds when the connection is for all users and its password is stored by the system, not in your keyring:

```bash
nmcli -g connection.permissions,802-11-wireless-security.psk-flags connection show "<conn>"
```

An empty first field and `0` mean yes. Otherwise: `nmcli connection modify "<conn>" connection.permissions '' 802-11-wireless-security.psk-flags 0`, which asks for the Wi-Fi password once (`[Needs sudo]` may apply).

### Install — T3 `[Changes machine 2]` `[Needs sudo]` (run 2026-12-18, passed)

Steps 10 to 14 are done, and the worker is stopped (`Ctrl-C`). Copy the unit from machine 1 and install it:

```bash
scp neelesh@192.168.1.25:MiniCloud/deployments/systemd/minicloud-worker.service "$HOME/minicloud/"
sudo install -m 0644 "$HOME/minicloud/minicloud-worker.service" /etc/systemd/system/minicloud-worker.service
sudo systemctl daemon-reload
sudo systemctl enable --now minicloud-worker
systemctl status minicloud-worker --no-pager
```

Expected: `Active: active (running)`, and in T2 `./bin/mc workers` shows `mint-1` `HEALTHY`. The log: `journalctl -u minicloud-worker -f`. The unit names the user `blazeee`, the folder `/home/blazeee/minicloud` and the worker ID `mint-1`; if yours differ, change them in the copied file before `install`.

Upgrade (Part 3) with the service: replace `Ctrl-C` with `sudo systemctl stop minicloud-worker`, and "start it again" with `sudo systemctl start minicloud-worker`.

### Test by hand — T3 and T2 `[Changes machine 2]` `[Needs sudo]` (run 2026-12-18, passed)

Three checks, each with what to expect. Run them in this order; the last one ends with a new enrollment.

1. **Starts at boot.** `sudo reboot` on machine 2. Do **not** log in. In T2, within about 2 minutes of the boot: `./bin/mc workers` shows `mint-1` `HEALTHY`. If it never comes, check "Wi-Fi at boot" above, then log in and read `journalctl -b -u minicloud-worker`.
2. **The network comes up late.** In T3:
   ```bash
   nmcli radio wifi off
   sudo systemctl restart minicloud-worker
   sleep 90
   nmcli radio wifi on
   ```
   Within 1 minute of `wifi on`, `mint-1` is `HEALTHY` again (T2). Then `systemctl show minicloud-worker -p NRestarts` prints `NRestarts=0` or a small number, and `systemctl is-active minicloud-worker` prints `active`.
3. **No endless restarts after a revoke.** In T2: `./bin/mc admin node list`, then `./bin/mc admin node revoke <node_id>`. Wait 3 minutes. In T3:
   ```bash
   systemctl is-active minicloud-worker
   systemctl show minicloud-worker -p NRestarts
   journalctl -u minicloud-worker --since -5min | grep -c 'starting MiniCloud worker process'
   ```
   Expected: `failed`, `NRestarts` at most `5`, and the service stopped with `Start request repeated too quickly`. Note that the 5-in-10-minutes limit (`StartLimitBurst=5`, `StartLimitIntervalSec=600`) counts every start of the unit in the window, including the boot start and any manual restart (such as check 2). So run check 3 at least 10 minutes after the last start, or expect fewer automatic restarts (for example, in the 2026-12-18 run, boot + check 2's manual restart + 3 automatic restarts reached the burst limit, leaving `NRestarts=4` and `3` in the 5-minute grep). A stop with `Start request repeated too quickly` is the pass condition. The same limit, checked on machine 1 with a stand-in that always fails (`systemd-run --user -p Restart=on-failure -p RestartSec=1 -p StartLimitIntervalSec=600 -p StartLimitBurst=5 /bin/false`), ended `failed` with `NRestarts=5` (V3-4e1). To use machine 2 again: Step 9 with `--node <node_id>`, Step 14 with `--force`, then `sudo systemctl reset-failed minicloud-worker` and `sudo systemctl start minicloud-worker`.

### Uninstall — T3 `[Changes machine 2]` `[Needs sudo]` `[Not run: needs machine 2]`

Drain first (Part 4 item 1), then:

```bash
sudo systemctl disable --now minicloud-worker
sudo rm /etc/systemd/system/minicloud-worker.service
sudo systemctl daemon-reload
sudo systemctl reset-failed minicloud-worker 2>/dev/null || true
```

Then go on with Part 4 from item 3.
