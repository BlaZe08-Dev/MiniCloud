# Runbook: Remote Developer Access and Offboarding

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Sections 18.1–18.4 (RA-1 to RA-5) and [ADR 0025](../adr/0025-authentication-and-transport-security.md). Slices `V3-5h1` and `V3-5k`.

This runbook covers giving a developer remote access to a MiniCloud coordinator (`MINICLOUD_AUTH_MODE=on`), adding new listen addresses or certificate names, checking token expiry, and revoking access when someone leaves or loses a laptop. Steps are marked **Generic** (applies to any deployment) or **Owner setup** (the owner's two-machine setup from [Two-Place Network](two-place-network.md)).

- **A public address needs the limits of Section 7** (`RA-3`, slice `V3-5k`): they stop one internet host from taking every connection. They do **not** stop many attacking addresses at once (a botnet), or an attacker behind the same address as your developers. If you can, use a VPN: it keeps strangers from connecting at all.
- **Keep secrets in `0600` files**, never on a command line or in shell history.
- **Load the settings file before running `mc`:** every `mc` command below assumes you first sourced your admin `mc.env` (for example `. "$HOME/.config/minicloud-tls/mc.env"`, with `set -a; . ...; set +a` if the file omits `export`).

---

## 1. Routes the coordinator can listen on (**Generic**)

With `MINICLOUD_AUTH_MODE=on`, `MINICLOUD_HTTP_ADDR` accepts a comma-separated list of `host:port` addresses (`RA-1`). Spaces around entries are trimmed; empty entries and duplicates are refused; every listed address must bind at startup or the coordinator exits `1` naming the failing address. Every entry needs a fixed port. `MINICLOUD_MAX_CONNS` is one total cap shared across all listeners, and so are the per-address limits (Section 7). (In `MINICLOUD_AUTH_MODE=off`, every listed address must be a literal loopback IP.)

| Route | Coordinator listens on (`MINICLOUD_HTTP_ADDR`) | Server certificate SANs (`--host`) | Firewall | Developer's `mc.env` (`MINICLOUD_COORDINATOR_URL`) |
|---|---|---|---|---|
| **VPN** (any VPN) | `<lan-ip>:8443,<vpn-ip>:8443` | office DNS/IP and VPN DNS/IP | allow `8443/tcp` from the VPN range on the VPN interface | `https://<vpn-name>:8443` |
| **Public address** (set the limits of Section 7 first) | `<public-or-forwarded-ip>:8443` | public DNS name | allow `8443/tcp` from anywhere | `https://<public-name>:8443` |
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

---

## 7. Choosing the limits (`RA-3`) (**Generic**)

The coordinator checks every new connection by its source address, before TLS. The counts are shared by all listen addresses. All settings, their defaults and their valid values are in [Configuration](../configuration.md); the defaults are placeholders for one small office or home, not measured. Set them in `/etc/minicloud/coordinator.service.env` and restart the coordinator. A restart also clears every ban.

| Setting | How to choose it |
|---|---|
| `MINICLOUD_MAX_CONNS_PER_ADDRESS` (`64`) | (people and workers behind your largest shared address) × 4, plus a margin. A worker holds about 2 connections, `mc` about 1 |
| `MINICLOUD_AUTH_FAILURES_BEFORE_BAN` (`20`) within `MINICLOUD_AUTH_FAILURE_WINDOW` (`1m`) | high enough that one person with a wrong token file does not reach it. A worker whose MiniCloud certificate has expired does not count: it is refused and keeps retrying, but it does not get its address banned. Enroll it again or stop it. A certificate from another CA does count when the worker trusts the coordinator's server certificate (for example when its `ca.crt` was replaced after `ca init --force`) but still holds a node certificate of the old CA (it was not enrolled again): enroll those workers again, or stop them, before they get their address banned. (A worker that still has the old `ca.crt` normally rejects the coordinator's new server certificate first, so it never shows its own certificate and nothing is counted [confirmed by reading, not tested]. A worker with a revoked certificate stops by itself.) |
| `MINICLOUD_AUTH_BAN_DURATION` (`5m`) | longer slows an attacker more, and also locks out everyone else behind that address for longer |
| `MINICLOUD_LIMIT_IPV6_PREFIX` (`64`) | one host usually owns a whole `/64`. Use a shorter prefix such as `56` or `48` if attackers rotate through several |
| `MINICLOUD_MAX_CONNS` (`256`) | the total for all addresses that are not exempt; larger than `MINICLOUD_MAX_CONNS_PER_ADDRESS`, or one address can still fill it |
| `MINICLOUD_LIMIT_TABLE_MAX` (`100000`) | must be larger than `MINICLOUD_MAX_CONNS`. Measured memory: about 240 bytes per banned address (24 MB for a full default table); an address one failure short of the default ban holds about 1.1 KB (at most about 115 MB), and more with a higher ban number |

`0` turns off `MINICLOUD_MAX_CONNS_PER_ADDRESS` or `MINICLOUD_AUTH_FAILURES_BEFORE_BAN`.

**A shared address is one address.** The coordinator sees only the address a connection comes from:

- **Office NAT:** 30 developers and 10 workers reach the coordinator from the office's one public address. They need about (30 + 10) × 4 = 160 connections, so the default `64` is too low. One laptop with a revoked token that keeps retrying can ban the whole office. The address is known and has no strangers behind it: put it in `MINICLOUD_LIMIT_EXEMPT_ADDRESSES`.
- **Carrier NAT:** a developer on a mobile network shares an address with strangers, and it changes, so it cannot be exempted. Keep the limits high enough for several users. If a stranger behind the same address gets it banned, the developer waits for the ban to end or uses the VPN.
- **VPN gateway or proxy:** if the gateway or a reverse proxy rewrites the source address, all its users arrive as the gateway's address. Exempt that address and set limits on the gateway or proxy itself. MiniCloud does not read `X-Forwarded-For`, because a client can forge it.

**The allowlist.** An exempt address is never limited or banned and does not count for `MINICLOUD_MAX_CONNS`, so nothing but the operating system limits it. List only machines and networks you control, never a range with strangers in it.

**You cannot lock yourself out on the coordinator machine.** Loopback is always exempt, so `mc` and a local worker that use `https://127.0.0.1:8443` work during a flood, with every slot taken, and after any number of failed logins. This holds only for a loopback URL: `mc` on the same machine that uses the LAN address is treated like any other address. For the same reason, a reverse proxy or port forwarder **on the coordinator machine** makes remote clients look like loopback and switches the limits off for them, so set limits there.

**What a refused client sees:** the connection closes without an HTTP answer. Workers retry with backoff; `mc` reports a connection error. A worker behind a banned address keeps its certificate and approval and works again when the ban ends.

**What to look at:** the log lines `connection closed by the per-address limits` (`address`, `reason` `conns` or `banned`; at most one a minute per address), `connection closed: MINICLOUD_MAX_CONNS connections are open`, and `limit table full of bans`; and the metrics `minicloud_address_limited_total{reason}` (`conns`, `banned`, or `cap` when `MINICLOUD_MAX_CONNS` is full) and `minicloud_limit_table_evictions_total{kind}`. Metrics never hold an address.

**Still not covered:**

- A botnet: each address stays under its own limit, and together they can fill `MINICLOUD_MAX_CONNS`. Exempt addresses still connect; everyone else is shut out while it lasts. With more attacking addresses than `MINICLOUD_LIMIT_TABLE_MAX`, some bans also end early.
- An attacker behind the same address as a developer: they share one count and one ban.
- Somebody with an old, expired MiniCloud certificate (the public part is enough): their failed handshakes never start a ban. They get no access, and the connection limits still apply.
- Traffic that fills the network link or the kernel before the coordinator accepts it. That is for the firewall or provider.
