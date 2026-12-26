package runclean

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/runindex"
)

func mode(t *testing.T, dir string, m os.FileMode) {
	t.Helper()
	if err := os.Chmod(dir, m); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // the test's own folder
}

// A folder that this user may not empty stands for one of a container's user: a test cannot give a folder away. The
// plan names it with the command that removes it, and nothing goes before that.
func TestAFolderThatMayNotBeEmptied(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	for name, of := range goings {
		for kind, m := range map[string]os.FileMode{"private": 0, "readable": 0o555, "not to be listed": 0o333} {
			t.Run(name+", "+kind, func(t *testing.T) {
				t.Parallel()
				g := of(t)
				first, two := filepath.Join(g.ref.Dir, "snapshot", "it's", "data"), filepath.Join(g.ref.Dir, "snapshot", "more")
				write(t, filepath.Join(first, "deep", "x"), "")
				write(t, filepath.Join(two, "x"), "")
				if err := os.Mkdir(filepath.Join(g.ref.Dir, "empty"), 0o555); err != nil { // goes as it is
					t.Fatal(err)
				}
				ix, probe := index(t, g.ref), newProbe()
				before := g.plan(t, probe)
				mode(t, first, m)
				mode(t, two, m)
				command := "podman unshare rm -rf '" + strings.ReplaceAll(first, "'", `'\''`) + "' '" + two + "'"
				req := Request{Dirs: []string{g.ref.Dir}, Level: g.level, Work: g.work, DiscardUnpushed: true}

				d := one(t, []runindex.Ref{g.ref}, req, probe)
				refused(t, d, command, "the same command again")
				if d.ByEngine || d.Bytes != 0 {
					t.Errorf("the decision is %+v", d)
				}
				lacks(t, d.Reason, "/empty'")
				look := func(what string, late func(string) error, swept int) {
					t.Helper()
					calls := 0
					gone, err := Apply(before, ix, probe, func(p string) error { calls++; return late(p) })
					if err == nil || gone != nil || calls != swept {
						t.Fatalf("%s: removed %q, swept %d times, %v", what, gone, calls, err)
					}
					refused(t, Decision{Refused: true, Reason: err.Error()}, command, "the same command again", "othing")
					for _, p := range []string{"run.json", "outputs/plan.json", "empty"} {
						if _, err := os.Lstat(filepath.Join(g.ref.Dir, p)); err != nil {
							t.Errorf("%s: a part went: %v", what, err)
						}
					}
					if _, err := os.Lstat(filepath.Join(runindex.ProjectOf(g.ref.Dir), "README.md")); err != nil {
						t.Errorf("%s: a part went: %v", what, err)
					}
					if got := dirsOf(t, ix); !slices.Equal(got, []string{g.ref.Dir}) {
						t.Errorf("%s: the index holds %q", what, got)
					}
				}
				look("after the plan", func(string) error { return nil }, 0)
				mode(t, first, 0o700)
				mode(t, two, 0o700)
				look("while the containers are swept", func(string) error { mode(t, first, m); mode(t, two, m); return nil }, 1)
				ok(t, one(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: Forget, Work: g.work}, probe))

				mode(t, first, 0o700)
				mode(t, two, 0o700)
				if gone, err := Apply(before, ix, probe, (&doctor{}).run); err != nil || !slices.Equal(gone, []string{g.ref.Dir}) {
					t.Errorf("once they are gone: removed %q, %v", gone, err)
				}
			})
		}
	}
}

// The command never takes what the next try needs: a folder that holds the run's records, or the one around what goes.
func TestAFolderAboveTheRecordsThatMayNotBeEmptied(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	for name, of := range goings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, up := range []func(g going) string{
				func(g going) string { return g.ref.Dir },
				func(g going) string { return filepath.Dir(g.root) },
			} {
				g := of(t)
				at := up(g)
				mode(t, at, 0o555)
				d := one(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: g.level, Work: g.work, DiscardUnpushed: true}, newProbe())
				refused(t, d, at, "write")
				lacks(t, d.Reason, "podman")
			}
		})
	}
}

// Work that is nowhere else comes first, and the folder is named with it.
func TestAStuckFolderIsNamedWithTheOnlyWork(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	w := newWorld(t, "engine/a")
	w.deliver(t)
	dir := filepath.Join(w.ref.Dir, "snapshot", "data")
	write(t, filepath.Join(dir, "x"), "")
	mode(t, dir, 0)
	d := one(t, []runindex.Ref{w.ref}, w.request(false), NewProbe())
	refused(t, d, "podman unshare rm -rf '"+dir+"'")
	lacks(t, d.Reason, "nowhere else")
	commit(t, w.leaf("engine/a"), "late.txt")
	refused(t, one(t, []runindex.Ref{w.ref}, w.request(false), NewProbe()), "engine/a: 1 commit(s)", "nowhere else", "podman unshare rm -rf '"+dir+"'")
}

func TestManyStuckFolders(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	g := goings["a run in place"](t)
	for i := range 25 {
		dir := filepath.Join(g.ref.Dir, "snapshot", string(rune('a'+i)))
		write(t, filepath.Join(dir, "x"), "")
		mode(t, dir, 0o555)
	}
	d := one(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: Run}, newProbe())
	refused(t, d, "/a'", "/t'", "and 5 more")
	lacks(t, d.Reason, "/u'")
}
