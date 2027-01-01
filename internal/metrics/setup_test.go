package metrics

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/skills"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// setupFake is a run whose run.json keeps the hashes of its prompts and skills, with a factory.yaml that sets a
// role's reasoning and a session that names its CLI's version. Its graph pack's folder does not exist: the record
// reads the hashes the run kept, never the files.
func setupFake(t *testing.T) *fake {
	t.Helper()
	config := filepath.Join(t.TempDir(), "factory.yaml")
	body := "roles:\n  planner: { agent: scripted, model: none, options: { script: s.yaml }, reasoning: low }\n" +
		"  implementer: { agent: scripted, model: none, options: { script: s.yaml } }\n" +
		"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n"
	if err := os.WriteFile(config, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFake(t)
	st := f.State
	st.Graph, st.GraphDir, st.GraphPackSHA256 = "toy", filepath.Join(t.TempDir(), "gone"), strings.Repeat("9", 64)
	st.ConfigPath, st.ConfigSHA256 = config, sum([]byte(body))
	st.Factory = "v0.9.0-test"
	st.Roles = map[string]run.RoleRecord{"planner": {Agent: "scripted", Model: "none"}, "implementer": {Agent: "scripted", Model: "none"}}
	st.Realms = map[string]run.RealmRecord{"helheim-go": {Version: "0.1.0", Dir: "/nowhere", SHA256: strings.Repeat("ab", 32)}}
	st.PromptSHA256 = map[string]string{"prompts/design.md": strings.Repeat("1", 64), "helheim-go:prompts/implementer.md": strings.Repeat("2", 64)}
	st.SkillSHA256 = map[string]string{"ponytail-review": strings.Repeat("3", 64), "house-style": strings.Repeat("cd", 32)}
	f.log(0, gungnir.Event{Name: gungnir.EventRunStarted, FactoryVersion: "v0.9.0-test"})
	ev := session("build", "implementer", "scripted", "none", 10, 1, 1, 0, false)
	ev.CLIVersion = "2.1.0 (Claude Code)"
	f.log(1, ev)
	return f
}

func TestTheRecordHoldsTheSetup(t *testing.T) {
	f := setupFake(t)
	r := mustCollect(t, f.done())
	s := r.Setup
	if got := s.Roles["planner"]; got != (RoleSetup{Agent: "scripted", Model: "none", Reasoning: "low"}) {
		t.Errorf("roles[planner] = %+v", got)
	}
	if got := s.Roles["implementer"]; got != (RoleSetup{Agent: "scripted", Model: "none", CLIVersion: "2.1.0 (Claude Code)"}) {
		t.Errorf("roles[implementer] = %+v", got)
	}
	if s.Graph["toy"] != f.State.GraphPackSHA256 || len(s.Graph) != 1 {
		t.Errorf("graph = %v, want the pack's hash", s.Graph)
	}
	if !maps.Equal(s.Prompts, f.State.PromptSHA256) {
		t.Errorf("prompts = %v, want the hashes run.json keeps, %v", s.Prompts, f.State.PromptSHA256)
	}
	if !maps.Equal(s.Skills, f.State.SkillSHA256) {
		t.Errorf("skills = %v, want the hashes run.json keeps, %v", s.Skills, f.State.SkillSHA256)
	}
	if s.Realms["helheim-go"] != strings.Repeat("ab", 32) {
		t.Errorf("realms = %v", s.Realms)
	}
	if s.Factory != "v0.9.0-test" {
		t.Errorf("factory = %q", s.Factory)
	}
	if len(r.Warnings) != 0 {
		t.Errorf("warnings = %v", r.Warnings)
	}

	// A prompt's hash changes in run.json, as a run on another prompt records it: the record follows.
	f.State.PromptSHA256["prompts/design.md"] = strings.Repeat("4", 64)
	if got := mustCollect(t, f.done()).Setup.Prompts["prompts/design.md"]; got != strings.Repeat("4", 64) {
		t.Errorf("prompts/design.md = %s after its hash changed", got)
	}
}

// A run from before run.json kept the hashes of its prompts and skills has none in its record, which says why.
func TestARunThatKeptNoPromptHashesSaysSo(t *testing.T) {
	f := setupFake(t)
	f.State.PromptSHA256, f.State.SkillSHA256 = nil, nil
	r := mustCollect(t, f.done())
	if len(r.Setup.Prompts) != 0 || len(r.Setup.Skills) != 0 {
		t.Errorf("prompts %v, skills %v; want none", r.Setup.Prompts, r.Setup.Skills)
	}
	if !strings.Contains(strings.Join(r.Warnings, "\n"), "keeps no hash of its prompts") {
		t.Errorf("warnings = %v", r.Warnings)
	}
}

// A run started before run.json kept the hashes, and resumed by a build that keeps them, has the hashes of what it
// read after the resume only. The record names each prompt of the graph's nodes and each skill with none.
func TestARunWithPartialHashesNamesWhatHasNone(t *testing.T) {
	f := setupFake(t)
	toy, err := filepath.Abs("../../testdata/toy")
	if err != nil {
		t.Fatal(err)
	}
	graph, err := os.ReadFile(filepath.Join(toy, "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	f.State.GraphDir, f.State.GraphSHA256 = toy, sum(graph)
	f.State.PromptSHA256 = map[string]string{"prompts/design.md": strings.Repeat("1", 64), "prompts/build.md": strings.Repeat("2", 64)}
	f.State.Skills = skills.Record{Skills: []string{"house-style", "ponytail-review", "tdd"}}
	r := mustCollect(t, f.done())
	warned := strings.Join(r.Warnings, "\n")
	for _, want := range []string{"prompts/plan.md", "prompts/spec.md", "the skill tdd", "partial"} {
		if !strings.Contains(warned, want) {
			t.Errorf("warnings %q do not name %q", r.Warnings, want)
		}
	}
	for _, kept := range []string{"prompts/design.md", "prompts/build.md", "house-style", "ponytail-review"} {
		if strings.Contains(warned, kept) {
			t.Errorf("warnings %q name %s, which has its hash", r.Warnings, kept)
		}
	}

	// Every prompt and skill has its hash: no warning.
	f.State.PromptSHA256["prompts/plan.md"], f.State.PromptSHA256["prompts/spec.md"] = strings.Repeat("3", 64), strings.Repeat("4", 64)
	f.State.SkillSHA256["tdd"] = strings.Repeat("5", 64)
	if r := mustCollect(t, f.done()); len(r.Warnings) != 0 {
		t.Errorf("warnings = %v; want none, every hash is kept", r.Warnings)
	}

	// A graph.yaml that is not the one the run read cannot say what its prompts were: only the skills are named.
	delete(f.State.PromptSHA256, "prompts/plan.md")
	delete(f.State.SkillSHA256, "tdd")
	f.State.GraphSHA256 = strings.Repeat("0", 64)
	warned = strings.Join(mustCollect(t, f.done()).Warnings, "\n")
	if strings.Contains(warned, "prompts/plan.md") || !strings.Contains(warned, "the skill tdd") {
		t.Errorf("warnings %q; want the skill named and no prompt of a graph that changed", warned)
	}
}

// A library run's process comes from its process pack: one that is gone, or that no longer hashes as run.json
// recorded, is a warning and no process.
func TestAProcessPackThatChangedIsLeftOutWithAWarning(t *testing.T) {
	f := setupFake(t)
	pack := t.TempDir()
	doc := []byte(`{"schema":"ygg.process/v1","graph":"flow/short","version":"1.0.0","local":false,"parts":[],"params":[],"fingerprint":"` + strings.Repeat("a", 64) + `"}`)
	if err := os.WriteFile(filepath.Join(pack, "process.json"), doc, 0o644); err != nil {
		t.Fatal(err)
	}
	f.State.GraphDir, f.State.ProcessSHA256 = pack, sum(doc)
	if r := mustCollect(t, f.done()); r.Process == nil || r.Process.Graph != "flow/short" {
		t.Fatalf("process = %+v, want the pack's", r.Process)
	}
	check := func(name string) {
		t.Helper()
		r := mustCollect(t, f.done())
		if r.Process != nil || !strings.Contains(strings.Join(r.Warnings, "\n"), "the process is left out") {
			t.Errorf("%s: process = %+v, warnings = %v; want none, and the warning", name, r.Process, r.Warnings)
		}
	}
	f.State.ProcessSHA256 = strings.Repeat("0", 64)
	check("a changed pack")
	f.State.GraphDir = filepath.Join(t.TempDir(), "gone")
	check("a missing pack")
}

func TestTheRecordHoldsTheResourcesHashOfRunJSON(t *testing.T) {
	with := setupFake(t)
	want := strings.Repeat("5e", 32)
	with.State.ResourcesSHA256 = want
	r := mustCollect(t, with.done())
	if r.ResourcesSHA256 != want {
		t.Errorf("resources_sha256 = %q, want %q", r.ResourcesSHA256, want)
	}
	doc, err := Encode(r) // Encode validates against ygg.run-record/v1
	if err != nil {
		t.Fatalf("Encode() = %v", err)
	}
	if !strings.Contains(string(doc), `"resources_sha256": "`+want+`"`) {
		t.Errorf("the record lacks resources_sha256:\n%s", doc)
	}

	without := setupFake(t)
	doc, err = Encode(mustCollect(t, without.done()))
	if err != nil {
		t.Fatalf("Encode() = %v", err)
	}
	if strings.Contains(string(doc), "resources_sha256") {
		t.Errorf("a run with no resource files has resources_sha256:\n%s", doc)
	}
}

// A config that names a credential's command inside a repository is not read for the reasoning either.
func TestTheReasoningOfARefusedConfigIsLeftOut(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	config := filepath.Join(repo, "factory.yaml")
	body := "endpoints:\n  claude:\n    credential:\n      command: [op]\n" +
		"roles:\n  planner: { agent: scripted, model: none, options: { script: s.yaml }, reasoning: low }\n" +
		"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n"
	for path, text := range map[string]string{filepath.Join(repo, ".git"): "gitdir: elsewhere\n", config: body} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := &Run{}
	got := r.reasoning(&record{ConfigPath: config, ConfigSHA256: sum([]byte(body))})
	if len(got) != 0 || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "a credential's command may only be named") {
		t.Errorf("reasoning = %v, warnings %q; want none, and the refusal", got, r.Warnings)
	}
}

// The record of a run from before endpoints keeps its roles' reasoning.
func TestTheReasoningOfAnOldConfigIsRead(t *testing.T) {
	t.Parallel()
	config := filepath.Join(t.TempDir(), "factory.yaml")
	body := "credentials:\n  claude: { command: [op] }\nmodels:\n  file: /srv/models.yaml\n" +
		"roles:\n  planner: { agent: scripted, model: none, options: { script: s.yaml }, reasoning: low }\n" +
		"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n"
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &Run{}
	if got := r.reasoning(&record{ConfigPath: config, ConfigSHA256: sum([]byte(body))}); got["planner"] != "low" || len(r.Warnings) != 0 {
		t.Errorf("reasoning = %v, warnings %q; want low for planner", got, r.Warnings)
	}
}
