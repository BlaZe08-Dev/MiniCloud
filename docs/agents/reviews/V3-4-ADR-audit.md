# Review V3-4-ADR

- **Commit reviewed:** `15d5fd5` (`origin/agent/claude/V3-4-ADR`, work tip `3b15084`)
- **Auditor branch:** `agent/gemini/V3-4-ADR-audit` (with `origin/main` `690879b` merged; already up to date)
- **Verdict:** **APPROVE** (1 minor finding; no blocker or major findings)

## Checklist verification (with `file:line` evidence)

1. **Baseline and gaps (G-list):**
   - **Certificate renewal (G1, G2):** Confirmed by code reading. `internal/pki/node.go:21` sets `NodeLifetime = 90 * 24 * time.Hour`. `internal/worker/enroll.go:176-178` (`renewAt`) computes two-thirds of the lifetime (~60 days), and `certRenewLoop` (`internal/worker/enroll.go:187-208`) arms a single `a.clock.NewTimer(max(d, 0))` (`realClock{}` in `internal/worker/client.go:231` uses `time.NewTimer`, which on Linux uses `CLOCK_MONOTONIC` and does not advance during suspend). If the certificate expires before renewal, `renewNodeCert` (`internal/worker/enroll.go:210-255`) fails in the TLS handshake (non-nil `err` from `w.base.RoundTrip` in `rejectWatch.RoundTrip`, `internal/worker/enroll.go:115-122`), so `resp` is nil, `stopRun()` is never called, and `certRenewLoop` retries forever with `renewRetryMax` (`time.Hour`, `internal/worker/enroll.go:181`). For G2, if the worker clock is >= 60 days ahead, `time.Until(renewAt(...)) <= 0`, `failures = 0` (`internal/worker/enroll.go:206`), and `max(d, 0)` is `0`, causing an immediate renewal hot loop.
   - **Default build and glibc >= 2.34 (G8, G9):** Confirmed. `Makefile:11-14` runs `go build -ldflags "$(BUILD_LDFLAGS)"` with default cgo (`CGO_ENABLED=1` on linux/amd64). `os/user` is not imported anywhere in the repository; `DefaultStateDir()` (`internal/platform/nodeid.go:35-44`) uses `os.UserHomeDir()` (reads `$HOME` on Linux without cgo) and `internal/pki/token.go:26` uses `os.UserConfigDir()` (reads `$XDG_CONFIG_HOME` / `$HOME/.config` without cgo). A static build (`CGO_ENABLED=0`) loses only Go's cgo DNS resolver, falling back to the pure-Go resolver which does not support mDNS (`net/conf.go:411` in Go 1.27.4), as G9 states.
   - **TLS handshake limit of 2 s (G5):** Confirmed by code reading. `internal/api/server.go:26` sets `DefaultReadHeaderTimeout = 2 * time.Second`, and `internal/api/server.go:119-121` sets `ReadHeaderTimeout: 2s`, `ReadTimeout: 5s`, `WriteTimeout: 10s`. `net/http.Server` uses the smallest of these (`2s`) for the TLS handshake deadline. With TCP + TLS 1.3 mTLS + HTTP request round trips, 400 ms one-way delay completing in ~2.01 s and 800 ms failing at the 2 s handshake timeout is plausible and matches the executed probe.
   - **Auth `off` refused on non-loopback (ADR-0025 OD-40 A):** Confirmed by code reading and test execution. `internal/config/config.go:504-508` refuses non-loopback addresses when `AuthMode == AuthModeOff`; `TestConfig_AuthMode_Address` (`internal/config/auth_config_test.go:69-103`) passes (`0.003s`).
   - **Other baseline/G-list citations:** Confirmed `deployments/docker-compose.yml:11` (`127.0.0.1:${POSTGRES_PORT:-5433}:5432`), `internal/config/config.go:137` (`DefaultMaxConns = 256`), `internal/config/config.go:658` (`127.0.0.1:8080`), `cmd/coordinator/main.go:153,161`, `cmd/worker/main.go:99`, `internal/worker/client.go:238,327`, `internal/pki/pki.go:36,187,219-220,314`, `cmd/coordinator/ca.go:44`.

2. **Security:**
   - Confirmed only one TLS port is exposed (`MINICLOUD_HTTP_ADDR`) and PostgreSQL stays bound to `127.0.0.1` (`deployments/docker-compose.yml:11`).
   - Confirmed open routes in `internal/api/server.go:161-162,206` (`/healthz`, `/readyz`, `POST /v1/enroll`), matching Section 4.2's same-Wi-Fi threat table.
   - Confirmed certificate SANs for OD-52 options A–D (`internal/pki/pki.go:313-321` maps IP literals to `IPAddresses` and hostnames to `DNSNames` via `--host`): A (`192.168.1.20` IP SAN), B (`mc-coord` DNS SAN), C (`100.64.0.5` IP SAN or MagicDNS DNS SAN), D (`zorin.local` DNS SAN).

3. **Faults (Section 6 F1–F7 and Section 9.2 T0–T9):**
   - Expected behaviour is backed by ADR-0014 (30 s lease, 10 s renewal retrying on transient errors in `internal/worker/client.go:933-939`, sweeper marking `LOST`, 409 abort in `internal/worker/client.go:856-857,926-930`, 60 s result delivery budget, 30 s startup/outage grace in `internal/coordinator/sweeper.go:224`), ADR-0025 (`401` -> `rejectWatch` -> `ErrNodeRejected` in `internal/worker/enroll.go:115-122`), and ADR-0026 (drain/undrain in T8).
   - `docs/security/test-plan.md:128` ("Network Partition / Split-Brain", currently `designed, not executed`) is covered by AM-1, including correcting its "drop execution context" phrasing to match 409-on-heal.
   - See **F-1 (minor)** on T4 when machine 1's Wi-Fi is off.

4. **One-machine fault injection:**
   - `tests/internal/sectest/proxy.go` (`FaultProxy`) runs on loopback without root. `ModeBlackhole` (`proxy.go:185-187`) reads and discards bytes (TCP-ACKed, open connections cannot recover) and `ModeDrop` (`proxy.go:17`) closes at accept (EOF/refusal-like). ADR-0027 Section 2.4 G4 and Section 7 honestly document this medium fidelity and defer true silent packet drop to the two-machine run.

5. **Owner questions OD-52 to OD-56 and Section 15:**
   - Confirmed `OD-52` to `OD-56` are unused on `origin/main` (last used is `OD-51` in ADR-0026). Each has concrete `Example:` and `Consequences:` options and none is decided inside ADR-0027.
   - Confirmed the "machine 2 never ready" question is explicitly recorded in Section 9.2 (`docs/adr/0027-multi-machine.md:290`) and Section 15 (`docs/adr/0027-multi-machine.md:381`).

6. **Slicing (Section 11):**
   - Confirmed each slice (`V3-4a` to `V3-4e`) is buildable alone with `make gate` green, and only `V3-4d` requires machine 2.

## Findings

- **F-1 (minor) — T4 local worker behaviour when machine 1's Wi-Fi is off:**
  - *Location:* `docs/adr/0027-multi-machine.md:281` (T4) and `docs/adr/0027-multi-machine.md:104` (Section 3.1)
  - *Evidence (inferred):* Section 3.1 states that an optional local worker on machine 1 uses the same `https://<LAN-address>:8443` URL. When Wi-Fi is turned off on machine 1 in T4, NetworkManager typically removes the LAN IP from the wireless interface, so machine 1's local worker also loses connectivity to the coordinator during the cut. Attempt 2 on machine 1's worker will therefore complete *after* Wi-Fi is turned back on (unlike T3 where machine 1's worker stays connected during the cut).
  - *Suggested fix:* No ADR edit required now; note for `V3-4d` (`scripts/test-two-machine.sh`) that T4's attempt 2 completes after machine 1's Wi-Fi is restored.

## Gates run on `agent/gemini/V3-4-ADR-audit`

- `flock ~/.minicloud-heavy.lock make gate`: `PASS 1047 SKIP 259 FAIL 0`, `DB COVERAGE OK: 812 database skips, each in exactly one target` (`GATE PASSED`).
- `go test -v -run '^TestConfig_AuthMode_Address$' ./internal/config/`: `PASS` (`0.003s`).
