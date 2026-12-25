package runindex_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

const copiedRun, placedRun = "20261225-090000-a1b2c3", "20261225-091000-d4e5f6"

// company is a tree with the project studio in it, each with an origin, and a work folder that holds a copy of studio for
// copiedRun. A run in place has records too. It returns the folder of the copied run's records.
func company(t *testing.T) (studio, work, records string) {
	t.Helper()
	top := filepath.Join(t.TempDir(), "company")
	studio, work = filepath.Join(top, "products", "studio"), t.TempDir()
	for _, p := range []struct{ dir, owner, origin string }{
		{top, "example-org", "https://example.com/example-org/example-company.git"},
		{studio, "example-studio", "https://example.com/example-org/example-studio.git"},
	} {
		if err := os.MkdirAll(p.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.dir, "umbrella.yaml"), []byte("owner: "+p.owner+"\nvisibility: private\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "umbrella.yaml"},
			{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "start"}, {"remote", "add", "origin", p.origin}} {
			if out, err := exec.Command("git", append([]string{"-C", p.dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v: %s", args, err, out)
			}
		}
	}
	c, _, err := runcopy.Make(t.Context(), runcopy.Spec{Work: work, Run: copiedRun, Project: studio, From: "main"})
	if err != nil {
		t.Fatal(err)
	}
	records = run.Dir(filepath.Join(runcopy.Root(work, copiedRun), c.Name), copiedRun)
	for _, dir := range []string{records, run.Dir(studio, placedRun)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return studio, work, records
}

func TestALineNamesTheProject(t *testing.T) {
	t.Parallel()
	studio, work, records := company(t)

	t.Run("a line", func(t *testing.T) {
		t.Parallel()
		cfg := t.TempDir()
		idx := runindex.Open(cfg)
		for _, l := range []runindex.Line{
			{Event: runindex.EventEnd, Run: copiedRun, Dir: records, Project: studio},
			{Event: runindex.EventEnd, Run: placedRun, Dir: run.Dir(studio, placedRun)},
		} {
			if err := idx.Append(l); err != nil {
				t.Fatal(err)
			}
		}
		refs, err := idx.All()
		if err != nil || len(refs) != 2 {
			t.Fatalf("%+v, %v", refs, err)
		}
		for _, r := range refs {
			if got := r.OperatorProject(); got != studio {
				t.Errorf("run %s is of the project %s, want %s", r.Run, got, studio)
			}
		}
		data, err := os.ReadFile(filepath.Join(cfg, "index.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(data), `"project":`); n != 1 {
			t.Errorf("%d lines have the field, want that of the copy alone:\n%s", n, data)
		}
	})
	t.Run("reindex of the work folder", func(t *testing.T) {
		t.Parallel()
		idx := runindex.Open(t.TempDir())
		if n, unread, err := idx.ReindexWith("es", work, work); n != 1 || unread != nil || err != nil {
			t.Fatalf("%d, %v, %v; want one line", n, unread, err)
		}
		l, ok := idx.Last(records)
		if !ok || l.Project != studio || l.Org != "example-studio" || l.Umbrella != "example-company" || l.Product != "example-studio" {
			t.Errorf("the line is %+v; want the project %s, and what is read from there", l, studio)
		}
	})
	t.Run("reindex of the project", func(t *testing.T) {
		t.Parallel()
		idx := runindex.Open(t.TempDir())
		if n, unread, err := idx.ReindexWith("es", studio, work); n != 1 || unread != nil || err != nil {
			t.Fatalf("%d, %v, %v; want one line", n, unread, err)
		}
		if l, ok := idx.Last(run.Dir(studio, placedRun)); !ok || l.Project != "" || l.Product != "example-studio" {
			t.Errorf("the line of a run in place is %+v", l)
		}
	})
	t.Run("a copy of another work folder", func(t *testing.T) {
		t.Parallel()
		idx := runindex.Open(t.TempDir())
		if n, unread, err := idx.ReindexWith("es", work, t.TempDir()); n != 1 || unread != nil || err != nil {
			t.Fatalf("%d, %v, %v; want one line", n, unread, err)
		}
		if l, ok := idx.Last(records); !ok || l.Project != "" {
			t.Errorf("the line is %+v; want a run in place, as every command takes it", l)
		}
	})
}

// A line that named the copy as the project would stay, since reindex adds none for a run that the index holds.
func TestReindexAddsNoLineForACopyItCannotRead(t *testing.T) {
	t.Parallel()
	_, work, records := company(t)
	note := filepath.Join(runcopy.Root(work, copiedRun), runcopy.File)
	whole, err := os.ReadFile(note)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(whole) {
		t.Fatal("copy.json is no JSON")
	}
	if err := os.WriteFile(note, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	idx := runindex.Open(t.TempDir())
	n, unread, err := idx.ReindexWith("es", work, work)
	if n != 0 || err != nil || len(unread) != 1 || !strings.Contains(unread[0].Error(), note) {
		t.Errorf("%d, %v, %v; want no line, and %s named", n, unread, err, note)
	}
	if l, ok := idx.Last(records); ok {
		t.Errorf("the index holds %+v", l)
	}
	if err := os.WriteFile(note, whole, 0o600); err != nil {
		t.Fatal(err)
	}
	if n, unread, err := idx.ReindexWith("es", work, work); n != 1 || unread != nil || err != nil {
		t.Errorf("once it can be read: %d, %v, %v; want one line", n, unread, err)
	}
}
