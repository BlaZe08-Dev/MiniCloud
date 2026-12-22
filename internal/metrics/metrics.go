// Package metrics is the coordinator's metric registry and its Prometheus text exposition (format
// 0.0.4), written with the standard library only (ADR-0028 Section 5.1, slice V3-5c).
//
// Every label has a closed value set (Section 5.2): a Label with Values maps any other value to
// "other", so request data can never add a series. A Label without Values is for sets the caller
// already bounds in code (registered route patterns, HTTP status codes, repository method names).
// internal/domain and internal/storage never import this package (tests/architecture, AM-5); they
// report through interfaces or callbacks that the caller wires.
package metrics

import (
	"bytes"
	"io"
	"math"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/version"
)

// ContentType is the Content-Type of the text exposition format 0.0.4.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// Other is the value a closed label takes for anything outside its set.
const Other = "other"

// DefaultBuckets are the histogram upper bounds in seconds, 1 ms to 10 s [Proposed; placeholder].
var DefaultBuckets = []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// processStart is the process start time (process_start_time_seconds), read when the package loads.
var processStart = time.Now()

// Label is one label of a series. Values, when set, is its closed value set.
type Label struct {
	Name   string
	Values []string
}

type family interface {
	write(b *bytes.Buffer)
}

// Registry holds the metric families in registration order and the hooks run before each scrape.
type Registry struct {
	mu    sync.Mutex
	fams  []family
	names map[string]bool
	hooks []func()
}

// NewRegistry returns a registry with the process series of Section 5.2: minicloud_build_info,
// go_goroutines, go_memstats_heap_alloc_bytes and process_start_time_seconds.
func NewRegistry() *Registry {
	r := &Registry{names: map[string]bool{}}
	r.NewGauge("minicloud_build_info", "Build of this coordinator; always 1.",
		Label{Name: "version"}, Label{Name: "go_version"}).Set(1, version.Version, runtime.Version())
	goroutines := r.NewGauge("go_goroutines", "Number of goroutines that currently exist.")
	heap := r.NewGauge("go_memstats_heap_alloc_bytes", "Number of heap bytes allocated and still in use.")
	r.NewGauge("process_start_time_seconds", "Start time of the process since the Unix epoch in seconds.").
		Set(float64(processStart.UnixNano()) / 1e9)
	r.OnScrape(func() {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		goroutines.Set(float64(runtime.NumGoroutine()))
		heap.Set(float64(ms.HeapAlloc))
	})
	return r
}

func (r *Registry) add(name string, f family) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.names[name] {
		panic("metrics: duplicate series " + name)
	}
	r.names[name] = true
	r.fams = append(r.fams, f)
}

// OnScrape registers f to run before every scrape writes, for values read on demand (pool
// statistics, runtime figures, cached counts). Scrapes may run at once, so f must be safe for
// concurrent use, and it must return quickly: a hook that reads the database serves a cache.
func (r *Registry) OnScrape(f func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hooks = append(r.hooks, f)
}

// WriteTo runs the scrape hooks and writes every family in text format 0.0.4.
func (r *Registry) WriteTo(w io.Writer) (int64, error) {
	r.mu.Lock()
	hooks, fams := slices.Clone(r.hooks), slices.Clone(r.fams)
	r.mu.Unlock()
	for _, h := range hooks {
		h()
	}
	var b bytes.Buffer
	for _, f := range fams {
		f.write(&b)
	}
	n, err := w.Write(b.Bytes())
	return int64(n), err
}

// labelSet is the shared label handling of Vec and Histogram.
type labelSet struct {
	names   []string
	allowed []map[string]bool // nil entry: caller-bounded
}

func newLabelSet(labels []Label) labelSet {
	ls := labelSet{names: make([]string, len(labels)), allowed: make([]map[string]bool, len(labels))}
	for i, l := range labels {
		ls.names[i] = l.Name
		if l.Values != nil {
			ls.allowed[i] = map[string]bool{}
			for _, v := range l.Values {
				ls.allowed[i][v] = true
			}
		}
	}
	return ls
}

// key returns the series key of values, mapping a value outside a closed set to Other. It panics on
// a wrong number of values (a programming error, caught by any test that reaches the call).
func (ls labelSet) key(values []string) string {
	if len(values) != len(ls.names) {
		panic("metrics: wrong number of label values")
	}
	out := make([]string, len(values))
	for i, v := range values {
		if a := ls.allowed[i]; a != nil && !a[v] {
			v = Other
		}
		out[i] = v
	}
	return strings.Join(out, "\xff")
}

// zeroKeys returns the series a family shows from the start: the one series of a family without
// labels, every value of a family with one closed label, none otherwise (a cross product of several
// labels would be mostly combinations that never occur).
func zeroKeys(labels []Label) []string {
	switch {
	case len(labels) == 0:
		return []string{""}
	case len(labels) == 1:
		return slices.Clone(labels[0].Values)
	}
	return nil
}

// render writes {a="x",b="y"} for key, with extra appended (the histogram's le), or nothing.
func (ls labelSet) render(b *bytes.Buffer, key string, extra ...string) {
	var vals []string
	if len(ls.names) > 0 {
		vals = strings.Split(key, "\xff")
	}
	if len(vals)+len(extra) == 0 {
		return
	}
	b.WriteByte('{')
	for i, n := range ls.names {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(n + `="` + escapeLabel(vals[i]) + `"`)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		if len(ls.names) > 0 || i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(extra[i] + `="` + escapeLabel(extra[i+1]) + `"`)
	}
	b.WriteByte('}')
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)
var helpEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`)

func escapeLabel(s string) string { return labelEscaper.Replace(s) }

func formatFloat(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func header(b *bytes.Buffer, name, help, typ string) {
	b.WriteString("# HELP " + name + " " + helpEscaper.Replace(help) + "\n# TYPE " + name + " " + typ + "\n")
}

// Vec is a counter or gauge family. Its methods are safe for concurrent use and do nothing on a
// nil *Vec, so code can report without checking whether metrics are wired.
type Vec struct {
	name, help, typ string
	ls              labelSet
	mu              sync.Mutex
	vals            map[string]float64
}

func (r *Registry) newVec(name, help, typ string, labels []Label) *Vec {
	v := &Vec{name: name, help: help, typ: typ, ls: newLabelSet(labels), vals: map[string]float64{}}
	for _, k := range zeroKeys(labels) {
		v.vals[k] = 0 // a closed family shows every series from the start
	}
	r.add(name, v)
	return v
}

// NewCounter registers a counter family.
func (r *Registry) NewCounter(name, help string, labels ...Label) *Vec {
	return r.newVec(name, help, "counter", labels)
}

// NewGauge registers a gauge family.
func (r *Registry) NewGauge(name, help string, labels ...Label) *Vec {
	return r.newVec(name, help, "gauge", labels)
}

// Add adds d to the series of values.
func (v *Vec) Add(d float64, values ...string) {
	if v == nil {
		return
	}
	k := v.ls.key(values)
	v.mu.Lock()
	v.vals[k] += d
	v.mu.Unlock()
}

// Inc adds 1 to the series of values.
func (v *Vec) Inc(values ...string) { v.Add(1, values...) }

// Set sets the series of values. On a counter it is only for mirroring a cumulative count kept
// elsewhere (pgxpool.Stat).
func (v *Vec) Set(x float64, values ...string) {
	if v == nil {
		return
	}
	k := v.ls.key(values)
	v.mu.Lock()
	v.vals[k] = x
	v.mu.Unlock()
}

// Value returns the current value of the series of values (for tests and callers that read back).
func (v *Vec) Value(values ...string) float64 {
	if v == nil {
		return 0
	}
	k := v.ls.key(values)
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.vals[k]
}

func (v *Vec) write(b *bytes.Buffer) {
	v.mu.Lock()
	keys := make([]string, 0, len(v.vals))
	vals := make(map[string]float64, len(v.vals))
	for k, x := range v.vals {
		keys = append(keys, k)
		vals[k] = x
	}
	v.mu.Unlock()
	sort.Strings(keys)
	header(b, v.name, v.help, v.typ)
	for _, k := range keys {
		b.WriteString(v.name)
		v.ls.render(b, k)
		b.WriteString(" " + formatFloat(vals[k]) + "\n")
	}
}

// Histogram is a fixed-bucket histogram family; nil-safe like Vec.
type Histogram struct {
	name, help string
	bounds     []float64
	ls         labelSet
	mu         sync.Mutex
	series     map[string]*histSeries
}

type histSeries struct {
	counts []uint64 // per bucket, not cumulative; the last is +Inf
	sum    float64
	n      uint64
}

// NewHistogram registers a histogram family with the given ascending upper bounds.
func (r *Registry) NewHistogram(name, help string, bounds []float64, labels ...Label) *Histogram {
	h := &Histogram{name: name, help: help, bounds: slices.Clone(bounds), ls: newLabelSet(labels), series: map[string]*histSeries{}}
	for _, k := range zeroKeys(labels) {
		h.series[k] = &histSeries{counts: make([]uint64, len(h.bounds)+1)}
	}
	r.add(name, h)
	return h
}

// Observe records x in the series of values.
func (h *Histogram) Observe(x float64, values ...string) {
	if h == nil {
		return
	}
	k := h.ls.key(values)
	i := sort.SearchFloat64s(h.bounds, x) // first bound >= x: le is inclusive
	h.mu.Lock()
	s := h.series[k]
	if s == nil {
		s = &histSeries{counts: make([]uint64, len(h.bounds)+1)}
		h.series[k] = s
	}
	s.counts[i]++
	s.sum += x
	s.n++
	h.mu.Unlock()
}

// ObserveSince records the seconds since start.
func (h *Histogram) ObserveSince(start time.Time, values ...string) {
	h.Observe(time.Since(start).Seconds(), values...)
}

func (h *Histogram) write(b *bytes.Buffer) {
	h.mu.Lock()
	keys := make([]string, 0, len(h.series))
	snap := make(map[string]histSeries, len(h.series))
	for k, s := range h.series {
		keys = append(keys, k)
		snap[k] = histSeries{counts: slices.Clone(s.counts), sum: s.sum, n: s.n}
	}
	h.mu.Unlock()
	sort.Strings(keys)
	header(b, h.name, h.help, "histogram")
	for _, k := range keys {
		s := snap[k]
		var cum uint64
		for i, c := range s.counts {
			cum += c
			le := math.Inf(1)
			if i < len(h.bounds) {
				le = h.bounds[i]
			}
			b.WriteString(h.name + "_bucket")
			h.ls.render(b, k, "le", formatFloat(le))
			b.WriteString(" " + strconv.FormatUint(cum, 10) + "\n")
		}
		b.WriteString(h.name + "_sum")
		h.ls.render(b, k)
		b.WriteString(" " + formatFloat(s.sum) + "\n" + h.name + "_count")
		h.ls.render(b, k)
		b.WriteString(" " + strconv.FormatUint(s.n, 10) + "\n")
	}
}
