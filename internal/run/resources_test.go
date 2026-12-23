package run

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/resources"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// resourceFolder makes a valid resources folder: resources.yaml and one brief.
func resourceFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "briefs"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"resources.yaml": "files:\n  - path: briefs/home.md\n    about: the home page brief\n",
		"briefs/home.md": "the home page\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runJSON(t *testing.T, project, id string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(Dir(project, id), "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestARunWithoutResourcesKeepsNoCopyAndNoHash(t *testing.T) {
	t.Parallel()
	project := treetest.Project(t, "repos/app")
	r, err := Start(ctx, Options{Project: project, Config: writeConfig(t, t.TempDir(), scriptedRoles+fullCaps), Graph: toy(t)})
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if _, err := os.Stat(ResourcesDir(project)); !os.IsNotExist(err) {
		t.Errorf(".factory/resources exists: %v", err)
	}
	if _, has := runJSON(t, project, r.State.ID)["resources_sha256"]; has {
		t.Error("run.json holds resources_sha256")
	}
	again, err := Open(ctx, project, r.State.ID, "")
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	again.Close()
}

func TestAResumeIsRefusedWhenTheResourceCopyChanged(t *testing.T) {
	t.Parallel()
	input := resourceFolder(t)
	in, err := resources.Load(input)
	if err != nil {
		t.Fatal(err)
	}
	project := treetest.Project(t, "repos/app")
	r, err := Start(ctx, Options{Project: project, Config: writeConfig(t, t.TempDir(), scriptedRoles+fullCaps), Graph: toy(t), Resources: input})
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	id := r.State.ID
	copied := ResourcesDir(project)
	for _, name := range []string{"resources.yaml", "briefs/home.md"} {
		want, _ := os.ReadFile(filepath.Join(input, filepath.FromSlash(name)))
		got, err := os.ReadFile(filepath.Join(copied, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("copy of %s = %q, %v; want %q", name, got, err, want)
		}
	}
	if got := runJSON(t, project, id)["resources_sha256"]; got != in.SHA256 {
		t.Errorf("run.json resources_sha256 = %v, want %s", got, in.SHA256)
	}
	if out, err := exec.Command("git", "-C", project, "log", "--all", "--", ".factory/resources").CombinedOutput(); err != nil || len(out) != 0 {
		t.Errorf("git log --all -- .factory/resources = %q, %v; want nothing", out, err)
	}

	// The operator's folder may move on: a resume reads the copy.
	if err := os.WriteFile(filepath.Join(input, "briefs", "home.md"), []byte("newer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := Open(ctx, project, id, "")
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	if again.Setup.Resources == nil || again.Setup.Resources.SHA256 != in.SHA256 {
		t.Errorf("the resumed run's resources are %+v", again.Setup.Resources)
	}
	again.Close()

	home := filepath.Join(copied, "briefs", "home.md")
	if err := os.WriteFile(home, []byte("the home pagE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := "the resource files changed since the run started"
	if _, err := Open(ctx, project, id, ""); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "start a new run") {
		t.Errorf("Open() after a changed byte = %v, want %q", err, want)
	}
	if err := os.RemoveAll(copied); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, project, id, ""); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "start a new run") {
		t.Errorf("Open() after the copy was removed = %v, want %q", err, want)
	}
}
