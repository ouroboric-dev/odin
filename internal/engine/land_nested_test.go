package engine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// builtRealm is a realm with a recipe, whose leaves are done when they hold build.txt, and with the acceptance check accept, "" for none.
func builtRealm(name, accept string) realmFiles {
	r := recipeRealm(name, "0.1.0", "build.txt", "Build it.")
	if accept != "" {
		r.pack = strings.Replace(r.pack, "checks:\n", "checks:\n  accept: "+accept+"\n", 1)
	}
	r.pack += toySandboxBlock(accept != "", "registry.npmjs.org")
	return r
}

// tasksInTheTree are a planner and, for each task of its plan, a loop, a merge and the nodes more.
func tasksInTheTree(more string) string {
	before, _, _ := strings.Cut(taskShape, "      - { id: feature-gate")
	return before + "      - { id: land, kind: merge, realm: leaf }\n" + more
}

// A task of a project below stops before it starts when its graph has what works for a leaf of the project alone, or a check that no
// realm of that project has. The same graph with a task of the project goes on.
func TestWhatNoTaskOfAProjectBelowCanHave(t *testing.T) {
	t.Parallel()
	const gate = "      - { id: judge, kind: gate, gate: pointer-contract }\n"
	move := func(more string) string { return "      - { id: move, kind: pointer, realm: leaf" + more + " }\n" }
	for name, c := range map[string]struct {
		nodes  string // the nodes of a task after its merge
		accept string // the realm that has the check accept
		at     string
		said   bool     // the start says that the graph takes no task in the shop
		want   []string // in the refusal; none when the task starts
	}{
		"a contract gate":                 {gate + move(""), "", shopAPI, true, []string{shopAPI, "judge", "pointer-contract", shop}},
		"a contract gate in the project":  {gate + move(""), "", site, true, nil},
		"an index":                        {move(", generated: [REPOS.md]"), "", shopAPI, true, []string{shopAPI, "move", "REPOS.md", shop}},
		"an index in the project":         {move(", generated: [REPOS.md]"), "", site, true, nil},
		"a check of the site alone":       {move(", acceptance: [accept]"), "web-toy", shopAPI, true, []string{shopAPI, "move", "accept", shop}},
		"that check in the project":       {move(", acceptance: [accept]"), "web-toy", site, true, nil},
		"a check of the shop alone":       {move(", acceptance: [accept]"), "api-toy", site, false, []string{site, "move", "accept", "the project"}},
		"that check in the project below": {move(", acceptance: [accept]"), "api-toy", shopAPI, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			realm := func(name string) realmFiles {
				accept := ""
				if name == c.accept {
					accept = `["true"]`
				}
				return builtRealm(name, accept)
			}
			r := startRealms(t, realmsSetup{nodes: tasksInTheTree(c.nodes), script: planScript(planOf(taskOf("p-T001", c.at, "S"))), realms: []realmFiles{realm("web-toy"), realm("api-toy")},
				sandbox: &sandboxfake.Sandbox{}, below: shop, leaves: map[string]string{shopAPI: "api-toy", site: "web-toy"}})
			// The start says it, before a planner is paid.
			if said := strings.Join(NoTaskBelow(r), "\n"); (said != "") != c.said {
				t.Errorf("NoTaskBelow() = %q", said)
			} else if c.said && (!strings.HasPrefix(said, "This graph takes no task in "+shop+": its node ") || strings.Contains(said, "\n")) {
				t.Errorf("NoTaskBelow() = %q, want one line on %s", said, shop)
			}
			if err := runScratch(bg, r, r.Nodes()[0]); err != nil {
				t.Fatal(err)
			}
			err := runTasks(bg, r, r.Nodes()[1])
			var failed *nodeFailure
			if len(c.want) == 0 && err != nil || len(c.want) > 0 && !errors.As(err, &failed) {
				t.Fatalf("runTasks() = %v, want words %q", err, c.want)
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("runTasks() = %v, want %q in it", err, w)
				}
			}
			if err != nil && strings.Contains(err.Error(), " start a run in ") && !strings.HasSuffix(err.Error(), filepath.Join(r.Project, shop)) {
				t.Errorf("runTasks() = %v, which names another folder", err)
			}
			if ready := len(r.State.Features) == 1; ready != (len(c.want) == 0) {
				t.Errorf("the tasks are ready: %v", ready)
			}
		})
	}
}

// A node that names a leaf of a project below in the graph itself is refused where it runs, since no plan was there to check.
func TestWhatNoNodeOfAProjectBelowCanHave(t *testing.T) {
	t.Parallel()
	const gate = "  - { id: plan, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.plan/v1 }\n" +
		"  - { id: judge, kind: gate, gate: pointer-contract }\n"
	for name, c := range map[string]struct {
		before, more string
		at           string
		want         []string // in the failure; none when the run ends done
	}{
		"an index":                       {"", ", generated: [REPOS.md]", shopAPI, []string{"node move", "REPOS.md", shop}},
		"an impact index":                {"", ", generated: [.ygg/impact.json]", shopAPI, []string{"node move", ".ygg/impact.json", shop}},
		"no index":                       {"", "", shopAPI, nil},
		"a contract gate":                {gate, "", shopAPI, []string{"judge", "pointer-contract", shop}},
		"a contract gate in the project": {gate, "", site, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := startRealms(t, realmsSetup{mode: "unattended", noSpec: true, nodes: c.before + "  - { id: move, kind: pointer, repo: " + c.at + c.more + " }\n",
				script: planScript(planOf(taskOf("p-T001", c.at, "S"))), realms: []realmFiles{builtRealm("web-toy", ""), builtRealm("api-toy", "")}, sandbox: &sandboxfake.Sandbox{}, below: shop,
				leaves: map[string]string{shopAPI: "api-toy", site: "web-toy"}})
			out, err := Advance(bg, r)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.want) == 0 {
				if out.Status != run.StatusDone {
					t.Errorf("Advance() = %+v", out)
				}
				return
			}
			if out.Status != run.StatusFailed || out.Err == nil {
				t.Fatalf("Advance() = %+v, want a failure", out)
			}
			for _, w := range c.want {
				if !strings.Contains(out.Err.Error(), w) {
					t.Errorf("Advance() failed with %v, want %q in it", out.Err, w)
				}
			}
		})
	}
}

// companyRun is a run of a plan with one task, in the leaf at, on the example. It works in a copy, as ygg run does. Each realm has the
// check accept. built, when set, gets the company before the run starts.
func companyRun(t *testing.T, at string, fake *sandboxfake.Sandbox, script string, built func(project string)) *run.Run {
	t.Helper()
	return startRealms(t, realmsSetup{mode: "unattended", nodes: tasksInTheTree("      - { id: move, kind: pointer, realm: leaf, acceptance: [accept], back_to: implement }\n"),
		script: withPlan(planOf(taskOf("p-T001", at, "S")), "steps:\n"+script), realms: websiteRealms(webShaped), sandbox: fake, below: shop, built: built, work: t.TempDir(),
		leaves: map[string]string{shopAPI: "api-toy", shopWeb: "web-toy", site: "web-toy"}, consumes: map[string][]string{shopWeb: {"repos/api"}}})
}

// The check at a move judges the product that the leaf is in. The checks get paths from the top of the snapshot, and the ledger has those
// from the project.
func TestAcceptanceOfOneProduct(t *testing.T) {
	t.Parallel()
	for at, c := range map[string]struct {
		ran   []accepted
		files []string // in the snapshot of the last check
		not   []string
	}{
		shopAPI: {[]accepted{{"true", "", "", "snapshot/p-t001-move/api-toy"}, {"true", "repos/web", "repos/api", "snapshot/p-t001-move/web-toy"}},
			[]string{"umbrella.yaml", "repos/web/README.md", "repos/api/build.txt"}, []string{"products"}},
		site: {[]accepted{{"true standalone", "products/site", "", "snapshot/p-t001-move/web-toy"}},
			[]string{"umbrella.yaml", "products/site/build.txt"}, []string{"products/shop/umbrella.yaml", "products/shop/repos"}},
	} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			fake := &sandboxfake.Sandbox{}
			r := companyRun(t, at, fake, writeStep("p-t001-implement", "build.txt"), nil)
			if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
			}
			if got := acceptedIn(fake); !slices.Equal(got, c.ran) {
				t.Errorf("the checks that ran are %+v, want %+v", got, c.ran)
			}
			top := filepath.Join(r.Dir, "snapshot", "p-t001-move", "web-toy")
			for _, f := range c.files {
				if _, err := os.Stat(filepath.Join(top, f)); err != nil {
					t.Error(err)
				}
			}
			for _, f := range c.not {
				if _, err := os.Lstat(filepath.Join(top, f)); err == nil {
					t.Errorf("the snapshot holds %s", f)
				}
			}
		})
	}
}

// A task lands in the shop, and the shop's pointer moves. The company's own does not: a person moves it after the merge.
func TestLandInAProjectBelow(t *testing.T) {
	t.Parallel()
	head := func(r *run.Run, path string) string {
		return gitOut(t, filepath.Join(r.Project, filepath.FromSlash(path)), "rev-parse", "HEAD")
	}
	t.Run("done", func(t *testing.T) {
		t.Parallel()
		fake := &sandboxfake.Sandbox{}
		r := companyRun(t, shopAPI, fake, writeStep("p-t001-implement", "build.txt"), nil)
		company := head(r, "")
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
		}
		if got, want := gitOut(t, filepath.Join(r.Project, shop), "rev-parse", "HEAD:repos/api"), mainOfLeaf(t, r, shopAPI); got != want {
			t.Errorf("the shop points at %s, want the landed %s", got, want)
		}
		if got := head(r, ""); got != company {
			t.Errorf("the company has a commit of the run, %s", gitOut(t, r.Project, "show", "--stat", got))
		}
		if got := ledgerText(t, r); !strings.Contains(got, `"event":"pointer_moved"`) || !strings.Contains(got, shopAPI+": ") {
			t.Errorf("the ledger does not name the move of %s:\n%s", shopAPI, got)
		}
		// The sandbox gets the leaf, and read-only the leaf's git folder. The shop's own is in the shop's folder, and is not among them.
		dir := filepath.Join(r.Project, shop)
		i := slices.IndexFunc(fake.Ups, func(s gungnir.SandboxSpec) bool { return s.Name == shopAPI })
		if i < 0 {
			t.Fatalf("no sandbox for %s", shopAPI)
		}
		up := fake.Ups[i]
		if up.Parent != dir || up.Leaf != filepath.Join(dir, "repos", "api") || up.GitDir != filepath.Join(dir, ".git", "modules", "repos", "api") {
			t.Errorf("the sandbox of the leaf has %s, %s and %s", up.Parent, up.Leaf, up.GitDir)
		}
		if err := up.Validate(); err != nil {
			t.Error(err)
		}
	})
	t.Run("a check that fails", func(t *testing.T) {
		t.Parallel()
		tries := 0
		fake := &sandboxfake.Sandbox{Intercept: func(c gungnir.Cmd) (gungnir.ExecResult, bool) {
			if c.Env[WebDirEnv] == "" {
				return gungnir.ExecResult{}, false
			}
			tries++
			return gungnir.ExecResult{ExitCode: max(0, 2-tries)}, true // the first try fails
		}}
		twice := writeStep("p-t001-implement", "build.txt")
		_, again, _ := strings.Cut(writeStep("p-t001-implement", "again.txt"), ":\n")
		r := companyRun(t, shopAPI, fake, twice+again, nil)
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone || tries != 2 {
			t.Fatalf("Advance() = %+v, %v after %d tries\n%s", out, err, tries, ledgerText(t, r))
		}
	})
	t.Run("a guarded path", func(t *testing.T) {
		t.Parallel()
		r := companyRun(t, shopAPI, &sandboxfake.Sandbox{}, writeStep("p-t001-implement", "build.txt"), func(project string) {
			dir := filepath.Join(project, shop)
			if err := os.WriteFile(filepath.Join(dir, "guardrails.yaml"), []byte("version: 1\nguarded:\n  - path: repos/api\n    why: the release of the shop\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitOut(t, dir, "add", "guardrails.yaml")
			gitOut(t, dir, "commit", "-q", "-m", "guard the API")
			gitOut(t, project, "commit", "-q", "-m", "the shop", shop)
		})
		before := head(r, shop)
		out, err := Advance(bg, r)
		if err != nil || out.Status != run.StatusStopped || out.Gate != "p-t001-move" || r.State.PendingGate != gungnir.GateGuardrailChange {
			t.Fatalf("Advance() = %+v, %v (pending %s)\n%s", out, err, r.State.PendingGate, ledgerText(t, r))
		}
		text := gateText(t, r, "p-t001-move-1.md")
		if !strings.Contains(text, shopAPI) || !strings.Contains(text, "the release of the shop") {
			t.Errorf("the gate does not name %s and why:\n%s", shopAPI, text)
		}
		if got := head(r, shop); got != before {
			t.Error("the shop moved although the move stopped")
		}
		if err := Approve(bg, r, "p-t001-move", Note(r, "p-t001-move", "the release is meant")); err != nil {
			t.Fatal(err)
		}
		if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
			t.Fatalf("Advance() after the approval = %+v, %v", out, err)
		}
		if got, want := gitOut(t, filepath.Join(r.Project, shop), "rev-parse", "HEAD:repos/api"), mainOfLeaf(t, r, shopAPI); got != want {
			t.Errorf("the shop points at %s, want the approved %s", got, want)
		}
	})
}
