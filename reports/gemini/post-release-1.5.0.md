Task: POST-RELEASE-1.5.0
Branch: agent/gemini/post-release-1.5.0
Work tip (last commit before this report): 33e336f
Date: 2026-12-24

# Handoff POST-RELEASE-1.5.0

Branch / last commit: `agent/gemini/post-release-1.5.0` (branched from `origin/agent/claude/V3-gate-run` at `e4a89f9`); work tip `33e336f`.

## Published release verification (`v1.5.0`) [executed]

- `git ls-remote --tags origin refs/tags/v1.5.0 'refs/tags/v1.5.0^{}'`:
  - Annotated tag object: `cac2dd512c7147776c40300c12927fb8543421c9` (`refs/tags/v1.5.0`)
  - Dereferenced commit: `0165f8a3fc6385325f6fd8d012b97b764326e6b0` (`refs/tags/v1.5.0^{}`, matches `0165f8a`)
- `git cat-file -p v1.5.0`: `object 0165f8a3fc6385325f6fd8d012b97b764326e6b0`, `type commit`, `tag v1.5.0`, message `MiniCloud v1.5.0: minor release`.
- `gh release view v1.5.0 --json publishedAt,tagName,targetCommitish,url,assets`:
  - URL: `https://github.com/BlaZe08-Dev/MiniCloud/releases/tag/v1.5.0`
  - Published: `2026-12-24T05:23:32Z`
  - Assets: `minicloud-v1.5.0-linux-amd64.tar.gz` (`14543440` bytes), `SHA256SUMS.txt` (`102` bytes)
- Downloaded copy verified (`gh release download v1.5.0` into a temp directory, deleted after check):
  - `82ceaec515470f38ef3b3e3d5dc90a773a44cd0b20941ccf499a01a71fcdbdcb  minicloud-v1.5.0-linux-amd64.tar.gz`
  - `minicloud-v1.5.0-linux-amd64.tar.gz: OK`
- No tag was pushed, moved, or deleted.

## What changed (by file)

- `docs/runs/2026-12-24-v3-gate-run.md`: marked all 12 steps passed on `0165f8a`; filled rows 10 to 12 in Section 1; updated Section 2 note about the three outage tests; added Section 6 recording the owner's runs on 2026-12-24 (IST) for steps 10, 11, and 12 (with `zorin-1` running jobs 1 and 3 marked `[inferred: it was the only other worker]`, `UNHEALTHY` during Wi-Fi cut not seen, and `worker distrust` tried on a copy with full re-enrollment not tried).
- `docs/security/v3-gate.md`: marked V3 gate passed on `0165f8a` (2026-12-24); closed B6; updated all `run again` rows and owner rows only as far as the recorded facts prove (keeping disclosures on G-07, G-24 short check, G-31, G-32 `worker distrust` copy-only, G-34, G-37); updated Section 3 (ADR-0028 AM-8 part), Section 4 (`worker-distrust.md`), Section 6, and Section 7.
- `docs/PROJECT_STATE.md`: updated heading to 2026-12-24; recorded released `v1.5.0` (tag, commit, timestamp, assets, checksum, build, gate counts, step 11 summary); moved `v1.4.0` to historical release; updated current milestone, task (next: V4-0), baseline, and Section 1.
- `README.md`: updated release badge, download link, release status line, and roadmap status line to `v1.5.0` (next: V4-0).
- `docs/roadmap.md`: updated overview, Section 2a heading, V3-5 row (complete, Durgapur still not run), and V3 gate row (passed and released as `v1.5.0` on `0165f8a`).
- `CHANGELOG.md`: updated `## [1.5.0] - 2026-12-24` and removed `(The owner changes the date at the tag.)`.
- `docs/release/v1.5.0-notes.md`: updated `Release date: 2026-12-24.` and removed `(the owner changes it at the tag)`.
- `docs/runbooks/worker-distrust.md`: noted owner step was tried on a copy of Mint's state directory on 2026-12-24 (live service, SSH over Tailscale, and full re-enrollment remain not run).
- `docs/runbooks/remote-worker.md`: added `2026-12-24` to Part 3 upgrade notes.
- `docs/runbooks/coordinator.md`: added `2026-12-24` upgrade note to Section 6 (`minicloud-20261224T051045Z-schema17.dump`, stop, migrate 0 applied, install, start, `/readyz` ready).
- `docs/agents/TASKS.md`: moved `V3-RELEASE-DOCS` and `V3-RELEASE-DOCS-audit` out of `Active` into the end of `Done` and `Done task details` (status updated to `done: PR #193, merge commit 0165f8a; released as v1.5.0`), and appended `V3-GATE-RUN` and `POST-RELEASE-1.5.0` at the end of `Done` and `Done task details`.
- Did not touch `docs/post-v1/` or new V4 ADR files (Claude edits those in parallel).

## Note on `docs/post-v1/README.md`

- `docs/post-v1/README.md` line 5 does **not** say that V3 is open; it says `V2-0, V2-0b, V2-2, and V2-1 are merged on main; the rest is planned and not implemented.` Because it does not say V3 is open and Claude is editing `docs/post-v1/`, it was left untouched. Flagging for the owner/Claude to refresh when updating `docs/post-v1/`.

## Design decisions and deviations

- None. Docs-only task matching the task brief and `AGENTS.md` parallel `TASKS.md` rule.
- First `make gate` run failed `TestCitations/RuleE_ADRCitations` because the new `POST-RELEASE-1.5.0` entry in `docs/agents/TASKS.md` named a not-yet-created ADR number. Reworded to `new V4 ADR files` and re-ran `make gate`.

## Tests added

- None (docs-only task).

## Commands run + real output

Preflight (`AGENTS.md` section 9) [executed]:
```text
worktree: /home/neelesh/MiniCloud-gemini
test URL: postgres://***@127.0.0.1:5433/minicloud_gemini_test?sslmode=disable
test DB:  minicloud_gemini_test
preflight OK
```

`go version` [executed]:
```text
go version go1.27.4 linux/amd64
```

`make gate` (after fixing the ADR citation in `docs/agents/TASKS.md`) [executed]:
```text
ok:     go version go1.27.4
./scripts/gate.sh
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 847 database skips, each in exactly one target
PASS 1233 SKIP 277 FAIL 0
-- tail of .gate.log
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/review	1.930s
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 847 database skips, each in exactly one target
GATE PASSED (277 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```

`make test-db` was not run because this task is docs-only and touches no persistence code.

## Known gaps / TODOs

- `docs/post-v1/README.md` line 5 still reflects the older post-V1 baseline note (not edited here per parallel ownership).
- Owner runs `Durgapur` (ADR-0028 non-blocking), live-service `worker distrust` + full re-enrollment, and `UNHEALTHY` observation during a Wi-Fi cut remain disclosed as not executed/not seen.

## Open questions for the orchestrator

- None.

## Security review

- **Assumptions challenged:** checked that the published GitHub release `v1.5.0` matches the annotated tag commit `0165f8a` and that the downloaded release tarball matches the stated SHA-256 `82ceaec515470f38ef3b3e3d5dc90a773a44cd0b20941ccf499a01a71fcdbdcb` (`executed`). Checked that `docs/security/v3-gate.md` only flips rows backed by real executed evidence and keeps all disclosures intact (G-07, G-24 `UNHEALTHY` not seen, G-31 owner steps `[Not run]`, G-32 `worker distrust` copy-only, G-34 rollback loses auth/TLS, G-37 V3-1d2 test-only audit).
- **Attacks tried:** none (docs-only task; no code or runtime behaviour changed).
- **Not tested:** `make test-db`, `make test-security`, `make test-docker`, `make test-outage`, and `make test-stress` were not re-run by Gemini (this task is docs-only; results recorded are from `V3-GATE-RUN` and the owner's runs on `0165f8a`).
- **Findings:** none. No secret, token, or database URL was added in any modified file (`confirmed by code reading`).

post-release is ready to merge
