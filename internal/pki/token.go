package pki

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// APIToken returns the bearer token an API client sends (ADR-0025 Section 5.5), "" when none is set:
// MINICLOUD_TOKEN_FILE first (checked like a key file: regular, owned by this user, no group or other
// bits), else MINICLOUD_TOKEN, else the default file $XDG_CONFIG_HOME/minicloud/token if it exists.
// The default file is read only for an https URL, so a local plain-HTTP setup is unaffected; an
// explicitly set token with a URL that is not https is refused, so it is never sent in clear. No
// error text contains the token.
func APIToken(https bool) (string, error) { return APITokenOr(https, "") }

// APITokenOr is APIToken with settingsFile, the token file named in mc's settings: used when neither
// environment variable is set, and explicit like them (refused without https).
func APITokenOr(https bool, settingsFile string) (string, error) {
	path, explicit := os.Getenv("MINICLOUD_TOKEN_FILE"), true
	raw := ""
	switch {
	case path != "":
	case os.Getenv("MINICLOUD_TOKEN") != "":
		raw = os.Getenv("MINICLOUD_TOKEN")
	case settingsFile != "":
		path = settingsFile
	default:
		explicit = false
		if dir, err := os.UserConfigDir(); err == nil && https {
			if _, err := os.Stat(filepath.Join(dir, "minicloud", "token")); err == nil {
				path = filepath.Join(dir, "minicloud", "token")
			}
		}
	}
	if (path != "" || raw != "") && !https {
		if !explicit {
			return "", nil
		}
		return "", errors.New("an API token is set (MINICLOUD_TOKEN_FILE or MINICLOUD_TOKEN) but the coordinator URL is not https; refusing to send it in clear")
	}
	if path != "" {
		b, err := ReadKeyFile(path)
		if err != nil {
			return "", err
		}
		raw = string(b)
	}
	raw = strings.TrimSpace(raw)
	// Shape of storage.NewAPIToken (not imported: pki stays free of storage). net/http refuses control bytes.
	if raw != "" && (!strings.HasPrefix(raw, "mct_") || len(raw) != 47) {
		return "", errors.New("the API token is not a MiniCloud token (mct_ followed by 43 base64url characters)")
	}
	return raw, nil
}

// WithBearer returns base sending "Authorization: Bearer token" on every request; base when token is "".
func WithBearer(base http.RoundTripper, token string) http.RoundTripper {
	if token == "" {
		return base
	}
	return bearer{base, token}
}

type bearer struct {
	base  http.RoundTripper
	token string
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}
