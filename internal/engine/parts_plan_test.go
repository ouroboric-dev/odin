package engine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/shell"
)

const (
	api, web, lib, report = "repos/api", "repos/web", "repos/lib", "tools/report"

	readyParts = "  - { id: ready, kind: tasks, from: plan, back_to: plan, parts: true }\n"
	planGate   = "  - { id: plan-gate, kind: gate, gate: plan }\n"
)

func partOf(repository string, needs ...schema.Need) schema.Part {
	return schema.Part{Repository: repository, Alone: "Nothing calls it yet.", Needs: append([]schema.Need{}, needs...)}
}

// needs is a need of files of repository, and needsLive one of what has to be live there.
func needs(repository string, files ...string) schema.Need {
	return schema.Need{Repository: repository, Reason: "It reads the contract of " + repository + ".", Files: files}
}

func needsLive(repository string) schema.Need {
	return schema.Need{Repository: repository, Reason: "It calls " + repository + ".", Live: "The new endpoint answers."}
}

// planInParts is a plan of the parts, with one task in each, in their order.
func planInParts(parts ...schema.Part) schema.Plan {
	p := schema.Plan{Title: "Plan", Slug: "plan", Goal: "The plan of the test.", Decisions: []schema.Decided{}, Risks: []string{}, Parts: parts}
	for i, part := range parts {
		p.Tasks = append(p.Tasks, taskOf("p-T00"+string(rune('1'+i)), part.Repository, "S"))
	}
	return p
}

func scripted(t *testing.T, p schema.Plan) string {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return "'" + strings.ReplaceAll(string(raw), "'", "''") + "'"
}

// fourRepositories is a run of the nodes on a project with api, web, which consumes it, lib and report. Its planner answers
// plans. files are more files of the leaves.
func fourRepositories(t *testing.T, mode, nodes string, files map[string]map[string]string, plans ...schema.Plan) *run.Run {
	t.Helper()
	var answers []string
	for _, p := range plans {
		answers = append(answers, scripted(t, p))
	}
	realms := map[string]string{api: "web-toy", web: "web-toy", lib: "web-toy", report: "web-toy"}
	r := startRealms(t, realmsSetup{mode: mode, nodes: planScratch + nodes, script: planScript(answers...), sandbox: &sandboxfake.Sandbox{},
		realms: []realmFiles{acceptanceRealm("web-toy", "", false, "proxy.golang.org", "")}, leaves: realms, consumes: map[string][]string{web: {api}}, leafFiles: files})
	withLeaves(t, r.Project, api, web, lib, report)
	return r
}

func order(parts []schema.Part) (out []string) {
	for _, p := range parts {
		out = append(out, p.Repository)
	}
	return out
}

func consuming() *schema.Umbrella {
	return &schema.Umbrella{Children: map[string]schema.Child{api: {}, web: {Consumes: []string{api}}, lib: {}, report: {}}}
}

// The landed commit meets a need of a repository that consumes the other one. Any other need waits for the merge.
func TestWhatMeetsANeed(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		part string
		need schema.Need
		want bool
	}{
		"web consumes api":                   {web, needs(api), false},
		"web consumes api, which must live":  {web, needsLive(api), true},
		"report does not consume api":        {report, needs(api, "openapi.yaml"), true},
		"report, and api must live":          {report, needsLive(api), true},
		"api does not consume web, but back": {api, needs(web, "a.txt"), true},
	} {
		if got := waitsForMerge(consuming(), c.part, c.need); got != c.want {
			t.Errorf("%s: waitsForMerge() = %v, want %v", name, got, c.want)
		}
	}
}

func TestTheOrderOfParts(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		parts []schema.Part
		want  []string
	}{
		"what waits for nothing goes first": {[]schema.Part{partOf(report, needs(api, "openapi.yaml")), partOf(api), partOf(web, needs(api)), partOf(lib)}, []string{api, web, lib, report}},
		"the plan's own order":              {[]schema.Part{partOf(lib), partOf(report), partOf(api)}, []string{lib, report, api}},
		"what needs one that waits":         {[]schema.Part{partOf(api), partOf(web, needsLive(api)), partOf(report, needs(web, "a.txt")), partOf(lib)}, []string{api, lib, web, report}},
		"what needs one that waits is no sooner": {[]schema.Part{partOf(api, needsLive(report)), partOf(lib, needsLive(report)), partOf(web, needs(api)), partOf(report)},
			[]string{report, api, lib, web}},
		"one that waits before the last": {[]schema.Part{partOf(web, needs(api), needs(lib, "go.mod")), partOf(report, needsLive(web)), partOf(lib), partOf(api)},
			[]string{lib, api, web, report}},
	} {
		if got := order(orderParts(consuming(), c.parts)); !slices.Equal(got, c.want) {
			t.Errorf("%s: the order is %v, want %v", name, got, c.want)
		}
	}
}

// ready is what inParts says of p in r, for the tasks in the plan's order.
func ready(t *testing.T, r *run.Run, p schema.Plan) (ids []string, refusal string, err error) {
	t.Helper()
	fs, refusal, err := inParts(bg, r, p, schema.FeaturesFromPlan(p))
	for _, f := range fs {
		ids = append(ids, f.ID)
	}
	return ids, refusal, err
}

// The tasks follow the parts, each part's in the order they had.
func TestTheTasksFollowTheParts(t *testing.T) {
	t.Parallel()
	r := fourRepositories(t, "unattended", readyParts, nil, planInParts(partOf(api)))
	p := planInParts(partOf(report, needs(api, "openapi.yaml")), partOf(api), partOf(web, needs(api)), partOf(lib))
	p.Tasks = append(p.Tasks, taskOf("p-T005", api, "S", "p-T002"), taskOf("p-T006", web, "S", "p-T005"))
	ids, refusal, err := ready(t, r, p)
	if want := []string{"p-T002", "p-T005", "p-T003", "p-T006", "p-T004", "p-T001"}; err != nil || refusal != "" || !slices.Equal(ids, want) {
		t.Errorf("inParts() = %v, %q, %v; want %v", ids, refusal, err, want)
	}
}

// A graph that asks for parts gets them for each plan of several repositories. A plan of one goes on as in any other graph,
// and a graph that does not ask takes several repositories with no parts, as before.
func TestPartsOnlyWhereTheGraphAsks(t *testing.T) {
	t.Parallel()
	two := planInParts(partOf(api), partOf(web, needs(api)))
	without := two
	without.Parts = nil
	one := planInParts(partOf(api))
	t.Run("a plan of one part passes", func(t *testing.T) {
		t.Parallel()
		r := fourRepositories(t, "unattended", readyParts+planGate, nil, one)
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone || len(r.State.Features) != 1 {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
		text, err := os.ReadFile(filepath.Join(r.Dir, "gates", "plan-gate-1.md"))
		if err != nil || strings.Contains(string(text), "part") {
			t.Errorf("the gate file speaks of parts, or is not there (%v):\n%s", err, text)
		}
	})
	t.Run("two leaves, where it asks for none", func(t *testing.T) {
		t.Parallel()
		r := fourRepositories(t, "unattended", "  - { id: ready, kind: tasks, from: plan }\n"+planGate, nil, without)
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone || len(r.State.Features) != 2 {
			t.Fatalf("Advance() = %+v, %v", out, err)
		}
	})
	for name, p := range map[string]schema.Plan{"two parts": two, "two repositories and no parts": without} {
		t.Run(name+" are not built yet", func(t *testing.T) {
			t.Parallel()
			r := fourRepositories(t, "unattended", readyParts+planGate, nil, p)
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "this ygg does not build a change of several repositories yet; no other plan would help, so do not resume it with this ygg") ||
				!NoResumeHint(out.Err) {
				t.Fatalf("Advance() = %+v, %v", out, err)
			}
			if r.State.Attempts["plan"] != 1 || r.State.Returns["ready"] != 0 {
				t.Errorf("the planner ran %d times: it has nothing to mend", r.State.Attempts["plan"])
			}
		})
	}
	t.Run("several repositories need parts", func(t *testing.T) {
		t.Parallel()
		r := fourRepositories(t, "unattended", readyParts, nil, one)
		if _, refusal, err := ready(t, r, without); err != nil || !strings.Contains(refusal, "parts") || !strings.Contains(refusal, `"repos/api"`) || !strings.Contains(refusal, `"repos/web"`) {
			t.Errorf("inParts() = %q, %v, want a refusal that asks for parts and names both", refusal, err)
		}
	})
	t.Run("a run with no sandbox", func(t *testing.T) {
		t.Parallel()
		r := fourRepositories(t, "unattended", readyParts, nil, one)
		r.Sandbox = nil
		_, refusal, err := ready(t, r, two)
		var nf *nodeFailure
		if !errors.As(err, &nf) || refusal != "" || !strings.Contains(err.Error(), "sandbox") {
			t.Errorf("inParts() = %q, %v, want a failure that names the sandbox", refusal, err)
		}
	})
}

// Two repositories that are joined need an order, and a need that waits has to bring something to the next part.
func TestAJoinedPairNeedsANeed(t *testing.T) {
	t.Parallel()
	mod := func(name, more string) map[string]string {
		return map[string]string{"go.mod": "module example.com/" + name + "\n\ngo 1.26\n" + more}
	}
	r := fourRepositories(t, "unattended", readyParts, map[string]map[string]string{lib: mod("lib", ""), api: mod("api", ""),
		report: mod("report", "\nrequire (\n\texample.com/lib v1.2.3\n\texample.com/api v1.0.0 // indirect\n)\n")}, planInParts(partOf(api)))
	bare := needs(api)
	for name, c := range map[string]struct {
		plan schema.Plan
		want []string // in the refusal; none for a plan that is ready
	}{
		"consumes, and no need":           {planInParts(partOf(api), partOf(web)), []string{`"repos/web" consumes "repos/api"`}},
		"consumes, and a need":            {planInParts(partOf(api), partOf(web, needs(api))), nil},
		"consumes, and a need back":       {planInParts(partOf(api, needs(web, "a.txt")), partOf(web)), nil},
		"go.mod, and no need":             {planInParts(partOf(lib), partOf(report)), []string{`go.mod of "tools/report" requires "repos/lib"`}},
		"go.mod, and a need":              {planInParts(partOf(lib), partOf(report, needs(lib, "go.mod"))), nil},
		"an indirect pin":                 {planInParts(partOf(api), partOf(report)), nil},
		"nothing joins them":              {planInParts(partOf(api), partOf(lib)), nil},
		"it waits, for nothing it names":  {planInParts(partOf(api), partOf(report, bare)), []string{`"tools/report" needs "repos/api"`, "files", "live"}},
		"it waits, for what is live":      {planInParts(partOf(api), partOf(report, needsLive(api))), nil},
		"every problem of the plan comes": {planInParts(partOf(api), partOf(web), partOf(lib), partOf(report, bare)), []string{`"repos/web" consumes`, `requires "repos/lib"`, `needs "repos/api"`}},
	} {
		_, refusal, err := ready(t, r, c.plan)
		if err != nil || (refusal == "") != (len(c.want) == 0) {
			t.Errorf("%s: inParts() = %q, %v", name, refusal, err)
		}
		for _, want := range c.want {
			if !strings.Contains(refusal, want) {
				t.Errorf("%s: the refusal does not say %q: %s", name, want, refusal)
			}
		}
	}
}

// at runs git in the folder of the repository.
func at(t *testing.T, r *run.Run, repository string, args ...string) string {
	t.Helper()
	out, err := git.Run(bg, filepath.Join(r.Project, repository), args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// notCheckedOut makes the leaf of project as it is in a clone of the project alone.
func notCheckedOut(t *testing.T, project, leaf string) {
	t.Helper()
	if _, err := git.Run(bg, project, "submodule", "deinit", "-q", "-f", "--", leaf); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(project, ".git", "modules", leaf)); err != nil {
		t.Fatal(err)
	}
}

// A repository where no part could begin stops the run for a person, with the command that mends it, and the planner is not
// asked. Once it is mended the same question passes.
func TestAPartThatCannotBegin(t *testing.T) {
	t.Parallel()
	plan := planInParts(partOf(api), partOf(web, needs(api)))
	stops := func(t *testing.T, r *run.Run, want ...string) {
		t.Helper()
		_, refusal, err := ready(t, r, plan)
		var nf *nodeFailure
		if !errors.As(err, &nf) || refusal != "" {
			t.Fatalf("inParts() = %q, %v, want a failure for a person", refusal, err)
		}
		for _, w := range append(want, `"repos/web"`, r.State.Command("run resume")) {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("the failure does not say %q: %v", w, err)
			}
		}
	}
	passes := func(t *testing.T, r *run.Run) {
		t.Helper()
		if _, refusal, err := ready(t, r, plan); err != nil || refusal != "" {
			t.Fatalf("inParts() = %q, %v, want it to pass", refusal, err)
		}
	}
	t.Run("not checked out", func(t *testing.T) {
		t.Parallel()
		r := fourRepositories(t, "unattended", readyParts, nil, plan)
		notCheckedOut(t, r.Project, web)
		stops(t, r, "not checked out", "git -C "+shell.Line(r.Project)+" submodule update --init -- repos/web")
		withLeaves(t, r.Project, web)
		passes(t, r)
	})
	t.Run("the default branch lacks the pin", func(t *testing.T) {
		t.Parallel()
		r := fourRepositories(t, "unattended", readyParts, nil, plan)
		was := at(t, r, web, "rev-parse", "refs/remotes/origin/main")
		other := at(t, r, web, "commit-tree", "-m", "another start", "HEAD^{tree}")
		at(t, r, web, "update-ref", "refs/remotes/origin/main", other)
		stops(t, r, was[:12], "git -C "+shell.Line(filepath.Join(r.Project, web))+" fetch origin")
		at(t, r, web, "update-ref", "refs/remotes/origin/main", was)
		passes(t, r)
	})
	t.Run("no remote, and main lacks the pin", func(t *testing.T) {
		t.Parallel()
		r := fourRepositories(t, "unattended", readyParts, nil, plan)
		was := at(t, r, web, "rev-parse", "HEAD")
		at(t, r, web, "remote", "remove", "origin")
		at(t, r, web, "update-ref", "refs/heads/main", at(t, r, web, "commit-tree", "-m", "another start", "HEAD^{tree}"))
		stops(t, r, was[:12])
		if _, _, err := ready(t, r, plan); strings.Contains(err.Error(), "fetch") {
			t.Errorf("the failure says to fetch, and there is no remote: %v", err)
		}
	})
	t.Run("in a shallow repository", func(t *testing.T) {
		t.Parallel()
		r := fourRepositories(t, "unattended", readyParts, nil, plan)
		at(t, r, web, "update-ref", "refs/remotes/origin/main", at(t, r, web, "commit-tree", "-m", "another start", "HEAD^{tree}"))
		if err := os.WriteFile(filepath.Join(r.Project, ".git", "modules", web, "shallow"), []byte(at(t, r, web, "rev-parse", "HEAD")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		stops(t, r, "fetch --unshallow origin")
	})
	t.Run("origin names no default branch", func(t *testing.T) {
		t.Parallel()
		r := fourRepositories(t, "unattended", readyParts, nil, plan)
		at(t, r, web, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
		stops(t, r, "names no default branch")
	})
	t.Run("the operator's own repositories count, for a run in a copy", func(t *testing.T) {
		t.Parallel()
		r := fourRepositories(t, "unattended", readyParts, nil, plan)
		own := fourRepositories(t, "unattended", readyParts, nil, plan)
		notCheckedOut(t, own.Project, web)
		r.Operator = own.Project
		stops(t, r, "not checked out", "git -C "+shell.Line(own.Project))
	})
}
