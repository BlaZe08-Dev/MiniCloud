# Runbook: Off-Machine Audit Log Pull (Mint)

This runbook sets up and operates the off-machine audit log puller on Mint (machine 2) per [ADR-0028](../adr/0028-operations-backup-metrics.md) Section 20.2. Mint pulls audit events every 5 minutes using a read-only `audit:read` token; Zorin holds no credential for Mint's audit copy.

Steps marked **Generic** apply to any deployment. Steps marked **Owner setup** use the owner's machine names, user (`blazeee`), and paths (`/home/blazeee/minicloud`, `/srv/minicloud/audit`).

## 1. Create the `audit:read` client and token (on Zorin / coordinator)

**Generic.** Create a dedicated client holding only `audit:read` (not `admin`) and issue one token for Mint:

```bash
mc admin client create mint-audit --scopes audit:read
mc admin token create --client mint-audit
```

Store the printed `mct_...` token in a temporary transfer or copy it directly into Mint's `0600` token file in the next step. Never commit it or pass it on a systemd command line.

## 2. Install the puller and units on Mint

**Owner setup.** On Mint (replace `blazeee` and `/srv/minicloud/audit` if your layout differs):

1. Copy `bin/mc`, `scripts/audit-pull.sh`, and `ca.crt` to `/home/blazeee/minicloud/`. Ensure `audit-pull.sh` is executable (`chmod 700 /home/blazeee/minicloud/audit-pull.sh`).
2. Create the audit directory outside every Samba share:
   ```bash
   sudo mkdir -p /srv/minicloud/audit
   sudo chown blazeee:blazeee /srv/minicloud/audit
   sudo chmod 700 /srv/minicloud/audit
   ```
3. Store the `audit:read` token and environment file (`0600`, owned by `blazeee` or `root:blazeee` `0640`):
   ```bash
   sudo install -d -m 755 /etc/minicloud
   sudo sh -c 'umask 077; cat > /etc/minicloud/audit-pull.token'   # paste the mct_... token, Ctrl-D
   sudo chown blazeee:blazeee /etc/minicloud/audit-pull.token
   sudo chmod 600 /etc/minicloud/audit-pull.token
   ```
   Create `/etc/minicloud/audit-pull.env` (`0600`):
   ```ini
   MINICLOUD_COORDINATOR_URL=https://mc-coord:8443
   MINICLOUD_CA_FILE=/home/blazeee/minicloud/ca.crt
   MINICLOUD_TOKEN_FILE=/etc/minicloud/audit-pull.token
   MINICLOUD_AUDIT_DIR=/srv/minicloud/audit
   MINICLOUD_MC_BIN=/home/blazeee/minicloud/mc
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

Expected: `audit-<yyyy-mm>.jsonl` (`0600`), `cursor` (`0600`), and `anchor.json` (`0600`) exist in `/srv/minicloud/audit`, and no `mct_` token appears in the journal.

## 4. Anchor check failure (`audit sequence changed at id <cursor>`)

**Generic.** Before every pull (when `cursor > 0`), `audit-pull.sh` calls `mc admin audit --after-id <cursor - 1> --limit 1 --json` and verifies that the coordinator returns the exact anchor event (`id`, `at`, `event`, `actor_kind`, `actor_id`). If the row is missing or differs:

- The puller writes nothing, keeps its `cursor`, logs `audit sequence changed at id <cursor>`, and exits non-zero.
- `systemctl --failed` shows `minicloud-audit-pull.service` until you act.

**What to do:**

1. Inspect the existing `audit-*.jsonl` files on Mint and check whether a coordinator database restore happened, `MINICLOUD_AUDIT_RETENTION` pruned old rows while Mint was offline, or rows were deleted unexpectedly.
2. Once you know the restored/current database's highest audit ID (for example `SELECT coalesce(max(id), 0) FROM audit_events;` on Zorin, or `0` for an empty table), reset the cursor once on Mint:
   ```bash
   set -a; source /etc/minicloud/audit-pull.env; set +a
   /home/blazeee/minicloud/audit-pull.sh --reset-cursor <n>
   sudo systemctl reset-failed minicloud-audit-pull.service
   ```
   `--reset-cursor <n>` starts a new file `audit-<yyyy-mm>-from-<n>-<UTC time>.jsonl` (`0600`) and never overwrites or mixes with the pre-reset files.
