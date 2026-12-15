package integration_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest"
)

// syncBuf is a goroutine-safe buffer for a child process's output.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// TestEnrollE2E_RealBinariesPostgres (ADR-0025 Section 6.2 end to end, slice V3-2c; make test-db): with
// the real coordinator, worker and mc binaries against PostgreSQL: coordinator ca init, ca issue-server
// and admin bootstrap; the coordinator starts with MINICLOUD_AUTH_MODE=on on 0.0.0.0; mc admin
// enroll-token create; worker enroll prints the fingerprint; the started worker stays pending (logs
// the fingerprint, registers nothing); mc admin node list shows it pending; mc admin node approve with
// that fingerprint; the worker registers, bound to its node, and runs an echo job that mc submits and
// reads back; mc admin node revoke; the node's next call is 401, the running worker stops, and no
// live credential is left.
func TestEnrollE2E_RealBinariesPostgres(t *testing.T) {
	schemaURL, pool, _ := setupPostgresTestSchema(t)
	ctx := context.Background()
	dir := t.TempDir()
	bin := func(name string) string {
		p := filepath.Join(dir, name)
		if out, err := exec.Command("go", "build", "-o", p, "../../cmd/"+name).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, out)
		}
		return p
	}
	coordBin, workerBin, mcBin := bin("coordinator"), bin("worker"), bin("mc")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	pkiDir := filepath.Join(dir, "pki")
	coordEnv := append(os.Environ(),
		"MINICLOUD_HTTP_ADDR=0.0.0.0:"+strconv.Itoa(port),
		"MINICLOUD_AUTH_MODE=on",
		"MINICLOUD_STORAGE_DRIVER=postgres",
		"MINICLOUD_DATABASE_URL="+schemaURL,
		"MINICLOUD_TLS_CERT_FILE="+filepath.Join(pkiDir, "server.crt"),
		"MINICLOUD_TLS_KEY_FILE="+filepath.Join(pkiDir, "server.key"),
		"MINICLOUD_TLS_CLIENT_CA_FILE="+filepath.Join(pkiDir, "ca.crt"),
		"MINICLOUD_CA_KEY_FILE="+filepath.Join(pkiDir, "ca.key"),
		"MINICLOUD_HEARTBEAT_INTERVAL=1s",
	)
	runBin := func(env []string, stdin, path string, args ...string) (string, string, error) {
		cmd := exec.Command(path, args...)
		cmd.Env = env
		cmd.Stdin = strings.NewReader(stdin)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		return out.String(), errb.String(), err
	}
	must := func(what string, env []string, path string, args ...string) string {
		t.Helper()
		out, errs, err := runBin(env, "", path, args...)
		if err != nil {
			t.Fatalf("%s: %v\nstdout %s\nstderr %s", what, err, out, errs)
		}
		return out
	}
	if err := os.MkdirAll(pkiDir, 0o700); err != nil {
		t.Fatal(err)
	}
	must("ca init", coordEnv, coordBin, "ca", "init")
	must("ca issue-server", coordEnv, coordBin, "ca", "issue-server", "--host", "127.0.0.1")
	adminTok := strings.TrimSpace(must("admin bootstrap", coordEnv, coordBin, "admin", "bootstrap"))
	adminFile := filepath.Join(dir, "admin.token")
	if err := os.WriteFile(adminFile, []byte(adminTok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	coordLog := &syncBuf{}
	coord := exec.Command(coordBin)
	coord.Env, coord.Stdout, coord.Stderr = coordEnv, coordLog, coordLog
	if err := sectest.StartCmd(coord); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coord.Process.Kill(); _ = coord.Wait() })
	url := "https://127.0.0.1:" + strconv.Itoa(port)
	caFile := filepath.Join(pkiDir, "ca.crt")
	rt, err := pki.ClientTransport(url, caFile)
	if err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{Transport: rt, Timeout: 2 * time.Second}
	waitTrue(t, "coordinator ready", func() bool {
		r, err := hc.Get(url + "/readyz")
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == http.StatusOK
	})

	mcEnv := append(os.Environ(), "MINICLOUD_COORDINATOR_URL="+url, "MINICLOUD_CA_FILE="+caFile, "MINICLOUD_TOKEN=", "MINICLOUD_TOKEN_FILE="+adminFile)
	enrollTok := strings.TrimSpace(must("enroll-token create", mcEnv, mcBin, "admin", "enroll-token", "create"))
	tokFile := filepath.Join(dir, "enroll.token")
	if err := os.WriteFile(tokFile, []byte(enrollTok), 0o600); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "node")
	workerEnv := append(os.Environ(), "MINICLOUD_COORDINATOR_URL="+url, "MINICLOUD_CA_FILE="+caFile,
		"MINICLOUD_NODE_STATE_DIR="+stateDir, "MINICLOUD_WORKER_ID=w-e2e", "MINICLOUD_HEARTBEAT_INTERVAL=200ms")
	enrollOut := must("worker enroll", workerEnv, workerBin, "enroll", "--token-file", tokFile, "--display-name", "e2e-node")
	m := regexp.MustCompile(`enrolled node ([0-9a-f-]{36}) .*\ncertificate fingerprint (sha256:[0-9a-f]{64})`).FindStringSubmatch(enrollOut)
	if m == nil || strings.Contains(enrollOut, enrollTok) {
		t.Fatalf("worker enroll output: %q", enrollOut)
	}
	nodeID, fp := m[1], m[2]
	if fi, err := os.Stat(filepath.Join(stateDir, "node.key")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("node key mode: %v %v", fi, err)
	}

	workerLog := &syncBuf{}
	w := exec.Command(workerBin)
	w.Env, w.Stdout, w.Stderr = workerEnv, workerLog, workerLog
	if err := sectest.StartCmd(w); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Process.Kill(); _ = w.Wait() })
	waitTrue(t, "worker pending line", func() bool {
		return strings.Contains(workerLog.String(), "node pending approval; certificate fingerprint "+fp)
	})
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM workers`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("pending worker registered: %d %v", n, err)
	}
	if out := must("node list", mcEnv, mcBin, "admin", "node", "list"); !strings.Contains(out, nodeID) || !strings.Contains(out, "pending") || !strings.Contains(out, fp) {
		t.Fatalf("node list: %q", out)
	}
	must("node approve", mcEnv, mcBin, "admin", "node", "approve", nodeID, "--fingerprint", fp, "--yes")

	var bound string
	waitTrue(t, "worker registered after approval", func() bool {
		return pool.QueryRow(ctx, `SELECT node_id FROM workers WHERE id = 'w-e2e'`).Scan(&bound) == nil
	})
	if bound != nodeID {
		t.Fatalf("worker bound to %q, want %s", bound, nodeID)
	}
	sub := must("mc submit", mcEnv, mcBin, "submit", "--task", "echo", "--payload", `{"message":"enrolled"}`)
	jm := regexp.MustCompile(`ID:\s+(\S+)`).FindStringSubmatch(sub)
	if jm == nil {
		t.Fatalf("submit output: %q", sub)
	}
	waitTrue(t, "job result", func() bool {
		out, _, err := runBin(mcEnv, "", mcBin, "get", jm[1])
		return err == nil && strings.Contains(out, "SUCCEEDED") && strings.Contains(out, "enrolled")
	})

	// Revoke: the node's next call is 401 (control: the same call answered 200 just before).
	cert, err := pki.LoadNodeCert(filepath.Join(stateDir, "node.crt"), filepath.Join(stateDir, "node.key"))
	if err != nil {
		t.Fatal(err)
	}
	nrt, err := pki.NodeClientTransport(url, caFile, cert)
	if err != nil {
		t.Fatal(err)
	}
	nc := &http.Client{Transport: nrt, Timeout: 2 * time.Second}
	status := func() int {
		r, err := nc.Get(url + "/v1/enroll/status")
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if s := status(); s != http.StatusOK {
		t.Fatalf("control: approved node status %d", s)
	}
	must("node revoke", mcEnv, mcBin, "admin", "node", "revoke", nodeID)
	if s := status(); s != http.StatusUnauthorized {
		t.Fatalf("revoked node status %d, want 401", s)
	}
	// The running worker stops on its next call instead of retrying (V3-2c fix round 1).
	waitTrue(t, "revoked worker stops", func() bool { return strings.Contains(workerLog.String(), "worker stopping") })
	var live int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM node_credentials WHERE node_id = $1 AND revoked_at IS NULL`, nodeID).Scan(&live); err != nil || live != 0 {
		t.Fatalf("live credentials after revoke: %d %v", live, err)
	}
	for _, logs := range []string{coordLog.String(), workerLog.String()} {
		if strings.Contains(logs, enrollTok) || strings.Contains(logs, adminTok) || strings.Contains(logs, "PRIVATE KEY") {
			t.Fatal("a token or key reached a process log")
		}
	}
}

func waitTrue(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
