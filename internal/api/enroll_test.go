package api_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// mtlsEnv is the real api.Server with auth on and enrollment on, behind the production listener
// tls.Config (pki.ServerTLSConfig: TLS 1.3, VerifyClientCertIfGiven against the MiniCloud CA), on a
// non-loopback bind address, as MINICLOUD_AUTH_MODE=on runs after V3-2c.
type mtlsEnv struct {
	t      *testing.T
	repo   *storage.InMemoryRepository
	ca     *pkitest.CA
	caFile string
	srv    *httptest.Server
	admin  string // admin bearer token
}

func newMTLSEnv(t *testing.T, opts ...api.Option) *mtlsEnv {
	t.Helper()
	return newMTLSEnvServedBy(t, func(s *api.Server, tlsCfg *tls.Config) *httptest.Server {
		srv := httptest.NewUnstartedServer(s.Handler())
		srv.TLS = tlsCfg
		srv.StartTLS()
		return srv
	}, opts...)
}

// newMTLSEnvServedBy is newMTLSEnv with the server started by serve.
func newMTLSEnvServedBy(t *testing.T, serve func(*api.Server, *tls.Config) *httptest.Server, opts ...api.Option) *mtlsEnv {
	t.Helper()
	now := time.Now()
	dir := t.TempDir()
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	sc, sk := ca.Server(t, now, "127.0.0.1")
	sf := pkitest.Write(t, dir, "server", sc, sk)
	tlsCfg, err := pki.ServerTLSConfig(sf.Cert, sf.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	iss, err := pki.LoadIssuer(caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	srv := serve(api.NewServer("0.0.0.0:8080", svc, append([]api.Option{api.WithAuth(repo), api.WithNodeIssuer(iss)}, opts...)...), tlsCfg)
	t.Cleanup(srv.Close)
	e := &mtlsEnv{t: t, repo: repo, ca: ca, caFile: caF.Cert, srv: srv}
	raw, hash, _ := storage.NewAPIToken()
	if err := repo.BootstrapAdmin(context.Background(), &storage.APIClient{ID: "cl_admin", Name: "admin"}, &storage.APIToken{ID: "tok_admin", Hash: hash}, time.Hour); err != nil {
		t.Fatal(err)
	}
	e.admin = raw
	return e
}

// clientFor is an http.Client that trusts only the MiniCloud CA and presents cert (nil: none).
func (e *mtlsEnv) clientFor(cert *tls.Certificate) *http.Client {
	e.t.Helper()
	rt, err := pki.NodeClientTransport(e.srv.URL, e.caFile, cert)
	if err != nil {
		e.t.Fatal(err)
	}
	return &http.Client{Transport: rt, Timeout: 10 * time.Second}
}

type nresp struct {
	status int
	code   string
	body   string
}

// call sends one request with cert (may be nil) and bearer token (may be "").
func (e *mtlsEnv) call(cert *tls.Certificate, tok, method, path, body string) nresp {
	e.t.Helper()
	r, err := e.try(cert, tok, method, path, body)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	return r
}

func (e *mtlsEnv) try(cert *tls.Certificate, tok, method, path, body string) (nresp, error) {
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := e.clientFor(cert).Do(req)
	if err != nil {
		return nresp{}, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(b, &env)
	return nresp{resp.StatusCode, env.Error.Code, string(b)}, nil
}

// enrollToken creates an enrollment token through the admin route; node "" is unbound.
func (e *mtlsEnv) enrollToken(node, expires string) (raw, id string) {
	e.t.Helper()
	body := map[string]any{}
	if node != "" {
		body["node_id"] = node
	}
	if expires != "" {
		body["expires"] = expires
	}
	b, _ := json.Marshal(body)
	r := e.call(nil, e.admin, "POST", "/v1/admin/enroll-tokens", string(b))
	if r.status != http.StatusCreated {
		e.t.Fatalf("create enroll token: %d %s", r.status, r.body)
	}
	var out struct{ Token, ID string }
	_ = json.Unmarshal([]byte(r.body), &out)
	return out.Token, out.ID
}

type enrolled struct {
	cert        *tls.Certificate
	fingerprint string
}

// enrollWith posts a CSR for node with token over server-authenticated TLS.
func (e *mtlsEnv) enrollWith(token, node string, csr []byte) nresp {
	e.t.Helper()
	b, _ := json.Marshal(map[string]string{"token": token, "node_id": node, "display_name": "desk", "csr": string(csr)})
	return e.call(nil, "", "POST", "/v1/enroll", string(b))
}

// enroll enrolls node with a fresh key and returns its certificate pair (state pending).
func (e *mtlsEnv) enroll(token, node string) enrolled {
	e.t.Helper()
	key, csr, err := pki.NewNodeKey(node)
	if err != nil {
		e.t.Fatal(err)
	}
	r := e.enrollWith(token, node, csr)
	if r.status != http.StatusCreated {
		e.t.Fatalf("enroll %s: %d %s", node, r.status, r.body)
	}
	var out struct {
		Certificate, State string
		Fingerprint        string `json:"fingerprint_sha256"`
	}
	_ = json.Unmarshal([]byte(r.body), &out)
	if out.State != storage.NodeStatePending {
		e.t.Fatalf("enrolled state %q, want pending", out.State)
	}
	pair, err := tls.X509KeyPair([]byte(out.Certificate), key)
	if err != nil {
		e.t.Fatal(err)
	}
	if pki.Fingerprint([]byte(out.Certificate)) != out.Fingerprint {
		e.t.Fatalf("returned fingerprint %s is not the certificate's", out.Fingerprint)
	}
	return enrolled{&pair, out.Fingerprint}
}

func (e *mtlsEnv) approve(node, fingerprint string) nresp {
	e.t.Helper()
	return e.call(nil, e.admin, "POST", "/v1/admin/nodes/"+node+"/approve", `{"fingerprint_sha256":"`+fingerprint+`"}`)
}

// approvedNode enrolls and approves node.
func (e *mtlsEnv) approvedNode(node string) enrolled {
	e.t.Helper()
	tok, _ := e.enrollToken("", "")
	n := e.enroll(tok, node)
	if r := e.approve(node, n.fingerprint); r.status != http.StatusOK {
		e.t.Fatalf("approve: %d %s", r.status, r.body)
	}
	return n
}

func regBody(id, node string) string {
	nodeField := ""
	if node != "" {
		nodeField = `,"node_id":"` + node + `"`
	}
	return `{"id":"` + id + `","total_slots":1,"supported_tasks":["echo"]` + nodeField + `}`
}

// TestEnroll_TokenVectors (ADR-0025 Section 6.2, A5): an unknown, malformed, reused, revoked or
// expired enrollment token, and a token bound to another node, all get the one 401 body; a CSR with
// an RSA key gets 400 and does not consume the token. Positive control: the same request with a valid
// token is 201 pending.
func TestEnroll_TokenVectors(t *testing.T) {
	e := newMTLSEnv(t)
	n1 := nid(1)
	tok, _ := e.enrollToken("", "")
	_, rsaCSR := rsaCSRPEM(t)
	if r := e.enrollWith(tok, n1, rsaCSR); r.status != http.StatusBadRequest {
		t.Fatalf("RSA CSR: %d %s", r.status, r.body)
	}
	e.enroll(tok, n1) // control; also proves the bad CSR did not consume the token

	_, csr, _ := pki.NewNodeKey(nid(2))
	unknown, _, _ := storage.NewEnrollToken()
	revoked, revID := e.enrollToken("", "")
	if r := e.call(nil, e.admin, "POST", "/v1/admin/enroll-tokens/"+revID+"/revoke", ""); r.status != http.StatusOK {
		t.Fatalf("revoke: %d %s", r.status, r.body)
	}
	expired, _ := e.enrollToken("", "1ms")
	time.Sleep(20 * time.Millisecond)
	bound, _ := e.enrollToken(nid(9), "")
	for name, token := range map[string]string{
		"unknown": unknown, "malformed": "mce_short", "api token": e.admin, "reused": tok, "revoked": revoked,
		"expired": expired, "bound to another node": bound, "empty": "",
	} {
		r := e.enrollWith(token, nid(2), csr)
		if r.status != http.StatusUnauthorized || r.body != unauthBody {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	if cs, _ := e.repo.ListNodeCredentials(context.Background()); len(cs) != 1 {
		t.Fatalf("%d credentials, want only the control's", len(cs))
	}
	// Admin-only token creation; expiry bounds.
	if r := e.call(nil, e.admin, "POST", "/v1/admin/enroll-tokens", `{"expires":"25h"}`); r.status != http.StatusBadRequest {
		t.Errorf("25h expiry: %d", r.status)
	}
	reader := e.clientToken("reader", storage.ScopeClusterRead)
	if r := e.call(nil, reader, "POST", "/v1/admin/enroll-tokens", `{}`); r.status != http.StatusForbidden || r.code != "FORBIDDEN" {
		t.Errorf("non-admin creates enroll token: %d %s", r.status, r.body)
	}
	// Unbound token for an enrolled node: 409; the bound re-key token works (A6).
	again, _ := e.enrollToken("", "")
	_, csr1, _ := pki.NewNodeKey(n1)
	if r := e.enrollWith(again, n1, csr1); r.status != http.StatusConflict || r.code != "NODE_ALREADY_ENROLLED" {
		t.Errorf("unbound token for enrolled node: %d %s", r.status, r.body)
	}
}

func (e *mtlsEnv) clientToken(name string, scopes ...string) string {
	e.t.Helper()
	if err := e.repo.CreateClient(context.Background(), &storage.APIClient{ID: "cl_" + name, Name: name, Scopes: scopes}); err != nil {
		e.t.Fatal(err)
	}
	raw, hash, _ := storage.NewAPIToken()
	if err := e.repo.CreateToken(context.Background(), name, &storage.APIToken{ID: "tok_" + name, Hash: hash}, time.Hour); err != nil {
		e.t.Fatal(err)
	}
	return raw
}

// nodeRoutes are every route a node calls, with a body that would succeed for an approved node n
// whose worker is w (the attempt routes name a missing job: the point is the answer before any handler).
func nodeRoutes(n, w string) [][3]string {
	return [][3]string{
		{"POST", "/v1/workers/register", regBody(w, "")},
		{"POST", "/v1/workers/" + w + "/heartbeat", `{"available_slots":1}`},
		{"POST", "/v1/workers/" + w + "/poll", ""},
		{"POST", "/v1/jobs/j1/attempts/a1/result", `{"lease_token":"x","worker_id":"` + w + `","exit_code":0,"output":""}`},
		{"POST", "/v1/jobs/j1/attempts/a1/renew", `{"lease_token":"x","worker_id":"` + w + `"}`},
		{"POST", "/v1/jobs/j1/attempts/a1/decline", `{"lease_token":"x","worker_id":"` + w + `","reason":"insufficient_memory"}`},
		{"POST", "/v1/nodes/register", nodeBody(n, 1<<30)},
		{"POST", "/v1/nodes/" + n + "/telemetry", telBody("11111111-1111-4111-8111-111111111111", 1, 0)},
		{"POST", "/v1/enroll/renew", `{"csr":""}`},
	}
}

// TestEnroll_PendingNodeOnlyStatus (Section 6.2 step 6, Section 11): a pending node gets 403
// NODE_PENDING_APPROVAL on every node route, renewal included, and no worker or node row is written;
// GET /v1/enroll/status answers pending. Positive control: after approval the same requests work.
func TestEnroll_PendingNodeOnlyStatus(t *testing.T) {
	e := newMTLSEnv(t)
	n := nid(1)
	tok, _ := e.enrollToken("", "")
	p := e.enroll(tok, n)
	if r := e.call(p.cert, "", "GET", "/v1/enroll/status", ""); r.status != http.StatusOK || !strings.Contains(r.body, `"state":"pending"`) {
		t.Fatalf("status while pending: %d %s", r.status, r.body)
	}
	for _, rt := range nodeRoutes(n, "w1") {
		if r := e.call(p.cert, "", rt[0], rt[1], rt[2]); r.status != http.StatusForbidden || r.code != "NODE_PENDING_APPROVAL" {
			t.Errorf("pending %s %s: %d %s", rt[0], rt[1], r.status, r.body)
		}
	}
	for _, path := range []string{"/v1/workers", "/v1/nopath"} {
		if r := e.call(p.cert, "", "GET", path, ""); r.status != http.StatusForbidden || r.code != "NODE_PENDING_APPROVAL" {
			t.Errorf("pending GET %s: %d %s", path, r.status, r.body)
		}
	}
	if ws, _ := e.repo.ListWorkers(context.Background()); len(ws) != 0 {
		t.Fatalf("pending node wrote %d workers", len(ws))
	}
	if v, err := e.repo.GetNode(context.Background(), n); err != nil || v.Hardware != nil {
		t.Fatalf("pending node wrote hardware: %+v %v", v, err)
	}

	if r := e.approve(n, p.fingerprint); r.status != http.StatusOK {
		t.Fatalf("approve: %d %s", r.status, r.body)
	}
	if r := e.call(p.cert, "", "GET", "/v1/enroll/status", ""); !strings.Contains(r.body, `"state":"approved"`) {
		t.Fatalf("status after approval: %s", r.body)
	}
	for _, rt := range nodeRoutes(n, "w1")[:3] {
		if r := e.call(p.cert, "", rt[0], rt[1], rt[2]); r.status != http.StatusOK && r.status != http.StatusNoContent {
			t.Errorf("approved %s %s: %d %s", rt[0], rt[1], r.status, r.body)
		}
	}
	if r := e.call(p.cert, "", "POST", "/v1/nodes/register", nodeBody(n, 1<<30)); r.status != http.StatusOK {
		t.Errorf("approved node register: %d %s", r.status, r.body)
	}
}

// TestEnroll_ApproveRules (Section 6.2 step 7): approval needs admin (a cluster:read token and a node
// certificate get 403 and nothing changes); a fingerprint that is not the pending credential's, a
// second approval, and a node with nothing pending get 409 NODE_NOT_PENDING. Control: admin with the
// right fingerprint is 200.
func TestEnroll_ApproveRules(t *testing.T) {
	e := newMTLSEnv(t)
	n, other := nid(1), nid(2)
	tok, _ := e.enrollToken("", "")
	p := e.enroll(tok, n)
	o := e.approvedNode(other)
	body := `{"fingerprint_sha256":"` + p.fingerprint + `"}`
	reader := e.clientToken("reader", storage.ScopeClusterRead, storage.ScopeJobsSubmit)
	if r := e.call(nil, reader, "POST", "/v1/admin/nodes/"+n+"/approve", body); r.status != http.StatusForbidden || r.code != "FORBIDDEN" {
		t.Errorf("non-admin approve: %d %s", r.status, r.body)
	}
	if r := e.call(o.cert, "", "POST", "/v1/admin/nodes/"+n+"/approve", body); r.status != http.StatusForbidden || r.code != "FORBIDDEN" {
		t.Errorf("node certificate approves: %d %s", r.status, r.body)
	}
	if r := e.approve(n, o.fingerprint); r.status != http.StatusConflict || r.code != "NODE_NOT_PENDING" {
		t.Errorf("wrong fingerprint: %d %s", r.status, r.body)
	}
	if r := e.approve(nid(3), p.fingerprint); r.status != http.StatusConflict || r.code != "NODE_NOT_PENDING" {
		t.Errorf("node with nothing pending: %d %s", r.status, r.body)
	}
	if r := e.approve(n, "sha256:zz"); r.status != http.StatusBadRequest {
		t.Errorf("malformed fingerprint: %d", r.status)
	}
	if r := e.call(p.cert, "", "GET", "/v1/enroll/status", ""); !strings.Contains(r.body, `"pending"`) {
		t.Fatalf("a refused approval changed the state: %s", r.body)
	}
	if r := e.approve(n, p.fingerprint); r.status != http.StatusOK || !strings.Contains(r.body, `"state":"approved"`) {
		t.Fatalf("control: %d %s", r.status, r.body)
	}
	if r := e.approve(n, p.fingerprint); r.status != http.StatusConflict || r.code != "NODE_NOT_PENDING" {
		t.Errorf("second approval: %d %s", r.status, r.body)
	}
	r := e.call(nil, e.admin, "GET", "/v1/admin/nodes/credentials", "")
	if r.status != http.StatusOK || !strings.Contains(r.body, p.fingerprint) || strings.Count(r.body, `"state":"approved"`) < 2 {
		t.Fatalf("list: %d %s", r.status, r.body)
	}
}

// TestEnroll_RevokeAndRejection (Sections 6.2 step 8 and 6.4, AM-7): revoking a pending node is the
// rejection: its certificate gets 401 on status and every route, and approve answers 409. Revoking an
// approved node: the next request with its certificate is 401 (positive control: 200 before).
func TestEnroll_RevokeAndRejection(t *testing.T) {
	e := newMTLSEnv(t)
	n, a := nid(1), nid(2)
	tok, _ := e.enrollToken("", "")
	p := e.enroll(tok, n)
	if r := e.call(p.cert, "", "GET", "/v1/enroll/status", ""); r.status != http.StatusOK {
		t.Fatalf("control: %d", r.status)
	}
	if r := e.call(nil, e.admin, "POST", "/v1/admin/nodes/"+n+"/revoke", ""); r.status != http.StatusOK || !strings.Contains(r.body, `"was_pending":true`) {
		t.Fatalf("reject: %d %s", r.status, r.body)
	}
	for _, rt := range append(nodeRoutes(n, "w1"), [3]string{"GET", "/v1/enroll/status", ""}) {
		if r := e.call(p.cert, "", rt[0], rt[1], rt[2]); r.status != http.StatusUnauthorized || r.body != unauthBody {
			t.Errorf("rejected %s %s: %d %s", rt[0], rt[1], r.status, r.body)
		}
	}
	if r := e.approve(n, p.fingerprint); r.status != http.StatusConflict {
		t.Errorf("approve after rejection: %d", r.status)
	}

	ap := e.approvedNode(a)
	if r := e.call(ap.cert, "", "POST", "/v1/workers/register", regBody("wa", "")); r.status != http.StatusOK {
		t.Fatalf("control: %d %s", r.status, r.body)
	}
	if r := e.call(nil, e.admin, "POST", "/v1/admin/nodes/"+a+"/revoke", ""); r.status != http.StatusOK || !strings.Contains(r.body, `"was_pending":false`) {
		t.Fatalf("revoke: %d %s", r.status, r.body)
	}
	if r := e.call(ap.cert, "", "POST", "/v1/workers/wa/poll", ""); r.status != http.StatusUnauthorized || r.body != unauthBody {
		t.Errorf("revoked node poll: %d %s", r.status, r.body)
	}
	if r := e.call(nil, e.admin, "POST", "/v1/admin/nodes/"+nid(7)+"/revoke", ""); r.status != http.StatusNotFound {
		t.Errorf("revoke unknown node: %d", r.status)
	}
}

// TestEnroll_RenewKeepsApprovalReKeyNeedsApproval (Section 4.5, 6.3): an approved node's renewal gives
// a new, approved certificate for a new key, and both certificates work; a re-key with a token bound
// to the node gives a pending credential that must be approved, while the old one keeps working.
func TestEnroll_RenewKeepsApprovalReKeyNeedsApproval(t *testing.T) {
	e := newMTLSEnv(t)
	n := nid(1)
	old := e.approvedNode(n)
	key, csr, _ := pki.NewNodeKey(n)
	r := e.call(old.cert, "", "POST", "/v1/enroll/renew", `{"csr":`+jsonString(string(csr))+`}`)
	if r.status != http.StatusOK || !strings.Contains(r.body, `"state":"approved"`) {
		t.Fatalf("renew: %d %s", r.status, r.body)
	}
	var out struct{ Certificate string }
	_ = json.Unmarshal([]byte(r.body), &out)
	renewed, err := tls.X509KeyPair([]byte(out.Certificate), key)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*tls.Certificate{"old": old.cert, "renewed": &renewed} {
		if r := e.call(c, "", "POST", "/v1/workers/register", regBody("w1", "")); r.status != http.StatusOK {
			t.Errorf("%s certificate: %d %s", name, r.status, r.body)
		}
	}
	if _, rsaCSR := rsaCSRPEM(t); true {
		if r := e.call(old.cert, "", "POST", "/v1/enroll/renew", `{"csr":`+jsonString(string(rsaCSR))+`}`); r.status != http.StatusBadRequest {
			t.Errorf("renew with RSA CSR: %d", r.status)
		}
	}

	bound, _ := e.enrollToken(n, "")
	rekeyed := e.enroll(bound, n)
	if r := e.call(rekeyed.cert, "", "POST", "/v1/workers/register", regBody("w1", "")); r.code != "NODE_PENDING_APPROVAL" {
		t.Fatalf("re-keyed certificate before approval: %d %s", r.status, r.body)
	}
	if r := e.call(old.cert, "", "POST", "/v1/workers/w1/heartbeat", `{"available_slots":1}`); r.status != http.StatusOK {
		t.Fatalf("old certificate during re-key: %d %s", r.status, r.body)
	}
	if r := e.approve(n, rekeyed.fingerprint); r.status != http.StatusOK {
		t.Fatalf("approve re-key: %d %s", r.status, r.body)
	}
	if r := e.call(rekeyed.cert, "", "POST", "/v1/workers/w1/heartbeat", `{"available_slots":1}`); r.status != http.StatusOK {
		t.Fatalf("re-keyed certificate after approval: %d %s", r.status, r.body)
	}
}

// rsaCSRPEM is a well-formed, signed CSR with an RSA key (refused: ECDSA P-256 only).
func rsaCSRPEM(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, k)
	if err != nil {
		t.Fatal(err)
	}
	return k, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// TestMTLS_Vectors (Sections 4.1, 6.5, 7.3, 11; AM-7): a node route without a client certificate is
// 401, and with only a bearer token (even admin) is 403; a certificate from a foreign CA and an
// expired one fail the TLS handshake; a node certificate on a client route or an admin route is 403,
// and does not stand in for a token. Positive controls: the node's own register, the token's own submit.
func TestMTLS_Vectors(t *testing.T) {
	e := newMTLSEnv(t)
	n := nid(1)
	ok := e.approvedNode(n)
	if r := e.call(ok.cert, "", "POST", "/v1/workers/register", regBody("w1", "")); r.status != http.StatusOK {
		t.Fatalf("control: %d %s", r.status, r.body)
	}
	if r := e.call(nil, "", "POST", "/v1/workers/register", regBody("w1", "")); r.status != http.StatusUnauthorized || r.body != unauthBody {
		t.Errorf("no certificate: %d %s", r.status, r.body)
	}
	for _, rt := range nodeRoutes(n, "w1") {
		if r := e.call(nil, e.admin, rt[0], rt[1], rt[2]); r.status != http.StatusForbidden || r.code != "FORBIDDEN" {
			t.Errorf("token only %s %s: %d %s", rt[0], rt[1], r.status, r.body)
		}
	}
	now := time.Now()
	foreign := pkitest.NewOtherCA(t, now).Client(t, now.Add(-time.Hour), now.Add(time.Hour))
	expired := e.ca.Client(t, now.Add(-2*time.Hour), now.Add(-time.Hour))
	for name, c := range map[string]tls.Certificate{"foreign CA": foreign, "expired": expired, "control": *ok.cert} {
		// GetClientCertificate sends the certificate even when it does not match the server's
		// acceptable CAs (Go's client would otherwise silently send none).
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM(e.ca.CertPEM)
		cl := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool,
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &c, nil }}}}
		resp, err := cl.Get(e.srv.URL + "/v1/enroll/status")
		if err == nil {
			resp.Body.Close()
		}
		if (err == nil) != (name == "control") {
			t.Errorf("%s certificate: handshake error %v", name, err)
		}
	}
	if r := e.call(nil, e.admin, "POST", "/v1/jobs", echoJob); r.status != http.StatusCreated {
		t.Fatalf("token control: %d %s", r.status, r.body)
	}
	for _, rt := range [][3]string{{"POST", "/v1/jobs", echoJob}, {"GET", "/v1/workers", ""}, {"GET", "/v1/nodes", ""},
		{"GET", "/v1/jobs/j1", ""}, {"GET", "/v1/admin/tokens", ""}} {
		if r := e.call(ok.cert, "", rt[0], rt[1], rt[2]); r.status != http.StatusForbidden || r.code != "FORBIDDEN" {
			t.Errorf("node certificate on %s %s: %d %s", rt[0], rt[1], r.status, r.body)
		}
		// The certificate wins over a token sent with it (Section 5.3 order), so it does not add scopes.
		if r := e.call(ok.cert, e.admin, rt[0], rt[1], rt[2]); r.status != http.StatusForbidden {
			t.Errorf("node certificate plus admin token on %s %s: %d", rt[0], rt[1], r.status)
		}
	}
	// A client certificate of the MiniCloud CA that names no node (no URI SAN) is 401.
	noURI := e.ca.Client(t, now.Add(-time.Hour), now.Add(time.Hour))
	if r := e.call(&noURI, "", "GET", "/v1/enroll/status", ""); r.status != http.StatusUnauthorized {
		t.Errorf("certificate without a node: %d", r.status)
	}
}

// TestMTLS_CrossNodeBinding (SEC-070, Section 6.5, A7): node A's valid certificate cannot act as node
// B: not register with B's node_id, not register, heartbeat or poll B's worker, not send telemetry or
// a node registration for B, not commit, renew or decline B's attempt (refused before the repository,
// the job stays RUNNING). Positive controls: B does each of these for itself.
func TestMTLS_CrossNodeBinding(t *testing.T) {
	e := newMTLSEnv(t)
	a, b := nid(1), nid(2)
	ca, cb := e.approvedNode(a).cert, e.approvedNode(b).cert
	must := func(r nresp, status int) {
		t.Helper()
		if r.status != status {
			t.Fatalf("control: %d %s", r.status, r.body)
		}
	}
	must(e.call(ca, "", "POST", "/v1/workers/register", regBody("wa", "")), 200)
	must(e.call(cb, "", "POST", "/v1/workers/register", regBody("wb", b)), 200)
	if w, _ := e.repo.GetWorker(context.Background(), "wa"); w.NodeID == nil || *w.NodeID != a {
		t.Fatalf("wa bound to %v, want the certificate's node", w.NodeID)
	}
	var job struct{ ID string }
	_ = json.Unmarshal([]byte(e.call(nil, e.admin, "POST", "/v1/jobs", echoJob).body), &job)
	jobID := job.ID
	pr := e.call(cb, "", "POST", "/v1/workers/wb/poll", "")
	must(pr, 200)
	var poll struct {
		Assignment struct {
			AttemptID  string `json:"attempt_id"`
			LeaseToken string `json:"lease_token"`
		} `json:"assignment"`
	}
	_ = json.Unmarshal([]byte(pr.body), &poll)
	att := "/v1/jobs/" + jobID + "/attempts/" + poll.Assignment.AttemptID
	lease := `"lease_token":"` + poll.Assignment.LeaseToken + `","worker_id":"wb"`

	for _, c := range []struct {
		name, method, path, body, code string
	}{
		{"register with B's node_id", "POST", "/v1/workers/register", regBody("wa", b), "FORBIDDEN"},
		{"register B's worker", "POST", "/v1/workers/register", regBody("wb", ""), "WORKER_MISMATCH"},
		{"heartbeat B's worker", "POST", "/v1/workers/wb/heartbeat", `{"available_slots":1}`, "WORKER_MISMATCH"},
		{"poll as B's worker", "POST", "/v1/workers/wb/poll", "", "WORKER_MISMATCH"},
		{"node register as B", "POST", "/v1/nodes/register", nodeBody(b, 1<<30), "FORBIDDEN"},
		{"telemetry for B", "POST", "/v1/nodes/" + b + "/telemetry", telBody("11111111-1111-4111-8111-111111111111", 1, 0), "FORBIDDEN"},
		{"renew B's attempt", "POST", att + "/renew", "{" + lease + "}", "WORKER_MISMATCH"},
		{"decline B's attempt", "POST", att + "/decline", "{" + lease + `,"reason":"insufficient_memory"}`, "WORKER_MISMATCH"},
		{"commit B's attempt", "POST", att + "/result", "{" + lease + `,"exit_code":0,"output":"forged"}`, "WORKER_MISMATCH"},
	} {
		if r := e.call(ca, "", c.method, c.path, c.body); r.status != http.StatusForbidden || r.code != c.code {
			t.Errorf("A: %s: %d %s", c.name, r.status, r.body)
		}
	}
	if j, _ := e.repo.GetJob(context.Background(), jobID); j.State != "RUNNING" {
		t.Fatalf("job %s after A's forged requests, want RUNNING", j.State)
	}
	must(e.call(cb, "", "POST", "/v1/workers/wb/heartbeat", `{"available_slots":1}`), 200)
	must(e.call(cb, "", "POST", "/v1/nodes/register", nodeBody(b, 1<<30)), 200)
	must(e.call(cb, "", "POST", att+"/renew", "{"+lease+"}"), 200)
	must(e.call(cb, "", "POST", att+"/result", "{"+lease+`,"exit_code":0,"output":"real"}`), 200)
	if j, _ := e.repo.GetJob(context.Background(), jobID); j.State != "SUCCEEDED" {
		t.Fatalf("job %s after B's commit", j.State)
	}
}

// TestEnroll_TokenNeverLogged (Section 9.3): every log line written while enrollment tokens are
// created, used, refused (unknown, reused, malformed) and revoked, and while a node is approved,
// renewed and revoked, is scanned for the mce_ prefix, the raw tokens, a private key and a CSR body.
// Positive control: the scanner finds an enrollment token planted in a log line.
func TestEnroll_TokenNeverLogged(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(lockedWriter{&buf, &mu}, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	e := newMTLSEnv(t)
	n := nid(1)
	tok, id := e.enrollToken("", "")
	p := e.enroll(tok, n)
	unknown, _, _ := storage.NewEnrollToken()
	_, csr, _ := pki.NewNodeKey(nid(2))
	e.enrollWith(unknown, nid(2), csr)
	e.enrollWith(tok, nid(2), csr)
	e.enrollWith(unknown+"x", nid(2), csr)
	e.call(nil, e.admin, "POST", "/v1/admin/enroll-tokens/"+id+"/revoke", "")
	e.approve(n, p.fingerprint)
	_, csr2, _ := pki.NewNodeKey(n)
	e.call(p.cert, "", "POST", "/v1/enroll/renew", `{"csr":`+jsonString(string(csr2))+`}`)
	e.call(nil, e.admin, "POST", "/v1/admin/nodes/"+n+"/revoke", "")

	mu.Lock()
	logged := buf.String()
	mu.Unlock()
	// V3-2f: audit events are rows (scanned too), no longer log lines.
	evs, err := e.repo.ListAuditEvents(context.Background(), 0, storage.MaxAuditListLimit)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := json.Marshal(evs)
	if !strings.Contains(logged, "authentication failed") || !strings.Contains(string(rows), "node.enrolled") {
		t.Fatalf("no failure line or audit row; the scan would prove nothing:\n%s\n%s", logged, rows)
	}
	logged += string(rows)
	scan := func(log string, raws ...string) []string {
		hits := scanForTokens(log, append(raws, "PRIVATE KEY", "CERTIFICATE REQUEST", storage.EnrollTokenPrefix)...)
		return hits
	}
	if hits := scan(logged, e.admin, tok, unknown); len(hits) != 0 {
		t.Fatalf("secret material in the log: %v\n%s", hits, logged)
	}
	var planted bytes.Buffer
	slog.New(slog.NewJSONHandler(&planted, nil)).Info("planted", "token", unknown)
	if hits := scan(planted.String()); len(hits) == 0 {
		t.Fatal("positive control: the scanner missed a planted enrollment token")
	}
}
