package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sg runs git in dir for a sync test, with file transport allowed and an identity, and returns its trimmed output.
func sg(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "protocol.file.allow=always", "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// syncTree is a project of leaves whose origins are local bare repositories, every leaf checked out at its first commit.
type syncTree struct {
	project, base string
	origins       map[string]string // leaf name -> work clone that pushes to the leaf's bare origin
}

func newSyncTree(t *testing.T, names ...string) *syncTree {
	t.Helper()
	base := t.TempDir()
	st := &syncTree{base: base, project: filepath.Join(base, "project"), origins: map[string]string{}}
	if err := os.MkdirAll(st.project, 0o755); err != nil {
		t.Fatal(err)
	}
	sg(t, st.project, "init", "-q")
	if err := os.WriteFile(filepath.Join(st.project, "umbrella.yaml"), []byte("root: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		bare := filepath.Join(base, n+".git")
		work := filepath.Join(base, n+"-work")
		sg(t, base, "init", "-q", "--bare", bare)
		sg(t, base, "clone", "-q", bare, work)
		st.commit(t, n, "one")
		sg(t, work, "push", "-q", "origin", "main")
		sg(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")
		sg(t, st.project, "submodule", "add", "-q", "-b", "main", "file://"+bare, "repos/"+n)
		st.origins[n] = work
	}
	sg(t, st.project, "add", ".")
	sg(t, st.project, "commit", "-q", "-m", "project")
	return st
}

// commit makes a commit in the leaf's work clone and pushes it to the leaf's origin.
func (st *syncTree) commit(t *testing.T, n, msg string) {
	t.Helper()
	work := filepath.Join(st.base, n+"-work")
	if err := os.WriteFile(filepath.Join(work, msg+".txt"), []byte(msg), 0o644); err != nil {
		t.Fatal(err)
	}
	sg(t, work, "add", ".")
	sg(t, work, "commit", "-q", "-m", msg)
	if _, err := os.Stat(filepath.Join(work, ".git")); err == nil && sgHasOrigin(t, work) {
		sg(t, work, "push", "-q", "origin", "main")
	}
}

func sgHasOrigin(t *testing.T, dir string) bool {
	t.Helper()
	return sg(t, dir, "remote") != ""
}

func (st *syncTree) leaf(n string) string { return filepath.Join(st.project, "repos", n) }

func TestProjectSyncFastForwardsAndSkips(t *testing.T) {
	t.Parallel()
	st := newSyncTree(t, "clean", "detached", "dirty", "branch", "ahead", "off", "same")
	first := map[string]string{}
	for n := range st.origins {
		first[n] = sg(t, st.leaf(n), "rev-parse", "HEAD")
		sg(t, st.leaf(n), "checkout", "-q", "-B", "main", "origin/main")
	}
	for n := range st.origins {
		if n != "same" {
			st.commit(t, n, "two")
		}
	}
	sg(t, st.leaf("detached"), "checkout", "-q", "--detach")
	sg(t, st.leaf("detached"), "branch", "-q", "-D", "main")
	if err := os.WriteFile(filepath.Join(st.leaf("dirty"), "one.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	sg(t, st.leaf("branch"), "checkout", "-q", "-b", "topic")
	if err := os.WriteFile(filepath.Join(st.leaf("ahead"), "mine.txt"), []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}
	sg(t, st.leaf("ahead"), "add", ".")
	sg(t, st.leaf("ahead"), "commit", "-q", "-m", "mine")
	sg(t, st.leaf("off"), "checkout", "-q", "-B", "side", "main")
	if err := os.WriteFile(filepath.Join(st.leaf("off"), "side.txt"), []byte("s"), 0o644); err != nil {
		t.Fatal(err)
	}
	sg(t, st.leaf("off"), "add", ".")
	sg(t, st.leaf("off"), "commit", "-q", "-m", "side")
	sg(t, st.leaf("off"), "checkout", "-q", "--detach")
	sg(t, st.leaf("off"), "branch", "-q", "-D", "side")
	heads := map[string]string{}
	for n := range st.origins {
		heads[n] = sg(t, st.leaf(n), "rev-parse", "HEAD")
	}

	// a dry run moves nothing
	code, out, errOut := ygg(t, "project", "sync", "--project", st.project, "--dry-run")
	if code != ExitFailed {
		t.Fatalf("dry run: exit %d:\n%s%s", code, out, errOut)
	}
	for _, want := range []string{
		"would update repos/clean " + first["clean"][:7] + "..",
		"would check out main at origin/main in repos/detached\n",
		"SKIPPED repos/dirty: uncommitted changes\n",
		"SKIPPED repos/branch: on branch topic\n",
		"SKIPPED repos/ahead: local main has commits origin/main lacks\n",
		"SKIPPED repos/off: detached at " + heads["off"][:7] + ", not on origin/main\n",
		"already repos/same at origin/main (" + first["same"][:7] + ")\n",
		"sync: 2 updated, 1 already at origin/main, 4 skipped\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run output lacks %q:\n%s", want, out)
		}
	}
	for n := range st.origins {
		if got := sg(t, st.leaf(n), "rev-parse", "HEAD"); got != heads[n] {
			t.Errorf("dry run moved %s: %s -> %s", n, heads[n], got)
		}
	}
	if b := sg(t, st.leaf("detached"), "branch", "--list", "main"); b != "" {
		t.Errorf("dry run made main in detached: %q", b)
	}

	code, out, errOut = ygg(t, "project", "sync", "--project", st.project)
	if code != ExitFailed {
		t.Fatalf("sync: exit %d:\n%s%s", code, out, errOut)
	}
	target := sg(t, st.leaf("clean"), "rev-parse", "origin/main")
	// each leaf has its own origin, so the commits may differ by a second's timestamp
	detachedTarget := sg(t, st.leaf("detached"), "rev-parse", "origin/main")
	for _, want := range []string{
		"updated repos/clean " + first["clean"][:7] + ".." + target[:7] + "\n",
		"updated repos/detached " + first["detached"][:7] + ".." + detachedTarget[:7],
		"sync: 2 updated, 1 already at origin/main, 4 skipped\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if got := sg(t, st.leaf("clean"), "rev-parse", "HEAD"); got != sg(t, st.leaf("clean"), "rev-parse", "origin/main") {
		t.Errorf("clean not fast-forwarded: %s", got)
	}
	if got := sg(t, st.leaf("detached"), "rev-parse", "main"); got != sg(t, st.leaf("detached"), "rev-parse", "origin/main") {
		t.Errorf("detached got no main at origin/main: %s", got)
	}
	for _, n := range []string{"dirty", "branch", "ahead", "off", "same"} {
		if got := sg(t, st.leaf(n), "rev-parse", "HEAD"); got != heads[n] {
			t.Errorf("%s was moved: %s -> %s", n, heads[n], got)
		}
	}
	if b := sg(t, st.leaf("branch"), "branch", "--show-current"); b != "topic" {
		t.Errorf("branch leaf switched to %q", b)
	}
	if s := sg(t, st.leaf("dirty"), "status", "--porcelain"); !strings.Contains(s, "one.txt") {
		t.Errorf("dirty leaf lost its change: %q", s)
	}
}

func TestProjectSyncInitialisesAndSkipsOnFailedFetch(t *testing.T) {
	t.Parallel()
	st := newSyncTree(t, "a", "b")
	sg(t, st.leaf("b"), "remote", "set-url", "origin", "file://"+filepath.Join(st.base, "gone.git"))
	st.commit(t, "a", "two")
	// a is not checked out: a fresh clone of the project has empty leaf folders
	clone := filepath.Join(st.base, "clone")
	sg(t, st.base, "clone", "-q", st.project, clone)
	code, out, errOut := ygg(t, "project", "sync", "--project", clone)
	if code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	if !strings.Contains(out, "updated repos/a ") || !strings.Contains(out, "main at origin/main in repos/b") {
		t.Errorf("leaves not initialised and synced:\n%s", out)
	}
	code, out, _ = ygg(t, "project", "sync", "--project", st.project)
	if code != ExitFailed || !strings.Contains(out, "SKIPPED repos/b: cannot fetch origin main\n") {
		t.Errorf("exit %d, want a skip for a failed fetch:\n%s", code, out)
	}
	if !strings.Contains(out, "updated repos/a ") {
		t.Errorf("a failed leaf stopped the others:\n%s", out)
	}
}

func TestProjectSyncDepthAndUsage(t *testing.T) {
	t.Parallel()
	st := newSyncTree(t, "outer")
	// give outer a leaf of its own
	inner := filepath.Join(st.base, "inner.git")
	sg(t, st.base, "init", "-q", "--bare", inner)
	iw := filepath.Join(st.base, "inner-work")
	sg(t, st.base, "clone", "-q", inner, iw)
	if err := os.WriteFile(filepath.Join(iw, "f"), []byte("f"), 0o644); err != nil {
		t.Fatal(err)
	}
	sg(t, iw, "add", ".")
	sg(t, iw, "commit", "-q", "-m", "i")
	sg(t, iw, "push", "-q", "origin", "main")
	sg(t, st.leaf("outer"), "submodule", "add", "-q", "-b", "main", "file://"+inner, "deep")
	sg(t, st.leaf("outer"), "checkout", "-q", "-B", "main", "origin/main")
	sg(t, st.leaf("outer"), "commit", "-q", "-m", "deep")
	sg(t, st.leaf("outer"), "push", "-q", "origin", "main")
	code, out, errOut := ygg(t, "project", "sync", "--project", st.project, "--depth", "1")
	if code != 0 || strings.Contains(out, "deep") || !strings.Contains(out, "sync: 0 updated, 1 already") {
		t.Errorf("depth 1: exit %d:\n%s%s", code, out, errOut)
	}
	code, out, errOut = ygg(t, "project", "sync", "--project", st.project)
	if code != 0 || !strings.Contains(out, "repos/outer/deep") {
		t.Errorf("no depth: exit %d:\n%s%s", code, out, errOut)
	}
	if code, _, _ := ygg(t, "project", "sync", "--project", st.project, "--depth", "0"); code != ExitRefused {
		t.Errorf("--depth 0: exit %d, want 2", code)
	}
	if code, _, _ := ygg(t, "project", "sync", "--project", t.TempDir()); code != ExitRefused {
		t.Errorf("not a git repository: exit %d, want 2", code)
	}
	if code, _, _ := ygg(t, "project", "nope"); code != ExitRefused {
		t.Errorf("unknown subcommand: exit %d, want 2", code)
	}
}

func TestProjectLeavesListsDepthFirst(t *testing.T) {
	t.Parallel()
	st := newSyncTree(t, "x", "y")
	got, err := projectLeaves(t.Context(), st.project, 0)
	if err != nil || len(got) != 2 || got[0].Path != "repos/x" || got[1].Path != "repos/y" {
		t.Fatalf("leaves = %+v, %v", got, err)
	}
}

func TestProjectSyncDetachedGuards(t *testing.T) {
	t.Parallel()
	st := newSyncTree(t, "wt", "ahead")
	for n := range st.origins {
		sg(t, st.leaf(n), "checkout", "-q", "-B", "main", "origin/main")
	}
	// wt: detached on origin/main's ancestor, main held by another worktree
	other := filepath.Join(st.base, "other-wt")
	sg(t, st.leaf("wt"), "checkout", "-q", "--detach")
	sg(t, st.leaf("wt"), "worktree", "add", "-q", other, "main")
	// ahead: local main has a commit origin lacks, HEAD detached on the shared ancestor
	sg(t, st.leaf("ahead"), "checkout", "-q", "--detach")
	sg(t, st.leaf("ahead"), "checkout", "-q", "-B", "main")
	if err := os.WriteFile(filepath.Join(st.leaf("ahead"), "mine.txt"), []byte("m"), 0o644); err != nil {
		t.Fatal(err)
	}
	sg(t, st.leaf("ahead"), "add", ".")
	sg(t, st.leaf("ahead"), "commit", "-q", "-m", "mine")
	mine := sg(t, st.leaf("ahead"), "rev-parse", "main")
	sg(t, st.leaf("ahead"), "checkout", "-q", "--detach", "origin/main")
	st.commit(t, "wt", "two")
	st.commit(t, "ahead", "two")
	wtMain := sg(t, st.leaf("wt"), "rev-parse", "main")
	code, out, errOut := ygg(t, "project", "sync", "--project", st.project)
	if code != ExitFailed {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	for _, want := range []string{
		"SKIPPED repos/wt: main is checked out in another worktree\n",
		"SKIPPED repos/ahead: local main has commits origin/main lacks\n",
		"sync: 0 updated, 0 already at origin/main, 2 skipped\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if got := sg(t, st.leaf("wt"), "rev-parse", "main"); got != wtMain {
		t.Errorf("wt main moved: %s -> %s", wtMain, got)
	}
	if got := sg(t, st.leaf("ahead"), "rev-parse", "main"); got != mine {
		t.Errorf("ahead main moved: %s -> %s", mine, got)
	}
}

func TestProjectSyncDryRunDoesNotInitialise(t *testing.T) {
	t.Parallel()
	st := newSyncTree(t, "a")
	clone := filepath.Join(st.base, "clone")
	sg(t, st.base, "clone", "-q", st.project, clone)
	code, out, errOut := ygg(t, "project", "sync", "--project", clone, "--dry-run")
	if code != 0 || !strings.Contains(out, "would initialise repos/a") {
		t.Errorf("exit %d:\n%s%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(clone, "repos", "a", ".git")); err == nil {
		t.Error("dry run initialised the leaf")
	}
}
