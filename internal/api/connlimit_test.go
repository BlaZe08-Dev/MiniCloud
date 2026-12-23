package api_test

import (
	"bytes"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// remote makes the connections of a loopback listener seem to come from another address, set by
// from: loopback, where every test connects from, is always exempt from the limits.
type remote struct {
	net.Listener
	ip atomic.Pointer[net.TCPAddr]
}

func newRemote(l net.Listener, ip string) *remote {
	r := &remote{Listener: l}
	r.from(ip)
	return r
}

func (r *remote) from(ip string) { r.ip.Store(&net.TCPAddr{IP: net.ParseIP(ip), Port: 40000}) }

func (r *remote) Accept() (net.Conn, error) {
	c, err := r.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return remoteConn{c, r.ip.Load()}, nil
}

type remoteConn struct {
	net.Conn
	addr net.Addr
}

func (c remoteConn) RemoteAddr() net.Addr { return c.addr }

// limitedEnv is an mtlsEnv whose api.Server serves TLS over a ConnLimiter, as cmd/coordinator does.
type limitedEnv struct {
	*mtlsEnv
	src   *remote
	clock *authClock
	reg   *metrics.Registry
}

func newLimitedEnv(t *testing.T, lim api.ConnLimits) *limitedEnv {
	t.Helper()
	lim.IPv6Prefix, lim.TableMax = 64, 1000
	limiter := api.NewConnLimiter(lim)
	e := &limitedEnv{clock: &authClock{t: time.Now()}, reg: metrics.NewRegistry()}
	limiter.SetClock(e.clock.Now)
	e.mtlsEnv = newMTLSEnvServedBy(t, func(s *api.Server, tlsCfg *tls.Config) *httptest.Server {
		base, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		e.src = newRemote(base, "127.0.0.1")
		done := make(chan struct{})
		go func() { defer close(done); _ = s.Serve(tls.NewListener(limiter.Wrap(e.src), tlsCfg)) }()
		t.Cleanup(func() { _ = base.Close(); <-done })
		return &httptest.Server{URL: "https://" + base.Addr().String(), Config: &http.Server{}, Listener: base}
	}, api.WithMetrics(e.reg), api.WithConnLimiter(limiter))
	return e
}

func (e *limitedEnv) metric(series string) string {
	e.t.Helper()
	var b bytes.Buffer
	if _, err := e.reg.WriteTo(&b); err != nil {
		e.t.Fatal(err)
	}
	for l := range strings.Lines(b.String()) {
		if v, ok := strings.CutPrefix(l, series+" "); ok {
			return strings.TrimSpace(v)
		}
	}
	return "no series"
}

// refused reports whether a request on a new connection is closed without an answer.
func (e *limitedEnv) refused(cert *tls.Certificate, tok string) bool {
	e.t.Helper()
	_, err := e.try(cert, tok, "GET", "/v1/enroll/status", "")
	return err != nil
}

// refusedCert is an attempt that presents c and must be refused.
func (e *limitedEnv) refusedCert(c tls.Certificate) func() {
	return func() {
		e.t.Helper()
		if !e.refused(&c, "") {
			e.t.Error("the certificate was accepted")
		}
	}
}

var banLimits = api.ConnLimits{MaxConns: 100, MaxConnsPerAddress: 50, AuthFailuresBeforeBan: 3,
	AuthFailureWindow: time.Minute, AuthBanDuration: 5 * time.Minute,
	Exempt: []netip.Prefix{netip.MustParsePrefix("192.0.2.10/32")}}

// TestConnLimits_WhatCountsAsFailedAuthentication: each kind of refused credential of ADR-0028
// Section 18.4 bans the address after exactly the configured number. No credential at all, a request
// without permission and a success do not count.
func TestConnLimits_WhatCountsAsFailedAuthentication(t *testing.T) {
	unknown, _, _ := storage.NewAPIToken()
	unknownEnroll, _, _ := storage.NewEnrollToken()
	other := pkitest.NewCA(t, time.Now())
	otherCert := other.Client(t, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	expiredFrom, expiredTo := time.Now().Add(-4*time.Minute), time.Now().Add(-time.Minute) // inside the CA's validity

	for _, tc := range []struct {
		name  string
		bans  bool
		setup func(e *limitedEnv) func()
	}{
		{"unknown token", true, func(e *limitedEnv) func() {
			return func() { e.call(nil, unknown, "GET", "/v1/nodes", "") }
		}},
		{"malformed token", true, func(e *limitedEnv) func() {
			return func() { e.call(nil, "x", "GET", "/v1/nodes", "") }
		}},
		{"unknown enrollment token", true, func(e *limitedEnv) func() {
			_, csr, err := pki.NewNodeKey(nid(9))
			if err != nil {
				e.t.Fatal(err)
			}
			return func() { e.enrollWith(unknownEnroll, nid(9), csr) }
		}},
		{"revoked node certificate", true, func(e *limitedEnv) func() {
			n := e.approvedNode(nid(1))
			e.call(nil, e.admin, "POST", "/v1/admin/nodes/"+nid(1)+"/revoke", "")
			return func() { e.call(n.cert, "", "GET", "/v1/enroll/status", "") }
		}},
		{"certificate of another CA", true, func(e *limitedEnv) func() {
			return func() { e.refused(&otherCert, "") }
		}},
		{"expired certificate of our CA", false, func(e *limitedEnv) func() {
			return e.refusedCert(e.ca.Client(e.t, expiredFrom, expiredTo))
		}},
		// other has the same subject name as our CA; only the signature tells them apart.
		{"expired certificate of another CA", true, func(e *limitedEnv) func() {
			return e.refusedCert(other.Client(e.t, expiredFrom, expiredTo))
		}},
		{"expired certificate of another CA, sent with one of ours", true, func(e *limitedEnv) func() {
			c := other.Client(e.t, expiredFrom, expiredTo)
			c.Certificate = append(c.Certificate, e.ca.Client(e.t, expiredFrom, expiredTo).Certificate...)
			return e.refusedCert(c)
		}},
		{"expired server certificate of our CA", true, func(e *limitedEnv) func() {
			certPEM, keyPEM := e.ca.ServerValid(e.t, expiredFrom, expiredTo, "127.0.0.1")
			c, err := tls.X509KeyPair(certPEM, keyPEM)
			if err != nil {
				e.t.Fatal(err)
			}
			return e.refusedCert(c)
		}},
		{"certificate of our CA not valid yet", true, func(e *limitedEnv) func() {
			return e.refusedCert(e.ca.Client(e.t, time.Now().Add(time.Hour), time.Now().Add(2*time.Hour)))
		}},
		{"certificate without its key", true, func(e *limitedEnv) func() {
			c := *e.approvedNode(nid(1)).cert
			c.PrivateKey = otherCert.PrivateKey
			return func() { e.refused(&c, "") }
		}},
		{"no credential", false, func(e *limitedEnv) func() {
			return func() { e.call(nil, "", "GET", "/v1/nodes", "") }
		}},
		{"missing scope", false, func(e *limitedEnv) func() {
			tok := e.clientToken("narrow", storage.ScopeJobsRead)
			return func() { e.call(nil, tok, "GET", "/v1/nodes", "") }
		}},
		{"valid token", false, func(e *limitedEnv) func() {
			return func() { e.call(nil, e.admin, "GET", "/v1/nodes", "") }
		}},
		{"plain HTTP to the TLS port", false, func(e *limitedEnv) func() {
			return func() { _, _ = http.Get("http" + strings.TrimPrefix(e.srv.URL, "https") + "/healthz") }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newLimitedEnv(t, banLimits)
			attempt := tc.setup(e) // from loopback
			e.src.from("203.0.113.7")
			for range banLimits.AuthFailuresBeforeBan - 1 {
				attempt()
			}
			settle(e)
			if e.refused(nil, e.admin) {
				t.Fatal("banned one failure early")
			}
			attempt()
			if !tc.bans {
				for range 5 {
					attempt()
				}
				settle(e)
				if e.refused(nil, e.admin) {
					t.Fatal("banned, but this is not a failed authentication")
				}
				return
			}
			// A certificate refused in the handshake is counted just after the connection closes.
			waitFor(t, "the ban", func() bool { return e.refused(nil, e.admin) })
			if v := e.metric(`minicloud_address_limited_total{reason="banned"}`); v == "0" || v == "no series" {
				t.Errorf("limited{banned} = %s, want counted", v)
			}
			e.src.from("203.0.113.8")
			if e.refused(nil, e.admin) {
				t.Error("another address is banned too")
			}
		})
	}
}

// settle lets connection-close hooks of earlier requests run, for checks that nothing was counted.
func settle(*limitedEnv) { time.Sleep(20 * time.Millisecond) }

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within 5 s", what)
		}
	}
}

// TestConnLimits_WorkerBehindBannedAddress: a worker with a valid node certificate behind a banned
// address is closed at accept like anyone else there, keeps its identity, and works again when the
// ban ends. Behind an exempt address it is never affected, nor are the owner's tools on loopback.
func TestConnLimits_WorkerBehindBannedAddress(t *testing.T) {
	e := newLimitedEnv(t, banLimits)
	node := e.approvedNode(nid(1))
	register := func() (nresp, error) {
		return e.try(node.cert, "", "POST", "/v1/workers/register", regBody("w1", nid(1)))
	}
	e.src.from("203.0.113.7")
	if r, err := register(); err != nil || r.status >= 300 {
		t.Fatalf("before the ban: %+v %v", r, err)
	}
	for range banLimits.AuthFailuresBeforeBan {
		e.call(nil, "bad", "GET", "/v1/nodes", "") // another machine behind the same address
	}
	if r, err := register(); err == nil {
		t.Fatalf("worker behind the banned address was served: %+v", r)
	}
	for _, ip := range []string{"127.0.0.1", "192.0.2.10"} {
		e.src.from(ip)
		for range 2 * banLimits.AuthFailuresBeforeBan {
			e.call(nil, "bad", "GET", "/v1/nodes", "")
		}
		if r, err := register(); err != nil || r.status >= 300 {
			t.Fatalf("worker on exempt %s after failures there: %+v %v", ip, r, err)
		}
		if e.refused(nil, e.admin) {
			t.Fatalf("admin on exempt %s is locked out", ip)
		}
	}
	e.src.from("203.0.113.7")
	e.clock.Advance(banLimits.AuthBanDuration)
	if r, err := register(); err != nil || r.status >= 300 {
		t.Fatalf("after the ban ended: %+v %v", r, err)
	}
}

// TestConnLimits_SilentPeerFreesItsSlot: a peer that connects and sends nothing, or stops in the
// middle of its TLS handshake, counts for its address, and the server closes it within its header
// timeout, so it cannot hold the slot.
func TestConnLimits_SilentPeerFreesItsSlot(t *testing.T) {
	for name, send := range map[string][]byte{"nothing sent": nil, "half a ClientHello": {0x16, 0x03, 0x01, 0x02, 0x00, 0x01}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel() // each case waits for the 2 s timeout
			lim := banLimits
			lim.MaxConnsPerAddress = 1
			e := newLimitedEnv(t, lim)
			e.src.from("203.0.113.7")
			c, err := net.Dial("tcp", strings.TrimPrefix(e.srv.URL, "https://"))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_, _ = c.Write(send)
			waitFor(t, "a refusal while the silent peer waits", func() bool { return e.refused(nil, "") })
			start := time.Now()
			_ = c.SetReadDeadline(start.Add(4 * time.Second)) // the limit is api.DefaultReadHeaderTimeout, 2 s
			if _, err := io.Copy(io.Discard, c); err != nil && os.IsTimeout(err) {
				t.Fatalf("the silent connection is still open after %v", time.Since(start))
			}
			waitFor(t, "the free slot", func() bool { return !e.refused(nil, "") })
		})
	}
}

// TestConnLimits_NoSecretLogged: no limit log line holds a token, a path or a request detail.
func TestConnLimits_NoSecretLogged(t *testing.T) {
	var (
		buf bytes.Buffer
		mu  sync.Mutex
	)
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(lockedWriter{&buf, &mu}, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	e := newLimitedEnv(t, banLimits)
	raw, _, _ := storage.NewAPIToken()
	e.src.from("203.0.113.7")
	for range banLimits.AuthFailuresBeforeBan {
		e.call(nil, raw, "GET", "/v1/jobs/secret-path", "")
	}
	if !e.refused(nil, raw) {
		t.Fatal("not banned")
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(buf.String(), `"address":"203.0.113.7","reason":"banned"`) {
		t.Fatalf("no limit line; the scan would prove nothing:\n%s", buf.String())
	}
	if hits := scanForTokens(buf.String(), raw, "secret-path"); len(hits) > 0 {
		t.Fatalf("in the log: %v\n%s", hits, buf.String())
	}
	var scrape bytes.Buffer
	if _, err := e.reg.WriteTo(&scrape); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(scrape.String(), "203.0.113") {
		t.Fatal("an address is in /metrics")
	}
}
