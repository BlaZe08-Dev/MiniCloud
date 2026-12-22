package pki_test

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
)

const (
	foToken = "SECRET-TOKEN-ra6"
	foBody  = `{"payload":"SECRET-BODY-ra6"}`
)

// foBackend is a real TLS coordinator stand-in that counts what reached it.
type foBackend struct {
	srv         *httptest.Server
	hits        atomic.Int64 // HTTP requests that reached the handler
	auth        atomic.Int64 // of those, with an Authorization header
	clientCerts atomic.Int64 // TLS handshakes in which the client sent a certificate
	status      atomic.Int64 // answer; 0 means drop the connection after reading the request
}

func (b *foBackend) url() string { return b.srv.URL }

func newFoBackend(t *testing.T, certPEM, keyPEM []byte, h2 bool, status int) *foBackend {
	t.Helper()
	b := &foBackend{}
	b.status.Store(int64(status))
	b.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		b.hits.Add(1)
		if r.Header.Get("Authorization") != "" {
			b.auth.Add(1)
		}
		st := int(b.status.Load())
		if st == 0 {
			panic(http.ErrAbortHandler) // the request was read in full; the connection drops
		}
		w.WriteHeader(st)
	}))
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	b.srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequestClientCert,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) > 0 {
				b.clientCerts.Add(1)
			}
			return nil
		}}
	b.srv.EnableHTTP2 = h2
	b.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	b.srv.StartTLS()
	t.Cleanup(b.srv.Close)
	return b
}

// refusedURL is an https URL on a loopback port nothing listens on.
func refusedURL(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return "https://" + addr
}

// hangListener accepts and reads everything, and never answers.
type hangListener struct {
	ln  net.Listener
	mu  sync.Mutex
	raw bytes.Buffer
}

func newHangListener(t *testing.T) *hangListener {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &hangListener{ln: ln}
	var conns []net.Conn
	var cmu sync.Mutex
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			cmu.Lock()
			conns = append(conns, c)
			cmu.Unlock()
			go func() {
				buf := make([]byte, 4096)
				for {
					n, err := c.Read(buf)
					h.mu.Lock()
					h.raw.Write(buf[:n])
					h.mu.Unlock()
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		cmu.Lock()
		for _, c := range conns {
			c.Close()
		}
		cmu.Unlock()
	})
	return h
}

func (h *hangListener) url() string { return "https://" + h.ln.Addr().String() }

func (h *hangListener) bytes() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return bytes.Clone(h.raw.Bytes())
}

type foSetup struct {
	caFile     string
	good       [2][]byte // server certificate and key for 127.0.0.1 from the CA
	wrongCA    [2][]byte // for 127.0.0.1 from another CA
	wrongName  [2][]byte // from the CA, for another name only
	clientCert tls.Certificate
}

func newFoSetup(t *testing.T) *foSetup {
	t.Helper()
	now, dir := time.Now(), t.TempDir()
	ca, other := pkitest.NewCA(t, now), pkitest.NewCA(t, now)
	s := &foSetup{caFile: filepath.Join(dir, "ca.crt"), clientCert: ca.Client(t, now.Add(-time.Hour), now.Add(time.Hour))}
	if err := os.WriteFile(s.caFile, ca.CertPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	s.good[0], s.good[1] = ca.Server(t, now, "127.0.0.1")
	s.wrongCA[0], s.wrongCA[1] = other.Server(t, now, "127.0.0.1")
	s.wrongName[0], s.wrongName[1] = ca.Server(t, now, "coord.other.example")
	return s
}

// stacks are the two production client stacks: mc (bearer token over ClientTransport, job submit)
// and the worker (node certificate over NodeClientTransport, result commit).
var foStacks = []struct {
	name, path string
	build      func(t *testing.T, s *foSetup, list string) http.RoundTripper
}{
	{"mc submit", "/v1/jobs", func(t *testing.T, s *foSetup, list string) http.RoundTripper {
		rt, err := pki.ClientTransport(list, s.caFile)
		if err != nil {
			t.Fatal(err)
		}
		return pki.WithBearer(rt, foToken)
	}},
	{"worker result", "/v1/jobs/job_1/attempts/att_1/result", func(t *testing.T, s *foSetup, list string) http.RoundTripper {
		rt, err := pki.NodeClientTransport(list, s.caFile, &s.clientCert)
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}},
}

func foPost(rt http.RoundTripper, list, path string) (*http.Response, error) {
	c := &http.Client{Transport: rt, Timeout: 10 * time.Second}
	resp, err := c.Post(pki.FirstCoordinatorURL(list)+path, "application/json", strings.NewReader(foBody))
	if err == nil {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	return resp, err
}

func shortConnectLimit(t *testing.T, d time.Duration) {
	old := pki.ConnectAttemptLimit
	pki.ConnectAttemptLimit = d
	t.Cleanup(func() { pki.ConnectAttemptLimit = old })
}

// TestFailover_ParseCoordinatorURLs: one URL is kept as it is (http included); a list is trimmed,
// and empty entries, repeats and entries that are not plain https://host[:port] are refused.
func TestFailover_ParseCoordinatorURLs(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string // joined result, or "" when refused
		err  string
	}{
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080", ""},
		{" https://a:8443 ", "https://a:8443", ""},
		{"https://a:8443, https://b:8443 ,https://c", "https://a:8443,https://b:8443,https://c", ""},
		{"https://a:8443/,https://b:8443", "https://a:8443,https://b:8443", ""},
		{"https://a:8443,,https://b:8443", "", "entry 2 is empty"},
		{"https://a:8443,", "", "entry 2 is empty"},
		{"https://a:8443,https://A:8443", "", "repeats"},
		{"https://a:8443,http://b:8080", "", "must be https"},
		{"https://a:8443,https://b:8443/api", "", "must be https"},
		{"https://a:8443,https://u:p@b:8443", "", "must be https"},
		{"https://a:8443,https://b:8443?x=1", "", "must be https"},
		{"https://a:8443,b:8443", "", "must be https"},
	} {
		got, err := pki.ParseCoordinatorURLs(tc.in)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%q: err = %v, want %q", tc.in, err, tc.err)
			}
			if err != nil && strings.Contains(err.Error(), ":p@") {
				t.Errorf("%q: the error shows the password: %v", tc.in, err)
			}
			continue
		}
		if err != nil || strings.Join(got, ",") != tc.want {
			t.Errorf("%q: got %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	// ClientTransport refuses an invalid list the same way.
	if _, err := pki.ClientTransport("https://a:8443,http://b:8080", ""); err == nil || !strings.Contains(err.Error(), "must be https") {
		t.Errorf("ClientTransport with an http entry: %v", err)
	}
	if !pki.AllHTTPS("https://a, https://b") || pki.AllHTTPS("https://a,http://b") || pki.AllHTTPS("http://a") || pki.AllHTTPS("HTTPS://a") {
		t.Error("AllHTTPS must look at every entry")
	}
}

// TestFailover_MovesBeforeAnyRequestByte: URL 1 refuses, hangs, has a certificate from another CA,
// or a certificate for another name. Each request moves to URL 2 and succeeds there, and URL 1
// received no HTTP request, no token, no body and no client certificate. Both client stacks, over
// HTTP/1.1 and HTTP/2.
func TestFailover_MovesBeforeAnyRequestByte(t *testing.T) {
	shortConnectLimit(t, 300*time.Millisecond)
	s := newFoSetup(t)
	for _, h2 := range []bool{false, true} {
		for _, st := range foStacks {
			for _, kind := range []string{"refused", "hangs", "wrong CA", "wrong name"} {
				name := kind + "/" + st.name
				if h2 {
					name += "/h2"
				}
				t.Run(name, func(t *testing.T) {
					good := newFoBackend(t, s.good[0], s.good[1], h2, http.StatusCreated)
					var bad *foBackend
					var hang *hangListener
					var url1 string
					switch kind {
					case "refused":
						url1 = refusedURL(t)
					case "hangs":
						hang = newHangListener(t)
						url1 = hang.url()
					case "wrong CA":
						bad = newFoBackend(t, s.wrongCA[0], s.wrongCA[1], h2, http.StatusCreated)
						url1 = bad.url()
					case "wrong name":
						bad = newFoBackend(t, s.wrongName[0], s.wrongName[1], h2, http.StatusCreated)
						url1 = bad.url()
					}
					list := url1 + "," + good.url()
					start := time.Now()
					resp, err := foPost(st.build(t, s, list), list, st.path)
					if err != nil || resp.StatusCode != http.StatusCreated {
						t.Fatalf("resp %v err %v, want 201 from URL 2", resp, err)
					}
					if h2 && resp.ProtoMajor != 2 {
						t.Fatalf("proto %s, want HTTP/2", resp.Proto)
					}
					if d := time.Since(start); d > 3*time.Second {
						t.Fatalf("took %v; one dead URL must cost about ConnectAttemptLimit, not the caller's deadline", d)
					}
					if good.hits.Load() != 1 {
						t.Fatalf("URL 2 hits = %d, want 1", good.hits.Load())
					}
					if st.name == "mc submit" && good.auth.Load() != 1 {
						t.Fatal("control: URL 2 did not get the token")
					}
					if st.name == "worker result" && good.clientCerts.Load() == 0 {
						t.Fatal("control: URL 2 did not get the node certificate")
					}
					if bad != nil {
						if n := bad.hits.Load(); n != 0 {
							t.Fatalf("URL 1 (%s) received %d HTTP requests", kind, n)
						}
						if n := bad.clientCerts.Load(); n != 0 {
							t.Fatalf("URL 1 (%s) received the client certificate %d times", kind, n)
						}
					}
					if hang != nil {
						raw := hang.bytes()
						if len(raw) == 0 {
							t.Fatal("control: the hanging URL was never contacted")
						}
						for _, leak := range []string{foToken, "SECRET-BODY", "POST ", st.path} {
							if bytes.Contains(raw, []byte(leak)) {
								t.Fatalf("hanging URL 1 received %q", leak)
							}
						}
					}
				})
			}
		}
	}
}

// TestFailover_NoMoveAfterRequestSent: URL 1 answers 401 or 503, or drops the connection after it
// read the whole request. The answer or the error goes to the caller, URL 2 receives nothing, and
// the submit or the result commit arrived exactly once (at URL 1).
func TestFailover_NoMoveAfterRequestSent(t *testing.T) {
	s := newFoSetup(t)
	for _, h2 := range []bool{false, true} {
		for _, st := range foStacks {
			for _, status := range []int{http.StatusUnauthorized, http.StatusServiceUnavailable, 0} {
				name := map[int]string{401: "401", 503: "503", 0: "drop after request"}[status] + "/" + st.name
				if h2 {
					name += "/h2"
				}
				t.Run(name, func(t *testing.T) {
					one := newFoBackend(t, s.good[0], s.good[1], h2, status)
					two := newFoBackend(t, s.good[0], s.good[1], h2, http.StatusCreated)
					list := one.url() + "," + two.url()
					resp, err := foPost(st.build(t, s, list), list, st.path)
					if status == 0 {
						if err == nil {
							t.Fatalf("dropped connection: got HTTP %d, want an error", resp.StatusCode)
						}
					} else if err != nil || resp.StatusCode != status {
						t.Fatalf("resp %v err %v, want HTTP %d passed through", resp, err, status)
					}
					if n := one.hits.Load(); n != 1 {
						t.Fatalf("URL 1 received %d requests, want exactly 1", n)
					}
					if n := two.hits.Load(); n != 0 {
						t.Fatalf("URL 2 received %d requests after URL 1 got the request; it was sent twice", n)
					}
				})
			}
		}
	}
}

// foGate is a TCP front for a backend that can be taken down (closes every connection, new and live).
type foGate struct {
	ln      net.Listener
	up      atomic.Bool
	mu      sync.Mutex
	conns   map[net.Conn]bool
	backend string
}

func newFoGate(t *testing.T, backendURL string) *foGate {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &foGate{ln: ln, conns: map[net.Conn]bool{}, backend: strings.TrimPrefix(backendURL, "https://")}
	g.up.Store(true)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if !g.up.Load() {
				c.Close()
				continue
			}
			u, err := net.Dial("tcp", g.backend)
			if err != nil {
				c.Close()
				continue
			}
			g.mu.Lock()
			g.conns[c], g.conns[u] = true, true
			g.mu.Unlock()
			go func() { io.Copy(u, c); u.Close() }()
			go func() { io.Copy(c, u); c.Close() }()
		}
	}()
	t.Cleanup(func() { ln.Close(); g.setUp(false) })
	return g
}

func (g *foGate) url() string { return "https://" + g.ln.Addr().String() }

func (g *foGate) setUp(up bool) {
	g.up.Store(up)
	if up {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for c := range g.conns {
		c.Close()
	}
	g.conns = map[net.Conn]bool{}
}

// TestFailover_StaysOnLastGoodURL: after a switch the client stays on the URL that worked, even
// when an earlier URL is back; when that URL fails it tries the others in list order.
func TestFailover_StaysOnLastGoodURL(t *testing.T) {
	s := newFoSetup(t)
	var b [3]*foBackend
	var g [3]*foGate
	var urls []string
	for i := range b {
		b[i] = newFoBackend(t, s.good[0], s.good[1], false, http.StatusOK)
		g[i] = newFoGate(t, b[i].url())
		urls = append(urls, g[i].url())
	}
	list := strings.Join(urls, ",")
	rt, err := pki.ClientTransport(list, s.caFile)
	if err != nil {
		t.Fatal(err)
	}
	pki.UnwrapTransportForTest(rt).DisableKeepAlives = true // each request dials, so the gate decides
	step := func(what string, want int) {
		t.Helper()
		before := [3]int64{b[0].hits.Load(), b[1].hits.Load(), b[2].hits.Load()}
		if resp, err := foPost(rt, list, "/v1/workers/w1/heartbeat"); err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: resp %v err %v", what, resp, err)
		}
		for i := range b {
			d := b[i].hits.Load() - before[i]
			if (i == want) != (d == 1) || d > 1 {
				t.Fatalf("%s: URL %d got %d requests, want the request on URL %d only", what, i+1, d, want+1)
			}
		}
	}
	step("all up", 0)
	g[0].setUp(false)
	step("URL 1 down", 1)
	g[0].setUp(true)
	step("URL 1 back: stays on URL 2", 1)
	step("still on URL 2", 1)
	g[1].setUp(false)
	step("URL 2 down: tries URL 1 first", 0)
	g[0].setUp(false)
	step("URL 1 and 2 down", 2)
	g[0].setUp(true)
	g[1].setUp(true)
	g[2].setUp(false)
	step("URL 3 down: tries URL 1 before URL 2", 0)
}

// TestFailover_AllFailNamesEveryURL: when every URL fails, the error names each URL and why, and
// carries no token or body.
func TestFailover_AllFailNamesEveryURL(t *testing.T) {
	shortConnectLimit(t, 300*time.Millisecond)
	s := newFoSetup(t)
	refused := refusedURL(t)
	bad := newFoBackend(t, s.wrongCA[0], s.wrongCA[1], false, http.StatusCreated)
	hang := newHangListener(t)
	list := refused + "," + bad.url() + "," + hang.url()
	_, err := foPost(foStacks[0].build(t, s, list), list, "/v1/jobs")
	var all *pki.AllURLsFailedError
	if !errors.As(err, &all) || len(all.Errs) != 3 {
		t.Fatalf("err = %v, want an AllURLsFailedError with three entries", err)
	}
	msg := err.Error()
	for _, want := range []string{refused, "connection refused", bad.url(), "certificate", hang.url(), "no connection within"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error lacks %q: %s", want, msg)
		}
	}
	for _, leak := range []string{foToken, "SECRET-BODY"} {
		if strings.Contains(msg, leak) {
			t.Errorf("error carries %q", leak)
		}
	}
}
