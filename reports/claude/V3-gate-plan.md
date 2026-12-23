Task: V3-GATE-PLAN
Branch: agent/claude/V3-gate-plan
Work tip (last commit before this report): 3cdf49d
Date: 2026-12-23

# Handoff V3-GATE-PLAN

Branch / last commit: `agent/claude/V3-gate-plan`, `3cdf49d`, from `origin/main` `15621e4`.

**Result: the V3 gate cannot pass today.** The plan is in `docs/security/v3-gate.md`. The gate itself was not run.

What changed (by package): docs only. New `docs/security/v3-gate.md`; one row and one entry at the end of the Active part of `docs/agents/TASKS.md`. No product code. `agent/claude/V3-5k` was only read, not changed.

What blocks the gate:

1. V3-5k is not merged; its audit is running.
2. The README setup from a clean checkout was never run in full. Both recorded runs skipped or replaced `make db-up`.
3. There is no recorded run of `make test-compat COMPAT_TAG=v1.4.0`. The schema goes from 11 to 17.
4. The "coordinator compromised" runbook with tested SQL, promised by ADR-0028 Section 20.4 for V3-5d, does not exist. The orchestrator should know that V3-5d merged without it.
5. README, `AGENTS.md`, the threat model and the test plan still describe a MiniCloud without authentication or containers.
6. All suites must run on one release commit. `make test-docker` has no recorded run after V3-3c2.

Design decisions and deviations from the design doc (with reasons):

- Conditions proven by automated tests are marked "run again", not "met", because the release commit does not exist yet.
- B4 and B5 are not in the roadmap's gate row. I list them as blocking because accepted ADRs promise them; the owner can move B4 (question 4).
- ADR-0024 AM-3 says "applied in V3-1e", but it is not in `AGENTS.md`. I compared each target file and did not trust the ADR text.
- I fixed none of the stale documents: the task asks only to list them.

Tests added: none (docs only).

Commands run + real output:

- `flock ~/.minicloud-heavy.lock make gate`: `PASS 1198 SKIP 268 FAIL 0`, `DB COVERAGE OK: 834 database skips, each in exactly one target`, `GATE PASSED`, 53 s. After it, only two duration texts in `docs/security/v3-gate.md` changed, and this report was added.
- `make test-docs`: ok before the commit; run again last, after this report. Its first run failed because I had written the bare prefix of the Docker tests, which is not a test name; reworded.
- `go test -list` for all packages and for the `stress` tag; the Docker test names come from the source, because their binary refuses to start outside `make test-docker`. A script matched every test named in the plan to its target: none is missing.
- Not run, as the task says: `make test-db`, `make test-security`, `make test-docker`, `make test-stress`, `make test-mixed-fleet`, `make test-compat`, `make test-outage`.

Known gaps / TODOs:

- "No recorded run" means that a search of `reports/` and `docs/` found none. A run that nobody wrote down would not show.
- Five steps of the gate run have no recorded duration, so the plan gives no total.
- No test shows that a second attempt cannot see the first attempt's files (G-07); it follows from the design.
- For the next V3-5k fix round, accepted and not pushed: the narrower runbook sentence about `ca init --force`, and the cap for exempt connections as a proposed TASKS item. Both are in the TASKS entry.

Open questions for the orchestrator: the ten owner questions are in `docs/security/v3-gate.md` Section 8, in plain words. The ones that decide the order of work are 2 (second PostgreSQL container for the clean-checkout run), 3 (how much of the two-machine test to repeat) and 4 (the compromise runbook before the release).

Security review:

- Assumptions challenged: that merged means applied (17 amendments are missing in full or in part), that "executed" in a report covers every step (the clean checkout does not), and that a named test runs in some target (checked for each).
- Attacks tried: none; no code changed.
- Not tested: everything listed under "Not run".
- Findings: no new vulnerability. Two documentation risks, both confirmed by reading: `docs/runbooks/backup.md` does not say that a stolen second machine holds readable backups (minor), and there is no complete procedure to follow after a hacked coordinator (major for operations; B4).
