package api_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestAudit_V4S1_ListJobs_ForeignIsolation tests GET /v1/jobs against every scope, disabled client,
// node cert instead of token, crafted/foreign cursors, and every state filter.
func TestAudit_V4S1_ListJobs_ForeignIsolation(t *testing.T) {
	e := newAuthEnv(t, nil)
	rw := []string{storage.ScopeJobsSubmit, storage.ScopeJobsRead}
	alice := e.client("alice", rw...)
	bob := e.client("bob", rw...)
	eve := e.client("eve", rw...)
	bobID := "cl_bob"
	eveID := "cl_eve"

	// Create foreign jobs across multiple states.
	now := time.Now().UTC().Truncate(time.Microsecond)
	states := domain.AllJobStates()
	for i, st := range states {
		id := fmt.Sprintf("job_bob_%02d", i)
		if err := e.repo.SubmitJob(context.Background(), &domain.Job{
			ID: id, TaskType: "echo", Payload: []byte(`"secret"`), State: st,
			MaxAttempts: 1, TimeoutSeconds: 30, CreatedAt: now.Add(time.Duration(i) * time.Second),
			UpdatedAt: now.Add(time.Duration(i) * time.Second), OwnerClientID: &bobID,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Ownerless job from auth-off era.
	if err := e.repo.SubmitJob(context.Background(), &domain.Job{
		ID: "job_ownerless_1", TaskType: "echo", Payload: []byte(`"secret"`), State: domain.StateQueued,
		MaxAttempts: 1, TimeoutSeconds: 30, CreatedAt: now.Add(time.Hour), OwnerClientID: nil,
	}); err != nil {
		t.Fatal(err)
	}
	// Eve has 1 own job.
	eJob := e.submit(eve)

	// 1. Alice sees 0 jobs under every state filter and with foreign/hand-crafted cursors.
	cursors := []string{
		fmt.Sprintf("%d.job_bob_00", now.Add(24*time.Hour).UnixNano()),
		fmt.Sprintf("%d.job_bob_00", now.UnixNano()),
		fmt.Sprintf("%d.job_ownerless_1", now.Add(2*time.Hour).UnixNano()),
		fmt.Sprintf("%d.%s", now.Add(time.Hour).UnixNano(), eJob),
		"0.job_a",
		"-1.job_a",
		"9223372036854775807.zzz",
	}
	for _, st := range states {
		r := e.do("GET", "/v1/jobs?state="+string(st)+"&limit=200", "", bearer(alice)...)
		if r.status != 200 || strings.Contains(r.body, "job_bob") || strings.Contains(r.body, "job_ownerless") || strings.Contains(r.body, eJob) {
			t.Errorf("alice state=%s leaked foreign job: %d %s", st, r.status, r.body)
		}
		var p jobPage
		if err := json.Unmarshal([]byte(r.body), &p); err != nil || len(p.Jobs) != 0 || p.Next != nil {
			t.Errorf("alice state=%s expected empty page with null next_cursor, got %s", st, r.body)
		}
	}
	for _, cur := range cursors {
		r := e.do("GET", "/v1/jobs?after="+cur, "", bearer(alice)...)
		if r.status != 200 || strings.Contains(r.body, "job_bob") || strings.Contains(r.body, "job_ownerless") || strings.Contains(r.body, eJob) {
			t.Errorf("alice after=%s leaked foreign job: %d %s", cur, r.status, r.body)
		}
	}
	// Bad/hostile cursors must be rejected with 400.
	for _, bad := range []string{
		"", "abc", "123.", ".job_1", "123.job_1.extra", "9223372036854775808.job_1",
		"123.job%001", "123.job%201", "123.../admin", "123.job_1%0a", "123.job_1%1b",
	} {
		if r := e.do("GET", "/v1/jobs?after="+bad, "", bearer(alice)...); r.status != 400 {
			t.Errorf("after=%q: status %d, want 400 (%s)", bad, r.status, r.body)
		}
	}

	// 2. all=true with every non-privileged scope must be 403.
	noAllScopes := []string{
		storage.ScopeJobsSubmit, storage.ScopeJobsRead, storage.ScopeJobsCancel,
		storage.ScopeClusterRead, storage.ScopeAuditRead, storage.ScopeMetricsRead,
		storage.ScopeContainerSubmit,
	}
	for i, sc := range noAllScopes {
		tok := e.client(fmt.Sprintf("sc_%d", i), sc)
		r := e.do("GET", "/v1/jobs?all=true", "", bearer(tok)...)
		if r.status != http.StatusForbidden || strings.Contains(r.body, "job_") {
			t.Errorf("scope %s with all=true: status %d body %s, want 403 without job IDs", sc, r.status, r.body)
		}
	}
	// all=true allowed only for jobs:read_all and admin.
	for _, sc := range []string{storage.ScopeJobsReadAll, storage.ScopeAdmin} {
		tok := e.client("ok_"+strings.ReplaceAll(sc, ":", "_"), sc)
		r := e.do("GET", "/v1/jobs?all=true&limit=200", "", bearer(tok)...)
		var p jobPage
		if err := json.Unmarshal([]byte(r.body), &p); r.status != 200 || err != nil || len(p.Jobs) != len(states)+2 {
			t.Errorf("scope %s with all=true: status %d count %d, want %d", sc, r.status, len(p.Jobs), len(states)+2)
		}
	}

	// 3. Disabled client is rejected with 401.
	if _, err := e.repo.DisableClient(context.Background(), eveID); err != nil {
		t.Fatal(err)
	}
	if r := e.do("GET", "/v1/jobs", "", bearer(eve)...); r.status != http.StatusUnauthorized || strings.Contains(r.body, eJob) {
		t.Errorf("disabled client GET /v1/jobs: status %d body %s, want 401", r.status, r.body)
	}
	// Foreign cursor made from eve's job while bob lists: returns bob's jobs only, never eve's.
	r := e.do("GET", "/v1/jobs?after="+fmt.Sprintf("%d.%s", now.Add(2*time.Hour).UnixNano(), eJob), "", bearer(bob)...)
	if r.status != 200 || strings.Contains(r.body, eJob) || strings.Contains(r.body, "job_ownerless") {
		t.Errorf("bob with eve's cursor: %d %s", r.status, r.body)
	}
}

// TestAudit_V4S1_ListJobs_NodeCertRejected proves a valid node mTLS certificate without a bearer token
// cannot call GET /v1/jobs.
func TestAudit_V4S1_ListJobs_NodeCertRejected(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	dir := t.TempDir()
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	sc, sk := ca.Server(t, now, "127.0.0.1")
	srvF := pkitest.Write(t, dir, "server", sc, sk)
	cfg, err := pki.ServerTLSConfig(srvF.Cert, srvF.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	repo := storage.NewInMemoryRepository()
	if err := repo.SubmitJob(ctx, &domain.Job{ID: "job_secret", TaskType: "echo", Payload: []byte(`"x"`), State: domain.StateQueued, MaxAttempts: 1, TimeoutSeconds: 30}); err != nil {
		t.Fatal(err)
	}
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	srv := httptest.NewUnstartedServer(api.NewServer("127.0.0.1:0", svc, api.WithAuth(repo)).Handler())
	srv.TLS, srv.Config.ErrorLog = cfg, log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()

	nodeCert := ca.Client(t, now.Add(-time.Minute), now.Add(time.Hour))
	caPEM, err := os.ReadFile(caF.Cert)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("failed to parse CA PEM")
	}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion:   tls.VersionTLS13,
		RootCAs:      pool,
		Certificates: []tls.Certificate{nodeCert},
	}}}
	resp, err := c.Get(srv.URL + "/v1/jobs")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusUnauthorized || strings.Contains(string(body), "job_secret") {
		t.Fatalf("node cert GET /v1/jobs: %d %s, want 401 without job data", resp.StatusCode, body)
	}
}

// TestAudit_V4S1_ListJobs_PaginationAndNonFullCursor kills M1 (next_cursor must be null on a non-empty,
// non-full page), verifies identical created_at tie-break, exact-full page boundary, and that a new job
// submitted between page 1 and page 2 never appears on page 2 or causes duplicates.
func TestAudit_V4S1_ListJobs_PaginationAndNonFullCursor(t *testing.T) {
	e := newAuthEnv(t, nil)
	tok := e.client("pager", storage.ScopeJobsSubmit, storage.ScopeJobsRead)
	owner := "cl_pager"
	at := time.Now().UTC().Truncate(time.Microsecond)

	// 5 jobs with identical created_at.
	for i := range 5 {
		if err := e.repo.SubmitJob(context.Background(), &domain.Job{
			ID: fmt.Sprintf("job_tie_%d", i), TaskType: "echo", Payload: []byte(`"x"`), State: domain.StateQueued,
			MaxAttempts: 1, TimeoutSeconds: 30, CreatedAt: at, UpdatedAt: at, OwnerClientID: &owner,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Page 1: limit=3 -> 3 jobs (4, 3, 2) and non-nil next_cursor.
	p1 := e.list(tok, "?limit=3")
	if got := pageIDs(p1); got != "job_tie_4 job_tie_3 job_tie_2" || p1.Next == nil {
		t.Fatalf("page 1 = %q next=%v, want 'job_tie_4 job_tie_3 job_tie_2' and non-nil next", got, p1.Next)
	}
	// Submit a newer job between page 1 and page 2.
	newJob := e.submit(tok)

	// Page 2: limit=3 -> 2 remaining jobs (1, 0), NON-FULL page => next_cursor MUST be nil (kills M1!).
	p2 := e.list(tok, "?limit=3&after="+*p1.Next)
	if got := pageIDs(p2); got != "job_tie_1 job_tie_0" {
		t.Fatalf("page 2 = %q, want 'job_tie_1 job_tie_0'", got)
	}
	if p2.Next != nil {
		t.Fatalf("non-full page (2 < 3) returned non-nil next_cursor: %q", *p2.Next)
	}
	if strings.Contains(pageIDs(p2), newJob) {
		t.Fatalf("new job %s submitted between pages leaked into page 2", newJob)
	}
}
