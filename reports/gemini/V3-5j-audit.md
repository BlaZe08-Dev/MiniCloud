Task: V3-5j-audit
Branch: agent/gemini/V3-5j-audit
Work tip (last commit before this report): 4710770
Date: 2026-12-22

# Review V3-5j

Commit reviewed: `d8b8218` (`origin/agent/claude/V3-5j`, code tip `bcc1bae`, merged with `origin/main` `99ebdaf`)
Verdict: CHANGES REQUIRED

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `gofmt`, `go vet`, `go build`, `make test-docs`, `go test -race ./...` | `make gate` | `PASS 1145 SKIP 264 FAIL 0` (`f93b016`, after audit tests + ADR fix) | yes |
| `make test-db` | `flock ~/.minicloud-heavy.lock make test-db` | `PASS 419 SKIP 0 FAIL 0` (`minicloud_gemini_test`) | yes |
| `make test-security` | `flock ~/.minicloud-heavy.lock make test-security` | `PASS 91 SKIP 0 FAIL 0` | yes |
| Audit tests (`-race`) | `go test -v -race -run TestAuditDistrust ./internal/worker` | `PASS` (5 tests / 4 subtests, `2.091s`) | yes |

## Findings

1. **F-V3-5j-audit-1 (major, executed)**: `Distrust` (`internal/worker/distrust.go:162-194`) returns at the first failed write (`appendSync` in step 1 or `pki.WriteFile` in step 2) or failed `os.Remove` in step 3. Reproduced in `TestAuditDistrust_WriteFailureLeavesIdentityAndMarker`: on a full disk, `node.key` and `node.crt` survive, no `DISTRUSTED` marker is written, and the running worker continues trusting the compromised coordinator. Suggested fix: continue past failed list/marker writes, still attempt a `0`-byte `DISTRUSTED` marker, still remove all identity files, then exit `1` printing what failed and instructing the operator to stop the worker service manually.
2. **F-V3-5j-audit-2 (minor, confirmed by code reading)**: `Enroll` (`internal/worker/enroll.go:467`) removes `DISTRUSTED` after `writeNodePair` without re-checking `distrustedCA(dir, cfg.CAFile)` if `worker distrust` ran while `Enroll` was in flight. The end state remains fail-closed because `distrusted-cas` still lists the old CA, though `DISTRUSTED` is gone until the next `worker distrust`.

## Checklist summary (items 1–8)

- **1. Full disk**: Reproduced (`F-V3-5j-audit-1`, major).
- **2. "Sends nothing more"**: Every HTTP call in `Agent` goes through `a.httpClient` wrapped with `distrustGate` (`client.go`, `enroll.go`, `node.go`, `resource_check.go`), and in-flight requests use contexts derived from `Run`'s `ctx` (cancelled by `stopRun()`). `Enroll` is a separate CLI command that checks `distrustedCA` before `POST /v1/enroll`. Container tasks use local Docker CLI only. Verified in `TestAuditDistrust_BlocksAgentRequestsDirectly`.
- **3. Races**: Renewal (`TestDistrust_RenewalDuringDistrust`), start-up (`TestDistrust_StartupRefuses`), concurrent `Distrust` (`TestAuditDistrust_TwoDistrustsAtOnce`), and enroll (`F-V3-5j-audit-2`, still fail-closed via `distrusted-cas`).
- **4. Fail-open spots**: `nodeStateDir` error in `Run` (`client.go:275`) and unreadable CA file in `distrustedCA` (`distrust.go:254-257`) both fail closed on `https://` before any network call (`TestAuditDistrust_FailOpenSpotsOnHTTPS`).
- **5. Exit 78**: Every exit from `Run` passes through the first `defer` (`client.go:262-266`) returning `*DistrustedError` -> exit `78` in `cmd/worker/main.go:166-168`. Verified with a full slot pool (`TestAuditDistrust_FullSlotPoolExits78`). Maximum latency is `markerCheckInterval` (`1s`) plus `a.drain(&attempts)`.
- **6. Logs and files**: `0600` on `DISTRUSTED` and `distrusted-cas`, no key or token printed, `ValidateDistrustReason` blocks >200 bytes, invalid UTF-8, and `unicode.IsControl`.
- **7. Orchestrator decisions**: Q1 (`identityFiles` handles `MINICLOUD_NODE_CERT_FILE` / `MINICLOUD_NODE_KEY_FILE`) and Q2 (`worker_clock_source_test.go` allowlist entry) are implemented properly; Q3 fixed in `docs/adr/0028-operations-backup-metrics.md` Section 21.4 (`f93b016`).
- **8. Runbook `docs/runbooks/worker-distrust.md`**: Clear, copy-pasteable SSH command for Mint, `systemctl status` check, generic vs owner-setup labels, and undo steps.

## Mutation proofs (executed in `~/mc-mut-gemini/v35j-audit`, removed afterwards)

- `M-A1` (`distrustSeen` skips `a.stopRun()`): **KILLED** by `TestAuditDistrust_FullSlotPoolExits78`.
- `M-A2` (`distrustGate.RoundTrip` skips `distrustSeen()`): **KILLED** by `TestAuditDistrust_BlocksAgentRequestsDirectly`.
- `M-A3` (`Enroll` skips `distrustedCA` check): **KILLED** by `TestDistrust_EnrollNewCAClearsMarker`.
- `M-A4` (`ValidateDistrustReason` disables `unicode.IsControl`): **KILLED** by `TestDistrust_ReasonValidated`.

## Tests added

- `internal/worker/distrust_audit_test.go`: `TestAuditDistrust_WriteFailureLeavesIdentityAndMarker`, `TestAuditDistrust_FullSlotPoolExits78`, `TestAuditDistrust_FailOpenSpotsOnHTTPS`, `TestAuditDistrust_TwoDistrustsAtOnce`, `TestAuditDistrust_BlocksAgentRequestsDirectly`.
