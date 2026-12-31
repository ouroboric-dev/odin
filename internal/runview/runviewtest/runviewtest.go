// Package runviewtest makes runs for the tests of the run view (spec §6 of the watch slice of the graph editor). Each
// helper starts a run with the real engine and Odin's scripted agent, in a project of the test's own, takes it to
// where its comment says, and returns it closed: no process holds its lock. The runs use no network and no real agent.
// Only tests import this package. Each run takes under 10 s alone and without -race; a test builds each fixture
// once and shares it, rather than once for each subtest.
//
// Resumed kills a process: it runs the test binary again as a child, which init below turns into the run that is
// killed (see killedRun). No other helper starts a process of its own.
package runviewtest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// Fixture is a run made with the real engine and the scripted agent, in a project of the test's own.
type Fixture struct {
	Project string   // the project folder
	ID      string   // the run's id
	Dir     string   // the run's folder
	Walk    []string // the ids of run.Setup.NodesFor at the run's last state, in order
}

var ctx = context.Background()

// Gate is the toy graph, step by step, stopped at its first approval point, design-gate.
func Gate(t testing.TB) Fixture {
	t.Helper()
	r, out := startToy(t, "mode: step-by-step\n", "script.yaml")
	wantStop(t, r, out, "design-gate")
	return closed(t, r)
}

// Done is the toy graph, step by step, with spec-gate rejected once and every approval point approved, to the end.
func Done(t testing.TB) Fixture {
	t.Helper()
	r, out := startToy(t, "mode: step-by-step\n", "script.yaml")
	rejected := false
	for stops := 0; out.Status == run.StatusStopped; stops++ {
		if stops > 10 {
			t.Fatalf("run %s: more than 10 stops", r.State.ID)
		}
		reason := ""
		if r.State.Pending == "spec-gate" && !rejected {
			reason, rejected = "Name the users.", true
		}
		r, out = decide(t, r, reason)
	}
	if out.Status != run.StatusDone || !rejected {
		t.Fatalf("run %s: %+v, spec-gate rejected %t; want the run done after one rejection of spec-gate", r.State.ID, out, rejected)
	}
	return closed(t, r)
}

// Loop is the toy loop graph, step by step: its spec reviewer raises a blocker in attempt 1, the loop passes in
// attempt 2, and the run stops at feature-gate.
func Loop(t testing.TB) Fixture {
	t.Helper()
	project := treetest.Project(t)
	cfg := config(t, "mode: step-by-step\n"+roles(own("loop-script.yaml"), "implementer", "reviewer"))
	r := start(t, run.Options{Project: project, Config: cfg, Graph: odinTestdata("toy-loop"), Brief: brief(t, "Write build.txt.\n")})
	out := advance(t, r)
	wantStop(t, r, out, "feature-gate")
	return closed(t, r)
}

// Tasks is the toy realms' graph, realms/midgard-toy with realms-scripts/gallery.yaml, step by step, stopped at the
// feature gate of the second task: one task is done, one is doing, and the other two are to do.
func Tasks(t testing.TB) Fixture {
	t.Helper()
	project := treetest.Project(t)
	realms := odinTestdata("realms")
	cfg := config(t, "mode: step-by-step\n"+roles(odinTestdata("realms-scripts", "gallery.yaml"), "planner", "implementer")+
		"realms:\n  dir: "+realms+"\ngraphs:\n  dir: "+realms+"\n")
	r := start(t, run.Options{Project: project, Config: cfg, Graph: "midgard-toy", Brief: brief(t, "Build the toy product.\n")})
	out := advance(t, r)
	for stops, features := 1, 0; ; stops++ {
		if out.Status != run.StatusStopped || stops > 10 {
			r.Close()
			t.Fatalf("run %s: %+v after %d stops; want a stop at the second task's feature gate", r.State.ID, out, stops)
		}
		if strings.HasSuffix(r.State.Pending, "-feature-gate") {
			if features++; features == 2 {
				break
			}
		}
		r, out = decide(t, r, "")
	}
	return closed(t, r)
}

// Fanout is a run of the pack testdata/fanout: a spec, an outline and its recipes, a fanout of three screens with
// parallel: 2 and render: skip, then the UI gate, at which it stops. Its spec names a leaf of a UI realm, and it has
// a design input, odin's testdata/design-input. The documents its script answers are the files of testdata/fanout,
// each checked against its contract before the run starts. The first two screen sessions are held until both have
// started, so the ledger shows them side by side whatever the scheduler does.
func Fanout(t testing.TB) Fixture {
	t.Helper()
	script, err := fanoutScript(fanoutDir())
	if err != nil {
		t.Fatal(err)
	}
	store := t.TempDir()
	writeRealm(t, store, "midgard-react", "0.1.0", "web.txt", true)
	writeRealm(t, store, "helheim-go", "0.2.0", "api.txt", false)
	scriptPath := filepath.Join(t.TempDir(), "script.yaml")
	write(t, scriptPath, script)
	cfg := config(t, "mode: key-points\n"+roles(scriptPath, "planner")+"realms:\n  dir: "+store+"\n")
	// The pack is its own files, in a folder of the test's own: a pack in a repo is hashed by what is committed there.
	pack := filepath.Join(t.TempDir(), "fanout")
	for _, f := range []string{"pack.yaml", "graph.yaml", "prompts/u.md"} {
		b, err := os.ReadFile(filepath.Join(fanoutDir(), filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(pack, filepath.FromSlash(f)), string(b))
	}
	r := start(t, run.Options{Project: treetest.Project(t), Config: cfg, Graph: pack, Design: odinTestdata("design-input")})
	setAgent(r, "planner", &together{Agent: agentOf(r, "planner"), want: 2, all: make(chan struct{})})
	out := advance(t, r)
	wantStop(t, r, out, "ui-gate")
	return closed(t, r)
}

// Resumed is the toy graph with script-hang.yaml, unattended with design: auto: its process is killed in build's
// first session, so the ledger ends at that session's node_started; the run is then opened again, resumed and
// advanced to the end.
func Resumed(t testing.TB) Fixture {
	t.Helper()
	project := treetest.Project(t)
	cfg := config(t, "mode: unattended\ngates: { design: auto }\n"+roles(odinTestdata("toy", "script-hang.yaml"), "planner", "implementer"))
	spec, err := json.Marshal(killSpec{Project: project, Config: cfg, Graph: odinTestdata("toy")})
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithTimeout(ctx, time.Minute) // a bound in case the child never reaches build; no wait of its own
	defer cancel()
	cmd := exec.CommandContext(cctx, exe, "-test.run=^$") // init ends the child first; the flag runs no test if it did not
	cmd.Env = append(os.Environ(), killEnv+"="+string(spec))
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err = cmd.Run()
	killed := false
	if ps := cmd.ProcessState; ps != nil {
		ws, ok := ps.Sys().(syscall.WaitStatus)
		killed = ok && ws.Signaled() && ws.Signal() == syscall.SIGKILL
	}
	if !killed || cctx.Err() != nil {
		t.Fatalf("the child that runs the toy graph was to be killed in build's first session: %v\n%s", err, output.String())
	}
	entries, err := os.ReadDir(filepath.Join(project, ".factory", "runs"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("want the one run of the killed child, got %v, %v", entries, err)
	}
	r, err := run.Open(ctx, project, entries[0].Name(), "")
	if err != nil {
		t.Fatal(err)
	}
	if r.State.Status != run.StatusRunning {
		r.Close()
		t.Fatalf("run %s is %s after the kill, want running", r.State.ID, r.State.Status)
	}
	// What ygg run resume does with a run that was not stopped at a gate.
	if err := r.Resumed(strings.Join(r.Saved, "; ")); err != nil {
		r.Close()
		t.Fatal(err)
	}
	if out := advance(t, r); out.Status != run.StatusDone {
		r.Close()
		t.Fatalf("run %s: Advance() after the resume = %+v; want done", r.State.ID, out)
	}
	return closed(t, r)
}

// Cut copies run.json, ledger.jsonl and gates/ of f into a new project, keeps the ledger's first n lines, and saves
// run.json with the status running through State.Save. No process holds the copy's lock.
func Cut(t testing.TB, f Fixture, n int) Fixture {
	t.Helper()
	project := t.TempDir()
	dir := run.Dir(project, f.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(f.Dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(b), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if n < 1 || n > len(lines) {
		t.Fatalf("Cut(%d): the ledger of run %s has %d lines", n, f.ID, len(lines))
	}
	write(t, filepath.Join(dir, "ledger.jsonl"), strings.Join(lines[:n], ""))
	if _, err := os.Stat(filepath.Join(f.Dir, "gates")); err == nil {
		if err := os.CopyFS(filepath.Join(dir, "gates"), os.DirFS(filepath.Join(f.Dir, "gates"))); err != nil {
			t.Fatal(err)
		}
	}
	s, err := run.LoadState(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Status = run.StatusRunning
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	return Fixture{Project: project, ID: f.ID, Dir: dir, Walk: slices.Clone(f.Walk)}
}

// startToy starts the toy graph with the config's lines head and the toy's script, and advances it to its first stop.
func startToy(t testing.TB, head, script string) (*run.Run, engine.Outcome) {
	t.Helper()
	cfg := config(t, head+roles(odinTestdata("toy", script), "planner", "implementer"))
	r := start(t, run.Options{Project: treetest.Project(t), Config: cfg, Graph: odinTestdata("toy")})
	return r, advance(t, r)
}

// start starts a run of o.
func start(t testing.TB, o run.Options) *run.Run {
	t.Helper()
	r, err := run.Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// advance advances r as the command does, and closes it on an error of Odin's own. Every helper advances through it.
// The call has a minute: a session that hangs (script-hang.yaml's first build step) then fails the run, and the test,
// instead of holding the test binary until its own timeout.
func advance(t testing.TB, r *run.Run) engine.Outcome {
	t.Helper()
	actx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := engine.Advance(actx, r)
	if err != nil {
		r.Close()
		t.Fatalf("run %s: Advance() = %v", r.State.ID, err)
	}
	return out
}

// wantStop closes r and stops the test unless out is a stop at gate.
func wantStop(t testing.TB, r *run.Run, out engine.Outcome, gate string) {
	t.Helper()
	if out.Status != run.StatusStopped || out.Gate != gate || r.State.Pending != gate {
		r.Close()
		t.Fatalf("run %s: %+v, pending %q; want a stop at %s", r.State.ID, out, r.State.Pending, gate)
	}
}

// decide does what ygg run approve and ygg run reject do at the gate r waits at: it closes r and opens the run again, approves
// the gate with no decision, or rejects it for reason when reason is not "", and advances the run. It returns the run,
// open, and where it stopped.
func decide(t testing.TB, r *run.Run, reason string) (*run.Run, engine.Outcome) {
	t.Helper()
	project, id, gate := r.Project, r.State.ID, r.State.Pending
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := run.Open(ctx, project, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if reason == "" {
		err = engine.Approve(ctx, r, gate, schema.Decisions{})
	} else {
		err = engine.Reject(ctx, r, gate, engine.Reason(reason))
	}
	if err != nil {
		r.Close()
		t.Fatalf("run %s at %s: %v", id, gate, err)
	}
	return r, advance(t, r)
}

// closed closes r and returns its fixture.
func closed(t testing.TB, r *run.Run) Fixture {
	t.Helper()
	nodes, err := r.Setup.NodesFor(r.State)
	if err != nil {
		r.Close()
		t.Fatal(err)
	}
	f := Fixture{Project: r.Project, ID: r.State.ID, Dir: r.Dir}
	for _, n := range nodes {
		f.Walk = append(f.Walk, n.ID)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return f
}

// config writes a factory.yaml in a folder of the test's own: body, then a budget with a spend journal of the
// test's own, so what one test spends never counts against another's day.
func config(t testing.TB, body string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "factory.yaml")
	write(t, p, body+"budget:\n  per_run: { tokens: 1000000, turns: 1000 }\n  per_day: { tokens: 2000000, turns: 2000 }\n"+
		"  journal: "+filepath.Join(dir, "spend")+"\n")
	return p
}

// roles is a roles: section whose roles all play script with the scripted agent.
func roles(script string, names ...string) string {
	s := "roles:\n"
	for _, n := range names {
		s += "  " + n + ": { agent: scripted, model: none, options: { script: " + script + " } }\n"
	}
	return s
}

// brief writes text as a brief in a folder of the test's own and returns its path.
func brief(t testing.TB, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "brief.md")
	write(t, p, text)
	return p
}

func write(t testing.TB, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// here is the folder of this file, so a test of any package finds the packs, whatever its working folder.
func here() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("runviewtest: no caller information to find the testdata")
	}
	return filepath.Dir(file)
}

// odinTestdata is a path in the testdata folder of the odin module.
func odinTestdata(parts ...string) string {
	return filepath.Join(append([]string{here(), "..", "..", "..", "testdata"}, parts...)...)
}

// own is a path in this package's testdata folder.
func own(parts ...string) string {
	return filepath.Join(append([]string{here(), "testdata"}, parts...)...)
}

func fanoutDir() string { return own("fanout") }

// writeRealm writes a realm into the realm store with a leaf recipe whose check finds file, as the engine's tests
// write galleryRealms; ui says its leaf has a user interface.
func writeRealm(t testing.TB, store, name, version, file string, ui bool) {
	t.Helper()
	leaf := "leaf:\n"
	if ui {
		leaf += "  ui: true\n"
	}
	dir := filepath.Join(store, name)
	for f, body := range map[string]string{
		"pack.yaml": "name: " + name + "\nversion: " + version + "\nchecks:\n  unit: [sh, -c, \"test -f " + file + "\"]\n" + leaf +
			"  description: the " + name + " leaf\n  template: templates/leaf\n  first_commit: [LICENSE]\n  implementer: prompts/implementer.md\n  checks: [unit]\n",
		"templates/leaf/LICENSE":              "licence\n",
		"templates/leaf/AGENTS.md":            "rules of " + name + "\n",
		"templates/leaf/docs/architecture.md": "# " + name + "\n",
		"prompts/implementer.md":              "Build the task.\n",
	} {
		write(t, filepath.Join(dir, filepath.FromSlash(f)), body)
	}
}

// placeholder is a document of the fanout's folder in its script: '@{file}', the file's path from the folder.
var placeholder = regexp.MustCompile(`'@\{([^}]+)\}'`)

// contractOf is the contract a document of the fanout's folder is held to, by its path from the folder.
func contractOf(name string) (schema.Contract, bool) {
	switch {
	case name == "spec.json":
		return schema.ContractSpec, true
	case name == "outline.json":
		return schema.ContractUIOutline, true
	case name == "recipes.json":
		return schema.ContractUIRecipes, true
	case strings.HasPrefix(name, "screens/") && strings.HasSuffix(name, ".json"):
		return schema.ContractUIScreen, true
	}
	return "", false
}

// fanoutScript reads the script of the fanout folder dir and writes into it each document it names, checked against
// its contract and on one line. A document that is missing, or not valid, is named with its contract.
func fanoutScript(dir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, "script.yaml"))
	if err != nil {
		return "", err
	}
	var errs []error
	script := placeholder.ReplaceAllStringFunc(string(b), func(m string) string {
		name := placeholder.FindStringSubmatch(m)[1]
		c, ok := contractOf(name)
		if !ok {
			errs = append(errs, fmt.Errorf("testdata/fanout/%s: no contract is known for this document", name))
			return m
		}
		raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			errs = append(errs, fmt.Errorf("testdata/fanout/%s: %w", name, err))
			return m
		}
		if err := schema.Validate(c, raw); err != nil {
			errs = append(errs, fmt.Errorf("testdata/fanout/%s is not a valid %s: %w", name, c, err))
			return m
		}
		var one bytes.Buffer
		if err := json.Compact(&one, raw); err != nil {
			errs = append(errs, fmt.Errorf("testdata/fanout/%s: %w", name, err))
			return m
		}
		return "'" + strings.ReplaceAll(one.String(), "'", "''") + "'"
	})
	return script, errors.Join(errs...)
}

// together holds the first want screen sessions of a fanout in their agent until all of them have started, so their
// node_started lines come before any of their ends. A session that waits alone for 10 s fails, as a fanout that does
// not run its sessions side by side should.
type together struct {
	gungnir.Agent
	want    int
	mu      sync.Mutex
	arrived int
	all     chan struct{}
}

func (g *together) Run(ctx context.Context, task gungnir.Task) (gungnir.Result, error) {
	if strings.HasPrefix(task.Node, "ui-screen-") {
		g.mu.Lock()
		g.arrived++
		n := g.arrived
		if n == g.want {
			close(g.all)
		}
		g.mu.Unlock()
		if n <= g.want {
			timer := time.NewTimer(10 * time.Second)
			defer timer.Stop()
			select {
			case <-g.all:
			case <-ctx.Done():
				return gungnir.Result{}, ctx.Err()
			case <-timer.C:
				return gungnir.Result{}, fmt.Errorf("runviewtest: the session %s ran alone; the fanout runs no two sessions side by side", task.Node)
			}
		}
	}
	return g.Agent.Run(ctx, task)
}

// killEnv, set in the environment of a test binary, makes it the child of Resumed: the run in killSpec, killed in
// build's first session.
const killEnv = "RUNVIEWTEST_KILLED_RUN"

// killSpec is the run the child starts.
type killSpec struct{ Project, Config, Graph string }

func init() {
	if spec := os.Getenv(killEnv); spec != "" {
		os.Exit(killedRun(spec))
	}
}

// agentOf is the adapter of the first step of role, and setAgent gives every step of role the adapter a.
func agentOf(r *run.Run, role string) gungnir.Agent {
	for _, st := range r.Setup.Steps {
		if st.Role == role {
			return r.Setup.Agents[st.Name]
		}
	}
	return nil
}

func setAgent(r *run.Run, role string, a gungnir.Agent) {
	for _, st := range r.Setup.Steps {
		if st.Role == role {
			r.Setup.Agents[st.Name] = a
		}
	}
}

// killedRun starts the run of spec and advances it, with build's implementer replaced by one that kills this process
// when build's first session starts: the run's lines end at that session's node_started, as a process killed there
// leaves them. It returns only when the run was not killed.
func killedRun(spec string) int {
	var k killSpec
	if err := json.Unmarshal([]byte(spec), &k); err != nil {
		fmt.Fprintf(os.Stderr, "runviewtest: %s: %v\n", killEnv, err)
		return 2
	}
	r, err := run.Start(ctx, run.Options{Project: k.Project, Config: k.Config, Graph: k.Graph})
	if err != nil {
		fmt.Fprintf(os.Stderr, "runviewtest: %v\n", err)
		return 2
	}
	setAgent(r, "implementer", killer{agentOf(r, "implementer")})
	out, err := engine.Advance(ctx, r)
	fmt.Fprintf(os.Stderr, "runviewtest: the run was not killed in build's first session: %+v, %v\n", out, err)
	return 2
}

// killer kills its process when build's first session starts.
type killer struct{ gungnir.Agent }

func (k killer) Run(ctx context.Context, task gungnir.Task) (gungnir.Result, error) {
	if task.Node == "build" && task.Attempt == 1 {
		err := syscall.Kill(os.Getpid(), syscall.SIGKILL)
		return gungnir.Result{}, fmt.Errorf("runviewtest: the process outlived its own SIGKILL: %v", err)
	}
	return k.Agent.Run(ctx, task)
}
