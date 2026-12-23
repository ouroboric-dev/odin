package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A realm's pack may give a leaf two shapes; the realm_rules input gives the rules of each, under its own heading.

const (
	apiShapeHeading  = "### Realm vanaheim-toy 0.1.0: a leaf that consumes a leaf\n"
	siteShapeHeading = "### Realm vanaheim-toy 0.1.0: a standalone leaf, one that consumes no leaf\n"
)

// shapedRealm is vanaheim-toy 0.1.0, whose two templates hold different rules files.
func shapedRealm() realmFiles {
	rf := standaloneInitRealm()
	rf.files["templates/api/AGENTS.md"] = "# AGENTS.md\n\n- Rule of the API shape.\n"
	rf.files["templates/site/AGENTS.md"] = "# AGENTS.md\n\n- Rule of the site shape.\n"
	return rf
}

func siteSpec(t *testing.T) string {
	t.Helper()
	return scriptOutput(t, schema.ContractSpec, schema.Spec{Title: "Site", Slug: "site", Summary: "A site.", Architecture: "One leaf.",
		Interfaces: "None.", DataModel: "None.", AcceptanceCriteria: "It shows.", Security: "Public.", Testing: "Unit tests.",
		Decisions: []schema.Decided{}, Deviations: []schema.Deviation{}, Leaves: schema.Leaves{Leaves: map[string]schema.LeafSpec{
			"apps/site": {Realm: "vanaheim-toy", RealmVersion: "0.1.0", Description: "The site."},
		}}})
}

// shapeRun starts rulesNodes on a store of the shaped realm; leaves are the leaves already made ("after init").
func shapeRun(t *testing.T, mode string, leaves map[string]string, rf realmFiles) *run.Run {
	t.Helper()
	return startRealms(t, realmsSetup{mode: mode, nodes: rulesNodes, leaves: leaves,
		script: "steps:\n" + step("spec", siteSpec(t)) + step("plan", "'"+planDone+"'"),
		realms: []realmFiles{rulesGraph(), rf}})
}

func advanceShape(t *testing.T, r *run.Run) {
	t.Helper()
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done", out, err)
	}
}

func TestAPlanSessionBeforeInitGetsBothShapesAndASessionAfterGetsTheLeafsShape(t *testing.T) {
	t.Parallel()
	r := shapeRun(t, "", nil, shapedRealm())
	advanceShape(t, r)
	plan := realmRulesSection(t, promptOf(t, r, "plan-1"))
	leaves := "Its leaves in this product: `apps/site`.\n\n"
	api := apiShapeHeading + "\n" + leaves + "The rules file `templates/api/AGENTS.md`:\n\n```markdown\n# AGENTS.md\n\n- Rule of the API shape.\n```\n"
	site := siteShapeHeading + "\n" + leaves + "The rules file `templates/site/AGENTS.md`:\n\n```markdown\n# AGENTS.md\n\n- Rule of the site shape.\n```\n"
	if !strings.Contains(plan, api+"\n"+site) {
		t.Errorf("the plan's section lacks the API part then the standalone part:\n%s", plan)
	}
	for _, key := range []string{"vanaheim-toy:templates/api/AGENTS.md", "vanaheim-toy:templates/site/AGENTS.md"} {
		if r.State.PromptSHA256[key] == "" {
			t.Errorf("run.json keeps no hash of %s: %v", key, r.State.PromptSHA256)
		}
	}

	// After init the leaf exists and consumes nothing: its own shape alone.
	r = shapeRun(t, "", map[string]string{"apps/site": "vanaheim-toy"}, shapedRealm())
	advanceShape(t, r)
	plan = realmRulesSection(t, promptOf(t, r, "plan-1"))
	if !strings.Contains(plan, site) || strings.Contains(plan, "a leaf that consumes a leaf") || strings.Contains(plan, "Rule of the API shape") {
		t.Errorf("the plan's section after init is not the standalone part alone:\n%s", plan)
	}
}

func TestASessionWithNoSpecGetsBothShapesWithNoLeavesLine(t *testing.T) {
	t.Parallel()
	r := shapeRun(t, "", nil, shapedRealm())
	advanceShape(t, r)
	spec := realmRulesSection(t, promptOf(t, r, "spec-1"))
	a, s := strings.Index(spec, apiShapeHeading), strings.Index(spec, siteShapeHeading)
	if a < 0 || s < 0 || a > s || strings.Contains(spec, "Its leaves in this product") {
		t.Errorf("the spec's section (api at %d, site at %d) is not both shapes with no leaves line:\n%s", a, s, spec)
	}
}

func TestARealmWithoutTheBlockKeepsItsPlainHeading(t *testing.T) {
	t.Parallel()
	rf := ruledRealm("vanaheim-toy", "0.1.0", apiRule)
	r := shapeRun(t, "", nil, rf)
	advanceShape(t, r)
	plan := realmRulesSection(t, promptOf(t, r, "plan-1"))
	want := rulesPreamble + rulesOfTheLeaves + "\n### Realm vanaheim-toy 0.1.0\n\nIts leaves in this product: `apps/site`.\n\nThe rules file `templates/leaf/AGENTS.md`:\n\n```markdown\n# AGENTS.md\n\n- " + apiRule + "\n```\n"
	if !strings.HasPrefix(plan, want) || strings.Contains(plan, ": a ") {
		t.Errorf("the section = %q; want it to start with %q", plan, want)
	}
}

func TestAStandaloneTemplateWithNoRulesFileIsNamedSo(t *testing.T) {
	t.Parallel()
	rf := shapedRealm()
	delete(rf.files, "templates/site/AGENTS.md")
	r := shapeRun(t, "", nil, rf)
	advanceShape(t, r)
	want := siteShapeHeading + "\nIts leaves in this product: `apps/site`.\n\nThis realm's template has no rules file (`templates/site/AGENTS.md`).\n"
	if got := realmRulesSection(t, promptOf(t, r, "plan-1")); !strings.Contains(got, want) {
		t.Errorf("the section lacks %q:\n%s", want, got)
	}
}

func TestTwoRulesFilesOf20KBAreBothGivenWhole(t *testing.T) {
	t.Parallel()
	rf := shapedRealm()
	a := "# API\n" + strings.Repeat("a", 20<<10) + "\n"
	b := "# Site\n" + strings.Repeat("b", 20<<10) + "\n"
	rf.files["templates/api/AGENTS.md"], rf.files["templates/site/AGENTS.md"] = a, b
	r := shapeRun(t, "", nil, rf)
	advanceShape(t, r)
	got := realmRulesSection(t, promptOf(t, r, "plan-1"))
	if !strings.Contains(got, a) || !strings.Contains(got, b) {
		t.Errorf("the section does not hold both files whole (%d bytes)", len(got))
	}
}

func TestAStandaloneRulesFileOver32KBFailsTheNodeNamingIt(t *testing.T) {
	t.Parallel()
	rf := shapedRealm()
	rf.files["templates/site/AGENTS.md"] = "# Site\n" + strings.Repeat("b", 33<<10) + "\n"
	r := shapeRun(t, "", nil, rf)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want a failed node", out, err)
	}
	for _, want := range []string{"node spec needs realm_rules", filepath.Join("vanaheim-toy", "templates", "site", "AGENTS.md"), "32 KB"} {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the failure lacks %q: %v", want, out.Err)
		}
	}
}

func TestAStandaloneRulesFileThatChangedDuringTheRunFailsTheNode(t *testing.T) {
	t.Parallel()
	r := shapeRun(t, "step-by-step", nil, shapedRealm())
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "spec-seen" {
		t.Fatalf("Advance() = %+v, %v; want a stop at the gate after the spec", out, err)
	}
	if r.State.PromptSHA256["vanaheim-toy:templates/site/AGENTS.md"] == "" {
		t.Fatalf("run.json keeps no hash of the standalone rules file: %v", r.State.PromptSHA256)
	}
	file := filepath.Join(realmDir(r, "vanaheim-toy"), "templates", "site", "AGENTS.md")
	if err := os.WriteFile(file, []byte("# AGENTS.md\n\n- Another rule.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Approve(context.Background(), r, "spec-seen", Note(r, "spec-seen", "")); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the plan node failed", out, err)
	}
	for _, want := range []string{"vanaheim-toy:templates/site/AGENTS.md", "changed during the run"} {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the failure lacks %q: %v", want, out.Err)
		}
	}
}

func TestTheStandaloneShapeOfARealmWithNoBlockIsAnError(t *testing.T) {
	t.Parallel()
	r := shapeRun(t, "", nil, ruledRealm("vanaheim-toy", "0.1.0", apiRule))
	if _, err := r.ShapeRules("vanaheim-toy", true); err == nil || !strings.Contains(err.Error(), "standalone") {
		t.Errorf("ShapeRules(standalone) error = %v; want one naming the missing shape", err)
	}
}
