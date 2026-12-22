# Runbook: restore drill and real restore on machine 1

Design: [ADR 0028](../adr/0028-operations-backup-metrics.md) Section 4 (and Sections 3.2, 3.6 and 3.7 for the
dump, `.sha256` and `.counts` files). Slice V3-5b. Dumps come from [the backup runbook](backup.md).

This runbook has two procedures. **Do not confuse them.**

| Part | What it does | Touches the live database? |
|---|---|---|
| [A. Restore drill](#part-a-restore-drill-regular-safe) | Restores a dump into a throwaway container, checks it, removes everything | **No** |
| [B. Real restore](#part-b-real-restore-replaces-the-live-database) | Replaces a broken `minicloud` database with a dump | **Yes**: owner only, after deciding to restore |
| [C. Lost admin token (G1)](#part-c-break-glass-lost-admin-token-after-a-restore-g1) | Disables the restored admin client whose token is lost, bootstraps a new one | Yes, after Part B |

Agents rehearse Part A only, with a dump of their own `minicloud_<agent>_test` database (AGENTS.md Hard rule 12).
Parts B and C are owner steps; no agent runs them.

## Part A: restore drill (regular, safe)

`scripts/restore-drill.sh` does ADR-0028 Section 4.2 steps 1 to 8:

1. copies the dump, `.sha256` and `.counts` into a new `~/minicloud-drill/<UTC>.XXXXXX/` (`0700`) and checks the
   checksum; a mismatch stops before any container starts;
2. starts `minicloud-restore-drill` from `postgres:16-alpine` with `--rm`, `--tmpfs /var/lib/postgresql/data`
   (no volume) and no published port; its random password is only in `pg.env` (`0600`, `--env-file`);
3. `pg_restore --create --exit-on-error --no-owner --no-privileges` inside it;
4. compares the row counts with the `.counts` file (same query file, `scripts/backup-counts.sql`), checks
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

Pick the dump: the newest in `/srv/minicloud/archive/` on Mint for the disaster case (copy it, with its
`.sha256` and `.counts`, to Zorin first and time the copy), or the newest local one:

```bash
cd ~/MiniCloud
make build                                   # only for --serve
ls -t ~/minicloud-backups/minicloud-*.dump | head -n 1
time ./scripts/restore-drill.sh --serve ~/minicloud-backups/minicloud-<UTC>-schema<N>.dump
```

Without `--serve` the drill runs steps 1 to 4 and 7, 8 only (no binaries, no published port).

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
| `missing <name>.counts` / `.sha256 next to the dump` | Copy all three files together. |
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

Deviation from ADR-0028 Section 4.3 [Proposed, V3-5b]: the restored database ends up **named `minicloud`** (the
broken one is renamed away), instead of pointing `MINICLOUD_DATABASE_URL` at `minicloud_restored_<date>`.
Reason: `scripts/backup-db.sh` dumps only `minicloud` (its name guard), so with the ADR's variant the 6-hourly
backups would keep dumping the broken database. No `.env` change is needed this way.

All commands run on machine 1 through `docker exec` on the live container (no URL, no password). Replace
`<date>` with today's date as `YYYYMMDD`, and `<dump>` with the full path of the chosen dump.

### B1. Prove the dump first (about as long as a drill)

```bash
cd ~/MiniCloud && ./scripts/restore-drill.sh <dump>
```

Go on only after `PASS restore drill`. This proves checksum, restore, counts and schema without touching the live
container; a dump that fails here would also fail below.

### B2. Restore into a new database next to the broken one

```bash
docker exec minicloud-postgres sh -c 'createdb -U "$POSTGRES_USER" "$1"' sh minicloud_restored_<date>
docker exec -i minicloud-postgres sh -c 'pg_restore -U "$POSTGRES_USER" -d "$1" --exit-on-error' sh minicloud_restored_<date> < <dump>
```

`--create` is left out on purpose: it would restore into the name stored in the dump, `minicloud`, the broken one.
On an error, drop only the new database (`dropdb -U "$POSTGRES_USER" minicloud_restored_<date>` through the same
`docker exec`) and start B2 again.

### B3. Check the restored copy against the dump's counts

```bash
docker exec -i minicloud-postgres sh -c 'psql -X -U "$POSTGRES_USER" -d "$1" -At -f -' sh minicloud_restored_<date> < scripts/backup-counts.sql | diff - <dump>.counts && echo COUNTS OK
```

Expected: `COUNTS OK`.

### B4. Swap the names (coordinator stopped)

Stop the coordinator first (Ctrl-C in its terminal, or `sudo systemctl stop minicloud-coordinator` once the
service of ADR-0028 Section 15 is installed). Workers keep retrying and reconnect by themselves.

```bash
docker exec -i minicloud-postgres sh -c 'psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres' <<'SQL'
ALTER DATABASE minicloud RENAME TO minicloud_broken_<date>;
ALTER DATABASE minicloud_restored_<date> RENAME TO minicloud;
SQL
```

`database "minicloud" is being accessed by other users`: something is still connected (the coordinator, a
backup run, an open `psql`). Stop it and run the block again. If the first line failed, nothing changed; if only the second failed, run the second line alone.

### B5. Start and check

```bash
./bin/migrate        # with MINICLOUD_DATABASE_URL in the environment, as when the coordinator starts
```

Expected: `Database is already up to date. 0 migrations applied.` (or the migrations newer than the dump, if the
checkout is newer). Start the coordinator; `curl -fsS https://<coordinator>/readyz` (or `http://127.0.0.1:8080/readyz`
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

   ```bash
   cd ~/MiniCloud
   (set -a; . ./.env; set +a; umask 077; set -C; ./bin/coordinator admin bootstrap --name owner-<date> > "$HOME/.config/minicloud-tls/admin.tok")
   stat -c '%a %s %n' "$HOME/.config/minicloud-tls/admin.tok"
   ```

   Expected: a line starting with `600` and a size above 0. `cannot overwrite existing file`: an old token file is
   still there; move it away first. `an enabled admin client already exists`: step 2 missed a client; repeat step 1.
