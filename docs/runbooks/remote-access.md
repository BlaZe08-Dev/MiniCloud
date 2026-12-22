# Runbook: Remote Developer Access and Offboarding

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Sections 18.1–18.3 (RA-1, RA-2, RA-4, RA-5) and [ADR 0025](../adr/0025-authentication-and-transport-security.md). Slice `V3-5h1`.

This runbook covers giving a developer remote access to a MiniCloud coordinator (`MINICLOUD_AUTH_MODE=on`), adding new listen addresses or certificate names, checking token expiry, and revoking access when someone leaves or loses a laptop. Steps are marked **Generic** (applies to any deployment) or **Owner setup** (the owner's two-machine setup from [Two-Place Network](two-place-network.md)).

- **A public address is not ready until slice `V3-5k` ships.** Today MiniCloud has only a global connection cap (`MINICLOUD_MAX_CONNS`, default `256`) and no per-address connection limit or authentication-failure ban (`RA-3`). Until `V3-5k` lands, one host on the open internet can hold every connection slot and lock out all developers. Use a private VPN or LAN route until `V3-5k` is merged.
- **Keep secrets in `0600` files**, never on a command line or in shell history.
- **Load the settings file before running `mc`:** every `mc` command below assumes you first sourced your admin `mc.env` (for example `. "$HOME/.config/minicloud-tls/mc.env"`, with `set -a; . ...; set +a` if the file omits `export`).

---

## 1. Routes the coordinator can listen on (**Generic**)

With `MINICLOUD_AUTH_MODE=on`, `MINICLOUD_HTTP_ADDR` accepts a comma-separated list of `host:port` addresses (`RA-1`). Spaces around entries are trimmed; empty entries and duplicates are refused; every listed address must bind at startup or the coordinator exits `1` naming the failing address. `MINICLOUD_MAX_CONNS` is one total cap shared across all listeners. (In `MINICLOUD_AUTH_MODE=off`, every listed address must be a literal loopback IP.)

| Route | Coordinator listens on (`MINICLOUD_HTTP_ADDR`) | Server certificate SANs (`--host`) | Firewall | Developer's `mc.env` (`MINICLOUD_COORDINATOR_URL`) |
|---|---|---|---|---|
| **VPN** (any VPN) | `<lan-ip>:8443,<vpn-ip>:8443` | office DNS/IP and VPN DNS/IP | allow `8443/tcp` from the VPN range on the VPN interface | `https://<vpn-name>:8443` |
| **Public address** *(not ready until `V3-5k`)* | `<public-or-forwarded-ip>:8443` | public DNS name | allow `8443/tcp` (per-address limits from `V3-5k` apply) | `https://<public-name>:8443` |
| **Owner's laptop example** ([Two-Place Network](two-place-network.md)) | `0.0.0.0:8443` | `mc-coord`, `192.168.1.25`, `100.80.20.31`, `127.0.0.1` | per-interface `ufw` rules (`wlo1`, `tailscale0`) | `https://127.0.0.1:8443` on Zorin; `https://mc-coord:8443` on Mint |

The private MiniCloud CA (`ca.crt`) remains the trust root in every route; publicly trusted ACME certificates are out of scope.

---

## 2. Adding a listen address or certificate name (**Generic**)

If you add a new route (for example a VPN address or DNS name):

1. Update `MINICLOUD_HTTP_ADDR` in `/etc/minicloud/coordinator.service.env` (for example `MINICLOUD_HTTP_ADDR=10.0.0.5:8443,10.8.0.1:8443`).
2. Reissue the server certificate with **every** name and IP clients and workers use (each `--host` replaces the full SAN list):
   - See [Coordinator & Local Worker](coordinator.md#3-install-and-start-the-coordinator-unit-generic-template-owner-setup-on-zorin) for the `systemd-run` reissue command.
   - If a previous reissue failed and left `/var/lib/minicloud-issue` behind, remove it (`sudo rm -rf /var/lib/minicloud-issue`) and start again.
3. Restart the coordinator (`sudo systemctl restart minicloud-coordinator`). Clients and workers trust `ca.crt`, so they need no certificate change when only the server certificate is reissued.

---

## 3. Onboarding a developer (`mc` client) (**Generic**)

On the **coordinator host** (with admin `mc.env` loaded):

1. Load your admin environment and create one client per person (default scopes `jobs:submit,jobs:read,jobs:cancel`; add `cluster:read` if they may list workers/nodes, or `container:submit` only if explicitly granted):
   ```bash
   set -a; . "$HOME/.config/minicloud-tls/mc.env"; set +a
   ./bin/mc admin client create alice --scopes jobs:submit,jobs:read,jobs:cancel
   ```
   A developer sees and cancels only their own jobs (`404` for other clients' jobs unless granted `jobs:read_all` / `jobs:cancel_all`).

2. Create a bearer token for that client (default `--expires 2160h` = 90 days; maximum `8760h` = 1 year) and write it directly to a `0600` file (the raw token is printed once):
   ```bash
   (umask 077; ./bin/mc admin token create --client alice --expires 2160h > alice.tok)
   ```

3. Deliver `ca.crt` and `alice.tok` to the developer over a confidential channel (for example `scp` or an encrypted share). Never paste the token into chat, email, or a command line.

On the **developer's machine**:

1. Place `ca.crt` (`0644`) and `alice.tok` (`0600`) in `~/.config/minicloud-tls/` and create `~/.config/minicloud-tls/mc.env` (`0600`):
   ```ini
   MINICLOUD_COORDINATOR_URL=https://<route-name-or-ip>:8443
   MINICLOUD_CA_FILE=$HOME/.config/minicloud-tls/ca.crt
   MINICLOUD_TOKEN_FILE=$HOME/.config/minicloud-tls/alice.tok
   ```
2. Load `mc.env` and verify:
   ```bash
   set -a; . "$HOME/.config/minicloud-tls/mc.env"; set +a
   mc submit --task echo --payload '{"message":"hello"}'
   ```

---

## 4. Onboarding a developer's worker (**Generic**)

> **Known limit (`RA-4`):** MiniCloud has no node labels or job-placement constraints yet. **Approve a developer's worker only if that person may see every job's payload and output**—any job assigned to that worker sends its payload to that machine.

If the developer is authorized to run a worker:

1. On the coordinator host, create a single-use enrollment token (valid at most `24h`):
   ```bash
   set -a; . "$HOME/.config/minicloud-tls/mc.env"; set +a
   (umask 077; ./bin/mc admin enroll-token create --expires 1h > alice-enroll.tok)
   ```
2. Deliver `ca.crt` and `alice-enroll.tok` (`0600`). On the developer's machine, follow [Remote Worker](remote-worker.md) to run `worker enroll --token-file ... --display-name <name>`.
3. On the coordinator host, compare the SHA-256 fingerprint the developer reports with `mc admin node list` and approve:
   ```bash
   ./bin/mc admin node list
   ./bin/mc admin node approve <node-id> --fingerprint sha256:<fp>
   ```
   `node approve` shows the fingerprint and asks `Approve? [y/N]`; answer `y` only if it matches what the developer reported (`--yes` skips the question).

---

## 5. Monthly token expiry check (`RA-5`) (**Generic**)

MiniCloud does not push expiry notices to users; an expired token receives HTTP `401`. Check `expires_at` monthly on the coordinator host:

```bash
set -a; . "$HOME/.config/minicloud-tls/mc.env"; set +a
./bin/mc admin token list
```

Issue a replacement token with `mc admin token create --client <name>` before expiry and revoke the old one with `mc admin token revoke <token_id>` once the developer has switched.

---

## 6. Offboarding or lost laptop (**Generic**)

Revocation is immediate on the next request (tokens and node certificates are checked against PostgreSQL with no cache):

1. Disable the person's client (ends **every** token belonging to that client immediately):
   ```bash
   set -a; . "$HOME/.config/minicloud-tls/mc.env"; set +a
   ./bin/mc admin client list
   ./bin/mc admin client revoke <client_id>
   ```
   (To revoke a single compromised token without disabling the client, use `./bin/mc admin token revoke <token_id>`.)

2. If the person had an enrolled worker, revoke its node credential:
   ```bash
   ./bin/mc admin node list
   ./bin/mc admin node revoke <node_id>
   ```

3. If you created an enrollment token for the person that was never used, revoke it with the id `enroll-token create` printed (`et_...`); there is no list command, and an unused token otherwise stays valid until it expires (at most `24h`):
   ```bash
   ./bin/mc admin enroll-token revoke <token_id>
   ```

4. Check recent audit events for any unexpected submissions or actions:
   ```bash
   ./bin/mc admin audit --since 24h --limit 100
   ```
