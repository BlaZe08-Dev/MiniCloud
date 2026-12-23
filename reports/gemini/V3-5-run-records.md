Task: V3-5-run-records
Branch: agent/gemini/V3-5-run-records
Work tip (last commit before this report): e6e9251
Date: 2026-12-23

Recorded the owner's 2026-12-23 runs (`V3-5g` Kolkata part and `V3-5f` restore drill) and applied the runbook corrections on `agent/gemini/V3-5-run-records` (from `origin/main` `2b70d66`).

What changed:
- `docs/runs/2026-12-23-two-places.md`: recorded the Kolkata `V3-5g` run from the owner's terminal facts (`242_owner-run-facts.md`); Durgapur checks and a job over the Tailscale route marked not run; unrecorded details marked not recorded.
- `docs/runs/2026-12-23-restore-drill.md`: recorded the `V3-5f` restore drill (`--serve --no-counts` on `minicloud-20261223T130427Z-schema17.dump`, 55338 bytes, total 4.176 s, restored counts); Parts B to D marked not run.
- `docs/runbooks/two-place-network.md`, `docs/runbooks/metrics.md`, `docs/runbooks/coordinator.md`, `docs/runbooks/restore.md`: replaced `[Not run: V3-5g]` / `[Not run: V3-5f]` / `[Not run: needs Mint]` ONLY for steps covered by the facts, keeping `[Not run: ...]` for Durgapur, Tailscale-route job, and restore Parts B–D.
- `docs/runbooks/metrics.md`, `docs/runbooks/audit-pull.md`, `docs/runbooks/backup.md`, `docs/runbooks/coordinator.md`, `docs/runbooks/restore.md`: applied all 7 real-run corrections (`--no-install-recommends`, whole `prometheus.yml`, `tailscaled.service` drop-in + restart settings, `0600` token redirection without printing to screen, `CGO_ENABLED=0` for Mint `mc`, letters/digits share password with `read -rs` and `STATUS_LOGON_FAILURE` in `dmesg`, normal `"no reachable destination"` while machine 2 is off, `sudo -v` before multi-`sudo` blocks, exact `tar | ssh` copy command and fresh terminal without `mc.env` in `restore.md` A1).
- `docs/adr/0028-operations-backup-metrics.md`: added dated build-record lines for V3-5f and V3-5g (Kolkata), and updated Section 14.3's status note.
- `docs/agents/TASKS.md`: added `V3-5-run-records` entry at the end.

Verification:
- `make gate`: `GATE PASSED (266 skipped; a skip is not a pass, AGENTS.md section 5)` (`PASS 1179 SKIP 266 FAIL 0`, `DB COVERAGE OK: 832 database skips`).
- `make test-docs`: passed.
