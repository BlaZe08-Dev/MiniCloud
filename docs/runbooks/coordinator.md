# Runbook: Coordinator and Local Worker (`systemd` on Machine 1)

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Sections 6, 15, 19, and 20.3. Slice `V3-5d`.

This runbook sets up the MiniCloud coordinator and a local worker (`zorin-1`) as `systemd` system services on machine 1 (Zorin), so jobs execute even with no network at all. Steps are marked **Generic** (applies to any deployment) or **Owner setup** (uses the owner's account `minicloud`, paths `/etc/minicloud/`, `/usr/local/lib/minicloud/`, and worker ID `zorin-1`).

- **Never run `sudo` steps as an AI agent.** Every `sudo` command below is owner-run. Run `sudo -v` alone before pasting a block with several `sudo` lines.
- **Secrets stay in `0600` or `0640` files**, never on a command line (`AGENTS.md` Hard rule 11).
- **Status:** Installed and verified on Zorin on 2026-12-23 ([two-place run record](../runs/2026-12-23-two-places.md)).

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

Copy your TLS files into `/etc/minicloud/tls/`: `ca.crt` and `server.crt` as `root:minicloud` `0640`, and `ca.key` and `server.key` as `minicloud:minicloud` `0400` (required by `pki.ReadKeyFile` in `internal/pki/pki.go`; `ProtectSystem=full` keeps `/etc` read-only for the service). Do **not** put `admin.tok` in `/etc/minicloud/` — the coordinator does not read it. Keep the originals in `~/.config/minicloud-tls/` until the service is running, `/readyz` answers, and `sudo cmp` confirms every copy in Section 3:

```bash
sudo install -m 0640 -o root -g minicloud "$HOME/.config/minicloud-tls/ca.crt" "$HOME/.config/minicloud-tls/server.crt" /etc/minicloud/tls/
sudo install -m 0400 -o minicloud -g minicloud "$HOME/.config/minicloud-tls/ca.key" "$HOME/.config/minicloud-tls/server.key" /etc/minicloud/tls/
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
MINICLOUD_LIMIT_EXEMPT_ADDRESSES=192.168.1.14,100.86.149.114
```

`MINICLOUD_LIMIT_EXEMPT_ADDRESSES` is the **Owner setup** value: Mint's LAN and Tailscale addresses, so Mint's worker and Prometheus are never limited or banned. Other deployments: see [Remote access](remote-access.md) Section 7.

---

## 3. Install and start the coordinator unit (Generic template, Owner setup on Zorin)

`deployments/systemd/minicloud-coordinator.service` starts after `docker.service` and `network-online.target`, and restarts every 10 s (up to 10 starts in 10 minutes) if PostgreSQL is still coming up.

On **Zorin (machine 1)** (verified on 2026-12-23):

```bash
cd ~/MiniCloud
sudo install -m 0644 deployments/systemd/minicloud-coordinator.service /etc/systemd/system/
sudo systemd-analyze verify /etc/systemd/system/minicloud-coordinator.service
sudo systemctl daemon-reload
sudo systemctl enable --now minicloud-coordinator.service
sudo systemctl status minicloud-coordinator.service --no-pager
curl --cacert "$HOME/.config/minicloud-tls/ca.crt" https://127.0.0.1:8443/readyz
```

Once `/readyz` answers `{"status":"ready"}`, compare every installed TLS file against its original in `~/.config/minicloud-tls/` and remove `ca.key`, `server.crt`, and `server.key` from your home directory **only** if all four comparisons pass (so `admin.tok`, `ca.crt`, and `mc.env` remain):

```bash
sudo cmp -s "$HOME/.config/minicloud-tls/ca.crt" /etc/minicloud/tls/ca.crt && \
sudo cmp -s "$HOME/.config/minicloud-tls/ca.key" /etc/minicloud/tls/ca.key && \
sudo cmp -s "$HOME/.config/minicloud-tls/server.crt" /etc/minicloud/tls/server.crt && \
sudo cmp -s "$HOME/.config/minicloud-tls/server.key" /etc/minicloud/tls/server.key && \
rm -f "$HOME/.config/minicloud-tls/ca.key" "$HOME/.config/minicloud-tls/server.crt" "$HOME/.config/minicloud-tls/server.key"
```

**Switching from manual start to systemd:** only one coordinator can bind port `8443`. Stop any terminal-started `./bin/coordinator` (Ctrl-C or `SIGTERM`) before starting `minicloud-coordinator.service`, and stop `minicloud-coordinator.service` before running `./bin/coordinator` by hand. Note that after removing `ca.key`, `server.crt`, and `server.key` from `~/.config/minicloud-tls/`, your old `coordinator.env` points at files that are gone: remove or archive `coordinator.env` so you do not use it by mistake, and if you ever need a manual run after stopping the service, run it as `minicloud` with `/etc/minicloud/coordinator.service.env` via `systemd-run --uid=minicloud --gid=minicloud --property=EnvironmentFile=/etc/minicloud/coordinator.service.env`.

**Running `admin bootstrap` (first installation only):** `admin bootstrap` is for a first installation when no admin token exists yet — on an existing setup, skip this step and keep your existing `~/.config/minicloud-tls/admin.tok`. Use `systemd-run` with `EnvironmentFile=/etc/minicloud/coordinator.service.env` so only root/`minicloud` reads the file, `MINICLOUD_DATABASE_URL` never appears on a command line, and no copy of `ca.key` stays in your home directory. Write `admin.tok` straight into a `0600` file (never print it to the terminal):

```bash
(umask 077; set -C; sudo systemd-run --pipe --wait --quiet --uid=minicloud --gid=minicloud \
  --property=EnvironmentFile=/etc/minicloud/coordinator.service.env \
  /usr/local/lib/minicloud/coordinator admin bootstrap --name owner \
  > "$HOME/.config/minicloud-tls/admin.tok")
```

**Reissuing the server certificate later:** because `ca.key` is owned by `minicloud` (`0400`) and `/etc/minicloud/tls/` is owned by `root` (`0750`), neither `root` nor `minicloud` can run `ca issue-server` directly into `/etc/minicloud/tls/`. Instead, issue into an empty `0700` work directory owned by `minicloud`, overriding the two output paths with `/usr/bin/env` (because `EnvironmentFile=` overrides `Environment=`), then install the new files and restart. Chaining with `&&` ensures a failed step never touches the working certificate:

```bash
sudo install -d -m 0700 -o minicloud -g minicloud /var/lib/minicloud-issue && \
sudo systemd-run --pipe --wait --quiet --uid=minicloud --gid=minicloud \
  --property=EnvironmentFile=/etc/minicloud/coordinator.service.env \
  /usr/bin/env \
    MINICLOUD_TLS_CERT_FILE=/var/lib/minicloud-issue/server.crt \
    MINICLOUD_TLS_KEY_FILE=/var/lib/minicloud-issue/server.key \
    /usr/local/lib/minicloud/coordinator ca issue-server \
    --host mc-coord --host 192.168.1.25 --host 100.80.20.31 --host 127.0.0.1 && \
sudo install -m 0640 -o root -g minicloud /var/lib/minicloud-issue/server.crt /etc/minicloud/tls/server.crt && \
sudo install -m 0400 -o minicloud -g minicloud /var/lib/minicloud-issue/server.key /etc/minicloud/tls/server.key && \
sudo rm -rf /var/lib/minicloud-issue && \
sudo systemctl restart minicloud-coordinator
```

If a failed reissue left files in `/var/lib/minicloud-issue`, remove that directory (`sudo rm -rf /var/lib/minicloud-issue`) and start again.

**Check `127.0.0.1` in the server certificate before Section 4:** both `zorin-1` and `mc` connect to `https://127.0.0.1:8443`. Check the installed certificate's SANs (needs `sudo` because `/etc/minicloud/tls` is `0750 root:minicloud`):

```bash
sudo openssl x509 -in /etc/minicloud/tls/server.crt -noout -ext subjectAltName
```

If `IP Address:127.0.0.1` is missing, run the reissue command above **before** starting Section 4.

---

## 4. Install and enroll the local worker (`zorin-1`) (Generic template, Owner setup on Zorin)

`deployments/systemd/minicloud-worker-local.service` runs a local in-process worker (`zorin-1`) as `minicloud` talking to `https://127.0.0.1:8443`, with state in `/var/lib/minicloud-worker` (`StateDirectory=minicloud-worker`, mode `0700`). It includes `RestartPreventExitStatus=78` (exit `78` = distrusted; behaviour added in slice `V3-5j`).

On **Zorin (machine 1)** (verified on 2026-12-23; follows [Remote Worker](remote-worker.md) Steps 9 to 14):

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
3. Create a single-use enrollment token (`mc` uses `mc.env` with `MINICLOUD_COORDINATOR_URL=https://127.0.0.1:8443`, `MINICLOUD_CA_FILE`, and `MINICLOUD_TOKEN_FILE`; if `mc.env` still points at a LAN IP such as `192.168.1.25`, update `MINICLOUD_COORDINATOR_URL=https://127.0.0.1:8443` first so `mc` works in both places with no network; do **not** pass `--node`, which is only for re-keying an existing node ID), and place it in a `0600` file readable by `minicloud`:
   ```bash
   cd ~/MiniCloud
   . "$HOME/.config/minicloud-tls/mc.env"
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
cd ~/MiniCloud
. "$HOME/.config/minicloud-tls/mc.env"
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

*(Run on 2026-12-24 on `0165f8a`: backup `minicloud-20261224T051045Z-schema17.dump`, stop, migrate with 0 applied, install, start, `/readyz` ready; [run record](../runs/2026-12-24-v3-gate-run.md).)*

1. Take a pre-migration backup (see [Database Backup & Mover](backup.md#part-5-before-every-migration-or-release-upgrade-owner)):
   ```bash
   MINICLOUD_BACKUP_DIR=~/minicloud-backups/pre-migrate ~/MiniCloud/scripts/backup-db.sh dump
   ```
2. Build the new binaries:
   ```bash
   cd ~/MiniCloud
   make build
   ```
3. Stop the services before running `migrate` (`migrate` locks `jobs` and `attempts` while it runs; queued jobs wait in PostgreSQL during the stop and nothing is lost):
   ```bash
   sudo systemctl stop minicloud-worker-local minicloud-coordinator
   ```
4. Run forward-only migrations (`./bin/migrate` needs `MINICLOUD_DATABASE_URL` in its environment; read it from `/etc/minicloud/coordinator.service.env` via `systemd-run` so it never appears on a command line):
   ```bash
   sudo systemd-run --pipe --wait --quiet \
     --property=EnvironmentFile=/etc/minicloud/coordinator.service.env \
     "$PWD/bin/migrate"
   ```
5. Install the new binaries and start the services again:
   ```bash
   sudo install -m 0755 -o root -g root bin/coordinator bin/worker /usr/local/lib/minicloud/
   sudo systemctl start minicloud-coordinator minicloud-worker-local
   ```

**Emergency revocation before upgrading:** `scripts/revoke-all-credentials.sql` checks for the schema version of the checkout that holds it. If this repository has already pulled a newer migration (for example schema `18`) while the live database is still on the older installed version (for example `v1.5.0`, schema `17`), the file on disk answers `REFUSED` and changes nothing. Run the file from the **installed** version instead:

```bash
git show v1.5.0:scripts/revoke-all-credentials.sql | docker exec -i minicloud-postgres sh -c 'psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d minicloud'
```

---

## 7. Known limit: single coordinator (no failover)

MiniCloud runs **one coordinator** against the database. If the coordinator is stopped or machine 1 is off, no new jobs are accepted or scheduled until it starts again. Running **two coordinators against the same PostgreSQL database is not supported** (SEC-028): they run conflicting background sweeper/reaper loops, and the lease sweeper's startup grace and database outage grace state are kept in process-local memory.

**What you can do:**
- Use `systemd` restart (`Restart=on-failure`, already configured in `minicloud-coordinator.service`) so the coordinator recovers automatically after a crash or reboot.
- For hardware failure on machine 1, keep off-machine backups ([Database Backup & Mover](backup.md)) and rebuild on a replacement machine ([Restore](restore.md)).
