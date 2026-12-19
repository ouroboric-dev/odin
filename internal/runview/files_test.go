package runview

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// What the package opens (spec §3.7): the tests replace openIn and lockHeld to record each path.

// opening is one call of openIn.
type opening struct {
	rel    string // the path from the folder, with slashes
	opened bool   // every part passed, and the file was opened
	read   int64  // the bytes read from it
}

// recorder records every call of openIn and lockHeld while a test runs.
type recorder struct {
	mu    sync.Mutex
	opens []*opening
	held  []string
}

// record replaces openIn and lockHeld with recording ones until the test ends. A test that records does not run in
// parallel with another.
func record(t *testing.T) *recorder {
	t.Helper()
	rec := &recorder{}
	wasOpen, wasHeld := openIn, lockHeld
	openIn = func(dir, rel string, limit int64) (file, error) {
		o := &opening{rel: filepath.ToSlash(rel)}
		rec.mu.Lock()
		rec.opens = append(rec.opens, o)
		rec.mu.Unlock()
		f, err := wasOpen(dir, rel, limit)
		if err != nil {
			return nil, err
		}
		o.opened = true
		return &counted{file: f, rec: rec, o: o}, nil
	}
	lockHeld = func(path string) (bool, bool) {
		rec.mu.Lock()
		rec.held = append(rec.held, path)
		rec.mu.Unlock()
		return wasHeld(path)
	}
	t.Cleanup(func() { openIn, lockHeld = wasOpen, wasHeld })
	return rec
}

// counted counts the bytes read from a file.
type counted struct {
	file
	rec *recorder
	o   *opening
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.file.Read(p)
	c.rec.mu.Lock()
	c.o.read += int64(n)
	c.rec.mu.Unlock()
	return n, err
}

// reset forgets what was recorded.
func (rec *recorder) reset() {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.opens, rec.held = nil, nil
}

// paths are the paths asked for, in order.
func (rec *recorder) paths() []string {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var out []string
	for _, o := range rec.opens {
		out = append(out, o.rel)
	}
	return out
}

// read is the bytes read from the files whose path ends with suffix.
func (rec *recorder) read(suffix string) int64 {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var n int64
	for _, o := range rec.opens {
		if strings.HasSuffix(o.rel, suffix) {
			n += o.read
		}
	}
	return n
}

// opened says whether a file at or under the path rel was opened.
func (rec *recorder) opened(rel string) bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, o := range rec.opens {
		if o.opened && (o.rel == rel || strings.HasPrefix(o.rel, rel+"/")) {
			return true
		}
	}
	return false
}

func (rec *recorder) heldPaths() []string {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return slices.Clone(rec.held)
}

// runRel is the path of name in the run id, from its project, with slashes.
func runRel(id, name string) string { return ".factory/runs/" + id + "/" + name }

// Spec criterion 9.
func TestTheViewOpensOnlyItsFiles(t *testing.T) {
	for _, name := range fixtureNames {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, name)
			rec := record(t)
			v := viewOf(t, NewReader(1), f.Dir)
			want := []string{runRel(f.ID, "run.json"), runRel(f.ID, "ledger.jsonl")}
			if v.Waiting != nil && v.Waiting.File != "" {
				want = append(want, runRel(f.ID, v.Waiting.File))
				if v.Waiting.Text == "" || v.Waiting.Error != "" {
					t.Errorf("waiting = %+v; want the gate file's text", v.Waiting)
				}
			}
			if name == "Gate" && !slices.Contains(want, runRel(f.ID, "gates/design-gate-1.md")) {
				t.Errorf("the Gate run waits at %+v; want design-gate's file", v.Waiting)
			}
			// The run's folder is opened once, to list its answer logs (DD-T05).
			want = append(want, strings.TrimSuffix(runRel(f.ID, ""), "/"))
			if got := rec.paths(); !slices.Equal(got, want) {
				t.Errorf("the view opens %v; want %v", got, want)
			}
			for _, p := range want {
				if !rec.opened(p) {
					t.Errorf("%s was not opened", p)
				}
			}
			if got := rec.heldPaths(); !slices.Equal(got, []string{filepath.Join(f.Dir, "lock")}) {
				t.Errorf("the view looks at the locks %v; want the run's lock once", got)
			}

			// The list opens the folder of the runs and the run's run.json, and stats its lock.
			rec.reset()
			listOf(t, NewReader(1), f.Project)
			if got, want := rec.paths(), []string{".factory/runs", runRel(f.ID, "run.json")}; !slices.Equal(got, want) {
				t.Errorf("the list opens %v; want %v", got, want)
			}
			if got := rec.heldPaths(); !slices.Equal(got, []string{filepath.Join(f.Dir, "lock")}) {
				t.Errorf("the list looks at the locks %v; want the run's lock once", got)
			}
		})
	}
}

// hashFolder is the hash of every path, mode and byte under dir.
func hashFolder(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%q %v %d\n", rel, info.Mode(), info.Size())
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "-> %q\n", target)
		case info.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			h.Write(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Spec criterion 8.
func TestWatchingChangesNoByte(t *testing.T) {
	for _, name := range fixtureNames {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, name)
			before := hashFolder(t, f.Dir)
			r := NewReader(16)
			viewOf(t, r, f.Dir)
			viewOf(t, r, f.Dir)
			listOf(t, r, f.Project)
			listOf(t, r, f.Project)
			if _, err := r.PackDir(f.Dir); err != nil {
				t.Errorf("PackDir = %v", err)
			}
			if after := hashFolder(t, f.Dir); after != before {
				t.Errorf("the run folder changed while it was watched")
			}
		})
	}
}

// Spec criterion 12.
func TestALinkIsRefused(t *testing.T) {
	g := fixture(t, "Gate")
	const id = "20261209-110000-0a0b0c"
	// moved moves the path rel of project elsewhere in the project and puts a link to it in its place. The link is
	// relative and stays inside the project, so an os.Root of the project would follow it: only the look at each part
	// refuses it.
	moved := func(t *testing.T, project, rel string) {
		t.Helper()
		at := filepath.Join(project, filepath.FromSlash(rel))
		real := filepath.Join(project, "elsewhere", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(at, real); err != nil {
			t.Fatal(err)
		}
		target, err := filepath.Rel(filepath.Dir(at), real)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, rel string
		list      string // what the list does: "error" (no list), "entry" (the run is an entry with an error), "run"
	}{
		{"the run folder", ".factory/runs/" + id, "entry"},
		{".factory", ".factory", "error"},
		{"runs", ".factory/runs", "error"},
		{"run.json", runRel(id, "run.json"), "entry"},
		{"ledger.jsonl", runRel(id, "ledger.jsonl"), "run"},
	} {
		t.Run(c.name, func(t *testing.T) {
			project := t.TempDir()
			dir := place(t, g, project, id, nil)
			moved(t, project, c.rel)
			rec := record(t)
			_, err := NewReader(1).View(dir)
			if err == nil || errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("View = %v; want a refusal that is not 'not there'", err)
			}
			if rec.opened(c.rel) {
				t.Errorf("a file behind the link %s was opened: %v", c.rel, rec.paths())
			}
			l, err := NewReader(1).List(project)
			switch c.list {
			case "error":
				if err == nil || errors.Is(err, fs.ErrNotExist) {
					t.Errorf("List = %+v, %v; want a refusal", l, err)
				}
			case "entry", "run":
				l = listOf(t, NewReader(1), project)
				if len(l.Runs) != 1 || (l.Runs[0].Error != "") != (c.list == "entry") {
					t.Errorf("the list = %+v; want the run %s", l.Runs, c.list)
				}
			}
			if rec.opened(c.rel) {
				t.Errorf("the list opened a file behind the link %s", c.rel)
			}
		})
	}
	t.Run("the gate file", func(t *testing.T) {
		project := t.TempDir()
		dir := place(t, g, project, id, nil)
		rel := runRel(id, "gates/design-gate-1.md")
		moved(t, project, rel)
		rec := record(t)
		v := viewOf(t, NewReader(1), dir)
		if v.Waiting == nil || v.Waiting.Text != "" || v.Waiting.Error == "" {
			t.Errorf("waiting = %+v; want no text, and why", v.Waiting)
		}
		if rec.opened(rel) {
			t.Error("the gate file behind the link was opened")
		}
	})
	st, err := run.LoadState(g.Dir)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "toy")
	if err := os.Symlink(st.GraphDir, link); err != nil {
		t.Fatal(err)
	}
	for what, graphDir := range map[string]string{"a link": link, "not absolute": "packs/toy"} {
		t.Run("a graph_dir that is "+what, func(t *testing.T) {
			dir := place(t, g, t.TempDir(), id, func(s *run.State) { s.GraphDir = graphDir })
			if v := viewOf(t, NewReader(1), dir); v.Pack.State != "refused" || v.Pack.Error == "" || len(v.Nodes) != 0 {
				t.Errorf("pack = %+v with %d nodes; want refused, and no node", v.Pack, len(v.Nodes))
			}
			if _, err := NewReader(1).PackDir(dir); err == nil || errors.Is(err, fs.ErrNotExist) {
				t.Errorf("PackDir = %v; want a refusal that is not 'not there'", err)
			}
		})
	}
}

// The limits of spec §3.7.
func TestTheLimitsOfARead(t *testing.T) {
	g := fixture(t, "Gate")
	const id = "20261209-110000-0d0e0f"
	lines := ledgerLines(t, g.Dir)
	plain := viewOf(t, NewReader(1), place(t, g, t.TempDir(), id, nil))

	for _, c := range []struct{ name, file string }{
		{"run.json over 16 MiB", "run.json"},
		{"a ledger over 64 MiB", "ledger.jsonl"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := place(t, g, t.TempDir(), id, nil)
			limit := map[string]int64{"run.json": 16 << 20, "ledger.jsonl": 64 << 20}[c.file]
			if err := os.Truncate(filepath.Join(dir, c.file), limit+1); err != nil {
				t.Fatal(err)
			}
			rec := record(t)
			_, err := NewReader(1).View(dir)
			if err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), fmt.Sprintf("%d MiB", limit>>20)) {
				t.Errorf("View = %v; want a refusal that names the limit", err)
			}
			if rec.opened(runRel(id, c.file)) || rec.read(c.file) != 0 {
				t.Errorf("%s was opened, and %d bytes read", c.file, rec.read(c.file))
			}
		})
	}
	t.Run("a line over 1 MiB", func(t *testing.T) {
		dir := place(t, g, t.TempDir(), id, nil)
		long := strings.Repeat("x", 1<<20+1) + "\n"
		// A line of exactly 1 MiB is read: the second line, with spaces after its JSON.
		second := strings.TrimSuffix(lines[1], "\n")
		full := second + strings.Repeat(" ", 1<<20-len(second)) + "\n"
		body := lines[0] + long + full + strings.Join(lines[2:], "")
		if err := os.WriteFile(filepath.Join(dir, "ledger.jsonl"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		v := viewOf(t, NewReader(1), dir)
		if v.Ledger.Lines != len(lines)+1 || v.Ledger.Unreadable != 1 || v.Ledger.FirstUnreadable != 2 {
			t.Errorf("ledger = %+v; want %d lines, the second unreadable", v.Ledger, len(lines)+1)
		}
		v.Ledger = plain.Ledger
		same(t, "the view with a long line and without it", v, plain)
	})
	t.Run("a gate file over 1 MiB", func(t *testing.T) {
		dir := place(t, g, t.TempDir(), id, nil)
		if err := os.Truncate(filepath.Join(dir, "gates", "design-gate-1.md"), 1<<20+1); err != nil {
			t.Fatal(err)
		}
		rec := record(t)
		v := viewOf(t, NewReader(1), dir)
		if v.Waiting == nil || v.Waiting.Text != "" || !strings.Contains(v.Waiting.Error, "1 MiB") {
			t.Errorf("waiting = %+v; want no text, and the limit named", v.Waiting)
		}
		if rec.opened(runRel(id, "gates/design-gate-1.md")) {
			t.Error("the gate file over the limit was opened")
		}
	})
}

// ledgerLines are the lines of the run's ledger, each with its line break.
func ledgerLines(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(b), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
