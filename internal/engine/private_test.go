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

// Who decides at a gate is told of a document that goes into a public repository and names a private one: at the last gate before it is
// published when no document before it named that repository, and of all of them at the plan gate.
func TestAGateSaysWhichDocumentsNameAPrivateRepository(t *testing.T) {
	t.Parallel()
	r := start(t, "step-by-step", "", changeWithGates, changeScript)
	startedOn(r)
	makePublic(t, r.Project)
	for _, gate := range []string{"proposal-gate", "spec-gate", "plan-gate"} {
		advanceTo(t, r, gate)
		text := saidAt(t, r, gate)
		first := `- "` + changeDir + `proposal.json", "` + changeDir + `proposal.md"`
		names := `go into a public repository and name "repos/app", which is private.`
		switch gate {
		case "proposal-gate":
			if !strings.Contains(text, privateHeading+"\n\n"+first+" "+names+"\n") || !strings.Contains(text, "reject with that as the reason") || !strings.Contains(text, "To go on as it is, approve.") {
				t.Errorf("%s says\n%s", gate, text)
			}
		case "spec-gate":
			if strings.Contains(text, privateHeading) {
				t.Errorf("%s says again what the gate before it said:\n%s", gate, text)
			}
		case "plan-gate":
			for _, want := range []string{privateHeading, first, `"` + changeDir + `delta.md"`, names} {
				if !strings.Contains(text, want) {
					t.Errorf("%s lacks %q:\n%s", gate, want, text)
				}
			}
		}
		if err := Approve(bg, r, gate, schema.Decisions{}); err != nil {
			t.Fatal(err)
		}
	}
}

// With no person at the gates the ledger has the line, and the run keeps it for its status and its report. The line of the publication
// names nothing: the evidence of a run has it whole.
func TestARunThatNobodyWatchesKeepsWhatItsDocumentsName(t *testing.T) {
	t.Parallel()
	r := start(t, "unattended", "", changeWithGates, changeScript)
	startedOn(r)
	makePublic(t, r.Project)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	const names = `name "repos/app", which is private.`
	noted := map[string]string{}
	for _, e := range eventsNamed(t, r, gungnir.EventGateAutoPassed) {
		noted[e.Node] = e.Note
	}
	if !strings.Contains(noted["proposal-gate"], names) || noted["spec-gate"] != "" || !strings.Contains(noted["plan-gate"], names) {
		t.Errorf("the notes of the gates are %q", noted)
	}
	for _, id := range []string{"proposal-docs", "spec-docs"} {
		if said := r.State.Private[id]; len(said) != 1 || !strings.Contains(said[0], names) {
			t.Errorf("the run keeps %q of %s", said, id)
		}
	}
	for _, e := range eventsNamed(t, r, gungnir.EventDocsPublished) {
		if strings.Contains(e.Note, "repos/app") || e.Node == "proposal-docs" && !strings.HasSuffix(e.Note, "; 2 of them name a private repository") {
			t.Errorf("docs_published of %s says %q", e.Node, e.Note)
		}
	}
}

// Nobody hears of it when the project is private, or when nothing in it is.
func TestAProjectWithNothingToTellGetsNoWordOfIt(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(string){
		"a private project": func(string) {},
		"all public":        func(dir string) { makePublic(t, dir, "repos/app") },
	} {
		r := start(t, "unattended", "", changeWithGates, changeScript)
		startedOn(r)
		change(r.Project)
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
	said, err := privateAtGate(bg, r, r.Nodes()[r.State.Position])
	want := []string{fmt.Sprintf(`%q is private and %q is public: the session that writes %q reads these files of %q: "openapi.yaml"`, api, web, web, api)}
	if err != nil || !slices.Equal(said.read(), want) || said.section("so far\n") != "so far\n" {
		t.Errorf("privateAtGate() = %+v, %v, want the files %q, which the section leaves to the part", said, err, want)
	}
}

// The contract of a private repository that the session of a public one gets is said at the plan gate, as files that a part needs are.
func TestTheGateSaysThatAPrivateContractReachesAPublicRepository(t *testing.T) {
	t.Parallel()
	const line = `"repos/api" is private and "repos/web" is public: the session that writes "repos/web" reads these files of "repos/api": "openapi.yaml"`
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
