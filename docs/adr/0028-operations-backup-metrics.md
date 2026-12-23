# ADR 0028: Operations, Metrics, Reproducible Release, Backup and Restore (V3-5)

## Status

**Accepted (owner, 2026-12-18; answer A; owner answers OD-26 and OD-57 to OD-66 recorded in Section 12; design only, not implemented).** Task V3-5-ADR (branch `agent/claude/V3-5-ADR`, based on `origin/main` at `a8a46b1`). Builder: Claude Code.

**Revision 2 (2026-12-18, same day).** The owner answered OD-57 to OD-62, said that Zorin travels between Kolkata and Durgapur, and that Tailscale is installed on both machines. Revision 2 records those answers (Section 12), changes Sections 1 to 6 and 8 to 13 to match, and adds Sections 14 to 18: network in both places (an ADR-0027 amendment, AM-9), the coordinator service, Prometheus on Mint, a table that marks every network feature as **generic product feature** or **owner setup only**, remote developer access as a generic product requirement (Section 18), and Zorin working alone with a local worker (Section 19), both owner requirements of the same day. OD-63 was asked and answered the same day ("both ways"); OD-64 is open.

**Revision 3 (2026-12-18, same day).** The owner added a security requirement: plan for a hacked coordinator machine. Section 20 adds append-only backups on Mint (a drop box plus a mover on Mint, which replaces Zorin's direct write access of Section 3.5), the audit log pulled off the coordinator by Mint, a "coordinator compromised" runbook with an honest time estimate, and machine hardening. It changes Section 15: the coordinator runs under its own account, not the owner's, which is in `docker`. New owner questions: OD-65, OD-66.

**Revision 4 (2026-12-18, same day).** Owner security decisions confirm Section 20 and add a worker-side kill switch: `worker distrust` now in V3-5 (Section 21, slice V3-5j); a signed emergency notice later in its own ADR; automatic distrust not chosen. The owner also answered OD-64 to OD-66 (Section 12):
- **OD-64:** per-address limits that each deployment sets (Section 18.4, slice V3-5k).
- **OD-65:** backup retention is a setting; the owner's own value is 7 days plus 4 weekly (Section 20.1).
- **OD-66:** the recovery time after a compromise is each deployment's own choice; the owner's own target is "same day" (Section 20.5).

The principle behind all three: **"the coordinator controls the workers, but the user must control the coordinator"** [Decided: owner, 2026-12-18].

**Fix round 1 (2026-12-18, same day; task V3-5-ADR-fix1).** Fixes every finding of the Gemini audit (`docs/agents/reviews/V3-5-ADR-audit.md`, F-V3-5-ADR-1 to 9) and orchestrator finding F-10. Older revision text that contradicted later decisions is rewritten in place, so the body reads as one design and only these notes keep the history:
- Sections 15 and 19.1 and OD-62 describe only the `minicloud` account and `/etc/minicloud/` (the owner-account sketch of Revision 2 is gone).
- The copy to Mint no longer reads back files the mover may already have taken, and no longer uses the contents of `incoming/` to decide what to send: Zorin keeps its own sent list, and local pruning depends on it (Sections 3.4, 3.5, 20.1).
- The audit puller detects a sequence that went backwards or was rewritten, and the compromise runbook resets its cursor (Sections 20.2, 20.4).
- The per-address limit table has a defined order of eviction when it is full of bans, and exempt addresses never enter it (Section 18.4).
- `worker distrust` fingerprints each certificate in the CA file and refuses a state directory with nothing in it (Section 21).

The owner then accepted the ADR (answer A, 2026-12-18).

- **Build record (2026-12-23, V3-5f):** owner restore drill on `minicloud-20261223T130427Z-schema17.dump` (55338 bytes) from Mint's `archive/` passed (`--serve --no-counts`, total 4.176 s; `docs/runs/2026-12-23-restore-drill.md`). Parts B to D remain `[Not run]`.
- **Build record (2026-12-23, V3-5g, Kolkata):** owner ran the Kolkata setup and checks on Zorin and Mint (`docs/runs/2026-12-23-two-places.md`): coordinator service (`minicloud`, `0.0.0.0:8443`), reissued server cert, per-interface `ufw` + `ts-input` check, `zorin-1` enrolled/approved, `mint-1` drained/upgraded/undrained, CIFS automounts + backup mover, `mint-audit` puller, Prometheus 2.45.3 (`up == 1`), and Wi-Fi-off recovery. Durgapur checks and a job over the Tailscale route remain `[Not run]`.
- **Build record (2026-12-23, V3-GATE-G1):** Section 20.4 is written as `docs/runbooks/coordinator-compromised.md`, with the SQL of step 6 in `scripts/revoke-all-credentials.sql` (tested, and rehearsed with real binaries on one machine: `docs/runs/2026-12-23-v3-gate-g1.md`); AM-15 is applied. V3-5d had left both out. Two details differ from Section 20.4: `ca init` runs without `--force`, because a rebuilt machine has no old CA, and the dump is chosen by the time machine 2 received it, because a hacked machine 1 chooses the file names. Section 20.5 stays an estimate.

Design only. No Go code, no migration, no script and no unit file ships with this ADR. Apart from the OD-26 row and the OD rows in `docs/post-v1/OPEN_DECISIONS.md`, it edits no other document: every other change is listed as AM-n (Section 11) and applied by the slice that implements it. Owner questions are OD-57 to OD-66 (Section 12); all are answered.

Builds on [ADR 0009](0009-postgres-persistence-and-driver.md) (PostgreSQL 16, pgx v5, image pinning), [ADR 0010](0010-migrations-policy.md) (forward-only migrations), [ADR 0012](0012-security-and-adversarial-testing-workflow.md) (gates, no invented numbers), [ADR 0025](0025-authentication-and-transport-security.md) (`on` mode, tokens, scopes) and [ADR 0027](0027-multi-machine.md) (the two-machine setup).

### Labels

- **[Decided: owner, 2026-12-18]**: an owner answer given for this task (any revision).
- **[Decided: source]**: an accepted ADR, the roadmap, `AGENTS.md`, a run record, or merged code at `a8a46b1` (confirmed by code reading unless marked otherwise).
- **[Proposed]**: this ADR's design choice; the implementing slice may refine it and records any change in its report.
- **[Proposed; placeholder]**: a number chosen for the design, not measured.
- **[Executed]**: run for this task on machine 1; output in `reports/claude/V3-5-ADR.md`.
- **[Inferred]**: reasoning from the cited code, tool documentation or general system knowledge, not run.
- **needs owner** / **needs Mint**: the step can only be done by the owner, or with machine 2 (Mint).
- A label on the first line of a section or table covers every statement in it that has no label of its own.
- **generic product feature** / **owner setup only** (Section 17): whether a network-related item is MiniCloud code, scripts or unit files that work for any user, or a setting the owner makes on their own machines, router or Tailscale account. **No Go code may contain Tailscale-specific or owner-specific logic** [Decided: owner, 2026-12-18]; the two-place setup uses only generic features plus owner setup.

No size, duration or throughput in this ADR is measured. The database size and the dump and restore times are unknown until V3-5a and the drill (Section 4.4).

## 1. Context

- V3-5 is "Prometheus metrics, operational docs, reproducible release from a clean checkout ... Backup procedure and a tested restore drill with a recorded result, designed to the RPO/RTO in OD-26 (C8 ...)", with the exit criterion "clean-checkout setup from the README" [Decided: `docs/post-v1/ROADMAP.md` V3-5 row]. The V3 gate also needs "Restore drill result recorded (C8, after OD-26)" [Decided: same file, V3 gate row].
- **OD-26: RPO at most 6 hours of data loss, RTO back within 1 hour** [Decided: owner, 2026-12-18; RTO through OD-57].
- `AGENTS.md` Hard rule 11: a database URL is exported, never put on a command line. Hard rule 12: no agent reads, dumps or copies the owner's `minicloud` database [Decided: `AGENTS.md` section 3]. So every step in this ADR that touches `minicloud` is **owner-run**; agents build and test the same scripts only against their own `minicloud_<agent>_test` database.

### 1.1 The real setup

[Decided: `docs/runs/2026-12-18-two-machine.md`, `docs/runbooks/remote-worker.md`, `deployments/docker-compose.yml`]

| Item | Fact |
|---|---|
| Machine 1 (Zorin) | Laptop. May be off or asleep at any scheduled time. **Travels between Kolkata (home, with Mint) and Durgapur**; in Durgapur it does not have `192.168.1.25` [Decided: owner, 2026-12-18]. Interfaces today: `wlo1` `192.168.1.25/24` plus global IPv6 addresses, `tailscale0` `100.80.20.31/32` [Executed: `ip -br addr`]. |
| Tailscale | Installed on both machines: Zorin `100.80.20.31`, Mint `100.86.149.114`. The owner already reaches Mint's Samba share over Tailscale when away [Decided: owner, 2026-12-18]. Not used by MiniCloud before this ADR (ADR-0027 Section 1). |
| PostgreSQL | Container `minicloud-postgres`, image `postgres:16-alpine`, published on `127.0.0.1:5433` only (`deployments/docker-compose.yml:11`), data in the named volume `minicloud_pgdata` (`deployments/docker-compose.yml:13`), `restart: unless-stopped`. The owner database name defaults to `minicloud` (`deployments/docker-compose.yml:9`). The same volume holds the test databases. |
| Coordinator | Started by hand in a terminal with `coordinator.env` (runbook Step 3), `MINICLOUD_AUTH_MODE=on`, bound to `192.168.1.25:8443`. The database URL is read from `~/MiniCloud/.env` into the environment, never typed. |
| TLS files | `~/.config/minicloud-tls/` on Zorin: `ca.crt`, `ca.key`, `server.crt`, `server.key`, `admin.tok` (runbook Steps 3 to 5). These are files, not database rows. |
| Firewall | `ufw` active on Zorin: incoming only `22/tcp` and `8443/tcp` from `192.168.1.14`. An SSH server runs on Zorin. `/etc/default/ufw` has `IPV6=yes` [Executed: `grep`]. |
| Machine 2 (Mint) | The owner's always-on home file server in Kolkata, `192.168.1.14`; suspend masked, lid closed; runs `minicloud-worker` as a system service under the owner's account `blazeee` with `MINICLOUD_COORDINATOR_URL=https://mc-coord:8443` (`deployments/systemd/minicloud-worker.service`). `mc-coord` comes from Mint's `/etc/hosts` (runbook Step 12). Files reach Mint through its **Samba shared folder** [Decided: owner, 2026-12-18]. |
| Tools on Zorin | `gpg`, `rsync`, systemd 255, `mount.cifs`, `smbclient`, `tailscale` [Executed: `which`, `systemctl --user --version`]. Tools on Mint beyond Samba and Tailscale: unknown. |

### 1.2 What exists today

| Area | Exists | Gap |
|---|---|---|
| Backup | Nothing. `make db-down` keeps the volume (`Makefile`, target `db-down`). | No dump, no schedule, no copy off the laptop. |
| Restore | Nothing. | No procedure, no drill, no RTO. |
| Metrics | Logs (`log/slog`) and `GET /healthz`, `GET /readyz` (`internal/api/server.go:161`, `internal/api/server.go:162`). No `/metrics` and no metrics library [Decided: `grep` for `metrics`, `expvar`, `pprof` in non-test Go code found nothing; Executed]. | C9. |
| Pool | `pgxpool` built in `cmd/coordinator/main.go:237`, `MaxConns` from `MINICLOUD_DB_MAX_CONNS` (default 20, `internal/config/config.go:304`). pgx `v5.13.0` exposes `pgxpool.Stat` (acquire count and duration, empty and cancelled acquires, idle, total, max) [Decided: `go.mod`, module source]. | Not exported. |
| Release | `docs/release/RELEASE_CHECKLIST.md` builds with `-trimpath`, `-s -w`, `-X .../internal/version.Version=<tag>`, and makes a deterministic tarball with `SOURCE_DATE_EPOCH`, sorted entries, owner `0`, `gzip -n`; `v1.0.0` to `v1.4.0` were published this way. | No `make` target; no recorded "build twice, compare" check; `make build` (the README path) has no `-trimpath` and takes its version from `git describe --tags --always --dirty` (`Makefile:4`). |
| Runbooks | `docs/runbooks/remote-worker.md`, `docs/runbooks/mcworker-rootless-docker.md`. | No index; coordinator start and stop live only inside the remote-worker runbook (Step 7). |
| Admin recovery | `coordinator admin bootstrap` refuses while an enabled admin client exists (`internal/storage/postgres/auth.go:226`). | If `admin.tok` is lost, a restored database has an admin that nobody can use (G1, Section 4.6). |

## 2. Recovery objectives

| Objective | Value | Label |
|---|---|---|
| RPO | at most 6 hours of committed data | [Decided: owner, 2026-12-18] |
| RTO | back within 1 hour | [Decided: owner, 2026-12-18] (OD-57) |
| What the hour covers | From "decide to restore" to "the coordinator serves `/readyz` and a job reaches `SUCCEEDED`" on machine 1 with Docker and the repository still working | [Proposed] |
| Out of RTO scope | Reinstalling the OS on a new disk, installing Docker and Go, cloning the repository | [Proposed] |
| After a compromise | each deployment's choice; owner's own target "same day" | [Decided: owner, 2026-12-18] (OD-66, Section 20.5) |

Why 6 hours is easy here [Inferred]: the database only changes while Zorin is awake, because PostgreSQL and the coordinator both run on Zorin. A dump every 6 hours of wall-clock time, with a catch-up run when the laptop wakes, therefore never leaves more than 6 hours of writes unprotected. While Zorin sleeps no data is written, so a missed slot loses nothing.

**The off-machine part of the RPO holds while Zorin can reach Mint**: over the home Wi-Fi in Kolkata, over Tailscale in Durgapur (Section 3.5). If neither path works (no internet in Durgapur, Tailscale logged out, Mint off), local dumps still run every 6 hours, but they protect against database damage, not against loss of the laptop; the copy catches up as soon as a path works again. [Proposed; disclosed limit]

## 3. Backup

### 3.1 Method: logical dump, custom format

[Proposed]

| Option | RPO it can meet | Cost here | Verdict |
|---|---|---|---|
| **`pg_dump -Fc` of the `minicloud` database, every 6 h** | 6 h, the owner's target | One command through `docker exec`; no server configuration change; restorable into any PostgreSQL 16 or newer; one file per run | **Chosen** |
| Physical base backup (`pg_basebackup`) plus WAL archiving | minutes | `archive_mode`, `archive_command` and a WAL directory on the container; the base backup covers the whole cluster (test databases too); restore needs the same major version and a careful recovery setup | Rejected: complexity buys an RPO nobody asked for |
| Copy of the `minicloud_pgdata` volume | depends | Unsafe while the server runs (torn files); needs the container stopped; copies the test databases | Rejected |

`pg_dump` reads one consistent snapshot while the coordinator keeps running; it takes `ACCESS SHARE` locks, so it blocks a migration's DDL for its duration but not normal reads and writes [Inferred: PostgreSQL 16 `pg_dump` documentation]. The dump uses the `pg_dump` inside the container, so the client version always equals the server version (16) [Inferred].

### 3.2 The command: no password anywhere

[Proposed] The backup runs `pg_dump` inside the container over its local socket, the way `AGENTS.md` section 9 already runs `psql`. No URL and no password is used, typed, exported or written, so Hard rule 11 holds by construction:

```bash
umask 077
docker exec minicloud-postgres sh -c 'pg_dump -U "$POSTGRES_USER" -d "$1" -Fc' sh "$DB" > "$TMP"
```

- `$DB` is `minicloud` by default and must match `^minicloud(_[a-z0-9]+_test)?$` before it is used; agent tests pass `minicloud_<agent>_test`. Any other name is refused. [Proposed]
- The dump is written to a temporary name in the target directory and renamed only after the checks in Section 3.6 pass, so a failed run never leaves a file that looks complete. [Proposed]
- The same run writes a `.counts` file: row counts of the main tables and jobs by state, read in the same `docker exec` session right before the dump. The drill compares against it (Section 4.2 step 4). [Proposed]
- File name: `minicloud-<UTC yyyymmddThhmmssZ>-schema<N>.dump` plus `.sha256`, where `N` is the highest `schema_migrations.version` read in the same run (for example `schema17`). [Proposed]

### 3.3 Schedule and catch-up

**Automatic, with catch-up after Zorin was off or asleep** [Decided: owner, 2026-12-18, OD-58]. [Proposed] Every 6 hours at 00:00, 06:00, 12:00 and 18:00 local time, plus once as soon as possible after a missed slot, by a systemd **system** timer on Zorin whose service runs as the owner (`User=neelesh`):

```ini
# /etc/systemd/system/minicloud-backup.timer (sketch, V3-5a writes the real file)
[Timer]
OnCalendar=*-*-* 00/6:00:00
Persistent=true
RandomizedDelaySec=5min
```

- `Persistent=true` runs a missed slot at the next boot; a slot that passes during suspend runs right after resume [Inferred: `systemd.timer(5)`].
- **Why a system timer, not a user timer:** the coordinator starts at boot without a login (Section 15), so the database can be written while no user manager runs; a user timer would then miss writes unless lingering is on. A system timer needs no login, matches the coordinator unit, and its service runs as the owner, who can already run `docker exec` on `minicloud-postgres` (`AGENTS.md` section 9). Installing it needs `sudo` once (owner). [Proposed]
- The unit, its `User=` and paths are a **generic product feature** shipped as a template in `deployments/systemd/` (like `minicloud-worker.service`); the values filled in are **owner setup only**.
- **Before every migration** (`./bin/migrate`, a release upgrade) the owner runs the same backup by hand first: migrations are forward-only, so a dump is the only way back (ADR-0010) [Proposed; runbook step].

### 3.4 Where the copies go and how long they stay

[Proposed; placeholder counts]

| Copy | Location | Retention |
|---|---|---|
| Local | `~/minicloud-backups/` on Zorin, directory `0700`, files `0600` | **the last 7 days** (about 28 dumps) [Decided: owner, 2026-12-18], and never a dump missing from the sent list |
| Off-machine | `/srv/minicloud/archive/` on Mint, outside every share, filled by the mover from the drop box `incoming/` (Section 20.1), owner-only `0700` / `0600` | the mover's settings `--keep-days`, `--keep-weekly`, `--keep-min`, applied **on Mint**; owner's setup **7 days + 4 weekly**, never fewer than the newest 28 [Decided: owner, 2026-12-18, OD-60, OD-65] (Section 20.1) |
| Before a migration | `~/minicloud-backups/pre-migrate/` | kept until the owner deletes it [Proposed] |

Two separate rules [Proposed]:
- **On Zorin**, the backup script deletes a local dump only when it is older than 7 days **and** its name and checksum are in Zorin's sent list (Section 3.5 step 3.4). A dump that never reached Mint is kept, whatever its age (Section 3.5 step 7).
- **On Mint**, only the mover deletes, and only by its retention settings (Section 20.1). Zorin cannot delete anything in `archive/`.

Local copies protect against a damaged database or volume (a bad migration, `docker volume rm`, a corrupt page). They do not protect against losing the laptop's disk; the Mint copy does. Disk use is unknown until the first dump (Section 4.4).

### 3.5 Getting the copy to Mint over Samba, and when Mint is unreachable

Zorin writes only into a drop box: the Samba share `minicloud-incoming` on Mint, through its own Samba account `mcbackup`. A mover on Mint archives each dump where Zorin cannot reach it and runs retention there (Section 20.1). Below, "the share" means that drop box, and the Mint retention of Section 3.4 is the mover's, not Zorin's.

**Transport: the existing Samba/SMB service on Mint, over the home Wi-Fi in Kolkata and over Tailscale when away** [Decided: owner, 2026-12-18, OD-59]. [Proposed] How:

**Mounting, without a password in any script or command line.** Zorin gets two `/etc/fstab` entries for the **same** share, one per path, both mounted on demand by systemd (owner setup only, `sudo` once):

```text
//192.168.1.14/minicloud-incoming   /mnt/mint-lan  cifs  credentials=/etc/minicloud/smb-backup.cred,uid=neelesh,gid=neelesh,dir_mode=0700,file_mode=0600,cache=none,noauto,nofail,_netdev,x-systemd.automount,x-systemd.mount-timeout=15s,x-systemd.idle-timeout=10min  0 0
//100.86.149.114/minicloud-incoming /mnt/mint-ts   cifs  (same options)  0 0
```

- The Samba user name and password live only in `/etc/minicloud/smb-backup.cred` (`root:root`, `0600`), the format `mount.cifs(8)` reads through `credentials=`. The mount is done by systemd as root; the backup script never sees the password and never calls `mount` [Inferred: `mount.cifs(8)`, `systemd.mount(5)`]. `mount.cifs` is present on Zorin [Executed: `which`].
- The account is `mcbackup`, not the owner's own Samba account (Section 20.1). V3-5g records the share and account names in the run record, never the password.
- `cache=none` makes every read go to Mint instead of Zorin's page cache, so the read-back of step 3b checks the bytes Mint holds [Inferred: `mount.cifs(8)`, option `cache=`].
- `uid=`, `dir_mode=` and `file_mode=` only change what Zorin shows. **What protects the files on Mint is Mint's side** [Inferred: CIFS semantics]: the share's path `/srv/minicloud/incoming` belongs to the Unix account `mcbackup` (no shell) with the owner's group (`blazeee` on Mint) and mode `2770`, so the mover, running as the owner's account, can read and remove what Zorin wrote. The share has `valid users = mcbackup`, `create mask = 0640`, `directory mask = 2770`, `force group = blazeee` and no guest. `archive/` and `quarantine/` are outside every share (Section 20.1). V3-5g checks this on Mint, read-only (`ls -ld`, `testparm -s`) — **needs Mint**.

**Choosing the path (generic product feature).** The backup script reads an ordered list of copy destinations, `MINICLOUD_BACKUP_COPY_DIRS="/mnt/mint-lan /mnt/mint-ts"` (each is the root of the drop box), and uses the **first one that contains the marker file `.minicloud-backup-target`**. The owner creates the marker once in `/srv/minicloud/incoming` on Mint; the mover ignores it, because it does not match the dump name pattern. Without the marker, a failed mount would leave an empty local directory that looks writable, and dumps would silently land on Zorin's own disk. The script knows nothing about Wi-Fi or Tailscale: in Kolkata the first entry answers; in Durgapur the first times out after `x-systemd.mount-timeout` and the second answers. [Proposed]

**Steps** [Proposed]

1. The dump and checks complete locally first. The copy step runs after, and its failure never deletes or hides the local dump.
2. **What to send comes from Zorin's own sent list**, `~/minicloud-backups/sent.list` (`0600`): one line per delivered dump with its name, its SHA-256 and the UTC time of delivery. The copy step sends every local dump whose name is not in the list, oldest first, so a missed copy is caught up by the next run. It never lists or reads `incoming/` to decide: the mover empties `incoming/` every 10 minutes, so its contents say nothing about what Mint holds. A dump that is in the list is never sent again.
3. **Upload order, for each dump:**
   1. Write `<name>.dump` into the share. A leftover file of the same name from a crashed run is overwritten.
   2. Read it back through the mount and compare its SHA-256 with the local `.sha256`. On a mismatch, delete it from the share and fail this dump.
   3. Only then write the checksum as `<name>.dump.sha256.tmp` and rename it to `<name>.dump.sha256`.
   4. Append the dump's line to `sent.list` and flush it to disk. This is "off-machine OK".

   **Why this has no race with the mover:** the mover touches a dump only once its final `<name>.dump.sha256` exists (Section 20.1). Until step 3.3, the dump is invisible to the mover, so the read-back of step 3.2 always finds the file it just wrote. After step 3.3, Zorin reads nothing more from the share. The rename makes the checksum file appear whole, so the mover never reads half a checksum [Inferred: `rename(2)` on Mint's local filesystem is atomic, and Samba performs an SMB rename with it]. A half-written dump is never moved for the same reason.

   "Off-machine OK" means the verified bytes are on Mint's disk: in `incoming/` until the mover's next run, then in `archive/`. Losing the laptop no longer loses that dump. It does not prove that the mover archived it; a broken mover shows on Mint (`systemctl --failed`, the mover's journal), because Zorin cannot see `archive/` by design (Section 20.1).
4. **Crash between steps 3.3 and 3.4:** the next run sends the dump again. The mover then finds the same name with the same checksum in `archive/`, deletes the copy in `incoming/` and logs `already archived` (Section 20.1). A second send is therefore harmless.
5. **Sent list missing or unreadable:** the copy step does **not** send every local dump again, because a burst of 28 dumps would hit the mover's byte limit (Section 20.1). It sends only the newest dump, starts a new list, logs `sent list missing; older dumps not resent` at warning level, and exits non-zero once, so it shows in `systemctl --failed`. Older local dumps are then not in the list, so local pruning keeps them until the owner checks Mint's `archive/` and adds their lines by hand, or deletes them (runbook step).
6. **Retry:** a second timer, `minicloud-backup-copy.timer`, runs the copy step alone every hour (`Persistent=true`); it sends nothing when every local dump is in the sent list. So a copy missed because Mint or Tailscale was down is retried within an hour of the path coming back, not only at the next 6-hourly dump. [Proposed; placeholder interval]
7. **Mint or Tailscale unreachable:** every destination fails within its mount timeout. The local dump stays, the copy unit exits non-zero, and the journal records `offsite copy failed: no reachable destination` (no paths of secrets, no URLs, no credentials). Local pruning never deletes a dump that is not in the sent list, even past 7 days (Section 3.4). Dumps kept for that reason are named in the journal.
8. **Warning:** a failed copy unit shows in `systemctl --failed`. Once the newest line in the sent list is older than 24 hours, every run also logs `offsite copy stale since <UTC time>` at warning level. The owner checks with `systemctl list-timers 'minicloud-backup*'` and `journalctl -u minicloud-backup-copy -n 5`; the ops runbook (V3-5d) says so. A desktop notification is **owner setup only**, if wanted. [Proposed; placeholder 24 h]

### 3.6 What the dump contains, and how it is protected

[Decided: migrations `000001` to `000017`] A dump of `minicloud` contains every table: `jobs` (payloads), `results` (task output), `attempts` (lease token **hashes**), `api_clients` and `api_tokens` (token SHA-256 digests), `enrollment_tokens`, `node_credentials` (certificate fingerprints), `nodes`, `node_telemetry`, `workers`, `audit_events`, `job_events`. The digests cannot be turned back into tokens, but **a restored copy accepts every token that was live when it was dumped** [Inferred]. So:

- **Permissions: private files, owner-only, on both machines; no encryption** [Decided: owner, 2026-12-18, OD-60]. [Proposed] `umask 077`; directories `0700`, files `0600`; on Mint, enforced by the share and directory settings of Section 3.5, not by Zorin's mount options.
- Consequence [Inferred]: anyone with root on Mint, or with the owner's Samba password, can read job payloads and outputs in the dumps. The owner accepted this with OD-60.
- **Not in the dump** [Proposed]: the TLS files (`~/.config/minicloud-tls/` today, `/etc/minicloud/tls/` once the service of Section 15 is installed). `ca.key` is the root of trust, so it is not copied off the laptop by default. After a total loss of Zorin the owner makes a new CA and re-enrolls Mint, which the runbook already covers (Mint was re-enrolled after the revoke check of the 2026-12-18 run, `HEALTHY` again at 15:27:00, `docs/runs/2026-12-18-two-machine.md`; that run did not time re-enrollment on its own).

### 3.7 Integrity check

[Proposed] Every run, before the rename of Section 3.2:

1. `pg_dump` exit status 0 and a non-empty file.
2. `pg_restore --list` on the file succeeds (the archive's table of contents is readable), run inside the same container through `docker exec -i` with the file on stdin.
3. `sha256sum` written next to it.

This proves the file is a complete archive, not that it restores. Only the drill (Section 4) proves that, so the drill repeats on a schedule (Section 4.5).

## 4. Restore drill

### 4.1 Rules

[Proposed]

- **Never into the live database or the live container.** The drill restores into a separate, throwaway container that has no volume and no published port.
- The drill on the real `minicloud` dump is **owner-run** (Hard rule 12). Agents rehearse the same script with a dump of their own `minicloud_<agent>_test` database.
- No password on a command line: the throwaway container gets its password from an `--env-file` written `0600` into the drill directory, and the coordinator for step 6 reads its URL from that file into its environment.

### 4.2 Steps

[Proposed; V3-5b writes them as `scripts/restore-drill.sh` and a runbook]

1. **Start the clock.** Pick the dump: the newest on Mint (the disaster case) or local. Copy it to `~/minicloud-drill/<timestamp>/` (`0700`) and check its `.sha256`.
2. **Throwaway server:** `docker run -d --rm --name minicloud-restore-drill --env-file <drill>/pg.env --tmpfs /var/lib/postgresql/data postgres:16-alpine`. Same image tag as ADR-0009, already present, so no pull. `--tmpfs` means no volume to delete afterwards; `--rm` removes the container when stopped. No `-p`: nothing on the host or the LAN can reach it.
3. **Restore:** `docker exec -i minicloud-restore-drill pg_restore -U postgres -d postgres --create --exit-on-error < dump`. `--create` makes the database with the name stored in the dump.
4. **Prove the data** (before anything can change it), all with `docker exec ... psql` inside the drill container:
   - `SELECT max(version), count(*) FROM schema_migrations` equals the `schemaN` in the file name and the number of migration files in the checkout at that version (16 files today, `000015` unused, latest `17`).
   - Row counts of `jobs`, `attempts`, `results`, `job_events`, `api_clients`, `api_tokens`, `nodes`, `node_credentials`, `audit_events` are recorded, and the job counts by state are compared with the same query run on the live database **in the same snapshot as the dump** (the backup run writes these counts to a `.counts` file next to the dump, so the comparison needs no second access to the live database). [Amended, V3-5b-fix1] `backup-db.sh` reads the counts and runs `pg_dump --snapshot` inside one repeatable-read transaction (`pg_export_snapshot()`), so a job finishing during the backup cannot make a good dump fail the drill. The `.counts` file stays on machine 1: the copy to Mint sends only the `.dump` and `.sha256` (Section 20.1). For a dump from Mint's `archive/`, the drill runs with `--no-counts`: it skips only this comparison, prints the restored counts, and its PASS line says the counts were not compared.
   - `SELECT count(*) FROM jobs j WHERE NOT EXISTS (SELECT 1 FROM job_events e WHERE e.job_id = j.id)` is `0` (every job has its history).
5. **Prove the schema the code expects:** run `./bin/migrate` against the drill database; expected `Database is already up to date. 0 migrations applied.` For that and step 6 the drill publishes nothing either: the binaries run in a second throwaway container, or the drill container is started with `-p 127.0.0.1:5434:5432` [Proposed; placeholder port, free on machine 1: Executed `ss -ltn`]. V3-5b picks one and records why.
6. **Prove it serves:** start `./bin/coordinator` with `MINICLOUD_STORAGE_DRIVER=postgres`, `MINICLOUD_AUTH_MODE=off` and `MINICLOUD_HTTP_ADDR=127.0.0.1:18080` [Proposed; placeholder port] against the drill database; `curl` `/readyz` is 200 and the log shows `schema_version` (`cmd/coordinator/main.go:266`); start one local worker; `mc submit --task echo`; the job reaches `SUCCEEDED`. `off` is refused on any non-loopback address, so the drill coordinator can never be reached by Mint's worker.
   - The restored copy may contain queued jobs. The drill coordinator will assign them to the drill worker. That is harmless (in-process allowlisted tasks only, on a copy) and is why step 4 runs first.
7. **Stop the clock** at `SUCCEEDED`. Record: dump size, restore time, total time, counts, schema version, commit of the checkout.
8. **Clean up:** stop the coordinator and worker, `docker stop minicloud-restore-drill` (removes it, `--rm`, and its tmpfs), `rm -r` the drill directory (it holds a copy of owner data).

### 4.3 A real restore (not the drill)

[Proposed; amended in V3-5b-fix1] Same steps 1, 3 and 4, but into **a new database in the live container**: `createdb minicloud_restored_<date>` and `pg_restore -d minicloud_restored_<date>` (without `--create`), both through `docker exec`. Then, with the coordinator stopped, the damaged database is renamed to `minicloud_broken_<date>` and the restored one to `minicloud`, and the coordinator is started again; `MINICLOUD_DATABASE_URL` does not change. The damaged database is renamed, not dropped, until the owner decides (Hard rule 10). Why the names are swapped instead of pointing `MINICLOUD_DATABASE_URL` at `minicloud_restored_<date>`: `scripts/backup-db.sh` dumps the database named `minicloud` (its name guard accepts no `minicloud_restored_*` name and stays as it is), so the 6-hourly backups would otherwise go on dumping the damaged database. On a new disk or a new machine (`make db-up` made an empty `minicloud`) the same steps apply, with the empty database in place of the damaged one; the runbook is `docs/runbooks/restore.md` Part D. Workers reconnect by themselves; leases that were live at the dump time expire and are retried (at-least-once, ADR-0014).

### 4.4 Timing against the RTO

[Proposed] The drill measures and records: dump size, time to copy from Mint, `pg_restore` time, time to first `SUCCEEDED`. The result passes if the total is within the RTO (OD-57). No time is estimated here (ADR-0012 section 4): the database size is unknown, and an agent may not measure the owner database.

### 4.5 When the drill runs

[Proposed; placeholder] Once for the V3 gate (C8); then before every release tag that adds a migration, and at least every 3 months. A recorded drill is `docs/runs/<date>-restore-drill.md` in the format of `docs/runs/2026-12-18-two-machine.md`.

### 4.6 Gap G1: lost admin token after a restore

[Decided: code] `BootstrapAdmin` refuses when any enabled client holds `admin` (`internal/storage/postgres/auth.go:226`). If `~/.config/minicloud-tls/admin.tok` is lost together with the database, the restored database has an admin whose token nobody has, and bootstrap refuses. [Proposed] V3-5b documents the break-glass step: on the restored database, by the owner, disable that admin client with one `UPDATE api_clients SET disabled_at = now() WHERE ...` inside `psql`, then `coordinator admin bootstrap`. A code change (for example `admin bootstrap --replace` with local database access) is not proposed here; if wanted, it is a separate task.

## 5. Metrics (C9)

### 5.1 Endpoint and format

[Proposed]

- `GET /metrics` on the coordinator's existing listener, Prometheus text exposition format `0.0.4`.
- **Written with the standard library**, no `prometheus/client_golang`: a new dependency needs owner approval and an ADR (`AGENTS.md` section 1), and the series below need only counters, gauges and fixed-bucket histograms. A small `internal/metrics` package owns the registry; `tests/architecture` gains a rule that domain and storage do not import it (they report through interfaces) (AM-5).
- No new port, so no new firewall rule for the coordinator.
- Worker metrics are out of scope for V3-5 (the worker has no listener, ADR-0027 Section 2.1).

### 5.2 Series

[Proposed] Every label has a closed value set fixed in code. **Never a label:** job ID, attempt ID, worker ID, node ID, client name, token ID, IP address, URL path with IDs, image reference, error message, payload or output.

| Series | Type | Labels (closed set) |
|---|---|---|
| `minicloud_build_info` | gauge `1` | `version`, `go_version` |
| `minicloud_http_requests_total` | counter | `route` (the registered pattern, for example `GET /v1/jobs/{id}`, or `other`), `code` (status code) |
| `minicloud_http_request_duration_seconds` | histogram | `route` |
| `minicloud_auth_failures_total` | counter | `kind` (`token`, `cert`, `enroll`), `reason` (the fixed causes the auth middleware already logs) |
| `minicloud_rate_limited_total` | counter | `limit` (the ADR-0025 Section 8 limits) |
| `minicloud_address_limited_total` | counter | `reason` (`conns`, `banned`, `cap`: `MINICLOUD_MAX_CONNS` is full); added by V3-5k (Section 18.4) |
| `minicloud_limit_table_evictions_total` | counter | `kind` (`idle`, `expired_ban`, `active_ban`); added by V3-5k (Section 18.4) |
| `minicloud_jobs` | gauge | `state` (the nine job states) |
| `minicloud_workers` | gauge | `status` |
| `minicloud_job_submissions_total` | counter | `task_type` (allowlisted types only) |
| `minicloud_attempts_finished_total` | counter | `outcome` (the attempt end states) |
| `minicloud_leases_expired_total` | counter | none |
| `minicloud_assignment_pass_duration_seconds` | histogram | none |
| `minicloud_db_pool_conns` | gauge | `state` (`acquired`, `idle`, `constructing`, `total`, `max`) from `pgxpool.Stat` |
| `minicloud_db_pool_acquires_total` | counter | `result` (`ok`, `empty`, `canceled`) from `pgxpool.Stat` |
| `minicloud_db_pool_acquire_seconds_total` | counter | none (`AcquireDuration`) |
| `minicloud_db_pool_empty_acquire_wait_seconds_total` | counter | none (`EmptyAcquireWaitTime`) |
| `minicloud_db_query_duration_seconds` | histogram | `op` (the repository method name, a fixed list) |
| `minicloud_db_ping_duration_seconds` | gauge | none (last `/readyz`-style ping, taken by the collector) |
| `go_goroutines`, `go_memstats_heap_alloc_bytes`, `process_start_time_seconds` | gauge | none |

- `minicloud_jobs` and `minicloud_workers` need a database query. They are refreshed at most every 15 s and served from memory in between, so a scrape storm cannot load the database [Proposed; placeholder].
- Histogram buckets are fixed in code (for example 1 ms to 10 s) [Proposed; placeholder].
- A planned test (V3-5c) scrapes after a run with many distinct job, worker and client IDs and asserts the number of series stays under a fixed bound; another submits a payload and output with a sentinel and a token, and asserts neither appears in `/metrics` (planned tests).

### 5.3 Who may scrape

[Proposed]

| Mode | Rule |
|---|---|
| `off` | Open, like every other route; the coordinator is loopback-only in `off` (OD-40 A), so only the local machine can scrape. |
| `on` | Bearer token with a new scope **`metrics:read`** (`admin` implies it, as for every scope). A node certificate gets 403. Unauthenticated gets 401. Not open like `/healthz`: counts of jobs, auth failures and rate limits tell an attacker how the cluster is used. |

- The scraper's token is created with `mc admin client create prometheus --scopes metrics:read` and `mc admin token create`, stored in a `0600` file; Prometheus reads it with `authorization.credentials_file` and trusts `ca.crt` with `tls_config.ca_file` [Inferred: Prometheus scrape configuration]. The scope is code only: `api_clients.scopes` is a `TEXT[]` with no check constraint (`internal/storage/postgres/migrations/000013_api_clients_tokens.sql`), so no migration [Decided: code].
- The token is subject to the normal per-client rate limit (ADR-0025 Section 8); a 15 s to 60 s scrape interval is far below it [Inferred].
- Firewall: Prometheus on Mint scrapes the existing port `8443`; the rules are in Section 14.4. No new port on Zorin.

### 5.4 Whether to run a Prometheus server

**One Prometheus, on Mint** [Decided: owner, 2026-12-18, OD-61]. Design in Section 16.

## 6. Operations docs

[Proposed]

- A new docs/runbooks/README.md (planned): an index of runbooks, one line each: remote worker, rootless Docker for `mcworker`, coordinator start and stop (new), backup (new), restore and drill (new), metrics scrape (new), release (pointer to `docs/release/RELEASE_CHECKLIST.md`).
- A new docs/runbooks/coordinator.md (planned): start (load `coordinator.env`, run `./bin/coordinator`), check (`/readyz`, `mc workers`), stop (Ctrl-C in its terminal; SIGTERM drains as today), upgrade (backup by hand, `./bin/migrate`, restart, ADR-0026 drain for workers), and what to do when Zorin was asleep (workers reconnect; ADR-0027 T6b passed).
- **The coordinator starts automatically under systemd on Zorin, like the Mint worker** [Decided: owner, 2026-12-18, OD-62]. Design in Section 15. Until V3-5g installs it, it stays started by hand [Decided: run record]. The coordinator runbook then covers both: `systemctl status/stop/start minicloud-coordinator`, and "stop the service before starting by hand", because both would use port `8443`.

## 7. Reproducible release from a clean checkout

### 7.1 What "reproducible" means here

[Proposed]

- **Same commit + same Go version (`go1.27.4`, ADR-0009) + same `GOOS`/`GOARCH` ⇒ byte-identical binaries and tarball**, whatever the path of the checkout, the user name, or the time of the build.
- The means already exist in the release checklist [Decided: `docs/release/RELEASE_CHECKLIST.md`]: `-trimpath` (no build path in the binary), `CGO_ENABLED=0` (no host C toolchain), `-X .../internal/version.Version=<tag>` (version from the tag, not from `git describe`), and a deterministic tarball (`SOURCE_DATE_EPOCH` from the commit time, sorted entries, owner `0`, `gzip -n`).
- Go also stamps `vcs.revision`, `vcs.time` and `vcs.modified` into the binary [Inferred: Go build info]. They depend only on the commit, and `vcs.modified=true` marks a dirty tree: a release from a dirty tree is refused.
- Not in scope: reproducing with a different Go version, or across architectures.

### 7.2 How it is checked

[Proposed; V3-5e]

- `make release TAG=vX.Y.Z` runs the checklist's build and tarball steps into `dist/` outside the source tree and refuses a dirty tree, a missing tag, `HEAD != TAG`, or any tag Go cannot stamp as the module version (e.g. `v2+` tags without a `/vN` module path in `go.mod`, which fall back to differing pseudo-versions in full vs `--depth 1` clones).
- `make verify-release TAG=vX.Y.Z`: two `git clone` copies of the tag into two **different** paths, `make release` in each, then `cmp` of every binary and of the two tarball SHA-256 sums, plus comparison against the current tree's `make release` output (when `HEAD == TAG`) and `$(DIST_DIR)/SHA256SUMS.txt` (when present). Different paths prove `-trimpath`; a later run on another day proves the time does not leak.
- A recorded run of `verify-release` on the next tag is the evidence (planned).
- `make build` and `make build-worker-static` stay the fast development builds. Both gain `-trimpath` so their binaries also carry no home path [Proposed]; `make build`'s `git describe` version stays (development builds should show `-dirty`).

### 7.3 Exit criterion: setup from the README

[Proposed] A new README section "From a clean checkout" lists exactly, and V3-5e runs it in a fresh `git clone` into a new directory on machine 1, recording the output:

1. Requirements: Go `1.27.4` (`make go-version` checks it), Docker with Compose, GNU make, `git`.
2. `cp .env.example .env` and set `POSTGRES_PASSWORD` (the file is ignored by git).
3. `make db-up`, `make build`, `set -a; . ./.env; set +a`, `./bin/migrate`.
4. `make demo` and a PostgreSQL-backed `echo` job (`MINICLOUD_STORAGE_DRIVER=postgres`).
5. `make gate`.

[Amended, V3-5e-fix1] The clean-clone run must not touch the owner's `minicloud-postgres` container (`AGENTS.md` section 5): `deployments/docker-compose.yml` accepts `MINICLOUD_PG_CONTAINER`, `MINICLOUD_PG_VOLUME`, and `MINICLOUD_PG_PORT` (defaulting to `minicloud-postgres`, `minicloud_pgdata`, and `${POSTGRES_PORT:-5433}`), and the README warns to either skip `make db-up` or set those three settings plus `COMPOSE_PROJECT_NAME` when `minicloud-postgres` already exists on the machine. V3-5e records the clean-clone run and verifies `docker compose config` / `--dry-run` without touching the shared container.

## 8. Slices

| Slice | Content | Needs owner / Mint | Depends on |
|---|---|---|---|
| V3-5a | `scripts/backup-db.sh` (Sections 3.2 to 3.7: dump, checks, ordered copy destinations with marker file, sent list, upload order with the checksum written last, 7-day local retention gated by the sent list), `deployments/systemd/minicloud-backup.{service,timer}` and `minicloud-backup-copy.{service,timer}` as templates, runbook part (including the CIFS `fstab` lines and credentials file as owner setup); tests against the agent's own test database and local temporary directories standing in for the mounts: name guard refuses other names, failed dump leaves no final file, `pg_restore --list` check, retention keeps dumps missing from the sent list, the copy step never reads `incoming/` to choose what to send, the checksum file appears only after the read-back, a missing sent list sends only the newest dump, a destination without the marker is skipped, the second destination is used when the first is missing, no reachable destination does not fail the local dump | none (OD-58 to OD-60 answered); no Mint to write it | — |
| V3-5b | `scripts/restore-drill.sh` and the restore runbook (Section 4), G1 break-glass step; rehearsal on a dump of the agent's own test database, recorded | none (RTO 1 h decided) | V3-5a |
| V3-5c | `/metrics` (Section 5): `internal/metrics`, series, `metrics:read`, pool and query timing, cardinality and leak tests, mutation proofs | none | — |
| V3-5d | Runbook index, coordinator runbook, `deployments/systemd/minicloud-coordinator.service` and local worker unit templates (Sections 15, 19), metrics runbook with an example Prometheus scrape configuration for Mint (Section 16), two-place network runbook (Section 14) with each step marked generic or owner setup | answer to OD-63 for the Mint `/etc/hosts` step | V3-5c |
| V3-5e | `make release`, `make verify-release`, `make build -trimpath`, README "From a clean checkout", recorded clean-clone run | none | — |
| V3-5f | **Owner run:** install the backup timers, first copy to Mint, the restore drill on the real dump timed against the RTO, recorded in `docs/runs/<date>-restore-drill.md`; ADR build record, AM-n | **yes, owner and Mint** | V3-5a, V3-5b merged; V3-5g Kolkata part (the CIFS mounts) |
| V3-5g | **Owner run, two places:** in Kolkata: reissue the server certificate, coordinator bind `0.0.0.0:8443`, `ufw` rules per interface, Tailscale firewall check, Mint `/etc/hosts` per OD-63, CIFS mounts and marker file, coordinator service, Prometheus on Mint; local worker `zorin-1` enrolled and started with the coordinator (Section 19); prove a job reaches `SUCCEEDED` and Prometheus shows `up == 1`, then turn Wi-Fi off and prove a job still succeeds on `zorin-1` (Section 19.2). In Durgapur, on the next trip: Zorin boots with no file edited, the coordinator starts, Mint's worker is `HEALTHY` again over Tailscale, a job succeeds, a backup copy lands through `/mnt/mint-ts`. Recorded in `docs/runs/<date>-two-places.md` | **yes, owner and Mint; Durgapur part needs the trip** | V3-5a, V3-5c, V3-5d, V3-5i, V3-5j merged |

| V3-5h1 | RA-1 several listen addresses (`internal/config`, `internal/api`, `cmd/coordinator`, `docs/configuration.md`), RA-2 remote-access runbook, RA-4/RA-5 runbook notes, RA-1 part of AM-13 | none | — |
| V3-5h2 | RA-6 ordered coordinator URLs in the worker and `mc` (`internal/worker`, `cmd/mc`), RA-6 part of AM-13 | none | — |
| V3-5k | RA-3 per-address limits (Section 18.4): settings and their validation, the limit at accept, the failure counter and ban, allowlist, IPv6 prefix, table bound, metric, runbook "choosing the limits"; tests of Section 18.4 with mutation proofs; audit by Gemini | none | V3-5c (metric) |

| V3-5i | `audit:read` scope, `after_id` oldest-first on `GET /v1/admin/audit`, `mc admin audit --after-id --json`, the Mint puller with its anchor check and `--reset-cursor`, its unit template and runbook part (Section 20.2); tests and mutation proofs | none | — |

| V3-5j | `worker distrust` (Section 21): `cmd/worker`, `internal/worker` (startup check, once-per-second marker check, exit 78, refuse enroll against a distrusted CA), `RestartPreventExitStatus=78` in the worker unit templates, runbook; tests of Section 21.5 with mutation proofs | Mint for the owner check only (V3-5g) | — |

V3-5a also builds the Mint mover with its tests (Section 20.1): it ignores a dump without its final checksum file, no overwrite, `already archived` for a second send with the same checksum, quarantine for a different one, never-newest-28, byte limit, and V3-5d also writes the "coordinator compromised" runbook with its revoke-everything SQL, tested against an agent test database (Section 20.4). V3-5g installs the drop box, the mover, the puller and the `minicloud` account.

V3-5a, V3-5c, V3-5e, V3-5h and V3-5i can run in parallel. **Gate (V3-5 exit and the C8 part of the V3 gate):** V3-5f's recorded drill within the RTO, V3-5c merged with its tests, the V3-5e clean-clone run recorded, the Kolkata part of V3-5g recorded, V3-5h, V3-5i, V3-5j and V3-5k merged (owner requirements, Sections 18, 20 and 21; not part of the C8 condition). The Durgapur part of V3-5g is recorded when the owner next travels; it is not a gate condition, because a gate must not wait for a trip [Proposed].

## 9. Security review of this design

[Proposed unless labelled]

| Threat | Design answer |
|---|---|
| Password in `ps`, shell history or a script | Backup and drill use `docker exec` and the container socket; the drill's own password is in a `0600` env file (Sections 3.2, 4.1). |
| Dump read by another local account (for example `mcworker`) | `umask 077`, `0700` directories, `0600` files (Section 3.6). |
| Dump read on Mint by another household account or a share | Owner-only `0700`/`0600` on Mint, share with no guest, checked in V3-5g; no encryption by owner choice (OD-60). |
| Restored copy reachable on the LAN while it accepts live tokens | Drill container has no published port, or only `127.0.0.1`; drill coordinator in `off` is loopback-only (Section 4.2). |
| Drill overwrites the live database | Separate container on tmpfs; a real restore goes into a new database name (Sections 4.1, 4.3). |
| Agent reads owner data | Owner-run steps only; agents test with `minicloud_<agent>_test` (Hard rule 12). |
| `/metrics` leaks IDs, payloads, tokens, or grows without bound | Closed label sets, no ID labels, cached DB counts, planned cardinality and leak tests (Section 5.2). |
| Unauthenticated scrape in `on` | `metrics:read` token required (Section 5.3). |
| Samba password in a script, a unit or `ps` | Only in `/etc/minicloud/smb-backup.cred` (`root`, `0600`), read by `mount.cifs` through `credentials=`; the script only uses mounted paths (Section 3.5). |
| Failed mount makes dumps land on Zorin's disk while the run reports "off-machine OK" | Marker file `.minicloud-backup-target` required in the destination (Section 3.5). |
| Coordinator on `0.0.0.0` is served on a foreign network in Durgapur, and on global IPv6 | `ufw` default deny for IPv4 and IPv6 (`IPV6=yes`), allow rules only per interface and source; mTLS and tokens on every route but health (ADR-0025). A device on a foreign `192.168.1.0/24` that holds `192.168.1.14` passes `ufw` and still meets mTLS and tokens (Section 14.4, disclosed). |
| Tailscale's own firewall rules accept tailnet traffic before `ufw` | Not verified; V3-5g checks the `ts-input` chain read-only. If it accepts all `tailscale0` traffic, every device on the owner's tailnet reaches `8443` (and any other port) on Zorin; the answer is a Tailscale access rule (owner setup) plus mTLS and tokens (Section 14.4). |
| `metrics:read` token stolen from Mint | Read-only counts; revocable with `mc admin token revoke`; file `0600` owned by the Prometheus account (Section 16). |
| A developer leaves or loses a laptop | `mc admin client revoke` ends every token of that person; `mc admin node revoke` ends their worker (Section 18.1); runbook RA-2. |
| Several listen addresses widen exposure by mistake | RA-1 refuses unbindable or duplicate entries and keeps `off` loopback-only for every entry (Section 18.2). |
| Coordinator on a public address is starved by one internet host | Per-address connection limit and ban, set per deployment (Section 18.4, V3-5k). Still disclosed: many attacking addresses (a botnet) or an attacker behind the same carrier NAT as a developer are not stopped by per-address limits. |
| A developer's worker sees other people's payloads | Known limit RA-4: approve such a worker only for people who may see every job. |
| Hacked Zorin deletes or overwrites the Mint backups | Drop box: Zorin writes only to `incoming/`; the archive is in no share; the mover never overwrites and never prunes the newest 28 (Section 20.1). |
| Hacked Zorin erases its own audit trail | Mint pulls audit events every 5 min with `audit:read`; Zorin holds no credential for that copy (Section 20.2). |
| A restore or a deleted row makes the puller skip events silently | Anchor check before every pull; the puller stops and alerts until the owner resets its cursor, and a reset starts a new file (Sections 20.2, 20.4 step 10). |
| A flood of addresses fills the limit table with bans and locks out the owner's workers | Exempt addresses and loopback never enter the table or the global cap; a full table evicts the ban that ends soonest (Section 18.4). |
| Bug in the coordinator gives root through `docker` | Coordinator under `minicloud`, not in `docker` (Section 20.3). |
| Stolen laptop | No disk encryption today (Section 20.6); LUKS at the next reinstall. |
| Hacked coordinator keeps commanding workers after the owner notices | `worker distrust` on each worker: no further request to that coordinator, no restart, old CA refused forever (Section 21). |
| `worker distrust` itself misused by someone with a shell on Mint | That person can already stop the worker; the effect is one re-enrollment (Section 21.4). |
| Prometheus UI on Mint has no login | Bound to Mint's Tailscale address only, not the Wi-Fi; readable by the owner's tailnet devices (Section 16, disclosed). |

Not covered: ransomware or a mistake that deletes both copies at once (no offline or write-once copy); the owner chose no encryption and no offline copy (OD-60).

## 10. Consequences

- Positive: the owner's 6 h RPO is met with one tool already present (`pg_dump` in the pinned image), no server change, and no new Go dependency; the drill gives the V3 gate a recorded result; operators get pool and database latency for the C4/C5 work.
- Negative: more owner-run setup (timers, CIFS mounts, firewall rules per interface, Tailscale check, Prometheus on Mint, the drill); the coordinator now listens on all addresses and relies on `ufw` plus mTLS and tokens on foreign networks; a lost `ca.key` means re-enrolling every worker; hand-written exposition code instead of the standard Prometheus library.
- Two places with "home Wi-Fi at home, Tailscale away" cost more than "Tailscale always" (Section 14.6); OD-63 puts that back to the owner.

## 11. Proposed amendments (not applied here)

| ID | Document | Change | Slice |
|---|---|---|---|
| AM-1 | `docs/post-v1/ROADMAP.md` V3-5 row | "blocked until OD-26 is answered" → "RPO 6 h (OD-26), RTO per OD-57" | V3-5f |
| AM-2 | ADR-0025 Section 7.1 | Add scope `metrics:read` | V3-5c |
| AM-3 | `docs/protocol.md`, `docs/configuration.md` | `GET /metrics`, its auth rule and series | V3-5c |
| AM-4 | `docs/security/threat-model.md`, `docs/security/test-plan.md` | Backup copies, restored copies, `/metrics` rows | V3-5a, V3-5c |
| AM-5 | `tests/architecture/boundaries_test.go` | `internal/metrics` import rule | V3-5c |
| AM-6 | `docs/release/RELEASE_CHECKLIST.md` | Use `make release` and `make verify-release` | V3-5e |
| AM-7 | `README.md` | "From a clean checkout" | V3-5e |
| AM-8 | `docs/PROJECT_STATE.md`, `docs/roadmap.md` | V3-5 progress | each slice |
| AM-9 | ADR-0027 Section 3.2 | "Bind to the one address machine 2 uses, not `0.0.0.0`" → "bind `0.0.0.0:8443` in `on` mode; `ufw` allows only per interface and source" (Section 14.1), with the reason: one address cannot exist in both places | V3-5d |
| AM-10 | ADR-0027 Section 3.3, Section 1, Section 9 | Tailscale is now used as the second path, not only "kept for comparison"; record the Tailscale facts; the loopback URL for a machine 1 worker, rejected there because of the LAN-only bind, is now used (Section 19) | V3-5d |
| AM-11 | `docs/runbooks/remote-worker.md` | Steps 4 (certificate names), 6 (`ufw` rules per interface), 3 (`mc.env` to `https://127.0.0.1:8443`), 12 (Mint `/etc/hosts` per OD-63), and the "LAN IP changed" row | V3-5d |
| AM-13 | ADR-0025 Section 3.5, `docs/configuration.md` | Remote developer access over a VPN or a public address is supported through RA-1 and the runbook; `MINICLOUD_HTTP_ADDR` list syntax | V3-5h |
| AM-14 | ADR-0025 Section 7.1, `docs/protocol.md` | Scope `audit:read`; `after_id` on `GET /v1/admin/audit` | V3-5i |
| AM-15 | `docs/security/threat-model.md` | "Coordinator machine compromised" row: drop box, audit pull, recovery runbook | V3-5d |
| AM-16 | ADR-0025 Section 8.3, `docs/configuration.md` | Replace "no per-IP failure limit in V3-2" with the per-address settings of Section 18.4; the global cap accepts first, exempts listed addresses and closes a non-exempt connection when full | V3-5k |
| AM-12 | `deployments/systemd/minicloud-worker.service` | none needed: it already uses `https://mc-coord:8443` (recorded so nobody adds a Tailscale address to it) | — |

## 12. Owner questions

OD-57 to OD-66 were answered on 2026-12-18 [Decided: owner, 2026-12-18]; the answer is the first line of each, and the options are kept as the record of what was asked.

### OD-57: How fast must a restore be (RTO)?

**Answered: back within 1 hour** (option A).

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | 1 hour, Zorin still works (only the database is lost or damaged) | A bad migration at 14:00; by 15:00 the coordinator runs on the 12:00 dump. |
| B | 4 hours, same scope | Same, but you may finish it after dinner. |
| C | 1 hour for the database case, and a separate, longer target (for example 1 day) when Zorin's disk is lost | The disk dies; the next day you reinstall, clone, `make db-up`, restore from Mint and re-enroll Mint's worker. |

### OD-58: Who runs the 6-hourly backup?

**Answered: automatic, with catch-up after Zorin was off or asleep.** Built as a systemd system timer with `Persistent=true` whose service runs as the owner (Section 3.3): option A's catch-up, as a system unit because the coordinator now runs without a login.

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | A systemd **user** timer on Zorin with `Persistent=true` | `systemctl --user enable --now minicloud-backup.timer`; a 06:00 slot missed while the lid was shut runs right after you open it. |
| B | `anacron`/`cron` on Zorin | A crontab line `0 */6 * * *`; plain cron does not catch up missed runs, so add anacron (needs `sudo`). |
| C | Mint pulls on its own timer | Mint's timer runs `ssh zorin backup-db.sh` every hour and keeps the newest; Zorin's SSH server and the `ufw` rule for port 22 from `192.168.1.14` already exist, but Mint then holds a key that can run a command on Zorin. |

### OD-59: How do copies reach Mint?

**Answered: the existing Samba/SMB shared folder, over the home Wi-Fi in Kolkata and over Tailscale when away** (option B, Section 3.5).

Today's way to put files on Mint is unknown; the 2026-12-18 run copied files with `scp` run **on Mint**, which used Zorin's SSH server.

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | Zorin pushes over SSH to an SSH server on Mint, with a key limited to one directory | `rsync -a ~/minicloud-backups/ mint:minicloud-backups/`; Mint's `authorized_keys` line starts with `restrict,command="rrsync ~/minicloud-backups"`. Needs `openssh-server` on Mint if it is not there. |
| B | A Samba or NFS share on Mint, mounted on Zorin | Mint's file server already shares `/srv/backup`; Zorin mounts it and the script copies into `minicloud/`. Anyone who can read the share can read the dumps. |
| C | Mint pulls from Zorin over SSH (no new server on Mint) | Mint runs `rsync zorin:minicloud-backups/ ...` hourly with a key limited to that directory on Zorin; works only while Zorin is awake and home, which is also when new dumps appear. |
| D | No automatic off-machine copy | You copy to a USB disk by hand; the 6 h RPO then holds only against database damage, not disk loss. |

### OD-60: Encrypt the copy on Mint?

**Answered: no encryption, private files (owner-only permissions)** (option A); retention the last 7 days.

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | No encryption; owner-only `0700`/`0600` on Mint | Mint is your own server, at home; anyone with root on Mint could read job payloads and outputs. |
| B | Encrypt with `gpg --symmetric` before copying; passphrase kept **outside** Zorin too | `gpg` is already on Zorin. The passphrase lives in your password manager; if it exists only on Zorin, a lost Zorin makes every copy useless. |
| C | B, plus one extra offline copy now and then | Once a month, copy the newest encrypted dump to a USB disk kept unplugged. |

### OD-61: Run a Prometheus server?

**Answered: one Prometheus, on Mint** (option C), scraping Zorin; graphs viewed from Zorin over Tailscale (Section 16).

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | Endpoint only; read it with `curl` when needed | `curl --cacert ca.crt -H "Authorization: Bearer $(cat metrics.tok)" https://192.168.1.25:8443/metrics \| grep db_pool`. No new software, no history. |
| B | Prometheus on Zorin | Installed from the distribution package, UI bound to `127.0.0.1:9090`, scrapes every 30 s; history only while Zorin is on; no `ufw` change (the scrape from Zorin to its own address goes over the loopback interface, which `ufw` allows by default [Inferred]). |
| C | Prometheus on Mint | Mint is always on, so gaps when Zorin sleeps show as `up == 0`; uses the existing `8443` rule from `192.168.1.14`; Mint stores a `metrics:read` token. |

### OD-62: Should the coordinator become a systemd service on Zorin?

**Answered: it starts automatically under systemd, like the Mint worker** (option C: a system service under its own account `minicloud`, not in `docker`, with its files in `/etc/minicloud/`; Sections 15 and 20.3). A local worker `zorin-1` starts with it (Section 19.1).

| Option | Meaning | Example |
|---|---|---|
| **A (recommended for V3-5)** | Stay started by hand | You open a terminal, load `coordinator.env`, run `./bin/coordinator`; the runbook (V3-5d) documents it. |
| B | systemd **user** service | Starts when you log in, restarts on a crash; `journalctl --user -u minicloud-coordinator` shows logs. |
| C | system service under its own account | Starts at boot without a login, like Mint's worker (`deployments/systemd/minicloud-worker.service`); needs `sudo`, a new account, and the TLS files and `.env` moved where that account can read them. |

### OD-63: How does Mint find Zorin in each place?

**Answered: both ways, home Wi-Fi at home and Tailscale away, kept for reliability** (option A now; when RA-6 ships, the owner may switch Mint to its address list, which also survives F3). The owner reaffirmed this after seeing the cost table in Section 14.6.

The owner chose "home Wi-Fi at home, Tailscale away" over "Tailscale always". Section 14.6 shows that "both" costs more and has more ways to fail. This question asks the owner to confirm it now that the cost is known. Every option keeps the worker setting `MINICLOUD_COORDINATOR_URL=https://mc-coord:8443` and puts no Tailscale logic into Go code.

| Option | Meaning | Example |
|---|---|---|
| **A (recommended, keeps your choice)** | Two lines for `mc-coord` in Mint's `/etc/hosts`, home address first. Go tries them in that order | `192.168.1.25 mc-coord` then `100.80.20.31 mc-coord`. At home the worker uses the Wi-Fi. In Durgapur the first try fails within a few seconds and the worker uses Tailscale. If Tailscale is down at home, the worker still works. Needs the check in V3-5g that the order holds on Mint. |
| B | Tailscale always | One line, `100.80.20.31 mc-coord`. The same in both places, nothing to switch. Fewer changes. But if Tailscale is down or logged out, the worker is offline even when both machines sit on the same Wi-Fi. |
| C | A generic worker setting with a list of coordinator URLs, tried in order | `MINICLOUD_COORDINATOR_URLS=https://mc-coord-lan:8443,https://mc-coord-ts:8443`. This is new Go code in the worker with its own tests and audit. Only worth it if A's check fails and you still want "both". |

### OD-64: How safe must a public address be before it is supported?

**Answered: B, with limits the company controls.** Per-address connection limits and a ban after failed logins become settings with documented defaults, `0` turns each off, and there is an allowlist (Section 18.4, slice V3-5k). Owner's reasoning: many workers or developers can share one public address (office NAT, carrier NAT), so no single number fits every deployment.

Remote developers can reach the coordinator through a VPN or through a public address (Section 18.3). A VPN keeps strangers out before they reach MiniCloud. A public address lets anyone on the internet open connections. Tokens stop them from doing anything, but one host can still hold every connection slot and lock everyone out (RA-3).

| Option | Meaning | Example |
|---|---|---|
| **A (recommended for V3-5)** | Support both routes. The runbook recommends a VPN, and lists the public-address limits plainly | A company puts it behind its WireGuard VPN. A company that opens port `8443` to the internet reads that one host can slow everyone down, and accepts it. No new code. |
| B | Before public use is supported, add per-address limits: open connections per source address and failed logins per source address | A later slice adds `MINICLOUD_MAX_CONNS_PER_IP=16` and a short ban after many 401s. New Go code, tests and an audit. |
| C | Public only behind a reverse proxy the company runs | The company's nginx or Caddy on the public address forwards to the coordinator on the office LAN. MiniCloud documents it but adds no code; the proxy sets the limits. |

### OD-65: Keep some backups longer than 7 days?

**Answered: retention is a setting, not one fixed rule.** Days of every dump plus a number of weekly dumps, with "never fewer than the newest N" kept, run on Mint (Section 20.1). Examples: a cheap company `7 days, 0 weekly`; a careful one `7 days + 8 weekly`. **Owner's own setup: 7 days + 4 weekly.** Disk cost is not estimated here: the restore drill records the real dump size, so the owner sees the cost.

With 7 days only, an attack noticed after more than 7 days leaves no dump from before it (Section 20.1).

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | 7 days of every dump, plus the first dump of each week for 8 weeks, on Mint | You notice something odd on day 20; the dump from the start of week 2 is still there. Disk use about 7 + 8 dumps' worth more than today. |
| B | Keep only 7 days, as decided | Simplest. A late-noticed attack means restoring a dump that may already contain the attacker's changes. |
| C | A plus one dump per month kept by hand on a USB disk | Once a month, copy one dump from Mint's `archive/` to a disk you then unplug. |

### OD-66: Recovery time after a hacked coordinator?

**Answered: A, and as a principle.** The recovery time after a compromise is each company's own choice: some restart the same day, some stay down for days to investigate. MiniCloud supplies the tools (runbook, scripts, append-only backups, the audit copy, `worker distrust`) and enforces no time. **Owner's own target: "same day" for a compromise; 1 hour stays for plain database loss.** Owner principle: *"the coordinator controls the workers, but the user must control the coordinator."*

The 1-hour RTO cannot cover a rebuild of Zorin: the placeholder estimate is 3 to 6 hours (Section 20.5).

| Option | Meaning | Example |
|---|---|---|
| **A (recommended)** | Keep 1 hour for database loss; set "same day" (for example 8 hours) for a compromise | Attack found at 10:00; by 18:00 Zorin is rebuilt, restored, with a new CA and Mint re-enrolled. |
| B | Same, with a tighter 4 hours, and rehearse it once on a spare disk or a virtual machine | Needs the rehearsal to show 4 hours is reachable. |
| C | Aim for 1 hour by keeping a ready standby (a second disk or machine with the OS, Docker and Go already installed) | You swap in the standby and only restore, new CA and re-enroll. Costs a second disk or machine kept up to date. |

## 13. What this ADR could not decide

- The database size, dump time and restore time: unknown until the first owner dump and drill (Hard rule 12 forbids an agent from measuring `minicloud`).
- The name of the owner's Samba share, its account, and its settings on Mint (`create mask`, guest access): owner input, checked read-only in V3-5g (needs Mint).
- Whether Tailscale's firewall rules on Zorin accept all `tailscale0` traffic before `ufw`: checked read-only in V3-5g (`sudo iptables -S ts-input`, owner).
- Whether the Mint worker really tries the `/etc/hosts` addresses in file order, and how long the first try takes when Zorin is away: confirmed by reading the Go source (Section 14.3), not run; V3-5g runs it.
- Zorin's Tailscale MagicDNS name: not needed by the design (the worker uses `mc-coord`); it is added to the certificate only if the owner wants to use it from other devices.

## 14. Network in both places (amends ADR-0027 Sections 3.2 and 3.3: AM-9, AM-10)

**The requirement:** Zorin works in Kolkata and Durgapur, and Mint stays in Kolkata. The worker and the coordinator use the home Wi-Fi when both are at home, and Tailscale when Zorin is away [Decided: owner, 2026-12-18]. Zorin must start in either place **without editing a file**. **No Go code may contain Tailscale-specific or owner-specific logic** [Decided: owner, 2026-12-18]. Section 17 marks each item below as generic or owner setup.

**The problem today** [Decided: run record, runbook Step 3]: `MINICLOUD_HTTP_ADDR=192.168.1.25:8443`. In Durgapur, Zorin does not have that address, so the coordinator fails to start there. Mint's `mc-coord` points only at `192.168.1.25`, so Mint could not reach Zorin there anyway.

### 14.1 Coordinator bind address: `0.0.0.0:8443`

[Proposed] `MINICLOUD_HTTP_ADDR=0.0.0.0:8443`, the same in both places.

- Already supported: `on` mode accepts any address (`internal/config/config.go:496-503`), and real binaries have run with `on` on `0.0.0.0` (ADR-0027 Section 1, `TestEnrollE2E_RealBinariesPostgres`). **No Go change** [Decided: code].
- Go listens on `[::]` dual-stack for a wildcard address, so the coordinator is served on every IPv4 **and IPv6** address of Zorin, including the global IPv6 addresses on `wlo1` [Decided: go1.27.4 `net/ipsock_posix.go:148-150`, code reading; Executed: `ip -br addr` shows global IPv6 on `wlo1`]. The firewall must therefore cover IPv6 too (Section 14.4).
- The unit needs no wait for an address: binding a wildcard address works before Wi-Fi or Tailscale is up, which suits a boot-time service (Section 15) [Inferred].
- This reverses ADR-0027 Section 3.2, which bound one address so that the port was not served on other networks. That protection moves to `ufw` plus mTLS and tokens (Section 14.4). AM-9 records the change.
- **Several listen addresses** (RA-1, Section 18.2) are a generic product feature in this ADR, for servers with fixed addresses. They do not solve the laptop case: in Durgapur `192.168.1.25` does not exist, and RA-1 refuses to start when a listed address cannot bind (no silent skipping). So the owner's laptop keeps the wildcard [Proposed].
- `coordinator ca --force` checks the port with `net.Listen` on `MINICLOUD_HTTP_ADDR` (`cmd/coordinator/ca.go:96-103`). With `0.0.0.0:8443` it still sees a running coordinator (`EADDRINUSE`) [Inferred].

### 14.2 Server certificate names

[Proposed] Reissue once (owner, runbook Step 4 with `--force`, coordinator stopped):

```bash
./bin/coordinator ca issue-server --host mc-coord --host 192.168.1.25 --host 100.80.20.31 --host 127.0.0.1 --force
```

- Several `--host` values are an existing generic product feature (runbook Step 4 already uses three) [Decided: runbook].
- `mc-coord` is the name the worker and Prometheus use in both places (Section 14.3), so it carries the design. The two addresses allow a direct `https://<ip>:8443` for checks with `curl`.
- Zorin's MagicDNS name is optional. Add it only if the owner wants to reach the coordinator by that name from other devices (Section 13).
- Workers need no change after a reissue: they trust the CA, not the server certificate (ADR-0027 Section 3.3).

### 14.3 How Mint reaches the right address

[Proposed; OD-63] Mint keeps its one `MINICLOUD_COORDINATOR_URL=https://mc-coord:8443` (the unit file is unchanged, AM-12). Only what `mc-coord` resolves to changes, in Mint's `/etc/hosts` (owner setup only, `sudo` once):

```text
192.168.1.25    mc-coord
100.80.20.31    mc-coord
```

Why this gives "Wi-Fi first, then Tailscale" with no MiniCloud code:

- The worker is a static `CGO_ENABLED=0` build (runbook Step 9, `Makefile:21`), so it uses Go's own resolver, which reads `/etc/hosts` (runbook Step 12) [Decided: runbook].
- Go returns every address listed for the name and sorts them by RFC 6724 with a **stable** sort. The rule that could reorder two IPv4 addresses (rule 9, longest matching prefix) is applied only to IPv6. Two IPv4 addresses therefore keep the file order [Decided: go1.27.4 `net/hosts.go:129`, `net/dnsclient_unix.go:617-628`, `net/addrselect.go:35,183-207`, code reading].
- Go dials the addresses one after the other and gives each a share of the remaining deadline (`net/dial.go:754-788`, code reading). The worker's HTTP client allows 15 s per request (`internal/worker/client.go:242`), so the home address gets about half of that [Inferred].
- At home the first address answers. In Durgapur nothing on the home LAN has `192.168.1.25`, because the router reserves it for Zorin [Decided: OD-52 A, ADR-0027 Section 3.3]. *(Correction, 2026-12-23, V3-5h1: Zorin's home router has no DHCP reservation for `192.168.1.25` — no router login. Usually DHCP renews the same lease, so `192.168.1.25` works, but if another home device takes `192.168.1.25`, failure modes F2 and F3 in Section 14.6 apply.)* The connect attempt fails within a few seconds (no ARP answer) [Inferred], and Go tries `100.80.20.31` over Tailscale. Open connections are reused, so this delay is paid only on a new connection.
- Kolkata Wi-Fi `/readyz` over both addresses and Wi-Fi-off recovery ran on 2026-12-23 (`docs/runs/2026-12-23-two-places.md`). Not run: Durgapur fallback timing and a job over the Tailscale route (planned check).

### 14.4 Zorin firewall

[Proposed; owner setup only] Replace the two address-only rules for `8443` with rules per interface, and keep `22` as it is:

```bash
sudo ufw allow in on wlo1 from 192.168.1.14 to any port 8443 proto tcp
sudo ufw allow in on tailscale0 from 100.86.149.114 to any port 8443 proto tcp
sudo ufw delete allow from 192.168.1.14 to any port 8443 proto tcp
```

- The default stays `deny incoming` for IPv4 and IPv6 (`IPV6=yes`, Section 1.1). The rules allow IPv4 sources only, so the coordinator's IPv6 listener gets no inbound traffic from outside [Inferred; V3-5g checks `sudo ufw status verbose`].
- **Disclosed:** in Durgapur, if the local network also uses `192.168.1.0/24` and a device there holds `192.168.1.14`, it passes the `wlo1` rule. It then still needs a node certificate or a token (ADR-0025) [Inferred].
- **Disclosed, not verified:** Tailscale installs its own `iptables` chain (`ts-input`). Depending on version and settings, that chain may accept `tailscale0` traffic before `ufw` sees it. If so, every device on the owner's tailnet reaches every port on Zorin, and the `tailscale0` rule above does not limit anything. V3-5g reads `sudo iptables -S ts-input` (owner, read-only). If it accepts everything, the limit is a Tailscale access rule that lets only Mint reach Zorin's `8443`. That rule is **owner setup only**, in the owner's Tailscale admin settings. mTLS and tokens stay the real guard either way [Inferred].
- PostgreSQL is not affected: it is published on `127.0.0.1:5433` only (`deployments/docker-compose.yml:11`).

### 14.5 `mc` on Zorin

[Proposed] `mc.env` uses `https://127.0.0.1:8443` (already in the certificate). With a wildcard bind, `127.0.0.1` works in both places, while `192.168.1.25` does not work in Durgapur. Generic product feature, no change in code.

### 14.6 Cost: "Wi-Fi at home, Tailscale away" against "Tailscale always"

[Proposed; honest comparison for OD-63]

| | Both (OD-63 A) | Tailscale always (OD-63 B) |
|---|---|---|
| Zorin bind | `0.0.0.0:8443` | `0.0.0.0:8443` (same reasons) |
| Certificate | `mc-coord`, both addresses, `127.0.0.1` | `mc-coord`, `100.80.20.31`, `127.0.0.1` |
| Zorin `ufw` | two `8443` rules (`wlo1`, `tailscale0`) | one (`tailscale0`); the Wi-Fi port can be closed |
| Mint `/etc/hosts` | two lines, order matters | one line |
| Router reservation of `192.168.1.25` | **required** (F2, F3) | not needed |
| Checks in V3-5g | resolver order and fallback time, in both places | reachability, in both places |
| F1: Zorin away | each new connection first waits for the home address to fail (a few seconds) | no delay |
| F2: another home device gets `192.168.1.25` with nothing on `8443` | quick refusal, then Tailscale | not affected |
| F3: another home device gets `192.168.1.25` and serves `8443` | TLS fails, Go does not try the next address: **worker offline** until fixed | not affected |
| F4: Tailscale down, both at home | still works over Wi-Fi | **worker offline** |
| F5: Tailscale down, Zorin away | offline | offline |
| F6: foreign `192.168.1.14` in Durgapur | passes `ufw`, stopped by mTLS and tokens | port closed on Wi-Fi |
| Go code | none | none |

Summary [Inferred]: "both" is not much more code (none in either case). It has three more owner steps (second hosts line, second firewall rule, keeping the router reservation) and two failure cases that "Tailscale always" does not have (F1 delay, F3). In return it survives F4, Tailscale being down at home. Neither is fragile enough to overrule the owner. The owner kept A for reliability (OD-63). B is the fallback if V3-5g's check of A fails, and RA-6 (Section 18.2) removes F3 once built.

## 15. Coordinator service on Zorin

[Decided: owner, 2026-12-18: starts automatically under systemd, like the Mint worker.] [Proposed] A **system** service that starts at boot, built like `deployments/systemd/minicloud-worker.service`, but running under its own system account `minicloud`, which is not in `docker` and not in `sudo` (Section 20.3 gives the reason). The template ships as `deployments/systemd/minicloud-coordinator.service` (generic product feature). The values filled in are owner setup.

```ini
# sketch; V3-5d writes the real file
[Unit]
Description=MiniCloud coordinator
Wants=docker.service
After=docker.service network-online.target
StartLimitIntervalSec=600
StartLimitBurst=10

[Service]
Type=simple
User=minicloud
Group=minicloud
# KEY=value lines (no "export"), root:minicloud 0640, holds MINICLOUD_DATABASE_URL: never on a command line (Hard rule 11)
EnvironmentFile=/etc/minicloud/coordinator.service.env
ExecStart=/usr/local/lib/minicloud/coordinator
Restart=on-failure
RestartSec=10
TimeoutStopSec=30
NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=full

[Install]
WantedBy=multi-user.target
```

- **PostgreSQL first:** `After=docker.service` orders the unit after the Docker daemon. `minicloud-postgres` comes back by itself (`restart: unless-stopped`, `deployments/docker-compose.yml`), unless the owner stopped the compose project. The unit runs no `docker` command, because `minicloud` has no Docker access: it reaches PostgreSQL over TCP on `127.0.0.1:5433`. If the coordinator starts before the database accepts connections, it exits 1 on the failed ping (`cmd/coordinator/main.go:243-245`) and `Restart=on-failure` tries again every 10 s, at most 10 starts in 10 minutes [Decided: code for the exit; Proposed for the unit].
- **Both places:** the environment file sets `MINICLOUD_HTTP_ADDR=0.0.0.0:8443` (Section 14.1), so it holds nothing that depends on the place and starts the same in Kolkata and Durgapur. `network-online.target` is only an ordering hint here: the wildcard bind needs no address.
- **Environment file:** `coordinator.env` from runbook Step 3 uses `export` lines, which `EnvironmentFile=` does not accept [Inferred: `systemd.exec(5)`]. V3-5d writes a plain `KEY=value` file, `/etc/minicloud/coordinator.service.env`, `root:minicloud`, `0640`; the owner copies the database URL into it, never an agent (Hard rule 12 covers the owner's database). Its TLS settings point at `/etc/minicloud/tls/` (`ca.crt` and `server.crt` `root:minicloud` `0640`; `ca.key` and `server.key` `minicloud:minicloud` `0400`, amended 2026-12-23 in Section 20.3). `admin.tok` stays with the owner, not in `/etc/minicloud/`: the coordinator does not read it.
- **Binary:** the service runs a copy in `/usr/local/lib/minicloud/` (`root:root`, `0755`), so `make build` in `~/MiniCloud` does not replace a running binary, and the `minicloud` account cannot change its own binary. An upgrade is: backup by hand, `./bin/migrate`, `sudo install` the new binary, `sudo systemctl restart minicloud-coordinator` (runbook) [Proposed].
- **Sleep:** suspend pauses the service and resume continues it; workers reconnect (ADR-0027 T6b passed) [Decided: run record].
- **SIGTERM** on stop drains as today (`cmd/coordinator/main.go:304`).
- **Owner commands that read these files** (`coordinator ca ...`, `coordinator admin bootstrap`) run with `sudo -u minicloud` and the same environment file, so no copy of `ca.key` stays in the owner's home (runbook, V3-5d) [Proposed].

## 16. Prometheus on Mint

[Decided: owner, 2026-12-18: one Prometheus, on Mint, scraping Zorin; graphs viewed from Zorin over Tailscale.] [Proposed; all **owner setup only** except the `/metrics` endpoint and `metrics:read`, which are generic product features (Section 5)]

- **Install:** Mint's distribution package, as a system service under its own `prometheus` account (needs `sudo` on Mint, owner).
- **Reaching `/metrics`:** the target is `mc-coord:8443`, so it follows the same Wi-Fi or Tailscale path as the worker (Section 14.3) with no second mechanism. Whether Prometheus resolves through Go's resolver or the C library depends on how the package was built; both read `/etc/hosts`, and both keep the home address first for Mint's sources [Inferred]. V3-5g checks it.

```yaml
# /etc/prometheus/prometheus.yml on Mint (sketch; the runbook carries the real example)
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
      credentials_file: /etc/prometheus/minicloud/metrics.tok   # 0600, owner prometheus
```

- **Auth in `on` mode:** a bearer token with scope `metrics:read` (Section 5.3), created on Zorin with `mc admin client create prometheus --scopes metrics:read` and `mc admin token create`, then copied to Mint (`0600`, owned by `prometheus`). The token is never put in the YAML file or on a command line.
- **Firewall:** no new rule on Zorin. The scrape comes from `192.168.1.14` on `wlo1` or `100.86.149.114` on `tailscale0`, which are the same two `8443` rules as the worker (Section 14.4). Mint's own firewall state is unknown; the UI rule below is the only inbound port added on Mint.
- **Graphs from Zorin:** Prometheus's web UI listens on Mint's Tailscale address only (`--web.listen-address=100.86.149.114:9090`), not on the Wi-Fi. Zorin opens `http://100.86.149.114:9090` in both places, because Tailscale also works at home [Inferred]. The UI has no login. Every device on the owner's tailnet can read it, and it shows counts, no payloads or secrets (Section 5.2). If Prometheus starts before Tailscale has its address, the bind fails and the service's restart policy retries [Inferred]. V3-5g records that it comes up after a Mint reboot.
- **Zorin off or asleep is normal:** the target shows `up == 0` and the graphs have gaps. **No Alertmanager and no alert rules in V3-5**, so nothing alerts, endlessly or otherwise. If alerts are added later, each rule includes `up == 1`. That way a sleeping laptop never fires an alert, and only a problem seen while Zorin is up does [Proposed].
- **Retention:** the package default (15 days in upstream Prometheus) [Inferred]; disk use on Mint is unknown until V3-5g.

## 17. Generic product feature or owner setup only

[Proposed; the constraint itself Decided: owner, 2026-12-18] Every network item of this ADR. "Generic" means MiniCloud code, script or unit template that works for any user and names no Tailscale, owner address or place. "Owner setup" means a value or setting on the owner's machines, router or Tailscale account, written down in a runbook.

| Item | Class | Exists today? |
|---|---|---|
| Wildcard bind `0.0.0.0:8443` in `on` mode | generic product feature | yes (`internal/config/config.go:496-503`) |
| Server certificate with several names and addresses (`ca issue-server --host ...`) | generic product feature | yes (runbook Step 4) |
| Worker reaches the coordinator by a host name (`MINICLOUD_COORDINATOR_URL`) | generic product feature | yes |
| Several addresses for one name, tried in file order | generic Go and OS behaviour, no MiniCloud code | yes (Go resolver, Section 14.3) |
| `mc` through `https://127.0.0.1:8443` | generic product feature | yes |
| `/metrics` with `metrics:read` | generic product feature | no (V3-5c) |
| Coordinator, backup and copy unit templates in `deployments/systemd/` | generic product feature | no (V3-5a, V3-5d) |
| Backup script: ordered copy destinations plus marker file | generic product feature | no (V3-5a) |
| Ordered list of coordinator URLs in the worker and `mc` (RA-6) | generic product feature | yes (V3-5h2: `internal/pki/failover.go`, `docs/configuration.md` "Several coordinator URLs") |
| Local worker on Zorin through `https://127.0.0.1:8443` (Section 19) | generic product feature (worker, unit template); its values owner setup | worker yes, unit no (V3-5d) |
| Several listen addresses in `MINICLOUD_HTTP_ADDR` (RA-1) | generic product feature | no (V3-5h); not used by the owner's laptop |
| Per-person clients, scopes, expiring and revocable tokens, node enrollment and revocation | generic product feature | yes (V3-2, Section 18.1) |
| `worker distrust` and `RestartPreventExitStatus=78` | generic product feature | no (V3-5j) |
| SSH path into Mint from anywhere (Tailscale SSH or `openssh-server` over Tailscale) | owner setup only | unknown (V3-5g) |
| The two `mc-coord` lines in Mint's `/etc/hosts` | owner setup only | partly (one line, runbook Step 12) |
| Router reservation of `192.168.1.25` for Zorin | owner setup only | yes (OD-52 A) |
| `ufw` rules per interface on Zorin | owner setup only | no (today: source only) |
| Tailscale install, login, key expiry, access rules, the `ts-input` check | owner setup only | installed; rest no |
| CIFS `fstab` entries, `/etc/minicloud/smb-backup.cred`, marker file, Samba share settings on Mint | owner setup only | no |
| Values in the unit files (`User=`, paths) and the environment file | owner setup only | no |
| Prometheus install, scrape configuration, UI bound to Mint's Tailscale address | owner setup only | no |

## 18. Remote developer access (generic product requirement)

**The requirement** [Decided: owner, 2026-12-18]: a company runs the coordinator in its office. Developers on leave or at home must keep using MiniCloud (`mc`, and their own workers if the company wants) through whatever route the company picks, a VPN or a public address, safely. It is built only from generic features: several listen addresses, several certificate names, per-person tokens that can be revoked, and **no VPN-specific code**. The owner's own setup (Zorin on the LAN plus Tailscale, Section 14) is one example of it.

This stays inside `AGENTS.md` section 1: per-person clients of **one** cluster, not multi-tenancy (ADR-0025 Section 3.5). There is no separation of quotas, data or schedules between companies.

### 18.1 What already exists (V3-2, ADR-0025)

[Decided: code and ADR-0025, confirmed by code reading at `a8a46b1`]

| Need | Exists | Where |
|---|---|---|
| Any address in `on` mode, TLS on every route | yes | `internal/config/config.go:496-503`; ADR-0025 Section 4.1 |
| Several certificate names (VPN address, public DNS name, office name) | yes, `ca issue-server --host` repeated; adding a name needs a reissue and a restart, never a change on clients | runbook Step 4; ADR-0027 Section 3.3 |
| One client per person, with scopes | yes: `mc admin client create <name> [--scopes ...]`; default `jobs:submit,jobs:read,jobs:cancel` | `cmd/mc/admin.go:18`; ADR-0025 Section 7.1 |
| Tokens that expire | yes: `mc admin token create --client <name> [--expires]`, default 90 days, at most 1 year | `cmd/mc/admin.go:169-174`; OD-42 |
| Revoke one token, or a whole person | yes: `mc admin token revoke <id>`, `mc admin client revoke <client_id>` | `cmd/mc/admin.go:20-24` |
| A person sees and cancels only their own jobs | yes, 404 for others' jobs without `jobs:read_all` | ADR-0025 Section 7.2 (OD-46 A) |
| Who did what | yes: `mc admin audit` | ADR-0025 Section 9 |
| Abuse limits | per-client submit rate and open-job limit (429), global open-job limit (503), connection cap | ADR-0025 Section 8 |
| A developer's own worker | yes: one-time enrollment token (`mc admin enroll-token create`, at most 24 h), owner approval with fingerprint, per-node certificate, `mc admin node revoke` | `cmd/mc/admin_node.go:55-60`; ADR-0025 Section 6 |
| `mc` over any route | yes since V3-5h2 (RA-6): `MINICLOUD_COORDINATOR_URL` in `mc` and the worker takes an ordered list of `https` URLs, and a request moves to the next one only before any byte of it was sent (`internal/pki/failover.go`). Before V3-5h2 both took one URL and a developer who switched routes edited it | ADR-0025 Section 5.5 |

### 18.2 What is missing

[Proposed]

| ID | Gap | Proposal | Class |
|---|---|---|---|
| RA-1 | **One listen address only.** An office server that should listen on its LAN address and its VPN address, but not on a third interface, must today use `0.0.0.0` and rely on the firewall alone. | `MINICLOUD_HTTP_ADDR` accepts a comma-separated list, for example `10.0.0.5:8443,10.8.0.1:8443`. One HTTP server with one TLS configuration serves all of them. Rules: every address must bind, or startup fails naming the one that failed (no silent skipping); duplicates are refused; in `off` mode **every** entry must be a loopback IP (OD-40 A unchanged); `NodeLocalOnly` is true only if every entry is loopback; the `ca --force` guard checks each entry. No VPN, interface or provider names in code. Slice V3-5h, with table-driven tests and a mutation proof for the `off` rule. | generic product feature |
| RA-2 | **No runbook** for giving a person access and taking it away. | A remote-access runbook: create client and token per person, deliver the token once (`0600`), set `mc.env` per route, add a name to the certificate, offboarding (`mc admin client revoke`, `mc admin node revoke`, check `mc admin audit`). The owner's Section 14 is the worked example. | documentation (generic) |
| RA-3 | **A public address is not hardened for the open internet.** ADR-0025 Section 8.3 has no per-IP limit, and the connection cap is global. One host on the internet can hold every connection slot and lock out all developers, and `/healthz`, `/readyz` and the enrollment route answer anyone. | Per-address connection limit, ban after failed authentications, allowlist, IPv6 prefix and table bound, all settings (OD-64 B, Section 18.4). Slice V3-5k. | generic product feature |
| RA-4 | **A developer's worker receives the payload of any job assigned to it.** Nothing restricts which jobs go to which node beyond the existing requirement fields (OD-24). Labels "may come later". | Out of V3-5. Recorded as a known limit in the runbook: approve a developer's worker only if that person may see every job's payload and output. A later ADR adds node labels and job constraints. | later (generic) |
| RA-6 | **One coordinator URL per worker and per `mc`.** Someone who moves between office, VPN and home edits the setting each time. A host-file trick (Section 14.3) covers it, but not the case where the first address answers with the wrong TLS server (F3). | `MINICLOUD_COORDINATOR_URL` accepts a comma-separated, ordered list in the worker and in `mc`, for example `https://10.0.0.5:8443,https://coord.vpn.example:8443`. Each URL must be `https://` when more than one is given. A request goes to the URL that last worked. Only when the connection or the TLS handshake fails, before any request byte is sent, does the client move to the next URL and send the request there. An HTTP answer (401, 503, ...) or an error after the request was sent goes to the caller's existing retry logic unchanged, so a job submit or a result commit is never sent twice by this feature. The client never sends the request body, token or node certificate to a URL whose server certificate fails verification. All URLs must name the same coordinator: same CA, and each host in the server certificate. Leases, attempts and the at-least-once rules do not change, because there is still one coordinator. Slice V3-5h, table-driven tests, a test that a TLS failure on URL 1 moves to URL 2 without sending the token to URL 1, and mutation proofs. | generic product feature |
| RA-5 | **Token expiry is not pushed to the person.** An expired token simply gets 401. | `mc admin token list` already shows `expires_at` (`cmd/mc/admin.go:68`). The runbook tells the admin to check it monthly. No code in V3-5. | documentation |

The owner's own setup needs none of RA-1 to RA-5: a laptop's addresses differ by place, so it keeps the wildcard bind of Section 14.1, and RA-1 is for servers with fixed addresses. RA-6 is optional for the owner: Mint's worker may keep `mc-coord` with two host lines (OD-63 A), or switch to `https://192.168.1.25:8443,https://100.80.20.31:8443` once V3-5h ships (both addresses are in the certificate, Section 14.2).

### 18.3 Routes the company may pick

[Proposed; every row is **company setup only** except the MiniCloud parts named]

| Route | Coordinator listens on | Certificate names | Firewall | Developer's `mc.env` |
|---|---|---|---|---|
| VPN (WireGuard, OpenVPN, Tailscale or any other) | office LAN address + VPN address (RA-1) | office name, VPN address or VPN DNS name | allow `8443` from the VPN range on the VPN interface | `https://<vpn name>:8443` |
| Public address | the public or port-forwarded address (RA-1) | the public DNS name | allow `8443` from anywhere; OD-64 limits apply | `https://<public name>:8443` |
| Owner's example (Section 14) | `0.0.0.0` (laptop) | `mc-coord`, LAN address, Tailscale address, `127.0.0.1` | per interface | `https://127.0.0.1:8443` on Zorin |

The private CA stays the trust root in every route; developers get `ca.crt` along with their token. A publicly trusted certificate (ACME) stays out of scope (ADR-0025 Section 3.5).

### 18.4 Per-address limits the deployment controls (RA-3, OD-64 B)

[Decided: owner, 2026-12-18: OD-64 B, limits the company controls, no hard-coded numbers.] [Proposed design; slice V3-5k; **generic product feature**]

**Why the numbers must be settings:** many developers or workers can share one public address. Examples: an office behind one NAT, a mobile carrier's NAT, a company VPN gateway. A limit that suits a home lab (2 connections per address) would lock out a whole office, and a limit that suits a big company would protect a small one poorly. So each deployment sets its own numbers.

| Setting | Meaning | Default [Proposed; placeholder] | `0` |
|---|---|---|---|
| `MINICLOUD_MAX_CONNS_PER_ADDRESS` | Open connections from one source address at once. One more is closed at accept, before TLS | `64` | off |
| `MINICLOUD_AUTH_FAILURES_BEFORE_BAN` | Failed authentications from one address inside the window that start a ban. Counts bad or revoked tokens, and rejected or revoked node certificates, but not an expired one that the MiniCloud CA signed (implementation notes below) | `20` | off |
| `MINICLOUD_AUTH_FAILURE_WINDOW` | Length of that window (Go duration) | `1m` | — |
| `MINICLOUD_AUTH_BAN_DURATION` | How long a banned address is closed at accept (Go duration) | `5m` | — |
| `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` | Addresses or CIDR ranges never limited or banned, comma-separated | empty; loopback is always exempt | — |
| `MINICLOUD_LIMIT_IPV6_PREFIX` | IPv6 sources are counted per prefix of this length, because one host usually owns a whole `/64` | `64` | — |
| `MINICLOUD_LIMIT_TABLE_MAX` | Most addresses tracked at once, so the table cannot become the memory target ADR-0025 Section 8.3 warned about. What is evicted when it is full: see "When the table is full" below. Must be larger than `MINICLOUD_MAX_CONNS` (startup refuses otherwise) | `100000` | — |

- **Invalid values refuse startup**, with a message naming the setting (negative numbers, unparsable durations, a window or ban below `1s`, a bad CIDR, a prefix outside 32–128). This follows the pattern of `MINICLOUD_AUDIT_RETENTION` (ADR-0025 Section 9.2).
- **The existing global connection cap stays** (ADR-0025 Section 8.3). The per-address limit sits in front of it, so one address can no longer take every slot. Exempt addresses bypass both (below).
- **Defaults:** chosen for one small office or home setup, and documented as placeholders until a measured run (ADR-0012). The runbook tells a deployment how to choose:
  - per-address connections ≈ (people and workers behind the largest shared address) × 4, plus a margin; a worker holds about 2 keep-alive connections, and `mc` about 1 [Inferred];
  - ban threshold high enough that one person mistyping a token file never reaches it.
- **When the table is full** [Proposed]. An entry is created for each non-exempt source address (or IPv6 prefix) at accept. When the table is at its maximum and a new address arrives, one entry is evicted, chosen in this order:
  1. the oldest entry with no open connection and no ban;
  2. the oldest entry whose ban has already ended;
  3. the **active ban that ends soonest**.
  - An entry with an open connection is never evicted, because its connection count would be lost and the per-address limit could be bypassed. At most `MINICLOUD_MAX_CONNS` entries can have an open connection (the global cap counts every non-exempt connection), which is why the table must be larger than the cap. So one of the three choices always exists.
  - Every eviction of kind 3 counts `minicloud_limit_table_evictions_total{kind="active_ban"}` (Section 5.2), and the coordinator logs `limit table full of bans` at most once a minute.
  - **Trade-off:** this fails **open** for bans: an attacker with more addresses than the table can get some of its addresses unbanned early. Those addresses still meet the per-address connection limit, the global cap, TLS and tokens, and are banned again after `MINICLOUD_AUTH_FAILURES_BEFORE_BAN` more failures. The rejected choice, refusing every new unknown address while the table is full of bans, fails **closed**: an attacker with 100 000 addresses could then lock out every developer and worker whose address is not exempt for as long as it keeps up the flood. The purpose of RA-3 is to keep legitimate users working, so the design fails open on bans and keeps the hard limits (per-address connections, global cap) closed.
- **Exempt addresses are never locked out** [Proposed]. Loopback and every address in `MINICLOUD_LIMIT_EXEMPT_ADDRESSES` are checked first at accept, before the table:
  - they never enter the table, so a flood can neither ban nor evict them;
  - they do not take a slot of the global cap, so a flood that fills `MINICLOUD_MAX_CONNS` from many addresses does not lock them out either.
  - This changes the global cap of ADR-0025 Section 8.3 (AM-16): when this was written, `LimitListener` (`internal/api/limits.go`) took a slot **before** `Accept`, so it could not see the address, and a full cap made every new connection wait in the kernel backlog. V3-5k accepts first, exempts by address, and closes a non-exempt connection at once when the cap is full. Workers already retry with backoff; `mc` reports a connection error.
  - The cost: an exempt host is limited only by the operating system. So only machines the deployment runs itself belong on the list.
  - **Owner setup:** the owner lists Mint's two addresses, `MINICLOUD_LIMIT_EXEMPT_ADDRESSES=192.168.1.14,100.86.149.114`, in the coordinator's environment file. Mint's worker and Prometheus share those addresses, so neither can be banned by a flood or by the other. `zorin-1` and `mc` on Zorin use loopback, which is always exempt.
- **Allowlist: needed, small.**
  - It covers known ranges where many legitimate users share an address and no stranger is present: the company's VPN range, the office NAT address. There a ban caused by one misconfigured client would lock out everyone.
  - Loopback is always exempt, so a local worker (Section 19) and `mc` on the coordinator machine can never be banned.
  - It does **not** help with carrier NAT, whose addresses are unknown; that case is what the per-deployment numbers are for.
- **Behind a reverse proxy** (OD-64 C setups), every request comes from the proxy's address. MiniCloud does not read `X-Forwarded-For`, because a client could forge it. Such a deployment exempts the proxy address and sets the limits on the proxy. Documented, no code [Proposed].
- **What a banned or limited client sees:** the connection is closed at accept, which costs nothing before TLS. The coordinator logs at most one line per address per interval, with the address and the reason class, never a token. It counts `minicloud_address_limited_total{reason="conns"|"banned"|"cap"}` (closed labels, Section 5.2; no address label).
- **Health and enrollment routes:** the per-address limits apply to them too, because the checks happen at accept, before any route.
- **Tests (planned, V3-5k), table-driven, `-race`, with mutation proofs:**
  - connection N+1 from one address is closed while other addresses still connect;
  - N failures inside the window start a ban, and the ban ends after its duration;
  - exempt CIDRs and loopback are never limited, never enter the table, and still connect while the global cap is full of non-exempt connections;
  - a table full of active bans evicts the ban that ends soonest, never an entry with an open connection, and counts the eviction;
  - a table maximum not larger than `MINICLOUD_MAX_CONNS` refuses startup;
  - IPv6 addresses in one prefix share a counter;
  - the table never exceeds its maximum under a flood of distinct addresses;
  - every invalid setting refuses startup;
  - `0` turns each limit off;
  - no token or path appears in the log line.
- **Audit:** Gemini audits V3-5k (`AGENTS.md` section 7).

**Implementation notes (V3-5k, `internal/api/connlimit.go`):**
- **What counts as a failed authentication:** every 401 for a presented credential (API token, enrollment token, node certificate), and a client certificate refused in the TLS handshake (another CA, wrong usage, not valid yet, or without its private key). A request with **no** credential does not count: it is not a bad token, and an old worker without a certificate would otherwise ban its whole office. A 403 does not count.
- **An expired client certificate that the MiniCloud CA signed does not count** [Decided: orchestrator, 2026-12-23, V3-5k-fix1]. It belongs to a former node, not to an attacker guessing, and its worker keeps retrying, so counting it would lock out everyone behind its address. It is still refused.
  - Go checks a certificate's dates before its signature, so an "expired" error can also come from another CA's certificate. The coordinator therefore verifies the certificate again at the start of its own validity (`Issuer.ExpiredClientCert`, `internal/pki/node.go`), and skips the count only if the MiniCloud CA really signed it for client use. A certificate that is not valid yet counts: a normally issued one never is, unless a clock is wrong.
  - **Trade-off:** the handshake stops before the client proves that it holds the private key. So somebody who has only an old public certificate can cause failed handshakes without being banned. They learn nothing from it, and the per-address connection limit and the global cap still apply.
- **The window slides:** a ban starts when the configured number of failures lies within any window of that length. Failures while banned do not extend the ban.
- **Connections already open** when a ban starts stay open; the ban applies at accept. A failed authentication closes its own connection.
- **An entry is dropped** as soon as it has no connection, no recent failure and no ban, so the table holds only addresses that matter.
- **A full global cap** counts `minicloud_address_limited_total{reason="cap"}` [Decided: orchestrator, 2026-12-23, V3-5k-fix1] and is logged at most once a minute, without an address. The per-address log interval is also one minute [Proposed; placeholder].
- **A silent peer** counts for its address and is closed after `ReadHeaderTimeout` (2 s), which also bounds the TLS handshake.

## 19. Zorin works alone

**Requirement** [Decided: owner, 2026-12-18]: Zorin runs a local worker, started automatically with the coordinator under systemd, so jobs run with no network at all. Mint is an optional extra worker. Backups stay local first and are copied to Mint when it is reachable (Section 3.5 already works that way).

### 19.1 Local worker on Zorin

[Proposed] A second system unit, `minicloud-worker-local.service`, from the same generic template as Mint's worker (`deployments/systemd/minicloud-worker.service`). The template is a generic product feature; the values are owner setup:

```ini
# sketch; V3-5d writes the real file
[Unit]
Description=MiniCloud local worker
# start and stop together with the coordinator
After=minicloud-coordinator.service
PartOf=minicloud-coordinator.service

[Service]
User=minicloud
Group=minicloud
Environment=MINICLOUD_COORDINATOR_URL=https://127.0.0.1:8443
Environment=MINICLOUD_CA_FILE=/etc/minicloud/tls/ca.crt
Environment=MINICLOUD_WORKER_ID=zorin-1
# /var/lib/minicloud-worker, created 0700 for User= by systemd; worker distrust needs the same path (Section 21.3)
StateDirectory=minicloud-worker
StateDirectoryMode=0700
Environment=MINICLOUD_NODE_STATE_DIR=/var/lib/minicloud-worker
ExecStart=/usr/local/lib/minicloud/worker
Restart=on-failure
RestartSec=10
# exit 78 = distrusted (Section 21.2): never restarted
RestartPreventExitStatus=78

[Install]
WantedBy=minicloud-coordinator.service
```

- **Loopback URL:** `127.0.0.1` is in the server certificate (runbook Step 4), and the wildcard bind (Section 14.1) serves it, so the worker needs no network interface at all. ADR-0027 Section 9 rejected a loopback URL for the machine 1 worker only because the coordinator was bound to the LAN address; AM-10 records that this reason is gone.
- **Account:** the worker runs as `minicloud`, like the coordinator (Section 20.3), so it can read `ca.crt` in `/etc/minicloud/tls/` and needs no Docker access (the container task is off). A separate account would not protect anything: the coordinator process already holds `ca.key`, which can mint any node certificate.
- **Identity:** in `on` mode a worker needs a node certificate. `zorin-1` enrolls once like Mint did: `mc admin enroll-token create --node zorin-1`, the worker sends its CSR, the owner approves with `mc admin node approve` (ADR-0025 Section 6.2). The certificate and key live in `MINICLOUD_NODE_STATE_DIR` (`0700`). Owner step in V3-5g.
- **Tasks:** in-process allowlisted tasks only. The container task stays off (`MINICLOUD_WORKER_CONTAINER_ENABLED` unset), as on Mint. Turning it on later follows ADR-0025 Section 7.4 and the `mcworker` runbook.
- **Started with the coordinator:** `WantedBy=` and `After=` start it after the coordinator. `PartOf=` stops and restarts it with the coordinator. If the worker starts before the coordinator listens, it retries (`Restart=on-failure`; an approved worker also waits on `GET /v1/enroll/status`, `deployments/systemd/minicloud-worker.service` comment) [Decided: unit comment; Proposed: this unit].
- **Placement:** both workers are ordinary workers of one cluster; the existing dispatch policy chooses (ADR-0017 and later). No rule prefers one machine. When Mint is unreachable its leases expire and the jobs are retried on `zorin-1` (at-least-once, ADR-0014; ADR-0027 T3 ran this case with a machine 1 worker) [Decided: ADR-0027 T3].

### 19.2 What works where

[Proposed; every cell is design, not run. V3-5g runs the Kolkata rows, and the Durgapur rows on the next trip.] "Coordinator + local worker" includes `mc` on Zorin (`https://127.0.0.1:8443`).

| Place and network | Coordinator + local worker, `mc` on Zorin | Mint worker | Backup dump (local) | Copy to Mint | Prometheus on Mint scrapes Zorin | Graphs viewed from Zorin |
|---|---|---|---|---|---|---|
| Kolkata, Wi-Fi, Tailscale up | yes | yes, over Wi-Fi | yes | yes, `/mnt/mint-lan` | yes, over Wi-Fi | yes, over Tailscale |
| Kolkata, Wi-Fi, Tailscale down | yes | yes, over Wi-Fi (the "both ways" choice) | yes | yes, `/mnt/mint-lan` | yes, over Wi-Fi | no (the UI is on Mint's Tailscale address only, Section 16) |
| Durgapur, internet, Tailscale up | yes | yes, over Tailscale (first address fails, F1 delay) | yes | yes, `/mnt/mint-ts` | yes, over Tailscale | yes |
| Durgapur, internet, Tailscale down | yes | no: idle and retrying; its leases expire and jobs move to `zorin-1` | yes | no: kept locally, retried hourly (Section 3.5) | no: `up == 0`, no alert | no |
| Anywhere, no network at all | yes | no (as above) | yes | no (as above) | no | no |
| Zorin off or asleep | no | idle, retrying | missed slot runs on wake (`Persistent=true`) | after the dump | `up == 0`, no alert | no |

Not covered by "works alone": restoring from Mint needs a path to Mint (Section 4.2 step 1 then uses a local dump). Enrolling a new worker needs the coordinator reachable by that worker.

## 20. Plan for a hacked coordinator machine

**Requirement** [Decided: owner, 2026-12-18]:
1. Backups on Mint survive a hacked Zorin. Zorin may only add new backups, never delete or overwrite old ones, and retention runs on Mint.
2. The audit log is copied off the coordinator.
3. A "coordinator compromised" recovery runbook, timed against the 1-hour RTO.
4. A list of machine hardening steps.

Every item is labelled **exists** or **new**.

**Assumption for this section** [Proposed]: the attacker has root on Zorin. Everything on Zorin is then theirs: the live database, every local dump, `ca.key`, every token digest, and any password or key stored on Zorin. A secret that Zorin can use, the attacker can use too. The design therefore puts nothing on Zorin that can delete or change what is already on Mint.

### 20.1 Append-only backups on Mint

[Proposed. Everything on Mint is **owner setup only**, except the mover script and its unit template, which are generic product features shipped with V3-5a]

**Why Zorin gets only a drop box:** an account that can write into the place where dumps are kept can also delete them, so a hacked Zorin with such an account could delete every copy on Mint. Zorin therefore writes only into a **drop box**:

| Part | On Mint | Zorin can |
|---|---|---|
| Samba account `mcbackup` (new, used only by Zorin) | A Unix account with no shell and no home, and a Samba user of the same name with no other share | log in to the `minicloud-incoming` share only |
| Share `minicloud-incoming` → `/srv/minicloud/incoming` | directory `mcbackup:blazeee`, `2770`; `valid users = mcbackup`, no guest, `create mask = 0640`, `directory mask = 2770`, `force group = blazeee` (Section 3.5) | create, overwrite and delete files **in `incoming/` only** |
| Archive `/srv/minicloud/archive` and quarantine `/srv/minicloud/quarantine` | owned by the owner's Mint account, `0700`, files `0600`, **in no share at all** | nothing: cannot see, list, change or delete |
| Mover `minicloud-backup-mover.{service,timer}` | runs on Mint as the owner's account every 10 minutes [placeholder] | nothing |

The mover works only on a dump whose final `<name>.dump.sha256` exists in `incoming/`, processing in arrival order (mtime ascending). For each such pair:
- It refuses symlinks and non-regular files (moving them to `quarantine/`), checks the name pattern of Section 3.2, refuses names dated more than 1 day in the future (`quarantine/` + alert), and verifies the dump against its `.sha256`.
- If `archive/` has no file of that name, it moves the `.sha256` first then the `.dump` with no-overwrite semantics (`mv -n`), verifies the checksum of the archived copy (quarantining the archived pair on mismatch so a later valid send is accepted), sets `0600` owned by the owner's account, and records the arrival epoch in `archive/.index` (and file mtime). A crash between the two moves is repaired on the next run.
- If `archive/` already has that name **with the same checksum**, the pair is a second send after a crash on Zorin (Section 3.5 step 4): it deletes the pair from `incoming/` and logs `already archived`.
- If `archive/` already has that name **with a different checksum**, it keeps the archived file, moves the pair to `quarantine/` and logs `duplicate name refused`. A hacked Zorin can therefore never replace an old dump; it can only add new names.
- A pair that fails the check goes to `quarantine/`, and the mover logs it. A lone `.dump` or lone `.sha256` older than `--orphan-hours` (default 24 h) is left over from a failed send and goes to `quarantine/`. Quarantine enforces `--quarantine-max-days` (default 30, pruning older items with an alert and never deleting younger items) and `--quarantine-max-bytes` (default 1 GiB, alerting when exceeded).
- The mover deletes nothing in `archive/` except through the retention rule below.

**Retention on Mint, by the mover: settings** [Decided: owner, 2026-12-18, OD-65; the setting names are Proposed]:
- Retention uses the mover's arrival record (`archive/.index` / archive mtime), never the filename timestamp.
- `--keep-days D`: keep every dump whose arrival time is younger than D days.
- `--keep-weekly W`: also keep the oldest-arrived dump of each of the last W calendar weeks (ISO weeks, UTC) whose arrival time is older than D days.
- `--keep-min N`: never delete the newest N dumps by arrival time, whatever their age. If Zorin is hacked and stops sending, or sends only junk that fails the check, time alone never empties the archive.
- Everything else in `archive/` is deleted. Invalid values (negative, D = 0 with N = 0) refuse to run.
- Examples: a cheap company `--keep-days 7 --keep-weekly 0`; a careful one `--keep-days 7 --keep-weekly 8`. **Owner's own setup: `--keep-days 7 --keep-weekly 4 --keep-min 28`** [Decided: owner, 2026-12-18 for 7 + 4; 28 Proposed]. With weekly copies, an attack noticed after more than 7 days (up to about 4 weeks for the owner) still leaves a dump from before it.
- Disk cost: not estimated. The restore drill records the real dump size (Section 4.4), and the owner multiplies by D × 4 + W.
- Planned tests (V3-5a): a table of dump dates against each setting combination, the never-newest-N case with only old dumps, and invalid values.

**Disk flooding:** a hacked Zorin can still fill `incoming/` with large files. The mover enforces `--max-bytes-per-day` (default 1 GiB): a single dump larger than the whole daily limit is quarantined with an alert; a dump that exceeds today's remaining budget is skipped (left for tomorrow) without blocking smaller later files, logging `incoming over limit`. The Samba share can also sit on its own filesystem or quota (owner setup), so a full `incoming/` cannot fill the disk that holds `archive/`. Disclosed: a full `incoming/` stops new backups from arriving; it cannot remove old ones.

**What changes on Zorin** [Proposed]:
- `/etc/minicloud/smb-backup.cred` holds `mcbackup`, not the owner's own Samba account. The owner's main Samba password is no longer stored on Zorin for backups. If the owner keeps it on Zorin for daily use (for example in the desktop keyring), the archive is still safe, because it is in no share.
- Zorin cannot list `archive/`, and it does not read `incoming/` to learn what Mint has. It counts a dump as "on Mint" once it has written it, read it back and committed its checksum (Section 3.5 step 3), and records that in its own sent list. The mover's journal on Mint is the proof that the dump was archived.
- Local pruning depends on the sent list (Section 3.4).
- Disclosed: between a delivery and the mover's next run (at most 10 minutes), a hacked Zorin can delete that newest dump from `incoming/`. It cannot touch anything already archived.

**Generic product feature with an owner-setup example:** the mover takes `--incoming`, `--archive`, `--keep-days`, `--keep-weekly` and `--keep-min` and knows nothing about Samba or Tailscale. Any transport that can only write into `incoming/` works with it: Samba, `rsync` into a restricted SSH account, NFS. The owner's example is the Samba share `minicloud-incoming`, reached over the home Wi-Fi or Tailscale through the two mounts of Section 3.5.

**Considered: Mint pulls from Zorin over SSH.** Zorin would then hold no credential for Mint at all. Rejected for now: it needs a key on Mint that can read Zorin, and an SSH path over Tailscale, and the owner chose Samba (OD-59). The drop box gives the same guarantee for old backups [Proposed].

| Item | Exists or new |
|---|---|
| Samba share on Mint, owner's account | exists (owner, OD-59) |
| `mcbackup` account, `minicloud-incoming` share, `archive/` outside every share | new, owner setup only |
| Mover with no-overwrite, never-newest-28, byte limit | new, generic (script and unit template, V3-5a) |

### 20.2 Audit log off the coordinator

[Proposed]

**What exists** [Decided: code and ADR-0025 Section 9]:
- Table `audit_events` (migration `000017`). Rows are written in the same transaction as the change they record.
- `GET /v1/admin/audit?since=&limit=`, newest first, `limit` at most 1000, **admin only** (`internal/api/server.go:201`, `internal/api/audit.go:94`).
- `mc admin audit`.
- Job submit and cancel are in `job_events`. Authentication failures are in the log only.
- The 6-hourly dumps contain `audit_events`, but a hacked Zorin can delete rows before the next dump. So the dumps are not enough.

**New: Mint pulls the audit log every 5 minutes** [placeholder]:
- A timer on Mint asks the coordinator for every audit event after the last one it holds. It appends them to `/srv/minicloud/audit/audit-<yyyy-mm>.jsonl`, `0600`, outside every share.
- **Mint pulls, Zorin does not push**, so Zorin holds no credential for this copy. A hacked Zorin can stop new events from reaching Mint, or forge new ones. It cannot change or remove events Mint already holds.
- New generic product features needed (slice V3-5i):
  - Scope **`audit:read`** (`admin` implies it; same pattern as `metrics:read`, Section 5.3). Mint then does not hold an admin token. No migration: scopes are `TEXT[]` (Section 5.3).
  - Parameter **`after_id=<n>`** on `GET /v1/admin/audit`, returning events with `id > n` **oldest first**, still at most 1000 per call. The puller loops until it gets fewer than 1000. Without this, more than 1000 events between two pulls would be lost, because the route returns the newest first. The existing `since` and `limit` stay unchanged (additive `/v1`).
  - `mc admin audit --after-id <n> --json` for the puller, so Mint needs only the `mc` binary, `python3` (for the puller wrapper), and the CA file.
- **AM note (V3-5i-fix1):** `insertAudit` takes `pg_advisory_xact_lock` on a fixed key inside the audit-writing transaction so `BIGSERIAL` ids become visible in id order and `after_id` paging never skips a late-committing row. Audit-writing transactions serialize briefly until commit; audit volume is low (`audit_events` is last in the lock order).
- Each line keeps the event's `id`, so a gap in ids shows that events were deleted before the pull (`BIGSERIAL`; rolled-back inserts also leave gaps, so a gap is a reason to look, not proof) [Inferred].
- **Authentication failures and job events:** Prometheus on Mint already keeps their counts off-machine (`minicloud_auth_failures_total`, Section 5.2; history on Mint, Section 16). Copying `job_events` or the coordinator journal is not proposed. Forwarding the journal (`systemd-journal-upload` to Mint) is optional owner setup.
- When Mint cannot reach Zorin, the puller retries. After a long gap it catches up from its last `id`.
- **The sequence went backwards or was rewritten (anchor check).** The puller keeps a cursor, the `id` of the last event it holds (the anchor). Ids alone cannot show a restore: after a restore from an older dump the database's ids restart below the cursor, and once enough new events exist, `after_id=<cursor>` would silently skip the new events whose ids lie between the dump's highest id and the cursor. So every pull starts with an anchor check:
  1. It asks for `after_id=<cursor - 1>&limit=1`. The answer must be exactly the anchor event, with the same `id`, time, action and actor as the line Mint holds.
  2. If the answer is empty (the highest id is now below the cursor, or the anchor row was deleted) or differs, the puller writes nothing, keeps its cursor, logs `audit sequence changed at id <cursor>` at error level and exits non-zero. The unit shows in Mint's `systemctl --failed`, and the next timer run fails the same way, so it stays visible until the owner acts. It never moves on by itself.
  3. The owner looks, then restarts it with `--reset-cursor <n>` (the restored database's highest id, or `0`). A reset always starts a new file, `audit-<yyyy-mm>-from-<n>-<UTC time>.jsonl`, so the events Mint already holds above `n`, which may show the attack, are kept and never mixed with the new sequence.
  - A cursor of `0` (nothing pulled yet) skips the check. Expected cases that also trip it, and are a reason to look: audit retention (`MINICLOUD_AUDIT_RETENTION`, ADR-0025 Section 9.2) deleted the anchor because the puller was down longer than the retention, or an attacker deleted it.
  - Planned tests (V3-5i): restore to a lower sequence, then more new events than the gap; anchor deleted; anchor changed; each stops the puller with nothing written, and `--reset-cursor` starts a new file.

| Item | Exists or new |
|---|---|
| `audit_events`, admin audit route, `mc admin audit` | exists |
| `audit:read` scope, `after_id` oldest-first, `mc admin audit --after-id --json` | new, generic (V3-5i) |
| Puller anchor check and `--reset-cursor` | new, generic (V3-5i) |
| Puller timer on Mint, append-only files outside every share | new: unit template generic, install owner setup |
| Off-machine counts of authentication failures | new with V3-5c (Prometheus on Mint) |

### 20.3 Coordinator service: own account, not in `docker`

[Proposed; the account used by Section 15] The owner's account `neelesh` is in the `docker` group [Executed: `id`], which is as good as root on the machine. A coordinator running as that account would give anyone who took over the coordinator process root.

The coordinator therefore runs as a new system account `minicloud`, which is not in `docker`, not in `sudo`, and has no login shell:
- It reaches PostgreSQL over TCP on `127.0.0.1:5433`, which needs no Docker access.
- So the unit runs no `docker` command before the start. The coordinator's own exit on a failed ping plus `Restart=on-failure` covers a slow database (Section 15).
- Its files live in `/etc/minicloud/` (the environment file `root:minicloud` `0640`) and `/etc/minicloud/tls/` (directory `root:minicloud` `0750`; `ca.crt` and `server.crt` `root:minicloud` `0640`; `ca.key` and `server.key` `minicloud:minicloud` `0400`); its binaries live in `/usr/local/lib/minicloud/` (`root:root`). The one place it writes is the local worker's state directory `/var/lib/minicloud-worker` (Section 19.1).
  - *Amendment (2026-12-23, V3-5d-fix2):* Originally this section placed `ca.key` and `server.key` under `root:minicloud` `0640`. `pki.ReadKeyFile` (`internal/pki/pki.go:48`) requires every private key file to be owned by the process's own user (`minicloud`) with no group or other permission bits (`0400` or `0600`). Both keys are therefore `minicloud:minicloud` `0400`; `ca.crt`, `server.crt`, and `coordinator.service.env` stay `root:minicloud` `0640`, and `/etc/minicloud/tls/` stays `root:minicloud` `0750`. The service still cannot alter the keys because `ProtectSystem=full` mounts `/etc` read-only for the unit and the directory belongs to `root`.
- The local worker `zorin-1` also runs as `minicloud` (Section 19.1). The backup service runs as `neelesh`, because it needs `docker exec` (Section 3.3).
- This is option C of OD-62. The owner's answer "starts automatically, like the Mint worker" holds; only the account differs from Mint's. Owner setup with `sudo`, done in V3-5g.

Limit [Inferred]: this protects against a bug in the coordinator, not against a stolen owner password or a hacked owner session.

### 20.4 Runbook: coordinator compromised

[Proposed; V3-5d writes it as a runbook. Every step is **owner-run**, and steps on Mint **need Mint**]

1. **Decide and isolate.**
   - On Zorin: turn Wi-Fi off and unplug the cable. On another device: remove Zorin from the tailnet in the Tailscale admin page.
   - On Mint:
     - `worker distrust --reason "coordinator compromised"` over SSH (Section 21.3). This stops the worker, forgets the old CA and node key, and keeps it from restarting.
     - `sudo smbpasswd -d mcbackup` (Zorin can no longer write)
     - stop the audit puller
   - Do not power Zorin off yet if a disk image for later analysis is wanted (owner choice; record it).
2. **Find the last safe point.** In Mint's audit copy (Section 20.2) and Prometheus history, find the earliest sign of the attack. Pick the newest dump in `archive/` that was made **before** it. Everything after that dump is lost (the 6-hour RPO plus the time the attacker was in).
3. **Rebuild Zorin from scratch.**
   - Reinstall the OS from official media, with disk encryption this time (Section 20.6).
   - Copy nothing from the old disk: no home directory, no binaries, no `.env`, no TLS files.
   - Install Docker and Go 1.27.4. Clone the repository from GitHub, check out the release tag, and build.
4. **New database.**
   - `make db-up` with a **new** `POSTGRES_PASSWORD`.
   - Copy the chosen dump from Mint's `archive/` over a fresh path (USB disk or a new `mcbackup` password).
   - Check its `.sha256`, then restore it as in Section 4.3 and run `./bin/migrate`.
5. **New CA.** Run `coordinator ca init --force` and `ca issue-server` (Section 14.2). The old `ca.key` counts as stolen. Every old node certificate dies with the old CA, because workers and clients now trust only the new `ca.crt`.
6. **Rotate every credential in the restored database.** The attacker had the database, so every token digest and enrollment token counts as known.
   - Owner, in `psql` on the restored database: revoke every row of `api_tokens` and `enrollment_tokens`, disable every client in `api_clients`, revoke every row of `node_credentials`.
   - Then run `coordinator admin bootstrap` for a new admin token (the break-glass path of G1, Section 4.6).
   - Create a new client and token per person, plus new `metrics:read` and `audit:read` tokens for Mint, and deliver them.
   - V3-5d writes the exact SQL into the runbook and tests it against an agent test database.
   - Possible later generic product feature, not in V3-5: `coordinator admin revoke-all` with local database access.
7. **Re-enroll workers** (this is also the undo of `worker distrust`, Section 21.4).
   - Mint: install the new `ca.crt`, create a new enrollment token, run `worker enroll`, and approve the new node after checking its fingerprint (runbook Steps 10 to 14). Do the same for `zorin-1` on the rebuilt Zorin.
8. **Other secrets that were on Zorin.**
   - On Mint: new `mcbackup` Samba password, then re-enable it.
   - New Tailscale login for Zorin (new node key).
   - New SSH host keys (fresh install).
   - Any key or password that lived on Zorin: the owner's SSH keys, GitHub tokens, the owner's own Samba password if it was in the keyring.
9. **Check Mint.** Look at what the hacked coordinator could make Mint do. It could hand out only allowlisted in-process tasks (containers are off on Mint, Section 19.1). Look in Mint's journal for unexpected tasks in the attack window.
10. **Prove it works.**
    - `/readyz`, both workers `HEALTHY`, a job `SUCCEEDED`.
    - Prometheus `up == 1`.
    - A backup arrives in `archive/` through the mover.
    - **Reset the audit puller's cursor before it runs again** (it was stopped in step 1). The owner reads `SELECT max(id) FROM audit_events` on the restored database (`0` if empty) and starts the puller on Mint once with `--reset-cursor <that id>`. It then starts a new file and pulls only the new database's events. If the reset is forgotten, the anchor check (Section 20.2) stops the puller with `audit sequence changed` instead of skipping events. The old file keeps the events of the attack window for step 11.
11. **Record** it in `docs/runs/<date>-incident.md`: timeline, chosen dump, data lost, time taken.

### 20.5 How long it takes, against the 1-hour RTO

[Proposed; placeholder estimates, **not measured**; ADR-0012 forbids presenting them as results]

| Step | Placeholder |
|---|---|
| 1–2 isolate, find the safe point | 15–30 min |
| 3 reinstall OS with encryption, Docker, Go, clone, build | 90–180 min |
| 4 database and restore | 15–30 min (dump size unknown, Section 4.4) |
| 5–6 new CA, revoke everything, new tokens | 20–40 min |
| 7–8 re-enroll workers, other secrets | 30–60 min |
| 9–10 check Mint, prove it works | 20–30 min |
| **Total** | **about 3 to 6 hours** |

**Honest answer:** a compromise cannot meet the 1-hour RTO. The reinstall alone takes longer, and Section 2 already put "reinstalling the OS" outside the hour. The 1-hour RTO stays the target for the database-loss case (Sections 2 and 4).

**Target after a compromise** [Decided: owner, 2026-12-18, OD-66]:
- It is each deployment's own choice. Some restart the same day; some stay down for days to investigate.
- MiniCloud supplies the tools (this runbook, the scripts, append-only backups, the off-machine audit copy, `worker distrust`) and enforces no time.
- **The owner's own target is "same day"**, which the placeholder total of 3 to 6 hours fits.
- Principle: *"the coordinator controls the workers, but the user must control the coordinator."* The first rehearsal (planned, after V3-5f) times steps 4 to 7 on a spare disk or a fresh virtual machine and replaces the placeholders.

### 20.6 Machine hardening

[Executed on Zorin, read-only, for "exists"; Mint not checked]

| Item | Zorin today | Proposed | Exists or new |
|---|---|---|---|
| Security updates | `unattended-upgrades` enabled and active; `APT::Periodic::Unattended-Upgrade "1"` [Executed] | Keep. Also update Docker images on a schedule: `postgres:16-alpine` is pinned (ADR-0009), so update it deliberately and re-run the drill | updates exist; image routine new |
| Disk encryption | **None**: root is plain `ext4` on `nvme0n1p2`, no LUKS [Executed: `lsblk`] | Full-disk encryption (LUKS) at the next reinstall. A stolen laptop now gives away the database, `ca.key` and every local dump. Adding it in place needs a reinstall | new (owner) |
| Accounts | Owner `neelesh` is in `sudo`, `docker`, `sambashare` [Executed: `id`] | Coordinator under `minicloud`, not in `docker` (Section 20.3). Keep the owner's account out of daily root use where possible; `docker` membership is root-equivalent [Inferred] | new |
| Firewall | `ufw` active, default deny, `IPV6=yes` (Section 1.1); already done [Decided: owner, 2026-12-18] | Per-interface rules (Section 14.4); Tailscale access rule if `ts-input` bypasses `ufw` | exists; changes new |
| SSH server | Running; `KbdInteractiveAuthentication no`; `PasswordAuthentication` not set, which means **yes** by default [Executed: `grep`; default Inferred]; port 22 open only to Mint | `PasswordAuthentication no` and keys only. Or turn the SSH server off if Mint no longer needs `scp` from Zorin | new (owner) |
| Secrets on disk | TLS files `0600`, `.env` ignored by git, tokens in `0600` files (runbook) | Move to `/etc/minicloud/` for the `minicloud` account (Section 20.3) | exists; move new |
| Backups the attacker cannot delete | none | Drop box and mover (Section 20.1) | new |
| Off-machine audit and metrics | none | Section 20.2, Section 16 | new |
| Mint | not checked by this ADR | The same list applies on Mint. It holds `archive/`, the audit copy and the `metrics:read`/`audit:read` tokens. Owner check in V3-5g | new (needs Mint) |

## 21. Worker-side kill switch: `worker distrust`

**Requirement** [Decided: owner, 2026-12-18]:
- **Option A now, in V3-5, as a generic product feature.** One command on a worker stops it and removes its trust in the current CA and coordinator. The worker then cannot reconnect, even if systemd restarts it, until it is re-enrolled with a new CA. No restart loop under the systemd unit. It must say how to undo it, needs a test, and must be usable remotely by the owner.
- **Option B later, in its own ADR.**
- **Option C is not chosen.**

### 21.1 What exists today

[Decided: code, confirmed by code reading]

| Item | Exists |
|---|---|
| Node key and certificate in the node state directory (`node.crt`, `node.key`, or the paths in `MINICLOUD_NODE_CERT_FILE` / `MINICLOUD_NODE_KEY_FILE`) | yes (`internal/worker/enroll.go:38-70`) |
| The worker trusts the coordinator only through `MINICLOUD_CA_FILE` | yes (`internal/worker/enroll.go:74-104`) |
| The worker stops on the first 401, which happens when the **coordinator** revokes the node | yes (`rejectWatch`, `internal/worker/enroll.go:111-123`) |
| A worker-side way to stop trusting a coordinator | **no** |
| Mint's unit restarts on any error exit, at most 5 starts in 10 minutes, then stays failed | yes (`deployments/systemd/minicloud-worker.service`) |

Today the only worker-side action is `systemctl stop`. That survives until the next boot or `systemctl start`. After that the worker trusts the hacked coordinator again, because its CA file and node key are unchanged.

### 21.2 Design

[Proposed; slice V3-5j; **generic product feature**; no Tailscale or owner logic]

```text
worker distrust [--reason <text>] [--state-dir <dir>] [--ca-file <file>]
```

`--state-dir` and `--ca-file` default to `MINICLOUD_NODE_STATE_DIR` (or the platform default) and `MINICLOUD_CA_FILE`, so the command needs no coordinator URL and no network. The command does, in this order, and each step is safe to repeat:

0. **Check the state directory.** It prints the state directory and CA file it uses. If the directory holds no node identity (`node.key`, `node.crt`), no earlier `DISTRUSTED` marker and no `distrusted-cas`, it writes nothing and exits 1 with `no node identity in <dir>; pass the service's --state-dir`. A wrong directory, for example the default one when the unit sets `MINICLOUD_NODE_STATE_DIR`, would otherwise leave the running service untouched while reporting success. A second run in the right directory finds the marker, the list or the kept `node.crt` (step 3) and stays safe to repeat. Counting `distrusted-cas` does not weaken the check: only this command ever writes that file, so a directory holding it is one this command already ran in.
1. **Record the distrusted CA.** It parses **every** certificate in `--ca-file` (each PEM `CERTIFICATE` block) and appends the SHA-256 of each certificate's DER bytes (`x509.Certificate.Raw`) to `distrusted-cas` in the state directory (`0600`, one line per certificate, with UTC time and the reason). It hashes certificates, not the file: the same CA re-encoded (other line breaks, comments, a different order, or bundled with other certificates) gives the same fingerprints. A file with no parsable certificate is refused (exit 1, nothing written). The list only grows: a CA once distrusted is never trusted again by this worker.
2. **Write the marker** `DISTRUSTED` in the state directory (`0600`, same content).
3. **Destroy the node identity.** It deletes `node.key` and `node.crt` (and any half-finished renewal pair, `internal/worker/enroll.go:353-375`). Without the key, the old identity cannot be used again by this worker or anyone who later copies the directory.
4. **Print** what it did and the undo (Section 21.4). Exit 0.

**When a step fails** (fix round 1; for example a disk filled through the backup drop box), the command does as much as it can and never stops at the first failure:

- A failed list write, marker write or removal is recorded and every later step still runs. A half-written last line of `distrusted-cas` is ended with a line break before the next append, so it cannot swallow the next fingerprint.
- If the full marker cannot be written, it writes an empty `DISTRUSTED`; the worker treats a marker it cannot read as distrusted, so the running worker still stops with 78. A later run replaces the empty marker with the full one.
- The node key is always removed if it can be. `node.crt` is removed last: if after the retry below neither the marker nor the list exists, `node.crt` is kept, because it is public and useless without the key, and it is what lets the second run pass step 0. With the identity in override paths (`MINICLOUD_NODE_CERT_FILE`) there is no `node.crt` in the state directory to keep; that case still needs the marker or the list.
- After the removals, which free a little space, each failed write is retried once.
- If any step still failed, it exits 1, names each failed step, and prints what to do now: stop the service (`systemctl stop <worker-unit>`), free disk space, and run the same command again. The second run finishes the distrusted state.
- A wrong CA file or a wrong directory still refuses before any write, as above.

The worker binary obeys the marker in two places:

- **At startup**, before any network call: if `DISTRUSTED` exists, or if **any** certificate in `MINICLOUD_CA_FILE` has its DER fingerprint in `distrusted-cas`, the worker logs `worker distrusted: <time> <reason>; re-enroll with a new CA (worker enroll)` and exits with **status 78** (`EX_CONFIG`).
- **While running:** the agent checks for the marker once per second [placeholder] with a plain `stat`, so no new dependency is needed. When the marker appears, the worker:
  - cancels running attempts through their context and stops any container through the existing executor cancel path;
  - sends **nothing more** to the coordinator: no result, no heartbeat, no decline, no graceful drain. The coordinator is not trusted any more, and its leases simply expire;
  - exits with status 78.
  - It does **not** use the SIGTERM path, because that one drains and reports to the coordinator.

**systemd, no restart loop:** the worker unit template gains `RestartPreventExitStatus=78`. `Restart=on-failure` then does not restart after status 78, and a manual `systemctl start` exits 78 again at once [Inferred: `systemd.service(5)`]. The existing `StartLimitBurst=5` stays as a backstop. The local worker unit on Zorin (Section 19.1) gets the same line.

**Why not just `systemctl stop` / `disable`:** those depend on systemd and are undone by a `start` or a reinstall. Destroying the key and blacklisting the CA is undone only by a new enrollment against a different CA.

### 21.3 Remote use

[**Owner setup only**] The owner needs a way into Mint from anywhere. Examples:
- Tailscale SSH, enabled on Mint.
- `openssh-server` on Mint, keys only, reachable over Tailscale.

The owner then runs one command, from a phone or a laptop:

```bash
ssh blazeee@100.86.149.114 '/home/blazeee/minicloud/worker distrust --ca-file /home/blazeee/minicloud/ca.crt --reason "coordinator compromised"'
```

- It runs as `blazeee`, the account of Mint's worker. Mint's unit sets no `MINICLOUD_NODE_STATE_DIR` (`deployments/systemd/minicloud-worker.service`), so the command uses the same default state directory as the service.
- **A unit that sets `MINICLOUD_NODE_STATE_DIR`** (any deployment, and `zorin-1`, Section 19.1): the unit's environment is not in an SSH shell, so the command must get the same directory with `--state-dir`, and run as the unit's account. The runbook reads both from the unit first and pastes them in:

  ```bash
  systemctl show -p User -p Environment minicloud-worker-local
  sudo -u minicloud /usr/local/lib/minicloud/worker distrust --state-dir /var/lib/minicloud-worker --ca-file /etc/minicloud/tls/ca.crt --reason "coordinator compromised"
  ```

  If the directory is wrong, step 0 of Section 21.2 refuses with exit 1 instead of reporting success. The runbook then checks `systemctl status` of the unit for status 78.
- It needs no `sudo` and no network to Zorin, so it works while Zorin is unreachable or hostile.
- Whether Mint has an SSH server today is unknown; V3-5g sets one up and records it (needs Mint).

### 21.4 Undo: re-enroll with a new CA

[Proposed] The runbook of Section 20.4 steps 5 and 7:
1. Put the **new** `ca.crt` in place.
2. Create an enrollment token on the rebuilt coordinator.
3. Run `worker enroll --token-file <file>`.

`worker enroll` refuses while any certificate in `MINICLOUD_CA_FILE` has its DER fingerprint in `distrusted-cas`, with the message `this CA was distrusted on <time>; install the new CA first`. Once enrollment succeeds against a CA that is not on the list, it removes `DISTRUSTED` (the list stays), and the service can be started again. It checks the list again just before removing the marker: if a distrust of this CA landed during the enrollment, it keeps the marker, deletes the new key and certificate, and returns the same refusal.

There is no `undistrust` command. Trusting the same CA again would defeat the purpose, and a mistaken distrust requires making a new CA on the coordinator—which ends every node certificate it signed, so every worker must re-enroll and every `mc` client and server certificate moves to the new `ca.crt`.

### 21.5 Tests (planned, V3-5j)

[Proposed] Table-driven, `-race`, each with a mutation proof (`AGENTS.md` section 6):

- `distrust` writes the marker and the CA fingerprints, deletes `node.key` and `node.crt`, and running it twice gives the same state.
- A CA file with two certificates records both. The same CA re-encoded (other line breaks, extra text between blocks, another order) is still refused at startup and by `worker enroll`. A CA file with no certificate is refused with nothing written.
- `distrust` with a state directory that holds no node identity and no marker exits 1 and writes nothing; with `--state-dir` set to the service's directory it succeeds.
- Startup with the marker: exit status 78, and **zero requests** reach a test HTTPS server (`httptest` with a request counter).
- Startup with a CA that is on `distrusted-cas` but no marker: exit 78.
- A running agent with an in-process attempt: marker written, the agent exits 78 within 2 s, and the test server sees **no** result, heartbeat or decline after the marker time.
- `worker enroll` against a distrusted CA is refused. Against a new CA it succeeds and clears the marker.
- The unit template contains `RestartPreventExitStatus=78` (a check in the style of the existing docs tests).
- **Owner check in V3-5g, needs Mint:** run `distrust` over SSH. `systemctl status minicloud-worker` then shows the unit failed with status 78 and not restarting; a manual `start` exits 78 again. Undo by re-enrolling against a throwaway CA, or wait for a real rebuild.

### 21.6 Option B, later (own ADR): signed "stop trusting this coordinator" notice

[Proposed as future work; not V3-5]

**Idea:**
- An **emergency key**, made offline and never stored on Zorin, signs a short notice: "stop trusting the CA with fingerprint X, issued at time T".
- Every worker has the emergency **public** key and checks a **second channel** for notices on its own. Examples: a file on a web host, a DNS TXT record, a Git repository.
- When it sees a valid notice for its CA, it runs the same steps as `worker distrust`.
- Advantage: one action stops every worker, including ones the owner cannot reach by SSH.

**Risks the later ADR must answer:**
- **Keeping the key safe and usable:** offline, but at hand in an emergency, with a backup. Losing it removes the feature; theft gives an attacker a way to stop every worker (a denial of service).
- **The second channel:** it must not depend on the coordinator or Zorin. Workers must reach it from every network. Replay must be prevented (time and CA fingerprint in the notice). It must fail safe: an unreachable channel means "keep working", never "distrust".
- **Rollout:** each worker needs the public key at enrollment, and a key change needs its own procedure.

### 21.7 Option C, considered, not chosen

[Decided: owner, 2026-12-18] Automatic distrust when the coordinator "behaves suspiciously" (for example odd task types, bursts of work, certificate changes). Not chosen:
- **False positives** would stop workers during normal operation.
- A careful attacker can **stay inside** any rule.
- The rule itself becomes a lever an attacker can pull to **stop the cluster**.
