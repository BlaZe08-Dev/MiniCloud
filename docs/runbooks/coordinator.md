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

Copy your TLS files (`ca.crt`, `ca.key`, `server.crt`, `server.key`) into `/etc/minicloud/tls/` with `root:minicloud` `0640` (do **not** put `admin.tok` in `/etc/minicloud/` — the coordinator does not read it):

```bash
sudo install -m 0640 -o root -g minicloud /path/to/ca.crt /path/to/ca.key /path/to/server.crt /path/to/server.key /etc/minicloud/tls/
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
MINICLOUD_TLS_CA_FILE=/etc/minicloud/tls/ca.crt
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

**Running `ca` or `admin bootstrap` against `/etc/minicloud/`:** run as `minicloud` with the service environment file so no copy of `ca.key` stays in your home directory:

```bash
sudo -u minicloud env $(grep -v '^#' /etc/minicloud/coordinator.service.env | xargs) /usr/local/lib/minicloud/coordinator admin bootstrap
```

---

## 4. Install and enroll the local worker (`zorin-1`) (Generic template, Owner setup on Zorin)

`deployments/systemd/minicloud-worker-local.service` runs a local in-process worker (`zorin-1`) as `minicloud` talking to `https://127.0.0.1:8443`, with state in `/var/lib/minicloud-worker` (`StateDirectory=minicloud-worker`, mode `0700`). It includes `RestartPreventExitStatus=78` (exit `78` = distrusted; behaviour added in slice `V3-5j`).

On **Zorin (machine 1)** `[Not run: V3-5g]`:

1. Install and enable the unit:
   ```bash
   cd ~/MiniCloud
   sudo install -m 0644 deployments/systemd/minicloud-worker-local.service /etc/systemd/system/
   sudo systemd-analyze verify /etc/systemd/system/minicloud-worker-local.service
   sudo systemctl daemon-reload
   sudo systemctl enable --now minicloud-worker-local.service
   ```
2. Create an enrollment token (`mc` uses `mc.env` with `MINICLOUD_COORDINATOR_URL=https://127.0.0.1:8443`) and approve the node once it sends its CSR:
   ```bash
   ./bin/mc admin enroll-token create --node zorin-1
   ./bin/mc admin node list
   ./bin/mc admin node approve <node-id>
   ```
3. Confirm both `zorin-1` and `mint-1` (when connected) are `HEALTHY`:
   ```bash
   ./bin/mc workers
   ```

---

## 5. Checking and troubleshooting

On **Zorin (machine 1)**:

```bash
systemctl status minicloud-coordinator minicloud-worker-local --no-pager
journalctl -u minicloud-coordinator -u minicloud-worker-local -n 30 --no-pager
curl --cacert /etc/minicloud/tls/ca.crt https://127.0.0.1:8443/readyz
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
2. Build and run forward-only migrations:
   ```bash
   cd ~/MiniCloud
   make build
   ./bin/migrate
   ```
3. Stop the services, install the new binaries, and start them again:
   ```bash
   sudo systemctl stop minicloud-worker-local minicloud-coordinator
   sudo install -m 0755 -o root -g root bin/coordinator bin/worker /usr/local/lib/minicloud/
   sudo systemctl start minicloud-coordinator minicloud-worker-local
   ```
