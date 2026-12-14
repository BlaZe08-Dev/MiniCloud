package container

import (
	"bytes"
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

// Fixed container settings (ADR-0024 Section 6.1; the numbers are placeholders there).
const (
	containerUser = "65534:65534"
	workDir       = "/work"
	tmpTmpfsOpts  = "rw,nosuid,nodev,size=8m"

	// StderrTailBytes is how much of the end of stderr feeds the error text (Section 7.3).
	StderrTailBytes = 8 * 1024
	// DefaultStopBudget bounds the whole stop path (Section 7.4 step 5) and every other cleanup when
	// Config.StopBudget is zero. [Proposed; placeholder]
	DefaultStopBudget = 20 * time.Second
	// DefaultStopGrace is the docker stop --time when Config.StopGrace is zero (Section 7.4 step 2).
	// [Proposed; placeholder]
	DefaultStopGrace = 5 * time.Second
	// stopSlack is added to the grace for the docker stop call's own context (Section 7.4 step 2).
	stopSlack = 5 * time.Second
	// maxCLIOutput caps what is kept from a docker call other than start (inspect JSON, errors).
	maxCLIOutput = 1 << 20
	// cliWaitDelay keeps a docker child's open pipes from holding Wait after it is killed (Section 7.4).
	cliWaitDelay = 2 * time.Second
)

// Labels of a managed container (ADR-0024 Section 7.1).
const (
	LabelManaged        = "io.minicloud.managed"
	LabelJobID          = "io.minicloud.job_id"
	LabelAttemptID      = "io.minicloud.attempt_id"
	LabelWorkerID       = "io.minicloud.worker_id"
	LabelTimeoutSeconds = "io.minicloud.timeout_seconds"
	// LabelTestRun marks test containers (Config.TestRun); production never sets it.
	LabelTestRun = "io.minicloud.test_run"
)

// testRunRE is the value alphabet of Config.TestRun: short, and safe in a --filter argument.
var testRunRE = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// errVerify is a verification mismatch: the daemon did not apply what was asked (Section 6.3 step 3).
var errVerify = errors.New("container verification mismatch")

// spec is everything a docker create needs. Only the worker builds it; payload values reach it only
// as the image (validated and allowlisted), command elements after the image and --env values.
type spec struct {
	name    string
	labels  [][2]string
	image   string
	command []string
	env     map[string]string
	lim     ResolvedLimits
}

func workTmpfsOpts(tmpfsMB int) string {
	return fmt.Sprintf("rw,nosuid,nodev,size=%dm,mode=1777", tmpfsMB)
}

// createArgs is the docker create argument list of ADR-0024 Section 6.1. Every flag comes before the
// image; the payload's command comes after it, so Docker passes it to the program (P10).
func createArgs(s spec) []string {
	mem := strconv.FormatInt(s.lim.MemoryMB, 10) + "m"
	a := []string{"create", "--name", s.name}
	for _, l := range s.labels {
		a = append(a, "--label", l[0]+"="+l[1])
	}
	a = append(a,
		"--network", "none",
		"--read-only",
		"--tmpfs", workDir+":"+workTmpfsOpts(s.lim.TmpfsMB),
		"--workdir", workDir,
		"--tmpfs", "/tmp:"+tmpTmpfsOpts,
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--user", containerUser,
		"--memory", mem,
		"--memory-swap", mem,
		"--cpus", fmt.Sprintf("%d.%03d", s.lim.CPUsMilli/1000, s.lim.CPUsMilli%1000),
		"--pids-limit", strconv.Itoa(s.lim.PIDs),
		"--ulimit", "nofile=1024:1024",
		"--ulimit", "core=0",
		"--ipc", "private",
		"--cgroupns", "private",
		"--init",
		"--entrypoint", "",
		"--log-driver", "none",
		"--restart", "no",
	)
	keys := make([]string, 0, len(s.env))
	for k := range s.env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		// Always NAME=VALUE: "--env NAME" alone would copy the CLI's own variable (Section 6.1). The
		// name is validated to start with a letter or '_', so the element never looks like a flag.
		a = append(a, "--env", k+"="+s.env[k])
	}
	a = append(a, s.image)
	return append(a, s.command...)
}

// configErr reports a worker configuration that cannot drive Docker safely (Section 6.4).
func (c Config) configErr() error {
	switch {
	case !filepath.IsAbs(c.DockerPath):
		return errors.New("docker path is not absolute")
	case c.DockerHost == "":
		return errors.New("DOCKER_HOST is not set")
	case !filepath.IsAbs(c.ConfigDir):
		return errors.New("docker config directory is not absolute")
	case !emptyDir(c.ConfigDir):
		return errors.New("docker config directory is missing, not a directory, or not empty")
	case c.WorkerID == "":
		return errors.New("worker ID is not set")
	case c.TestRun != "" && !testRunRE.MatchString(c.TestRun):
		return errors.New("test run label is not 1 to 32 characters of [a-z0-9-]")
	case c.StopGrace < 0 || c.StopBudget < 0:
		return errors.New("stop grace or stop budget is negative")
	}
	return nil
}

// emptyDir reports whether path is an existing directory with no entries, so the CLI reads no
// config.json or credential helpers from it (Section 6.4).
func emptyDir(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	return err == io.EOF
}

// cappedBuffer keeps the first limit bytes and counts the rest, so a flood never grows memory.
type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	discarded int64
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		n := min(room, len(p))
		b.buf.Write(p[:n])
		b.discarded += int64(len(p) - n)
	} else {
		b.discarded += int64(len(p))
	}
	return len(p), nil
}

// tailBuffer keeps only the last limit bytes (Section 7.3: the end of stderr holds the error).
type tailBuffer struct {
	buf       []byte
	limit     int
	discarded int64
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.limit; over > 0 {
		b.discarded += int64(over)
		b.buf = append(b.buf[:0], b.buf[over:]...)
	}
	return len(p), nil
}

// docker runs one CLI call under ctx with the explicit minimal environment of Section 6.4: never
// the worker's environment, never a PATH lookup, never the user's Docker config.
func (t *Task) docker(ctx context.Context, stdout, stderr io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, t.Config.DockerPath, append([]string{"--config", t.Config.ConfigDir}, args...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "DOCKER_HOST=" + t.Config.DockerHost}
	cmd.Stdin = nil
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = cliWaitDelay
	return cmd.Run()
}

// dockerOut runs a call and returns its capped stdout.
func (t *Task) dockerOut(ctx context.Context, args ...string) ([]byte, error) {
	out := &cappedBuffer{limit: maxCLIOutput}
	err := t.docker(ctx, out, &cappedBuffer{limit: maxCLIOutput}, args...)
	return out.buf.Bytes(), err
}

// inspect returns the single object of docker inspect, decoded strictly enough that a duplicate or
// case-variant member cannot hide a value (encoding/json/v2 defaults).
func (t *Task) inspect(ctx context.Context, name string) (map[string]any, error) {
	raw, err := t.dockerOut(ctx, "inspect", name) // the form measured in P5
	if err != nil {
		return nil, fmt.Errorf("docker inspect: %w", err)
	}
	var arr []map[string]any
	if err := jsonv2.Unmarshal(raw, &arr); err != nil || len(arr) != 1 {
		return nil, fmt.Errorf("%w: inspect output is not one object", errVerify)
	}
	return arr[0], nil
}

// field returns the value at a dotted JSON path and whether every step exists.
func field(m map[string]any, path ...string) (any, bool) {
	var v any = m
	for _, p := range path {
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = obj[p]; !ok {
			return nil, false
		}
	}
	return v, true
}

func isEmptyList(v any, present bool) bool {
	if !present {
		return false
	}
	if v == nil {
		return true
	}
	l, ok := v.([]any)
	return ok && len(l) == 0
}

func stringList(v any) ([]string, bool) {
	l, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, len(l))
	for i, e := range l {
		if out[i], ok = e.(string); !ok {
			return nil, false
		}
	}
	return out, true
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// verifyMismatches compares a created container against ADR-0024 Section 6.3 step 2 and returns the
// names of the fields that differ (never their values). A missing field is a mismatch, except
// HostConfig.Mounts: Docker omits that key when it is empty (measured under mcworker, 2026-12-14).
func verifyMismatches(c map[string]any, s spec) []string {
	var bad []string
	str := func(want string, path ...string) {
		if v, ok := field(c, path...); !ok || v != want {
			bad = append(bad, joinPath(path))
		}
	}
	boolean := func(want bool, path ...string) {
		if v, ok := field(c, path...); !ok || v != want {
			bad = append(bad, joinPath(path))
		}
	}
	number := func(want int64, path ...string) {
		v, ok := field(c, path...)
		f, isNum := v.(float64)
		if !ok || !isNum || f != float64(want) {
			bad = append(bad, joinPath(path))
		}
	}
	empty := func(path ...string) {
		if v, ok := field(c, path...); !isEmptyList(v, ok) {
			bad = append(bad, joinPath(path))
		}
	}
	list := func(want []string, path ...string) {
		v, ok := field(c, path...)
		got, isList := stringList(v)
		if !ok || !isList || !equalStrings(got, want) {
			bad = append(bad, joinPath(path))
		}
	}
	h := "HostConfig"
	mem := s.lim.MemoryMB * 1048576

	str("none", h, "NetworkMode")
	boolean(true, h, "ReadonlyRootfs")
	boolean(false, h, "Privileged")
	list([]string{"ALL"}, h, "CapDrop")
	empty(h, "CapAdd")
	list([]string{"no-new-privileges"}, h, "SecurityOpt")
	number(mem, h, "Memory")
	number(mem, h, "MemorySwap")
	number(int64(s.lim.CPUsMilli)*1000000, h, "NanoCpus")
	number(int64(s.lim.PIDs), h, "PidsLimit")
	if !ulimitsOK(field(c, h, "Ulimits")) {
		bad = append(bad, "HostConfig.Ulimits")
	}
	if v, ok := field(c, h, "Tmpfs"); !tmpfsOK(v, ok, s.lim.TmpfsMB) {
		bad = append(bad, "HostConfig.Tmpfs")
	}
	empty(h, "Binds")
	if v, ok := field(c, h, "Mounts"); ok && !isEmptyList(v, ok) {
		bad = append(bad, "HostConfig.Mounts")
	}
	empty(h, "VolumesFrom")
	empty("Mounts")
	empty(h, "Devices")
	str("private", h, "IpcMode")
	str("", h, "PidMode")
	str("", h, "UTSMode")
	str("", h, "UsernsMode")
	str("private", h, "CgroupnsMode")
	boolean(true, h, "Init")
	str("no", h, "RestartPolicy", "Name")
	str("none", h, "LogConfig", "Type")
	str(containerUser, "Config", "User")
	str(workDir, "Config", "WorkingDir")
	list(s.command, "Config", "Cmd")
	empty("Config", "Entrypoint")
	return bad
}

func joinPath(p []string) string {
	s := p[0]
	for _, e := range p[1:] {
		s += "." + e
	}
	return s
}

func ulimitsOK(v any, present bool) bool {
	l, ok := v.([]any)
	if !present || !ok || len(l) != 2 {
		return false
	}
	want := map[string]float64{"core": 0, "nofile": 1024}
	seen := map[string]bool{}
	for _, e := range l {
		u, ok := e.(map[string]any)
		if !ok || len(u) != 3 {
			return false
		}
		name, _ := u["Name"].(string)
		w, known := want[name]
		if !known || seen[name] || u["Hard"] != w || u["Soft"] != w {
			return false
		}
		seen[name] = true
	}
	return true
}

func tmpfsOK(v any, present bool, tmpfsMB int) bool {
	m, ok := v.(map[string]any)
	return present && ok && len(m) == 2 && m[workDir] == workTmpfsOpts(tmpfsMB) && m["/tmp"] == tmpTmpfsOpts
}

// createAndVerify runs Section 6.3 steps 1 and 2. A create or inspect call that fails is returned as
// is; a container that differs from the spec is errVerify with the field names.
func (t *Task) createAndVerify(ctx context.Context, s spec) error {
	if err := t.docker(ctx, io.Discard, &cappedBuffer{limit: maxCLIOutput}, createArgs(s)...); err != nil {
		return fmt.Errorf("docker create: %w", err)
	}
	c, err := t.inspect(ctx, s.name)
	if err != nil {
		return err
	}
	if bad := verifyMismatches(c, s); len(bad) > 0 {
		return fmt.Errorf("%w: %v", errVerify, bad)
	}
	return nil
}

// startAttached runs docker start --attach and captures the two streams separately (Section 7.3).
func (t *Task) startAttached(ctx context.Context, name string) (stdout, stderrTail string, discarded int64) {
	out := &cappedBuffer{limit: executor.MaxOutputSizeBytes + 1} // one byte over, so ClampText marks the cut
	errTail := &tailBuffer{limit: StderrTailBytes}
	// The CLI's exit code mirrors the program's (P2); only the inspected state is used.
	_ = t.docker(ctx, out, errTail, "start", "--attach", name)
	return out.buf.String(), string(errTail.buf), out.discarded + errTail.discarded
}

// remove runs docker rm -f under its own budget: the job's context may already be over.
func (t *Task) remove(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), t.stopBudget())
	defer cancel()
	if err := t.docker(ctx, io.Discard, io.Discard, "rm", "-f", name); err != nil {
		slog.Warn("container: docker rm -f failed; the reaper removes it later", "container", name, "err", err)
	}
}

func (t *Task) stopBudget() time.Duration {
	if t.Config.StopBudget > 0 {
		return t.Config.StopBudget
	}
	return DefaultStopBudget
}

// managedLabels is the label prefix of every container this task creates: managed, then the test
// run label when Config.TestRun is set, then extra.
func (t *Task) managedLabels(extra ...[2]string) [][2]string {
	l := [][2]string{{LabelManaged, "1"}}
	if t.Config.TestRun != "" {
		l = append(l, [2]string{LabelTestRun, t.Config.TestRun})
	}
	return append(l, extra...)
}

// stop runs ADR-0024 Section 7.4 steps 2 to 4 under budget (step 5), after the caller has killed
// and waited for the attached docker start (step 1). It returns every failed step ("is not running"
// from docker kill is not a failure); nil means every step it ran succeeded. Every call is a docker child that t.docker waits for, so stop never
// returns while one of them runs; once budget ends the remaining steps are skipped and the reaper
// (Section 7.6) removes the container later.
func (t *Task) stop(budget context.Context, name string) error {
	var errs []error
	grace := t.Config.StopGrace
	if grace <= 0 {
		grace = DefaultStopGrace
	}
	graceSec := int((grace + time.Second - 1) / time.Second)

	// Step 2: SIGTERM, then SIGKILL by Docker after the grace, under grace + 5 s.
	stepCtx, cancel := context.WithTimeout(budget, time.Duration(graceSec)*time.Second+stopSlack)
	stopErr := t.docker(stepCtx, io.Discard, io.Discard, "stop", "--time", strconv.Itoa(graceSec), name)
	cancel()

	// Step 3: kill only if stop failed and the container is not known to have exited.
	if stopErr != nil {
		errs = append(errs, fmt.Errorf("docker stop: %w", stopErr))
	}
	if stopErr != nil && budget.Err() == nil {
		state, err := t.inspect(budget, name)
		if status, _ := field(state, "State", "Status"); err != nil || status != "exited" {
			kerr := &cappedBuffer{limit: maxCLIOutput}
			if err := t.docker(budget, io.Discard, kerr, "kill", name); err != nil &&
				!bytes.Contains(kerr.buf.Bytes(), []byte("is not running")) {
				errs = append(errs, fmt.Errorf("docker kill: %w", err))
			}
		}
	}

	// Step 4.
	if budget.Err() == nil {
		if err := t.docker(budget, io.Discard, io.Discard, "rm", "-f", name); err != nil {
			errs = append(errs, fmt.Errorf("docker rm -f: %w", err))
		}
	}
	if budget.Err() != nil {
		errs = append(errs, fmt.Errorf("stop budget exhausted: %w", budget.Err()))
	}
	return errors.Join(errs...)
}

// decline returns the decline error, or the context's error when the job is already over, so a
// cancelled or timed-out attempt is never reported as a decline.
func decline(ctx context.Context, step string, cause error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	slog.Warn("container: declining the attempt", "step", step, "err", cause)
	return &executor.DeclineError{Reason: domain.DeclineContainerUnavailable}
}

// Execute runs ADR-0024 Section 7.2 steps 1 to 7. A decline is returned only before docker start;
// once the program may have run, the result is always a result.
func (t *Task) Execute(ctx context.Context, payload []byte) (string, error) {
	// Step 1: validate again (allowlist included) and join the limits with memory_mb.
	p, err := DecodeAndValidate(payload, t.Config)
	if err != nil {
		return "", fmt.Errorf("%w: %v", domain.ErrInvalidRequest, err)
	}
	mb, ok := executor.MemoryMB(ctx)
	if !ok {
		return "", fmt.Errorf("%w: requirements.memory_mb is required for container tasks", domain.ErrInvalidRequest)
	}
	lim, err := ResolveLimits(p, &domain.Requirements{MemoryMB: &mb})
	if err != nil {
		return "", err
	}
	att, ok := executor.Attempt(ctx)
	if !ok || !validID(att.AttemptID) || !validID(att.JobID) || att.TimeoutSeconds < 0 {
		return "", fmt.Errorf("%w: container task needs a valid attempt identity", domain.ErrInvalidRequest)
	}
	if err := t.Config.configErr(); err != nil {
		return "", decline(ctx, "config", err)
	}
	if t.broken.Load() {
		return "", decline(ctx, "capability_broken", errVerify)
	}

	// Step 2: the image must already be present; the worker never pulls (OD-31 A).
	if _, err := t.dockerOut(ctx, "image", "inspect", "--format", "{{.Id}}", p.Image); err != nil {
		return "", decline(ctx, "image_inspect", err)
	}

	// Step 3: a leftover of the same attempt is removed; step 7's removal is deferred from here on,
	// except after the stop path, which removes the container itself within its budget.
	name := "mc-" + att.AttemptID
	t.remove(name)
	cleanup := true
	defer func() {
		if cleanup {
			t.remove(name)
		}
	}()

	// Step 4: create, verify, start.
	s := spec{
		name: name,
		labels: t.managedLabels(
			[2]string{LabelJobID, att.JobID},
			[2]string{LabelAttemptID, att.AttemptID},
			[2]string{LabelWorkerID, t.Config.WorkerID},
			[2]string{LabelTimeoutSeconds, strconv.Itoa(att.TimeoutSeconds)},
		),
		image: p.Image, command: p.Command, env: p.Env, lim: lim,
	}
	if err := t.createAndVerify(ctx, s); err != nil {
		if errors.Is(err, errVerify) {
			// The daemon or host changed: no further container job runs here until restart.
			t.broken.Store(true)
		}
		return "", decline(ctx, "create_verify", err)
	}

	// Step 5. The stop budget (Section 7.4 step 5) starts when ctx ends and covers step 1 too: the
	// attached start runs under ctx, so ctx ending kills it and startAttached waits for it.
	budget, endBudget := context.WithCancel(context.WithoutCancel(ctx))
	defer endBudget()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(t.stopBudget(), endBudget) })()
	stdout, stderrTail, discarded := t.startAttached(ctx, name)
	if discarded > 0 {
		slog.Info("container: output past the caps discarded", "container", name, "bytes", discarded)
	}
	if err := ctx.Err(); err != nil {
		// Timeout, cancellation, lease loss or shutdown (Section 7.4). The registry's timeout
		// branch maps a deadline; a cancelled or lost attempt reports as before.
		cleanup = false
		if serr := t.stop(budget, name); serr != nil {
			slog.Warn("container: stop path step failed; if rm -f is among them the reaper removes the container later", "container", name, "err", serr)
		}
		return stdout, err
	}

	// Step 6: the inspected state decides, never the CLI's exit code.
	state, err := t.inspect(ctx, name)
	if err != nil {
		return stdout, &executor.ExitError{Code: 1, Class: domain.ClassUnknown,
			Msg: executor.ClampText("daemon_error: inspect after run failed: "+err.Error(), executor.MaxErrorSizeBytes)}
	}
	if v, ok := field(state, "AppArmorProfile"); ok {
		// Recorded, not required (Section 6.3; rootless Docker usually applies no profile).
		slog.Info("container: AppArmor profile after run", "container", name, "apparmor_profile", v)
	}
	// Step 7.
	return mapExit(state, p.Command[0], stdout, stderrTail)
}

// validID is the coordinator's identifier alphabet, which Docker names and labels accept.
func validID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		b := id[i]
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-') {
			return false
		}
	}
	return true
}

// tiniExecFailed reports whether stderr holds docker-init's exec failure for command0 (OD-35 A).
func tiniExecFailed(stderrTail, command0 string) bool {
	re := regexp.MustCompile(`\[FATAL tini \(\d+\)\] exec ` + regexp.QuoteMeta(command0) + ` failed:`)
	return re.MatchString(stderrTail)
}

func exitErr(code int, class domain.ErrorClass, prefix, stderrTail string) *executor.ExitError {
	return &executor.ExitError{Code: code, Class: class, Msg: executor.ClampText(prefix+stderrTail, executor.MaxErrorSizeBytes)}
}

// mapExit is the ordered table of ADR-0024 Section 7.5 for a program that was started; the first
// match wins. Timeout, cancellation and lease loss never get here.
func mapExit(state map[string]any, command0, stdout, stderrTail string) (string, error) {
	oom, okOOM := field(state, "State", "OOMKilled")
	status, okStatus := field(state, "State", "Status")
	stErr, okErr := field(state, "State", "Error")
	codeV, okCode := field(state, "State", "ExitCode")
	codeF, isNum := codeV.(float64)
	code := int(codeF)

	switch {
	// OOM first, whatever the exit code: a killed child under a surviving PID 1 leaves 0 (P3).
	case okOOM && oom == true:
		return stdout, exitErr(137, domain.ClassPermanent, "oom_killed: ", stderrTail)
	case !okOOM || !okStatus || !okErr || !okCode || !isNum || float64(code) != codeF:
		return stdout, exitErr(1, domain.ClassUnknown, "daemon_error: incomplete container state: ", stderrTail)
	case status != "exited" || stErr != "":
		msg, _ := stErr.(string)
		return stdout, exitErr(1, domain.ClassUnknown, "daemon_error: "+msg+": ", stderrTail)
	case code == 0:
		return stdout, nil
	case (code == 126 || code == 127) && tiniExecFailed(stderrTail, command0):
		return stdout, exitErr(code, domain.ClassPermanent, fmt.Sprintf("exit %d: ", code), stderrTail)
	default:
		return stdout, exitErr(code, domain.ClassUnknown, fmt.Sprintf("exit %d: ", code), stderrTail)
	}
}
