# Runbook: Planned Owner Session Checklist (Both Laptops)

**Nothing in this checklist is executed yet.** Use this short checklist when you sit down for a planned maintenance session with both Zorin (machine 1) and Mint (machine 2) available, awake, and plugged in. Do not combine destructive steps without completing the backup and verification step before them.

---

## 1. Real restore Parts B to D ([restore.md](restore.md))

Covers replacing the live database (Part B), break-glass admin token recovery (Part C), and timing a full new-machine rebuild from Mint's `archive/` (Part D).

- **What is at risk:** downtime of the coordinator and workers while `minicloud` is replaced; data loss of any job submitted after the chosen dump; overwriting the live `minicloud` database or breaking `admin.tok` / TLS files if a step is mistyped.
- **What to back up first:** take a fresh local dump (`MINICLOUD_BACKUP_DIR=~/minicloud-backups/pre-migrate ~/MiniCloud/scripts/backup-db.sh dump`), verify `sha256sum -c`, copy `/etc/minicloud/tls/` and `/etc/minicloud/coordinator.service.env` to a `0700` offline folder, and keep `~/.config/minicloud-tls/admin.tok` untouched until Part C specifically exercises it.
- **How to go back:** keep the pre-session dump and the renamed old database (or container volume snapshot) until `/readyz`, `mc workers`, and one test job succeed; if Part B fails, restore the pre-session dump or rename the old database back and restart `minicloud-coordinator` and `minicloud-worker-local`.

Checklist:
- [ ] Run Part A drill on the chosen dump first (`scripts/restore-drill.sh --serve`).
- [ ] Part B: live database replacement; record elapsed time vs 1 h RTO.
- [ ] Part C: lost admin token recovery; verify old token behaviour and new token login.
- [ ] Part D: new-machine rebuild timing from Mint `archive/` (without touching Zorin's live setup, or on a clean VM/laptop).

---

## 2. `worker distrust` on live Mint with a new CA ([worker-distrust.md](worker-distrust.md))

Runs the real kill switch against the live `minicloud-worker` systemd service on Mint, then rotates to a new CA and re-enrolls all workers (`zorin-1` and `mint-1`) and clients.

- **What is at risk:** every worker certificate signed by the old CA stops working permanently (there is no `undistrust`); clients (`mc`, Prometheus, audit puller) need the new `ca.crt`; if SSH over Tailscale fails or you lock yourself out of Mint, the worker stays stopped (`exit 78`) until fixed locally.
- **What to back up first:** fresh database dump, copy of `/etc/minicloud/tls/` (`ca.crt`, `ca.key`, `server.crt`, `server.key`) on Zorin, copy of Zorin's `/var/lib/minicloud-worker` (`zorin-1` identity; a new CA ends it), and on Mint **both** `/home/blazeee/.minicloud` (Mint's identity directory: `minicloud-worker.service` sets no `MINICLOUD_NODE_STATE_DIR`, so it defaults to `~/.minicloud`, `internal/platform/nodeid.go:43`, not `/home/blazeee/minicloud/` which is the program folder) and `/home/blazeee/minicloud/ca.crt`. These copies contain private keys (`node.key`, `ca.key`, `server.key`): store each copy in a `0700` folder with `0600` files, exclude secrets from logs, and delete the copies after the session. Confirm you have **physical** (or local LAN) access to both laptops in addition to Tailscale SSH.
- **How to go back:** because `distrusted-cas` refuses the old CA forever, rolling back `worker distrust` is **only for a planned drill with no real compromise**. First stop the service (`sudo systemctl stop minicloud-worker` on Mint; `sudo systemctl stop minicloud-worker-local` on Zorin). **Do not leave root-owned copies behind — a root-owned key file stops the service.** Restore with explicit owner and mode (`install -o ... -g ... -m ...`), matching the runbooks and code (`internal/worker/enroll.go:317,323`, `internal/platform/nodeid.go:141`, and [coordinator.md](coordinator.md) Sections 1 and 3):
  - **Mint (`/home/blazeee/.minicloud`, owned by `blazeee:blazeee`, dir `0700`):** restore `node.key` (`blazeee:blazeee`, `0600`) and `node.crt` (`blazeee:blazeee`, `0644`), and remove `DISTRUSTED` and `distrusted-cas`. If `/home/blazeee/minicloud/ca.crt` was replaced, restore it as `blazeee:blazeee` (`0644`).
  - **Zorin worker (`/var/lib/minicloud-worker`, owned by `minicloud:minicloud`, dir `0700`):** if `zorin-1` was distrusted or the CA was rotated, restore `node.key` (`minicloud:minicloud`, `0600`) and `node.crt` (`minicloud:minicloud`, `0644`), and remove `DISTRUSTED` and `distrusted-cas`.
  - **Zorin coordinator (`/etc/minicloud/tls`, owned by `root:minicloud`, dir `0750`):** if the CA was rotated, **stop `minicloud-coordinator` first** (`sudo systemctl stop minicloud-coordinator`), replace `/etc/minicloud/tls/ca.key` and `server.key` (`minicloud:minicloud`, `0400`) and `ca.crt` and `server.crt` (`root:minicloud`, `0640`), then **start `minicloud-coordinator` again** (`sudo systemctl start minicloud-coordinator`) and verify `/readyz`.
  - Then run `sudo systemctl reset-failed` and `sudo systemctl start` for the stopped worker service(s).

Checklist:
- [ ] Drain `mint-1` or confirm no irreplaceable job is running.
- [ ] Before running `worker distrust`, check that the backup copy of Mint's `/home/blazeee/.minicloud` holds `node.key` and `node.crt` (and that Zorin's `/var/lib/minicloud-worker` backup holds `node.key` and `node.crt`).
- [ ] Run `worker distrust` against the live Mint unit (and test SSH over Tailscale if set up).
- [ ] Confirm `systemctl status` shows `failed`, `status=78`, not restarting.
- [ ] Issue new CA and server cert on Zorin, distribute new `ca.crt`, re-enroll `zorin-1` and `mint-1`, update `mc.env`, Prometheus, and audit puller.
- [ ] Verify both workers `HEALTHY` and one job per worker `SUCCEEDED`.

---

## 3. Containers on Mint ([mcworker-rootless-docker.md](mcworker-rootless-docker.md))

Sets up dedicated rootless Docker under `mcworker` on Mint, pre-pulls the pinned allowlisted image digests, and runs container jobs on machine 2.

- **What is at risk:** misconfigured `subuid`/`subgid`, user lingering, or cgroup v2 delegation on Mint; Mint's RAM/CPU pressure while running container jobs; accidentally pointing at a rootful Docker daemon instead of `mcworker`'s rootless socket.
- **What to back up first:** snapshot/record Mint's `/etc/subuid`, `/etc/subgid`, and `/etc/systemd/system/minicloud-worker.service` (Mint's unit has no separate worker env file; settings are `Environment=` lines inside the unit); drain `mint-1` before changing its config.
- **How to go back:** remove or disable `MINICLOUD_WORKER_CONTAINER_ENABLED`, restore Mint's previous `/etc/systemd/system/minicloud-worker.service`, and run `sudo systemctl daemon-reload && sudo systemctl restart minicloud-worker`; if removing `mcworker` completely, follow Step 11 of `mcworker-rootless-docker.md`.

Checklist:
- [ ] Follow `mcworker-rootless-docker.md` Steps 1–7 on Mint.
- [ ] Verify `SecurityOptions` contains `rootless` and `seccomp`, and `cgroup.controllers` includes `cpu`, `memory`, `pids`.
- [ ] Pull the exact digest-pinned allowlist image(s) into Mint's `mcworker` daemon.
- [ ] Run one `container` job pinned/routed to Mint and verify cleanup leaves no container behind.

---

## 4. Load across two machines

Runs a sustained multi-job burst with both `zorin-1` and `mint-1` active (not just 4 small `sleep` jobs) and observes coordinator CPU, DB pool/queries, per-address limit logs, and Mint health.

- **What is at risk:** temporary CPU/RAM/Wi-Fi saturation on both laptops; hitting per-client rate limits or open-job caps; if `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` is wrong, Mint could be temporarily throttled or banned (5 min).
- **What to back up first:** confirm `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` contains Mint's LAN and Tailscale IPs; confirm no important jobs share the queue; record baseline `mc workers` and `/metrics`.
- **How to go back:** stop submitting, wait for queued jobs to finish (or cancel test jobs), verify both workers stay `HEALTHY` and no `per-address limits` ban remains.

Checklist:
- [ ] Close heavy desktop apps on both laptops and note idle load averages.
- [ ] Submit a bounded burst (e.g. 500–2,000 short jobs) with both workers active.
- [ ] Record submit time, drain time, distribution between `zorin-1` and `mint-1`, 429/503 counts, DB pool wait, and any `per-address limits` log lines.
- [ ] Confirm 0 lost jobs and 0 duplicate successful attempts.

---

## 5. Durgapur and a job over Tailscale ([two-place-network.md](two-place-network.md))

Finishes the unrun half of `V3-5g` (`docs/runs/2026-12-23-two-places.md`): verifies Mint falls back from `192.168.1.25` to Tailscale (`100.80.20.31`) when away from home Wi-Fi, runs a real job over Tailscale, and verifies `/mnt/mint-ts` backup copy works.

- **What is at risk:** temporary loss of connectivity to Mint if Tailscale or `/etc/hosts` order is wrong; stale offsite backup copies if `/mnt/mint-ts` fails to mount.
- **What to back up first:** confirm a recent local dump exists on Zorin before travelling; keep a local copy of Mint's `/etc/hosts` and `/etc/fstab` (Zorin) for quick reference; confirm `ufw` allows `8443` on `tailscale0` from `100.86.149.114`.
- **How to go back:** at home on the Kolkata LAN, Mint automatically prefers `192.168.1.25` again and `/mnt/mint-lan` takes priority over `/mnt/mint-ts`; revert any experimental `/etc/hosts` or `ufw` edits from the saved notes.

Checklist:
- [ ] Confirm `192.168.1.25` is unreachable from Mint and `100.80.20.31` answers `/readyz`.
- [ ] Confirm `mint-1` reconnects and stays `HEALTHY` without editing config files.
- [ ] Run at least two jobs over Tailscale (confirm `mint-1` executes one and reports result).
- [ ] Run `minicloud-backup-copy.service` and confirm `/mnt/mint-ts` is used and Mint archives the dump.
- [ ] Confirm Prometheus on Mint scrapes Zorin (`up == 1`) over Tailscale.
