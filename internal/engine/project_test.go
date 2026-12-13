package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// The input project (change graph spec §3.3, CG-T09): a scratch node that declares it finds a copy of the project's
// committed files in project/ of its workspace, made again for every try, and its prompt names the commits.

// surveyNode is a planner that reads the project, with a brief.
const surveyNode = "  - { id: survey, kind: agent, role: planner, prompt: p.md, scratch: true, input: [brief, project, rejection], output: ygg.implement/v1 }\n"

// otherNode is a planner that does not declare the project.
const otherNode = "  - { id: other, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.implement/v1 }\n"

// gitOut runs git in dir and returns its trimmed output.
func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git.Run(bg, dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// shAction is a scripted action that runs sh in the session's workspace.
func shAction(sh string) string { return "{ run: { argv: [sh, -c, " + quote(sh) + "] } }" }

// projectRun makes a test run, with a fake sandbox, of nodes whose project umbrella holds a committed README.md and has its leaf repos/app
// checked out, as an operator's clone has (the copy, as the grade's export, takes each leaf from its checkout), after
// commit has changed the project's clone, and starts it.
func projectRun(t *testing.T, nodes, script string, commit func(project string), h run.Hooks) *run.Run {
	t.Helper()
	o := startOptions(t, setup{nodes: nodes, script: script, mode: "unattended", hooks: h})
	// A fake sandbox runs the sessions' commands in their workspaces.
	cfg, err := os.OpenFile(o.Config, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = cfg.WriteString("sandbox:\n  engine: unix:///run/ygg-test.sock\n")
	if cerr := cfg.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}
	fake := &sandboxfake.Sandbox{}
	o.Hooks.NewSandbox = func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return fake, nil }
	if err := os.WriteFile(filepath.Join(o.Project, "README.md"), []byte("# Example Studio\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, o.Project, "add", "README.md")
	gitOut(t, o.Project, "commit", "-q", "-m", "a readme")
	gitOut(t, o.Project, "submodule", "update", "--init", "-q", "repos/app")
	if commit != nil {
		commit(o.Project)
	}
	r, err := run.Start(bg, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// The named test (CG-T09): the planner reads project/README.md, writes project/WRITTEN and edits the README; its retry,
// a reseed, finds a fresh copy; the project has neither change; a brief over the bound, written to inputs/, which every
// prompt empties, leaves project/ whole; the prompt holds the section with the umbrella's commit and the leaf's. A node
// that does not declare the input gets no project/.
func TestAScratchNodeThatDeclaresProjectReadsAFreshCopy(t *testing.T) {
	t.Parallel()
	seen := t.TempDir()
	try := func(n string) string {
		return shAction("cp project/README.md " + seen + "/readme-" + n + "; cp project/repos/app/README.md " + seen + "/leaf-" + n + "; " +
			"if test -e project/WRITTEN; then echo yes; else echo no; fi > " + seen + "/written-" + n + "; " +
			"if test -f inputs/brief.md; then echo yes; else echo no; fi > " + seen + "/brief-" + n + "; " +
			"echo written > project/WRITTEN; echo edited > project/README.md; echo edited > project/repos/app/README.md")
	}
	script := "steps:\n  survey:\n" +
		"    - actions: [ " + try("1") + " ]\n      error: the CLI crashed\n      kind: transient\n" +
		"    - actions: [ " + try("2") + " ]\n      result: { status: ok, summary: read the project, output: '{\"summary\": \"done\"}' }\n" +
		"  other:\n    - actions: [ " + shAction("if test -e project; then echo yes; else echo no; fi > "+seen+"/other") + " ]\n" +
		"      result: { status: ok, summary: did other work, output: '{\"summary\": \"done\"}' }\n"
	w := &waits{}
	r := projectRun(t, surveyNode+otherNode, script, nil, hooks(w))
	r.Setup.BriefText = strings.Repeat("Build Example Studio's gallery.\n", 4000) // over maxInlineInput: it goes to inputs/
	leafReadme := readFile(t, filepath.Join(r.Project, "repos", "app", "README.md"))
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone || len(w.got) != 1 {
		t.Fatalf("Advance() = %+v, %v after %d waits; want done after one retry\n%s", out, err, len(w.got), ledgerText(t, r))
	}
	for _, n := range []string{"1", "2"} {
		if got := readFile(t, filepath.Join(seen, "readme-"+n)); got != "# Example Studio\n" {
			t.Errorf("try %s: project/README.md held %q; want the committed file", n, got)
		}
		if got := readFile(t, filepath.Join(seen, "leaf-"+n)); got != leafReadme {
			t.Errorf("try %s: project/repos/app/README.md held %q; want the leaf's committed file, %q", n, got, leafReadme)
		}
		if got := readFile(t, filepath.Join(seen, "written-"+n)); got != "no\n" {
			t.Errorf("try %s: project/WRITTEN was there (%q); a try starts from a fresh copy", n, got)
		}
		if got := readFile(t, filepath.Join(seen, "brief-"+n)); got != "yes\n" {
			t.Errorf("try %s: inputs/brief.md was not there (%q); the brief over the bound goes to inputs/", n, got)
		}
	}
	if got := readFile(t, filepath.Join(seen, "other")); got != "no\n" {
		t.Errorf("the node that does not declare project found project/ (%q)", got)
	}
	if _, err := os.Stat(filepath.Join(r.ScratchDir("other"), projectFolder)); err == nil {
		t.Error("the node that does not declare project has a project/ folder")
	}
	if _, err := os.Stat(filepath.Join(r.Project, "WRITTEN")); err == nil {
		t.Error("the session's project/WRITTEN reached the project")
	}
	if got := readFile(t, filepath.Join(r.Project, "README.md")); got != "# Example Studio\n" {
		t.Errorf("the project's README.md = %q; the session's edit reached it", got)
	}
	if got := readFile(t, filepath.Join(r.Project, "repos", "app", "README.md")); got != leafReadme {
		t.Errorf("the leaf's README.md = %q; the session's edit reached it", got)
	}
	umbrella := gitOut(t, r.Project, "rev-parse", "HEAD")
	leaf := gitOut(t, r.Project, "rev-parse", "HEAD:repos/app")
	want := "## Input: project\n\nA copy of the project's committed files is in `project/`, at commit `" + umbrella + "`. It is a copy: " +
		"what you write there is thrown away. Read it; do not edit it.\n"
	p := promptOf(t, r, "survey-1")
	if !strings.Contains(p, want) || !strings.Contains(p, "`repos/app` at `"+leaf+"`") {
		t.Errorf("the prompt lacks the project's section, %q, with repos/app at %s:\n%s", want, leaf, p)
	}
}

// commitLink commits a symbolic link at link, to target, in the repo at dir.
func commitLink(t *testing.T, dir, link, target string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, link)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
		t.Fatal(err)
	}
	gitOut(t, dir, "add", link)
	gitOut(t, dir, "commit", "-q", "-m", "a link")
}

// ranMarker is a scripted step that writes ran in dir, so a test sees whether the session started.
func ranMarker(node, dir string) string {
	return "steps:\n  " + node + ":\n    - actions: [ " + shAction("echo ran > "+dir+"/ran") + " ]\n" +
		"      result: { status: ok, summary: ran, output: '{\"summary\": \"done\"}' }\n"
}

// The named test (CG-T09): a committed symbolic link, in the umbrella or in a leaf, to /etc/passwd or to ../.., fails
// the node before the session, with an error that names the link, as the grade's export refuses every link (B-406). Nothing
// outside the project is read, and no project/ is left behind.
func TestTheProjectCopyRefusesLinks(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ where, target string }{
		{"umbrella", "/etc/passwd"}, {"umbrella", "../.."}, {"leaf", "/etc/passwd"}, {"leaf", "../.."},
	} {
		t.Run(c.where+" to "+c.target, func(t *testing.T) {
			t.Parallel()
			seen := t.TempDir()
			link := "docs/escape"
			commit := func(project string) {
				if c.where == "umbrella" {
					commitLink(t, project, link, c.target)
					return
				}
				// The leaf's commit, with the link, is the one the umbrella records.
				commitLink(t, filepath.Join(project, "repos", "app"), link, c.target)
				gitOut(t, project, "add", "repos/app")
				gitOut(t, project, "commit", "-q", "-m", "the leaf with a link")
			}
			r := projectRun(t, surveyNode, ranMarker("survey", seen), commit, run.Hooks{})
			r.Setup.BriefText = "Build Example Studio's gallery."
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusFailed || out.Err == nil {
				t.Fatalf("Advance() = %+v, %v; want the node failed", out, err)
			}
			for _, want := range []string{"node survey", "project", "escape", "not a regular file"} {
				if !strings.Contains(out.Err.Error(), want) {
					t.Errorf("the failure %q does not say %q", out.Err, want)
				}
			}
			if _, err := os.Stat(filepath.Join(seen, "ran")); err == nil {
				t.Error("the session started; the node fails before it")
			}
			ws := r.ScratchDir("survey")
			if _, err := os.Lstat(filepath.Join(ws, projectFolder)); err == nil {
				t.Error("a project/ folder was left behind")
			}
			passwd, _ := os.ReadFile("/etc/passwd")
			filepath.WalkDir(ws, func(p string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				if d.Type()&os.ModeSymlink != 0 {
					t.Errorf("the workspace holds the link %s", p)
					return nil
				}
				if b, _ := os.ReadFile(p); len(passwd) > 0 && strings.Contains(string(b), string(passwd)) {
					t.Errorf("%s holds /etc/passwd", p)
				}
				return nil
			})
		})
	}
}

// committedSize is the bytes and the files of the project's committed files that the copy takes: the umbrella's at
// HEAD and the leaf repos/app's at the commit the umbrella records, as git ls-tree lists them.
func committedSize(t *testing.T, r *run.Run) (int64, int) {
	t.Helper()
	var total int64
	var files int
	count := func(dir, rev string) {
		for _, line := range strings.Split(gitOut(t, dir, "ls-tree", "-r", "-l", rev), "\n") {
			f := strings.Fields(line)
			if len(f) < 4 || f[0] == "160000" {
				continue
			}
			n, err := strconv.ParseInt(f[3], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			total += n
			files++
		}
	}
	count(r.Project, "HEAD")
	count(filepath.Join(r.Project, "repos", "app"), gitOut(t, r.Project, "rev-parse", "HEAD:repos/app"))
	return total, files
}

// The named test (CG-T09): with the caps lowered through the run's hook, a project one byte over, and one file over,
// each fail the node before the session starts, and the failure names the size, the file count and the cap. A
// project at the cap is copied.
func TestTheProjectCopyRefusesOverTheCap(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name         string
		bytes, files int // the cap, from the project's size and count
		refused      bool
	}{
		{"one byte over", -1, 0, true}, {"one file over", 0, -1, true}, {"at the cap", 0, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			seen := t.TempDir()
			r := projectRun(t, surveyNode, ranMarker("survey", seen), nil, run.Hooks{})
			r.Setup.BriefText = "Build Example Studio's gallery."
			size, files := committedSize(t, r)
			r.Setup.ProjectCap = run.ProjectCap{Bytes: size + int64(c.bytes), Files: files + c.files}
			out, err := Advance(bg, r)
			if err != nil {
				t.Fatal(err)
			}
			_, ranErr := os.Stat(filepath.Join(seen, "ran"))
			if !c.refused {
				if out.Status != run.StatusDone || ranErr != nil {
					t.Errorf("Advance() = %+v, the session ran: %v; want a project at the cap copied", out, ranErr == nil)
				}
				return
			}
			if out.Status != run.StatusFailed || out.Err == nil {
				t.Fatalf("Advance() = %+v; want the node failed", out)
			}
			for _, want := range []string{"node survey", fmt.Sprintf("%d bytes", size), fmt.Sprintf("%d files", files),
				fmt.Sprintf("%d bytes and %d files", r.Setup.ProjectCap.Bytes, r.Setup.ProjectCap.Files)} {
				if !strings.Contains(out.Err.Error(), want) {
					t.Errorf("the failure %q does not say %q", out.Err, want)
				}
			}
			if ranErr == nil {
				t.Error("the session started; the node fails before it")
			}
			if _, err := os.Lstat(filepath.Join(r.ScratchDir("survey"), projectFolder)); err == nil {
				t.Error("a project/ folder was left behind")
			}
		})
	}
}
