package runclean

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/runindex"
)

// A running run is refused at every level, with the command that shows it (acceptance 1); a run whose lock cannot
// be read and that says running is refused too.
func TestRunningIsRefused(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	for _, lvl := range levels {
		probe := newProbe()
		probe.running[a.Dir] = true
		d := one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: lvl}, probe)
		refused(t, d, "running", "wait for it to end or stop its process", "ygg view status "+idA+" --project "+project)
		probe.running[a.Dir], probe.unknown[a.Dir] = true, true
		refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: lvl}, probe), "cannot be read", "ygg view status "+idA)
	}
	probe := newProbe()
	probe.running[a.Dir] = true
	p, err := Make([]runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, probe)
	if err != nil || !p.Blocked() {
		t.Errorf("a plan with a refusal: blocked %v, %v; want blocked", p.Blocked(), err)
	}
	if p, _ := Make([]runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run, SkipRefused: true}, probe); p.Blocked() {
		t.Error("SkipRefused: still blocked")
	}
}

// A landed commit that no pull request holds refuses levels run and clone, not forget (acceptance 2).
func TestUnpushedIsRefusedAtRunAndClone(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	probe := newProbe()
	probe.landed[a.Dir] = []Landed{{Leaf: "repos/app", Commit: commit1}}
	ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Forget}, probe))
	for _, lvl := range []Level{Run, Clone} {
		refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: lvl}, probe), commit1, "repos/app", "--discard-unpushed")
	}
	// What cannot be told is refused as well, with the same way out.
	probe.heldErr = errors.New("no origin/main")
	refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, probe), "no origin/main", "--discard-unpushed")
	probe.heldErr = nil
	probe.landedErr[a.Dir] = errors.New("run.json does not read")
	refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, probe), "run.json does not read", "--discard-unpushed")
}

func TestDiscardUnpushedLetsItGo(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	probe := newProbe()
	probe.landed[a.Dir] = []Landed{{Leaf: "repos/app", Commit: commit1}}
	probe.landedErr[a.Dir] = errors.New("even this")
	for _, lvl := range []Level{Run, Clone} {
		ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: lvl, DiscardUnpushed: true}, probe))
	}
}

// A commit a pull request holds refuses nothing.
func TestHeldByPrsTxtIsNotRefused(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	probe := newProbe()
	probe.landed[a.Dir] = []Landed{{Leaf: "repos/app", Commit: commit1}}
	probe.held[commit1] = true
	for _, lvl := range levels {
		ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: lvl}, probe))
	}
}

// Level clone takes only a project the index marked disposable that has the shape <work>/project (acceptance 4).
func TestCloneNeedsTheMarker(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, false)
	refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe()), "not a disposable clone", "--level run")
	ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, newProbe()))

	mine := filepath.Join(t.TempDir(), "my-project")
	b := addRun(t, mine, idB, true) // marked, but not <work>/project
	refused(t, one(t, []runindex.Ref{b}, Request{IDs: []string{idB}, Level: Clone}, newProbe()), "<work>/project", "--level run")
}

// A clone goes only when every run in it is in the request, and none is running (acceptance 3).
func TestCloneWithAnotherRunIsRefused(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a, b := addRun(t, project, idA, true), addRun(t, project, idB, true)
	all := []runindex.Ref{a, b}
	refused(t, one(t, all, Request{IDs: []string{idA}, Level: Clone}, newProbe()), idB, "not in the request")
	ok(t, one(t, all, Request{IDs: []string{idA}, Level: Run}, newProbe()))

	p, err := Make(all, Request{IDs: []string{idA, idB}, Level: Clone}, newProbe())
	if err != nil || p.Blocked() {
		t.Fatalf("both runs of the clone: %+v, %v", p, err)
	}

	probe := newProbe()
	probe.running[b.Dir] = true
	p, _ = Make(all, Request{IDs: []string{idA, idB}, Level: Clone}, probe)
	refused(t, p.Decisions[0], idB, "running")
	refused(t, p.Decisions[1], "running")

	// A sibling refused for another reason keeps the clone too.
	probe = newProbe()
	probe.landed[b.Dir] = []Landed{{Leaf: "repos/app", Commit: commit1}}
	p, _ = Make(all, Request{IDs: []string{idA, idB}, Level: Clone}, probe)
	refused(t, p.Decisions[0], idB, "refused")
	refused(t, p.Decisions[1], "--discard-unpushed")

	// A run on disk that the index does not hold, and a bump, keep it.
	c := addRun(t, project, idC, true)
	p, _ = Make(all, Request{IDs: []string{idA, idB}, Level: Clone}, newProbe())
	refused(t, p.Decisions[0], idC, "not in the request")
	if err := os.RemoveAll(c.Dir); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(project, ".factory", "deps", idC, "bump.json"), "{}")
	p, _ = Make(all, Request{IDs: []string{idA, idB}, Level: Clone}, newProbe())
	refused(t, p.Decisions[0], "bump")
}

func TestUnknownIDIsRefused(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	for _, lvl := range levels {
		refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idB}, Level: lvl}, newProbe()), idB, "not in the index")
		refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{"../../etc"}, Level: lvl}, newProbe()), "not a run id")
		refused(t, one(t, []runindex.Ref{a}, Request{Dirs: []string{filepath.Join(project, ".factory", "runs", idB)}, Level: lvl}, newProbe()), "not in the index")
	}
}

// One id in two projects names no run: the request must give the folder.
func TestAmbiguousIDIsRefused(t *testing.T) {
	t.Parallel()
	p1, p2 := work(t, "w1"), work(t, "w2")
	a1, a2 := addRun(t, p1, idA, true), addRun(t, p2, idA, true)
	all := []runindex.Ref{a1, a2}
	refused(t, one(t, all, Request{IDs: []string{idA}, Level: Run}, newProbe()), "more than one", p1, p2)
	d := one(t, all, Request{Dirs: []string{a2.Dir}, Level: Forget}, newProbe())
	ok(t, d)
	if d.Dir != a2.Dir || d.Project != p2 || d.Run != idA {
		t.Errorf("decision %+v, want the run of %s", d, p2)
	}
}

// A ref whose folder is not <project>/.factory/runs/<id> is refused as unknown, at every level.
func TestShapeIsChecked(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	bad := []runindex.Ref{
		{Run: idA, Dir: filepath.Join(project, idA)},
		{Run: idA, Dir: filepath.Join(project, ".factory", "runs", idB)},
		{Run: idA, Dir: filepath.Join(project, ".factory", "other", idA)},
		{Run: idA, Dir: project + "/.factory/runs/" + idA + "/../" + idA},
		{Run: idA, Dir: filepath.Join(".factory", "runs", idA)},
	}
	for _, r := range bad {
		for _, lvl := range levels {
			refused(t, one(t, []runindex.Ref{r}, Request{IDs: []string{idA}, Level: lvl}, newProbe()), "unknown")
		}
	}
}

// Bytes counts the regular files of what would go.
func TestBytes(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	write(t, filepath.Join(a.Dir, "ledger.jsonl"), strings.Repeat("x", 100))
	runBytes := int64(len(`{"schema":"ygg.run/v3","id":"`+idA+`","status":"done"}`) + len("{}") + 100)
	if d := one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Forget}, newProbe()); d.Bytes != 0 {
		t.Errorf("forget: %d bytes, want 0", d.Bytes)
	}
	if d := one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, newProbe()); d.Bytes != runBytes {
		t.Errorf("run: %d bytes, want %d", d.Bytes, runBytes)
	}
	workBytes := int64(len("brief.md\n") + len("run.txt\n") + len("prs.txt\n") + len("pr-app.md\n") + len("umbrella-pr.txt\n"))
	cloneBytes := runBytes + int64(len("Example Studio\n")+len(umbrellaFile)+len(gitHead)) + workBytes
	if d := one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe()); d.Bytes != cloneBytes {
		t.Errorf("clone: %d bytes, want %d", d.Bytes, cloneBytes)
	}
	// A work folder with a file of the operator's stays, and its files are not counted.
	write(t, filepath.Join(filepath.Dir(project), "notes.txt"), "mine")
	if d := one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe()); d.Bytes != cloneBytes-workBytes {
		t.Errorf("clone in a work folder that stays: %d bytes, want %d", d.Bytes, cloneBytes-workBytes)
	}
	// Two runs of one clone: the clone is counted once.
	b := addRun(t, project, idB, true)
	p, err := Make([]runindex.Ref{a, b}, Request{IDs: []string{idA, idB}, Level: Clone}, newProbe())
	if err != nil {
		t.Fatal(err)
	}
	bBytes := runBytes - 100 // no ledger
	if sum := p.Decisions[0].Bytes + p.Decisions[1].Bytes; sum != cloneBytes-workBytes+bBytes {
		t.Errorf("two runs of a clone: %d bytes in all, want %d", sum, cloneBytes-workBytes+bBytes)
	}
}

func TestMakeRefusesABadRequest(t *testing.T) {
	t.Parallel()
	if _, err := Make(nil, Request{Level: Run}, newProbe()); err == nil {
		t.Error("a request with no run: no error")
	}
	if _, err := Make(nil, Request{IDs: []string{idA}}, newProbe()); err == nil {
		t.Error("a request with no level: no error")
	}
}

func TestParseLevel(t *testing.T) {
	t.Parallel()
	for _, lvl := range levels {
		if got, err := ParseLevel(lvl.String()); err != nil || got != lvl {
			t.Errorf("ParseLevel(%q) = %v, %v", lvl.String(), got, err)
		}
	}
	if _, err := ParseLevel("all"); err == nil {
		t.Error("ParseLevel(all): no error")
	}
}

// A ygg that advances a run of the clone, or a runs lock that cannot be read, keeps the clone.
func TestBusyCloneIsRefused(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	probe := newProbe()
	probe.busy[project] = true
	refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, probe), "advancing", "--level run")
	probe = newProbe()
	probe.busyUnk[project] = true
	refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, probe), "cannot be read")
}

// prs.txt is read only beside a disposable clone: a project the operator made has no work folder of the backlog
// script, and a prs.txt above it says nothing of its runs.
func TestPrsTxtOnlyBesideADisposableClone(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, false)
	b := addRun(t, project, idB, true)
	probe := newProbe()
	probe.landed[a.Dir] = []Landed{{Leaf: "repos/app", Commit: commit1}}
	probe.landed[b.Dir] = []Landed{{Leaf: "repos/app", Commit: commit1}}
	probe.held[commit1] = true
	one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, probe)
	one(t, []runindex.Ref{b}, Request{IDs: []string{idB}, Level: Run}, probe)
	if want := []string{"", filepath.Dir(project)}; !slices.Equal(probe.works, want) {
		t.Errorf("work folders given to Held: %q, want %q", probe.works, want)
	}
}

// The doctor's sweep finds a run's containers by the run's id alone, and it sweeps every stopped run of the project:
// at levels run and clone a project that holds a run whose id another run folder of the index holds too (an
// experiment's cell keeps the frozen run's id) is refused, since the sweep could stop that other run's containers.
// --no-containers, which sweeps nothing, lifts it; level forget touches no container.
func TestTwinRunIDIsRefusedAtRunAndClone(t *testing.T) {
	t.Parallel()
	p1, p2 := work(t, "cell-a"), work(t, "cell-b")
	a1, a2 := addRun(t, p1, idA, true), addRun(t, p2, idA, true)
	all := []runindex.Ref{a1, a2}
	ok(t, one(t, all, Request{Dirs: []string{a1.Dir}, Level: Forget}, newProbe()))
	for _, lvl := range []Level{Run, Clone} {
		refused(t, one(t, all, Request{Dirs: []string{a1.Dir}, Level: lvl}, newProbe()),
			"another run folder holds the same run id", a2.Dir, "container sweep cannot tell them apart", "--no-containers",
			"or forget the other folder first (ygg run rm "+idA+" --project "+p2+" --level forget)")
		if d := one(t, all, Request{Dirs: []string{a1.Dir}, Level: lvl}, newProbe()); strings.Contains(d.Reason, "stop it first") {
			t.Errorf("the reason says to stop the twin, which lifts nothing: %s", d.Reason)
		}
		ok(t, one(t, all, Request{Dirs: []string{a1.Dir}, Level: lvl, NoContainers: true}, newProbe()))
	}
	// Another run of the same project: its sweep would reach the twin's containers too.
	b := addRun(t, p1, idB, false)
	all = append(all, b)
	refused(t, one(t, all, Request{Dirs: []string{b.Dir}, Level: Run}, newProbe()), idA, a2.Dir, "--no-containers")
	ok(t, one(t, all, Request{Dirs: []string{b.Dir}, Level: Run, NoContainers: true}, newProbe()))
	// A twin in another workspace counts the same.
	a2.Workspace = "lab"
	refused(t, one(t, []runindex.Ref{a1, a2}, Request{Dirs: []string{a1.Dir}, Level: Run}, newProbe()), "same run id")
}

// A lock that cannot be read (no /proc/locks) leaves the sweep unable to tell a live run of the project from a stopped
// one: levels run and clone are refused, with --no-containers too; level forget is not.
func TestUnreadableLockIsRefusedAtRunAndClone(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	probe := newProbe()
	probe.unknown[a.Dir] = true // and run.json says it is not running
	ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Forget}, probe))
	for _, lvl := range []Level{Run, Clone} {
		for _, no := range []bool{false, true} {
			refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: lvl, NoContainers: no}, probe),
				"cannot be read", "cannot tell", "--level forget")
		}
	}
}

// Phase 2 of ygg-run-prs.sh opens the umbrella's pull request from the clone's docs/: once phase 1 has pushed
// (prs.txt is not empty) and phase 2 has not run (umbrella-pr.txt is missing or empty), level clone is refused unless
// --discard-unpushed.
func TestCloneKeepsTheDocumentsOfTheUmbrellaPR(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	w := filepath.Dir(project)
	ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe()))
	for name, umbrella := range map[string]*string{"no umbrella-pr.txt": nil, "an empty umbrella-pr.txt": new(string)} {
		_ = os.Remove(filepath.Join(w, "umbrella-pr.txt"))
		if umbrella != nil {
			write(t, filepath.Join(w, "umbrella-pr.txt"), *umbrella)
		}
		refused(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe()),
			"the umbrella's pull request", "scripts/ygg-run-prs.sh --after-merge", "--discard-unpushed")
		ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone, DiscardUnpushed: true}, newProbe()))
		ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, newProbe()))
		if t.Failed() {
			t.Fatalf("with %s", name)
		}
	}
	// Nothing pushed: no pull request waits for the documents.
	write(t, filepath.Join(w, "prs.txt"), "")
	ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe()))
	if err := os.Remove(filepath.Join(w, "prs.txt")); err != nil {
		t.Fatal(err)
	}
	ok(t, one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Clone}, newProbe()))
}

// At levels run and clone the run's containers are stopped on the engine of the request's config: the config the run
// recorded must name the same engine (the path may differ), and a config that is not known or does not load refuses
// it. --no-containers lifts it; level forget does not ask.
func TestTheEngineIsTheOneTheRunRanOn(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	const mine, other = "unix:///run/user/1000/podman/podman.sock", "unix:///run/other.sock"
	probe := newProbe()
	probe.configs[a.Dir], probe.engines[a.Dir] = "/home/es/lab/factory.yaml", mine
	req := func(lvl Level, engine string) Request {
		return Request{IDs: []string{idA}, Level: lvl, Engine: engine}
	}
	for _, lvl := range []Level{Run, Clone} {
		ok(t, one(t, []runindex.Ref{a}, req(lvl, mine), probe))
		refused(t, one(t, []runindex.Ref{a}, req(lvl, other), probe),
			"the config the run ran with", "/home/es/lab/factory.yaml", mine, other, "--config /home/es/lab/factory.yaml", "--no-containers")
		r := req(lvl, other)
		r.NoContainers = true
		ok(t, one(t, []runindex.Ref{a}, r, probe))
	}
	ok(t, one(t, []runindex.Ref{a}, req(Forget, other), probe))
	// The engine's check is the last: a refusal of it says nothing else refuses the run, and only it is marked.
	if d := one(t, []runindex.Ref{a}, req(Run, other), probe); !d.ByEngine {
		t.Errorf("the engine's refusal is not marked ByEngine: %+v", d)
	}
	probe.landed[a.Dir] = []Landed{{Leaf: "repos/app", Commit: commit1}}
	if d := one(t, []runindex.Ref{a}, req(Run, other), probe); !d.Refused || d.ByEngine || !strings.Contains(d.Reason, "--discard-unpushed") {
		t.Errorf("unpushed work and another engine: %+v, want the unpushed refusal, not ByEngine", d)
	}
	delete(probe.landed, a.Dir)

	probe.engineErr[a.Dir] = errors.New("open /home/es/lab/factory.yaml: no such file or directory")
	refused(t, one(t, []runindex.Ref{a}, req(Run, mine), probe), "no such file", "--config /home/es/lab/factory.yaml", "--no-containers")
	probe.configs[a.Dir] = ""
	probe.engineErr[a.Dir] = errors.New("its run.json records no config")
	refused(t, one(t, []runindex.Ref{a}, req(Run, mine), probe), "records no config", "--config <the run's factory.yaml>", "--no-containers")
	r := req(Run, mine)
	r.NoContainers = true
	ok(t, one(t, []runindex.Ref{a}, r, probe))
}

// The reasons the dashboard sends as they are quote a path that holds a control character, so a newline in a folder's
// name cannot forge a line of the plan: the twin's folder, the recorded config and its error, the work folder.
func TestReasonsQuoteAPathWithANewline(t *testing.T) {
	t.Parallel()
	odd := filepath.Join(t.TempDir(), "cell\nb")
	p1, p2 := work(t, "cell-a"), filepath.Join(odd, "project")
	write(t, filepath.Join(p2, "README.md"), "x\n")
	a1, a2 := addRun(t, p1, idA, true), addRun(t, p2, idA, true)
	noNewline := func(what string, d Decision) {
		t.Helper()
		if !d.Refused || strings.Contains(d.Reason, "\n") {
			t.Errorf("%s: refused %v, reason %q holds a newline", what, d.Refused, d.Reason)
		}
	}
	d := one(t, []runindex.Ref{a1, a2}, Request{Dirs: []string{a1.Dir}, Level: Run}, newProbe())
	noNewline("the twin", d)
	if !strings.Contains(d.Reason, `cell\nb`) {
		t.Errorf("the twin's folder is not quoted: %q", d.Reason)
	}

	probe := newProbe()
	probe.configs[a1.Dir], probe.engines[a1.Dir] = "/home/es/x\ny/factory.yaml", "unix:///run/es.sock"
	noNewline("another engine", one(t, []runindex.Ref{a1}, Request{Dirs: []string{a1.Dir}, Level: Run, Engine: "unix:///other"}, probe))
	probe.engineErr[a1.Dir] = errors.New("open /home/es/x\ny/factory.yaml: no such file")
	noNewline("a config that does not load", one(t, []runindex.Ref{a1}, Request{Dirs: []string{a1.Dir}, Level: Run, Engine: "unix:///run/es.sock"}, probe))
	probe.configs[a1.Dir] = ""
	noNewline("no config", one(t, []runindex.Ref{a1}, Request{Dirs: []string{a1.Dir}, Level: Run, Engine: "unix:///run/es.sock"}, probe))

	// A work "folder" with a newline that is a file: its prs.txt cannot be read.
	w3 := filepath.Join(odd, "w")
	write(t, w3, "not a folder\n")
	if r := umbrellaWaits(filepath.Join(w3, "project")); r == "" || strings.Contains(r, "\n") || !strings.Contains(r, `cell\nb`) {
		t.Errorf("umbrellaWaits of an unreadable work folder: %q, want a refusal that quotes its path", r)
	}
}

// The refusals name the commands as they are now: ygg view status, ygg dashboard workspace reindex.
func TestRefusalsNameTheNewCommands(t *testing.T) {
	t.Parallel()
	project := work(t, "w")
	a := addRun(t, project, idA, true)
	probe := newProbe()
	probe.running[a.Dir] = true
	running := one(t, []runindex.Ref{a}, Request{IDs: []string{idA}, Level: Run}, probe)
	missing := one(t, []runindex.Ref{a}, Request{IDs: []string{idB}, Level: Run}, newProbe())
	refused(t, running, "ygg view status "+idA+" --project "+project)
	refused(t, missing, "ygg dashboard workspace reindex")
	for _, d := range []Decision{running, missing} {
		for _, old := range []string{"ygg status", "ygg workspace", "ygg runs rm"} {
			if strings.Contains(d.Reason, old) {
				t.Errorf("reason names %q: %s", old, d.Reason)
			}
		}
	}
}
