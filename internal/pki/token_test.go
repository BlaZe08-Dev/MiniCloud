package pki

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodToken = "mct_" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func clearTokenEnv(t *testing.T) string {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("MINICLOUD_TOKEN_FILE", "")
	t.Setenv("MINICLOUD_TOKEN", "")
	return cfg
}

// TestAPIToken_FileModeChecked is the ADR-0025 Section 11 row "mc with a group-readable token file":
// 0640 and 0604 are refused, 0600 (the positive control) is read and trimmed.
func TestAPIToken_FileModeChecked(t *testing.T) {
	clearTokenEnv(t)
	f := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(f, []byte(goodToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINICLOUD_TOKEN_FILE", f)
	for _, mode := range []os.FileMode{0o640, 0o604} {
		if err := os.Chmod(f, mode); err != nil {
			t.Fatal(err)
		}
		if tok, err := APIToken(true); err == nil || tok != "" || strings.Contains(err.Error(), goodToken) {
			t.Fatalf("mode %#o: token %q err %v", mode, tok, err)
		}
	}
	_ = os.Chmod(f, 0o600)
	if tok, err := APIToken(true); err != nil || tok != goodToken {
		t.Fatalf("0600: %q %v", tok, err)
	}
}

// TestAPIToken_Sources: the file wins over MINICLOUD_TOKEN; the default file is used for https only;
// an explicit token with an http URL is refused, never sent in clear; a malformed token is refused
// without echoing it.
func TestAPIToken_Sources(t *testing.T) {
	cfg := clearTokenEnv(t)
	if tok, err := APIToken(true); tok != "" || err != nil {
		t.Fatalf("nothing set: %q %v", tok, err)
	}
	t.Setenv("MINICLOUD_TOKEN", goodToken)
	if tok, err := APIToken(true); tok != goodToken || err != nil {
		t.Fatalf("env: %q %v", tok, err)
	}
	if tok, err := APIToken(false); tok != "" || err == nil || !strings.Contains(err.Error(), "not https") {
		t.Fatalf("env with http: %q %v", tok, err)
	}
	other := "mct_" + strings.Repeat("B", 43)
	f := filepath.Join(t.TempDir(), "token")
	_ = os.WriteFile(f, []byte(other), 0o600)
	t.Setenv("MINICLOUD_TOKEN_FILE", f)
	if tok, _ := APIToken(true); tok != other {
		t.Fatalf("file must win over env, got %q", tok)
	}
	t.Setenv("MINICLOUD_TOKEN_FILE", "")
	t.Setenv("MINICLOUD_TOKEN", "")
	_ = os.MkdirAll(filepath.Join(cfg, "minicloud"), 0o700)
	_ = os.WriteFile(filepath.Join(cfg, "minicloud", "token"), []byte(goodToken), 0o600)
	if tok, err := APIToken(true); tok != goodToken || err != nil {
		t.Fatalf("default file with https: %q %v", tok, err)
	}
	if tok, err := APIToken(false); tok != "" || err != nil {
		t.Fatalf("default file with http must be ignored: %q %v", tok, err)
	}
	t.Setenv("MINICLOUD_TOKEN", "secret-not-a-token")
	if tok, err := APIToken(true); tok != "" || err == nil || strings.Contains(err.Error(), "secret-not-a-token") {
		t.Fatalf("malformed: %q %v", tok, err)
	}
}

// TestWithBearer: the header is set on the request the base transport sees, the caller's request
// is not modified, and an empty token adds nothing.
func TestWithBearer(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = append(got, r.Header.Get("Authorization")) }))
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL, nil)
	for _, tok := range []string{goodToken, ""} {
		resp, err := (&http.Client{Transport: WithBearer(http.DefaultTransport, tok)}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if len(got) != 2 || got[0] != "Bearer "+goodToken || got[1] != "" || req.Header.Get("Authorization") != "" {
		t.Fatalf("headers seen %q, caller's request %q", got, req.Header.Get("Authorization"))
	}
}
