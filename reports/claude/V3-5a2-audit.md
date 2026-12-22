# Report V3-5a2-audit

- Auditor: Claude Code. Branch `agent/claude/V3-5a2-audit` from `origin/agent/gemini/V3-5a2` (`5000922`) + `origin/main` (`6167ff2`); the only conflict was `docs/agents/TASKS.md` (both entries kept).
- Verdict: **CHANGES REQUESTED** (2 major, 4 minor, 1 nit). Details: `docs/agents/reviews/V3-5a2-audit.md`.
- Everything ran on temp directories; Mint, the owner's database and container were not touched. No sudo, no units installed.

## What I ran
- `gofmt -l .` empty; `go vet ./...` and `go build ./...` ok.
- `env -u MINICLOUD_TEST_DATABASE_URL go test -race -count=1 ./...` (log `gate-unset.log`): 26 packages `ok`; the only failures are my 4 evidence tests (`TestBackupMoverAudit_OversizedEarlyFileDoesNotBlockLaterDumps`, `..._FutureDatedJunkDoesNotEvictRealDumps`, `..._CrashMidMoveKeepsChecksumWithDump`, `..._SymlinkNotArchived`), which pass once F1 to F4 are fixed. They fail in `tests/integration`, so that package is red on this branch until the fixes land.
- `flock ~/.minicloud-heavy.lock make test-db` (log `gate-db.log`, per-worktree DB): top-level `--- PASS` 415, `--- SKIP` 0, `--- FAIL` 0; no package FAIL.
- Added tests: `tests/integration/backup_mover_audit_test.go`, 8 tests (4 pass, 4 fail as evidence).
- Mutants A1 to A10: 8 caught by the builder's tests or my new ones, 1 survived the builder's tests and is now caught (A6, flood `-ge`), 1 survived everything (A1, `mv -f`, not observable without a race). Table in the review.

## Not done
- The `.dump` / `.sha256` race with a real SMB copy and the real Mint folder modes (`2770`, `create mask`) need Mint (V3-5g).
- F5 (post-move checksum mismatch) is from code reading; a race cannot be forced in a temp-directory test.
- `make test-docs` was run last; result below.
- `make test-docs` (run last): `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 1.226s`.
