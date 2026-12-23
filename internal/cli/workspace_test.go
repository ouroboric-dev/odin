package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wsMain(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

// serial: sets YGG_HOME.
func TestWorkspaceCommands(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	root := t.TempDir()
	dir := filepath.Join(root, "made", "es")
	if code, _, e := wsMain(t, "dashboard", "workspace", "add", "example-studio", dir); code != 0 {
		t.Fatalf("add: %d %s", code, e)
	}
	if _, err := os.Stat(filepath.Join(dir, "factory.yaml")); err != nil {
		t.Errorf("add did not write factory.yaml: %v", err)
	}
	code, out, _ := wsMain(t, "dashboard", "workspace", "list")
	if code != 0 || out != "example-studio\t"+dir+"\n" {
		t.Errorf("list: %d %q", code, out)
	}
	list := filepath.Join(cfg, "ygg", "workspaces.yaml")
	before, _ := os.ReadFile(list)
	for _, args := range [][]string{
		{"dashboard", "workspace", "add", "example-studio", filepath.Join(root, "x")},
		{"dashboard", "workspace", "add", "api", filepath.Join(root, "y")},
		{"dashboard", "workspace", "add", "fine", "relative/dir"},
		{"dashboard", "workspace", "remove", "nope"},
		{"dashboard", "workspace", "bogus"},
		{"dashboard", "workspace"},
	} {
		if code, _, _ := wsMain(t, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "x")); !os.IsNotExist(err) {
		t.Error("a refusal made a folder")
	}
	if after, _ := os.ReadFile(list); string(after) != string(before) {
		t.Error("a refusal changed the list")
	}
	if code, _, e := wsMain(t, "dashboard", "workspace", "remove", "example-studio"); code != 0 {
		t.Fatalf("remove: %d %s", code, e)
	}
	if _, out, _ := wsMain(t, "dashboard", "workspace", "list"); out != "" {
		t.Errorf("list after remove: %q", out)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Error("remove deleted the folder")
	}
}

// serial: sets YGG_HOME.
func TestWorkspaceAddKeepsAnExistingConfig(t *testing.T) {
	t.Setenv("YGG_HOME", filepath.Join(t.TempDir(), "ygg"))
	dir := t.TempDir()
	file := filepath.Join(dir, "factory.yaml")
	text := []byte("mode: unattended\n")
	if err := os.WriteFile(file, text, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, e := wsMain(t, "dashboard", "workspace", "add", "example-studio", dir)
	if code != 0 {
		t.Fatalf("exit %d %s", code, e)
	}
	if !strings.Contains(out, "workspace: example-studio\n") {
		t.Errorf("output %q lacks the line to add", out)
	}
	if got, _ := os.ReadFile(file); !bytes.Equal(got, text) {
		t.Error("the file changed")
	}
	if _, out, _ := wsMain(t, "dashboard", "workspace", "list"); !strings.HasPrefix(out, "example-studio\t") {
		t.Errorf("entry not added: %q", out)
	}
}

// serial: sets YGG_HOME. unassigned is the dashboard's name for the runs of no workspace: add refuses it, and
// writes nothing.
func TestWorkspaceAddRefusesUnassigned(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	dir := filepath.Join(t.TempDir(), "u")
	code, _, e := wsMain(t, "dashboard", "workspace", "add", "unassigned", dir)
	if code != ExitRefused || !strings.Contains(e, "unassigned") || !strings.Contains(e, "reserved") {
		t.Errorf("add unassigned: exit %d, %q; want 2 naming the reserved word", code, e)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("the refusal made the folder")
	}
	if _, err := os.Stat(filepath.Join(cfg, "ygg", "workspaces.yaml")); !os.IsNotExist(err) {
		t.Error("the refusal wrote the list")
	}
}

// serial: sets YGG_HOME. A list that holds unassigned (written by hand, or before the name was reserved) still
// lists, and remove repairs it and leaves the others.
func TestWorkspaceRemoveRepairsUnassigned(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	if err := os.MkdirAll(filepath.Join(cfg, "ygg"), 0o700); err != nil {
		t.Fatal(err)
	}
	text := "workspaces:\n  - {name: example-studio, dir: /w/es}\n  - {name: unassigned, dir: /w/u}\n"
	if err := os.WriteFile(filepath.Join(cfg, "ygg", "workspaces.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, e := wsMain(t, "dashboard", "workspace", "list"); code != 0 || out != "example-studio\t/w/es\nunassigned\t/w/u\n" {
		t.Errorf("list: %d %q %s", code, out, e)
	}
	if code, _, e := wsMain(t, "dashboard", "workspace", "remove", "unassigned"); code != 0 {
		t.Fatalf("remove unassigned: %d %s", code, e)
	}
	if code, out, e := wsMain(t, "dashboard", "workspace", "list"); code != 0 || out != "example-studio\t/w/es\n" {
		t.Errorf("list after remove: %d %q %s", code, out, e)
	}
	if code, _, _ := wsMain(t, "dashboard", "workspace", "add", "unassigned", filepath.Join(t.TempDir(), "u")); code != ExitRefused {
		t.Errorf("add unassigned after the repair: exit %d, want 2", code)
	}
}

// serial: sets YGG_HOME.
func TestWorkspaceAddRollsBackWhenTheConfigFails(t *testing.T) {
	t.Setenv("YGG_HOME", filepath.Join(t.TempDir(), "ygg"))
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, _ := wsMain(t, "dashboard", "workspace", "add", "example-studio", filepath.Join(blocker, "es"))
	if code == 0 {
		t.Fatal("add should fail")
	}
	if _, out, _ := wsMain(t, "dashboard", "workspace", "list"); out != "" {
		t.Errorf("the entry was not rolled back: %q", out)
	}
}
