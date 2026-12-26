package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A run creates a repository only at an init node, and only one that the spec names. One part is open: a graph whose own
// pack.yaml has a recipe for a repository (leaves:) still creates it. No graph that is shipped has one.

func TestInitCreatesTheRepositoriesTheSpecNamesAndNoOther(t *testing.T) {
	t.Parallel()
	r := initRun(t, galleryLeaves)
	u, err := schema.LoadUmbrella(r.Project)
	if err != nil {
		t.Fatal(err)
	}
	had := u.Paths()
	wantDone(t, r)
	if u, err = schema.LoadUmbrella(r.Project); err != nil {
		t.Fatal(err)
	}
	made := slices.DeleteFunc(u.Paths(), func(p string) bool { return slices.Contains(had, p) })
	if got := strings.Join(made, ","); got != "repos/api,repos/web" {
		t.Errorf("the run created %q, want the two leaves of the spec", got)
	}
	if n := len(eventsNamed(t, r, gungnir.EventRepoCreated)); n != 2 {
		t.Errorf("the ledger tells of %d new repositories, want 2", n)
	}
}

// A graph with no init node, such as the one of a change, creates none, also when its plan names one.
func TestARunWithNoInitNodeCreatesNoRepository(t *testing.T) {
	t.Parallel()
	plan := planOf(taskOf("p-T001", "repos/new", "S"))
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: taskShape, script: withPlan(plan, "steps:\n"+writeStep("p-t001-implement", "web.txt")),
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web.")}, leaves: map[string]string{"repos/web": "midgard-react"}})
	head := git1(t, r.Project, "rev-parse", "HEAD")
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), `"repos/new" is not a leaf of this project`) {
		t.Errorf("Advance() = %+v, %v; want a refusal of the leaf that the project lacks", out, err)
	}
	if _, err := os.Lstat(filepath.Join(r.Project, "repos", "new")); err == nil || git1(t, r.Project, "rev-parse", "HEAD") != head {
		t.Error("the run made something in the project")
	}
	if n := len(eventsNamed(t, r, gungnir.EventRepoCreated)); n != 0 {
		t.Errorf("the ledger tells of %d new repositories", n)
	}
}

// A graph says that it builds new software with creates: true on its init node. One that says nothing creates no repository:
// the run is refused before anything is created, and the leaves that the project has stay part of it.
func TestAnInitNodeThatDoesNotCreateRefusesANewRepository(t *testing.T) {
	t.Parallel()
	const plainInit = "  - { id: leaves, kind: init, from: docs/leaves.yaml }\n"
	const web = "leaves:\n  repos/web:\n    realm: midgard-react\n    realm_version: 0.1.0\n    description: The web app.\n"
	const api = "  repos/api:\n    realm: helheim-go\n    realm_version: 0.2.0\n    description: The API.\n"
	for name, c := range map[string]struct {
		node, leaves string
		refused      bool
	}{
		"a new one, and no key":           {plainInit, web + api, true},
		"a new one, and creates: false":   {strings.Replace(plainInit, " }", ", creates: false }", 1), web + api, true},
		"a new one, and creates: true":    {strings.Replace(plainInit, " }", ", creates: true }", 1), web + api, false},
		"the project's alone, and no key": {plainInit, web, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := startRealms(t, realmsSetup{nodes: c.node, script: "steps: {}\n", leaves: map[string]string{"repos/web": "midgard-react"},
				realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API.")}})
			writeProject(t, r.Project, map[string]string{"docs/leaves.yaml": c.leaves})
			head := git1(t, r.Project, "rev-parse", "HEAD")
			out, err := Advance(bg, r)
			if !c.refused {
				if err != nil || out.Status != run.StatusDone {
					t.Fatalf("Advance() = %+v, %v (%s)", out, err, r.State.Error)
				}
				return
			}
			if err != nil || out.Status != run.StatusFailed {
				t.Fatalf("Advance() = %+v, %v; want a refusal", out, err)
			}
			for _, want := range []string{"nothing more was created", "the graph midgard-react changes existing software, so it creates no repository, and the spec names repos/api, which the project lacks",
				"To build new software, run a graph such as voluspa/software."} {
				if !strings.Contains(r.State.Error, want) {
					t.Errorf("the refusal says %q; want %q", r.State.Error, want)
				}
			}
			// repos/web is a leaf that the project has; the graph is in no library; and this ygg started the run.
			wantNone(t, r.State.Error, "repos/web", "creates:", "init node", "node leaves creates", "library", "older ygg")
			if _, err := os.Lstat(filepath.Join(r.Project, "repos", "api")); err == nil || git1(t, r.Project, "rev-parse", "HEAD") != head || len(eventsNamed(t, r, gungnir.EventRepoCreated)) != 0 {
				t.Error("the run made something in the project")
			}
		})
	}
}

// wantNone reports each of words that text holds.
func wantNone(t *testing.T, text string, words ...string) {
	t.Helper()
	for _, w := range words {
		if strings.Contains(text, w) {
			t.Errorf("the message holds %q: %q", w, text)
		}
	}
}

// With no repository in the project, a graph whose init node creates none can do nothing: the run does not start.
func TestARunThatCanHaveNoRepositoryDoesNotStart(t *testing.T) {
	t.Parallel()
	var project string
	o := realmsSetup{nodes: "  - { id: leaves, kind: init, from: docs/leaves.yaml }\n", script: "steps: {}\n", project: &project,
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web.")}}
	_, err := tryRealms(t, o)
	if err == nil {
		t.Fatal("the run started")
	}
	want := "the graph midgard-react changes existing software, so it creates no repository, and the project " + project + " has none. To build new software, run a graph such as voluspa/software."
	if err.Error() != want {
		t.Errorf("the refusal says %q; want %q", err, want)
	}
}

// olderGraph makes the open run r one that an older ygg started: its graph says nothing of new repositories.
func olderGraph(t *testing.T, r *run.Run) {
	t.Helper()
	file := filepath.Join(r.State.GraphDir, "graph.yaml")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(string(data), ", creates: true", "", 1)
	if old == string(data) {
		t.Fatal("the graph has no key to take out")
	}
	if err := os.WriteFile(file, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	pack, err := realm.Load(r.State.GraphDir)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte(old))
	r.State.GraphPackSHA256, r.State.GraphSHA256 = pack.Hash, hex.EncodeToString(h[:])
	if rec, ok := r.State.Realms[pack.Name]; ok {
		rec.SHA256 = pack.Hash
		r.State.Realms[pack.Name] = rec
	}
	if err := os.RemoveAll(filepath.Join(r.Dir, "kept")); err != nil { // which that ygg did not make
		t.Fatal(err)
	}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
}

// A run that an older ygg started and that has no repository yet is not taken up, and the refusal says what to do with it.
func TestARunOfAnOlderYggThatIsBeforeItsNewRepositoriesIsNotTakenUp(t *testing.T) {
	t.Parallel()
	r := specRun(t, nil, initNode, specOf("repos/web"))
	advanceTo(t, r, "spec-gate")
	olderGraph(t, r)
	id, project := r.State.ID, r.Project
	r.Close()
	before, _ := os.ReadFile(filepath.Join(run.Dir(project, id), "run.json"))
	_, err := run.Open(bg, project, id, "")
	want := "this run started with an older ygg. Nothing is lost: finish it with the ygg program from before your last build, or start a new run. Do not run ygg library pin for it: that does not change this run."
	if err == nil || err.Error() != want {
		t.Errorf("Open() = %v; want %q", err, want)
	}
	if after, _ := os.ReadFile(filepath.Join(run.Dir(project, id), "run.json")); string(after) != string(before) {
		t.Error("the refusal changed the run")
	}
	// What only reads the run still can.
	x, err := run.OpenForExport(bg, project, id, run.Hooks{})
	if err != nil {
		t.Fatalf("OpenForExport() = %v", err)
	}
	x.Close()
}

// One that has made some of its repositories makes no more, and keeps those that it made.
func TestARunOfAnOlderYggThatIsHalfwayMakesNoMoreRepositories(t *testing.T) {
	t.Parallel()
	r := initRun(t, galleryLeaves)
	web := filepath.Join(r.Project, "repos", "web")
	if err := os.MkdirAll(web, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want a stop halfway", out, err)
	}
	if err := os.Remove(web); err != nil {
		t.Fatal(err)
	}
	olderGraph(t, r)
	r = reopen(t, r)
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want a refusal", out, err)
	}
	for _, want := range []string{"nothing more was created", "the spec names repos/web, which the project lacks",
		"If this run started with an older ygg, nothing is lost: finish it with the ygg program from before your last build, or start a new run. Do not run ygg library pin for it: that does not change this run. If not, the graph "} {
		if !strings.Contains(r.State.Error, want) {
			t.Errorf("the refusal says %q; want %q", r.State.Error, want)
		}
	}
	u, err := schema.LoadUmbrella(r.Project)
	if err != nil || strings.Join(u.Paths(), ",") != "repos/api" {
		t.Errorf("the project lists %v, %v; want the one that was made", u.Paths(), err)
	}
}

// specNodes are a spec stage and its gate, then an init node that creates no repository.
const specNodes = "  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, input: [decisions, rejection, refusal], output: ygg.spec/v1 }\n" +
	"  - { id: spec-gate, kind: gate, gate: spec, reruns: spec }\n"

func specOf(leaves ...string) string { return leavesIn(specDoc, leaves...) }

func leavesIn(doc string, leaves ...string) string {
	i := strings.Index(doc, `"leaves": {"runtime"`)
	var l []string
	for _, p := range leaves {
		l = append(l, `"`+p+`": {"realm": "midgard-react", "realm_version": "0.1.0", "description": "It."}`)
	}
	return doc[:i] + `"leaves": {"leaves": {` + strings.Join(l, ", ") + `}}}`
}

var hasWeb = map[string]string{"repos/web": "midgard-react"}

func specRun(t *testing.T, leaves map[string]string, init string, specs ...string) *run.Run {
	t.Helper()
	script := "steps:\n  spec:\n"
	for _, s := range specs {
		script += "    - result: { status: ok, summary: wrote the spec, output: '" + s + "' }\n"
	}
	return startRealms(t, realmsSetup{mode: "step-by-step", nodes: specNodes + init, script: script, leaves: leaves,
		realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web.")}})
}

// A spec that names a repository that the run may not create goes back once with the reason, before a gate or a plan.
func TestASpecThatNamesANewRepositoryGoesBackOnceThenStopsTheRun(t *testing.T) {
	t.Parallel()
	plain := strings.Replace(initNode, ", creates: true", "", 1)

	r := specRun(t, hasWeb, plain, specOf("repos/web", "repos/new"), specOf("repos/web"))
	advanceTo(t, r, "spec-gate")
	if r.State.Attempts["spec"] != 2 {
		t.Errorf("the spec ran %d time(s), want 2", r.State.Attempts["spec"])
	}
	p := promptOf(t, r, "spec-2")
	for _, want := range []string{"the spec names repos/new, which the project lacks, and this graph creates no repository", "use the project's own (repos/web)", "blocked"} {
		if !strings.Contains(p, want) {
			t.Errorf("the second session is not told %q:\n%s", want, p)
		}
	}
	if n := len(eventsNamed(t, r, gungnir.EventNodeReturned)); n != 1 {
		t.Errorf("the ledger tells of %d returns, want 1", n)
	}

	r = specRun(t, hasWeb, plain, specOf("repos/web", "repos/new"), specOf("repos/web", "repos/new"))
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || r.State.Attempts["spec"] != 2 || r.State.Attempts["spec-gate"] != 0 {
		t.Fatalf("Advance() = %+v, %v after %d specs; want a stop at the second", out, err, r.State.Attempts["spec"])
	}
	if want := "changes existing software, so it creates no repository, and the spec names repos/new, which the project lacks. To build new software, run a graph such as voluspa/software."; !strings.Contains(r.State.Error, want) {
		t.Errorf("the stop says %q; want %q", r.State.Error, want)
	}

	blocked := strings.TrimSuffix(specOf("repos/web", "repos/new"), "}") + `, "blocked": {"reason": "It needs repos/new."}}`
	for name, r := range map[string]*run.Run{
		"a graph that creates repositories": specRun(t, hasWeb, initNode, specOf("repos/web", "repos/new")),
		"a spec that says it is blocked":    specRun(t, hasWeb, plain, blocked),
	} {
		advanceTo(t, r, "spec-gate")
		if r.State.Attempts["spec"] != 1 {
			t.Errorf("%s: the spec went back", name)
		}
	}
}

// A spec that went back for a decision it did not cite is told once of a new repository too, and no more than once.
func TestASpecIsToldOnceOfEachReason(t *testing.T) {
	t.Parallel()
	plain := strings.Replace(initNode, ", creates: true", "", 1)
	bad := leavesIn(citesFive, "repos/web", "repos/new")
	for name, c := range map[string]struct {
		specs []string
		ran   int
		done  bool
	}{
		"a decision, then a repository":         {[]string{leavesIn(citesFour, "repos/web"), bad, leavesIn(citesFive, "repos/web")}, 3, true},
		"a decision, then a repository twice":   {[]string{leavesIn(citesFour, "repos/web"), bad, bad}, 3, false},
		"both at once, then the repository yet": {[]string{leavesIn(citesFour, "repos/new"), bad}, 2, false},
		"a repository, then a decision":         {[]string{bad, leavesIn(citesFour, "repos/web"), leavesIn(citesFive, "repos/web")}, 3, true},
	} {
		r := startRealms(t, realmsSetup{nodes: ownerNodes + plain, script: ownerScript(c.specs...), leaves: hasWeb,
			realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web.")}})
		writeProject(t, r.Project, map[string]string{"docs/leaves.yaml": "leaves:\n  repos/web:\n    realm: midgard-react\n    realm_version: 0.1.0\n    description: It.\n"})
		advanceTo(t, r, "design-gate")
		if err := Approve(bg, r, "design-gate", fiveDecisions); err != nil {
			t.Fatal(err)
		}
		out, err := Advance(bg, r)
		if err != nil || (out.Status == run.StatusDone) != c.done || r.State.Attempts["spec"] != c.ran {
			t.Errorf("%s: Advance() = %+v, %v after %d specs; want done %v after %d", name, out, err, r.State.Attempts["spec"], c.done, c.ran)
		}
		for i, ev := range eventsNamed(t, r, gungnir.EventNodeReturned) {
			if want := fmt.Sprintf("back to spec, %d of 2", i+1); ev.Result != want {
				t.Errorf("%s: return %d says %q, want %q", name, i+1, ev.Result, want)
			}
		}
		if name == "both at once, then the repository yet" {
			if p := promptOf(t, r, "spec-2"); !strings.Contains(p, noNewRepository) || !strings.Contains(p, "logout-on-change: cite each") {
				t.Errorf("the second session is not told both reasons:\n%s", p)
			}
		}
	}
}

// A spec that dropped the repository and then misses a decision for the second time stops at the gate, which says so.
func TestTheGateSaysThatASpecWentBackForADecisionOnlyWhenItDid(t *testing.T) {
	t.Parallel()
	four := leavesIn(citesFour, "repos/web")
	r := startRealms(t, realmsSetup{nodes: ownerNodes + strings.Replace(initNode, ", creates: true", "", 1), leaves: hasWeb,
		script: ownerScript(leavesIn(citesFive, "repos/web", "repos/new"), four, four), realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web.")}})
	advanceTo(t, r, "design-gate")
	if err := Approve(bg, r, "design-gate", fiveDecisions); err != nil {
		t.Fatal(err)
	}
	advanceTo(t, r, "spec-gate")
	if p := promptOf(t, r, "spec-3"); r.State.Attempts["spec"] != 3 || !strings.Contains(p, wantRefusal) {
		t.Errorf("after %d specs the third session is not told of the decision:\n%s", r.State.Attempts["spec"], p)
	}
}

// A spec of an older ygg's run is not sent back: a refusal that stays in the run would be read by the older program's next
// session, which may create the repository.
func TestTheSpecOfAnOlderYggsRunIsNotSentBack(t *testing.T) {
	t.Parallel()
	r := startRealms(t, realmsSetup{mode: "step-by-step", nodes: "  - { id: design, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.design/v1 }\n" +
		"  - { id: design-gate, kind: gate, gate: design }\n" + specNodes + strings.Replace(initNode, ", creates: true", "", 1), leaves: hasWeb,
		script: ownerScript(specOf("repos/web", "repos/new")), realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web.")}})
	advanceTo(t, r, "design-gate")
	if err := Approve(bg, r, "design-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	r = reopen(t, r) // no build of a test names its commit, so an older one may have started the run
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || r.State.Attempts["spec"] != 1 || !strings.Contains(r.State.Error, "If this run started with an older ygg, nothing is lost: ") {
		t.Fatalf("Advance() = %+v, %v after %d specs; want a stop at the first", out, err, r.State.Attempts["spec"])
	}
	if r.State.Refusals["spec"] != "" || r.State.Returns["spec"] != 0 || len(eventsNamed(t, r, gungnir.EventNodeReturned)) != 0 {
		t.Errorf("a refusal is left in the run: %q, %d returns", r.State.Refusals["spec"], r.State.Returns["spec"])
	}
}

// An older ygg's run whose spec was accepted stops before its plan is paid for; one whose spec was rejected writes it again.
func TestAnOlderYggsRunWithAnAcceptedSpecStopsBeforeThePlan(t *testing.T) {
	t.Parallel()
	const plan = "  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection, refusal], output: ygg.plan/v1 }\n"
	begin := func() *run.Run {
		r := startRealms(t, realmsSetup{mode: "step-by-step", nodes: specNodes + plan + initNode, leaves: hasWeb, realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web.")},
			script: "steps:\n  spec:\n    - result: { status: ok, output: '" + specOf("repos/web", "repos/new") + "' }\n    - result: { status: ok, output: '" + specOf("repos/web") + "' }\n"})
		advanceTo(t, r, "spec-gate")
		olderGraph(t, r)
		return reopen(t, r)
	}
	r := begin()
	if err := Approve(bg, r, "spec-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	at := r.State.Position
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(r.State.Error, "the spec names repos/new, which the project lacks") || !strings.Contains(r.State.Error, "older ygg") {
		t.Fatalf("Advance() = %+v, %v; want a refusal", out, err)
	}
	if r.State.Attempts["plan"] != 0 || r.State.Position != at {
		t.Errorf("the plan ran %d time(s) and the run is at %d, not %d", r.State.Attempts["plan"], r.State.Position, at)
	}

	r = begin()
	if err := Reject(bg, r, "spec-gate", schema.Decisions{Reason: "Use the web app."}); err != nil {
		t.Fatal(err)
	}
	advanceTo(t, r, "spec-gate")
	if r.State.Attempts["spec"] != 2 {
		t.Errorf("the rejected spec ran %d time(s), want 2", r.State.Attempts["spec"])
	}
}

// A graph that creates repositories has a spec stage before that: a file written by hand is not one.
func TestAGraphThatCreatesRepositoriesNeedsASpecStage(t *testing.T) {
	t.Parallel()
	o := realmsSetup{noSpec: true, script: "steps: {}\n", realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web.")}}
	for _, nodes := range []string{initNode, initNode + specNodes} {
		o.nodes = nodes
		if _, err := tryRealms(t, o); err == nil || err.Error() != "the graph midgard-react creates repositories, and no stage before that writes a spec that names them: add one, or run a graph such as voluspa/software" {
			t.Errorf("Start() = %v; want a refusal of a graph with no spec stage", err)
		}
	}
}

// Of two init nodes one may create: the run starts and the spec stands, and the other node still creates nothing.
func TestOneInitNodeOfTwoMayCreate(t *testing.T) {
	t.Parallel()
	const second = "  - { id: more, kind: init, from: docs/leaves.yaml, creates: true }\n"
	r := specRun(t, nil, strings.Replace(initNode, ", creates: true", "", 1)+second, specOf("repos/new"))
	advanceTo(t, r, "spec-gate")
	if r.State.Attempts["spec"] != 1 {
		t.Errorf("the spec ran %d time(s), want 1", r.State.Attempts["spec"])
	}
	writeProject(t, r.Project, map[string]string{"docs/leaves.yaml": "leaves:\n  repos/new:\n    realm: midgard-react\n    realm_version: 0.1.0\n    description: It.\n"})
	if err := Approve(bg, r, "spec-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusFailed || !strings.HasPrefix(r.State.Error, "node leaves: ") {
		t.Errorf("Advance() = %+v, %v; want the first init node to refuse", out, err)
	}
}

// Init creates only what the accepted spec names, also when the leaves file in the project names more.
func TestInitCreatesNoRepositoryThatTheSpecDoesNotName(t *testing.T) {
	t.Parallel()
	r := specRun(t, hasWeb, initNode, specOf("repos/web", "repos/new"))
	advanceTo(t, r, "spec-gate")
	const leaf = ":\n    realm: midgard-react\n    realm_version: 0.1.0\n    description: It.\n"
	writeProject(t, r.Project, map[string]string{"docs/leaves.yaml": "leaves:\n  repos/new" + leaf + "  repos/more" + leaf + "  repos/web" + leaf})
	if err := Approve(bg, r, "spec-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(r.State.Error, "repos/more: the run's spec does not name it: take it out of docs/leaves.yaml, or start a run whose spec names it") || strings.Contains(r.State.Error, "repos/new:") {
		t.Fatalf("Advance() = %+v, %v (%s); want a refusal of repos/more alone", out, err, r.State.Error)
	}
	if n := len(eventsNamed(t, r, gungnir.EventRepoCreated)); n != 0 {
		t.Errorf("%d repositories were created", n)
	}
}
