package container

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Orphan reapers (ADR-0024 Section 7.6). Nothing calls them before V3-2 (OD-30 C): the worker's
// startup calls ReapStartup before advertising container (Section 8.1 item 8), and runs
// ReapExpired once every 60 s [placeholder] on every container worker; the ticker and the lease
// duration are the caller's. Both list only managed containers, and with Config.TestRun set only
// that test run's containers; the labels are checked again on the inspected object before removal.

// containerIDRE is a full container ID as docker ps --no-trunc prints it. Anything else is never
// passed back to the CLI, so a listing line can never become a flag.
var containerIDRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// listManaged returns the IDs of managed containers matching the extra label filters.
func (t *Task) listManaged(ctx context.Context, extra ...string) ([]string, error) {
	args := []string{"ps", "--all", "--no-trunc", "--quiet", "--filter", "label=" + LabelManaged + "=1"}
	if t.Config.TestRun != "" {
		args = append(args, "--filter", "label="+LabelTestRun+"="+t.Config.TestRun)
	}
	for _, f := range extra {
		args = append(args, "--filter", "label="+f)
	}
	out, err := t.dockerOut(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("docker ps: %w", err)
	}
	var ids []string
	for _, l := range strings.Fields(string(out)) {
		if !containerIDRE.MatchString(l) {
			return nil, fmt.Errorf("docker ps: unexpected line %q", l)
		}
		ids = append(ids, l)
	}
	return ids, nil
}

// ownedBy reports whether an inspected container carries every label the reaper's listing asked
// for, so a wrong listing can never make a reaper remove a container outside its scope.
func (t *Task) ownedBy(c map[string]any, extra map[string]string) bool {
	labels, _ := field(c, "Config", "Labels")
	m, _ := labels.(map[string]any)
	want := map[string]string{LabelManaged: "1"}
	if t.Config.TestRun != "" {
		want[LabelTestRun] = t.Config.TestRun
	}
	for k, v := range extra {
		want[k] = v
	}
	for k, v := range want {
		if m[k] != v {
			return false
		}
	}
	return true
}

func (t *Task) rmForce(ctx context.Context, id string) error {
	if err := t.docker(ctx, io.Discard, io.Discard, "rm", "-f", id); err != nil {
		return fmt.Errorf("docker rm -f %s: %w", id, err)
	}
	return nil
}

// ReapStartup removes every container labelled io.minicloud.managed=1 and
// io.minicloud.worker_id=<Config.WorkerID> (Section 7.6 item 1). It returns how many it removed and
// every failure; the caller does not advertise container unless the error is nil (Section 8.1 item 8).
func (t *Task) ReapStartup(ctx context.Context) (int, error) {
	if err := t.Config.configErr(); err != nil {
		return 0, fmt.Errorf("startup reaper: %w", err)
	}
	ids, err := t.listManaged(ctx, LabelWorkerID+"="+t.Config.WorkerID)
	if err != nil {
		return 0, fmt.Errorf("startup reaper: %w", err)
	}
	var errs []error
	n := 0
	for _, id := range ids {
		c, err := t.inspect(ctx, id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !t.ownedBy(c, map[string]string{LabelWorkerID: t.Config.WorkerID}) {
			errs = append(errs, fmt.Errorf("startup reaper: %s listed but labels do not match; kept", id))
			continue
		}
		if err := t.rmForce(ctx, id); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	if n > 0 {
		slog.Info("container: startup reaper removed containers", "count", n)
	}
	return n, errors.Join(errs...)
}

// ReapExpired is one pass of the deadline reaper (Section 7.6 item 2): it removes every managed
// container whose base + timeout_seconds + 2 x lease is in the past, where base is State.StartedAt
// when the container has started and the top-level Created otherwise. A missing or invalid
// io.minicloud.timeout_seconds label counts as 0 (Section 8.1 item 8). A container whose times
// cannot be read is kept and reported.
func (t *Task) ReapExpired(ctx context.Context, lease time.Duration) (int, error) {
	if err := t.Config.configErr(); err != nil {
		return 0, fmt.Errorf("deadline reaper: %w", err)
	}
	if lease <= 0 {
		return 0, errors.New("deadline reaper: lease duration must be positive")
	}
	ids, err := t.listManaged(ctx)
	if err != nil {
		return 0, fmt.Errorf("deadline reaper: %w", err)
	}
	var errs []error
	n := 0
	for _, id := range ids {
		c, err := t.inspect(ctx, id)
		if err != nil {
			errs = append(errs, err) // removed meanwhile, or daemon trouble: next pass
			continue
		}
		if !t.ownedBy(c, nil) {
			errs = append(errs, fmt.Errorf("deadline reaper: %s listed but labels do not match; kept", id))
			continue
		}
		deadline, err := reapDeadline(c, lease)
		if err != nil {
			errs = append(errs, fmt.Errorf("deadline reaper: %s: %w; kept", id, err))
			continue
		}
		if !time.Now().After(deadline) {
			continue
		}
		if err := t.rmForce(ctx, id); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	if n > 0 {
		slog.Info("container: deadline reaper removed containers", "count", n)
	}
	return n, errors.Join(errs...)
}

// reapDeadline is base + timeout_seconds + 2 x lease for an inspected container.
func reapDeadline(c map[string]any, lease time.Duration) (time.Time, error) {
	started, err := inspectTime(c, "State", "StartedAt")
	if err != nil {
		return time.Time{}, err
	}
	base := started
	// "Has not started" is the zero time (P6), never a string compare against a local format.
	if started.IsZero() {
		if base, err = inspectTime(c, "Created"); err != nil {
			return time.Time{}, err
		}
	}
	return base.Add(time.Duration(timeoutLabel(c))*time.Second + 2*lease), nil
}

func inspectTime(c map[string]any, path ...string) (time.Time, error) {
	v, _ := field(c, path...)
	s, ok := v.(string)
	if !ok {
		return time.Time{}, fmt.Errorf("%s missing", joinPath(path))
	}
	tm, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s unreadable", joinPath(path))
	}
	return tm, nil
}

// timeoutLabel is io.minicloud.timeout_seconds, or 0 when missing or not a non-negative int32
// (the canary has none; the bound keeps the Duration from overflowing).
func timeoutLabel(c map[string]any) int64 {
	v, _ := field(c, "Config", "Labels", LabelTimeoutSeconds)
	s, _ := v.(string)
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
