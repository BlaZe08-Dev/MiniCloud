Task: V3-5-ADR-audit
Branch: agent/gemini/V3-5-ADR-audit
Work tip (last commit before this report): b9bda0a
Date: 2026-12-18

# Review V3-5-ADR-audit

Verdict: **APPROVE WITH FINDINGS**

Audited `docs/adr/0028-operations-backup-metrics.md` (1149 lines, Revisions 1–4), `docs/post-v1/OPEN_DECISIONS.md`, and `reports/claude/V3-5-ADR.md` on `agent/gemini/V3-5-ADR-audit` (from `origin/agent/claude/V3-5-ADR` at `f62d5ba`, `origin/main` `a8a46b1` already an ancestor).

## Summary

- **Owner answers and requirements:** All 11 owner decisions (`OD-26`, `OD-57`–`OD-66`) and all 5 owner requirements (generic remote developer access, no VPN/owner-specific Go code, Zorin works alone with local worker, hacked-coordinator plan, kill switch A now / B later / C not chosen) are recorded accurately.
- **Evidence (17 citations spot-checked):** All 17 `[Decided: ...]` citations across MiniCloud Go/SQL/Compose/Makefile files, `go.mod` (`pgx/v5 v5.13.0`), `TestEnrollE2E_RealBinariesPostgres`, `grep` for `metrics|expvar|pprof`, and Go 1.27.4 `net` stdlib files match exact line numbers and behaviour.
- **Generic vs owner-setup labels:** Section 17 cleanly separates generic product features from owner setup; no Tailscale- or owner-specific Go code is proposed.
- **Hard rule 11/12:** `backup-db.sh` uses `docker exec` over the container socket (no DB password anywhere); `restore-drill.sh` uses `--env-file` (`0600`); owner DB is never touched by agents.

## Findings (4 major, 5 minor)

1. **F-V3-5-ADR-1 (major, consistency):** Section 15 (`docs/adr/0028-operations-backup-metrics.md:626-662`), `OD-62` (`:470`), and Section 19.1 (`:827-831`) still carry Revision 2's `User=neelesh`, `ExecStartPre=docker exec ...`, `/home/neelesh/.config/...`, and `"A dedicated account ... was not taken"`, contradicting Revision 3 (Section 20.3 and `:624`, which use `minicloud`, drop `ExecStartPre`, and move files to `/etc/minicloud/`).
2. **F-V3-5-ADR-2 (major, security/race):** Section 3.5 steps 2–3 (`:164-165`) read back the dump over Samba to verify `.sha256` before marking it "off-machine OK", which races with Mint's 10-minute mover (Section 20.1 `:884-888,906`) moving the pair out of `incoming/` to `archive/` (`ENOENT` on Zorin, permanent retry/no-prune).
3. **F-V3-5-ADR-3 (major, security/recovery):** Section 20.4 step 10 (`:1000`) resumes the audit puller after a pre-compromise restore without resetting Mint's `after_id` cursor; if Mint already pulled past the dump's `audit_events` sequence `M`, new events `M+1..cursor` on the rebuilt coordinator will be skipped.
4. **F-V3-5-ADR-4 (major, security/DoS):** Section 18.4 (`:785`) evicts `"the oldest entry that is not banned"` when `MINICLOUD_LIMIT_TABLE_MAX` (100,000) is full, leaving behavior undefined if all 100,000 entries are active bans.
5. **F-V3-5-ADR-5 (minor, consistency):** Section 3.5 (`:157,159`) still refers to `minicloud-backups/` owned by the owner's Unix account (`0700`) instead of `incoming/` writable by `mcbackup`, and Section 3.4 (`:138`) still says `"Pruning on either side deletes only dumps older than 7 days"`.
6. **F-V3-5-ADR-6 (minor, consistency):** `minicloud_address_limited_total` (Section 18.4 `:797`) is missing from the Section 5.2 series table (`:246-265`).
7. **F-V3-5-ADR-7 (minor, consistency):** V3-5g's `Depends on` (`:338`) omits `V3-5i` and `V3-5j` (both used in V3-5g per `:347,1127`), and `:974` cites `Section 20.5` instead of `Section 20.6` for disk encryption.
8. **F-V3-5-ADR-8 (minor, security):** `worker distrust` (Section 21.2–21.4) should hash each parsed `x509.Certificate.Raw` in `MINICLOUD_CA_FILE` to prevent PEM bundle/formatting bypasses, and document `--state-dir` when a systemd unit overrides `MINICLOUD_NODE_STATE_DIR`.
9. **F-V3-5-ADR-9 (minor, formatting):** `docs/post-v1/OPEN_DECISIONS.md:65` (`OD-62`) is missing its trailing `|` and `Implemented in` column, and `:70` (`OD-66`) has an extra `| V3-5d` column.

## Verification

- `make test-docs` (run last): `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs`
- Full details in `docs/agents/reviews/V3-5-ADR-audit.md` and `docs/agents/TASKS.md`.
