package api

import "time"

// SetClock replaces c's clock, before it serves.
func (c *ConnLimiter) SetClock(now func() time.Time) { c.now = now }
