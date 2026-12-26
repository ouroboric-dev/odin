package runclean

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/runindex"
)

// going is a run that goes: root is the folder that goes whole, and beside is a folder next to it that stays. Every
// folder of it, and every target of a link in these tests, is a temporary folder of the test.
type going struct {
	root, beside, work string
	ref                runindex.Ref
	level              Level
}

// goings is a run in place, one in a copy and one in a disposable clone.
var goings = map[string]func(t *testing.T) going{
	"a run in place": func(t *testing.T) going {
		project := work(t, "w")
		a := addRun(t, project, idA, false)
		return going{root: a.Dir, beside: filepath.Join(project, "beside"), ref: a, level: Run}
	},
	"a run in a copy": func(t *testing.T) going {
		w := t.TempDir()
		root, a := addCopy(t, w, idA)
		return going{root: root, beside: filepath.Join(w, "beside"), work: w, ref: a, level: Run}
	},
	"a run in a clone": func(t *testing.T) going {
		project := work(t, "w")
		a := addRun(t, project, idA, true)
		return going{root: project, beside: filepath.Join(filepath.Dir(project), "beside"), ref: a, level: Clone}
	},
}

func (g going) plan(t *testing.T, probe Probe) *Plan {
	t.Helper()
	return mustMake(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: g.level, Work: g.work, DiscardUnpushed: true, Left: noneLeft}, probe)
}

// bin is the folder of a snapshot in which a package manager puts links to the programs of the packages.
func (g going) bin() string {
	return filepath.Join(g.ref.Dir, "snapshot", "verify", "repos", "web", "node_modules", ".bin")
}

// Every way in which a link in what goes could lead out of it: the link goes, and what it leads to stays.
func TestLinksGoAsLinks(t *testing.T) {
	t.Parallel()
	for name, of := range goings {
		for when, late := range map[string]bool{"before the plan": false, "while the containers are swept": true} {
			t.Run(name+", "+when, func(t *testing.T) {
				t.Parallel()
				g, outside := of(t), t.TempDir()
				write(t, filepath.Join(outside, "kept"), "kept")
				write(t, filepath.Join(outside, "folder", "kept"), "kept")
				write(t, filepath.Join(g.beside, "kept"), "kept")
				write(t, filepath.Join(g.bin(), "..", "vite", "bin.js"), "")
				if err := os.MkdirAll(g.bin(), 0o755); err != nil {
					t.Fatal(err)
				}
				up, err := filepath.Rel(g.bin(), g.beside)
				if err != nil {
					t.Fatal(err)
				}
				plant := func() {
					for name, target := range map[string]string{
						"vite":              "../vite/bin.js",
						"a file":            filepath.Join(outside, "kept"),
						"a folder":          filepath.Join(outside, "folder"),
						"a relative folder": up,
						"nothing":           filepath.Join(outside, "nothing"),
						"itself":            "itself",
						"a link to a link":  "a folder",
					} {
						link(t, target, filepath.Join(g.bin(), name))
					}
					link(t, outside, filepath.Join(g.ref.Dir, "outputs", "out"))
				}
				if !late {
					plant()
				}
				there, near := snapshot(t, outside), snapshot(t, g.beside)
				ix, probe := index(t, g.ref), newProbe()
				p := g.plan(t, probe)
				ok(t, p.Decisions[0])
				gone, err := Apply(p, ix, probe, func(string) error {
					if late {
						plant()
					}
					return nil
				})
				if err != nil || !slices.Equal(gone, []string{g.ref.Dir}) {
					t.Fatalf("removed %q, %v", gone, err)
				}
				if _, err := os.Lstat(g.root); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s is still there: %v", g.root, err)
				}
				sameSnap(t, "what the links lead to", snapshot(t, outside), there)
				sameSnap(t, "the folder beside it", snapshot(t, g.beside), near)
				if got := dirsOf(t, ix); got != nil {
					t.Errorf("the index holds %q", got)
				}
			})
		}
	}
}

// Another process swaps folders of what goes for links to a folder outside, all the time that the removal works.
func TestALinkSwappedInDuringTheRemoval(t *testing.T) {
	t.Parallel()
	folders, names := []string{"s1", "s2", "s3", "s4"}, []string{"a", "b", "c", "d"}
	for name, of := range goings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			outside := t.TempDir()
			for _, n := range names { // the names of what goes, so that a removal that followed a link would find each
				write(t, filepath.Join(outside, n, "x"), "kept")
			}
			there, swaps := snapshot(t, outside), 0
			for range 20 {
				g, aside := of(t), t.TempDir()
				within := filepath.Join(g.ref.Dir, "snapshot")
				for _, d := range folders {
					for _, n := range names {
						write(t, filepath.Join(within, d, n, "x"), "")
					}
				}
				ix, probe := index(t, g.ref), newProbe()
				p := g.plan(t, probe)
				ok(t, p.Decisions[0])
				stop, done := make(chan struct{}), make(chan struct{})
				go func() {
					defer close(done)
					for i := 0; ; i++ {
						select {
						case <-stop:
							return
						default:
						}
						d := filepath.Join(within, folders[i%len(folders)])
						away := filepath.Join(aside, filepath.Base(d))
						if os.Rename(d, away) != nil {
							continue
						}
						if os.Symlink(outside, d) == nil {
							swaps++
						}
						time.Sleep(20 * time.Microsecond)
						_ = os.Remove(d)
						_ = os.Rename(away, d)
					}
				}()
				// A folder that comes back while its parent goes is an error of the removal, never a loss outside.
				if _, err := Apply(p, ix, probe, (&doctor{}).run); err != nil {
					t.Logf("the removal: %v", err)
				}
				close(stop)
				<-done
				sameSnap(t, "what the links lead to", snapshot(t, outside), there)
			}
			if swaps == 0 {
				t.Error("no folder was swapped, so this shows nothing")
			}
		})
	}
}

// ygg writes the run's records before their folder goes, so none of them, and no folder of them, may be a link.
func TestALinkForARecordOfTheRunIsRefused(t *testing.T) {
	t.Parallel()
	for name, of := range goings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g, outside := of(t), t.TempDir()
			write(t, filepath.Join(outside, "ledger.jsonl"), "kept")
			at := filepath.Join(g.ref.Dir, "ledger.jsonl")
			ix, probe := index(t, g.ref), newProbe()
			p := g.plan(t, probe)
			ok(t, p.Decisions[0])
			link(t, filepath.Join(outside, "ledger.jsonl"), at)
			before := snapshot(t, g.root)
			refused(t, one(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: g.level, Work: g.work, DiscardUnpushed: true, Left: noneLeft}, probe), "holds a symlink", at, "--level forget")
			doc := &doctor{}
			if gone, err := Apply(p, ix, probe, doc.run); err == nil || !strings.Contains(err.Error(), at) || gone != nil || doc.calls != nil {
				t.Errorf("removed %q, swept %q, %v", gone, doc.calls, err)
			}
			sameSnap(t, "a refused removal", snapshot(t, g.root), before)
			ok(t, one(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: Forget, Work: g.work}, probe))
		})
	}
}
