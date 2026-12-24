package main

// Scenario load (LOAD-1): how many workers one coordinator can serve on this machine. This file is
// the matrix, the limits and the summary; loadcell.go runs one cell.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Limits of docs/post-v1/V4_LOAD_PLAN.md Section 3 (branch agent/claude/V4-0-design), fixed there
// before the first measurement.
const (
	limitLockShare  = 0.30 // M1, idle
	limitStartMs    = 1000 // M2, p95
	limitReportMs   = 250  // M3, p95
	limitPGCores    = 0.25 // M5, idle
	voidSimShare    = 0.50 // the simulation takes more than this share of the machine
	voidOtherShare  = 0.10 // [Proposed; placeholder] so do programs that do not belong to the test
	voidClockJump   = time.Second
	quietShare      = 0.10 // [Proposed; placeholder] a cell starts below this processor use
	loadStatusGood  = "good"
	loadStatusSlow  = "slow"
	loadStatusBroke = "broken"
)

var loadKinds = []string{"idle", "rate1", "rate5", "burst"}

// brokenReason says why the cluster did not carry the load, or "".
func brokenReason(r CellResult) string {
	switch {
	case r.Registered < r.Workers:
		return fmt.Sprintf("only %d of %d workers registered", r.Registered, r.Workers)
	case r.LostAttempts > 0:
		return fmt.Sprintf("%d attempts lost although their workers were alive", r.LostAttempts)
	case r.Unhealthy > 0:
		return fmt.Sprintf("%d living workers were counted as dead", r.Unhealthy)
	case r.Unfinished > 0:
		return fmt.Sprintf("%d of %d jobs not finished in time", r.Unfinished, r.Jobs)
	case r.RefusedSubmits > 0:
		return fmt.Sprintf("%d jobs were not accepted", r.RefusedSubmits)
	}
	return ""
}

// voidReason says why the numbers do not count, or "".
func voidReason(r CellResult, a, b snapshot, battery bool) string {
	switch {
	case battery:
		return "on battery"
	case b.wall.Sub(a.wall)-b.at.Sub(a.at) > voidClockJump:
		return "the machine slept"
	case r.SimShare > voidSimShare:
		return fmt.Sprintf("the simulation took %.0f%% of the processor", 100*r.SimShare)
	case r.CPU["machine"] > 0 && r.CPU["other"]/r.CPU["machine"] > voidOtherShare:
		return fmt.Sprintf("other programs took %.0f%% of the processor", 100*r.CPU["other"]/r.CPU["machine"])
	case len(r.ReportMs) < r.Jobs-r.Unfinished-r.LostAttempts:
		return fmt.Sprintf("the harness saw %d results of %d finished jobs", len(r.ReportMs), r.Jobs-r.Unfinished)
	}
	return ""
}

// Row is the median of the valid repetitions of one load at one number of workers.
type Row struct {
	Kind                              string
	Workers                           int
	TLS                               bool
	Cells, Void, Broken               int
	Lock, LockDB, WaitMs, StartP95    float64
	ReportP95, PG, JobsPerSecond, Sim float64
	Coord, Polls                      float64
	Lost                              int // sum, never a median
	Reason                            string
}

func rowsOf(cells []CellResult) []Row {
	var rows []Row
	for _, c := range cells {
		if !slices.ContainsFunc(rows, func(r Row) bool { return r.Kind == c.Kind && r.Workers == c.Workers && r.TLS == c.TLS }) {
			rows = append(rows, newRow(cells, c.Kind, c.Workers, c.TLS))
		}
	}
	slices.SortStableFunc(rows, func(x, y Row) int {
		if x.TLS != y.TLS {
			if x.TLS {
				return 1
			}
			return -1
		}
		if d := slices.Index(loadKinds, x.Kind) - slices.Index(loadKinds, y.Kind); d != 0 {
			return d
		}
		return x.Workers - y.Workers
	})
	return rows
}

func newRow(cells []CellResult, kind string, workers int, tls bool) Row {
	r := Row{Kind: kind, Workers: workers, TLS: tls}
	var valid []CellResult
	for _, c := range cells {
		if c.Kind != kind || c.Workers != workers || c.TLS != tls {
			continue
		}
		r.Cells++
		if c.Void != "" {
			r.Void++
			continue
		}
		valid = append(valid, c)
		r.Lost += c.LostAttempts
		if c.Broken != "" {
			r.Broken++
			r.Reason = c.Broken
		}
	}
	if len(valid) == 0 {
		return r
	}
	med := func(f func(CellResult) float64) float64 {
		var v []float64
		for _, c := range valid {
			v = append(v, f(c))
		}
		return Summarize(v).Median
	}
	r.Lock = med(func(c CellResult) float64 { return c.LockHeld })
	r.LockDB = med(func(c CellResult) float64 { return c.LockDB })
	r.WaitMs = med(func(c CellResult) float64 { return c.LockWaitMs })
	r.StartP95 = med(func(c CellResult) float64 { return c.StartP95Ms })
	r.ReportP95 = med(func(c CellResult) float64 { return c.ReportP95Ms })
	r.PG = med(func(c CellResult) float64 { return c.PGCores })
	r.JobsPerSecond = med(func(c CellResult) float64 { return c.JobsPerSecond })
	r.Sim = med(func(c CellResult) float64 { return c.SimShare })
	r.Coord = med(func(c CellResult) float64 { return c.CPU[cpuCoord] })
	r.Polls = med(func(c CellResult) float64 { return c.PollsPerSecond })
	return r
}

// status is good (inside every limit that applies to this load), slow, broken (most repetitions
// broke, or an attempt was lost), or "void".
func (r Row) status() string {
	valid := r.Cells - r.Void
	switch {
	case valid == 0:
		return "void"
	case r.Lost > 0 || 2*r.Broken > valid:
		return loadStatusBroke
	case r.Kind == "idle" && (r.Lock > limitLockShare || r.PG > limitPGCores):
		return loadStatusSlow
	case strings.HasPrefix(r.Kind, "rate") && r.StartP95 > limitStartMs:
		return loadStatusSlow
	case r.Kind == "rate5" && r.ReportP95 > limitReportMs:
		return loadStatusSlow
	}
	return loadStatusGood
}

// largestWorking is the largest number of workers at which neither idle nor rate5 (without TLS) broke.
func largestWorking(cells []CellResult) int {
	best := 0
	for _, r := range rowsOf(cells) {
		if r.TLS || r.Kind != "idle" || !usable(r.status()) {
			continue
		}
		if usable(newRow(cells, "rate5", r.Workers, false).status()) {
			best = max(best, r.Workers)
		}
	}
	return best
}

func usable(status string) bool { return status == loadStatusGood || status == loadStatusSlow }

// skipReason says why a cell is not run after the cells so far, or "".
func skipReason(cells []CellResult, c Cell) string {
	for _, r := range rowsOf(cells) {
		if r.TLS != c.TLS {
			continue
		}
		if r.Kind == c.Kind && r.Workers < c.Workers && r.status() == loadStatusBroke {
			return fmt.Sprintf("%s was broken at %d workers", c.Kind, r.Workers)
		}
		if c.Workers > 500 && r.Workers == 500 && r.Void > 0 {
			return "there were void cells at 500 workers"
		}
	}
	return ""
}

// plainCells orders the matrix by number of workers, so skipReason knows the smaller sizes first.
func plainCells(workers []int, kinds []string, reps int, tls bool) []Cell {
	var out []Cell
	for _, n := range workers {
		for _, k := range kinds {
			for rep := 1; rep <= reps; rep++ {
				out = append(out, Cell{k, n, rep, tls})
			}
		}
	}
	return out
}

// estimate is the expected time of the cells: the window plus what starting and stopping took in the
// dry run [measured there, not exact]. A burst has no window.
func estimate(cells []Cell, window time.Duration) time.Duration {
	var d time.Duration
	for _, c := range cells {
		d += 14 * time.Second
		if c.Kind != "burst" {
			d += window
		}
		if c.TLS {
			d += time.Duration(c.Workers) * 20 * time.Millisecond
		}
	}
	return d
}

func parseWorkers(s string) ([]int, error) {
	var out []int
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || n < 1 || n > 1000 {
			return nil, fmt.Errorf("-load-workers: %q is not a number from 1 to 1000", f)
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func parseKinds(s string) ([]string, error) {
	kinds := strings.Split(s, ",")
	for _, k := range kinds {
		if !slices.Contains(loadKinds, k) {
			return nil, fmt.Errorf("-load-kinds: %q is not one of %s", k, strings.Join(loadKinds, ", "))
		}
	}
	return kinds, nil
}

// readCells reads a cells file. A torn last line (power cut) is dropped: that cell runs again.
func readCells(path string) ([]CellResult, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []CellResult
	for i, line := range bytes.Split(b, []byte("\n")) {
		var c CellResult
		if len(line) == 0 {
			continue
		}
		if err := json.Unmarshal(line, &c); err != nil {
			if !bytes.HasSuffix(b, []byte("\n")) && i == bytes.Count(b, []byte("\n")) {
				return out, os.Truncate(path, int64(len(b)-len(line)))
			}
			return nil, fmt.Errorf("%s line %d: %w", path, i+1, err)
		}
		out = append(out, c)
	}
	return out, nil
}

// appendCell writes one line and flushes it to the disk.
func appendCell(path string, c CellResult) error {
	js, err := json.Marshal(c)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(js, '\n'))
	return errors.Join(werr, f.Sync(), f.Close())
}

// waitQuiet waits until the machine is nearly idle. The load average cannot tell: it still carries the cell before.
func waitQuiet(ctx context.Context, limit time.Duration) error {
	for end := time.Now().Add(limit); ; {
		a := readCPU(0, "")
		if !sleepCtx(ctx, 2*time.Second) {
			return errInterrupted
		}
		b := readCPU(0, "")
		share := (b.busy - a.busy) / max(1, b.total-a.total)
		if share <= quietShare {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("the machine is not idle: %.0f%% of the processor is in use before a cell starts; stop the other work and run the same command again (finished cells are kept)", 100*share)
		}
	}
}

func isLoadScenario(args []string) bool {
	for i, a := range args {
		v, ok := strings.CutPrefix(strings.TrimLeft(a, "-"), "scenario")
		if !ok || !strings.HasPrefix(a, "-") {
			continue
		}
		if v == "=load" || (v == "" && i+1 < len(args) && args[i+1] == "load") {
			return true
		}
	}
	return false
}

func runLoad(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("mcbench -scenario load", flag.ContinueOnError)
	fs.String("scenario", "load", "load")
	dbURL := fs.String("db-url", os.Getenv("MINICLOUD_TEST_DATABASE_URL"), "own database URL (127.0.0.1:5433 only)")
	allowedDB := fs.String("allowed-db", "", "the only database name this run may use (required)")
	binDir := fs.String("bin-dir", "bin", "directory of the shipped coordinator (make build), used by -load-limits")
	workers := fs.String("load-workers", "2,10,25,50,100,200,500,1000", "numbers of workers (1000 only without void cells at 500)")
	kinds := fs.String("load-kinds", strings.Join(loadKinds, ","), "loads: idle, rate1, rate5 (jobs per second), burst")
	reps := fs.Int("load-reps", 3, "repetitions per cell")
	window := fs.Duration("load-window", time.Minute, "length of a cell (burst: until all jobs are done)")
	burst := fs.Int("load-burst", 500, "jobs waiting at once")
	withTLS := fs.Bool("load-tls", true, "afterwards idle and rate5 with mTLS at 50 and at the largest number that worked")
	limits := fs.Bool("load-limits", false, "only record what a user meets with the default limits, then exit")
	plan := fs.Bool("load-plan", false, "print the cells and the expected time, then exit")
	maxLoad := fs.Float64("max-load", DefaultMaxLoad, "refuse to start when the 1-minute load average exceeds this")
	out := fs.String("out", "", "output directory (default: a new temporary directory); an interrupted run continues there")
	dryRun := fs.Bool("dry-run", false, "mark the result a dry run (not a result); refused under docs/benchmarks/")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ns, err := parseWorkers(*workers)
	if err != nil {
		return err
	}
	ks, err := parseKinds(*kinds)
	if err != nil {
		return err
	}
	if *reps < 1 || *window < time.Second || *burst < 1 {
		return errors.New("-load-reps and -load-burst must be at least 1 and -load-window at least 1s")
	}
	cells := plainCells(ns, ks, *reps, false)
	tlsKinds := []string{"idle", "rate5"}
	est := estimate(cells, *window)
	if *withTLS {
		est += estimate(plainCells([]int{50, ns[len(ns)-1]}, tlsKinds, *reps, true), *window)
	}
	if !*limits {
		fmt.Fprintf(stdout, "%d cells without TLS%s: about %s\n", len(cells), map[bool]string{true: ", then the mTLS cells"}[*withTLS], est.Round(time.Minute))
	}
	if *plan {
		return nil
	}
	if err := CheckDatabaseURL(*dbURL, *allowedDB); err != nil {
		return err
	}
	source := resultSource(*dryRun)
	if *out == "" {
		if *out, err = os.MkdirTemp("", "mcbench-"); err != nil {
			return err
		}
	}
	if err := CheckOutDir(*out, source); err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	build, err := os.MkdirTemp("", "mcload-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(build)
	e := &loadEnv{dbURL: *dbURL, dbName: *allowedDB, shipped: filepath.Join(*binDir, "coordinator"), window: *window, burst: *burst}
	if *limits {
		return e.runLimits(ctx, stdout)
	}
	before, err := CheckIdle(readLoad, *maxLoad)
	if err != nil {
		return err
	}
	if onBattery("/sys/class/power_supply") {
		return errors.New("the laptop is on battery; plug it in")
	}
	env := collectEnv(*dbURL)
	env.Policy, env.PolicySource, env.Slots, env.Workers, env.N = "round_robin", "the default; not set by mcbench", 4, ns[len(ns)-1], *reps
	env.LoadBefore, env.MaxLoad, env.IdleCheck, env.StartedAt = before, *maxLoad, IdleCheckFor(*maxLoad), time.Now().UTC().Format(time.RFC3339)
	base := resultBase("load", time.Now().UTC().Format("20060102"), env.Commit, false)
	if err := checkResultFree(*out, base); err != nil {
		return err
	}
	// Other parameters or another commit get another file, so a resumed run never mixes them.
	path := filepath.Join(*out, fmt.Sprintf("load-cells-%.7s-%s-b%d.jsonl", env.Commit, *window, *burst))
	done, err := readCells(path)
	if err != nil {
		return err
	}
	if e.bin, err = buildMeasured(build); err != nil {
		return err
	}
	var skipped []string
	runAll := func(cells []Cell) error {
		for _, c := range cells {
			if slices.ContainsFunc(done, func(d CellResult) bool { return d.Cell == c }) {
				continue
			}
			if why := skipReason(done, c); why != "" {
				if c.Rep == 1 {
					skipped = append(skipped, fmt.Sprintf("%s, %d workers, mTLS %v: not run, %s", c.Kind, c.Workers, c.TLS, why))
				}
				continue
			}
			if err := waitQuiet(ctx, 3*time.Minute); err != nil {
				return err
			}
			t := time.Now()
			r, err := e.runCell(ctx, c)
			if ctx.Err() != nil {
				return fmt.Errorf("interrupted; %d finished cells are in %s, run the same command to go on", len(done), path)
			}
			if err != nil {
				return fmt.Errorf("cell %+v: %w (finished cells are in %s)", c, err, path)
			}
			if err := appendCell(path, r); err != nil {
				return err
			}
			done = append(done, r)
			fmt.Fprintf(stdout, "%s %-5s %4d workers rep %d tls=%-5v %3.0fs lock %5.1f%% (db %5.1f%%) wait %.1fms start p95 %.0fms report p95 %.0fms %.0f jobs/s pg %.2f sim %.0f%% void=%q broken=%q\n",
				time.Now().Format(time.TimeOnly), r.Kind, r.Workers, r.Rep, r.TLS, time.Since(t).Seconds(), 100*r.LockHeld, 100*r.LockDB, r.LockWaitMs,
				r.StartP95Ms, r.ReportP95Ms, r.JobsPerSecond, r.PGCores, 100*r.SimShare, r.Void, r.Broken)
		}
		return nil
	}
	if err := runAll(cells); err != nil {
		return err
	}
	if n := largestWorking(done); *withTLS && n > 0 {
		sizes := []int{min(50, n), n}
		if err := runAll(plainCells(slices.Compact(sizes), tlsKinds, *reps, true)); err != nil {
			return err
		}
	}
	if s, err := readLoad(); err == nil {
		env.LoadAfter, _ = ParseLoadAvg(s)
	}
	res := &Result{SchemaVersion: 1, Scenario: "load", Source: source, Command: "mcbench " + redact(strings.Join(args, " ")),
		Params: map[string]any{"workers": ns, "kinds": ks, "reps": *reps, "window": window.String(), "burst": *burst, "tls": *withTLS,
			"changed_settings": []string{}},
		Env: env, Raw: map[string]any{"cells": done}, Notes: skipped}
	res.Finish(time.Now())
	js, err := res.JSON()
	if err != nil {
		return err
	}
	md := res.Markdown() + "\n" + loadTable(rowsOf(done))
	if err := writeNew(filepath.Join(*out, base+".json"), js); err != nil {
		return err
	}
	if err := writeNew(filepath.Join(*out, base+".md"), []byte(md)); err != nil {
		return err
	}
	fmt.Fprintln(stdout, md)
	fmt.Fprintln(stdout, "written:", filepath.Join(*out, base+".json"))
	return nil
}

// loadTable renders the medians; a value without a limit for its load is shown without a verdict.
func loadTable(rows []Row) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Limits: M1 lock held at most %.0f%% (idle), M2 start p95 at most %d ms, M3 result p95 at most %d ms (5 jobs/s), M4 lost attempts 0, M5 PostgreSQL at most %.2f cores (idle). Medians of the valid repetitions.\n\n",
		100*limitLockShare, limitStartMs, limitReportMs, limitPGCores)
	b.WriteString("| load | workers | mTLS | valid/cells | M1 lock held | of it database | lock wait avg ms | polls/s | M2 start p95 ms | M3 result p95 ms | M4 lost | M5 PostgreSQL cores | coordinator cores | jobs/s | simulation | result |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, r := range rows {
		start, report, rate := "-", "-", "-"
		if r.Kind != "idle" {
			start, report = fmt.Sprintf("%.0f", r.StartP95), fmt.Sprintf("%.0f", r.ReportP95)
		}
		if r.Kind == "burst" {
			rate = fmt.Sprintf("%.0f", r.JobsPerSecond)
		}
		status := r.status()
		if status == loadStatusBroke {
			status += ": " + r.Reason
		}
		fmt.Fprintf(&b, "| %s | %d | %v | %d/%d | %.1f%% | %.1f%% | %.2f | %.0f | %s | %s | %d | %.2f | %.2f | %s | %.0f%% | %s |\n",
			r.Kind, r.Workers, r.TLS, r.Cells-r.Void, r.Cells, 100*r.Lock, 100*r.LockDB, r.WaitMs, r.Polls, start, report, r.Lost, r.PG, r.Coord, rate, 100*r.Sim, status)
	}
	return b.String()
}
