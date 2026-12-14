Task: V3-2a-audit
Branch: agent/gemini/V3-2a-audit
Work tip (last commit before this report): d84d45c
Date: 2026-12-14

# Review V3-2a

Commit reviewed: `7706b88` (builder work tip `294d18b`, `origin/agent/claude/V3-2a`)
Verdict: **APPROVE**

## Handoff claims re-run

| Claim | Command | Real output | Match |
|---|---|---|---|
| `make test-docs` passes | `make test-docs` | `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.837s` | Yes |
| `make gate` passes (go1.27.4) | `make gate` | `PASS 954 SKIP 241 FAIL 0`, `DB COVERAGE OK: 674 database skips, each in exactly one target`, `GATE PASSED` | Yes |
| `make test-db` passes (`minicloud_gemini_test`) | `flock ~/.minicloud-heavy.lock make test-db` | `exit=0`, `PASS 387 SKIP 0 FAIL 0` | Yes |
| `make test-security` passes | `flock ~/.minicloud-heavy.lock make test-security` | `exit=0`, `PASS 84 SKIP 0 FAIL 0` | Yes |
| `make demo` passes | `make demo` | `exit=0`, `=== MiniCloud Local Core Demo Completed Successfully! ===` | Yes |
| 4 mutation proofs (M1, M5, M10, M13) | throwaway worktree `~/mc-mut-gemini` | all 4 KILLED (`mutated_rc=1`), all 4 pass after restore (`restored_rc=0`) | Yes |

## Checklist verification

### 1. `off` unchanged on loopback & OD-40 A non-loopback refusals
- `make gate`, `make test-db`, `make test-security`, and `make demo` all pass with `MINICLOUD_AUTH_MODE` unset (`off`) on loopback.
- `internal/config/config.go:106-113` (`IsLocalOnlyAddr`) splits host/port via `net.SplitHostPort`, rejects empty host or parse error, and checks `ip != nil && ip.IsLoopback()`. `validateAuthMode` (`internal/config/config.go:363-389`) refuses `!cfg.NodeLocalOnly` when `AuthModeOff`.
- Real binary (`./bin/coordinator`) probes with `MINICLOUD_AUTH_MODE=off`:
  - **Refused (exit 1):** `[::]:18080`, `[fe80::1]:18080`, `[2001:db8::1]:18080`, `[::1%lo]:18080`, `localhost:18080`, `example.com:18080`, `:18080`, `18080`, `0`, `0:18080`, `0.0.0.0:18080`, `" 127.0.0.1:18080"` (leading whitespace), `""` (empty).
  - **Accepted by `IsLocalOnlyAddr`:** `127.0.0.1:8080`, `127.0.0.2:1`, `[::1]:8080`, `[::ffff:127.0.0.1]:0` (IPv4-mapped IPv6 loopback, which `net.IP.IsLoopback()` treats as loopback and binds to `127.0.0.1`). `"127.0.0.1:18080 "` (trailing whitespace in port) passes `IsLocalOnlyAddr` and fails immediately at `net.Listen` (`listen tcp: lookup tcp/18080 : unknown port`).

### 2. `on` after this slice
- `validateAuthMode` (`internal/config/config.go:370-384`) requires all four TLS file settings and enforces `cfg.NodeLocalOnly` (loopback IP only) as an interim rule until V3-2b/V3-2c add credential checks.
- Real binary probes with `MINICLOUD_AUTH_MODE=on`: `0.0.0.0:18443`, `[::]:18443`, `localhost:18443`, `:18443` all refused at startup (exit 1).
- On `127.0.0.1:18443`, coordinator starts with TLS listener (`cmd/coordinator/main.go:141-150`) and logs at `WARN`:
  `"MINICLOUD_AUTH_MODE=on: TLS 1.3 listener only; tokens and node certificates are NOT checked yet (ADR-0025 slices V3-2b, V3-2c); every route is open to any local TLS client; loopback address required"` (`cmd/coordinator/main.go:178-179`).

### 3. TLS 1.3, client verification, and redirect refusal
- Server (`internal/pki/pki.go:186-191`) sets `MinVersion: tls.VersionTLS13`, `ClientAuth: tls.VerifyClientCertIfGiven`, `ClientCAs: pool`.
- Clients (`internal/pki/pki.go:200-222`, `ClientTransport`) set `MinVersion: tls.VersionTLS13`, `RootCAs: pool` (no system roots), `InsecureSkipVerify: false`, and wrap with `noRedirect` (`internal/pki/pki.go:227-236`), which refuses any 3xx response with a `Location` header without putting `Location` in the error.
- Real binary checks against `coordinator` (`on` at `127.0.0.1:18443`):
  - `curl --cacert ca.crt https://127.0.0.1:18443/healthz` -> `{"status":"ok"}` (exit 0).
  - `curl --cacert ca.crt --tls-max 1.2 https://127.0.0.1:18443/healthz` -> `curl: (35) OpenSSL/3.0.13: error:0A00042E:SSL routines::tlsv1 alert protocol version` (exit 35); server logged `tls: client offered only unsupported versions: [303 302 301]`.
  - `curl http://127.0.0.1:18443/healthz` -> `Client sent an HTTP request to an HTTPS server.` (400, no handler runs).
  - `mc workers` over `https` with `MINICLOUD_CA_FILE` -> exit 0; `https` without `MINICLOUD_CA_FILE` -> exit 1 (`an https coordinator URL needs MINICLOUD_CA_FILE...`); `http` with `MINICLOUD_CA_FILE` -> exit 1 (`MINICLOUD_CA_FILE is set but the coordinator URL is not https`).
- `TestTLS_Handshake` (`internal/pki/pki_test.go:226-319`) exercises foreign server CA, expired server cert, wrong server name, TLS 1.2 client, foreign/expired client certs, and plain HTTP.
- All three clients (`cmd/worker/main.go`, `cmd/mc/main.go`, `cmd/mcbench/main.go` + `client.go`) use `pki.ClientTransport` and are covered by `TestWorker_CoordinatorTransport`, `TestMC_TLSClient`, `TestMcbench_CAFileChecks`, and `TestMcbench_APIUsesTLSTransport`.

### 4. Key files and CA
- **P-256:** `NewCA` (`pki.go:253`) and `IssueServer` (`pki.go:297`) generate ECDSA P-256 keys; `parseECKey` (`pki.go:112-126`) enforces PKCS#8 ECDSA P-256. Verified on real `ca init` and `ca issue-server` outputs with `openssl ec -noout -text` (`ASN1 OID: prime256v1`, `NIST CURVE: P-256`).
- **Permissions and owner UID:** `WriteFile` (`pki.go:342-376`) creates parent directories `0700` and writes keys `0600` (certs `0644`). `ReadKeyFile` (`pki.go:48-69`) opens the file first and checks `f.Stat()` on the open descriptor: regular file, `perm&0o077 == 0`, and `int(st.Uid) == getuid()`. Without `sudo`, a `0600` file owned by another UID cannot be created or read by an unprivileged test; `TestReadKeyFile_OwnerUID` (`internal/pki/export_test.go:19-33`) verifies the UID branch using the `getuid` seam (`real() + 1`) against a same-file positive control.
- **Overwrite and `--force`:** `ca init` without `--force` calls `refuseExisting` (`cmd/coordinator/ca.go:81-90`) and `WriteFile(..., force=false)` uses `O_CREATE|O_EXCL`. With `--force`, `coordinatorStopped()` (`cmd/coordinator/ca.go:95-108`) attempts `net.Listen("tcp", addr)` on `MINICLOUD_HTTP_ADDR` (default `127.0.0.1:8080`) and refuses on `EADDRINUSE`. Verified with real coordinator listening on `127.0.0.1:18443`: `ca init --force` exited 1 with `MINICLOUD_HTTP_ADDR 127.0.0.1:18443 is in use; stop the coordinator before replacing the CA`. As documented (`shortcut:` at `ca.go:93-94`), this check can be fooled if `ca init --force` is invoked with a different/unset `MINICLOUD_HTTP_ADDR` than the running coordinator.
- **CA key mismatch:** `ServerTLSConfig` (`pki.go:175`) and `IssueServer` (`pki.go:294`) reject mismatched CA keys (`!caKey.PublicKey.Equal(ca.PublicKey)`).
- **No secrets in logs/output:** Grepped `ca init`, `ca issue-server`, and `coordinator` logs for `PRIVATE KEY` and `BEGIN ` -> `NONE FOUND`.

### 5. Worker transport shortcut
- `cmd/worker/main.go:23-29` (`useCoordinatorTransport`) replaces `http.DefaultTransport` process-wide when `CoordinatorURL` is `https://`.
- Grepped `net/http` across `cmd/worker/`, `internal/worker/`, and `internal/executor/`: no other HTTP client or transport exists in the worker process (`internal/executor/docker_runner.go` uses `os/exec` only). Accepted until V3-2c moves this into `worker.NewAgent`.

### 6. Q1 (orchestrator decision)
- Confirmed: ADR-0025 Section 4.2 (`docs/adr/0025-authentication-and-transport-security.md:193`) states: "With `on`, a missing `MINICLOUD_CA_KEY_FILE` is also a startup refusal, because enrollment cannot sign without it."
- Confirmed in code: `validateAuthMode` (`internal/config/config.go:375`) and `ServerTLSConfig` (`internal/pki/pki.go:167-177`) both require and validate `MINICLOUD_CA_KEY_FILE` in every `on` setup.

### 7. Mutation proofs (re-run in `~/mc-mut-gemini`)
- **M1 (OD-40 `off` loopback check removed):** `TestConfig_AuthMode_Address` failed (`mutated_rc=1`), passed after restore (`restored_rc=0`).
- **M5 (key file mode check removed):** `TestReadKeyFile_Modes` and `TestServerTLSConfig_Refusals` failed (`mutated_rc=1`), passed after restore (`restored_rc=0`).
- **M10 (server `MinVersion: tls.VersionTLS13` removed):** `TestServerTLSConfig_Refusals` and `TestTLS_Handshake/TLS_1.2_client` failed (`mutated_rc=1`), passed after restore (`restored_rc=0`).
- **M13 (redirect refusal removed):** `TestClientTransport_RefusesRedirect` failed (`mutated_rc=1`), passed after restore (`restored_rc=0`).

## Findings
No blocker, major, or minor findings requiring code changes. Documented shortcuts (`cmd/worker/main.go:21` process-wide `http.DefaultTransport` until V3-2c; `cmd/coordinator/ca.go:93` `coordinatorStopped` checking `MINICLOUD_HTTP_ADDR` only) are explicitly marked and acceptable for V3-2a.

## Attacks attempted that did NOT find issues
- Non-loopback IPv6 (`[::]`, `[fe80::1]`, `[2001:db8::1]`, `[::1%lo]`), hostnames (`localhost`, `example.com`), port-only/empty/leading-whitespace addresses in `off` and `on` modes: all refused at startup.
- TLS 1.2 downgrade against `on` coordinator: handshake failed (`tlsv1 alert protocol version`).
- Plain HTTP request to `on` TLS port: rejected with 400 (`Client sent an HTTP request to an HTTPS server.`), no handler executed.
- `mc` with `https://` without `MINICLOUD_CA_FILE` and `http://` with `MINICLOUD_CA_FILE`: both refused.
- `ca init --force` while coordinator is listening on `MINICLOUD_HTTP_ADDR`: refused.
- PEM key material leak scan across `ca` outputs and coordinator logs: none found.

## Tests added
None (all existing and V3-2a tests verified as-is).
