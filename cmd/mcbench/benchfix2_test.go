package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// BENCH-FIX-2 tests: no overwrite, the -real name, signals, a dead coordinator and the symlink guard.

// fakeCluster replaces startCluster for one test. It records the call and the node state directories.
type fakeCluster struct {
	called   atomic.Bool
	stopped  atomic.Bool
	rootSeen atomic.Bool // the node state root existed while the cluster was "running"
	exited   chan struct{}
	err      error
}

func (f *fakeCluster) install(t *testing.T) {
	t.Helper()
	orig := startClusterFn
	t.Cleanup(func() { startClusterFn = orig })
	startClusterFn = func(_ context.Context, _, _, _, _ string, _, _ int, _ string, nodeDirs []string, _ time.Duration, _ []string) (func(), <-chan struct{}, error) {
		f.called.Store(true)
		if len(nodeDirs) > 0 {
			if st, err := os.Stat(filepath.Dir(nodeDirs[0])); err == nil && st.IsDir() {
				f.rootSeen.Store(true)
			}
		}
		for i, d := range nodeDirs { // as a real worker does, so the scenario goes on to its first HTTP call
			if os.MkdirAll(d, 0o755) != nil || os.WriteFile(filepath.Join(d, "node_id"), []byte(fmt.Sprintf("node-%d\n", i)), 0o644) != nil {
				return nil, nil, os.ErrInvalid
			}
		}
		if f.err != nil {
			return nil, nil, f.err
		}
		return func() { f.stopped.Store(true) }, f.exited, nil
	}
}

// hangingCoordinator answers nothing until the test ends. With interrupt set, the first request sends
// SIGINT to this process, so the signal arrives while a scenario is running.
func hangingCoordinator(t *testing.T, interrupt bool) string {
	t.Helper()
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if interrupt {
			once.Do(func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) })
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(503)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) }) // runs before srv.Close (cleanups are LIFO)
	return srv.URL
}

func runArgs(coordURL, out string, extra ...string) []string {
	return append([]string{"-db-url", "postgres://u@127.0.0.1:5433/mcb_fix2_test?sslmode=disable", "-allowed-db", "mcb_fix2_test",
		"-max-load", "1e9", "-coordinator-url", coordURL, "-out", out, "-dry-run"}, extra...)
}

// runWithin runs run(args) and fails the test if it has not returned within 20 s.
func runWithin(t *testing.T, args []string) error {
	t.Helper()
	ch := make(chan error, 1)
	go func() { ch <- run(args) }()
	select {
	case err := <-ch:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("run did not return within 20s")
		return nil
	}
}

func assertEmptyDir(t *testing.T, dir, what string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 0 {
		t.Errorf("%s: %s is not empty: %v", what, dir, ents)
	}
}

// TestRun_RefusesExistingResultBeforeStart: a result file of the same name stops the run before the
// cluster starts, and the file keeps its bytes.
func TestRun_RefusesExistingResultBeforeStart(t *testing.T) {
	commit := cmdOut("git", "rev-parse", "HEAD")
	for _, ext := range []string{".json", ".md"} {
		out := t.TempDir()
		base := resultBase("s1", time.Now().UTC().Format("20060102"), commit, false)
		path := filepath.Join(out, base+ext)
		want := []byte("kept result, do not touch\n")
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
		f := &fakeCluster{err: os.ErrInvalid} // if reached, the run must still end
		f.install(t)
		err := runWithin(t, runArgs("http://127.0.0.1:1", out, "-scenario", "s1"))
		if err == nil || !strings.Contains(err.Error(), path) {
			t.Fatalf("%s: err = %v, want a refusal naming %s", ext, err, path)
		}
		if f.called.Load() {
			t.Errorf("%s: the cluster was started although the result file exists", ext)
		}
		if got, _ := os.ReadFile(path); !bytes.Equal(got, want) {
			t.Errorf("%s: result file changed: %q", ext, got)
		}
		if ents, _ := os.ReadDir(out); len(ents) != 1 {
			t.Errorf("%s: out dir has %d entries, want only the kept file", ext, len(ents))
		}
	}
}

// TestWriteNew_NeverOverwrites: the write itself fails on an existing path.
func TestWriteNew_NeverOverwrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.json")
	if err := writeNew(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := writeNew(path, []byte("second")); err == nil {
		t.Fatal("writeNew overwrote an existing file")
	}
	if got, _ := os.ReadFile(path); string(got) != "first" {
		t.Fatalf("file = %q, want first", got)
	}
}

// TestResultBase_KeptNamesAndRealMarker: s1 to s5 names are what the kept files in docs/benchmarks
// use; s6 -real differs from simulated s6; -real does not change s1 to s5.
func TestResultBase_KeptNamesAndRealMarker(t *testing.T) {
	ents, err := os.ReadDir("../../docs/benchmarks")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`^(s[1-4])-(\d{8})-([0-9a-f]{7})\.json$`)
	checked := 0
	for _, e := range ents {
		m := re.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		// a full 40-character commit, as git rev-parse HEAD gives, is cut to 7
		commit := m[3] + strings.Repeat("0", 33)
		for _, real := range []bool{false, true} {
			if got := resultBase(m[1], m[2], commit, real); got+".json" != e.Name() {
				t.Errorf("resultBase(%s, real=%v) = %q, kept file is %q", m[1], real, got, e.Name())
			}
		}
		checked++
	}
	if checked < 4 {
		t.Fatalf("checked %d kept s1-s4 results, want at least 4", checked)
	}
	// The kept s5 files carry a hand-added interval/load part (s5-2s-jobs-...); the program writes s5-<date>-<commit>.
	if got := resultBase("s5", "20261130", "a5192b1fff", true); got != "s5-20261130-a5192b1" {
		t.Errorf("s5 name = %q", got)
	}
	sim, real := resultBase("s6", "20261206", "cb13a81aaa", false), resultBase("s6", "20261206", "cb13a81aaa", true)
	if sim != "s6-20261206-cb13a81" || real != "s6-real-20261206-cb13a81" {
		t.Errorf("s6 names: simulated %q, real %q", sim, real)
	}
}

// TestRun_SignalStopsClusterRemovesTempAndWritesNothing: SIGINT during an s6 -real run stops the
// cluster, removes the node state directory, writes no result and returns an error.
func TestRun_SignalStopsClusterRemovesTempAndWritesNothing(t *testing.T) {
	tmp, out := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	f := &fakeCluster{}
	f.install(t)
	err := runWithin(t, runArgs(hangingCoordinator(t, true), out, "-scenario", "s6", "-real", "-nodes", "1", "-node-interval", "2s"))
	if err == nil || !strings.Contains(err.Error(), "interrupted") || !strings.Contains(err.Error(), "no result was written") {
		t.Fatalf("err = %v, want the interrupted error", err)
	}
	if !f.called.Load() || !f.rootSeen.Load() {
		t.Fatalf("fake cluster called %v, node state root seen %v", f.called.Load(), f.rootSeen.Load())
	}
	if !f.stopped.Load() {
		t.Error("the cluster was not stopped")
	}
	assertEmptyDir(t, tmp, "temporary directories")
	assertEmptyDir(t, out, "result")
}

// TestRun_CoordinatorExitEndsRun (item 4): a coordinator that dies during the run ends it at once.
func TestRun_CoordinatorExitEndsRun(t *testing.T) {
	tmp, out := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	f := &fakeCluster{exited: make(chan struct{})}
	close(f.exited)
	f.install(t)
	err := runWithin(t, runArgs(hangingCoordinator(t, false), out, "-scenario", "s6", "-real", "-nodes", "1", "-node-interval", "2s"))
	if err == nil || !strings.Contains(err.Error(), "coordinator exited") {
		t.Fatalf("err = %v, want the coordinator-exited error", err)
	}
	if !f.stopped.Load() {
		t.Error("the cluster was not stopped")
	}
	assertEmptyDir(t, tmp, "temporary directories")
	assertEmptyDir(t, out, "result")
}

// TestCheckOutDir_Symlinks: a symlink into docs/benchmarks (or through a linked parent) is refused for
// a dry run; a normal path and a symlink elsewhere are allowed, and a real run is allowed anywhere.
func TestCheckOutDir_Symlinks(t *testing.T) {
	root := t.TempDir()
	bench := filepath.Join(root, "repo", "docs", "benchmarks")
	other := filepath.Join(root, "elsewhere")
	for _, d := range []string{bench, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) string {
		p := filepath.Join(root, name)
		if err := os.Symlink(target, p); err != nil {
			t.Skipf("symlink not supported: %v", err)
		}
		return p
	}
	toBench, toRepo, toOther := link("bm", bench), link("repolink", filepath.Join(root, "repo")), link("ok", other)
	for _, p := range []string{toBench, toBench + "/new/sub", filepath.Join(toRepo, "docs", "benchmarks"), filepath.Join(toRepo, "docs/benchmarks/new")} {
		if err := CheckOutDir(p, "dry run"); err == nil {
			t.Errorf("dry run accepted at %s (resolves under docs/benchmarks)", p)
		}
		if err := CheckOutDir(p, "real run"); err != nil {
			t.Errorf("real run refused at %s: %v", p, err)
		}
	}
	for _, p := range []string{other, toOther, toOther + "/new", filepath.Join(root, "missing", "deeper")} {
		if err := CheckOutDir(p, "dry run"); err != nil {
			t.Errorf("dry run refused at %s: %v", p, err)
		}
	}
}
