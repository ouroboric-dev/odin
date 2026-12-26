package runclean

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/remote"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/tree"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

func commit(t *testing.T, dir, file string) string {
	t.Helper()
	write(t, filepath.Join(dir, file), file+"\n")
	gitIn(t, dir, "add", "--", file)
	gitIn(t, dir, "commit", "-q", "-m", "change "+file)
	return gitIn(t, dir, "rev-parse", "HEAD")
}

// world is run idA in a copy that runcopy.Make made, and the operator's project.
type world struct {
	work, project string
	place         runcopy.Place
	ref           runindex.Ref
	base          map[string]string // the start of each leaf
}

// operator is a project of its own with leaves, those of out not checked out. The path holds what git splits a list of
// folders at.
func operator(t *testing.T, leaves []string, out ...string) (work, project string) {
	t.Helper()
	base := filepath.Join(t.TempDir(), `a:b "c"`)
	if err := os.Mkdir(base, 0o755); err != nil {
		t.Fatal(err)
	}
	project = filepath.Join(base, "studio")
	if err := os.Rename(treetest.Project(t, leaves...), project); err != nil {
		t.Fatal(err)
	}
	for _, l := range leaves {
		if !slices.Contains(out, l) {
			gitIn(t, project, "submodule", "update", "-q", "--init", "--", l)
		}
	}
	work = filepath.Join(t.TempDir(), `a "b"`, "work") // a : is refused in it
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	return work, project
}

func copied(t *testing.T, work, project string) world {
	t.Helper()
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: idA, Project: project})
	if err != nil {
		t.Fatal(err)
	}
	w := world{work: work, project: project, base: map[string]string{}}
	w.place = runcopy.Place{Dir: filepath.Join(runcopy.Root(work, idA), c.Name), Project: project, Copy: c}
	w.ref = addRun(t, w.place.Dir, idA, false)
	for path, l := range c.Leaves {
		w.base[path] = l.Start
	}
	return w
}

func newWorld(t *testing.T, leaves ...string) world {
	t.Helper()
	work, project := operator(t, leaves)
	return copied(t, work, project)
}

// leaf is the folder of the leaf at path in the copy.
func (w world) leaf(path string) string { return filepath.Join(w.place.Dir, path) }

// theirs is the operator's folder of the leaf at path.
func (w world) theirs(path string) string { return filepath.Join(w.project, path) }

func (w world) status(t *testing.T, status run.Status) {
	t.Helper()
	write(t, filepath.Join(w.ref.Dir, "run.json"), `{"schema":"ygg.run/v3","id":"`+idA+`","status":"`+string(status)+`"}`)
}

func (w world) create(t *testing.T, path string) {
	t.Helper()
	nodes, err := tree.Resolve(t.Context(), w.place.Dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.NewLocal(nodes[0]).Create(t.Context(), gungnir.Repo{Owner: "ouroboric-dev", Name: filepath.Base(path),
		Visibility: gungnir.VisibilityPrivate, Description: "new", Path: path, Files: map[string][]byte{"README.md": []byte("# new\n")}}); err != nil {
		t.Fatal(err)
	}
}

// nested is the folder of libs/deep, a submodule of engine/a that a session checked out in the copy. All that it has is in the
// operator's repository of it too.
func (w world) nested(t *testing.T) string {
	t.Helper()
	a, from := w.leaf("engine/a"), w.theirs("engine/b")
	gitIn(t, a, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "--name", "low", "--", from, "libs/deep")
	gitIn(t, a, "commit", "-q", "-m", "a submodule")
	dir := filepath.Join(a, "libs", "deep")
	gitIn(t, dir, "checkout", "-q", "-B", "main")
	to := filepath.Join(w.project, ".git", "modules", "engine", "a", "modules", "low")
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, w.project, "clone", "-q", "--bare", from, to)
	return dir
}

func (w world) deliver(t *testing.T) {
	t.Helper()
	s, err := run.LoadStateToRead(w.ref.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := delivery.Deliver(t.Context(), w.place, s, w.ref.Dir); err != nil || d == nil {
		t.Fatalf("Deliver gives %+v, %v", d, err)
	}
}

// record changes the entry of path in delivery.json, as a push does.
func (w world) record(t *testing.T, path string, change func(r *schema.DeliveredRepo)) {
	t.Helper()
	file := filepath.Join(w.ref.Dir, schema.DeliveryFile)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	d, err := schema.ParseDelivery(file, data)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(d.Repositories, func(r schema.DeliveredRepo) bool { return r.Path == path })
	if i < 0 {
		t.Fatalf("no entry for %s in %s", path, data)
	}
	change(&d.Repositories[i])
	if data, err = d.Encode(); err != nil {
		t.Fatal(err)
	}
	write(t, file, string(data))
}

func pushed(commit string) func(r *schema.DeliveredRepo) {
	return func(r *schema.DeliveredRepo) { r.Pushed, r.PushedAt = commit, "2026-12-26T10:00:00Z" }
}

func (w world) request(discard bool) Request {
	return Request{Dirs: []string{w.ref.Dir}, Level: Run, Work: w.work, DiscardUnpushed: discard, NoContainers: true}
}

// stays checks that the run is refused with words, that the look changed nothing in the copy or the project, and that the flag
// lets it go.
func (w world) stays(t *testing.T, words ...string) string {
	t.Helper()
	before := snapshot(t, filepath.Dir(w.project))
	d := one(t, []runindex.Ref{w.ref}, w.request(false), NewProbe())
	sameSnap(t, "the look", snapshot(t, filepath.Dir(w.project)), before)
	refused(t, d, append(words, runcopy.Root(w.work, idA), "--discard-unpushed", "--level forget")...)
	w.goes(t, true)
	return d.Reason
}

// goes removes the run and checks that the whole copy is gone with its line, and that the operator's project is as it was.
func (w world) goes(t *testing.T, discard bool) {
	t.Helper()
	ix, probe, before := index(t, w.ref), NewProbe(), snapshot(t, w.project)
	p, err := Make([]runindex.Ref{w.ref}, w.request(discard), probe)
	if err != nil {
		t.Fatal(err)
	}
	ok(t, p.Decisions[0])
	gone, err := Apply(p, ix, probe, func(string) error { return nil })
	if err != nil || !slices.Equal(gone, []string{w.ref.Dir}) {
		t.Fatalf("removed %q, %v", gone, err)
	}
	if _, err := os.Lstat(runcopy.Root(w.work, idA)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the copy is still there: %v", err)
	}
	if got := dirsOf(t, ix); got != nil {
		t.Errorf("the index holds %q", got)
	}
	sameSnap(t, "the operator's project", snapshot(t, w.project), without(before, filepath.Join(w.project, ".git", "ygg-"+idA)))
}

// lacks fails the test when text holds one of words.
func lacks(t *testing.T, text string, words ...string) {
	t.Helper()
	for _, w := range words {
		if strings.Contains(text, w) {
			t.Errorf("%q holds %q", text, w)
		}
	}
}
