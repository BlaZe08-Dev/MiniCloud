package pki_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

type connKey struct{}

// staleBackend answers the first request on each connection and closes the connection (no answer)
// when a second request arrives on it, so every reuse of an idle connection finds it dead.
type staleBackend struct {
	srv          *httptest.Server
	mu           sync.Mutex
	perConn      map[net.Conn]int
	gets, posts  atomic.Int64 // requests received, answered or not
	connsHandled atomic.Int64
}

func newStaleBackend(t *testing.T, s *foSetup, h2 bool) *staleBackend {
	t.Helper()
	b := &staleBackend{perConn: map[net.Conn]int{}}
	b.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.Method == http.MethodPost {
			b.posts.Add(1)
		} else {
			b.gets.Add(1)
		}
		c := r.Context().Value(connKey{}).(net.Conn)
		b.mu.Lock()
		b.perConn[c]++
		n := b.perConn[c]
		b.mu.Unlock()
		if n == 1 {
			b.connsHandled.Add(1)
		}
		if n >= 2 {
			c.Close()
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	b.srv.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, connKey{}, c) }
	cert, err := tls.X509KeyPair(s.good[0], s.good[1])
	if err != nil {
		t.Fatal(err)
	}
	b.srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequestClientCert}
	b.srv.EnableHTTP2 = h2
	b.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	b.srv.StartTLS()
	t.Cleanup(b.srv.Close)
	return b
}

// TestFailover_StaleReusedConnection (V3-5h2-fix1 K1): with a list, a dead reused connection behaves
// exactly as with one URL. net/http's own retry of a replayable GET on a fresh connection (a second
// GotConn) succeeds, a non-replayable POST (submit, result commit) is received the same number of
// times as with one URL, and URL 2 receives nothing. Both stacks, HTTP/1.1 and HTTP/2.
func TestFailover_StaleReusedConnection(t *testing.T) {
	s := newFoSetup(t)
	for _, h2 := range []bool{false, true} {
		for _, st := range foStacks {
			name := st.name
			if h2 {
				name += "/h2"
			}
			t.Run(name, func(t *testing.T) {
				run := func(withList bool) (outcomes []string, gets, posts int64) {
					b := newStaleBackend(t, s, h2)
					other := newFoBackend(t, s.good[0], s.good[1], h2, http.StatusOK)
					list := b.srv.URL
					if withList {
						list += "," + other.url()
					}
					c := &http.Client{Transport: st.build(t, s, list), Timeout: 10 * time.Second}
					base := pki.FirstCoordinatorURL(list)
					for i := 0; i < 8; i++ {
						var resp *http.Response
						var err error
						if i < 4 {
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
					if n := other.hits.Load(); n != 0 {
						t.Fatalf("URL 2 received %d requests while URL 1 was up", n)
					}
					if b.connsHandled.Load() < 2 {
						t.Fatalf("control: only %d connections, so no connection was ever reused dead", b.connsHandled.Load())
					}
					return outcomes, b.gets.Load(), b.posts.Load()
				}
				one, g1, p1 := run(false)
				list, g2, p2 := run(true)
				t.Logf("one URL: %v (GET received %d, POST received %d); list: %v (GET %d, POST %d)", one, g1, p1, list, g2, p2)
				if strings.Join(one, ",") != strings.Join(list, ",") {
					t.Fatalf("outcomes differ: one URL %v, list %v", one, list)
				}
				if p1 != p2 || p2 != 4 {
					t.Fatalf("POST received %d times with one URL and %d with a list; want 4 and 4 (each sent once)", p1, p2)
				}
				if !h2 && strings.Join(one[:4], ",") != "200,200,200,200" {
					t.Fatalf("control: GETs with one URL = %v; the HTTP/1 retry on a fresh connection did not run", one[:4])
				}
			})
		}
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// spyConn stands for a shared HTTP/2 connection; only Close is ever called on it.
type spyConn struct {
	net.Conn
	closed atomic.Bool
}

func (c *spyConn) Close() error { c.closed.Store(true); return nil }

// TestFailover_LimitPassesAsConnHandedOver (V3-5h2-fix1 K2): the connection limit passes, then the
// transport hands over a (shared HTTP/2) connection anyway. net/http may still write the request on
// it, so the connection is not closed (other requests on it go on), and the attempt counts as sent:
// its error goes to the caller and URL 2 is not tried. Deterministic: a stand-in transport calls
// GotConn after the limit.
func TestFailover_LimitPassesAsConnHandedOver(t *testing.T) {
	shortConnectLimit(t, 50*time.Millisecond)
	s := newFoSetup(t)
	list := refusedURL(t) + "," + refusedURL(t)
	rt, err := pki.ClientTransport(list, s.caFile)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	spy := &spyConn{}
	rt = pki.WrapAttempts(rt, func(http.RoundTripper) http.RoundTripper {
		return rtFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			time.Sleep(200 * time.Millisecond) // the limit passes while connecting
			httptrace.ContextClientTrace(r.Context()).GotConn(httptrace.GotConnInfo{Conn: spy, Reused: true})
			return nil, r.Context().Err() // the request may have been written before the cancel was seen
		})
	})
	_, err = (&http.Client{Transport: rt, Timeout: 5 * time.Second}).Post(pki.FirstCoordinatorURL(list)+"/v1/jobs", "application/json", strings.NewReader(foBody))
	if err == nil {
		t.Fatal("want the attempt's error")
	}
	if spy.closed.Load() {
		t.Fatal("the handed-over connection was closed; on HTTP/2 that cuts every other request on it")
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d attempts; the request may have been written to URL 1, so URL 2 must not be tried", n)
	}
}

// connectProxy is a minimal HTTP CONNECT proxy that counts tunnels it was asked for.
func connectProxy(t *testing.T) (*url.URL, *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var n atomic.Int64
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil || req.Method != http.MethodConnect {
					return
				}
				n.Add(1)
				u, err := net.DialTimeout("tcp", req.Host, 2*time.Second)
				if err != nil {
					io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
					return
				}
				defer u.Close()
				io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
				go func() { io.Copy(u, br); u.Close() }()
				io.Copy(c, u)
			}()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return &url.URL{Scheme: "http", Host: ln.Addr().String()}, &n
}

// TestFailover_ThroughConnectProxy (V3-5h2-fix1): through an HTTP CONNECT proxy (the case the
// design was chosen for), URL 1 dead or with a foreign certificate moves to URL 2 and URL 1 gets
// nothing; with the proxy itself down every URL fails and the error names both. Both stacks.
func TestFailover_ThroughConnectProxy(t *testing.T) {
	shortConnectLimit(t, time.Second)
	s := newFoSetup(t)
	build := func(t *testing.T, stack, list string, proxy *url.URL) http.RoundTripper {
		var rt http.RoundTripper
		var err error
		if stack == "mc submit" {
			rt, err = pki.ClientTransport(list, s.caFile)
		} else {
			rt, err = pki.NodeClientTransport(list, s.caFile, &s.clientCert)
		}
		if err != nil {
			t.Fatal(err)
		}
		pki.UnwrapTransportForTest(rt).Proxy = http.ProxyURL(proxy)
		if stack == "mc submit" {
			rt = pki.WithBearer(rt, foToken)
		}
		return rt
	}
	for _, st := range foStacks {
		for _, kind := range []string{"URL 1 dead", "URL 1 wrong CA", "proxy down"} {
			t.Run(kind+"/"+st.name, func(t *testing.T) {
				proxy, tunnels := connectProxy(t)
				good := newFoBackend(t, s.good[0], s.good[1], false, http.StatusCreated)
				var bad *foBackend
				url1 := refusedURL(t)
				if kind == "URL 1 wrong CA" {
					bad = newFoBackend(t, s.wrongCA[0], s.wrongCA[1], false, http.StatusCreated)
					url1 = bad.url()
				}
				if kind == "proxy down" {
					proxy = &url.URL{Scheme: "http", Host: strings.TrimPrefix(refusedURL(t), "https://")}
				}
				list := url1 + "," + good.url()
				resp, err := foPost(build(t, st.name, list, proxy), list, st.path)
				if kind == "proxy down" {
					var all *pki.AllURLsFailedError
					if !errors.As(err, &all) || len(all.Errs) != 2 || !strings.Contains(err.Error(), url1) || !strings.Contains(err.Error(), good.url()) {
						t.Fatalf("err = %v, want both URLs named", err)
					}
					if good.hits.Load() != 0 {
						t.Fatal("URL 2 reached with the proxy down")
					}
					return
				}
				if err != nil || resp.StatusCode != http.StatusCreated || good.hits.Load() != 1 {
					t.Fatalf("resp %v err %v hits %d, want 201 from URL 2", resp, err, good.hits.Load())
				}
				if tunnels.Load() != 2 {
					t.Fatalf("proxy tunnels = %d, want 2 (one per URL): the proxy was bypassed", tunnels.Load())
				}
				if bad != nil && (bad.hits.Load() != 0 || bad.clientCerts.Load() != 0) {
					t.Fatalf("URL 1 got %d requests and %d client certificates", bad.hits.Load(), bad.clientCerts.Load())
				}
			})
		}
	}
}
