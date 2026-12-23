# Runbook: Metrics and Prometheus (Machine 2 Scraping Machine 1)

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Sections 5 and 16; [Protocol](../protocol.md#37-get-metrics--prometheus-metrics-v3-5c-adr-0028-section-5). Slice `V3-5d`.

The coordinator exposes `GET /metrics` on its existing HTTPS listener (`8443`), gated in `on` mode by a bearer token with scope `metrics:read`. Prometheus runs on machine 2 (Mint) and scrapes `https://mc-coord:8443/metrics`, following the same Wi-Fi-first / Tailscale-fallback path as the Mint worker ([Two-Place Network](two-place-network.md)).

- **Generic:** the `GET /metrics` endpoint and `metrics:read` scope (implemented in `V3-5c`).
- **Owner setup:** installing Prometheus on Mint, storing the `metrics:read` token, and binding the Prometheus UI to Mint's Tailscale address (`100.86.149.114:9090`).
- **Status:** Kolkata setup and `up == 1` verified on 2026-12-23 ([two-place run record](../runs/2026-12-23-two-places.md)). `[Not run: Durgapur scrape over Tailscale.]`

---

## 1. Create the `metrics:read` client and token (Generic, on Zorin)

On **Zorin (machine 1)**, create a dedicated client holding only `metrics:read` (not `admin`) and issue a token straight into a `0600` file (`mc` prints the token on stdout and the rest on stderr, so no token appears on a screen):

```bash
cd ~/MiniCloud
./bin/mc admin client create prometheus --scopes metrics:read
(umask 077; ./bin/mc admin token create --client prometheus --expires 2160h > "$HOME/.config/minicloud-tls/metrics.tok")
```

Copy `metrics.tok` over SSH to Mint, install it into `/etc/prometheus/minicloud/metrics.tok` in Step 2, and delete the temporary copies on both machines (`rm -f`). Never print the token to a terminal, or put it in `prometheus.yml` or on a command line.

---

## 2. Install Prometheus and store credentials (Owner setup, `sudo` on Mint)

On **Mint (machine 2)** (use `--no-install-recommends` so `prometheus-node-exporter` is not installed and listening on every interface):

```bash
sudo apt-get update && sudo apt-get install -y --no-install-recommends prometheus
sudo install -d -m 0750 -o root -g prometheus /etc/prometheus/minicloud
sudo install -m 0600 -o prometheus -g prometheus /home/blazeee/minicloud/metrics.tok /etc/prometheus/minicloud/metrics.tok
rm -f /home/blazeee/minicloud/metrics.tok
```

Copy `ca.crt` from Zorin to `/etc/prometheus/minicloud/ca.crt` (`root:prometheus` `0640`):

```bash
sudo install -m 0640 -o root -g prometheus /home/blazeee/minicloud/ca.crt /etc/prometheus/minicloud/ca.crt
```

---

## 3. Configure Prometheus scrape and Tailscale-only UI (Owner setup, on Mint)

Replace the whole `/etc/prometheus/prometheus.yml` on **Mint (machine 2)** (the package's default file already contains a `scrape_configs` section):

```yaml
scrape_configs:
  - job_name: minicloud-coordinator
    scheme: https
    scrape_interval: 30s
    scrape_timeout: 15s
    static_configs:
      - targets: ['mc-coord:8443']
    tls_config:
      ca_file: /etc/prometheus/minicloud/ca.crt
      server_name: mc-coord
    authorization:
      credentials_file: /etc/prometheus/minicloud/metrics.tok
```

Bind Prometheus's web UI to Mint's Tailscale address only (so it is reachable from Zorin over Tailscale in both places, and not exposed on the home Wi-Fi). Edit `/etc/default/prometheus` on **Mint (machine 2)** to set:

```text
ARGS="--web.listen-address=100.86.149.114:9090"
```

Add a systemd drop-in so Prometheus waits for `tailscaled.service` and `network-online.target` (it cannot bind to `100.86.149.114:9090` before Tailscale is up) and retries if needed:

```bash
sudo install -d -m 0755 /etc/systemd/system/prometheus.service.d
sudo tee /etc/systemd/system/prometheus.service.d/tailscale.conf >/dev/null <<'EOF'
[Unit]
After=tailscaled.service network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Restart=on-failure
RestartSec=10
EOF
```

Validate the config (if `promtool` is installed), reload systemd, and restart Prometheus:

```bash
promtool check config /etc/prometheus/prometheus.yml
sudo systemctl daemon-reload
sudo systemctl enable --now prometheus
sudo systemctl restart prometheus
sudo systemctl status prometheus --no-pager
```

---

## 4. Verify and expected behaviour

- **From Zorin (machine 1)** (verified in Kolkata on 2026-12-23: `up` = 1, targets `UP`, scrape 55 ms): open `http://100.86.149.114:9090` in a browser and check **Status -> Targets**: `minicloud-coordinator` should show `UP` (`up == 1`).
- **Zorin off or asleep is normal:** `up == 0` and graphs have gaps. There is **no Alertmanager and no alert rules in V3-5**. If alert rules are added later, gate every rule on `up == 1` so a sleeping laptop never fires false alerts.
- **Token rotation:** when the 90-day (`2160h`) token nears expiry, create a new one on Zorin (`mc admin token create --client prometheus --expires 2160h`), overwrite `/etc/prometheus/minicloud/metrics.tok` (`0600`), and `sudo systemctl reload prometheus` (or `restart`).
