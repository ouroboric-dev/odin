package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

func TestStatusPrintsName(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	if code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)); code != ExitStopped {
		t.Fatalf("run: exit %d: %s", code, errOut)
	}
	id := runID(t, dir)
	rd := run.Dir(dir, id)
	brief := filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(brief, []byte("intro\n# Brief heading\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		label                           string
		brief, reference, title, rename string
		want                            string
	}{
		{"fallback", "", "", "", "", ""},
		{"heading", brief, "", "", "", "Brief heading"},
		{"reference title", brief, "OU-7", "Fix login", "", "OU-7 Fix login"},
		{"rename", brief, "OU-7", "Fix login", "My name", "My name"},
	}
	for _, c := range cases {
		st, err := run.LoadState(rd)
		if err != nil {
			t.Fatal(err)
		}
		st.Brief, st.Reference, st.Title, st.Name = c.brief, c.reference, c.title, c.rename
		if err := st.Save(rd); err != nil {
			t.Fatal(err)
		}
		want := c.want
		if want == "" {
			want = id[:4] + "-" + id[4:6] + "-" + id[6:8] + " " + st.Graph
		}
		code, out, errOut := ygg(t, "view", "status", id, "--project", dir)
		if code != ExitDone {
			t.Fatalf("%s: status exit %d: %s", c.label, code, errOut)
		}
		lines := strings.Split(out, "\n")
		if len(lines) < 3 || !strings.HasPrefix(lines[0], "run:      ") || lines[1] != "name:     "+want || !strings.HasPrefix(lines[2], "status:   ") {
			t.Errorf("%s: want name %q right after run:\n%s", c.label, want, out)
		}
	}
}
