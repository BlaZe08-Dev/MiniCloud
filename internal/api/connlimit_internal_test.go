package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/metrics"
)

// queueListener hands out queued connections; errQueueEmpty when there is none left.
type queueListener struct {
	net.Listener
	q []net.Conn
}

var errQueueEmpty = errors.New("queue empty")

func (l *queueListener) Accept() (net.Conn, error) {
	if len(l.q) == 0 {
		return nil, errQueueEmpty
	}
	c := l.q[0]
	l.q = l.q[1:]
	return c, nil
}

type fakeConn struct {
	net.Conn
	remote string
	closed bool
}

type strAddr string

func (a strAddr) Network() string { return "tcp" }
func (a strAddr) String() string  { return string(a) }

func (c *fakeConn) RemoteAddr() net.Addr { return strAddr(c.remote) }
func (c *fakeConn) Close() error         { c.closed = true; return nil }

// limitRig drives one ConnLimiter with a manual clock.
type limitRig struct {
	t         *testing.T
	c         *ConnLimiter
	now       time.Time
	limited   *metrics.Vec
	evictions *metrics.Vec
}

func newLimitRig(t *testing.T, lim ConnLimits) *limitRig {
	if lim.IPv6Prefix == 0 {
		lim.IPv6Prefix = 64
	}
	if lim.TableMax == 0 {
		lim.TableMax = 1000
	}
	if lim.AuthFailureWindow == 0 {
		lim.AuthFailureWindow = time.Minute
	}
	if lim.AuthBanDuration == 0 {
		lim.AuthBanDuration = 5 * time.Minute
	}
	r := &limitRig{t: t, c: NewConnLimiter(lim), now: time.Unix(1_800_000_000, 0)}
	r.c.now = func() time.Time { return r.now }
	reg := metrics.NewRegistry()
	r.limited = reg.NewCounter("limited", "", metrics.Label{Name: "reason", Values: []string{limitedConns, limitedBanned, limitedCap}})
	r.evictions = reg.NewCounter("evictions", "", metrics.Label{Name: "kind", Values: []string{evictedIdle, evictedExpiredBan, evictedActiveBan}})
	r.c.limited, r.c.evictions = r.limited, r.evictions
	return r
}

// dial offers one connection from ip to a listener of the limiter: the accepted connection, or nil
// when the limiter closed it.
func (r *limitRig) dial(ip string) net.Conn {
	r.t.Helper()
	raw := &fakeConn{remote: net.JoinHostPort(ip, "40000")}
	c, err := r.c.Wrap(&queueListener{q: []net.Conn{raw}}).Accept()
	if err != nil {
		if !errors.Is(err, errQueueEmpty) || !raw.closed {
			r.t.Fatalf("dial %s: err %v, closed %v", ip, err, raw.closed)
		}
		return nil
	}
	return c
}

func (r *limitRig) want(ip string, accepted bool) net.Conn {
	r.t.Helper()
	c := r.dial(ip)
	if (c != nil) != accepted {
		r.t.Fatalf("connection from %s accepted = %v, want %v", ip, c != nil, accepted)
	}
	return c
}

func (r *limitRig) fail(ip string, n int) {
	for range n {
		r.c.authFailed(net.JoinHostPort(ip, "40000"))
	}
}

// ban bans ip and advances the clock 1 s, so bans end in the order they were made.
func (r *limitRig) ban(ip string) {
	r.t.Helper()
	r.fail(ip, r.c.lim.AuthFailuresBeforeBan)
	r.want(ip, false)
	r.now = r.now.Add(time.Second)
}

func (r *limitRig) tracked(ip string) bool {
	_, ok := r.c.table[r.c.key(netip.MustParseAddr(ip))]
	return ok
}

func TestConnLimiter_PerAddressLimit(t *testing.T) {
	r := newLimitRig(t, ConnLimits{MaxConns: 100, MaxConnsPerAddress: 3})
	var first net.Conn
	for i := range 3 {
		if c := r.want("10.0.0.1", true); i == 0 {
			first = c
		}
	}
	r.want("10.0.0.1", false)
	r.want("::ffff:10.0.0.1", false) // the same address, IPv4-mapped
	r.want("10.0.0.2", true)
	if got := r.limited.Value(limitedConns); got != 2 {
		t.Errorf("limited{conns} = %v, want 2", got)
	}
	first.Close()
	first.Close() // net/http may close twice; the slot is freed once
	r.want("10.0.0.1", true)
	r.want("10.0.0.1", false)
}

// TestConnLimiter_AddressCannotFillTheCap: the per-address limit sits in front of the global cap.
func TestConnLimiter_AddressCannotFillTheCap(t *testing.T) {
	r := newLimitRig(t, ConnLimits{MaxConns: 4, MaxConnsPerAddress: 2})
	for range 10 {
		r.dial("10.0.0.1")
	}
	r.want("10.0.0.2", true)
	last := r.want("10.0.0.3", true)
	r.want("10.0.0.4", false) // now the cap itself is full
	if r.tracked("10.0.0.4") {
		t.Error("an address refused by the full cap entered the table")
	}
	if got := r.limited.Value(limitedConns); got != 8 {
		t.Errorf("limited{conns} = %v, want 8: a full global cap is not a per-address limit", got)
	}
	if got := r.limited.Value(limitedCap); got != 1 {
		t.Errorf("limited{cap} = %v, want 1", got)
	}
	last.Close()
	r.want("10.0.0.4", true)
}

func TestConnLimiter_Ban(t *testing.T) {
	step := func(n int, after time.Duration) [2]int64 { return [2]int64{int64(n), int64(after)} }
	for _, tc := range []struct {
		name   string
		steps  [][2]int64 // n failures, then advance the clock
		banned bool
	}{
		{"one below the number", [][2]int64{step(4, 0)}, false},
		{"the number at once", [][2]int64{step(5, 0)}, true},
		{"the number just inside the window", [][2]int64{step(1, 59*time.Second), step(4, 0)}, true},
		{"the first failure just left the window", [][2]int64{step(1, 60*time.Second), step(4, 0)}, false},
		{"a burst across any fixed window edge", [][2]int64{step(1, 58*time.Second), step(2, 3*time.Second), step(3, 0)}, true},
		{"slow failures never ban", slices.Repeat([][2]int64{step(1, 15*time.Second)}, 50), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newLimitRig(t, ConnLimits{MaxConns: 100, AuthFailuresBeforeBan: 5})
			for _, s := range tc.steps {
				r.fail("10.0.0.1", int(s[0]))
				r.now = r.now.Add(time.Duration(s[1]))
			}
			r.want("10.0.0.1", !tc.banned)
			r.want("10.0.0.2", true)
		})
	}

	t.Run("ends after its duration, then counts from zero", func(t *testing.T) {
		r := newLimitRig(t, ConnLimits{MaxConns: 100, AuthFailuresBeforeBan: 5})
		r.fail("10.0.0.1", 5)
		r.now = r.now.Add(5*time.Minute - 1)
		r.want("10.0.0.1", false)
		if got := r.limited.Value(limitedBanned); got != 1 {
			t.Errorf("limited{banned} = %v, want 1", got)
		}
		r.fail("10.0.0.1", 50) // from connections still open: they do not extend the ban
		r.now = r.now.Add(1)
		r.want("10.0.0.1", true)
		r.fail("10.0.0.1", 4)
		r.want("10.0.0.1", true)
		r.fail("10.0.0.1", 1)
		r.want("10.0.0.1", false)
	})

	t.Run("a failure after the ban ended starts a new count", func(t *testing.T) {
		r := newLimitRig(t, ConnLimits{MaxConns: 100, AuthFailuresBeforeBan: 5})
		r.want("10.0.0.1", true) // stays open through the ban
		r.fail("10.0.0.1", 5)
		r.now = r.now.Add(5 * time.Minute)
		r.fail("10.0.0.1", 5) // on the old connection, with no accept in between
		r.want("10.0.0.1", false)
	})
}

func TestConnLimiter_ExemptNeverLimited(t *testing.T) {
	r := newLimitRig(t, ConnLimits{MaxConns: 2, MaxConnsPerAddress: 1, AuthFailuresBeforeBan: 1,
		Exempt: []netip.Prefix{netip.MustParsePrefix("192.168.1.14/32"), netip.MustParsePrefix("10.8.0.0/24"), netip.MustParsePrefix("fd00:8::/32")}})
	r.want("203.0.113.1", true)
	r.want("203.0.113.2", true)
	r.want("203.0.113.3", false) // the cap is full of non-exempt connections
	for _, ip := range []string{"127.0.0.1", "127.8.9.10", "::1", "::ffff:127.0.0.1", "192.168.1.14", "::ffff:192.168.1.14", "10.8.0.77", "fd00:8::5"} {
		r.fail(ip, 10)
		for range 5 {
			r.want(ip, true)
		}
		if r.tracked(ip) {
			t.Errorf("exempt %s is in the table", ip)
		}
	}
	if r.c.open != 2 || len(r.c.table) != 2 {
		t.Errorf("open %d, table %d; want 2 and 2: exempt connections must not count", r.c.open, len(r.c.table))
	}
	r.fail("192.168.1.15", 1) // next to an exempt address
	r.want("192.168.1.15", false)
}

func TestConnLimiter_FullTableEvictionOrder(t *testing.T) {
	r := newLimitRig(t, ConnLimits{MaxConns: 3, AuthFailuresBeforeBan: 2, TableMax: 4})
	held := r.want("10.0.0.1", true)
	r.ban("10.0.0.1") // the ban that ends soonest, but with an open connection
	r.ban("10.0.0.2")
	r.fail("10.0.0.3", 1)
	r.now = r.now.Add(time.Second)
	r.fail("10.0.0.4", 1)

	check := func(newIP, evicted, kind string) {
		t.Helper()
		before := r.evictions.Value(kind)
		r.fail(newIP, 1)
		if r.tracked(evicted) || !r.tracked(newIP) || !r.tracked("10.0.0.1") || len(r.c.table) != 4 {
			t.Fatalf("after %s: table %v; want %s evicted and 10.0.0.1 (open connection) kept", newIP, slices.Collect(maps.Keys(r.c.table)), evicted)
		}
		if got := r.evictions.Value(kind) - before; got != 1 {
			t.Fatalf("evictions{%s} rose by %v, want 1", kind, got)
		}
	}
	check("10.0.0.5", "10.0.0.3", evictedIdle) // oldest without a ban
	check("10.0.0.6", "10.0.0.4", evictedIdle)
	r.ban("10.0.0.5")
	r.ban("10.0.0.6")
	// Table: bans of .1 (open), .2, .5, .6, ending in that order.
	check("10.0.0.7", "10.0.0.2", evictedActiveBan)
	r.ban("10.0.0.7")
	r.now = r.c.table[r.c.key(netip.MustParseAddr("10.0.0.5"))].banEnd // .5 is over, .6 and .7 are not
	check("10.0.0.8", "10.0.0.5", evictedExpiredBan)
	held.Close()
	r.want("10.0.0.6", false) // still banned
}

// TestConnLimiter_FloodKeepsTableBounded: many more addresses than the table holds. The limits stay
// on for connected addresses, and the lists never hold an entry the table lost.
func TestConnLimiter_FloodKeepsTableBounded(t *testing.T) {
	const tableMax = 200
	r := newLimitRig(t, ConnLimits{MaxConns: 50, MaxConnsPerAddress: 1, AuthFailuresBeforeBan: 2, TableMax: tableMax})
	r.want("198.51.100.1", true)
	for i := range 20 * tableMax {
		ip := netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}).String()
		if c := r.want(ip, true); i%3 != 0 {
			c.Close()
		} else {
			defer c.Close()
			if r.c.open == 50 {
				c.Close()
			}
		}
		r.fail(ip, 1+i%2)
		if n := len(r.c.table); n > tableMax {
			t.Fatalf("table holds %d entries, maximum %d", n, tableMax)
		}
		if n := r.c.idle.Len() + r.c.bans.Len(); n > len(r.c.table) {
			t.Fatalf("lists hold %d entries, table %d", n, len(r.c.table))
		}
		r.now = r.now.Add(time.Millisecond)
	}
	r.want("198.51.100.1", false) // its count survived the flood
	if r.evictions.Value(evictedActiveBan)+r.evictions.Value(evictedIdle) == 0 {
		t.Fatal("no eviction: the flood proved nothing")
	}
}

func TestConnLimiter_IPv6PrefixShared(t *testing.T) {
	for _, tc := range []struct {
		bits        int
		same, other string
	}{
		{64, "2001:db8:0:1:ffff::9", "2001:db8:0:2::1"},
		{48, "2001:db8:0:2::1", "2001:db8:1::1"},
		{128, "2001:db8:0:1::1", "2001:db8:0:1::2"},
	} {
		t.Run(fmt.Sprint(tc.bits), func(t *testing.T) {
			r := newLimitRig(t, ConnLimits{MaxConns: 100, MaxConnsPerAddress: 1, AuthFailuresBeforeBan: 2, IPv6Prefix: tc.bits})
			c := r.want("2001:db8:0:1::1", true)
			r.want(tc.same, false)
			r.want(tc.other, true)
			c.Close()
			r.fail("2001:db8:0:1::1", 1)
			r.fail(tc.same, 1)
			r.want("2001:db8:0:1::1", false)
			if got := r.limited.Value(limitedBanned); got != 1 {
				t.Errorf("limited{banned} = %v, want 1", got)
			}
		})
	}
}

func TestConnLimiter_ZeroTurnsOff(t *testing.T) {
	for _, tc := range []struct {
		name                string
		lim                 ConnLimits
		conns, bans, tracks bool
	}{
		{"both on", ConnLimits{MaxConnsPerAddress: 2, AuthFailuresBeforeBan: 2}, true, true, true},
		{"no connection limit", ConnLimits{AuthFailuresBeforeBan: 2}, false, true, true},
		{"no ban", ConnLimits{MaxConnsPerAddress: 2}, true, false, true},
		{"both off", ConnLimits{}, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.lim.MaxConns = 20
			r := newLimitRig(t, tc.lim)
			c1 := r.want("10.0.0.1", true)
			c2 := r.want("10.0.0.1", true)
			r.want("10.0.0.1", !tc.conns)
			if got := len(r.c.table) > 0; got != tc.tracks {
				t.Errorf("table in use = %v, want %v", got, tc.tracks)
			}
			c1.Close()
			c2.Close()
			r.fail("10.0.0.1", 100)
			r.want("10.0.0.1", !tc.bans)
			for range 30 {
				r.dial("10.0.0.2") // the global cap stays on in every case
			}
			if tc.conns == false && r.c.open != 20 {
				t.Errorf("open = %d, want the global cap 20", r.c.open)
			}
		})
	}
}

// TestConnLimiter_LogLines: one line per address per interval, with the address and the reason class
// only; one line per interval for the full cap and for a table full of bans.
func TestConnLimiter_LogLines(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	lines := func() (out []string) {
		for l := range strings.Lines(buf.String()) {
			m := map[string]any{}
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatal(err)
			}
			delete(m, "time")
			b, _ := json.Marshal(m)
			out = append(out, string(b))
		}
		buf.Reset()
		return out
	}

	r := newLimitRig(t, ConnLimits{MaxConns: 2, MaxConnsPerAddress: 1, AuthFailuresBeforeBan: 2, TableMax: 3})
	r.want("10.0.0.1", true)
	c := r.want("2001:db8::1", true)
	for range 5 {
		r.want("10.0.0.1", false)
		r.want("2001:db8::2", false)
		r.want("10.0.0.3", false)
	}
	want := []string{
		`{"address":"10.0.0.1","level":"WARN","msg":"connection closed by the per-address limits","reason":"conns"}`,
		`{"address":"2001:db8::/64","level":"WARN","msg":"connection closed by the per-address limits","reason":"conns"}`,
		`{"level":"WARN","max_conns":2,"msg":"connection closed: MINICLOUD_MAX_CONNS connections are open"}`,
	}
	if got := lines(); !slices.Equal(got, want) {
		t.Errorf("lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	r.now = r.now.Add(limitLogInterval)
	c.Close()
	r.fail("10.0.0.1", 2)
	r.want("10.0.0.1", false)
	want = []string{`{"address":"10.0.0.1","level":"WARN","msg":"connection closed by the per-address limits","reason":"banned"}`}
	if got := lines(); !slices.Equal(got, want) {
		t.Errorf("after the interval: %v, want %v", got, want)
	}
	for i := range 10 {
		r.fail(fmt.Sprintf("10.0.1.%d", i), 2)
	}
	want = []string{`{"level":"WARN","msg":"limit table full of bans","table_max":3}`}
	if got := lines(); !slices.Equal(got, want) || r.evictions.Value(evictedActiveBan) != 8 {
		t.Errorf("full of bans: %v, want %v; evictions %v, want 8", got, want, r.evictions.Value(evictedActiveBan))
	}
}

// TestConnLimiter_Concurrent runs accepts, closes and failures at once (for -race) and checks that
// nothing leaks: with every connection closed, no slot is held and only failures or bans remain.
func TestConnLimiter_Concurrent(t *testing.T) {
	r := newLimitRig(t, ConnLimits{MaxConns: 40, MaxConnsPerAddress: 4, AuthFailuresBeforeBan: 30, TableMax: 60})
	r.c.now = time.Now
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 2000 {
				ip := fmt.Sprintf("10.0.0.%d", rand.IntN(100))
				c, err := r.c.Wrap(&queueListener{q: []net.Conn{&fakeConn{remote: ip + ":1"}}}).Accept()
				if rand.IntN(4) == 0 {
					r.c.authFailed(ip + ":1")
				}
				if err == nil {
					c.Close()
				}
			}
		})
	}
	wg.Wait()
	if r.c.open != 0 || len(r.c.table) > 60 || r.c.idle.Len()+r.c.bans.Len() != len(r.c.table) {
		t.Fatalf("open %d, table %d, idle %d, bans %d", r.c.open, len(r.c.table), r.c.idle.Len(), r.c.bans.Len())
	}
	for _, e := range r.c.table {
		if e.open != 0 || (len(e.failures) == 0 && e.banEnd.IsZero()) {
			t.Fatalf("leaked entry %+v", e)
		}
	}
}

func TestConnLimiter_UnparsableSourceIsLimited(t *testing.T) {
	r := newLimitRig(t, ConnLimits{MaxConns: 10, MaxConnsPerAddress: 1})
	l := r.c.Wrap(&queueListener{q: []net.Conn{&fakeConn{remote: "@"}, &fakeConn{remote: "pipe"}}})
	if _, err := l.Accept(); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Accept(); !errors.Is(err, errQueueEmpty) {
		t.Fatalf("second connection without an IP: %v, want closed by the shared count", err)
	}
}

// BenchmarkConnLimiter_AcceptClose is the limiter's own cost for one accepted and closed connection
// (no socket): no limiter, the global cap alone, the per-address limits, and a table full of bans
// where every accept evicts one and every close adds one.
func BenchmarkConnLimiter_AcceptClose(b *testing.B) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(prev) })
	on := ConnLimits{MaxConns: 256, MaxConnsPerAddress: 64, AuthFailuresBeforeBan: 20, AuthFailureWindow: time.Minute,
		AuthBanDuration: time.Hour, IPv6Prefix: 64, TableMax: 100000}
	bans := on
	bans.AuthFailuresBeforeBan = 1
	for _, bc := range []struct {
		name string
		lim  *ConnLimits
		fill bool
	}{{"no_limiter", nil, false}, {"limits_off", &ConnLimits{MaxConns: 256}, false}, {"limits_on", &on, false}, {"limits_on_table_full_of_bans", &bans, true}} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			q := &queueListener{}
			var l net.Listener = q
			var c *ConnLimiter
			if bc.lim != nil {
				c = NewConnLimiter(*bc.lim)
				l = c.Wrap(q)
			}
			if bc.fill {
				for i := range bc.lim.TableMax {
					c.authFailed(fmt.Sprintf("10.%d.%d.%d:1", i>>16, i>>8&255, i&255))
				}
			}
			conn := &fakeConn{}
			one := []net.Conn{conn}
			remotes := make([]string, 200000) // more than the table: an address is evicted before it comes back
			for i := range remotes {
				remotes[i] = fmt.Sprintf("11.%d.%d.%d:40000", i>>16, i>>8&255, i&255)
			}
			b.ResetTimer()
			for i := range b.N {
				conn.remote = remotes[i%len(remotes)]
				q.q = one
				got, err := l.Accept()
				if err != nil {
					b.Fatal(err)
				}
				got.Close()
				if bc.fill {
					c.authFailed(conn.remote) // banned at once, so the table is full again (part of the measured time)
				}
			}
		})
	}
}

// BenchmarkConnLimiter_TableMemory reports the heap bytes per tracked address in a full default table.
func BenchmarkConnLimiter_TableMemory(b *testing.B) {
	for _, bc := range []struct {
		name     string
		failures int
	}{{"banned", 20}, {"19_failures", 19}} {
		b.Run(bc.name, func(b *testing.B) {
			for range b.N {
				var before, after runtime.MemStats
				runtime.GC()
				runtime.ReadMemStats(&before)
				c := NewConnLimiter(ConnLimits{AuthFailuresBeforeBan: 20, AuthFailureWindow: time.Hour, AuthBanDuration: time.Hour, IPv6Prefix: 64, TableMax: 100000})
				for i := range 100000 {
					for range bc.failures {
						c.authFailed(fmt.Sprintf("10.%d.%d.%d:1", i>>16, i>>8&255, i&255))
					}
				}
				runtime.GC()
				runtime.ReadMemStats(&after)
				b.ReportMetric(float64(after.HeapAlloc-before.HeapAlloc)/float64(len(c.table)), "bytes/address")
				runtime.KeepAlive(c)
			}
		})
	}
}
