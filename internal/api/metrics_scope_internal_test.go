package api

import (
	"slices"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestMetricsRead_OnlyTheMetricsRoute (ADR-0028 Section 5.3, AM-2): walks the whole route table with
// the middleware's own check (slices.ContainsFunc(a.anyOf, p.Has)). A client holding only
// metrics:read passes on GET /metrics and on no other credentialed route; admin passes everywhere,
// GET /metrics included; GET /metrics admits metrics:read and nothing else, and is neither open nor a node route.
func TestMetricsRead_OnlyTheMetricsRoute(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	ca := pkitest.NewCA(t, time.Now())
	iss, err := pki.NewIssuer(ca.CertPEM, ca.KeyPEM, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer("0.0.0.0:0", svc, WithAuth(repo), WithNodeIssuer(iss), WithMetrics(metrics.NewRegistry()))

	scraper := &storage.Principal{ClientID: "cl_prom", Scopes: []string{storage.ScopeMetricsRead}}
	admin := &storage.Principal{ClientID: "cl_admin", Scopes: []string{storage.ScopeAdmin}}
	a, ok := s.access[MetricsRoute]
	if !ok {
		t.Fatalf("%s not registered", MetricsRoute)
	}
	if a.open || a.node || a.pendingOK || !slices.Equal(a.anyOf, []string{storage.ScopeMetricsRead}) {
		t.Errorf("%s access %+v: must need exactly metrics:read (or admin)", MetricsRoute, a)
	}
	for pattern, a := range s.access {
		if a.open {
			continue
		}
		if got := slices.ContainsFunc(a.anyOf, scraper.Has); got != (pattern == MetricsRoute) {
			t.Errorf("%s: metrics:read admitted=%v, want %v", pattern, got, pattern == MetricsRoute)
		}
		if len(a.anyOf) > 0 && !slices.ContainsFunc(a.anyOf, admin.Has) {
			t.Errorf("%s: admin not admitted", pattern)
		}
	}
	if scraper.Has(storage.ScopeAdmin) || scraper.Has(storage.ScopeAuditRead) {
		t.Error("metrics:read implies another scope")
	}
	if !slices.Contains(storage.AllScopes, storage.ScopeMetricsRead) {
		t.Error("metrics:read is not a known scope: mc admin client create --scopes metrics:read would be refused")
	}
}
