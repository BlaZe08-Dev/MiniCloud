package pki

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// UnwrapTransportForTest returns the *http.Transport inside a ClientTransport result.
func UnwrapTransportForTest(rt http.RoundTripper) *http.Transport {
	return rt.(noRedirect).base.(*http.Transport)
}

// TestReadKeyFile_OwnerUID: a 0600 key file owned by another UID is refused (ADR-0025 Section 4.2).
// A test cannot chown without root, so it changes the UID the check expects; the control is the
// same file with the real UID.
func TestReadKeyFile_OwnerUID(t *testing.T) {
	p := filepath.Join(t.TempDir(), "k.key")
	if err := os.WriteFile(p, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadKeyFile(p); err != nil {
		t.Fatalf("control: own file refused: %v", err)
	}
	real := getuid
	t.Cleanup(func() { getuid = real })
	getuid = func() int { return real() + 1 }
	if _, err := ReadKeyFile(p); err == nil || !strings.Contains(err.Error(), "not owned") {
		t.Fatalf("err = %v, want an owner refusal", err)
	}
}
