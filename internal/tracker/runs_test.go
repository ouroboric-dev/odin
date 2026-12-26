package tracker

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// The board of several runs shows the newest one that has tasks and each older one that is not done, newest first.
func TestTheBoardShowsTheOpenRuns(t *testing.T) {
	const (
		oldDone    = "20261021-090000-aaaaaa" // done, in place
		oldStopped = "20261022-090000-bbbbbb" // stopped, in place
		inACopy    = "20261024-090000-cccccc" // stopped, in a copy
		broken     = "20261025-090000-dddddd" // in a copy, a run.json that cannot be read, and no features.json
		early      = "20261026-090000-eeeeee" // running, in a copy, no tasks yet
	)
	tasks := []schema.FeatureRecord{task("g-T1", "repos/api", schema.TaskDone, ""), task("g-T2", "repos/web", schema.TaskTodo, "")}
	save := func(dir, id string, status run.Status, tasks []schema.FeatureRecord) runcopy.Run {
		t.Helper()
		st := &run.State{ID: id, Status: status, Mode: gungnir.ModeKeyPoints, Features: tasks, Name: "name of " + id, Loops: map[string]*run.LoopRecord{}}
		if err := os.MkdirAll(run.Dir(dir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := st.Save(run.Dir(dir, id)); err != nil {
			t.Fatal(err)
		}
		return runcopy.Run{ID: id, Place: runcopy.Place{Dir: dir, Project: dir}}
	}
	for _, c := range []struct {
		newest run.Status // of the newest run with tasks
		want   []string
	}{
		{run.StatusStopped, []string{inACopy + " g-T1", inACopy + " g-T2", oldStopped + " g-T1", oldStopped + " g-T2"}},
		{run.StatusDone, []string{inACopy + " g-T1", inACopy + " g-T2", oldStopped + " g-T1", oldStopped + " g-T2"}},
	} {
		dir := project(t, tasks, func(s *run.State) { s.Status = run.StatusDone }) // runID, which features.json names
		copied := func(name string) string { return filepath.Join(t.TempDir(), name) }
		l := Local{Project: dir, Runs: []runcopy.Run{
			save(dir, oldDone, run.StatusDone, tasks), save(dir, oldStopped, run.StatusStopped, tasks),
			{ID: runID, Place: runcopy.Place{Dir: dir, Project: dir}},
			save(copied("a"), inACopy, c.newest, tasks), {ID: broken, Place: runcopy.Place{Dir: copied("b"), Project: dir}},
			save(copied("c"), early, run.StatusRunning, nil),
		}}
		b, err := l.Board(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range b.Cards {
			got = append(got, c.Run+" "+c.Task)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("the newest is %s: the cards are %q, want %q", c.newest, got, c.want)
		}
		if names := l.RunNames(); fmt.Sprint(names) != fmt.Sprint(map[string]string{inACopy: "name of " + inACopy, oldStopped: "name of " + oldStopped}) {
			t.Errorf("the names are %v", names)
		}
	}
}
