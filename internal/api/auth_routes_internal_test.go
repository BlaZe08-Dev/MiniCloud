package api

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// openInMiddleware is every route the middleware lets through without a credential after V3-2c:
// health, and POST /v1/enroll, whose enrollment token its handler checks (it still answers 401
// without one). V3-2b also had the worker and node write routes here; V3-2c gives them node
// certificates. A new open route must be added here on purpose.
var openInMiddleware = []string{
	"GET /healthz",
	"GET /readyz",
	"POST /v1/enroll",
}

// healthRoutes are the only routes that answer without any credential (ADR-0025 Section 3.1).
var healthRoutes = []string{"GET /healthz", "GET /readyz"}

var wildcard = regexp.MustCompile(`\{[a-z_]+\}`)

// TestAuth_EveryRouteNeedsACredential is the ADR-0025 Section 14 walk: with auth on (node routes
// on, enrollment on), every registered route except health answers 401 to a request without a
// credential, and so does an unregistered path; health is not 401. The route table must
// hold exactly the routes the mux serves (handle records both), so no route escapes the walk.
func TestAuth_EveryRouteNeedsACredential(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	ca := pkitest.NewCA(t, time.Now())
	iss, err := pki.NewIssuer(ca.CertPEM, ca.KeyPEM, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer("0.0.0.0:0", svc, WithAuth(repo), WithNodeIssuer(iss)) // not local-only: auth serves the node routes
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	var open []string
	for pattern, a := range s.access {
		if a.open {
			open = append(open, pattern)
		}
	}
	slices.Sort(open)
	want := slices.Sorted(slices.Values(openInMiddleware))
	if !slices.Equal(open, want) {
		t.Fatalf("open routes = %v\nwant %v", open, want)
	}
	if len(s.access) != 35 {
		t.Fatalf("%d routes registered, want 35 (17 existing + 6 V3-2b admin + 5 V3-2c admin + 3 enroll + 1 V3-2f audit + 2 V3-3b drain + 1 V4-S1 job list); update this walk for a new route", len(s.access))
	}

	for pattern, a := range s.access {
		method, path, _ := strings.Cut(pattern, " ")
		req, _ := http.NewRequest(method, ts.URL+wildcard.ReplaceAllString(path, "x1"), strings.NewReader("{}"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if health := slices.Contains(healthRoutes, pattern); health == (resp.StatusCode == http.StatusUnauthorized) {
			t.Errorf("%s without a credential: %d (health=%v, open=%v)", pattern, resp.StatusCode, health, a.open)
		}
	}
	for _, p := range []string{"/v1/nope", "/v1/admin/audit", "/v1/jobs"} { // unknown path; an admin route; the job list
		resp, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET %s without a credential: %d, want 401", p, resp.StatusCode)
		}
	}
}
