package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/tree"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// indexLines returns the lines of the index of the config folder for one run, in order.
func indexLines(t *testing.T, cfg, id string) []runindex.Line {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(cfg, "ygg", "index.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []runindex.Line
	for _, l := range runindex.ParseLines(b) {
		if l.Run == id {
			out = append(out, l)
		}
	}
	return out
}

func indexEvents(ls []runindex.Line) string {
	var e []string
	for _, l := range ls {
		e = append(e, l.Event)
	}
	return strings.Join(e, ",")
}

// serial: sets YGG_HOME.
func TestRunWritesIndex(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	for _, name := range []string{"es", "other"} {
		if code, _, e := ygg(t, "dashboard", "workspace", "add", name, filepath.Join(t.TempDir(), name)); code != 0 {
			t.Fatalf("workspace add %s: %d %s", name, code, e)
		}
	}

	t.Run("a done run leaves start and end", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "mode: unattended\ngates: { design: auto }\n")
		brief := writeFile(t, "brief.md", "  Build the slot book  \nand more\n")
		code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "unattended", "--brief", brief)
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		id := runID(t, dir)
		ls := indexLines(t, cfg, id)
		if indexEvents(ls) != "start,end" {
			t.Fatalf("lines %+v, want start then end", ls)
		}
		s := ls[0]
		if s.Workspace != "" || s.Dir != run.Dir(dir, id) || s.Graph != "toy" || s.Brief != "Build the slot book" || s.Time.IsZero() {
			t.Errorf("start line %+v", s)
		}
		if e := ls[1]; e.Leaf != "repos/app" || e.Brief != s.Brief || e.Dir != s.Dir || e.Graph != s.Graph {
			t.Errorf("end line %+v", e)
		}
	})

	t.Run("a stop at a gate leaves only start, and the approval that ends it the end", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--workspace", "es")
		if code != ExitStopped {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		id := runID(t, dir)
		if ls := indexLines(t, cfg, id); indexEvents(ls) != "start" || ls[0].Workspace != "es" {
			t.Fatalf("lines %+v, want one start of es", ls)
		}
		for code := ExitStopped; code == ExitStopped; {
			s, err := run.LoadState(run.Dir(dir, id))
			if err != nil {
				t.Fatal(err)
			}
			code, _, errOut = ygg(t, "run", "approve", id, s.Pending, "--project", dir)
			if code != ExitStopped && code != ExitDone {
				t.Fatalf("approve: %d %s", code, errOut)
			}
		}
		ls := indexLines(t, cfg, id)
		if indexEvents(ls) != "start,end" || ls[1].Workspace != "es" {
			t.Errorf("after approval: %+v, want the end line in es", ls)
		}
	})

	t.Run("a paused run leaves an end line", func(t *testing.T) {
		dir, config := project(t, "script-quota.yaml", "")
		if code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)); code != ExitPaused {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		if ls := indexLines(t, cfg, runID(t, dir)); indexEvents(ls) != "start,end" {
			t.Errorf("lines %+v", ls)
		}
	})

	t.Run("a run that fails after it started leaves its start line", func(t *testing.T) {
		_, config := project(t, "script.yaml", "")
		dir := treetest.Project(t, "repos/app")
		if _, err := tree.Resolve(context.Background(), dir, "repos/app"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "repos", "app", "README.md"), []byte("a person's edit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if code, _, _ := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)); code != ExitFailed {
			t.Fatalf("exit %d, want %d", code, ExitFailed)
		}
		id := runID(t, dir)
		if ls := indexLines(t, cfg, id); indexEvents(ls) != "start" || ls[0].Dir != run.Dir(dir, id) || ls[0].Graph != "toy" {
			t.Errorf("lines %+v", ls)
		}
	})

	t.Run("a refused run leaves no line", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		before, _ := os.ReadFile(filepath.Join(cfg, "ygg", "index.jsonl"))
		if code, _, _ := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", filepath.Join(t.TempDir(), "nothing")); code != ExitRefused {
			t.Fatalf("exit %d, want %d", code, ExitRefused)
		}
		if after, _ := os.ReadFile(filepath.Join(cfg, "ygg", "index.jsonl")); string(after) != string(before) {
			t.Error("a refused run wrote to the index")
		}
	})

	t.Run("an unknown workspace is refused before the run starts", func(t *testing.T) {
		for _, c := range []struct{ extra, flag string }{{"", "nope"}, {"workspace: nope\n", ""}} {
			dir, config := project(t, "script.yaml", c.extra)
			args := []string{"run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)}
			if c.flag != "" {
				args = append(args, "--workspace", c.flag)
			}
			code, _, errOut := ygg(t, args...)
			if code != ExitRefused || !strings.Contains(errOut, "ygg dashboard workspace list") {
				t.Errorf("%+v: exit %d, %q; want 2 naming ygg dashboard workspace list", c, code, errOut)
			}
			if _, err := os.Stat(filepath.Join(dir, ".factory", "runs")); err == nil {
				t.Errorf("%+v: a refused run made .factory/runs", c)
			}
		}
	})

	t.Run("unassigned is reserved, as a flag and in the config", func(t *testing.T) {
		for _, c := range []struct{ extra, flag string }{{"", "unassigned"}, {"workspace: unassigned\n", ""}} {
			dir, config := project(t, "script.yaml", c.extra)
			args := []string{"run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)}
			if c.flag != "" {
				args = append(args, "--workspace", c.flag)
			}
			before, _ := os.ReadFile(filepath.Join(cfg, "ygg", "index.jsonl"))
			code, _, errOut := ygg(t, args...)
			if code != ExitRefused || !strings.Contains(errOut, `"unassigned"`) || !strings.Contains(errOut, "reserved") {
				t.Errorf("%q: exit %d, %q; want 2 naming the reserved word", args, code, errOut)
			}
			if _, err := os.Stat(filepath.Join(dir, ".factory", "runs")); err == nil {
				t.Errorf("%+v: a refused run made .factory/runs", c)
			}
			if after, _ := os.ReadFile(filepath.Join(cfg, "ygg", "index.jsonl")); string(after) != string(before) {
				t.Errorf("%+v: a refused run wrote to the index", c)
			}
		}
	})

	t.Run("the config's workspace, and --workspace over it", func(t *testing.T) {
		for _, c := range []struct{ flag, want string }{{"", "es"}, {"other", "other"}} {
			dir, config := project(t, "script.yaml", "workspace: es\n")
			args := []string{"run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)}
			if c.flag != "" {
				args = append(args, "--workspace", c.flag)
			}
			if code, _, errOut := ygg(t, args...); code != ExitStopped {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			if ls := indexLines(t, cfg, runID(t, dir)); len(ls) != 1 || ls[0].Workspace != c.want {
				t.Errorf("--workspace %q: lines %+v, want workspace %s", c.flag, ls, c.want)
			}
		}
	})
}

// serial: sets YGG_HOME.
func TestAnUnwritableIndexWarnsAndKeepsTheExitCode(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	if err := os.MkdirAll(filepath.Join(cfg, "ygg", "index.jsonl"), 0o755); err != nil { // a folder where the file goes
		t.Fatal(err)
	}
	dir, config := project(t, "script.yaml", "mode: unattended\ngates: { design: auto }\n")
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "unattended")
	if code != ExitDone {
		t.Fatalf("exit %d, want %d:\n%s%s", code, ExitDone, out, errOut)
	}
	if !strings.Contains(errOut, "warning") || !strings.Contains(errOut, "index") {
		t.Errorf("stderr %q; want a warning about the index", errOut)
	}
}

// serial: sets YGG_HOME.
func TestWorkspaceReindexAndRemove(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	ws := filepath.Join(t.TempDir(), "es")
	if code, _, e := ygg(t, "dashboard", "workspace", "add", "es", ws); code != 0 {
		t.Fatalf("add: %d %s", code, e)
	}
	root := t.TempDir()
	for _, id := range []string{"20261220-090000-a1b2c3", "20261220-090100-d4e5f6"} {
		d := filepath.Join(root, "p", ".factory", "runs", id)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "run.json"), []byte(`{"id":"`+id+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := ygg(t, "dashboard", "workspace", "reindex", "es", "--root", root)
	if code != ExitDone || !strings.Contains(out, "2") {
		t.Fatalf("reindex: %d %q %q", code, out, errOut)
	}
	if code, out, _ := ygg(t, "dashboard", "workspace", "reindex", "es", "--root", root); code != ExitDone || !strings.Contains(out, "0") {
		t.Errorf("second reindex: %d %q", code, out)
	}
	// The workspace's folder is the default root.
	if code, out, _ := ygg(t, "dashboard", "workspace", "reindex", "es"); code != ExitDone || !strings.Contains(out, "0") {
		t.Errorf("reindex of the workspace folder: %d %q", code, out)
	}
	for _, args := range [][]string{{"dashboard", "workspace", "reindex", "nope"}, {"dashboard", "workspace", "reindex"}, {"dashboard", "workspace", "reindex", "es", "--root", "relative"}} {
		if code, _, _ := ygg(t, args...); code != ExitRefused {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if refs, _ := runindex.Open(filepath.Join(cfg, "ygg")).Runs("es"); len(refs) != 2 {
		t.Fatalf("refs %+v", refs)
	}
	if code, _, e := ygg(t, "dashboard", "workspace", "remove", "es"); code != ExitDone {
		t.Fatalf("remove: %d %s", code, e)
	}
	if refs, _ := runindex.Open(filepath.Join(cfg, "ygg")).Runs("es"); len(refs) != 0 {
		t.Errorf("remove left the index lines: %+v", refs)
	}
}

// serial: sets YGG_HOME. The entry is gone once the list is written, so an index that cannot be rewritten is a
// warning with the way on, and the exit code is 0.
func TestWorkspaceRemoveWarnsWhenTheIndexCannotBeRewritten(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	if code, _, e := ygg(t, "dashboard", "workspace", "add", "es", filepath.Join(t.TempDir(), "es")); code != 0 {
		t.Fatalf("add: %d %s", code, e)
	}
	if err := os.MkdirAll(filepath.Join(cfg, "ygg", "index.jsonl"), 0o755); err != nil { // a folder where the file goes
		t.Fatal(err)
	}
	code, _, errOut := ygg(t, "dashboard", "workspace", "remove", "es")
	if code != ExitDone || !strings.Contains(errOut, "warning") || !strings.Contains(errOut, "ygg dashboard workspace reindex") {
		t.Errorf("remove: exit %d, %q; want 0 and a warning that says how to retry", code, errOut)
	}
	if _, out, _ := ygg(t, "dashboard", "workspace", "list"); out != "" {
		t.Errorf("list after remove: %q", out)
	}
}

// endOf runs indexEnd for a run of id in project, with the config's workspace: ws, and returns what it warned.
func endOf(t *testing.T, project, id, ws string) string {
	t.Helper()
	var errOut bytes.Buffer
	c := &command{ctx: context.Background(), out: &bytes.Buffer{}, err: &errOut}
	c.indexEnd(&run.Run{Project: project, Dir: run.Dir(project, id), State: &run.State{ID: id, Graph: "toy"},
		Setup: &run.Setup{Config: &schema.Factory{Workspace: ws}}})
	return errOut.String()
}

// serial: sets YGG_HOME. Two projects hold a run of one id (the loop experiments resume one frozen run in a copy
// of the project per cell): the end line of each takes the last line of its own folder, never the other's.
func TestIndexEndTakesTheLineOfItsOwnFolder(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	const id = "20261220-090000-a1b2c3"
	a, b := filepath.Join(t.TempDir(), "project"), filepath.Join(t.TempDir(), "project")
	idx := runindex.Open(filepath.Join(cfg, "ygg"))
	for _, l := range []runindex.Line{
		{Event: runindex.EventStart, Run: id, Workspace: "cell-b", Dir: run.Dir(b, id), Brief: "the b brief"},
		{Event: runindex.EventStart, Run: id, Workspace: "cell-a", Dir: run.Dir(a, id), Brief: "the a brief"},
	} {
		if err := idx.Append(l); err != nil {
			t.Fatal(err)
		}
	}
	if warned := endOf(t, b, id, ""); warned != "" {
		t.Fatalf("warned: %s", warned)
	}
	ls := indexLines(t, cfg, id)
	end := ls[len(ls)-1]
	if end.Event != runindex.EventEnd || end.Dir != run.Dir(b, id) || end.Workspace != "cell-b" || end.Brief != "the b brief" {
		t.Errorf("the end line of b is %+v; want b's folder, workspace and brief", end)
	}
	refs, err := idx.Runs("cell-a")
	if err != nil || len(refs) != 1 || refs[0].Dir != run.Dir(a, id) || refs[0].Ended {
		t.Errorf("cell-a holds %+v, %v; want a's run, still running", refs, err)
	}
}

// serial: sets YGG_HOME. A run the index does not hold takes the config's workspace: only when it is a name a
// workspace may have; the reserved word unassigned, or a name of another shape, gives none.
func TestIndexEndChecksTheConfigsWorkspace(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	for n, c := range []struct{ ws, want string }{{"es", "es"}, {"unassigned", ""}, {"Not A Name", ""}, {"api", ""}} {
		id := "20261220-09000" + string(rune('0'+n)) + "-a1b2c3"
		if warned := endOf(t, t.TempDir(), id, c.ws); warned != "" {
			t.Fatalf("warned: %s", warned)
		}
		ls := indexLines(t, cfg, id)
		if len(ls) != 1 || ls[0].Event != runindex.EventEnd || ls[0].Workspace != c.want {
			t.Errorf("workspace: %q gives %+v; want one end line of workspace %q", c.ws, ls, c.want)
		}
	}
}

// serial: sets YGG_HOME.
func TestRunDisposableClone(t *testing.T) {
	for _, flag := range []bool{true, false} {
		cfg, work := t.TempDir(), t.TempDir()
		t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
		if err := os.Mkdir(filepath.Join(cfg, "ygg"), 0o700); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(cfg, "ygg", "config.yaml"), "folder: "+work+"\n")
		dir, config := project(t, "script.yaml", "mode: unattended\ngates: { design: auto }\n")
		args := []string{"run", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "unattended"}
		if flag {
			args = append(args, "--disposable-clone")
		}
		if code, out, errOut := ygg(t, args...); code != ExitDone {
			t.Fatalf("flag %v: exit %d:\n%s%s", flag, code, out, errOut)
		}
		id := ""
		if flag {
			id = runID(t, dir)
		} else {
			_, id = onlyRun(t, work)
		}
		ls := indexLines(t, cfg, id)
		if indexEvents(ls) != "start,end" {
			t.Fatalf("flag %v: lines %+v", flag, ls)
		}
		for _, l := range ls {
			if l.Disposable != flag {
				t.Errorf("flag %v: %s line has disposable %v", flag, l.Event, l.Disposable)
			}
		}
		raw, _ := os.ReadFile(filepath.Join(cfg, "ygg", "index.jsonl"))
		if has := strings.Contains(string(raw), `"disposable":true`); has != flag {
			t.Errorf("flag %v: file holds the marker: %v", flag, has)
		}
	}
}

// serial: sets YGG_HOME. An end line takes the reference, title and name of the run's record, and keeps what the
// last line held when the record cannot be read.
func TestIndexEndCarriesRunNames(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	const id = "20261220-090000-a1b2c3"
	idx := runindex.Open(filepath.Join(cfg, "ygg"))

	unread := filepath.Join(t.TempDir(), "project")
	if err := idx.Append(runindex.Line{Event: runindex.EventStart, Run: id, Dir: run.Dir(unread, id),
		Reference: "B-1", Title: "Old title", Name: "B-1-old-title"}); err != nil {
		t.Fatal(err)
	}
	if warned := endOf(t, unread, id, ""); warned != "" {
		t.Fatalf("warned: %s", warned)
	}
	ls := indexLines(t, cfg, id)
	if end := ls[len(ls)-1]; end.Reference != "B-1" || end.Title != "Old title" || end.Name != "B-1-old-title" {
		t.Errorf("an unreadable record: end line %+v; want the last line's names", end)
	}

	read := filepath.Join(t.TempDir(), "project")
	dir := run.Dir(read, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s := &run.State{ID: id, Graph: "toy", Reference: "B-2", Title: "New title", Name: "B-2-new-title"}
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	if err := idx.Append(runindex.Line{Event: runindex.EventStart, Run: id, Dir: dir, Reference: "B-0", Name: "stale"}); err != nil {
		t.Fatal(err)
	}
	if warned := endOf(t, read, id, ""); warned != "" {
		t.Fatalf("warned: %s", warned)
	}
	ls = indexLines(t, cfg, id)
	if end := ls[len(ls)-1]; end.Reference != "B-2" || end.Title != "New title" || end.Name != "B-2-new-title" {
		t.Errorf("a readable record: end line %+v; want the record's names", end)
	}

	c := &command{ctx: context.Background(), out: &bytes.Buffer{}, err: &bytes.Buffer{}}
	c.indexStart("", dir, "toy", "", nil, false)
	ls = indexLines(t, cfg, id)
	if st := ls[len(ls)-1]; st.Event != runindex.EventStart || st.Reference != "B-2" || st.Title != "New title" || st.Name != "B-2-new-title" {
		t.Errorf("start line %+v; want the record's names", st)
	}
}
