package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

func submitAs(t *testing.T, repo *storage.InMemoryRepository, id string, owner *string, at time.Time) {
	t.Helper()
	if err := repo.SubmitJob(context.Background(), &domain.Job{ID: id, TaskType: "echo", Payload: []byte(`"x"`), State: domain.StateQueued,
		MaxAttempts: 1, TimeoutSeconds: 30, CreatedAt: at, UpdatedAt: at, OwnerClientID: owner}); err != nil {
		t.Fatal(err)
	}
}

// noEnv clears the environment settings, so the settings file decides.
func noEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"MINICLOUD_COORDINATOR_URL", "MINICLOUD_CA_FILE", "MINICLOUD_TOKEN_FILE", "MINICLOUD_TOKEN"} {
		t.Setenv(k, "")
	}
}

// TestMC_SetupNeverStoresToken: setup, by options and by answers, saves paths only, in a 0600 file, and the
// next command works with them. A token typed in place of its file is refused and not repeated.
func TestMC_SetupNeverStoresToken(t *testing.T) {
	repo, tok := jobServer(t)
	url, ca := os.Getenv("MINICLOUD_COORDINATOR_URL"), os.Getenv("MINICLOUD_CA_FILE")
	alice := "cl_alice"
	submitAs(t, repo, "job_1_aaaa11111111", &alice, time.Now())
	noEnv(t)
	raw, _ := os.ReadFile(tok["alice"])
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "minicloud", "config.json")

	for name, setup := range map[string]func() (string, string, int){
		"options": func() (string, string, int) {
			answer(t, false, "")
			return run(t, dispatch, "setup", "--address", url, "--ca-file", ca, "--token-file", tok["alice"])
		},
		"answers": func() (string, string, int) {
			answer(t, true, url+"\n"+ca+"\n"+tok["alice"]+"\n")
			return run(t, dispatch, "setup")
		},
		"answers kept": func() (string, string, int) { // Enter keeps what is saved
			answer(t, true, url+"\n"+ca+"\n"+tok["alice"]+"\n")
			run(t, dispatch, "setup")
			answer(t, true, "\n\n\n")
			return run(t, dispatch, "setup")
		},
	} {
		_ = os.Remove(path)
		if out, errs, code := setup(); code != 0 || strings.Contains(out+errs, string(raw)) {
			t.Fatalf("%s: exit %d %q %q", name, code, out, errs)
		}
		b, err := os.ReadFile(path)
		fi, _ := os.Stat(path)
		if err != nil || strings.Contains(string(b), "mct_") || !strings.Contains(string(b), tok["alice"]) || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: settings %q mode %v err %v", name, b, fi.Mode(), err)
		}
		if out, errs, code := run(t, dispatch, "list"); code != 0 || !strings.Contains(out, "job_1_aaaa11111111") {
			t.Fatalf("%s: list with the saved settings: %d %q %q", name, code, out, errs)
		}
	}

	before, _ := os.ReadFile(path)
	open := filepath.Join(t.TempDir(), "open")
	_ = os.WriteFile(open, raw, 0o644)
	notToken := filepath.Join(t.TempDir(), "nottoken")
	_ = os.WriteFile(notToken, []byte("hunter2"), 0o600)
	for name, args := range map[string][]string{
		"token as path":     {"--address", url, "--ca-file", ca, "--token-file", string(raw)},
		"token as CA":       {"--address", url, "--ca-file", string(raw)},
		"readable by all":   {"--address", url, "--ca-file", ca, "--token-file", open},
		"not a token":       {"--address", url, "--ca-file", ca, "--token-file", notToken},
		"token over http":   {"--address", "http://127.0.0.1:1", "--token-file", tok["alice"]},
		"https without CA":  {"--address", url},
		"password in URL":   {"--address", "https://me:hunter2@host", "--ca-file", ca},
		"no scheme":         {"--address", "localhost:8080"},
		"missing token":     {"--address", url, "--ca-file", ca, "--token-file", "/nonexistent"},
		"token in the args": {"--address", url, string(raw)},
	} {
		out, errs, code := run(t, dispatch, append([]string{"setup"}, args...)...)
		if code != 1 || strings.Contains(out+errs, string(raw)) || strings.Contains(out+errs, "hunter2") {
			t.Errorf("%s: exit %d %q %q", name, code, out, errs)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("a refused setup changed the settings:\n%s", after)
	}
	if es, _ := os.ReadDir(filepath.Dir(path)); len(es) != 1 {
		t.Errorf("left over files: %v", es)
	}
}

// TestMC_SettingsStayWithTheirCoordinator (C2): environment variables win over the file, and the saved
// token and CA are used for the saved address only, never for one from an option or the environment.
func TestMC_SettingsStayWithTheirCoordinator(t *testing.T) {
	_, tok := jobServer(t)
	url, ca := os.Getenv("MINICLOUD_COORDINATOR_URL"), os.Getenv("MINICLOUD_CA_FILE")
	noEnv(t)
	if _, errs, code := run(t, dispatch, "setup", "--address", url, "--ca-file", ca, "--token-file", tok["alice"]); code != 0 {
		t.Fatal(errs)
	}
	if err := loadSettings(); err != nil {
		t.Fatal(err)
	}
	if c, k := credentialFiles(url); c != ca || k != tok["alice"] {
		t.Fatalf("saved address: %q %q", c, k)
	}
	other := "https://other.example:8443"
	if c, k := credentialFiles(other); c != "" || k != "" {
		t.Errorf("another coordinator got the saved files %q %q", c, k)
	}
	t.Setenv("MINICLOUD_CA_FILE", "/env/ca")
	if c, _ := credentialFiles(url); c != "/env/ca" {
		t.Errorf("CA = %q, want the environment's", c)
	}
	t.Setenv("MINICLOUD_CA_FILE", "")
	t.Setenv("MINICLOUD_TOKEN_FILE", tok["bob"])
	if out, _, code := run(t, dispatch, "run", "echo", "x"); code != 0 {
		t.Fatalf("run as bob: %q", out)
	}
	t.Setenv("MINICLOUD_TOKEN_FILE", "")
	if out, _, _ := run(t, dispatch, "list"); !strings.Contains(out, "No jobs.") {
		t.Errorf("alice has a job that MINICLOUD_TOKEN_FILE=bob started: %q", out)
	}

	// A plain http setup from the environment works next to the saved https one, with old and new commands.
	stub, _ := replyServer(t, with(oldReplies, "GET /v1/jobs", `200 {"jobs":[]}`))
	t.Setenv("MINICLOUD_COORDINATOR_URL", stub)
	for _, cmd := range []string{"workers", "list"} {
		if _, errs, code := run(t, dispatch, cmd); code != 0 {
			t.Errorf("mc %s with MINICLOUD_COORDINATOR_URL: %d %q", cmd, code, errs)
		}
	}

	// A file edited by hand to pair a token with a plain http address: refused, and nothing is sent.
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "minicloud", "config.json")
	good, _ := os.ReadFile(path)
	t.Setenv("MINICLOUD_COORDINATOR_URL", "")
	plain, requests := replyServer(t, map[string]string{"GET /v1/jobs": `200 {"jobs":[]}`})
	_ = os.WriteFile(path, []byte(`{"coordinator_url":"`+plain+`","token_file":"`+tok["alice"]+`"}`), 0o600)
	if _, errs, code := run(t, dispatch, "list"); code != 1 || !strings.Contains(errs, "in clear") || len(requests()) != 0 {
		t.Errorf("saved token with an http address: %d %q", code, errs)
	}
	_ = os.WriteFile(path, good, 0o600)
	t.Setenv("MINICLOUD_COORDINATOR_URL", stub)

	// A settings file others could write chooses where the token goes: refused, unless the environment names
	// the coordinator.
	_ = os.Chmod(path, 0o666)
	if _, errs, code := run(t, dispatch, "workers"); code != 0 {
		t.Errorf("a bad settings file broke a setup made of environment variables: %d %q", code, errs)
	}
	t.Setenv("MINICLOUD_COORDINATOR_URL", "")
	if _, errs, code := run(t, dispatch, "list"); code != 1 || !strings.Contains(errs, "mode 0666") {
		t.Errorf("settings file with mode 0666: %d %q", code, errs)
	}
}
