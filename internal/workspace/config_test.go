package workspace

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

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
	f, err := schema.ParseFactory(file, data)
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
