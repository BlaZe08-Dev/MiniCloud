Task: REL-5-PREP
Branch: agent/gemini/REL-5-PREP
Work tip (last commit before this report): cb52224
Date: 2026-12-03

# Handoff REL-5-PREP

Branch / last commit: `agent/gemini/REL-5-PREP` / `cb52224` (base: `origin/main` at `b08b238`)

## What changed (by package)
- `docs/release/NEXT-notes.md` (new): draft release notes (`DRAFT, not released`) written for a `v1.2.0` user covering Highlights, Behaviour changes (with concrete examples for every `400 MALFORMED_JSON` rejection and `GET /v1/jobs/{job_id}/attempts`, each citing `CHANGELOG.md` `[Unreleased]`, plus the `v1.2.0-notes.md` correction), Upgrade steps (no migration), Rollback to `v1.2.0` (and which protections are lost), Legacy data (read-only count query from `reports/claude/C3b.md`), and Known limitations (`SEC-069` output part open until `V3-2`).
- `CHANGELOG.md`: added `GATE-1` and `GATE-2` under `## [Unreleased]` -> `### Added`; `[Unreleased]` was not renamed.

## 1. Version recommendation (Proposed — owner decides)
- **Recommended version:** **`v1.3.0`** (minor release), with `v1.2.1` as the patch alternative if the owner treats the three `/v1` changes strictly as security bug fixes.
- **Exact rules relied on:**
  - `docs/adr/0004-version-boundaries-and-compatibility.md` Section 1 and Section 2, item 1: V2 is reserved for scheduling research and transport evaluation (and per ADR-0018, node capability inventory and capability-aware scheduling), while a `/v2` major API prefix is required only for general breaking API changes. `ADR-0023` (V2-3 placement) is not merged and not in this release, and no database migration has occurred since `000008`.
  - `docs/adr/0004-version-boundaries-and-compatibility.md` Amendments (2026-12-01 OD-28/C1, 2026-12-02 OD-27/C3, 2026-12-03 C3b) and `AGENTS.md` Section 1 compatibility exceptions: all three `/v1` changes (`lease_token_hash` removal on attempt listings; strict single-value unique-key JSON decoding; `POST /v1/jobs` invalid UTF-8 rejection) were made under narrow owner-approved exceptions *within `/v1`*, so no `/v2` major bump is triggered.
  - `CHANGELOG.md` line 6 (`Semantic Versioning 2.0.0`): a minor bump (`v1.3.0`) fits notable, visible `/v1` behaviour changes (requests that previously succeeded now return `400 MALFORMED_JSON`, and `lease_token_hash` is removed from attempt responses) alongside quality-gate tooling additions (`GATE-1`, `GATE-2`), consistent with `v1.1.0` and `v1.2.0`.

## 2. CHANGELOG.md audit (`v1.2.0` `ab7c921` .. `origin/main` `b08b238`)
Checked all 18 merged items in `git log --merges --oneline v1.2.0..origin/main`:
- **Already present in `CHANGELOG.md` `[Unreleased]`:** `C1` (`6dd1cc8`), `C3` (`9d62e3e`), `C3b` (`3434d1d`). (Note: their entries still carry `[Proposed until merged]` in the ADR amendment parentheticals; left untouched.)
- **Missing and added under `[Unreleased]` -> `### Added` (user/contributor-visible tooling):**
  - `GATE-1` (`dcbe292`, audit `fa19988`): `make test-db` shares `make test-security`'s URL resolution and own-database guard (`tests/require-own-db.sh`) and runs all non-outage DB tests.
  - `GATE-2` (`8b03e51`): `make gate` runs `scripts/check-db-coverage.sh` to enforce exact-once DB test coverage across `test-db`, `test-security`, and `test-outage`.
- **Missing and intentionally NOT added (docs/analysis/test-only, not user-visible):**
  - Docs/analysis only: `REL-4` (`a1f7f95`), `DOC-HARDEN-1` (`493d536`), `DOC-SYNC-5` (`fc92bdb`), `DOC-SYNC-6` (`9573195`), `DOC-AUDIT-2` (`ee69611`), `DOC-SYNC-7` (`f8d96c2`), `DOC-SYNC-8` (`accb26b`), `V2-3-INPUTS` (`2d3f2fd`), `DOC-SYNC-9` (`b08b238`).
  - Test-only: `FLAKY-1` (`b54e1c3`, audit `e496ad7`), `FLAKY-2` (`7b4eaf9`), `FLAKY-3` (`b97c07c`), `C3-PROBE` (`98ad488`).

## 3. Stale items in `docs/release/RELEASE_CHECKLIST.md` (not edited)
1. **Step 1, item 2 (lines 22–30):** lists `scripts/check-go-version.sh`, `gofmt`, `go vet`, `go build`, `make test-docs`, and `env -u MINICLOUD_TEST_DATABASE_URL go test -v -count=1 ./...` manually, omitting `make gate` (`scripts/gate.sh`) and `scripts/check-db-coverage.sh` (`GATE-2`).
   - *Smallest fix:* replace lines 22–28 with `make gate` (which runs `check-go-version.sh`, `gofmt -l .`, `go vet ./...`, `go build ./...`, `make test-docs`, `env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...`, and `scripts/check-db-coverage.sh`).
2. **Step 1, item 2 (line 31):** hardcodes `~/MiniCloud-claude/.env` (`minicloud_claude_test`) in the subshell example.
   - *Smallest fix:* note "an idle agent's `.env` (e.g. `~/MiniCloud-claude/.env` or `~/MiniCloud-gemini/.env`)".
3. **Step 2, item 1 (line 42) and `internal/version/version.go` (line 9):** `RELEASE_CHECKLIST.md` says `(e.g. v1.2.0)` and `internal/version/version.go` currently holds `var Version = "v1.2.0"`.
   - *Smallest fix:* update `internal/version/version.go` to the chosen release tag during the release task, and update the checklist example if desired.
4. **Step 3, item 1 (line 52):** hardcodes `RELEASE_TAG="v1.2.0"`.
   - *Smallest fix:* change to `RELEASE_TAG="<tag>"` (or the chosen next tag during the release task).
5. **Step 4, item 3 (line 85):** says `(for example v1.1.1-0.<date>-<commit>)` for the `go version -m` pseudo-version.
   - *Smallest fix:* update the example prefix to `v1.2.1-0.<date>-<commit>` (or `v<next>-0.<date>-<commit>`), as observed in the dry run (`v1.2.1-0.20261203044513-b08b238144f4`).

## 4. Verify & Checklist Dry-Run (executed; outputs pasted verbatim)

### `git log --merges --oneline v1.2.0..origin/main`
```text
b08b238 Merge branch 'agent/gemini/DOC-SYNC-9'
2d3f2fd Merge branch 'agent/gemini/V2-3-INPUTS'
8b03e51 Merge branch 'agent/claude/GATE-2'
accb26b Merge branch 'agent/gemini/DOC-SYNC-8'
0d78974 Merge branch 'agent/gemini/C3b-audit'
3434d1d Merge branch 'agent/claude/C3b'
c844a4b Merge branch 'agent/gemini/C3-audit'
9d62e3e Merge branch 'agent/claude/C3'
f8d96c2 Merge branch 'agent/gemini/DOC-SYNC-7'
ee69611 Merge branch 'agent/gemini/DOC-AUDIT-2'
98ad488 Merge branch 'agent/claude/C3-PROBE'
fa19988 Merge branch 'agent/gemini/GATE-1-audit'
dcbe292 Merge branch 'agent/claude/GATE-1'
9573195 Merge branch 'agent/gemini/DOC-SYNC-6'
f2a3251 Merge branch 'agent/gemini/C1-audit'
6dd1cc8 Merge branch 'agent/claude/C1'
b97c07c Merge branch 'agent/claude/FLAKY-3'
fc92bdb Merge branch 'agent/gemini/DOC-SYNC-5'
7b4eaf9 Merge branch 'agent/claude/FLAKY-2'
e496ad7 Merge branch 'agent/gemini/FLAKY-1-audit'
b54e1c3 Merge branch 'agent/claude/FLAKY-1'
493d536 Merge branch 'agent/gemini/DOC-HARDEN-1'
a1f7f95 Merge branch 'agent/gemini/REL-4'
```

### `make gate` (on `cb52224`, DB URL unset)
```text
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 265 database skips, each in exactly one target
PASS 601 SKIP 144 FAIL 0
-- tail of .gate.log
    --- SKIP: TestReviewP400_SEC022_DoubleCancelLeaksWorkerSlot/postgres (0.00s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.034s
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 265 database skips, each in exactly one target
GATE PASSED (144 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

### `make test-db` and `make test-security` (subshell on `minicloud_gemini_test`, `b08b238`; no Go/SQL changes in `cb52224`)
```text
=== test-db counts ===
PASS 227 SKIP 0 FAIL 0
```
```text
SEC_EXIT=0
--- PASS: TestAbuse_WorkerVersion_InvalidUTF8_StoredAsReplacement (0.26s)
    --- PASS: TestAbuse_WorkerVersion_InvalidUTF8_StoredAsReplacement/memory (0.00s)
    --- PASS: TestAbuse_WorkerVersion_InvalidUTF8_StoredAsReplacement/postgres (0.26s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/abuse	53.659s
SEC PASS 84 SKIP 0 FAIL 0
```

### Dry-run build (`v0.0.0-dryrun` in `/tmp`)
```text
minicloud-v0.0.0-dryrun-linux-amd64.tar.gz: OK
=== SHA256SUMS.txt ===
964039ebcf0ac770c97526f072c0e4f3119331b18517b45735e0764cc7ffbc1b  minicloud-v0.0.0-dryrun-linux-amd64.tar.gz
=== go version -m (all) ===
/tmp/minicloud-v0.0.0-dryrun-linux-amd64/coordinator: go1.27.4
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/coordinator
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.2.1-0.20261203044513-b08b238144f4	
/tmp/minicloud-v0.0.0-dryrun-linux-amd64/worker: go1.27.4
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/worker
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.2.1-0.20261203044513-b08b238144f4	
/tmp/minicloud-v0.0.0-dryrun-linux-amd64/mc: go1.27.4
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/mc
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.2.1-0.20261203044513-b08b238144f4	
/tmp/minicloud-v0.0.0-dryrun-linux-amd64/migrate: go1.27.4
	path	github.com/BlaZe08-Dev/MiniCloud/cmd/migrate
	mod	github.com/BlaZe08-Dev/MiniCloud	v1.2.1-0.20261203044513-b08b238144f4	
=== strings worker | grep -cx "v0.0.0-dryrun" ===
1
=== tarball contents ===
minicloud-v0.0.0-dryrun-linux-amd64/
minicloud-v0.0.0-dryrun-linux-amd64/worker
minicloud-v0.0.0-dryrun-linux-amd64/README.md
minicloud-v0.0.0-dryrun-linux-amd64/coordinator
minicloud-v0.0.0-dryrun-linux-amd64/migrate
minicloud-v0.0.0-dryrun-linux-amd64/mc
```

### `git diff --stat origin/main` (before this report commit)
```text
 CHANGELOG.md               |  3 ++
 docs/release/NEXT-notes.md | 90 ++++++++++++++++++++++++++++++++++++++++++++++
 2 files changed, 93 insertions(+)
```

## Security review
- **Assumptions challenged:** checked that no secrets or `.env` values were written into `NEXT-notes.md`, `CHANGELOG.md`, or `/tmp/SHA256SUMS.txt`; checked that `make test-db` and `make test-security` ran against `minicloud_gemini_test` only; checked that the read-only legacy UTF-8 SQL query in `NEXT-notes.md` matches `reports/claude/C3b.md` (`SET default_transaction_read_only = on`).
- **Not tested:** `make test-outage CONFIRM=minicloud-postgres` (prohibited by task spec), tag/release publication (Steps 5–6), and live execution of the legacy-data SQL query in this task (previously executed in `reports/claude/C3b.md` and audited in `reports/gemini/C3b-audit.md`).
- **Findings:** None (`executed` / `confirmed by code reading`).
