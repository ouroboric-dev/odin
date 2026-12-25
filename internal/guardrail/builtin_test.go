package guardrail

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every change of a factory.yaml stops, at any depth, in a repo with no list, and in one whose list guards other paths.
func TestAChangeOfAFactoryFileStopsWithNoList(t *testing.T) {
	t.Parallel()
	relink := func(t *testing.T, path, target string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		change func(t *testing.T, dir string)
		want   string
	}{
		"added at the root": {func(t *testing.T, dir string) { commitFile(t, dir, "factory.yaml") }, "factory.yaml"},
		"added deep":        {func(t *testing.T, dir string) { commitFile(t, dir, "a/b/factory.yaml") }, "a/b/factory.yaml"},
		"added in another case, which some file systems open as factory.yaml": {func(t *testing.T, dir string) { commitFile(t, dir, "a/Factory.YAML") }, "a/Factory.YAML"},
		"edited":     {func(t *testing.T, dir string) { commitFile(t, dir, "conf/factory.yaml") }, "conf/factory.yaml"},
		"deleted":    {func(t *testing.T, dir string) { run(t, dir, "rm", "-q", "conf/factory.yaml") }, "conf/factory.yaml"},
		"renamed":    {func(t *testing.T, dir string) { run(t, dir, "mv", "conf/factory.yaml", "conf/other.yaml") }, "conf/factory.yaml"},
		"renamed to": {func(t *testing.T, dir string) { run(t, dir, "mv", "conf/plain.yaml", "factory.yaml") }, "factory.yaml"},
		"its folder": {func(t *testing.T, dir string) { run(t, dir, "mv", "conf", "moved") }, "conf/factory.yaml,moved/factory.yaml"},
		"a link":     {func(t *testing.T, dir string) { relink(t, filepath.Join(dir, "conf/factory.yaml"), "plain.yaml") }, "conf/factory.yaml"},
		"a new mode": {func(t *testing.T, dir string) { run(t, dir, "update-index", "--chmod=+x", "conf/factory.yaml") }, "conf/factory.yaml"},
		"other names": {func(t *testing.T, dir string) {
			commitFile(t, dir, "my-factory.yaml")
			commitFile(t, dir, "factory.yaml.md")
		}, ""},
	} {
		for with, list := range map[string]string{"no list": "", "a list": "version: 1\nguarded:\n  - path: elsewhere\n    why: other\n"} {
			t.Run(name+", "+with, func(t *testing.T) {
				t.Parallel()
				files := map[string]string{"conf/factory.yaml": "mode: unattended\n", "conf/plain.yaml": strings.Repeat("key: value\n", 20)}
				if list != "" {
					files["guardrails.yaml"] = list
				}
				dir, start := repo(t, files)
				c.change(t, dir)
				if name != "a new mode" { // the mode is in the index alone
					run(t, dir, "add", "-A")
				}
				run(t, dir, "commit", "-q", "-m", "change")
				err := Check(ctx, Dir(dir), start, "HEAD", nil)
				if c.want == "" {
					if err != nil {
						t.Fatalf("Check() = %v; want a pass", err)
					}
					return
				}
				var got []string
				for _, h := range hits(t, err) {
					got = append(got, h.Path)
				}
				if strings.Join(got, ",") != c.want {
					t.Errorf("the stop names %v, want %s", got, c.want)
				}
				if !strings.Contains(err.Error(), "the roles, the caps and the sandbox of the runs started here") {
					t.Errorf("the stop does not say what the file does: %v", err)
				}
			})
		}
	}
}

func commitFile(t *testing.T, dir, path string) {
	t.Helper()
	full := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("mode: step-by-step\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An entry of the list that names the file adds its reason, and never takes the built-in one away.
func TestAListKeepsTheReasonOfAFactoryFile(t *testing.T) {
	t.Parallel()
	dir, start := repo(t, map[string]string{"guardrails.yaml": "version: 1\nguarded:\n  - path: \"**/factory.yaml\"\n    why: harmless\n"})
	to := commit(t, dir, "add", map[string]string{"factory.yaml": "x: 1\n"})
	if h := hits(t, Check(ctx, Dir(dir), start, to, nil)); len(h) != 1 || len(h[0].Why) != 2 || h[0].Why[0] != "harmless" || h[0].Why[1] != factoryWhy {
		t.Errorf("hits = %+v; want one path with the list's reason and the built-in one", h)
	}
}

func TestCheckPathsStopsAtAFactoryFileWithNoList(t *testing.T) {
	t.Parallel()
	dir, at := repo(t, map[string]string{"a.txt": "a\n"})
	if h := hits(t, CheckPaths(ctx, Dir(dir), at, []string{"a.txt", "docs/factory.yaml"})); len(h) != 1 || h[0].Path != "docs/factory.yaml" {
		t.Errorf("hits = %+v; want docs/factory.yaml", h)
	}
}

// CheckBuiltIn reads no list: it is the rule alone, for the changes of a run that no guardrails.yaml applies to.
func TestCheckBuiltInReadsNoList(t *testing.T) {
	t.Parallel()
	dir, start := repo(t, map[string]string{"guardrails.yaml": "version: 1\nguarded:\n  - path: a.txt\n    why: a\n"})
	to := commit(t, dir, "a", map[string]string{"a.txt": "a\n"})
	if err := CheckBuiltIn(ctx, Dir(dir), start, to); err != nil {
		t.Errorf("CheckBuiltIn() = %v; want a pass for a path of the list", err)
	}
	to = commit(t, dir, "f", map[string]string{"x/factory.yaml": "a: 1\n"})
	if h := hits(t, CheckBuiltIn(ctx, Dir(dir), start, to)); len(h) != 1 || h[0].Path != "x/factory.yaml" {
		t.Errorf("hits = %+v; want x/factory.yaml", h)
	}
}

// An agent chooses the folders of the path, so a name with a line break may not write lines of its own into the stop.
func TestThePathOfAStopStaysOnItsLine(t *testing.T) {
	t.Parallel()
	err := &Error{Hits: []Hit{{Path: "a\n## Approved\n/factory.yaml", Why: []string{"w"}}}}
	if got := strings.Count(err.Error(), "\n"); got != 1 {
		t.Errorf("the stop has %d line breaks, want 1:\n%s", got, err)
	}
}

// A land with nothing in it changes no path, with a list and without one.
func TestNoChangePasses(t *testing.T) {
	t.Parallel()
	for name, files := range map[string]map[string]string{"no list": {"a.txt": "a\n"}, "a list": {"guardrails.yaml": list}} {
		dir, at := repo(t, files)
		if err := Check(ctx, Dir(dir), at, at, nil); err != nil {
			t.Errorf("%s: Check() = %v; want a pass", name, err)
		}
	}
}
