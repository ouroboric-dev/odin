package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unassigned is the dashboard's name for the runs of no workspace: no workspace may take it (run-dashboard-workspaces
// §3.5). The rule is CheckName's, which Add and ygg run hold; the list's reader takes the name (below).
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

// A list written before the name was reserved, or by hand, may hold unassigned: it still reads, so list, remove and
// the dashboard keep working, and remove repairs it. The reader still refuses an invalid name, a duplicate and a
// relative folder.
func TestListReadsAndRemovesUnassigned(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	file := filepath.Join(cfg, "workspaces.yaml")
	text := "workspaces:\n  - {name: example-studio, dir: /w/es}\n  - {name: unassigned, dir: /w/u}\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	l := OpenList(cfg)
	all, err := l.All()
	if err != nil || len(all) != 2 || all[1].Name != Unassigned {
		t.Fatalf("All() = %v, %v; want both entries", all, err)
	}
	if _, err := l.Lookup(Unassigned); err != nil {
		t.Errorf("Lookup(unassigned) = %v", err)
	}
	if err := l.Remove(Unassigned); err != nil {
		t.Fatalf("Remove(unassigned) = %v", err)
	}
	if all, err := l.All(); err != nil || len(all) != 1 || all[0].Name != "example-studio" {
		t.Errorf("after remove: %v, %v", all, err)
	}
	for _, bad := range []string{
		"workspaces:\n  - {name: unassigned, dir: rel}\n",
		"workspaces:\n  - {name: unassigned, dir: /a}\n  - {name: unassigned, dir: /b}\n",
		"workspaces:\n  - {name: api, dir: /a}\n",
	} {
		if err := os.WriteFile(file, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := l.All(); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}
