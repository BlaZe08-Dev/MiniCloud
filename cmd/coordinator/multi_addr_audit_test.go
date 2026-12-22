package main

import (
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// serveBoth serves addrs with one shared cap and returns a client with no keep-alive.
func serveBoth(t *testing.T, addrs []string, maxConns int) {
	t.Helper()
	svc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	server := api.NewServer(addrs[0], svc, api.WithLocalOnly(true))
	lns, err := listenAll(addrs, nil, maxConns)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, ln := range lns {
		wg.Go(func() { _ = server.Serve(ln) })
	}
	t.Cleanup(func() { _ = server.Shutdown(t.Context()); wg.Wait() })
}

func auditGet(addr string, timeout time.Duration) error {
	c := &http.Client{Timeout: timeout, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := c.Get("http://" + addr + "/healthz")
	if err == nil {
		resp.Body.Close()
	}
	return err
}

// TestAuditMultiAddr_IdleAddressCannotLockOutAnother (V3-5h1-audit F2): with MaxConns 1 and two
// addresses, an idle address must not hold the only slot. Requests alternate between the addresses,
// one at a time; each must be served. With the slot taken before Accept, the listener that holds it
// while idle locks the other address out until it serves a connection itself, so some request here
// waits forever (probability that all 12 pass by luck under that bug: 2^-11).
func TestAuditMultiAddr_IdleAddressCannotLockOutAnother(t *testing.T) {
	a, b := freeAddr(t), freeAddr(t)
	serveBoth(t, []string{a, b}, 1)
	for i := range 12 {
		addr := []string{a, b}[i%2]
		if err := auditGet(addr, 2*time.Second); err != nil {
			t.Fatalf("request %d to %s (one at a time, MaxConns 1): %v", i+1, addr, err)
		}
	}
}

// TestAuditMultiAddr_CapIsSharedNotSplit (F2): MaxConns 2 with two addresses means two concurrent
// connections in all, wherever they arrive: while one connection on address a is held open (half a request), a second
// one on a is served although address b is idle. Ten fresh servers; every trial must pass.
func TestAuditMultiAddr_CapIsSharedNotSplit(t *testing.T) {
	failed := 0
	for range 10 {
		a, b := freeAddr(t), freeAddr(t)
		serveBoth(t, []string{a, b}, 2)
		time.Sleep(20 * time.Millisecond) // let both Accept loops start (their order is what the bug depended on)
		held, err := net.DialTimeout("tcp", a, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		held.Write([]byte("GET /healthz HTTP/1.1\r\n")) // half a request: the connection stays active and holds a slot
		if err := auditGet(a, 500*time.Millisecond); err != nil {
			failed++
		}
		held.Close()
	}
	if failed > 0 {
		t.Fatalf("%d of 10 trials: a second concurrent connection on one address was not served (MaxConns 2, other address idle)", failed)
	}
}

// failingListener blocks in Accept until fail is closed (then a permanent error) or Close is called.
type failingListener struct {
	net.Listener
	fail, closed chan struct{}
	once         sync.Once
}

func (l *failingListener) Accept() (net.Conn, error) {
	select {
	case <-l.fail:
		return nil, errors.New("listener broke")
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *failingListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

// TestAuditServeUntilStopped_ListenerFailureStopsWithinGrace (V3-5h1-audit F1): one listener fails
// while a request on another is still running. The coordinator must stop within the shutdown limit
// and report the failure (exit status 1, so systemd restarts it), not wait for the request forever.
// Control: a signal stops it within the same limit too.
func TestAuditServeUntilStopped_ListenerFailureStopsWithinGrace(t *testing.T) {
	for _, viaSignal := range []bool{false, true} {
		release := make(chan struct{})
		inHandler := make(chan struct{}, 1)
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			inHandler <- struct{}{}
			<-release // a request stuck in the handler
		})}
		good, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		badLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		bad := &failingListener{Listener: badLn, fail: make(chan struct{}), closed: make(chan struct{})}
		sig := make(chan os.Signal, 1)
		done := make(chan error, 1)
		go func() { done <- serveUntilStopped(srv, []net.Listener{good, bad}, sig, 300*time.Millisecond) }()

		go http.Get("http://" + good.Addr().String() + "/stuck")
		select {
		case <-inHandler:
		case <-time.After(5 * time.Second):
			t.Fatal("the request never reached the handler")
		}
		start := time.Now()
		if viaSignal {
			sig <- syscall.SIGTERM
		} else {
			close(bad.fail)
		}
		select {
		case err := <-done:
			if d := time.Since(start); d > 2*time.Second {
				t.Fatalf("stopped after %v, want about the 300 ms limit", d)
			}
			if err == nil {
				t.Fatalf("viaSignal=%v: nil error; a broken listener or a cut-short shutdown must exit 1", viaSignal)
			}
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatalf("viaSignal=%v: still running 5 s after the trigger with a 300 ms limit (hangs on the open request)", viaSignal)
		}
		close(release)
		badLn.Close()
	}
}

// TestAuditListenAll_BindCases (V3-5h1-audit item 3): IPv6 loopback binds; a wildcard plus a
// specific address on the same port, and one address written two ways, are refused at bind with an
// error naming the second entry, and the first listener is released. The text parser does not catch
// the last two (they are different strings); startup still fails, so nothing is silently skipped.
func TestAuditListenAll_BindCases(t *testing.T) {
	port := func() string { _, p, _ := net.SplitHostPort(freeAddr(t)); return p }
	if lns, err := listenAll([]string{"127.0.0.1:" + port(), "[::1]:" + port()}, nil, 2); err != nil {
		t.Logf("IPv6 loopback not available here: %v", err)
	} else {
		for _, l := range lns {
			l.Close()
		}
	}
	for _, tc := range []struct{ name, first, second string }{
		{"wildcard then specific", "0.0.0.0", "127.0.0.1"},
		{"IPv6 wildcard then IPv4", "[::]", "127.0.0.1"},
		{"localhost then 127.0.0.1", "localhost", "127.0.0.1"},
		{"v4-mapped then 127.0.0.1", "[::ffff:127.0.0.1]", "127.0.0.1"},
	} {
		p := port()
		a1, a2 := tc.first+":"+p, tc.second+":"+p
		lns, err := listenAll([]string{a1, a2}, nil, 2)
		if err == nil {
			for _, l := range lns {
				l.Close()
			}
			t.Errorf("%s: %s and %s both bound", tc.name, a1, a2)
			continue
		}
		if !strings.Contains(err.Error(), a2) {
			t.Errorf("%s: err %v does not name %s", tc.name, err, a2)
		}
		t.Logf("%s: %v", tc.name, err)
		ln, err := net.Listen("tcp", a1)
		if err != nil {
			t.Errorf("%s: first address %s not released: %v", tc.name, a1, err)
			continue
		}
		ln.Close()
	}
}

// TestAuditCA_ForceChecksEveryListedAddress (V3-5h1-audit item 5): with a list in
// MINICLOUD_HTTP_ADDR, --force refuses while only the second address is in use and names it.
func TestAuditCA_ForceChecksEveryListedAddress(t *testing.T) {
	caEnv(t)
	if code, out := ca(t, "init"); code != 0 {
		t.Fatal(out)
	}
	busy := freeAddr(t)
	t.Setenv("MINICLOUD_HTTP_ADDR", freeAddr(t)+", "+busy)
	ln, err := net.Listen("tcp", busy)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if code, out := ca(t, "init", "--force"); code == 0 || !strings.Contains(out, busy+" is in use") {
		t.Fatalf("--force with the second listed address in use: %d %s", code, out)
	}
}
