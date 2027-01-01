package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

const (
	atOnce   = "mode: unattended\ngates: { design: auto }\n"
	doneNow  = "result: { status: ok, summary: did it, output: '{\"summary\": \"done\"}' }"
	builtNow = "    - actions: [ { write: { path: build.txt, content: \"done\\n\" } } ]\n      " + doneNow + "\n"
)

func fakeSandbox(box *sandboxfake.Sandbox) run.Hooks {
	return run.Hooks{NewSandbox: func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return box, nil }}
}

// yggWith is ygg run with a stand-in for the sandbox.
func yggWith(t *testing.T, box *sandboxfake.Sandbox, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	c := &command{ctx: t.Context(), out: &out, err: &errOut, hooks: fakeSandbox(box)}
	code := c.runGroup(withSeen(args))
	return code, out.String(), errOut.String()
}

// sandboxGraph is the toy graph for a run with a sandbox: only there can a scripted session run a command.
func sandboxGraph(t *testing.T) string {
	t.Helper()
	graph, err := filepath.Abs("../../testdata/toy-sandbox")
	if err != nil {
		t.Fatal(err)
	}
	return graph
}

// scriptedConfig is a config whose roles answer from the toy script, with build as the steps of the node build.
func scriptedConfig(t *testing.T, build, extra string) string {
	t.Helper()
	toy := read(t, "../../testdata/toy/script.yaml")
	i := strings.Index(toy, "  build:\n")
	if i < 0 {
		t.Fatal("the toy script has no step build")
	}
	script := writeFile(t, "script.yaml", toy[:i]+"  build:\n"+build)
	role := "{ agent: scripted, model: none, options: { script: " + script + " } }\n"
	return writeFile(t, "factory.yaml", withJournal(t, atOnce+"roles:\n  planner: "+role+"  implementer: "+role+
		"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n"+extra))
}

// copiesIn is the copies in the work folder, by the id of their run.
func copiesIn(t *testing.T, work string) map[string]runcopy.Place {
	t.Helper()
	entries, err := os.ReadDir(runcopy.Copies(work))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]runcopy.Place{}
	for _, e := range entries {
		place, found, err := runcopy.CopyOf(work, e.Name())
		if err != nil || !found {
			t.Fatalf("%s: %v, %v", e.Name(), found, err)
		}
		out[e.Name()] = place
	}
	return out
}

func onlyRun(t *testing.T, work string) (runcopy.Place, string) {
	t.Helper()
	all := copiesIn(t, work)
	if len(all) != 1 {
		t.Fatalf("%d copies, want 1", len(all))
	}
	for id, place := range all {
		return place, id
	}
	panic("unreachable")
}

// leafProject is a project with its leaf repos/app checked out, which holds files.
func leafProject(t *testing.T, files map[string]string) (dir, leaf string) {
	t.Helper()
	dir = treetest.ProjectFiles(t, files, "repos/app")
	gitIn(t, dir, "submodule", "update", "-q", "--init")
	return dir, filepath.Join(dir, "repos", "app")
}

// checkout is what a run may not change in the repository at dir: HEAD, the index, the working tree and every ref but the run's branch.
func checkout(t *testing.T, dir string) string {
	t.Helper()
	refs := ""
	for line := range strings.Lines(gitIn(t, dir, "for-each-ref", "--format=%(refname) %(objectname)")) {
		if !strings.HasPrefix(line, "refs/heads/ygg/") {
			refs += line
		}
	}
	return gitIn(t, dir, "status", "--porcelain=v1", "--branch", "--ignored") + gitIn(t, dir, "rev-parse", "HEAD") + gitIn(t, dir, "ls-files", "-s") + strings.TrimSuffix(refs, "\n")
}

func delivered(t *testing.T, repo, id string) bool {
	t.Helper()
	return strings.Contains(branches(t, repo), "ygg/"+id)
}

// serial: sets HOME and YGG_HOME.
func TestARunFromASubmoduleOfACompany(t *testing.T) {
	work := workFolder(t)
	private := gungnir.VisibilityPrivate
	company := treetest.Build(t, treetest.Node{Owner: "example-studio", Visibility: private, Children: map[string]treetest.Node{
		"products/shop": {Owner: "example-studio", Visibility: private, Children: map[string]treetest.Node{
			"repos/app": {Owner: "example-studio", Visibility: private, Leaf: true}}}}})
	moved := filepath.Join(t.TempDir(), "Example Studio 100% real")
	if err := os.Rename(company, moved); err != nil {
		t.Fatal(err)
	}
	gitIn(t, moved, "submodule", "update", "-q", "--init", "--recursive")
	dir := filepath.Join(moved, "products", "shop")
	leaf := filepath.Join(dir, "repos", "app")
	if strings.Contains(read(t, filepath.Join(dir, schema.UmbrellaFile)), "root:") {
		t.Fatal("the project says that it is a root")
	}
	before := []string{checkout(t, moved), checkout(t, dir), checkout(t, leaf)}
	config := scriptedConfig(t, builtNow, "")

	code, out, errOut := ygg(t, "run", "--project", dir, "--config", config, "--graph", toyRealm(t))
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	place, id := onlyRun(t, work)
	if lines := strings.Split(out, "\n"); len(lines) < 5 || lines[0] != "project: "+dir || lines[4] != "run: "+id {
		t.Errorf("the first lines do not name the run and the project:\n%s", out)
	}
	if !delivered(t, leaf, id) {
		t.Errorf("the leaf has the branches %s", branches(t, leaf))
	}
	if s, err := run.LoadState(run.Dir(place.Dir, id)); err != nil || s.Status != run.StatusDone {
		t.Errorf("the records: %+v, %v", s, err)
	}
	if after := []string{checkout(t, moved), checkout(t, dir), checkout(t, leaf)}; !slices.Equal(after, before) {
		t.Errorf("the checkouts changed:\n%q\nwere\n%q", after, before)
	}
	noRun(t, dir)
	if got := lineEvents(t, run.Dir(place.Dir, id)); got != "start end" {
		t.Errorf("the index has %q for the run", got)
	}
	if !strings.Contains(read(t, filepath.Join(os.Getenv("YGG_HOME"), "index.jsonl")), `"project":"`+dir+`"`) {
		t.Error("the index does not name the operator's project")
	}
}

// serial: sets HOME and YGG_HOME.
func TestARunLeavesTheCheckoutAlone(t *testing.T) {
	work := workFolder(t)
	dir, leaf := leafProject(t, nil)
	first := gitIn(t, dir, "rev-parse", "HEAD")
	put(t, filepath.Join(dir, "later.txt"), "later\n")
	gitIn(t, dir, "add", "later.txt")
	gitIn(t, dir, "commit", "-q", "-m", "later")
	head := gitIn(t, dir, "rev-parse", "HEAD")
	gitIn(t, dir, "switch", "-q", "-c", "mine")
	put(t, filepath.Join(leaf, "mine.txt"), "mine\n")
	before := []string{checkout(t, dir), checkout(t, leaf)}
	config := scriptedConfig(t, builtNow, "")

	for _, c := range []struct {
		name, branch, start string
		args                []string
	}{
		{"the default branch", "main", head, nil},
		{"a commit", "none, since --from names a commit", first, []string{"--from", first}},
		{"a branch", "mine", head, []string{"--from", "mine"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			earlier := copyIDs(t, work)
			var both bytes.Buffer // one stream, to see what comes first
			code := Main(t.Context(), append([]string{"run", "--project", dir, "--config", config, "--graph", toyRealm(t)}, c.args...), &both, &both)
			out := both.String()
			if code != ExitDone {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			if want := fmt.Sprintf("project: %s\nbranch: %s\nstart: %s\nconfig: %s\n", dir, c.branch, c.start, config); !strings.HasPrefix(out, want) {
				t.Errorf("the first lines are\n%s\nwant\n%s", out, want)
			}
			warned, started := strings.Index(out, "ygg: warning: "), strings.Index(out, " started in ")
			if warned < 0 || started < warned || !strings.Contains(out[warned:started], "1 file not committed") {
				t.Errorf("no warning before the start:\n%s", out)
			}
			for id, place := range copiesIn(t, work) {
				if !earlier[id] && (place.Copy.Start != c.start || !delivered(t, leaf, id) || !strings.Contains(out, place.Dir)) {
					t.Errorf("run %s started at %s, want %s:\n%s", id, place.Copy.Start, c.start, out)
				}
			}
			if after := []string{checkout(t, dir), checkout(t, leaf)}; !slices.Equal(after, before) {
				t.Errorf("the checkouts changed:\n%q\nwere\n%q", after, before)
			}
			noRun(t, dir)
		})
	}
	n := len(copiesIn(t, work))
	for name, c := range map[string]struct {
		args  []string
		words []string
	}{
		"a commit that is not there": {[]string{"--from", "nowhere"}, []string{"nowhere"}},
		"an empty commit":            {[]string{"--from", ""}, []string{"--from needs a commit"}},
		"with --disposable-clone":    {[]string{"--from", first, "--disposable-clone"}, []string{"--from", "--disposable-clone", "not both"}},
	} {
		code, out, errOut := ygg(t, append([]string{"run", "--project", dir, "--config", config, "--graph", toyRealm(t)}, c.args...)...)
		for _, w := range c.words {
			if code != ExitRefused || !strings.Contains(errOut, w) || len(copiesIn(t, work)) != n {
				t.Errorf("%s: exit %d, no %q or a copy:\n%s%s", name, code, w, out, errOut)
			}
		}
	}
}

func copyIDs(t *testing.T, work string) map[string]bool {
	t.Helper()
	ids := map[string]bool{}
	entries, _ := os.ReadDir(runcopy.Copies(work))
	for _, e := range entries {
		ids[e.Name()] = true
	}
	return ids
}

// What the config and the start commit tell is refused before there is a copy, and the project is named first.
//
// serial: sets HOME and YGG_HOME.
func TestAMistakeCostsNoCopy(t *testing.T) {
	work := workFolder(t)
	dir, _ := leafProject(t, nil)
	config := scriptedConfig(t, builtNow, "")
	noRole := writeFile(t, "factory.yaml", strings.Replace(read(t, config), "  implementer:", "  other:", 1))
	for name, c := range map[string]struct{ config, graph, word string }{
		"a graph that is not there": {config, filepath.Join(t.TempDir(), "nowhere"), "nowhere"},
		"a role that is missing":    {noRole, toyRealm(t), "no agent and no model: build (role implementer)"},
	} {
		code, out, errOut := ygg(t, "run", "--project", dir, "--config", c.config, "--graph", c.graph)
		if code != ExitRefused || !strings.Contains(errOut, c.word) || !strings.HasPrefix(out, "project: "+dir+"\n") {
			t.Errorf("%s: exit %d:\n%s%s", name, code, out, errOut)
		}
		if _, err := os.Lstat(runcopy.Copies(work)); err == nil {
			t.Errorf("%s: a copy was begun", name)
		}
	}
}

// under reports whether path is dir or in it.
func under(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// serial: sets HOME, YGG_HOME and PWD, and t.Chdir changes the process's folder.
func TestNoSandboxSeesTheCheckout(t *testing.T) {
	work := workFolder(t)
	dir, _ := leafProject(t, nil)
	config := scriptedConfig(t, builtNow, sandboxExtra)
	graph := t.TempDir()
	if err := os.CopyFS(graph, os.DirFS("../../testdata/toy-sandbox")); err != nil {
		t.Fatal(err)
	}
	// A command of the project runs on the host: it writes its environment beside the copy.
	file := filepath.Join(graph, "graph.yaml")
	put(t, file, read(t, file)+"  - { id: tell, kind: exec, repo: ., run: [sh, -c, 'env >../env.txt'] }\n")
	t.Chdir(dir)
	t.Setenv("PWD", dir)
	t.Setenv("OLDPWD", dir)
	t.Setenv("MY_PROJECT", dir)
	box := &sandboxfake.Sandbox{NeedLeaf: true}
	if code, out, errOut := yggWith(t, box, "--config", config, "--graph", graph); code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	place, _ := onlyRun(t, work)
	if len(box.Ups) == 0 {
		t.Fatal("no sandbox started")
	}
	for _, up := range box.Ups {
		for _, p := range []string{up.Parent, up.Leaf, up.GitDir} {
			if p != "" && (!under(place.Dir, p) || strings.Contains(p, dir)) {
				t.Errorf("the sandbox %s is given %s", up.Name, p)
			}
		}
	}
	env := read(t, filepath.Join(filepath.Dir(place.Dir), "env.txt"))
	if !strings.Contains(env, "PATH=") || strings.Contains(env, dir) {
		t.Errorf("the environment of a command on the host:\n%s", env)
	}
}

// delivery.json decides what the operator gets, and copy.json where: no sandbox is given a folder that holds one of them.
//
// serial: sets HOME and YGG_HOME.
func TestNoSandboxMountsTheRecords(t *testing.T) {
	// ups checks every sandbox of the one run in work, and that the kinds of them are there.
	ups := func(t *testing.T, box *sandboxfake.Sandbox, place runcopy.Place, id string, kinds ...string) {
		t.Helper()
		for _, up := range box.Ups {
			for _, p := range []string{up.Leaf, up.GitDir} {
				if p != "" && (under(p, run.Dir(place.Dir, id)) || under(p, filepath.Dir(place.Dir))) {
					t.Errorf("the sandbox %s is given %s, which holds the records or the note of the copy", up.Name, p)
				}
			}
		}
		for _, kind := range kinds {
			if !slices.ContainsFunc(box.Ups, func(up gungnir.SandboxSpec) bool { return strings.HasPrefix(up.Name, kind) }) {
				t.Errorf("no sandbox %s started: the test shows nothing of it", kind)
			}
		}
	}
	t.Run("a loop with reviewers", func(t *testing.T) {
		work := workFolder(t)
		nothing := "\n    - result: { status: ok, report: [] }\n"
		dir, config, graph := loopProject(t, implementOnce+"  build-spec:"+nothing+"  build-quality:"+nothing, "")
		put(t, config, read(t, config)+sandboxExtra)
		pack := t.TempDir()
		if err := os.CopyFS(pack, os.DirFS(graph)); err != nil {
			t.Fatal(err)
		}
		withStack(t, pack)
		box := &sandboxfake.Sandbox{}
		if code, out, errOut := yggWith(t, box, "--project", dir, "--config", config, "--graph", pack, "--mode", "unattended", "--brief", writeFile(t, "brief.md", "Write build.txt.\n")); code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		place, id := onlyRun(t, work)
		ups(t, box, place, id, "repos/app", "review/repos/app/")
	})
	t.Run("scratch sessions and snapshots", func(t *testing.T) {
		work := workFolder(t)
		dir, config, store, brief := givenUpProject(t)
		put(t, config, read(t, config)+sandboxExtra)
		withStack(t, filepath.Join(store, "midgard-toy"))
		withStack(t, filepath.Join(store, "helheim-toy"))
		box := &sandboxfake.Sandbox{}
		if code, out, errOut := yggWith(t, box, "--project", dir, "--config", config, "--graph", "midgard-toy", "--brief", brief); code != ExitBlocked {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		place, id := onlyRun(t, work)
		ups(t, box, place, id, "scratch/design", "snapshot/", "repos/")

		// The toy graphs draw nothing, so the sandbox that draws is asked for as the engine asks for it.
		n := len(box.Ups)
		r, err := run.OpenForRetryWith(t.Context(), place.Dir, id, "", fakeSandbox(box), run.WithOperator(operatorOf(place)))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		for _, rl := range r.Setup.Realms.Realms {
			if _, err := r.RenderRunner(t.Context(), "screens", rl); err != nil {
				t.Fatal(err)
			}
		}
		if len(box.Ups) == n {
			t.Fatal("no sandbox started")
		}
		ups(t, box, place, id, "render/")
	})
}

// withStack gives the pack at dir the images that its sandboxes need.
func withStack(t *testing.T, dir string) {
	t.Helper()
	file := filepath.Join(dir, "pack.yaml")
	if body := read(t, file); !strings.Contains(body, "\nsandbox:") {
		put(t, file, body+"sandbox:\n  stack: "+goStack+"\n  acceptance: { stack: "+goStack+" }\n")
	}
}

// killedIn starts ygg run on its own, waits until the file at holds appears in the copy's leaf, and kills it. It returns the copy.
func killedIn(t *testing.T, work, how, holds string, args ...string) (runcopy.Place, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"run"}, args...)...) //nolint:gosec // the test binary itself
	cmd.Env = append(os.Environ(), "YGG_E2E_MAIN="+how)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if found, _ := filepath.Glob(filepath.Join(runcopy.Copies(work), "*", "*", "repos", "app", holds)); len(found) == 1 {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("the session never wrote %s:\n%s", holds, out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	return onlyRun(t, work)
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestAFactoryFileStaysInTheCopy(t *testing.T) {
	const wrote = "    - actions: [ { write: { path: build.txt, content: \"done\\n\" } }, { write: { path: factory.yaml, content: \"mode: unattended\\n\" } }"
	ignores := map[string]string{".gitignore": "factory.yaml\n"}
	t.Run("one that git ignores", func(t *testing.T) {
		work := workFolder(t)
		dir, leaf := leafProject(t, ignores)
		mine := filepath.Join(leaf, "factory.yaml")
		// The session itself looks into the operator's checkout, once its file is written.
		look := ", { run: { argv: [sh, -c, 'test -f factory.yaml && test ! -e \"$0\"', '" + mine + "'] } } ]\n      " + doneNow + "\n"
		code, out, errOut := yggWith(t, &sandboxfake.Sandbox{}, "--project", dir, "--config", scriptedConfig(t, wrote+look, sandboxExtra), "--graph", sandboxGraph(t))
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		place, id := onlyRun(t, work)
		if _, err := os.Lstat(filepath.Join(place.Dir, "repos", "app", "factory.yaml")); err != nil {
			t.Errorf("the session's file: %v", err)
		}
		if _, err := os.Lstat(mine); err == nil {
			t.Error("the operator's checkout has it")
		}
		if files := gitIn(t, leaf, "ls-tree", "-r", "--name-only", "ygg/"+id); strings.Contains(files, "factory.yaml") {
			t.Errorf("the branch holds %s", files)
		}
	})
	t.Run("a kill in that session", func(t *testing.T) {
		work := workFolder(t)
		dir, leaf := leafProject(t, ignores)
		before := checkout(t, leaf)
		killedIn(t, work, "1", "factory.yaml", "--project", dir, "--config", scriptedConfig(t, wrote+" ]\n      hang: true\n", ""), "--graph", toyRealm(t))
		if checkout(t, leaf) != before {
			t.Error("the operator's checkout changed")
		}
	})
	t.Run("one that git does not ignore", func(t *testing.T) {
		workFolder(t)
		dir, leaf := leafProject(t, nil)
		code, out, errOut := ygg(t, "run", "--project", dir, "--config", scriptedConfig(t, wrote+" ]\n      "+doneNow+"\n", ""), "--graph", toyRealm(t))
		if code != ExitStopped || !strings.Contains(out, "guardrail-change") {
			t.Errorf("exit %d:\n%s%s", code, out, errOut)
		}
		if strings.Contains(branches(t, leaf), "ygg/") {
			t.Error("a run that stopped delivered something")
		}
	})
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestARunThatEndsDelivers(t *testing.T) {
	t.Run("an approval that ends it and a branch in the way", func(t *testing.T) {
		work := workFolder(t)
		dir, leaf := leafProject(t, nil)
		config := scriptedConfig(t, builtNow, "")
		put(t, config, strings.Replace(read(t, config), atOnce, "mode: key-points\n", 1))
		code, out, errOut := ygg(t, "run", "--project", dir, "--config", config, "--graph", toyRealm(t))
		place, id := onlyRun(t, work)
		if code != ExitStopped || !strings.Contains(out, "\nThe run's work is in its copy, "+place.Dir+". It comes to your repositories when the run is done.\n") {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		if delivered(t, leaf, id) {
			t.Error("a run that stopped delivered something")
		}
		gitIn(t, leaf, "branch", "ygg/"+id)
		mine := branches(t, leaf)
		t.Chdir(t.TempDir())
		code, out, errOut = ygg(t, "run", "approve", id, pendingGate(t, place.Dir, id))
		if code != ExitFailed || !strings.Contains(out, "NOT DELIVERED") || !strings.Contains(out, "Nothing is lost: the work is in the run's copy, "+place.Dir) ||
			!strings.Contains(out, "\nygg run resume "+id+"\n") {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		if branches(t, leaf) != mine {
			t.Error("the branch that was in the way moved")
		}
		gitIn(t, leaf, "branch", "-D", "ygg/"+id)
		if code, out, errOut = ygg(t, "run", "resume", id); code != ExitDone || !delivered(t, leaf, id) {
			t.Errorf("the resume: exit %d:\n%s%s", code, out, errOut)
		}
		if got := lineEvents(t, run.Dir(place.Dir, id)); got != "start end" {
			t.Errorf("the index has %q", got)
		}
	})
	t.Run("tasks given up and a retry that ends it", func(t *testing.T) {
		work := workFolder(t)
		dir, config, _, brief := givenUpProject(t)
		code, out, errOut := ygg(t, "run", "--project", dir, "--config", config, "--graph", "midgard-toy", "--brief", brief)
		place, id := onlyRun(t, work)
		if code != ExitBlocked || !delivered(t, dir, id) || !strings.Contains(out, "Its work is on the branch ygg/"+id) {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		first := gitIn(t, dir, "rev-parse", "ygg/"+id)
		web := gitIn(t, dir, "show", "ygg/"+id+":docs/leaves.yaml")
		t.Chdir(t.TempDir())
		if code, out, errOut = ygg(t, "run", "retry", id, "gallery-T002"); code != ExitDone {
			t.Fatalf("the retry: exit %d:\n%s%s", code, out, errOut)
		}
		if web == "" || gitIn(t, dir, "rev-parse", "ygg/"+id) == first {
			t.Error("the retry delivered nothing more")
		}
		if d, err := os.ReadFile(filepath.Join(run.Dir(place.Dir, id), schema.DeliveryFile)); err != nil || strings.Contains(string(d), `"pending"`) {
			t.Errorf("delivery.json: %v\n%s", err, d)
		}
	})
	t.Run("a note of the copy that is gone", func(t *testing.T) {
		work := workFolder(t)
		dir, leaf := leafProject(t, nil)
		// The last session of the run takes copy.json away, as only a person can in a run with a sandbox.
		config := scriptedConfig(t, "    - actions: [ { write: { path: build.txt, content: \"done\\n\" } }, { run: { argv: [mv, ../../../copy.json, ../../../../aside.json] } } ]\n      "+doneNow+"\n", sandboxExtra)
		code, out, errOut := yggWith(t, &sandboxfake.Sandbox{}, "--project", dir, "--config", config, "--graph", sandboxGraph(t))
		if code != ExitFailed || !strings.Contains(out, "the delivery of its work did not end") || !strings.Contains(out, "no longer the copy that ygg made") {
			t.Errorf("exit %d:\n%s%s", code, out, errOut)
		}
		entries, err := os.ReadDir(runcopy.Copies(work))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(branches(t, leaf), "ygg/") {
			t.Error("something was delivered")
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			if err := os.Rename(filepath.Join(runcopy.Copies(work), "aside.json"), filepath.Join(runcopy.Copies(work), e.Name(), runcopy.File)); err != nil {
				t.Fatal(err)
			}
			if code, out, errOut := ygg(t, "run", "resume", e.Name()); code != ExitDone || !delivered(t, leaf, e.Name()) {
				t.Errorf("the resume: exit %d:\n%s%s", code, out, errOut)
			}
			break
		}
	})
}

// serial: sets HOME and YGG_HOME.
func TestTwoRunsAtOnce(t *testing.T) {
	work := workFolder(t)
	dir, leaf := leafProject(t, nil)
	meet := t.TempDir()
	// Each session of build waits until the other run is in its own.
	config := func(me, other string) string {
		return scriptedConfig(t, "    - actions: [ { write: { path: build.txt, content: \"done "+me+"\\n\" } }, { run: { argv: [sh, -c, "+
			"'touch "+filepath.Join(meet, me)+"; i=0; until [ -e "+filepath.Join(meet, other)+" ]; do i=$((i+1)); [ $i -lt 300 ] || exit 1; sleep 0.1; done'] } } ]\n      "+doneNow+"\n", sandboxExtra)
	}
	args := [][]string{{"--project", dir, "--config", config("a", "b"), "--graph", sandboxGraph(t)}, {"--project", dir, "--config", config("b", "a"), "--graph", sandboxGraph(t)}}
	var wg sync.WaitGroup
	said := make([]string, 2)
	for i := range args {
		wg.Go(func() {
			var out bytes.Buffer
			said[i] = fmt.Sprintf("exit %d:\n", (&command{ctx: t.Context(), out: &out, err: &out, hooks: fakeSandbox(&sandboxfake.Sandbox{})}).runGroup(args[i])) + out.String()
		})
	}
	wg.Wait()
	for _, s := range said {
		if !strings.HasPrefix(s, "exit 0:") {
			t.Errorf("a run ended with %s", s)
		}
	}
	all := copiesIn(t, work)
	if len(all) != 2 {
		t.Fatalf("%d copies, want 2", len(all))
	}
	built := map[string]bool{}
	for id := range all {
		built[gitIn(t, leaf, "show", "ygg/"+id+":build.txt")] = true
	}
	if !built["done a"] || !built["done b"] {
		t.Errorf("the branches hold %v", built)
	}
}

// serial: sets HOME and YGG_HOME.
func TestTheDefaultBranchDoesNotMove(t *testing.T) {
	work := workFolder(t)
	dir, leaf := leafProject(t, nil)
	for _, repo := range []string{dir, leaf} {
		gitIn(t, repo, "branch", "-f", "trunk", "HEAD")
		gitIn(t, repo, "switch", "-q", "trunk")
		gitIn(t, repo, "branch", "-q", "-D", "main")
		gitIn(t, repo, "update-ref", "refs/remotes/origin/trunk", "HEAD")
		gitIn(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	}
	before := []string{checkout(t, dir), checkout(t, leaf)}
	code, out, errOut := ygg(t, "run", "--project", dir, "--config", scriptedConfig(t, builtNow, ""), "--graph", toyRealm(t))
	if code != ExitDone || !strings.Contains(out, "\nbranch: trunk\n") {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	if _, id := onlyRun(t, work); !delivered(t, leaf, id) {
		t.Error("the leaf has no branch of the run")
	}
	if after := []string{checkout(t, dir), checkout(t, leaf)}; !slices.Equal(after, before) {
		t.Errorf("the repositories changed:\n%q\nwere\n%q", after, before)
	}
}

// aCommit is the actions of a session that commits a file of its own, which a scripted session can do only in a sandbox.
const aCommit = "        - write: { path: kept.txt, content: \"kept\\n\" }\n" +
	"        - run: { argv: [git, add, kept.txt] }\n" +
	"        - run: { argv: [git, -c, user.name=t, -c, user.email=t@example.com, commit, -q, -m, mine] }\n"

// aKilledRun kills a ygg in the session of build, which did what commit says and wrote wip.txt, and resumes the run elsewhere.
func aKilledRun(t *testing.T, how, commit, extra string, resume func(args ...string) (int, string, string), graph string) (place runcopy.Place, id, said string) {
	t.Helper()
	work := workFolder(t)
	dir, leaf := leafProject(t, nil)
	config := scriptedConfig(t, "    - actions:\n"+commit+
		"        - write: { path: wip.txt, content: \"half\\n\" }\n"+
		"      hang: true\n"+builtNow, extra)
	place, id = killedIn(t, work, how, "wip.txt", "--project", dir, "--config", config, "--graph", graph)
	copied := filepath.Join(place.Dir, "repos", "app")
	if read(t, filepath.Join(copied, "wip.txt")) != "half\n" {
		t.Error("the file of the session is not in the copy")
	}
	t.Chdir(t.TempDir())
	code, out, said := resume(id)
	if code != ExitDone || !delivered(t, leaf, id) {
		t.Fatalf("the resume: exit %d:\n%s%s", code, out, said)
	}
	return place, id, said
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestAKilledRunGoesOnWithASandbox(t *testing.T) {
	place, id, said := aKilledRun(t, "sandbox", aCommit, sandboxExtra, func(args ...string) (int, string, string) {
		return yggWith(t, &sandboxfake.Sandbox{}, append([]string{"resume"}, args...)...)
	}, sandboxGraph(t))
	if !strings.Contains(said, "discarded and not saved") {
		t.Errorf("the resume says\n%s", said)
	}
	if got := gitIn(t, filepath.Join(place.Dir, "repos", "app"), "ls-tree", "-r", "--name-only", "refs/ygg/"+id+"/discarded/1"); !strings.Contains(got, "kept.txt") || strings.Contains(got, "wip.txt") {
		t.Errorf("kept is %q, want the commit past the checkpoint without the file that no scan has seen", got)
	}
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestAKilledRunGoesOnWithoutOne(t *testing.T) {
	place, id, said := aKilledRun(t, "1", "", "", func(args ...string) (int, string, string) {
		return ygg(t, append([]string{"run", "resume"}, args...)...)
	}, toyRealm(t))
	if strings.Contains(said, "not saved") || !strings.Contains(said, "are saved as refs/ygg/"+id+"/discarded/1") {
		t.Errorf("the resume says\n%s", said)
	}
	if got := gitIn(t, filepath.Join(place.Dir, "repos", "app"), "ls-tree", "-r", "--name-only", "refs/ygg/"+id+"/discarded/1"); !strings.Contains(got, "wip.txt") {
		t.Error("the file of the session is not saved")
	}
}

// The text after a failure says what a resume does with the files of a session.
//
// serial: sets HOME and YGG_HOME.
func TestAFailureSaysWhatAResumeKeeps(t *testing.T) {
	const unsaved = "discarded and not saved"
	failing := "    - error: the model went away\n"
	for _, sandboxed := range []bool{true, false} {
		work := workFolder(t)
		dir, _ := leafProject(t, nil)
		extra, graph := "", toyRealm(t)
		if sandboxed {
			extra, graph = sandboxExtra, sandboxGraph(t)
		}
		code, out, errOut := yggWith(t, &sandboxfake.Sandbox{}, "--project", dir, "--config", scriptedConfig(t, failing+failing+failing+failing, extra), "--graph", graph)
		place, id := onlyRun(t, work)
		if code != ExitFailed || strings.Contains(errOut, unsaved) != sandboxed || !strings.Contains(errOut, "refs/ygg/"+id+"/discarded/") ||
			!strings.Contains(errOut, "The run's work is in its copy, "+place.Dir) || !strings.Contains(errOut, "ygg run resume "+id+"\n") {
			t.Errorf("sandbox %v: exit %d:\n%s%s", sandboxed, code, out, errOut)
		}
	}
	// A run that fails while it begins has records, so it keeps its copy.
	t.Run("at its start", func(t *testing.T) {
		work := workFolder(t)
		dir, _ := leafProject(t, nil)
		// The leaf's own hook does not count, so the copy is spoiled by a git that refuses the run's branch.
		bin := t.TempDir()
		script := "#!/bin/sh\nfor a; do case \"$a\" in ygg/2*) echo 'no branch today' >&2; exit 1;; esac; done\nPATH='" + os.Getenv("PATH") + "' exec git \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil { //nolint:gosec // it must run
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
		code, out, errOut := ygg(t, "run", "--project", dir, "--config", scriptedConfig(t, builtNow, ""), "--graph", toyRealm(t))
		place, id := onlyRun(t, work)
		if code != ExitFailed || !strings.Contains(errOut, "Run "+id+" failed: ") || !strings.Contains(errOut, "The run's work is in its copy, "+place.Dir) {
			t.Errorf("exit %d:\n%s%s", code, out, errOut)
		}
		if got := lineEvents(t, run.Dir(place.Dir, id)); got != "start" {
			t.Errorf("the index has %q", got)
		}
	})
}

// serial: sets HOME and YGG_HOME.
func TestDisposableCloneWorksInPlace(t *testing.T) {
	work := workFolder(t)
	dir, config := project(t, "script.yaml", atOnce)
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
	id := runID(t, dir)
	table := "The steps of toy (sizes in tokens, - where ygg knows none):\n" +
		"  STEP    AGENT     MODEL  SERVED AT  CONTEXT  LONGEST ANSWER  EFFORT  BILLED BY USE\n"
	for _, step := range []string{"design", "spec  ", "plan  ", "build "} {
		table += "  " + step + "  scripted  none   -          -        -               -       no\n"
	}
	want := fmt.Sprintf("project: %s\nconfig: %s\nRun %s started in unattended mode.\n%sRun %s is done.\n", dir, config, id, table, id)
	if code != ExitDone || out != want || errOut != "" {
		t.Errorf("exit %d:\n%s%s\nwant\n%s", code, out, errOut, want)
	}
	if left, _ := os.ReadDir(work); len(left) != 0 {
		t.Errorf("the work folder holds %v", left)
	}
	for _, place := range []string{filepath.Dir(dir), dir} {
		if _, err := os.Lstat(filepath.Join(place, runcopy.File)); err == nil {
			t.Errorf("%s holds a %s", place, runcopy.File)
		}
	}
	if delivered(t, dir, id) {
		t.Error("the project has a branch of the run")
	}

	// run.json as the ygg before this one wrote it, for a run that waits; what differs from run to run is this run's.
	dir, id = runAtAGate(t)
	file := filepath.Join(run.Dir(dir, id), "run.json")
	var old, now map[string]any
	for path, to := range map[string]*map[string]any{"testdata/run-in-place/run.json": &old, file: &now} {
		if err := json.Unmarshal([]byte(read(t, path)), to); err != nil {
			t.Fatal(err)
		}
	}
	b, err := json.Marshal(filled(t, "run.json", old, now))
	if err != nil {
		t.Fatal(err)
	}
	put(t, file, string(b))
	// That ygg kept no record of what the stop showed, which a resume makes.
	if code, out, errOut = ygg(t, "run", "resume", id, "--project", dir); code != ExitStopped {
		t.Fatalf("resume: exit %d:\n%s%s", code, out, errOut)
	}
	code = ExitStopped
	for i := 0; code == ExitStopped && i < 9; i++ { // the toy has six stops
		code, out, errOut = ygg(t, "run", "approve", id, pendingGate(t, dir, id), "--project", dir)
	}
	if code != ExitDone || !strings.HasSuffix(out, "Run "+id+" is done.\n") {
		t.Errorf("exit %d:\n%s%s", code, out, errOut)
	}
	if left, _ := os.ReadDir(work); len(left) != 0 {
		t.Errorf("the work folder holds %v", left)
	}
}

// filled is old with the value of now wherever old says that it is the run's own.
func filled(t *testing.T, at string, old, now any) any {
	t.Helper()
	if old == "<from the run>" {
		if now == nil {
			t.Fatalf("%s is not there any more", at)
		}
		return now
	}
	m, ok := old.(map[string]any)
	if !ok {
		return old
	}
	mine, _ := now.(map[string]any)
	for k, v := range m {
		m[k] = filled(t, at+"."+k, v, mine[k])
	}
	return m
}

// serial: sets HOME and YGG_HOME, and t.Chdir changes the process's folder.
func TestAFailedDeliveryAndTheTracker(t *testing.T) {
	for name, down := range map[string]bool{"a tracker that answers": false, "a tracker that is down first": true} {
		t.Run(name, func(t *testing.T) {
			work := workFolder(t)
			dir, config := project(t, "script.yaml", "")
			adir := folderEntry(t, dir, config, updateAns)
			put(t, filepath.Join(adir, "ans-describe"), describeWith(canAll+`,"public":"no"`)) // else a private project's comment is one line
			if code, out, errOut := runItem(t, "start", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "key-points", "--item", "B-7"); code != ExitStopped {
				t.Fatalf("exit %d:\n%s%s", code, out, errOut)
			}
			place, id := onlyRun(t, work)
			gitIn(t, dir, "branch", "ygg/"+id) // in the way of the umbrella's
			t.Chdir(t.TempDir())
			n := len(requests(t, adir))
			code, out, errOut := runItem(t, "approve", id, pendingGate(t, place.Dir, id))
			if code != ExitFailed {
				t.Fatalf("exit %d:\n%s%s", code, out, errOut)
			}
			if got := told(t, adir, id, n); !slices.Equal(got, []string{"needs you"}) {
				t.Errorf("after the delivery that failed the tracker was told %q", got)
			}
			last := requests(t, adir)[len(requests(t, adir))-1]
			if !strings.Contains(last.Comment, "not delivered: ygg run resume "+id) {
				t.Errorf("the comment is %q", last.Comment)
			}

			gitIn(t, dir, "branch", "-D", "ygg/"+id)
			n = len(requests(t, adir))
			code, out, errOut = runItem(t, "resume", id)
			if code != ExitDone || !strings.Contains(errOut, "ygg run report "+id+"\n") {
				t.Fatalf("the resume: exit %d:\n%s%s", code, out, errOut)
			}
			if got := requests(t, adir)[n:]; len(got) != 0 {
				t.Errorf("the resume asked the tracker: %v", got)
			}
			if down {
				setUpdate(t, adir, updateDown)
				if code, _, errOut = runItem(t, "report", id); code != ExitDone || !strings.Contains(errOut, "kept in") {
					t.Errorf("exit %d:\n%s", code, errOut)
				}
				setUpdate(t, adir, updateAns)
			}
			n = len(requests(t, adir))
			for range 2 {
				if code, _, errOut = runItem(t, "report", id); code != ExitDone {
					t.Errorf("the report: exit %d:\n%s", code, errOut)
				}
			}
			if got := told(t, adir, id, n); !slices.Equal(got, []string{"delivered"}) {
				t.Errorf("two reports told the tracker %q, want delivered once", got)
			}
			s, err := run.LoadState(run.Dir(place.Dir, id))
			if err != nil {
				t.Fatal(err)
			}
			if !down && !strings.HasPrefix(s.ItemSent, "delivered ") || s.ItemState != "in-review" {
				t.Errorf("the run says that it sent %q, and that the item is in %q", s.ItemSent, s.ItemState)
			}

		})
	}
}

// serial: sets HOME and YGG_HOME.
func TestAStartThatDoesNotEndWell(t *testing.T) {
	// start is ygg run of the toy graph with open in the place of what opens the sandbox, which is after the run has records.
	start := func(t *testing.T, open func(cancel func(), dir string) error) (work, dir string, code int, errOut string) {
		t.Helper()
		work = workFolder(t)
		dir, _ = leafProject(t, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var out, said bytes.Buffer
		c := &command{ctx: ctx, out: &out, err: &said, hooks: run.Hooks{NewSandbox: func(_ *run.SandboxSetup, d string) (gungnir.Sandbox, error) {
			return &sandboxfake.Sandbox{}, open(cancel, d)
		}}}
		code = c.runGroup([]string{"--project", dir, "--config", scriptedConfig(t, builtNow, sandboxExtra), "--graph", sandboxGraph(t)})
		return work, dir, code, said.String()
	}
	t.Run("refused after the copy", func(t *testing.T) {
		work, _, code, errOut := start(t, func(func(), string) error { return fmt.Errorf("no engine today") })
		if len(copyIDs(t, work)) != 0 || code != ExitRefused || !strings.Contains(errOut, "no engine today") {
			t.Errorf("exit %d, copies %v:\n%s", code, copyIDs(t, work), errOut)
		}
	})
	t.Run("interrupted before it began", func(t *testing.T) {
		work, _, code, errOut := start(t, func(cancel func(), _ string) error { cancel(); return context.Canceled })
		if len(copyIDs(t, work)) != 0 || code != ExitRefused || !strings.HasSuffix(errOut, "ygg: the run was interrupted before it began, and nothing is left of its copy\n") {
			t.Errorf("exit %d, copies %v:\n%s", code, copyIDs(t, work), errOut)
		}
	})
	t.Run("interrupted while it began", func(t *testing.T) {
		work, _, code, errOut := start(t, func(cancel func(), _ string) error { cancel(); return nil })
		place, id := onlyRun(t, work)
		if code != ExitFailed || !strings.Contains(errOut, "Run "+id+" failed: it was interrupted while it began\n") || !strings.Contains(errOut, "ygg run resume "+id+"\n") {
			t.Errorf("exit %d:\n%s", code, errOut)
		}
		if got := lineEvents(t, run.Dir(place.Dir, id)); got != "start" {
			t.Errorf("the index has %q", got)
		}
	})
	t.Run("its last write does not work", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root writes into any folder")
		}
		records := ""
		work, _, code, errOut := start(t, func(_ func(), d string) error {
			for records = d; ; records = filepath.Dir(records) {
				if _, err := os.Lstat(filepath.Join(records, "run.json")); err == nil {
					return os.Chmod(records, 0o500) //nolint:gosec // the owner must read it
				}
			}
		})
		t.Cleanup(func() { _ = os.Chmod(records, 0o700) }) //nolint:gosec // t.TempDir removes it
		place, id := onlyRun(t, work)
		if code != ExitFailed || !strings.Contains(errOut, "Run "+id+" failed: ") || !strings.Contains(errOut, "permission denied") {
			t.Errorf("exit %d:\n%s", code, errOut)
		}
		if got := lineEvents(t, run.Dir(place.Dir, id)); got != "start" {
			t.Errorf("the index has %q", got)
		}
	})
	t.Run("an item that is not ready", func(t *testing.T) {
		work := workFolder(t)
		dir, config := project(t, "script.yaml", "")
		adir := folderEntry(t, dir, config, updateAns)
		put(t, filepath.Join(adir, "ans-get"), strings.Replace(getAns(), `"todo"`, `"doing"`, 1))
		code, out, errOut := runItem(t, "start", "--project", dir, "--config", config, "--graph", toyRealm(t), "--item", "B-7")
		if code != ExitRefused || len(copyIDs(t, work)) != 0 || !strings.Contains(errOut, "not ready") {
			t.Errorf("exit %d, copies %v:\n%s%s", code, copyIDs(t, work), out, errOut)
		}
	})
}

// ygg bridge makes a project of its own, so its run needs no copy and no work folder.
//
// serial: sets HOME and YGG_HOME.
func TestTheBridgeMakesNoCopy(t *testing.T) {
	work := workFolder(t)
	c := quietCommand(t.Context())
	c.ownProject = true
	dir, config := project(t, "script.yaml", atOnce)
	if code := c.runStart([]string{"--project", dir, "--config", config, "--graph", toyRealm(t)}); code != ExitDone {
		t.Errorf("exit %d", code)
	}
	if id := runID(t, dir); id == "" || len(copyIDs(t, work)) != 0 {
		t.Errorf("run %q, copies %v", id, copyIDs(t, work))
	}
}
