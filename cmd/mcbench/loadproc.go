package main

// Scenario load: what is read from outside the coordinator (processor time, /metrics, the lock
// counters) and the build of the coordinator with those counters.

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

//go:embed lockstat_overlay.txt
var lockstatSource []byte

var serviceMu = regexp.MustCompile(`(?m)^(\tmu\s+)sync\.Mutex$`)

// overlayService gives Service.mu the counting mutex type. It refuses a source it does not recognise.
func overlayService(src []byte) ([]byte, error) {
	if n := len(serviceMu.FindAll(src, -1)); n != 1 {
		return nil, fmt.Errorf("internal/coordinator/service.go has %d fields \"mu sync.Mutex\", want 1: adapt the overlay", n)
	}
	return serviceMu.ReplaceAll(src, []byte("${1}lockstatMutex")), nil
}

// buildMeasured builds the coordinator of the working directory with the lock counters into dir. The
// repository is not changed: the two files exist only in the build overlay.
func buildMeasured(dir string) (string, error) {
	pkg, err := filepath.Abs("internal/coordinator")
	if err != nil {
		return "", err
	}
	src, err := os.ReadFile(filepath.Join(pkg, "service.go"))
	if err != nil {
		return "", fmt.Errorf("scenario load runs from the repository root: %w", err)
	}
	if src, err = overlayService(src); err != nil {
		return "", err
	}
	service, stat, overlay := filepath.Join(dir, "service.go"), filepath.Join(dir, "lockstat.go"), filepath.Join(dir, "overlay.json")
	js, _ := json.Marshal(map[string]any{"Replace": map[string]string{
		filepath.Join(pkg, "service.go"): service, filepath.Join(pkg, "lockstat.go"): stat}})
	for path, data := range map[string][]byte{service: src, stat: lockstatSource, overlay: js} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return "", err
		}
	}
	bin := filepath.Join(dir, "coordinator")
	if out, err := exec.Command("go", "build", "-trimpath", "-overlay", overlay, "-o", bin, "./cmd/coordinator").CombinedOutput(); err != nil {
		return "", fmt.Errorf("build of the measured coordinator: %w\n%s", err, out)
	}
	return bin, nil
}

type lockCounters struct{ held, waited, count float64 } // seconds, seconds, locks

func readLock(socket string) (lockCounters, error) {
	c, err := net.Dial("unix", socket)
	if err != nil {
		return lockCounters{}, err
	}
	defer c.Close()
	b, err := io.ReadAll(c)
	if err != nil {
		return lockCounters{}, err
	}
	var held, waited, n int64
	if _, err := fmt.Sscan(string(b), &held, &waited, &n); err != nil {
		return lockCounters{}, fmt.Errorf("lock counters: %w", err)
	}
	return lockCounters{float64(held) / 1e9, float64(waited) / 1e9, float64(n)}, nil
}

// parseMetrics reads the Prometheus text format into series -> value.
func parseMetrics(text string) map[string]float64 {
	m := map[string]float64{}
	for _, l := range strings.Split(text, "\n") {
		i := strings.LastIndexByte(l, ' ')
		if i < 0 || l[0] == '#' {
			continue
		}
		if v, err := strconv.ParseFloat(l[i+1:], 64); err == nil {
			m[l[:i]] = v
		}
	}
	return m
}

// metricDelta is after minus before, for the series that changed.
func metricDelta(before, after map[string]float64) map[string]float64 {
	d := map[string]float64{}
	for k, v := range after {
		if v != before[k] {
			d[k] = v - before[k]
		}
	}
	return d
}

// opSeconds is the time spent in a repository method, and httpAvgMs the mean time of a route.
func opSeconds(d map[string]float64, op string) float64 {
	return d[`minicloud_db_query_duration_seconds_sum{op="`+op+`"}`]
}

func httpAvgMs(d map[string]float64, route string) float64 {
	n := d[`minicloud_http_request_duration_seconds_count{route="`+route+`"}`]
	if n == 0 {
		return 0
	}
	return 1000 * d[`minicloud_http_request_duration_seconds_sum{route="`+route+`"}`] / n
}

// Processor groups. pg_other_db is the work of other databases on the same server (the owner's);
// pg_shared (checkpointer, WAL writer, ...) serves all of them and is counted as ours.
const (
	cpuSim      = "simulation"
	cpuCoord    = "coordinator"
	cpuPG       = "pg_own"
	cpuPGShared = "pg_shared"
	cpuPGOther  = "pg_other_db"
	cpuOwner    = "owner_minicloud"
	cpuProxy    = "docker_proxy"
)

const ticksPerSecond = 100 // USER_HZ, fixed at 100 on linux/amd64

// cpuGroup names the group of a process, or "" when it belongs to none.
func cpuGroup(pid, self, coord int, comm, cmdline, db string) string {
	switch {
	case pid == self:
		return cpuSim
	case pid == coord:
		return cpuCoord
	case comm == "docker-proxy":
		return cpuProxy
	case comm == "coordinator" || comm == "worker":
		return cpuOwner
	case comm != "postgres":
		return ""
	case strings.Contains(cmdline+" ", " "+db+" "):
		return cpuPG
	case strings.Contains(cmdline, "(") || strings.Contains(cmdline, "[local]"):
		return cpuPGOther
	}
	return cpuPGShared
}

// procTicks is comm and utime+stime from the content of /proc/<pid>/stat.
func procTicks(stat string) (string, float64, bool) {
	open, end := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
	if open < 0 || end < open {
		return "", 0, false
	}
	f := strings.Fields(stat[end+1:]) // f[0] is field 3 (state); utime and stime are fields 14 and 15
	if len(f) < 13 {
		return "", 0, false
	}
	u, err1 := strconv.ParseFloat(f[11], 64)
	s, err2 := strconv.ParseFloat(f[12], 64)
	return stat[open+1 : end], u + s, err1 == nil && err2 == nil
}

type procUse struct {
	group string
	ticks float64
}

type cpuSnap struct {
	busy, total float64 // ticks of the whole machine
	procs       map[int]procUse
}

// machineTicks reads the first line of /proc/stat; idle and iowait are not busy.
func machineTicks(stat string) (busy, total float64) {
	line, _, _ := strings.Cut(stat, "\n")
	for i, s := range strings.Fields(line) {
		if i == 0 || i > 8 { // guest time is already in user time
			continue
		}
		v, _ := strconv.ParseFloat(s, 64)
		total += v
		if i != 4 && i != 5 {
			busy += v
		}
	}
	return busy, total
}

func readCPU(coord int, db string) cpuSnap {
	b, _ := os.ReadFile("/proc/stat")
	s := cpuSnap{procs: map[int]procUse{}}
	s.busy, s.total = machineTicks(string(b))
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	for _, d := range dirs {
		pid, _ := strconv.Atoi(filepath.Base(d))
		st, err := os.ReadFile(d + "/stat")
		if err != nil {
			continue // ended meanwhile
		}
		comm, ticks, ok := procTicks(string(st))
		if !ok {
			continue
		}
		cl, _ := os.ReadFile(d + "/cmdline")
		if g := cpuGroup(pid, os.Getpid(), coord, comm, strings.TrimSpace(strings.ReplaceAll(string(cl), "\x00", " ")), db); g != "" {
			s.procs[pid] = procUse{g, ticks}
		}
	}
	return s
}

// cpuShares returns processor use in cores per group over the interval, plus "other" (busy and in no
// group) and "machine" (all cores).
func cpuShares(a, b cpuSnap, seconds float64) map[string]float64 {
	out := map[string]float64{}
	sum := 0.0
	for pid, p := range b.procs {
		c := (p.ticks - a.procs[pid].ticks) / ticksPerSecond / seconds
		out[p.group] += c
		sum += c
	}
	out["other"] = max(0, (b.busy-a.busy)/ticksPerSecond/seconds-sum)
	out["machine"] = (b.total - a.total) / ticksPerSecond / seconds
	return out
}

// onBattery reports whether a mains supply exists and none is connected.
func onBattery(root string) bool {
	mains := false
	types, _ := filepath.Glob(filepath.Join(root, "*", "type"))
	for _, t := range types {
		if b, _ := os.ReadFile(t); strings.TrimSpace(string(b)) != "Mains" {
			continue
		}
		mains = true
		if b, _ := os.ReadFile(filepath.Join(filepath.Dir(t), "online")); strings.TrimSpace(string(b)) == "1" {
			return false
		}
	}
	return mains
}
