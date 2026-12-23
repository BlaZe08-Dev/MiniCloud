# Runbook: Off-Machine Audit Log Pull (Mint)

This runbook sets up and operates the off-machine audit log puller on Mint (machine 2) per [ADR-0028](../adr/0028-operations-backup-metrics.md) Section 20.2. Mint pulls audit events every 5 minutes using a read-only `audit:read` token; Zorin holds no credential for Mint's audit copy.

Steps marked **Generic** apply to any deployment. Steps marked **Owner setup** use the owner's machine names, user (`blazeee`), and paths (`/home/blazeee/minicloud`, `/srv/minicloud/audit`).

## 1. Create the `audit:read` client and token (on Zorin / coordinator)

**Generic.** Create a dedicated client holding only `audit:read` (not `admin`) and issue one token for Mint:

```bash
mc admin client create mint-audit --scopes audit:read
(umask 077; mc admin token create --client mint-audit --expires 2160h > "$HOME/.config/minicloud-tls/audit-pull.token")
```

`mc admin token create` defaults to `--expires 2160h` (90 days; maximum `8760h` / 365 days). When the token expires, Mint's pulls fail with `401` until you rotate it (Section 5).

**Transferring the token safely to Mint:** `mc admin token create` prints the `mct_...` token on stdout and the rest on stderr, so redirect stdout straight into a `0600` file on Zorin (no token on a screen), copy it over SSH (`scp`) to Mint, install it into `/etc/minicloud/audit-pull.token` in step 2.3, and delete the temporary copies on both machines (`rm -f`). Never write it to a shared folder, email, chat, systemd unit, or command-line argument.

## 2. Install the puller and units on Mint

**Owner setup.** On Mint (replace `blazeee` and `/srv/minicloud/audit` if your layout differs):

1. Build `mc` for Mint with `CGO_ENABLED=0` (so it runs on another distribution and uses Go's resolver for the two `mc-coord` lines in `/etc/hosts`), and copy `mc`, `scripts/audit-pull.sh`, and `ca.crt` to `/home/blazeee/minicloud/`. Ensure `audit-pull.sh` is executable (`chmod 700 /home/blazeee/minicloud/audit-pull.sh`).
2. Create the audit directory outside every Samba share:
   ```bash
   sudo mkdir -p /srv/minicloud/audit
   sudo chown blazeee:blazeee /srv/minicloud/audit
   sudo chmod 700 /srv/minicloud/audit
   ```
3. Store the `audit:read` token (`blazeee:blazeee 0600`) copied from Zorin, remove the temporary copy, and create the environment file (`root:blazeee 0640`, readable by `blazeee` for manual `--reset-cursor` runs):
   ```bash
   sudo install -d -m 755 /etc/minicloud
   sudo install -m 0600 -o blazeee -g blazeee /home/blazeee/minicloud/audit-pull.token /etc/minicloud/audit-pull.token
   rm -f /home/blazeee/minicloud/audit-pull.token
   ```
   Create `/etc/minicloud/audit-pull.env` (`root:blazeee 0640`):
   ```ini
   MINICLOUD_COORDINATOR_URL=https://mc-coord:8443
   MINICLOUD_CA_FILE=/home/blazeee/minicloud/ca.crt
   MINICLOUD_TOKEN_FILE=/etc/minicloud/audit-pull.token
   MINICLOUD_AUDIT_DIR=/srv/minicloud/audit
   MINICLOUD_MC_BIN=/home/blazeee/minicloud/mc
   MINICLOUD_HTTP_TIMEOUT=30s
   ```
   ```bash
   sudo chown root:blazeee /etc/minicloud/audit-pull.env
   sudo chmod 640 /etc/minicloud/audit-pull.env
   ```
4. Install the systemd unit templates from `deployments/systemd/`:
   ```bash
   sudo cp deployments/systemd/minicloud-audit-pull.service /etc/systemd/system/
   sudo cp deployments/systemd/minicloud-audit-pull.timer /etc/systemd/system/
   sudo systemctl daemon-reload
   sudo systemctl enable --now minicloud-audit-pull.timer
   ```

## 3. Verify

**Generic.** Trigger one manual run and check the timer and output files:

```bash
sudo systemctl start minicloud-audit-pull.service
sudo systemctl status minicloud-audit-pull.timer
journalctl -u minicloud-audit-pull.service -n 20 --no-pager
ls -la /srv/minicloud/audit
```

Expected: `audit-<yyyy-mm>.jsonl` (`0600`), `state.json` (`0600`), and `.lock` (`0600`) exist in `/srv/minicloud/audit`, and no `mct_` token appears in the journal.

## 4. Anchor check failure (`audit sequence changed at id <cursor>`)

**Generic.** Before every pull (when `cursor > 0`), `audit-pull.sh` reads `state.json` and calls `mc admin audit --after-id <cursor - 1> --limit 1 --json` to verify that the coordinator returns the exact anchor event (`id`, `at`, `event`, `actor_kind`, `actor_id`). If the row is missing or differs:

- The puller writes nothing, keeps `state.json`, logs `audit sequence changed at id <cursor>`, and exits non-zero.
- `systemctl --failed` shows `minicloud-audit-pull.service` until you act.

**What to do:**

1. Inspect the existing `audit-*.jsonl` files on Mint and check whether a coordinator database restore happened, `MINICLOUD_AUDIT_RETENTION` pruned old rows while Mint was offline, or rows were deleted unexpectedly.
2. Stop the timer first so a scheduled run cannot race with the reset, then run the reset as `blazeee` (never as `root`, so file ownership stays `blazeee:blazeee` `0600`):
   ```bash
   sudo systemctl stop minicloud-audit-pull.timer
   set -a; source /etc/minicloud/audit-pull.env; set +a
   /home/blazeee/minicloud/audit-pull.sh --reset-cursor <n>
   sudo systemctl reset-failed minicloud-audit-pull.service
   sudo systemctl start minicloud-audit-pull.timer
   ```
   (Where `<n>` is the restored/current database's highest audit ID, e.g. `SELECT coalesce(max(id), 0) FROM audit_events;` on Zorin, or `0` for an empty table.)
   `--reset-cursor <n>` starts a new file `audit-<yyyy-mm>-from-<n>-<UTC time>.jsonl` (`0600`) and never overwrites or mixes with the pre-reset files.

## 5. Renewing the `audit:read` token (every 90 days, or up to 365 days)

**Generic.** Because `mc admin token create` defaults to 90 days (`2160h`, max `8760h`), renew the token before expiry (or when pulls fail with `401`):

1. On Zorin, issue a replacement token for `mint-audit` (do not revoke the old one yet):
   ```bash
   mc admin token create --client mint-audit --expires 2160h   # or up to 8760h
   ```
2. On Mint, paste the new token into `/etc/minicloud/audit-pull.token` over SSH (`sudo sh -c 'umask 077; cat > /etc/minicloud/audit-pull.token'`, `blazeee:blazeee 0600`) and verify one pull:
   ```bash
   sudo systemctl start minicloud-audit-pull.service
   journalctl -u minicloud-audit-pull.service -n 10 --no-pager
   ```
3. On Zorin, revoke the old token ID shown by `mc admin token list`:
   ```bash
   mc admin token revoke <old_token_id>
   ```
