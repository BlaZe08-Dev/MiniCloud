package main

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// caEnv points the four file settings into a fresh directory (ca/ for the CA, tls/ for the server)
// and MINICLOUD_HTTP_ADDR at a free loopback port.
func caEnv(t *testing.T) (dir string) {
	t.Helper()
	dir = t.TempDir()
	t.Setenv("MINICLOUD_TLS_CLIENT_CA_FILE", filepath.Join(dir, "ca", "ca.crt"))
	t.Setenv("MINICLOUD_CA_KEY_FILE", filepath.Join(dir, "ca", "ca.key"))
	t.Setenv("MINICLOUD_TLS_CERT_FILE", filepath.Join(dir, "tls", "server.crt"))
	t.Setenv("MINICLOUD_TLS_KEY_FILE", filepath.Join(dir, "tls", "server.key"))
	t.Setenv("MINICLOUD_HTTP_ADDR", freeAddr(t))
	return dir
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func ca(t *testing.T, args ...string) (code int, out string) {
	t.Helper()
	var o, e bytes.Buffer
	code = runCA(args, &o, &e)
	return code, o.String() + e.String()
}

func mode(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func noKeyMaterial(t *testing.T, out string, keyFiles ...string) {
	t.Helper()
	if strings.Contains(out, "PRIVATE KEY") {
		t.Fatalf("output carries a PEM key: %s", out)
	}
	for _, f := range keyFiles {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if len(line) > 16 && !strings.HasPrefix(line, "-----") && strings.Contains(out, line) {
				t.Fatalf("output carries key file %s content", f)
			}
		}
	}
}

// TestCA_InitIssueServerAndStart: ca init then ca issue-server produce files the coordinator's
// startup check accepts (MiniCloud CA configuration of OD-38 C); keys are 0600 and never printed.
func TestCA_InitIssueServerAndStart(t *testing.T) {
	caEnv(t)
	code, out := ca(t, "init")
	if code != 0 {
		t.Fatalf("init: %d %s", code, out)
	}
	caKey := os.Getenv("MINICLOUD_CA_KEY_FILE")
	if mode(t, caKey) != 0o600 || mode(t, filepath.Dir(caKey)) != 0o700 {
		t.Fatalf("CA key mode %v dir %v", mode(t, caKey), mode(t, filepath.Dir(caKey)))
	}
	if !strings.Contains(out, "fingerprint: sha256:") {
		t.Fatalf("init output: %s", out)
	}
	code, out2 := ca(t, "issue-server", "--host", "127.0.0.1", "--host", "coord.test")
	if code != 0 {
		t.Fatalf("issue-server: %d %s", code, out2)
	}
	srvKey := os.Getenv("MINICLOUD_TLS_KEY_FILE")
	if mode(t, srvKey) != 0o600 {
		t.Fatalf("server key mode %v", mode(t, srvKey))
	}
	noKeyMaterial(t, out+out2, caKey, srvKey)
	if _, err := serverTLS(onConfig()); err != nil {
		t.Fatalf("startup check refused the files ca made: %v", err)
	}
}

func onConfig() *config.CoordinatorConfig {
	return &config.CoordinatorConfig{AuthMode: config.AuthModeOn,
		TLSCertFile: os.Getenv("MINICLOUD_TLS_CERT_FILE"), TLSKeyFile: os.Getenv("MINICLOUD_TLS_KEY_FILE"),
		TLSClientCAFile: os.Getenv("MINICLOUD_TLS_CLIENT_CA_FILE"), CAKeyFile: os.Getenv("MINICLOUD_CA_KEY_FILE")}
}

// TestCA_InitRefusesOverwrite: without --force an existing CA is never replaced; --force refuses
// while MINICLOUD_HTTP_ADDR is in use and replaces the CA once it is free.
func TestCA_InitRefusesOverwrite(t *testing.T) {
	caEnv(t)
	if code, out := ca(t, "init"); code != 0 {
		t.Fatal(out)
	}
	caCert := os.Getenv("MINICLOUD_TLS_CLIENT_CA_FILE")
	before, _ := os.ReadFile(caCert)
	if code, out := ca(t, "init"); code == 0 || !strings.Contains(out, "already exists") {
		t.Fatalf("second init without --force: %d %s", code, out)
	}
	if after, _ := os.ReadFile(caCert); !bytes.Equal(before, after) {
		t.Fatal("CA certificate changed without --force")
	}

	ln, err := net.Listen("tcp", os.Getenv("MINICLOUD_HTTP_ADDR"))
	if err != nil {
		t.Fatal(err)
	}
	code, out := ca(t, "init", "--force")
	ln.Close()
	if code == 0 || !strings.Contains(out, "stop the coordinator") {
		t.Fatalf("--force with the address in use: %d %s", code, out)
	}
	if after, _ := os.ReadFile(caCert); !bytes.Equal(before, after) {
		t.Fatal("CA certificate changed while the coordinator address was in use")
	}

	if code, out := ca(t, "init", "--force"); code != 0 {
		t.Fatalf("--force with the address free: %d %s", code, out)
	}
	if after, _ := os.ReadFile(caCert); bytes.Equal(before, after) {
		t.Fatal("--force did not replace the CA")
	}
	if mode(t, os.Getenv("MINICLOUD_CA_KEY_FILE")) != 0o600 {
		t.Fatal("replaced CA key is not 0600")
	}
}

// TestCA_InitForceNeedsFixedPorts (V3-5h1-audit F6): with an empty or zero port the --force guard
// would test a random free port and always pass, so it refuses and keeps the CA.
func TestCA_InitForceNeedsFixedPorts(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:", "127.0.0.1:0", "127.0.0.1:00", "127.0.0.1:0,127.0.0.2:0"} {
		t.Run(addr, func(t *testing.T) {
			caEnv(t)
			if code, out := ca(t, "init"); code != 0 {
				t.Fatal(out)
			}
			before, err := os.ReadFile(os.Getenv("MINICLOUD_TLS_CLIENT_CA_FILE"))
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("MINICLOUD_HTTP_ADDR", addr)
			if code, out := ca(t, "init", "--force"); code == 0 || !strings.Contains(out, "fixed port") {
				t.Fatalf("code %d, output %q; want a refusal naming the fixed port", code, out)
			}
			if after, _ := os.ReadFile(os.Getenv("MINICLOUD_TLS_CLIENT_CA_FILE")); string(after) != string(before) {
				t.Fatal("the CA was replaced")
			}
		})
	}
}

// TestCA_InitForceRefusesSecondAddressInUse: when MINICLOUD_HTTP_ADDR lists two addresses and only
// the second is in use, ca init --force refuses and names the second address.
func TestCA_InitForceRefusesSecondAddressInUse(t *testing.T) {
	caEnv(t)
	if code, out := ca(t, "init"); code != 0 {
		t.Fatal(out)
	}
	caCert := os.Getenv("MINICLOUD_TLS_CLIENT_CA_FILE")
	before, _ := os.ReadFile(caCert)

	addr1 := freeAddr(t)
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	addr2 := ln2.Addr().String()

	t.Setenv("MINICLOUD_HTTP_ADDR", addr1+", "+addr2)
	code, out := ca(t, "init", "--force")
	if code == 0 || !strings.Contains(out, addr2) || !strings.Contains(out, "stop the coordinator") {
		t.Fatalf("--force with second address in use: code=%d out=%q", code, out)
	}
	if after, _ := os.ReadFile(caCert); !bytes.Equal(before, after) {
		t.Fatal("CA certificate changed while second coordinator address was in use")
	}

	ln2.Close()
	if code, out := ca(t, "init", "--force"); code != 0 {
		t.Fatalf("--force with both addresses free: code=%d out=%q", code, out)
	}
}

func TestCA_IssueServerRefusals(t *testing.T) {
	caEnv(t)
	if code, out := ca(t, "init"); code != 0 {
		t.Fatal(out)
	}
	if code, out := ca(t, "issue-server"); code == 0 || !strings.Contains(out, "--host") {
		t.Fatalf("no --host: %d %s", code, out)
	}
	if code, out := ca(t, "issue-server", "--host", ""); code == 0 {
		t.Fatalf("empty --host: %d %s", code, out)
	}
	caKey := os.Getenv("MINICLOUD_CA_KEY_FILE")
	if err := os.Chmod(caKey, 0o640); err != nil {
		t.Fatal(err)
	}
	if code, out := ca(t, "issue-server", "--host", "127.0.0.1"); code == 0 || !strings.Contains(out, "group or others") {
		t.Fatalf("group-readable CA key: %d %s", code, out)
	}
	if err := os.Chmod(caKey, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := ca(t, "issue-server", "--host", "127.0.0.1"); code != 0 {
		t.Fatalf("control: %d %s", code, out)
	}
	if code, out := ca(t, "issue-server", "--host", "127.0.0.1"); code == 0 || !strings.Contains(out, "already exists") {
		t.Fatalf("overwrite without --force: %d %s", code, out)
	}
	if code, out := ca(t, "issue-server", "--host", "127.0.0.1", "--force"); code != 0 {
		t.Fatalf("--force: %d %s", code, out)
	}
	t.Setenv("MINICLOUD_CA_KEY_FILE", "")
	if code, out := ca(t, "issue-server", "--host", "127.0.0.1", "--force"); code == 0 || !strings.Contains(out, "MINICLOUD_CA_KEY_FILE") {
		t.Fatalf("unset CA key setting: %d %s", code, out)
	}
	for _, args := range [][]string{nil, {"bogus"}, {"init", "extra"}} {
		if code, _ := ca(t, args...); code != 2 {
			t.Errorf("args %q: code %d, want 2", args, code)
		}
	}
}

// TestCA_ServerTLS_OffIsNil: off builds no TLS config and ignores the file settings; on checks them.
// (OD-38 C, an owner-CA server certificate: pki TestServerTLSConfig_OwnerCAServerCert.)
func TestCA_ServerTLS_OffIsNil(t *testing.T) {
	cfg, err := serverTLS(&config.CoordinatorConfig{AuthMode: config.AuthModeOff, TLSKeyFile: "/nonexistent"})
	if cfg != nil || err != nil {
		t.Fatalf("off: cfg %v err %v, want nil, nil (files ignored)", cfg, err)
	}
	if _, err := serverTLS(&config.CoordinatorConfig{AuthMode: config.AuthModeOn, TLSKeyFile: "/nonexistent"}); err == nil {
		t.Fatal("on with missing files started")
	}
}

// TestServe_TLSListener: the coordinator's own server (api.NewServer) behind serve() with on: a
// client with the CA gets /healthz over TLS 1.3; plain HTTP on that port gets 400 and no route runs.
func TestServe_TLSListener(t *testing.T) {
	caEnv(t)
	if code, out := ca(t, "init"); code != 0 {
		t.Fatal(out)
	}
	if code, out := ca(t, "issue-server", "--host", "127.0.0.1"); code != 0 {
		t.Fatal(out)
	}
	tlsCfg, err := serverTLS(onConfig())
	if err != nil {
		t.Fatal(err)
	}
	svc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	addr := os.Getenv("MINICLOUD_HTTP_ADDR")
	server := api.NewServer(addr, svc, api.WithLocalOnly(true))
	lns, err := listenAll([]string{addr}, tlsCfg, noLimits)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(lns[0]) }()
	t.Cleanup(func() {
		server.Shutdown(t.Context())
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("serve returned %v", err)
		}
	})

	rt, err := pki.ClientTransport("https://"+addr, os.Getenv("MINICLOUD_TLS_CLIENT_CA_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: rt, Timeout: 5 * time.Second}
	var resp *http.Response
	for i := 0; i < 50; i++ { // the listener starts in the goroutine
		if resp, err = c.Get("https://" + addr + "/healthz"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("TLS /healthz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.TLS == nil || resp.TLS.Version != 0x0304 {
		t.Fatalf("TLS /healthz: status %d tls %v", resp.StatusCode, resp.TLS)
	}

	plain, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(plain.Body)
	plain.Body.Close()
	if plain.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "HTTPS server") {
		t.Fatalf("plain HTTP: %d %q, want net/http's 400 for HTTP on an HTTPS port", plain.StatusCode, body)
	}
}
