package docs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWorkerUnitNoRestartWhenDistrusted (ADR-0028 Section 21.5 item 8): every worker unit template
// keeps Restart=on-failure and has RestartPreventExitStatus=78 in [Service], so a worker that exits
// 78 after worker distrust is never restarted.
func TestWorkerUnitNoRestartWhenDistrusted(t *testing.T) {
	units, err := filepath.Glob(filepath.Join(findRepoRoot(t), "deployments", "systemd", "minicloud-worker*.service"))
	if err != nil || len(units) == 0 {
		t.Fatalf("no worker unit template found (%v)", err)
	}
	for _, u := range units {
		b, err := os.ReadFile(u)
		if err != nil {
			t.Fatal(err)
		}
		_, service, ok := strings.Cut(string(b), "\n[Service]\n")
		service, _, _ = strings.Cut(service, "\n[")
		lines := map[string]bool{}
		for _, l := range strings.Split(service, "\n") {
			lines[strings.TrimSpace(l)] = true
		}
		if !ok || !lines["Restart=on-failure"] || !lines["RestartPreventExitStatus=78"] {
			t.Errorf("%s: [Service] must hold Restart=on-failure and RestartPreventExitStatus=78", filepath.Base(u))
		}
	}
}
