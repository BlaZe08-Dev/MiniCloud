# Review V3-5a2

- **Auditor:** Claude Code (`claude`)
- **Builder:** Gemini (`gemini`)
- **Branch audited:** `origin/agent/gemini/V3-5a2` (tip `5000922`)
- **Audit branch:** `agent/claude/V3-5a2-audit` (merged `origin/main` `6167ff2`; only `docs/agents/TASKS.md` conflicted, both entries kept)
- **Design spec:** ADR-0028 Section 20.1, fix round 1 F-2/F-5/F-10, OD-65, task spec 215
- **Verdict:** **CHANGES REQUESTED** (2 major, 4 minor, 1 nit). All tests use temp directories; Mint, the owner's database and the container were not touched.

The mover is a careful script for honest input: names are checked, nothing is overwritten, the archive only shrinks through retention. The two majors come from the ADR's own threat model (a hacked Zorin controls everything in `incoming/`, including names and sizes).

## Findings

- **F1 (major, `scripts/backup-mover.sh:209-217`):** an oversized valid dump blocks every later dump forever. The flood guard `return`s on the first file that does not fit. Files are visited in name order, so a valid pair named `minicloud-20000101T000000Z-schema1.dump` bigger than `--max-bytes-per-day` is first every day, trips the guard every day, and nothing behind it is ever archived. The real dumps then sit in `incoming/`, where Zorin can delete them. Evidence: `TestBackupMoverAudit_OversizedEarlyFileDoesNotBlockLaterDumps` fails. Fix: a file larger than the whole daily limit goes to `quarantine/` (alert); otherwise `continue` to smaller files instead of `return`.
- **F2 (major, `scripts/backup-mover.sh:280-299`):** retention trusts the timestamp in the name, which Zorin chooses. Valid-checksum dumps named years in the future always count as "younger than `--keep-days`" and fill the newest `--keep-min`, so the real old dumps are deleted. Dumps dated early in a past ISO week likewise replace the real weekly pick. This defeats "time alone never empties the archive" and the point of Section 20.1. Evidence: `TestBackupMoverAudit_FutureDatedJunkDoesNotEvictRealDumps` fails (3 junk dumps with `--keep-min 3` evict a 30-day-old dump). Fix: order and age by the file's arrival time on Mint (the mover can record it when archiving), or at least quarantine a name dated later than now plus a skew allowance; ADR text should say which.
- **F3 (minor, `:220-221`):** a crash between the two `mv` calls leaves the dump in `archive/` and its `.sha256` in `incoming/`. The next run sees "missing dump file", quarantines the checksum, and `archive/` keeps a dump with no checksum (restore drill cannot verify it). Evidence: `TestBackupMoverAudit_CrashMidMoveKeepsChecksumWithDump` fails. Fix: if `$ARCHIVE/$name` exists, treat the pair by the duplicate rules; move the `.sha256` first so a crash leaves a dump-less checksum instead.
- **F4 (minor, `:161`, `:220`):** `[ -f ]` follows symlinks, so a symlink named like a dump passes the check and `mv` puts the symlink itself in `archive/`; the archived "dump" then changes whenever its target does. Not reachable through a default Samba share (wide links off), hence minor. Evidence: `TestBackupMoverAudit_SymlinkNotArchived` fails. Fix: `[ -L ]` goes to quarantine.
- **F5 (minor, `:227-231`):** a post-move checksum mismatch (Zorin rewrote the dump between the check and the move) only logs. The corrupt file stays in `archive/`; a later correct send of that name is then refused as "duplicate name" and quarantined. By code reading, not executed (a real race). Fix: quarantine the archived pair on mismatch, or hash after moving into a staging name.
- **F6 (minor, `:104-121`, ADR 20.1):** the quarantine has no limit, no age, no size alert. Bad files (never counted by the flood guard, which counts accepted bytes only) pile up there for good; files with no `.dump`/`.sha256` name are never looked at and also stay in `incoming/`. Fix: count quarantined bytes in the daily limit, and add a size or count line to the journal.
- **F7 (nit):** a `.sha256` with no dump is quarantined at once, a `.dump` with no `.sha256` only after 24 h. Harmless with the V3-5a copy order (dump, then checksum), but a different copier would lose its checksum.

## Answers to the audit questions

| Question | Result |
|---|---|
| Never overwrites; deletes from `archive/` only by retention | Holds. `mv -n`, duplicate branch checks the archive first. Only deleting calls: `rm` in `do_retention`, and `rm` of the incoming copy (`:199`). Caveat F5. |
| Acts only after the final `.sha256` | Holds (loop is over `*.sha256`; the copier writes `.sha256.tmp` and renames). Test `NoActionBeforeFinalSha256` is real: mutant A8 below fails 8 tests. |
| Symlinks / odd names | Spaces and newline names are quarantined (`TestBackupMoverAudit_OddNamesQuarantined` passes). Symlinks: F4. |
| Crash mid-move | F3. |
| Quarantine grows forever | F6. |
| Orphans | `.dump` older than `--orphan-hours` (mtime) is quarantined; younger is left; fine. Checksum orphan: F7. |
| Retention days + weekly + keep-min | Logic correct for honest names. ISO year boundary (2020-W53 / 2021-W01) correct (`RetentionYearBoundaryAndSmallArchive` passes). An archive with fewer than keep-min dumps loses nothing (same test). `--keep-days 0 --keep-min 0` refused. Gap: "last W weeks" means the newest W weeks that have a dump, not calendar weeks; wording in `:19` and the ADR says last W weeks. Clock skew: names, not the clock, decide age, so a Mint clock jump forward deletes by the new "now" but never below keep-min; a name-time attack is F2. |
| Flood guard daily reset | Reset by UTC date in `.daily-bytes` (`FloodStateResetsNextUTCDay` passes); timer timezone does not matter. Left in `incoming/` after tripping: everything from the first non-fitting file on, plus all files all day. F1. Boundary: a dump exactly at the limit is accepted (new test; builder's tests missed mutant A6). |
| `User=blazeee` in the unit | Acceptable as written because the header says so and the sibling templates do the same (`minicloud-backup.service` `User=neelesh`, `minicloud-worker.service` `User=blazeee`); there are no "other templates" with a placeholder to match. The owner's principle is "owner setup in runbooks": the runbook Part 8 does list the owner values. Recommendation, not a finding: when V3-5g writes the owner install, a `sed`/drop-in with the real values would keep the template free of them. |
| Folders from settings | Yes: `--incoming/--archive/--quarantine` and `MINICLOUD_MOVER_*`. The script has no owner paths. The unit passes `/srv/minicloud/...` as arguments; fine for a template. |

## V3-5a minor fixes

- **F-V3-5a-1** (modes on `.sha256` and `.counts`): really fixed. Mutant A9 (`umask 077` to `022` in `scripts/backup-db.sh`) now fails `TestBackupScript_RestoreListCheck`.
- **F-V3-5a-2** (duplicates in `held.list`): really fixed. Mutant A10 (the dedupe line removed) fails `TestBackupScript_MissingSentListSendsOnlyNewest`.

## Mutants (all applied to `scripts/backup-mover.sh` or `scripts/backup-db.sh` in place, then restored with `git checkout`; the script is run through `bash`, so the working tree is the test target)

| ID | Change | Result |
|---|---|---|
| A1 | `mv -n` to `mv -f` on the dump move | **Survived** all tests. Not observable without a race; equivalent in practice because the duplicate check runs first. |
| A2 | checksum comparison replaced by `false` | caught: `BadChecksumAndNameRefused` |
| A3 | keep-min `-le` to `-lt` | caught: `RetentionKeepsNewestNAndWeekly` |
| A4 | weekly keeps the newest of the week, not the oldest | caught: `RetentionKeepsNewestNAndWeekly` |
| A5 | duplicate with a different checksum deletes the archived file | caught: `DuplicateHandling`, `NothingDeletedFromArchiveExceptByRetention` |
| A6 | flood guard `-gt` to `-ge` | **Survived** the builder's tests; caught by my new `FloodGuardAcceptsExactlyTheLimit`. |
| A7 | weeks sorted ascending | caught: `RetentionKeepsNewestNAndWeekly`, `RetentionYearBoundary...` |
| A8 | loop over `*.dump` instead of final `.sha256` | caught: 8 tests including `NoActionBeforeFinalSha256` |
| A9 | `umask 022` in `backup-db.sh` | caught: `RestoreListCheck` |
| A10 | held-list dedupe removed | caught: `MissingSentListSendsOnlyNewest` |

## Tests added (`tests/integration/backup_mover_audit_test.go`)

8 tests. 4 pass (`OddNamesQuarantined`, `RetentionYearBoundaryAndSmallArchive`, `FloodStateResetsNextUTCDay`, `FloodGuardAcceptsExactlyTheLimit`). 4 fail on purpose as evidence for F1 to F4 and will pass once those are fixed; they are not a regression in the gate (the auditor branch is not merged until the fixes land).

## Gate

See `reports/claude/V3-5a2-audit.md` for the exact commands and verbatim counts.
