# Runbook: The Coordinator Machine Was Hacked

Use this when machine 1 (Zorin) may be under someone else's control. Design: [ADR-0028](../adr/0028-operations-backup-metrics.md) Section 20.4.

**Do the steps in order. Each step ends with a check; go on only when the check is right.** If you only have five minutes, do Step 1: after it, the attacker can no longer reach your workers or your backups. Everything else can wait until you are calm.

| | Step | Where | Result |
|---|---|---|---|
| 1 | [Cut the machine off](#step-1-cut-the-machine-off) | both | No worker obeys the hacked coordinator |
| 2 | [Find the last safe backup](#step-2-find-the-last-safe-backup) | Mint | You know which dump to use |
| 3 | [Rebuild Zorin](#step-3-rebuild-zorin) | Zorin | A clean system; nothing copied from the old disk |
| 4 | [Restore the database](#step-4-restore-the-database) | Zorin | The old jobs are back |
| 5 | [Make a new CA](#step-5-make-a-new-ca) | Zorin | Every old certificate is worthless |
| 6 | [Revoke every credential](#step-6-revoke-every-credential) | Zorin | Every old token is worthless; you have a new admin token |
| 7 | [Enroll the workers again](#step-7-enroll-the-workers-again) | both | The workers trust the new coordinator only |
| 8 | [Replace the other secrets](#step-8-replace-the-other-secrets) | both | Nothing that lived on Zorin still opens a door |
| 9 | [Check Mint](#step-9-check-mint) | Mint | Mint was not used by the attacker |
| 10 | [Prove that it works](#step-10-prove-that-it-works) | both | Jobs, backups, metrics and audit run again |
| 11 | [Write it down](#step-11-write-it-down) | any | An incident record |

**How long:** plan the same day. ADR-0028 Section 20.5 estimates 3 to 6 hours; that is an estimate, not a measurement.

**What you lose:** every job and change after the dump you choose in Step 2.

**What was tried:** an agent rehearsed the generic part of Steps 1, 4, 5, 6, 7 and 10 with the real programs on one machine (2026-12-23, [run record](../runs/2026-12-23-v3-gate-g1.md)). Steps marked `[Not run]` were never done on the real machines. `<date>` means today as `YYYYMMDD`. All `sudo` commands are for the owner, never for an agent.

## Step 1: Cut the machine off

`[Not run: needs Zorin and Mint]` **Owner setup.**

1. **Zorin:** turn Wi-Fi off and unplug the network cable. Do not log in to anything from it again.
2. **Another device** (phone): open the Tailscale admin page and remove Zorin.
3. **Mint** (sit in front of it, or use SSH from a device that is not Zorin):

   ```bash
   /home/blazeee/minicloud/worker distrust --ca-file /home/blazeee/minicloud/ca.crt --reason "coordinator compromised"
   sudo smbpasswd -d mcbackup
   sudo systemctl stop minicloud-audit-pull.timer minicloud-audit-pull.service
   ```

   The first command makes the worker forget the coordinator, the second stops Zorin from writing backups, the third stops the audit copy. Every other worker machine needs its own `worker distrust`: [Worker Distrust](worker-distrust.md).
   Also check Mint's `~/.ssh/authorized_keys` and remove any SSH key that was on Zorin (or confirm none is listed there): a copied key would still let an attacker log in to Mint from another device.
4. **Leave Zorin powered on** if you want a disk image for later analysis; otherwise turn it off. Write down which you chose.

**It worked when**, on Mint:

```bash
systemctl status minicloud-worker --no-pager      # failed, status=78, not restarting
sudo pdbedit -L -v mcbackup | grep 'Account Flags' # the flags contain a D (disabled)
cat ~/.ssh/authorized_keys                         # no key from Zorin remains
```

If `worker distrust` reports an error, run `sudo systemctl stop minicloud-worker` first, then follow [Worker Distrust](worker-distrust.md#2-run-it-on-the-worker-machine).

## Step 2: Find the last safe backup

`[Not run: needs Mint]` **Owner setup.** You need the time of the **first** sign of the attack.

1. Look for things you did not do in Mint's own copy of the audit log:

   ```bash
   grep -hE 'admin\.bootstrap|client\.created|token\.created|enroll_token\.created|node\.approved' /srv/minicloud/audit/audit-*.jsonl | tail -n 50
   ```

   Look at Prometheus on Mint too: failed logins (`minicloud_auth_failures_total`) and jobs at strange times.
2. List the dumps with the time **Mint received** them. Do not trust the time in the file name: a hacked Zorin chooses the name.

   ```bash
   while read -r at name; do echo "$(date -d "@$at" '+%F %T')  $name"; done < /srv/minicloud/archive/.index | sort
   ```

3. Choose the newest dump that arrived **before** the first sign. If you are not sure when it began, take an older one: losing a day of jobs is better than restoring the attacker's changes.

**It worked when** you have written down: the first sign, the chosen dump, and its arrival time.

## Step 3: Rebuild Zorin

`[Not run: needs Zorin]` **Owner setup.**

1. Reinstall the system from an official image that you downloaded and checked on **another** machine. Turn on disk encryption in the installer.
2. **Copy nothing from the old disk.** No home directory, no programs, no `.env`, no TLS files, no SSH keys.
3. Set a new login password. Install Docker (`docker-ce`, ADR-0024 Section 1.2), Go 1.27.4 and `git`.
4. **Before cloning**, from a **clean device** (phone or another clean machine, not the old Zorin):
   - Change your GitHub password, end all active sessions, and revoke every personal access token and SSH key that was on Zorin.
   - Compare recent commits on `main`, recent pull requests, and the `<release tag>` target on GitHub with what you know you merged.
   - **Tags in this repository are not signed.** Check that `<release tag>` points to the commit you expect using a source outside Zorin — for example a clean clone on Mint (`git rev-parse <release tag>^{commit}`), or the `SHA256SUMS.txt` of the release if you saved it off Zorin beforehand.
5. Clone from GitHub, check out the release, and build:

   ```bash
   git clone https://github.com/BlaZe08-Dev/MiniCloud.git ~/MiniCloud
   cd ~/MiniCloud
   git checkout <release tag>
   export GOTOOLCHAIN=local
   make go-version && make build
   ```

   The release must be newer than `v1.4.0`: older ones have no login and do not have the file used in Step 6.

**It worked when** `make build` ends with `Build complete` and `lsblk -f` shows `crypto_LUKS`.

## Step 4: Restore the database

`[Not run: needs Zorin and Mint]`; the restore itself was rehearsed. **Generic**, owner values for the copy.

1. Create `.env` with a **new** password: README, "From a clean checkout", step 2. Then `make db-up`.
2. Bring the chosen `<name>.dump` and `<name>.dump.sha256` from Mint's `/srv/minicloud/archive/` into `~/minicloud-restore/` (mode `0700`), best on a USB stick. Never reuse the old `mcbackup` password.
3. Check the dump, prove it with the drill, and restore it: [Database Restore](restore.md#part-d-new-disk-or-new-machine) steps **D3, D5 and D6**. D6 ends with `./bin/migrate`, which brings an older dump to the current schema. **Skip the rest of B5: do not start the coordinator yet.** The restored database still accepts every old token.

**It worked when** the drill printed `PASS restore drill`, B3 printed `COUNTS OK`, and `./bin/migrate` ended without an error.

## Step 5: Make a new CA

Rehearsed; `[Not run]` on Zorin. **Generic**, owner values for the names.

The attacker has the old CA key and can sign certificates with it. A new CA makes all of them worthless.

1. Log Zorin in to Tailscale now, as a new device, and note its new address: `tailscale ip -4`.
2. Write `coordinator.env` and `mc.env` as in [Remote Worker](remote-worker.md) Step 3, with `MINICLOUD_HTTP_ADDR="0.0.0.0:8443"` and `MINICLOUD_COORDINATOR_URL="https://127.0.0.1:8443"`.
3. Make the CA and the server certificate with **every** name and address in use:

   ```bash
   cd ~/MiniCloud
   . "$HOME/.config/minicloud-tls/coordinator.env"
   ./bin/coordinator ca init
   ./bin/coordinator ca issue-server --host mc-coord --host 192.168.1.25 --host <new Tailscale address> --host 127.0.0.1
   ```

   `already exists; use --force`: there is an old CA on this disk. On a rebuilt machine that must not happen; find out where it came from. If you are repeating this step yourself, add `--force` to both commands.

**It worked when** both commands print a fingerprint. Write down the CA fingerprint; you compare it on Mint in Step 7.

## Step 6: Revoke every credential

Rehearsed; `[Not run]` on Zorin. **Generic.** The coordinator must **not** be running: a request it has already accepted could still create a new client or enrollment token after the revocation.

The attacker had the database, so every token in it counts as stolen.

1. Revoke everything:

   ```bash
   cd ~/MiniCloud
   docker exec -i minicloud-postgres sh -c 'psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d minicloud' < scripts/revoke-all-credentials.sql
   ```

   **The file must match the database's schema version.** After a newer commit is merged (for example schema `18` while the running database is still on schema `17`), `scripts/revoke-all-credentials.sql` on disk refuses with `REFUSED: the database is at schema version 17, this file is for version 18`. In an emergency on a database that has not been upgraded yet, pipe the file from the **installed** release tag instead (for example `v1.5.0` for schema `17`):

   ```bash
   cd ~/MiniCloud
   git show v1.5.0:scripts/revoke-all-credentials.sql | docker exec -i minicloud-postgres sh -c 'psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d minicloud'
   ```

   (After Part D restores and migrates to the checkout's schema in B5, `scripts/revoke-all-credentials.sql` from the checkout matches.)

   It does all of it or nothing. It ends with a table like this, then `COMMIT`:

   ```text
       credential     | total | revoked_now | still_valid
   -------------------+-------+-------------+-------------
    api_clients       |     3 |           3 |           0
    api_tokens        |     3 |           3 |           0
    enrollment_tokens |     2 |           2 |           0
    node_credentials  |     1 |           1 |           0
   ```

   **`still_valid` must be `0` in all four rows.** Your other numbers will differ. The jobs and their history are not touched.

   - `REFUSED: the database is at schema version ...`: nothing was changed. Run `./bin/migrate` from this same checkout, then run the command again.
   - `canceling statement due to lock timeout` or `deadlock detected`: nothing was changed. Something is still connected, for example the coordinator or a running backup. Stop the coordinator, let the backup finish, and run the command again.
   - You may run it twice; the second run changes nothing. **After sub-step 2 do not run it again**: it would also revoke your new token.
2. Make the new admin token. Use a new name, because the old name stays in the history:

   ```bash
   (umask 077; set -C; ./bin/coordinator admin bootstrap --name owner-<date> > "$HOME/.config/minicloud-tls/admin.tok")
   stat -c '%a %s %n' "$HOME/.config/minicloud-tls/admin.tok"
   ```

3. Look for jobs that are still waiting. They start as soon as a worker connects:

   ```bash
   docker exec minicloud-postgres sh -c 'psql -X -U "$POSTGRES_USER" -d minicloud -c "SELECT id, task_type, state, created_at FROM jobs WHERE state NOT IN ('"'"'SUCCEEDED'"'"', '"'"'FAILED'"'"', '"'"'CANCELLED'"'"') ORDER BY created_at"'
   ```

   Write down the ones you do not know and cancel them in sub-step 5, before any worker is back.
4. Start the coordinator as a service: [Coordinator & Local Worker](coordinator.md) Sections 1 to 3. **Skip its `admin bootstrap`**; you just did it.
5. Load the new token, and cancel the unknown jobs from sub-step 3:

   ```bash
   . "$HOME/.config/minicloud-tls/mc.env"
   ./bin/mc admin client list
   curl -sS --cacert "$MINICLOUD_CA_FILE" -H @<(printf 'Authorization: Bearer %s' "$(cat "$MINICLOUD_TOKEN_FILE")") -X POST https://127.0.0.1:8443/v1/jobs/<job_id>/cancel
   ```

   The answer contains `"state":"CANCELLED"`. (`mc` has no cancel command; this form keeps the token off the command line.)

6. Make new clients and tokens, with **new names**, for each person ([Remote Developer Access](remote-access.md#3-onboarding-a-developer-mc-client-generic)), for Prometheus ([Metrics](metrics.md#1-create-the-metricsread-client-and-token-generic-on-zorin)) and for the audit copy ([Audit Pull](audit-pull.md#1-create-the-auditread-client-and-token-on-zorin--coordinator)). Give each person the new `ca.crt` too.

**It worked when** `stat` prints a line starting with `600` and a size above 0, and `mc admin client list` shows only the clients you just made as enabled.

## Step 7: Enroll the workers again

Rehearsed; `[Not run]` on Zorin and Mint. **Generic**, owner values for Mint.

For **Mint**:

1. On the rebuilt Zorin, build a fresh worker: [Remote Worker](remote-worker.md) Step 8. Do not keep the old program on Mint: it was built on the hacked machine. The same is true for Mint's `mc` and `audit-pull.sh`; replace them too.
2. Create an enrollment token (Step 9 there) and copy the worker, the **new** `ca.crt` and the token to Mint (Step 11 there). If Zorin's addresses changed, correct the `mc-coord` lines in Mint's `/etc/hosts`.
3. On Mint, compare the CA with the fingerprint from Step 5:

   ```bash
   openssl x509 -in "$HOME/minicloud/ca.crt" -outform DER | sha256sum
   ```

4. Enroll on Mint and approve on Zorin, after comparing the node fingerprint (Step 14 there).
   `this CA was distrusted on ...; install the new CA first` means that Mint still has the old `ca.crt`.
5. On Mint: `sudo systemctl reset-failed minicloud-worker`, then `sudo systemctl start minicloud-worker`.

For the **local worker on Zorin** (`zorin-1`): [Coordinator & Local Worker](coordinator.md#4-install-and-enroll-the-local-worker-zorin-1-generic-template-owner-setup-on-zorin) Section 4.

**It worked when** `./bin/mc workers` on Zorin shows `mint-1` and `zorin-1` as `HEALTHY` with a `LAST HEARTBEAT` of a few seconds ago. In the first minute the list can also show old workers from the restored database; look at the time.

## Step 8: Replace the other secrets

`[Not run: needs Zorin and Mint]` **Owner setup.** Everything that was stored on the old Zorin counts as known.

- [ ] **Backup share.** On Mint: `sudo smbpasswd mcbackup` (new password), then `sudo smbpasswd -e mcbackup`. On Zorin: [Backup](backup.md#part-3-smb-credentials-and-mounts-owner-setup-sudo-once) Parts 1, 3 and 4.
- [ ] **Tailscale.** The new login was made in Step 5. Check on the admin page that the old Zorin is gone. Update your ACLs and the firewall if the address changed ([Two-Place Network](two-place-network.md)).
- [ ] **SSH.** The new system has new host keys, so remove the old ones on Mint: `ssh-keygen -R <Zorin address>`. Make a new personal SSH key (removing Zorin's old key from Mint's `~/.ssh/authorized_keys` was done in Step 1, and from GitHub in Step 3).
- [ ] **GitHub.** Done in Step 3 (password changed, sessions ended, tokens and SSH keys revoked, recent commits and tag checked before cloning).
- [ ] **Your own passwords** that were saved on Zorin: Samba, browser, keyring, email.

**It worked when** every box is ticked.

## Step 9: Check Mint

`[Not run: needs Mint]` **Owner setup.** The hacked coordinator could give Mint only the built-in tasks `echo`, `sleep` and `sha256_loop`; containers are off there.

```bash
journalctl -u minicloud-worker --since "<first sign from Step 2>" --no-pager | less
last -n 30
```

**It worked when** the journal shows no other task than those three, and `last` shows no login that you do not know. If you find one, treat Mint as hacked too: stop, and do not trust its `archive/`.

## Step 10: Prove that it works

The job check was rehearsed; `[Not run]` on Zorin and Mint.

- [ ] **Coordinator:** `curl --cacert "$HOME/.config/minicloud-tls/ca.crt" https://127.0.0.1:8443/readyz` answers `{"status":"ready"}`.
- [ ] **Job:** `./bin/mc submit --task echo --payload '{"message":"rebuilt"}'`, then `./bin/mc get <job_id>` shows `SUCCEEDED`.
- [ ] **Metrics:** install the new token and `ca.crt` on Mint ([Metrics](metrics.md#2-install-prometheus-and-store-credentials-owner-setup-sudo-on-mint)); Prometheus shows `up == 1`.
- [ ] **Backup:** `./scripts/backup-db.sh dump` on Zorin; within about an hour Mint's `journalctl -u minicloud-backup-mover` says `archived: ...`.
- [ ] **Audit copy: reset it before it runs again.** On Zorin, read the highest audit number:

   ```bash
   docker exec minicloud-postgres sh -c 'psql -X -U "$POSTGRES_USER" -d minicloud -Atc "SELECT coalesce(max(id), 0) FROM audit_events"'
   ```

   On Mint, install the new token and `ca.crt`, then start once with that number and turn the timer on: [Audit Pull](audit-pull.md#4-anchor-check-failure-audit-sequence-changed-at-id-cursor) step 2. If you forget this, the copy stops with `audit sequence changed` and loses nothing. The old file stays; you need it for Step 11.

**It worked when** every box is ticked.

## Step 11: Write it down

Create `docs/runs/<date>-incident.md`: when it began and how you noticed, the chosen dump, what was lost, how long each step took, what you would do differently. No tokens and no passwords in it.
