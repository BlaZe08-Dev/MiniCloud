package abuse_test

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest"
)

// Node abuse tests (ADR-0022 slice V2-1e, Sections 13 and 14.3). The node routes are served only
// when local-only (Section 4.4) and sectest's rig server does not pass api.WithLocalOnly, so each
// test serves the rig's real service through its own local-only server.

// pgNodeInterval is the hardware interval on PostgreSQL, where time is the database clock and
// cannot be faked: short enough to keep the churn loop under a few seconds, long enough that two
// back-to-back requests land inside it.
const pgNodeInterval = 300 * time.Millisecond

type nodeRig struct {
	*sectest.Rig
	base     string
	interval time.Duration
}

func newNodeRig(t *testing.T, kind string) *nodeRig {
	t.Helper()
	r := sectest.NewRig(t, kind)
	interval := time.Minute // memory: the FakeClock jumps it
	if kind == sectest.KindPostgres {
		interval = pgNodeInterval
	}
	if err := r.Svc.SetNodeSettings(interval, coordinator.DefaultNodeMaxCount); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", r.Svc, api.WithLocalOnly(true)).Handler())
	t.Cleanup(srv.Close)
	return &nodeRig{Rig: r, base: srv.URL, interval: interval}
}

func (n *nodeRig) do(method, path string, body any) sectest.Resp {
	n.T.Helper()
	return sectest.DoURL(n.T, n.Client, n.base, method, path, body)
}

// passInterval lets one hardware interval elapse: a FakeClock jump on memory, a bounded real wait
// on PostgreSQL (the repository reads database time).
func (n *nodeRig) passInterval() {
	if n.Clock != nil {
		n.Clock.Advance(n.interval)
		return
	}
	time.Sleep(n.interval + 50*time.Millisecond)
}

// uuid4 returns a canonical lowercase RFC 9562 v4 UUID (the node and session ID format).
func uuid4(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func nodeBody(id, name string, memBytes int64, cpuModel any) map[string]any {
	return map[string]any{
		"node_id": id, "display_name": name, "contract_version": 1, "agent_version": "abuse",
		"hardware": map[string]any{
			"os": "linux", "arch": "amd64", "cpu_model": cpuModel,
			"cpu_logical_cores": 8, "cpu_physical_cores": 4, "memory_total_bytes": memBytes,
		},
	}
}

func telemetryBody(session string, seq, mem int64) map[string]any {
	return map[string]any{
		"contract_version": 1, "session_id": session, "seq": seq, "sample_age_ms": 0,
		"cpu_load_1m_milli": 100, "memory_available_bytes": mem,
	}
}

// expect checks status and body code together, plus the generic leak scan; echo lists request
// values the body must not repeat.
func expect(t *testing.T, what string, resp sectest.Resp, status int, code string, echo ...string) {
	t.Helper()
	if resp.Status != status || resp.ErrCode() != code {
		t.Fatalf("%s: got %s, want %d code %q", what, resp, status, code)
	}
	scanLeak(t, what, string(resp.Body), echo...)
}

func registered(t *testing.T, what string, resp sectest.Resp, wantVersion int) {
	t.Helper()
	expect(t, what, resp, http.StatusOK, "")
	var b struct {
		Status          string `json:"status"`
		HardwareVersion int    `json:"hardware_version"`
	}
	if err := json.Unmarshal(resp.Body, &b); err != nil || b.Status != "REGISTERED" || b.HardwareVersion != wantVersion {
		t.Fatalf("%s: got %s, want REGISTERED hardware_version %d", what, resp, wantVersion)
	}
}

func acked(t *testing.T, what string, resp sectest.Resp) {
	t.Helper()
	expect(t, what, resp, http.StatusOK, "")
	if !strings.Contains(string(resp.Body), `"ACK"`) {
		t.Fatalf("%s: got %s, want status ACK", what, resp)
	}
}

func (n *nodeRig) view(id string) *domain.NodeView {
	n.T.Helper()
	resp := n.do("GET", "/v1/nodes/"+id, nil)
	expect(n.T, "GET node", resp, http.StatusOK, "")
	var v domain.NodeView
	if err := json.Unmarshal(resp.Body, &v); err != nil {
		n.T.Fatalf("decode node view: %v (%s)", err, resp)
	}
	return &v
}

func storedMem(t *testing.T, v *domain.NodeView) int64 {
	t.Helper()
	if v.Telemetry == nil || v.Telemetry.MemoryAvailableBytes == nil {
		t.Fatalf("node %s has no telemetry sample", v.ID)
	}
	return *v.Telemetry.MemoryAvailableBytes
}

// TestAbuse_Node_ForgedSequence (T11) PINS A DOCUMENTED LIMIT (ADR-0022 Section 13 T11, SEC-070,
// closed by V3-2 authentication). The attack is expected to WORK: a forged huge seq in the honest
// session locks that session out, and any new session overwrites the stored sample. Do not "fix"
// this test by weakening its assertions; it changes only when V3-2 adds node authentication.
func TestAbuse_Node_ForgedSequence(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		n := newNodeRig(t, kind)
		id := uuid4(t)
		registered(t, "register", n.do("POST", "/v1/nodes/register", nodeBody(id, "honest", 1<<34, "cpu")), 1)
		tel := "/v1/nodes/" + id + "/telemetry"

		honest := uuid4(t)
		acked(t, "honest seq 1", n.do("POST", tel, telemetryBody(honest, 1, 1000)))
		acked(t, "honest seq 2", n.do("POST", tel, telemetryBody(honest, 2, 1001)))

		// (b) The attacker reuses the honest session with the largest valid seq (2^53 - 1).
		const huge = int64(1<<53 - 1)
		acked(t, "forged huge seq", n.do("POST", tel, telemetryBody(honest, huge, 666)))
		if got := storedMem(t, n.view(id)); got != 666 {
			t.Fatalf("stored sample after forged seq = %d, want the attacker's 666", got)
		}
		for seq := int64(3); seq <= 5; seq++ {
			expect(t, fmt.Sprintf("honest seq %d after forgery", seq), n.do("POST", tel, telemetryBody(honest, seq, 1000+seq)),
				http.StatusConflict, "TELEMETRY_OUT_OF_ORDER", strconv.FormatInt(huge, 10))
		}
		if got := storedMem(t, n.view(id)); got != 666 {
			t.Fatalf("a rejected report changed the stored sample to %d", got)
		}

		// Recovery: the honest worker draws a new session at seq 1 (Section 4.2) and is accepted.
		renewed := uuid4(t)
		acked(t, "honest new session seq 1", n.do("POST", tel, telemetryBody(renewed, 1, 2001)))
		acked(t, "honest new session seq 2", n.do("POST", tel, telemetryBody(renewed, 2, 2002)))
		if got := storedMem(t, n.view(id)); got != 2002 {
			t.Fatalf("stored sample after recovery = %d, want 2002", got)
		}

		// (a) Any new session, honest or not, overwrites the stored sample: seq gives no protection
		// against an attacker.
		acked(t, "attacker new session seq 1", n.do("POST", tel, telemetryBody(uuid4(t), 1, 777)))
		if got := storedMem(t, n.view(id)); got != 777 {
			t.Fatalf("stored sample after attacker session = %d, want the attacker's 777", got)
		}
		// The honest session is now superseded too, but its next report is a different session
		// from the stored one, so it is accepted again (one report lost at most, never a lock-out).
		acked(t, "honest renewed session seq 3", n.do("POST", tel, telemetryBody(renewed, 3, 2003)))
	})
}

// TestAbuse_Node_ImpersonationByKnownID (T1) PINS A DOCUMENTED LIMIT (ADR-0022 Section 13 T1,
// SEC-070, closed by V3-2 authentication). On a local-only coordinator a second caller that knows a
// node ID replaces that node's hardware once the interval has passed. The attack is expected to
// WORK; do not "fix" this test by weakening its assertions.
func TestAbuse_Node_ImpersonationByKnownID(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		n := newNodeRig(t, kind)
		id := uuid4(t)
		registered(t, "honest register", n.do("POST", "/v1/nodes/register", nodeBody(id, "desk", 1<<34, "honest-cpu")), 1)

		// The ID is visible to anyone who can reach the routes (local-only read view).
		list := n.do("GET", "/v1/nodes", nil)
		expect(t, "list nodes", list, http.StatusOK, "")
		if !strings.Contains(string(list.Body), id) {
			t.Fatalf("list does not show the node ID: %s", list)
		}

		// A second caller: its own HTTP client and connection, no shared state with the honest one.
		attacker := &http.Client{Timeout: 10 * time.Second}
		forged := nodeBody(id, "desk", 1<<50, "forged-cpu")
		n.passInterval()
		resp := sectest.DoURL(t, attacker, n.base, "POST", "/v1/nodes/register", forged)
		registered(t, "impersonated register", resp, 2)

		v := n.view(id)
		if v.Hardware == nil || v.Hardware.Version != 2 || v.Hardware.MemoryTotalBytes == nil ||
			*v.Hardware.MemoryTotalBytes != 1<<50 || v.Hardware.CPUModel == nil || *v.Hardware.CPUModel != "forged-cpu" {
			t.Fatalf("stored hardware is not the impersonator's: %+v", v.Hardware)
		}
	})
}

// TestAbuse_Node_HostileStrings (T4): control characters and ANSI escapes in display_name and
// cpu_model are rejected with 400 INVALID_REQUEST, the body does not echo them, and nothing is
// written (a new node stays unknown, an existing node keeps its name and hardware).
func TestAbuse_Node_HostileStrings(t *testing.T) {
	hostile := map[string]string{
		"ansi_color":  "a\x1b[31mred",
		"ansi_clear":  "\x1b[2J\x1b[H",
		"osc_title":   "\x1b]0;pwned\x07",
		"newline":     "a\nforged log line",
		"cr":          "a\roverwrite",
		"nul":         "a\x00b",
		"tab":         "a\tb",
		"del":         "a\x7fb",
		"c1_csi":      "a\u009b31m",
		"c1_nel":      "a\u0085b",
		"bell":        "\x07",
		"backspace":   "abc\x08\x08",
		"escape_only": "\x1b",
	}
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		n := newNodeRig(t, kind)
		known := uuid4(t)
		registered(t, "register known", n.do("POST", "/v1/nodes/register", nodeBody(known, "clean", 1<<34, "clean-cpu")), 1)
		n.passInterval() // so a hostile cpu_model is refused by validation, not by the rate limit

		for name, s := range hostile {
			for _, field := range []string{"display_name", "cpu_model"} {
				for _, target := range []string{"new", "known"} {
					id := known
					if target == "new" {
						id = uuid4(t)
					}
					body := nodeBody(id, "clean", 1<<34, "clean-cpu")
					if field == "display_name" {
						body["display_name"] = s
					} else {
						body["hardware"].(map[string]any)["cpu_model"] = s
					}
					what := fmt.Sprintf("%s %s on %s node", field, name, target)
					enc, _ := json.Marshal(s) // the JSON-escaped form must not come back either
					expect(t, what, n.do("POST", "/v1/nodes/register", body), http.StatusBadRequest, "INVALID_REQUEST",
						s, "\x1b", strings.Trim(string(enc), `"`))
					if target == "new" {
						expect(t, what+": GET", n.do("GET", "/v1/nodes/"+id, nil), http.StatusNotFound, "NODE_NOT_FOUND")
					}
				}
			}
		}
		v := n.view(known)
		if v.DisplayName != "clean" || v.Hardware == nil || v.Hardware.Version != 1 ||
			v.Hardware.CPUModel == nil || *v.Hardware.CPUModel != "clean-cpu" {
			t.Fatalf("a rejected registration changed the known node: name %q hardware %+v", v.DisplayName, v.Hardware)
		}
		list := n.do("GET", "/v1/nodes", nil)
		expect(t, "list nodes", list, http.StatusOK, "")
		if strings.Contains(string(list.Body), "\x1b") || strings.Contains(string(list.Body), `\u001b`) {
			t.Fatalf("list carries an escape byte: %s", list)
		}
	})
}

// TestAbuse_Node_HardwareChurnBounded (T3): one node ID alternating two hardware contents over HTTP
// is refused with 429 RATE_LIMITED inside the interval (nothing written), and over many intervals
// never leaves more than domain.MaxHardwareHistory (10) hardware rows.
func TestAbuse_Node_HardwareChurnBounded(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		n := newNodeRig(t, kind)
		id := uuid4(t)
		bodies := []map[string]any{nodeBody(id, "churn", 1<<34, "cpu-a"), nodeBody(id, "churn", 1<<35, "cpu-b")}
		registered(t, "register v1", n.do("POST", "/v1/nodes/register", bodies[0]), 1)

		// Inside the interval: the alternation is refused and nothing is written.
		for i := 0; i < 5; i++ {
			resp := n.do("POST", "/v1/nodes/register", bodies[1])
			expect(t, fmt.Sprintf("alternation #%d inside interval", i), resp, http.StatusTooManyRequests, "RATE_LIMITED", "cpu-b", "cpu-a")
			if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err != nil || ra < 1 {
				t.Fatalf("Retry-After = %q, want a positive integer", resp.Header.Get("Retry-After"))
			}
			// The unchanged body is never limited.
			registered(t, "unchanged inside interval", n.do("POST", "/v1/nodes/register", bodies[0]), 1)
		}
		if v := n.view(id); v.Hardware.Version != 1 {
			t.Fatalf("a refused alternation wrote a hardware version: %d", v.Hardware.Version)
		}
		n.assertHardwareRows(id, 1)

		// Across intervals: every alternation is a new version, the history stays bounded.
		const changes = domain.MaxHardwareHistory + 5
		for i := 1; i <= changes; i++ {
			n.passInterval()
			registered(t, fmt.Sprintf("alternation %d", i), n.registerAfterInterval(bodies[i%2]), i+1)
			want := i + 1
			if want > domain.MaxHardwareHistory {
				want = domain.MaxHardwareHistory
			}
			n.assertHardwareRows(id, want)
		}
		if v := n.view(id); v.Hardware.Version != changes+1 {
			t.Fatalf("current hardware version = %d, want %d", v.Hardware.Version, changes+1)
		}
	})
}

// registerAfterInterval sends a changed body after passInterval. On PostgreSQL the database clock
// and the Go clock can differ slightly, so a 429 is retried within a bounded deadline.
func (n *nodeRig) registerAfterInterval(body map[string]any) sectest.Resp {
	n.T.Helper()
	deadline := time.Now().Add(10 * n.interval)
	for {
		resp := n.do("POST", "/v1/nodes/register", body)
		if resp.Status != http.StatusTooManyRequests || n.Clock != nil || time.Now().After(deadline) {
			return resp
		}
		time.Sleep(n.interval / 4)
	}
}

// assertHardwareRows checks the stored hardware history. HTTP shows only the current version, so on
// PostgreSQL the rows are counted in the test's own schema. The memory repository exposes no row
// count (the Repository interface has none and internal/storage is out of scope for V2-1e), so on
// memory the bound rests on the version checks here and the storage conformance suite.
func (n *nodeRig) assertHardwareRows(id string, want int) {
	n.T.Helper()
	if n.PG == nil {
		return
	}
	got := n.PG.Count(n.T, "SELECT count(*) FROM node_hardware WHERE node_id = $1", id)
	if got != want {
		n.T.Fatalf("node_hardware rows = %d, want %d (bound %d)", got, want, domain.MaxHardwareHistory)
	}
	if got > domain.MaxHardwareHistory {
		n.T.Fatalf("node_hardware rows = %d exceed the bound %d", got, domain.MaxHardwareHistory)
	}
}
