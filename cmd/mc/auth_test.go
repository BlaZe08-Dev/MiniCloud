package main

import (
	"context"
	"io"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// authCoordinator serves the real api.Server with auth on over the coordinator's TLS config, with an
// admin token in a 0600 file. It returns the URL, the CA file and the admin token file.
func authCoordinator(t *testing.T) (url, caFile, adminFile string) {
	t.Helper()
	url, caFile, repo := authCoordinatorRepo(t)
	raw, hash, _ := storage.NewAPIToken()
	if err := repo.BootstrapAdmin(context.Background(), &storage.APIClient{ID: "cl_admin", Name: "admin"},
		&storage.APIToken{ID: "tok_admin", Hash: hash}, time.Hour); err != nil {
		t.Fatal(err)
	}
	adminFile = filepath.Join(t.TempDir(), "admin.token")
	if err := os.WriteFile(adminFile, []byte(raw+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return url, caFile, adminFile
}

// authCoordinatorRepo is authCoordinator without the admin; it returns the repository too.
func authCoordinatorRepo(t *testing.T) (url, caFile string, repo *storage.InMemoryRepository) {
	t.Helper()
	dir, now := t.TempDir(), time.Now()
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	c, k := ca.Server(t, now, "127.0.0.1")
	srvF := pkitest.Write(t, dir, "server", c, k)
	cfg, err := pki.ServerTLSConfig(srvF.Cert, srvF.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	repo = storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	iss, err := pki.LoadIssuer(caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(api.NewServer("127.0.0.1:0", svc, api.WithAuth(repo), api.WithNodeIssuer(iss)).Handler())
	srv.TLS = cfg
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.URL, caF.Cert, repo
}

// run calls one mc command and returns stdout, stderr and the exit code (0 when exitFunc was not called).
func run(t *testing.T, f func([]string), args ...string) (string, string, int) {
	t.Helper()
	out, errb := setupTestIO(t)
	code := 0
	exitFunc = func(c int) {
		if code == 0 {
			code = c
		}
	}
	f(args)
	return out.String(), errb.String(), code
}

// TestMC_AdminAndTokenEndToEnd: over TLS with auth on, mc creates a client and a token (printed once,
// alone on stdout), submits and reads a job with that token from MINICLOUD_TOKEN_FILE, refuses an
// expiry above one year, lists tokens without any token, revokes the token, after which the same
// submit is refused 401. The token file with group read is refused before any request.
func TestMC_AdminAndTokenEndToEnd(t *testing.T) {
	url, caFile, adminFile := authCoordinator(t)
	t.Setenv("MINICLOUD_COORDINATOR_URL", url)
	t.Setenv("MINICLOUD_CA_FILE", caFile)
	t.Setenv("MINICLOUD_TOKEN", "")
	t.Setenv("MINICLOUD_TOKEN_FILE", adminFile)

	if out, errs, code := run(t, handleAdmin, "client", "create", "ci"); code != 0 || !strings.Contains(out, `"name":"ci"`) {
		t.Fatalf("client create: %d %q %q", code, out, errs)
	}
	if _, errs, code := run(t, handleAdmin, "token", "create", "--client", "ci", "--expires", "8761h"); code == 0 || !strings.Contains(errs, "8760h") {
		t.Fatalf("expiry above 1 year: %d %q", code, errs)
	}
	out, errs, code := run(t, handleAdmin, "token", "create", "--client", "ci")
	tok := strings.TrimSpace(out)
	if code != 0 || !storage.WellFormedAPIToken(tok) || strings.Contains(errs, tok) {
		t.Fatalf("token create: %d stdout %q stderr %q", code, out, errs)
	}
	if out, _, code := run(t, handleAdmin, "token", "list"); code != 0 || strings.Contains(out, "mct_") || !strings.Contains(out, "cl_admin") {
		t.Fatalf("token list: %d %q", code, out)
	}

	ciFile := filepath.Join(t.TempDir(), "ci.token")
	if err := os.WriteFile(ciFile, []byte(tok), 0o640); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINICLOUD_TOKEN_FILE", ciFile)
	if _, errs, code := run(t, handleSubmit, "--task", "echo", "--payload", `{"message":"hi"}`); code == 0 || !strings.Contains(errs, "mode") || strings.Contains(errs, tok) {
		t.Fatalf("group-readable token file: %d %q", code, errs)
	}
	_ = os.Chmod(ciFile, 0o600)
	out, errs, code = run(t, handleSubmit, "--task", "echo", "--payload", `{"message":"hi"}`)
	if code != 0 || !strings.Contains(out, "Job Submitted") {
		t.Fatalf("submit with the ci token: %d %q %q", code, out, errs)
	}
	jobID := strings.TrimSpace(strings.TrimPrefix(strings.Split(out, "\n")[1], "  ID:"))
	if out, errs, code := run(t, handleGet, jobID); code != 0 || !strings.Contains(out, jobID) {
		t.Fatalf("get own job: %d %q %q", code, out, errs)
	}

	t.Setenv("MINICLOUD_TOKEN_FILE", adminFile)
	out, _, _ = run(t, handleAdmin, "token", "list")
	var tokID string
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 1 && strings.HasPrefix(f[1], "cl_") && f[1] != "cl_admin" { // the ci client's token
			tokID = f[0]
		}
	}
	if _, errs, code := run(t, handleAdmin, "token", "revoke", tokID); code != 0 {
		t.Fatalf("revoke %q: %d %q", tokID, code, errs)
	}
	t.Setenv("MINICLOUD_TOKEN_FILE", ciFile)
	if _, errs, code := run(t, handleSubmit, "--task", "echo", "--payload", `{}`); code == 0 || !strings.Contains(errs, "401") || strings.Contains(errs, tok) {
		t.Fatalf("revoked token: %d %q", code, errs)
	}
}
