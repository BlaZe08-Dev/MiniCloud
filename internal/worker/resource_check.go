package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// The worker's final memory check and its decline (ADR-0023 Section 7.5, V2-3d2b).
const (
	// probeCallTimeout bounds one checkProbe.Telemetry call (registration and the final check).
	probeCallTimeout = 2 * time.Second
	// maxCheckTermMB and maxCheckIntervalMS bound the resource_check values the worker accepts;
	// anything outside fails closed with probe_unknown.
	maxCheckTermMB     = 1 << 40
	maxCheckIntervalMS = int64(time.Hour / time.Millisecond)
)

// checkRecord is one attempt of this worker that passed the check: its demand, the receipt time of
// its assignment and how many copies of it run (the same attempt can be delivered twice). The record
// lives until the last copy ends.
type checkRecord struct {
	demandMB int64
	at       time.Time
	copies   int
}

// hostOverhead is a task whose runs use host memory outside requirements.memory_mb, which the final
// check adds to the demand (container.Task, V3-1f; an interface because cmd/worker must not import
// the container package, OD-30 C).
type hostOverhead interface{ HostOverheadMB() int64 }

// checkOutcome is the result of the final check and the numbers the decline log carries.
type checkOutcome struct {
	ok                         bool
	reason                     domain.DeclineReason
	availMiB                   *int64
	reserveMB, recentMB, demMB int64
}

var (
	errProbeUnavailable = errors.New("no resource probe")
	errProbeBusy        = errors.New("the previous resource probe call has not returned")
)

// sampleMemory makes one checkProbe.Telemetry call bounded by probeCallTimeout and returns the
// available memory (nil: unknown). The caller holds checkMu. A probe that ignores its context is
// abandoned after the timeout; until that call returns, further calls fail at once instead of
// stacking goroutines on it. A panic in the probe is recovered as an error.
func (a *Agent) sampleMemory(ctx context.Context) (*int64, error) {
	p := a.checkProbe
	if p == nil {
		return nil, errProbeUnavailable
	}
	if !a.probeBusy.CompareAndSwap(false, true) {
		return nil, errProbeBusy
	}
	pctx, cancel := context.WithTimeout(ctx, probeCallTimeout)
	defer cancel()
	type res struct {
		avail *int64
		err   error
	}
	ch := make(chan res, 1)
	go func() {
		var r res
		// Clear probeBusy before the send: the receiver may release checkMu at once, and the next
		// caller must not see the finished call as still busy.
		defer func() {
			if rec := recover(); rec != nil {
				logAgentPanic("resource_probe", nil, rec)
				r = res{err: errors.New("resource probe panicked")}
			}
			a.probeBusy.Store(false)
			ch <- r
		}()
		t, err := p.Telemetry(pctx)
		r = res{t.MemoryAvailableBytes, err}
	}()
	select {
	case r := <-ch:
		return r.avail, r.err
	case <-pctx.Done():
		return nil, pctx.Err()
	}
}

// checksResources is the checks_resources member of a registration: true only while attached to a
// node and when one live probe call reports available memory (ADR-0023 Section 7.5 "Old workers").
// A false while attached is logged once with its cause (never the raw error text).
func (a *Agent) checksResources(ctx context.Context, nodeID *string) bool {
	if nodeID == nil {
		return false
	}
	a.checkMu.Lock()
	defer a.checkMu.Unlock()
	avail, err := a.sampleMemory(ctx)
	cause := ""
	switch {
	case errors.Is(err, errProbeUnavailable):
		cause = "probe_unavailable"
	case errors.Is(err, errProbeBusy):
		cause = "probe_busy"
	case err != nil:
		cause = "probe_error"
	case avail == nil:
		cause = "memory_unknown"
	default:
		return true
	}
	slog.Warn("registering with checks_resources=false; the coordinator will not place jobs with memory_mb on this worker",
		"worker_id", a.cfg.WorkerID, "cause", cause)
	return false
}

// finalCheck is the worker's last memory test before running asg (ADR-0023 Section 7.5). skip is
// true for a job without memory_mb: no probe call at all. receivedAt is the assignment's receipt time.
// Read, test and record happen under one checkMu hold, so two attempts arriving together see each
// other's demand. A panic inside the check is probe_unknown.
func (a *Agent) finalCheck(ctx context.Context, asg *coordinator.WorkAssignment, receivedAt time.Time) (out checkOutcome, skip bool) {
	if asg.Requirements == nil || asg.Requirements.MemoryMB == nil {
		return checkOutcome{ok: true}, true
	}
	out = checkOutcome{reason: domain.DeclineProbeUnknown, demMB: *asg.Requirements.MemoryMB}
	rc := asg.ResourceCheck
	if rc == nil || rc.MemoryReserveMB < 0 || rc.MemoryReserveMB > maxCheckTermMB ||
		rc.TelemetryIntervalMS <= 0 || rc.TelemetryIntervalMS > maxCheckIntervalMS || out.demMB < 1 {
		return out, false // fail closed: a demand job without usable check values never runs
	}
	out.reserveMB = rc.MemoryReserveMB
	if t, err := a.registry.Get(asg.TaskType); err == nil {
		if h, ok := t.(hostOverhead); ok {
			// The container task's docker CLI and shim live outside its memory limit (V3-1f).
			if o := h.HostOverheadMB(); o > 0 {
				out.demMB = min(out.demMB, math.MaxInt64-o) + o // saturate, never wrap
			}
		}
	}

	a.checkMu.Lock()
	defer a.checkMu.Unlock()
	defer func() {
		if p := recover(); p != nil {
			logAgentPanic("resource_check", asg, p)
			out = checkOutcome{reason: domain.DeclineProbeUnknown, reserveMB: out.reserveMB, demMB: out.demMB}
		}
	}()
	avail, err := a.sampleMemory(ctx)
	if err != nil || avail == nil {
		return out, false
	}
	mib := domain.FloorMiB(*avail)
	out.availMiB = &mib
	// Attempts that passed within the last interval are not yet in the live sample; older ones are.
	cutoff := receivedAt.Add(-time.Duration(rc.TelemetryIntervalMS) * time.Millisecond)
	for id, r := range a.checked {
		if id != asg.AttemptID && r.at.After(cutoff) {
			out.recentMB += r.demandMB
		}
	}
	out.ok, out.reason = domain.WorkerMemoryCheck(avail, out.reserveMB, out.recentMB, out.demMB)
	if out.ok {
		// A second copy of a running attempt keeps one demand and adds a copy.
		a.checked[asg.AttemptID] = checkRecord{demandMB: out.demMB, at: receivedAt, copies: a.checked[asg.AttemptID].copies + 1}
	}
	return out, false
}

// forgetCheck ends one copy of the attempt and removes its record when no copy is left (a no-op
// when there is none).
func (a *Agent) forgetCheck(attemptID string) {
	a.checkMu.Lock()
	defer a.checkMu.Unlock()
	r, ok := a.checked[attemptID]
	if !ok {
		return
	}
	if r.copies--; r.copies > 0 {
		a.checked[attemptID] = r
		return
	}
	delete(a.checked, attemptID)
}

// logDecline logs a failed check: IDs, reason and the four numbers, never the lease token. For a
// task with a host overhead (the container task) demand_mib includes it.
func logDecline(asg *coordinator.WorkAssignment, out checkOutcome) {
	attrs := []any{"job_id", asg.JobID, "attempt_id", asg.AttemptID, "reason", string(out.reason)}
	if out.availMiB != nil {
		attrs = append(attrs, "available_mib", *out.availMiB)
	} else {
		attrs = append(attrs, "available_mib", "unknown")
	}
	attrs = append(attrs, "reserve_mib", out.reserveMB, "recent_mib", out.recentMB, "demand_mib", out.demMB)
	slog.Warn("final memory check failed; declining the attempt without running it", attrs...)
}

// declineOnce sends one decline and returns the status and the envelope's error code.
func (a *Agent) declineOnce(ctx context.Context, asg *coordinator.WorkAssignment, reason domain.DeclineReason) (int, string, error) {
	body, _ := json.Marshal(map[string]string{"lease_token": asg.LeaseToken, "worker_id": a.cfg.WorkerID, "reason": string(reason)})
	u := fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", a.cfg.CoordinatorURL, url.PathEscape(asg.JobID), url.PathEscape(asg.AttemptID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, safeCode(errorCode(raw)), nil
}

// deliverDecline delivers a decline with the result delivery's budget, backoff, lost-lease and
// shutdown rules (ADR-0023 Section 7.5). The job is never run. A coordinator without the endpoint
// (404 without a recognised code, 405) or one that rejects the body (400 other than MALFORMED_JSON)
// gets one TRANSIENT failure on /result instead. Any other 4xx except 408 and 429 is final.
func (a *Agent) deliverDecline(ctx context.Context, run *attemptRun, asg *coordinator.WorkAssignment, reason domain.DeclineReason) {
	dctx, expired, stop := a.deliveryBudget(ctx, asg)
	defer stop()
	for n := 1; ; n++ {
		if run.isLost() {
			slog.Warn("lease lost while declining; sending nothing", "job_id", asg.JobID, "attempt_id", asg.AttemptID)
			return
		}
		status, code, err := a.declineOnce(dctx, asg, reason)
		fallback := ""
		switch {
		case err == nil && status == http.StatusOK:
			slog.Info("decline delivered", "job_id", asg.JobID, "attempt_id", asg.AttemptID, "reason", string(reason))
			return
		case err == nil && (status == http.StatusConflict || status == http.StatusForbidden ||
			status == http.StatusNotFound && recognizedNotFound[code]):
			slog.Warn("coordinator ended the decline (final)", "job_id", asg.JobID, "attempt_id", asg.AttemptID, "status", status, "code", code)
			return
		case err == nil && (status == http.StatusNotFound || status == http.StatusMethodNotAllowed):
			fallback = "declined: coordinator has no decline endpoint"
		case err == nil && status == http.StatusBadRequest && code == "MALFORMED_JSON":
			// The body is json.Marshal output, so this is a transit fault: retry (as isValidationRejection).
		case err == nil && status == http.StatusBadRequest:
			fallback = "declined: rejected by coordinator (HTTP 400)"
		case err == nil && status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests:
			slog.Warn("coordinator refused the decline (final); the lease will expire and the job be reclaimed",
				"job_id", asg.JobID, "attempt_id", asg.AttemptID, "status", status, "code", code)
			return
		}
		if fallback != "" {
			slog.Warn("coordinator did not take the decline; reporting one TRANSIENT failure instead",
				"job_id", asg.JobID, "attempt_id", asg.AttemptID, "status", status, "code", code)
			stop() // the result delivery has its own budget
			a.deliverResult(ctx, run, asg, 1, "", fallback, domain.ClassTransient)
			return
		}
		// 5xx, 408, 429, 400 MALFORMED_JSON and transport errors: retry until the budget.
		slog.Warn("decline not delivered, retrying", "job_id", asg.JobID, "attempt_id", asg.AttemptID, "status", status, "err", err, "attempt", n)
		t := a.clock.NewTimer(ComputeBackoffWithJitter(n, deliveryBackoffBase, deliveryBackoffMax))
		select {
		case <-t.C():
			continue
		case <-dctx.Done():
		case <-run.lost:
			t.Stop()
			continue // the check at the top drops it
		}
		t.Stop()
		if expired() {
			slog.Error("gave up delivering the decline after the delivery budget; the lease will expire and the job be reclaimed",
				"job_id", asg.JobID, "attempt_id", asg.AttemptID, "budget", ResultDeliveryBudget)
		} else {
			slog.Warn("decline delivery interrupted by shutdown", "job_id", asg.JobID, "attempt_id", asg.AttemptID)
		}
		return
	}
}
