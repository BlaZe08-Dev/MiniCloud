package pki_test

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
)

// TestFailover_Audit_ConnDiesDuringWrite (audit item 1): if the connection dies while the request
// body is being written (after GotConn), failover must NOT move to URL 2; the error goes to the
// caller and URL 2 receives 0 requests.
func TestFailover_Audit_ConnDiesDuringWrite(t *testing.T) {
	s := newFoSetup(t)
	for _, h2 := range []bool{false, true} {
		for _, st := range foStacks {
			name := st.name
			if h2 {
				name += "/h2"
			}
			t.Run(name, func(t *testing.T) {
				var url1Hits atomic.Int64
				b1 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					url1Hits.Add(1)
					// Read only 4 bytes of the body then abort the connection mid-write.
					buf := make([]byte, 4)
					_, _ = r.Body.Read(buf)
					panic(http.ErrAbortHandler)
				}))
				cert, err := tls.X509KeyPair(s.good[0], s.good[1])
				if err != nil {
					t.Fatal(err)
				}
				b1.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequestClientCert}
				b1.EnableHTTP2 = h2
				b1.Config.ErrorLog = log.New(io.Discard, "", 0)
				b1.StartTLS()
				t.Cleanup(b1.Close)

				b2 := newFoBackend(t, s.good[0], s.good[1], h2, http.StatusCreated)
				list := b1.URL + "," + b2.url()

				// Large body so writing it takes multiple chunks / triggers the mid-write abort.
				bigBody := strings.Repeat(`{"x":"secret"}`, 4096)
				c := &http.Client{Transport: st.build(t, s, list), Timeout: 10 * time.Second}
				resp, err := c.Post(pki.FirstCoordinatorURL(list)+st.path, "application/json", strings.NewReader(bigBody))
				if err == nil {
					resp.Body.Close()
					t.Fatalf("got HTTP %d, want error when connection died during write", resp.StatusCode)
				}
				if b2.hits.Load() != 0 {
					t.Fatalf("URL 2 received %d requests after URL 1 died during write; must be 0", b2.hits.Load())
				}
			})
		}
	}
}

// TestFailover_Audit_HTTP2GoAway (audit item 1): on HTTP/2, when URL 1 closes gracefully (sending
// GOAWAY) after the first request, a list behaves like a single URL: a non-replayable POST (submit,
// result commit) is never sent to URL 2 or received twice.
func TestFailover_Audit_HTTP2GoAway(t *testing.T) {
	s := newFoSetup(t)
	for _, st := range foStacks {
		t.Run(st.name, func(t *testing.T) {
			run := func(withList bool) (outcomes []string, posts int64) {
				var reqCount atomic.Int64
				var b1 *httptest.Server
				b1 = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					io.Copy(io.Discard, r.Body)
					n := reqCount.Add(1)
					if r.Method == http.MethodPost {
						posts++
					}
					w.WriteHeader(http.StatusOK)
					// Trigger graceful HTTP/2 GOAWAY after the 2nd request by closing idle/active server
					// in a background goroutine on the 3rd request, or CloseClientConnections.
					if n == 2 {
						go b1.CloseClientConnections()
					}
				}))
				cert, err := tls.X509KeyPair(s.good[0], s.good[1])
				if err != nil {
					t.Fatal(err)
				}
				b1.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequestClientCert}
				b1.EnableHTTP2 = true
				b1.Config.ErrorLog = log.New(io.Discard, "", 0)
				b1.StartTLS()
				t.Cleanup(b1.Close)

				b2 := newFoBackend(t, s.good[0], s.good[1], true, http.StatusOK)
				list := b1.URL
				if withList {
					list += "," + b2.url()
				}
				c := &http.Client{Transport: st.build(t, s, list), Timeout: 10 * time.Second}
				base := pki.FirstCoordinatorURL(list)
				for i := 0; i < 4; i++ {
					var resp *http.Response
					var err error
					if i == 0 {
						resp, err = c.Get(base + "/v1/workers")
					} else {
						resp, err = c.Post(base+st.path, "application/json", strings.NewReader(foBody))
					}
					if err != nil {
						outcomes = append(outcomes, "error")
						continue
					}
					io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
					outcomes = append(outcomes, resp.Status[:3])
				}
				if b2.hits.Load() != 0 {
					t.Fatalf("URL 2 received %d requests; must be 0", b2.hits.Load())
				}
				return outcomes, posts
			}
			one, p1 := run(false)
			list, p2 := run(true)
			t.Logf("one URL: %v (POST %d); list: %v (POST %d)", one, p1, list, p2)
			if p1 != p2 {
				t.Fatalf("POST count differs: one URL %d, list %d", p1, p2)
			}
		})
	}
}

// TestFailover_Audit_ExpiredServerCert (audit item 2): an expired server certificate (signed by the
// right CA, for 127.0.0.1) on URL 1 causes failover to URL 2 on both stacks and both HTTP versions,
// and URL 1 receives no HTTP request, no token and no client certificate.
func TestFailover_Audit_ExpiredServerCert(t *testing.T) {
	now, dir := time.Now(), t.TempDir()
	ca := pkitest.NewCA(t, now)
	caFile := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(caFile, ca.CertPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	goodCert, goodKey := ca.Server(t, now, "127.0.0.1")
	expCert, expKey := ca.ServerValid(t, now.Add(-2*time.Hour), now.Add(-time.Hour), "127.0.0.1")
	s := &foSetup{
		caFile:     caFile,
		good:       [2][]byte{goodCert, goodKey},
		clientCert: ca.Client(t, now.Add(-time.Hour), now.Add(time.Hour)),
	}

	for _, h2 := range []bool{false, true} {
		for _, st := range foStacks {
			name := st.name
			if h2 {
				name += "/h2"
			}
			t.Run(name, func(t *testing.T) {
				bad := newFoBackend(t, expCert, expKey, h2, http.StatusCreated)
				good := newFoBackend(t, s.good[0], s.good[1], h2, http.StatusCreated)
				list := bad.url() + "," + good.url()
				resp, err := foPost(st.build(t, s, list), list, st.path)
				if err != nil || resp.StatusCode != http.StatusCreated {
					t.Fatalf("resp %v err %v, want 201 from URL 2", resp, err)
				}
				if good.hits.Load() != 1 {
					t.Fatalf("URL 2 hits = %d, want 1", good.hits.Load())
				}
				if bad.hits.Load() != 0 || bad.auth.Load() != 0 || bad.clientCerts.Load() != 0 {
					t.Fatalf("expired URL 1 got hits=%d auth=%d clientCerts=%d; want all 0",
						bad.hits.Load(), bad.auth.Load(), bad.clientCerts.Load())
				}
			})
		}
	}
}

// TestFailover_Audit_ConcurrentHangAndCancelNoLeaks (audit item 3):
// 1. 20 concurrent requests while URL 1 hangs all succeed via URL 2.
// 2. A request cancelled by its caller while URL 1 hangs returns promptly without touching URL 2.
// 3. Goroutines do not leak after CloseIdleConnections.
func TestFailover_Audit_ConcurrentHangAndCancelNoLeaks(t *testing.T) {
	shortConnectLimit(t, 200*time.Millisecond)
	s := newFoSetup(t)
	baseGoroutines := runtime.NumGoroutine()

	t.Run("workload", func(t *testing.T) {
		hang := newHangListener(t)
		good := newFoBackend(t, s.good[0], s.good[1], false, http.StatusOK)
		list := hang.url() + "," + good.url()

		rt, err := pki.ClientTransport(list, s.caFile)
		if err != nil {
			t.Fatal(err)
		}
		rt = pki.WithBearer(rt, foToken)
		c := &http.Client{Transport: rt, Timeout: 5 * time.Second}
		defer c.CloseIdleConnections()

		const n = 20
		var wg sync.WaitGroup
		errs := make(chan error, n)
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				resp, err := c.Post(pki.FirstCoordinatorURL(list)+"/v1/jobs", "application/json", strings.NewReader(foBody))
				if err != nil {
					errs <- err
					return
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					errs <- errors.New(resp.Status)
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent request failed: %v", err)
		}
		if good.hits.Load() != n {
			t.Fatalf("URL 2 hits = %d, want %d", good.hits.Load(), n)
		}

		// Now test caller cancellation while URL 1 hangs (use a fresh client so cur=0).
		hang2 := newHangListener(t)
		good2 := newFoBackend(t, s.good[0], s.good[1], false, http.StatusOK)
		list2 := hang2.url() + "," + good2.url()
		rt2, err := pki.ClientTransport(list2, s.caFile)
		if err != nil {
			t.Fatal(err)
		}
		c2 := &http.Client{Transport: pki.WithBearer(rt2, foToken), Timeout: 5 * time.Second}
		defer c2.CloseIdleConnections()
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, pki.FirstCoordinatorURL(list2)+"/v1/jobs", strings.NewReader(foBody))
		_, err = c2.Do(req)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cancelled request err = %v, want context.DeadlineExceeded", err)
		}
		if good2.hits.Load() != 0 {
			t.Fatalf("URL 2 hits = %d after caller cancelled, want 0", good2.hits.Load())
		}
	})

	// Allow net/http read/write loops and test listeners to exit after subtest cleanup.
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > baseGoroutines+4 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if g := runtime.NumGoroutine(); g > baseGoroutines+4 {
		t.Fatalf("goroutine leak: before=%d after=%d", baseGoroutines, g)
	}
}

// TestFailover_Audit_HTTPSChecks (audit item 6): upper case, spaces, and IPv6 host.
func TestFailover_Audit_HTTPSChecks(t *testing.T) {
	// Upper case in list: ParseCoordinatorURLs normalizes scheme to https://.
	got, err := pki.ParseCoordinatorURLs(" HTTPS://a:8443 , https://b:8443 ")
	if err != nil || strings.Join(got, ",") != "https://a:8443,https://b:8443" {
		t.Fatalf("upper case + spaces in list: got %v, %v", got, err)
	}

	// IPv6 host in list.
	got, err = pki.ParseCoordinatorURLs("https://[::1]:8443, https://[2001:db8::1]:8443")
	if err != nil || strings.Join(got, ",") != "https://[::1]:8443,https://[2001:db8::1]:8443" {
		t.Fatalf("IPv6 list: got %v, %v", got, err)
	}
	if !pki.AllHTTPS("https://[::1]:8443, https://[2001:db8::1]:8443") {
		t.Fatal("AllHTTPS must accept IPv6 https URLs")
	}

	// Real IPv6 listener if available on loopback.
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err == nil {
		ln.Close()
		now := time.Now()
		ca := pkitest.NewCA(t, now)
		caFile := filepath.Join(t.TempDir(), "ca6.crt")
		if err := os.WriteFile(caFile, ca.CertPEM, 0o644); err != nil {
			t.Fatal(err)
		}
		c6, k6 := ca.Server(t, now, "::1")
		cert6, _ := tls.X509KeyPair(c6, k6)
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		srv.Listener, _ = net.Listen("tcp6", "[::1]:0")
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert6}}
		srv.StartTLS()
		defer srv.Close()

		list := "https://[::1]:1," + srv.URL
		rt, err := pki.ClientTransport(list, caFile)
		if err != nil {
			t.Fatalf("ClientTransport IPv6: %v", err)
		}
		resp, err := (&http.Client{Transport: pki.WithBearer(rt, foToken), Timeout: 5 * time.Second}).Get(pki.FirstCoordinatorURL(list) + "/v1/workers")
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("IPv6 failover resp=%v err=%v", resp, err)
		}
		resp.Body.Close()
	}
}

// TestFailover_Audit_DefaultPortDuplicate (audit item 6 finding, fixed in V3-5h2-fix2):
// https://a and https://a:443 are the same address and must be refused as a duplicate entry;
// different ports (https://a and https://a:8443) are accepted as written; empty ports are refused.
func TestFailover_Audit_DefaultPortDuplicate(t *testing.T) {
	for _, dup := range []string{
		"https://a,https://a:443",
		"https://a:443,https://a",
		"https://[::1],https://[::1]:443",
		"https://[::1]:443,https://[::1]",
	} {
		if _, err := pki.ParseCoordinatorURLs(dup); err == nil {
			t.Errorf("ParseCoordinatorURLs(%q) succeeded, want duplicate refusal", dup)
		}
	}
	for _, emptyPort := range []string{
		"https://a:,https://b",
		"https://[::1]:,https://b",
	} {
		if _, err := pki.ParseCoordinatorURLs(emptyPort); err == nil {
			t.Errorf("ParseCoordinatorURLs(%q) succeeded, want empty port refusal", emptyPort)
		}
	}
	got, err := pki.ParseCoordinatorURLs("https://a,https://a:8443")
	if err != nil {
		t.Fatalf("ParseCoordinatorURLs(\"https://a,https://a:8443\"): %v", err)
	}
	if len(got) != 2 || got[0] != "https://a" || got[1] != "https://a:8443" {
		t.Fatalf("got %v, want [https://a https://a:8443]", got)
	}
	got6, err := pki.ParseCoordinatorURLs("https://[::1],https://[::1]:8443")
	if err != nil {
		t.Fatalf("ParseCoordinatorURLs(\"https://[::1],https://[::1]:8443\"): %v", err)
	}
	if len(got6) != 2 || got6[0] != "https://[::1]" || got6[1] != "https://[::1]:8443" {
		t.Fatalf("got %v, want [https://[::1] https://[::1]:8443]", got6)
	}
}
