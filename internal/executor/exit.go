package executor

import (
	"context"
	"fmt"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// ExitError is a task failure that carries the program's exit code and failure class
// (ADR-0024 Section 7.7 item 1). The container task returns it for every program that ran and
// failed; the in-process tasks never use it.
type ExitError struct {
	Code  int
	Class domain.ErrorClass
	Msg   string
}

func (e *ExitError) Error() string { return e.Msg }

// DeclineError hands the attempt back without running it (ADR-0024 Section 7.7 item 4). A task
// may return it only before the program could have run.
type DeclineError struct {
	Reason domain.DeclineReason
}

func (e *DeclineError) Error() string { return fmt.Sprintf("declined: %s", e.Reason) }

// AttemptInfo is the identity of the attempt a task runs for. The container task names and
// labels its container with it (ADR-0024 Section 7.1).
type AttemptInfo struct {
	JobID          string
	AttemptID      string
	TimeoutSeconds int
}

type memoryMBKey struct{}
type attemptKey struct{}

// WithMemoryMB carries requirements.memory_mb to the task (ADR-0024 Section 7.7 item 5).
func WithMemoryMB(ctx context.Context, mb int64) context.Context {
	return context.WithValue(ctx, memoryMBKey{}, mb)
}

// MemoryMB returns the value set by WithMemoryMB.
func MemoryMB(ctx context.Context) (int64, bool) {
	mb, ok := ctx.Value(memoryMBKey{}).(int64)
	return mb, ok
}

// WithAttempt carries the attempt identity to the task.
func WithAttempt(ctx context.Context, a AttemptInfo) context.Context {
	return context.WithValue(ctx, attemptKey{}, a)
}

// Attempt returns the value set by WithAttempt.
func Attempt(ctx context.Context) (AttemptInfo, bool) {
	a, ok := ctx.Value(attemptKey{}).(AttemptInfo)
	return a, ok
}
