# V3-5e audit (Claude Code)

Audited: `origin/agent/gemini/V3-5e` at `aad0ad9`. `origin/main` was merged in and was already up to date.
Spec: ADR-0028 Section 7, the V3-5e row in Section 8, and AM-6 in Section 13.
Date: 2026-12-18. Auditor branch: `agent/claude/V3-5e-audit`.

## Verdict

**CHANGES REQUESTED.** There are 2 major, 3 minor and 1 nit finding. The release mechanics are correct: two builds give
identical bytes, the guards refuse what they should, and `-trimpath` breaks nothing (all executed). Two problems remain:
`verify-release` never checks the artefact that is published (F1), and the README "From a clean checkout" fails when
followed literally and is unsafe on a machine that already runs `minicloud-postgres` (F2).

No git tag was pushed. Test tags (`v9.9.9-audit`, `v9.9.9`, `v1.9.9`) were made only in the throwaway clone
`~/mc-mut-claude/repo`, whose origin is the local repository. That clone is deleted at the end of the audit. The owner's
container and database were not touched: `docker ps` shows `minicloud-postgres Up 22 hours (healthy)` before and after.
A separate throwaway container `mc-audit-pg` (tmpfs, `127.0.0.1:55433`) was used and then removed.

## 1. Reproducibility (executed)

Throwaway clone of `aad0ad9`, go1.27.4 and GNU tar 1.35. Tag `v1.9.9` (annotated, local only):

```
== releaseC1.txt / releaseC2.txt (two make release runs, same DIST_DIR)
7f3bcb57099f375ed791930e508bf5c9325662501690e7b7f666c8b479013ba6  minicloud-v1.9.9-linux-amd64.tar.gz
exit=0
7f3bcb57099f375ed791930e508bf5c9325662501690e7b7f666c8b479013ba6  minicloud-v1.9.9-linux-amd64.tar.gz
exit=0
== make verify-release TAG=v1.9.9
7f3bcb57099f375ed791930e508bf5c9325662501690e7b7f666c8b479013ba6  minicloud-v1.9.9-linux-amd64.tar.gz
7f3bcb57099f375ed791930e508bf5c9325662501690e7b7f666c8b479013ba6  minicloud-v1.9.9-linux-amd64.tar.gz
cmp OK: coordinator
cmp OK: worker
cmp OK: mc
cmp OK: migrate
cmp OK: minicloud-v1.9.9-linux-amd64.tar.gz
verify-release PASSED for v1.9.9
exit=0
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.9.9	
```

Deliberate breaks. Each was committed in the clone, the tag was moved there, `make verify-release` was run, and the
change was undone with `git reset --hard aad0ad9`:

| Mutation | Result |
|---|---|
| `go build -trimpath` changed to `go build` in `release` | **caught**: `verify exit=2`, `.../coordinator ... differ: byte 266, line 1` |
| `--mtime="@$$SOURCE_DATE_EPOCH"` removed | **caught**: `verify exit=2`, `...tar.gz ... differ: byte 13, line 1` |
| `gzip -n` changed to `gzip` | **not caught**: `verify exit=0`, both sums `6fa36d9e...`. Expected, see F6 |

## 2. Release guards (executed)

```
$ make release                      -> ERROR: TAG is required (usage: make release TAG=vX.Y.Z)            exit=2
$ make release TAG=v1.0.99          -> ERROR: git tag 'v1.0.99' does not exist                             exit=2
  (untracked file)                  -> ERROR: working tree is dirty; commit or stash changes first         exit=2
  (modified README.md)              -> ERROR: working tree is dirty; commit or stash changes first         exit=2
  (commit after the tag)            -> ERROR: HEAD (0336379f...) does not match tag v1.9.9 (aad0ad9a...)   exit=2
$ make verify-release               -> ERROR: TAG is required (usage: make verify-release TAG=vX.Y.Z)     exit=2
$ make verify-release TAG=v1.0.99   -> ERROR: git tag 'v1.0.99' does not exist                             exit=2
ls: cannot access '/home/neelesh/mc-mut-claude/distG': No such file or directory
```

(Shortened to one line per case; the full output is in the evidence file `guards.txt`.)

- After the failed `verify-release` runs (the trimpath and mtime mutations), no `/tmp/mc-verify-*` was left behind (executed).
- After a SIGINT, both temp clones were left behind: see F3.
- Writes outside `DIST_DIR` (executed: `find -newer` on the clone, its parent and `/tmp` after a `release`): none, apart from
  Go's build cache and its short-lived build directories. `git status --porcelain` was empty.

## 3. `make build -trimpath` (executed)

```
	build	-trimpath=true
	build	vcs.revision=aad0ad9aabfab3445e6e9bb0a475e36c689f2d85
	build	vcs.modified=false
make MINICLOUD_VERSION: v1.4.0-465-gaad0ad9
strings worker | grep -cx <MINICLOUD_VERSION>: 1
coordinator: occurrences of /home/neelesh: 0
worker: occurrences of /home/neelesh: 0
mc: occurrences of /home/neelesh: 0
migrate: occurrences of /home/neelesh: 0
worker-static: occurrences of /home/neelesh: 1
```

- Version stamping still works. `-ldflags` is no longer recorded in `go version -m`. `scripts/test-mixed-fleet.sh:272` only
  prints that line and asserts on `vcs.revision` (`:274`). `scripts/test-two-machine.sh:310` uses only `vcs.*` (both
  confirmed by code reading). Nothing else in `scripts/`, `cmd/`, `internal/` or `tests/` reads build paths or `-ldflags`
  from a binary (grep for `go version -m|ReadBuildInfo|runtime.Caller|trimpath`).
- `make demo`: `=== MiniCloud Local Core Demo Completed Successfully! ===`, `exit=0`.
- `make test-mixed-fleet` (it takes the heavy lock itself; database `minicloud_claude_test`):
  `PASS: test-mixed-fleet (v1.4.0, e881a2b and v1.4.0-466-g83b8adf) in 53 s`, `exit=0`. Control (b) failed as designed.
- `build-worker-static` was not changed: see F4.

## 4. README "From a clean checkout" (executed in a fresh clone `~/mc-mut-claude/fresh`)

Step 3, `make db-up`. Run as a compose **dry run** (`--dry-run`, which does not change Docker state) because a real run
would touch the owner's container:

```
$ docker compose -f deployments/docker-compose.yml --env-file .env config | grep -E "^name:|container_name|name: minicloud|published"
name: deployments
    container_name: minicloud-postgres
        published: "5433"
    name: minicloud_pgdata
$ docker compose -f deployments/docker-compose.yml --env-file .env --dry-run up -d   (literal make db-up, dry run)
 Container minicloud-postgres Recreate 
 Container minicloud-postgres Recreated 
 Container minicloud-postgres Starting 
 Container minicloud-postgres Started 
exit=0
$ COMPOSE_PROJECT_NAME=mcaudit POSTGRES_PORT=55433 docker compose ... --dry-run up -d
time="..." level=warning msg="volume \"minicloud_pgdata\" already exists but was created for project \"deployments\" (expected \"mcaudit\"). Use `external: true` to use an existing volume"
 Network mcaudit_default Creating 
 ...
 Container minicloud-postgres Creating 
```

Remaining steps, with a throwaway `postgres:16-alpine` container `mc-audit-pg` on `127.0.0.1:55433` in place of `make db-up`.
The fresh clone's `.env` URLs pointed at that port:

```
$ make build
Build complete. Executables located in bin/
exit=0
$ ./bin/migrate   (literal, env not exported)
2026/12/18 19:32:42 ERROR configuration error err="database URL must be provided via MINICLOUD_DATABASE_URL environment variable"
exit=1
$ set -a; . ./.env; set +a; ./bin/migrate   (throwaway DB on :55433)
Successfully applied 16 migration(s).
exit=0
$ make demo
=== MiniCloud Local Core Demo Completed Successfully! ===
exit=0
$ make gate
exit=0
PASS 1058 SKIP 261 FAIL 0
GATE PASSED (261 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
$ git status --porcelain
```

## 5. RELEASE_CHECKLIST.md (AM-6)

Confirmed by code reading. AM-6 is applied: Step 3 now calls `make release`, and Step 4 adds `make verify-release` and
`sha256sum -c` in `/tmp/minicloud-dist`. The `gh release create` paths match that `DIST_DIR`. The flag list matches the
Makefile. The ownership rule at the top is unchanged: only the owner tags and publishes. Tagging (Step 3.1) and
`git push origin <tag>` (Step 5) are still the owner's steps, and the Makefile never creates or pushes a tag. Step 4.1
says `verify-release` "checks `cmp` on all four binaries and on the tarball plus `SHA256SUMS.txt`". That is true, but it
compares the two clones with each other, not with `/tmp/minicloud-dist` (F1).

## Findings

- **F1 (major): `verify-release` does not check the published artefact.** It builds two `--depth 1` clones and compares
  them with each other. It never compares them with `$(DIST_DIR)/SHA256SUMS.txt` from the owner's `make release`, the
  file that Step 5 uploads. Executed example: tag `v9.9.9-audit`. The full clone stamped
  `mod ... v1.4.1-0.20261218113610-aad0ad9aabfa`, and the shallow clones stamped `mod ... v0.0.0-20261218113610-aad0ad9aabfa`.
  Result: release tarball `75e51a0d...` against verify `849c729f...`, and `verify-release` still printed `PASSED`.
  Any tag Go cannot use as this module's version does this. Major versions 2 and up need a `/vN` module path, so
  `v9.9.9` did the same (`ba979212...` against `9c28d785...`, PASSED). Any other difference in the owner's environment
  (for example `GOFLAGS`) would pass unseen in the same way. Smallest fix: when `$(DIST_DIR)/SHA256SUMS.txt` exists,
  have `verify-release` `diff` it with the clones' sums. Optionally, `release` refuses unless `go version -m` shows
  `mod ... $(TAG)`.
- **F2 (major): the README "From a clean checkout" is not correct for a new user and has no warning.**
  (a) A literal `./bin/migrate` fails: `.env` is never loaded, and `cmd/migrate` reads only `MINICLOUD_DATABASE_URL` from the
  environment (`cmd/migrate/main.go:20`). The README needs `set -a; . ./.env; set +a` (or an export) first.
  (b) On a machine that already runs `minicloud-postgres` (the owner's laptop, or a user's second checkout), a literal
  `make db-up` plans to **recreate** that container. The compose project name is `deployments`, taken from the compose
  file's directory, so it is the same in every clone. The README has no warning.
  (c) ADR-0028 Section 7.3's escape, a different `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT`, cannot work as written:
  `container_name: minicloud-postgres` and the volume name `minicloud_pgdata` are hard-coded, so the run would clash
  on the container name and share the volume. This is why Gemini skipped `db-up`/`migrate`. That means the Section 7.3
  exit criterion (steps 3 to 5 run in a fresh clone) is not met by either recorded run. Mine replaced `db-up` with a
  hand-started container.
  **Question for the owner (Hard rule 7):** either (i) parametrise `container_name` and the volume name in
  `deployments/docker-compose.yml`, with the current values as defaults, so Section 7.3 works as designed, or (ii)
  amend Section 7.3 to accept a run "with the owner present" (the other option it already names), and add a README
  warning: "if `minicloud-postgres` already runs on this machine, skip `make db-up` and point `.env` at it".
- **F3 (minor): Ctrl-C leaves the `verify-release` temp clones behind.** Recipes run under `/bin/sh`
  (`/usr/bin/dash`). Dash does not run `trap ... EXIT` on a signal. Executed: SIGINT to the process group gave
  `exit=130`, and `/tmp/mc-verify-a.a7B6VW` and `/tmp/mc-verify-longer-b.hEFthH` were left behind. Fix: also
  `trap 'rm -rf ...; exit 130' INT TERM HUP`.
- **F4 (minor): `build-worker-static` has no `-trimpath`.** `worker-static` still contains the home path (executed above).
  ADR-0028 Section 7.2 names only `make build`, but its reason ("no home path") applies to this binary too, and it is the
  binary copied to a second machine.
- **F5 (minor): README step 4 `make demo` does not use the database set up in step 3.** `scripts/demo.sh` runs in-memory
  on `127.0.0.1:8080` (executed: it passes with no database). It is the "Quick start with `MINICLOUD_STORAGE_DRIVER=postgres`"
  that proves the database path. Suggest naming that one as the database check.
- **F6 (nit, no change needed): `gzip -n` is redundant in this pipeline.** gzip reading a pipe writes no name and mtime 0
  (executed: `printf x | gzip | od` gives `1f 8b 08 00 00 00 00 00`). Keep it as a defence; it explains why that mutation passed.

Not checked: `make release` on a second machine, or on a later day with the same tag (ADR-0028 Section 7.2, planned for the next tag).
