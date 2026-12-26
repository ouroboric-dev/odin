package graphserve

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runclean"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

// noteOf writes the copy.json of run id, a copy of project, and returns the project's copy.
func noteOf(t *testing.T, work, project, id string) string {
	t.Helper()
	b, err := json.Marshal(runcopy.Copy{Version: 1, Run: id, Project: project, Name: "studio"})
	if err != nil {
		t.Fatal(err)
	}
	writeTo(t, filepath.Join(runcopy.Root(work, id), runcopy.File), string(b))
	return filepath.Join(runcopy.Root(work, id), "studio")
}

func TestTheRunsOfCopies(t *testing.T) {
	work, project, other := t.TempDir(), t.TempDir(), t.TempDir()
	placed, copied, others, broken := runID(1), runID(2), runID(3), runID(4)
	copyRun(t, fixture(t, "Done"), project, placed, nil)
	copyRun(t, fixture(t, "Gate"), noteOf(t, work, project, copied), copied, nil)
	copyRun(t, fixture(t, "Done"), noteOf(t, work, other, others), others, nil)
	writeTo(t, filepath.Join(runcopy.Root(work, broken), runcopy.File), "{")
	// The run in place is the one that its id names here.
	copyRun(t, fixture(t, "Gate"), noteOf(t, work, project, placed), placed, nil)
	f := &fakeStarter{}
	var wrote []string
	s := newServer(t, Options{Config: &schema.Factory{}, ConfigPath: "factory.yaml", Project: project, Work: work, Start: f.start})

	w := ask(s, http.MethodGet, base(s)+"api/runs", nil)
	var l schema.RunList
	if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d: %s", w.Code, w.Body)
	}
	for _, e := range l.Runs {
		line := e.ID
		if e.Error != "" {
			line += " " + e.Error
		}
		wrote = append(wrote, line)
	}
	if len(wrote) != 3 || !slices.Contains(wrote[:2], placed) || !slices.Contains(wrote[:2], copied) ||
		!strings.HasPrefix(wrote[2], broken+" ") || !strings.Contains(wrote[2], runcopy.File) {
		t.Errorf("the list is %q", wrote)
	}
	if v := runViewAnswer(t, ask(s, http.MethodGet, base(s)+"api/run?id="+copied, nil)); v.Run.ID != copied {
		t.Errorf("the view is of %s", v.Run.ID)
	}
	if v := runViewAnswer(t, ask(s, http.MethodGet, base(s)+"api/run?id="+placed, nil)); v.Run.State != "done" {
		t.Errorf("the run in place is shown as %s", v.Run.State)
	}
	if w := ask(s, http.MethodGet, base(s)+"api/run?id="+others, nil); w.Code != http.StatusNotFound {
		t.Errorf("a run of another project = %d, want 404", w.Code)
	}
	if w := post(s, "approve", copied, `{"gate":"design-gate","stop":"design"}`, nil); w.Code != http.StatusAccepted {
		t.Fatalf("approve = %d: %s", w.Code, w.Body)
	}
	want := []string{"run", "approve", copied, "design-gate", "--project", filepath.Join(runcopy.Root(work, copied), "studio"), "--expect-stop", "design@" + gateSince()}
	if !slices.Equal(f.started[0].Args, want) {
		t.Errorf("args %q, want %q", f.started[0].Args, want)
	}
}

// The dashboard asks the cleaning engine with the work folder of its config folder, as the process it starts does.
func TestTheDashboardsPlanOfARunInACopy(t *testing.T) {
	x, _ := cleanDashboard(t)
	work, id := t.TempDir(), runID(5)
	copied := noteOf(t, work, t.TempDir(), id)
	copyRun(t, fixture(t, "Done"), copied, id, nil)
	recordConfig(t, run.Dir(copied, id), filepath.Join(x.studio, "factory.yaml"))
	x.withFactory(t)
	x.src.runs["example-studio"] = append(x.src.runs["example-studio"], runindex.Ref{Run: id, Workspace: "example-studio", Dir: run.Dir(copied, id), Ended: true})
	plan := func() string {
		t.Helper()
		p := getPlan(t, x, "example-studio", id, "run", "&discard_unpushed=true")
		return p.Decision + " " + p.Reason + " copy=" + p.Copy
	}
	if got := plan(); !strings.HasPrefix(got, "refused ") || !strings.Contains(got, "work folder") {
		t.Errorf("with no work folder known: %s", got)
	}
	writeTo(t, filepath.Join(x.cfg, "config.yaml"), "folder: "+work+"\n")
	if got := plan(); got != "ok  copy="+runcopy.Root(work, id) {
		t.Errorf("with the work folder: %s", got)
	}
	// The answer for a run in place does not name one.
	if p := getPlan(t, x, "example-studio", x.done, "forget"); p.Copy != "" {
		t.Errorf("a run in place has the copy %s", p.Copy)
	}
}

func TestThePlanNamesTheCommitsThatGo(t *testing.T) {
	notes := []string{"2 commit(s) of engine/a were squash-merged"}
	said := planSaid(runclean.Decision{Copy: "/w/runs/r1", Notes: notes}, "ok", runclean.Run)
	if got, ok := said["notes"].([]string); !ok || !slices.Equal(got, notes) {
		t.Errorf("the plan says %v", said)
	}
	if _, ok := planSaid(runclean.Decision{}, "ok", runclean.Run)["notes"]; ok {
		t.Error("a plan with no notes has a field for them")
	}
}
