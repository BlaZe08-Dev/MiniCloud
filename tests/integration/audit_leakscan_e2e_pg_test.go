package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest"
)

// leakHits returns every secret found in text, plus each token prefix and PEM marker found.
func leakHits(text string, secrets []string) []string {
	var hits []string
	for _, s := range append(secrets, storage.APITokenPrefix, storage.EnrollTokenPrefix, "PRIVATE KEY", "CERTIFICATE REQUEST") {
		if s != "" && strings.Contains(text, s) {
			hits = append(hits, s[:min(len(s), 12)]+"...")
		}
	}
	return hits
}

// TestAuditLeakScan_V32FlowRealBinariesPostgres (ADR-0025 Sections 9.1 and 9.3, slice V3-2f; make
// test-db): the whole V3-2 flow with the real coordinator and mc binaries on PostgreSQL with auth on:
// admin bootstrap; client create; token create; a job submitted and cancelled with that token; an
// enrollment token; enroll; approve; a worker registered under the node certificate runs a job (a
// real lease token); certificate renewal; token revoke; client disable; enrollment token revoke; node
// revoke; plus refused credentials (unknown and malformed bearer tokens, an unknown enrollment
// token). Then the coordinator log, every mc output except the two one-time create replies, and every
// audit_events and job_events row are scanned for each raw token, its digest, the lease token, both
// private keys, the CSRs, the mct_/mce_ prefixes and PEM markers. The audit table must hold one row
// per audited action and no authentication failure. Positive control: the same scanner finds every
// planted secret in a text that carries them.
func TestAuditLeakScan_V32FlowRealBinariesPostgres(t *testing.T) {
	schemaURL, pool, _ := setupPostgresTestSchema(t)
	ctx := context.Background()
	dir := t.TempDir()
	bin := func(name string) string {
		p := filepath.Join(dir, name)
		if out, err := exec.Command("go", "build", "-o", p, "../../cmd/"+name).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, out)
		}
		return p
	}
	coordBin, mcBin := bin("coordinator"), bin("mc")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	pkiDir := filepath.Join(dir, "pki")
	if err := os.MkdirAll(pkiDir, 0o700); err != nil {
		t.Fatal(err)
	}
	coordEnv := append(os.Environ(),
		"MINICLOUD_HTTP_ADDR=127.0.0.1:"+strconv.Itoa(port),
		"MINICLOUD_AUTH_MODE=on",
		"MINICLOUD_STORAGE_DRIVER=postgres",
		"MINICLOUD_DATABASE_URL="+schemaURL,
		"MINICLOUD_TLS_CERT_FILE="+filepath.Join(pkiDir, "server.crt"),
		"MINICLOUD_TLS_KEY_FILE="+filepath.Join(pkiDir, "server.key"),
		"MINICLOUD_TLS_CLIENT_CA_FILE="+filepath.Join(pkiDir, "ca.crt"),
		"MINICLOUD_CA_KEY_FILE="+filepath.Join(pkiDir, "ca.key"),
		"MINICLOUD_AUDIT_RETENTION=8760h",
		"MINICLOUD_LOG_LEVEL=debug",
	)
	var scanned bytes.Buffer // every output that must hold no secret
	run := func(env []string, oneTime bool, path string, args ...string) string {
		t.Helper()
		cmd := exec.Command(path, args...)
		cmd.Env = env
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v: %v\nstderr %s", args, err, errb.String())
		}
		scanned.Write(errb.Bytes())
		if !oneTime {
			scanned.Write(out.Bytes())
		}
		return out.String()
	}
	run(coordEnv, false, coordBin, "ca", "init")
	run(coordEnv, false, coordBin, "ca", "issue-server", "--host", "127.0.0.1")
	adminTok := strings.TrimSpace(run(coordEnv, true, coordBin, "admin", "bootstrap"))
	adminFile := filepath.Join(dir, "admin.token")
	if err := os.WriteFile(adminFile, []byte(adminTok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	coordLog := &syncBuf{}
	coord := exec.Command(coordBin)
	coord.Env, coord.Stdout, coord.Stderr = coordEnv, coordLog, coordLog
	if err := sectest.StartCmd(coord); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = coord.Process.Kill(); _ = coord.Wait() })
	url := "https://127.0.0.1:" + strconv.Itoa(port)
	caFile := filepath.Join(pkiDir, "ca.crt")
	rt, err := pki.ClientTransport(url, caFile)
	if err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{Transport: rt, Timeout: 5 * time.Second}
	waitTrue(t, "coordinator ready", func() bool {
		r, err := hc.Get(url + "/readyz")
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == http.StatusOK
	})
	call := func(c *http.Client, tok, method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, url+path, strings.NewReader(body))
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	mcEnv := append(os.Environ(), "MINICLOUD_COORDINATOR_URL="+url, "MINICLOUD_CA_FILE="+caFile, "MINICLOUD_TOKEN=", "MINICLOUD_TOKEN_FILE="+adminFile)
	run(mcEnv, false, mcBin, "admin", "client", "create", "ci")
	ciTok := strings.TrimSpace(run(mcEnv, true, mcBin, "admin", "token", "create", "--client", "ci"))
	ciEnv := append(os.Environ(), "MINICLOUD_COORDINATOR_URL="+url, "MINICLOUD_CA_FILE="+caFile, "MINICLOUD_TOKEN_FILE=", "MINICLOUD_TOKEN="+ciTok)
	jm := regexp.MustCompile(`ID:\s+(\S+)`).FindStringSubmatch(run(ciEnv, false, mcBin, "submit", "--task", "echo", "--payload", `{"message":"queued"}`))
	if jm == nil {
		t.Fatal("no job id from mc submit")
	}
	if s, b := call(hc, ciTok, "POST", "/v1/jobs/"+jm[1]+"/cancel", ""); s != http.StatusOK { // mc has no cancel
		t.Fatalf("cancel: %d %s", s, b)
	}

	// Refused credentials: logged (sampled) as causes, never as values, never as audit rows.
	plantedAPI, _, _ := storage.NewAPIToken()
	plantedEnroll, _, _ := storage.NewEnrollToken()
	for _, tok := range []string{plantedAPI, "mct_malformed-secret-value", plantedEnroll} {
		if s, _ := call(hc, tok, "GET", "/v1/workers", ""); s != http.StatusUnauthorized {
			t.Fatalf("refused token: %d", s)
		}
	}

	enrollTok := strings.TrimSpace(run(mcEnv, true, mcBin, "admin", "enroll-token", "create"))
	const nodeID = "5ca1ab1e-0000-4000-8000-000000000001"
	keyPEM, csrPEM, err := pki.NewNodeKey(nodeID)
	if err != nil {
		t.Fatal(err)
	}
	enrollBody := func(tok string) string {
		b, _ := json.Marshal(map[string]string{"token": tok, "node_id": nodeID, "display_name": "scan", "csr": string(csrPEM)})
		return string(b)
	}
	if s, _ := call(hc, "", "POST", "/v1/enroll", enrollBody(plantedEnroll)); s != http.StatusUnauthorized {
		t.Fatalf("unknown enrollment token: %d", s)
	}
	s, body := call(hc, "", "POST", "/v1/enroll", enrollBody(enrollTok))
	var enrolled struct {
		Certificate string
		Fingerprint string `json:"fingerprint_sha256"`
	}
	if err := json.Unmarshal([]byte(body), &enrolled); s != http.StatusCreated || err != nil {
		t.Fatalf("enroll: %d %s", s, body)
	}
	run(mcEnv, false, mcBin, "admin", "node", "approve", nodeID, "--fingerprint", enrolled.Fingerprint, "--yes")
	nodeClient := func(certPEM string, key []byte) *http.Client {
		pair, err := tls.X509KeyPair([]byte(certPEM), key)
		if err != nil {
			t.Fatal(err)
		}
		nrt, err := pki.NodeClientTransport(url, caFile, &pair)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Client{Transport: nrt, Timeout: 5 * time.Second}
	}
	nc := nodeClient(enrolled.Certificate, keyPEM)

	// A worker under the node certificate runs one job: a real lease token passes through.
	if s, b := call(nc, "", "POST", "/v1/workers/register", `{"id":"w-scan","total_slots":1,"supported_tasks":["echo"]}`); s != http.StatusOK {
		t.Fatalf("register: %d %s", s, b)
	}
	s, body = call(hc, adminTok, "POST", "/v1/jobs", `{"task_type":"echo","payload":{"message":"run"}}`)
	var job struct{ ID string }
	if err := json.Unmarshal([]byte(body), &job); s != http.StatusCreated || err != nil {
		t.Fatalf("submit: %d %s", s, body)
	}
	var poll struct {
		Assignment *struct {
			AttemptID  string `json:"attempt_id"`
			LeaseToken string `json:"lease_token"`
		} `json:"assignment"`
	}
	waitTrue(t, "assignment", func() bool {
		_, b := call(nc, "", "POST", "/v1/workers/w-scan/poll", "")
		return json.Unmarshal([]byte(b), &poll) == nil && poll.Assignment != nil
	})
	lease := poll.Assignment.LeaseToken
	if s, b := call(nc, "", "POST", "/v1/jobs/"+job.ID+"/attempts/"+poll.Assignment.AttemptID+"/result",
		`{"lease_token":"`+lease+`","worker_id":"w-scan","exit_code":0,"output":"done"}`); s != http.StatusOK || lease == "" {
		t.Fatalf("result: %d %s", s, b)
	}

	newKey, newCSR, err := pki.NewNodeKey(nodeID)
	if err != nil {
		t.Fatal(err)
	}
	s, body = call(nc, "", "POST", "/v1/enroll/renew", `{"csr":`+strconv.Quote(string(newCSR))+`}`)
	var renewed struct{ Certificate string }
	if err := json.Unmarshal([]byte(body), &renewed); s != http.StatusOK || err != nil {
		t.Fatalf("renew: %d %s", s, body)
	}
	nodeClient(renewed.Certificate, newKey) // the renewed pair matches

	ids := map[string]string{}
	for _, l := range strings.Split(run(mcEnv, false, mcBin, "admin", "token", "list"), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] != "ID" {
			ids[f[1]] = f[0] // client id -> token id
		}
	}
	var ciID string
	if err := pool.QueryRow(ctx, `SELECT id FROM api_clients WHERE name = 'ci'`).Scan(&ciID); err != nil {
		t.Fatal(err)
	}
	run(mcEnv, false, mcBin, "admin", "token", "revoke", ids[ciID])
	run(mcEnv, false, mcBin, "admin", "client", "revoke", ciID)
	var etID string
	if err := pool.QueryRow(ctx, `SELECT id FROM enrollment_tokens`).Scan(&etID); err != nil {
		t.Fatal(err)
	}
	run(mcEnv, false, mcBin, "admin", "enroll-token", "revoke", etID)
	run(mcEnv, false, mcBin, "admin", "node", "revoke", nodeID)
	auditOut := run(mcEnv, false, mcBin, "admin", "audit", "--limit", "1000")

	// One row per audited action, oldest first; failures are not rows.
	events, err := pool.Query(ctx, `SELECT event || ' ' || actor_kind FROM audit_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var trail []string
	for events.Next() {
		var e string
		_ = events.Scan(&e)
		trail = append(trail, e)
	}
	events.Close()
	want := []string{"admin.bootstrap cli", "client.created client", "token.created client", "enroll_token.created client",
		"node.enrolled enroll_token", "node.approved client", "node.renewed node", "token.revoked client", "client.disabled client",
		"enroll_token.revoked client", "node.revoked client"}
	if strings.Join(trail, "|") != strings.Join(want, "|") {
		t.Fatalf("audit_events:\n%s\nwant:\n%s", strings.Join(trail, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(auditOut, "node.revoked") || !strings.Contains(auditOut, "admin.bootstrap") {
		t.Fatalf("mc admin audit: %q", auditOut)
	}
	var actors int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM job_events WHERE job_id = $1 AND details->>'actor_client_id' = $2`, jm[1], ciID).Scan(&actors); err != nil || actors != 2 {
		t.Fatalf("job_events with the acting client: %d %v, want 2 (submit, cancel)", actors, err)
	}

	var rows string
	if err := pool.QueryRow(ctx, `SELECT coalesce(string_agg(t::text, E'\n'), '') FROM (SELECT * FROM audit_events) t`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	var jobRows string
	if err := pool.QueryRow(ctx, `SELECT coalesce(string_agg(t::text, E'\n'), '') FROM (SELECT * FROM job_events) t`).Scan(&jobRows); err != nil {
		t.Fatal(err)
	}
	digest := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	pemBody := func(p []byte) string { return strings.Split(string(p), "\n")[1] } // first base64 line
	secrets := []string{adminTok, ciTok, enrollTok, plantedAPI, plantedEnroll, "mct_malformed-secret-value", lease,
		digest(adminTok), digest(ciTok), digest(enrollTok), digest(lease), pemBody(keyPEM), pemBody(newKey), pemBody(csrPEM), pemBody(newCSR)}
	logs := coordLog.String()
	if !strings.Contains(logs, "authentication failed") || !strings.Contains(logs, "audit event retention") {
		t.Fatalf("the log has no failure or retention line; the scan would prove little:\n%s", logs)
	}
	for name, text := range map[string]string{"coordinator log": logs, "mc and coordinator command output": scanned.String(),
		"audit_events": rows, "job_events": jobRows} {
		if hits := leakHits(text, secrets); len(hits) != 0 {
			t.Errorf("%s holds secret material %v", name, hits)
		}
	}

	// Positive control: each planted secret is found by the same scanner.
	for _, s := range secrets {
		if len(leakHits("level=INFO msg=x value="+s, []string{s})) == 0 {
			t.Fatal("positive control: the scanner missed a planted secret")
		}
	}
	if hits := leakHits(`{"msg":"x","token":"`+plantedAPI+`"}`+"\n-----BEGIN EC PRIVATE KEY-----", nil); len(hits) != 2 {
		t.Fatalf("positive control: prefix and PEM marker found %v, want 2", hits)
	}
}
