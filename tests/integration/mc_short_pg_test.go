package integration_test

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http/httptest"
	"os"
	"os/exec"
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
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// TestPostgresShortCommands_OnlyOwnJobs (V4-S1): the real mc binary over TLS, the real API server and
// PostgreSQL. Two people and an admin: list, last and a short ID reach only the caller's own jobs, two
// "terminals" with different tokens never mix up last, and list --all works for the admin only.
func TestPostgresShortCommands_OnlyOwnJobs(t *testing.T) {
	_, pool, _ := setupPostgresTestSchema(t)
	ctx, dir, now := context.Background(), t.TempDir(), time.Now()
	mc := filepath.Join(dir, "mc")
	if out, err := exec.Command("go", "build", "-o", mc, "../../cmd/mc").CombinedOutput(); err != nil {
		t.Fatalf("build mc: %v\n%s", err, out)
	}
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	c, k := ca.Server(t, now, "127.0.0.1")
	srvF := pkitest.Write(t, dir, "server", c, k)
	cfg, err := pki.ServerTLSConfig(srvF.Cert, srvF.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	repo := postgres.NewRepository(pool)
	svc := coordinator.NewPostgresService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	srv := httptest.NewUnstartedServer(api.NewServer("127.0.0.1:0", svc, api.WithAuth(repo)).Handler())
	srv.TLS, srv.Config.ErrorLog = cfg, log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()

	run := func(who string, args ...string) (string, int) {
		t.Helper()
		cmd := exec.Command(mc, args...)
		// Each person has their own settings directory, made by mc setup below; no environment settings.
		cmd.Env = []string{"XDG_CONFIG_HOME=" + filepath.Join(dir, "home-"+who), "PATH=" + os.Getenv("PATH")}
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		_ = cmd.Run()
		return out.String(), cmd.ProcessState.ExitCode()
	}
	for who, scopes := range map[string][]string{"alice": storage.DefaultClientScopes, "bob": storage.DefaultClientScopes, "root": {storage.ScopeAdmin}} {
		if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_" + who, Name: who, Scopes: scopes}); err != nil {
			t.Fatal(err)
		}
		raw, hash, _ := storage.NewAPIToken()
		if err := repo.CreateToken(ctx, who, &storage.APIToken{ID: "tok_" + who, Hash: hash}, time.Hour); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, who+".token")
		if err := os.WriteFile(file, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, code := run(who, "setup", "--address", srv.URL, "--ca-file", caF.Cert, "--token-file", file); code != 0 {
			t.Fatalf("%s setup: %s", who, out)
		}
	}
	start := func(who string) string {
		t.Helper()
		out, code := run(who, "run", "echo", "hello", who)
		f := strings.Fields(out)
		if code != 0 || len(f) < 3 || !strings.HasPrefix(f[2], "job_") {
			t.Fatalf("%s run: %d %s", who, code, out)
		}
		return f[2]
	}
	a1, b1, a2 := start("alice"), start("bob"), start("alice")
	short := func(id string) string { return id[strings.LastIndex(id, "_")+1:] }

	if out, code := run("alice", "list"); code != 0 || strings.Contains(out, b1) || strings.Index(out, a2) < 0 || strings.Index(out, a2) > strings.Index(out, a1) {
		t.Errorf("alice list: %d\n%s", code, out)
	}
	for who, id := range map[string]string{"alice": a2, "bob": b1} {
		if out, code := run(who, "show", "last"); code != 0 || !strings.Contains(out, id) {
			t.Errorf("%s show last, want %s: %d\n%s", who, id, code, out)
		}
	}
	for _, args := range [][]string{{"show", short(b1)}, {"stop", short(b1)}, {"show", b1}, {"stop", b1}, {"list", "--all"}} {
		if out, code := run("alice", args...); code != 1 || strings.Contains(out, "echo") {
			t.Errorf("alice mc %v: %d\n%s", args, code, out)
		}
	}
	for _, args := range [][]string{{"stop", "last"}, {"stop", short(a1)}} {
		if out, code := run("root", args...); code != 1 || strings.Contains(out, "Stopping") {
			t.Errorf("root mc %v: %d\n%s", args, code, out)
		}
	}
	if out, code := run("root", "list"); code != 0 || strings.Contains(out, "job_") {
		t.Errorf("root list: %d\n%s", code, out)
	}
	if out, code := run("root", "list", "--all"); code != 0 || strings.Count(out, "job_") != 3 {
		t.Errorf("root list --all: %d\n%s", code, out)
	}
	if out, code := run("alice", "stop", short(a1)); code != 0 || !strings.Contains(out, "Stopping job "+a1) {
		t.Errorf("alice stops her own: %d\n%s", code, out)
	}
	var states string
	if err := pool.QueryRow(ctx, `SELECT string_agg(state, ' ' ORDER BY created_at, id) FROM jobs`).Scan(&states); err != nil || states != "CANCELLED QUEUED QUEUED" {
		t.Errorf("states = %q %v, want only alice's first job cancelled", states, err)
	}
	// A question without a terminal is an error; nobody loses access.
	if out, code := run("root", "people", "remove", "bob"); code != 1 || !strings.Contains(out, "--yes") {
		t.Errorf("people remove without a terminal: %d\n%s", code, out)
	}
	if out, code := run("bob", "list"); code != 0 || !strings.Contains(out, b1) {
		t.Errorf("bob list: %d\n%s", code, out)
	}
}
