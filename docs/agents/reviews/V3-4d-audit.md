# Review V3-4d

Commit reviewed: `d79787e` (`origin/agent/claude/V3-4d`, merged `origin/main` `ca494c6`, already ancestor).
Verdict: **APPROVE**

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `bash -n scripts/test-two-machine.sh` | `bash -n scripts/test-two-machine.sh` | `bash -n OK` (exit 0) | yes |
| `shellcheck` | `which shellcheck` | `shellcheck not installed` | yes (not run, not installed) |
| `--dry-run` | `./scripts/test-two-machine.sh --dry-run` | Exit 0; ends with `RESULT: DRY RUN ONLY, nothing was tested` | yes |
| `--self-test` | `./scripts/test-two-machine.sh --self-test` | `PASS self-test: 61 checks; each accepts its right value and makes the run FAIL on its wrong value` | yes |
| `make gate` | `flock ~/.minicloud-heavy.lock make gate` | `GATE PASSED` (`PASS 1051 SKIP 259 FAIL 0`, `DB COVERAGE OK: 812 database skips, each in exactly one target`) | yes |

## Audit checks

### 1. Safety (confirmed by code reading)

- **Network, firewall, `/etc/hosts` on machine 1:** Never modified. `ufw` does not appear in `scripts/test-two-machine.sh`. `ip` appears only as `command -v ip` (`scripts/test-two-machine.sh:643`) and read-only `ip -4 -o addr show dev "$M1_IF"` (`scripts/test-two-machine.sh:218`). `/etc/hosts` appears only in `tell` instructions for machine 2 (`scripts/test-two-machine.sh:509,519`) and read-only `getent hosts` in `m2.sh` (`scripts/test-two-machine.sh:767`).
- **Machine 2 execution:** Never logs in to machine 2 (`ssh` does not appear; `scp` appears only in a `tell` instruction at `scripts/test-two-machine.sh:295`).
- **Database isolation:** `unset ALLOW_SHARED_DB` and `URL=$(tests/require-own-db.sh test-two-machine)` (`scripts/test-two-machine.sh:645-646`) refuse an unset URL, any DB not ending in `_test` (including the owner's `minicloud`), and `minicloud_test`. Uses a per-run schema `two_machine_<ts>_<pid>` dropped on exit (`scripts/test-two-machine.sh:667,675`).
- **State and secrets:** `umask 077` is set before creating `$RUN` and `$STATE` (`$HOME/minicloud-runs/state`, `scripts/test-two-machine.sh:650,684`), and `$STATE` is removed on exit (`scripts/test-two-machine.sh:676`). Tokens and DB URLs are passed via `0600` files or environment variables (`MINICLOUD_DATABASE_URL`, `MINICLOUD_TOKEN_FILE`, `curl -H "@$STATE/pki/admin.header"`, `--token-file`), never as CLI arguments. Machine 2 receives only `worker`, `worker.next`, `ca.crt`, a single-use 1h `enroll.tok`, and `m2.sh` (`scripts/test-two-machine.sh:750-754`) — no `ca.key`, `server.key`, API token, or DB URL.
- **Every `sudo`, `rm`, `kill`, `ip`, `ufw`:**
  - `sudo`: only in `tell` instructions for machine 2 (`scripts/test-two-machine.sh:509,519`).
  - `ufw`: absent.
  - `ip`: read-only `ip -4 -o addr show` (`scripts/test-two-machine.sh:218`) and `command -v ip` (`scripts/test-two-machine.sh:643`).
  - `rm`: `rm -rf "${STATE:?}"` (`scripts/test-two-machine.sh:676,683`), `rm -f enroll.tok` inside `m2.sh enroll` (`scripts/test-two-machine.sh:773`), and `tell` instructions for `~/minicloud-test` on machine 2 (`scripts/test-two-machine.sh:295,677`).
  - `kill`: `stop()` on PIDs in `$STATE/$1.pid` (`scripts/test-two-machine.sh:183,185`), `kill "$LOCK_PID"` (`scripts/test-two-machine.sh:659`), and `kill "$STEP_PID"` in `cleanup` (`scripts/test-two-machine.sh:672`).

### 2. Instructions (confirmed by code reading of `--dry-run` output)

Every `tell` and `answer`/`ask` prompt clearly states which laptop to act on ("On the Mint laptop", "THIS laptop (Zorin, machine 1)"), gives copy-pasteable commands, and explains `skip` (`scripts/test-two-machine.sh:580`) and `again`/`next`/`stop` (`scripts/test-two-machine.sh:599`). Turning Wi-Fi off on the wrong laptop in T2/T3 times out `wait_healed` cleanly and offers `again`.

### 3. Checks are meaningful (5 spot-checks, confirmed by code reading)

1. **`T2.final`** (`scripts/test-two-machine.sh:354`): calls `facts "$JOB"` (`scripts/test-two-machine.sh:202-206`), which queries `jobs.state`, `(SELECT count(*) FROM results WHERE job_id = j.id)`, and `string_agg(' ' || attempt_no || ':' || worker_id || ':' || state, '' ORDER BY attempt_no) FROM attempts WHERE job_id = j.id`. Expecting `SUCCEEDED results=1 1:mint-test:COMPLETED` proves attempt 1 on `mint-test` committed with 1 result and no retry.
2. **`T3.lost`** (`scripts/test-two-machine.sh:364`): uses `facts "$JOB"` expecting `(RETRYING|RUNNING|SUCCEEDED) results=[01] 1:mint-test:LOST.*`, proving attempt 1 on `mint-test` transitioned to `LOST`.
3. **`T4.aborted`** (`scripts/test-two-machine.sh:397`, `check_aborted` `scripts/test-two-machine.sh:268-273`, `m2.sh aborted` `scripts/test-two-machine.sh:778-779`): greps `worker.log` on machine 2 for `"(coordinator declared the attempt lost|coordinator permanently rejected result).*\"job_id\":\"[^\"]*$2\""` (matching `internal/worker/client.go:928` and `internal/worker/client.go:1155`).
4. **`T6b.grace`** (`scripts/test-two-machine.sh:483`, `grace_opened` `scripts/test-two-machine.sh:455`): searches `$RUN/coordinator.log` from line `$1` (captured right before suspend) for `'lease sweeper opened an outage grace window'` (matching `internal/coordinator/sweeper.go:171`).
5. **`T9.rejected`** (`scripts/test-two-machine.sh:564`, `m2.sh rejected` `scripts/test-two-machine.sh:780`): greps `worker.log` on machine 2 for `"worker stopping: the coordinator refused this node's certificate"` (matching `internal/worker/client.go:258` + `internal/worker/enroll.go:35`).

### 4. Timings (confirmed by code reading)

- **"Wi-Fi back within about 50 s"**: `internal/executor/sleep.go:12` caps sleep jobs at `MaxSleepDurationMs = 10000` (10 s); `internal/worker/client.go:38` sets `ResultDeliveryBudget = 60 * time.Second` (60 s). A 10 s job already running at the cut finishes during the cut and retries delivery for 60 s, so returning within ~50 s stays inside both the 60 s delivery budget and T2's 60 s lease.
- **Leases per step**: `T0`/`T1` use `60 60 60` (`scripts/test-two-machine.sh:747`), `T2` uses `60 60 60` (`scripts/test-two-machine.sh:348`), `T5a` uses lease `15` + startup grace `60` (`scripts/test-two-machine.sh:409,411`), `T6b` uses lease `15` + outage grace `60` (`scripts/test-two-machine.sh:460`), and `T3`/`T4`/`T5b`/`T6a`/`T7`/`T8`/`T9` use `15 15 60`. All match the intended fault windows.

### 5. Signals (confirmed by code reading)

`run_step` runs `"step_$id"` in the background (`<&3 3<&- &`) and calls `wait "$STEP_PID"` (`scripts/test-two-machine.sh:587-589`). `trap 'exit 130' INT TERM HUP` (`scripts/test-two-machine.sh:682`) fires during `wait`, triggering `cleanup` via `trap cleanup EXIT` (`scripts/test-two-machine.sh:681`), which masks further signals, kills `$STEP_PID`, stops `$W1` and `coordinator`, drops `$SCHEMA`, and removes `$STATE` (`scripts/test-two-machine.sh:669-680`).

## Findings

- **F-V3-4d-audit-1 (minor, confirmed by code reading):** `scripts/test-two-machine.sh:505-525` (`step_T7`) — if `T7` fails after the router reservation and machine 2's `/etc/hosts` have been changed to `<new address>` and the owner types `next` or `stop` (instead of `again`), `T8` will fail trying to bind the coordinator to `$M1_IP` (`192.168.1.25`), and the script does not remind the owner to restore the router reservation and `/etc/hosts` to `$M1_IP`.
- **F-V3-4d-audit-2 (minor, confirmed by code reading):** `scripts/test-two-machine.sh:538,541-544,776` (`step_T8`) — if `T8` fails after `m2.sh upgrade` + `m2.sh start`, typing `again` hits `version_2 = "HEALTHY, old version"` and fails immediately (`T8: mint-test already runs the upgraded binary; this step cannot be repeated`), without mentioning that `~/minicloud-test/worker.prev` can be moved back to `~/minicloud-test/worker` if repeating `T8`.
