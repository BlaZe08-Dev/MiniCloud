package metrics

import (
	"bytes"
	"strings"
	"testing"
)

func scrape(t *testing.T, r *Registry) string {
	t.Helper()
	var b bytes.Buffer
	if _, err := r.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestRegistry_TextFormat pins the exposition format 0.0.4 of each family type: HELP and TYPE
// lines, sorted series, escaped label values, cumulative buckets with an inclusive le and +Inf.
func TestRegistry_TextFormat(t *testing.T) {
	r := &Registry{names: map[string]bool{}}
	c := r.NewCounter("t_total", "A counter.\nSecond line.", Label{Name: "k"}, Label{Name: "v"})
	c.Inc("b", `q"\`+"\n")
	c.Add(2, "a", "x")
	r.NewGauge("t_gauge", "A gauge.").Set(1.5)
	h := r.NewHistogram("t_seconds", "A histogram.", []float64{0.1, 1})
	h.Observe(0.1) // le is inclusive: counts in the 0.1 bucket
	h.Observe(0.5)
	h.Observe(7)
	want := `# HELP t_total A counter.\nSecond line.
# TYPE t_total counter
t_total{k="a",v="x"} 2
t_total{k="b",v="q\"\\\n"} 1
# HELP t_gauge A gauge.
# TYPE t_gauge gauge
t_gauge 1.5
# HELP t_seconds A histogram.
# TYPE t_seconds histogram
t_seconds_bucket{le="0.1"} 1
t_seconds_bucket{le="1"} 2
t_seconds_bucket{le="+Inf"} 3
t_seconds_sum 7.6
t_seconds_count 3
`
	if got := scrape(t, r); got != want {
		t.Errorf("exposition:\n%s\nwant:\n%s", got, want)
	}
}

// TestVec_ClosedLabelMapsToOther: a value outside a closed set is counted as "other", so no input can
// add a series; one closed label shows every value at 0 from the start.
func TestVec_ClosedLabelMapsToOther(t *testing.T) {
	r := &Registry{names: map[string]bool{}}
	c := r.NewCounter("c_total", "c", Label{Name: "state", Values: []string{"A", "B"}})
	for i := 0; i < 1000; i++ {
		c.Inc("job_" + strings.Repeat("x", i%7) + string(rune('a'+i%26)))
	}
	c.Inc("A")
	got := scrape(t, r)
	for _, line := range []string{`c_total{state="A"} 1`, `c_total{state="B"} 0`, `c_total{state="other"} 1000`} {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
	if n := strings.Count(got, "c_total{"); n != 3 {
		t.Errorf("%d series, want 3:\n%s", n, got)
	}
}

// TestNilFamiliesAreNoOps: unwired metrics (nil families) never panic.
func TestNilFamiliesAreNoOps(t *testing.T) {
	var v *Vec
	var h *Histogram
	v.Inc("x")
	v.Set(1)
	h.Observe(1)
	if v.Value() != 0 {
		t.Fatal("nil Vec has a value")
	}
}

// TestNewRegistry_ProcessSeries: the process series of Section 5.2 are present.
func TestNewRegistry_ProcessSeries(t *testing.T) {
	got := scrape(t, NewRegistry())
	for _, name := range []string{"minicloud_build_info{version=", "go_goroutines ", "go_memstats_heap_alloc_bytes ", "process_start_time_seconds "} {
		if !strings.Contains(got, "\n"+name) {
			t.Errorf("missing %q in:\n%s", name, got)
		}
	}
}

func TestRegistry_DuplicateNamePanics(t *testing.T) {
	r := NewRegistry()
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()
	r.NewGauge("go_goroutines", "again")
}
