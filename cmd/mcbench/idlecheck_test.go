package main

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

func TestIdleCheckFor(t *testing.T) {
	cases := []struct {
		maxLoad float64
		want    string
	}{
		{DefaultMaxLoad, "passed"}, // the default, and the boundary: 1.0 is not raised
		{1.0, "passed"},
		{1.01, "overridden"},
		{2.5, "overridden"},
		{0.5, "passed"}, // lowered is stricter, not an override
		{0, "passed"},
	}
	for _, c := range cases {
		if got := IdleCheckFor(c.maxLoad); got != c.want {
			t.Errorf("IdleCheckFor(%v) = %q, want %q", c.maxLoad, got, c.want)
		}
	}
	if DefaultMaxLoad != 1.0 {
		t.Fatalf("DefaultMaxLoad = %v, ADR-0021 Section 3 rule 4 says 1.0", DefaultMaxLoad)
	}
}

// The -max-load flag default must be the constant IdleCheckFor compares against.
func TestMaxLoadFlagDefaultIsTheConstant(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`fs\.Float64\("max-load", DefaultMaxLoad,`).Match(src) {
		t.Fatal(`main.go: the -max-load flag default is not DefaultMaxLoad`)
	}
	if !regexp.MustCompile(`env\.IdleCheck = [^\n]*IdleCheckFor\(\*maxLoad\)`).Match(src) {
		t.Fatal(`main.go: env.IdleCheck is not set from IdleCheckFor(*maxLoad)`)
	}
}

// With the default -max-load the s1 environment record is byte-identical to the kept s1
// result made before this change.
func TestS1EnvironmentUnchangedAtDefaultMaxLoad(t *testing.T) {
	raw, err := os.ReadFile("../../docs/benchmarks/s1-20261119-deaa293.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Environment json.RawMessage `json:"environment"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	var env Environment
	if err := json.Unmarshal(file.Environment, &env); err != nil {
		t.Fatal(err)
	}
	if env.MaxLoad != DefaultMaxLoad {
		t.Fatalf("kept s1 max_load = %v, want the default", env.MaxLoad)
	}
	env.IdleCheck = IdleCheckFor(DefaultMaxLoad)
	got, err := json.MarshalIndent(env, "  ", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, file.Environment) {
		t.Fatalf("environment record changed:\n got %s\nwant %s", got, file.Environment)
	}
}
