package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRefusesABadResourcesFolder(t *testing.T) {
	t.Parallel()
	res := t.TempDir()
	for name, text := range map[string]string{
		"resources.yaml": "files:\n  - path: a.md\n    about: the first\n",
		"a.md":           "a",
		"briefs/old.md":  "old",
	} {
		p := filepath.Join(res, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dir, config := project(t, "script.yaml", "")
	code, _, errOut := ygg(t, "run", "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--resources", res)
	if code != ExitRefused || !strings.Contains(errOut, "resources: briefs/old.md is not listed in resources.yaml") {
		t.Errorf("exit %d: %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, ".factory")); !os.IsNotExist(err) {
		t.Errorf("the refused run created .factory/: %v", err)
	}
	if _, out, errOut := ygg(t, "run", "start", "-h"); !strings.Contains(out+errOut, "-resources") {
		t.Errorf("run start -h does not list -resources: %s%s", out, errOut)
	}
}

func TestResumeTakesNoResourcesFlag(t *testing.T) {
	t.Parallel()
	dir, _ := project(t, "script.yaml", "")
	code, _, errOut := ygg(t, "run", "resume", "r1", "--project", dir, "--resources", t.TempDir())
	if code != 2 || !strings.Contains(errOut, "resources") {
		t.Errorf("exit %d: %s", code, errOut)
	}
}
