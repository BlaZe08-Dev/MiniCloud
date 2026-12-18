# V3-5e audit (Claude) — DRAFT, incomplete

Status: **in progress** (usage limit reached). No verdict yet. Raw outputs are in `~/mc-mut-claude/ev/` (throwaway, not committed).
Audited: `origin/agent/gemini/V3-5e` `aad0ad9` (`origin/main` already merged in; nothing new).

## Done so far

1. Reproducibility (executed, throwaway clone `~/mc-mut-claude/repo`, local tags only, none pushed):
   - With tag `v1.9.9`: two `make release` runs and both `verify-release` clones all give
     `7f3bcb57099f375ed791930e508bf5c9325662501690e7b7f666c8b479013ba6`; `verify-release PASSED`; `mod ... v1.9.9`.
   - Mutations: removing `-trimpath` is caught (`coordinator ... differ: byte 266`, exit 2); removing `--mtime` is caught
     (tarball `differ: byte 13`, exit 2); removing `-n` from `gzip` is **not** caught, but that is expected: gzip reading
     a pipe writes no name and mtime 0 (`1f 8b 08 00 00 00 00 00`), so `-n` is redundant there.
2. Guards (executed): missing TAG, missing tag, untracked file, modified file, HEAD != tag all refused (exit 2) and nothing
   was written to `DIST_DIR`. `release` writes nothing outside `DIST_DIR` apart from the Go build cache.
   Normal failures clean up `verify-release` temp dirs.
3. `make build -trimpath` (executed): version stamp intact (`strings worker | grep -cx v1.4.0-465-gaad0ad9` = 1), no home
   path in the four binaries, `make demo` passes. `scripts/test-mixed-fleet.sh:272` only prints `-ldflags` and asserts on
   `vcs.revision`, so it is unaffected (confirmed by code reading; `make test-mixed-fleet` NOT run yet).

## Findings so far

- **F1 (major).** `verify-release` compares two `--depth 1` clones with each other, never with the `DIST_DIR` artefact that
  is published. With a tag Go cannot use as the module version (executed: `v9.9.9-audit`, `v9.9.9` — v2+ needs `/vN`),
  the full checkout stamps `mod v1.4.1-0.2026...` but the shallow clones stamp `mod v0.0.0-2026...`: published tarball
  `75e51a0d...` vs verify `849c729f...`, and `verify-release` still printed PASSED. Fix: compare against
  `$(DIST_DIR)/SHA256SUMS.txt` when present, and/or refuse unless `go version -m worker` shows `mod ... $(TAG)`.
- **F2 (minor).** Ctrl-C (SIGINT to the process group) during `verify-release` leaves both `/tmp/mc-verify-*` clones
  (executed, exit 130): recipes run under dash, whose `trap ... EXIT` does not run on a signal. Fix: also trap INT TERM HUP.
- **F3 (minor).** `build-worker-static` has no `-trimpath`; `worker-static` still contains `/home/neelesh` (executed).
- **F4 (minor, inferred).** README step 4 `make demo` is in-memory, so it never uses the database from step 3.

## Not done yet

- `make test-mixed-fleet` run; README "From a clean checkout" run in a fresh clone (with a throwaway
  `COMPOSE_PROJECT_NAME`/`POSTGRES_PORT`, never the owner's container); container-clash warning check;
  RELEASE_CHECKLIST AM-6 review (tags owner-only); report, TASKS entry, `make test-docs`, push.
