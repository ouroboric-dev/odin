package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// makePublic makes the project at dir public, and of its repositories those of public alone.
func makePublic(t *testing.T, dir string, public ...string) {
	t.Helper()
	u, err := schema.LoadUmbrella(dir)
	if err != nil {
		t.Fatal(err)
	}
	u.Visibility = gungnir.VisibilityPublic
	for p, c := range u.Children {
		c.Visibility = gungnir.VisibilityPrivate
		if slices.Contains(public, p) {
			c.Visibility = gungnir.VisibilityPublic
		}
		u.Children[p] = c
	}
	if err := u.Save(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := git.Run(bg, dir, "commit", "-q", "-m", "who can read what", "--", schema.UmbrellaFile); err != nil {
		t.Fatal(err)
	}
}

// publicRun is makePublic for the project of r, which has loaded it already.
func publicRun(t *testing.T, r *run.Run, public ...string) {
	t.Helper()
	makePublic(t, r.Project, public...)
	r.Setup.Project.Umbrella.Visibility = gungnir.VisibilityPublic
}

// changeWithGates are the nodes of a change, with a gate before each publication and the plan gate at the end.
var changeWithGates = strings.NewReplacer("  - { id: proposal-docs,", "  - { id: proposal-gate, kind: gate, gate: spec }\n  - { id: proposal-docs,",
	"  - { id: spec-docs,", "  - { id: spec-gate, kind: gate, gate: spec }\n  - { id: spec-docs,").Replace(changeNodes) + planGate

const privateHeading = "## From a private repository to a public one"

func saidAt(t *testing.T, r *run.Run, gate string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", gate+"-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// till is a repository of a project below. The company's own files do not show it.
const till = "products/shop/repos/till"

// withShop lists a private shop with a till in the project at dir.
func withShop(t *testing.T, dir string) {
	t.Helper()
	u, err := schema.LoadUmbrella(dir)
	if err != nil {
		t.Fatal(err)
	}
	u.Children["products/shop"] = schema.Child{Kind: schema.ChildUmbrella, Owner: "example-studio", Visibility: gungnir.VisibilityPrivate}
	if err := u.Save(dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "products", "shop", schema.UmbrellaFile)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("owner: example-studio\nvisibility: private\nchildren:\n  repos/till: {kind: leaf, owner: example-studio, visibility: private}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", schema.UmbrellaFile, "products/shop"}, {"commit", "-q", "-m", "a shop"}} {
		if _, err := git.Run(bg, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
}

// tillScript is changeScript with a proposal that names the till.
var tillScript = strings.Replace(changeScript, "Visitors of Example Studio", "Visitors of "+till, 1)

// Who decides at a gate is told of a document that goes into a public repository and names a private one that nobody reads of there yet:
// at the last gate before it is committed when no document before it named that repository, and of all of them at the plan gate.
func TestAGateSaysWhichDocumentsNameAPrivateRepository(t *testing.T) {
	t.Parallel()
	r := start(t, "step-by-step", "", changeWithGates, tillScript)
	startedOn(r)
	publicRun(t, r)
	withShop(t, r.Project)
	const (
		quiet   = "documents of this run also name "
		history = "A rejection does not take them out"
	)
	for _, gate := range []string{"proposal-gate", "spec-gate", "plan-gate"} {
		advanceTo(t, r, gate)
		text := saidAt(t, r, gate)
		first := `- "` + changeDir + `proposal.json", "` + changeDir + `proposal.md" go into a public repository and name "` + till + `", which is private.` + "\n"
		listed := `The documents of this run also name "products/shop", "repos/app". This repository lists them already.` + "\n"
		switch gate {
		case "proposal-gate":
			if !strings.Contains(text, privateHeading+"\n\n"+first+"- "+listed) || !strings.Contains(text, "reject with that as the reason, and write no private name in it") || strings.Contains(text, history) || !strings.Contains(text, "To go on as it is, approve.") {
				t.Errorf("%s says\n%s", gate, text)
			}
		case "spec-gate":
			if strings.Contains(text, privateHeading) || strings.Contains(text, quiet) {
				t.Errorf("%s says again what the gate before it said:\n%s", gate, text)
			}
		case "plan-gate":
			for _, want := range []string{privateHeading, first, listed, "are committed in this project already", "Odin pushes nothing", history} {
				if !strings.Contains(text, want) {
					t.Errorf("%s lacks %q:\n%s", gate, want, text)
				}
			}
			if strings.Contains(text, "reject with that as the reason") {
				t.Errorf("%s says that a rejection takes a name out of what is committed:\n%s", gate, text)
			}
		}
		if err := Approve(bg, r, gate, schema.Decisions{}); err != nil {
			t.Fatal(err)
		}
	}
}

// A name that the project's own files show is no news there: it gets one short line, with no section and no advice.
func TestANameThatTheProjectListsGetsAQuietLine(t *testing.T) {
	t.Parallel()
	r := start(t, "unattended", "", changeWithGates, changeScript)
	startedOn(r)
	publicRun(t, r)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	const quiet = `The documents of this run name "repos/app". This repository lists it already.` + "\n"
	for gate, want := range map[string]bool{"proposal-gate": true, "spec-gate": false, "plan-gate": true} {
		text := saidAt(t, r, gate)
		if strings.Contains(text, "\n\n"+quiet) != want || strings.Contains(text, privateHeading) || strings.Contains(text, "Odin refuses none") {
			t.Errorf("%s says\n%s\nwant the quiet line alone: %v", gate, text, want)
		}
	}
	if len(r.State.Private) != 0 || strings.Contains(ledgerText(t, r), "private repository") {
		t.Errorf("the run keeps %q\n%s", r.State.Private, ledgerText(t, r))
	}
}

// A rejection after the commit writes the document again, and the branch that a person pushes still has the earlier commit.
func TestARejectionLeavesTheEarlierCommitInTheBranch(t *testing.T) {
	t.Parallel()
	again := "  plan:\n    - result: { status: ok, summary: wrote the plan, output: '" + strings.Replace(planDone, `"goal": "`, `"goal": "`+till+` `, 1) + "' }\n" +
		"    - result: { status: ok, summary: wrote the plan, output: '" + planDone + "' }\n"
	i := strings.Index(changeScript, "  plan:\n")
	r := start(t, "step-by-step", "", changeNodes+planGate, changeScript[:i]+again)
	startedOn(r)
	publicRun(t, r)
	withShop(t, r.Project)
	advanceTo(t, r, "plan-gate")
	if text := saidAt(t, r, "plan-gate"); !strings.Contains(text, till) {
		t.Fatalf("the gate says\n%s", text)
	}
	if err := Reject(bg, r, "plan-gate", schema.Decisions{Reason: "Leave the till out."}); err != nil {
		t.Fatal(err)
	}
	advanceTo(t, r, "plan-gate")
	now, err := git.Run(bg, r.Project, "show", "HEAD:"+changeDir+"plan.json")
	if err != nil || strings.Contains(now, till) {
		t.Errorf("the plan is %s, %v; want it without the till", now, err)
	}
	history, err := git.Run(bg, r.Project, "log", "-p", "--format=%s", "--", changeDir)
	if err != nil || !strings.Contains(history, till) {
		t.Errorf("the branch lost the earlier commit (%v), so the gate says too much of it", err)
	}
}

// With no person at the gates the run keeps what the documents name for its status. No line of the ledger names it: a session and the
// evidence of a run have these whole.
func TestARunThatNobodyWatchesKeepsWhatItsDocumentsName(t *testing.T) {
	t.Parallel()
	r := start(t, "unattended", "", changeWithGates, tillScript)
	startedOn(r)
	publicRun(t, r)
	withShop(t, r.Project)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	const names = `name "` + till + `", which is private.`
	noted := map[string]string{}
	for _, e := range eventsNamed(t, r, gungnir.EventGateAutoPassed) {
		noted[e.Node] = e.Note
	}
	// The retrospective's session and the run page have the ledger, so its line gives the number and the file.
	line := func(gate string) string {
		return "1 line(s) on what goes from a private repository to a public one, in gates/" + gate + "-1.md"
	}
	if noted["proposal-gate"] != line("proposal-gate") || noted["spec-gate"] != "" || noted["plan-gate"] != line("plan-gate") {
		t.Errorf("the notes of the gates are %q", noted)
	}
	if said := r.State.Private["proposal-docs"]; len(r.State.Private) != 1 || len(said) != 1 || !strings.Contains(said[0], names) || strings.Contains(said[0], "repos/app") {
		t.Errorf("the run keeps %q", r.State.Private)
	}
	for _, e := range eventsNamed(t, r, gungnir.EventDocsPublished) {
		if strings.Contains(e.Note, till) || strings.HasSuffix(e.Note, "; 2 of them name a private repository") != (e.Node == "proposal-docs") {
			t.Errorf("docs_published of %s says %q", e.Node, e.Note)
		}
	}
}

// Nobody hears of it when the project is private, or when nothing in it is.
func TestAProjectWithNothingToTellGetsNoWordOfIt(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*run.Run){
		"a private project": func(*run.Run) {},
		"all public":        func(r *run.Run) { publicRun(t, r, "repos/app") },
		// Nothing is read for this in a private project, so a file that cannot be read stops no run there.
		"a private project whose .gitmodules cannot be read": func(r *run.Run) { breakModules(t, r.Project) },
	} {
		r := start(t, "unattended", "", changeWithGates, changeScript)
		startedOn(r)
		change(r)
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("%s: Advance() = %+v, %v", name, out, err)
		}
		for _, gate := range []string{"proposal-gate", "spec-gate", "plan-gate"} {
			if text := saidAt(t, r, gate); strings.Contains(text, "private") {
				t.Errorf("%s: %s says\n%s", name, gate, text)
			}
		}
		raw, err := os.ReadFile(filepath.Join(r.Dir, "run.json"))
		if err != nil || strings.Contains(string(raw), `"private"`) || strings.Contains(ledgerText(t, r), "private") {
			t.Errorf("%s: the run keeps a word of it (%v)", name, err)
		}
	}
}

// What a part of the plan reads of a private repository is in the gate file with that part, and with no person at the gate the ledger and the
// run have it too.
func TestARunThatNobodyWatchesKeepsWhichPrivateFilesAPartReads(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(web, needs(api, "openapi.yaml")))
	r := startRealms(t, partsSetup(t, "unattended", p, "", func(o *realmsSetup) {
		built := o.built
		o.built = func(dir string) { built(dir); makePublic(t, dir, web) }
		o.nodes = deltaNodes + planScratch + planGate + partNodes
	}))
	r.State.Position = slices.IndexFunc(r.Nodes(), func(n schema.Node) bool { return n.ID == "plan-gate" })
	raw, err := json.Marshal(p)
	if err == nil {
		err = keepOutput(r, "plan", schema.ContractPlan, raw, 1)
	}
	if err != nil {
		t.Fatal(err)
	}
	said := privateAtGate(bg, r, r.Nodes()[r.State.Position])
	want := []string{fmt.Sprintf(`%q is private and %q is public: the session that writes %q reads these files of %q: "openapi.yaml"`, api, web, web, api) + lookAtTheChange}
	if !slices.Equal(said.kept(), want) || said.section("so far\n") != "so far\n" {
		t.Errorf("privateAtGate() = %+v, want the files %q, which the section leaves to the part", said, want)
	}
}

// The contract of a private repository that the session of a public one gets is said at the plan gate, as files that a part needs are.
func TestTheGateSaysThatAPrivateContractReachesAPublicRepository(t *testing.T) {
	t.Parallel()
	const line = `"repos/api" is private and "repos/web" is public: the session that writes "repos/web" reads these files of "repos/api": "openapi.yaml". What it reads can end up in the code, the tests and the documents that it writes: look at the change for it before you push.`
	for name, c := range map[string]struct {
		public []string
		nodes  string
		want   bool
	}{
		"the website is public":  {[]string{"repos/web"}, apiContractNodes, true},
		"both are":               {[]string{"repos/web", "repos/api"}, apiContractNodes, false},
		"neither is":             {nil, apiContractNodes, false},
		"no session is given it": {[]string{"repos/web"}, strings.ReplaceAll(apiContractNodes, "api_contract, ", ""), false},
	} {
		for _, mode := range []string{"unattended", "step-by-step"} {
			r := startRealms(t, realmsSetup{mode: mode, nodes: planScratch + planGate + c.nodes, realms: contractRealms("true"),
				script: withPlan(planOf(taskOf("p-T001", "repos/web", "S")), "steps: {}\n"), sandbox: &sandboxfake.Sandbox{},
				leaves: map[string]string{"repos/web": "midgard-react", "repos/api": "helheim-go"}, consumes: map[string][]string{"repos/web": {"repos/api"}},
				built: func(dir string) { makePublic(t, dir, c.public...) }})
			_, _ = Advance(bg, r) // past the gate, an unattended run fails at the loops, which have no script
			if got := strings.Contains(saidAt(t, r, "plan-gate"), line); got != c.want {
				t.Errorf("%s, %s: the gate says it: %v, want %v\n%s", name, mode, got, c.want, saidAt(t, r, "plan-gate"))
			}
			if kept := slices.ContainsFunc(r.State.Private["plan-gate"], func(s string) bool { return strings.HasPrefix(s, line) }); kept != (c.want && mode == "unattended") {
				t.Errorf("%s, %s: the run keeps %q", name, mode, r.State.Private)
			}
		}
	}
}

// breakModules leaves a .gitmodules in dir that git cannot read, in no commit.
func breakModules(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".gitmodules"), []byte("[submodule \"repos/app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// In a public project the names may be impossible to read. The run says that it cannot tell, and goes on.
func TestNamesThatCannotBeReadStopNoRun(t *testing.T) {
	t.Parallel()
	r := start(t, "unattended", "", changeWithGates, changeScript)
	startedOn(r)
	publicRun(t, r)
	breakModules(t, r.Project)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	const unknown = "Odin can't tell whether the documents of "
	for _, gate := range []string{"proposal-gate", "spec-gate", "plan-gate"} {
		if text := saidAt(t, r, gate); !strings.Contains(text, unknown+"this run name a private repository: ") || !strings.Contains(text, ".gitmodules") {
			t.Errorf("%s says\n%s", gate, text)
		}
		if said := r.State.Private[gate]; len(said) != 1 || !strings.HasPrefix(said[0], unknown) {
			t.Errorf("the run keeps %q of %s", said, gate)
		}
	}
	for _, e := range eventsNamed(t, r, gungnir.EventDocsPublished) {
		if !strings.HasSuffix(e.Note, "; Odin can't tell whether they name a private repository") {
			t.Errorf("docs_published of %s says %q", e.Node, e.Note)
		}
	}
}
