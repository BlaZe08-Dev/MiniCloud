Task: V3-RELEASE-DOCS
Branch: agent/claude/V3-release-docs
Work tip (last commit before this report): ee22c6b
Date: 2026-12-23

# V3-RELEASE-DOCS: prepare v1.5.0

## Branch / last commit

`agent/claude/V3-release-docs` from `agent/claude/V3-gate-g1` (`74e9196`), work tip `ee22c6b`. No tag, no release, no product behaviour change: the only Go change is the version string. The V3 gate (B6) and the laptop upgrade have not been done, and no document says they have.

## What changed

- `docs/release/v1.5.0-notes.md` (new): behaviour changes first, then what is new, upgrade, rollback, known limits. No gate numbers.
- `CHANGELOG.md`: everything `docs/security/v3-gate.md` Section 7 lists as missing, more behaviour changes (below), and `[1.5.0]`. `[Unreleased]` stays as an empty heading.
- `internal/version/version.go` and the `Makefile` fallback: `v1.5.0`. `COMPAT_TAG` stays `v1.4.0`, the latest release.
- `docs/release/RELEASE_CHECKLIST.md`: `make test-mixed-fleet`, `make test-docker`, the restore-drill rule, the two-laptop upgrade with the short check, `v1.5.0` in the tag examples.
- `docs/PROJECT_STATE.md`, `docs/roadmap.md`, `README.md` (Status), `AGENTS.md` (ADR range): "V3 implemented, gate pending". The README badge stays at `v1.4.0`.
- `docs/agents/TASKS.md`: finished V3 tasks moved out of Active. The merge of each one was found with `git merge-base --is-ancestor`, not copied from the status text. A line-by-line comparison showed that only the Active rows and one out-of-date row (next migration number) were replaced.

## Design decisions and deviations

1. **Behaviour changes that Section 7 does not list.** Found by comparing `v1.4.0` with this tree, and added to the notes and the CHANGELOG: the limit of 10,000 unfinished jobs also with `off`; `localhost:<port>` refused; a second process with the same worker ID refused; `mc` stops after 30 s; `/healthz` and `/readyz` close the connection. In the notes only: jobs from before `on` have no owner, so normal clients get 404.
2. **"A full `MINICLOUD_MAX_CONNS` closes instead of waits"** is not a change for a v1.4.0 user: v1.4.0 has no such setting, and the waiting version was never released. The notes and the CHANGELOG say it that way.
3. **How long `migrate` blocks was measured**, because ADR-0025 calls it "inferred, not measured". It blocks reads as well as writes, because `000012` and `000013` take `AccessExclusiveLock`.
4. **Status lines in moved task entries are unchanged.** One sentence above them says so; the Done table has the merges.
5. V3-GATE-G1 stays in Active (its audit is running).

## Claims in the notes and where each was checked

"Live" is a run on 2026-12-23 with binaries built from tag `v1.4.0` and from this tree, on loopback, in a throwaway schema of `minicloud_claude_test`. "Code" is confirmed by code reading.

| Claim | Checked in |
|---|---|
| `off` refuses `0.0.0.0`, a LAN address and `localhost`; v1.4.0 started with `localhost` | Live; `internal/config/config.go` |
| Empty port refused, v1.4.0 accepted it; port `0` alone allowed, in a list refused; a loopback list works | Live |
| `503 QUEUE_FULL`, `Retry-After: 1` with `off`; no limit in v1.4.0 | Live with the limit set to 2; default 10000 and the small overshoot: `internal/storage/repository.go`, `internal/storage/postgres/repository.go` (code) |
| Credential order: 409 `STALE_ATTEMPT_REJECTED`, 403 `WORKER_MISMATCH` after the job finished; v1.4.0 409 `JOB_ALREADY_TERMINAL`; correct requests unchanged | Live for result; renew and decline: PR #153 and its audit |
| Second worker with the same ID stops | Live with `https`; with node reporting: `usesStateDir` in `internal/worker/client.go` (code) |
| `mc` 30 s, v1.4.0 none | Code: `cmd/mc/main.go` in both versions |
| `Connection: close` on health routes | Live for `/healthz`; `/readyz`: `internal/api/handlers.go` (code) |
| `/metrics` open with `off`, 404 in v1.4.0, 401 without a token with `on` | Live |
| Log line changes; stop within 10 s when a listener fails | Code: `cmd/coordinator/main.go`; audit of V3-5h1 |
| Faster hand-out | PR #125, #130 and their audits; no number in the notes |
| 48 MiB, container jobs only | Code: `ContainerOverheadMB` in `internal/executor/container/container.go`; `reports/claude/V3-1f.md` |
| Per-address limits, defaults, loopback and allowlist rules, startup refusals | Code: `internal/config/config.go`, `internal/api/connlimit.go`; audit of V3-5k |
| Login, scopes, own jobs only, token lifetimes, client limits, audit retention | Code: `internal/storage/auth.go`, `internal/storage/enroll.go`, `internal/storage/repository.go`; 404 for another client's job: audit of V3-2b |
| Node certificate 90 days, renewed after two thirds; CA 5 years, server 1 year, 5 min margin | Code: `internal/pki/node.go`, `internal/pki/pki.go`, `internal/worker/enroll.go` |
| Containers: network, read-only, capabilities, user, limits, no download, `memory_mb` at least 32, node reporting | Code: `internal/executor/container/runner.go`, `internal/worker/container.go`; `make test-docker` in the V3-1d and V3-2g reports (not run again here) |
| Container wording | Owner answer 5, `docs/security/v3-gate.md` Section 8 |
| URL list, 3 s, `mcbench` refuses it | Code: `internal/pki/failover.go`, `cmd/mcbench/guard.go` |
| Drain, undrain | Live; `make test-mixed-fleet` below |
| Backup, mover, audit and metrics schedules, retention | Code: `deployments/systemd/`, `scripts/backup-mover.sh`; ADR-0028 |
| `worker distrust`: running worker exits 78 | Live. That systemd does not restart it: read in the unit file (`RestartPreventExitStatus=78`), not tried |
| Schema 11 to 17, `Successfully applied 5 migration(s).`, exit 1 on an old schema | Live |
| About 0.5 s of blocking on 1,000,000 jobs and attempts | Measured, output below |
| `migrate` gives up after 60 s and changes nothing | Code: `cmd/migrate/main.go`, one transaction in `internal/storage/postgres/migrator.go` |
| v1.4.0 worker works with `off`, not with `on` | `make test-mixed-fleet` below; live for `https` |
| "Turn authentication on", steps 1 to 6 | Live, in that order, through a finished job by a normal client |
| Old jobs 404 for a normal client, visible to the admin | Live; `jobs:read_all`: code |
| Rollback | `docs/runs/2026-12-23-v3-gate-g1.md`; not run again here |
| Known limits | `docs/security/v3-gate.md` Sections 2, 4 and 5; run records in `docs/runs/` |
| No load test across two machines | True by the records: `tests/stress` starts all processes on one machine; `docs/runs/2026-12-18-two-machine.md` used a few jobs per step, `docs/runs/2026-12-23-two-places.md` echo jobs |

**Could not be confirmed:** a rollback with container jobs or drained workers left over (the notes say it was not tested); the behaviour of `systemd` after exit 78; anything marked "Not tried on real machines" in the notes. The blocking time is from one laptop with small, almost all finished rows, and other work was running (load 1.98).

## Tests added

None: no logic changed. The comparison and measuring scripts were throwaway and are not in the repository.

## Commands run and real output

| Command | Result |
|---|---|
| `make gate` on `ee22c6b` | `PASS 1232 SKIP 273 FAIL 0`, `DB COVERAGE OK: 839`, `GATE PASSED`, exit 0 |
| `make test-mixed-fleet` on `ee22c6b` (own lock, not in `flock`) | `PASS: test-mixed-fleet (v1.4.0, e881a2b and v1.4.0-676-gee22c6b) in 51 s`, exit 0, no skip |
| `make test-docs` | ok; run again after this report, before the push |

Version comparisons: tests compare with `version.Version`, not with a fixed string; `scripts/test-mixed-fleet.sh` and `scripts/test-compat.sh` use `v1.4.0` as the name of the old release, which stays right. `make build` stamps `git describe`, so binaries built before the tag still report `v1.4.0-<n>-g<commit>`.

Measurement (three timed transactions with the five migration files, rolled back, then the real `migrate`):

```text
rows|1000001|1000001|135 MB|191 MB
lock|attempts|AccessExclusiveLock
lock|jobs|AccessExclusiveLock
Successfully applied 5 migration(s).
migrate: .445132700 s
```

The slowest statements: `000012` 135 to 142 ms and 119 to 125 ms, `000013` index 65 to 71 ms, `000016` index 64 to 66 ms.

Not run: `make test-db`, `make test-security`, `make test-docker`, `make test-compat`, `make test-stress`, `make test-outage`. Only the version string changed in Go code, and the gate run (B6) covers them.

My first comparison run had two script errors (wrong JSON field, `kill` sent to the wrong process). I stopped the four processes it left behind, fixed the script and ran it again; the results above are from the corrected run, except the listen-address part, which was not affected.

## Known gaps

- **Wrong comments in the migrations** `000013`, `000016` and `000017`: they say migrations run when the coordinator starts. It does not migrate; it exits. The files have checksums, so changing a comment would break existing databases. Leave them, or write the correction in `docs/schema.md`.
- **`docs/runbooks/coordinator.md` Section 6** runs `migrate` while the coordinator is still running. It works, but requests wait for the lock. Moving the stop before `migrate` is better. Not my file in this task.
- Gemini's audit branch may also edit `docs/agents/TASKS.md`; keep both sides on a conflict.

## Open questions

None that block the audit.

## Security review

- No code path, permission, query or default changed. The version string reaches the worker registration, node registration and the `/metrics` build label, as before.
- The notes put the loss of login and encryption on a rollback in a warning, with the loopback step first.
- The notes promise no more than the owner approved: containers are "locked-down containers, only from images the owner approved", never "safe for untrusted code". Unencrypted backups, the single coordinator and the limits of per-address protection are stated.
- No secret, token or password is in any file. The database URL was read from `.env` and never put on a command line. The owner's `minicloud` database was not touched. The live runs listened on loopback only; their schemas, worktrees and processes are removed.
