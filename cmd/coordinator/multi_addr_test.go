package main

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

func TestMultiAddr_BothAnswerAndStopClosesBoth(t *testing.T) {
	addr1 := freeAddr(t)
	addr2 := freeAddr(t)

	svc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	server := api.NewServer(addr1+","+addr2, svc, api.WithLocalOnly(true))

	lns, err := listenAll([]string{addr1, addr2}, nil, 0)
	if err != nil {
		t.Fatalf("listenAll: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, len(lns))
	for _, ln := range lns {
		wg.Add(1)
		go func(l net.Listener) {
			defer wg.Done()
			errs <- server.Serve(l)
		}(ln)
	}

	c := &http.Client{Timeout: 2 * time.Second}
	for _, addr := range []string{addr1, addr2} {
		var resp *http.Response
		var getErr error
		for i := 0; i < 30; i++ {
			resp, getErr = c.Get("http://" + addr + "/healthz")
			if getErr == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if getErr != nil {
			t.Fatalf("GET %s/healthz: %v", addr, getErr)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s/healthz: status %d", addr, resp.StatusCode)
		}
	}

	if err := server.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("Serve returned %v, want http.ErrServerClosed", err)
		}
	}

	// Both listeners must be closed after Shutdown so both addresses can be bound again.
	for _, addr := range []string{addr1, addr2} {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatalf("address %s still bound after Shutdown: %v", addr, err)
		}
		ln.Close()
	}
}

func TestMultiAddr_SecondInUseNamesItAndReleasesFirst(t *testing.T) {
	addr1 := freeAddr(t)
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	addr2 := blocker.Addr().String()

	lns, err := listenAll([]string{addr1, addr2}, nil, 0)
	if err == nil {
		for _, ln := range lns {
			_ = ln.Close()
		}
		t.Fatalf("listenAll succeeded when second address %s was in use", addr2)
	}
	if !strings.Contains(err.Error(), addr2) {
		t.Fatalf("error %q does not name failing address %s", err.Error(), addr2)
	}

	// The first address must have been closed when binding the second failed.
	rebound, err := net.Listen("tcp", addr1)
	if err != nil {
		t.Fatalf("first address %s was not released after second bind failed: %v", addr1, err)
	}
	rebound.Close()
}

func TestMultiAddr_SharedMaxConnsAcrossTwoAddresses(t *testing.T) {
	addr1 := freeAddr(t)
	addr2 := freeAddr(t)

	svc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	server := api.NewServer(addr1+","+addr2, svc, api.WithLocalOnly(true))

	// Shared cap of 2 across both listeners.
	lns, err := listenAll([]string{addr1, addr2}, nil, 2)
	if err != nil {
		t.Fatalf("listenAll: %v", err)
	}
	accepted := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, ln := range lns {
		wg.Add(1)
		go func(l net.Listener) {
			defer wg.Done()
			_ = server.Serve(acceptSignal{l, accepted})
		}(ln)
	}
	t.Cleanup(func() {
		_ = server.Shutdown(t.Context())
		wg.Wait()
	})

	// Hold 1 connection on addr1 and 1 connection on addr2.
	c1, err := net.DialTimeout("tcp", addr1, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	c2, err := net.DialTimeout("tcp", addr2, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()

	// Partial request lines keep both connections active. Wait until Accept has returned both
	// (each holds its slot by then); a fixed sleep failed 1 run in 20 at 0 ms (V3-5h1-audit item 7).
	_, _ = c1.Write([]byte("GET /healthz HTTP/1.1\r\n"))
	_, _ = c2.Write([]byte("GET /healthz HTTP/1.1\r\n"))
	for range 2 {
		select {
		case <-accepted:
		case <-time.After(5 * time.Second):
			t.Fatal("the two held connections were not both accepted")
		}
	}

	// A 3rd request on addr1 must block on the shared cap until one of c1/c2 closes.
	blockedClient := &http.Client{
		Timeout:   200 * time.Millisecond,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	if resp, err := blockedClient.Get("http://" + addr1 + "/healthz"); err == nil {
		resp.Body.Close()
		t.Fatal("3rd concurrent connection succeeded despite shared MaxConns=2")
	}

	// Close the connection on addr2; now addr1 must accept and serve immediately.
	c2.Close()
	okClient := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	resp, err := okClient.Get("http://" + addr1 + "/healthz")
	if err != nil {
		t.Fatalf("request on addr1 after closing addr2 connection failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

// acceptSignal sends on ch each time Accept hands out a connection.
type acceptSignal struct {
	net.Listener
	ch chan<- struct{}
}

func (l acceptSignal) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.ch <- struct{}{}
	}
	return c, err
}
