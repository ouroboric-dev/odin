package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unassigned is the dashboard's name for the runs of no workspace: no workspace may take it (run-dashboard-workspaces
// §3.5). The rule is CheckName's, which Add, the list's reader and ygg run share.
func TestCheckNameReservesUnassigned(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"example-studio", "es", "z9", "unassigned-2", "un"} {
		if err := CheckName(name); err != nil {
			t.Errorf("CheckName(%q) = %v, want nil", name, err)
		}
	}
	for _, name := range []string{Unassigned, "a", "api", "", "Up", "a/b", "..", "-x"} {
		if err := CheckName(name); err == nil {
			t.Errorf("CheckName(%q) = nil, want a refusal", name)
		}
	}
	if err := CheckName("unassigned"); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("CheckName(unassigned) = %v, want an error that says the word is reserved", err)
	}
}

func TestListAddRefusesUnassigned(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	l := OpenList(cfg)
	if err := l.Add("example-studio", "/w/es"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(cfg, "workspaces.yaml"))
	if err := l.Add("unassigned", "/w/u"); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("Add(unassigned) = %v, want a refusal that says the word is reserved", err)
	}
	if after, _ := os.ReadFile(filepath.Join(cfg, "workspaces.yaml")); string(after) != string(before) {
		t.Error("a refused add changed the list")
	}
}
