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

## Revision 2 (2026-12-18)

Work tip (last commit before this section): `ed7536c`.

Inputs: owner answers 206b and 206c, plus the owner's mid-task requirements (no Tailscale- or owner-specific Go code; remote developer access; Zorin works alone).

What changed:
- `docs/adr/0028-operations-backup-metrics.md`: OD-57 to OD-63 recorded as answered (RTO 1 h; automatic backup with catch-up, now a systemd system timer because the coordinator runs without a login; Samba copy over Wi-Fi or Tailscale, 7 days kept, owner-only files, no encryption; Prometheus on Mint; coordinator under systemd; "both ways" network). New Sections 14 to 19:
  - 14: network in both places. Coordinator binds `0.0.0.0:8443`, an amendment of ADR-0027 3.2 (AM-9). Certificate names `mc-coord`, both addresses, `127.0.0.1`. Mint's two `/etc/hosts` lines. `ufw` rules per interface. Cost table comparing "both ways" with "Tailscale always".
  - 15: the coordinator unit.
  - 16: Prometheus on Mint.
  - 17: every network item marked "generic product feature" or "owner setup only".
  - 18: remote developer access. What V3-2 already gives, and the gaps RA-1 to RA-6.
  - 19: Zorin alone. A local worker `zorin-1` on `https://127.0.0.1:8443` that starts with the coordinator, and a table of what works in Kolkata and Durgapur, with and without Tailscale.
  - New slices: V3-5g (owner run in both places) and V3-5h (RA-1 several listen addresses, RA-6 ordered coordinator URLs in the worker and `mc`, remote-access runbook).
- `docs/post-v1/OPEN_DECISIONS.md`: OD-26 and OD-57 to OD-63 answered; OD-64 added.
- `docs/agents/TASKS.md`: status of this entry.
- No Go code, migration, script or unit file.

Evidence gathered [executed on machine 1, read-only]:
- `ip -br addr`: `wlo1 192.168.1.25/24` plus global IPv6 addresses, `tailscale0 100.80.20.31/32`.
- `grep '^IPV6' /etc/default/ufw`: `IPV6=yes`.
- `which mount.cifs smbclient tailscale`: all three are present.
- Code reading in Go 1.27.4 (`/usr/local/go/src/net`): addresses from `/etc/hosts` are sorted by RFC 6724 with a stable sort, and rule 9 applies to IPv6 only, so two IPv4 lines keep their file order (`addrselect.go:35,183-207`, `dnsclient_unix.go:617-628`). Addresses are dialled one after the other (`dial.go:754-788`). A wildcard listen is dual-stack (`ipsock_posix.go:148-150`).

Findings and disclosed limits:
- **No Tailscale-specific code anywhere.** The two-place setup uses existing generic features plus owner setup.
- **Not verified:** Tailscale's `ts-input` chain may accept `tailscale0` traffic before `ufw` sees it. V3-5g checks it read-only. If it does, the limit is a Tailscale access rule (owner setup). Severity minor, inferred.
- **Accepted trade-off:** the wildcard bind serves IPv6 and foreign networks. Protection there is `ufw` default deny plus mTLS and tokens. A device holding `192.168.1.14` on a foreign `192.168.1.0/24` network passes `ufw`. Inferred.
- **RA-3:** a public address has no per-IP limits; OD-64 asks the owner. **RA-4:** a developer's worker can see any assigned job's payload; this is a known limit for now.

Commands run + real output:
- `make test-docs`, final run below.

Owner questions still open:
- OD-64, safety of a public address: A, support it and recommend a VPN, no new code (recommended); B, add per-IP connection and login-failure limits first; C, public only behind a company reverse proxy.
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.870s
```

## Revision 3 (2026-12-18)

Work tip (last commit before this section): `c4279b0`.

Input: owner security requirement, plan for a hacked coordinator machine.

What changed:
- `docs/adr/0028-operations-backup-metrics.md`, Section 20 (new):
  - 20.1, append-only backups on Mint. Zorin writes only into a drop-box share with its own Samba account `mcbackup`. A mover on Mint verifies each dump and moves it into an archive that is in no share. It never overwrites a file, and it runs retention on Mint: 7 days, but never fewer than the newest 28. A byte limit per day guards against flooding.
  - 20.2, audit log off the coordinator. Mint pulls the events every 5 minutes, so Zorin holds no credential for that copy. New generic features: `audit:read` scope, `after_id` oldest-first, `mc admin audit --after-id --json`.
  - 20.3, the coordinator runs under its own account `minicloud`, which is not in `docker`. This changes Section 15.
  - 20.4, a "coordinator compromised" runbook in 11 steps.
  - 20.5, timing. Placeholder estimate of 3 to 6 hours, not measured: the 1-hour RTO cannot cover a compromise.
  - 20.6, hardening table, each item marked exists or new.
  - Sections 3.4, 3.5, 9, 11 (AM-14, AM-15), 12 (OD-65, OD-66) and slices (V3-5i, plus additions to V3-5a, V3-5d and V3-5g) updated.
- `docs/post-v1/OPEN_DECISIONS.md`: OD-65 and OD-66 added.
- `docs/agents/TASKS.md`: status.
- No Go code, migration, script or unit file.

Evidence gathered [executed on Zorin, read-only]:
- `lsblk`: root is plain `ext4` on `nvme0n1p2`, with no LUKS.
- `systemctl is-enabled/is-active unattended-upgrades`: enabled, active. `/etc/apt/apt.conf.d/20auto-upgrades` has `Unattended-Upgrade "1"`.
- `id`: the owner is in `sudo`, `docker` and `sambashare`.
- `grep` on `/etc/ssh/sshd_config`: `KbdInteractiveAuthentication no`, and `PasswordAuthentication` is not set (the OpenSSH default is yes; inferred).
- Code reading: the audit route is admin only and newest first, at most 1000 per call (`internal/api/server.go:201`, `internal/api/audit.go:94`).

Findings:
- F-R3-1, major, executed: no disk encryption on Zorin. A stolen laptop gives away the database, `ca.key` and the local dumps.
- F-R3-2, major, confirmed by code reading and `id`: the Revision 2 coordinator unit ran as an account in `docker`, which is root-equivalent. Fixed in design by Section 20.3.
- F-R3-3, major, inferred: the Revision 2 Samba design let a hacked Zorin delete the Mint backups. Fixed in design by Section 20.1.
- F-R3-4, minor, inferred: SSH password login is probably allowed on Zorin, but only Mint can reach port 22.

Owner questions still open:
- OD-64, safety of a public address: A, support it and recommend a VPN, no new code (recommended); B, add per-IP connection and login-failure limits first; C, public only behind a company reverse proxy.
- OD-65, longer backups: A, 7 days plus one per week for 8 weeks (recommended); B, 7 days only; C, A plus a monthly USB copy.
- OD-66, recovery time after a compromise: A, "same day", for example 8 hours, with 1 hour kept for database loss (recommended); B, 4 hours plus a rehearsal; C, 1 hour with a standby machine.

## Revision 4 (2026-12-18)

Work tip (last commit before this section): `1d1a65c`.

Input: `206d_V3-5-ADR-security_claude.md` (owner security decisions).

What changed:
- Part 1 (hacked coordinator) confirms Revision 3. Added: the Mint mover is stated as a generic feature with options `--incoming`, `--archive`, `--keep-days` and `--keep-min`, with the Samba setup as the owner example. The firewall is marked "already done".
- Section 21 (new), `worker distrust`:
  - The command records the CA fingerprint in a list that only grows, writes a `DISTRUSTED` marker, and deletes the node key and certificate.
  - The worker obeys the marker at startup (exit 78, no network call) and while running (checked once per second; it cancels attempts, sends nothing more to the coordinator, and exits 78).
  - Unit templates gain `RestartPreventExitStatus=78`, so there is no restart loop.
  - Undo: `worker enroll` against a new CA; it refuses a distrusted CA.
  - Remote use: SSH into Mint over Tailscale (owner setup).
  - Planned tests with mutation proofs. Slice V3-5j, part of the V3-5 exit.
  - Option B (signed emergency notice on a second channel) is recorded as a later ADR with its risks. Option C (automatic distrust) is recorded as considered and not chosen.
- Runbook Section 20.4, steps 1 and 7, now use `worker distrust` and re-enrollment.
- `docs/agents/TASKS.md`: status.
- No Go code.

Evidence [confirmed by code reading]:
- The worker's node key and certificate live in the state directory, or at the paths in `MINICLOUD_NODE_CERT_FILE` / `MINICLOUD_NODE_KEY_FILE` (`internal/worker/enroll.go:38-70`).
- Trust comes from `MINICLOUD_CA_FILE` only (`internal/worker/enroll.go:74-104`).
- The worker stops on the first 401 (`internal/worker/enroll.go:111-123`).
- Mint's unit restarts on failure, at most 5 starts in 10 minutes.

Unknown, needs Mint: whether Mint has an SSH server today.

Owner questions still open: OD-64, OD-65, OD-66 (unchanged; listed in Revision 3).

## Revision 4, part 2: owner answers OD-64 to OD-66 (2026-12-18)

Work tip (last commit before this section): `f678127`.

Input: `206e_V3-5-ADR-rev4_claude.md`. That brief was written against `04f9d79`. Its item 4, the worker kill switch, was already on the branch as Section 21 (`039a132`), so nothing was added for it.

What changed:
- **OD-64 = B.** New Section 18.4: per-address limits that each deployment sets.
  - `MINICLOUD_MAX_CONNS_PER_ADDRESS`, `MINICLOUD_AUTH_FAILURES_BEFORE_BAN`, `MINICLOUD_AUTH_FAILURE_WINDOW`, `MINICLOUD_AUTH_BAN_DURATION`, `MINICLOUD_LIMIT_EXEMPT_ADDRESSES`, `MINICLOUD_LIMIT_IPV6_PREFIX`, `MINICLOUD_LIMIT_TABLE_MAX`.
  - Placeholder defaults, `0` = off, invalid values refuse startup, and runbook guidance on choosing the numbers.
  - Shared addresses (office or carrier NAT) are the reason the limits are per deployment.
  - An allowlist is needed (VPN range, office NAT); loopback is always exempt.
  - `X-Forwarded-For` is not trusted.
  - New slice V3-5k, with tests and a Gemini audit. RA-3, the security table and the gate are updated, and AM-16 covers ADR-0025 Section 8.3.
- **OD-65.** Retention on Mint is now a set of settings: `--keep-days`, `--keep-weekly`, `--keep-min`. The owner's setup is 7 days + 4 weekly + newest 28. Disk cost is not estimated; the drill records the dump size.
- **OD-66 = A, as a principle.** The recovery time after a compromise is each deployment's choice; MiniCloud enforces no time. The owner's own target is "same day", and 1 hour stays for plain database loss. Recorded in Sections 2, 12 and 20.5, with the principle "the coordinator controls the workers, but the user must control the coordinator".
- `docs/post-v1/OPEN_DECISIONS.md`: OD-64 to OD-66 answered. `docs/agents/TASKS.md`: status.
- No Go code.

Disclosed limit: per-address limits do not stop many attacking addresses (a botnet), or an attacker behind the same carrier NAT as a developer.

Owner questions still open: none.

## Fix round 1 (2026-12-18)

Work tip (last commit before this section): `1a3f228` (merge of `origin/agent/gemini/V3-5-ADR-audit` `1a3f228`; `origin/main` already merged).

Input: `208_V3-5-ADR-fix1_claude.md`, the audit `docs/agents/reviews/V3-5-ADR-audit.md` (F-V3-5-ADR-1 to 9) and orchestrator finding F-10. Old revision text that was wrong is rewritten in place; the history is kept only in the new "Fix round 1" note at the top of the ADR. Status stays **Proposed**.

Line numbers are in `docs/adr/0028-operations-backup-metrics.md` after this round unless another file is named.

| Finding | What changed | Lines |
|---|---|---|
| F-1 (Revision 2 account text) | Section 15 unit sketch now `User=minicloud`, `EnvironmentFile=/etc/minicloud/coordinator.service.env`, binary in `/usr/local/lib/minicloud/`, no `ExecStartPre`/`docker`; "dedicated account not taken" removed; owner commands use `sudo -u minicloud`. OD-62 answer rewritten. Local worker unit (Section 19.1) also had the problem: now `User=minicloud`, CA in `/etc/minicloud/tls/`, `StateDirectory=minicloud-worker`, `RestartPreventExitStatus=78`. Section 20.3 rewritten to describe the design, not a change to Section 15 | 648–686, 496, 852–880, 1002–1015 |
| F-2 (read-back race) | Upload order: dump, read back over a `cache=none` mount, **then** write the `.sha256` (temporary name, rename), then record in the sent list. The mover only acts on a final `.sha256`, so it cannot take a file before Zorin's read-back; explanation of why there is no race. Mover copies into `archive/` with `cp -n`, `already archived` for a second send with the same checksum, quarantine (now outside the share) otherwise | 162, 166–169, 178–185, 931–938 |
| F-3 (puller after restore) | Anchor check before every pull (`after_id=<cursor-1>&limit=1` must return the held event); empty or different → writes nothing, logs `audit sequence changed`, exits non-zero until `--reset-cursor <n>`, which starts a new file. Runbook step 10 resets the cursor to the restored database's `max(id)`. Planned tests, V3-5i row, security row | 987–992, 1054, 367, 400 |
| F-4 (table full of bans) | Eviction order: idle entry, expired ban, active ban ending soonest; never an entry with an open connection (table max must exceed `MINICLOUD_MAX_CONNS`). Trade-off stated (fails open on bans, keeps hard limits closed). Exempt addresses and loopback never enter the table and bypass the global cap; this changes `LimitListener` (slot before `Accept`, `internal/api/limits.go:110-121`), recorded in AM-16. Owner exempts Mint's two addresses. Tests, security row | 802, 808–827, 836–838, 434, 401 |
| F-5 (Section 3.4/3.5 leftovers) | `incoming/` is `mcbackup:blazeee` `2770`, `create mask = 0640`, `force group`, so the mover can read it; `MINICLOUD_BACKUP_COPY_DIRS="/mnt/mint-lan /mnt/mint-ts"`; 3.4 split into Zorin pruning (7 days + sent list) and Mint retention (mover settings, OD-65); 20.1 table updated | 141–149, 168–170, 925–928 |
| F-6 (metric missing) | `minicloud_address_limited_total` and the new `minicloud_limit_table_evictions_total` added to Section 5.2. Every `minicloud_*`, `go_*`, `process_*` name in the ADR checked against the table with `grep`: all present | 275–276 |
| F-7 (dependencies, cross-reference) | V3-5g depends on V3-5i and V3-5j too; Section 20.4 step 3 cites Section 20.6 | 362, 1028 |
| F-8 (`worker distrust`) | Step 1 hashes each parsed certificate's DER (`x509.Certificate.Raw`), refuses a file with none; startup and `worker enroll` refuse if any certificate matches. New step 0 refuses (exit 1) a state directory with no identity and no marker. Section 21.3 documents `--state-dir` / `MINICLOUD_NODE_STATE_DIR` with the unit and the account (`sudo -u minicloud`). Tests | 1126–1127, 1158–1167, 1185–1186 |
| F-9 (OPEN_DECISIONS rows) | OD-62 row gets its slice column and the `minicloud` account; OD-66 duplicate column removed; OD-59 points retention to OD-65. All OD-57 to OD-66 rows checked to have 6 fields | `docs/post-v1/OPEN_DECISIONS.md` 63, 66, 70 |
| F-10 (re-send every hour) | Zorin's own `sent.list` decides what to send; `incoming/` is never read for it; local pruning requires the sent list; a missing list sends only the newest dump (no flood); slice V3-5a tests | 176, 186–187, 148, 356 |

Not changed: no Go code, script or unit file (design only). Not run: none of the new behaviour; all of it is [Proposed] or [Inferred] (`rename(2)` atomicity over SMB, `cache=none`).

Owner questions still open: none. The owner decides on Accepted.
