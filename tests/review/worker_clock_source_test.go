package review_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// realClockAllowed lists the only real-clock calls allowed in non-test files under internal/worker,
// keyed by "file func time.Call". Each key may appear once.
var realClockAllowed = map[string]string{
	// client.go:115: the production Clock itself; every agent timer goes through a.clock.
	"client.go realClock.NewTimer time.NewTimer": "the production Clock implementation",
	// client.go:242: Agent.Run's heartbeat ticker. Run is not driven by the fake clock in tests.
	"client.go Agent.Run time.NewTicker": "Run's heartbeat ticker",
	// distrust.go: the once-per-second DISTRUSTED marker stat (ADR-0028 Section 21.2, V3-5j). A file
	// check in its own goroutine, not a lease timer; on a.clock it would add a timer the fake-clock
	// tests of Run count.
	"distrust.go Agent.watchMarker time.NewTicker": "the distrust marker check",
	// workertest/clock.go:89: FakeClock.BlockUntil polls in real time; test-support package.
	"workertest/clock.go FakeClock.BlockUntil time.Sleep": "bounded real-time poll in the fake clock",
}

var realClockCalls = map[string]bool{"AfterFunc": true, "After": true, "NewTimer": true, "NewTicker": true, "Sleep": true}

// TestReviewWorker_TimersGoThroughClock fails if worker code schedules on the real clock outside
// realClockAllowed (F-TH1-audit-1). A real-time timer has no goroutine until it fires, so the
// lease E2E goroutine scan cannot see a renewal scheduled on one; a fake-clock wait needs a
// goroutine, which the scan sees.
func TestReviewWorker_TimersGoThroughClock(t *testing.T) {
	root := filepath.Join("..", "..", "internal", "worker")
	seen := map[string]int{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		timeName := ""
		for _, imp := range f.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "time" {
				timeName = "time"
				if imp.Name != nil {
					timeName = imp.Name.Name
				}
				// A dot import makes time.After a bare After(...) that the selector check below cannot see (F-TH2-audit-1).
				if timeName == "." {
					t.Errorf("%s: dot import of \"time\": worker code must import time by name", fset.Position(imp.Pos()))
				}
			}
		}
		if timeName == "" {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		for _, decl := range f.Decls {
			fn := funcName(decl)
			ast.Inspect(decl, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok || !realClockCalls[sel.Sel.Name] {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == timeName {
					key := filepath.ToSlash(rel) + " " + fn + " time." + sel.Sel.Name
					seen[key]++
					if _, ok := realClockAllowed[key]; !ok || seen[key] > 1 {
						t.Errorf("%s: time.%s in %s: worker timers must go through a.clock (F-TH1-audit-1)", fset.Position(sel.Pos()), sel.Sel.Name, fn)
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for key := range realClockAllowed {
		if seen[key] == 0 {
			t.Errorf("allowed real-clock use %q not found; update realClockAllowed", key)
		}
	}
}

func funcName(decl ast.Decl) string {
	fd, ok := decl.(*ast.FuncDecl)
	if !ok {
		return "<package>"
	}
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return fd.Name.Name
	}
	typ := fd.Recv.List[0].Type
	if s, ok := typ.(*ast.StarExpr); ok {
		typ = s.X
	}
	if id, ok := typ.(*ast.Ident); ok {
		return id.Name + "." + fd.Name.Name
	}
	return fd.Name.Name
}
