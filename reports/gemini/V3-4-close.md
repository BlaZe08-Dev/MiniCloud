Task: V3-4-close
Branch: agent/gemini/V3-4-close
Work tip (last commit before this report): e3afa1f
Date: 2026-12-18

# Handoff V3-4-close
Branch / last commit: agent/gemini/V3-4-close / e3afa1f
What changed (by package):
- `docs/runs/2026-12-18-two-machine.md`: added section "systemd service checks (V3-4e, runbook Part 6)" recording the 2026-12-18 owner-run, orchestrator-recorded setup (Steps 2-16 on `main` `eb0d064`) and Part 6 results (boot PASS, late network PASS, revoke PASS with `StartLimitBurst=5` in 600 s explanation and re-enrollment).
- `docs/runbooks/remote-worker.md`: marked Steps 10-16 as run on 2026-12-18 (passed), removed `[Not run: needs machine 2]` from Part 6 intro, Install, and Test by hand (kept on Uninstall, which was not run), and updated check 3's expected values to explain that `StartLimitBurst=5` in 600 s counts every start in the window (including boot and any manual restart), so `Start request repeated too quickly` is the pass condition.
- `docs/adr/0027-multi-machine.md`: updated Section 16 build record with V3-4e (PR #175 `eb0d064`, Decided by the orchestrator), `deployments/systemd/minicloud-worker.service` restart policy (`Restart=on-failure`, `RestartSec=30`, `StartLimitBurst=5`, `StartLimitIntervalSec=600`), Part 6 results, and closed V3-4 (removed the "V3-4e is in progress" sentence).
- `docs/roadmap.md` and `docs/PROJECT_STATE.md`: marked V3-4 complete (exact claim of ADR-0027 Section 9.2 met, with T6a hardware limit note and Part 6 systemd checks passed) and listed V3-5 as next.
- `docs/agents/TASKS.md`: added V3-4-close row and detail entry at the end of their sections.

Design decisions and deviations from the design doc (with reasons):
- None. All facts are recorded as owner-run, orchestrator-recorded on 2026-12-18 (`main` `eb0d064`).

Tests added (name, file, what property it guards, mutation proof):
- None (docs-only task).

Commands run + real output (gofmt, vet, build, test-docs, test -race counts, test-db):
- `test -z "$(gofmt -l .)" && echo "GOFMT OK"`: `GOFMT OK`
- `go vet ./...`: exited 0
- `go build ./...`: exited 0
- `make test-docs`:
  ```text
  go test ./tests/docs
  ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.839s
  ```
- `env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...`:
  ```text
  PASS 1058 SKIP 261 FAIL 0
  ```
- `make test-db`: not run (docs-only task; no persistence or Go code changes).

Known gaps / TODOs:
- `### Uninstall` in `docs/runbooks/remote-worker.md` Part 6 retains `[Not run: needs machine 2]` because it was not executed in this run.
- In Part 6 check 2 (late network), the exact timestamp when `mint-1` became `HEALTHY` again after Wi-Fi came back was not separately reported by the owner; it was `HEALTHY` later in the session.

Open questions for the orchestrator:
- None.

Security review (assumptions challenged, attacks tried, not tested, findings with evidence labels):
- **Confirmed by code reading / docs inspection:** Verified that `docs/runs/2026-12-18-two-machine.md` contains no bearer tokens (`mct_`), enrollment tokens (`mce_`), private keys, or database credentials; only node UUID `f0bda6ea-dd9f-44de-b913-f998163a0ef9`, worker ID `mint-1`, LAN IPs `192.168.1.25` / `192.168.1.14`, and commit `eb0d064` are recorded.
- **Confirmed by code reading:** `deployments/systemd/minicloud-worker.service` restart limits (`StartLimitBurst=5` in `StartLimitIntervalSec=600`) were verified on real machine 2 to stop a revoked worker without endless restarts.
- **Not tested:** Code/persistence/security suites beyond `go test -race` (unset DB) and `make test-docs` were not run as this is a docs-only task.
