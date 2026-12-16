Task: V3-4-ADR
Branch: agent/claude/V3-4-ADR
Work tip (last commit before this report): 3b15084
Date: 2026-12-16

# Handoff V3-4-ADR

Branch / last commit: `agent/claude/V3-4-ADR`, based on `origin/main` `690879b`; work tip `3b15084`.

What changed (by package):
- `docs/adr/0027-multi-machine.md` (`d0194e3`): new ADR, Status **Proposed**, design only.
- `docs/agents/TASKS.md` (`3b15084`): V3-4-ADR row and entry, added at the end (6 lines added, 0 removed).
- No Go code, no migration, no other document edited. Changes elsewhere are listed as AM-1 to AM-8 (ADR Section 13). No Docker, no sudo, no network change.

Summary of the design:
- `on` mode already supports a remote worker. The topology needs no new route, setting, migration or dependency.
- The coordinator and PostgreSQL stay on machine 1. One TLS port is open, only to machine 2. PostgreSQL stays on 127.0.0.1. Machine 2 opens no port.
- Protocol behaviour under faults is tested on one machine first (real binaries, mTLS, the existing proxy), then confirmed in one recorded two-machine run.
- Slices: V3-4a renewal loop fix; V3-4b one-machine fault tests; V3-4c static worker build and runbook; V3-4d two-machine run (**needs machine 2**); V3-4e docs. V3-4a and V3-4b can start once the ADR is accepted.

Findings (proposed severity; not added to `docs/security/findings.md`, which this task does not own):
- **G1, Low to Medium.** The worker arms one timer of about 60 days for certificate renewal (`internal/worker/enroll.go:190`). A laptop that sleeps a lot can pass the 90-day expiry before it renews; then it retries forever and needs re-enrollment. Single timer: confirmed by code reading. Timers stopping in suspend: inferred. Expired certificate failing in the handshake instead of with a 401: executed.
- **G2, Low.** A worker clock about 60 days or more ahead makes the same loop renew again immediately after each success. Inferred from the code.
- **G5, Informational.** The TLS handshake must finish within 2 s. Executed: 400 ms one-way delay connected, 800 ms did not.
- **G8, Informational.** The default worker binary needs glibc 2.34 or newer, so it may not start on an older Mint. Executed for the binary; inferred for Mint.
- **G3.** No partition or reconnect test runs over TLS today. Confirmed by code reading.
- All thirteen gaps are in ADR Section 2.4.

Owner questions (ADR Section 14), with recommendations:
- OD-52: how machine 2 reaches machine 1. Recommend **B**: LAN with a name in machine 2's hosts file.
- OD-53: what machine 2 runs first. Recommend **A**: in-process tasks only.
- OD-54: fault methods on machine 2. Recommend **A**: by hand, no root.
- OD-55: container images on several machines. Recommend **A**: same images everywhere, by procedure.
- OD-56: how the worker starts. Recommend **C**: by hand first, systemd after the run passes.

Design decisions and deviations from the task spec:
- Two gaps are code defects (G1, G2), so the plan starts with a small code slice.
- The coordinator address change (F5) can be tested on one machine only for the certificate part, because changing name resolution needs root. The rest is step T7 of the two-machine run.
- No per-address connection limit is proposed; the firewall rule covers it (ADR Section 4.3).
- The task spec's facts about machine 2 and Tailscale are labelled as coming from the task. No committed document mentions either as used.

What I could not decide: every OD above; whether machine 2 is usable; whether V3-4 may close with the one-machine claim if it is not; real network numbers; timer behaviour across a real suspend; whether `off` survives.

Tests added: none (design only). Every test in ADR Section 9 is designed, not executed.

Commands run + real output:
- Database preflight (AGENTS.md section 9): `test DB:  minicloud_claude_test`, `preflight OK`.
- `go build ./...`: no output, exit 0.
- `make gate` at the work tip, last lines:
```
?   	github.com/BlaZe08-Dev/MiniCloud/tests/stress	[no test files]
== scripts/check-db-coverage.sh .gate.log
DB COVERAGE OK: 812 database skips, each in exactly one target
GATE PASSED (259 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
exit=0
```
- `make test-docs` at the work tip (run again after this report commit, as the last command):
```
go test ./tests/docs
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/docs	0.900s
```
- Existing tests re-run against the own test database, to confirm the baseline the ADR cites:
```
--- PASS: TestFault_ProxySelfTest (0.60s)
--- PASS: TestFault_WorkerPartition_ProxyBlackhole_ZombieAbortsAndLateCommit409 (15.65s)
--- PASS: TestFault_CoordinatorKill9_StartupGrace_SurvivingCommit (3.87s)
    --- PASS: TestFault_CoordinatorKill9_StartupGrace_SurvivingCommit/within_grace (0.46s)
    --- PASS: TestFault_CoordinatorKill9_StartupGrace_SurvivingCommit/control_after_grace_ends (3.41s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/faultinject	20.135s
```
- Worker binary, default build and `CGO_ENABLED=0` build (`go version -m`, `file`, `objdump -T`), trimmed to the relevant lines:
```
== bin-cgo
	build	CGO_ENABLED=1
 ELF 64-bit LSB executable, x86-64, version 1 (SYSV), dynamically linked
GLIBC_2.32
GLIBC_2.34
== bin-static
	build	CGO_ENABLED=0
 ELF 64-bit LSB executable, x86-64, version 1 (SYSV), statically linked
```
- TLS probe: `go test -overlay <overlay.json> -count=1 -v -run '^TestProbeV34$' ./tests/faultinject/`, loopback only, in-memory repository, not committed. P4's 401 is expected: the probe certificate names no node. Output:
```
=== RUN   TestProbeV34
    zz_v34_probe_test.go:72: P1 protocol: HTTP 200 HTTP/1.1 in 0s
2026/12/16 18:34:50 http: TLS handshake error from 127.0.0.1:52414: tls: failed to verify certificate: x509: certificate has expired or is not yet valid: current time 2026-12-16T18:34:50+05:30 is after 2026-12-16T12:04:50Z
    zz_v34_probe_test.go:73: P2 expired client certificate: Get "https://127.0.0.1:43025/v1/enroll/status": remote error: tls: expired certificate after 0s
    zz_v34_probe_test.go:77: P3 one-way delay 100 ms: HTTP 200 HTTP/1.1 in 500ms
    zz_v34_probe_test.go:77: P3 one-way delay 400 ms: HTTP 200 HTTP/1.1 in 2.01s
2026/12/16 18:34:54 http: TLS handshake error from 127.0.0.1:52448: read tcp 127.0.0.1:39141->127.0.0.1:52448: i/o timeout
    zz_v34_probe_test.go:77: P3 one-way delay 800 ms: Get "https://127.0.0.1:43025/healthz": EOF after 2s
2026/12/16 18:34:56 http: TLS handshake error from 127.0.0.1:52450: read tcp 127.0.0.1:39141->127.0.0.1:52450: i/o timeout
    zz_v34_probe_test.go:77: P3 one-way delay 900 ms: Get "https://127.0.0.1:43025/healthz": EOF after 2s
2026/12/16 18:34:58 http: TLS handshake error from 127.0.0.1:52452: read tcp 127.0.0.1:39141->127.0.0.1:52452: i/o timeout
    zz_v34_probe_test.go:77: P3 one-way delay 1100 ms: Get "https://127.0.0.1:43025/healthz": EOF after 2.2s
2026/12/16 18:35:00 http: TLS handshake error from 127.0.0.1:52092: read tcp 127.0.0.1:39141->127.0.0.1:52092: i/o timeout
    zz_v34_probe_test.go:77: P3 one-way delay 1500 ms: Get "https://127.0.0.1:43025/healthz": EOF after 3s
2026/12/16 18:35:01 WARN authentication failed cause="certificate names no node" count=1 route="GET /v1/enroll/status" remote=127.0.0.1:52096
    zz_v34_probe_test.go:81: P4 before blackhole: HTTP 401 HTTP/1.1 in 0s
    zz_v34_probe_test.go:84: P4 request sent in a blackhole that heals after 5 s: Get "https://127.0.0.1:43025/v1/enroll/status": net/http: TLS handshake timeout after 10s
2026/12/16 18:35:11 WARN authentication failed cause="certificate names no node" count=1 route="GET /v1/enroll/status" remote=127.0.0.1:56820
    zz_v34_probe_test.go:85: P4 next request: HTTP 401 HTTP/1.1 in 0s
--- PASS: TestProbeV34 (21.73s)
PASS
ok  	github.com/BlaZe08-Dev/MiniCloud/tests/faultinject	21.738s
```
  Probe source:
```go
package faultinject_test

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest"
)

func TestProbeV34(t *testing.T) {
	now := time.Now()
	ca := pkitest.NewCA(t, now)
	d := t.TempDir()
	w := func(n string, b []byte) string {
		p := filepath.Join(d, n)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	sc, sk := ca.Server(t, now, "127.0.0.1", "localhost")
	caF := w("ca.crt", ca.CertPEM)
	cfg, err := pki.ServerTLSConfig(w("s.crt", sc), w("s.key", sk), caF, w("ca.key", ca.KeyPEM), now)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), coordinator.NewTaskRegistry(true, false, nil), 10*time.Second)
	srv := api.NewServer(ln.Addr().String(), svc, api.WithAuth(repo))
	go srv.Serve(tls.NewListener(ln, cfg))
	defer srv.Shutdown(context.Background())
	px := sectest.NewFaultProxy(t, ln.Addr().String())
	client := func(cert *tls.Certificate) *http.Client {
		u := "https://" + px.Addr()
		rt, err := pki.NodeClientTransportFunc(u, caF, func() *tls.Certificate { return cert })
		if err != nil {
			t.Fatal(err)
		}
		return &http.Client{Transport: rt, Timeout: 15 * time.Second}
	}
	get := func(c *http.Client, path string) string {
		s := time.Now()
		r, err := c.Get("https://" + px.Addr() + path)
		el := time.Since(s).Round(10 * time.Millisecond)
		if err != nil {
			return fmt.Sprintf("%v after %v", err, el)
		}
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
		return fmt.Sprintf("HTTP %d %s in %v", r.StatusCode, r.Proto, el)
	}
	good := ca.Client(t, now.Add(-time.Hour), now.Add(time.Hour))
	old := ca.Client(t, now.Add(-2*time.Hour), now.Add(-time.Hour))
	t.Log("P1 protocol:", get(client(&good), "/healthz"))
	t.Log("P2 expired client certificate:", get(client(&old), "/v1/enroll/status"))
	px.SetMode(sectest.ModeDelay)
	for _, ms := range []int{100, 400, 800, 900, 1100, 1500} {
		px.SetDelay(time.Duration(ms) * time.Millisecond)
		t.Logf("P3 one-way delay %d ms: %s", ms, get(client(&good), "/healthz"))
	}
	px.SetMode(sectest.ModeForward)
	c := client(&good)
	t.Log("P4 before blackhole:", get(c, "/v1/enroll/status"))
	px.SetMode(sectest.ModeBlackhole)
	go func() { time.Sleep(5 * time.Second); px.SetMode(sectest.ModeForward) }()
	t.Log("P4 request sent in a blackhole that heals after 5 s:", get(c, "/v1/enroll/status"))
	t.Log("P4 next request:", get(c, "/v1/enroll/status"))
}
```
- Not run: `make test-db`, `make test-security`, `make test-docker`, `make test-mixed-fleet`. No code changed.

Known gaps / TODOs:
- Section 6 timings are derived from defaults, not measured.
- Machine 2 steps are unverified, including the firewall example.

Open questions for the orchestrator:
- OD-52 to OD-56 need the owner.
- If machine 2 is never ready, does V3-4 wait, or close with "tested on one machine over mTLS"?

Security review:
- Assumptions challenged: "`off` cannot be exposed" holds, confirmed by code reading (`internal/config/config.go:505`; `TestConfig_AuthMode_Address` exists and was not run separately). "An expired certificate stops the worker" is false: it retries (G1). "An idle health-check connection can hold a slot for 60 s" is false: unauthenticated responses close the connection (ADR-0025 Section 18).
- Attacks tried: none against a running deployment. The probe presented an expired client certificate and the handshake refused it (executed).
- Threats analysed (designed, not executed): same-Wi-Fi attacker, connection-slot exhaustion, address spoofing, stolen machine 2, cloned disk, exposed PostgreSQL (ADR Section 4).
- Not tested: anything on a real network, the firewall rule, slot exhaustion, real suspend.
- Residual risk: a device on the same network can still deny service. Proposed as accepted for a home network.

## Fix round 1

Task: V3-4-ADR-fix1
Branch: `agent/claude/V3-4-ADR`
Work tip (last commit before this section): `b20fe46`
Date: 2026-12-17

Merged `origin/agent/gemini/V3-4-ADR-audit` (`30f8067`, fast-forward); `origin/main` was already contained. Design only: no code, migration, setting or test.

What changed:
- ADR-0027 Status is **Accepted** (2026-12-17). `docs/agents/TASKS.md` has one new entry at the end of the section.
- Owner answers recorded in Section 14: OD-52 **A and B together**, OD-53 **A**, OD-54 **A**, OD-55 **A**, OD-56 **C**, and V3-4 **waits** for the real two-machine run if machine 2 is late. Sections 1, 3.1, 3.3, 4.3, 7, 8.1, 9.2, 11 and 15 now agree with them.
- Section 11: no slice waits for an answer. V3-4a, V3-4b and V3-4c can start now. Because of OD-56 C, the systemd unit moved from V3-4c to V3-4e, after the two-machine run, so V3-4e now needs machine 2 for the unit's own test [Proposed].
- OD-55 B size estimate added as future work (Proposed, no decision): medium, two slices, one migration, roughly 300 to 500 production lines and 600 to 1000 test lines. This is an estimate from code reading. The comparison figure (V3-3c2, 625 lines added in 13 files) is measured with `git diff --stat 24cb3e3^1 24cb3e3 -- internal cmd tests`.

F-1 (minor): fixed by correcting the expected results of T4, with notes for V3-4d. Both workers are cut off, attempt 1 becomes `LOST`, the job waits, and attempt 2 runs on either worker after Wi-Fi is back. The other suggested fix, a loopback URL for the machine 1 worker, was rejected: the coordinator listens on the LAN address only (ADR Section 3.2), so loopback would not reach it without a `0.0.0.0` bind. The network behaviour is inferred, not run.

Found while fixing:
- The firewall rule names machine 2's address, so that address should be reserved in the router too (Section 4.3, Proposed).
- A revoked worker and a failed first registration both exit with status 1 (`cmd/worker/main.go:124`, confirmed by code reading), so the systemd unit must limit restarts and cannot decide by exit code (Section 8.1).
- With the reservation in place, T7 needs a forced address change; its steps are in Section 9.2.

Commands run: `flock ~/.minicloud-heavy.lock make gate` at `b20fe46`:
```
ok:     go version go1.27.4
ok:     go version go1.27.4
ok:     gofmt -l .
ok:     go vet ./...
ok:     go build ./...
ok:     make test-docs
ok:     env -u MINICLOUD_TEST_DATABASE_URL go test -v -race -count=1 ./...
ok:     DB COVERAGE OK: 812 database skips, each in exactly one target
PASS 1047 SKIP 259 FAIL 0
DB COVERAGE OK: 812 database skips, each in exactly one target
GATE PASSED (259 skipped; a skip is not a pass, AGENTS.md section 5) (full log: .gate.log)
```
`make test-docs` is run again after this section is written. Not run: `make test-db`, `make test-security`, `make test-docker`, `make test-mixed-fleet` (no code changed).

Security review: the answers open no new port and add no third party. PostgreSQL stays on `127.0.0.1`. Rejecting the loopback URL also avoids widening the bind. Nothing was attacked or run on a real network.

Open questions: none for the owner. The open items are in ADR Section 15.
