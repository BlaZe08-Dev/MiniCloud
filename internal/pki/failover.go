package pki

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// ConnectAttemptLimit bounds the TCP connection plus TLS handshake to one coordinator URL when
// MINICLOUD_COORDINATOR_URL lists several (ADR-0028 Section 18.2 RA-6). [Decided: orchestrator, 2026-12-23] 3 s, a constant (it applies only to a list): a TLS 1.3
// handshake on a LAN or VPN takes one or two round trips, far below 1 s; with the default 30 s lease
// a renewal has 10 s, so one dead URL leaves 7 s and two dead URLs leave 4 s for the request.
// The caller's own deadline still applies on top. A var only so tests can shorten it.
var ConnectAttemptLimit = 3 * time.Second

// ParseCoordinatorURLs splits a MINICLOUD_COORDINATOR_URL value into its ordered entries (RA-6).
// Spaces around an entry are trimmed. One entry is returned as it is (no new check, so a single
// URL behaves as before, plain http on loopback included). With several, each must be
// https://host[:port] with no user, path, query or fragment, and empty or repeated entries are refused.
func ParseCoordinatorURLs(s string) ([]string, error) {
	parts := strings.Split(s, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if len(parts) == 1 {
		return parts, nil
	}
	seen := map[string]bool{}
	for i, p := range parts {
		if p == "" {
			return nil, fmt.Errorf("coordinator URL list: entry %d is empty", i+1)
		}
		u, err := url.Parse(p)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" || u.User != nil ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" ||
			strings.HasSuffix(u.Host, ":") {
			shown := "unparsable" // never echo a user:password typed into the URL
			if err == nil {
				shown = u.Redacted()
			}
			return nil, fmt.Errorf("coordinator URL list: entry %d (%s) must be https://host[:port] when several URLs are given", i+1, shown)
		}
		port := u.Port()
		if port == "" {
			port = "443"
		}
		key := net.JoinHostPort(strings.ToLower(u.Hostname()), port)
		if seen[key] {
			return nil, fmt.Errorf("coordinator URL list: entry %d (%q) repeats an earlier entry", i+1, p)
		}
		seen[key] = true
		parts[i] = "https://" + u.Host
	}
	return parts, nil
}

// FirstCoordinatorURL is the base callers build request URLs on: the first entry of the list,
// trimmed. The transport sends each request to whichever entry is current.
func FirstCoordinatorURL(s string) string {
	first, _, _ := strings.Cut(s, ",")
	return strings.TrimSpace(first)
}

// AllHTTPS reports whether every entry of the coordinator URL list starts with "https://" (the checks
// that need TLS look at every URL, not only the first). Case-sensitive, like the container-task gate
// it serves; lower-case s first for a case-insensitive check.
func AllHTTPS(s string) bool {
	for _, p := range strings.Split(s, ",") {
		if !strings.HasPrefix(strings.TrimSpace(p), "https://") {
			return false
		}
	}
	return true
}

// failover sends each request to the URL that last worked and moves to the next URL only when no
// connection was obtained for it (dial, proxy or TLS handshake failed, or ConnectAttemptLimit
// passed), which is before any byte of the request was written. httptrace's GotConn marks that
// point for HTTP/1 and HTTP/2, new and reused connections. An HTTP answer or an error after
// GotConn is returned to the caller unchanged, so this never sends a request twice.
type failover struct {
	urls []*url.URL // scheme and host only
	base http.RoundTripper
	cur  atomic.Int32
}

// WrapAttempts applies wrap to every single-URL attempt of rt when rt is a failover transport
// (each URL tried goes through wrap, for example the worker's distrust gate), and to rt otherwise.
func WrapAttempts(rt http.RoundTripper, wrap func(http.RoundTripper) http.RoundTripper) http.RoundTripper {
	if f, ok := rt.(*failover); ok {
		g := &failover{urls: f.urls, base: wrap(f.base)}
		g.cur.Store(f.cur.Load())
		return g
	}
	return wrap(rt)
}

// AllURLsFailedError names every URL tried and why. It holds transport errors only, never a
// header, body or token.
type AllURLsFailedError struct{ Errs []error }

func (e *AllURLsFailedError) Error() string {
	msgs := make([]string, len(e.Errs))
	for i, err := range e.Errs {
		msgs[i] = err.Error()
	}
	return "no coordinator URL could be reached: " + strings.Join(msgs, "; ")
}

func (e *AllURLsFailedError) Unwrap() []error { return e.Errs }

func (f *failover) RoundTrip(r *http.Request) (*http.Response, error) {
	start := int(f.cur.Load())
	order := []int{start}
	for i := range f.urls {
		if i != start {
			order = append(order, i)
		}
	}
	var errs []error
	for n, i := range order {
		if n > 0 {
			if err := r.Context().Err(); err != nil {
				return nil, &AllURLsFailedError{append(errs, err)}
			}
		}
		req, err := attemptRequest(r, f.urls[i], n > 0)
		if err != nil {
			return nil, &AllURLsFailedError{append(errs, err)}
		}
		resp, connected, err := f.try(req)
		if connected {
			f.cur.Store(int32(i))
			return resp, err
		}
		errs = append(errs, fmt.Errorf("%s: %w", f.urls[i].Redacted(), err))
	}
	return nil, &AllURLsFailedError{errs}
}

// attemptRequest is r sent to u: same method, path, headers and body. A body is read again
// through GetBody for any URL after the first; without GetBody there is no second URL.
func attemptRequest(r *http.Request, u *url.URL, again bool) (*http.Request, error) {
	req := r.Clone(r.Context())
	req.URL.Scheme, req.URL.Host, req.Host = u.Scheme, u.Host, ""
	if again && r.Body != nil && r.Body != http.NoBody {
		if r.GetBody == nil {
			return nil, errors.New("request body cannot be sent again; not trying another URL")
		}
		b, err := r.GetBody()
		if err != nil {
			return nil, err
		}
		req.Body = b
	}
	return req, nil
}

// try sends req to one URL. connected is true once the transport handed over a connection for
// writing (GotConn); before that point no request byte has left.
func (f *failover) try(req *http.Request) (*http.Response, bool, error) {
	const connecting, connected, timedOut = 0, 1, 2
	var state atomic.Int32
	ctx, cancel := context.WithCancel(req.Context())
	// Every GotConn marks the attempt connected and nothing is closed (V3-5h2-fix1 K1, K2):
	//   - net/http calls GotConn again when it retries on a fresh connection after a dead reused one;
	//   - if the limit passed first, the request may still be written (net/http does not check ctx
	//     before writing), and closing a shared HTTP/2 connection would cut its other requests, so the
	//     attempt counts as sent: its error goes to the caller and no other URL is tried.
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) {
		state.Store(connected)
	}})
	timer := time.AfterFunc(ConnectAttemptLimit, func() {
		if state.CompareAndSwap(connecting, timedOut) {
			cancel()
		}
	})
	resp, err := f.base.RoundTrip(req.WithContext(ctx))
	timer.Stop()
	switch {
	case state.Load() == connected:
		if err != nil {
			cancel()
			return nil, true, err
		}
		resp.Body = &cancelOnClose{resp.Body, cancel}
		return resp, true, nil
	case err == nil: // an answer without GotConn does not come from net/http; keep it, never resend
		resp.Body = &cancelOnClose{resp.Body, cancel}
		return resp, true, nil
	case state.Load() == timedOut:
		err = fmt.Errorf("no connection within %s", ConnectAttemptLimit)
	}
	cancel()
	return nil, false, err
}

// cancelOnClose ends the attempt's context when the caller closes the response body.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// CloseIdleConnections keeps http.Client.CloseIdleConnections working through the failover.
func (f *failover) CloseIdleConnections() {
	if c, ok := f.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}
