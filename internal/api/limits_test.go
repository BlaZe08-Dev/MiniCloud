package api_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

func TestLimits_RateLimit_BurstRecoveryAndIsolation(t *testing.T) {
	clock := &authClock{t: time.Now().UTC()}
	repo := storage.NewInMemoryRepository(storage.WithClock(clock))
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	rl := api.NewRateLimiter(2, 3, clock.Now)
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc,
		api.WithLocalOnly(true),
		api.WithAuth(repo),
		api.WithRateLimiter(rl),
	).Handler())
	t.Cleanup(srv.Close)

	env := &authEnv{t: t, repo: repo, clock: clock, srv: srv}
	tokA := env.client("client-a", storage.ScopeJobsSubmit, storage.ScopeJobsRead)
	tokB := env.client("client-b", storage.ScopeJobsSubmit, storage.ScopeJobsRead)

	submit := func(tok string) (int, http.Header, []byte) {
		req, err := http.NewRequest("POST", srv.URL+"/v1/jobs", bytes.NewBufferString(`{"task_type":"echo","payload":{"message":"hi"}}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, b
	}

	// Positive control: burst of 3 succeeds.
	for i := 0; i < 3; i++ {
		if st, _, b := submit(tokA); st != http.StatusCreated {
			t.Fatalf("burst %d: status=%d %s, want 201", i, st, b)
		}
	}

	// 4th request exceeds burst -> 429 RATE_LIMITED with integer Retry-After >= 1.
	st, hdr, b := submit(tokA)
	if st != http.StatusTooManyRequests || codeOf(t, string(b)) != "RATE_LIMITED" {
		t.Fatalf("over burst: status=%d body=%s, want 429 RATE_LIMITED", st, b)
	}
	ra, err := strconv.Atoi(hdr.Get("Retry-After"))
	if err != nil || ra < 1 {
		t.Fatalf("Retry-After = %q, want integer >= 1", hdr.Get("Retry-After"))
	}

	// Another client B is unaffected.
	if st, _, b := submit(tokB); st != http.StatusCreated {
		t.Fatalf("client B while A limited: status=%d %s, want 201", st, b)
	}

	// Health checks are never rate limited.
	for _, path := range []string{"/healthz", "/readyz"} {
		resp, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s while rate limited: status=%d, want 200", path, resp.StatusCode)
		}
	}

	// Advance clock by 1s (refills 2 tokens at 2 rps) -> client A recovers.
	clock.Advance(time.Second)
	if st, _, b := submit(tokA); st != http.StatusCreated {
		t.Fatalf("after recovery: status=%d %s, want 201", st, b)
	}
}

func TestLimits_OffMode_NotRateLimited(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	// Even if a rate limiter were attached, off mode has no principal so submits are never rate-limited.
	rl := api.NewRateLimiter(1, 1, nil)
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithRateLimiter(rl)).Handler())
	t.Cleanup(srv.Close)

	for i := 0; i < 5; i++ {
		resp, err := srv.Client().Post(srv.URL+"/v1/jobs", "application/json", bytes.NewBufferString(`{"task_type":"echo","payload":{"message":"off"}}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("off mode submit %d: status=%d, want 201", i, resp.StatusCode)
		}
	}
}

func TestLimits_OpenJobLimits_ClientAndGlobal(t *testing.T) {
	clock := &authClock{t: time.Now().UTC()}
	repo := storage.NewInMemoryRepository(storage.WithClock(clock))
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	if err := svc.SetOpenJobLimits(2, 3); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc,
		api.WithLocalOnly(true),
		api.WithAuth(repo),
	).Handler())
	t.Cleanup(srv.Close)

	env := &authEnv{t: t, repo: repo, clock: clock, srv: srv}
	tokA := env.client("client-a", storage.ScopeJobsSubmit, storage.ScopeJobsRead, storage.ScopeJobsCancel)
	tokB := env.client("client-b", storage.ScopeJobsSubmit, storage.ScopeJobsRead, storage.ScopeJobsCancel)

	submit := func(tok string) (int, http.Header, []byte, string) {
		req, _ := http.NewRequest("POST", srv.URL+"/v1/jobs", bytes.NewBufferString(`{"task_type":"echo","payload":{"message":"q"}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var out struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(b, &out)
		return resp.StatusCode, resp.Header, b, out.ID
	}

	// Client A submits 2 jobs (at client cap 2).
	st, _, b, jobA1 := submit(tokA)
	if st != http.StatusCreated {
		t.Fatalf("A1: %d %s", st, b)
	}
	st, _, b, _ = submit(tokA)
	if st != http.StatusCreated {
		t.Fatalf("A2: %d %s", st, b)
	}

	// 3rd job for A -> 429 QUEUE_LIMIT with Retry-After: 1.
	st, hdr, b, _ := submit(tokA)
	if st != http.StatusTooManyRequests || codeOf(t, string(b)) != "QUEUE_LIMIT" || hdr.Get("Retry-After") != "1" {
		t.Fatalf("A3 over client cap: %d Retry-After=%q %s, want 429 QUEUE_LIMIT Retry-After=1", st, hdr.Get("Retry-After"), b)
	}

	// Client B can still submit 1 job (total = 3, at global cap 3).
	st, _, b, jobB1 := submit(tokB)
	if st != http.StatusCreated {
		t.Fatalf("B1: %d %s", st, b)
	}

	// Client B's 2nd job hits global cap 3 -> 503 QUEUE_FULL with Retry-After: 1.
	st, hdr, b, _ = submit(tokB)
	if st != http.StatusServiceUnavailable || codeOf(t, string(b)) != "QUEUE_FULL" || hdr.Get("Retry-After") != "1" {
		t.Fatalf("B2 over global cap: %d Retry-After=%q %s, want 503 QUEUE_FULL Retry-After=1", st, hdr.Get("Retry-After"), b)
	}

	// Health checks are unaffected when at QUEUE_FULL.
	for _, path := range []string{"/healthz", "/readyz"} {
		resp, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s at QUEUE_FULL: %d, want 200", path, resp.StatusCode)
		}
	}

	// Cancel jobA1 -> frees both A's client slot and a global slot.
	cancelReq, _ := http.NewRequest("POST", srv.URL+"/v1/jobs/"+jobA1+"/cancel", nil)
	cancelReq.Header.Set("Authorization", "Bearer "+tokA)
	cResp, err := srv.Client().Do(cancelReq)
	if err != nil {
		t.Fatal(err)
	}
	cResp.Body.Close()
	if cResp.StatusCode != http.StatusOK {
		t.Fatalf("cancel A1: %d, want 200", cResp.StatusCode)
	}

	// Now A can submit again.
	st, _, b, _ = submit(tokA)
	if st != http.StatusCreated {
		t.Fatalf("A after cancel: %d %s, want 201", st, b)
	}

	// Cancel jobB1 -> frees a global slot so B can submit again.
	cancelB, _ := http.NewRequest("POST", srv.URL+"/v1/jobs/"+jobB1+"/cancel", nil)
	cancelB.Header.Set("Authorization", "Bearer "+tokB)
	cbResp, err := srv.Client().Do(cancelB)
	if err != nil {
		t.Fatal(err)
	}
	cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusOK {
		t.Fatalf("cancel B1: %d, want 200", cbResp.StatusCode)
	}
	st, _, b, _ = submit(tokB)
	if st != http.StatusCreated {
		t.Fatalf("B after cancel: %d %s, want 201", st, b)
	}
}

func TestLimits_NodeMaxCount_EnrollmentRefusedAndExistingAllowed(t *testing.T) {
	e := newMTLSEnv(t)
	e.repo.SetNodeMaxCount(2)

	newToken := func(boundNode *string) string {
		body := map[string]any{"expires": "1h"}
		if boundNode != nil {
			body["node_id"] = *boundNode
		}
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", e.srv.URL+"/v1/admin/enroll-tokens", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+e.admin)
		resp, err := e.clientFor(nil).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create enroll token: %d %s", resp.StatusCode, raw)
		}
		var out struct {
			Token string `json:"token"`
		}
		_ = json.Unmarshal(raw, &out)
		return out.Token
	}

	doEnroll := func(tok, nodeID string) (int, http.Header, []byte) {
		_, csr, err := pki.NewNodeKey(nodeID)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(map[string]any{
			"token":        tok,
			"node_id":      nodeID,
			"display_name": "node",
			"csr":          string(csr),
		})
		resp, err := e.clientFor(nil).Post(e.srv.URL+"/v1/enroll", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, raw
	}

	n1 := "11111111-1111-4111-8111-111111111111"
	n2 := "22222222-2222-4222-8222-222222222222"
	n3 := "33333333-3333-4333-8333-333333333333"

	if st, _, raw := doEnroll(newToken(nil), n1); st != http.StatusCreated {
		t.Fatalf("enroll n1: %d %s", st, raw)
	}
	if st, _, raw := doEnroll(newToken(nil), n2); st != http.StatusCreated {
		t.Fatalf("enroll n2: %d %s", st, raw)
	}

	// 3rd new node exceeds MINICLOUD_NODE_MAX_COUNT=2 -> 429 NODE_LIMIT_REACHED without Retry-After.
	tok3 := newToken(nil)
	st, hdr, raw := doEnroll(tok3, n3)
	if st != http.StatusTooManyRequests || codeOf(t, string(raw)) != "NODE_LIMIT_REACHED" || hdr.Get("Retry-After") != "" {
		t.Fatalf("enroll n3 over cap: %d Retry-After=%q %s, want 429 NODE_LIMIT_REACHED without Retry-After", st, hdr.Get("Retry-After"), raw)
	}

	// Re-enrolling an existing node with a node-bound token still succeeds at the cap.
	if st, _, raw := doEnroll(newToken(&n1), n1); st != http.StatusCreated {
		t.Fatalf("re-enroll existing n1 at cap: %d %s, want 201", st, raw)
	}
}

func TestLimits_LimitListener_CapsConcurrentConnections(t *testing.T) {
	base, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := api.NewConnLimiter(api.ConnLimits{MaxConns: 2}).Wrap(newRemote(base, "10.0.0.1"))
	defer ln.Close()

	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()

	d := net.Dialer{Timeout: 2 * time.Second}
	c1, err := d.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	c2, err := d.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()

	// Both connections are accepted immediately.
	s1 := <-accepted
	s2 := <-accepted
	defer s1.Close()
	defer s2.Close()

	// The 3rd connection is closed at once while 2 are open (ADR-0025 AM-16), not left waiting.
	c3, err := d.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c3.Close()
	_ = c3.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := c3.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read on the 3rd connection: %v, want closed by the server", err)
	}
	select {
	case s3 := <-accepted:
		s3.Close()
		t.Fatal("3rd connection accepted while 2 connections were still open")
	default:
	}

	// Closing one server-side connection frees a slot, so the next one is accepted.
	_ = s1.Close()
	c4, err := d.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c4.Close()
	select {
	case s4 := <-accepted:
		_ = s4.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("connection was not accepted after closing the 1st")
	}
}

// getUntilServed repeats a GET for up to 5 s: a connection over the cap is closed at once, and the
// server frees a slot only when it sees that the previous connection closed.
func getUntilServed(c *http.Client, url string) (*http.Response, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := c.Get(url)
		if err == nil || time.Now().After(deadline) {
			return resp, err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLimits_WriteError_RetryAfter(t *testing.T) {
	cases := []struct {
		name           string
		err            error
		wantStatus     int
		wantCode       string
		wantRetryAfter string
	}{
		{"QUEUE_LIMIT", coordinator.ErrQueueLimit, http.StatusTooManyRequests, "QUEUE_LIMIT", "1"},
		{"QUEUE_FULL", coordinator.ErrQueueFull, http.StatusServiceUnavailable, "QUEUE_FULL", "1"},
		{"NODE_LIMIT_REACHED", domain.ErrNodeLimitReached, http.StatusTooManyRequests, "NODE_LIMIT_REACHED", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := storage.NewInMemoryRepository()
			errRepo := &errorInjectingRepository{
				Repository: repo,
				err:        tc.err,
			}
			errSvc := coordinator.NewService(errRepo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
			srv := httptest.NewServer(api.NewServer("127.0.0.1:0", errSvc).Handler())
			defer srv.Close()

			resp, err := srv.Client().Post(srv.URL+"/v1/jobs", "application/json", bytes.NewBufferString(`{"task_type":"echo","payload":{"message":"x"}}`))
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != tc.wantStatus || codeOf(t, string(b)) != tc.wantCode || resp.Header.Get("Retry-After") != tc.wantRetryAfter {
				t.Fatalf("%s: status=%d code=%s Retry-After=%q, want %d %s Retry-After=%q",
					tc.name, resp.StatusCode, codeOf(t, string(b)), resp.Header.Get("Retry-After"), tc.wantStatus, tc.wantCode, tc.wantRetryAfter)
			}
		})
	}
}

func TestLimits_Unauthenticated_ConnectionClose_NoLockout(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	s := api.NewServer("127.0.0.1:0", svc, api.WithAuth(repo))

	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := api.NewConnLimiter(api.ConnLimits{MaxConns: 2}).Wrap(newRemote(rawLn, "10.0.0.1"))
	httpSrv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: api.DefaultReadHeaderTimeout,
		IdleTimeout:       60 * time.Second,
	}
	done := make(chan error, 1)
	go func() { done <- httpSrv.Serve(ln) }()
	t.Cleanup(func() {
		_ = httpSrv.Close()
		<-done
	})

	baseURL := "http://" + rawLn.Addr().String()
	c1 := &http.Client{Timeout: 2 * time.Second}
	c2 := &http.Client{Timeout: 2 * time.Second}
	c3 := &http.Client{Timeout: 2 * time.Second}

	// Both c1 and c2 make requests without credentials (/healthz, /readyz, and 401);
	// Connection: close must ensure neither holds a connection slot between requests.
	for _, path := range []string{"/healthz", "/readyz", "/v1/jobs/missing"} {
		for idx, c := range []*http.Client{c1, c2} {
			resp, err := getUntilServed(c, baseURL+path)
			if err != nil {
				t.Fatalf("client %d GET %s: %v", idx+1, path, err)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if !resp.Close {
				t.Fatalf("client %d GET %s: expected Connection: close (resp.Close=true)", idx+1, path)
			}
		}
	}

	// While c1 and c2 remain alive, c3 must not be locked out at cap=2.
	resp, err := getUntilServed(c3, baseURL+"/healthz")
	if err != nil {
		t.Fatalf("c3 GET /healthz locked out: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !resp.Close {
		t.Fatalf("c3 GET /healthz: status=%d Close=%v, want 200 true", resp.StatusCode, resp.Close)
	}
}

func TestLimits_OpenJobLimit_GlobalSequential_10Clients(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	if err := svc.SetOpenJobLimits(10000, 5); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithAuth(repo)).Handler())
	defer srv.Close()
	env := &authEnv{t: t, repo: repo, clock: &authClock{t: time.Now().UTC()}, srv: srv}

	for i := 0; i < 10; i++ {
		cid := "cl_seq_" + strconv.Itoa(i)
		tok := env.client(cid, storage.ScopeJobsSubmit)
		req, err := http.NewRequest("POST", srv.URL+"/v1/jobs", bytes.NewBufferString(`{"task_type":"echo","payload":{"message":"x"}}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if i < 5 {
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("submit %d: status=%d body=%s, want 201", i, resp.StatusCode, string(b))
			}
		} else {
			if resp.StatusCode != http.StatusServiceUnavailable || codeOf(t, string(b)) != "QUEUE_FULL" || resp.Header.Get("Retry-After") != "1" {
				t.Fatalf("submit %d: status=%d code=%s Retry-After=%q, want 503 QUEUE_FULL Retry-After=1",
					i, resp.StatusCode, codeOf(t, string(b)), resp.Header.Get("Retry-After"))
			}
		}
	}
}
