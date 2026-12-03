Task: CHECKLIST-1
Branch: agent/gemini/CHECKLIST-1
Work tip (last commit before this report): 7c75f6ef6a5630df27974c70ecab0d37fbcffc49
Date: 2026-12-03

# Handoff CHECKLIST-1

Branch / last commit: `agent/gemini/CHECKLIST-1` / `7c75f6ef6a5630df27974c70ecab0d37fbcffc49` (based on `origin/main` at `2c30a90`)

## What changed (by package)
- `docs/release/RELEASE_CHECKLIST.md`:
  - Reordered Steps 3–5 so the annotated tag is created locally (`git tag -a ...`, not pushed) in Step 3 before building binaries and the deterministic tarball.
  - Added the `git tag -d "${RELEASE_TAG}"` escape hatch in Steps 3 and 4 if build or verification fails before pushing.
  - Updated Step 4 to state that `go version -m <binary>` prints the release tag on the `mod` line (e.g. `mod	github.com/BlaZe08-Dev/MiniCloud	v1.3.0`), because the local tag already exists on `HEAD` during `go build`.
  - Updated Step 5 to push the already-created local tag (`git push origin "${RELEASE_TAG}"`) and publish the GitHub release.
  - Updated the Ownership rule line to reference Steps 3 and 5.
- `docs/release/v1.3.0-notes.md`:
  - Appended `## Reproducing this release (note added 2026-12-03)` at the end of the file without modifying any published text above it.

## Design decisions and deviations from the design doc (with reasons)
- **Important finding on `v1.3.0` reproduction (`--no-tags` vs. `git tag -d v1.3.0`):**
  - Executing `git clone --no-tags https://github.com/BlaZe08-Dev/MiniCloud && git -C MiniCloud checkout 459ff4f` and running Step 3 omitted `v1.2.0` as well as `v1.3.0`, so Go stamped `v0.0.0-20261203092355-459ff4f31cee` and produced SHA-256 `5891bb1cc064df59ff81dc9f87e3d13924ec2fb8b6035cedb40783b501d6224c` (does **not** match `2ebd6725...f38d`).
  - Cloning with tags and deleting only `v1.3.0` locally (`git clone https://github.com/BlaZe08-Dev/MiniCloud && git -C MiniCloud tag -d v1.3.0 && git -C MiniCloud checkout 459ff4f`) kept `v1.2.0` as the nearest ancestor tag, so Go stamped `v1.2.1-0.20261203092355-459ff4f31cee` and reproduced the exact published SHA-256 `2ebd6725a1905f4903c558dcd2ab38c5a938e49ecaf7a2a14d03ca21a80df38d`.
  - Per the task spec ("Execute this exactly and confirm `2ebd6725…f38d` before you write it down") and AGENTS.md accuracy rules, `docs/release/v1.3.0-notes.md` documents the verified `git tag -d v1.3.0` procedure and explains why `--no-tags` produces a different checksum.

## Tests added
None (docs-only task).

## Commands run + real output

### 1. Database preflight & environment
```text
worktree: /home/neelesh/MiniCloud-gemini
test URL: postgres://***@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable
test DB:  minicloud_gemini_test
preflight OK
go version go1.27.4 linux/amd64
```

### 2. `v1.3.0` reproduction with `--no-tags` (executed, did NOT match)
```text
HEAD is now at 459ff4f Merge branch 'agent/gemini/REL-5-audit'
5891bb1cc064df59ff81dc9f87e3d13924ec2fb8b6035cedb40783b501d6224c  minicloud-v1.3.0-linux-amd64.tar.gz
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/worker
	mod	github.com/BlaZe08-Dev/MiniCloud	v0.0.0-20261203092355-459ff4f31cee	
```

### 3. `v1.3.0` reproduction with `git tag -d v1.3.0` (executed, exact match)
```text
Deleted tag 'v1.3.0' (was e443976)
HEAD is now at 459ff4f Merge branch 'agent/gemini/REL-5-audit'
2ebd6725a1905f4903c558dcd2ab38c5a938e49ecaf7a2a14d03ca21a80df38d  minicloud-v1.3.0-linux-amd64.tar.gz
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/worker
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.2.1-0.20261203092355-459ff4f31cee	
```

### 4. Dry-run of new local-tag release order (`v0.0.0-dryrun`, nothing pushed, clones deleted)
```text
HEAD is now at 2c30a90 Merge branch 'agent/gemini/REL-6'
=== Build 1 (first clone) ===
c4d00ce1682e0edb4d46c70575d4f0ac210003965d5d942feebe98f9b16ee987  minicloud-v0.0.0-dryrun-linux-amd64.tar.gz
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/worker
	mod	github.com/BlaZe08-Dev/MiniCloud	v0.0.0-dryrun	
=== Build 2 (first clone) ===
c4d00ce1682e0edb4d46c70575d4f0ac210003965d5d942feebe98f9b16ee987  minicloud-v0.0.0-dryrun-linux-amd64.tar.gz
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/worker
	mod	github.com/BlaZe08-Dev/MiniCloud	v0.0.0-dryrun	
=== Second fresh clone + fetch local tag ===
From ../first
 * [new tag]         v0.0.0-dryrun -> v0.0.0-dryrun
=== Build 3 (second clone) ===
c4d00ce1682e0edb4d46c70575d4f0ac210003965d5d942feebe98f9b16ee987  minicloud-v0.0.0-dryrun-linux-amd64.tar.gz
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/worker
	mod	github.com/BlaZe08-Dev/MiniCloud	v0.0.0-dryrun	
```

### 5. `make test-docs` and `make gate`
```text
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.662s
exit=0
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 265 database skips, each in exactly one target
PASS 601 SKIP 144 FAIL 0
-- tail of .gate.log
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.047s
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 265 database skips, each in exactly one target
GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

### 6. `git diff --stat origin/main` (at work tip `7c75f6e`)
```text
 docs/release/RELEASE_CHECKLIST.md | 25 +++++++++++++++----------
 docs/release/v1.3.0-notes.md      | 12 ++++++++++++
 2 files changed, 27 insertions(+), 10 deletions(-)
```

## Owner command to update the v1.3.0 GitHub release page (not run)
```bash
gh release view v1.3.0 --json body -q .body > /tmp/v1.3.0-release-body.md && \
cat <<'EOF' >> /tmp/v1.3.0-release-body.md

## Reproducing this release (note added 2026-12-03)

`v1.3.0` was built before the `v1.3.0` tag existed on `459ff4f`, while `v1.2.0` was already tagged, so Go stamped the module version as `v1.2.1-0.20261203092355-459ff4f31cee`. A normal clone with `v1.3.0` present stamps `v1.3.0` and gives a different tarball checksum, and `git clone --no-tags` omits `v1.2.0` as well (stamping `v0.0.0-20261203092355-459ff4f31cee`, SHA-256 `5891bb1cc064df59ff81dc9f87e3d13924ec2fb8b6035cedb40783b501d6224c`).

To reproduce the published `minicloud-v1.3.0-linux-amd64.tar.gz` SHA-256 (`2ebd6725a1905f4903c558dcd2ab38c5a938e49ecaf7a2a14d03ca21a80df38d`), clone with tags, delete only `v1.3.0` locally, check out `459ff4f`, and run the build and deterministic tarball commands from `docs/release/RELEASE_CHECKLIST.md` (executed 2026-12-03 with `go1.27.4`):

```bash
git clone https://github.com/BlaZe08-Dev/MiniCloud
git -C MiniCloud tag -d v1.3.0
git -C MiniCloud checkout 459ff4f
```
EOF
gh release edit v1.3.0 --notes-file /tmp/v1.3.0-release-body.md && rm -f /tmp/v1.3.0-release-body.md
```

## Known gaps / TODOs
- Owner to review and run the `gh release edit v1.3.0` command above if desired.

## Open questions for the orchestrator
None.

## Security review
- **Assumptions challenged:** Challenged whether `git clone --no-tags` reproduces the `v1.3.0` tarball SHA-256 (`2ebd6725...f38d`); proved by execution that `--no-tags` drops `v1.2.0` as well, yielding `v0.0.0-...` and SHA-256 `5891bb1c...224c`, whereas deleting only `v1.3.0` (`git tag -d v1.3.0`) reproduces `2ebd6725...f38d`.
- **Attacks / checks tried:** Executed two-clone dry-run of local-tag release order (`v0.0.0-dryrun`) confirming byte-identical tarballs (`c4d00ce1...e987`) and `mod` line (`v0.0.0-dryrun`) across builds and across a fresh clone fetching only the local tag.
- **Not tested:** `make test-db`, `make test-security`, `make test-outage` (docs-only change; no `.go` or `.sql` files modified).
- **Findings:** None.
