package main

import (
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func at(ms int) *time.Time { x := t0.Add(time.Duration(ms) * time.Millisecond); return &x }

func TestNodeTrack_GapsDuplicatesAndWarmup(t *testing.T) {
	var n NodeTrack
	n.Observe(nil, nil) // no telemetry yet
	n.Observe(at(1000), at(900))
	n.Observe(at(1000), at(900)) // duplicate read: not a new report
	n.Observe(at(3000), at(2950))
	n.Observe(at(3000), at(2950)) // duplicate
	n.Observe(at(5100), at(5000))
	n.Observe(at(5100), at(5000))
	n.Observe(at(4000), at(3900)) // older than seen: not a report
	if n.NoTelemetry != 1 || n.Backwards != 1 || len(n.Reports) != 3 {
		t.Fatalf("no=%d back=%d reports=%d", n.NoTelemetry, n.Backwards, len(n.Reports))
	}
	if len(n.WarmGaps) != 1 || n.WarmGaps[0] != 2000 {
		t.Errorf("warm gaps %v", n.WarmGaps)
	}
	if len(n.Gaps) != 1 || n.Gaps[0] != 2100 {
		t.Errorf("gaps %v", n.Gaps)
	}
	warm, kept := n.ages()
	if len(warm) != 1 || warm[0] != 100 || len(kept) != 2 || kept[0] != 50 || kept[1] != 100 {
		t.Errorf("ages warm=%v kept=%v", warm, kept)
	}
}

func TestS5Series_PooledAndPerNode(t *testing.T) {
	a, b := &NodeTrack{}, &NodeTrack{}
	for _, ms := range []int{0, 2000, 4000, 6000} {
		a.Observe(at(ms), at(ms-10))
	}
	for _, ms := range []int{500, 2600, 4600} {
		b.Observe(at(ms), at(ms-20))
	}
	s := S5Series([]string{"a", "b"}, map[string]*NodeTrack{"a": a, "b": b})
	if s[0].Name != "s5_gap_pooled" || s[0].Stats.N != 3 || len(s[0].Warmup) != 2 {
		t.Errorf("pooled gap %+v", s[0])
	}
	if s[1].Stats.N != 5 {
		t.Errorf("pooled age N = %d, want 5", s[1].Stats.N)
	}
}

func TestCheckS5Flags(t *testing.T) {
	cases := []struct {
		name      string
		iv, poll  time.Duration
		dur       time.Duration
		load      string
		rate      float64
		wantError bool
	}{
		{"ok at limit", 10 * time.Second, time.Second, time.Minute, "none", 0, false},
		{"poll above interval/10", 10 * time.Second, 1100 * time.Millisecond, time.Minute, "none", 0, true},
		{"no interval", 0, time.Second, time.Minute, "none", 0, true},
		{"zero poll", time.Second, 0, time.Minute, "none", 0, true},
		{"short duration", 10 * time.Second, time.Second, 20 * time.Second, "none", 0, true},
		{"jobs without rate", 2 * time.Second, 200 * time.Millisecond, time.Minute, "jobs", 0, true},
		{"jobs with rate", 2 * time.Second, 200 * time.Millisecond, time.Minute, "jobs", 4, false},
		{"bad load", 2 * time.Second, 200 * time.Millisecond, time.Minute, "cpu", 0, true},
	}
	for _, c := range cases {
		err := CheckS5Flags(c.iv, c.poll, c.dur, c.load, c.rate)
		if (err != nil) != c.wantError {
			t.Errorf("%s: err=%v", c.name, err)
		}
	}
}

func TestMarkdown_TiedLargeSampleIsNotLabelledSmallN(t *testing.T) {
	r := &Result{Scenario: "s5", Series: []Series{NewSeries("s5_sample_age_pooled", "ms", "", nil, make([]float64, 50))}}
	if md := r.Markdown(); strings.Contains(md, "N<20") {
		t.Errorf("N=50 labelled N<20:\n%s", md)
	}
}
