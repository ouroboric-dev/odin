package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestListAddRemove(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	l := OpenList(cfg)
	if all, err := l.All(); err != nil || len(all) != 0 {
		t.Fatalf("missing file: %v, %v", all, err)
	}
	if err := l.Add("zeta", "/w/zeta"); err != nil {
		t.Fatal(err)
	}
	if err := l.Add("example-studio", "/w/es"); err != nil {
		t.Fatal(err)
	}
	all, err := l.All()
	if err != nil || len(all) != 2 || all[0].Name != "example-studio" || all[1].Name != "zeta" {
		t.Fatalf("sorted list: %v, %v", all, err)
	}
	before, _ := os.ReadFile(filepath.Join(cfg, "workspaces.yaml"))
	for _, c := range []struct{ name, dir string }{
		{"zeta", "/w/other"}, {"new", "rel/dir"}, {"a", "/w/a"}, {"api", "/w/api"}, {"Up", "/w/u"}, {"a/b", "/w/b"}, {"..", "/w/c"}, {"", "/w/d"},
	} {
		if err := l.Add(c.name, c.dir); err == nil {
			t.Errorf("Add(%q, %q) should be refused", c.name, c.dir)
		}
	}
	after, _ := os.ReadFile(filepath.Join(cfg, "workspaces.yaml"))
	if string(before) != string(after) {
		t.Error("a refusal wrote the file")
	}
	again, err := OpenList(cfg).Lookup("zeta")
	if err != nil || again.Dir != "/w/zeta" {
		t.Fatalf("reopen: %v, %v", again, err)
	}
	if _, err := l.Lookup("nope"); !errors.Is(err, ErrUnknown) {
		t.Errorf("Lookup unknown: %v", err)
	}
	if err := l.Remove("zeta"); err != nil {
		t.Fatal(err)
	}
	if err := l.Remove("zeta"); err == nil {
		t.Error("removing an unknown name should fail")
	}
	if all, _ := l.All(); len(all) != 1 {
		t.Errorf("after remove: %v", all)
	}
}

func TestListRefusesUnknownKey(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	for _, text := range []string{
		"workspaces: []\nextra: 1\n",
		"workspaces:\n  - {name: ok, dir: /a, other: x}\n",
		"workspaces:\n  - {name: ok, dir: rel}\n",
		"workspaces:\n  - {name: ok, dir: /a}\n  - {name: ok, dir: /b}\n",
		"workspaces:\n  - {name: Bad, dir: /a}\n",
	} {
		if err := os.WriteFile(filepath.Join(cfg, "workspaces.yaml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenList(cfg).All(); err == nil {
			t.Errorf("%q should be refused", text)
		}
	}
}

func TestListFileIsPrivate(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	if err := OpenList(cfg).Add("example-studio", "/w/es"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(cfg, "workspaces.yaml")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v, %v", st, err)
	}
}
