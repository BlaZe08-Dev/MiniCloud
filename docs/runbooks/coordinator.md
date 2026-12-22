# Runbook: Coordinator and Local Worker (`systemd` on Machine 1)

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Sections 6, 15, 19, and 20.3. Slice `V3-5d`.

This runbook sets up the MiniCloud coordinator and a local worker (`zorin-1`) as `systemd` system services on machine 1 (Zorin), so jobs execute even with no network at all. Steps are marked **Generic** (applies to any deployment) or **Owner setup** (uses the owner's account `minicloud`, paths `/etc/minicloud/`, `/usr/local/lib/minicloud/`, and worker ID `zorin-1`).

- **Never run `sudo` steps as an AI agent.** Every `sudo` command below is owner-run.
- **Secrets stay in `0600` or `0640` files**, never on a command line (`AGENTS.md` Hard rule 11).
- **Status:** `[Not run: V3-5g installs and verifies these units on Zorin.]`

---

## 1. Account, directories, and binaries (Owner setup, `sudo` once on Zorin)

The coordinator runs under its own system account `minicloud`, **not** in the `docker` group and **not** in `sudo` (ADR-0028 Section 20.3). It reaches PostgreSQL over TCP on `127.0.0.1:5433`.

On **Zorin (machine 1)**:

```bash
sudo useradd --system --no-create-home --shell /usr/sbin/nologin minicloud
sudo install -d -m 0755 /usr/local/lib/minicloud
sudo install -d -m 0750 -o root -g minicloud /etc/minicloud /etc/minicloud/tls
```

Build and install the binaries (so `make build` in `~/MiniCloud` never overwrites a running binary):

```bash
cd ~/MiniCloud
make build
sudo install -m 0755 -o root -g root bin/coordinator bin/worker /usr/local/lib/minicloud/
```

Copy your TLS files (`ca.crt`, `ca.key`, `server.crt`, `server.key`) into `/etc/minicloud/tls/` with `root:minicloud` `0640` (do **not** put `admin.tok` in `/etc/minicloud/` — the coordinator does not read it), then remove the old `ca.key`, `server.crt`, and `server.key` from `~/.config/minicloud-tls/` so only `admin.tok`, `ca.crt`, and `mc.env` remain in your home directory:

```bash
sudo install -m 0640 -o root -g minicloud "$HOME/.config/minicloud-tls/ca.crt" "$HOME/.config/minicloud-tls/ca.key" "$HOME/.config/minicloud-tls/server.crt" "$HOME/.config/minicloud-tls/server.key" /etc/minicloud/tls/
rm -f "$HOME/.config/minicloud-tls/ca.key" "$HOME/.config/minicloud-tls/server.crt" "$HOME/.config/minicloud-tls/server.key"
```

---

## 2. Environment file (Generic format, Owner setup values)

`systemd` `EnvironmentFile=` requires plain `KEY=value` lines (no `export` prefix). Create `/etc/minicloud/coordinator.service.env` as `root:minicloud` `0640` on **Zorin (machine 1)**:

```bash
sudo install -m 0640 -o root -g minicloud /dev/null /etc/minicloud/coordinator.service.env
sudoedit /etc/minicloud/coordinator.service.env
```

Put your settings in the file (copy `MINICLOUD_DATABASE_URL` from your `.env`; never pass it on a command line):

```ini
MINICLOUD_STORAGE_DRIVER=postgres
MINICLOUD_DATABASE_URL=postgres://minicloud:<password>@127.0.0.1:5433/minicloud?sslmode=disable
MINICLOUD_AUTH_MODE=on
MINICLOUD_HTTP_ADDR=0.0.0.0:8443
MINICLOUD_TLS_CERT_FILE=/etc/minicloud/tls/server.crt
MINICLOUD_TLS_KEY_FILE=/etc/minicloud/tls/server.key
MINICLOUD_TLS_CLIENT_CA_FILE=/etc/minicloud/tls/ca.crt
MINICLOUD_CA_KEY_FILE=/etc/minicloud/tls/ca.key
```

---

## 3. Install and start the coordinator unit (Generic template, Owner setup on Zorin)

`deployments/systemd/minicloud-coordinator.service` starts after `docker.service` and `network-online.target`, and restarts every 10 s (up to 10 starts in 10 minutes) if PostgreSQL is still coming up.

On **Zorin (machine 1)** `[Not run: V3-5g]`:

```bash
cd ~/MiniCloud
sudo install -m 0644 deployments/systemd/minicloud-coordinator.service /etc/systemd/system/
sudo systemd-analyze verify /etc/systemd/system/minicloud-coordinator.service
sudo systemctl daemon-reload
sudo systemctl enable --now minicloud-coordinator.service
sudo systemctl status minicloud-coordinator.service --no-pager
```

**Switching from manual start to systemd:** only one coordinator can bind port `8443`. Stop any terminal-started `./bin/coordinator` (Ctrl-C or `SIGTERM`) before starting `minicloud-coordinator.service`, and stop `minicloud-coordinator.service` before running `./bin/coordinator` by hand.

**Running `admin bootstrap` or `ca issue-server` against `/etc/minicloud/`:** use `systemd-run` with `EnvironmentFile=/etc/minicloud/coordinator.service.env` so only root/`minicloud` reads the file, `MINICLOUD_DATABASE_URL` never appears on a command line, and no copy of `ca.key` stays in your home directory. Write `admin.tok` straight into a `0600` file (never print it to the terminal):

```bash
(umask 077; set -C; sudo systemd-run --pipe --wait --quiet --uid=minicloud --gid=minicloud \
  --property=EnvironmentFile=/etc/minicloud/coordinator.service.env \
  /usr/local/lib/minicloud/coordinator admin bootstrap --name owner \
  > "$HOME/.config/minicloud-tls/admin.tok")
```

To reissue the server certificate later (since `/etc/minicloud/tls/` is `0750 root:minicloud`, run `ca issue-server` as root and restore `root:minicloud` `0640` on the updated server files):

```bash
sudo systemctl stop minicloud-coordinator 2>/dev/null || true
sudo systemd-run --pipe --wait --quiet \
  --property=EnvironmentFile=/etc/minicloud/coordinator.service.env \
  /usr/local/lib/minicloud/coordinator ca issue-server \
  --host mc-coord --host 192.168.1.25 --host 100.80.20.31 --host 127.0.0.1 --force
sudo chown root:minicloud /etc/minicloud/tls/server.crt /etc/minicloud/tls/server.key
sudo chmod 0640 /etc/minicloud/tls/server.crt /etc/minicloud/tls/server.key
sudo systemctl start minicloud-coordinator
```

---

## 4. Install and enroll the local worker (`zorin-1`) (Generic template, Owner setup on Zorin)

`deployments/systemd/minicloud-worker-local.service` runs a local in-process worker (`zorin-1`) as `minicloud` talking to `https://127.0.0.1:8443`, with state in `/var/lib/minicloud-worker` (`StateDirectory=minicloud-worker`, mode `0700`). It includes `RestartPreventExitStatus=78` (exit `78` = distrusted; behaviour added in slice `V3-5j`).

On **Zorin (machine 1)** `[Not run: V3-5g]` (follows [Remote Worker](remote-worker.md) Steps 9 to 14):

1. Install and verify the unit (do **not** enable or start it until the node is enrolled and approved, or it will exit and burn its start limit):
   ```bash
   cd ~/MiniCloud
   sudo install -m 0644 deployments/systemd/minicloud-worker-local.service /etc/systemd/system/
   sudo systemd-analyze verify /etc/systemd/system/minicloud-worker-local.service
   sudo systemctl daemon-reload
   ```
2. Create the state directory with the right owner (`0700 minicloud:minicloud`, matching `StateDirectory=minicloud-worker` and `StateDirectoryMode=0700`):
   ```bash
   sudo install -d -m 0700 -o minicloud -g minicloud /var/lib/minicloud-worker
   ```
3. Create a single-use enrollment token (`mc` uses `mc.env` with `MINICLOUD_COORDINATOR_URL=https://127.0.0.1:8443`, `MINICLOUD_CA_FILE`, and `MINICLOUD_TOKEN_FILE`; do **not** pass `--node`, which is only for re-keying an existing node ID), and place it in a `0600` file readable by `minicloud`:
   ```bash
   (umask 077; ./bin/mc admin enroll-token create --expires 1h > "$HOME/.config/minicloud-tls/enroll.tok")
   sudo install -m 0600 -o minicloud -g minicloud "$HOME/.config/minicloud-tls/enroll.tok" /var/lib/minicloud-worker/enroll.tok
   rm -f "$HOME/.config/minicloud-tls/enroll.tok"
   ```
4. Enroll as `minicloud` with the unit's `MINICLOUD_NODE_STATE_DIR`, `MINICLOUD_CA_FILE`, and `MINICLOUD_COORDINATOR_URL`, then remove the token file:
   ```bash
   sudo systemd-run --pipe --wait --quiet --uid=minicloud --gid=minicloud \
     --property=Environment=MINICLOUD_COORDINATOR_URL=https://127.0.0.1:8443 \
     --property=Environment=MINICLOUD_CA_FILE=/etc/minicloud/tls/ca.crt \
     --property=Environment=MINICLOUD_NODE_STATE_DIR=/var/lib/minicloud-worker \
     /usr/local/lib/minicloud/worker enroll --token-file /var/lib/minicloud-worker/enroll.tok --display-name zorin-1 \
     && sudo rm -f /var/lib/minicloud-worker/enroll.tok
   ```
   Note the `<node-id>` and `sha256:<fp>` fingerprint printed by `worker enroll`.
5. Approve the node, comparing the fingerprint printed by `worker enroll` with `--fingerprint` (type `y` and press Enter to confirm):
   ```bash
   ./bin/mc admin node list
   ./bin/mc admin node approve <node-id> --fingerprint sha256:<fp>
   ```
6. Enable and start the local worker unit, then confirm both `zorin-1` and `mint-1` (when connected) are `HEALTHY`:
   ```bash
   sudo systemctl enable --now minicloud-worker-local.service
   ./bin/mc workers
   ```

---

## 5. Checking and troubleshooting

On **Zorin (machine 1)**:

```bash
systemctl status minicloud-coordinator minicloud-worker-local --no-pager
journalctl -u minicloud-coordinator -u minicloud-worker-local -n 30 --no-pager
curl --cacert "$HOME/.config/minicloud-tls/ca.crt" https://127.0.0.1:8443/readyz
./bin/mc workers
```

- **Port `8443` already in use:** another coordinator process is running (`ss -tlnp | grep 8443`). Stop it before starting the service.
- **Database ping failed at boot:** `minicloud-postgres` is not up yet (`docker ps --filter name=minicloud-postgres`). The unit retries every 10 s for up to 10 starts.
- **After Zorin wakes from sleep:** `minicloud-coordinator` resumes and workers reconnect automatically (verified in ADR-0027 T6b).

---

## 6. Upgrading (Generic, on Zorin)

1. Take a pre-migration backup (see [Database Backup & Mover](backup.md#part-5-before-every-migration-or-release-upgrade-owner)):
   ```bash
   MINICLOUD_BACKUP_DIR=~/minicloud-backups/pre-migrate ~/MiniCloud/scripts/backup-db.sh dump
   ```
2. Build and run forward-only migrations (`./bin/migrate` needs `MINICLOUD_DATABASE_URL` in its environment; read it from `/etc/minicloud/coordinator.service.env` via `systemd-run` so it never appears on a command line):
   ```bash
   cd ~/MiniCloud
   make build
   sudo systemd-run --pipe --wait --quiet \
     --property=EnvironmentFile=/etc/minicloud/coordinator.service.env \
     "$PWD/bin/migrate"
   ```
3. Stop the services, install the new binaries, and start them again:
   ```bash
   sudo systemctl stop minicloud-worker-local minicloud-coordinator
   sudo install -m 0755 -o root -g root bin/coordinator bin/worker /usr/local/lib/minicloud/
   sudo systemctl start minicloud-coordinator minicloud-worker-local
   ```
