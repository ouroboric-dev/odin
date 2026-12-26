package guardrail

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const hierarchy = ".ygg/guardrails/hierarchy.yaml"

// stops are the paths at which the check of a change stops, after how has made it in a repo with files.
func stops(t *testing.T, files map[string]string, how func(t *testing.T, dir string)) ([]Hit, error) {
	t.Helper()
	dir, start := repo(t, files)
	how(t, dir)
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", "change")
	err := Check(ctx, Dir(dir), start, "HEAD", nil)
	if err == nil {
		return nil, nil
	}
	return hits(t, err), err
}

func paths(all []Hit) string {
	var got []string
	for _, h := range all {
		got = append(got, h.Path)
	}
	return strings.Join(got, ",")
}

// layered are the files of a repository that has a place in the layers.
func layered(more map[string]string) map[string]string {
	files := map[string]string{hierarchy: "version: 1\n", lintConfig: "repos: []\n", "a.txt": "a\n"}
	for p, text := range more {
		files[p] = text
	}
	return files
}

func TestTheHierarchyIsGuardedWithNoList(t *testing.T) {
	t.Parallel()
	add := func(path string) func(*testing.T, string) {
		return func(t *testing.T, dir string) { commitFile(t, dir, path) }
	}
	for name, c := range map[string]struct {
		files map[string]string
		how   func(t *testing.T, dir string)
		want  string
	}{
		"added":                 {map[string]string{"a.txt": "a\n"}, add(hierarchy), hierarchy},
		"changed":               {layered(nil), add(hierarchy), hierarchy},
		"deleted":               {layered(nil), func(t *testing.T, dir string) { run(t, dir, "rm", "-q", hierarchy) }, hierarchy},
		"renamed":               {layered(nil), func(t *testing.T, dir string) { run(t, dir, "mv", hierarchy, "old.yaml") }, hierarchy},
		"its folder renamed":    {layered(nil), func(t *testing.T, dir string) { run(t, dir, "mv", ".ygg", "ygg") }, hierarchy},
		"another file there":    {layered(nil), add(".ygg/guardrails/more/notes.md"), ".ygg/guardrails/more/notes.md"},
		"in another case":       {map[string]string{"a.txt": "a\n"}, add(".YGG/Guardrails/Hierarchy.yaml"), ".YGG/Guardrails/Hierarchy.yaml"},
		"a file for the folder": {map[string]string{"a.txt": "a\n"}, add(".ygg/guardrails"), ".ygg/guardrails"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := stops(t, c.files, c.how)
			if paths(got) != c.want {
				t.Fatalf("the stop names %q, want %q", paths(got), c.want)
			}
			if !strings.Contains(err.Error(), "(built in: where the repository sits in the layers, and what guards it)") {
				t.Errorf("the stop does not say what the folder is: %v", err)
			}
		})
	}
}

func TestAFolderReplacedByALink(t *testing.T) {
	t.Parallel()
	for link, want := range map[string]string{".ygg": ".ygg," + hierarchy, ".ygg/guardrails": ".ygg/guardrails," + hierarchy} {
		got, _ := stops(t, layered(map[string]string{"elsewhere/hierarchy.yaml": "version: 1\n"}), func(t *testing.T, dir string) {
			if err := os.RemoveAll(filepath.Join(dir, filepath.FromSlash(link))); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("elsewhere", filepath.Join(dir, filepath.FromSlash(link))); err != nil {
				t.Fatal(err)
			}
		})
		if paths(got) != want {
			t.Errorf("%s: the stop names %q, want %q", link, paths(got), want)
		}
	}
	// It is guarded in a repository that has no such folder too, and in another case.
	for _, link := range []string{".ygg", ".YGG", ".ygg/Guardrails"} {
		got, _ := stops(t, map[string]string{"elsewhere/x": "x\n", ".ygg/other.yaml": "x\n"}, func(t *testing.T, dir string) {
			if link == ".ygg" {
				run(t, dir, "rm", "-q", "-r", ".ygg")
			}
			if err := os.Symlink("elsewhere", filepath.Join(dir, filepath.FromSlash(link))); err != nil {
				t.Fatal(err)
			}
		})
		if paths(got) != link {
			t.Errorf("the stop names %q, want %s", paths(got), link)
		}
	}
}

func TestTheHierarchyIsGuardedBesideAList(t *testing.T) {
	t.Parallel()
	const own = "the approver of the layer asks for it"
	for name, c := range map[string]struct {
		list string
		want []string
	}{
		"a list that does not name it": {list, []string{hierarchyWhy}},
		"a list that does":             {"version: 1\nguarded:\n  - path: .ygg/guardrails/**\n    why: " + own + "\n", []string{own, hierarchyWhy}},
	} {
		got, _ := stops(t, layered(map[string]string{"guardrails.yaml": c.list}), func(t *testing.T, dir string) { commitFile(t, dir, hierarchy) })
		if len(got) != 1 || strings.Join(got[0].Why, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: %+v, want %q", name, got, c.want)
		}
	}
}

// Nothing of a repository with no place in the layers stops that did not stop before, and what else .ygg holds is free.
func TestTheDefaultsAreNotGuarded(t *testing.T) {
	t.Parallel()
	for _, with := range []string{"", "version: 1\nguarded:\n  - path: elsewhere\n    why: other\n"} {
		files := map[string]string{lintConfig: "repos: []\n", "a.txt": "a\n", ".ygg/impact.json": "{}\n"}
		if with != "" {
			files["guardrails.yaml"] = with
		}
		got, err := stops(t, files, func(t *testing.T, dir string) {
			for _, p := range []string{lintConfig, ".ygg/impact.json", ".ygg/other.yaml", ".ygg/guardrails.yaml", ".yggdrasil", "a.txt",
				"docs/.ygg/guardrails/hierarchy.yaml", "docs/" + lintConfig, "hierarchy.yaml"} {
				commitFile(t, dir, p)
			}
		})
		if err != nil {
			t.Errorf("with the list %q the stop names %q", with, paths(got))
		}
	}
}

func TestTheLintConfigIsGuarded(t *testing.T) {
	t.Parallel()
	remove := func(all ...string) func(*testing.T, string) {
		return func(t *testing.T, dir string) { run(t, dir, append([]string{"rm", "-q"}, all...)...) }
	}
	write := func(all ...string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			for _, p := range all {
				commitFile(t, dir, p)
			}
		}
	}
	for name, c := range map[string]struct {
		files map[string]string
		how   func(*testing.T, string)
		want  string
	}{
		"changed":                    {layered(nil), write(lintConfig), lintConfig},
		"in another case":            {layered(nil), write(".Pre-Commit-Config.yaml"), ".Pre-Commit-Config.yaml"},
		"deleted":                    {layered(nil), remove(lintConfig), lintConfig},
		"added":                      {map[string]string{hierarchy: "version: 1\n"}, write(lintConfig), lintConfig},
		"beside one in another case": {map[string]string{".YGG/guardrails/Hierarchy.yaml": "version: 1\n"}, write(lintConfig), lintConfig},
		"deleted with the hierarchy": {layered(nil), remove(lintConfig, hierarchy), lintConfig + "," + hierarchy},
		"that of a folder below":     {layered(nil), write("docs/" + lintConfig), ""},
		// The hierarchy file has to be there before the change.
		"both added": {map[string]string{"a.txt": "a\n"}, write(lintConfig, hierarchy), hierarchy},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, _ := stops(t, c.files, c.how)
			if paths(got) != c.want {
				t.Fatalf("the stop names %q, want %q", paths(got), c.want)
			}
			if strings.EqualFold(c.want, lintConfig) && strings.Join(got[0].Why, "|") != "built in: the hook that checks the layers" {
				t.Errorf("the reason is %q", got[0].Why)
			}
		})
	}
}

func TestCheckPathsGuardsTheHierarchy(t *testing.T) {
	t.Parallel()
	changed := []string{"a.txt", hierarchy, lintConfig}
	for _, with := range []string{"", list} {
		more := map[string]string{}
		if with != "" {
			more["guardrails.yaml"] = with
		}
		dir, at := repo(t, layered(more))
		if got := paths(hits(t, CheckPaths(ctx, Dir(dir), at, changed))); got != hierarchy+","+lintConfig {
			t.Errorf("with the list %q the stop names %q", with, got)
		}
		more["b.txt"] = "b\n"
		dir, at = repo(t, more)
		if got := paths(hits(t, CheckPaths(ctx, Dir(dir), at, changed))); got != hierarchy {
			t.Errorf("with the list %q and no hierarchy file the stop names %q", with, got)
		}
	}
	dir, at := repo(t, layered(nil))
	if got := paths(hits(t, CheckBuiltIn(ctx, Dir(dir), at, commit(t, dir, "c", map[string]string{lintConfig: "x: 1\n"})))); got != lintConfig {
		t.Errorf("the built-in entries alone name %q", got)
	}
	// What the repository holds before the change counts, also when the change takes it away.
	dir, at = repo(t, layered(nil))
	both := commit(t, dir, "c", map[string]string{lintConfig: "x: 1\n", hierarchy: ""})
	if got := paths(hits(t, CheckBuiltIn(ctx, Dir(dir), at, both))); got != lintConfig+","+hierarchy {
		t.Errorf("the built-in entries alone name %q for a change that takes the hierarchy away", got)
	}
}

// brokenTree is a repo in which git cannot say whether the hierarchy file is there.
type brokenTree struct{ Dir }

func (d brokenTree) Output(ctx context.Context, args ...string) ([]byte, error) {
	if args[0] == "ls-tree" {
		return nil, errors.New("git ls-tree: broken")
	}
	return d.Dir.Output(ctx, args...)
}

func TestAHierarchyThatCannotBeLookedForIsNoPass(t *testing.T) {
	t.Parallel()
	dir, at := repo(t, map[string]string{"a.txt": "a\n"})
	err := CheckPaths(ctx, brokenTree{Dir(dir)}, at, []string{lintConfig})
	if stop := (*Error)(nil); err == nil || errors.As(err, &stop) {
		t.Errorf("CheckPaths() = %v, want an error that is no stop", err)
	}
	if err := CheckPaths(ctx, brokenTree{Dir(dir)}, at, []string{"a.txt"}); err != nil {
		t.Errorf("CheckPaths() = %v for a change that does not need it", err)
	}
}
