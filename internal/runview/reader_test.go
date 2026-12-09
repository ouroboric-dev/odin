package runview

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
)

// appendTo writes s at the end of the file at path.
func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(s); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// Spec criterion 10.
func TestAPollReadsOnlyTheNewLines(t *testing.T) {
	f := fixture(t, "Done")
	lines := ledgerLines(t, f.Dir)
	if len(lines) < 10 {
		t.Fatalf("the Done run has %d lines; the test needs 10", len(lines))
	}
	cut := runviewtest.Cut(t, f, 5)
	path := filepath.Join(cut.Dir, "ledger.jsonl")
	r := NewReader(16)
	rec := record(t)
	// poll asks r for the view, and holds it to a fresh reader's view of the same files: the bytes of the ledger it
	// reads are bytes, and it has lines whole lines, none unreadable.
	poll := func(t *testing.T, bytes, lines int) *schema.RunView {
		t.Helper()
		rec.reset()
		v := viewOf(t, r, cut.Dir)
		if got := rec.read("ledger.jsonl"); got != int64(bytes) {
			t.Errorf("the poll read %d bytes of the ledger; want %d", got, bytes)
		}
		if v.Ledger.Lines != lines || v.Ledger.Unreadable != 0 {
			t.Errorf("ledger = %+v; want %d lines, none unreadable", v.Ledger, lines)
		}
		same(t, "the poll's view and a fresh reader's", v, viewOf(t, NewReader(1), cut.Dir))
		return v
	}
	size := func(ls []string) int { return len(strings.Join(ls, "")) }

	poll(t, size(lines[:5]), 5)
	t.Run("nothing new", func(t *testing.T) { poll(t, 0, 5) })
	t.Run("three lines more", func(t *testing.T) {
		appendTo(t, path, strings.Join(lines[5:8], ""))
		poll(t, size(lines[5:8]), 8)
	})
	half := len(lines[8]) / 2
	t.Run("half a line", func(t *testing.T) {
		appendTo(t, path, lines[8][:half])
		poll(t, half, 8)
	})
	t.Run("the rest of the line", func(t *testing.T) {
		appendTo(t, path, lines[8][half:])
		poll(t, len(lines[8]), 9)
	})
	t.Run("a ledger that shrank", func(t *testing.T) {
		if err := os.WriteFile(path, []byte(strings.Join(lines[:4], "")), 0o644); err != nil {
			t.Fatal(err)
		}
		poll(t, size(lines[:4]), 4)
	})
	t.Run("another file", func(t *testing.T) {
		other := filepath.Join(t.TempDir(), "ledger.jsonl")
		if err := os.WriteFile(other, []byte(strings.Join(lines[:10], "")), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(other, path); err != nil {
			t.Fatal(err)
		}
		poll(t, size(lines[:10]), 10)
	})
}

// Spec criterion 11.
func TestALineThatDoesNotParseIsCounted(t *testing.T) {
	g := fixture(t, "Gate")
	lines := ledgerLines(t, g.Dir)
	const k = 3 // the bad line comes after the first k lines
	const bad = "{not an event\n"
	plain := runviewtest.Cut(t, g, len(lines))
	want := viewOf(t, NewReader(1), plain.Dir)
	wantLedger := schema.RunViewLedger{Lines: len(lines) + 1, Unreadable: 1, FirstUnreadable: k + 1}

	check := func(t *testing.T, v *schema.RunView) {
		t.Helper()
		if v.Ledger != wantLedger {
			t.Errorf("ledger = %+v; want %+v", v.Ledger, wantLedger)
		}
		v.Ledger = want.Ledger
		same(t, "the view with the bad line and without it", v, want)
	}
	t.Run("in one read", func(t *testing.T) {
		dir := place(t, plain, t.TempDir(), g.ID, nil)
		body := strings.Join(lines[:k], "") + bad + strings.Join(lines[k:], "")
		if err := os.WriteFile(filepath.Join(dir, "ledger.jsonl"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		check(t, viewOf(t, NewReader(1), dir))
	})
	t.Run("in two polls", func(t *testing.T) {
		dir := place(t, plain, t.TempDir(), g.ID, nil)
		path := filepath.Join(dir, "ledger.jsonl")
		if err := os.WriteFile(path, []byte(strings.Join(lines[:k], "")), 0o644); err != nil {
			t.Fatal(err)
		}
		r := NewReader(1)
		viewOf(t, r, dir)
		appendTo(t, path, bad+strings.Join(lines[k:], ""))
		check(t, viewOf(t, r, dir))
	})
}

func TestAReaderOf16RunsDropsTheOneReadLongestAgo(t *testing.T) {
	g := fixture(t, "Gate")
	project := t.TempDir()
	var dirs []string
	for i := range 17 {
		dirs = append(dirs, place(t, g, project, fmt.Sprintf("20261209-1200%02d-abcdef", i), nil))
	}
	whole := int64(len(strings.Join(ledgerLines(t, g.Dir), "")))
	r := NewReader(16)
	for _, d := range dirs {
		viewOf(t, r, d)
	}
	rec := record(t)
	for _, c := range []struct {
		run  int
		want int64
	}{
		{16, 0},     // kept
		{0, whole},  // dropped when the 17th came, and read whole again; 1 is dropped now
		{2, 0},      // kept
		{1, whole},  // dropped
		{16, 0},     // kept still
		{3, whole},  // dropped when 1 came back, as it was read longest ago
		{0, 0},      // kept
		{4, whole},  // dropped when 3 came back
		{17 - 1, 0}, // kept
	} {
		rec.reset()
		viewOf(t, r, dirs[c.run])
		if got := rec.read("ledger.jsonl"); got != c.want {
			t.Errorf("run %d: %d bytes of its ledger read; want %d", c.run, got, c.want)
		}
	}
	if b, err := Build(dirs[5]); err != nil || b.Ledger.Lines != len(ledgerLines(t, g.Dir)) {
		t.Errorf("Build = %+v, %v; want the run read whole", b.Ledger, err)
	}
}

func TestAPollDoesNotReadThePackAgain(t *testing.T) {
	g := fixture(t, "Gate")
	st, err := run.LoadState(g.Dir)
	if err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(t.TempDir(), "toy")
	if err := os.CopyFS(pack, os.DirFS(st.GraphDir)); err != nil {
		t.Fatal(err)
	}
	dir := place(t, g, t.TempDir(), g.ID, func(s *run.State) { s.GraphDir = pack })
	calls := 0
	was := loadPack
	loadPack = func(dir string, files []string) *packRead {
		calls++
		return was(dir, files)
	}
	t.Cleanup(func() { loadPack = was })

	r := NewReader(16)
	graph := filepath.Join(pack, "graph.yaml")
	prompt := filepath.Join(pack, "prompts", "spec.md")
	for _, c := range []struct {
		name  string
		edit  func(t *testing.T)
		calls int
		state string
	}{
		{"the first poll", func(*testing.T) {}, 1, "same"},
		{"a second poll", func(*testing.T) {}, 1, "same"},
		{"a graph file with a line more", func(t *testing.T) { appendTo(t, graph, "# a line more\n") }, 2, "changed"},
		{"a poll after it", func(*testing.T) {}, 2, "changed"},
		{"a graph file of the same size and another time", func(t *testing.T) {
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(graph, later, later); err != nil {
				t.Fatal(err)
			}
		}, 3, "changed"},
		{"a pack.yaml changed", func(t *testing.T) { appendTo(t, filepath.Join(pack, "pack.yaml"), "# a line more\n") }, 4, "changed"},
		{"a poll after that", func(*testing.T) {}, 4, "changed"},
		// The contract reads the prompts (graphmap.Build): a prompt that is gone refuses the pack, as a fresh read does.
		{"a prompt removed", func(t *testing.T) {
			if err := os.Rename(prompt, prompt+".away"); err != nil {
				t.Fatal(err)
			}
		}, 5, "refused"},
		{"a poll while it is gone", func(*testing.T) {}, 5, "refused"},
		{"the prompt back", func(t *testing.T) {
			if err := os.Rename(prompt+".away", prompt); err != nil {
				t.Fatal(err)
			}
		}, 6, "changed"},
		{"a prompt edited", func(t *testing.T) { appendTo(t, prompt, "One more line.\n") }, 7, "changed"},
		{"a poll at the end", func(*testing.T) {}, 7, "changed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.edit(t)
			v := viewOf(t, r, dir)
			if calls != c.calls || v.Pack.State != c.state {
				t.Errorf("the pack was read %d times, and is %s; want %d and %s", calls, v.Pack.State, c.calls, c.state)
			}
			// The kept answer is the answer of a fresh read of the same files.
			calls--
			same(t, "the pack of the poll and of a fresh reader", v.Pack, viewOf(t, NewReader(1), dir).Pack)
		})
	}
	t.Run("a path pack.yaml names outside the pack is not looked at", func(t *testing.T) {
		if got := packFiles("../graph.yaml", nil); !slices.Equal(got, []string{"pack.yaml"}) {
			t.Errorf("packFiles = %v; want pack.yaml alone", got)
		}
		g := &schema.Graph{Nodes: []schema.Node{{ID: "a", Kind: schema.KindAgent, Prompt: "/etc/x.md"},
			{ID: "b", Kind: schema.KindLoop, Prompt: "prompts/b.md", Reviewers: []schema.Reviewer{{ID: "r", Prompt: "../r.md"}}}}}
		if got := packFiles("graph.yaml", g); !slices.Equal(got, []string{"pack.yaml", "graph.yaml", "prompts/b.md"}) {
			t.Errorf("packFiles = %v; want pack.yaml, the graph and the one local prompt", got)
		}
	})
}

// Review M1: State.Save replaces run.json by a rename, which may come between the look at the file and its open.
func TestARunJSONReplacedWhileItIsOpenedIsReadAgain(t *testing.T) {
	g := fixture(t, "Gate")
	project := t.TempDir()
	dir := place(t, g, project, g.ID, nil)
	st, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	// swap replaces run.json between the look and the open, times times.
	swap := func(t *testing.T, times int) {
		was := checked
		checked = func(d, rel string) {
			if filepath.Base(rel) == "run.json" && times > 0 {
				times--
				if err := st.Save(dir); err != nil {
					t.Fatal(err)
				}
			}
		}
		t.Cleanup(func() { checked = was })
	}
	t.Run("once", func(t *testing.T) {
		swap(t, 1)
		viewOf(t, NewReader(1), dir)
		swap(t, 1)
		if l := listOf(t, NewReader(1), project); len(l.Runs) != 1 || l.Runs[0].Error != "" {
			t.Errorf("the list = %+v; want the run", l.Runs)
		}
	})
	t.Run("on every open", func(t *testing.T) {
		swap(t, 1000)
		if _, err := NewReader(1).View(dir); !errors.Is(err, errChanged) {
			t.Errorf("View = %v; want the guard's refusal", err)
		}
		if l := listOf(t, NewReader(1), project); len(l.Runs) != 1 || l.Runs[0].Error == "" {
			t.Errorf("the list = %+v; want the run with an error", l.Runs)
		}
	})
}

func TestTheViewSaysWhatIsNotThere(t *testing.T) {
	g := fixture(t, "Gate")
	const id = "20261209-130000-0a0b0c"
	t.Run("no run", func(t *testing.T) {
		project := t.TempDir()
		for _, dir := range []string{run.Dir(project, id), filepath.Join(project, ".factory", "runs", "not-a-run")} {
			if _, err := NewReader(1).View(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("View(%s) = %v; want 'not there'", dir, err)
			}
		}
	})
	t.Run("no run.json", func(t *testing.T) {
		dir := place(t, g, t.TempDir(), id, nil)
		if err := os.Remove(filepath.Join(dir, "run.json")); err != nil {
			t.Fatal(err)
		}
		if _, err := NewReader(1).View(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("View = %v; want 'not there'", err)
		}
		if _, err := NewReader(1).PackDir(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("PackDir = %v; want 'not there'", err)
		}
	})
	t.Run("a run.json that does not parse", func(t *testing.T) {
		dir := place(t, g, t.TempDir(), id, nil)
		if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := NewReader(1).View(dir)
		_, want := run.LoadState(dir)
		if err == nil || errors.Is(err, fs.ErrNotExist) || err.Error() != want.Error() {
			t.Errorf("View = %v; want the words of run.LoadState, %v", err, want)
		}
	})
	t.Run("no ledger", func(t *testing.T) {
		dir := place(t, g, t.TempDir(), id, nil)
		if err := os.Remove(filepath.Join(dir, "ledger.jsonl")); err != nil {
			t.Fatal(err)
		}
		if v := viewOf(t, NewReader(1), dir); v.Ledger.Lines != 0 || v.Run.Started != nil {
			t.Errorf("ledger = %+v; want no line", v.Ledger)
		}
	})
	t.Run("the pack", func(t *testing.T) {
		dir := place(t, g, t.TempDir(), id, nil)
		st, err := run.LoadState(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := NewReader(1).PackDir(dir); err != nil || got != st.GraphDir {
			t.Errorf("PackDir = %q, %v; want %q", got, err, st.GraphDir)
		}
		empty := t.TempDir()
		for what, graphDir := range map[string]string{"gone": filepath.Join(empty, "gone"), "with no pack.yaml": empty} {
			dir := place(t, g, t.TempDir(), id, func(s *run.State) { s.GraphDir = graphDir })
			if _, err := NewReader(1).PackDir(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("PackDir of a pack %s = %v; want 'not there'", what, err)
			}
			if v := viewOf(t, NewReader(1), dir); v.Pack.State != "missing" {
				t.Errorf("a pack %s is %s; want missing", what, v.Pack.State)
			}
		}
	})
}

// A run of a newer ygg: its run.json has a field in a loop's state that this build does not know. The page reads it
// as it reads any run (change run-state-readers).
func TestTheViewReadsARunOfANewerYgg(t *testing.T) {
	f := fixture(t, "Loop")
	project := t.TempDir()
	dir := place(t, f, project, f.ID, nil)
	name := filepath.Join(dir, "run.json")
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	newer := strings.Replace(string(b), `"state": {`, `"state": {"next_look": 2,`, 1)
	if newer == string(b) {
		t.Fatalf("the Loop fixture's run.json has no loop state:\n%s", b)
	}
	if err := os.WriteFile(name, []byte(newer), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run.LoadState(dir); !errors.Is(err, run.ErrNewerRun) {
		t.Fatalf("run.LoadState = %v; the run.json should be one a writer refuses", err)
	}
	v := viewOf(t, NewReader(1), dir)
	if v.Run.ID != f.ID || len(v.Nodes) == 0 {
		t.Errorf("the view = %+v; want the run", v.Run)
	}
	if _, err := NewReader(1).PackDir(dir); err != nil {
		t.Errorf("PackDir = %v", err)
	}
}
