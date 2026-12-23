package api

import (
	"math/rand/v2"
	"net"
	"net/netip"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type syncFakeConn struct {
	net.Conn
	remote string
	closed atomic.Bool
}

func (c *syncFakeConn) RemoteAddr() net.Addr { return strAddr(c.remote) }
func (c *syncFakeConn) Close() error         { c.closed.Store(true); return nil }

func TestAudit_V35k_Bypass_IPv4MappedAndZone(t *testing.T) {
	r := newLimitRig(t, ConnLimits{
		MaxConns:              10,
		MaxConnsPerAddress:    1,
		AuthFailuresBeforeBan: 2,
		AuthFailureWindow:     time.Minute,
		AuthBanDuration:       time.Minute,
		IPv6Prefix:            64,
		TableMax:              20,
	})

	// IPv4-mapped IPv6 and plain IPv4 share one slot.
	c1 := r.want("::ffff:192.0.2.10", true)
	r.want("192.0.2.10", false)
	_ = c1.Close()

	// Link-local / global IPv6 with different zones share one /64 count.
	c2 := r.want("fe80::1%eth0", true)
	r.want("fe80::2%wlan0", false)
	_ = c2.Close()

	// Failure on IPv4-mapped + failure on plain IPv4 triggers ban for both.
	r.c.authFailed("[::ffff:192.0.2.20]:2001")
	r.c.authFailed("192.0.2.20:2002")
	r.want("192.0.2.20", false)
	r.want("::ffff:192.0.2.20", false)
}

func TestAudit_V35k_Bypass_CloseAtOddMomentsAndOpenConnFailures(t *testing.T) {
	r := newLimitRig(t, ConnLimits{
		MaxConns:              4,
		MaxConnsPerAddress:    2,
		AuthFailuresBeforeBan: 2,
		AuthFailureWindow:     time.Minute,
		AuthBanDuration:       time.Minute,
		IPv6Prefix:            64,
		TableMax:              10,
	})

	// Closing a limitedConn concurrently many times only releases its slot once.
	raw := &syncFakeConn{remote: "198.51.100.1:40000"}
	c1, err := r.c.Wrap(&queueListener{q: []net.Conn{raw}}).Accept()
	if err != nil {
		t.Fatalf("accept failed: %v", err)
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() { _ = c1.Close() })
	}
	wg.Wait()

	r.c.mu.Lock()
	open := r.c.open
	tableLen := len(r.c.table)
	r.c.mu.Unlock()
	if open != 0 || tableLen != 0 {
		t.Fatalf("after concurrent close: open=%d tableLen=%d, want 0, 0", open, tableLen)
	}

	// Open connection before ban stays open; failures on it while banned do not extend ban.
	openConn := r.want("198.51.100.2", true)
	r.fail("198.51.100.2", 2)
	banStart := r.now

	r.now = r.now.Add(30 * time.Second)
	r.fail("198.51.100.2", 10)
	r.now = r.now.Add(30 * time.Second) // 60s total since banStart = AuthBanDuration
	c := r.want("198.51.100.2", true)
	_ = c.Close()
	_ = openConn.Close()
	_ = banStart
}

func TestAudit_V35k_Bookkeeping_RandomFuzzUnderRace(t *testing.T) {
	beforeG := runtime.NumGoroutine()
	lim := NewConnLimiter(ConnLimits{
		MaxConns:              32,
		MaxConnsPerAddress:    4,
		AuthFailuresBeforeBan: 3,
		AuthFailureWindow:     10 * time.Second,
		AuthBanDuration:       20 * time.Second,
		Exempt:                []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		IPv6Prefix:            64,
		TableMax:              64,
	})
	var mu sync.Mutex
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	lim.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	addrs := make([]string, 0, 80)
	for i := range 60 {
		addrs = append(addrs, "192.0.2."+string(rune('1'+i/10))+string(rune('0'+i%10))+":4000")
	}
	addrs = append(addrs, "127.0.0.1:4000", "[::1]:4000", "10.1.2.3:4000", "not-an-addr", "[2001:db8::1%eth0]:4000")

	var connsMu sync.Mutex
	var held []net.Conn

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			rng := rand.New(rand.NewPCG(uint64(g+1), 42))
			for range 500 {
				addr := addrs[rng.IntN(len(addrs))]
				switch rng.IntN(4) {
				case 0: // accept
					ln := &queueListener{q: []net.Conn{&fakeConn{remote: addr}}}
					wrapped := lim.Wrap(ln)
					c, err := wrapped.Accept()
					if err == nil {
						connsMu.Lock()
						held = append(held, c)
						connsMu.Unlock()
					}
				case 1: // close random held conn
					connsMu.Lock()
					if len(held) > 0 {
						idx := rng.IntN(len(held))
						c := held[idx]
						held = append(held[:idx], held[idx+1:]...)
						connsMu.Unlock()
						_ = c.Close()
					} else {
						connsMu.Unlock()
					}
				case 2: // authFailed
					lim.authFailed(addr)
				case 3: // advance clock
					mu.Lock()
					now = now.Add(time.Duration(rng.IntN(500)) * time.Millisecond)
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()

	for _, c := range held {
		_ = c.Close()
	}

	// Advance past AuthBanDuration + AuthFailureWindow and touch each address once to settle.
	mu.Lock()
	now = now.Add(time.Minute)
	mu.Unlock()
	for _, addr := range addrs {
		ln := &queueListener{q: []net.Conn{&fakeConn{remote: addr}}}
		if c, err := lim.Wrap(ln).Accept(); err == nil {
			_ = c.Close()
		}
	}

	lim.mu.Lock()
	open := lim.open
	tableLen := len(lim.table)
	idleLen := lim.idle.Len()
	bansLen := lim.bans.Len()
	lim.mu.Unlock()

	if open != 0 || tableLen != 0 || idleLen != 0 || bansLen != 0 {
		t.Fatalf("bookkeeping leak: open=%d table=%d idle=%d bans=%d, want all 0", open, tableLen, idleLen, bansLen)
	}
	afterG := runtime.NumGoroutine()
	if afterG > beforeG+2 {
		t.Fatalf("goroutine leak: before=%d after=%d", beforeG, afterG)
	}
}

func TestAudit_V35k_Bookkeeping_MonotonicClockPreventsEndlessBan(t *testing.T) {
	// Production ConnLimiter uses time.Now(), which carries a monotonic reading.
	// Verify that an active ban created with time.Now() ends after AuthBanDuration.
	lim := NewConnLimiter(ConnLimits{
		MaxConns:              10,
		MaxConnsPerAddress:    4,
		AuthFailuresBeforeBan: 1,
		AuthFailureWindow:     time.Minute,
		AuthBanDuration:       30 * time.Millisecond,
		IPv6Prefix:            64,
		TableMax:              10,
	})
	lim.authFailed("198.51.100.9:1234")

	lim.mu.Lock()
	e := lim.table[netip.MustParsePrefix("198.51.100.9/32")]
	if e == nil || e.banEnd.IsZero() {
		lim.mu.Unlock()
		t.Fatal("expected active ban")
	}
	// Go's time.Now().Add(d) preserves monotonic reading; Round(0) would strip it,
	// so verify the stored banEnd has a monotonic reading (String() contains "m=+").
	hasMono := containsMonotonic(e.banEnd)
	lim.mu.Unlock()
	if !hasMono {
		t.Fatal("banEnd lost monotonic clock reading; NTP backward step could extend ban")
	}

	time.Sleep(45 * time.Millisecond)
	if !lim.admit(netip.MustParsePrefix("198.51.100.9/32")) {
		t.Fatal("ban did not end after AuthBanDuration")
	}
	lim.release(netip.MustParsePrefix("198.51.100.9/32"))
}

func containsMonotonic(t time.Time) bool {
	return len(t.String()) > 0 && (func() bool {
		s := t.String()
		for i := 0; i+3 <= len(s); i++ {
			if s[i:i+3] == "m=+" || s[i:i+3] == "m=-" {
				return true
			}
		}
		return false
	})()
}
