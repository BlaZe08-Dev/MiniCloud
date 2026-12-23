# Runbook: database backup on machine 1 and the copy to machine 2

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Sections 3.2 to 3.7 and 20.1 (Zorin side). Slice V3-5a.
The restore drill and the real restore are in [the restore runbook](restore.md) (V3-5b); the Mint mover and the `minicloud-incoming` share on Mint are
installed by later slices (V3-5g with the mover's own slice). Until the drop box exists on Mint, run Parts 1, 2
and 5 only: local dumps then work on their own, and the copy unit fails visibly (Part 6).

Each step is marked **generic** (MiniCloud script or unit template, the same for any user) or **owner setup**
(a value on the owner's machines). Every `sudo` step is the owner's; no agent runs them.

| File | What it is |
|---|---|
| `scripts/backup-db.sh` | `dump`: `pg_dump -Fc` inside `minicloud-postgres`, `pg_restore --list` check, `.sha256` and `.counts` (counts and dump from one snapshot), local retention. `copy`: sends dumps to the first drop box that has the marker file. Generic. |
| `deployments/systemd/minicloud-backup.service`, `.timer` | Dump every 6 hours at 00, 06, 12, 18 local time, catch-up after sleep or power-off (`Persistent=true`); starts the copy unit on success. Template with the owner's values. |
| `deployments/systemd/minicloud-backup-copy.service`, `.timer` | Copy every hour and after each dump. Template with the owner's values. |
| `scripts/backup-mover.sh` | Mover on machine 2: verifies `.sha256`, moves into `archive/` without overwriting, enforces the daily byte limit, and runs retention (`--keep-days`, `--keep-weekly`, `--keep-min`). Generic. |
| `deployments/systemd/minicloud-backup-mover.service`, `.timer` | Runs the mover every 10 minutes as the owner's account on Mint. Template with the owner's values. |

No step uses a database URL or a password: the script runs `pg_dump` and `psql` inside the container over its
local socket (AGENTS.md Hard rule 11). The script refuses any database name other than `minicloud` or
`minicloud_<agent>_test`.

## Part 1: local directory (owner setup, once)

```bash
install -d -m 0700 ~/minicloud-backups ~/minicloud-backups/pre-migrate
install -m 0600 /dev/null ~/minicloud-backups/sent.list   # an empty sent list: the first copy sends every dump
```

Without the empty `sent.list` the first copy run treats the list as lost (Part 7) and exits non-zero once.

## Part 2: a first dump by hand (owner)

```bash
~/MiniCloud/scripts/backup-db.sh dump
ls -l ~/minicloud-backups/
```

Expected: `minicloud-<UTC time>-schema<N>.dump` with `.sha256` and `.counts` next to it, all `-rw-------`.
`cd ~/minicloud-backups && sha256sum -c <name>.dump.sha256` prints `OK`. A failed run leaves no `.dump`.

## Part 3: SMB credentials and mounts (owner setup, `sudo` once)

The drop box is the Samba share `minicloud-incoming` on Mint, reached through its own account `mcbackup`
(ADR 0028 Section 20.1); not the owner's own Samba account. Set the share password with letters and digits only,
and write `/etc/minicloud/smb-backup.cred` using `read -rs` (so no password appears on a command line or in shell history). Run `sudo -v` first so `sudo` does not prompt for a password in the middle, create `/etc/minicloud` only if it does not already exist (so an existing `0750 root:minicloud` directory from [coordinator.md](coordinator.md) is not loosened), and create the credentials file with `0600` before writing into it:

```bash
sudo -v
[ -d /etc/minicloud ] || sudo install -d -m 0755 /etc/minicloud
sudo install -m 0600 -o root -g root /dev/null /etc/minicloud/smb-backup.cred
read -rs -p "mcbackup password: " pw; echo
printf 'username=mcbackup\npassword=%s\n' "$pw" | sudo tee /etc/minicloud/smb-backup.cred >/dev/null
unset pw
```

Two `/etc/fstab` lines for the same share, home Wi-Fi first, Tailscale second, both mounted on demand by systemd:

```text
//192.168.1.14/minicloud-incoming   /mnt/mint-lan  cifs  credentials=/etc/minicloud/smb-backup.cred,uid=neelesh,gid=neelesh,dir_mode=0700,file_mode=0600,cache=none,noauto,nofail,_netdev,x-systemd.automount,x-systemd.mount-timeout=15s,x-systemd.idle-timeout=10min  0 0
//100.86.149.114/minicloud-incoming /mnt/mint-ts   cifs  credentials=/etc/minicloud/smb-backup.cred,uid=neelesh,gid=neelesh,dir_mode=0700,file_mode=0600,cache=none,noauto,nofail,_netdev,x-systemd.automount,x-systemd.mount-timeout=15s,x-systemd.idle-timeout=10min  0 0
```

```bash
sudo install -d -m 0700 /mnt/mint-lan /mnt/mint-ts
sudo systemctl daemon-reload
sudo systemctl restart remote-fs.target
ls -la /mnt/mint-lan/    # at home; /mnt/mint-ts when away
```

- `cache=none` makes the script's read-back check the bytes Mint holds, not Zorin's page cache.
- `uid=`, `dir_mode=`, `file_mode=` only change what Zorin shows; Mint's share settings protect the files.
- The script never mounts anything and never reads the credentials file.
- If `ls /mnt/mint-lan/` only says `"No such device"`, check `dmesg`: `STATUS_LOGON_FAILURE` means a wrong password in `/etc/minicloud/smb-backup.cred` (or mismatched Samba password on Mint).

**Marker file (owner setup, on Mint, once):** create `/srv/minicloud/incoming/.minicloud-backup-target`, empty.
The copy uses only a destination that shows this file, so a mount that failed (an empty local directory) is
skipped instead of filling Zorin's own disk. Check from Zorin: `ls -la /mnt/mint-lan/.minicloud-backup-target`.

## Part 4: install the units (owner, `sudo` once)

The templates carry the owner's values: user `neelesh`, checkout `/home/neelesh/MiniCloud`, mounts
`/mnt/mint-lan` then `/mnt/mint-ts`. Change them together if they differ.

```bash
cd ~/MiniCloud
sudo install -m 0644 deployments/systemd/minicloud-backup.service deployments/systemd/minicloud-backup.timer \
  deployments/systemd/minicloud-backup-copy.service deployments/systemd/minicloud-backup-copy.timer /etc/systemd/system/
sudo systemd-analyze verify /etc/systemd/system/minicloud-backup*.service /etc/systemd/system/minicloud-backup*.timer
sudo systemctl daemon-reload
sudo systemctl enable --now minicloud-backup.timer minicloud-backup-copy.timer
systemctl list-timers 'minicloud-backup*'
```

Run once now and watch both units:

```bash
sudo systemctl start minicloud-backup.service
journalctl -u minicloud-backup -u minicloud-backup-copy -n 20 --no-pager
```

Expected: `dump written: <name>` from the dump unit, then `sent: <name>` from the copy unit.

## Part 5: before every migration or release upgrade (owner)

Migrations are forward-only (ADR 0010); a dump is the only way back. Before `./bin/migrate`:

```bash
MINICLOUD_BACKUP_DIR=~/minicloud-backups/pre-migrate ~/MiniCloud/scripts/backup-db.sh dump
```

`pre-migrate/` has no sent list, so nothing there is ever pruned; delete those dumps by hand when no longer needed.

## Part 6: checking (owner)

```bash
systemctl list-timers 'minicloud-backup*'
systemctl --failed
journalctl -u minicloud-backup-copy -n 5 --no-pager
tail -n 3 ~/minicloud-backups/sent.list
```

| Journal line | Meaning |
|---|---|
| `dump written: <name>` | Local dump done and checked. |
| `sent: <name>` | Written, read back, checksum written last, recorded in `sent.list`: the dump is off the laptop. |
| `copy destination skipped (unreachable or no marker): <dir>` | That mount did not answer within its timeout or shows no marker; the next one is tried. |
| `offsite copy failed: no reachable destination` | No drop box reachable (Mint off, Tailscale down). Normal while machine 2 is off; local dumps stay, the copy unit fails, and the next hourly timer run sends the dump once machine 2 is back. |
| `offsite copy stale since <UTC time>` | Nothing delivered for over 24 hours. Fix the path to Mint. |
| `kept past 7 days, not in the sent list: <name>` | Retention keeps a dump that never reached Mint. It goes once it is sent. |
| `read-back of <name> does not match its checksum` | The copy on Mint was wrong and was removed; the next run sends it again. |

Proof that Mint archived a dump is the mover's journal on Mint; Zorin cannot see `archive/` by design.

## Part 7: sent list lost

If `sent.list` is missing or unreadable, the copy sends only the newest dump, starts a new list, writes the
names of all older local dumps to `~/minicloud-backups/held.list`, logs `sent list missing; older dumps not
resent`, and exits non-zero once. Held dumps are never sent automatically (28 at once would hit the mover's
byte limit) and never pruned (they are not in the sent list). Resolve each held name:

- It is in Mint's `/srv/minicloud/archive/` (check on Mint): append its line to `sent.list` by hand,
  `<name> <sha256 from <name>.sha256> <UTC time>`, and remove it from `held.list`. Retention then treats it normally.
- It is not on Mint and is wanted there: remove it from `held.list`; the next copy sends it.
- Not wanted: delete the dump, its `.sha256` and `.counts`, and remove it from `held.list`.

## Drop format (for the Mint mover)

For each dump the copy writes, in this order, into the drop-box root:

1. `minicloud-<UTC yyyymmddThhmmssZ>-schema<N>.dump` (a leftover of the same name is overwritten);
2. after the read-back matched: `<name>.dump.sha256.tmp`, renamed to `<name>.dump.sha256`.

The `.sha256` file is in `sha256sum` format (`<64 hex>  <name>`), so `sha256sum -c` works in place. The mover
acts only on a dump whose final `.sha256` exists. The `.counts` file and the lists stay on Zorin, so a drill on a dump from Mint's `archive/` runs with `--no-counts` ([restore runbook](restore.md) A1).

## Part 8: Mint mover (`minicloud-backup-mover`, machine 2)

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Section 20.1, OD-65. Slice V3-5a2.

### Directories and script (owner setup, on Mint)

`archive/` and `quarantine/` sit outside every Samba share, owned by the owner's Mint account (`blazeee`):

```bash
install -d -m 0700 /srv/minicloud/archive /srv/minicloud/quarantine
install -m 0755 scripts/backup-mover.sh /home/blazeee/minicloud/backup-mover.sh
```

The Samba share `minicloud-incoming` (`/srv/minicloud/incoming`, `mcbackup:blazeee`, `2770`, `create mask = 0640`,
`force group = blazeee`) is installed by the Mint setup slice (V3-5g).

### Install the mover units (owner setup, `sudo` once on Mint)

The unit templates carry the owner's values (`User=blazeee`, `/home/blazeee/minicloud/backup-mover.sh`,
`/srv/minicloud/{incoming,archive,quarantine}`, `--keep-days 7 --keep-weekly 4 --keep-min 28`):

```bash
sudo install -m 0644 deployments/systemd/minicloud-backup-mover.service deployments/systemd/minicloud-backup-mover.timer /etc/systemd/system/
sudo systemd-analyze verify /etc/systemd/system/minicloud-backup-mover.service /etc/systemd/system/minicloud-backup-mover.timer
sudo systemctl daemon-reload
sudo systemctl enable --now minicloud-backup-mover.timer
systemctl list-timers 'minicloud-backup-mover*'
```

### Checking and alerts (owner, on Mint)

```bash
systemctl list-timers 'minicloud-backup-mover*'
journalctl -u minicloud-backup-mover -n 20 --no-pager
```

| Journal line | Meaning |
|---|---|
| `archived: <name> (<N> bytes)` | Verified and moved into `archive/` (`0600`) without overwriting; arrival recorded in `archive/.index`. |
| `repaired: moved <file> to archive` | Mid-move crash recovered on next run after verifying checksum against `archive/`. |
| `already archived: <name>` | Same name and checksum already in `archive/`; incoming duplicate removed. |
| `quarantined: <name> (<reason>)` | Bad name, symlink/non-regular file, future-dated name (> 1 day), bad/missing `.sha256`, checksum mismatch, oversized single file, or lone `.dump`/`.sha256` older than `--orphan-hours` (default 24). |
| `alert: duplicate name refused: <name>` | Same name with a different checksum already in `archive/`; both kept apart (`archive/` untouched, incoming in `quarantine/`). |
| `alert: archived files not owned by uid <uid> (...): <names>` | Dumps archived by an earlier mover version still belong to `mcbackup`; fix once with the `chown`/`chmod` command below. |
| `alert: incoming over limit (...)` | Daily byte limit (`--max-bytes-per-day`) exceeded; over-budget file stays in `incoming/` while smaller later files that fit continue. |
| `alert: quarantine age limit hit (...)` | Quarantine item older than `--quarantine-max-days` (default 30) pruned; younger items are never deleted. |
| `alert: quarantine over size cap (...)` | Quarantine total exceeds `--quarantine-max-bytes` (default 1 GiB); younger items are kept and an alert is logged. |
| `pruned: <name>` | Removed from `archive/` by retention using arrival time (older than `--keep-days`, outside `--keep-weekly` ISO weeks, and outside `--keep-min` newest dumps). |

### Fix ownership on dumps archived before V3-5b-fix2 (owner, once on Mint)

If the journal logs `alert: archived files not owned by uid ...`, files archived before `V3-5b-fix2` are still owned by `mcbackup`. Fix their ownership and permissions once on Mint:

```bash
sudo chown -R blazeee:blazeee /srv/minicloud/archive /srv/minicloud/quarantine
sudo chmod 0700 /srv/minicloud/archive /srv/minicloud/quarantine
sudo find /srv/minicloud/archive /srv/minicloud/quarantine -maxdepth 1 -type f -exec chmod 0600 {} +
```

### Drop-box disk limit (generic principle, owner setup on Mint)

`incoming/` has no built-in total size limit: `--max-bytes-per-day` only skips over-budget dumps (leaving them in `incoming/`), and `--quarantine-max-bytes` only logs an alert. A compromised coordinator could therefore fill the disk hosting `incoming/` and starve `archive/` or the root filesystem. Bound `/srv/minicloud/incoming` at the OS level:

| Option | How it works | Trade-off |
|---|---|---|
| **Separate small filesystem** (dedicated partition, LVM LV, or fixed-size loopback image mounted at `/srv/minicloud/incoming`) | Hard size wall at the mount point | Completely isolates `incoming/` from `archive/` and `/`, even if `archive/` sits on the same disk; requires creating a small volume/partition once. |
| **User disk quota** on `mcbackup` (`quota` / `xfs_quota` with `usrquota`) | Caps total blocks/inodes owned by `mcbackup` on the shared filesystem | No repartitioning needed, but `mcbackup` still shares the underlying pool's free space and requires enabling filesystem quotas. |

**Recommendation:** put `/srv/minicloud/incoming` on a **separate small filesystem** (for example, a 2–4 GiB LVM logical volume or partition, sized to hold a few days of dumps) so a full drop box can never affect `archive/` or `/`. Use a `mcbackup` user quota only if the host layout cannot accommodate a separate mount.

---

### Known limit: unencrypted backups on a stolen machine

By owner decision (OD-60, [ADR-0028](../adr/0028-operations-backup-metrics.md) Section 3.6), backup `.dump` files are **not encrypted**; they are protected by `0600`/`0700` file and directory permissions only. A stolen second machine (Mint) therefore holds readable backups containing job payloads, task outputs, and API/node token digests. (A stolen Zorin also holds `ca.key` and the live PostgreSQL database.)

**What you can do:**
- Use full-disk encryption (LUKS) on both machines so a powered-off stolen laptop cannot be read.
- If a second machine is lost or stolen while unlocked or unencrypted, treat all API tokens, node credentials, and job data in the backups as compromised: revoke the node (`mc admin node revoke`), rotate API tokens, and re-initialize the CA if Zorin was compromised.
