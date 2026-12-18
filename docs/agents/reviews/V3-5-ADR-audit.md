# Review V3-5-ADR

Commit reviewed: `f62d5ba` (`origin/agent/claude/V3-5-ADR`, merged with `origin/main` `a8a46b1` — already up to date).
Verdict: **APPROVE WITH FINDINGS**

## Handoff claims re-run

| Claim | Command / Check | Real result | Match |
|---|---|---|---|
| Owner answers OD-26, OD-57..OD-66 and 5 owner requirements recorded | Read `docs/adr/0028-operations-backup-metrics.md` (1149 lines) and `docs/post-v1/OPEN_DECISIONS.md` | All 11 OD answers and 5 owner requirements match the brief | Yes (minor table formatting issue in `OPEN_DECISIONS.md`, F-V3-5-ADR-9) |
| `[Decided: code]` / `[Decided: ...]` citations (17 spot-checked) | Read `deployments/docker-compose.yml`, `Makefile`, `internal/api/server.go`, `internal/api/audit.go`, `internal/storage/postgres/auth.go`, `cmd/coordinator/main.go`, `cmd/coordinator/ca.go`, `internal/config/config.go`, `internal/worker/client.go`, `internal/worker/enroll.go`, `cmd/mc/admin.go`, `cmd/mc/admin_node.go`, `cmd/mc/main.go`, `000013_api_clients_tokens.sql`, `go.mod` (`pgx/v5 v5.13.0`), Go 1.27.4 `net/{hosts,ipsock_posix,addrselect,dnsclient_unix,dial}.go`, `go test -list 'TestEnrollE2E_RealBinariesPostgres' ./...`, `grep -rn -E 'metrics\|expvar\|pprof'` | All 17 citations match exact file, line numbers, symbols, and behaviour | Yes |
| `make test-docs` | `make test-docs` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs` | Yes |

## Findings

### F-V3-5-ADR-1 (major, consistency): Revision 2 vs Revision 3 contradiction in Section 15, Section 19.1, and OD-62
- **Location:** `docs/adr/0028-operations-backup-metrics.md:470` (OD-62), `docs/adr/0028-operations-backup-metrics.md:626-662` (Section 15), `docs/adr/0028-operations-backup-metrics.md:827-831` (Section 19.1).
- **Evidence [confirmed by code reading]:** Revision 3 (line 624 and Section 20.3) changes the coordinator service account from `neelesh` to `minicloud` (not in `docker`), drops `ExecStartPre=docker exec ...`, and moves files to `/etc/minicloud/`. However, Section 15's unit sketch (lines 639–644) still has `User=neelesh`, `EnvironmentFile=/home/neelesh/.config/minicloud/coordinator.service.env`, and `ExecStartPre=/usr/bin/docker exec minicloud-postgres pg_isready -q`; line 662 still states `"A dedicated account (OD-62 C as first written) was not taken"`; OD-62 (line 470) still says `"instead of a new account"`; and Section 19.1's `zorin-1` sketch (lines 827–831) still has `User=neelesh` and `/home/neelesh/.config/minicloud-tls/ca.crt` (contradicting Section 20.3 lines 955–956).
- **Suggested fix:** Update the sketches and text in OD-62, Section 15, and Section 19.1 to match Section 20.3 so V3-5d has a single unambiguous spec.

### F-V3-5-ADR-2 (major, security/race): Drop-box read-back verification races with Mint's 10-minute mover
- **Location:** `docs/adr/0028-operations-backup-metrics.md:164-165` (Section 3.5 steps 2–3), `docs/adr/0028-operations-backup-metrics.md:884-888,906` (Section 20.1).
- **Evidence [inferred]:** Section 3.5 step 2 copies `.dump` and `.sha256` to Mint's `incoming/` share, and step 3 reads the `.dump` back through the Samba mount to verify `.sha256` before marking it "off-machine OK". Section 20.1 runs the mover on Mint every 10 minutes, moving any `.dump` + `.sha256` pair from `incoming/` to `archive/`. If the mover runs between Zorin's step 2 and step 3, Zorin's read-back hits `ENOENT`, fails step 3, never marks the dump "off-machine OK", retries hourly forever, and never prunes the local copy — even though Mint already archived it.
- **Suggested fix:** Either (a) verify the `.sha256` on the Samba mount *before* renaming/making `.sha256` visible to the mover (e.g., copy `.dump`, verify `.dump` back over SMB, then upload `.sha256` last as the mover's commit signal), or (b) have the mover ignore files whose mtime is newer than e.g. 2 minutes.

### F-V3-5-ADR-3 (major, security/recovery): Audit puller cursor skips events after a pre-compromise restore
- **Location:** `docs/adr/0028-operations-backup-metrics.md:935-937,1000` (Section 20.2, Section 20.4 step 10).
- **Evidence [inferred]:** If Mint's audit puller already fetched events up to `id = M + 50` before Zorin was isolated, and Zorin is restored from a pre-compromise dump whose `audit_events` sequence is at `M`, the rebuilt coordinator's new audit rows start at `M + 1`. Section 20.4 step 10 says `"The audit puller resumes from the new database's ids. Ids restart at the dump's sequence, so it starts a new file."` Without resetting the puller's cursor on Mint, `after_id = M + 50` will silently skip events `M + 1` through `M + 50`.
- **Suggested fix:** Add an explicit step in Section 20.4 step 10 to reset the Mint puller's cursor to `M` (the restored dump's max `audit_events.id`) or `0`, or have the puller detect a lower max ID / new coordinator instance.

### F-V3-5-ADR-4 (major, security/DoS): Per-address limit table eviction undefined when all entries are banned
- **Location:** `docs/adr/0028-operations-backup-metrics.md:785` (Section 18.4).
- **Evidence [inferred]:** Section 18.4 specifies `MINICLOUD_LIMIT_TABLE_MAX=100000` and states `"When full, the oldest entry that is not banned is evicted"`. If an attacker floods from >100,000 distinct IPv6 `/64`s (or botnet IPv4s) and triggers `AUTH_FAILURES_BEFORE_BAN` on each, all 100,000 entries become banned and no unbanned entry exists to evict.
- **Suggested fix:** Define the fallback in Section 18.4 for V3-5k (for example, reject/close new unexempt unknown addresses while the table is full of active bans, or evict expired bans first and then oldest banned).

### F-V3-5-ADR-5 (minor, consistency): Samba permissions in Section 3.5 vs 20.1, and 7-day pruning in Section 3.4
- **Location:** `docs/adr/0028-operations-backup-metrics.md:138,157,159`.
- **Evidence [inferred]:** Line 157 states `minicloud-backups/` on Mint is `0700` owned by the owner's Unix account, which would prevent `mcbackup` from writing to `incoming/` unless `force user` is configured or `mcbackup` owns `incoming/`. Line 159 still uses `minicloud-backups` in `MINICLOUD_BACKUP_COPY_DIRS` while Section 20.1 uses `incoming/`. Line 138 still says `"Pruning on either side deletes only dumps older than 7 days"`, contradicting OD-65 / Section 20.1 configurable retention on Mint.
- **Suggested fix:** Align lines 138, 157, and 159 with Section 20.1.

### F-V3-5-ADR-6 (minor, consistency): `minicloud_address_limited_total` missing from Section 5.2 table
- **Location:** `docs/adr/0028-operations-backup-metrics.md:246-265` (Section 5.2) vs `docs/adr/0028-operations-backup-metrics.md:797` (Section 18.4).
- **Evidence [confirmed by reading]:** Section 18.4 introduces `minicloud_address_limited_total{reason="conns"|"banned"}` with a reference to Section 5.2, but Section 5.2's series table does not list it.
- **Suggested fix:** Add `minicloud_address_limited_total` to Section 5.2 (or note it is added by V3-5k).

### F-V3-5-ADR-7 (minor, consistency): V3-5g slice dependencies and Section 20.4 cross-reference
- **Location:** `docs/adr/0028-operations-backup-metrics.md:338,347,974,1127`.
- **Evidence [confirmed by reading]:** V3-5g's table row (line 338) lists `V3-5a, V3-5c, V3-5d merged`, omitting `V3-5i` (puller installed in V3-5g, line 347) and `V3-5j` (`worker distrust` checked on Mint in V3-5g, line 1127). Also line 974 cites `(Section 20.5)` for disk encryption instead of `Section 20.6`.
- **Suggested fix:** Add `V3-5i, V3-5j` to V3-5g's `Depends on` column and fix line 974 to `Section 20.6`.

### F-V3-5-ADR-8 (minor, security): `worker distrust` CA bundle hashing and custom `--state-dir`
- **Location:** `docs/adr/0028-operations-backup-metrics.md:1070-1072,1099` (Section 21.2–21.3).
- **Evidence [inferred]:** (a) `distrusted-cas` should record the SHA-256 of each parsed `x509.Certificate.Raw` (DER) in `MINICLOUD_CA_FILE` and refuse enrollment if *any* cert in the bundle matches, so PEM whitespace/re-encoding or extra certs cannot bypass the check. (b) If a deployment sets `MINICLOUD_NODE_STATE_DIR` in its systemd `EnvironmentFile`, running `worker distrust` over SSH without `--state-dir` will write `DISTRUSTED` to the default dir and miss the running service; document this in the command output and runbook.
- **Suggested fix:** Note both in V3-5j.

### F-V3-5-ADR-9 (minor, formatting): `OPEN_DECISIONS.md` table columns on OD-62 and OD-66
- **Location:** `docs/post-v1/OPEN_DECISIONS.md:65,70`.
- **Evidence [confirmed by reading]:** Line 65 (`OD-62`) has only 3 columns (missing trailing `| V3-5d, V3-5g |`), and line 70 (`OD-66`) has 5 columns (`| V3-5d | V3-5d |`).
- **Suggested fix:** Fix the two table rows.

## Attacks / failure scenarios checked that did NOT find issues

- **Hard rule 11 (DB password on command line):** `backup-db.sh` uses `docker exec` over the container socket with no URL/password; `restore-drill.sh` uses `--env-file` (`0600`); `minicloud-coordinator.service` uses `EnvironmentFile` (`0640`).
- **Wildcard bind `0.0.0.0:8443` + IPv6:** `/etc/default/ufw` has `IPV6=yes` [executed in handoff], default deny incoming, IPv4-only allow rules on `wlo1` and `tailscale0`.
- **Per-address limits locking out Zorin's local worker or Mint's worker:** Loopback is always exempt (protects `zorin-1` and `mc`); Mint uses ~2 keep-alive conns (well below 64), though Prometheus and Mint's worker share Mint's IP (worth noting in runbook).
- **`/metrics` auth and cardinality:** `metrics:read` scope in `on` mode, closed label sets, 15 s DB count cache.
- **`worker distrust` crash mid-execution:** Step 1 (`distrusted-cas`) before Step 2 (`DISTRUSTED`) before Step 3 (delete key/cert) is idempotent; crashing after Step 1 blocks startup, crashing after Step 2 stops both startup and running worker.
- **Generic vs owner-setup separation:** Section 17 cleanly classifies every network item; no Tailscale- or owner-specific Go code is proposed.

## Tests added

None (design audit only).
