# Review V3-4e1

Commit reviewed: `a59adee` (`agent/claude/V3-4e1`, work tip `afe5ced`, merged `origin/main` `4f18290`)
Verdict: **APPROVE**

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `make gate` | `flock ~/.minicloud-heavy.lock make gate` | `PASS 1058 SKIP 261 FAIL 0`, `DB COVERAGE OK: 826 database skips, each in exactly one target`, `GATE PASSED` | yes |
| `make test-security` | `flock ~/.minicloud-heavy.lock bash -c 'set -a; . ./.env; set +a; make test-security'` | `TOP: PASS 91 SKIP 0 FAIL 0`, `ALL: PASS 259 SKIP 0 FAIL 0` | yes |
| `scripts/test-two-machine.sh --self-test` | `scripts/test-two-machine.sh --self-test` | `PASS self-test: 61 checks; each accepts its right value and makes the run FAIL on its wrong value; 10 text checks` | yes |
| `scripts/test-two-machine.sh --dry-run` and `bash -n` | `bash -n scripts/test-two-machine.sh && scripts/test-two-machine.sh --dry-run` | exit 0 | yes |
| `systemd-analyze verify` | `systemd-analyze verify deployments/systemd/minicloud-worker.service` | `minicloud-worker.service: Command /home/blazeee/minicloud/worker is not executable: No such file or directory` (exit 1; only missing machine-2 binary) | yes |
| Run record secret scan | `grep -niE 'mct_\|mce_\|BEGIN [A-Z ]*KEY\|BEGIN CERT\|postgres(ql)?://\|password\|passwd\|secret\|bearer\|authorization\|token' docs/runs/2026-12-18-two-machine.md` | 2 lines only (line 65 prose, line 83 `ok T0.no_token`) | yes |

## Audit checks

1. **F-V3-4a-1 fix (`internal/worker/enroll.go`, `renewPending`)**:
   - **Save failing then succeeding**: `writeNodePair` error stores `a.renewPending = p` and returns `err`; next `renewNodeCert` call reuses `p` without calling `requestRenewal`, then clears `a.renewPending = nil` and stores `a.nodeCert.Store(&p.pair)` on success `[confirmed by code reading; executed: TestWorker_RenewSaveFailureNoNewCredential]`.
   - **Coordinator refusing**: `a.renewPending` is `nil` before `requestRenewal`, and `requestRenewal` returns `(nil, err)` on non-200 HTTP status, so `a.renewPending` remains `nil` and the next retry requests a fresh renewal `[confirmed by code reading]`.
   - **Agent stopping with a pending pair**: `a.renewPending` is in-memory only and is discarded on stop; the old certificate on disk remains intact and valid, so on restart `setupTLS` loads the old certificate and `certRenewLoop` requests a fresh renewal `[confirmed by code reading]`.
   - **Pending pair expiring before save**: if a save fails longer than `p.pair.Leaf.NotAfter`, saving `p` installs an already-expired cert into `a.nodeCert` (note: since `p` was signed later than `old`, `old` would already be expired too); `certRenewLoop` immediately sees `due <= 0` and attempts a new renewal `[confirmed by code reading]`.
   - **Mutants on `internal/worker/enroll.go`**:
     - Mutant 1 (drop `a.renewPending = p`): `go test -v -race -count=1 -run TestWorker_RenewSaveFailureNoNewCredential ./internal/worker` → `FAIL` (`enroll_test.go:655: try 1: 3 credential rows, want 2 (one signed renewal, not one per retry)`), undone `[executed]`.
     - Mutant 2 (clear `a.renewPending = nil` before `if p == nil`): `go test -v -race -count=1 -run TestWorker_RenewSaveFailureNoNewCredential ./internal/worker` → `FAIL` (`enroll_test.go:655: try 1: 3 credential rows, want 2 (one signed renewal, not one per retry)`), undone `[executed]`.

2. **`context.Canceled` logging (`internal/api/handlers.go`)**:
   - **Only client hang-ups**: handler contexts are derived via `context.WithTimeout(r.Context(), d)` (`internal/api/handlers.go:852`, `auth.go:94`, `enroll.go:34`), whose `defer cancel()` runs only after the handler returns and whose timeout produces `context.DeadlineExceeded` (not `context.Canceled`). `http.Server` does not set a cancellable `BaseContext`, and `Shutdown` does not cancel active request contexts. Thus `context.Canceled` in `mapDomainErrorToHTTP` only matches client disconnects `[confirmed by code reading]`.
   - **HTTP answer unchanged**: returns `http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error"` `[confirmed by code reading; executed: TestMapError_ClientCancelIsNotError]`.
   - **New test fails without the change**: removing the `case errors.Is(err, context.Canceled):` branch caused `TestMapError_ClientCancelIsNotError` to `FAIL` (`got "level":"ERROR", want "level":"INFO"`), restored `[executed]`.

3. **systemd unit (`deployments/systemd/minicloud-worker.service`) and runbook Part 6 (`docs/runbooks/remote-worker.md`)**:
   - **Against ADR-0027 (V3-4e row, Section 8.1 item 7) and OD-56 C**: `WantedBy=multi-user.target` + `Wants/After=network-online.target` starts at boot; late network is survived without restarts because `waitApproved` (`internal/worker/enroll.go:165-169`) retries `GET /v1/enroll/status` on transport errors; revoke/registration failure (both exit 1) are bounded by `Restart=on-failure`, `RestartSec=30`, `StartLimitIntervalSec=600`, `StartLimitBurst=5` `[confirmed by code reading]`.
   - **Paths, user, ID**: `User=blazeee`, `MINICLOUD_COORDINATOR_URL=https://mc-coord:8443`, `MINICLOUD_CA_FILE=/home/blazeee/minicloud/ca.crt`, `MINICLOUD_WORKER_ID=mint-1`, `ExecStart=/home/blazeee/minicloud/worker` match runbook Step 12 and Part 6 `[confirmed by code reading]`.
   - **Hardening vs worker state/lock paths**: `NodeCredFiles` (`internal/worker/enroll.go:40-56`) and `AcquireWorkerLock` (`internal/worker/client.go:275-282`) both resolve via `platform.DefaultStateDir()` (`internal/platform/nodeid.go:35-44`) to `~/.minicloud` (`/home/blazeee/.minicloud/`), which remains writable under `ProtectSystem=full` (only `/usr`, `/boot`, `/etc` are read-only); `NoNewPrivileges=yes` and `PrivateTmp=yes` do not block in-process tasks `[confirmed by code reading]`.
   - **3-check manual test**: clear, ordered (boot, late network, revoke), includes Wi-Fi-at-boot check and post-revoke re-enrollment recovery steps `[confirmed by code reading]`.
   - **`systemd-analyze verify`**: only reports missing `/home/blazeee/minicloud/worker` (on machine 2); no syntax or unit errors `[executed]`.

4. **Script (`scripts/test-two-machine.sh`)**:
   - `bash -n`, `--self-test` (61 value checks + 10 text checks), `--dry-run` all pass `[executed]`.
   - T4 `local_cut` reports `"address back: Wi-Fi was on again before the NOW"` when `has_address "$M1_IP"` is true; T7 offers router or `nmcli` and `after_fail T7` prints both Zorin and Mint restore commands; T8 refusal points to `after_fail T8` `worker.prev` restore instructions `[confirmed by code reading]`.

5. **Run record (`docs/runs/2026-12-18-two-machine.md`)**:
   - No secrets found in `docs/runs/2026-12-18-two-machine.md` `[executed]`.
   - Summary table and failed-tries table match the `PASS`/`FAIL`/`RESULT` lines in `run.log` `[confirmed by code reading]`.

## Findings

None (no blocker, major, or minor findings).

## Attacks attempted that did NOT find issues

- Mutant 1 & 2 on `a.renewPending` in `internal/worker/enroll.go` (caught by `TestWorker_RenewSaveFailureNoNewCredential`).
- Removing `case errors.Is(err, context.Canceled)` in `internal/api/handlers.go` (caught by `TestMapError_ClientCancelIsNotError`).
- Secret grep across `docs/runs/2026-12-18-two-machine.md`.
- `ProtectSystem=full` vs `NodeCredFiles` and `AcquireWorkerLock` path resolution.
- `systemd-analyze verify` on `deployments/systemd/minicloud-worker.service`.

## Tests added

None (existing tests and `--self-test` already cover the changes and catch the tested mutants).
