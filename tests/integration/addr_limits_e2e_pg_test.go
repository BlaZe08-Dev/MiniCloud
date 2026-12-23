package integration_test

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest"
)

// TestAddrLimits_RealCoordinatorPostgres (ADR-0028 Section 18.4) runs the real coordinator on
// loopback and on this machine's own address: failed logins on the second ban that source address
// at accept, on every listen address it can reach, while the owner's loopback URL keeps working; the
// ban is counted in /metrics, never logged with a token, and ends after its duration.
func TestAddrLimits_RealCoordinatorPostgres(t *testing.T) {
	schemaURL, _, _ := setupPostgresTestSchema(t)
	own := ownIPv4(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "coordinator")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/coordinator").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(own, "0"))
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	pkiDir := filepath.Join(dir, "pki")
	if err := os.Mkdir(pkiDir, 0o700); err != nil {
		t.Fatal(err)
	}
	caFile := filepath.Join(pkiDir, "ca.crt")
	const ban = 3 * time.Second
	env := append(os.Environ(),
		"MINICLOUD_HTTP_ADDR=127.0.0.1:"+port+","+net.JoinHostPort(own, port),
		"MINICLOUD_AUTH_MODE=on",
		"MINICLOUD_STORAGE_DRIVER=postgres",
		"MINICLOUD_DATABASE_URL="+schemaURL,
		"MINICLOUD_TLS_CERT_FILE="+filepath.Join(pkiDir, "server.crt"),
		"MINICLOUD_TLS_KEY_FILE="+filepath.Join(pkiDir, "server.key"),
		"MINICLOUD_TLS_CLIENT_CA_FILE="+caFile,
		"MINICLOUD_CA_KEY_FILE="+filepath.Join(pkiDir, "ca.key"),
		"MINICLOUD_AUTH_FAILURES_BEFORE_BAN=3",
		"MINICLOUD_AUTH_BAN_DURATION="+ban.String(),
	)
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	run("ca", "init")
	run("ca", "issue-server", "--host", "127.0.0.1", "--host", own)
	admin := run("admin", "bootstrap")

	log := &syncBuf{}
	coord := exec.Command(bin)
	coord.Env, coord.Stdout, coord.Stderr = env, log, log
	if err := sectest.StartCmd(coord); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coord.Process.Kill(); _ = coord.Wait() })

	// get uses a new connection each time; status 0: closed without an answer.
	get := func(host, path, token string) (int, string) {
		t.Helper()
		url := "https://" + net.JoinHostPort(host, port)
		rt, err := pki.ClientTransport(url, caFile)
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest("GET", url+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Close = true
		resp, err := (&http.Client{Transport: rt, Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	waitTrue(t, "coordinator ready", func() bool { st, _ := get("127.0.0.1", "/readyz", ""); return st == http.StatusOK })

	if st, b := get(own, "/v1/nodes", admin); st != http.StatusOK {
		t.Fatalf("admin on %s before any failure: %d %s", own, st, b)
	}
	badToken := admin[:len(admin)-4] + "AAAA"
	start := time.Now()
	for i := range 3 {
		if st, b := get(own, "/v1/nodes", badToken); st != http.StatusUnauthorized {
			t.Fatalf("failure %d: %d %s, want 401", i+1, st, b)
		}
	}
	if st, b := get(own, "/v1/nodes", admin); st != 0 && time.Since(start) < ban {
		t.Fatalf("valid token from the banned address: %d %s, want closed at accept", st, b)
	}
	for range 10 {
		get("127.0.0.1", "/v1/nodes", badToken)
	}
	if st, b := get("127.0.0.1", "/v1/nodes", admin); st != http.StatusOK {
		t.Fatalf("the owner on loopback is locked out: %d %s", st, b)
	}
	_, scrape := get("127.0.0.1", "/metrics", admin)
	if !strings.Contains(scrape, `minicloud_address_limited_total{reason="banned"} 1`) || strings.Contains(scrape, own) {
		t.Errorf("/metrics: want one banned connection and no address:\n%s", scrape)
	}
	waitTrue(t, "the end of the ban", func() bool { st, _ := get(own, "/v1/nodes", admin); return st == http.StatusOK })
	if d := time.Since(start); d < ban {
		t.Errorf("served again after %v, before the %v ban ended", d, ban)
	}
	if l := log.String(); !strings.Contains(l, `"address":"`+own+`","reason":"banned"`) || strings.Contains(l, admin) || strings.Contains(l, badToken) {
		t.Errorf("log: want the banned address and no token:\n%s", l)
	}
}

// ownIPv4 is a non-loopback IPv4 address of this machine: a connection to it also comes from it.
func ownIPv4(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
			return n.IP.String()
		}
	}
	t.Skip("this machine has no IPv4 address besides loopback")
	return ""
}
