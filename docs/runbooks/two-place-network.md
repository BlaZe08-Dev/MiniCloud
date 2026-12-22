# Runbook: Two-Place Network (Home Wi-Fi and Tailscale)

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Sections 14, 17, and 19.2 (amends ADR-0027 Sections 3.2 and 3.3: AM-9, AM-10). Slice `V3-5d`.

Zorin (machine 1) moves between Kolkata and Durgapur while Mint (machine 2) stays in Kolkata. When both are in Kolkata they use the home Wi-Fi; when Zorin is away they use Tailscale, **without editing any file**. No MiniCloud Go code contains Tailscale-specific or owner-specific logic.

Each step below is marked **Generic** or **Owner setup**.
**Status:** `[Not run: V3-5g runs the Kolkata checks and records them; Durgapur checks run on the next trip.]`

---

## 1. Coordinator bind address: `0.0.0.0:8443` (**Generic**)

In `MINICLOUD_AUTH_MODE=on`, set `MINICLOUD_HTTP_ADDR=0.0.0.0:8443` in `/etc/minicloud/coordinator.service.env` (see [Coordinator & Local Worker](coordinator.md#2-environment-file-generic-format-owner-setup-values)).

- Binding `0.0.0.0:8443` succeeds before Wi-Fi or Tailscale is up, and works identically in Kolkata and Durgapur.
- Go listens dual-stack on `[::]`, so the firewall (Step 4) must cover both IPv4 and IPv6.

---

## 2. Reissue the server certificate with all names (**Generic** feature, **Owner setup** values)

Stop the coordinator on **Zorin (machine 1)** and reissue the server certificate once to include `mc-coord`, the home LAN IP, the Tailscale IP, and `127.0.0.1` `[Not run: V3-5g]`:

```bash
cd ~/MiniCloud
sudo systemctl stop minicloud-coordinator 2>/dev/null || true
./bin/coordinator ca issue-server --host mc-coord --host 192.168.1.25 --host 100.80.20.31 --host 127.0.0.1 --force
```

If using `/etc/minicloud/tls/` with the `minicloud` service account, copy the updated `server.crt` and `server.key` there (`root:minicloud` `0640`) and start `minicloud-coordinator`. Workers trust `ca.crt`, so Mint needs no certificate change.

---

## 3. Mint `/etc/hosts` order: Wi-Fi first, Tailscale second (**Owner setup**)

Mint's worker (`deployments/systemd/minicloud-worker.service`), Prometheus, and the audit puller all connect to `https://mc-coord:8443`. Go's `CGO_ENABLED=0` resolver reads `/etc/hosts` and preserves the file order for IPv4 addresses.

On **Mint (machine 2)**, ensure `/etc/hosts` has both lines in this exact order `[Not run: V3-5g]`:

```text
192.168.1.25    mc-coord
100.80.20.31    mc-coord
```

- At home, `192.168.1.25` answers immediately over Wi-Fi (even if Tailscale is down).
- Away, `192.168.1.25` is unreachable on the foreign LAN (Zorin's home router reserves `192.168.1.25` for Zorin), so new connections fail over to `100.80.20.31` over Tailscale within a few seconds.

---

## 4. Zorin per-interface `ufw` firewall (**Owner setup**, `sudo` on Zorin)

Replace the source-only rule for port `8443` with per-interface rules so `8443` is only open to Mint on `wlo1` (home Wi-Fi) and `tailscale0`. On **Zorin (machine 1)** `[Not run: V3-5g]`:

```bash
sudo ufw allow in on wlo1 from 192.168.1.14 to any port 8443 proto tcp
sudo ufw allow in on tailscale0 from 100.86.149.114 to any port 8443 proto tcp
sudo ufw delete allow from 192.168.1.14 to any port 8443 proto tcp
sudo ufw status verbose
```

Check Tailscale's own `iptables` chain (`ts-input`) read-only on **Zorin (machine 1)** `[Not run: V3-5g]`:

```bash
sudo iptables -S ts-input
```

If `ts-input` accepts all `tailscale0` traffic before `ufw` sees it, restrict `8443` to Mint in your Tailscale ACLs (**Owner setup**). mTLS and bearer tokens remain the primary guard in all cases.

---

## 5. `mc` on Zorin (**Generic**)

Set `MINICLOUD_COORDINATOR_URL=https://127.0.0.1:8443` in `mc.env` on **Zorin (machine 1)**. `127.0.0.1` is in the server certificate and works in both places with no network.

---

## 6. What works where

Every cell below is design until verified in `V3-5g` (Kolkata) and the next trip (Durgapur):

| Place and network | Coordinator + `zorin-1` + `mc` on Zorin | Mint worker (`mint-1`) | Backup dump (local) | Copy to Mint | Prometheus scrapes Zorin | Graphs from Zorin |
|---|---|---|---|---|---|---|
| Kolkata, Wi-Fi, Tailscale up | yes | yes (Wi-Fi) | yes | yes (`/mnt/mint-lan`) | yes (Wi-Fi) | yes (Tailscale) |
| Kolkata, Wi-Fi, Tailscale down | yes | yes (Wi-Fi) | yes | yes (`/mnt/mint-lan`) | yes (Wi-Fi) | no (UI on Tailscale IP only) |
| Durgapur, internet, Tailscale up | yes | yes (Tailscale, brief fallback delay) | yes | yes (`/mnt/mint-ts`) | yes (Tailscale) | yes |
| Durgapur, internet, Tailscale down | yes | no (leases expire -> `zorin-1`) | yes | no (kept locally, retried hourly) | no (`up == 0`) | no |
| Anywhere, no network | yes | no | yes | no | no | no |
| Zorin off or asleep | no | idle, retrying | catches up on wake (`Persistent=true`) | after dump | `up == 0` | no |
