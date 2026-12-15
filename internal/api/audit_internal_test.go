package api

import (
	"testing"
	"time"
)

// TestFailureLog_OneLinePerCausePerInterval: the first failure of a cause is logged with count 1; the
// next ones inside AuthFailureLogInterval are counted, not logged; the first one at or after the
// interval is logged with the count since the last line; causes are independent.
func TestFailureLog_OneLinePerCausePerInterval(t *testing.T) {
	now := time.Unix(1000, 0)
	f := failureLog{now: func() time.Time { return now }}
	step := func(cause string, wantN int, wantDue bool) {
		t.Helper()
		if n, due := f.record(cause); n != wantN || due != wantDue {
			t.Fatalf("%s at %v: (%d, %v), want (%d, %v)", cause, now.Sub(time.Unix(1000, 0)), n, due, wantN, wantDue)
		}
	}
	step("a", 1, true)
	step("b", 1, true)
	for range 3 {
		now = now.Add(time.Second)
		step("a", 0, false)
	}
	now = time.Unix(1000, 0).Add(AuthFailureLogInterval - time.Nanosecond)
	step("a", 0, false)
	now = time.Unix(1000, 0).Add(AuthFailureLogInterval)
	step("a", 5, true) // 4 suppressed + this one
	step("a", 0, false)
	step("b", 1, true) // b: its interval passed with no failure in it
	step("b", 0, false)
	now = now.Add(AuthFailureLogInterval)
	step("b", 2, true)
}
