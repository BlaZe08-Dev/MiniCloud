# Review V3-5a

- **Auditor:** Gemini (`gemini`)
- **Builder:** Claude Code (`claude`)
- **Branch audited:** `origin/agent/claude/V3-5a` (work tip `93a69b1`, report commit `7999dd3`)
- **Audit branch:** `agent/gemini/V3-5a-audit` (merged `origin/main` `813def1`)
- **Design spec:** ADR-0028 Sections 3.2–3.7, 20.1 (fix round 1: F-2, F-5, F-10), `docs/agents/TASKS.md` (slice row `V3-5a`)
- **Verdict:** **APPROVE** (no blocker or major findings; 2 minor notes)

## Handoff claims re-run

| Claim | Command | Real output | Match? |
|---|---|---|---|
| 10 fake-docker tests pass | `env -u MINICLOUD_TEST_DATABASE_URL go test -v -race ./tests/integration/` (filtered to the 10 fake-docker backup tests) | `PASS` (10 passed, 1 skipped `TestBackupScript_RealDumpOwnTestDatabase`) | Yes |
| Real-DB test passes against own test DB (`minicloud_gemini_test`) | `flock ~/.minicloud-heavy.lock bash -c 'set -a; source .env; set +a; go test -v -race -run TestBackupScript_RealDumpOwnTestDatabase ./tests/integration/'` | `--- PASS: TestBackupScript_RealDumpOwnTestDatabase (0.55s)` (after resetting `minicloud_gemini_test` to empty `public` schema per `AGENTS.md` section 9) | Yes |
| `systemd-analyze verify` on 4 unit templates | `systemd-analyze verify deployments/systemd/minicloud-backup.{service,timer} deployments/systemd/minicloud-backup-copy.{service,timer}` | Only `Command /home/neelesh/MiniCloud/scripts/backup-db.sh is not executable: No such file or directory` (not on `main` yet; `scripts/backup-db.sh` is `100755` in git); no syntax/unit errors | Yes |
| `make test-docs` | `make test-docs` | `go test ./tests/docs` -> `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 1.015s` | Yes |

## Mutation tests (5 new mutants, executed in `~/mc-mut-gemini`)

All 5 mutants below are distinct from the builder's `M1`–`M10b` and were executed in a throwaway worktree `~/mc-mut-gemini` (removed afterwards):

1. **A1 (`send_one` does not remove `$dest/$n` on read-back mismatch):** `sed -i 's/rm -f -- "$dest\/$n"/true/' scripts/backup-db.sh`
   - Caught by `TestBackupScript_ChecksumOnlyAfterReadBack`: `backup_script_test.go:255: minicloud-20261218T111658Z-schema17.dump in the drop box after a failed read-back` -> `FAIL`.
2. **A2 (`do_prune` ignores checksum in `sent.list`):** `sed -i 's/in_sent "$n" "$(local_sha "$n")"/in_sent "$n"/' scripts/backup-db.sh`
   - Caught by `TestBackupScript_RetentionKeepsUnsent`: `backup_script_test.go:212: minicloud-20261208T121658Z-schema17.dump pruned; only an old dump whose name and checksum are in the sent list may go` -> `FAIL`.
3. **A4 (`do_copy` does not write `held.list` when `sent.list` is missing):** `sed -i 's/local_dumps | head -n -1 >>"$HELD"/true/' scripts/backup-db.sh`
   - Caught by `TestBackupScript_MissingSentListSendsOnlyNewest`: `backup_script_test.go:274: drop box [...], want only ...` -> `FAIL`.
4. **A5 (`do_copy` exits `0` instead of `1` when `sent.list` is missing):** `sed -i 's/rc=1/rc=0/' scripts/backup-db.sh`
   - Caught by `TestBackupScript_MissingSentListSendsOnlyNewest`: `backup_script_test.go:271: exit 0 ..., want non-zero and the warning` -> `FAIL`.
5. **A6 (`do_copy` skips renaming `.sha256.tmp` to `.sha256`):** `sed -i 's/&& mv -f -- "$dest\/$n.sha256.tmp" "$dest\/$n.sha256"//' scripts/backup-db.sh`
   - Caught by `TestBackupScript_CopyNeverReadsIncoming`: `backup_script_test.go:234: ... not sent over the leftover` -> `FAIL`.

Additionally, **A3** (`umask 077` -> `umask 022`) passed `TestBackupScript_RestoreListCheck` (see `F-V3-5a-1` below). Restoring `scripts/backup-db.sh` returned all 10 fake-docker tests to `PASS`.

## Safety, copy protocol, and systemd checks

1. **Name guard (executed with fake `docker`):**
   - `minicloud_x` -> exit `2`, refused before `docker`.
   - `minicloud;rm` -> exit `2`, refused before `docker`.
   - `'minicloud'` and `"minicloud"` -> exit `2`, refused before `docker`.
   - `minicloud_test` -> exit `2`, refused before `docker`.
   - `""` (empty) -> defaults to `minicloud` (`DB=${MINICLOUD_BACKUP_DB:-minicloud}`), matches guard (executed against empty fake `docker` -> `no schema version in minicloud`).
2. **No DB URL or password (confirmed by code reading):**
   - `scripts/backup-db.sh` runs `psql`, `pg_dump`, and `pg_restore --list` inside `minicloud-postgres` via `docker exec` using `$POSTGRES_USER` expanded inside the container (`sh -c '... "$1" ...' sh "$DB"`). No URL or password appears in `ps`, logs, scripts, or systemd units.
3. **File modes & `umask` (confirmed by code reading + executed):**
   - `umask 077`, `chmod 700 -- "$DIR"`, `mktemp` (`0600`).
4. **Disk full / kill mid-dump or mid-copy (confirmed by code reading):**
   - `do_dump` writes to `$DIR/.tmp-dump.XXXXXX` with an `EXIT` trap removing `$tmp`, `$tmp.sha256`, `$tmp.counts`, validates non-empty and `pg_restore --list`, and only then renames to final names. No partial file gets a final name or `.sha256`.
   - `send_one` copies `<name>.dump`, reads back and compares SHA-256 (removing `$dest/$n` on mismatch), then copies `<name>.dump.sha256.tmp` and renames to `<name>.dump.sha256`, then appends and `sync`s `sent.list`. A kill or disk-full mid-copy never writes `.sha256`.
5. **Copy protocol & ADR Section 20.1 drop format (confirmed by code reading + executed):**
   - Checksum written only after read-back, `.tmp` then rename, `sent.list` updated last, never reads `incoming/` to choose what to send.
   - Crash between `.sha256` rename and `sent.list` append causes a duplicate send on the next run, which the Mint mover (ADR-0028 Section 20.1) handles idempotently (`already archived`).
   - Drop format matches ADR-0028 Section 20.1 (`<name>.dump` + `<name>.dump.sha256` in `sha256sum` format; `.counts`, `sent.list`, `held.list` stay on Zorin).
6. **systemd templates (confirmed by code reading + `systemd-analyze verify`):**
   - `minicloud-backup.timer`: `OnCalendar=*-*-* 00/6:00:00`, `Persistent=true`, `RandomizedDelaySec=5min`.
   - `minicloud-backup.service`: `User=neelesh`, `ExecStart=/home/neelesh/MiniCloud/scripts/backup-db.sh dump`, `OnSuccess=minicloud-backup-copy.service`.
   - `minicloud-backup-copy.service`: `User=neelesh`, `Environment="MINICLOUD_BACKUP_COPY_DIRS=/mnt/mint-lan /mnt/mint-ts"`, `ExecStart=/home/neelesh/MiniCloud/scripts/backup-db.sh copy`.
   - `minicloud-backup-copy.timer`: `OnCalendar=hourly`, `Persistent=true`.
   - Users, paths, and no-password rule match `docs/runbooks/backup.md`.

## Verdicts on deviations

- **(a) `held.list`: APPROVED.** Safe (`0600` via `umask 077`, skipped by `do_copy`, kept by `do_prune`), resolves the ADR Section 3.5 step 2 vs step 5 contradiction, and `docs/runbooks/backup.md` Part 7 explains the three resolution paths clearly.
- **(b) Row counts in a separate `docker exec` before `pg_dump`: APPROVED.** The drift risk is acceptable for the restore drill (ADR-0028 Section 4.2 step 4 uses `.counts` as an approximate sanity check). Note: even in the same `docker exec`, `psql` and `pg_dump` use separate connections/snapshots unless `psql` holds a `REPEATABLE READ` transaction with `pg_export_snapshot()` and passes `--snapshot=<id>` to `pg_dump` — that is a cheap future improvement if exact snapshot parity is ever wanted.
- **(c) Mint mover not built in V3-5a: APPROVED.** The Zorin drop format (`<name>.dump`, read-back verified, then `<name>.dump.sha256.tmp` -> `<name>.dump.sha256` in `sha256sum` format) is ready for the Mint mover in the follow-up fix round/slice.

## `docs/runbooks/backup.md` review

- Clear, beginner-followable, and separates **generic** from **owner setup** steps.
- CIFS credentials are stored in `/etc/minicloud/smb-backup.cred` (`root:root`, `0600`, `mcbackup`), not in `/etc/fstab` itself.
- Part 5 documents running a pre-migration dump into `~/minicloud-backups/pre-migrate` before `./bin/migrate`.

## Findings (minor only)

- **F-V3-5a-1 (minor, test gap, `tests/integration/backup_script_test.go:191-193`, executed via mutant A3):** `TestBackupScript_RestoreListCheck` only asserts `0600` on the `.dump` file, which `mktemp` creates with `0600` regardless of `umask`. Mutating `umask 077` to `umask 022` in `scripts/backup-db.sh` still passed `TestBackupScript_RestoreListCheck`, even though `.sha256` and `.counts` were created `0644`. Suggested fix (optional): also assert `0600` on `.sha256`, `.counts`, and `sent.list`/`held.list`.
- **F-V3-5a-2 (minor, cosmetic, `scripts/backup-db.sh:160`, confirmed by code reading):** If `sent.list` is missing more than once, `local_dumps | head -n -1 >>"$HELD"` appends duplicate entries to `held.list`. Harmless for `grep -qxF`, only cosmetic for human inspection.
