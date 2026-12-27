package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeGuardFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runGuardrails(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	c := &command{ctx: t.Context(), out: &out, err: &errb}
	code := c.project(append([]string{"guardrails"}, args...))
	return code, out.String(), errb.String()
}

// builtIn is the reason that ygg gives for guarding every factory.yaml.
const (
	builtIn     = "built in: this file sets the roles, the caps and the sandbox of the runs started here"
	inTheLayers = "built in: where the repository sits in the layers, and what guards it"
	layersHook  = "built in: the hook that checks the layers"
)

func TestProjectGuardrailsListsGuardedPaths(t *testing.T) {
	t.Parallel()
	st := newSyncTree(t, "leaf")
	root, leaf := st.project, st.leaf("leaf")
	writeGuardFile(t, filepath.Join(root, "guardrails.yaml"), "version: 1\nguarded:\n  - path: \"docs/*.md\"\n    why: docs matter\n  - path: \"a b/*.txt\"\n    why: spaced\nsuite:\n  - path: \"*_test.go\"\n    tests: ^TestX$\n")
	writeGuardFile(t, filepath.Join(root, "docs/one.md"), "x")
	writeGuardFile(t, filepath.Join(root, "docs/two.md"), "x")
	writeGuardFile(t, filepath.Join(root, "a b/c d.txt"), "x")
	writeGuardFile(t, filepath.Join(leaf, "guardrails.yaml"), "version: 1\nguarded:\n  - path: \"*.txt\"\n    why: texts\n")
	writeGuardFile(t, filepath.Join(leaf, "conf/Factory.yaml"), "x: 1\n")
	writeGuardFile(t, filepath.Join(leaf, ".ygg/guardrails/Hierarchy.yaml"), "version: 1\n")
	sg(t, root, "add", "-f", ".")
	sg(t, leaf, "add", "-f", ".")

	code, out, errs := runGuardrails(t, "--project", root)
	if code != 1 {
		t.Fatalf("code %d, want 1 (suite unmatched); err %q", code, errs)
	}
	want := []string{
		root + "\tdocs/*.md\t2 files\tdocs matter",
		root + "\ta b/*.txt\t1 files\tspaced",
		root + "\tsuite *_test.go\t0 files\t^TestX$\tUNMATCHED",
		root + "\t**/factory.yaml\t0 files\t" + builtIn,
		root + "\t.ygg/guardrails/**\t0 files\t" + inTheLayers,
		leaf + "\t*.txt\t1 files\ttexts",
		leaf + "\t**/factory.yaml\t1 files\t" + builtIn,
		leaf + "\t.ygg/guardrails/**\t1 files\t" + inTheLayers,
		leaf + "\t.pre-commit-config.yaml\t0 files\t" + layersHook, // for a repository in the layers alone
	}
	if got := strings.Split(strings.TrimSpace(out), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", out, strings.Join(want, "\n"))
	}

	// every pattern matches: exit 0, and a repository without the file guards nothing but the built-in entry, which
	// never counts as unmatched
	writeGuardFile(t, filepath.Join(root, "guardrails.yaml"), "version: 1\nguarded:\n  - path: \"docs/*.md\"\n    why: docs matter\n")
	if err := os.Remove(filepath.Join(leaf, "guardrails.yaml")); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runGuardrails(t, "--project", root)
	if code != 0 || !strings.Contains(out, leaf+": guards nothing of its own\n"+leaf+"\t**/factory.yaml\t1 files\t"+builtIn+"\n") || strings.Contains(out, "UNMATCHED") {
		t.Fatalf("code %d, out %q", code, out)
	}

	// a pattern that matches nothing
	writeGuardFile(t, filepath.Join(root, "guardrails.yaml"), "version: 1\nguarded:\n  - path: \"none/*\"\n    why: nope\n")
	code, out, _ = runGuardrails(t, "--project", root)
	if code != 1 || !strings.Contains(out, root+"\tnone/*\t0 files\tnope\tUNMATCHED\n") {
		t.Fatalf("code %d, out %q", code, out)
	}

	// an invalid file
	writeGuardFile(t, filepath.Join(root, "guardrails.yaml"), "version: [\n")
	code, _, errs = runGuardrails(t, "--project", root)
	if code != 1 || !strings.HasPrefix(errs, root+": ") {
		t.Fatalf("code %d, err %q", code, errs)
	}
}

func TestProjectGuardrailsMissingFolderWritesNothing(t *testing.T) {
	t.Parallel()
	code, out, errs := runGuardrails(t, "--project", filepath.Join(t.TempDir(), "absent"))
	if code != 2 || out != "" || errs == "" {
		t.Fatalf("code %d, out %q, err %q", code, out, errs)
	}
}

// A list guards the files of its own repository. A pattern for a path inside a repository that the project lists looks as if it guarded
// that path, also when it matches the pointer, so the command says that it does not.
func TestAPatternInsideAListedRepositoryGuardsNothingThere(t *testing.T) {
	t.Parallel()
	st := newSyncTree(t, "shop")
	root := st.project
	writeGuardFile(t, filepath.Join(root, "guardrails.yaml"), "version: 1\nguarded:\n"+
		"  - path: \"repos/shop/**\"\n    why: the shop\n"+
		"  - path: \"repos/*/umbrella.yaml\"\n    why: the pins\n"+
		"  - path: \"repos/shop\"\n    why: the pointer\n"+
		"  - path: \"repos/**\"\n    why: all pointers\n"+
		"  - path: \"docs/shop/*.md\"\n    why: pages\n"+
		"suite:\n  - path: \"repos/shop/a_test.go\"\n    tests: ^TestX$\n")
	writeGuardFile(t, filepath.Join(root, "docs/shop/one.md"), "x")
	sg(t, root, "add", ".")
	code, out, errs := runGuardrails(t, "--project", root)
	says := func(pattern string) string {
		return root + ": warning: " + pattern + " guards nothing inside repos/shop, which is a repository of its own: put the pattern in the guardrails.yaml of that repository, with the path from its top\n"
	}
	if want := says("repos/shop/**") + says("repos/*/umbrella.yaml") + says("suite repos/shop/a_test.go"); errs != want {
		t.Errorf("err\n%s\nwant\n%s", errs, want)
	}
	if code != 1 || !strings.Contains(out, root+"\trepos/shop/**\t1 files\tthe shop\n") {
		t.Errorf("code %d, out\n%s; a pattern that matches the pointer is counted as before", code, out)
	}

	// The warning alone fails nothing.
	writeGuardFile(t, filepath.Join(root, "guardrails.yaml"), "version: 1\nguarded:\n  - path: \"repos/shop/**\"\n    why: the shop\n")
	if code, _, errs := runGuardrails(t, "--project", root); code != 0 || errs != says("repos/shop/**") {
		t.Errorf("code %d, err %q", code, errs)
	}
}
