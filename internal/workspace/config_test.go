package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
)

func TestWriteConfig(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := WriteConfig(dir, "example-studio"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "factory.yaml")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	f, err := schema.ParseFactory(file, data, adapters.All)
	if err != nil {
		t.Fatalf("the example does not parse: %v", err)
	}
	if f.Workspace != "example-studio" {
		t.Errorf("Workspace = %q", f.Workspace)
	}
	// The budget caps are named tokens; a credential would be a word of its own (key, token, secret).
	if m := regexp.MustCompile(`(?i)\b(key|token|secret|password)\b|api_key`).FindString(string(data)); m != "" {
		t.Errorf("the example text holds %q", m)
	}
	if err := WriteConfig(dir, "other"); err == nil {
		t.Error("a second call should fail")
	}
	again, _ := os.ReadFile(file)
	if string(again) != string(data) {
		t.Error("the second call changed the file")
	}
}

func TestAddNeverTouchesFactoryYaml(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := OpenList(t.TempDir()).Add("example-studio", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "factory.yaml")); !os.IsNotExist(err) {
		t.Errorf("List.Add made factory.yaml: %v", err)
	}
}

func noTemp(t *testing.T, dir string) {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, "*.tmp-*"))
	if len(m) != 0 {
		t.Errorf("temporary files left: %v", m)
	}
}

func TestWriteConfigLeavesNoTempFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := WriteConfig(dir, "example-studio"); err != nil {
		t.Fatal(err)
	}
	noTemp(t, dir)
	if err := WriteConfig(dir, "example-studio"); !errors.Is(err, ErrConfigExists) {
		t.Fatalf("second call: %v", err)
	}
	noTemp(t, dir)
	if st, _ := os.Stat(filepath.Join(dir, "factory.yaml")); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestWriteConfigFailureLeavesNothing(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	blocker := filepath.Join(root, "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// a folder under a regular file can't be made: the write fails
	if err := WriteConfig(filepath.Join(blocker, "es"), "example-studio"); err == nil || errors.Is(err, ErrConfigExists) {
		t.Fatalf("want a write error, got %v", err)
	}
	noTemp(t, root)
	if m, _ := filepath.Glob(filepath.Join(root, "*", "*")); len(m) != 0 {
		t.Errorf("left: %v", m)
	}
}
