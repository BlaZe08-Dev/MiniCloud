package abuse_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
	"github.com/BlaZe08-Dev/MiniCloud/tests/internal/sectest"
)

// bigEchoTask replaces the built-in echo (the only task type the worker registers for besides sleep
// and sha256_loop) with one that misbehaves: it returns more output and error text than the
// documented limits. It exists only in this test file.
type bigEchoTask struct {
	output string
	err    error
}

func (bigEchoTask) Name() string            { return "echo" }
func (bigEchoTask) Validate(_ []byte) error { return nil }
func (b bigEchoTask) Execute(_ context.Context, _ []byte) (string, error) {
	return b.output, b.err
}

// runOversizeJob runs the real worker agent against the real coordinator until the job is terminal
// and logs a timeline. A lost attempt (no result stored) is expired by the test only after the
// attempt has stayed RUNNING for 1.2 s of real time, which a delivered result never does.
func runOversizeJob(t *testing.T, kind string, tasks []executor.Task, payload string) (*sectest.Rig, string, time.Duration) {
	t.Helper()
	return runJobVia(t, kind, tasks, payload, nil)
}

// runJobVia is runOversizeJob with the worker talking to the coordinator through the URL that via
// returns for the rig (nil: straight to the rig).
func runJobVia(t *testing.T, kind string, tasks []executor.Task, payload string, via func(*sectest.Rig) string) (*sectest.Rig, string, time.Duration) {
	t.Helper()
	logs := sectest.CaptureLogs(t)
	r := sectest.NewRig(t, kind, sectest.Options{Lease: 30 * time.Second, Tasks: tasks})
	url := r.Srv.URL
	if via != nil {
		url = via(r)
	}
	job := r.SubmitTask("echo", payload, 3)

	reg := executor.NewRegistry()
	for _, task := range tasks {
		reg.Register(task)
	}
	agent := worker.NewAgent(&config.WorkerConfig{WorkerID: "w1", CoordinatorURL: url, HeartbeatInterval: time.Second, TotalSlots: 1}, reg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = agent.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	start := time.Now()
	seen := map[string]time.Time{}
	last := ""
	for time.Since(start) < 25*time.Second {
		j := r.Job(job)
		snap := string(j.State)
		stuck := false
		for _, a := range r.Attempts(job) {
			snap += fmt.Sprintf(" a%d=%s", a.AttemptNo, a.State)
			if a.State == domain.AttemptRunning {
				first, ok := seen[a.ID]
				if !ok {
					seen[a.ID] = time.Now()
				} else if time.Since(first) > 1200*time.Millisecond {
					stuck = true
				}
			}
		}
		if snap != last {
			t.Logf("[%s] T+%.2fs job/attempts: %s", kind, time.Since(start).Seconds(), snap)
			last = snap
		}
		if j.State.IsTerminal() {
			break
		}
		if stuck {
			t.Logf("[%s] T+%.2fs attempt stuck RUNNING with no result stored; expiring its lease and sweeping", kind, time.Since(start).Seconds())
			r.Expire()
			r.MustSweep()
			r.MakeRetryDue()
		}
		time.Sleep(100 * time.Millisecond)
	}
	elapsed := time.Since(start)
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "rejected") || strings.Contains(line, "committed") || strings.Contains(line, "renew") {
			t.Logf("[%s] worker log: %.230s", kind, line)
		}
	}
	return r, job, elapsed
}

func requireClean(t *testing.T, kind string, r *sectest.Rig, job string, elapsed time.Duration, wantState domain.JobState) {
	t.Helper()
	j := r.Job(job)
	atts := r.Attempts(job)
	for _, a := range atts {
		t.Logf("[%s] attempt %d: %s class=%s exit=%d output=%d bytes error=%.100q", kind, a.AttemptNo, a.State, a.ErrorClass, a.ExitCode, len(a.Output), a.Error)
	}
	t.Logf("[%s] final: job %s after %.2fs, %d attempt(s), %d result row(s)", kind, j.State, elapsed.Seconds(), len(atts), r.ResultRows(job))
	if j.State != wantState {
		t.Fatalf("[%s] job ended %s, want %s", kind, j.State, wantState)
	}
	for _, a := range atts {
		if a.State == domain.AttemptLost {
			t.Errorf("[%s] attempt %d is LOST: the result never reached the coordinator", kind, a.AttemptNo)
		}
		if len(a.Output) > executor.MaxOutputSizeBytes || len(a.Error) > executor.MaxErrorSizeBytes {
			t.Errorf("[%s] attempt %d stored %d output / %d error bytes, over the limits", kind, a.AttemptNo, len(a.Output), len(a.Error))
		}
	}
}

// TestAbuse_OversizeOutput_BuiltinEchoMidRuneTruncation drives the built-in echo executor, with no
// test executor, through the real worker. The 65,535-byte payload makes the echo output 65,544 bytes
// (the wrapper adds 9) and ends in 3-byte runes, so the 64 KiB cut falls inside one of them. Cutting
// bytes leaves invalid UTF-8; the worker's JSON encoder turns each stray byte into U+FFFD (3 bytes),
// the text grows past 64 KiB and the coordinator answers 400 OUTPUT_TOO_LARGE. Required: the job
// ends SUCCEEDED with a stored output within the limit and a truncation marker, no attempt LOST.
func TestAbuse_OversizeOutput_BuiltinEchoMidRuneTruncation(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		payload := `{"m":"` + strings.Repeat("a", 65227) + strings.Repeat("€", 100) + `"}`
		r, job, elapsed := runOversizeJob(t, kind, nil, payload)
		requireClean(t, kind, r, job, elapsed, domain.StateSucceeded)
		out := r.Attempts(job)[0].Output
		if !strings.HasSuffix(out, executor.TruncationMarker) {
			t.Errorf("[%s] stored output does not end with the truncation marker: tail %q", kind, out[max(0, len(out)-40):])
		}
	})
}

// TestAbuse_OversizeOutput_ErrorPathUncapped uses a test executor that fails with 100 KiB of
// output and 40 KiB of error text. The built-in cap covers only the success path of
// Registry.Execute; the error path returned the output and the error text unbounded. Required: the
// job ends FAILED (a PERMANENT failure does not retry) with both fields truncated and marked.
func TestAbuse_OversizeOutput_ErrorPathUncapped(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		task := bigEchoTask{output: strings.Repeat("o", 100*1024), err: fmt.Errorf("%w: %s", domain.ErrInvalidRequest, strings.Repeat("e", 40*1024))}
		r, job, elapsed := runOversizeJob(t, kind, []executor.Task{task}, `{}`)
		requireClean(t, kind, r, job, elapsed, domain.StateFailed)
		a := r.Attempts(job)[0]
		if !strings.HasSuffix(a.Error, executor.TruncationMarker) || !strings.HasSuffix(a.Output, executor.TruncationMarker) {
			t.Errorf("[%s] stored error/output not marked as truncated", kind)
		}
	})
}

// TestAbuse_OversizeOutput_PlainASCII is the control: plain ASCII over the limit on the success path
// was already capped by Registry.Execute and must keep ending SUCCEEDED, now with a marker.
func TestAbuse_OversizeOutput_PlainASCII(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		task := bigEchoTask{output: strings.Repeat("a", 100*1024)}
		r, job, elapsed := runOversizeJob(t, kind, []executor.Task{task}, `{}`)
		requireClean(t, kind, r, job, elapsed, domain.StateSucceeded)
		if out := r.Attempts(job)[0].Output; len(out) != executor.MaxOutputSizeBytes || !strings.HasSuffix(out, executor.TruncationMarker) {
			t.Errorf("[%s] stored %d bytes, want exactly %d ending in the marker", kind, len(out), executor.MaxOutputSizeBytes)
		}
	})
}

// The four hostile-text cases of the P4-4e fix round 2, through the real worker.

// TestAbuse_WorkerResult_NULEscapeInEchoPayload is case 1 with the built-in echo: a payload holding
// the JSON escape for NUL. Echo decodes and re-encodes, so its output carries the six characters
// of the escape, never a raw NUL byte. Required: the job ends SUCCEEDED, output stored as is.
func TestAbuse_WorkerResult_NULEscapeInEchoPayload(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		r, job, elapsed := runOversizeJob(t, kind, nil, `{"m":"a\u0000b"}`)
		requireClean(t, kind, r, job, elapsed, domain.StateSucceeded)
		if out := r.Attempts(job)[0].Output; strings.ContainsRune(out, 0) || !strings.Contains(out, `\u0000`) {
			t.Errorf("[%s] stored output %q, want the escape text and no raw NUL", kind, out)
		}
	})
}

// TestAbuse_WorkerResult_NULByteInOutput is case 1 with a task that returns a raw NUL byte (no
// built-in task can). The coordinator rejects NUL in output with 400 (F-4e-19). Required: the
// worker replaces the byte, the job ends SUCCEEDED and the stored output holds U+FFFD.
func TestAbuse_WorkerResult_NULByteInOutput(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		r, job, elapsed := runOversizeJob(t, kind, []executor.Task{bigEchoTask{output: "a\x00b"}}, `{}`)
		requireClean(t, kind, r, job, elapsed, domain.StateSucceeded)
		if out := r.Attempts(job)[0].Output; out != "a�b" {
			t.Errorf("[%s] stored output %q, want %q", kind, out, "a�b")
		}
	})
}

// TestAbuse_WorkerResult_InvalidUTF8InOutput is case 2: no built-in task can return invalid UTF-8
// (sleep and sha256_loop build JSON with the encoder, echo re-encodes), so a test task does.
func TestAbuse_WorkerResult_InvalidUTF8InOutput(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		r, job, elapsed := runOversizeJob(t, kind, []executor.Task{bigEchoTask{output: "a\xff\xfeb"}}, `{}`)
		requireClean(t, kind, r, job, elapsed, domain.StateSucceeded)
		if out := r.Attempts(job)[0].Output; out != "a��b" {
			t.Errorf("[%s] stored output %q, want %q", kind, out, "a��b")
		}
	})
}

// TestAbuse_WorkerResult_ErrorTextHostile is case 4: a failing task whose error text is near, at
// and over 10 KiB, made of NUL bytes and invalid bytes. Required: FAILED after one attempt, stored
// error valid, free of NUL and within 10,240 bytes.
func TestAbuse_WorkerResult_ErrorTextHostile(t *testing.T) {
	for _, n := range []int{10*1024 - 100, 10 * 1024, 10*1024 + 1, 40 * 1024} {
		n := n
		t.Run(fmt.Sprintf("n=%d", n), func(t *testing.T) {
			sectest.EachBackend(t, func(t *testing.T, kind string) {
				text := strings.Repeat("\x00\xffx", n/3+1)[:n]
				task := bigEchoTask{err: fmt.Errorf("%w: %s", domain.ErrInvalidRequest, text)}
				r, job, elapsed := runOversizeJob(t, kind, []executor.Task{task}, `{}`)
				requireClean(t, kind, r, job, elapsed, domain.StateFailed)
				e := r.Attempts(job)[0].Error
				if strings.ContainsRune(e, 0) || len(e) > executor.MaxErrorSizeBytes || !strings.HasPrefix(e, "invalid request") {
					t.Errorf("[%s] n=%d stored error of %d bytes unusable (NUL %v)", kind, n, len(e), strings.ContainsRune(e, 0))
				}
			})
		})
	}
}

// TestAbuse_WorkerResult_RejectedResultBecomesFailedJob goes through the real API and storage. A
// proxy in front of the coordinator corrupts the first result request (a NUL escape appears in the
// output, standing in for any content the worker did not anticipate), so the real coordinator
// answers 400 INVALID_REQUEST. Required: the worker sends its fallback failure report, the job ends
// FAILED on the first attempt (class PERMANENT, no retry) with the fallback text, nothing LOST.
func TestAbuse_WorkerResult_RejectedResultBecomesFailedJob(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		var corrupted atomic.Int32
		via := func(r *sectest.Rig) string {
			target, _ := url.Parse(r.Srv.URL)
			rp := httputil.NewSingleHostReverseProxy(target)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if strings.HasSuffix(req.URL.Path, "/result") && corrupted.Add(1) == 1 {
					body, _ := io.ReadAll(req.Body)
					body = []byte(strings.Replace(string(body), `"output":"`, `"output":"\u0000`, 1))
					req.Body = io.NopCloser(bytes.NewReader(body))
					req.ContentLength = int64(len(body))
				}
				rp.ServeHTTP(w, req)
			}))
			t.Cleanup(ts.Close)
			return ts.URL
		}
		r, job, elapsed := runJobVia(t, kind, nil, `{"m":"x"}`, via)
		requireClean(t, kind, r, job, elapsed, domain.StateFailed)
		atts := r.Attempts(job)
		if len(atts) != 1 || atts[0].State != domain.AttemptFailed || atts[0].ErrorClass != domain.ClassPermanent {
			t.Fatalf("[%s] attempts = %d, first %s class %s; want 1 FAILED PERMANENT", kind, len(atts), atts[0].State, atts[0].ErrorClass)
		}
		if want := "result rejected by coordinator: HTTP 400 INVALID_REQUEST"; atts[0].Error != want {
			t.Errorf("[%s] stored error %q, want %q", kind, atts[0].Error, want)
		}
		if n := corrupted.Load(); n != 2 {
			t.Errorf("[%s] result requests = %d, want the corrupted original and one fallback", kind, n)
		}
	})
}

// TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho was case 2 with the built-in echo: a payload
// holding raw invalid UTF-8 was accepted and echo returned it as is. Since C3b (owner decision
// 2026-12-03, SEC-071) POST /v1/jobs rejects invalid UTF-8 anywhere in the body, so that route into a
// worker is closed: the submit is 400 MALFORMED_JSON and no job is queued. Output replacement itself
// stays covered by TestAbuse_WorkerResult_InvalidUTF8InOutput, which uses a test task.
func TestAbuse_WorkerResult_InvalidUTF8ViaBuiltinEcho(t *testing.T) {
	sectest.EachBackend(t, func(t *testing.T, kind string) {
		r := sectest.NewRig(t, kind, sectest.Options{Lease: 30 * time.Second})
		resp := r.Do("POST", "/v1/jobs", "{\"task_type\":\"echo\",\"payload\":\"a\xffb\",\"max_attempts\":3}")
		if resp.Status != http.StatusBadRequest || resp.ErrCode() != "MALFORMED_JSON" {
			t.Fatalf("[%s] submit with invalid UTF-8: %s, want 400 MALFORMED_JSON", kind, resp)
		}
		if n := queued(t, r); n != 0 {
			t.Fatalf("[%s] %d queued jobs after the rejected submit, want 0", kind, n)
		}
		r.SubmitTask("echo", `"ab"`, 3) // positive control: the same body without the bad byte is accepted
		if n := queued(t, r); n != 1 {
			t.Fatalf("[%s] %d queued jobs after a valid submit, want 1", kind, n)
		}
	})
}
