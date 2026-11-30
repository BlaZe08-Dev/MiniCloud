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

// pgNodeWindow is the hardware change window on PostgreSQL, where time is the database clock and
// cannot be faked: short enough to keep the churn loop under a few seconds, long enough that a
// handful of back-to-back requests land inside it. (The coordinator's startup bounds of 1m..24h are
// internal/config's; the service takes any positive window.)
const pgNodeWindow = 2 * time.Second

type nodeRig struct {
	*sectest.Rig
	base   string
	window time.Duration
}

func newNodeRig(t *testing.T, kind string) *nodeRig {
	t.Helper()
	r := sectest.NewRig(t, kind)
	window := domain.DefaultHardwareChangeWindow // memory: the FakeClock jumps it
	if kind == sectest.KindPostgres {
		window = pgNodeWindow
	}
	if err := r.Svc.SetNodeSettings(domain.DefaultHardwareMaxChanges, window, coordinator.DefaultNodeMaxCount); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", r.Svc, api.WithLocalOnly(true)).Handler())
	t.Cleanup(srv.Close)
	return &nodeRig{Rig: r, base: srv.URL, window: window}
}

func (n *nodeRig) do(method, path string, body any) sectest.Resp {
	n.T.Helper()
	return sectest.DoURL(n.T, n.Client, n.base, method, path, body)
}

// passWindow lets one hardware change window elapse, so every earlier change has left it: a
// FakeClock jump on memory, a bounded real wait on PostgreSQL (the repository reads database time).
func (n *nodeRig) passWindow() {
	if n.Clock != nil {
		n.Clock.Advance(n.window)
		return
	}
	time.Sleep(n.window + 50*time.Millisecond)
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
// node ID replaces that node's hardware (a change inside the hardware change limit). The attack is expected to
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
		n.passWindow()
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
	// NODE-HARDEN: display_name also refuses Unicode Cf, Zl and Zp (cpu_model keeps the control-only rule).
	hostileName := map[string]string{
		"rlo_u202e":     "abc\u202Etxt.exe",
		"zwsp_u200b":    "a\u200Bb",
		"bom_ufeff":     "\uFEFFname",
		"line_u2028":    "a\u2028b",
		"para_u2029":    "a\u2029b",
		"zwj_emoji_seq": "\U0001F468\u200D\U0001F469\u200D\U0001F467",
	}
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		n := newNodeRig(t, kind)
		known := uuid4(t)
		registered(t, "register known", n.do("POST", "/v1/nodes/register", nodeBody(known, "clean", 1<<34, "clean-cpu")), 1)
		n.passWindow() // so a hostile cpu_model is refused by validation, not by the rate limit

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
		for name, s := range hostileName {
			for _, target := range []string{"new", "known"} {
				id := known
				if target == "new" {
					id = uuid4(t)
				}
				body := nodeBody(id, "clean", 1<<34, "clean-cpu")
				body["display_name"] = s
				what := fmt.Sprintf("display_name %s on %s node", name, target)
				enc, _ := json.Marshal(s)
				expect(t, what, n.do("POST", "/v1/nodes/register", body), http.StatusBadRequest, "INVALID_REQUEST",
					s, strings.Trim(string(enc), `"`))
				if target == "new" {
					expect(t, what+": GET", n.do("GET", "/v1/nodes/"+id, nil), http.StatusNotFound, "NODE_NOT_FOUND")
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
		// Letters outside ASCII stay accepted.
		for _, name := range []string{"Büro-Server", "東京ノード"} {
			registered(t, "accepted name "+name, n.do("POST", "/v1/nodes/register", nodeBody(known, name, 1<<34, "clean-cpu")), 1)
			if v := n.view(known); v.DisplayName != name {
				t.Fatalf("display_name = %q, want %q", v.DisplayName, name)
			}
		}
	})
}

// TestAbuse_Node_HardwareChurnBounded (T3, OD-23): one node ID alternating two hardware contents
// over HTTP gets MaxChanges (3) changes per rolling window; every further change inside the window is
// refused with 429 RATE_LIMITED and a Retry-After of whole seconds (nothing written), the unchanged
// body is never limited, and over many windows the node never keeps more than
// domain.MaxHardwareHistory (10) hardware rows.
func TestAbuse_Node_HardwareChurnBounded(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		n := newNodeRig(t, kind)
		id := uuid4(t)
		bodies := []map[string]any{nodeBody(id, "churn", 1<<34, "cpu-a"), nodeBody(id, "churn", 1<<35, "cpu-b")}
		registered(t, "register v1", n.do("POST", "/v1/nodes/register", bodies[0]), 1)

		// Version v carries bodies[(v+1)%2]: v1 is cpu-a, v2 cpu-b, v3 cpu-a, ...
		version := 1
		churnWindow := func(round int) {
			// MaxChanges alternations are accepted; version 1 is never counted.
			for i := 0; i < domain.DefaultHardwareMaxChanges; i++ {
				version++
				registered(t, fmt.Sprintf("round %d change %d", round, i+1), n.registerAfterWindow(bodies[(version+1)%2]), version)
			}
			// Every further alternation inside the window is refused and writes nothing.
			for i := 0; i < 5; i++ {
				resp := n.do("POST", "/v1/nodes/register", bodies[version%2])
				expect(t, fmt.Sprintf("round %d alternation #%d over the limit", round, i), resp, http.StatusTooManyRequests, "RATE_LIMITED", "cpu-b", "cpu-a")
				ra, err := strconv.Atoi(resp.Header.Get("Retry-After"))
				if err != nil || ra < 1 || time.Duration(ra)*time.Second > n.window {
					t.Fatalf("Retry-After = %q, want whole seconds in 1..%v", resp.Header.Get("Retry-After"), n.window)
				}
				if n.Clock != nil && ra != int(n.window/time.Second) {
					t.Fatalf("Retry-After = %d, want %d (the oldest change in the window was made just now)", ra, int(n.window/time.Second))
				}
				// The unchanged (current) body is never limited.
				registered(t, "unchanged over the limit", n.do("POST", "/v1/nodes/register", bodies[(version+1)%2]), version)
			}
			if v := n.view(id); v.Hardware.Version != version {
				t.Fatalf("a refused alternation wrote a hardware version: %d, want %d", v.Hardware.Version, version)
			}
			n.assertHardwareRows(id, min(version, domain.MaxHardwareHistory))
		}
		churnWindow(1)
		// Across windows: each window allows three more versions; the history stays bounded.
		for round := 2; version <= domain.MaxHardwareHistory+3; round++ {
			n.passWindow()
			churnWindow(round)
		}
		if v := n.view(id); v.Hardware.Version != version || version <= domain.MaxHardwareHistory {
			t.Fatalf("current hardware version = %d (counted %d), want more than %d", v.Hardware.Version, version, domain.MaxHardwareHistory)
		}
	})
}

// registerAfterWindow sends a changed body that the limit should accept. On PostgreSQL the database
// clock and the Go clock can differ slightly right after passWindow, so a 429 is retried within a
// bounded deadline.
func (n *nodeRig) registerAfterWindow(body map[string]any) sectest.Resp {
	n.T.Helper()
	deadline := time.Now().Add(5 * n.window)
	for {
		resp := n.do("POST", "/v1/nodes/register", body)
		if resp.Status != http.StatusTooManyRequests || n.Clock != nil || time.Now().After(deadline) {
			return resp
		}
		time.Sleep(n.window / 8)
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
