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

func saidAt(t *testing.T, r *run.Run, gate string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", gate+"-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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
