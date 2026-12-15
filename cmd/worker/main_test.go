package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunEnroll_Refusals: `worker enroll` without --token-file, with extra arguments, with a token
// file readable by group or others, or with an http coordinator URL is refused before anything is
// sent, writes no key, and never prints the token. Positive control for the file rule: the same token
// at 0600 passes the file check and stops at the URL check.
func TestRunEnroll_Refusals(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MINICLOUD_NODE_STATE_DIR", dir)
	t.Setenv("MINICLOUD_COORDINATOR_URL", "http://127.0.0.1:1")
	t.Setenv("MINICLOUD_CA_FILE", "")
	const token = "mce_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	loose := filepath.Join(dir, "loose")
	tight := filepath.Join(dir, "tight")
	if err := os.WriteFile(loose, []byte(token), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tight, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "usage"},
		{[]string{"--token-file", tight, "extra"}, "usage"},
		{[]string{"--token-file", loose}, "mode"},
		{[]string{"--token-file", tight}, "https"},
		{[]string{"--token-file", tight, "--display-name", strings.Repeat("x", 65)}, "display-name"},
	} {
		var out, errb bytes.Buffer
		code := runEnroll(tc.args, &out, &errb)
		if code == 0 || !strings.Contains(errb.String(), tc.want) || strings.Contains(out.String()+errb.String(), token) {
			t.Errorf("%v: code %d stdout %q stderr %q, want a refusal naming %q", tc.args, code, out.String(), errb.String(), tc.want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "node.key")); err == nil {
		t.Fatal("a refused enrollment wrote a node key")
	}
}
