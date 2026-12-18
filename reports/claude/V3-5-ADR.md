Task: V3-5-ADR
Branch: agent/claude/V3-5-ADR
Work tip (last commit before this report): aa3f3bf
Date: 2026-12-18

# Handoff V3-5-ADR

Branch / last commit: `agent/claude/V3-5-ADR`, based on `origin/main` `a8a46b1`; work tip `aa3f3bf`.

What changed (by package):
- `docs/adr/0028-operations-backup-metrics.md` (new, Status Proposed): recovery objectives (RPO 6 h Decided, RTO 1 h Proposed), backup (`pg_dump -Fc` through `docker exec`, 6-hourly with catch-up, local and Mint copies, retention, permissions, integrity check, Mint unreachable), restore drill into a throwaway tmpfs container with proof steps and RTO timing, a real-restore path into a new database name, `/metrics` (series, closed labels, `metrics:read` scope, no new dependency), ops docs, reproducible release and the README clean-checkout criterion, slices V3-5a to V3-5f with the gate, security review, amendments AM-1 to AM-8, owner questions OD-57 to OD-62.
- `docs/post-v1/OPEN_DECISIONS.md`: OD-26 row records the RPO answer (6 h) and points the RTO to OD-57; V3-5 "by slice" row updated; rows OD-57 to OD-62 added at the end of the table.
- `docs/agents/TASKS.md`: V3-5-ADR entry at the end of Active.
- No Go code, migration, script or unit file.

Design decisions and deviations from the brief:
- Backup needs no password at all: `pg_dump` runs inside `minicloud-postgres` over its socket, as `AGENTS.md` section 9 already does with `psql`. Hard rule 11 holds by construction.
- Hard rule 12 means every step on the real `minicloud` database (backup install, the drill) is owner-run; agents test the scripts only against `minicloud_<agent>_test`. The size of the database and the dump and restore times are therefore not known and not estimated.
- The off-machine copy meets the 6 h RPO only while Zorin is at home; disclosed in ADR Section 2.
- `ca.key` is not copied off the laptop by default; total loss of Zorin means a new CA and re-enrolling Mint.
- Gap G1 found by code reading: if `admin.tok` is lost, `coordinator admin bootstrap` refuses on a restored database because an enabled admin exists (`internal/storage/postgres/auth.go:226`). The ADR proposes a documented owner break-glass step (V3-5b), no code change.
- Reproducible release: `docs/release/RELEASE_CHECKLIST.md` already uses `-trimpath`, `SOURCE_DATE_EPOCH` and a deterministic tarball. The gap is a `make release` / `make verify-release` (build in two clean clones at different paths, compare sums) and `make build` without `-trimpath`.
- Planned file names (runbook index, coordinator runbook) are written without code spans so the citation checker does not treat them as existing files.

Tests added: none (design only).

Commands run + real output:
- Facts for the ADR [executed]: `which gpg age rsync` printed `/usr/bin/gpg` and `/usr/bin/rsync` (no `age`); `systemctl --user --version` printed `systemd 255 (255.4-1ubuntu8.19)`; `ss -ltn` showed nothing on ports 5434, 9090, 18080; `grep` for `metrics`, `expvar`, `pprof` in non-test Go files found nothing; pgx `v5.13.0` `pgxpool/stat.go` has the `Stat` methods cited.
- `make test-docs` (first try failed on two planned runbook paths in code spans; fixed by removing the code spans), final run:
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.880s
```
- No database, no Docker command, no heavy command, nothing on machine 2. The owner `minicloud` database was not read.

Known gaps / TODOs:
- Mint's tools and how files reach it are unknown (OD-59).
- Whether the owner's systemd user manager runs at backup times without a login (lingering) is to be checked read-only in V3-5a.

Open questions for the orchestrator (owner questions, ADR-0028 Section 12):
- OD-57 RTO: A 1 h (recommended), B 4 h, C 1 h for database loss plus a longer target for loss of Zorin's disk.
- OD-58 who runs the backup: A systemd user timer on Zorin with `Persistent=true` (recommended), B cron/anacron, C Mint pulls on its own timer.
- OD-59 how copies reach Mint: A push over SSH with a key limited to one directory (recommended), B Samba/NFS share, C Mint pulls from Zorin, D no automatic off-machine copy.
- OD-60 encrypt the Mint copy: A no, owner-only permissions (recommended), B `gpg --symmetric` with the passphrase kept outside Zorin, C B plus an offline USB copy.
- OD-61 Prometheus server: A endpoint only plus `curl` (recommended), B on Zorin, C on Mint.
- OD-62 coordinator as a systemd service: A stay by hand for V3-5 (recommended), B user service, C system service under its own account.

Security review:
- Assumptions challenged: a dump holds payloads, outputs and token digests, and a restored copy accepts every token live at dump time; so the drill copy is never reachable from the LAN (no published port, or `127.0.0.1` only; drill coordinator in `off`, which is loopback-only). `/metrics` in `on` needs a `metrics:read` token, because counts reveal usage. Backup transport keys are limited with `restrict`/`rrsync` so neither machine gets a shell on the other [inferred].
- Not tested: everything (design only; labels in the ADR).
- Findings: G1 (lost admin token blocks bootstrap after a restore), severity minor (recovery inconvenience, no exposure), confirmed by code reading.
