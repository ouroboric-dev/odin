package engine

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/starter/startertest"
)

// ownFiles are files as a realm has them for itself: at its top, in docs/ and in .github/, and the one that names the layer above. Most have the name of a file that a run does read
// elsewhere, in a template or in a repository.
var ownFiles = []string{"README.md", "AGENTS.md", "CLAUDE.md", "LICENSE", "REUSE.toml", "guardrails.yaml", "umbrella.yaml", "factory.yaml", "compose.yaml", "Containerfile",
	"Makefile", "go.mod", "pack_test.go", ".gitignore", ".gitmodules", ".dockerignore", ".gitleaks.toml", ".golangci.yml", ".pre-commit-config.yaml", ".env.example", "implementer.md", "steps.txt",
	"docs/architecture.md", "docs/CODEOWNERS", "docs/leaves.yaml", ".github/CODEOWNERS", ".github/workflows/ci.yml", ".ygg/guardrails/hierarchy.yaml"}

// ownRealms are the starter fixtures' realms, and what they lack of a real one: an image with its own acceptance stage, step patterns, the
// lists and the rules of a leaf. No name in a pack.yaml is one of ownFiles.
func ownRealms(t *testing.T) []realmFiles {
	t.Helper()
	rs := starterRealms(t)
	runtime, api, web := rs[1].files, rs[2].files, rs[3].files
	runtime["pack.yaml"] = strings.Replace(runtime["pack.yaml"], "start: start.sh", "start: templates/product/start.sh", 1)
	runtime["templates/product/start.sh"] = runtime["start.sh"]
	delete(runtime, "start.sh")
	for at, files := range map[string]map[string]string{"templates/api/": api, "templates/web/": web} {
		files["pack.yaml"] = strings.Replace(files["pack.yaml"], "first_commit: [README.md]", "first_commit: [NOTICE]", 1)
		files["pack.yaml"] += "sandbox:\n  build: devcontainer\n  target: stack\n  acceptance: { build: devcontainer, target: accept }\n"
		files["devcontainer/Containerfile"] = "FROM scratch AS stack\nCOPY checks/ /opt/ygg/checks/\nFROM stack AS accept\n"
		files["devcontainer/checks/static.sh"] = "exit 0\n"
		files["devcontainer/checks/steps.txt"] = "^I open the page$\n"
		for _, f := range []string{"NOTICE", "AGENTS.md", "guardrails.yaml", ".github/CODEOWNERS", ".github/workflows/ci.yml"} {
			files[at+f] = "# " + f + " of a leaf\n"
		}
		files[at+"guardrails.yaml"] = "schema: 1\nguarded: []\n"
	}
	web["pack.yaml"] += "scenarios: { check: [/opt/ygg/checks/static.sh], steps: devcontainer/checks/steps.txt }\n"
	return rs
}

// ownRun is a run over realms that made the leaves of Example Studio and waits at a gate.
func ownRun(t *testing.T, realms []realmFiles) *run.Run {
	t.Helper()
	dir, _ := designFixture(t)
	r := startRealms(t, realmsSetup{nodes: initNode + "  - { id: wait, kind: gate, gate: spec }\n", realms: realms, design: dir, roles: "gates:\n  spec: stop\n" + defaultRoles,
		script: "steps:\n  build:\n    - result: { status: ok, summary: built, output: '{\"summary\": \"done\"}' }\n    - result: { status: ok, summary: built, output: '{\"summary\": \"done\"}' }\n"})
	writeLeaves(t, r, exampleStudioLeaves)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != "wait" {
		t.Fatalf("Advance() = %+v, %v; want a stop at wait", out, err)
	}
	return r
}

// takenBy is all that the run r takes from its realms, by a name: every file of the project and its leaves, with what is in their
// guardrail lists, compose files and CI; and for each realm its pack.yaml with the checks, the files and the tags of its images, the step patterns, the rules
// for an agent and the prompt of a session.
func takenBy(t *testing.T, r *run.Run) map[string]string {
	t.Helper()
	out := map[string]string{}
	project := filepath.Base(r.Project)
	files := func(name, dir string) {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Name() == ".git" || d.Name() == ".factory" {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			b, err := os.ReadFile(p)
			rel, _ := filepath.Rel(dir, p)
			out[name+" "+filepath.ToSlash(rel)] = info.Mode().String() + " " + strings.ReplaceAll(strings.ReplaceAll(string(b), r.Project, "PROJECT"), project, "PROJECT")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	files("project", r.Project)
	if _, ok := r.Setup.Step("build"); !ok { // the test's own session, which the graph lacks
		r.Setup.Steps = append(r.Setup.Steps, run.Step{Name: "build", Role: "planner"})
		r.Setup.Agents["build"] = agentOf(r, "planner")
	}
	for i, leaf := range []string{"repos/api", "repos/web"} {
		rl, err := r.Setup.RealmOf(leaf)
		if err != nil {
			t.Fatal(err)
		}
		pack, err := json.Marshal(rl.Pack)
		if err != nil {
			t.Fatal(err)
		}
		out[leaf+": pack"] = string(pack)
		out[leaf+": the tags"] = rl.Stack + " " + rl.Acceptance
		for _, at := range []string{rl.Pack.Sandbox.Build, rl.Pack.Sandbox.Acceptance.Build} {
			files(leaf+": the image", filepath.Join(rl.Dir, at))
		}
		if rl.Pack.Scenarios != nil {
			steps, err := stepPatterns(rl)
			if err != nil {
				t.Fatal(err)
			}
			out[leaf+": the steps"] = string(steps)
		}
		rules, err := r.RealmRules(rl.Name)
		if err != nil || !rules.Found {
			t.Fatalf("the rules of %s: %+v, %v", rl.Name, rules, err)
		}
		out[leaf+": the rules"] = rules.Text
		n := schema.Node{ID: "build", Kind: schema.KindAgent, Role: "planner", Prompt: rl.Pack.Leaf.Implementer, Repo: leaf, Realm: rl.Name, Output: string(schema.ContractImplement)}
		if err := runAgent(bg, r, n); err != nil {
			t.Fatal(err)
		}
		out[leaf+": the prompt"] = strings.NewReplacer(r.Project, "PROJECT", project, "PROJECT", r.State.ID, "RUN").Replace(promptOf(t, r, []string{"build-1", "build-2"}[i]))
	}
	return out
}

// otherIn names what differs between two of takenBy.
func otherIn(a, b map[string]string) []string {
	all := maps.Clone(a)
	maps.Copy(all, b)
	maps.DeleteFunc(all, func(k, _ string) bool {
		x, had := a[k]
		y, has := b[k]
		return had == has && x == y
	})
	return slices.Sorted(maps.Keys(all))
}

// putOwn writes text to each of ownFiles in the build and runtime realms, or takes them away for "".
func putOwn(rs []realmFiles, text string) []realmFiles {
	for _, rl := range rs[1:] {
		for _, f := range ownFiles {
			if text == "" {
				delete(rl.files, f)
			} else {
				rl.files[f] = text
			}
		}
	}
	return rs
}

// A run takes nothing from the files that a realm has for itself: with them, with other bytes in them and without them all that it takes is
// the same. This is why internal/run lets them differ and says nothing (used.notRead), which the last part holds to the same files.
func TestARunTakesNothingFromARealmsOwnFiles(t *testing.T) {
	t.Parallel()
	r := ownRun(t, putOwn(ownRealms(t), "x\n"))
	want := takenBy(t, r)
	for _, k := range []string{"project compose.yaml", "project .devcontainer/devcontainer.json", "project start.sh", "project repos/api/guardrails.yaml", "project repos/web/.github/CODEOWNERS",
		"repos/api: the image Containerfile", "repos/web: the steps", "repos/api: the rules"} {
		if want[k] == "" {
			t.Errorf("the test does not see %q; it sees %q", k, slices.Sorted(maps.Keys(want)))
		}
	}
	if p := want["repos/api: the prompt"]; !strings.Contains(p, "Build the leaf.") {
		t.Errorf("the prompt of a session is %q", p)
	}
	if tags := want["repos/api: the tags"]; strings.Count(tags, "localhost/ygg-stack-") != 2 {
		t.Errorf("the tags are %q", tags)
	}
	for name, text := range map[string]string{"other bytes": "COPY .. /\ninclude: [../compose.yaml]\n", "gone": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := otherIn(want, takenBy(t, ownRun(t, putOwn(ownRealms(t), text)))); len(got) != 0 {
				t.Errorf("a run takes something else: %q", got)
			}
		})
	}
	// The test sees each kind of thing that a run does take.
	for name, c := range map[string]struct {
		realm int
		file  string
		want  []string
	}{
		"a template":      {2, "templates/api/.github/workflows/ci.yml", []string{"project repos/api/.github/workflows/ci.yml"}},
		"a starter file":  {1, "templates/starter/Makefile.tmpl", []string{"project Makefile"}},
		"the start":       {1, "templates/product/start.sh", []string{"project start.sh"}},
		"a prompt":        {2, "prompts/implementer.md", []string{"repos/api: the prompt"}},
		"an image's file": {2, "devcontainer/checks/static.sh", []string{"repos/api: the image checks/static.sh", "repos/api: the tags"}},
		"the steps":       {3, "devcontainer/checks/steps.txt", []string{"repos/web: the image checks/steps.txt", "repos/web: the steps", "repos/web: the tags"}},
		"the rules":       {2, "templates/api/AGENTS.md", []string{"project repos/api/AGENTS.md", "repos/api: the rules"}},
	} {
		t.Run("seen: "+name, func(t *testing.T) {
			t.Parallel()
			rs := putOwn(ownRealms(t), "x\n")
			if _, ok := rs[c.realm].files[c.file]; !ok {
				t.Fatalf("no file %s", c.file)
			}
			rs[c.realm].files[c.file] += "# more\n"
			if got := otherIn(want, takenBy(t, ownRun(t, rs))); !slices.Equal(got, c.want) {
				t.Errorf("a run takes otherwise %q, want %q", got, c.want)
			}
		})
	}
	// The run that waits goes on without a word when these files differ in its realms, each alone and all together.
	id, project := r.State.ID, r.Project
	sources := map[string]string{}
	for name, rec := range r.State.Realms {
		sources[name] = rec.Dir
	}
	r.Close()
	opens := func(what string) {
		t.Helper()
		again, err := run.Open(bg, project, id, "")
		if err != nil {
			t.Errorf("%s: Open() = %v", what, err)
			return
		}
		if len(again.Moved) != 0 {
			t.Errorf("%s: the run says %q", what, again.Moved)
		}
		again.Close()
	}
	for _, name := range []string{"helheim-go", "midgard-react"} {
		if sources[name] == "" {
			t.Fatalf("the run records the realms %v", sources)
		}
		for _, f := range ownFiles {
			startertest.Write(t, filepath.Join(sources[name], filepath.FromSlash(f)), "y\n")
			opens(name + " " + f)
		}
		for _, f := range ownFiles {
			if err := os.Remove(filepath.Join(sources[name], filepath.FromSlash(f))); err != nil {
				t.Fatal(err)
			}
		}
	}
	opens("without them")
}

// A check that passed before the realm's own README changed counts when the task lands after it, since the run is on its copy of the
// realm. A check of another realm never counts.
func TestACheckCountsAfterTheRealmsOwnFilesChanged(t *testing.T) {
	t.Parallel()
	shape := strings.Replace(taskShape, "kind: merge, realm: leaf }", "kind: merge, realm: leaf, recheck: changed }", 1)
	for name, c := range map[string]struct {
		record string // the realm's hash that the check has, "" as it was recorded
		ran    int    // the checks that the land runs
	}{"the run's own": {"", 0}, "another realm's": {strings.Repeat("0", 64), 1}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := startRealms(t, realmsSetup{mode: "step-by-step", nodes: shape, script: withPlan(planOf(taskOf("p-T001", "repos/api", "S")), "steps:\n"+writeStep("p-t001-implement", "api.txt")),
				realms: []realmFiles{recipeRealm("midgard-react", "0.1.0", "web.txt", "Web."), recipeRealm("helheim-go", "0.2.0", "api.txt", "API.")},
				leaves: map[string]string{"repos/api": "helheim-go"}})
			if out, err := Advance(bg, r); err != nil || out.Gate != "p-t001-feature-gate" {
				t.Fatalf("Advance() = %+v, %v; want a stop at the feature gate", out, err)
			}
			hash := r.State.Realms["helheim-go"].SHA256
			startertest.Write(t, filepath.Join(r.State.Realms["helheim-go"].Dir, "README.md"), "more\n")
			id, project := r.State.ID, r.Project
			r.Close()
			r, err := run.Open(bg, project, id, "")
			if err != nil || len(r.Moved) != 0 {
				t.Fatalf("Open() = %v", err)
			}
			defer r.Close()
			rec := r.State.Leaves["repos/api"]
			if len(rec.Checked) != 1 || rec.Checked[0].RealmSHA256 != hash {
				t.Fatalf("the leaf has the records %+v; want one, of the realm %s", rec.Checked, hash)
			}
			if c.record != "" {
				rec.Checked = slices.Clone(rec.Checked)
				rec.Checked[0].RealmSHA256 = c.record
				r.State.Leaves["repos/api"] = rec
			}
			if err := Approve(bg, r, "p-t001-feature-gate", Note(r, "p-t001-feature-gate", "")); err != nil {
				t.Fatal(err)
			}
			if out, err := Advance(bg, r); err != nil || out.Status == run.StatusFailed {
				t.Fatalf("Advance() = %+v, %v", out, err)
			}
			if r.State.Leaves["repos/api"].Landed == "" {
				t.Fatal("the task did not land")
			}
			ran := 0
			for _, e := range eventsNamed(t, r, gungnir.EventCheckResult) {
				if e.Node == "p-t001-land" {
					ran++
				}
			}
			if ran != c.ran {
				t.Errorf("the land ran %d checks, want %d", ran, c.ran)
			}
		})
	}
}
