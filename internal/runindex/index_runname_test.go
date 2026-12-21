package runindex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLineKeepsRunNameFields(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	i := Open(cfg)
	start := line("start", id1, "es")
	start.Reference, start.Title, start.Name = "B-7", "Fix the thing", "B-7-fix-the-thing"
	end := start
	end.Event = "end"
	end.Title = "Fix it"
	for _, l := range []Line{start, end, line("start", id2, "es")} {
		if err := i.Append(l); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := i.All()
	if err != nil || len(refs) != 2 {
		t.Fatalf("All = %v, %v; want two runs", refs, err)
	}
	if r := refs[0]; r.Reference != "B-7" || r.Title != "Fix it" || r.Name != "B-7-fix-the-thing" || !r.Ended {
		t.Errorf("the last line of a run wins: %+v", r)
	}
	if r := refs[1]; r.Reference != "" || r.Title != "" || r.Name != "" {
		t.Errorf("a line with no name fields: %+v", r)
	}
	data, err := os.ReadFile(filepath.Join(cfg, "index.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if last := strings.Split(strings.TrimSpace(string(data)), "\n")[2]; strings.Contains(last, "reference") ||
		strings.Contains(last, "title") || strings.Contains(last, `"name"`) {
		t.Errorf("empty name fields are written: %s", last)
	}
}

func TestOldIndexLineLoadsWithoutRunNames(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	old := `{"event":"start","run":"` + id1 + `","workspace":"es","dir":"/w/p/.factory/runs/` + id1 +
		`","time":"2026-12-20T09:00:00Z","graph":"software","brief":"b","org":"","umbrella":"","product":"","leaf":""}` + "\n"
	if err := os.WriteFile(filepath.Join(cfg, "index.jsonl"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	refs, err := Open(cfg).All()
	if err != nil || len(refs) != 1 {
		t.Fatalf("All = %v, %v", refs, err)
	}
	if r := refs[0]; r.Reference != "" || r.Title != "" || r.Name != "" || r.Graph != "software" {
		t.Errorf("old line: %+v", r)
	}
}
