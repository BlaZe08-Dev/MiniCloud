package api

import (
	"container/list"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

// Connection limits applied at accept, before TLS and before any route (ADR-0025 Section 8.3,
// ADR-0028 Section 18.4, slice V3-5k).

// limitLogInterval is the sampling interval of the limit log lines: at most one per address, one for
// the full global cap and one for a table full of bans. [Proposed; placeholder 1 min]
const limitLogInterval = time.Minute

// Values of the closed labels of minicloud_address_limited_total and
// minicloud_limit_table_evictions_total (ADR-0028 Section 5.2).
const (
	limitedConns  = "conns"
	limitedBanned = "banned"
	limitedCap    = "cap" // MINICLOUD_MAX_CONNS is full

	evictedIdle       = "idle"
	evictedExpiredBan = "expired_ban"
	evictedActiveBan  = "active_ban"
)

// ConnLimits are the settings of a ConnLimiter; internal/config validates them.
type ConnLimits struct {
	MaxConns              int // all non-exempt connections together; 0: no cap
	MaxConnsPerAddress    int // 0: off
	AuthFailuresBeforeBan int // 0: off
	AuthFailureWindow     time.Duration
	AuthBanDuration       time.Duration
	Exempt                []netip.Prefix // never limited; loopback is always exempt
	IPv6Prefix            int            // IPv6 sources are counted per prefix of this length
	TableMax              int            // most addresses tracked; must be larger than MaxConns
}

// ConnLimiter applies ConnLimits to every connection accepted through the listeners it wraps, which
// share one count. An exempt connection takes no slot and never enters the table.
type ConnLimiter struct {
	lim ConnLimits
	now func() time.Time

	// Set by Server.registerMetrics before serving; nil without metrics.
	limited, evictions *metrics.Vec

	mu    sync.Mutex
	open  int // non-exempt connections open now
	table map[netip.Prefix]*addrEntry
	// idle holds the entries with failures but no connection and no ban, oldest first.
	// bans holds every entry with a ban, in the order the bans end (all bans last equally long and a
	// banned address cannot be banned again, so appending keeps the order).
	idle, bans              list.List
	lastCapLog, lastBansLog time.Time
}

// addrEntry is the state of one source address (or IPv6 prefix). It is dropped as soon as it holds
// no connection, no recent failure and no ban.
type addrEntry struct {
	key      netip.Prefix
	open     int
	failures []time.Time // inside the window, oldest first; at most AuthFailuresBeforeBan-1
	banEnd   time.Time   // zero: no ban
	elem     *list.Element
	lastLog  time.Time
}

// NewConnLimiter returns a limiter for lim.
func NewConnLimiter(lim ConnLimits) *ConnLimiter {
	return &ConnLimiter{lim: lim, now: time.Now, table: map[netip.Prefix]*addrEntry{}}
}

// Wrap returns l with c's limits applied to the connections it accepts.
func (c *ConnLimiter) Wrap(l net.Listener) net.Listener { return &limitListener{Listener: l, lim: c} }

type limitListener struct {
	net.Listener
	lim *ConnLimiter
}

// Accept returns the next connection within the limits and closes the others at once. Accepting
// first shows the source address, and an idle listener holds no slot (V3-5h1-audit F2).
func (l *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		addr := sourceAddr(c.RemoteAddr().String())
		if l.lim.exempt(addr) {
			return c, nil
		}
		if key := l.lim.key(addr); l.lim.admit(key) {
			return &limitedConn{Conn: c, release: func() { l.lim.release(key) }}, nil
		}
		_ = c.Close()
	}
}

type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

// sourceAddr is the IP of a host:port remote address, without a zone and with an IPv4-mapped IPv6
// address as IPv4. An address that does not parse is the zero Addr: never exempt, one shared count.
func sourceAddr(remote string) netip.Addr {
	ap, err := netip.ParseAddrPort(remote)
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr().Unmap().WithZone("")
}

func (c *ConnLimiter) exempt(a netip.Addr) bool {
	return a.IsLoopback() || slices.ContainsFunc(c.lim.Exempt, func(p netip.Prefix) bool { return p.Contains(a) })
}

// key is what a is counted under: an IPv4 address, or the IPv6 prefix that holds a.
func (c *ConnLimiter) key(a netip.Addr) netip.Prefix {
	bits := a.BitLen()
	if a.Is6() {
		bits = c.lim.IPv6Prefix
	}
	p, _ := a.Prefix(bits) // fails only for the zero Addr: the zero Prefix is then the shared key
	return p
}

// tracking reports whether any per-address limit is on; without one the table stays empty.
func (c *ConnLimiter) tracking() bool {
	return c.lim.MaxConnsPerAddress > 0 || c.lim.AuthFailuresBeforeBan > 0
}

// admit takes a slot for one connection from key, or returns false when it must be closed.
func (c *ConnLimiter) admit(key netip.Prefix) bool {
	now := c.now()
	c.mu.Lock()
	e := c.table[key]
	if e != nil {
		c.endBan(e, now)
		reason := ""
		switch {
		case !e.banEnd.IsZero():
			reason = limitedBanned
		case c.lim.MaxConnsPerAddress > 0 && e.open >= c.lim.MaxConnsPerAddress:
			reason = limitedConns
		}
		if reason != "" {
			logIt := due(&e.lastLog, now)
			c.mu.Unlock()
			c.limited.Inc(reason)
			if logIt {
				slog.Warn("connection closed by the per-address limits", "address", keyString(key), "reason", reason)
			}
			return false
		}
	}
	if c.lim.MaxConns > 0 && c.open >= c.lim.MaxConns {
		logIt := due(&c.lastCapLog, now)
		c.settle(e, now)
		c.mu.Unlock()
		c.limited.Inc(limitedCap)
		if logIt {
			slog.Warn("connection closed: MINICLOUD_MAX_CONNS connections are open", "max_conns", c.lim.MaxConns)
		}
		return false
	}
	evicted, logBans := "", false
	if c.tracking() {
		if e == nil {
			if e, evicted, logBans = c.add(key, now); e == nil {
				c.mu.Unlock()
				return false
			}
		}
		e.open++
		c.settle(e, now)
	}
	c.open++
	c.mu.Unlock()
	c.reportEviction(evicted, logBans)
	return true
}

func (c *ConnLimiter) release(key netip.Prefix) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.open--
	if e := c.table[key]; e != nil { // always there while it has a connection, unless nothing is tracked
		e.open--
		c.settle(e, now)
	}
}

// authFailed counts one failed authentication from the remote address (host:port) and bans the
// address at the configured number inside the window. Nil-safe: a Server without a limiter calls it too.
func (c *ConnLimiter) authFailed(remote string) {
	if c == nil || c.lim.AuthFailuresBeforeBan <= 0 {
		return
	}
	addr := sourceAddr(remote)
	if c.exempt(addr) {
		return
	}
	key, now := c.key(addr), c.now()
	evicted, logBans := "", false
	c.mu.Lock()
	e := c.table[key]
	if e == nil {
		e, evicted, logBans = c.add(key, now)
	}
	if e != nil {
		c.endBan(e, now)
		if e.banEnd.IsZero() { // a banned address is already closed at accept; its open connections do not extend the ban
			c.dropOldFailures(e, now)
			if len(e.failures)+1 >= c.lim.AuthFailuresBeforeBan {
				c.unlink(e)
				e.failures, e.banEnd = nil, now.Add(c.lim.AuthBanDuration)
				e.elem = c.bans.PushBack(e)
			} else {
				c.unlink(e)
				e.failures = append(e.failures, now)
				c.settle(e, now)
			}
		}
	}
	c.mu.Unlock()
	c.reportEviction(evicted, logBans)
}

// settle puts e where its state belongs: on no list while it has a connection, on the idle list with
// only failures left, or out of the table with nothing left. A ban stays on the ban list. mu is held.
func (c *ConnLimiter) settle(e *addrEntry, now time.Time) {
	if e == nil || !e.banEnd.IsZero() {
		return
	}
	c.dropOldFailures(e, now)
	switch {
	case e.open > 0:
		c.unlink(e)
	case len(e.failures) == 0:
		c.unlink(e)
		delete(c.table, e.key)
	case e.elem == nil:
		e.elem = c.idle.PushBack(e)
	}
}

// unlink takes e off the list it is on. mu is held.
func (c *ConnLimiter) unlink(e *addrEntry) {
	if e.elem == nil {
		return
	}
	if e.banEnd.IsZero() {
		c.idle.Remove(e.elem)
	} else {
		c.bans.Remove(e.elem)
	}
	e.elem = nil
}

// endBan clears a ban that is over. mu is held.
func (c *ConnLimiter) endBan(e *addrEntry, now time.Time) {
	if !e.banEnd.IsZero() && !now.Before(e.banEnd) {
		c.unlink(e)
		e.banEnd = time.Time{}
	}
}

func (c *ConnLimiter) dropOldFailures(e *addrEntry, now time.Time) {
	i := 0
	for i < len(e.failures) && now.Sub(e.failures[i]) >= c.lim.AuthFailureWindow {
		i++
	}
	e.failures = slices.Delete(e.failures, 0, i)
}

// add creates the entry of key, evicting one entry when the table is full, in the order of ADR-0028
// Section 18.4. An entry with an open connection is never evicted; since TableMax is larger than
// MaxConns, another one always exists (without a MaxConns, add may return nil). mu is held.
func (c *ConnLimiter) add(key netip.Prefix, now time.Time) (e *addrEntry, evicted string, logBans bool) {
	if len(c.table) >= c.lim.TableMax {
		victim := c.idle.Front()
		evicted = evictedIdle
		if victim == nil {
			// Skips at most MaxConns entries, the banned ones that still have a connection open.
			for victim = c.bans.Front(); victim != nil && victim.Value.(*addrEntry).open > 0; {
				victim = victim.Next()
			}
			if victim == nil {
				return nil, "", false
			}
			evicted = evictedExpiredBan
			if now.Before(victim.Value.(*addrEntry).banEnd) {
				evicted = evictedActiveBan
				logBans = due(&c.lastBansLog, now)
			}
		}
		v := victim.Value.(*addrEntry)
		c.unlink(v)
		delete(c.table, v.key)
	}
	e = &addrEntry{key: key}
	c.table[key] = e
	return e, evicted, logBans
}

func (c *ConnLimiter) reportEviction(kind string, logBans bool) {
	if kind != "" {
		c.evictions.Inc(kind)
	}
	if logBans {
		slog.Warn("limit table full of bans", "table_max", c.lim.TableMax)
	}
}

// due reports whether a sampled line may be logged at now, and then records it in last.
func due(last *time.Time, now time.Time) bool {
	if !last.IsZero() && now.Sub(*last) < limitLogInterval {
		return false
	}
	*last = now
	return true
}

func keyString(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

// countRejectedCert is called from the http.Server ConnState hook. It counts a client certificate
// refused in the TLS handshake (wrong CA, wrong usage, not yet valid, or without its private key),
// which never reaches a handler. An expired certificate signed by issuer's CA does not count: it is a
// former node, and its worker keeps retrying. A closed connection's Handshake returns the stored
// result and does no I/O.
func (c *ConnLimiter) countRejectedCert(conn net.Conn, st http.ConnState, issuer *pki.Issuer) {
	tc, ok := conn.(*tls.Conn)
	if st != http.StateClosed || !ok {
		return
	}
	err := tc.Handshake()
	if err == nil {
		return
	}
	bad, ok := errors.AsType[*tls.CertificateVerificationError](err)
	if ok && issuer != nil && issuer.ExpiredClientCert(bad.UnverifiedCertificates[0], time.Now()) { // time.Now: the clock of the handshake
		return
	}
	if ok || len(tc.ConnectionState().PeerCertificates) > 0 {
		c.authFailed(conn.RemoteAddr().String())
	}
}
