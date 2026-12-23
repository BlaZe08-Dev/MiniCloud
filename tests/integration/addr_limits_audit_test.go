package integration_test

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

type auditRemoteListener struct {
	net.Listener
	ip atomic.Pointer[net.TCPAddr]
}

func (r *auditRemoteListener) Accept() (net.Conn, error) {
	c, err := r.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return auditRemoteConn{c, r.ip.Load()}, nil
}

type auditRemoteConn struct {
	net.Conn
	addr net.Addr
}

func (c auditRemoteConn) RemoteAddr() net.Addr { return c.addr }

// TestAudit_V35k_BehaviourChange_WorkerRecoversAndMCPrints verifies ADR-0028 AM-16:
// when MINICLOUD_MAX_CONNS is full, a new connection is closed at accept; mc prints a connection
// error; and a worker recovers by itself once a slot opens with no lost or duplicate result.
func TestAudit_V35k_BehaviourChange_WorkerRecoversAndMCPrints(t *testing.T) {
	store := storage.NewInMemoryRepository()
	reg := executor.NewRegistry()
	svc := coordinator.NewService(store, scheduler.NewRoundRobinScheduler(), reg, 10*time.Second)
	lim := api.NewConnLimiter(api.ConnLimits{
		MaxConns:              2,
		MaxConnsPerAddress:    2,
		AuthFailuresBeforeBan: 5,
		AuthFailureWindow:     time.Minute,
		AuthBanDuration:       time.Minute,
		IPv6Prefix:            64,
		TableMax:              10,
	})
	srv := api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true), api.WithConnLimiter(lim))
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	src := &auditRemoteListener{Listener: rawLn}
	src.ip.Store(&net.TCPAddr{IP: net.ParseIP("198.51.100.80"), Port: 40000})
	go func() { _ = srv.Serve(lim.Wrap(src)) }()
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })

	baseURL := "http://" + rawLn.Addr().String()

	// Start the worker and wait until it is registered.
	src.ip.Store(&net.TCPAddr{IP: net.ParseIP("198.51.100.82"), Port: 40002})
	wCfg := &config.WorkerConfig{
		WorkerID:          "w_audit_v35k",
		CoordinatorURL:    baseURL,
		TotalSlots:        1,
		HeartbeatInterval: 200 * time.Millisecond,
	}
	agent := worker.NewAgent(wCfg, reg)
	wCtx, cancelWorker := context.WithCancel(t.Context())
	defer cancelWorker()
	wDone := make(chan error, 1)
	go func() { wDone <- agent.Run(wCtx) }()

	regDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(regDeadline) {
		if _, err := store.GetWorker(t.Context(), "w_audit_v35k"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Build mc and hold both MaxConns=2 slots.
	mcBin := filepath.Join(t.TempDir(), "mc")
	if out, err := exec.Command("go", "build", "-o", mcBin, "../../cmd/mc").CombinedOutput(); err != nil {
		t.Fatalf("build mc: %v\n%s", err, out)
	}

	src.ip.Store(&net.TCPAddr{IP: net.ParseIP("198.51.100.80"), Port: 40000})
	var held []net.Conn
	for range 2 {
		c, err := net.DialTimeout("tcp", rawLn.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte("GET /healthz HTTP/1.1\r\n"))
		held = append(held, c)
	}
	closeHeld := func() {
		for _, c := range held {
			_ = c.Close()
		}
	}

	// Wait until held connections occupy the cap and mc fails with a closed-connection error.
	src.ip.Store(&net.TCPAddr{IP: net.ParseIP("198.51.100.81"), Port: 40001})
	var mcOut string
	for range 30 {
		cmd := exec.Command(mcBin, "submit", "--task", "echo", "--payload", `{"message":"x"}`)
		cmd.Env = append(os.Environ(), "MINICLOUD_COORDINATOR_URL="+baseURL)
		out, err := cmd.CombinedOutput()
		if err != nil {
			mcOut = string(out)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if mcOut == "" {
		closeHeld()
		t.Fatal("expected mc to fail when MaxConns=2 is full")
	}
	t.Logf("mc output on full cap: %s", strings.TrimSpace(mcOut))

	// Submit one echo job while the cap is full; the worker's polls/heartbeats are rejected until slots open.
	job, err := svc.SubmitJob(t.Context(), "echo", []byte(`{"message":"recover"}`), 10, 3)
	if err != nil {
		closeHeld()
		t.Fatal(err)
	}
	src.ip.Store(&net.TCPAddr{IP: net.ParseIP("198.51.100.82"), Port: 40002})
	time.Sleep(300 * time.Millisecond)
	closeHeld()

	// Wait for the job to succeed with exactly 1 attempt (no lost or duplicate result).
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, err := store.GetJob(t.Context(), job.ID)
		if err == nil && got.State == domain.StateSucceeded {
			attempts, err := store.ListAttemptsByJob(t.Context(), job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(attempts) != 1 || attempts[0].State != domain.AttemptCompleted {
				t.Fatalf("expected 1 SUCCEEDED attempt, got %+v", attempts)
			}
			cancelWorker()
			<-wDone
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	cancelWorker()
	<-wDone
	t.Fatalf("worker did not recover and finish job %s after MaxConns slot was freed", job.ID)
}
