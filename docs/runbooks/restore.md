# Runbook: restore drill and real restore on machine 1

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Section 4 (and Sections 3.2, 3.6 and 3.7 for the
dump, `.sha256` and `.counts` files). Slice V3-5b. Dumps come from [the backup runbook](backup.md).

This runbook has two procedures. **Do not confuse them.**

| Part | What it does | Touches the live database? |
|---|---|---|
| [A. Restore drill](#part-a-restore-drill-regular-safe) | Restores a dump into a throwaway container, checks it, removes everything | **No** |
| [B. Real restore](#part-b-real-restore-replaces-the-live-database) | Replaces a broken `minicloud` database with a dump | **Yes**: owner only, after deciding to restore |
| [C. Lost admin token (G1)](#part-c-break-glass-lost-admin-token-after-a-restore-g1) | Disables the restored admin client whose token is lost, bootstraps a new one | Yes, after Part B |
| [D. New disk or new machine](#part-d-new-disk-or-new-machine) | Rebuilds machine 1 and restores the newest dump from Mint's `archive/` | Yes: there is no other database left |

Agents rehearse Part A only, with a dump of their own `minicloud_<agent>_test` database (AGENTS.md Hard rule 12).
Parts B, C and D are owner steps; no agent runs them.

## Part A: restore drill (regular, safe)

`scripts/restore-drill.sh` does ADR-0028 Section 4.2 steps 1 to 8:

1. copies the dump, `.sha256` and `.counts` into a new `~/minicloud-drill/<UTC>.XXXXXX/` (`0700`) and checks the
   checksum; a mismatch stops before any container starts. With `--no-counts` there is no `.counts` to copy;
2. starts `minicloud-restore-drill` from `postgres:16-alpine` with `--rm`, `--tmpfs /var/lib/postgresql/data`
   (no volume) and no published port; its random password is only in `pg.env` (`0600`, `--env-file`);
3. `pg_restore --create --exit-on-error --no-owner --no-privileges` inside it;
4. compares the row counts with the `.counts` file (same query file, `scripts/backup-counts.sql`; with
   `--no-counts` it skips only this comparison and says so in the PASS line), checks
   `max(version)` and `count(*)` of `schema_migrations` against the `schema<N>` in the name and the migration
   files of this checkout up to `N`, and that every job has `job_events`;
5. and 6. only with `--serve`: publishes the drill server on `127.0.0.1:5434` only, runs `./bin/migrate`
   (must say `0 migrations applied`), starts `./bin/coordinator` on `127.0.0.1:18080` with `AUTH_MODE=off`, one
   `./bin/worker`, submits one `echo` job and waits for `SUCCEEDED`;
7. prints one timed result line;
8. removes the container, the drill directory and the processes, on success, on failure and on Ctrl-C.

It refuses a container name that does not start with `minicloud-restore-drill`, the live container's name
(`MINICLOUD_PG_CONTAINER`, default `minicloud-postgres`), and an existing container of the drill name (it does not
remove a container it did not start).

### A1. Run it (owner, with the real dump; agents, with their own test dump)

Pick the dump: the newest local one in `~/minicloud-backups/` (it has `.dump`, `.sha256` and `.counts`), or the
newest in `/srv/minicloud/archive/` on Mint for the disaster case.

```bash
cd ~/MiniCloud
make build                                   # only for --serve
ls -t ~/minicloud-backups/minicloud-*.dump | head -n 1
time ./scripts/restore-drill.sh --serve ~/minicloud-backups/minicloud-<UTC>-schema<N>.dump
```

**A dump from Mint's `archive/`** has only the `.dump` and `.dump.sha256`: `backup-db.sh copy` never sends the
`.counts` file, and the mover archives only those two (see [the backup runbook](backup.md)). On Mint, copy both to
`~/minicloud-restore/` on Zorin (time the copy), then on Zorin run the drill in a fresh terminal without `mc.env`
loaded and pass `--no-counts` (verified on 2026-12-23, [restore drill record](../runs/2026-12-23-restore-drill.md)):

```bash
# On Mint:
tar -cf - <dump> <dump>.sha256 | ssh <user>@<machine 1> 'mkdir -p -m 700 minicloud-restore && tar -xf - -C minicloud-restore'

# On Zorin (in a fresh terminal without mc.env loaded):
time ./scripts/restore-drill.sh --serve --no-counts ~/minicloud-restore/minicloud-<UTC>-schema<N>.dump
```

`--no-counts` skips only the comparison with `.counts`. Checksum, `pg_restore`, schema version, job history and
(with `--serve`) the served job are still checked, the restored counts are printed, and the PASS line starts with
`COUNTS NOT COMPARED (--no-counts);`. Without the flag, a missing `.counts` fails and the message names the flag.

Without `--serve` the drill runs steps 1 to 4 and 7, 8 only (no binaries, no published port), and passes for an older dump from a newer checkout (it checks only migration files up to `schema<N>`).

**Older dumps with `--serve`:** `--serve` requires `./bin/migrate` to print `0 migrations applied`, so it fails on an older dump run from a newer checkout (for example a `schema17` dump on a `schema18` checkout fails with `FAIL restore drill: migrate changed the restored schema: Successfully applied 1 migration(s).`). To run `--serve` on an older dump, use a checkout (or detached worktree) of the release that matches `schema<N>`, for example `v1.5.0` for `schema17`, and run `make build` there first:

```bash
git worktree add --detach ~/mc-drill-v1.5.0 v1.5.0
cd ~/mc-drill-v1.5.0 && make build
./scripts/restore-drill.sh --serve ~/minicloud-backups/minicloud-<UTC>-schema17.dump
cd ~/MiniCloud && git worktree remove ~/mc-drill-v1.5.0
```

**Expected output** (agent rehearsal, V3-5b report; the counts are the dump's):

```text
restored counts: schema_version|17 jobs|2 attempts|0 ... jobs_state_QUEUED|2
PASS restore drill: minicloud-<UTC>-schema17.dump (<bytes> bytes) into minicloud, schema 17; copy+checksum 0.052s, start 2.499s, pg_restore 0.265s, checks 0.344s, serve 0.705s; total 3.867s
```

The exit status is 0 only with a `PASS restore drill` line. Every failure prints exactly one
`FAIL restore drill: <reason> (after <time>)` line and exits non-zero:

| `FAIL` reason | Meaning, what to do |
|---|---|
| `checksum mismatch` | The copy is damaged. Take the next older dump, or copy it again from Mint. |
| `missing <name>.sha256 next to the dump` | Copy the `.dump` and its `.sha256` together. |
| `missing <name>.counts next to the dump (... run again with --no-counts)` | Normal for a dump from Mint's `archive/`: run again with `--no-counts`. For a local dump, the `.counts` file was lost: `--no-counts` works too. |
| `pg_restore failed` | The archive does not restore (for example truncated). Take the next older dump. |
| `row counts differ` | The `count <` / `count >` lines above show which table differs (`<` file, `>` restored). The dump is not the data that was counted: do not use it. |
| `schema version\|migrations is ...` | The dump's schema does not match its name, or this checkout has a different number of migration files: check out the commit that matches `schema<N>`. |
| `container ... not ready after 60s` | Docker or the image is broken; `docker run --rm postgres:16-alpine true` shows why. |
| `a container named minicloud-restore-drill already exists` | An earlier drill was killed hard (`kill -9`). Check it is a drill (`docker ps -a`), then `docker rm -f -v minicloud-restore-drill`. |
| `port 127.0.0.1:<port> is already in use` | Free it, or set `MINICLOUD_DRILL_PG_PORT` / `MINICLOUD_DRILL_HTTP_PORT`. |
| `interrupted` | Ctrl-C. Everything was removed. |
| `cleanup left ...` | Run the command the line prints. |

Settings: `MINICLOUD_DRILL_CONTAINER` (`minicloud-restore-drill[-<suffix>]`), `MINICLOUD_DRILL_DIR` (default
`~/minicloud-drill`), `MINICLOUD_DRILL_READY_SECONDS` (default 60), `MINICLOUD_DRILL_PG_PORT` (default 5434),
`MINICLOUD_DRILL_HTTP_PORT` (default 18080).

### A2. Check nothing is left

```bash
docker ps -a --filter name=minicloud-restore-drill --format '{{.Names}}'   # nothing
ls -A ~/minicloud-drill                                                    # nothing
```

### A3. Record it

Owner drills go to `docs/runs/<date>-restore-drill.md` (ADR-0028 Section 4.5): the dump name and size, the copy
time from Mint, the full output of the drill, the commit of the checkout, and whether the total plus the copy time
is within the 1-hour RTO (Section 2). When: once for the V3 gate (V3-5f), before every release that adds a
migration, and at least every 3 months.

## Part B: real restore (replaces the live database)

> **Owner only. This changes the live `minicloud` database.** Use it only after deciding that the live database is
> broken (a bad migration, a damaged volume, lost data). The broken database is renamed, never dropped
> (AGENTS.md Hard rule 10); deleting it later is a separate owner decision.

As in ADR-0028 Section 4.3 (amended in V3-5b-fix1): the restored database ends up **named `minicloud`** (the
broken one is renamed away), instead of pointing `MINICLOUD_DATABASE_URL` at `minicloud_restored_<date>`.
Reason: `scripts/backup-db.sh` dumps the database named `minicloud` (its name guard accepts no
`minicloud_restored_*` name), so otherwise the 6-hourly backups would keep dumping the broken database. No `.env`
change is needed this way.

All commands run on machine 1 through `docker exec` on the live container (no URL, no password). Replace
`<date>` with today's date as `YYYYMMDD`, and `<dump>` with the full path of the chosen dump.

### B1. Prove the dump first (about as long as a drill)

```bash
cd ~/MiniCloud && ./scripts/restore-drill.sh <dump> | tee ~/restore-<date>-drill.log
```

For a dump from Mint's `archive/` (no `.counts`), add `--no-counts` before `<dump>`. Go on only after
`PASS restore drill`. This proves checksum, restore, schema and (without `--no-counts`) counts without touching the
live container; a dump that fails here would also fail below. B3 compares against the `restored counts:` line this
run saved.

### B2. Restore into a new database next to the broken one

```bash
docker exec minicloud-postgres sh -c 'createdb -U "$POSTGRES_USER" "$1"' sh minicloud_restored_<date>
docker exec -i minicloud-postgres sh -c 'pg_restore -U "$POSTGRES_USER" -d "$1" --exit-on-error --no-owner --no-privileges' sh minicloud_restored_<date> < <dump>
```

`--create` is left out on purpose: it would restore into the name stored in the dump, `minicloud`, the broken one.
`--no-owner --no-privileges` matches the drill so the restore still succeeds on a new machine whose `POSTGRES_USER` differs from the old machine's.
On an error, drop only the new database (`dropdb -U "$POSTGRES_USER" minicloud_restored_<date>` through the same
`docker exec`) and start B2 again.

### B3. Check the restored copy against the drill's counts

```bash
docker exec -i minicloud-postgres sh -c 'psql -X -U "$POSTGRES_USER" -d "$1" -At -f -' sh minicloud_restored_<date> < scripts/backup-counts.sql | LC_ALL=C sort | paste -sd' ' - | diff - <(sed -n 's/^restored counts: //p' ~/restore-<date>-drill.log | tr ' ' '\n' | LC_ALL=C sort | paste -sd' ' -) && echo COUNTS OK
```

Expected: `COUNTS OK`. The drill restored the same file, so the counts must be the same; with a `.counts` file the
drill already compared them with the counts taken in the dump's own snapshot.

### B4. Swap the names (coordinator stopped)

Stop the coordinator first (`sudo systemctl stop minicloud-coordinator` when running as the `minicloud` service per [Coordinator & Local Worker](coordinator.md), or Ctrl-C in its terminal if started manually). Workers keep retrying and reconnect by themselves.

```bash
docker exec -i minicloud-postgres sh -c 'psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres' <<'SQL'
ALTER DATABASE minicloud RENAME TO minicloud_broken_<date>;
ALTER DATABASE minicloud_restored_<date> RENAME TO minicloud;
SQL
```

`database "minicloud" is being accessed by other users`: something is still connected (the coordinator, a
backup run, an open `psql`). Stop it and run the block again. If the first line failed, nothing changed; if only the second failed, run the second line alone.

### B5. Start and check

Run `migrate` (when running as the `minicloud` service, use `systemd-run` with `/etc/minicloud/coordinator.service.env` as in [Coordinator & Local Worker](coordinator.md#6-upgrading-generic-on-zorin); for a manual run, load `.env` and run `./bin/migrate`):

```bash
./bin/migrate        # manual run with MINICLOUD_DATABASE_URL in the environment
```

Expected: `Database is already up to date. 0 migrations applied.` (or the migrations newer than the dump, if the
checkout is newer). Start the coordinator (`sudo systemctl start minicloud-coordinator` or manual start); `curl -fsS https://<coordinator>/readyz` (or `http://127.0.0.1:8080/readyz`
with auth off) answers, and its log shows `schema_version`. Submit one job and wait for `SUCCEEDED`. That is the
end of the RTO clock (ADR-0028 Section 2).

After the restore [Inferred, ADR-0028 Sections 3.6 and 4.3]:
- Leases live at dump time expire and are retried (at-least-once, ADR-0014).
- **Every API token, node credential and enrollment token that was live at dump time works again**, including one
  revoked after the dump. Revoke those again (the audit log of the broken database, `minicloud_broken_<date>`,
  shows which).
- The admin token file must match the restored database. If it was lost, use Part C.
- Run `./scripts/backup-db.sh dump` once by hand, so the next dump is of the restored database.

## Part C: break-glass, lost admin token after a restore (G1)

> **Owner only, on the restored `minicloud` database.** `coordinator admin bootstrap` refuses while any enabled
> client holds `admin` (`internal/storage/postgres/auth.go`, `BootstrapAdmin`). If `~/.config/minicloud-tls/admin.tok`
> is lost together with the database, the restored admin client has a token nobody has.

1. List the enabled admin clients:

   ```bash
   docker exec minicloud-postgres sh -c 'psql -X -U "$POSTGRES_USER" -d minicloud -c "SELECT id, name, created_at FROM api_clients WHERE disabled_at IS NULL AND '"'"'admin'"'"' = ANY (scopes)"'
   ```

2. Disable the one whose token is lost (use the `name` from step 1):

   ```bash
   docker exec -i minicloud-postgres sh -c 'psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d minicloud' <<'SQL'
   UPDATE api_clients SET disabled_at = now() WHERE name = '<name>' AND disabled_at IS NULL;
   SQL
   ```

   Expected: `UPDATE 1`. Disabling (not deleting) keeps its audit history.

3. Bootstrap a new admin with a **new** name (names are unique; the old row keeps its name), token straight into a
   `0600` file:
   - When the coordinator runs as the `minicloud` service with `/etc/minicloud/coordinator.service.env` and `/etc/minicloud/tls/`, use the `sudo systemd-run --uid=minicloud` `admin bootstrap` command in [Coordinator & Local Worker](coordinator.md#3-install-and-start-the-coordinator-unit-generic-template-owner-setup-on-zorin) with `--name owner-<date>`.
   - For a manual setup using `.env`:

     ```bash
     cd ~/MiniCloud
     (set -a; . ./.env; set +a; umask 077; set -C; ./bin/coordinator admin bootstrap --name owner-<date> > "$HOME/.config/minicloud-tls/admin.tok")
     stat -c '%a %s %n' "$HOME/.config/minicloud-tls/admin.tok"
     ```

   Expected: a line starting with `600` and a size above 0. `cannot overwrite existing file`: an old token file is
   still there; move it away first. `an enabled admin client already exists`: step 2 missed a client; repeat step 1.

## Part D: new disk or new machine

> **Owner only.** Use it when machine 1's disk or the whole machine is gone and the database exists only as dumps
> in Mint's `/srv/minicloud/archive/`. **If the machine may have been hacked, follow
> [The Coordinator Machine Was Hacked](coordinator-compromised.md) instead**: it rebuilds the same way but also rotates every credential. Everything in this part is
> `[Not run]`; no agent can run it.

What was lost with the disk, and what replaces it:

| Lost | In a backup? | Replace it with |
|---|---|---|
| The database | Yes: the dumps in Mint's `archive/` (`.dump` and `.sha256` only, no `.counts`) | Steps D3 to D6 |
| `~/MiniCloud/.env` (database password and URL) | No | A new one from `.env.example`, step D2 |
| The CA (`ca.key`, `ca.crt` in `/etc/minicloud/tls/` or `~/.config/minicloud-tls/`) and the server certificate | No | **A new CA**, step D7 |
| `~/.config/minicloud-tls/admin.tok` | No (its digest is in the dump) | Part C after the restore |
| `~/minicloud-backups/` and `sent.list` | No (the dumps are on Mint) | `backup-db.sh` recreates them, step D8 |
| Tokens held by others (Mint's `metrics:read` and `audit:read` tokens, people's `mc` tokens) | Their digests are in the dump | Nothing: they work again once their machine trusts the new `ca.crt` |

Steps:

1. **D1. Install** `[Not run]`. OS, Docker (`docker-ce` from Docker's apt repository, ADR-0024 Section 1.2), Go
   1.27.4 and git. Clone the repository and check out a commit whose newest migration is at least the dump's
   `schema<N>` (the drill counts only migration files up to `N`), then `make build`.
2. **D2. Settings** `[Not run]`. `cp .env.example .env` (mode `0600`), choose a **new** `POSTGRES_PASSWORD` and put
   the same password in `MINICLOUD_DATABASE_URL`. For the `minicloud` service, create `/etc/minicloud/coordinator.service.env` as in [Coordinator & Local Worker](coordinator.md#2-environment-file-generic-format-owner-setup-values).
3. **D3. Empty database** `[Not run]`. `make db-up`. On a new volume the container creates the empty `minicloud`
   database (`POSTGRES_DB`) and `minicloud_test`. Check that `minicloud` is empty before going on:

   ```bash
   docker exec minicloud-postgres sh -c 'psql -X -U "$POSTGRES_USER" -d minicloud -At -c "SELECT count(*) FROM pg_class c JOIN pg_namespace s ON s.oid = c.relnamespace WHERE s.nspname = '"'"'public'"'"'"'
   ```

   Expected: `0`.
4. **D4. Copy the dump** `[Not run: needs Mint]`. Take the newest `minicloud-<UTC>-schema<N>.dump` and its
   `.dump.sha256` from Mint's `archive/` into `~/minicloud-restore/` (`0700`), for example on a USB disk or over
   SSH once the new machine is on the tailnet. Then `cd ~/minicloud-restore && sha256sum -c <name>.dump.sha256`.
5. **D5. Drill** `[Not run]`. Part A with `--no-counts`, saving the output as in B1:
   `./scripts/restore-drill.sh --no-counts ~/minicloud-restore/<name>.dump | tee ~/restore-<date>-drill.log`.
   Go on only after `PASS restore drill: COUNTS NOT COMPARED (--no-counts); ...`.
6. **D6. Restore** `[Not run]`. Part B steps B2 to B5. The coordinator is not running yet, so B4 needs no stop;
   it renames the **empty** database to `minicloud_broken_<date>` (empty, deleting it later is an owner decision).
   B5's `./bin/migrate` applies any migrations newer than the dump.
7. **D7. New CA** `[Not run]`. The old CA key is gone with the disk, so the server cannot get a certificate the
   workers and clients trust. Run `./bin/coordinator ca init` and `./bin/coordinator ca issue-server` with every
   host name, install the TLS files into `/etc/minicloud/tls/` and start the coordinator service as in [Coordinator & Local Worker](coordinator.md#1-account-directories-and-binaries-owner-setup-sudo-once-on-zorin) and [Section 3](coordinator.md#3-install-and-start-the-coordinator-unit-generic-template-owner-setup-on-zorin). What a new
   CA means is ADR-0028 Section 20.4 steps 5 and 7: every node certificate signed by the old CA stops working,
   every worker re-enrolls against the new `ca.crt` ([worker-distrust.md](worker-distrust.md) section 4, steps 2 to
   5, without the distrust), and every `mc` client and Mint's Prometheus and audit puller get the new `ca.crt`.
   Unlike Section 20.4, the restored tokens need **no** rotation: nobody else had the database. Then Part C for
   the admin token.
8. **D8. Backups and Mint** `[Not run: needs Mint]`.
   - Set up the backup units and the drop-box mount again ([the backup runbook](backup.md)), then run
     `./scripts/backup-db.sh dump` once by hand. The first `copy` finds no `sent.list`, starts a new one and sends
     the new dump.
   - Reset the audit puller's cursor on Mint as in ADR-0028 Section 20.4 step 10: the restored `audit_events` end
     at the dump time, so without the reset the puller stops with `audit sequence changed`.
9. **D9. Prove it works and record it** `[Not run]`. As ADR-0028 Section 20.4 steps 10 and 11: `/readyz`, both
   workers `HEALTHY`, a job `SUCCEEDED`, a backup arriving in `archive/`; then `docs/runs/<date>-restore.md` with
   the dump used, the data lost since it and the time taken.
