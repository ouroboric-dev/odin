package runclean

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

const (
	idA = "20261220-090000-a1b2c3"
	idB = "20261220-090100-d4e5f6"
	idC = "20261220-090200-0a0b0c"

	commit1 = "1111111111111111111111111111111111111111"

	umbrellaFile = "root: true\nowner: acme\nvisibility: private\nchildren: {}\n" // of the project that work makes
	gitHead      = "ref: refs/heads/main\n"
)

// fakeProbe answers from maps keyed by run folder; a run it does not name is not running and landed nothing.
type fakeProbe struct {
	running   map[string]bool
	unknown   map[string]bool // the lock cannot be read
	landed    map[string][]Landed
	landedErr map[string]error
	held      map[string]bool // commit: a pull request holds it
	heldErr   error
	busy      map[string]bool // project: a ygg advances a run of it
	busyUnk   map[string]bool // project: its runs lock cannot be read
	works     []string        // the work folder of each Held call
	onLanded  func(dir string)
	onRunning func(dir string)
	// The config each run ran with and its engine; a run it does not name ran with none named, on the engine "".
	configs   map[string]string
	engines   map[string]string
	engineErr map[string]error
	only      map[string][]string      // by run id: what its copy alone holds
	looks     []*Look                  // what Only was given
	mounts    func() ([]string, error) // nil for none
}

func newProbe() *fakeProbe {
	return &fakeProbe{running: map[string]bool{}, unknown: map[string]bool{}, landed: map[string][]Landed{},
		landedErr: map[string]error{}, held: map[string]bool{}, busy: map[string]bool{}, busyUnk: map[string]bool{},
		configs: map[string]string{}, engines: map[string]string{}, engineErr: map[string]error{}}
}

func (p *fakeProbe) Engine(dir, _ string) (string, string, error) {
	return p.configs[dir], p.engines[dir], p.engineErr[dir]
}

func (p *fakeProbe) Mounts() ([]string, error) {
	if p.mounts == nil {
		return nil, nil
	}
	return p.mounts()
}

func (p *fakeProbe) Only(_ runcopy.Place, id string, look *Look) (found, notes []string) {
	p.looks = append(p.looks, look)
	return p.only[id], nil
}

func (p *fakeProbe) Running(dir string) (bool, bool) {
	if p.onRunning != nil {
		p.onRunning(dir)
	}
	return p.running[dir], !p.unknown[dir]
}

func (p *fakeProbe) Busy(project string) (bool, bool) { return p.busy[project], !p.busyUnk[project] }

func (p *fakeProbe) Landed(dir string) ([]Landed, error) {
	if p.onLanded != nil {
		p.onLanded(dir)
	}
	return p.landed[dir], p.landedErr[dir]
}

func (p *fakeProbe) Held(work string, l Landed) (bool, error) {
	p.works = append(p.works, work)
	if p.heldErr != nil {
		return false, p.heldErr
	}
	return p.held[l.Commit], nil
}

// doctor records the projects it was called for, and fails for those in fail.
type doctor struct {
	calls []string
	fail  map[string]bool
}

func (d *doctor) run(project string) error {
	d.calls = append(d.calls, project)
	if d.fail[project] {
		return errors.New("the engine does not answer")
	}
	return nil
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// work makes <tmp>/<name>/project, a disposable clone as ygg-backlog-run.sh and ygg-run-prs.sh leave it: brief.md,
// run.txt, prs.txt, a pr-*.md and umbrella-pr.txt beside the project, and a file of the project's own. It returns the project.
func work(t *testing.T, name string) string {
	t.Helper()
	w := filepath.Join(t.TempDir(), name)
	project := filepath.Join(w, "project")
	write(t, filepath.Join(project, "README.md"), "Example Studio\n")
	write(t, filepath.Join(project, "umbrella.yaml"), umbrellaFile)
	write(t, filepath.Join(project, ".git", "HEAD"), gitHead) // the least that git takes for a repository
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(project, ".git", d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"brief.md", "run.txt", "prs.txt", "pr-app.md", "umbrella-pr.txt"} {
		write(t, filepath.Join(w, f), f+"\n")
	}
	return project
}

// addRun writes a run folder of project with a run.json, a file in a subfolder and its lock, and the project's runs
// lock, as ygg run leaves them, and returns its ref.
func addRun(t *testing.T, project, id string, disposable bool) runindex.Ref {
	t.Helper()
	dir := run.Dir(project, id)
	write(t, filepath.Join(dir, "run.json"), `{"schema":"ygg.run/v3","id":"`+id+`","status":"done"}`)
	write(t, filepath.Join(dir, "outputs", "plan.json"), "{}")
	write(t, run.RunsLock(project), "")      // a project where ygg ran has its runs lock
	write(t, filepath.Join(dir, "lock"), "") // and a run its lock
	return runindex.Ref{Run: id, Workspace: "es", Dir: dir, Ended: true, Disposable: disposable}
}

// index writes a start line and an end line of each ref into a new index.
func index(t *testing.T, refs ...runindex.Ref) *runindex.Index {
	t.Helper()
	ix := runindex.Open(t.TempDir())
	for _, r := range refs {
		for _, ev := range []string{runindex.EventStart, runindex.EventEnd} {
			l := runindex.Line{Event: ev, Run: r.Run, Workspace: r.Workspace, Dir: r.Dir, Time: time.Now(), Disposable: r.Disposable}
			if err := ix.Append(l); err != nil {
				t.Fatal(err)
			}
		}
	}
	return ix
}

// dirsOf is the run folders the index holds in workspace es.
func dirsOf(t *testing.T, ix *runindex.Index) []string {
	t.Helper()
	refs, err := ix.Runs("es")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range refs {
		out = append(out, r.Dir)
	}
	return out
}

// snapshot is every path under root with its mode and size, and the bytes of each file; a symlink is its target.
// A lock file that is empty and one that names this process as its holder read the same: a clean writes its entry when it
// takes the lock, and that is no change of the run.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// A folder's size is the filesystem's: on btrfs it follows the names inside, so it says nothing about the folder.
		v := fmt.Sprintf("%v %d", info.Mode(), info.Size())
		if d.IsDir() {
			v = fmt.Sprintf("%v", info.Mode())
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			v += " -> " + target
		case d.Type().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if name := d.Name(); (name == "lock" || name == "runs.lock") && (len(b) == 0 || string(b) == myEntry(t)) {
				v = fmt.Sprintf("%v a lock file", info.Mode())
				break
			}
			v += " " + string(b)
		}
		out[p] = v
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// without is snap less every path at or under one of gone.
func without(snap map[string]string, gone ...string) map[string]string {
	out := map[string]string{}
next:
	for p, v := range snap {
		for _, g := range gone {
			if p == g || strings.HasPrefix(p, g+string(filepath.Separator)) {
				continue next
			}
		}
		out[p] = v
	}
	return out
}

func sameSnap(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	for p, v := range want {
		if got[p] != v {
			t.Errorf("%s: %s is %q, want %q", what, p, got[p], v)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s: %s is still there", what, p)
		}
	}
}

// one makes the plan of req and returns its only decision.
func one(t *testing.T, all []runindex.Ref, req Request, probe Probe) Decision {
	t.Helper()
	p, err := Make(all, req, probe)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Decisions) != 1 {
		t.Fatalf("decisions %+v, want one", p.Decisions)
	}
	return p.Decisions[0]
}

func refused(t *testing.T, d Decision, words ...string) {
	t.Helper()
	if !d.Refused {
		t.Fatalf("%s at %v: not refused, want refused (%v)", d.Run, d.Level, words)
	}
	for _, w := range words {
		if !strings.Contains(d.Reason, w) {
			t.Errorf("%s at %v: reason %q does not say %q", d.Run, d.Level, d.Reason, w)
		}
	}
}

func ok(t *testing.T, d Decision) {
	t.Helper()
	if d.Refused {
		t.Fatalf("%s at %v: refused, %s", d.Run, d.Level, d.Reason)
	}
}

var levels = []Level{Forget, Run, Clone}

// myEntry is the line that names this process in a lock file it takes: its id, and field 22 of its stat file.
func myEntry(t *testing.T) string {
	t.Helper()
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(stat), ") ") // fields from field 3 on
	if !ok {
		t.Fatalf("no command name in %q", stat)
	}
	return fmt.Sprintf("%d %s\n", os.Getpid(), strings.Fields(after)[19])
}
