package main

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
)

// TestCoordinator_IPv6_ListenAndConnect verifies binding MINICLOUD_HTTP_ADDR=[::1]:port via
// listenAll and completing real HTTP and TLS requests over ::1 (RISK-REGISTER-1 R-22).
func TestCoordinator_IPv6_ListenAndConnect(t *testing.T) {
	probe, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	port6 := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	addr6 := net.JoinHostPort("::1", itoa(port6))
	lns, err := listenAll([]string{addr6}, nil, noLimits)
	if err != nil {
		t.Fatalf("listenAll([%q]): %v", addr6, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(lns[0]) }()
	defer srv.Close()

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + addr6 + "/readyz")
	if err != nil {
		t.Fatalf("GET http://%s/readyz failed: %v", addr6, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET http://%s/readyz status=%d, want 200", addr6, resp.StatusCode)
	}

	// Dual list: IPv4 loopback + IPv6 loopback, both answering real HTTP requests.
	probe4, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe ipv4: %v", err)
	}
	port4 := probe4.Addr().(*net.TCPAddr).Port
	_ = probe4.Close()

	probe6b, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Fatalf("probe ipv6 second: %v", err)
	}
	port6b := probe6b.Addr().(*net.TCPAddr).Port
	_ = probe6b.Close()

	addr4 := net.JoinHostPort("127.0.0.1", itoa(port4))
	addr6b := net.JoinHostPort("::1", itoa(port6b))
	dualLns, err := listenAll([]string{addr4, addr6b}, nil, noLimits)
	if err != nil {
		t.Fatalf("listenAll dual (%s, %s): %v", addr4, addr6b, err)
	}
	dualSrv := &http.Server{Handler: mux}
	for _, ln := range dualLns {
		go func(l net.Listener) { _ = dualSrv.Serve(l) }(ln)
	}
	defer dualSrv.Close()

	for _, a := range []string{addr4, addr6b} {
		r, err := client.Get("http://" + a + "/readyz")
		if err != nil {
			t.Fatalf("dual GET http://%s/readyz failed: %v", a, err)
		}
		_ = r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("dual GET http://%s/readyz status=%d, want 200", a, r.StatusCode)
		}
	}

	// Real TLS connection on [::1] via pki.ClientTransport with a dead first IPv6 URL.
	now := time.Now()
	ca := pkitest.NewCA(t, now)
	caFile := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(caFile, ca.CertPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, err := pki.IssueServer(ca.CertPEM, ca.KeyPEM, []string{"::1"}, now)
	if err != nil {
		t.Fatalf("IssueServer: %v", err)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	tlsSrv := httptest.NewUnstartedServer(mux)
	tlsSrv.Listener, err = net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Fatalf("tcp6 tls listen: %v", err)
	}
	tlsSrv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	tlsSrv.StartTLS()
	defer tlsSrv.Close()

	urlList := "https://[::1]:1," + tlsSrv.URL
	rt, err := pki.ClientTransport(urlList, caFile)
	if err != nil {
		t.Fatalf("ClientTransport(%q): %v", urlList, err)
	}
	tlsResp, err := (&http.Client{Transport: rt, Timeout: 5 * time.Second}).Get(pki.FirstCoordinatorURL(urlList) + "/readyz")
	if err != nil {
		t.Fatalf("HTTPS IPv6 failover GET failed: %v", err)
	}
	_ = tlsResp.Body.Close()
	if tlsResp.StatusCode != http.StatusOK {
		t.Fatalf("HTTPS IPv6 failover status=%d, want 200", tlsResp.StatusCode)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
