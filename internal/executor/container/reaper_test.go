package container

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func cid(n int) string { return fmt.Sprintf("%064x", n+1) }

const zeroTime = "0001-01-01T00:00:00Z"

func ago(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339Nano) }

// reapObj is the inspect object the reapers read: times and labels.
func reapObj(t *testing.T, created, started string, labels map[string]any) resp {
	return resp{Stdout: inspectJSON(t, map[string]any{
		"Created": created,
		"State":   map[string]any{"StartedAt": started},
		"Config":  map[string]any{"Labels": labels},
	})}
}

func managedWith(kv ...string) map[string]any {
	m := map[string]any{LabelManaged: "1"}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

// removedIDs is the container of every rm -f call, in order.
func removedIDs(f *fake) []string {
	var out []string
	for _, c := range f.calls() {
		if key(c.Args) == "rm" {
			out = append(out, c.Args[len(c.Args)-1])
		}
	}
	return out
}

// TestReapExpired_Deadlines: base + timeout_seconds + 2 x lease, base StartedAt or (zero) Created.
func TestReapExpired_Deadlines(t *testing.T) {
	const lease = 30 * time.Second // margin 2 x lease = 60 s
	type ctr struct {
		name    string
		obj     func(t *testing.T) resp
		removed bool
	}
	ctrs := []ctr{
		{"started 2h ago, timeout 60: past", func(t *testing.T) resp {
			return reapObj(t, ago(3*time.Hour), ago(2*time.Hour), managedWith(LabelTimeoutSeconds, "60"))
		}, true},
		{"started 45 s ago, timeout 0: inside 2 x lease, kept", func(t *testing.T) resp {
			return reapObj(t, ago(46*time.Second), ago(45*time.Second), managedWith(LabelTimeoutSeconds, "0"))
		}, false},
		{"not started, created 2h ago: Created used, past", func(t *testing.T) resp {
			return reapObj(t, ago(2*time.Hour), zeroTime, managedWith(LabelTimeoutSeconds, "60"))
		}, true},
		{"not started, created just now: kept (zero StartedAt is not a base)", func(t *testing.T) resp {
			return reapObj(t, ago(time.Second), zeroTime, managedWith(LabelTimeoutSeconds, "0"))
		}, false},
		{"created 2h ago, started 30 s ago: StartedAt used, kept", func(t *testing.T) resp {
			return reapObj(t, ago(2*time.Hour), ago(30*time.Second), managedWith(LabelTimeoutSeconds, "0"))
		}, false},
		{"timeout 3600, started 60 min ago: 1 min left, kept", func(t *testing.T) resp {
			return reapObj(t, ago(2*time.Hour), ago(60*time.Minute), managedWith(LabelTimeoutSeconds, "3600"))
		}, false},
		{"timeout label missing, started 61 s ago: 0, past", func(t *testing.T) resp {
			return reapObj(t, ago(2*time.Hour), ago(61*time.Second), managedWith())
		}, true},
		{"timeout label invalid, started 61 s ago: 0, past", func(t *testing.T) resp {
			return reapObj(t, ago(2*time.Hour), ago(61*time.Second), managedWith(LabelTimeoutSeconds, "1e9"))
		}, true},
		{"listed but no managed label on inspect: kept", func(t *testing.T) resp {
			return reapObj(t, ago(3*time.Hour), ago(2*time.Hour), map[string]any{})
		}, false},
		{"StartedAt unreadable: kept", func(t *testing.T) resp {
			return reapObj(t, ago(3*time.Hour), "yesterday", managedWith())
		}, false},
	}
	var ps []string
	var inspects []resp
	var want []string
	for i, c := range ctrs {
		ps = append(ps, cid(i))
		inspects = append(inspects, c.obj(t))
		if c.removed {
			want = append(want, cid(i))
		}
	}
	f := newFake(t, map[string][]resp{"ps": {{Stdout: strings.Join(ps, "\n") + "\n"}}, "inspect": inspects})
	n, err := (&Task{Config: f.cfg}).ReapExpired(context.Background(), lease)
	if got := removedIDs(f); !slices.Equal(got, want) {
		for i, c := range ctrs {
			t.Logf("%s = %s (removed %v)", cid(i)[60:], c.name, c.removed)
		}
		t.Fatalf("removed %v, want %v; calls %v err %v", got, want, f.keys(), err)
	}
	if n != len(want) {
		t.Fatalf("n = %d, want %d", n, len(want))
	}
	if err == nil || !strings.Contains(err.Error(), "labels do not match") || !strings.Contains(err.Error(), "StartedAt unreadable") {
		t.Fatalf("err %v, want the kept containers reported", err)
	}
	if a := f.calls()[0].Args; !slices.Equal(a, []string{"ps", "--all", "--no-trunc", "--quiet", "--filter", "label=io.minicloud.managed=1"}) {
		t.Fatalf("listing %q", a)
	}
}

// TestReapers_Filters: the listing always has the managed filter, the test run filter when
// Config.TestRun is set, and the startup reaper's worker filter; the labels are re-checked.
func TestReapers_Filters(t *testing.T) {
	withLabels := func(l map[string]any) resp {
		return reapObj(t, ago(3*time.Hour), ago(2*time.Hour), l)
	}
	cases := []struct {
		name     string
		testRun  string
		startup  bool
		labels   map[string]any
		wantArgs []string
		removed  bool
	}{
		{"deadline, test run", "v3-1c", false, managedWith(LabelTestRun, "v3-1c"),
			[]string{"ps", "--all", "--no-trunc", "--quiet", "--filter", "label=io.minicloud.managed=1", "--filter", "label=io.minicloud.test_run=v3-1c"}, true},
		{"deadline, test run, inspect lacks it", "v3-1c", false, managedWith(),
			[]string{"ps", "--all", "--no-trunc", "--quiet", "--filter", "label=io.minicloud.managed=1", "--filter", "label=io.minicloud.test_run=v3-1c"}, false},
		{"startup", "", true, managedWith(LabelWorkerID, "w_test"),
			[]string{"ps", "--all", "--no-trunc", "--quiet", "--filter", "label=io.minicloud.managed=1", "--filter", "label=io.minicloud.worker_id=w_test"}, true},
		{"startup, other worker on inspect", "", true, managedWith(LabelWorkerID, "w_other"),
			[]string{"ps", "--all", "--no-trunc", "--quiet", "--filter", "label=io.minicloud.managed=1", "--filter", "label=io.minicloud.worker_id=w_test"}, false},
		{"startup, unmanaged on inspect", "", true, map[string]any{LabelWorkerID: "w_test"},
			[]string{"ps", "--all", "--no-trunc", "--quiet", "--filter", "label=io.minicloud.managed=1", "--filter", "label=io.minicloud.worker_id=w_test"}, false},
		{"startup, test run", "v3-1c", true, managedWith(LabelWorkerID, "w_test", LabelTestRun, "v3-1c"),
			[]string{"ps", "--all", "--no-trunc", "--quiet", "--filter", "label=io.minicloud.managed=1", "--filter", "label=io.minicloud.test_run=v3-1c", "--filter", "label=io.minicloud.worker_id=w_test"}, true},
		{"startup, test run, inspect lacks it", "v3-1c", true, managedWith(LabelWorkerID, "w_test"),
			[]string{"ps", "--all", "--no-trunc", "--quiet", "--filter", "label=io.minicloud.managed=1", "--filter", "label=io.minicloud.test_run=v3-1c", "--filter", "label=io.minicloud.worker_id=w_test"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, map[string][]resp{"ps": {{Stdout: cid(0) + "\n"}}, "inspect": {withLabels(c.labels)}})
			cfg := f.cfg
			cfg.TestRun = c.testRun
			task := &Task{Config: cfg}
			var n int
			var err error
			if c.startup {
				n, err = task.ReapStartup(context.Background())
			} else {
				n, err = task.ReapExpired(context.Background(), time.Second)
			}
			if a := f.calls()[0].Args; !slices.Equal(a, c.wantArgs) {
				t.Fatalf("listing %q\nwant %q", a, c.wantArgs)
			}
			removed := len(removedIDs(f)) == 1
			if removed != c.removed || (n == 1) != c.removed || (err == nil) != c.removed {
				t.Fatalf("removed %v n %d err %v, want removed %v", removed, n, err, c.removed)
			}
		})
	}
}

// TestReapers_ListingAndInputs: a listing line that is not a full ID is never passed to the CLI; a
// failed listing, a bad lease or a bad configuration removes nothing.
func TestReapers_ListingAndInputs(t *testing.T) {
	for _, line := range []string{"--privileged", cid(0)[:12], "mc-att_1", cid(0) + " x"} {
		f := newFake(t, map[string][]resp{"ps": {{Stdout: cid(1) + "\n" + line + "\n"}}})
		if n, err := (&Task{Config: f.cfg}).ReapExpired(context.Background(), time.Second); err == nil || n != 0 || !slices.Equal(f.keys(), []string{"ps"}) {
			t.Fatalf("line %q: n %d err %v calls %v, want refusal after ps only", line, n, err, f.keys())
		}
	}
	f := newFake(t, map[string][]resp{"ps": {{Exit: 1}}})
	if _, err := (&Task{Config: f.cfg}).ReapStartup(context.Background()); err == nil || !slices.Equal(f.keys(), []string{"ps"}) {
		t.Fatalf("failed listing: err %v calls %v", err, f.keys())
	}
	f = newFake(t, map[string][]resp{})
	for _, lease := range []time.Duration{0, -time.Second} {
		if _, err := (&Task{Config: f.cfg}).ReapExpired(context.Background(), lease); err == nil {
			t.Fatalf("lease %v accepted", lease)
		}
	}
	cfg := f.cfg
	cfg.WorkerID = ""
	if _, err := (&Task{Config: cfg}).ReapStartup(context.Background()); err == nil {
		t.Fatal("startup reaper ran without a worker ID")
	}
	if len(f.calls()) != 0 {
		t.Fatalf("calls %v, want none", f.keys())
	}
	// Empty listing: nothing to do, no error.
	f = newFake(t, map[string][]resp{"ps": {{Stdout: ""}}})
	if n, err := (&Task{Config: f.cfg}).ReapStartup(context.Background()); n != 0 || err != nil {
		t.Fatalf("empty listing: n %d err %v", n, err)
	}
}
