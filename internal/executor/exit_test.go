package executor_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

// Tests of the ADR-0024 Section 7.7 executor changes (V3-1b).

// errTask returns err from Execute; with afterDeadline it first waits for its context to end.
type errTask struct {
	err           error
	afterDeadline bool
}

func (t *errTask) Name() string            { return "errtask" }
func (t *errTask) Validate(_ []byte) error { return nil }
func (t *errTask) Execute(ctx context.Context, _ []byte) (string, error) {
	if t.afterDeadline {
		<-ctx.Done()
	}
	return "out", t.err
}

func runErrTask(t *testing.T, task *errTask, timeout time.Duration) (string, int, error) {
	t.Helper()
	r := executor.NewRegistry()
	r.Register(task)
	return r.Execute(context.Background(), "errtask", []byte(`{}`), timeout)
}

// TestRegistry_ExitError_CodeAndClass: an ExitError's Code 1..255 is the exit code (else 1) and its
// Class is the class when it is PERMANENT, TRANSIENT or UNKNOWN (else UNKNOWN), also when wrapped.
func TestRegistry_ExitError_CodeAndClass(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		wantCode  int
		wantClass domain.ErrorClass
	}{
		{"code 3 permanent", &executor.ExitError{Code: 3, Class: domain.ClassPermanent, Msg: "m"}, 3, domain.ClassPermanent},
		{"code 255 transient", &executor.ExitError{Code: 255, Class: domain.ClassTransient, Msg: "m"}, 255, domain.ClassTransient},
		{"code 1 unknown", &executor.ExitError{Code: 1, Class: domain.ClassUnknown, Msg: "m"}, 1, domain.ClassUnknown},
		{"code 0 gives 1", &executor.ExitError{Code: 0, Class: domain.ClassPermanent, Msg: "m"}, 1, domain.ClassPermanent},
		{"code 300 gives 1", &executor.ExitError{Code: 300, Class: domain.ClassPermanent, Msg: "m"}, 1, domain.ClassPermanent},
		{"code 256 gives 1", &executor.ExitError{Code: 256, Class: domain.ClassUnknown, Msg: "m"}, 1, domain.ClassUnknown},
		{"negative gives 1", &executor.ExitError{Code: -1, Class: domain.ClassUnknown, Msg: "m"}, 1, domain.ClassUnknown},
		{"lease_expired gives unknown", &executor.ExitError{Code: 7, Class: domain.ClassLeaseExpired, Msg: "m"}, 7, domain.ClassUnknown},
		{"empty class gives unknown", &executor.ExitError{Code: 7, Msg: "m"}, 7, domain.ClassUnknown},
		{"other class gives unknown", &executor.ExitError{Code: 7, Class: "FATAL", Msg: "m"}, 7, domain.ClassUnknown},
		{"wrapped", fmt.Errorf("ctx: %w", &executor.ExitError{Code: 9, Class: domain.ClassPermanent, Msg: "m"}), 9, domain.ClassPermanent},
		{"plain error stays 1 unknown", errors.New("boom"), 1, domain.ClassUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, code, err := runErrTask(t, &errTask{err: c.err}, time.Minute)
			if code != c.wantCode || executor.Classify(err) != c.wantClass || out != "out" || !errors.Is(err, c.err) {
				t.Fatalf("code %d class %q out %q err %v, want %d %q", code, executor.Classify(err), out, err, c.wantCode, c.wantClass)
			}
		})
	}
	var ee executor.ExitError
	ee.Msg = "the message"
	if ee.Error() != "the message" {
		t.Fatalf("ExitError.Error() = %q", ee.Error())
	}
}

// TestRegistry_ExitError_TimeoutWins: an ExitError returned after the deadline is a timeout.
func TestRegistry_ExitError_TimeoutWins(t *testing.T) {
	_, code, err := runErrTask(t, &errTask{err: &executor.ExitError{Code: 3, Class: domain.ClassPermanent, Msg: "m"}, afterDeadline: true}, 20*time.Millisecond)
	if code != 1 || !errors.Is(err, domain.ErrTaskTimeout) || executor.Classify(err) != domain.ClassTransient {
		t.Fatalf("code %d err %v class %q, want 1, ErrTaskTimeout, TRANSIENT", code, err, executor.Classify(err))
	}
}

// TestRegistry_DeclineError_PassesThrough: Registry.Execute returns the task's DeclineError unchanged.
func TestRegistry_DeclineError_PassesThrough(t *testing.T) {
	want := &executor.DeclineError{Reason: domain.DeclineContainerUnavailable}
	_, _, err := runErrTask(t, &errTask{err: want}, time.Minute)
	var got *executor.DeclineError
	if !errors.As(err, &got) || got != want || got.Reason != domain.DeclineContainerUnavailable {
		t.Fatalf("err %v, want the task's DeclineError", err)
	}
}

// TestContextValues: WithMemoryMB and WithAttempt round-trip; absent values report false.
func TestContextValues(t *testing.T) {
	ctx := context.Background()
	if _, ok := executor.MemoryMB(ctx); ok {
		t.Fatal("MemoryMB present on an empty context")
	}
	if _, ok := executor.Attempt(ctx); ok {
		t.Fatal("Attempt present on an empty context")
	}
	a := executor.AttemptInfo{JobID: "j", AttemptID: "a", TimeoutSeconds: 5}
	ctx = executor.WithAttempt(executor.WithMemoryMB(ctx, 256), a)
	if mb, ok := executor.MemoryMB(ctx); !ok || mb != 256 {
		t.Fatalf("MemoryMB = %d, %v", mb, ok)
	}
	if got, ok := executor.Attempt(ctx); !ok || got != a {
		t.Fatalf("Attempt = %+v, %v", got, ok)
	}
}
