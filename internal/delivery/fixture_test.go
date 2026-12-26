package delivery

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/remote"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/tree"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

const (
	runID  = "20261225-120000-aaaaaa"
	branch = "refs/heads/ygg/" + runID
)

// gitIn is git in dir, as Odin runs it.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git.Run(t.Context(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func commitIn(t *testing.T, dir, file, body string) string {
	t.Helper()
	put(t, filepath.Join(dir, file), body)
	gitIn(t, dir, "add", "--", file)
	gitIn(t, dir, "commit", "-q", "-m", "change "+file)
	return gitIn(t, dir, "rev-parse", "HEAD")
}

// result is a done run in a copy that runcopy.Make made, and the operator's project.
type result struct {
	base    string // holds the project and the work folder
	project string
	place   runcopy.Place
	state   *run.State
	runDir  string
}

// project is a project of the test's own at <base>/studio, with its leaves checked out.
func project(t *testing.T, leaves ...string) (base, dir string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YGG_HOME", filepath.Join(home, "ygg"))
	base = t.TempDir()
	dir = filepath.Join(base, "studio")
	if err := os.Rename(treetest.Project(t, leaves...), dir); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "submodule", "update", "-q", "--init")
	return base, dir
}

func copyOf(t *testing.T, base, dir string) result {
	t.Helper()
	work := filepath.Join(base, "work")
	if _, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: runID, Project: dir}); err != nil {
		t.Fatal(err)
	}
	return opened(t, base)
}

// opened is the run of the copy in base, as a command finds it.
func opened(t *testing.T, base string) result {
	t.Helper()
	place, found, err := runcopy.CopyOf(filepath.Join(base, "work"), runID)
	if err != nil || !found {
		t.Fatalf("the copy is not found: %v", err)
	}
	r := result{base: base, project: filepath.Join(base, "studio"), place: place, runDir: run.Dir(place.Dir, runID),
		state: &run.State{ID: runID, Status: run.StatusDone, Leaves: map[string]run.LeafRecord{}}}
	if err := os.MkdirAll(r.runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return r
}

// begin is a run of a project with these leaves, all checked out.
func begin(t *testing.T, leaves ...string) result {
	t.Helper()
	base, dir := project(t, leaves...)
	return copyOf(t, base, dir)
}

// land commits file on the main of the leaf at path in the copy.
func (r result) land(t *testing.T, path, file string) string {
	t.Helper()
	return commitIn(t, filepath.Join(r.place.Dir, path), file, file+"\n")
}

// point moves the pointer of path in the copy's umbrella to where the leaf is.
func (r result) point(t *testing.T, path string) {
	t.Helper()
	gitIn(t, r.place.Dir, "add", "--", path)
	gitIn(t, r.place.Dir, "commit", "-q", "-m", "move "+path)
}

// create makes a repository at path in the copy, as a run does.
func (r result) create(t *testing.T, path string) string {
	t.Helper()
	nodes, err := tree.Resolve(t.Context(), r.place.Dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.NewLocal(nodes[len(nodes)-1]).Create(t.Context(), gungnir.Repo{Owner: "ouroboric-dev", Name: filepath.Base(path),
		Visibility: gungnir.VisibilityPrivate, Description: "new", Path: path, Files: map[string][]byte{"README.md": []byte("# new\n")}}); err != nil {
		t.Fatal(err)
	}
	return gitIn(t, filepath.Join(r.place.Dir, path), "rev-parse", "HEAD")
}

func (r result) deliver(t *testing.T) *schema.Delivery {
	t.Helper()
	d, err := Deliver(t.Context(), r.place, r.state, r.runDir)
	if err != nil {
		t.Fatal(err)
	}
	if d == nil {
		t.Fatal("nothing was delivered")
	}
	data, err := os.ReadFile(filepath.Join(r.runDir, schema.DeliveryFile))
	if err != nil {
		t.Fatal(err)
	}
	if want, err := d.Encode(); err != nil || string(want) != string(data) {
		t.Fatalf("delivery.json is not what Deliver returned (%v):\n%s", err, data)
	}
	waits := slices.ContainsFunc(d.Repositories, func(r schema.DeliveredRepo) bool { return r.State == statePending })
	if open, why := Undelivered(r.place, r.state, r.runDir); open != waits {
		t.Errorf("Undelivered is %v (%q), and a pending entry is %v", open, why, waits)
	}
	return d
}

// of is the entry of path, which must be there.
func of(t *testing.T, d *schema.Delivery, path string) schema.DeliveredRepo {
	t.Helper()
	for _, r := range d.Repositories {
		if r.Path == path {
			return r
		}
	}
	t.Fatalf("no entry for %s in %+v", path, d.Repositories)
	return schema.DeliveredRepo{}
}

// states is "path state" of each entry, in their order.
func states(d *schema.Delivery) string {
	var out []string
	for _, r := range d.Repositories {
		out = append(out, r.Path+" "+r.State)
	}
	return strings.Join(out, ", ")
}

func wantStates(t *testing.T, d *schema.Delivery, want string) {
	t.Helper()
	if got := states(d); got != want {
		t.Errorf("the entries are %q, want %q: %+v", got, want, d.Repositories)
	}
}

// refs is every ref of the repository of gitDir with its commit.
func refs(t *testing.T, gitDir string) string {
	t.Helper()
	return gitIn(t, gitDir, "--git-dir="+gitDir, "for-each-ref", "--format=%(refname) %(objectname)")
}

// modules is the git folder of the submodule at path in the operator's project.
func (r result) modules(path string) string {
	return filepath.Join(r.project, ".git", "modules", path)
}

// at is the commit of the run's branch in the operator's repository, "" for none.
func at(t *testing.T, gitDir string) string {
	t.Helper()
	return gitIn(t, gitDir, "--git-dir="+gitDir, "for-each-ref", "--format=%(objectname)", branch)
}

// look is what a person sees of a working tree and what a fetch leaves: its status, its index and FETCH_HEAD, as they are.
func look(t *testing.T, dir, gitDir string) string {
	t.Helper()
	out := gitIn(t, dir, "--no-optional-locks", "status", "--porcelain=v1", "--branch")
	for _, name := range []string{"index", "FETCH_HEAD", "HEAD", "config"} {
		data, err := os.ReadFile(filepath.Join(gitDir, name))
		out += fmt.Sprintf("\n%s %v %x", name, err, data)
	}
	return out
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if out, err := exec.Command("cp", "-a", from, to).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func same(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s is\n%s\nwant\n%s", what, got, want)
	}
}

func holds(t *testing.T, what, text string, words ...string) {
	t.Helper()
	for _, w := range words {
		if !strings.Contains(text, w) {
			t.Errorf("%s, %q, does not hold %q", what, text, w)
		}
	}
}
