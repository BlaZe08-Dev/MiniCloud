package api

import (
	"math"
	"net"
	"sync"
	"time"
)

const maxRateLimitBuckets = 10000

// RateLimiter enforces a per-client token bucket rate limit in memory (ADR-0025 Section 8.1).
type RateLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	now     func() time.Time
	buckets map[string]*tokenBucket
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

// NewRateLimiter creates a token bucket rate limiter allowing rps requests per second with burst
// capacity. If rps <= 0 or burst <= 0, it returns nil (no limit).
func NewRateLimiter(rps, burst int, now func() time.Time) *RateLimiter {
	if rps <= 0 || burst <= 0 {
		return nil
	}
	if now == nil {
		now = time.Now
	}
	return &RateLimiter{
		rate:    float64(rps),
		burst:   float64(burst),
		now:     now,
		buckets: make(map[string]*tokenBucket),
	}
}

// Allow consumes one token for clientID. When denied, it returns (false, retryAfterSeconds) with
// retryAfterSeconds >= 1 computed from the bucket refill time.
func (rl *RateLimiter) Allow(clientID string) (bool, int) {
	if rl == nil {
		return true, 0
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := rl.now()
	b, ok := rl.buckets[clientID]
	if !ok {
		// Evict full buckets when at capacity. Non-full buckets stay so active limits cannot be
		// reset; map growth past maxRateLimitBuckets is bounded by the number of admin-created
		// clients because the limiter only runs after authentication.
		if len(rl.buckets) >= maxRateLimitBuckets {
			for k, existing := range rl.buckets {
				elapsed := now.Sub(existing.last).Seconds()
				if elapsed > 0 && existing.tokens+elapsed*rl.rate >= rl.burst {
					delete(rl.buckets, k)
				}
			}
		}
		b = &tokenBucket{tokens: rl.burst, last: now}
		rl.buckets[clientID] = b
	} else {
		if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
			b.tokens = min(rl.burst, b.tokens+elapsed*rl.rate)
			b.last = now
		}
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	needed := (1.0 - b.tokens) / rl.rate
	sec := int(math.Ceil(needed))
	if sec < 1 {
		sec = 1
	}
	return false, sec
}

// ConnLimiter bounds concurrent accepted TCP connections across one or more listeners
// (ADR-0025 Section 8.3, ADR-0028 Section 18.2 RA-1).
type ConnLimiter struct {
	sem chan struct{}
}

// NewConnLimiter returns a ConnLimiter allowing at most n concurrent connections across all wrapped
// listeners. A non-positive n imposes no limit.
func NewConnLimiter(n int) *ConnLimiter {
	if n <= 0 {
		return &ConnLimiter{}
	}
	return &ConnLimiter{sem: make(chan struct{}, n)}
}

// Wrap returns l wrapped so its accepted connections share c's capacity.
func (c *ConnLimiter) Wrap(l net.Listener) net.Listener {
	if c == nil || c.sem == nil {
		return l
	}
	return &limitListener{
		Listener: l,
		sem:      c.sem,
		done:     make(chan struct{}),
	}
}

// LimitListener returns a net.Listener that accepts at most n concurrent connections at a time;
// additional connections wait in the kernel backlog (ADR-0025 Section 8.3).
func LimitListener(l net.Listener, n int) net.Listener {
	return NewConnLimiter(n).Wrap(l)
}

type limitListener struct {
	net.Listener
	sem       chan struct{}
	closeOnce sync.Once
	done      chan struct{}
}

func (l *limitListener) release() { <-l.sem }

// Accept takes the slot after the connection is accepted, so an idle listener holds no slot and
// cannot lock the other addresses out of a shared limit (V3-5h1-audit F2). While the limit is
// full, each listener holds at most one accepted connection waiting here; the rest stay in the
// kernel backlog.
func (l *limitListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	select {
	case <-l.done:
		c.Close()
		return nil, net.ErrClosed
	case l.sem <- struct{}{}:
	}
	return &limitListenerConn{Conn: c, release: l.release}, nil
}

func (l *limitListener) Close() error {
	l.closeOnce.Do(func() { close(l.done) })
	return l.Listener.Close()
}

type limitListenerConn struct {
	net.Conn
	releaseOnce sync.Once
	release     func()
}

func (c *limitListenerConn) Close() error {
	err := c.Conn.Close()
	c.releaseOnce.Do(c.release)
	return err
}
