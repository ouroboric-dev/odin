package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// started is run.Start on what beginCopy gives, as ygg run is to call the two.
func started(c *command, o run.Options) (*run.Run, []string, error) {
	b, err := c.beginCopy(o, "", nil)
	if err != nil {
		return nil, nil, err
	}
	r, err := run.Start(c.ctx, b.options)
	if err != nil {
		b.undo()
	}
	return r, b.warnings, err
}

func quietCommand(ctx context.Context) *command {
	return &command{ctx: ctx, out: &bytes.Buffer{}, err: &bytes.Buffer{}, environ: func() []string { return []string{"PATH=" + os.Getenv("PATH"), "MY_TOKEN=x"} }}
}

// nothingMade fails the test when a folder of a run is in work or in the project at dir, or the index has a line.
func nothingMade(t *testing.T, work, dir string) {
	t.Helper()
	if left, _ := os.ReadDir(runcopy.Copies(work)); len(left) != 0 {
		t.Errorf("%s holds %v", runcopy.Copies(work), left)
	}
	noRun(t, dir)
	if b, err := os.ReadFile(filepath.Join(os.Getenv("YGG_HOME"), "index.jsonl")); err == nil && len(b) > 0 {
		t.Errorf("the index has a line:\n%s", b)
	}
}

// serial: sets HOME and YGG_HOME.
func TestARunStartsInACopy(t *testing.T) {
	work := workFolder(t)
	dir, config := project(t, "script.yaml", "mode: unattended\ngates:\n  design: auto\n")
	put(t, filepath.Join(dir, "mine.txt"), "mine\n")
	head, status := gitIn(t, dir, "rev-parse", "HEAD"), gitIn(t, dir, "status", "--porcelain")
	c := quietCommand(t.Context())
	r, warnings, err := started(c, run.Options{Project: dir, Config: config, Graph: toyRealm(t), CommandProject: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if code := c.advance(r); code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, c.out, c.err)
	}
	place, err := placeOf(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !place.InCopy() || r.Project != place.Dir || filepath.Dir(place.Dir) != runcopy.Root(work, r.State.ID) {
		t.Fatalf("the run %s works in %s", r.State.ID, r.Project)
	}
	if r.Operator != dir || r.State.CommandProject != "" {
		t.Errorf("the operator's project is %q, and a command names %q", r.Operator, r.State.CommandProject)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "1 file not committed") {
		t.Errorf("the warnings are %q", warnings)
	}
	if gitIn(t, place.Dir, "rev-parse", "HEAD") == head {
		t.Error("nothing landed in the copy")
	}
	noRun(t, dir)
	if gitIn(t, dir, "rev-parse", "HEAD") != head || gitIn(t, dir, "status", "--porcelain") != status {
		t.Error("the operator's checkout changed")
	}
}

// useWork has config.yaml name work as the work folder.
func useWork(t *testing.T, work string) {
	t.Helper()
	put(t, filepath.Join(os.Getenv("YGG_HOME"), "config.yaml"), "folder: "+work+"\n")
}

func madeDir(t *testing.T, path string) string {
	t.Helper()
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// serial: sets HOME and YGG_HOME.
func TestRefusedBeforeACopy(t *testing.T) {
	// Each spoils one thing, and returns the work folder that is used and what the refusal says.
	for name, spoil := range map[string]func(t *testing.T, work, dir, config string) (string, []string){
		"a percent that begins no escape": func(t *testing.T, _, _, _ string) (string, []string) {
			work := madeDir(t, filepath.Join(t.TempDir(), "100% real"))
			useWork(t, work)
			return work, []string{work, "Docker Compose"}
		},
		"a percent that begins one": func(t *testing.T, _, _, _ string) (string, []string) {
			work := madeDir(t, filepath.Join(t.TempDir(), "a%20b"))
			useWork(t, work)
			return work, []string{work, "Docker Compose"}
		},
		"a dollar, which Docker Compose replaces": func(t *testing.T, _, _, _ string) (string, []string) {
			work := madeDir(t, filepath.Join(t.TempDir(), "a$b"))
			useWork(t, work)
			return work, []string{work, "$", "Docker Compose", "config.yaml"}
		},
		"a colon, which ends a path of a volume": func(t *testing.T, _, _, _ string) (string, []string) {
			work := madeDir(t, filepath.Join(t.TempDir(), "a:b"))
			useWork(t, work)
			return work, []string{work, ":", "Docker Compose", "config.yaml"}
		},
		"a work folder that is not there": func(t *testing.T, _, _, _ string) (string, []string) {
			work := filepath.Join(t.TempDir(), "disk", "work")
			useWork(t, work)
			return work, []string{work, "is not there", "config.yaml", "ygg init"}
		},
		"a work folder that is a file": func(t *testing.T, _, _, _ string) (string, []string) {
			work := filepath.Join(t.TempDir(), "work")
			put(t, work, "")
			useWork(t, work)
			return work, []string{work, "is no folder: name another one there"}
		},
		"a link to such a folder": func(t *testing.T, _, _, _ string) (string, []string) {
			base := t.TempDir()
			real, link := madeDir(t, filepath.Join(base, "100% real")), filepath.Join(base, "work")
			if err := os.Symlink(real, link); err != nil {
				t.Fatal(err)
			}
			useWork(t, link)
			return real, []string{link, real, "Docker Compose"}
		},
		"no work folder": func(t *testing.T, work, _, _ string) (string, []string) {
			if err := os.Remove(filepath.Join(os.Getenv("YGG_HOME"), "config.yaml")); err != nil {
				t.Fatal(err)
			}
			return work, []string{"work folder", "ygg init"}
		},
		"a work folder inside the project": func(t *testing.T, _, dir, _ string) (string, []string) {
			work := madeDir(t, filepath.Join(dir, "work"))
			useWork(t, work)
			return work, []string{"inside the project"}
		},
		"mounts that lack the copy": func(t *testing.T, work, _, config string) (string, []string) {
			put(t, config, read(t, config)+"sandbox:\n  engine: unix:///nowhere/podman.sock\n  mounts:\n    - { host: /elsewhere, engine: /mnt/elsewhere }\n")
			return work, []string{"see " + runcopy.Copies(work) + ":", "sandbox.mounts"}
		},
		"mounts that have the folder that a link leads to": func(t *testing.T, _, _, config string) (string, []string) {
			base := t.TempDir()
			real, link := madeDir(t, filepath.Join(base, "real")), filepath.Join(base, "work")
			if err := os.Symlink(real, link); err != nil {
				t.Fatal(err)
			}
			useWork(t, link)
			put(t, config, read(t, config)+"sandbox:\n  engine: unix:///nowhere/podman.sock\n  mounts:\n    - { host: "+real+", engine: /mnt/work }\n")
			return real, []string{"see " + runcopy.Copies(link) + ":", "sandbox.mounts", link + " leads to " + real, "the first path"}
		},
		"a partial clone": func(t *testing.T, work, dir, _ string) (string, []string) {
			gitIn(t, dir, "config", "remote.origin.promisor", "true")
			return work, []string{"partial clone"}
		},
		"a branch ygg": func(t *testing.T, work, dir, _ string) (string, []string) {
			gitIn(t, dir, "branch", "ygg")
			return work, []string{" branch -m ygg '<another name>'"}
		},
		"a config that cannot be read": func(t *testing.T, work, _, config string) (string, []string) {
			put(t, config, "roles: [\n")
			return work, []string{config}
		},
	} {
		t.Run(name, func(t *testing.T) {
			work := workFolder(t)
			dir, config := project(t, "script.yaml", "")
			work, says := spoil(t, work, dir, config)
			c := quietCommand(t.Context())
			r, _, err := started(c, run.Options{Project: dir, Config: config, Graph: toyRealm(t)})
			if err == nil {
				r.Close()
				t.Fatal("the run started")
			}
			for _, w := range says {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("%q does not hold %q", err, w)
				}
			}
			if code := c.refuse(err); code != ExitRefused {
				t.Errorf("exit %d", code)
			}
			if _, err := os.Lstat(runcopy.Copies(work)); err == nil {
				t.Errorf("%s was made", runcopy.Copies(work))
			}
			if name == "a work folder that is not there" {
				if _, err := os.Lstat(filepath.Dir(work)); err == nil {
					t.Error("the folder was made")
				}
			}
			nothingMade(t, work, dir)
		})
	}
	t.Run("a run in place with a percent in the work folder", func(t *testing.T) {
		workFolder(t)
		work := madeDir(t, filepath.Join(t.TempDir(), "100% real"))
		useWork(t, work)
		dir, config := project(t, "script.yaml", "mode: unattended\ngates:\n  design: auto\n")
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)); code != ExitDone {
			t.Errorf("exit %d:\n%s%s", code, out, errOut)
		}
		if _, err := os.Lstat(runcopy.Copies(work)); err == nil {
			t.Error("a run in place made a copy")
		}
	})
}

// serial: sets HOME, YGG_HOME and PATH.
func TestNothingIsLeftOfARefusedStart(t *testing.T) {
	t.Run("a graph that is not there", func(t *testing.T) {
		work := workFolder(t)
		dir, config := project(t, "script.yaml", "")
		o := run.Options{Project: dir, Config: config, Graph: filepath.Join(t.TempDir(), "nowhere")}
		if _, _, err := started(quietCommand(t.Context()), o); err == nil || !strings.Contains(err.Error(), "nowhere") {
			t.Errorf("started: %v", err)
		}
		nothingMade(t, work, dir)
	})
	t.Run("a tracker item that is refused", func(t *testing.T) {
		work := workFolder(t)
		dir, config := project(t, "script.yaml", "")
		adir := folderEntry(t, dir, config, updateAns)
		put(t, filepath.Join(adir, "ans-get"), `{"version":1,"op":"get","item":`+item("B-7", "done", "Add login")+`}`)
		c := quietCommand(t.Context())
		holder, err := c.holderFor(config)
		if err != nil {
			t.Fatal(err)
		}
		asked := false
		_, _, err = started(c, run.Options{Credentials: holder, Project: dir, Config: config, Graph: toyRealm(t), ReadItem: func(context.Context) (*run.Item, error) {
			left, _ := os.ReadDir(runcopy.Copies(work))
			asked = len(left) == 1
			it, _, _ := c.readItem(&flags{project: dir, config: config, item: "B-7"})
			if it == nil {
				return nil, os.ErrInvalid
			}
			return it, nil
		}})
		if err != os.ErrInvalid || !asked { //nolint:errorlint // Start gives it as it is
			t.Errorf("started: %v; asked with the copy there: %v\n%s", err, asked, c.err)
		}
		if got := requests(t, adir); slices.ContainsFunc(got, func(r gungnir.TrackerRequest) bool { return r.Op == gungnir.TrackerOpUpdate }) {
			t.Errorf("the tracker was told: %v", got)
		}
		nothingMade(t, work, dir)
	})
	t.Run("an interrupt while the copy is made", func(t *testing.T) {
		work := workFolder(t)
		dir, config := project(t, "script.yaml", "")
		// The git that clones waits until the test has seen the folder and ended the context.
		bin, began := t.TempDir(), filepath.Join(t.TempDir(), "began")
		if err := syscall.Mkfifo(began, 0o600); err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\nfor a; do case \"$a\" in clone) echo x >'" + began + "'; exec sleep 30;; esac; done\nPATH='" + os.Getenv("PATH") + "' exec git \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil { //nolint:gosec // it must run
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		seen := make(chan int, 1)
		go func() {
			_, _ = os.ReadFile(began)
			left, _ := os.ReadDir(runcopy.Copies(work))
			seen <- len(left)
			cancel()
		}()
		_, _, err := started(quietCommand(ctx), run.Options{Project: dir, Config: config, Graph: toyRealm(t)})
		if err == nil || err.Error() != "the run was interrupted before it began, and nothing is left of its copy" {
			t.Fatalf("started: %v", err)
		}
		if n := <-seen; n != 1 {
			t.Errorf("%d copies were begun", n)
		}
		nothingMade(t, work, dir)
	})
	t.Run("a copy that cannot be removed", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root removes it")
		}
		workFolder(t)
		dir, config := project(t, "script.yaml", "")
		c := quietCommand(t.Context())
		b, err := c.beginCopy(run.Options{Project: dir, Config: config, Graph: toyRealm(t)}, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		o, undo := b.options, b.undo
		if err := os.Chmod(o.Project, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(o.Project, 0o700) }) //nolint:gosec // the test's own folder
		undo()
		if said := c.err.(*bytes.Buffer).String(); !strings.Contains(said, "Delete it by hand") || !strings.Contains(said, filepath.Dir(o.Project)) {
			t.Errorf("the warning is %q", said)
		}
	})
	// Its records say why it failed, and a resume takes it up.
	t.Run("a run with records keeps its copy", func(t *testing.T) {
		workFolder(t)
		dir, config := project(t, "script.yaml", "")
		b, err := quietCommand(t.Context()).beginCopy(run.Options{Project: dir, Config: config, Graph: toyRealm(t)}, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		r, err := run.Start(t.Context(), b.options)
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		b.undo()
		if _, err := os.Lstat(filepath.Join(r.Dir, "run.json")); err != nil || r.Project == dir {
			t.Errorf("the run in %s lost its records: %v", r.Project, err)
		}
	})
}
