Task: V3-4d-audit
Branch: agent/gemini/V3-4d-audit
Work tip (last commit before this report): 007f06a
Date: 2026-12-18

# Review V3-4d

Commit reviewed: `d79787e` (`origin/agent/claude/V3-4d`, merged `origin/main` `ca494c6`, already ancestor).
Verdict: **APPROVE**

## Summary of checks

1. **Safety (confirmed by code reading):** `scripts/test-two-machine.sh` never changes machine 1's network, firewall (`ufw` is absent; `ip` is used read-only at `scripts/test-two-machine.sh:218`), or `/etc/hosts`, never logs in to machine 2 (`ssh` is absent; `scp` is only in a `tell` instruction at `scripts/test-two-machine.sh:295`), and never reads the owner's `minicloud` database (`unset ALLOW_SHARED_DB` + `tests/require-own-db.sh test-two-machine` at `scripts/test-two-machine.sh:645-646`). State under `~/minicloud-runs/state` is created under `umask 077` (`scripts/test-two-machine.sh:650,684`) and removed on exit (`scripts/test-two-machine.sh:676`); tokens and DB URLs stay in `0600` files or environment variables. Machine 2 receives only `worker`, `worker.next`, `ca.crt`, a single-use 1h `enroll.tok`, and `m2.sh`.
2. **Instructions (confirmed by code reading of `--dry-run`):** Every prompt names the target laptop ("On the Mint laptop" / "THIS laptop (Zorin, machine 1)") and explains `skip` and `again`/`next`/`stop`.
3. **Dry run, self-test, syntax, gate (executed):**
   - `bash -n scripts/test-two-machine.sh`: `bash -n OK` (exit 0)
   - `./scripts/test-two-machine.sh --self-test`: `PASS self-test: 61 checks; each accepts its right value and makes the run FAIL on its wrong value`
   - `./scripts/test-two-machine.sh --dry-run`: exit 0, ends with `RESULT: DRY RUN ONLY, nothing was tested`
   - `shellcheck`: not run (`shellcheck not installed`)
   - `flock ~/.minicloud-heavy.lock make gate`: `GATE PASSED` (`PASS 1051 SKIP 259 FAIL 0`, `DB COVERAGE OK: 812 database skips, each in exactly one target`)
4. **Meaningfulness of 5 checks (confirmed by code reading):** `T2.final` (`scripts/test-two-machine.sh:354`) and `T3.lost` (`scripts/test-two-machine.sh:364`) query `jobs.state`, `results` count, and `attempts` via `facts()` (`scripts/test-two-machine.sh:202-206`). `T4.aborted` (`scripts/test-two-machine.sh:397,779`), `T6b.grace` (`scripts/test-two-machine.sh:455,483`), and `T9.rejected` (`scripts/test-two-machine.sh:564,780`) match the exact log strings in `internal/worker/client.go:928,1155`, `internal/coordinator/sweeper.go:171`, and `internal/worker/client.go:258` + `internal/worker/enroll.go:35`.
5. **Timings (confirmed by code reading):** Consistent with `MaxSleepDurationMs = 10000` (`internal/executor/sleep.go:12`) and `ResultDeliveryBudget = 60 * time.Second` (`internal/worker/client.go:38`).
6. **Signals (confirmed by code reading):** `run_step` runs `"step_$id"` in the background and calls `wait "$STEP_PID"` (`scripts/test-two-machine.sh:587-589`), so `SIGINT`/`SIGTERM`/`SIGHUP` triggers `cleanup` (`scripts/test-two-machine.sh:669-682`).

## Findings (minor, non-blocking)

- **F-V3-4d-audit-1 (minor, confirmed by code reading):** `scripts/test-two-machine.sh:505-525` (`step_T7`) — if `T7` fails after the router reservation and machine 2's `/etc/hosts` have changed to `<new address>` and the owner chooses `next` or `stop`, `T8` will fail trying to bind `$M1_IP`, and no reminder is printed to restore the router reservation and `/etc/hosts`.
- **F-V3-4d-audit-2 (minor, confirmed by code reading):** `scripts/test-two-machine.sh:538,541-544,776` (`step_T8`) — if `T8` fails after `m2.sh upgrade` + `m2.sh start`, typing `again` fails immediately at line 538 (`already runs the upgraded binary`) without mentioning `~/minicloud-test/worker.prev` for manual rollback.

## Files committed

- `docs/agents/reviews/V3-4d-audit.md`
- `docs/agents/TASKS.md`
- `reports/gemini/V3-4d-audit.md`
