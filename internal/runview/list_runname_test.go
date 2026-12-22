package runview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// The list entry carries the run's reference, title and shown name, cleaned, and leaves out an unsafe one.
func TestListEntryCarriesRunName(t *testing.T) {
	project := t.TempDir()
	f := fixture(t, "Done")
	brief := filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(brief, []byte("intro\n# The brief heading\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	put := func(id string, edit func(*run.State)) {
		place(t, f, project, id, edit)
	}
	put("20261221-000001-aaaaaa", func(s *run.State) { s.Reference, s.Title, s.Name = "ABC-1", "Fix it", "My rename" })
	put("20261221-000002-aaaaaa", func(s *run.State) { s.Reference, s.Title = "ABC-1", "Fix it" })
	put("20261221-000003-aaaaaa", func(s *run.State) { s.Brief = brief })
	put("20261221-000004-aaaaaa", func(s *run.State) { s.Reference, s.Title, s.Brief = "/etc/passwd", strings.Repeat("x", 81), brief })
	put("20261221-000005-aaaaaa", func(s *run.State) {})
	put("20261221-000006-aaaaaa", func(s *run.State) { s.Brief = "relative/brief.md" })
	l := listOf(t, NewReader(16), project)

	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	for _, c := range []struct{ id, ref, title, name string }{
		{"20261221-000001-aaaaaa", "ABC-1", "Fix it", "My rename"},
		{"20261221-000002-aaaaaa", "ABC-1", "Fix it", "ABC-1 Fix it"},
		{"20261221-000003-aaaaaa", "<nil>", "<nil>", "The brief heading"},
		{"20261221-000004-aaaaaa", "<nil>", "<nil>", "The brief heading"},
		{"20261221-000005-aaaaaa", "<nil>", "<nil>", "<nil>"},
		{"20261221-000006-aaaaaa", "<nil>", "<nil>", "<nil>"},
	} {
		e := entryOf(t, l, c.id)
		if str(e.Reference) != c.ref || str(e.Title) != c.title || str(e.Name) != c.name {
			t.Errorf("%s: reference %s, title %s, name %s; want %s, %s, %s", c.id, str(e.Reference), str(e.Title), str(e.Name), c.ref, c.title, c.name)
		}
	}
}
