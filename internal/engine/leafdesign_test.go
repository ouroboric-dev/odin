package engine

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/design"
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
	web := acceptanceRealm("web-toy", "", false, "registry.npmjs.org", "")
	web.pack = "leaf:\n  ui: true\n  description: A website\n  template: templates/leaf\n  first_commit: [LICENSE]\n  implementer: p.md\n  checks: [unit]\nchecks:\n" + typedCheck(t, "unit", nil, nil) + "  gate: [\"true\"]\n" + toySandboxBlock(false, "registry.npmjs.org")
	web.files["templates/leaf/LICENSE"] = "licence\n"
	realms := map[string]string{}
	for p := range leaves {
		realms[p] = "web-toy"
	}
	fake := &sandboxfake.Sandbox{}
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: nodes, script: "steps:\n" + steps, realms: []realmFiles{web},
		leaves: realms, leafFiles: leaves, design: designDir, sandbox: fake})
	return r, fake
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

// Without a design input for the run, each website is checked against its own design/, as it was when the run started.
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

// What a session does to design/ changes nothing of what the checks compare with, in its own task and in the next one,
// which starts from it.
func TestASessionThatChangesTheDesignChangesNoHash(t *testing.T) {
	t.Parallel()
	files, hash := ownDesign(t, "")
	r, fake := websites(t, websiteNodes("one", "repos/web")+websiteNodes("two", "repos/web"),
		builds("one", "design/reference/more.css", ".more {}")+builds("two", "a.txt", "a"), "", map[string]map[string]string{"repos/web": files})
	toTheEnd(t, r)
	if in, err := design.Load(filepath.Join(r.RepoDir("repos/web"), "design")); err != nil || in.SHA256 == hash {
		t.Fatalf("the session did not change design/ (%v)", err)
	}
	wantHashes(t, r, fake, "repos/web", hash, hash, hash, hash)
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

// The design input of the run counts for every website, whatever each holds.
func TestTheRunsDesignInputWins(t *testing.T) {
	t.Parallel()
	dir, in := designFixture(t)
	shop, _ := ownDesign(t, "/* the shop */\n")
	site, _ := ownDesign(t, "/* the site */\n")
	r, fake := websites(t, websiteNodes("shop", "repos/shop")+websiteNodes("site", "repos/site"),
		builds("shop", "a.txt", "a")+builds("site", "a.txt", "a"), dir, map[string]map[string]string{"repos/shop": shop, "repos/site": site})
	toTheEnd(t, r)
	wantHashes(t, r, fake, "repos/shop", in.SHA256, in.SHA256)
	wantHashes(t, r, fake, "repos/site", in.SHA256, in.SHA256)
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
	toTheEnd(t, r)
	wantHashes(t, r, fake, "repos/web", hash, hash)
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
