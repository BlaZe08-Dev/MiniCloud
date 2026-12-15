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
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// openUntilV3_2c is every route that needs no credential with auth on after V3-2b: health, and the
// worker and node write routes, which get node certificates in V3-2c. A new open route must be
// added here on purpose.
var openUntilV3_2c = []string{
	"GET /healthz",
	"GET /readyz",
	"POST /v1/workers/register",
	"POST /v1/workers/{id}/heartbeat",
	"POST /v1/workers/{id}/poll",
	"POST /v1/jobs/{id}/attempts/{attempt_id}/result",
	"POST /v1/jobs/{id}/attempts/{attempt_id}/renew",
	"POST /v1/jobs/{id}/attempts/{attempt_id}/decline",
	"POST /v1/nodes/register",
	"POST /v1/nodes/{node_id}/telemetry",
}

var wildcard = regexp.MustCompile(`\{[a-z_]+\}`)

// TestAuth_EveryRouteNeedsACredential is the ADR-0025 Section 14 walk: with auth on (and the node
// routes on), every registered route outside openUntilV3_2c answers 401 to a request without a
// credential, and so does an unregistered path; every open route is not 401. The route table must
// hold exactly the routes the mux serves (handle records both), so no route escapes the walk.
func TestAuth_EveryRouteNeedsACredential(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	s := NewServer("127.0.0.1:0", svc, WithLocalOnly(true), WithAuth(repo))
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	var open []string
	for pattern, a := range s.access {
		if a.open {
			open = append(open, pattern)
		}
	}
	slices.Sort(open)
	want := slices.Sorted(slices.Values(openUntilV3_2c))
	if !slices.Equal(open, want) {
		t.Fatalf("open routes = %v\nwant %v", open, want)
	}
	if len(s.access) != 23 {
		t.Fatalf("%d routes registered, want 23 (17 existing + 6 admin); update this walk for a new route", len(s.access))
	}

	for pattern, a := range s.access {
		method, path, _ := strings.Cut(pattern, " ")
		req, _ := http.NewRequest(method, ts.URL+wildcard.ReplaceAllString(path, "x1"), strings.NewReader("{}"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if a.open == (resp.StatusCode == http.StatusUnauthorized) {
			t.Errorf("%s without a credential: %d (open=%v)", pattern, resp.StatusCode, a.open)
		}
	}
	for _, p := range []string{"/v1/nope", "/v1/admin/audit", "/v1/jobs"} { // unknown path; unbuilt admin route; wrong method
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
