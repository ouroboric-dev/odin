package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
)

// renamed reads the name in dir's run.json and in the last index line of dir.
func (w *rmWorld) renamed(t *testing.T, dir string) (state, indexed string) {
	t.Helper()
	s, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	l, ok := w.ix.Last(dir)
	if !ok {
		t.Fatalf("the index does not hold %s", dir)
	}
	return s.Name, l.Name
}

// serial: sets XDG_CONFIG_HOME.
func TestRunsRename(t *testing.T) {
	w := newRmWorld(t)
	p := rmProject(t, "cell")
	dir := w.add(t, p, rmRun{id: rmA, ws: "lab"})

	code, out, errOut := ygg(t, "runs", "rename", rmA, "--project", p, "Fix the login")
	if code != ExitDone || strings.TrimSpace(out) != "renamed "+rmA {
		t.Fatalf("rename: exit %d, out %q, err %q", code, out, errOut)
	}
	if s, ix := w.renamed(t, dir); s != "Fix the login" || ix != "Fix the login" {
		t.Errorf("name in run.json %q, in the index %q", s, ix)
	}
	if l, _ := w.ix.Last(dir); l.Workspace != "lab" {
		t.Errorf("the index line lost its workspace: %q", l.Workspace)
	}

	// No name, and an empty name, clear it.
	for _, args := range [][]string{{"runs", "rename", rmA}, {"runs", "rename", rmA, ""}} {
		if code, _, errOut = ygg(t, "runs", "rename", rmA, "Again"); code != ExitDone {
			t.Fatal(errOut)
		}
		code, out, errOut = ygg(t, args...)
		if code != ExitDone || strings.TrimSpace(out) != "cleared "+rmA {
			t.Fatalf("%q: exit %d, out %q, err %q", args, code, out, errOut)
		}
		if s, ix := w.renamed(t, dir); s != "" || ix != "" {
			t.Errorf("%q: name in run.json %q, in the index %q", args, s, ix)
		}
	}

	// A refused command changes nothing.
	if code, _, errOut = ygg(t, "runs", "rename", rmA, "Keep"); code != ExitDone {
		t.Fatal(errOut)
	}
	before := rmTree(t, p, w.cfg)
	for _, name := range []string{"a/b", `a\b`, "~root", "C:x", "a\x1bb", strings.Repeat("x", 81)} {
		code, out, errOut = ygg(t, "runs", "rename", rmA, name)
		if code != ExitRefused || errOut == "" {
			t.Errorf("name %q: exit %d, out %q, err %q", name, code, out, errOut)
		}
		rmSame(t, "name "+name, before, rmTree(t, p, w.cfg))
	}
	if code, _, errOut = ygg(t, "runs", "rename", rmA, "a", "b"); code != ExitRefused || errOut == "" {
		t.Errorf("three arguments: exit %d, err %q", code, errOut)
	}
	if code, _, errOut = ygg(t, "runs", "rename"); code != ExitRefused || errOut == "" {
		t.Errorf("no id: exit %d, err %q", code, errOut)
	}
	rmSame(t, "bad arguments", before, rmTree(t, p, w.cfg))

	// A run that holds its lock is refused.
	release, err := lock.Take(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	before = rmTree(t, p, w.cfg)
	code, out, errOut = ygg(t, "runs", "rename", rmA, "Locked")
	release()
	if code != ExitRefused || errOut == "" {
		t.Errorf("locked run: exit %d, out %q, err %q", code, out, errOut)
	}
	rmSame(t, "a locked run", before, rmTree(t, p, w.cfg))

	// An unknown id is refused.
	if code, _, errOut = ygg(t, "runs", "rename", rmB, "x"); code != ExitRefused || errOut == "" {
		t.Errorf("unknown id: exit %d, err %q", code, errOut)
	}
	rmSame(t, "an unknown id", before, rmTree(t, p, w.cfg))
}

// serial: sets XDG_CONFIG_HOME.
func TestRunsRenameAmbiguousID(t *testing.T) {
	w := newRmWorld(t)
	p1, p2 := rmProject(t, "cell-a"), rmProject(t, "cell-b")
	d1 := w.add(t, p1, rmRun{id: rmA})
	d2 := w.add(t, p2, rmRun{id: rmA})
	before := rmTree(t, p1, p2, w.cfg)
	code, out, errOut := ygg(t, "runs", "rename", rmA, "x")
	if code != ExitRefused || !strings.Contains(out+errOut, "--project") {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	rmSame(t, "an ambiguous id", before, rmTree(t, p1, p2, w.cfg))
	if code, out, errOut = ygg(t, "runs", "rename", rmA, "x", "--project", p2); code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	if s, _ := w.renamed(t, d1); s != "" {
		t.Errorf("the other project's run was renamed: %q", s)
	}
	if s, ix := w.renamed(t, d2); s != "x" || ix != "x" {
		t.Errorf("name %q, index %q", s, ix)
	}
}
