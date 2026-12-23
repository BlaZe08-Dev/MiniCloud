# Runbook: Two-Place Network (Home Wi-Fi and Tailscale)

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Sections 14, 17, and 19.2 (amends ADR-0027 Sections 3.2 and 3.3: AM-9, AM-10). Slice `V3-5d`.

Zorin (machine 1) moves between Kolkata and Durgapur while Mint (machine 2) stays in Kolkata. When both are in Kolkata they use the home Wi-Fi; when Zorin is away they use Tailscale, **without editing any file**. No MiniCloud Go code contains Tailscale-specific or owner-specific logic.

Each step below is marked **Generic** or **Owner setup**.
**Status:** Kolkata checks run on 2026-12-23 ([two-place run record](../runs/2026-12-23-two-places.md)). `[Not run: Durgapur checks and a job over the Tailscale route.]`

---

## 1. Coordinator bind address: `0.0.0.0:8443` (**Generic**)

In `MINICLOUD_AUTH_MODE=on`, set `MINICLOUD_HTTP_ADDR=0.0.0.0:8443` in `/etc/minicloud/coordinator.service.env` (see [Coordinator & Local Worker](coordinator.md#2-environment-file-generic-format-owner-setup-values)).

- Binding `0.0.0.0:8443` succeeds before Wi-Fi or Tailscale is up, and works identically in Kolkata and Durgapur.
- Go listens dual-stack on `[::]`, so the firewall (Step 4) must cover both IPv4 and IPv6.

---

## 2. Reissue the server certificate with all names (**Generic** feature, **Owner setup** values)

On **Zorin (machine 1)**, reissue the server certificate into an empty `0700` work directory owned by `minicloud` using `/etc/minicloud/coordinator.service.env` (see [Coordinator & Local Worker](coordinator.md#3-install-and-start-the-coordinator-unit-generic-template-owner-setup-on-zorin)) to include `mc-coord`, the home LAN IP, the Tailscale IP, and `127.0.0.1`. Overriding `MINICLOUD_TLS_CERT_FILE` and `MINICLOUD_TLS_KEY_FILE` with `/usr/bin/env` (paths only, no secret) and chaining with `&&` ensures a failed step never touches the working certificate (verified in Kolkata on 2026-12-23):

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

Workers trust `ca.crt`, so Mint needs no certificate change.

---

## 3. Mint `/etc/hosts` order: Wi-Fi first, Tailscale second (**Owner setup**)

Mint's worker (`deployments/systemd/minicloud-worker.service`), Prometheus, and the audit puller all connect to `https://mc-coord:8443`. Go's `CGO_ENABLED=0` resolver reads `/etc/hosts` and preserves the file order for IPv4 addresses.

On **Mint (machine 2)**, ensure `/etc/hosts` has both lines in this exact order (Kolkata `/readyz` over both addresses verified on 2026-12-23; Durgapur fallback `[Not run: Durgapur trip]`):

```text
192.168.1.25    mc-coord
100.80.20.31    mc-coord
```

- At home, `192.168.1.25` answers immediately over Wi-Fi (even if Tailscale is down).
- Away, `192.168.1.25` is unreachable on the foreign LAN, so new connections fail over to `100.80.20.31` over Tailscale within a few seconds.
- **No router reservation (ADR-0028 Section 14.6 F2 and F3):** Zorin's home router has **no** DHCP reservation for `192.168.1.25` (no router login). Usually DHCP renews the same lease, so `192.168.1.25` works, but if another home device gets `192.168.1.25` two failure cases can happen:
  - **F2 (the other device has nothing on port `8443`, or Zorin got a different Wi-Fi IP):** Mint gets `connection refused` (or a timeout) on `192.168.1.25:8443` and falls back to `100.80.20.31` over Tailscale. **How to notice:** `journalctl -u minicloud-worker` on Mint shows a failed dial to `192.168.1.25:8443` before succeeding on Tailscale, and `ip -br addr show wlo1` on Zorin shows a different IP than `192.168.1.25`.
  - **F3 (the other device serves something on port `8443`):** Mint connects to `192.168.1.25:8443`, the TLS handshake fails (wrong certificate), and Go's HTTP client does **not** try the second `/etc/hosts` address after a TLS failure—so `mint-1` stays offline until fixed. **How to notice:** `./bin/mc workers` shows `mint-1` is `UNHEALTHY` even though both machines are on home Wi-Fi and Tailscale is up, and `journalctl -u minicloud-worker` on Mint shows TLS/x509 verification errors for `mc-coord`. Fix: comment out or update the `192.168.1.25` line in Mint's `/etc/hosts`.

---

## 4. Zorin per-interface `ufw` firewall (**Owner setup**, `sudo` on Zorin)

Replace the source-only rule for port `8443` with per-interface rules so `8443` is only open to Mint on `wlo1` (home Wi-Fi) and `tailscale0`. On **Zorin (machine 1)** (verified on 2026-12-23):

```bash
sudo ufw allow in on wlo1 from 192.168.1.14 to any port 8443 proto tcp
sudo ufw allow in on tailscale0 from 100.86.149.114 to any port 8443 proto tcp
sudo ufw delete allow from 192.168.1.14 to any port 8443 proto tcp
sudo ufw status verbose
```

Check Tailscale's own `iptables` chain (`ts-input`) read-only on **Zorin (machine 1)** (checked on 2026-12-23: `-A ts-input -i tailscale0 -j ACCEPT`, tailnet has two devices, Zorin and Mint):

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
