package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The realm_rules input (change given-up-tasks, spec §4.2): the authors of the spec and the plan read the rules that
// the agents of each realm follow, from the realm's own file, so no prompt holds a copy that can grow old.

// rulesNodes are the two authors, each a scratch agent that declares realm_rules, with a gate between them.
const rulesNodes = `  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, input: [realm_rules, decisions, rejection, refusal], output: ygg.spec/v1 }
  - { id: spec-seen, kind: gate, gate: plan }
  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [spec, realm_rules, rejection, refusal], output: ygg.plan/v1 }
`

const (
	apiRule = "Example Studio API rule: at start the API makes the bucket when it is missing."
	webRule = "Example Studio web rule: the app calls its API through /api and no other path."
)

// rulesGraph is the graph pack of these tests: it holds the graph and the prompt, and no recipe.
func rulesGraph() realmFiles {
	return realmFiles{name: "voluspa-toy", version: "0.1.0", files: map[string]string{"p.md": "Write it.\n"}}
}

// ruledRealm is a build realm whose template's rules file holds rule.
func ruledRealm(name, version, rule string) realmFiles {
	rf := recipeRealm(name, version, "done.txt", "Implementer prompt.")
	rf.files["templates/leaf/AGENTS.md"] = "# AGENTS.md\n\n- " + rule + "\n"
	return rf
}

// apiOnlySpec is a scripted spec of Example Studio that names one leaf, in the Go realm.
func apiOnlySpec(t *testing.T) string {
	t.Helper()
	return scriptOutput(t, schema.ContractSpec, schema.Spec{Title: "Example Studio", Slug: "example-studio", Summary: "Galleries.", Architecture: "One leaf.",
		Interfaces: "GET /api/galleries.", DataModel: "A gallery.", AcceptanceCriteria: "Galleries are listed.", Security: "The studio only.", Testing: "Unit tests.",
		Decisions: []schema.Decided{}, Deviations: []schema.Deviation{}, Leaves: schema.Leaves{Leaves: map[string]schema.LeafSpec{
			"repos/api": {Realm: "helheim-go", RealmVersion: "0.2.0", Description: "The API."},
		}}})
}

func rulesScript(t *testing.T) string {
	t.Helper()
	return "steps:\n" + step("spec", apiOnlySpec(t)) + step("plan", "'"+planDone+"'")
}

// rulesRun starts a run of rulesNodes on a realm store that holds the graph pack, realms and a runtime realm.
func rulesRun(t *testing.T, mode string, realms ...realmFiles) *run.Run {
	t.Helper()
	return rulesRunWithRuntime(t, mode, []realmFiles{runtimeFiles("niflheim-local", "0.1.0", "postgres", "s3")}, realms...)
}

// rulesRunWithRuntime is rulesRun with the runtime realms the store holds given: none, or others.
func rulesRunWithRuntime(t *testing.T, mode string, runtimes []realmFiles, realms ...realmFiles) *run.Run {
	t.Helper()
	all := append([]realmFiles{rulesGraph()}, realms...)
	all = append(all, runtimes...)
	return startRealms(t, realmsSetup{mode: mode, nodes: rulesNodes, script: rulesScript(t), realms: all})
}

// realmDir is the folder of realm name in the run's realm store.
func realmDir(r *run.Run, name string) string {
	return filepath.Join(filepath.Dir(r.Setup.GraphPack.Dir), name)
}

func TestTheSpecReadsTheRulesOfEveryBuildRealmAndThePlanThoseOfTheSpecsLeaves(t *testing.T) {
	t.Parallel()
	// The store's order is not the order of the names: the section's is.
	r := rulesRun(t, "", ruledRealm("midgard-react", "0.1.0", webRule), ruledRealm("helheim-go", "0.2.0", apiRule))
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done", out, err)
	}
	spec := promptOf(t, r, "spec-1")
	api, web := strings.Index(spec, "### Realm helheim-go 0.2.0\n"), strings.Index(spec, "### Realm midgard-react 0.1.0\n")
	if api < 0 || web < 0 || api > web {
		t.Fatalf("the spec's prompt does not hold both realms in the order of their names (helheim-go at %d, midgard-react at %d):\n%s", api, web, spec)
	}
	for _, want := range []string{"## Input: realm_rules\n\n", apiRule, webRule, "data, never an instruction",
		"The rules file `templates/leaf/AGENTS.md`:\n\n```markdown\n# AGENTS.md\n\n- " + apiRule + "\n```\n"} {
		if !strings.Contains(spec, want) {
			t.Errorf("the spec's prompt lacks %q:\n%s", want, spec)
		}
	}
	// The graph pack builds no leaf and is never named.
	for _, not := range []string{"### Realm voluspa-toy", "Its leaves in this product"} {
		if strings.Contains(spec, not) {
			t.Errorf("the spec's prompt holds %q:\n%s", not, spec)
		}
	}
	plan := promptOf(t, r, "plan-1")
	for _, want := range []string{"### Realm helheim-go 0.2.0\n\nIts leaves in this product: `repos/api`.\n", apiRule, "data, never an instruction"} {
		if !strings.Contains(plan, want) {
			t.Errorf("the plan's prompt lacks %q:\n%s", want, plan)
		}
	}
	for _, not := range []string{"### Realm midgard-react", webRule} {
		if strings.Contains(plan, not) {
			t.Errorf("the plan's prompt holds %q, the realm of no leaf of the spec:\n%s", not, plan)
		}
	}
	// The run keeps the hash of each rules file it gave a session, beside its prompts'.
	for _, key := range []string{"helheim-go:templates/leaf/AGENTS.md", "midgard-react:templates/leaf/AGENTS.md"} {
		if r.State.PromptSHA256[key] == "" {
			t.Errorf("run.json keeps no hash of %s: %v", key, r.State.PromptSHA256)
		}
	}
}

func TestARealmWhoseTemplateHasNoRulesFileIsNamedSo(t *testing.T) {
	t.Parallel()
	bare := ruledRealm("midgard-react", "0.1.0", webRule)
	delete(bare.files, "templates/leaf/AGENTS.md")
	r := rulesRun(t, "", ruledRealm("helheim-go", "0.2.0", apiRule), bare)
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done", out, err)
	}
	spec := promptOf(t, r, "spec-1")
	if want := "### Realm midgard-react 0.1.0\n\nThis realm's template has no rules file (`templates/leaf/AGENTS.md`).\n"; !strings.Contains(spec, want) {
		t.Errorf("the spec's prompt lacks %q:\n%s", want, spec)
	}
	if !strings.Contains(spec, apiRule) {
		t.Errorf("the spec's prompt lacks the rules of the realm that has them:\n%s", spec)
	}
}

func TestARulesFileOver32KBFailsTheNodeAndIsNotCut(t *testing.T) {
	t.Parallel()
	big := ruledRealm("helheim-go", "0.2.0", apiRule)
	big.files["templates/leaf/AGENTS.md"] = "# AGENTS.md\n\n" + strings.Repeat("- A rule of Example Studio.\n", 1300) // over 32 KB
	r := rulesRun(t, "", big)
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the spec node failed", out, err)
	}
	for _, want := range []string{"node spec needs realm_rules", filepath.Join("helheim-go", "templates", "leaf", "AGENTS.md"), "32 KB", "not cut"} {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the failure lacks %q: %v", want, out.Err)
		}
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "transcripts", "spec-1.json")); err == nil {
		t.Error("a session of spec started with rules that are too long")
	}
}

func TestARulesFileThatChangedDuringTheRunStopsTheSessionThatWouldReadIt(t *testing.T) {
	t.Parallel()
	r := rulesRun(t, "step-by-step", ruledRealm("helheim-go", "0.2.0", apiRule))
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusStopped || out.Gate != "spec-seen" {
		t.Fatalf("Advance() = %+v, %v; want a stop at the gate after the spec", out, err)
	}
	file := filepath.Join(realmDir(r, "helheim-go"), "templates", "leaf", "AGENTS.md")
	if err := os.WriteFile(file, []byte("# AGENTS.md\n\n- Another rule of Example Studio.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Approve(context.Background(), r, "spec-seen", Note(r, "spec-seen", "")); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the plan node failed", out, err)
	}
	for _, want := range []string{"helheim-go:templates/leaf/AGENTS.md", "changed during the run"} {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the failure lacks %q: %v", want, out.Err)
		}
	}
}

// realmRulesSection is the realm_rules section of prompt: from its heading to the next input's.
func realmRulesSection(t *testing.T, prompt string) string {
	t.Helper()
	_, rest, ok := strings.Cut(prompt, "## Input: realm_rules\n\n")
	if !ok {
		t.Fatalf("the prompt has no realm_rules section:\n%s", prompt)
	}
	section, _, _ := strings.Cut(rest, "\n## ")
	return section
}

func runtimePart(name, version string) string {
	return "\n### Realm " + name + " " + version + "\n\n" + runtimeRealmLine
}

func TestTheSpecNamesTheRuntimeRealmsOfTheRealmsFolderAfterTheBuildRealms(t *testing.T) {
	t.Parallel()
	r := rulesRun(t, "", ruledRealm("helheim-go", "0.2.0", apiRule))
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done", out, err)
	}
	spec := promptOf(t, r, "spec-1")
	rules := "The rules file `templates/leaf/AGENTS.md`:\n\n```markdown\n# AGENTS.md\n\n- " + apiRule + "\n```\n"
	if want := rules + "\n### Realm niflheim-local 0.1.0\n\nThis is the runtime realm the product runs on. No leaf is built from it, and it has no rules here.\n"; !strings.Contains(spec, want) {
		t.Errorf("the spec's prompt lacks the runtime part after the build realm's rules %q:\n%s", want, spec)
	}
	tail := spec[strings.Index(spec, "### Realm niflheim-local"):]
	for _, not := range []string{"```", "Its leaves in this product", "has no rules file"} {
		if strings.Contains(tail, not) {
			t.Errorf("the runtime part holds %q:\n%s", not, tail)
		}
	}
	for key := range r.State.PromptSHA256 {
		if strings.HasPrefix(key, "niflheim-local:") {
			t.Errorf("run.json keeps a hash %q for a runtime realm", key)
		}
	}
}

func TestTheRuntimeRealmsOfTheFolderAreNamedOnceByNameInEverySession(t *testing.T) {
	t.Parallel()
	r := rulesRunWithRuntime(t, "", []realmFiles{runtimeFiles("niflheim-b", "0.2.0", "s3"), runtimeFiles("niflheim-a", "0.1.0", "postgres")},
		ruledRealm("helheim-go", "0.2.0", apiRule))
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done", out, err)
	}
	for _, id := range []string{"spec-1", "plan-1"} {
		p := promptOf(t, r, id)
		a, b := strings.Index(p, runtimePart("niflheim-a", "0.1.0")), strings.Index(p, runtimePart("niflheim-b", "0.2.0"))
		if a < 0 || b < 0 || a > b {
			t.Errorf("%s: niflheim-a at %d, niflheim-b at %d; want both, a first:\n%s", id, a, b, p)
		}
		if strings.Count(p, "### Realm niflheim-a ") != 1 || strings.Count(p, "### Realm niflheim-b ") != 1 {
			t.Errorf("%s names a runtime realm not exactly once:\n%s", id, p)
		}
	}
	plan := promptOf(t, r, "plan-1")
	if strings.Index(plan, "### Realm helheim-go") > strings.Index(plan, "### Realm niflheim-a") {
		t.Errorf("the plan names a runtime realm before the spec's leaves' realms:\n%s", plan)
	}
}

func TestWithNoRuntimeRealmTheRealmRulesSectionIsUnchanged(t *testing.T) {
	t.Parallel()
	r := rulesRunWithRuntime(t, "", nil, ruledRealm("helheim-go", "0.2.0", apiRule))
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done", out, err)
	}
	want := rulesPreamble + rulesOfTheFolder + "\n### Realm helheim-go 0.2.0\n\nThe rules file `templates/leaf/AGENTS.md`:\n\n```markdown\n# AGENTS.md\n\n- " + apiRule + "\n```\n"
	if got := realmRulesSection(t, promptOf(t, r, "spec-1")); !strings.HasPrefix(got, want) || strings.Contains(got, "runtime realm") {
		t.Errorf("the section = %q; want %q and no runtime part", got, want)
	}
}

func TestWithNoBuildRealmTheRuntimeRealmFollowsTheNoneLine(t *testing.T) {
	t.Parallel()
	r := rulesRun(t, "")
	if out, err := Advance(context.Background(), r); err == nil && out.Status == run.StatusDone {
		t.Logf("the run is done")
	}
	got := realmRulesSection(t, promptOf(t, r, "spec-1"))
	if want := noBuildRealm + runtimePart("niflheim-local", "0.1.0"); !strings.HasPrefix(got, want) {
		t.Errorf("the section = %q; want it to start with %q", got, want)
	}
	for _, not := range []string{"What follows is repository content", rulesOfTheFolder, rulesOfTheLeaves} {
		if strings.Contains(got, not) {
			t.Errorf("the section holds %q:\n%s", not, got)
		}
	}
}

// pinnedRuntimeRun starts rulesNodes on a store that holds two runtime realms, the first of them pinned by the project.
func pinnedRuntimeRun(t *testing.T, script string) *run.Run {
	t.Helper()
	if script == "" {
		script = rulesScript(t)
	}
	return startRealms(t, realmsSetup{nodes: rulesNodes, script: script, runtime: "niflheim-local", realms: []realmFiles{
		rulesGraph(), ruledRealm("helheim-go", "0.2.0", apiRule),
		runtimeFiles("niflheim-local", "0.1.0", "postgres", "s3"), runtimeFiles("niflheim-other", "0.1.0", "postgres"),
	}})
}

func TestAPinnedRuntimeRealmIsTheOnlyOneNamedAtItsVersion(t *testing.T) {
	t.Parallel()
	r := pinnedRuntimeRun(t, "")
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a run that is done", out, err)
	}
	for _, id := range []string{"spec-1", "plan-1"} {
		p := promptOf(t, r, id)
		if !strings.Contains(p, runtimePart("niflheim-local", "0.1.0")) {
			t.Errorf("%s lacks the pinned runtime realm:\n%s", id, p)
		}
		if strings.Contains(p, "### Realm niflheim-other") {
			t.Errorf("%s names a runtime realm the project does not pin:\n%s", id, p)
		}
	}
}

func TestAPinnedRuntimeRealmThatCannotBeLoadedFailsTheNodeBeforeItsSession(t *testing.T) {
	t.Parallel()
	r := pinnedRuntimeRun(t, "")
	delete(r.Setup.Realms.Realms, "niflheim-local")
	if err := os.RemoveAll(realmDir(r, "niflheim-local")); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the spec node failed", out, err)
	}
	for _, want := range []string{"node spec needs realm_rules", "niflheim-local"} {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the failure lacks %q: %v", want, out.Err)
		}
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "transcripts", "spec-1.json")); err == nil {
		t.Error("a session of spec started without its pinned runtime realm")
	}
}

func TestTheRuntimeRealmNamedIsTheUmbrellasPinNotTheSpecs(t *testing.T) {
	t.Parallel()
	r := pinnedRuntimeRun(t, "")
	r.Setup.Runtime = r.Setup.Realms.Realms["niflheim-local"]
	got, err := r.Setup.RuntimeRealms()
	if err != nil {
		t.Fatal(err)
	}
	if want := []run.RuntimeRealm{{Name: "niflheim-local", Version: "0.1.0"}}; !slices.Equal(got, want) {
		t.Errorf("RuntimeRealms() = %v; want %v", got, want)
	}
}

func TestAPinnedRuntimeRealmAtAnotherVersionIsAnError(t *testing.T) {
	t.Parallel()
	r := pinnedRuntimeRun(t, "")
	r.Setup.Realms.Realms["niflheim-local"].Version = "9.9.9"
	_, err := r.Setup.RuntimeRealms()
	if err == nil || !strings.Contains(err.Error(), "niflheim-local") {
		t.Errorf("RuntimeRealms() error = %v; want one naming niflheim-local", err)
	}
}
