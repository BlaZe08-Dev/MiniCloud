Task: V3-5e-audit
Branch: agent/claude/V3-5e-audit
Work tip (last commit before this report): see `git log`; review in docs/agents/reviews/V3-5e-audit.md
Date: 2026-12-18

# Handoff V3-5e-audit

Audited `origin/agent/gemini/V3-5e` `aad0ad9` against ADR-0028 Section 7, row V3-5e and AM-6. Full evidence and findings:
`docs/agents/reviews/V3-5e-audit.md`.

## Verdict
CHANGES REQUESTED: 2 major (F1, F2), 3 minor (F3 to F5), 1 nit (F6).

## Executed
- Reproducibility: with tag `v1.9.9`, two `make release` runs and both `verify-release` clones give `7f3bcb57...`.
  Removing `-trimpath` or `--mtime` is caught. Removing `gzip -n` is not, and does not need to be (F6).
- Guards: a missing TAG, a missing tag, an untracked or modified file, and HEAD != tag all refuse with exit 2, and nothing
  is written to `DIST_DIR`. Temp dirs are removed when a run fails, but left behind on SIGINT (F3). `release` writes
  nothing outside `DIST_DIR` apart from the Go build cache.
- `make build -trimpath`: the version is stamped, no home path is in the binaries, `make demo` passes, and
  `make test-mixed-fleet` passes (53 s). `worker-static` still contains the home path (F4).
- README clean checkout in a fresh clone: a literal `./bin/migrate` fails (F2a), and a dry run of `make db-up` plans to
  recreate the owner's container (F2b). Build, migrate (with `.env` exported, against a throwaway container),
  `make demo` and `make gate` (PASS 1058 SKIP 261 FAIL 0) pass.
- `make test-docs` (output below).

## Safety
- No tag pushed. Test tags only in the throwaway clone `~/mc-mut-claude/repo`, which is removed at the end.
- The owner's `minicloud-postgres` and `minicloud` database were not touched (the compose run was `--dry-run` only).
  The throwaway `mc-audit-pg` was removed.
- `MINICLOUD_TEST_DATABASE_URL` was exported from `.env` with `set -a`, never on a command line.

## Open question for the owner (F2c, Hard rule 7)
The escape that ADR-0028 Section 7.3 offers (a different `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT`) cannot work while
`container_name` and the volume name are hard-coded in `deployments/docker-compose.yml`. Should the builder (i) parametrise
both names with the current defaults, or (ii) amend Section 7.3 to accept a run with the owner present, and add a README warning?

## Not done
- No `release` run on a second machine or on another day (planned for the next real tag).

## make test-docs
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.883s
exit=0
```
