package run

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/skills"
	"github.com/ouroboric-dev/gungnir/schema"
)

// inFlow is a run of the library graph flow/toy that waits, with the libraries and the config that a test then changes.
type inFlow struct{ project, id, config, flow, parts, start string }

func flowRun(t *testing.T, more func(o *Options)) inFlow {
	t.Helper()
	k := inFlow{project: libraryProject(t)}
	k.flow, k.parts = libraryPair(t)
	k.config = libraryConfig(t, k.flow, k.parts)
	o := Options{Project: k.project, Config: k.config, Graph: "flow/toy", Set: []string{"turns=6", "limit=20m"}}
	if more != nil {
		more(&o)
	}
	k.start = lgit(t, k.project, "rev-parse", "HEAD")
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}
	k.id = r.State.ID
	r.Close()
	return k
}

// operator is the project of a person, from which a run in a copy was made: it pins nothing yet.
func (k inFlow) operator(t *testing.T) string { t.Helper(); return libraryProject(t) }

// from is what copy.json has of a run that was made from project; "" is a run in place.
func (k inFlow) from(t *testing.T, project string) Operator {
	t.Helper()
	return madeFrom(t, project, k.start)
}

func madeFrom(t *testing.T, project, start string) Operator {
	t.Helper()
	if project == "" {
		return Operator{}
	}
	return Operator{Project: project, Start: start, Branch: lgit(t, project, "branch", "--show-current")}
}

func (k inFlow) graph(t *testing.T, was, now string) {
	t.Helper()
	edit(t, filepath.Join(k.flow, "graphs/toy/graph.yaml"), was, now)
	lgit(t, k.flow, "commit", "-q", "-am", "the graph moves on")
}

func (k inFlow) open(t *testing.T, opts ...OpenOption) ([]string, error) {
	t.Helper()
	r, err := Open(ctx, k.project, k.id, "", opts...)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return r.Moved, nil
}

// wants opens the run of k in a copy of operator, and wants the line, or the refusal with the way out; "" is neither. The status says the same.
func (k inFlow) wants(t *testing.T, operator, line, refusal string) error {
	t.Helper()
	return k.wantsOf(t, k.from(t, operator), line, refusal)
}

func (k inFlow) wantsOf(t *testing.T, operator Operator, line, refusal string) error {
	t.Helper()
	lines, err := k.open(t, WithOperator(operator))
	switch got := strings.Join(lines, "\n"); {
	case refusal == "" && err != nil:
		t.Errorf("Open() = %v", err)
	case refusal == "" && (line == "" && got != "" || !strings.Contains(got, line)):
		t.Errorf("the run says %q, want %q", got, line)
	case refusal != "" && (err == nil || !strings.Contains(err.Error(), refusal) || !strings.Contains(err.Error(), "until the run is done") || !strings.HasSuffix(err.Error(), ". Then answer the stop again; or start a new run")):
		t.Errorf("Open() = %v, want a refusal that says %q, and the way out", err, refusal)
	}
	s, lerr := LoadState(Dir(k.project, k.id))
	if lerr != nil {
		t.Fatal(lerr)
	}
	read, rerr := MovedToRead(ctx, Dir(k.project, k.id), operator, s)
	if strings.Join(read, "\n") != strings.Join(lines, "\n") || (rerr == nil) != (err == nil) || err != nil && rerr.Error() != err.Error() {
		t.Errorf("the status says %q, %v; the run says %q, %v", read, rerr, lines, err)
	}
	return err
}

const goesOnWithFlow = " goes on with the graph flow/toy, with which it began. It changed since, and a new run takes that."

// A library graph is compared with the one that a new run would take: whatever is new or other there stops the run, but for the words, the
// limits and a stage that is gone, which are said.
func TestTheStagesOfALibraryGraph(t *testing.T) {
	t.Parallel()
	const check, featureGate = "  - { id: check,", "  - { id: feature-gate, kind: gate, gate: feature }\n"
	const grep = "  - { id: check, kind: exec, run: [grep, -q, done, build.txt], repo: repos/app }\n"
	const landing = "  - { id: merge-gate, kind: gate, gate: merge }\n  - { id: merge, kind: merge, repo: repos/app, checks: [unit] }\n"
	guards := "the graph flow/toy changed since the run started, in what guards: "
	for name, c := range map[string]struct{ was, now, line, refusal string }{
		"nothing changed":    {},
		"a comment":          {was: "name: toy\n", now: "name: toy # x\n", line: goesOnWithFlow},
		"its version":        {was: "version: 1.0.0", now: "version: 1.1.0", line: goesOnWithFlow},
		"the turns by --set": {was: "default: 5", now: "default: 2", line: goesOnWithFlow},
		"the turns":          {was: "max: 9, sets: build.turns }", now: "max: 9, sets: build.turns }\n  more: { kind: count, default: 7, min: 1, max: 9, sets: design.max_turns }", line: goesOnWithFlow},
		"one more approval point": {was: check, now: "  - { id: more-gate, kind: gate, gate: feature }\n" + check,
			refusal: guards + "the stage more-gate is new ("},
		"one of another kind":           {was: "gate: feature }", now: "gate: pointer }", refusal: guards + "the stage feature-gate: gate (was feature, is pointer) ("},
		"one less":                      {was: featureGate, line: goesOnWithFlow},
		"one that comes later":          {was: featureGate + landing, now: landing + featureGate, refusal: guards + "the stage merge-gate comes before feature-gate now ("},
		"one that comes earlier":        {was: grep + featureGate, now: featureGate + grep, refusal: guards + "the stage feature-gate comes before check now ("},
		"a check":                       {was: "[grep, -q, done, build.txt]", now: "[grep, -c, done, build.txt]", refusal: guards + "the stage check: run ("},
		"one more check":                {was: check, now: "  - { id: more, kind: exec, run: [grep, -q, done, build.txt], repo: repos/app }\n" + check, refusal: guards + "the stage more is new ("},
		"the checks of a merge":         {was: "id: merge, kind: merge, repo: repos/app, checks: [unit]", now: "id: merge, kind: merge, repo: repos/app, checks: [unit, e2e]", refusal: guards + "the stage merge: checks ("},
		"the checks of a move":          {was: "acceptance: [e2e]", now: "acceptance: [e2e, unit]", refusal: guards + "the stage pointer: acceptance ("},
		"when they run again":           {was: "checks: [unit] }", now: "checks: [unit], recheck: changed }", refusal: guards + "the stage merge: recheck (was none, is changed) ("},
		"a stage that may write":        {was: "prompt: prompts/design.md,", now: "prompt: prompts/design.md, read_only: true,", refusal: guards + "the stage design: read_only (was false, is true) ("},
		"a design input":                {was: "serves: [toy]", now: "serves: [toy]\ndesign_input: true", refusal: guards + "design_input (was false, is true) ("},
		"a graph that does not resolve": {was: "step: parts/build", now: "step: parts/none", refusal: "the graph flow/toy can't be made from its libraries now, so nobody can tell what guards a new run would have"},
		"a parameter that is gone":      {was: "  limit: { kind: duration, default: 30m, sets: build.limit }\n", refusal: "--set limit"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := flowRun(t, nil)
			if c.was != "" {
				k.graph(t, c.was, c.now)
			}
			k.wants(t, k.operator(t), c.line, c.refusal)
		})
	}
}

// The way out of a refusal is a command: at the HEAD of a library that the operator's project does not pin, and at its pin.
func TestALibraryIsPutBackWithThePrintedCommand(t *testing.T) {
	t.Parallel()
	const check = "  - { id: check,"
	command := func(t *testing.T, err error) string {
		t.Helper()
		if err == nil {
			t.Fatal("the run goes on without an approval point")
		}
		_, rest, _ := strings.Cut(err.Error(), "Put it back until the run is done: ")
		command, _, ok := strings.Cut(rest, ". Then answer the stop again")
		if !ok {
			t.Fatalf("no command in %v", err)
		}
		return command
	}
	t.Run("at its HEAD", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil)
		operator := k.operator(t)
		k.graph(t, check, "  - { id: more-gate, kind: gate, gate: feature }\n"+check)
		run := command(t, k.wants(t, operator, "", "more-gate"))
		if out, err := exec.Command("sh", "-c", run).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", run, err, out)
		}
		k.wants(t, operator, "", "")
	})
	t.Run("at a pin", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil) // in place: it pinned the libraries in the project
		old := lgit(t, k.flow, "rev-parse", "HEAD")
		k.graph(t, check, "  - { id: more-gate, kind: gate, gate: feature }\n"+check)
		k.wants(t, "", "", "") // a new run takes the pin
		if _, err := PinLibrary(ctx, k.project, k.config, "flow", ""); err != nil {
			t.Fatal(err)
		}
		run := command(t, k.wants(t, "", "", "more-gate"))
		if want := "ygg library pin flow " + old + " --project " + k.project + " --config " + k.config; run != want {
			t.Errorf("the command is %q, want %q", run, want)
		}
		if _, err := PinLibrary(ctx, k.project, k.config, "flow", old); err != nil {
			t.Fatal(err)
		}
		k.wants(t, "", "", "")
	})
}

// A new run that would take another library, or none, stops the run.
func TestALibraryThatIsNotTheOne(t *testing.T) {
	t.Parallel()
	t.Run("the config names none", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil)
		edit(t, k.config, "  flow: { dir: "+k.flow+" }\n", "")
		k.wants(t, k.operator(t), "", "the graph flow/toy needs the library flow, and the config "+k.config+" names none of that name now")
	})
	t.Run("the config names another", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil)
		other := filepath.Join(t.TempDir(), "flow")
		flowFiles(t, other, "3")
		lgit(t, other, "init", "-q")
		lgit(t, other, "add", "-A")
		lgit(t, other, "commit", "-q", "-m", "another library")
		edit(t, k.config, k.flow, other)
		k.wants(t, k.operator(t), "", "the library flow that the config "+k.config+" names now ("+other+") is another one: it does not have the commit ")
	})
	t.Run("its folder is gone", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil)
		if err := os.Rename(k.flow, k.flow+"-gone"); err != nil {
			t.Fatal(err)
		}
		k.wants(t, k.operator(t), "", "can't be made from its libraries now")
	})
	t.Run("the project pins a graph pack", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil)
		operator := k.operator(t)
		file := filepath.Join(operator, schema.UmbrellaFile)
		if err := os.WriteFile(file, append(mustRead(t, file), "graph: toy\ngraph_version: 0.3.0\n"...), 0o644); err != nil {
			t.Fatal(err)
		}
		lgit(t, operator, "add", "-A")
		k.wants(t, operator, "", "") // a new run starts from the last commit, and not from what is staged
		lgit(t, operator, "commit", "-q", "-m", "pin")
		k.wants(t, operator, "", "what the project pins changed since the run started, in what guards: graph (was none, is toy) ("+file+")")
	})
}

// A run in place reads its pins itself at each open, and the status says why it refuses.
func TestAGraphPackThatARunInPlacePins(t *testing.T) {
	t.Parallel()
	k := flowRun(t, nil)
	file := filepath.Join(k.project, schema.UmbrellaFile)
	edit(t, file, "libraries:", "graph: toy\ngraph_version: 0.3.0\nmore:")
	if err := os.WriteFile(file, []byte(strings.Split(string(mustRead(t, file)), "more:")[0]), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := LoadState(Dir(k.project, k.id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MovedToRead(ctx, Dir(k.project, k.id), Operator{}, s); err == nil || !strings.Contains(err.Error(), "the project pins the graph toy 0.3.0") {
		t.Errorf("the status says %v", err)
	}
	if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), "the project pins the graph toy 0.3.0") {
		t.Errorf("Open() = %v", err)
	}
}

// A graph from a folder that was given with --library is compared with that folder.
func TestALocalLibraryIsComparedWithItsFolder(t *testing.T) {
	t.Parallel()
	local := filepath.Join(t.TempDir(), "flow-copy")
	flowFiles(t, local, "8")
	k := flowRun(t, func(o *Options) { o.Libraries = map[string]string{"flow": local} })
	k.graph(t, "gate: feature }", "gate: pointer }") // the config's library, which the run does not have
	k.wants(t, k.operator(t), "", "")
	edit(t, filepath.Join(local, "graphs/toy/graph.yaml"), "gate: feature }", "gate: pointer }")
	k.wants(t, k.operator(t), "", "the stage feature-gate: gate (was feature, is pointer)")

	dir := Dir(k.project, k.id)
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.LocalLibraries = nil // as an older ygg left it
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	k.wants(t, k.operator(t), "It came from a folder that the run did not record (--library), so nobody can tell whether it changed.", "")
}

// What a new run would take is in the folders that the config names now.
func TestARealmIsComparedWhereTheConfigNamesItNow(t *testing.T) {
	t.Parallel()
	moves := func(t *testing.T, change func(realm string)) (keeper, string) {
		t.Helper()
		k := keepingRun(t)
		store := filepath.Join(t.TempDir(), "store")
		if err := os.CopyFS(store, os.DirFS(filepath.Dir(k.realm))); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(store, "helheim-go", "run.sh"), 0o755); err != nil {
			t.Fatal(err)
		}
		change(filepath.Join(store, "helheim-go"))
		s, err := LoadState(k.dir)
		if err != nil {
			t.Fatal(err)
		}
		edit(t, s.ConfigPath, filepath.Dir(k.realm), store)
		return k, s.ConfigPath
	}
	t.Run("the same", func(t *testing.T) {
		t.Parallel()
		k, _ := moves(t, func(string) {})
		if r, err := k.open(t); err != nil || len(r.Moved) != 0 {
			t.Errorf("Open() = %v", err)
		}
	})
	t.Run("another check", func(t *testing.T) {
		t.Parallel()
		k, config := moves(t, func(realm string) { edit(t, filepath.Join(realm, "pack.yaml"), "-q, done", "-c, done") })
		want := "The run took it from " + k.realm + ": have the config " + config + " name that folder again until the run is done. Then answer the stop again"
		if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), "in what guards: checks.unit (") || !strings.Contains(err.Error(), want) {
			t.Errorf("Open() = %v, want %q", err, want)
		}
	})
	t.Run("none of that name", func(t *testing.T) {
		t.Parallel()
		k, config := moves(t, func(realm string) {
			if err := os.RemoveAll(realm); err != nil {
				t.Fatal(err)
			}
		})
		want := "Run " + k.id + " goes on with the realm helheim-go 0.2.0, with which it began. The config " + config + " does not name it any more, so it was compared in the folder that the run took it from, " + k.realm + "."
		r, err := k.open(t)
		if err != nil || strings.Join(r.Moved, "\n") != want {
			t.Fatalf("Open() = %v, want the line %q", err, want)
		}
		r.Close()
		edit(t, filepath.Join(k.realm, "pack.yaml"), "-q, done", "-c, done")
		if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), "in what guards: checks.unit (") {
			t.Errorf("Open() = %v, want the refusal of the folder that the run took it from", err)
		}
	})
}

// A plain graph that was named is looked for by its name, and one that was given as a folder is that folder.
func TestAPlainGraphIsComparedWhereTheConfigNamesItNow(t *testing.T) {
	t.Parallel()
	for name, named := range map[string]bool{"by name": true, "as a folder": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			flow, parts := libraryPair(t)
			config := libraryConfig(t, flow, parts)
			cfg, _, err := readFactory(config)
			if err != nil {
				t.Fatal(err)
			}
			graph := "toy"
			if !named {
				graph = filepath.Join(cfg.Graphs.Dir, "toy")
			}
			project := libraryProject(t)
			r, err := Start(ctx, Options{Project: project, Config: config, Graph: graph})
			if err != nil {
				t.Fatal(err)
			}
			id := r.State.ID
			r.Close()
			store := filepath.Join(t.TempDir(), "store")
			if err := os.CopyFS(store, os.DirFS(cfg.Graphs.Dir)); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(store, "toy", "graph.yaml")
			edit(t, file, "[test, -s, plan.md]", "[test, -f, plan.md]")
			edit(t, config, "graphs:\n  dir: "+cfg.Graphs.Dir, "graphs:\n  dir: "+store)
			_, err = Open(ctx, project, id, "")
			if named != (err != nil && strings.Contains(err.Error(), "the stage dor: run")) {
				t.Errorf("Open() = %v", err)
			}
		})
	}
}

func newRunOf(t *testing.T, s *State) newRun {
	t.Helper()
	cfg, _, err := readFactory(s.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	return newRun{cfg: cfg, config: s.ConfigPath, libs: func() (skills.Libraries, error) { return openLibraries(cfg) }}
}

// A skill guards nothing, so skill libraries that can't be opened are said, and stop nothing.
func TestSkillLibrariesThatCannotBeOpened(t *testing.T) {
	t.Parallel()
	k := keepingRun(t)
	s, err := LoadState(k.dir)
	if err != nil {
		t.Fatal(err)
	}
	n := newRunOf(t, s)
	n.libs = func() (skills.Libraries, error) { return skills.Libraries{}, errors.New("no such folder") }
	want := "Run " + k.id + " goes on with the skill house-style, with which it began. Whether it changed since can't be read now: no such folder"
	if lines, err := moved(ctx, k.dir, s, n); err != nil || strings.Join(lines, "\n") != want {
		t.Errorf("moved() = %q, %v; want %q", lines, err, want)
	}
}

// When the pin of a realm moved too, the run says what it keeps, what the project pins, and the way out.
func TestAPinThatMovedToo(t *testing.T) {
	t.Parallel()
	k := keepingRun(t)
	edit(t, filepath.Join(k.realm, "pack.yaml"), "version: 0.2.0", "version: 0.3.0")
	file := filepath.Join(k.project, schema.UmbrellaFile)
	edit(t, file, "0.2.0", "0.3.0")
	want := "this run keeps helheim-go 0.2.0, which it took from " + k.realm + ", and the project now pins 0.3.0 for repos/api (" + file + "). Pin 0.2.0 there again until the run is done. Then answer the stop again; or start a new run"
	if _, err := k.open(t); err == nil || err.Error() != want {
		t.Errorf("Open() = %v\nwant %s", err, want)
	}
	edit(t, file, "0.3.0", "0.2.0")
	if r, err := k.open(t); err != nil || !strings.Contains(strings.Join(r.Moved, "\n"), "It is 0.3.0 now") {
		t.Errorf("Open() with the pin back = %v", err)
	}
}
