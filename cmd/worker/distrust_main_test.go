//go:build !docker

package main

// worker distrust at the binary boundary (ADR-0028 Sections 21.2 and 21.5, slice V3-5j). The docker
// build has its own TestMain (e2e_docker_test.go), so this file is built without that tag.

import (
	"bytes"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// TestMain runs the real main() when re-executed with MC_WORKER_MAIN=1, so a test can read the
// process exit status.
func TestMain(m *testing.M) {
	if os.Getenv("MC_WORKER_MAIN") == "1" {
		os.Args = []string{"worker"}
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestWorkerMain_DistrustedExits78 (Section 21.5 items 4 and 5): the worker process exits with
// status 78 with the marker, or with no marker and a CA file whose certificate is on distrusted-cas,
// and no request reaches the HTTPS coordinator. Control: with neither, the process gets past the
// check and exits 1 (no node certificate), not 78.
func TestWorkerMain_DistrustedExits78(t *testing.T) {
	for _, tc := range []struct {
		name           string
		marker, listed bool
		empty          bool // the marker is the empty one distrust writes when the full one fails
		want           int
	}{{"marker", true, false, false, 78}, {"empty-marker", true, false, true, 78}, {"listed-ca", false, true, false, 78}, {"control", false, false, false, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int64
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
			t.Cleanup(srv.Close)
			dir := t.TempDir()
			caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
			caFile := filepath.Join(dir, "ca.crt")
			state := filepath.Join(dir, "state")
			if err := os.WriteFile(caFile, caPEM, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(state, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.marker {
				body := []byte("ab 2026-12-22T10:00:00Z why\n")
				if tc.empty {
					body = nil
				}
				if err := os.WriteFile(filepath.Join(state, worker.DistrustMarkerFile), body, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.listed {
				line := worker.CAFingerprints(caPEM)[0] + " 2026-12-22T10:00:00Z why\n"
				if err := os.WriteFile(filepath.Join(state, worker.DistrustedCAsFile), []byte(line), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(os.Args[0])
			cmd.Env = append(os.Environ(), "MC_WORKER_MAIN=1", "MINICLOUD_COORDINATOR_URL="+srv.URL,
				"MINICLOUD_CA_FILE="+caFile, "MINICLOUD_NODE_STATE_DIR="+state, "MINICLOUD_WORKER_ID=w1")
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			err := cmd.Run()
			code := 0
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if code != tc.want {
				t.Fatalf("exit status %d, want %d; output:\n%s", code, tc.want, out.String())
			}
			if tc.want == 78 && !tc.empty && !strings.Contains(out.String(), "worker distrusted: 2026-12-22T10:00:00Z why; re-enroll with a new CA (worker enroll)") {
				t.Fatalf("output names no distrust:\n%s", out.String())
			}
			if n := hits.Load(); n != 0 {
				t.Fatalf("%d requests reached the coordinator", n)
			}
		})
	}
}

// TestRunDistrust_StateDir (Section 21.5 item 3 at the command): with MINICLOUD_NODE_STATE_DIR
// unset in the shell, the default directory holds no identity, so the command exits 1 with the
// --state-dir message and writes nothing; with --state-dir set to the service's directory it exits 0
// and prints the undo. A bad --reason and extra arguments are refused.
func TestRunDistrust_StateDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MINICLOUD_NODE_STATE_DIR", "")
	t.Setenv("MINICLOUD_NODE_CERT_FILE", "")
	t.Setenv("MINICLOUD_NODE_KEY_FILE", "")
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	srv.Close()
	caFile := filepath.Join(home, "ca.crt")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINICLOUD_CA_FILE", caFile)
	service := filepath.Join(home, "service-state")
	if err := os.Mkdir(service, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"node.key", "node.crt"} {
		if err := os.WriteFile(filepath.Join(service, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var out, errb bytes.Buffer
	if code := runDistrust([]string{"--reason", "test"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "pass the service's --state-dir") {
		t.Fatalf("default dir: code %d stderr %q, want 1 and the --state-dir message", code, errb.String())
	}
	if _, err := os.Lstat(filepath.Join(home, ".minicloud")); err == nil {
		t.Fatal("the refused run created the default directory ~/.minicloud")
	}
	for _, args := range [][]string{{"--reason", "a\nb", "--state-dir", service}, {"--state-dir", service, "extra"}} {
		out.Reset()
		errb.Reset()
		if code := runDistrust(args, &out, &errb); code == 0 {
			t.Fatalf("%q: accepted", args)
		}
	}
	if _, err := os.Stat(filepath.Join(service, worker.DistrustMarkerFile)); err == nil {
		t.Fatal("a refused run wrote the marker")
	}
	out.Reset()
	errb.Reset()
	if code := runDistrust([]string{"--state-dir", service, "--reason", "test"}, &out, &errb); code != 0 {
		t.Fatalf("service dir: code %d stderr %q", code, errb.String())
	}
	if !strings.Contains(out.String(), "worker enroll --token-file") {
		t.Fatalf("no undo printed:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(service, "node.key")); err == nil {
		t.Fatal("node.key survived")
	}
}

// TestRunDistrust_FailedWriteExits1 (F-V3-5j-audit-1 at the command): when distrusted-cas cannot be
// written (here it is a directory, so the append really fails), the command still writes the marker
// and deletes the key, then exits 1 naming the failed step and what to do now.
func TestRunDistrust_FailedWriteExits1(t *testing.T) {
	t.Setenv("MINICLOUD_NODE_CERT_FILE", "")
	t.Setenv("MINICLOUD_NODE_KEY_FILE", "")
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	srv.Close()
	dir := t.TempDir()
	caFile := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(filepath.Join(state, worker.DistrustedCAsFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "node.key"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	code := runDistrust([]string{"--state-dir", state, "--ca-file", caFile}, &out, &errb)
	if code != 1 || !strings.Contains(errb.String(), "recording the distrusted CA") || !strings.Contains(errb.String(), "systemctl stop") {
		t.Fatalf("code %d stderr %q, want 1 naming the step and what to do", code, errb.String())
	}
	if _, err := os.Stat(filepath.Join(state, worker.DistrustMarkerFile)); err != nil {
		t.Fatalf("no marker: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(state, "node.key")); err == nil {
		t.Fatal("node.key survived")
	}
}
