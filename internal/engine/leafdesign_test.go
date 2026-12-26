package engine

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// ownDesign is the files of a leaf that holds the fixture design input at design/, with more at the end of its
// stylesheet, and the hash of that design/.
func ownDesign(t *testing.T, more string) (map[string]string, string) {
	t.Helper()
	from, _ := designFixture(t)
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	sheet := filepath.Join(dir, "reference", "components.css")
	css, err := os.ReadFile(sheet)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sheet, append(css, more...), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := design.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	err = fs.WalkDir(os.DirFS(dir), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(filepath.Join(dir, p))
		files["design/"+p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files, in.SHA256
}

// websiteNodes is one task on the website repo: a loop with a check, and a merge gate with another.
func websiteNodes(id, repo string) string {
	return "  - { id: " + id + ", kind: loop, repo: " + repo + ", role: planner, prompt: p.md, checks: [unit], input: [rejection, refusal, open_findings, check_results], output: ygg.implement/v1 }\n" +
		"  - { id: " + id + "-merge, kind: merge, repo: " + repo + ", checks: [gate] }\n"
}

// builds is a session of the node id that writes file, besides what the check wants.
func builds(id, file, content string) string {
	return "  " + id + ":\n    - actions: [ " + write("build.txt", "done") + ", " + write(file, content) + " ]\n" +
		"      result: { status: ok, summary: built, output: '{\"summary\": \"done\"}' }\n"
}

// websites is a run of the tasks nodes on the websites of leaves, whose realm says that its leaf has a user interface.
func websites(t *testing.T, nodes, steps, designDir string, leaves map[string]map[string]string) (*run.Run, *sandboxfake.Sandbox) {
	t.Helper()
	o := websitesSetup(t, nodes, steps, designDir, leaves)
	return startRealms(t, o), o.sandbox
}

func websitesSetup(t *testing.T, nodes, steps, designDir string, leaves map[string]map[string]string) realmsSetup {
	t.Helper()
	web := acceptanceRealm("web-toy", "", false, "registry.npmjs.org", "")
	web.pack = "leaf:\n  ui: true\n  description: A website\n  template: templates/leaf\n  first_commit: [LICENSE]\n  implementer: p.md\n  checks: [unit]\nchecks:\n" + typedCheck(t, "unit", nil, nil) + "  gate: [\"true\"]\n" + toySandboxBlock(false, "registry.npmjs.org")
	web.files["templates/leaf/LICENSE"] = "licence\n"
	realms := map[string]string{}
	for p := range leaves {
		realms[p] = "web-toy"
	}
	return realmsSetup{mode: "unattended", nodes: nodes, script: "steps:\n" + steps, realms: []realmFiles{web},
		leaves: realms, leafFiles: leaves, design: designDir, sandbox: &sandboxfake.Sandbox{}}
}

// unreadable has Odin refuse to read the leaf at repo of project, as a partial clone; readable takes that back.
func unreadable(t *testing.T, project, repo string) { promisorOf(t, project, repo, "true") }
func readable(t *testing.T, project, repo string)   { promisorOf(t, project, repo, "false") }

func promisorOf(t *testing.T, project, repo, promisor string) {
	t.Helper()
	withLeaves(t, project, repo)
	if _, err := git.Run(bg, filepath.Join(project, repo), "config", "remote.origin.promisor", promisor); err != nil {
		t.Fatal(err)
	}
}

func withLeaves(t *testing.T, project string, repos ...string) {
	t.Helper()
	if _, err := git.Run(bg, project, append([]string{"submodule", "update", "--init", "--"}, repos...)...); err != nil {
		t.Fatal(err)
	}
}

func openWithFake(project, id string, fake *sandboxfake.Sandbox) (*run.Run, error) {
	return run.OpenWith(bg, project, id, "", run.Hooks{NewSandbox: func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return fake, nil }})
}

// A website that cannot be read when the run takes it stops the run, and leaves nothing behind: the run goes on once it
// can be read. Here at the start, and at a resume that starts one website and stops at the next.
func TestAStartThatCannotReadADesignGoesOnOnceItCan(t *testing.T) {
	t.Parallel()
	shop, shopHash := ownDesign(t, "")
	site, siteHash := ownDesign(t, "/* the site */\n")
	o := websitesSetup(t, websiteNodes("shop", "repos/shop")+websiteNodes("site", "repos/site"),
		builds("shop", "a.txt", "a")+builds("site", "a.txt", "a"), "", map[string]map[string]string{"repos/shop": shop, "repos/site": site})
	var project string
	o.built = func(p string) {
		project = p
		unreadable(t, p, "repos/shop")
	}
	_, err := tryRealms(t, o)
	var failed *run.Failed
	if !errors.As(err, &failed) || !strings.Contains(err.Error(), "repos/shop") {
		t.Fatalf("Start() = %v, want a run that failed on repos/shop", err)
	}
	readable(t, project, "repos/shop")
	unreadable(t, project, "repos/site")
	if _, err := openWithFake(project, failed.ID, o.sandbox); err == nil || !strings.Contains(err.Error(), "repos/site") {
		t.Fatalf("the first resume = %v, want a refusal on repos/site", err)
	}
	readable(t, project, "repos/site")
	r, err := openWithFake(project, failed.ID, o.sandbox)
	if err != nil {
		t.Fatalf("the second resume = %v", err)
	}
	t.Cleanup(func() { r.Close() })
	toTheEnd(t, r)
	wantHashes(t, r, o.sandbox, "repos/shop", shopHash, shopHash)
	wantHashes(t, r, o.sandbox, "repos/site", siteHash, siteHash)
}

// The same for a website that joins a run that is under way.
func TestAWebsiteThatJoinsAndCannotBeReadJoinsOnceItCan(t *testing.T) {
	t.Parallel()
	shop, _ := ownDesign(t, "")
	site, hash := ownDesign(t, "/* the site */\n")
	r, _ := websites(t, websiteNodes("shop", "repos/shop"), builds("shop", "a.txt", "a"), "", map[string]map[string]string{"repos/shop": shop, "repos/site": site})
	unreadable(t, r.Project, "repos/site")
	if err := r.AddLeaf(bg, "repos/site"); err == nil || !strings.Contains(err.Error(), "repos/site") {
		t.Fatalf("AddLeaf() = %v, want an error that names the website", err)
	}
	if _, ok := r.State.Leaves["repos/site"]; ok {
		t.Error("the website has a record")
	}
	readable(t, r.Project, "repos/site")
	if err := r.AddLeaf(bg, "repos/site"); err != nil {
		t.Fatalf("the second AddLeaf() = %v", err)
	}
	if got := r.State.Leaves["repos/site"].DesignSHA256; got != hash {
		t.Errorf("the website has the hash %q, want %s", got, hash)
	}
}

// A run with no design input says at its start that it cannot change the design/ of a website, and names each website
// whose design/ is not sound, also one that no task may ever touch, which never stops the start.
func TestAStartSaysWhatItCannotDoWithTheDesigns(t *testing.T) {
	t.Parallel()
	sound, _ := ownDesign(t, "")
	unsound, _ := ownDesign(t, "")
	unsound["design/logo/.gitignore"] = "*.png\n"
	broken, _ := ownDesign(t, "")
	delete(broken, "design/tokens.json")
	leaves := map[string]map[string]string{"repos/shop": sound, "repos/dotgit": unsound, "repos/half": broken, "repos/none": {}, "repos/bare": {},
		"repos/shut": sound, "repos/away": unsound, "repos/far": sound}
	built := func(p string) {
		withLeaves(t, p, "repos/dotgit", "repos/half", "repos/none", "repos/bare")
		unreadable(t, p, "repos/shut")
	}
	says := func(r *run.Run, lines ...[]string) {
		t.Helper()
		if len(r.Notes) != len(lines) {
			t.Fatalf("the start says %d things, want %d:\n%s", len(r.Notes), len(lines), strings.Join(r.Notes, "\n"))
		}
		for i, want := range lines {
			for _, w := range want {
				if !strings.Contains(r.Notes[i], w) || strings.Contains(r.Notes[i], "\n") {
					t.Errorf("the note %q lacks %q, or is more than one line", r.Notes[i], w)
				}
			}
		}
	}
	o := websitesSetup(t, websiteNodes("shop", "repos/shop"), builds("shop", "a.txt", "a"), "", leaves)
	o.built = built
	r := startRealms(t, o)
	says(r,
		[]string{"cannot change design/ of a website", "on main yourself first"},
		[]string{"repos/away, repos/far", "Not checked out"},
		[]string{"repos/bare, repos/none", "no design/"},
		[]string{"repos/dotgit", "logo/.gitignore", "git file"},
		[]string{"repos/half", "tokens.json"},
		[]string{"repos/shut", "cannot be read", "partial clone"})
	toTheEnd(t, r)

	dir, _ := designFixture(t)
	o = websitesSetup(t, websiteNodes("shop", "repos/shop"), builds("shop", "a.txt", "a"), dir, leaves)
	o.built = built
	says(startRealms(t, o), []string{"repos/shut", "cannot be read", "partial clone"})
}

func toTheEnd(t *testing.T, r *run.Run) {
	t.Helper()
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
}

// givenHashes is the hash that each check in the sandbox of repo was given, in their order: "" for none.
func givenHashes(r *run.Run, fake *sandboxfake.Sandbox, repo string) []string {
	var sandboxes, hashes []string
	for _, up := range fake.Ups {
		if up.Leaf == r.RepoDir(repo) {
			sandboxes = append(sandboxes, up.Name)
		}
	}
	for i, c := range fake.Execs {
		if slices.Contains(sandboxes, fake.ExecEnvs[i]) && (c.Env["YGG_CHECK_RESULT"] != "" || slices.Equal(c.Argv, []string{"true"})) {
			hashes = append(hashes, c.Env[DesignEnv])
		}
	}
	return hashes
}

func wantHashes(t *testing.T, r *run.Run, fake *sandboxfake.Sandbox, repo string, want ...string) {
	t.Helper()
	if got := givenHashes(r, fake, repo); !slices.Equal(got, want) {
		t.Errorf("the checks of %s were given the hashes %q, want %q", repo, got, want)
	}
}

// Without a design input for the run, each website is checked against its own design/, as its branch started from it.
func TestEachWebsiteIsGivenTheHashOfItsOwnDesign(t *testing.T) {
	t.Parallel()
	shop, shopHash := ownDesign(t, "")
	site, siteHash := ownDesign(t, "/* the site */\n")
	if shopHash == siteHash {
		t.Fatal("the two designs are the same")
	}
	r, fake := websites(t, websiteNodes("shop", "repos/shop")+websiteNodes("site", "repos/site"),
		builds("shop", "a.txt", "a")+builds("site", "a.txt", "a"), "", map[string]map[string]string{"repos/shop": shop, "repos/site": site})
	toTheEnd(t, r)
	wantHashes(t, r, fake, "repos/shop", shopHash, shopHash)
	wantHashes(t, r, fake, "repos/site", siteHash, siteHash)
	if r.State.DesignSHA256 != "" {
		t.Errorf("the run records the design input %s, and it has none", r.State.DesignSHA256)
	}
	for repo, want := range map[string]string{"repos/shop": shopHash, "repos/site": siteHash} {
		if got := r.State.Leaves[repo].Checked; len(got) == 0 || got[0].DesignSHA256 != want {
			t.Errorf("%s has the records %+v, want the design hash %s", repo, got, want)
		}
	}
}

const notTheSame = "the commit does not hold the same design"

// What a session does to design/ changes nothing of what the checks compare with, in its own task and in the next one.
// The attempt that changed it fails before any check runs, and the next session is told.
func TestASessionThatChangesTheDesignChangesNoHash(t *testing.T) {
	t.Parallel()
	files, hash := ownDesign(t, "")
	was := strings.ReplaceAll(strings.TrimSuffix(files[page], "\n"), `"`, `\"`)
	attempts := builds("one", page, "mine") + strings.TrimPrefix(builds("one", page, was), "  one:\n")
	r, fake := websites(t, websiteNodes("one", "repos/web")+websiteNodes("two", "repos/web"),
		attempts+builds("two", "a.txt", "a"), "", map[string]map[string]string{"repos/web": files})
	toTheEnd(t, r)
	wantHashes(t, r, fake, "repos/web", hash, hash, hash, hash)
	raised := eventsNamed(t, r, gungnir.EventFindingRaised)
	if len(raised) != 1 || !strings.Contains(raised[0].Note, notTheSame) || raised[0].Attempt != 1 {
		t.Errorf("the findings are %+v, want one of attempt 1 that says %q", raised, notTheSame)
	}
	if got := r.State.Loops["one"].State.Attempt; got != 2 {
		t.Errorf("the task took %d attempts, want 2", got)
	}
}

// The commit that lands holds the design that the website is judged by: the one of the run's design input too. Here the
// loop's checks passed, and the branch got another commit since.
func TestALandingHoldsTheSameDesign(t *testing.T) {
	t.Parallel()
	input, _ := designFixture(t)
	for name, c := range map[string]struct{ design, recheck string }{
		"its own":                     {"", ""},
		"the run's":                   {input, ""},
		"its own, with checks kept":   {"", ", recheck: changed"},
		"the run's, with checks kept": {input, ", recheck: changed"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files, _ := ownDesign(t, "")
			nodes := "  - { id: one, kind: merge, repo: repos/web, checks: [gate]" + c.recheck + " }\n"
			r, _ := websites(t, nodes, "", c.design, map[string]map[string]string{"repos/web": files})
			web, err := r.Leaf("repos/web")
			if err != nil {
				t.Fatal(err)
			}
			main, err := web.Rev(bg, "main")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := web.Git(bg, "rm", "-q", "design/tokens.json"); err != nil {
				t.Fatal(err)
			}
			head, _, err := web.Checkpoint(bg, "a commit with another design")
			if err != nil {
				t.Fatal(err)
			}
			rl, err := r.Setup.RealmOf("repos/web")
			if err != nil {
				t.Fatal(err)
			}
			rec := r.State.Leaves["repos/web"]
			rec.Checkpoint = head
			rec.Checked = []run.CheckRecord{{Check: "gate", Commit: head, Main: main, RealmSHA256: rl.Hash,
				DesignSHA256: r.State.DesignHash("repos/web"), Loop: "one", Attempt: 1, Ended: time.Now().UTC()}}
			r.State.Leaves["repos/web"] = rec
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusFailed || !strings.Contains(ledgerText(t, r), notTheSame) {
				t.Errorf("Advance() = %+v, %v, want a landing that is refused because %s\n%s", out, err, notTheSame, ledgerText(t, r))
			}
			if after, err := web.Rev(bg, "main"); err != nil || after != main {
				t.Errorf("main moved to %s (%v)", after, err)
			}
		})
	}
}

// A design/ that Odin's reader refuses, or none, gives no hash: the realm's check then fails, as it is for the check to say.
func TestAnUnsoundDesignGivesNoHash(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(files map[string]string){
		"a git file":     func(files map[string]string) { files["design/logo/.gitignore"] = "*.png\n" },
		"a file missing": func(files map[string]string) { delete(files, "design/tokens.json") },
		"no design":      func(files map[string]string) { clear(files) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files, _ := ownDesign(t, "")
			change(files)
			r, fake := websites(t, websiteNodes("one", "repos/web"), builds("one", "a.txt", "a"), "", map[string]map[string]string{"repos/web": files})
			toTheEnd(t, r)
			wantHashes(t, r, fake, "repos/web", "", "")
			for _, c := range fake.Execs {
				if v, ok := c.Env[DesignEnv]; ok {
					t.Errorf("%q was given %s=%q", c.Argv, DesignEnv, v)
				}
			}
		})
	}
}

// The design input of the run counts for every website: one that holds it passes, and one that holds a design of its own
// fails.
func TestTheRunsDesignInputWins(t *testing.T) {
	t.Parallel()
	dir, in := designFixture(t)
	shop, _ := ownDesign(t, "")
	site, _ := ownDesign(t, "/* the site */\n")
	r, fake := websites(t, websiteNodes("shop", "repos/shop")+websiteNodes("site", "repos/site"),
		builds("shop", "a.txt", "a")+builds("site", "a.txt", "a"), dir, map[string]map[string]string{"repos/shop": shop, "repos/site": site})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != "site" {
		t.Fatalf("Advance() = %+v, %v, want a stop at the site\n%s", out, err, ledgerText(t, r))
	}
	wantHashes(t, r, fake, "repos/shop", in.SHA256, in.SHA256)
	wantHashes(t, r, fake, "repos/site")
	raised := eventsNamed(t, r, gungnir.EventFindingRaised)
	if len(raised) != 1 || raised[0].Node != "site" || !strings.Contains(raised[0].Note, notTheSame+": the run records sha256:"+in.SHA256) {
		t.Errorf("the findings are %+v, want one of the site that names the hash of the run's design input", raised)
	}
	for repo, l := range r.State.Leaves {
		if l.DesignSHA256 != "" {
			t.Errorf("%s records a hash of its own, %s", repo, l.DesignSHA256)
		}
	}
}

// A resumed run gives the hash that it recorded, also when main has another design/ by then.
func TestAResumedRunKeepsTheHash(t *testing.T) {
	t.Parallel()
	files, hash := ownDesign(t, "")
	r, fake := websites(t, websiteNodes("one", "repos/web"), builds("one", "a.txt", "a"), "", map[string]map[string]string{"repos/web": files})
	recorded := maps.Clone(r.State.Leaves)
	if recorded["repos/web"].DesignSHA256 != hash {
		t.Fatalf("the run records %q for the website when it starts, want %s", recorded["repos/web"].DesignSHA256, hash)
	}
	web, err := r.Leaf("repos/web")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(web.Dir(), "design", "tokens.css"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other, _, err := web.Checkpoint(bg, "another design")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := web.Git(bg, "update-ref", "refs/heads/main", other); err != nil {
		t.Fatal(err)
	}
	if _, err := web.Git(bg, "reset", "-q", "--hard", "HEAD~1"); err != nil { // the run's branch is where the run left it
		t.Fatal(err)
	}
	id, project := r.State.ID, r.Project
	r.Close()
	r, err = run.OpenWith(bg, project, id, "", run.Hooks{NewSandbox: func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return fake, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	if got := r.State.Leaves["repos/web"].DesignSHA256; got != hash {
		t.Errorf("the resumed run has the hash %q, want %s", got, hash)
	}
	// The task passes with the recorded hash. The other design on main is a person's, so the landing stops for them.
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || out.Err == nil || !strings.Contains(out.Err.Error(), "node one-merge: a person changed design/ on main of repos/web") || !strings.Contains(out.Err.Error(), other[:12]) {
		t.Fatalf("Advance() = %+v, %v, want a landing that stops for the person's commit %s\n%s", out, err, other, ledgerText(t, r))
	}
	if web, err = r.Leaf("repos/web"); err != nil {
		t.Fatal(err)
	}
	if main, err := web.Git(bg, "rev-parse", "refs/heads/main"); err != nil || main != other {
		t.Errorf("main is at %s, %v, want the person's commit %s", main, err, other)
	}
	wantHashes(t, r, fake, "repos/web", hash)
}

// A leaf with no user interface has no design to be checked against, whatever its folder design/ holds.
func TestALeafWithNoUserInterfaceIsGivenNoHash(t *testing.T) {
	t.Parallel()
	files, _ := ownDesign(t, "")
	tool := acceptanceRealm("tool-toy", "", false, "proxy.golang.org", "")
	tool.pack = "leaf:\n  description: A tool\n  template: templates/leaf\n  first_commit: [LICENSE]\n  implementer: p.md\n  checks: [unit]\n" + tool.pack
	tool.files["templates/leaf/LICENSE"] = "licence\n"
	fake := &sandboxfake.Sandbox{}
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: "  - { id: touch, kind: exec, repo: repos/tool, run: [echo, touched] }\n", script: "steps: {}\n",
		realms: []realmFiles{tool}, leaves: map[string]string{"repos/tool": "tool-toy"}, leafFiles: map[string]map[string]string{"repos/tool": files}, sandbox: fake})
	toTheEnd(t, r)
	if got := r.State.Leaves["repos/tool"].DesignSHA256; got != "" || strings.Contains(ledgerText(t, r), "design") {
		t.Errorf("the leaf records the hash %q", got)
	}
	if i := slices.IndexFunc(fake.Execs, func(c gungnir.Cmd) bool { _, ok := c.Env[DesignEnv]; return ok }); i >= 0 {
		t.Errorf("%q was given a design hash", fake.Execs[i].Argv)
	}
}

// A check that passed with the website's own hash is not run again at the landing.
func TestACheckWithTheWebsitesHashIsUsedAgain(t *testing.T) {
	t.Parallel()
	files, hash := ownDesign(t, "")
	nodes := strings.Replace(websiteNodes("one", "repos/web"), "checks: [gate] }", "checks: [unit], recheck: changed }", 1)
	r, fake := websites(t, nodes, builds("one", "a.txt", "a"), "", map[string]map[string]string{"repos/web": files})
	toTheEnd(t, r)
	wantHashes(t, r, fake, "repos/web", hash)
}

// changesMain commits change, made in the leaf's folder, on the leaf's main as a person does, and puts the leaf back where
// it was. It returns main.
func changesMain(t *testing.T, r *run.Run, repo string, change func(dir string)) string {
	t.Helper()
	l, err := r.Leaf(repo)
	if err != nil {
		t.Fatal(err)
	}
	do := func(args ...string) string {
		t.Helper()
		out, err := l.Git(bg, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	branch := do("branch", "--show-current")
	do("switch", "-q", "main")
	change(l.Dir())
	do("add", "-A")
	do("commit", "-q", "-m", "a person's commit")
	main := do("rev-parse", "HEAD")
	do("switch", "-q", branch)
	return main
}

func putFile(t *testing.T, name, text string) func(dir string) {
	return func(dir string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const page = "design/reference/playground.html"

// stoppedBefore is a run of the websites leaves in which a person approves each gate node of nodes.
func stoppedBefore(t *testing.T, gate, nodes, steps, designDir string, leaves map[string]map[string]string) (*run.Run, *sandboxfake.Sandbox) {
	t.Helper()
	o := websitesSetup(t, nodes, steps, designDir, leaves)
	o.mode, o.roles = "key-points", defaultRoles+"gates:\n  merge: stop\n"
	r := startRealms(t, o)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != gate {
		t.Fatalf("Advance() = %+v, %v, want a stop at %s\n%s", out, err, gate, ledgerText(t, r))
	}
	return r, o.sandbox
}

func approved(t *testing.T, r *run.Run, gate string) Outcome {
	t.Helper()
	if err := Approve(bg, r, gate, Note(r, gate, "")); err != nil {
		t.Fatal(err)
	}
	out, err := Advance(bg, r)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const gatedLanding = "  - { id: one-gate, kind: gate, gate: merge }\n" +
	"  - { id: one-merge, kind: merge, repo: repos/web, checks: [gate], back_to: one }\n"

func loopOf(id string) string { return strings.SplitAfter(websiteNodes(id, "repos/web"), "\n")[0] }

// The four steps: the task passes, a person commits another design to main, and the landing stops for a person. It does
// not go back to the task, and main keeps the person's design. A resume says the same again, until the person takes the
// change back.
func TestALandingStopsForAPersonWhoChangedTheDesignOnMain(t *testing.T) {
	t.Parallel()
	input, _ := designFixture(t)
	for name, designDir := range map[string]string{"its own": "", "the run's": input} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files, _ := ownDesign(t, "")
			r, _ := stoppedBefore(t, "one-gate", loopOf("one")+gatedLanding, builds("one", "a.txt", "a"), designDir, map[string]map[string]string{"repos/web": files})
			main := changesMain(t, r, "repos/web", putFile(t, page, "a person's\n"))
			sessions := len(eventsNamed(t, r, gungnir.EventNodeStarted))
			stops := func(out Outcome) {
				t.Helper()
				if out.Status != run.StatusFailed || out.Err == nil {
					t.Fatalf("Advance() = %+v, want a stop\n%s", out, ledgerText(t, r))
				}
				for _, want := range []string{main[:12], "design/ on main", "nothing was landed", "new run"} {
					if !strings.Contains(out.Err.Error(), want) {
						t.Errorf("the stop does not say %q: %v", want, out.Err)
					}
				}
				web, err := r.Leaf("repos/web")
				if err != nil {
					t.Fatal(err)
				}
				if got, err := web.Rev(bg, "main"); err != nil || got != main {
					t.Errorf("main is at %s (%v), want the person's %s", got, err, main)
				}
				if got := eventsNamed(t, r, gungnir.EventNodeReturned); len(got) != 0 {
					t.Errorf("the task went back: %+v", got)
				}
				for _, e := range eventsNamed(t, r, gungnir.EventNodeStarted)[sessions:] {
					if e.Node != "one-merge" {
						t.Errorf("%s ran after the stop", e.Node)
					}
				}
			}
			stops(approved(t, r, "one-gate"))
			again, err := Advance(bg, r)
			if err != nil {
				t.Fatal(err)
			}
			stops(again)
			changesMain(t, r, "repos/web", putFile(t, page, files[page]))
			toTheEnd(t, r)
		})
	}
}

// A person takes back the copy of the design input that init made, so main is where it was before the run: the landing stops
// for them all the same.
func TestALandingStopsForAPersonWhoTookTheCopyBack(t *testing.T) {
	t.Parallel()
	input, _ := designFixture(t)
	o := websitesSetup(t, initNode+loopOf("one")+gatedLanding, builds("one", "a.txt", "a"), input, map[string]map[string]string{"repos/web": {}})
	o.mode, o.roles = "key-points", defaultRoles+"gates:\n  merge: stop\n"
	r := startRealms(t, o)
	if err := os.MkdirAll(filepath.Join(r.Project, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Project, "docs", "leaves.yaml"), []byte("leaves:\n  repos/web:\n    realm: web-toy\n    realm_version: 0.1.0\n    description: The website.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Gate != "one-gate" {
		t.Fatalf("Advance() = %+v, %v, want a stop at one-gate\n%s", out, err, ledgerText(t, r))
	}
	main := changesMain(t, r, "repos/web", func(dir string) {
		if _, err := git.Run(bg, dir, "rm", "-q", "-r", "design"); err != nil {
			t.Fatal(err)
		}
	})
	sessions := len(eventsNamed(t, r, gungnir.EventNodeStarted))
	out := approved(t, r, "one-gate")
	if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), main[:12]) {
		t.Fatalf("Advance() = %+v, want a stop that names %.12s\n%s", out, main, ledgerText(t, r))
	}
	for _, want := range []string{"checks the website against its design input", "with that design as --design", "without --design"} {
		if !strings.Contains(out.Err.Error(), want) {
			t.Errorf("the stop does not say %q: %v", want, out.Err)
		}
	}
	for _, e := range eventsNamed(t, r, gungnir.EventNodeStarted)[sessions:] {
		if e.Node != "one-merge" {
			t.Errorf("%s ran after the stop", e.Node)
		}
	}
}

// A task whose branch starts from a person's design, as after a task that was given up, stops for a person at its first
// attempt: no session is told to put a design back.
func TestATaskThatStartsFromAPersonsDesignStops(t *testing.T) {
	t.Parallel()
	files, _ := ownDesign(t, "")
	first := strings.SplitAfter(websiteNodes("zero", "repos/site"), "\n")[0]
	r, _ := stoppedBefore(t, "one-gate", first+"  - { id: one-gate, kind: gate, gate: merge }\n"+websiteNodes("one", "repos/web"),
		builds("zero", "a.txt", "a")+builds("one", "a.txt", "a"), "", map[string]map[string]string{"repos/web": files, "repos/site": files})
	main := changesMain(t, r, "repos/web", putFile(t, page, "a person's\n"))
	if _, err := git.Run(bg, r.RepoDir("repos/web"), "merge", "-q", "--ff-only", "main"); err != nil {
		t.Fatal(err)
	}
	out := approved(t, r, "one-gate")
	if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), main[:12]) || len(eventsNamed(t, r, gungnir.EventFindingRaised)) != 0 {
		t.Errorf("Advance() = %+v, want a stop for a person and no finding\n%s", out, ledgerText(t, r))
	}
}

// What a person changes on main outside design/ is merged, as before.
func TestAPersonsOtherChangeOnMainLands(t *testing.T) {
	t.Parallel()
	files, _ := ownDesign(t, "")
	r, _ := stoppedBefore(t, "one-gate", loopOf("one")+gatedLanding, builds("one", "a.txt", "a"), "", map[string]map[string]string{"repos/web": files})
	changesMain(t, r, "repos/web", putFile(t, "b.txt", "a person's\n"))
	if out := approved(t, r, "one-gate"); out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v\n%s", out, ledgerText(t, r))
	}
	for _, f := range []string{"a.txt", "b.txt"} {
		if _, err := os.Stat(filepath.Join(r.RepoDir("repos/web"), f)); err != nil {
			t.Error(err)
		}
	}
}

// A failed check at a pointer move goes back to the task, but not when a person changed design/ on main since the landing.
func TestAPointerMoveStopsForAPersonWhoChangedTheDesignOnMain(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		file  string
		moved bool // the leaf is at the person's commit too, so the checks run on it
		back  int
	}{"the design": {page, true, 0}, "the design, on main alone": {page, false, 0}, "another file": {"b.txt", true, 1}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files, _ := ownDesign(t, "")
			nodes := loopOf("one") + "  - { id: one-merge, kind: merge, repo: repos/web, checks: [gate] }\n" +
				"  - { id: one-gate, kind: gate, gate: merge }\n" +
				"  - { id: one-move, kind: pointer, repo: repos/web, checks: [fails], back_to: one, returns: 1 }\n"
			o := websitesSetup(t, nodes, builds("one", "a.txt", "a"), "", map[string]map[string]string{"repos/web": files})
			o.realms[0].pack = strings.Replace(o.realms[0].pack, "  gate: [", "  fails: [\"false\"]\n  gate: [", 1)
			o.mode, o.roles = "key-points", defaultRoles+"gates:\n  merge: stop\n"
			r := startRealms(t, o)
			if out, err := Advance(bg, r); err != nil || out.Gate != "one-gate" {
				t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
			}
			main := changesMain(t, r, "repos/web", putFile(t, c.file, "a person's\n"))
			if c.moved {
				if _, err := git.Run(bg, r.RepoDir("repos/web"), "merge", "-q", "--ff-only", "main"); err != nil {
					t.Fatal(err)
				}
			}
			out := approved(t, r, "one-gate")
			if got := len(eventsNamed(t, r, gungnir.EventNodeReturned)); got != c.back {
				t.Errorf("the task went back %d times, want %d\n%s", got, c.back, ledgerText(t, r))
			}
			if c.back > 0 {
				return
			}
			landed := r.State.Leaves["repos/web"].Landed
			if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), main[:12]) || !strings.Contains(out.Err.Error(), "pointer") ||
				!strings.Contains(out.Err.Error(), "git branch -f main "+landed) {
				t.Errorf("Advance() = %+v, want a stop that names %.12s, and the whole id of the landed commit, %s", out, main, landed)
			}
		})
	}
}

// What the stop at the pointer move says works: with main put back to the landed commit, a resume moves the pointer.
func TestAPointerMovesOnceMainIsPutBack(t *testing.T) {
	t.Parallel()
	for name, moved := range map[string]bool{"main alone": false, "the leaf too": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files, _ := ownDesign(t, "")
			nodes := loopOf("one") + "  - { id: one-merge, kind: merge, repo: repos/web, checks: [gate] }\n" +
				"  - { id: one-gate, kind: gate, gate: merge }\n  - { id: one-move, kind: pointer, repo: repos/web, checks: [stays], back_to: one, returns: 1 }\n"
			o := websitesSetup(t, nodes, builds("one", "a.txt", "a"), "", map[string]map[string]string{"repos/web": files})
			o.realms[0].pack = strings.Replace(o.realms[0].pack, "  gate: [", "  stays: [\"sh\", \"-c\", \"! grep -q person "+page+"\"]\n  gate: [", 1)
			o.mode, o.roles = "key-points", defaultRoles+"gates:\n  merge: stop\n"
			r := startRealms(t, o)
			if out, err := Advance(bg, r); err != nil || out.Gate != "one-gate" {
				t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
			}
			dir := r.RepoDir("repos/web")
			changesMain(t, r, "repos/web", putFile(t, page, "a person's\n"))
			if moved {
				if _, err := git.Run(bg, dir, "merge", "-q", "--ff-only", "main"); err != nil {
					t.Fatal(err)
				}
			}
			out := approved(t, r, "one-gate")
			if out.Status != run.StatusFailed {
				t.Fatalf("Advance() = %+v, want a stop\n%s", out, ledgerText(t, r))
			}
			_, commit, ok := strings.Cut(out.Err.Error(), "git branch -f main ")
			if !ok || len(commit) < 40 {
				t.Fatalf("the stop names no commit to put main back to: %v", out.Err)
			}
			if _, err := git.Run(bg, dir, "branch", "-f", "main", commit[:40]); err != nil {
				t.Fatal(err)
			}
			id, project := r.State.ID, r.Project
			r.Close()
			r, err := openWithFake(project, id, o.sandbox)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { r.Close() })
			toTheEnd(t, r)
			if len(eventsNamed(t, r, gungnir.EventPointerMoved)) != 1 {
				t.Errorf("the pointer did not move\n%s", ledgerText(t, r))
			}
		})
	}
}

// A task does not start when a person changed the design on main: nobody pays for work that cannot land. It starts once the
// change is taken back, and is given the recorded hash.
func TestATaskDoesNotStartOnAPersonsDesign(t *testing.T) {
	t.Parallel()
	files, hash := ownDesign(t, "")
	shape := strings.Replace(taskShape, "      - { id: move, kind: pointer, realm: leaf }\n", "", 1)
	gate := "      - { id: feature-gate, kind: gate, gate: feature }\n"
	shape = strings.Replace(shape, gate, "", 1) + strings.Replace(gate, "gate: feature", "gate: merge", 1)
	shape = strings.Replace(shape, "kind: merge, realm: leaf }", "kind: merge, realm: leaf, recheck: changed }", 1) // the check runs in the loop alone
	plan := planOf(taskOf("p-T001", "repos/web", "S"), taskOf("p-T002", "repos/web", "S", "p-T001"))
	steps := "  plan:\n    - result: { status: ok, summary: planned, output: " + plan + " }\n" +
		builds("p-t001-implement", "a.txt", "a") + builds("p-t002-implement", "b.txt", "b")
	r, fake := stoppedBefore(t, "p-t001-feature-gate", shape, steps, "", map[string]map[string]string{"repos/web": files})
	was := changesMain(t, r, "repos/web", putFile(t, page, "a person's\n"))
	out := approved(t, r, "p-t001-feature-gate")
	if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), was[:12]) || !strings.Contains(out.Err.Error(), "the task did not start") {
		t.Fatalf("Advance() = %+v, want the second task to stop at the person's change\n%s", out, ledgerText(t, r))
	}
	for _, f := range r.State.Features {
		if want := map[string]schema.TaskStatus{"p-T001": schema.TaskDone, "p-T002": schema.TaskTodo}[f.ID]; f.Status != want {
			t.Errorf("%s is %s, want %s", f.ID, f.Status, want)
		}
	}
	wantHashes(t, r, fake, "repos/web", hash)
	changesMain(t, r, "repos/web", putFile(t, page, files[page]))
	// The landing runs the check again, since main moved. This realm's check fails there, with no file for its result, and
	// is not in the list; what counts here is that the task was built, and the hash.
	if _, err := Advance(bg, r); err != nil || len(eventsNamed(t, r, gungnir.EventTaskStarted)) != 2 {
		t.Fatalf("Advance() = %v, want the second task started\n%s", err, ledgerText(t, r))
	}
	wantHashes(t, r, fake, "repos/web", hash, hash)
}

// A website whose .gitattributes changes what git stores cannot hold the design input: init stops there.
func TestInitStopsWhenGitStoresAnotherDesign(t *testing.T) {
	t.Parallel()
	input := t.TempDir()
	from, _ := designFixture(t)
	if err := os.CopyFS(input, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "reference", "playground.html"), []byte("one\r\ntwo\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		attributes string
		status     run.Status
	}{"line ends": {"* text=auto\n", run.StatusFailed}, "none": {"", run.StatusDone}} {
		realms := uiRealms(true)
		if c.attributes != "" {
			realms[0].files["templates/leaf/.gitattributes"] = c.attributes
		}
		r := uiRun(t, input, realms)
		out, err := Advance(bg, r)
		if err != nil || out.Status != c.status {
			t.Fatalf("%s: Advance() = %+v, %v, want %s", name, out, err, c.status)
		}
		if c.status == run.StatusFailed && (!strings.Contains(out.Err.Error(), ".gitattributes") || !strings.Contains(out.Err.Error(), "repos/web")) {
			t.Errorf("the stop is %v, want one that names the website and .gitattributes", out.Err)
		}
	}
}

// A run that was killed after a leaf got its branch, and before run.json had its record, takes the branch when it stands
// exactly at main. With a branch anywhere else it is refused, as ever.
func TestAStartTakesTheBranchOfAKilledOne(t *testing.T) {
	t.Parallel()
	files, hash := ownDesign(t, "")
	for name, ahead := range map[string]bool{"at main": false, "with a commit": true} {
		r, _ := websites(t, websiteNodes("one", "repos/web"), builds("one", "a.txt", "a"), "", map[string]map[string]string{"repos/web": files, "repos/site": files})
		withLeaves(t, r.Project, "repos/site")
		site, branch := filepath.Join(r.Project, "repos/site"), run.Branch(r.State.ID)
		if _, err := git.Run(bg, site, "switch", "-q", "-c", branch, "main"); err != nil {
			t.Fatal(err)
		}
		if ahead {
			if _, err := git.Run(bg, site, "commit", "-q", "--allow-empty", "-m", "work"); err != nil {
				t.Fatal(err)
			}
		}
		err := r.AddLeaf(bg, "repos/site")
		if ahead {
			if err == nil || !strings.Contains(err.Error(), "already exists") {
				t.Errorf("%s: AddLeaf() = %v, want a refusal", name, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: AddLeaf() = %v", name, err)
		}
		if rec := r.State.Leaves["repos/site"]; rec.DesignSHA256 != hash || rec.Branch != branch || rec.Base == "" {
			t.Errorf("%s: the record is %+v", name, rec)
		}
	}
}
