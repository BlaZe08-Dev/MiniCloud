Task: V3-4-ADR-audit
Branch: agent/gemini/V3-4-ADR-audit
Work tip (last commit before this report): e0b97ac
Date: 2026-12-17

# Review V3-4-ADR
Commit reviewed: 15d5fd5 (`origin/agent/claude/V3-4-ADR`, work tip `3b15084`; merged `origin/main` `690879b`, already up to date)
Verdict: **APPROVE** (1 minor finding; no blocker or major findings)

Handoff claims re-run:
- `flock ~/.minicloud-heavy.lock make gate`: `PASS 1047 SKIP 259 FAIL 0`, `DB COVERAGE OK: 812 database skips, each in exactly one target`, `GATE PASSED` — matches handoff.
- `go test -v -run '^TestConfig_AuthMode_Address$' ./internal/config/`: `PASS` (`0.003s`) — matches handoff.
- `make test-docs`: `ok github.com/BlaZe08-Dev/MiniCloud/tests/docs 0.831s` — matches handoff.

Checklist summary (details in `docs/agents/reviews/V3-4-ADR-audit.md`):
1. **Baseline & G-list:** Confirmed G1/G2 (`internal/worker/enroll.go:176-208`, `internal/pki/node.go:21`, `rejectWatch` in `internal/worker/enroll.go:115-122`), G8/G9 (`Makefile:11-14`, no `os/user` import, `DefaultStateDir()` uses `os.UserHomeDir()` in `internal/platform/nodeid.go:36`, pure-Go resolver lacks mDNS per Go 1.27.4 `net/conf.go:411`), G5 (`DefaultReadHeaderTimeout = 2s` in `internal/api/server.go:26,119-121`), and OD-40 A `off` non-loopback refusal (`internal/config/config.go:504-508`).
2. **Security:** Confirmed single TLS port, PostgreSQL on `127.0.0.1` (`deployments/docker-compose.yml:11`), open routes (`internal/api/server.go:161-162,206`), and SAN mapping for OD-52 A–D (`internal/pki/pki.go:313-321`).
3. **Faults & one-machine proxy:** Confirmed T0–T9 / F1–F7 align with ADR-0014, ADR-0025, and ADR-0026; `FaultProxy` (`tests/internal/sectest/proxy.go:17-25,185-187`) medium-fidelity blackhole/drop limitation is honestly documented in G4.
4. **Owner questions & slicing:** Confirmed OD-52 to OD-56 are unused on `origin/main` (last used is OD-51), have concrete examples, and are undecided in the ADR; "machine 2 never ready" is recorded in Section 9.2 and Section 15 (`docs/adr/0027-multi-machine.md:290,381`). Each slice V3-4a..V3-4e is buildable alone with `make gate` green, and only V3-4d needs machine 2.

Findings:
- **F-1 (minor) — T4 local worker behaviour when machine 1's Wi-Fi is off** (`docs/adr/0027-multi-machine.md:104,281`, inferred): when Wi-Fi is turned off on machine 1 in T4, machine 1's LAN IP is typically removed from the wireless interface, so a local worker on machine 1 using that LAN URL also loses connectivity until Wi-Fi is restored; note for `V3-4d` (`scripts/test-two-machine.sh`) that attempt 2 completes after machine 1's Wi-Fi is turned back on.

Attacks attempted that did NOT find issues:
- Checked for `os/user` dependency under `CGO_ENABLED=0` (none found; `DefaultStateDir` uses `$HOME`).
- Verified `TestConfig_AuthMode_Address` enforces `off` refusal for non-loopback IPs and hostnames.

Tests added: none (docs-only audit).
Work tip before report: `e0b97ac` on `agent/gemini/V3-4-ADR-audit`.
