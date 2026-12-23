package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/runview"
	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// Spec criterion 6: on the fixture runs, the run view gives the figures ygg view status and ygg view metrics give. Each fixture
// is built once, here.
func TestTheRunViewGivesWhatStatusAndMetricsGive(t *testing.T) {
	t.Parallel()
	fixtures := map[string]runviewtest.Fixture{}
	for _, c := range []struct {
		name string
		make func(testing.TB) runviewtest.Fixture
	}{
		{"Gate", runviewtest.Gate}, {"Done", runviewtest.Done}, {"Loop", runviewtest.Loop}, {"Tasks", runviewtest.Tasks},
		{"Fanout", runviewtest.Fanout}, {"Resumed", runviewtest.Resumed},
	} {
		f := c.make(t)
		fixtures[c.name] = f
		t.Run(c.name, func(t *testing.T) {
			v := viewOf(t, f.Dir)
			loops := sameAsStatus(t, f, v)
			rejections := sameAsMetrics(t, f, v)
			// The fixtures that have a figure compare it, not two empty lists.
			if c.name == "Loop" && loops == 0 || c.name == "Tasks" && (loops == 0 || v.TaskCounts.Total == 0) ||
				c.name == "Done" && rejections == 0 || c.name == "Resumed" && v.Run.StoppedTime.MS == 0 {
				t.Errorf("%s compared no figure of its own: %d loops, %d rejections, %+v", c.name, loops, rejections, v.Run)
			}
		})
	}

	t.Run("Cut, with the lock held", func(t *testing.T) {
		done := fixtures["Done"]
		var n int
		for i, e := range ledgerLines(t, done.Dir) {
			if e.Name == gungnir.EventNodeStarted && e.Node == "build" {
				n = i + 1
				break
			}
		}
		cut := runviewtest.Cut(t, done, n)
		release, err := lock.Take(filepath.Join(cut.Dir, "lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		v := viewOf(t, cut.Dir)
		if sameAsStatus(t, cut, v); v.Run.State != "running" {
			t.Errorf("the cut run is %s; want running, as its lock is held", v.Run.State)
		}
		now, err := metrics.Current(cut.Dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(v.Sessions) != 1 {
			t.Fatalf("sessions = %+v; want one", v.Sessions)
		}
		s := v.Sessions[0]
		if now.Between || s.Name != now.Node || s.Attempt != now.Attempt || s.Role != now.Role || !s.Since.Equal(now.Since) {
			t.Errorf("the session %+v differs from metrics.Current's %+v", s, now)
		}
	})
}

// viewOf is the run view of dir, held to its contract.
func viewOf(t *testing.T, dir string) *schema.RunView {
	t.Helper()
	v, err := runview.Build(dir)
	if err != nil {
		t.Fatalf("runview.Build = %v", err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := schema.Decode[schema.RunView](schema.ContractRunView, b); err != nil {
		t.Fatalf("the view does not hold to %s: %v", schema.ContractRunView, err)
	}
	return v
}

func ledgerLines(t *testing.T, dir string) []gungnir.Event {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var events []gungnir.Event
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e gungnir.Event
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	return events
}

// sameAsStatus holds the view's state, task counts, usage and loops equal to what ygg view status prints. It gives the
// count of the loops it compared.
func sameAsStatus(t *testing.T, f runviewtest.Fixture, v *schema.RunView) int {
	t.Helper()
	code, out, errOut := ygg(t, "view", "status", f.ID, "--project", f.Project)
	if code != ExitDone {
		t.Fatalf("ygg status: exit %d\n%s%s", code, out, errOut)
	}
	fields := map[string][]string{}
	for _, l := range strings.Split(out, "\n") {
		if k, rest, ok := strings.Cut(l, ":"); ok && !strings.HasPrefix(l, " ") {
			fields[k] = append(fields[k], strings.TrimSpace(rest))
		}
	}
	status := fields["status"][0]
	state := strings.Fields(status)[0]
	if strings.Contains(status, "interrupted") {
		state = "interrupted"
	}
	if v.Run.State != state {
		t.Errorf("the view's state is %s; ygg status says %q", v.Run.State, status)
	}
	var tasks []string
	if c := v.TaskCounts; c.Total > 0 {
		tasks = []string{fmt.Sprintf("%d (%d done, %d doing, %d to do, %d blocked)", c.Total, c.Done, c.Doing, c.Todo, c.Blocked)}
	}
	if !slices.Equal(fields["tasks"], tasks) {
		t.Errorf("the view's task counts say %v; ygg status says %v", tasks, fields["tasks"])
	}
	u := v.Run.Usage
	if usage := fmt.Sprintf("%d tokens in, %d out, %d from cache; %d turns; $%.4f", u.InTok, u.OutTok, u.CacheTok, u.Turns, u.CostUSD); !slices.Equal(fields["usage"], []string{usage}) {
		t.Errorf("the view's usage says %q; ygg status says %v", usage, fields["usage"])
	}
	loops := map[string]string{}
	add := func(name string, l *schema.RunViewLoop) {
		if l == nil {
			return
		}
		line := fmt.Sprintf("attempt %d of %d, %s, %d finding(s) open", l.Attempt, l.Limit, l.Phase, l.Open)
		if l.Passed {
			line = fmt.Sprintf("passed in attempt %d, %d finding(s) open", l.Attempt, l.Open)
		}
		if l.GaveUp != "" {
			line = fmt.Sprintf("gave up in attempt %d (%s), %d finding(s) open", l.Attempt, l.GaveUp, l.Open)
		}
		loops[name] = name + ": " + line
	}
	for _, n := range v.Nodes {
		add(n.ID, n.Loop)
	}
	for _, k := range v.Tasks {
		for _, n := range k.Nodes {
			add(k.Slug+"-"+n.ID, n.Loop)
		}
	}
	want := slices.Collect(maps.Values(loops))
	slices.Sort(want)
	got := slices.Clone(fields["loop"])
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("the view's loops say %q; ygg status says %q", want, got)
	}
	return len(want)
}

// sameAsMetrics holds the view's times and each gate's rejections equal to what ygg view metrics --json gives. It gives
// the count of the rejections it compared.
func sameAsMetrics(t *testing.T, f runviewtest.Fixture, v *schema.RunView) int {
	t.Helper()
	code, out, errOut := ygg(t, "view", "metrics", f.ID, "--project", f.Project, "--json")
	if code != ExitDone {
		t.Fatalf("ygg metrics --json: exit %d\n%s%s", code, out, errOut)
	}
	var m struct {
		TimeMS        map[string]int64 `json:"time"`
		Interventions struct {
			Items []metrics.Item `json:"items"`
		} `json:"interventions"`
	}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string][2]int64{
		"the run's time":                {v.Run.Time.MS, m.TimeMS["elapsed_ms"]},
		"the time waiting for a person": {v.Run.WaitingForPerson.MS, m.TimeMS["approval_wait_ms"]},
		"the time stopped":              {v.Run.StoppedTime.MS, m.TimeMS["stopped_ms"]},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: the view says %d ms; ygg metrics says %d", what, c[0], c[1])
		}
	}
	rejections := map[string]int{}
	for _, it := range m.Interventions.Items {
		if it.Kind == "rejection" {
			rejections[it.Node]++
		}
	}
	got := map[string]int{}
	for _, n := range v.Nodes {
		if n.Rejections > 0 {
			got[n.ID] = n.Rejections
		}
	}
	for _, k := range v.Tasks {
		for _, n := range k.Nodes {
			if n.Rejections > 0 {
				got[k.Slug+"-"+n.ID] = n.Rejections
			}
		}
	}
	if !maps.Equal(got, rejections) {
		t.Errorf("the view's rejections are %v; ygg metrics has %v", got, rejections)
	}
	return len(rejections)
}
