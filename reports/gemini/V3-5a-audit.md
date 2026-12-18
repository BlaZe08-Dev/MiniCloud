Task: V3-5a-audit
Branch: agent/gemini/V3-5a-audit
Work tip (last commit before this report): e6eb914
Date: 2026-12-18

# Review V3-5a

Commit reviewed: `7999dd3` (`origin/agent/claude/V3-5a`, work tip `93a69b1`, merged `origin/main` `813def1`)
Verdict: APPROVE (0 blocker, 0 major, 2 minor notes)

## Handoff claims re-run
- 10 fake-docker tests (`env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -run TestBackupScript_ ./tests/integration/`): `PASS` (10 passed, 1 skipped `TestBackupScript_RealDumpOwnTestDatabase`). Match: yes.
- Real-DB test (`flock ~/.minicloud-heavy.lock bash -c 'set -a; source .env; set +a; go test -v -race -run TestBackupScript_RealDumpOwnTestDatabase ./tests/integration/'` against `minicloud_gemini_test` after resetting `public` per `AGENTS.md` section 9): `--- PASS: TestBackupScript_RealDumpOwnTestDatabase (0.55s)`. Match: yes.
- `systemd-analyze verify deployments/systemd/minicloud-backup.{service,timer} deployments/systemd/minicloud-backup-copy.{service,timer}`: only `Command /home/neelesh/MiniCloud/scripts/backup-db.sh is not executable: No such file or directory` (not on `main` yet; `100755` in git); no syntax/unit errors. Match: yes.
- `make test-docs`: `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 1.015s`. Match: yes.

## Mutation tests (5 new mutants caught in `~/mc-mut-gemini`)
- A1 (`send_one` skips `rm -f -- "$dest/$n"` on read-back mismatch): caught by `TestBackupScript_ChecksumOnlyAfterReadBack` (`FAIL`).
- A2 (`do_prune` ignores checksum in `in_sent`): caught by `TestBackupScript_RetentionKeepsUnsent` (`FAIL`).
- A4 (`do_copy` skips writing `held.list` when `sent.list` missing): caught by `TestBackupScript_MissingSentListSendsOnlyNewest` (`FAIL`).
- A5 (`do_copy` exits `0` instead of `1` when `sent.list` missing): caught by `TestBackupScript_MissingSentListSendsOnlyNewest` (`FAIL`).
- A6 (`do_copy` skips renaming `.sha256.tmp` to `.sha256`): caught by `TestBackupScript_CopyNeverReadsIncoming` (`FAIL`).
- Plus A3 (`umask 077` -> `umask 022`) passed `TestBackupScript_RestoreListCheck` because it only asserts `0600` on `.dump` (`mktemp`), not `.sha256`/`.counts` (recorded as minor `F-V3-5a-1`).

## Findings
- F-V3-5a-1 (minor, `tests/integration/backup_script_test.go:191-193`, executed via mutant A3): `TestBackupScript_RestoreListCheck` checks `0600` only on `.dump`, not `.sha256`, `.counts`, `sent.list`, or `held.list`.
- F-V3-5a-2 (minor, `scripts/backup-db.sh:160`, confirmed by code reading): `local_dumps | head -n -1 >>"$HELD"` appends duplicate entries if `sent.list` is lost more than once (harmless for `grep -qxF`).

## Deviations judged
- (a) `held.list`: APPROVED (safe `0600`, prevents resend burst and premature pruning, runbook Part 7 is clear).
- (b) Row counts in separate `docker exec`: APPROVED (drift risk acceptable for approximate restore check; `--snapshot` with `pg_export_snapshot()` is a cheap future option if exact parity is needed).
- (c) Mint mover deferred: APPROVED (drop format `<name>.dump` + `<name>.dump.sha256` in `sha256sum` format matches ADR-0028 Section 20.1).

## Review artifacts
- `docs/agents/reviews/V3-5a-audit.md`
- `docs/agents/TASKS.md` (entry `V3-5a-audit`)
- `reports/gemini/V3-5a-audit.md`
