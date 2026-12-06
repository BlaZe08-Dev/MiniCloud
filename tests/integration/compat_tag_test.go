package integration_test

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// TestCompatScript_TagLengthCap (F-V2-3d1-audit-1): scripts/test-compat.sh refuses a tag longer than 64
// characters (exit 2, length printed) before any worktree, schema or process exists; 64 characters
// passes the check (exit 0 with the SKIP line, the database URL being unset). No database needed.
func TestCompatScript_TagLengthCap(t *testing.T) {
	run := func(tag string) (int, string) {
		cmd := exec.Command("bash", "../../scripts/test-compat.sh", tag)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code, string(out)
	}
	if code, out := run(strings.Repeat("a", 64)); code != 0 || !strings.Contains(out, "SKIP: test-compat") {
		t.Fatalf("64 characters: exit %d %q, want 0 and the SKIP line", code, out)
	}
	for _, n := range []int{65, 5000} {
		if code, out := run(strings.Repeat("a", n)); code != 2 || !strings.Contains(out, "refused tag (length "+strconv.Itoa(n)+")") {
			t.Fatalf("%d characters: exit %d %.120q, want 2 and the refusal", n, code, out)
		}
	}
	for _, tag := range []string{"", "-x", "v1.0;rm", "a\nb"} {
		if code, _ := run(tag); code != 2 {
			t.Fatalf("tag %q: exit %d, want 2", tag, code)
		}
	}
}
