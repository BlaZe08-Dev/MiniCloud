package api

import (
	"slices"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestAuditRead_OnlyTheAuditRoute (V3-5i-audit, ADR-0028 Section 20.2): walks the whole route table
// with the same check the middleware makes (slices.ContainsFunc(a.anyOf, p.Has)). A client holding
// only audit:read passes on GET /v1/admin/audit and on no other credentialed route; an admin client
// passes on every credentialed route, the audit route included.
func TestAuditRead_OnlyTheAuditRoute(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	ca := pkitest.NewCA(t, time.Now())
	iss, err := pki.NewIssuer(ca.CertPEM, ca.KeyPEM, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer("0.0.0.0:0", svc, WithAuth(repo), WithNodeIssuer(iss))

	auditor := &storage.Principal{ClientID: "cl_aud", Scopes: []string{storage.ScopeAuditRead}}
	admin := &storage.Principal{ClientID: "cl_admin", Scopes: []string{storage.ScopeAdmin}}
	const auditRoute = "GET /v1/admin/audit"
	if _, ok := s.access[auditRoute]; !ok {
		t.Fatalf("%s not registered", auditRoute)
	}
	for pattern, a := range s.access {
		if a.open {
			continue
		}
		if got := slices.ContainsFunc(a.anyOf, auditor.Has); got != (pattern == auditRoute) {
			t.Errorf("%s: audit:read admitted=%v, want %v", pattern, got, pattern == auditRoute)
		}
		if len(a.anyOf) > 0 && !slices.ContainsFunc(a.anyOf, admin.Has) {
			t.Errorf("%s: admin not admitted", pattern)
		}
	}
	if auditor.Has(storage.ScopeAdmin) {
		t.Error("audit:read implies admin")
	}
}
