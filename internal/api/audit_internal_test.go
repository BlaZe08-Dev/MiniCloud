package api

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"strings"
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

// TestFailureLog_FlushLogsTrailingBurst (F-V3-2f-2): the counts suppressed after a cause's last line
// are logged by flush, which Server.Shutdown and the periodic tick call; a second flush logs nothing.
func TestFailureLog_FlushLogsTrailingBurst(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	srv := NewServer("127.0.0.1:0", nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	for range 4 {
		srv.handler.authFails.record("token unknown") // one line, then three suppressed
	}
	srv.handler.authFails.record("missing") // one line, nothing pending
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-done
	if got := srv.handler.authFails.flush(); len(got) != 0 {
		t.Fatalf("second flush: %v", got)
	}
	logged := buf.String()
	if strings.Count(logged, `"cause":"token unknown","count":3,"flushed":true`) != 1 || strings.Contains(logged, `"cause":"missing","count":1,"flushed"`) {
		t.Fatalf("shutdown flush lines:\n%s", logged)
	}
}
