package run

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/tree"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// designGraph is the toy graph pack, declaring that its runs need a design input.
func designGraph(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(toy(t))); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "pack.yaml")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, "design_input: true\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func designInput(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestARunOfAGraphThatNeedsADesignInputIsRefusedWithoutAValidOne(t *testing.T) {
	t.Parallel()
	broken := designInput(t)
	if err := os.Rename(filepath.Join(broken, "tokens.css"), filepath.Join(t.TempDir(), "tokens.css")); err != nil {
		t.Fatal(err)
	}
	// A reference written before the layout classes: its stylesheet lists none, so no prototype can be laid out with it.
	unlaid := designInput(t)
	sheet := filepath.Join(unlaid, "reference", "components.css")
	css, err := os.ReadFile(sheet)
	if err != nil {
		t.Fatal(err)
	}
	before, rest, found := strings.Cut(string(css), "/* Layout:")
	_, after, _ := strings.Cut(rest, "\n\n")
	if !found || strings.Contains(before+after, "ds-page") {
		t.Fatal("the fixture's stylesheet does not hold its layout classes in one part, so the test proves nothing")
	}
	if err := os.WriteFile(sheet, []byte(before+after), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ design, want string }{
		"none":      {"", "--design"},
		"no file":   {broken, "tokens.css is missing"},
		"nowhere":   {filepath.Join(t.TempDir(), "absent"), "absent"},
		"no layout": {unlaid, "the reference's components.css has no ds-page, ds-stack, ds-row, ds-grid: a design input holds the layout classes ds-page, ds-stack, ds-row, ds-grid, so regenerate its reference"},
	} {
		project := treetest.Project(t, "repos/app")
		_, err := Start(ctx, Options{Project: project, Config: writeConfig(t, t.TempDir(), scriptedRoles+fullCaps), Graph: designGraph(t), Design: c.design})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Start() = %v, want a refusal naming %q", name, err, c.want)
		}
		if _, err := os.Stat(filepath.Join(project, ".factory")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: Start() refused, but created .factory/", name)
		}
	}
}

func TestARunCopiesItsDesignInputIntoTheProjectAndRecordsItsHash(t *testing.T) {
	t.Parallel()
	input, graph := designInput(t), designGraph(t)
	in, err := design.Load(input)
	if err != nil {
		t.Fatal(err)
	}
	project := treetest.Project(t, "repos/app")
	r, err := Start(ctx, Options{Project: project, Config: writeConfig(t, t.TempDir(), scriptedRoles+fullCaps), Graph: graph, Design: input})
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	copied := filepath.Join(project, ".factory", "design")
	if got, err := design.Load(copied); err != nil || got.SHA256 != in.SHA256 {
		t.Errorf(".factory/design holds %v (%v), want a copy of the input", got, err)
	}
	ledger, err := os.ReadFile(filepath.Join(Dir(project, r.State.ID), "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if first, _, _ := strings.Cut(string(ledger), "\n"); !strings.Contains(first, "design: sha256:"+in.SHA256) {
		t.Errorf("the ledger's first line does not hold the design input's hash:\n%s", first)
	}

	// A resume reads the project's copy, not the folder the operator named, which may have moved on.
	if err := os.WriteFile(filepath.Join(input, "reference", "components.css"), []byte("newer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := Open(ctx, project, r.State.ID, "")
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	if again.Setup.Design == nil || again.Setup.Design.SHA256 != in.SHA256 {
		t.Errorf("the resumed run's design input is %+v", again.Setup.Design)
	}
	again.Close()
	// The copy is still a design input, with its layout classes: it is its hash that refuses it.
	edited, err := os.ReadFile(filepath.Join(copied, "reference", "components.css"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copied, "reference", "components.css"), append(edited, "/* edited */\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := design.Load(copied); err != nil {
		t.Fatalf("the edited copy is not a design input, so the test proves nothing about its hash: %v", err)
	}
	if _, err := Open(ctx, project, r.State.ID, ""); err == nil || !strings.Contains(err.Error(), "the design input changed") {
		t.Errorf("Open() = %v, want a refusal because the project's copy changed", err)
	}
}

// The hash of a leaf's own design is the one of its folder at the commit, by the rules of design.Load.
func TestTheHashOfALeafsOwnDesign(t *testing.T) {
	t.Parallel()
	in, err := design.Load("../../testdata/design-input")
	if err != nil {
		t.Fatal(err)
	}
	put := func(t *testing.T, dir, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		change func(t *testing.T, leaf string)
		want   string
	}{
		"a sound one": {func(*testing.T, string) {}, in.SHA256},
		"none":        {func(t *testing.T, leaf string) { os.RemoveAll(filepath.Join(leaf, "design")) }, ""},
		"a file in its place": {func(t *testing.T, leaf string) {
			os.RemoveAll(filepath.Join(leaf, "design"))
			put(t, leaf, "design", "none\n")
		}, ""},
		"a link in its place": {func(t *testing.T, leaf string) {
			if err := errors.Join(os.Rename(filepath.Join(leaf, "design"), filepath.Join(leaf, "real")), os.Symlink("real", filepath.Join(leaf, "design"))); err != nil {
				t.Fatal(err)
			}
		}, ""},
		"a link in it": {func(t *testing.T, leaf string) {
			if err := os.Symlink("logo.svg", filepath.Join(leaf, "design", "logo", "other.svg")); err != nil {
				t.Fatal(err)
			}
		}, ""},
		"a git file": {func(t *testing.T, leaf string) { put(t, leaf, "design/logo/.gitattributes", "* text\n") }, ""},
		"not whole":  {func(t *testing.T, leaf string) { os.Remove(filepath.Join(leaf, "design", "tokens.json")) }, ""},
		"too many files": {func(t *testing.T, leaf string) {
			for i := range design.MaxFiles {
				put(t, leaf, fmt.Sprintf("design/f%d", i), "x")
			}
		}, ""},
		"too many bytes": {func(t *testing.T, leaf string) { put(t, leaf, "design/big", strings.Repeat("x", design.MaxBytes)) }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.CopyFS(filepath.Join(dir, "design"), os.DirFS("../../testdata/design-input")); err != nil {
				t.Fatal(err)
			}
			c.change(t, dir)
			for _, args := range [][]string{{"init", "-q"}, {"add", "-A", "-f"}, {"commit", "-q", "--allow-empty", "-m", "a leaf"}} {
				if _, err := git.Run(ctx, dir, args...); err != nil {
					t.Fatal(err)
				}
			}
			commit, err := git.Run(ctx, dir, "rev-parse", "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			put(t, dir, "later.txt", "not in the commit\n")
			n := tree.Node{Dir: dir, GitDir: filepath.Join(dir, ".git")}
			got, why, err := ownDesign(ctx, n, commit)
			if err != nil || got != c.want || (why == "") != (got != "") || strings.Contains(why, "\n") {
				t.Errorf("ownDesign() = %q, %q, %v; want %q, and one line that says why when it is none", got, why, err, c.want)
			}
			if got, _, err := ownDesign(ctx, n, strings.Repeat("1", len(commit))); err == nil {
				t.Errorf("a commit that is not there gives %q and no error", got)
			}
		})
	}
}

// The commit holds the same design as the one that the website is judged by.
func TestTheCommitHoldsTheSameDesign(t *testing.T) {
	t.Parallel()
	in, err := design.Load("../../testdata/design-input")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "design"), os.DirFS("../../testdata/design-input")); err != nil {
		t.Fatal(err)
	}
	commit := func(args ...[]string) string {
		t.Helper()
		var out string
		for _, a := range append(args, []string{"commit", "-q", "--allow-empty", "-m", "a leaf"}, []string{"rev-parse", "HEAD"}) {
			if out, err = git.Run(ctx, dir, a...); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	whole := commit([]string{"init", "-q"}, []string{"add", "-A", "-f"})
	less := commit([]string{"rm", "-q", "--cached", "design/tokens.json"})
	if got, err := design.Load(filepath.Join(dir, "design")); err != nil || got.SHA256 != in.SHA256 {
		t.Fatalf("the test changed more than the commit: %v", err)
	}
	site := &realm.Realm{Pack: &schema.Pack{Leaf: &schema.PackRecipe{UI: true}}}
	tool := &realm.Realm{Pack: &schema.Pack{Leaf: &schema.PackRecipe{}}}
	other := strings.Repeat("0", 64)
	for name, c := range map[string]struct {
		rl          *realm.Realm
		run, own    string
		commit, why string
	}{
		"its own":                   {site, "", in.SHA256, whole, ""},
		"the run's":                 {site, in.SHA256, "", whole, ""},
		"a file less, its own":      {site, "", in.SHA256, less, "tokens.json"},
		"a file less, the run's":    {site, in.SHA256, "", less, "tokens.json"},
		"another one":               {site, "", other, whole, "design/"},
		"no hash":                   {site, "", "", less, ""},
		"a leaf that is no website": {tool, in.SHA256, "", less, ""},
	} {
		r := &Run{State: &State{DesignSHA256: c.run, Leaves: map[string]LeafRecord{"repos/web": {DesignSHA256: c.own}}},
			Setup: &Setup{Repos: map[string]tree.Node{"repos/web": {Dir: dir, GitDir: filepath.Join(dir, ".git")}}}}
		why, err := r.DesignProblem(ctx, c.rl, "repos/web", c.commit)
		if err != nil || (why == "") != (c.why == "") || !strings.Contains(why, c.why) {
			t.Errorf("%s: DesignProblem() = %q, %v; want %q", name, why, err, c.why)
		}
	}
}

// DesignMoved compares design/ of main with what it was when the run took the leaf, or last landed there.
func TestAPersonsChangeOfTheDesignOnMain(t *testing.T) {
	t.Parallel()
	in, err := design.Load("../../testdata/design-input")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	commit := func(change func()) string {
		t.Helper()
		change()
		var out string
		for _, a := range [][]string{{"add", "-A"}, {"commit", "-q", "--allow-empty", "-m", "a leaf"}, {"rev-parse", "HEAD"}} {
			if out, err = git.Run(ctx, dir, a...); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	page := filepath.Join(dir, "design", "reference", "playground.html")
	write := func(name, text string) func() {
		return func() {
			if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := git.Run(ctx, dir, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	none := commit(func() {})
	input := commit(func() {
		if err := os.CopyFS(filepath.Join(dir, "design"), os.DirFS("../../testdata/design-input")); err != nil {
			t.Fatal(err)
		}
	})
	was, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	other := commit(write(page, "another\n"))
	beside := commit(write(filepath.Join(dir, "a.txt"), "a\n"))
	back := commit(write(page, string(was)))
	again := commit(write(page, "another\n"))
	took := commit(func() {
		if err := os.RemoveAll(filepath.Join(dir, "design")); err != nil {
			t.Fatal(err)
		}
	})
	site := &realm.Realm{Pack: &schema.Pack{Leaf: &schema.PackRecipe{UI: true}}}
	tool := &realm.Realm{Pack: &schema.Pack{Leaf: &schema.PackRecipe{}}}
	n := tree.Node{Dir: dir, GitDir: filepath.Join(dir, ".git"), Kind: schema.ChildLeaf, Present: true}
	for name, c := range map[string]struct {
		rl                       *realm.Realm
		run, own                 string
		base, landed, main, want string
		copied                   string
	}{
		"nothing":                              {site, "", in.SHA256, input, "", input, "", ""},
		"another design":                       {site, "", in.SHA256, input, "", other, other, ""},
		"another design, and a commit since":   {site, "", in.SHA256, input, "", beside, other, ""},
		"taken back":                           {site, "", in.SHA256, input, "", back, "", ""},
		"another file":                         {site, in.SHA256, "", other, "", beside, "", ""},
		"the copy of the run's design input":   {site, in.SHA256, "", none, "", input, "", ""},
		"back to the start, since the landing": {site, in.SHA256, "", other, back, again, again, ""},
		"a leaf with no hash":                  {site, "", "", none, "", other, other, ""},
		"a leaf that is no website":            {tool, "", "", input, "", other, "", ""},
		"the copy, taken back":                 {site, in.SHA256, "", none, "", took, took, input},
		"the copy, and a landing since":        {site, in.SHA256, "", none, other, other, "", input},
		"the copy, and nothing since":          {site, in.SHA256, "", none, "", input, "", input},
	} {
		r := &Run{State: &State{DesignSHA256: c.run, Leaves: map[string]LeafRecord{"repos/web": {Base: c.base, Landed: c.landed, DesignCopied: c.copied, DesignSHA256: c.own}}},
			Setup: &Setup{Repos: map[string]tree.Node{"repos/web": n}}}
		if got, err := r.DesignMoved(ctx, c.rl, "repos/web", c.main); err != nil || got != c.want {
			t.Errorf("%s: DesignMoved() = %q, %v; want %q", name, got, err, c.want)
		}
	}
}
