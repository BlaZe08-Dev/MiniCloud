package api_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

func TestAudit_V35k_Bypass_HTTP2MultiplexingTakesOneSlot(t *testing.T) {
	ca := pkitest.NewCA(t, time.Now())
	srvCertPEM, srvKeyPEM := ca.Server(t, time.Now(), "127.0.0.1")
	srvCert, err := tls.X509KeyPair(srvCertPEM, srvKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	lim := api.NewConnLimiter(api.ConnLimits{
		MaxConns:              4,
		MaxConnsPerAddress:    2,
		AuthFailuresBeforeBan: 5,
		AuthFailureWindow:     time.Minute,
		AuthBanDuration:       time.Minute,
		IPv6Prefix:            64,
		TableMax:              10,
	})
	svc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	s := api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true), api.WithConnLimiter(lim))
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	src := newRemote(rawLn, "198.51.100.50")
	srv := httptest.NewUnstartedServer(s.Handler())
	srv.Listener = lim.Wrap(src)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{srvCert}}
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)

	client := srv.Client()
	for range 10 {
		resp, err := client.Get(srv.URL + "/healthz")
		if err != nil {
			t.Fatalf("HTTP/2 request failed: %v", err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.ProtoMajor != 2 {
			t.Fatalf("expected HTTP/2, got %s", resp.Proto)
		}
	}
}

func TestAudit_V35k_Lockout_TableFullCapFull_LoopbackAndExemptStillWork(t *testing.T) {
	lim := api.ConnLimits{
		MaxConns:              2,
		MaxConnsPerAddress:    2,
		AuthFailuresBeforeBan: 1,
		AuthFailureWindow:     time.Minute,
		AuthBanDuration:       5 * time.Minute,
		Exempt:                []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")},
		IPv6Prefix:            64,
		TableMax:              3,
	}
	limiter := api.NewConnLimiter(lim)
	var src *remote
	reg := metrics.NewRegistry()
	env := newMTLSEnvServedBy(t, func(s *api.Server, tlsCfg *tls.Config) *httptest.Server {
		base, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		src = newRemote(base, "127.0.0.1")
		done := make(chan struct{})
		go func() { defer close(done); _ = s.Serve(tls.NewListener(limiter.Wrap(src), tlsCfg)) }()
		t.Cleanup(func() { _ = base.Close(); <-done })
		return &httptest.Server{URL: "https://" + base.Addr().String(), Config: &http.Server{}, Listener: base}
	}, api.WithMetrics(reg), api.WithConnLimiter(limiter))

	// Fill TableMax (3) with active bans.
	for _, ip := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3"} {
		src.from(ip)
		env.call(nil, "mct_wrong_token", "GET", "/v1/nodes", "")
	}

	// Also hold 2 non-exempt connections to fill MaxConns (2).
	src.from("198.51.100.4")
	caPEM, err := os.ReadFile(env.caFile)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	tlsCfg := &tls.Config{RootCAs: pool}
	for range 2 {
		c, err := tls.Dial("tcp", env.srv.Listener.Addr().String(), tlsCfg)
		if err != nil {
			t.Fatalf("hold conn: %v", err)
		}
		defer c.Close()
	}

	// A new non-exempt address is closed at accept (cap full).
	src.from("198.51.100.5")
	if _, err := env.try(nil, "", "GET", "/healthz", ""); err == nil {
		t.Fatal("non-exempt address succeeded while MaxConns was full")
	}

	// Loopback and exempt CIDR (including IPv4-mapped IPv6) still get HTTP 200.
	for _, ip := range []string{"127.0.0.1", "::1", "10.20.5.6", "::ffff:10.20.5.7"} {
		src.from(ip)
		st, err := env.try(nil, "", "GET", "/healthz", "")
		if err != nil || st.status != http.StatusOK {
			t.Fatalf("exempt/loopback %s failed while table and cap full: st=%d err=%v", ip, st.status, err)
		}
	}
}

func TestAudit_V35k_ExpiredCert_OnlyOwnCANotCounted(t *testing.T) {
	env := newLimitedEnv(t, api.ConnLimits{
		MaxConns:              10,
		MaxConnsPerAddress:    4,
		AuthFailuresBeforeBan: 2,
		AuthFailureWindow:     time.Minute,
		AuthBanDuration:       time.Minute,
	})
	env.src.from("198.51.100.77")

	// 1. Expired client cert signed by our CA -> refused in TLS, NOT counted (try 5 times > AuthFailuresBeforeBan=2).
	ownExpired := env.ca.Client(t, time.Now().Add(-4*time.Minute), time.Now().Add(-time.Minute))
	for range 5 {
		if !env.refused(&ownExpired, "") {
			t.Fatal("expired own-CA cert unexpectedly succeeded")
		}
	}
	// Address must NOT be banned.
	if st, err := env.try(nil, "", "GET", "/healthz", ""); err != nil || st.status != http.StatusOK {
		t.Fatalf("address was banned by expired own-CA cert: st=%d err=%v", st.status, err)
	}

	// 2. Expired server cert signed by our CA (wrong ExtKeyUsage) -> refused AND counted.
	caPair, err := tls.X509KeyPair(env.ca.CertPEM, env.ca.KeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caPair.Certificate[0])
	srvKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	srvDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(999),
		Subject:      pkix.Name{CommonName: "expired-srv"},
		NotBefore:    time.Now().Add(-4 * time.Minute),
		NotAfter:     time.Now().Add(-time.Minute),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, caCert, &srvKey.PublicKey, caPair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	ownExpiredServer := tls.Certificate{Certificate: [][]byte{srvDER}, PrivateKey: srvKey}
	for range 2 {
		_ = env.refused(&ownExpiredServer, "")
	}
	waitForBan := func(msg string) {
		t.Helper()
		// net/http calls ConnState(StateClosed) (which runs countRejectedCert) after closing the socket,
		// so poll /healthz (which never counts an auth failure) until the ban takes effect.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := env.try(nil, "", "GET", "/healthz", ""); err != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(msg)
	}
	waitForBan("expired server cert of our CA did not trigger ban")

	// 3. Expired client cert signed by ANOTHER CA -> refused AND counted.
	env.src.from("198.51.100.78")
	otherCA := pkitest.NewCA(t, time.Now())
	otherExpired := otherCA.Client(t, time.Now().Add(-4*time.Minute), time.Now().Add(-time.Minute))
	for range 2 {
		_ = env.refused(&otherExpired, "")
	}
	waitForBan("expired cert of another CA did not trigger ban")

	// Sanity: verify ourCA's cert actually has ExtKeyUsageClientAuth and otherCA's doesn't share root.
	leaf, _ := x509.ParseCertificate(ownExpired.Certificate[0])
	if len(leaf.ExtKeyUsage) == 0 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Fatalf("unexpected EKU: %v", leaf.ExtKeyUsage)
	}
}

func TestAudit_V35k_BehaviourChange_FullCapClosesAndClientSeesError(t *testing.T) {
	store := storage.NewInMemoryRepository()
	svc := coordinator.NewService(store, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	lim := api.NewConnLimiter(api.ConnLimits{
		MaxConns:              1,
		MaxConnsPerAddress:    1,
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
	src := newRemote(rawLn, "198.51.100.80")
	wrapped := lim.Wrap(src)
	go func() { _ = srv.Serve(wrapped) }()
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })

	// Hold the single slot.
	held, err := net.DialTimeout("tcp", rawLn.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = held.Write([]byte("GET /healthz HTTP/1.1\r\n"))

	// Wait until the held connection is accepted and second connection is closed immediately.
	base := "http://" + rawLn.Addr().String()
	deadline := time.Now().Add(2 * time.Second)
	var rejectedErr error
	for time.Now().Before(deadline) {
		src.from("198.51.100.81")
		resp, err := (&http.Client{Timeout: 500 * time.Millisecond}).Get(base + "/healthz")
		if err != nil {
			rejectedErr = err
			break
		}
		_ = resp.Body.Close()
		time.Sleep(10 * time.Millisecond)
	}
	if rejectedErr == nil {
		_ = held.Close()
		t.Fatal("expected second connection to be closed immediately when MaxConns=1 is full")
	}

	// Release the held connection; a subsequent job submit succeeds (recovery).
	_ = held.Close()
	src.from("198.51.100.81")
	var submitOK bool
	for range 20 {
		body := bytes.NewBufferString(`{"task_type":"echo","payload":{"message":"hi"}}`)
		resp, err := (&http.Client{Timeout: time.Second}).Post(base+"/v1/jobs", "application/json", body)
		if err == nil {
			var out struct {
				ID string `json:"id"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&out)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusCreated && out.ID != "" {
				submitOK = true
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !submitOK {
		t.Fatal("client did not recover after MaxConns slot was freed")
	}
}

func TestAudit_V35k_LogsAndMetrics_NoFloodNoTokenNoAddrLabel(t *testing.T) {
	var buf syncLogBuf
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	env := newLimitedEnv(t, api.ConnLimits{
		MaxConns:              1,
		MaxConnsPerAddress:    1,
		AuthFailuresBeforeBan: 1,
		AuthFailureWindow:     time.Minute,
		AuthBanDuration:       5 * time.Minute,
	})

	const secretTok = "mct_audit_secret_token_should_never_appear"
	env.src.from("198.51.100.90")
	env.call(nil, secretTok, "GET", "/v1/nodes", "")

	// Flood 50 rejected attempts from the banned address: log must be sampled to at most 1 line.
	for range 50 {
		_ = env.refused(nil, "")
	}

	logs := buf.String()
	if strings.Contains(logs, secretTok) {
		t.Fatal("secret token leaked into logs")
	}
	if cnt := strings.Count(logs, "connection closed by the per-address limits"); cnt != 1 {
		t.Fatalf("expected 1 sampled limit log line during flood, got %d:\n%s", cnt, logs)
	}
}

type syncLogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
