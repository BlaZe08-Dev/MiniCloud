Task: REL-5-AUDIT (independent audit of the v1.3.0 release preparation)
Branch: agent/gemini/REL-5-audit
Work tip (last commit before this report): 82a1a89
Date: 2026-12-03

# Review REL-5: Independent Audit of v1.3.0 Release Preparation

- **Commit reviewed:** `82a1a89` (`origin/agent/claude/REL-5`, `0a050f8..82a1a89`, including `origin/main` at `1327190` via merge `45c7c53`)
- **Verdict:** **APPROVE — ready for the owner to merge and run the release checklist.**
- **Go version:** `go1.27.4` (**executed**)
- **Database preflight:** `minicloud_gemini_test`, `preflight OK` (**executed**)
- **Scope (`git diff --stat origin/main...HEAD`):** 11 files (`CHANGELOG.md`, `README.md`, `docs/PROJECT_STATE.md`, `docs/adr/0023-resource-aware-placement.md`, `docs/agents/TASKS.md`, `docs/release/NEXT-notes.md` deleted, `docs/release/RELEASE_CHECKLIST.md`, `docs/release/v1.3.0-notes.md`, `docs/roadmap.md`, `internal/version/version.go`, `reports/claude/REL-5.md`). (**executed**)
- **Private data check (`git grep -n -i -E 'MiniCloud-private|Downloads/' -- ':!reports/'`):** no output (**executed**).

## Findings

| ID | Severity | File:Line | What is wrong | Impact | Evidence | Smallest fix |
|---|---|---|---|---|---|---|
| — | — | — | No blocker, major, or minor findings in REL-5's owned files. | — | (**executed** / **read only**) | — |

## 1. Release Notes Accuracy (`docs/release/v1.3.0-notes.md`) (**executed**)

Published `v1.2.0` tarball downloaded via `gh release download v1.2.0` and verified (`minicloud-v1.2.0-linux-amd64.tar.gz: OK` against `SHA256SUMS.txt`). Compared against `v1.3.0` binaries built from `82a1a89` (`MINICLOUD_STORAGE_DRIVER=memory`):

| Case | v1.3.0 | v1.2.0 |
|---|---|---|
| 1 trailing value (submit) | `400 MALFORMED_JSON` | `201` |
| 1 trailing value (register) | `400 MALFORMED_JSON` | `200` |
| 1 trailing whitespace <= 1 MiB | `201` | `201` |
| 2 duplicate in payload | `400 MALFORMED_JSON` | `201` |
| 2 case-dup documented field | `400 MALFORMED_JSON` | `200` |
| 2 a and A inside payload | `201` | `201` |
| 2 unknown field still ignored | `201` | `201` |
| 3 padded to 1048577 bytes | `400 MALFORMED_JSON` | `201` |
| 3 padded to 1048576 bytes | `201` | `201` |
| 4 raw 0xff in payload (submit) | `400 MALFORMED_JSON` | `201` |
| 4 raw 0xff in ignored key (submit) | `400 MALFORMED_JSON` | `201` |
| 4 valid non-ASCII (submit) | `201` | `201` |
| 4 raw 0xff on register | `200` | `200` |
| 4 register stored U+FFFD | `200 has_fffd=True` | `200 has_fffd=True` |
| 5 attempts listing | `200 lease_token_hash=False,lease_token=False` | `200 lease_token_hash=True,lease_token=False` |
| `mc` dup payload (`{"a":1,"a":2}`) | exit `1` (`HTTP 400 MALFORMED_JSON`) | exit `0` (`Job Submitted Successfully!`) |

- `v1.3.0` attempt keys: `attempt_no,exit_code,id,job_id,lease_expires_at,output,started_at,state,worker_id`.
- `v1.2.0` attempt keys: `attempt_no,exit_code,id,job_id,lease_expires_at,lease_token_hash,output,started_at,state,worker_id`.
- Confirmed `cmd/mc/main.go:97-103` marshals `--payload` as `json.RawMessage`, forwarding it as given (**read only**), matching the live `mc` test above (**executed**).

## 2. Rollback and Upgrade (`minicloud_rel5audit_scratch`, created and dropped) (**executed**)

```
== Created minicloud_rel5audit_scratch ==
v1.3.0 migrate: Successfully applied 8 migration(s).
v1.3.0 echo job_1_17fdbcb235c9: SUCCEEDED
v1.3.0 mid-job sleep job_2_3d7ade43acfe reached RUNNING; stopping v1.3.0 coordinator...
v1.2.0 migrate: Database is already up to date. 0 migrations applied.
mid-job sleep job_2_3d7ade43acfe after switching to v1.2.0 coordinator: SUCCEEDED
v1.2.0 GET old v1.3.0 job job_1_17fdbcb235c9: HTTP 200
v1.2.0 echo job_1_d9ad05459166: SUCCEEDED
v1.3.0 (fifo_pull) + v1.2.0 worker job job_1_259e880169d8: SUCCEEDED; old v1.2.0 attempt lease_token_hash=False
ERROR log counts: c130=0 w130=0 c120=0 w120=0 c130b=0
== Dropped minicloud_rel5audit_scratch ==
```

- Published `v1.2.0` started on the schema-8 DB written by `v1.3.0`, completed the in-flight `sleep` job across the coordinator switch, read the `v1.3.0` job, and ran new jobs.
- Rolling forward to `v1.3.0` with `MINICLOUD_DISPATCH_POLICY=fifo_pull` and a `v1.2.0` worker succeeded, and `v1.3.0` hid `lease_token_hash` on attempts written by `v1.2.0`.

## 3. Reproducible Tarball (**executed**)

- Tools: `tar (GNU tar) 1.35`, `gzip 1.12`, `go1.27.4`.
- **At `fbab87f` (`SOURCE_DATE_EPOCH=1796288657`):**
  - Clean tree build SHA-256: `dce795f3e66a0e8ae1b8e7f4d918c37d539293da40464dc180f6aa009b4386c3` (`mod github.com/BlaZe08-Dev/MiniCloud v1.2.1-0.20261203090417-fbab87ffb604`, no `+dirty`).
  - Why it differs from Claude's `45251f531c495270da0fa40e6a515efb485ed6a1783f1cffec38a23d817e507c`: Claude's working tree contained the untracked `Claude outputs/` directory, which stamped `+dirty` into Go's buildinfo in all four binaries. No extra `tar` or `gzip` flag is needed; Step 1 of `docs/release/RELEASE_CHECKLIST.md` already requires a clean working tree (`test -z "$(git status -s)"`).
- **At branch tip `82a1a89` (two clean builds with separate `GOCACHE`, 2 s apart):**
  - Build 1: `a4cd80b6dbd573e2bbb868cc300a5961d8ab7b7f4f9df03db9c53cd222c74d7d`
  - Build 2: `a4cd80b6dbd573e2bbb868cc300a5961d8ab7b7f4f9df03db9c53cd222c74d7d`
  - `TARBALLS BYTE-IDENTICAL` (`cmp -s`).

## 4. Binaries (**executed**)

Across the two builds at `82a1a89`:
- All four binaries are **byte-identical** (`cmp -s` and `sha256sum`):
  - `coordinator`: `36da1f50d2518b8be350ff336e4dfd93e8fb2c85eaecd2dd8faa85d120408f5b`
  - `worker`: `986af3ecad22d6e814226e04824a7ce7ecc2a89e26a7469f211ae021469d45cb`
  - `mc`: `77ee0397c25b2708df7f2e40b8852f1bb87f70e796dcfcfc77c523b56d1cb4c4`
  - `migrate`: `a94a7d3e16ad8b61c843a07cbaf24f138f4e03d0abdb5da901a8194de434d157`
- `go version -m` reports `go1.27.4` for all four, with `mod github.com/BlaZe08-Dev/MiniCloud v1.2.1-0.20261203091131-82a1a894b816` (clean, no `+dirty`).
- `strings <bin> | grep -cx v1.3.0`: `coordinator` 0, `worker` 1, `mc` 0, `migrate` 0.

## 5. `CHANGELOG.md` and `internal/version/version.go` (**read only**)

- `internal/version/version.go:9` sets `var Version = "v1.3.0"`.
- `CHANGELOG.md` has an empty `## [Unreleased]` (line 8) above `## [1.3.0] - 2026-12-03` (line 10).
- `git log --merges --oneline v1.2.0..origin/agent/claude/REL-5` (27 merges) is consistent with `[1.3.0]`: all user-visible/gate/harness/ADR changes since `v1.2.0` (`C1`, `C3`, `C3b`, `GATE-1`, `GATE-2`, `C4` part 1, `V2-3-ADR`) are recorded; docs-only and test-only merges are omitted as expected.

## 6. ADR-0023 (`docs/adr/0023-resource-aware-placement.md`) (**read only**)

- `git diff d6e7b7d origin/agent/claude/REL-5 -- docs/adr/0023-resource-aware-placement.md` touches only status, label history, Section 15, and Section 16 OV/acceptance-history lines; no design text changed.
- Two design-section lines still say `Proposed` (left for a later ADR-owning task):
  - Line 445 (Section 7.2): `ranges Proposed`
  - Line 540 (Section 10): `[Proposed: a value below a minute would fail jobs during an ordinary worker restart]`

## 7. README Merge (**read only**)

- `git diff 1327190..origin/agent/claude/REL-5 -- README.md` preserves the `1802926`, `19fc9a1`, and `406a2a9` text; only the three owner-approved V2-3/OV-6 facts, the `v1.3.0 prepared` clauses, and the `make bench-db` line changed.
- `git diff --stat 1327190..origin/agent/claude/REL-5 -- .github/workflows/cli-walkthrough.yml assets/readme/minicloud-cli.gif scripts/render_cli_walkthrough.py` is empty (walkthrough files untouched).

## 8. Gates on This Branch (**executed**)

| Command | Exit | Top-level PASS / SKIP / FAIL | Notes |
|---|---|---|---|
| `make gate` | 0 | `601 / 144 / 0` | `DB COVERAGE OK: 265 database skips, each in exactly one target` |
| `make test-db` | 0 | `227 / 0 / 0` | `DATA RACE` count: 0; subshell with `~/MiniCloud-gemini/.env` |
| `make test-security` | 0 | `84 / 0 / 0` | `DATA RACE` count: 0; subshell with `~/MiniCloud-gemini/.env` |

`make test-outage` was not run (deferred to owner at release time).

## Attacks Attempted That Did Not Find Issues
- Sent all malformed JSON, duplicate key, case-duplicate documented key, 1 MiB boundary, and invalid UTF-8 payloads against both `v1.3.0` and `v1.2.0`, plus `mc` duplicate payload forwarding.
- Tested mid-job coordinator switch (`v1.3.0` -> `v1.2.0`), `fifo_pull`, and `v1.2.0` worker against `v1.3.0` coordinator on PostgreSQL.
- Built `82a1a89` twice with separate `GOCACHE` directories and verified byte-identical binaries and tarballs.

## Tests Added
None (audit only; no production or test files modified).
