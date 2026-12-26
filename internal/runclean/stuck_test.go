package runclean

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// noneLeft says that no container of a run is there.
func noneLeft(string, func(string) bool) ([]string, error) { return nil, nil }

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
				command := shell.Line("podman", "unshare", "rm", "-rf", first, two)
				req := Request{Dirs: []string{g.ref.Dir}, Level: g.level, Work: g.work, DiscardUnpushed: true, Left: noneLeft}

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
				d := one(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: g.level, Work: g.work, DiscardUnpushed: true, Left: noneLeft}, newProbe())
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
	req := w.request(false)
	req.Left = noneLeft
	d := one(t, []runindex.Ref{w.ref}, req, NewProbe())
	refused(t, d, shell.Line("podman", "unshare", "rm", "-rf", dir))
	lacks(t, d.Reason, "nowhere else")
	commit(t, w.leaf("engine/a"), "late.txt")
	refused(t, one(t, []runindex.Ref{w.ref}, req, NewProbe()), "engine/a: 1 commit(s)", "nowhere else", shell.Line("podman", "unshare", "rm", "-rf", dir))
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
	d := one(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: Run, Left: noneLeft}, newProbe())
	refused(t, d, "/a ", "/t; then", "5 more")
	lacks(t, d.Reason, "/u ")
}

// The command that removes a folder is given only when no container of the run is there.
func TestTheContainersGoBeforeAFolderDoes(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	for name, of := range goings {
		for kind, left := range map[string]containersLeft{
			"one is there": func(_ string, going func(string) bool) ([]string, error) {
				if !going(idA) || going(idB) {
					return nil, nil
				}
				return []string{"c1c1c1 of repos/app"}, nil
			},
			"it cannot be told": func(string, func(string) bool) ([]string, error) { return nil, errors.New("the engine is busy") },
			"nobody looks":      nil,
		} {
			t.Run(name+", "+kind, func(t *testing.T) {
				t.Parallel()
				g := of(t)
				dir := filepath.Join(g.ref.Dir, "snapshot", "data")
				write(t, filepath.Join(dir, "x"), "")
				mode(t, dir, 0o555)
				req := Request{Dirs: []string{g.ref.Dir}, Level: g.level, Work: g.work, DiscardUnpushed: true, Config: "/srv/my factory.yaml", Left: left}
				d := one(t, []runindex.Ref{g.ref}, req, newProbe())
				project := runindex.ProjectOf(g.ref.Dir)
				if g.work != "" {
					project = "/srv/studio" // the operator's
				}
				refused(t, d, dir, "ygg run clean --project "+shell.Line(project)+" --config '/srv/my factory.yaml' --apply", "ygg run rm "+idA)
				lacks(t, d.Reason, "podman unshare")
			})
		}
	}
}

// A folder outside .factory/ that ygg could not look into may hold work, and the refusal says so before it says how to remove it.
func TestAFolderThatNobodyLookedInto(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root reads any folder")
	}
	for name, of := range goings {
		if name == "a run in place" { // the project stays
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := of(t)
			ask := func() string {
				d := one(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: g.level, Work: g.work, DiscardUnpushed: true, Left: noneLeft}, newProbe())
				refused(t, d, "podman unshare rm -rf")
				return d.Reason
			}
			top := filepath.Join(runindex.ProjectOf(g.ref.Dir), "data")
			deep := filepath.Join(top, "deep")
			write(t, filepath.Join(deep, "x"), "")
			mode(t, top, 0o555)
			lacks(t, ask(), "nowhere else", "ls -la")
			mode(t, deep, 0)
			reason := ask()
			look, remove := strings.Index(reason, shell.Line("podman", "unshare", "ls", "-la", deep)), strings.Index(reason, shell.Line("podman", "unshare", "rm", "-rf", top))
			if !strings.Contains(reason, "nowhere else") || look < 0 || remove < look {
				t.Errorf("the refusal does not say to look first: %s", reason)
			}
		})
	}
}

// Every reason shows as it is, and holds a path of a command as it is or no command.
func TestNoCommandForAPathThatDoesNotShow(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	for _, name := range []string{"a\nb", "a\x1bb", "a\u202eb", "a\u00a0b", "a\u2028b", "a\xffb"} {
		g := goings["a run in a copy"](t)
		for _, dir := range []string{filepath.Join(g.ref.Dir, "snapshot", name), filepath.Join(runindex.ProjectOf(g.ref.Dir), name)} {
			write(t, filepath.Join(dir, "x"), "")
			mode(t, dir, 0)
		}
		d := one(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: Run, Work: g.work, DiscardUnpushed: true, Left: noneLeft}, newProbe())
		refused(t, d, strconv.Quote(filepath.Join(g.ref.Dir, "snapshot", name)), "by hand", "nowhere else")
		lacks(t, d.Reason, "podman unshare")
		if !shell.Copyable(d.Reason) {
			t.Errorf("the reason does not show as it is: %q", d.Reason)
		}
	}
}

// ygg writes into a lock file, so it takes only one that is nothing else, in the run's own folder.
func TestALockFileWithMoreThanOneName(t *testing.T) {
	t.Parallel()
	for name, of := range goings {
		for _, level := range []Level{Forget, Run} {
			t.Run(name+", "+level.String(), func(t *testing.T) {
				t.Parallel()
				g := of(t)
				if level != Forget {
					level = g.level
				}
				other, at := filepath.Join(t.TempDir(), "notes"), filepath.Join(g.ref.Dir, "lock")
				write(t, other, "kept")
				ix, probe := index(t, g.ref), newProbe()
				p := mustMake(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: level, Work: g.work, DiscardUnpushed: true}, probe)
				if err := os.Remove(at); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(other, at); err != nil {
					t.Skip(err)
				}
				gone, err := Apply(p, ix, probe, (&doctor{}).run)
				if level == Forget {
					if err != nil || len(gone) != 1 {
						t.Errorf("forget: %q, %v", gone, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "more than one name") || gone != nil {
					t.Errorf("removed %q, %v", gone, err)
				}
				if b, err := os.ReadFile(other); err != nil || string(b) != "kept" {
					t.Errorf("the other file is %q, %v", b, err)
				}
			})
		}
	}
}

func TestNoLockThroughALinkAboveTheRun(t *testing.T) {
	t.Parallel()
	for _, level := range []Level{Forget, Run} {
		g := goings["a run in place"](t)
		factory := filepath.Join(runindex.ProjectOf(g.ref.Dir), ".factory")
		ix, probe := index(t, g.ref), newProbe()
		p := mustMake(t, []runindex.Ref{g.ref}, Request{Dirs: []string{g.ref.Dir}, Level: level, DiscardUnpushed: true}, probe)
		calls := 0
		probe.onRunning = func(string) { // the first look; the lock comes after it
			if calls++; calls == 1 && level == Forget {
				swapped(t, factory)
			}
		}
		lock := filepath.Join(g.ref.Dir, "lock")
		_, err := Apply(p, ix, probe, func(string) error { swapped(t, factory); return nil })
		if (err == nil) != (level == Forget) {
			t.Errorf("%v: %v", level, err)
		}
		if b, err := os.ReadFile(lock); err != nil || len(b) != 0 {
			t.Errorf("%v: ygg wrote %q into the lock behind the link, %v", level, b, err)
		}
		if level == Forget && calls < 2 {
			t.Error("a run whose lock was not taken was not looked at again")
		}
	}
}
