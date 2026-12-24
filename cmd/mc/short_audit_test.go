package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestAudit_V4S1_ResolveWorker_RejectsShortPrefix kills M11 (prefix < 4 chars must not match node IDs).
func TestAudit_V4S1_ResolveWorker_RejectsShortPrefix(t *testing.T) {
	url, requests := replyServer(t, map[string]string{
		"GET /v1/workers": `200 {"workers":[{"id":"w1","node_id":"` + nodeA + `","status":"HEALTHY"}]}`,
	})
	mcEnv(t, url)
	for _, cmd := range []string{"machines pause 111", "machines resume 111", "machines pause 1", "machines resume 11"} {
		_, errs, code := run(t, dispatch, strings.Fields(cmd)...)
		if code != 1 || strings.Contains(strings.Join(requests(), "\n"), "POST") {
			t.Errorf("mc %s should refuse prefix < 4 chars: exit %d %q", cmd, code, errs)
		}
	}
}

// TestAudit_V4S1_Run_RejectsInvalidUTF8 kills M14b (invalid UTF-8 in mc run args must be rejected).
func TestAudit_V4S1_Run_RejectsInvalidUTF8(t *testing.T) {
	url, requests := replyServer(t, oldReplies)
	mcEnv(t, url)
	bad := "hi\xff"
	for _, args := range [][]string{{"run", "echo", bad}, {"run", "sha256_loop", bad}, {"run", "container", image, "--memory", "64MB", "--", bad}} {
		_, errs, code := run(t, dispatch, args...)
		if code != 1 || !strings.Contains(errs, "UTF-8") || len(requests()) != 0 {
			t.Errorf("mc %v: exit %d %q requests=%d, want UTF-8 refusal with no request", args, code, errs, len(requests()))
		}
	}
}

// TestAudit_V4S1_ShortID_PagesAndHostileCursor tests matches on page 1 & page 3, beyond 1000 jobs,
// and a repeating hostile next_cursor that stops after shortIDPages (5) requests.
func TestAudit_V4S1_ShortID_PagesAndHostileCursor(t *testing.T) {
	repo, tok := jobServer(t)
	owner := "cl_alice"
	now := time.Now()
	// 1050 finished jobs (so open-job limit of 1000 is not hit): indices 0..1049 (1049 is newest).
	// Put "dead" on index 1040 (page 1) and index 500 (page 3).
	// Put "cafe" only on index 10 (beyond newest 1000).
	for i := range 1050 {
		id := fmt.Sprintf("job_%d_%012x", i, 0x100000000000+i)
		switch i {
		case 1040, 500:
			id = fmt.Sprintf("job_%d_dead%08x", i, i)
		case 10:
			id = fmt.Sprintf("job_%d_cafe00000010", i)
		}
		at := now.Add(time.Duration(i) * time.Millisecond)
		if err := repo.SubmitJob(context.Background(), &domain.Job{
			ID: id, TaskType: "echo", Payload: []byte(`"x"`), State: domain.StateSucceeded,
			MaxAttempts: 1, TimeoutSeconds: 30, CreatedAt: at, UpdatedAt: at, OwnerClientID: &owner,
		}); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MINICLOUD_TOKEN_FILE", tok["alice"])
	if _, errs, code := run(t, dispatch, "stop", "dead"); code != 1 || !strings.Contains(errs, "2 of your jobs match") ||
		!strings.Contains(errs, "job_1040_dead") || !strings.Contains(errs, "job_500_dead") {
		t.Errorf("short ID across pages 1 and 3: exit %d %q", code, errs)
	}
	if _, errs, code := run(t, dispatch, "show", "cafe"); code != 1 || !strings.Contains(errs, "1000") {
		t.Errorf("short ID beyond 1000 jobs: exit %d %q", code, errs)
	}

	// Hostile repeating next_cursor must stop after shortIDPages (5) GETs.
	url, requests := replyServer(t, map[string]string{
		"GET /v1/jobs": `200 {"jobs":[{"id":"job_1_aaaa11111111","state":"RUNNING"}],"next_cursor":"999.job_1_aaaa11111111"}`,
	})
	mcEnv(t, url)
	_, errs, code := run(t, dispatch, "show", "ffff")
	if n := len(requests()); code != 1 || n != shortIDPages {
		t.Errorf("repeating cursor: exit %d after %d requests (want %d): %q", code, n, shortIDPages, errs)
	}
}

// TestAudit_V4S1_Settings_Attacks tests wrong mode, half-written JSON, address list,
// MINICLOUD_TOKEN with saved http address, and symlink behavior.
func TestAudit_V4S1_Settings_Attacks(t *testing.T) {
	_, tok := jobServer(t)
	url, ca := os.Getenv("MINICLOUD_COORDINATOR_URL"), os.Getenv("MINICLOUD_CA_FILE")
	rawTok, _ := os.ReadFile(tok["alice"])
	noEnv(t)
	cfgDir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "minicloud")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.json")

	// 1. Half-written JSON refused.
	if err := os.WriteFile(cfgPath, []byte(`{"coordinator_url":"https://a:8443"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := run(t, dispatch, "list"); code != 1 || !strings.Contains(errs, "settings file") {
		t.Errorf("half-written JSON: exit %d %q", code, errs)
	}

	// 2. Wrong modes refused (0640, 0644, 0666).
	valid := []byte(`{"coordinator_url":"` + url + `","ca_file":"` + ca + `","token_file":"` + tok["alice"] + `"}`)
	for _, mode := range []os.FileMode{0o640, 0o644, 0o666} {
		if err := os.WriteFile(cfgPath, valid, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(cfgPath, mode); err != nil {
			t.Fatal(err)
		}
		if _, errs, code := run(t, dispatch, "list"); code != 1 || !strings.Contains(errs, "must not be readable") {
			t.Errorf("mode %#o: exit %d %q", mode, code, errs)
		}
	}

	// 3. Mixed https+http address list refused by mc setup.
	if _, errs, code := run(t, dispatch, "setup", "--address", url+",http://127.0.0.1:1", "--ca-file", ca, "--token-file", tok["alice"]); code != 1 {
		t.Errorf("mixed address list accepted: exit %d %q", code, errs)
	}

	// 4. Saved single https address, MINICLOUD_COORDINATOR_URL=list with another host -> saved token/CA NOT sent.
	_ = os.Remove(cfgPath)
	if err := os.WriteFile(cfgPath, valid, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadSettings(); err != nil {
		t.Fatal(err)
	}
	if c, k := credentialFiles(url + ",https://evil.example:8443"); c != "" || k != "" {
		t.Errorf("address list got saved creds: ca=%q tok=%q", c, k)
	}

	// 5. MINICLOUD_TOKEN together with a saved http address -> refused, nothing sent.
	plain, requests := replyServer(t, map[string]string{"GET /v1/jobs": `200 {"jobs":[]}`})
	if err := os.WriteFile(cfgPath, []byte(`{"coordinator_url":"`+plain+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINICLOUD_TOKEN", strings.TrimSpace(string(rawTok)))
	if _, errs, code := run(t, dispatch, "list"); code != 1 || !strings.Contains(errs, "in clear") || len(requests()) != 0 {
		t.Errorf("MINICLOUD_TOKEN with saved http: exit %d %q reqs=%d", code, errs, len(requests()))
	}
	t.Setenv("MINICLOUD_TOKEN", "")

	// 6. Symlink to a 0600 file owned by same user vs dangling symlink.
	// Record current behavior explicitly (pki.ReadKeyFile opens without O_NOFOLLOW).
	target := filepath.Join(t.TempDir(), "real.json")
	if err := os.WriteFile(target, valid, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(cfgPath)
	if err := os.Symlink(target, cfgPath); err != nil {
		t.Fatal(err)
	}
	if _, errs, code := run(t, dispatch, "list"); code != 0 {
		t.Logf("symlink to valid 0600 file refused (stricter): %d %q", code, errs)
	} else {
		t.Logf("NOTE: symlink to valid 0600 file accepted (ReadKeyFile follows symlinks)")
	}
	_ = os.Remove(target) // now dangling symlink!
	// With dangling symlink, os.Open returns ErrNotExist -> readSettings treats it as no settings!
	if err := loadSettings(); err != nil {
		t.Logf("dangling symlink returned error: %v", err)
	} else if saved.CoordinatorURL != "" {
		t.Errorf("dangling symlink unexpectedly loaded settings: %+v", saved)
	} else {
		t.Logf("NOTE: dangling symlink silently treated as missing settings file (falls back to http://127.0.0.1:8080)")
	}
}

// TestAudit_V4S1_OptionsAfterDashDash ensures options after -- are passed to the job, not parsed as mc flags.
func TestAudit_V4S1_OptionsAfterDashDash(t *testing.T) {
	url, requests := replyServer(t, oldReplies)
	mcEnv(t, url)
	_, errs, code := run(t, dispatch, "run", "echo", "--", "-h", "--help", "--memory", "99GB", "--timeout", "1s")
	got := strings.Join(requests(), "\n")
	if code != 0 || !strings.Contains(got, `"-h --help --memory 99GB --timeout 1s"`) || strings.Contains(got, "memory_mb") {
		t.Errorf("mc run echo -- flags: exit %d errs=%q sent=%s", code, errs, got)
	}
	if _, errs, code := run(t, dispatch, "list", "--", "--all"); code != 1 || len(requests()) != 0 {
		t.Errorf("mc list -- --all: exit %d %q, want usage error with no request", code, errs)
	}
}

// TestAudit_V4S1_PeopleAdd_DefaultScopes verifies O4: mc people add creates a client with
// DefaultClientScopes (jobs:submit, jobs:read, jobs:cancel) who can submit and list own jobs,
// and cannot call admin or list --all.
func TestAudit_V4S1_PeopleAdd_DefaultScopes(t *testing.T) {
	repo, tok := jobServer(t)
	t.Setenv("MINICLOUD_TOKEN_FILE", tok["root"])
	out, errs, code := run(t, dispatch, "people", "add", "carol")
	if code != 0 {
		t.Fatalf("mc people add carol: exit %d out=%q errs=%q", code, out, errs)
	}
	var carol *storage.APIClient
	clients, _ := repo.ListClients(context.Background())
	for _, c := range clients {
		if c.Name == "carol" {
			carol = c
		}
	}
	if carol == nil {
		t.Fatal("carol not found in repo")
	}
	wantScopes := strings.Join(storage.DefaultClientScopes, ",")
	if got := strings.Join(carol.Scopes, ","); got != wantScopes {
		t.Fatalf("carol scopes = %q, want %q", got, wantScopes)
	}
	// Extract token printed by people add and verify carol can run and list own, but not list --all.
	var rawTok string
	for _, f := range strings.Fields(out) {
		if strings.HasPrefix(f, "mct_") {
			rawTok = f
		}
	}
	if rawTok == "" {
		t.Fatalf("no token printed by mc people add: %q", out)
	}
	cf := filepath.Join(t.TempDir(), "carol.tok")
	_ = os.WriteFile(cf, []byte(rawTok), 0o600)
	t.Setenv("MINICLOUD_TOKEN_FILE", cf)
	if out, errs, code := run(t, dispatch, "run", "echo", "hi"); code != 0 {
		t.Fatalf("carol run: exit %d %q %q", code, out, errs)
	}
	if out, errs, code := run(t, dispatch, "list"); code != 0 || !strings.Contains(out, "echo") {
		t.Fatalf("carol list: exit %d %q %q", code, out, errs)
	}
	if _, errs, code := run(t, dispatch, "list", "--all"); code != 1 || !strings.Contains(errs, "403") {
		t.Errorf("carol list --all: exit %d %q, want 403", code, errs)
	}
	// Verify root (the only admin) CAN remove self without any warning about being the only admin!
	t.Setenv("MINICLOUD_TOKEN_FILE", tok["root"])
	answer(t, true, "n\n")
	_, errs, code = run(t, dispatch, "people", "remove", "root")
	if strings.Contains(strings.ToLower(errs), "only admin") || strings.Contains(strings.ToLower(errs), "yourself") {
		t.Logf("mc people remove root warned: %q", errs)
	} else {
		t.Logf("NOTE (O4): mc people remove root printed NO warning about removing the only admin: exit=%d %q", code, errs)
	}
	_ = domain.StateQueued
}
