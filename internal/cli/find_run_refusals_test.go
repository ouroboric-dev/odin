package cli

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// printed are the commands with the run id that text holds, each to the end of its line.
func printed(text, id string) []string {
	return regexp.MustCompile(`ygg (?:run|runs|view) [a-z]+ `+regexp.QuoteMeta(id)+`[^\n]*`).FindAllString(text, -1)
}

// gateFiles are the gate files of the run in dir, joined.
func gateFiles(t *testing.T, dir string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "gates", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, f := range files {
		b.WriteString(read(t, f))
	}
	return b.String()
}

// The commands that a command prints for a run in place that --project named, name it too, on the terminal and in the gate
// file: without it, the id would be looked for from the folder that the person stands in. A run in its copy is found by
// its id, and a run found from inside its project by the folder.
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestEveryPrintedCommandNamesTheProject(t *testing.T) {
	export := func(t *testing.T) string { return filepath.Join(t.TempDir(), "review.html") }
	givenUp := func(t *testing.T) (string, string) {
		dir, id, _, _, _ := givenUpGallery(t)
		return dir, id
	}
	interrupted := func(t *testing.T) (string, string) {
		dir, config := project(t, "script.yaml", "")
		id, _ := runningRun(t, dir, config)
		return dir, id
	}
	hidden := func(t *testing.T) (string, string) {
		dir, id := interrupted(t)
		hideLock(t, filepath.Join(run.Dir(dir, id), "lock"))
		return dir, id
	}
	noRecord := func(t *testing.T) (string, string) {
		dir, id := runAtAGate(t)
		record := filepath.Join(run.Dir(dir, id), "record.json")
		if err := os.RemoveAll(record); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(record, 0o755); err != nil { // no file takes its place
			t.Fatal(err)
		}
		return dir, id
	}
	for _, c := range []struct {
		name  string
		start func(t *testing.T) (dir, id string)
		args  []string // ID, GATE and EXPORT are filled in
		want  []string // a word of each command that must be there
	}{
		{"resume", runAtAGate, []string{"run", "resume", "ID"}, []string{"run approve", "run reject"}},
		{"approve", runAtAGate, []string{"run", "approve", "ID", "GATE"}, []string{"run approve", "run reject"}},
		{"reject that fails", runAtAGate, []string{"run", "reject", "ID", "GATE", "--reason", "again"}, []string{"run resume"}},
		{"retry of a task that waits for another", givenUp, []string{"run", "retry", "ID", "gallery-T004"}, []string{"run retry"}},
		{"retry that cannot tell", hidden, []string{"run", "retry", "ID", "gallery-T002"}, []string{"run resume"}},
		{"retry", givenUp, []string{"run", "retry", "ID", "gallery-T002", "--mode", "step-by-step"}, []string{"run approve", "run reject"}},
		{"status of an interrupted run", interrupted, []string{"view", "status", "ID"}, []string{"run resume"}},
		{"doctor of an interrupted run", interrupted, []string{"doctor"}, []string{"run resume"}},
		{"review of the screens", uiToy, []string{"run", "review", "ID", "GATE", "--export", "EXPORT"}, []string{"run approve", "run reject"}},
		{"resume at the UI gate", uiToy, []string{"run", "resume", "ID"}, []string{"run review", "run approve", "run reject"}},
		{"a judgement with no record", noRecord, []string{"run", "score", "ID", "--score", "7", "--well", "a", "--wrong", "b"}, []string{"run record"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			workFolder(t)
			dir, id := c.start(t)
			gate, file := pendingGate(t, dir, id), export(t)
			args := []string{}
			for _, a := range c.args {
				args = append(args, strings.NewReplacer("ID", id, "GATE", gate, "EXPORT", file).Replace(a))
			}
			before := gateFiles(t, run.Dir(dir, id)) // what the start wrote; an answer is refused without the stop's file
			t.Chdir(filepath.Dir(dir))
			_, out, errOut := ygg(t, append(args, "--project", filepath.Base(dir))...)
			written := gateFiles(t, run.Dir(dir, id))
			if written == before {
				written = ""
			}
			text := out + errOut + strings.Replace(written, before, "", 1)
			all := printed(text, id)
			for _, w := range c.want {
				if !strings.Contains(strings.Join(all, "\n"), w) {
					t.Errorf("no ygg %s among %q in:\n%s", w, all, text)
				}
			}
			for _, cmd := range all {
				if !strings.Contains(cmd, " --project "+dir) {
					t.Errorf("%q does not name the project %s", cmd, dir)
				}
			}
		})
	}
	t.Run("the start", func(t *testing.T) {
		workFolder(t)
		dir, config := project(t, "script.yaml", "")
		graph := toyRealm(t)
		t.Chdir(filepath.Dir(dir))
		code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", filepath.Base(dir), "--config", config, "--graph", graph, "--mode", "step-by-step")
		if code != ExitStopped {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		id := runID(t, dir)
		all := append(printed(out, id), printed(gateFiles(t, run.Dir(dir, id)), id)...)
		if len(all) < 4 {
			t.Errorf("the start and its gate file print %q", all)
		}
		for _, cmd := range all {
			if !strings.Contains(cmd, " --project "+dir) {
				t.Errorf("%q does not name the project %s", cmd, dir)
			}
		}
	})
	t.Run("in a copy, and from inside the project", func(t *testing.T) {
		work := workFolder(t)
		dir, id := runAtAGate(t)
		t.Chdir(dir)
		_, inside, _ := ygg(t, "run", "resume", id)
		copied := intoItsCopy(t, work, dir, id)
		_, named, _ := ygg(t, "run", "resume", id, "--project", copied)
		for _, out := range []string{inside, named} {
			if all := printed(out, id); len(all) != 2 || strings.Contains(out, "--project") {
				t.Errorf("the commands are %q, want two with no --project:\n%s", all, out)
			}
		}
	})
	t.Run("evidence", func(t *testing.T) {
		workFolder(t)
		dir, id := interrupted(t)
		code, out, errOut := ygg(t, "run", "report", "--redact", id, "--project", dir)
		if all := printed(out, id); code != ExitDone || len(all) != 1 || strings.Contains(out, dir) {
			t.Errorf("exit %d: the evidence names the folder, or has not one command: %q\n%s%s", code, all, out, errOut)
		}
	})
}

// A whole copy that was moved out of the work folder is a run in place, and its id is the copy's too: the command that ygg prints
// for it goes on with it, and not with the one in the work folder.
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestAPrintedCommandActsOnTheSameRun(t *testing.T) {
	work := workFolder(t)
	dir, id := runAtAGate(t)
	copied := intoItsCopy(t, work, dir, id)
	thawed := filepath.Join(t.TempDir(), "thawed")
	if err := os.CopyFS(thawed, os.DirFS(copied)); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(run.Dir(thawed, id), "run.json")
	put(t, state, strings.ReplaceAll(read(t, state), copied, thawed))
	t.Chdir(t.TempDir())
	_, out, _ := ygg(t, "run", "resume", id, "--project", thawed)
	line, _, _ := strings.Cut(printed(out, id)[0], " [")
	inCopy, aside := runFiles(t, run.Dir(copied, id)), runFiles(t, run.Dir(thawed, id))
	if code, out, errOut := ygg(t, strings.Fields(line)[1:]...); code != ExitStopped {
		t.Errorf("%q: exit %d:\n%s%s", line, code, out, errOut)
	}
	if runFiles(t, run.Dir(copied, id)) != inCopy || runFiles(t, run.Dir(thawed, id)) == aside {
		t.Errorf("%q went on with the run in the work folder, and not with the one in %s", line, thawed)
	}
}

// Every command with a run id that Odin writes is made by run.Command, or is a shell.Line that names its project: one
// that stands anywhere else would leave the project out.
func TestPrintedCommandsAreMadeInOnePlace(t *testing.T) {
	t.Parallel()
	command := regexp.MustCompile(`ygg (?:(?:run|runs|view) (?:[a-z]+ )?)?(?:%s|$)[^\n]*`)
	// These are no command for a run. Each is the whole of a string.
	others := map[string]bool{
		"ygg ": true, "usage of ygg %s: %s\n": true, "ygg %s: want %d argument(s), got %d\n%s": true, "ygg %s: unknown subcommand %q\n": true, // the command that was given
		"could not start ygg run %s: %w": true, // the verb
		"ygg run ":                       true, // the tracker's note of a run
		"ygg run retry ":                 true, // the ledger's note of a retry: a task stands there
	}
	seen, unseen := 0, maps.Clone(others)
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		files := token.NewFileSet()
		file, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				var words []string
				for _, a := range call.Args {
					if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						words = append(words, strings.Trim(lit.Value, `"`))
					}
				}
				if fun, ok := call.Fun.(*ast.SelectorExpr); ok && fun.Sel.Name == "Line" && len(words) > 1 && words[0] == "ygg" && slices.Contains([]string{"run", "runs", "view"}, words[1]) {
					seen++
					if !slices.Contains(words, "--project") {
						t.Errorf("%s makes the command %q with no project", files.Position(call.Pos()), words)
					}
				}
				return true
			}
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Errorf("%s: %v", files.Position(lit.Pos()), err)
			}
			for _, cmd := range command.FindAllString(text, -1) {
				if others[text] {
					delete(unseen, text)
					continue
				}
				t.Errorf("%s writes %q itself", files.Position(lit.Pos()), cmd)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(unseen) > 0 {
		t.Errorf("no string is %v any more: take it off the list", slices.Collect(maps.Keys(unseen)))
	}
	if seen < 3 {
		t.Errorf("%d commands seen: the test no longer sees those that name their project themselves", seen)
	}
}

// plantedRun is a project with a run that waits, and in a leaf of it a project that a session wrote, whose run has the same id.
func plantedRun(t *testing.T) (dir, planted, id string) {
	t.Helper()
	dir, id = runAtAGate(t)
	other, otherID := runAtAGate(t)
	planted = filepath.Join(dir, "repos", "app", "x")
	if err := os.MkdirAll(filepath.Dir(planted), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(planted, os.DirFS(other)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(run.Dir(planted, otherID), run.Dir(planted, id)); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(run.Dir(planted, id), "run.json")
	put(t, state, strings.NewReplacer(other, planted, otherID, id).Replace(read(t, state)))
	if err := os.MkdirAll(filepath.Join(planted, "docs", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, planted, id
}

// yggForAMoment is ygg for a command that serves a page when it does not refuse: it ends after ten seconds.
func yggForAMoment(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var o, e bytes.Buffer
	code = Main(ctx, args, &o, &e)
	return code, o.String(), e.String()
}

// A session can write a project file and a run into its leaf. A person who stands there, or below it, and answers the
// run that they know by its id must not answer the planted one.
//
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestAPlantedRunIsNotTaken(t *testing.T) {
	workFolder(t)
	dir, planted, id := plantedRun(t)
	gate := pendingGate(t, planted, id)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(planted, link); err != nil {
		t.Fatal(err)
	}
	before := runFiles(t, run.Dir(dir, id)) + runFiles(t, run.Dir(planted, id))
	commands := [][]string{{"run", "approve", id, gate}, {"run", "reject", id, gate, "--reason", "x"}, {"run", "resume", id}, {"run", "retry", id, "gallery-T002"}}
	for from, project := range map[string]string{planted: planted, filepath.Join(planted, "docs", "deep"): planted, link: link} {
		for _, args := range commands {
			t.Run(args[1]+" from "+filepath.Base(from), func(t *testing.T) {
				t.Setenv("PWD", from) // as a shell sets it, by the link
				t.Chdir(from)
				code, out, errOut := ygg(t, args...)
				if code != ExitRefused {
					t.Errorf("exit %d, want %d:\n%s%s", code, ExitRefused, out, errOut)
				}
				line := "ygg " + strings.Join(args[:3], " ")
				if args[1] != "resume" {
					line += " " + args[3]
				}
				wants(t, "the refusal", errOut, "run "+id+" is in more than one project", "may have been written by a run",
					line+" --project "+dir+"\n", line+" --project "+project+"\n")
			})
		}
	}
	if runFiles(t, run.Dir(dir, id))+runFiles(t, run.Dir(planted, id)) != before {
		t.Error("a refused command changed a run")
	}
	t.Chdir(planted)
	if code, out, errOut := ygg(t, "view", "status", id, "--project", dir); code != ExitDone || !strings.Contains(out, run.Dir(dir, id)+"\n") {
		t.Errorf("with the project: exit %d:\n%s%s", code, out, errOut)
	}
	for _, args := range [][]string{{"runs", "rename", id, "x"}, {"view", "metrics", "--compare", id, id}, {"graph", "--config", graphConfig(t, false), "--run", id}} {
		if code, out, errOut := yggForAMoment(t, args...); code != ExitRefused || !strings.Contains(errOut, " --project "+dir+"\n") {
			t.Errorf("%q: exit %d:\n%s%s", args, code, out, errOut)
		}
	}
	// When what stands above cannot be looked into, nobody can tell.
	if err := os.Chmod(filepath.Join(dir, ".factory"), 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(dir, ".factory"), 0o755) //nolint:errcheck // the test's own folder
	if code, out, errOut := ygg(t, "view", "status", id); os.Getuid() != 0 && (code != ExitRefused || !strings.Contains(errOut, filepath.Join(dir, ".factory")) || !strings.Contains(errOut, "--project "+planted+"\n")) {
		t.Errorf("above it is a folder that cannot be read: exit %d:\n%s%s", code, out, errOut)
	}
}

// A run in place that is taken for the folder that a person stands in, while the work folder gives no answer, may be a planted
// one: a line says so. A person who names the project knows which run it is.
//
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestARunTakenWithoutTheWorkFolderIsSaid(t *testing.T) {
	work := workFolder(t)
	dir, id := runAtAGate(t)
	other, otherID := runAtAGate(t)
	t.Chdir(dir)
	config := filepath.Join(os.Getenv("YGG_HOME"), "config.yaml")
	good := read(t, config)
	said := func(what string, want bool, words ...string) {
		t.Helper()
		for _, args := range [][]string{{"view", "status", id}, {"view", "metrics", "--compare", id, id}} {
			_, _, errOut := ygg(t, args...)
			var warned []string
			for line := range strings.Lines(errOut) {
				if strings.HasPrefix(line, "ygg: warning: ") {
					warned = append(warned, line)
				}
			}
			if !want {
				if len(warned) != 0 {
					t.Errorf("%s, %q: %q", what, args, warned)
				}
				continue
			}
			if len(warned) == 0 || args[1] == "status" && len(warned) != 1 {
				t.Errorf("%s, %q: the warnings are %q", what, args, warned)
				continue
			}
			wants(t, what, warned[0], append(words, "run "+id, dir, "--project")...)
		}
		if _, _, errOut := ygg(t, "view", "status", id, "--project", dir); strings.Contains(errOut, "warning") {
			t.Errorf("%s, with --project: %s", what, errOut)
		}
	}
	said("the work folder has no such run", false)
	put(t, config, "folder: relative\n")
	said("a config.yaml that is wrong", true, config, "not an absolute path")
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	said("no config.yaml", true, config)
	put(t, config, good)
	copied := intoItsCopy(t, work, other, otherID)
	if err := os.CopyFS(run.Dir(dir, otherID), os.DirFS(run.Dir(copied, otherID))); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(runcopy.Root(work, otherID), runcopy.File)); err != nil {
		t.Fatal(err)
	}
	id = otherID
	said("a copy that lost its copy.json", true, runcopy.Root(work, id), runcopy.File)
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestRenameTakesTheRunThatIsFound(t *testing.T) {
	workFolder(t)
	a, id := runAtAGate(t) // the index holds it
	b := filepath.Join(t.TempDir(), "b")
	if err := os.CopyFS(b, os.DirFS(a)); err != nil { // the same id, which the index lacks
		t.Fatal(err)
	}
	name := func(dir string) string {
		t.Helper()
		s, err := run.LoadState(run.Dir(dir, id))
		if err != nil {
			t.Fatal(err)
		}
		return s.Name
	}
	rename := func(name string, more ...string) {
		t.Helper()
		if code, out, errOut := ygg(t, append([]string{"runs", "rename", id, name}, more...)...); code != ExitDone {
			t.Errorf("rename to %s %q: exit %d:\n%s%s", name, more, code, out, errOut)
		}
	}
	first := name(a)
	t.Chdir(b)
	rename("From inside B")
	if name(a) != first || name(b) != "From inside B" {
		t.Errorf("from inside B: A is %q, B is %q", name(a), name(b))
	}
	t.Chdir(t.TempDir())
	rename("B by its name", "--project", b)
	if name(a) != first || name(b) != "B by its name" {
		t.Errorf("with --project B: A is %q, B is %q", name(a), name(b))
	}
	rename("By the index")
	if name(a) != "By the index" || name(b) != "B by its name" {
		t.Errorf("from elsewhere: A is %q, B is %q", name(a), name(b))
	}
}

// serial: sets HOME and YGG_HOME.
func TestRenameSaysThatTheIndexLacksTheRun(t *testing.T) {
	work := workFolder(t)
	dir, id := runAtAGate(t)
	copied := intoItsCopy(t, work, dir, id)
	const lacks = "The run index does not hold it: ygg dashboard workspace reindex '<name>' --root "
	code, out, errOut := ygg(t, "runs", "rename", id, "one")
	if code != ExitDone || strings.Count(out, "\n") != 2 || !strings.Contains(out, lacks+work+" adds it.\n") {
		t.Errorf("exit %d:\n%s%s", code, out, errOut)
	}
	// The command works as printed.
	if code, out, errOut := ygg(t, "dashboard", "workspace", "add", "lab", t.TempDir()); code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	if code, out, errOut := ygg(t, "dashboard", "workspace", "reindex", "lab", "--root", work); code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	idx, err := index()
	if err != nil {
		t.Fatal(err)
	}
	if l, ok := idx.Last(run.Dir(copied, id)); !ok || l.Workspace != "lab" {
		t.Errorf("the index has %+v", l)
	}
	if _, out, _ := ygg(t, "runs", "rename", id, "two"); strings.Contains(out, "index") {
		t.Errorf("a run that the index holds:\n%s", out)
	}
	if code, _, errOut := ygg(t, "runs", "rename", "20261225-120000-ffffff", "x", "--project", dir); code != ExitRefused ||
		!strings.Contains(errOut, "the run index holds no run 20261225-120000-ffffff: no run 20261225-120000-ffffff in "+dir) {
		t.Errorf("the refusal does not say where the run was looked for: exit %d:\n%s", code, errOut)
	}
}

// Each refusal says what to do next.
// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestARefusalOfTheFinderSaysWhatToDo(t *testing.T) {
	const unknown = "20261225-120000-ffffff"
	work := workFolder(t)
	dir, id := runAtAGate(t)
	copied := intoItsCopy(t, work, dir, id)
	other, placed := runAtAGate(t)
	refusal := func(words []string, args ...string) {
		t.Helper()
		code, out, errOut := ygg(t, append([]string{"view", "status"}, args...)...)
		if code != ExitRefused {
			t.Errorf("%q: exit %d:\n%s%s", args, code, out, errOut)
		}
		wants(t, strings.Join(args, " "), errOut, words...)
	}
	note := filepath.Join(runcopy.Root(work, id), runcopy.File)
	good := read(t, note)

	t.Chdir(other)
	put(t, note, "{")
	refusal([]string{note, "mend that file"}, id)
	put(t, note, strings.Replace(good, `"version": 1`, `"version": 2`, 1))
	refusal([]string{note, "a newer ygg wrote it: use a newer ygg"}, id)
	if os.Getuid() != 0 {
		if err := os.Chmod(note, 0); err != nil {
			t.Fatal(err)
		}
		refusal([]string{note, "make that file readable"}, id)
		if err := os.Chmod(note, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(t, note, "{")
	if err := os.CopyFS(run.Dir(other, id), os.DirFS(run.Dir(copied, id))); err != nil {
		t.Fatal(err)
	}
	refusal([]string{note, "the run is in " + other + " too, which may have been written by a run: look at it, and --project " + other + " takes it there"}, id)
	if code, out, errOut := ygg(t, "view", "status", id, "--project", other); code != ExitDone {
		t.Errorf("the command that the refusal names: exit %d:\n%s%s", code, out, errOut)
	}
	if err := os.RemoveAll(run.Dir(other, id)); err != nil {
		t.Fatal(err)
	}
	put(t, note, good)

	if err := os.MkdirAll(filepath.Join(runcopy.Root(work, unknown), "studio"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(runcopy.Root(work, unknown), runcopy.Making), `{"version":1,"run":"`+unknown+`","project":"/p","name":"studio"}`)
	aged(t, runcopy.Root(work, unknown), 2*time.Hour)
	refusal([]string{runcopy.Root(work, unknown), "never began", "may be deleted", "start the run again, as a new one"}, unknown)
	if err := os.RemoveAll(runcopy.Root(work, unknown)); err != nil {
		t.Fatal(err)
	}

	t.Chdir("/")
	refusal([]string{"no run " + unknown + " in /", "/ is in no project", "name the run's project with --project"}, unknown)

	if os.Getuid() != 0 { // what is above cannot be searched, so nobody can say that no project is there
		shut := filepath.Join(t.TempDir(), "shut")
		if err := os.MkdirAll(filepath.Join(shut, "in"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(filepath.Join(shut, "in"))
		if err := os.Chmod(shut, 0); err != nil {
			t.Fatal(err)
		}
		if _, _, errOut := ygg(t, "view", "status", unknown); strings.Contains(errOut, "is in no project") || !strings.Contains(errOut, "permission denied") || !strings.Contains(errOut, "--project") {
			t.Errorf("below a folder that cannot be searched: %s", errOut)
		}
		if err := os.Chmod(shut, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	t.Chdir(other)
	refusal([]string{"of the project " + dir + ", not of " + other}, id, "--project", other)
	moved := dir + "-moved"
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	refusal([]string{dir + ", which is no longer there", "leave --project out"}, id, "--project", moved)
	if code, out, errOut := ygg(t, "view", "status", id); code != ExitDone {
		t.Errorf("without --project: exit %d:\n%s%s", code, out, errOut)
	}
	if err := os.Rename(moved, dir); err != nil {
		t.Fatal(err)
	}

	if err := os.Rename(copied, copied+"x"); err != nil {
		t.Fatal(err)
	}
	refusal([]string{copied + " is gone", "put it back"}, id)
	if err := os.Symlink(other, copied); err != nil {
		t.Fatal(err)
	}
	refusal([]string{copied, "is a link"}, id)
	if err := os.Remove(copied); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(copied+"x", copied); err != nil {
		t.Fatal(err)
	}

	// What is wrong with the current folder hides no copy.
	locked := t.TempDir()
	if err := os.MkdirAll(filepath.Join(locked, ".factory", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(locked, ".factory"), 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(locked, ".factory"), 0o755) //nolint:errcheck // the test's own folder
	t.Chdir(locked)
	if code, out, errOut := ygg(t, "view", "status", id); code != ExitDone {
		t.Errorf("from a folder whose .factory cannot be read: exit %d:\n%s%s", code, out, errOut)
	}
	if os.Getuid() != 0 {
		refusal([]string{"no run " + placed, filepath.Join(locked, ".factory")}, placed)
	}
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := ygg(t, "view", "status", id); code != ExitDone {
		t.Errorf("from a folder that is gone: exit %d:\n%s%s", code, out, errOut)
	}
	refusal([]string{"no run " + placed, "the current folder", "--project"}, placed)
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestTheProjectOfEveryFlagIsRead(t *testing.T) {
	work := workFolder(t)
	dir, id := runAtAGate(t)
	copied := intoItsCopy(t, work, dir, id)
	other, placed := runAtAGate(t)
	t.Chdir(t.TempDir())
	if code, out, errOut := ygg(t, "view", "metrics", "--compare", placed, placed, "--project", other); code != ExitDone {
		t.Errorf("--compare with --project: exit %d:\n%s%s", code, out, errOut)
	}
	if code, _, errOut := ygg(t, "view", "metrics", "--compare", id, id, "--project", other); code != ExitRefused || !strings.Contains(errOut, dir) {
		t.Errorf("--compare in another project: exit %d:\n%s", code, errOut)
	}
	config := graphConfig(t, false)
	if code, _, errOut := yggForAMoment(t, "graph", "--config", config, "--run", id, "--project", other); code != ExitRefused || !strings.Contains(errOut, dir) {
		t.Errorf("graph --run in another project: exit %d:\n%s", code, errOut)
	}
	_, stop := graphServing(t, "graph", "--config", config, "--run", placed, "--project", other)
	stop()

	// A watch looks at the lock of the folder that was found.
	state := filepath.Join(run.Dir(copied, id), "run.json")
	put(t, state, strings.Replace(read(t, state), `"status": "stopped"`, `"status": "running"`, 1))
	hideLock(t, filepath.Join(run.Dir(copied, id), "lock"))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	out := &cancelAfter{n: 3, cancel: cancel}
	var errOut bytes.Buffer
	if code := Main(ctx, []string{"view", "status", id, "--watch", "--interval", "50ms"}, out, &errOut); code != ExitDone || out.seen < 3 {
		t.Errorf("the watch of a copy ended with exit %d after %d prints, want 3:\n%s", code, out.seen, &errOut)
	}
	// A retry that cannot tell names no project for a copy, also when one was given.
	if _, _, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--project", dir); !strings.Contains(errOut, "ygg run resume "+id+" takes") {
		t.Errorf("the hint of a retry:\n%s", errOut)
	}
}

// The two lines of the folders are cleaned: a folder's name can hold what a terminal obeys.
func TestTheFoldersOfAStatusAreCleaned(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "a\x1b[2Jb\nstatus: done")
	rmWrite(t, filepath.Join(run.Dir(dir, rmA), "run.json"), `{"schema":"ygg.run/v3","id":"`+rmA+`","status":"stopped"}`)
	code, out, errOut := ygg(t, "view", "status", rmA, "--project", dir)
	if code != ExitDone || strings.Contains(out, "\x1b") || strings.Contains(out, "\nstatus: done") || strings.Count(out, "\nproject:") != 1 || strings.Count(out, "\nfolder:") != 1 {
		t.Errorf("exit %d:\n%q%s", code, out, errOut)
	}
}
