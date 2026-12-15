package integration_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

type pgAuthResp struct {
	status int
	body   string
	ctype  string
}

func pgAuthDo(t *testing.T, method, url, tok, body string) pgAuthResp {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return pgAuthResp{resp.StatusCode, string(b), resp.Header.Get("Content-Type")}
}

// TestPostgresAuth_CrossOwnerAndRevocation is the PostgreSQL twin of TestAuth_CrossOwner and
// TestAuth_RevocationImmediate (ADR-0025 Section 11, make test-db): the job row stores its owner;
// client B gets the missing-job 404 (status, body, content type) on get, attempts and cancel of A's
// job while A gets 200 (positive control); a token revoked in the database is 401 on the next request.
func TestPostgresAuth_CrossOwnerAndRevocation(t *testing.T) {
	_, pool, _ := setupPostgresTestSchema(t)
	repo := postgres.NewRepository(pool)
	svc := coordinator.NewPostgresService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithAuth(repo)).Handler())
	defer ts.Close()
	ctx := context.Background()

	scopes := []string{storage.ScopeJobsSubmit, storage.ScopeJobsRead, storage.ScopeJobsCancel}
	toks := map[string]string{}
	for _, name := range []string{"a", "b"} {
		if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_" + name, Name: name, Scopes: scopes}); err != nil {
			t.Fatal(err)
		}
		raw, hash, _ := storage.NewAPIToken()
		if err := repo.CreateToken(ctx, name, &storage.APIToken{ID: "tok_" + name, Hash: hash}, time.Hour); err != nil {
			t.Fatal(err)
		}
		toks[name] = raw
	}
	r := pgAuthDo(t, "POST", ts.URL+"/v1/jobs", toks["a"], `{"task_type":"echo","payload":{"message":"a"}}`)
	if r.status != http.StatusCreated {
		t.Fatalf("submit: %d %s", r.status, r.body)
	}
	jobID := r.body[strings.Index(r.body, `"id":"`)+6:]
	jobID = jobID[:strings.Index(jobID, `"`)]
	var owner string
	if err := pool.QueryRow(ctx, `SELECT owner_client_id FROM jobs WHERE id = $1`, jobID).Scan(&owner); err != nil || owner != "cl_a" {
		t.Fatalf("stored owner %q %v, want cl_a", owner, err)
	}

	for _, rt := range []struct{ method, suffix string }{{"GET", ""}, {"GET", "/attempts"}, {"POST", "/cancel"}} {
		want := pgAuthDo(t, rt.method, ts.URL+"/v1/jobs/job_does_not_exist"+rt.suffix, toks["b"], "")
		got := pgAuthDo(t, rt.method, ts.URL+"/v1/jobs/"+jobID+rt.suffix, toks["b"], "")
		if got != want || got.status != http.StatusNotFound {
			t.Errorf("B %s %s: %+v, want the missing-job answer %+v", rt.method, rt.suffix, got, want)
		}
	}
	for _, suffix := range []string{"", "/attempts"} {
		if r := pgAuthDo(t, "GET", ts.URL+"/v1/jobs/"+jobID+suffix, toks["a"], ""); r.status != http.StatusOK {
			t.Fatalf("owner GET %s: %d %s", suffix, r.status, r.body)
		}
	}
	var state string
	_ = pool.QueryRow(ctx, `SELECT state FROM jobs WHERE id = $1`, jobID).Scan(&state)
	if state != "QUEUED" {
		t.Fatalf("B's refused cancel changed the job: state %s", state)
	}

	if _, err := repo.RevokeToken(ctx, "tok_a"); err != nil {
		t.Fatal(err)
	}
	if r := pgAuthDo(t, "GET", ts.URL+"/v1/jobs/"+jobID, toks["a"], ""); r.status != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d %s, want 401", r.status, r.body)
	}
}
