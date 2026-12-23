package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// uiBuildNodes is the UI design, its gate and its publication, then a loop in the web leaf and one in the API leaf
// whose sessions declare the UI design, as the software graph's tasks do.
const uiBuildNodes = `  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, input: [decisions, refusal], output: ygg.spec/v1 }
  - { id: ui-design, kind: agent, role: planner, prompt: u.md, scratch: true, when: ui-realm, input: [spec, design_input, rejection], output: ygg.ui/v1 }
  - { id: ui-gate, kind: gate, gate: ui, reruns: ui-design }
  - { id: ui-docs, kind: publish, from: ui-design, to: docs }
  - { id: web, kind: loop, repo: repos/web, role: implementer, prompt: p.md, attempts: 1, input: [ui-design, rejection], output: ygg.implement/v1, reviewers: [ { id: spec, role: reviewer, prompt: p.md, input: [ui-design, rejection], output: ygg.review/v1 } ] }
  - { id: api, kind: loop, repo: repos/api, role: implementer, prompt: p.md, attempts: 1, input: [ui-design, rejection], output: ygg.implement/v1, reviewers: [ { id: spec, role: reviewer, prompt: p.md, input: [ui-design, rejection], output: ygg.review/v1 } ] }
`

// act is a scripted session that runs the shell command sh in its folder and then answers with output. A command
// that fails fails the session, so a command is also a check of what the session finds.
func act(node, sh, output string) string {
	return "  " + node + ":\n    - actions: [ { run: { argv: [sh, -c, '" + strings.ReplaceAll(sh, "'", "''") + "'] } } ]\n" +
		"      result: { status: ok, summary: did " + node + ", output: '" + output + "' }\n"
}

const (
	implemented = `{"summary": "done"}`
	noFindings  = `{"findings": []}`
	delivered   = ".ygg-inputs/ui-design"
)

// uiBuildRun is a run of uiBuildNodes past the UI gate, which the owner approved with a decision.
func uiBuildRun(t *testing.T, script string) *run.Run {
	t.Helper()
	dir, _ := designFixture(t)
	realms := uiRealms(true)
	realms[0].files["u.md"] = "Design the interface.\n"
	realms[0].files["p.md"] = "Build.\n"
	realms[1].files["p.md"] = "Build.\n"
	for i := range realms {
		realms[i].pack += sandboxLeaves[strings.Index(sandboxLeaves, "sandbox:\n"):]
	}
	r := startRealms(t, realmsSetup{nodes: uiBuildNodes, realms: realms, design: dir, sandbox: &sandboxfake.Sandbox{},
		leaves: map[string]string{"repos/web": "midgard-react", "repos/api": "helheim-go"},
		script: "steps:\n" + step("spec", uiSpec(t)) + step("ui-design", scriptOutput(t, schema.ContractUI, stateUI())) + script})
	ctx := context.Background()
	if out, err := Advance(ctx, r); err != nil || out.Gate != "ui-gate" {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	d := schema.Decisions{Decisions: []schema.Decision{{ID: "grid", Text: "Two tiles in a row on a phone."}}}
	if err := Approve(ctx, r, "ui-gate", d); err != nil {
		t.Fatal(err)
	}
	return r
}

// The sessions that build in a UI leaf get the approved design in their leaf (spec §9.4: the implementer's prompt
// points at ui.md and the screen's prototype; §9.5: the reviewers are shown each screen's prototype). Odin writes it
// for each session, from what it kept, and removes it after: nothing of it is committed, and a session in a leaf
// with no user interface gets none.
func TestTheSessionsOfAUILeafGetTheApprovedUIDesignInTheirLeaf(t *testing.T) {
	t.Parallel()
	// The implementer reads the design, keeps copies for the test, and then spoils its own copy.
	web := "test -f " + delivered + "/ui.md && test -f " + delivered + "/ui/home.html && test -f " + delivered + "/ui/viewer.html" + " && test -f " + delivered + "/ui/viewer.expired.html" +
		" && test -f " + delivered + "/ui/recipes.css && test -f " + delivered + "/ui/components.css" +
		" && cp " + delivered + "/ui.md seen-ui.md && cp " + delivered + "/ui/home.html seen-home.html" +
		" && git status --porcelain > seen-status.txt && echo spoiled > " + delivered + "/ui/home.html"
	// A reviewer's inputs are in a folder of its own (change reviewers-side-by-side).
	reviewer := "grep -q photo-grid .ygg-inputs/spec/ui-design/ui/home.html && test -f .ygg-inputs/spec/ui-design/ui.md"
	api := "test ! -e " + delivered
	r := uiBuildRun(t, act("web", web, implemented)+act("web-spec", reviewer, noFindings)+act("api", api, implemented)+act("api-spec", api, noFindings))
	ctx := context.Background()
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}

	m, err := filepath.Glob(filepath.Join(r.Project, "docs", "2-engineering", "ui", "*-gallery"))
	if err != nil || len(m) != 1 {
		t.Fatalf("the UI design was not published once: %q, %v", m, err)
	}
	published, err := filepath.Rel(r.Project, m[0])
	if err != nil {
		t.Fatal(err)
	}
	for session, delivered := range map[string]string{"web-1": delivered, "web-spec-1": ".ygg-inputs/spec/ui-design"} {
		prompt := promptOf(t, r, session)
		for _, want := range []string{"## Input: ui-design", delivered + "/ui.md", delivered + "/ui/home.html", delivered + "/ui/viewer.html", delivered + "/ui/viewer.expired.html",
			"/photo/1", filepath.ToSlash(published) + "/ui/", "design/reference/components.css", "design/reference/screenshots/", "photo-grid", "do not change"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("the prompt of %s lacks %q:\n%s", session, want, prompt)
			}
		}
		if strings.Contains(prompt, "data-part=") || strings.Contains(prompt, "This link has expired.") {
			t.Errorf("the prompt of %s holds a prototype's markup:\n%s", session, prompt)
		}
	}
	if prompt := promptOf(t, r, "api-1"); !strings.Contains(prompt, "## Input: ui-design\n\nNone: this leaf's realm has no user interface") ||
		strings.Contains(prompt, delivered) {
		t.Errorf("the API's session is told of the UI design:\n%s", prompt)
	}

	leaf := r.RepoDir("repos/web")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(leaf, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// What the session read is the design as approved: ui.md with the owner's choice, and the published pages.
	if md := read("seen-ui.md"); !strings.Contains(md, "### Component: photo-grid") || !strings.Contains(md, "Two tiles in a row on a phone.") {
		t.Errorf("the session's ui.md is not the approved one:\n%s", md)
	}
	if page, err := os.ReadFile(filepath.Join(m[0], "ui", "home.html")); err != nil || read("seen-home.html") != string(page) {
		t.Errorf("the session's prototype differs from the published one (%v)", err)
	}
	if st := read("seen-status.txt"); strings.Contains(st, ".ygg-inputs") {
		t.Errorf("git in the leaf sees the design as work to commit: %q", st)
	}
	files, err := git.Run(ctx, leaf, "log", "--all", "--name-only", "--format=")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(files, ".ygg-inputs") || !strings.Contains(files, "seen-ui.md") {
		t.Errorf("the leaf's commits hold:\n%s\nwant the session's work and nothing of .ygg-inputs", files)
	}
	if _, err := os.Lstat(filepath.Join(leaf, ".ygg-inputs")); err == nil {
		t.Error("the design is still in the leaf after the sessions")
	}
	if st, err := git.Run(ctx, r.Project, "status", "--porcelain", "--", "docs"); err != nil || st != "" {
		t.Errorf("a session changed the project's design: %q, %v", st, err)
	}
}

// A link the leaf holds where Odin writes the design leads nowhere: nothing is written outside the leaf.
func TestTheUIDesignIsNeverWrittenThroughALinkInTheLeaf(t *testing.T) {
	t.Parallel()
	r := uiBuildRun(t, act("web", "test ! -L .ygg-inputs && test -f "+delivered+"/ui.md", implemented)+
		act("web-spec", "true", noFindings)+act("api", "true", implemented)+act("api-spec", "true", noFindings))
	outside := outsideDir(t)
	before, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(r.RepoDir("repos/web"), ".ygg-inputs")); err != nil {
		t.Fatal(err)
	}
	// The link was made while the run waited, so the leaf counts as changed unless git ignores it.
	exclude := git.Repo{GitDir: r.Setup.Repos["repos/web"].GitDir, WorkTree: r.RepoDir("repos/web")}
	if err := exclude.Exclude("/.ygg-inputs"); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if after, err := os.ReadDir(outside); err != nil || len(after) != len(before) {
		t.Errorf("the folder the link pointed at holds %d entries, had %d (%v)", len(after), len(before), err)
	}
}

func TestTheUILeafSectionNamesTheFurtherStylesheets(t *testing.T) {
	t.Parallel()
	const head = "- The company's design system is the leaf's own copy in design/: design/reference/components.css (the base components, in every variant and state)"
	const tail = " and design/reference/screenshots/ (how they look, where the design input holds them).\n"
	const further = " (further base components of the company, which a screen may use beside components.css)"
	cases := []struct{ name, manifest, want string }{
		{"none", "", head + tail},
		{"one", "stylesheets: [reference/extra.css]\n", head + ", design/reference/extra.css" + further + tail},
		{"two", "stylesheets: [reference/extra.css, reference/more.css]\n",
			head + ", design/reference/extra.css" + further + ", design/reference/more.css" + further + tail},
	}
	for _, c := range cases {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{"extra.css", "more.css"} {
			if err := os.WriteFile(filepath.Join(dir, "reference", f), []byte(".ds-"+f[:4]+" { display: flex; }"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if c.manifest != "" {
			if err := os.WriteFile(filepath.Join(dir, "manifest.yaml"), []byte(c.manifest), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		in, err := design.Load(dir)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := leafDesignSystem(in); got != c.want {
			t.Errorf("%s: leafDesignSystem() =\n%s\nwant\n%s", c.name, got, c.want)
		}
	}
}
