package runcopy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

const runID = "20261225-120000-aaaaaa"

// made is Make of project in a work folder of the test's own, and the folder of the project's copy.
func made(t *testing.T, project, from string) (c *Copy, dir string) {
	t.Helper()
	work := t.TempDir()
	c, _, err := Make(t.Context(), Spec{Work: work, Run: runID, Project: project, From: from})
	if err != nil {
		t.Fatal(err)
	}
	return c, filepath.Join(Root(work, runID), c.Name)
}

// notMade fails the test unless Make refuses project with words, and makes no folder.
func notMade(t *testing.T, project string, words ...string) {
	t.Helper()
	work := t.TempDir()
	_, _, err := Make(t.Context(), Spec{Work: work, Run: runID, Project: project})
	refused(t, err, words...)
	if _, err := os.Lstat(Root(work, runID)); err == nil {
		t.Error("a refused copy left its folder")
	}
}

// files is every file and link below dir, by its path.
func files(t *testing.T, dir string) map[string]fs.FileInfo {
	t.Helper()
	out := map[string]fs.FileInfo{}
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		out[p], err = d.Info()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// holding is the files below dir that hold one of texts.
func holding(t *testing.T, dir string, texts ...string) []string {
	t.Helper()
	var out []string
	for p, info := range files(t, dir) {
		if !info.Mode().IsRegular() {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range texts {
			if bytes.Contains(b, []byte(text)) {
				out = append(out, p)
			}
		}
	}
	return out
}

// digest is a hash over the name, mode, time and bytes of every file below dir.
func digest(t *testing.T, dir string) string {
	t.Helper()
	all := files(t, dir)
	h := sha256.New()
	names := make([]string, 0, len(all))
	for p := range all {
		names = append(names, p)
	}
	slices.Sort(names)
	for _, p := range names {
		fmt.Fprintln(h, p, all[p].Mode(), all[p].ModTime().UnixNano())
		if all[p].Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			h.Write(b)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// whole fails the test unless the copy at dir shares nothing, and holds each repository clean, on main, at its commit
// and with every object that the commit needs.
func whole(t *testing.T, c *Copy, dir string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(filepath.Dir(dir), Making)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the copy holds the note of one that is not finished: %v", err)
	}
	for p, info := range files(t, filepath.Dir(dir)) {
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || info.Mode().IsRegular() && st.Nlink != 1 {
			t.Errorf("%s has more than one link", p)
		}
		if filepath.Base(p) == "alternates" || strings.Contains(p, "/.git/worktrees/") {
			t.Errorf("the copy holds %s", p)
		}
	}
	at := map[string]string{"": c.Start}
	for path, l := range c.Leaves {
		at[path] = l.Start
		if want, err := c.GitDirIn(dir, path); err != nil || run(t, filepath.Join(dir, path), "rev-parse", "--absolute-git-dir") != want {
			t.Errorf("the git folder of %s is not %s, %v", path, want, err)
		}
	}
	for path, commit := range at {
		repo := filepath.Join(dir, path)
		if branch, head := run(t, repo, "symbolic-ref", "HEAD"), run(t, repo, "rev-parse", "HEAD"); branch != "refs/heads/main" || head != commit {
			t.Errorf("%q is at %s on %s, want %s on main", path, head, branch, commit)
		}
		if branches := run(t, repo, "for-each-ref", "--format=%(refname)", "refs/heads"); branches != "refs/heads/main" {
			t.Errorf("%q has the branches %q, want main alone", path, branches)
		}
		if st := run(t, repo, "status", "--porcelain"); st != "" {
			t.Errorf("%q is not clean: %s", path, st)
		}
		run(t, repo, "fsck", "--connectivity-only")
		if out := run(t, repo, "count-objects"); !strings.HasPrefix(out, "0 objects") { // lookAtPart takes one for a person's
			t.Errorf("%q has an object that is in no pack: %s", path, out)
		}
	}
	if st := run(t, dir, "submodule", "status"); strings.ContainsAny(st, "+U") {
		t.Errorf("git submodule status: %s", st)
	}
}

// grown is a project whose repositories have three commits each, all at their remotes, with its leaves checked out.
func grown(t *testing.T, leaves ...string) string {
	t.Helper()
	dir := checkedOut(t, leaves...)
	for _, l := range leaves {
		leaf := filepath.Join(dir, l)
		run(t, leaf, "checkout", "-q", "main")
		commit(t, leaf, "one.txt", "1\n")
		commit(t, leaf, "two.txt", "2\n")
		run(t, leaf, "push", "-q", "origin", "main")
		run(t, dir, "add", "--", l)
	}
	commit(t, dir, "one.txt", "1\n")
	commit(t, dir, "two.txt", "2\n")
	run(t, dir, "push", "-q", "origin", "main")
	return dir
}

// moved puts the project at dir into a folder of that name.
func moved(t *testing.T, dir, name string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), name)
	if err := os.Rename(dir, to); err != nil {
		t.Fatal(err)
	}
	return to
}

func TestMakeSharesNothing(t *testing.T) {
	home(t)
	for name, source := range map[string]func(t *testing.T) string{
		"a plain clone": func(t *testing.T) string { return grown(t, "engine/a", "engine/b") },
		"a clone that borrows its objects": func(t *testing.T) string {
			dir := grown(t, "engine/a", "engine/b")
			for _, repo := range []string{dir, filepath.Join(dir, "engine", "a")} {
				gitDir := run(t, repo, "rev-parse", "--absolute-git-dir")
				put(t, filepath.Join(gitDir, "objects", "info", "alternates"), filepath.Join(run(t, repo, "config", "remote.origin.url"), "objects")+"\n")
				run(t, repo, "repack", "-q", "-a", "-d", "-l")
			}
			return dir
		},
		"a linked worktree": func(t *testing.T) string {
			dir := grown(t, "engine/a", "engine/b")
			linked := filepath.Join(t.TempDir(), "linked")
			run(t, dir, "worktree", "add", "-q", "--detach", linked)
			run(t, linked, "submodule", "update", "-q", "--init", "--", "engine/a") // engine/b is in the common git folder alone
			return linked
		},
		"a submodule of a company": func(t *testing.T) string {
			leaf := treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Leaf: true}
			root := treetest.Build(t, treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{
				"products/studio": {Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Children: map[string]treetest.Node{"engine/a": leaf, "engine/b": leaf}}}})
			root = moved(t, root, "Example Studio 100% real")
			run(t, root, "submodule", "update", "-q", "--init", "--recursive")
			return filepath.Join(root, "products", "studio")
		},
		"a folder with a space and an escape": func(t *testing.T) string { return moved(t, grown(t, "engine/a"), "a%20b c") },
		"a folder that a shell would read":    func(t *testing.T) string { return moved(t, grown(t, "engine/a"), "it's $(false) `false`; \"x\"") },
		"a folder with a percent and a space": func(t *testing.T) string { return moved(t, grown(t, "engine/a"), "Example Studio 100% real") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := source(t)
			c, copied := made(t, dir, "")
			whole(t, c, copied)
			for path, l := range c.Leaves {
				if l.GitDir == "" {
					t.Errorf("%s was cloned from its address, and not from the operator's repository", path)
				}
			}
			if exclude, err := os.ReadFile(filepath.Join(copied, ".git", "info", "exclude")); err != nil || !strings.Contains(string(exclude), "\n.factory/\n") {
				t.Errorf(".factory/ is not excluded: %q, %v", exclude, err)
			}
		})
	}
}

// A shallow repository gives a shallow copy, also when the commit to copy is on no branch: a clone that lacks the note of
// where the history ends is broken.
func TestMakeOfAShallowProject(t *testing.T) {
	home(t)
	full := grown(t, "engine/a")
	dir := filepath.Join(t.TempDir(), "shallow")
	run(t, "/", "clone", "-q", "--depth=1", "file://"+run(t, full, "config", "remote.origin.url"), dir)
	run(t, dir, "submodule", "update", "-q", "--init")
	leaf := filepath.Join(dir, "engine", "a")
	run(t, leaf, "fetch", "-q", "--depth=1", "file://"+run(t, leaf, "config", "remote.origin.url"), "main")
	for _, repo := range []string{dir, leaf} {
		head := run(t, repo, "rev-parse", "HEAD")
		run(t, repo, "checkout", "-q", "--orphan", "other")
		run(t, repo, "commit", "-q", "-m", "other")
		run(t, repo, "branch", "-q", "-D", "main")
		run(t, repo, "update-ref", "refs/remotes/origin/main", head)
	}
	c, copied := made(t, dir, "")
	whole(t, c, copied)
	for _, repo := range []string{copied, filepath.Join(copied, "engine", "a")} {
		if got := run(t, repo, "rev-parse", "--is-shallow-repository"); got != "true" {
			t.Errorf("%s is shallow: %s", repo, got)
		}
		if n := run(t, repo, "rev-list", "--count", "HEAD"); n != "1" {
			t.Errorf("%s has %s commits, want the one of its source", repo, n)
		}
	}
}

func TestTheNameOfACopy(t *testing.T) {
	home(t)
	for _, c := range []struct{ origin, project, want string }{
		{"https://host.example/studio/shop.git", "/x/dir", "shop"},
		{"git@host.example:shop.git", "/x/dir", "shop"},
		{"git@host.example:studio/shop", "/x/dir", "shop"},
		{"/srv/shop.git/", "/x/dir", "shop"},
		{"/srv/shop/.git", "/x/dir", "shop"},
		{"https://host.example/100%25 real.git", "/x/dir", "100_25 real"},
		{"https://host.example/a%b.git", "/x/dir", "a_b"},
		{"https://host.example/%.git", "/x/dir", "_"},
		{"", "/x/100% real", "100_ real"},
		{"https://host.example/a:b$c.git", "/x/dir", "a_b_c"},
		{"", "/x/a:b$c", "a_b_c"},
		{"https://host.example/..", "/x/dir", ""},
		{"/srv/copy.json", "/x/dir", ""},
		{"/srv/copy.json.git", "/x/dir", ""},
		{"", "/x/Copy.json", ""},
		{"/", "/x/dir", ""},
		{"/srv/-x.git", "/x/dir", ""},
	} {
		if got, err := copyName(c.origin, c.project); got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("copyName(%q, %q) = %q, %v; want %q", c.origin, c.project, got, err, c.want)
		}
	}

	// Two projects whose names become one, in one work folder.
	work := t.TempDir()
	for i, name := range []string{"100% real", "100_ real"} {
		dir := moved(t, treetest.Project(t), name)
		run(t, dir, "remote", "remove", "origin")
		id := fmt.Sprintf("20261225-12000%d-aaaaaa", i)
		if _, _, err := Make(t.Context(), Spec{Work: work, Run: id, Project: dir}); err != nil {
			t.Fatal(err)
		}
		if c := note(t, Root(work, id)); c.Name != "100_ real" || c.Project != dir {
			t.Errorf("copy.json has the name %q and the project %s, want 100_ real and %s", c.Name, c.Project, dir)
		}
	}
}

// note reads the copy.json of the run's folder root.
func note(t *testing.T, root string) Copy {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, File))
	if err != nil {
		t.Fatal(err)
	}
	var c Copy
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMakeOnlyReads(t *testing.T) {
	home(t)
	dir := grown(t, "engine/a", "engine/b")
	run(t, dir, "checkout", "-q", "-b", "wip")
	put(t, filepath.Join(dir, "notes.txt"), "mine\n")
	put(t, filepath.Join(dir, "engine", "b", "one.txt"), "changed\n")
	then := time.Now().Add(-time.Hour)
	for _, f := range []string{"one.txt", "engine/a/one.txt"} {
		if err := os.Chtimes(filepath.Join(dir, f), then, then); err != nil {
			t.Fatal(err)
		}
	}
	before := digest(t, dir)
	made(t, dir, "")
	if digest(t, dir) != before {
		t.Error("the operator's repositories changed")
	}
	run(t, dir, "status")
	if digest(t, dir) == before {
		t.Error("a plain git status changed nothing, so this test would not see one")
	}
}

func TestMakeLeaves(t *testing.T) {
	home(t)
	t.Run("a pin that only a remote-tracking ref holds", func(t *testing.T) {
		dir := grown(t, "engine/a")
		leaf := filepath.Join(dir, "engine", "a")
		pin := run(t, leaf, "rev-parse", "HEAD")
		run(t, leaf, "checkout", "-q", "-B", "main", "HEAD~2")
		run(t, leaf, "update-ref", "-d", "refs/remotes/origin/main")
		run(t, leaf, "update-ref", "refs/remotes/origin/side", pin)
		c, copied := made(t, dir, "")
		whole(t, c, copied)
		if c.Leaves["engine/a"].Start != pin {
			t.Errorf("the leaf starts at %s, want the pin %s", c.Leaves["engine/a"].Start, pin)
		}
	})
	t.Run("a pin that the repository lacks", func(t *testing.T) {
		dir := grown(t, "engine/a")
		gone := strings.Repeat("ab", 20)
		run(t, dir, "update-index", "--cacheinfo", "160000,"+gone+",engine/a")
		run(t, dir, "commit", "-q", "-m", "a pin that is nowhere")
		notMade(t, dir, "engine/a", gone, "run "+shell.Line("git", "-C", filepath.Join(dir, "engine/a"), "fetch"))
	})
	t.Run("a leaf that is not checked out", func(t *testing.T) {
		dir := grown(t, "engine/a", "engine/b")
		run(t, dir, "submodule", "deinit", "-q", "-f", "engine/b")
		if err := os.RemoveAll(filepath.Join(dir, ".git", "modules", "engine", "b")); err != nil {
			t.Fatal(err)
		}
		// Neither of these settings of .gitmodules keeps the leaf away, or cuts its history.
		run(t, dir, "config", "-f", ".gitmodules", "submodule.engine/b.update", "none")
		run(t, dir, "config", "-f", ".gitmodules", "submodule.engine/b.shallow", "true")
		run(t, dir, "commit", "-q", "-a", "-m", "settings")
		c, copied := made(t, dir, "")
		whole(t, c, copied)
		if got := c.Leaves["engine/b"].GitDir; got != "" {
			t.Errorf("git_dir = %q, want none", got)
		}
		if n := run(t, filepath.Join(copied, "engine", "b"), "rev-list", "--count", "HEAD"); n != "3" {
			t.Errorf("the leaf has %s commits, want 3", n)
		}
		address := run(t, dir, "config", "-f", ".gitmodules", "submodule.engine/b.url")
		run(t, address, "update-ref", "refs/heads/main", run(t, address, "commit-tree", "-m", "later", "-p", "main", "main^{tree}"))
		_, notes, err := Make(t.Context(), Spec{Work: t.TempDir(), Run: runID, Project: dir})
		if want := "engine/b: 1 commit on main that the pinned commit lacks: the run does not have them"; err != nil || !slices.Contains(notes, want) {
			t.Errorf("the notes are %q, %v; want %q among them", notes, err, want)
		}
		if err := os.Rename(address, address+".gone"); err != nil {
			t.Fatal(err)
		}
		notMade(t, dir, "engine/b", "run "+shell.Line("git", "-C", dir, "submodule", "update", "--init", "--", "engine/b"))
	})
	t.Run("a leaf that is a clone of its own", func(t *testing.T) {
		dir := grown(t, "engine/a")
		leaf := filepath.Join(dir, "engine", "a")
		own := filepath.Join(leaf, ".git")
		run(t, leaf, "config", "--unset", "core.worktree")
		if err := os.Remove(own); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(dir, ".git", "modules", "engine", "a"), own); err != nil {
			t.Fatal(err)
		}
		c, copied := made(t, dir, "")
		whole(t, c, copied)
		if got := c.Leaves["engine/a"].GitDir; got != own {
			t.Errorf("git_dir = %s, want %s", got, own)
		}
	})
	// A leaf's git folder names its working tree, which need not be there: git must not go into it to read the objects.
	t.Run("a leaf whose folder is gone", func(t *testing.T) {
		dir := grown(t, "engine/a", "engine/b")
		if err := os.RemoveAll(filepath.Join(dir, "engine", "a")); err != nil {
			t.Fatal(err)
		}
		c, copied := made(t, dir, "")
		whole(t, c, copied)
	})
	t.Run("a leaf that the checked out branch lacks", func(t *testing.T) {
		dir := grown(t, "engine/a", "engine/b")

		run(t, dir, "checkout", "-q", "-b", "old")
		run(t, dir, "rm", "-q", "-r", "engine/a")
		run(t, dir, "commit", "-q", "-m", "no leaf")
		linked := filepath.Join(t.TempDir(), "linked")
		run(t, dir, "worktree", "add", "-q", linked, "main")
		for _, project := range []string{dir, linked} {
			c, copied := made(t, project, "")
			whole(t, c, copied)
			if c.Leaves["engine/a"].GitDir == "" {
				t.Error("the leaf was cloned from its address")
			}
			if notes, err := Notes(t.Context(), project, ""); err != nil || slices.ContainsFunc(notes, func(n string) bool { return !strings.HasPrefix(n, "the project: you are on old") }) {
				t.Errorf("Notes() = %q, %v; want none of leaves that are not in this working tree", notes, err)
			}
		}
	})
	t.Run("a git folder that leads to another", func(t *testing.T) {
		dir := grown(t, "engine/a", "engine/b")
		modules := filepath.Join(dir, ".git", "modules", "engine")
		put(t, filepath.Join(modules, "a", "commondir"), filepath.Join(modules, "b")+"\n")
		notMade(t, dir, "the leaf engine/a", filepath.Join(modules, "a"), "commondir")
	})
	t.Run("a submodule that is no child", func(t *testing.T) {
		dir := treetest.Build(t, treetest.Node{Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Plain: []string{"assets"},
			Children: map[string]treetest.Node{"engine/a": {Owner: "example-studio", Visibility: gungnir.VisibilityPrivate, Leaf: true}}})
		run(t, dir, "submodule", "update", "-q", "--init")
		c, copied := made(t, dir, "")
		if _, err := os.Lstat(filepath.Join(copied, ".git", "modules", "assets")); err == nil || len(c.Leaves) != 1 {
			t.Errorf("assets was copied; the leaves are %v", c.Leaves)
		}
	})
	t.Run("a branch below main", func(t *testing.T) {
		dir := grown(t, "engine/a")
		run(t, dir, "branch", "-m", "main", "trunk")
		run(t, dir, "remote", "remove", "origin")
		run(t, dir, "checkout", "-q", "-b", "main/wip")
		c, copied := made(t, dir, "trunk")
		whole(t, c, copied)
	})
	t.Run("a start that no branch and no tag holds", func(t *testing.T) {
		dir := grown(t, "engine/a")
		loose := run(t, dir, "commit-tree", "-m", "loose", "-p", "HEAD", "HEAD^{tree}")
		c, copied := made(t, dir, loose)
		whole(t, c, copied)
		if c.Start != loose || c.Branch != "" {
			t.Errorf("start %s on %q, want %s on none", c.Start, c.Branch, loose)
		}
	})
}

func TestTheNoteOfACopy(t *testing.T) {
	home(t)
	dir := grown(t, "engine/a")
	leaf := filepath.Join(dir, "engine", "a")
	first := run(t, dir, "rev-parse", "HEAD~2")
	head := run(t, dir, "rev-parse", "HEAD")
	run(t, dir, "tag", "-a", "-m", "first", "v1", first)
	run(t, dir, "tag", "same", head)
	run(t, dir, "tag", "a-file", "HEAD:umbrella.yaml")
	side := run(t, dir, "commit-tree", "-m", "side", "-p", "HEAD", "HEAD^{tree}")
	run(t, dir, "branch", "side", side)
	pin := run(t, leaf, "rev-parse", "HEAD")

	c, copied := made(t, dir, "")
	tips := []string{first, head, side}
	slices.Sort(tips)
	want := Copy{Version: 1, Run: runID, Project: dir, GitDir: filepath.Join(dir, ".git"), Start: head, Tips: tips, Branch: "main", Name: "root",
		Leaves: map[string]Leaf{"engine/a": {Name: "engine/a", Start: pin, Tips: []string{pin}, GitDir: filepath.Join(dir, ".git", "modules", "engine", "a")}}}
	for _, got := range []Copy{*c, note(t, filepath.Dir(copied))} {
		if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
			t.Errorf("the note is\n%+v\nwant\n%+v", got, want)
		}
	}
}

func TestMakeAddresses(t *testing.T) {
	h := home(t)
	for raw, want := range map[string]string{
		"https://user:word@host.example/p.git":    "https://host.example/p.git",
		"https://word@host.example/p.git":         "https://host.example/p.git",
		"https://user:wo@word@host.example/p.git": "https://host.example/p.git",
		"https://host.example/p.git":              "https://host.example/p.git",
		"https://host.example/a@b/p.git":          "https://host.example/a@b/p.git",
		"ssh://git:word@host.example/p.git":       "ssh://git@host.example/p.git",
		"ssh://:word@host.example/p.git":          "ssh://host.example/p.git",
		"ssh://git%3Aword@host.example/p.git":     "",
		"git@host.example:p.git":                  "git@host.example:p.git",
		"/srv/p.git":                              "/srv/p.git",
		"codecommit::eu-west-1://word@p":          "",
		"HTTPS://word@host.example/p.git":         "",
		"":                                        "",
	} {
		if got := Address(raw); got != want {
			t.Errorf("Address(%q) = %q, want %q", raw, got, want)
		}
	}

	origin := func(t *testing.T, repo string) string {
		t.Helper()
		out, _ := ask(t.Context(), filepath.Join(repo, ".git"), "remote", "get-url", "origin")
		return out
	}
	for name, c := range map[string]struct{ project, leaf, module, wantProject, wantLeaf, wantModule, wantName string }{
		"over https": {"https://user:word@host.example/p.git", "https://word@host.example/a.git", "https://user:word@host.example/m.git",
			"https://host.example/p.git", "https://host.example/a.git", "https://host.example/m.git", "p"},
		"over ssh": {"ssh://git:word@host.example/p.git", "git@host.example:a.git", "ssh://git:word@host.example/m.git",
			"ssh://git@host.example/p.git", "git@host.example:a.git", "ssh://git@host.example/m.git", "p"},
		"relative": {"https://word@host.example/x/p.git", "", "../m.git", "https://host.example/x/p.git", "", "https://host.example/x/m.git", "p"},
		"no form":  {"codecommit::eu-west-1://word@p", "codecommit::eu-west-1://word@a", "codecommit::eu-west-1://word@m", "", "", "", "l0"},
		"none":     {"", "", "https://host.example/m.git", "", "", "https://host.example/m.git", "l0"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := grown(t, "engine/a")
			run(t, dir, "config", "-f", ".gitmodules", "submodule.engine/a.url", c.module)
			run(t, dir, "commit", "-q", "-a", "-m", "an address")
			gitDirs := []string{filepath.Join(dir, ".git"), filepath.Join(dir, ".git", "modules", "engine", "a")}
			for i, address := range []string{c.project, c.leaf} {
				if address == "" {
					run(t, gitDirs[i], "config", "--remove-section", "remote.origin")
				} else {
					run(t, gitDirs[i], "config", "remote.origin.url", address)
				}
			}
			before := digest(t, dir)
			_, copied := made(t, dir, "main")
			if got := origin(t, copied); got != c.wantProject || filepath.Base(copied) != c.wantName {
				t.Errorf("the project's origin is %q in %s, want %q in %s", got, filepath.Base(copied), c.wantProject, c.wantName)
			}
			out, _ := ask(t.Context(), filepath.Join(copied, ".git", "modules", "engine", "a"), "remote", "get-url", "origin")
			if out != c.wantLeaf {
				t.Errorf("the leaf's origin is %q, want %q", out, c.wantLeaf)
			}
			if got, _ := ask(t.Context(), filepath.Join(copied, ".git"), "config", "submodule.engine/a.url"); got != c.wantModule {
				t.Errorf("the submodule's address is %q, want %q", got, c.wantModule)
			}
			if found := holding(t, filepath.Join(copied, ".git"), "word"); len(found) > 0 {
				t.Errorf("%q hold the secret", found)
			}
			if digest(t, dir) != before {
				t.Error("the operator's repositories changed")
			}
		})
	}

	// without is a project whose leaf engine/a is not checked out and has the address module.
	without := func(t *testing.T, module string) (dir, leafRemote string) {
		dir = grown(t, "engine/a")
		leafRemote = run(t, dir, "config", "-f", ".gitmodules", "submodule.engine/a.url")
		run(t, dir, "submodule", "deinit", "-q", "-f", "--all")
		if err := os.RemoveAll(filepath.Join(dir, ".git", "modules")); err != nil {
			t.Fatal(err)
		}
		run(t, dir, "config", "-f", ".gitmodules", "submodule.engine/a.url", strings.ReplaceAll(module, "REMOTE", leafRemote))
		run(t, dir, "commit", "-q", "-a", "-m", "an address")
		return dir, leafRemote
	}
	t.Run("a leaf that is not checked out", func(t *testing.T) {
		for _, c := range []struct{ origin, module, word string }{
			{"", "ext::sh -c word", "remote helper"},
			{"", "http://user:word@host.example/a.git", "not https, ssh or a local path"},
			{"", "-word", "starts with -"},
			{"", "https://user:word@host.example/a.git", "a password or a token"},
			{"", "https://word@host.example/a.git", "a password or a token"},
			{"", "ssh://git:word@host.example/a.git", "a password or a token"},
			{"", "ssh://git%3Aword@host.example/a.git", "a password or a token"},
			{"", "ssh://-oProxyCommand=word/a.git", "a user or host there starts with -"},
			{"", "git@-oProxyCommand=word:a.git", "a user or host there starts with -"},
			{"https://word@host.example/x/p.git", "../a.git", "the project's origin, which its address in .gitmodules is relative to, holds a password or a token"},
			{"codecommit::eu-west-1://word@p", "../a.git", "remote helper"},
		} {
			dir, _ := without(t, c.module)
			if c.origin != "" {
				run(t, dir, "config", "remote.origin.url", c.origin)
			}
			words := []string{"the leaf engine/a", c.word}
			if strings.Contains(c.word, "password") {
				words = append(words, "run "+shell.Line("git", "-C", dir, "submodule", "update", "--init", "--", "engine/a"))
			}
			notMade(t, dir, words...)
			if _, _, err := Make(t.Context(), Spec{Work: t.TempDir(), Run: runID, Project: dir}); err != nil && strings.Contains(strings.ReplaceAll(err.Error(), "password", ""), "word") {
				t.Errorf("the refusal %q repeats the address", err)
			}
		}
	})

	// An ssh of the test's own notes how it was called, and runs the command here.
	log := filepath.Join(h, "ssh.log")
	t.Setenv("PATH", filepath.Join(h, "bin")+":"+os.Getenv("PATH"))
	t.Run("an ssh that fails", func(t *testing.T) {
		put(t, filepath.Join(h, "bin", "ssh"), "#!/bin/sh\nexit 255\n")
		dir, _ := without(t, "git@host.example:a.git")
		notMade(t, dir, "the leaf engine/a", "a key with a passphrase needs an agent", "run "+shell.Line("git", "-C", dir, "submodule", "update", "--init", "--", "engine/a"))
	})
	put(t, filepath.Join(h, "bin", "ssh"), "#!/bin/sh\necho \"$@\" >>'"+log+"'\nfor last; do :; done\nexec sh -c \"$last\"\n")
	for name, module := range map[string]string{"with a user over ssh": "ssh://git@host.example" + "REMOTE", "relative to an origin": "../root-a.git"} {
		t.Run(name, func(t *testing.T) {
			_ = os.Remove(log)
			dir, remote := without(t, module)
			run(t, dir, "config", "remote.origin.url", "ssh://git@host.example"+filepath.Join(filepath.Dir(remote), "root.git"))
			c, copied := made(t, dir, "")
			whole(t, c, copied)
			if b, err := os.ReadFile(log); err != nil || !strings.Contains(string(b), "git@host.example") || strings.Contains(string(b), "GIT_WORK_TREE") {
				t.Errorf("ssh was called with %q, %v; want the user, and git's own command", b, err)
			}
			for repo, key := range map[string]string{".git/modules/engine/a": "remote.origin.url", ".git": "submodule.engine/a.url"} {
				if got, _ := ask(t.Context(), filepath.Join(copied, repo), "config", key); got != "ssh://git@host.example"+remote {
					t.Errorf("%s of %s is %q", key, repo, got)
				}
			}
		})
	}
	t.Run("relative with no origin", func(t *testing.T) {
		dir, remote := without(t, "../beside.git")
		run(t, dir, "remote", "remove", "origin")
		if err := os.Symlink(remote, filepath.Join(filepath.Dir(dir), "beside.git")); err != nil {
			t.Fatal(err)
		}
		c, copied := made(t, dir, "")
		whole(t, c, copied)
	})
}

func TestMakeHoldsNoPathOfTheOperator(t *testing.T) {
	home(t)
	dir := moved(t, grown(t, "engine/a"), "a%20b c")
	leaf := filepath.Join(dir, "engine", "a")
	run(t, leaf, "config", "remote.origin.url", "https://host.example/a.git")
	run(t, dir, "config", "remote.origin.url", "https://host.example/p.git")
	run(t, dir, "config", "-f", ".gitmodules", "submodule.engine/a.url", "../a.git")
	run(t, dir, "commit", "-q", "-a", "-m", "an address")
	// Both commits have to be fetched by their id.
	pin := run(t, leaf, "rev-parse", "HEAD")
	run(t, leaf, "checkout", "-q", "-B", "main", "HEAD~2")
	run(t, leaf, "update-ref", "refs/remotes/origin/main", pin)
	loose := run(t, dir, "commit-tree", "-m", "loose", "-p", "HEAD", "HEAD^{tree}")

	paths := []string{dir, (&url.URL{Path: dir}).EscapedPath(), filepath.Dir(dir)}
	c, copied := made(t, dir, loose)
	whole(t, c, copied)
	if found := holding(t, filepath.Join(copied, ".git"), paths...); len(found) > 0 {
		t.Errorf("%q hold a path of the operator", found)
	}
	plain := filepath.Join(t.TempDir(), "plain")
	run(t, "/", "clone", "-q", dir, plain)
	if len(holding(t, filepath.Join(plain, ".git"), paths...)) == 0 {
		t.Error("a plain clone holds no path of the operator, so this test would not see one")
	}
	for _, repo := range []string{copied, filepath.Join(copied, "engine", "a")} {
		commit(t, repo, "later.txt", "later\n")
		if log := run(t, repo, "reflog", "show", "main"); !strings.Contains(log, "change later.txt") {
			t.Errorf("a later commit is not logged: %q", log)
		}
	}
}

func TestMakeLeavesNothingBehind(t *testing.T) {
	h := home(t)
	t.Run("a failure in the third leaf", func(t *testing.T) {
		dir := checkedOut(t, "engine/a", "engine/b", "engine/c")
		if err := os.RemoveAll(filepath.Join(dir, ".git", "modules", "engine", "c")); err != nil {
			t.Fatal(err)
		}
		address := run(t, dir, "config", "-f", ".gitmodules", "submodule.engine/c.url")
		if err := os.RemoveAll(address); err != nil {
			t.Fatal(err)
		}
		notMade(t, dir, "engine/c")
	})
	t.Run("a context that ends", func(t *testing.T) {
		dir := grown(t, "engine/a")
		run(t, dir, "config", "-f", ".gitmodules", "submodule.engine/a.url", "ssh://git@host.example/a.git")
		run(t, dir, "commit", "-q", "-a", "-m", "an address")
		if err := os.RemoveAll(filepath.Join(dir, ".git", "modules")); err != nil {
			t.Fatal(err)
		}
		work, ctx := t.TempDir(), t.Context()
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		began := filepath.Join(h, "began") // a pipe: the test waits for the ssh of the last clone
		if err := syscall.Mkfifo(began, 0o600); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(h, "bin", "ssh"), "#!/bin/sh\necho $$ >'"+began+"'\nexec sleep 30\n") // it does not see that git is gone
		t.Setenv("PATH", filepath.Join(h, "bin")+":"+os.Getenv("PATH"))
		var there bool
		var ssh int
		var ended time.Time
		go func() {
			b, _ := os.ReadFile(began)
			_, _ = fmt.Sscan(string(b), &ssh)
			_, err := os.Stat(Root(work, runID))
			there = err == nil
			ended = time.Now()
			cancel()
		}()
		_, _, err := Make(ctx, Spec{Work: work, Run: runID, Project: dir})
		refused(t, err, context.Canceled.Error())
		if _, err := os.Lstat(Root(work, runID)); err == nil || !there {
			t.Errorf("the copy was begun: %v; its folder is left: %v", there, err == nil)
		}
		if took := time.Since(ended); took > 10*time.Second {
			t.Errorf("Make went on for %s", took)
		}
		// A killed process may stay a zombie: PID 1 of CI's container reaps no orphan.
		alive := func() bool {
			b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", ssh))
			return err == nil && !strings.Contains(string(b), ") Z ")
		}
		for end := time.Now().Add(5 * time.Second); alive(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				_ = syscall.Kill(ssh, syscall.SIGKILL)
				t.Fatalf("the ssh that git started, %d, goes on", ssh)
			}
		}
	})
	t.Run("a folder that is there", func(t *testing.T) {
		dir, work := checkedOut(t, "engine/a"), t.TempDir()
		put(t, filepath.Join(Root(work, runID), "mine.txt"), "mine\n")
		before := digest(t, work)
		_, _, err := Make(t.Context(), Spec{Work: work, Run: runID, Project: dir})
		refused(t, err, Root(work, runID))
		if digest(t, work) != before {
			t.Error("the folder was touched")
		}
	})
	t.Run("a work folder inside the project", func(t *testing.T) {
		dir, outside := checkedOut(t, "engine/a"), t.TempDir()
		link := filepath.Join(outside, "link")
		if err := os.Symlink(filepath.Join(dir, "engine"), link); err != nil {
			t.Fatal(err)
		}
		linked := filepath.Join(outside, "linked")
		run(t, dir, "worktree", "add", "-q", "--detach", linked)
		led := filepath.Join(outside, "led") // a work folder whose runs are in the project
		if err := os.MkdirAll(led, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(dir, "engine"), filepath.Join(led, "runs")); err != nil {
			t.Fatal(err)
		}
		project := filepath.Join(outside, "project")
		if err := os.Symlink(dir, project); err != nil {
			t.Fatal(err)
		}
		for _, at := range []struct{ project, work string }{{dir, dir}, {project, filepath.Join(dir, "work")}, {dir, filepath.Join(dir, "engine", "a", "work")}, {dir, filepath.Join(link, "none", "work")},
			{linked, filepath.Join(dir, ".git", "work")}, {dir, led}, {linked, filepath.Join(dir, "none", "work")},
			{linked, filepath.Join(dir, "engine", "a", "work")}, {dir, filepath.Join(linked, "work")}} {
			_, _, err := Make(t.Context(), Spec{Work: at.work, Run: runID, Project: at.project})
			refused(t, err, at.work, "inside the project")
			if _, err := os.Lstat(Root(at.work, runID)); err == nil {
				t.Errorf("a folder was made in %s", at.work)
			}
		}
		if _, _, err := Make(t.Context(), Spec{Work: dir + "-work", Run: runID, Project: dir}); err != nil {
			t.Errorf("a work folder beside the project is refused: %v", err)
		}
	})
	t.Run("a run id that is a path", func(t *testing.T) {
		dir := checkedOut(t)
		for _, id := range []string{"", "..", "a/b", "-x"} {
			_, _, err := Make(t.Context(), Spec{Work: t.TempDir(), Run: id, Project: dir})
			refused(t, err, "no run id")
		}
	})
}

func TestMakeRefusesAHostileName(t *testing.T) {
	home(t)
	module := func(name, path string) string {
		return fmt.Sprintf("[submodule %q]\n\tpath = %s\n\turl = https://host.example/x.git\n", name, path)
	}
	for _, name := range []string{"../../x", "a/../b", ".git", "a/.Git", "-x"} {
		t.Run("a submodule named "+name, func(t *testing.T) {
			dir := checkedOut(t, "engine/a")
			commit(t, dir, ".gitmodules", module(name, "engine/a"))
			notMade(t, dir, fmt.Sprintf("%q", name))
		})
	}
	t.Run("one name inside another", func(t *testing.T) {
		dir := checkedOut(t, "engine/a", "engine/b")
		commit(t, dir, ".gitmodules", module("x", "engine/a")+module("x/hooks", "engine/b"))
		notMade(t, dir, `"x/hooks"`, `"x"`)
	})
	t.Run("two names for one path", func(t *testing.T) {
		dir := checkedOut(t, "engine/a")
		commit(t, dir, ".gitmodules", module("x", "engine/a")+module("y", "engine/a"))
		notMade(t, dir, `"x"`, `"y"`, "engine/a")
	})
	t.Run("a command in .gitmodules", func(t *testing.T) {
		dir := checkedOut(t, "engine/a")
		commit(t, dir, ".gitmodules", module("engine/a", "engine/a")+"\tupdate = !touch mark\n")
		notMade(t, dir, "the leaf engine/a", "update", "a command")
	})
	t.Run("a submodule with no address", func(t *testing.T) {
		dir := checkedOut(t, "engine/a")
		commit(t, dir, ".gitmodules", "[submodule \"engine/a\"]\n\tpath = engine/a\n")
		notMade(t, dir, "the leaf engine/a", "no address")
	})
	t.Run("a child outside the project", func(t *testing.T) {
		dir := checkedOut(t, "engine/a")
		b, err := os.ReadFile(filepath.Join(dir, schema.UmbrellaFile))
		if err != nil {
			t.Fatal(err)
		}
		commit(t, dir, schema.UmbrellaFile, strings.ReplaceAll(string(b), "engine/a", "../x"))
		notMade(t, dir, "../x")
	})
	t.Run("an origin", func(t *testing.T) {
		dir := checkedOut(t, "engine/a")
		for origin, name := range map[string]string{"https://host.example/..": `".."`, "https://host.example/copy.json": `"copy.json"`} {
			run(t, dir, "config", "remote.origin.url", origin)
			notMade(t, dir, name)
		}
	})
	t.Run("a link in place of a git folder", func(t *testing.T) {
		dir := checkedOut(t, "engine/a")
		folder := filepath.Join(dir, ".git", "modules", "engine")
		if err := os.Rename(folder, folder+".moved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(folder+".moved", folder); err != nil {
			t.Fatal(err)
		}
		notMade(t, dir, "engine/a", folder)
	})
}

// What a session can write in a leaf of the operator, and more, starts no program and leads to no other repository.
func TestMakeIgnoresAHostileLeaf(t *testing.T) {
	h := home(t)
	dir := grown(t, "engine/a")
	leaf := filepath.Join(dir, "engine", "a")
	pin := run(t, leaf, "rev-parse", "HEAD")
	real := filepath.Join(dir, ".git", "modules", "engine", "a")
	mark := filepath.Join(h, "mark")
	program := filepath.Join(h, "hooks", "program")
	put(t, program, "#!/bin/sh\necho \"$0\" >>'"+mark+"'\n")
	for _, hook := range []string{"post-checkout", "reference-transaction", "post-index-change", "pre-auto-gc"} {
		put(t, filepath.Join(h, "hooks", hook), "#!/bin/sh\necho \"$0\" >>'"+mark+"'\n")
	}
	planted := filepath.Join(h, "planted")
	run(t, "/", "clone", "-q", "--bare", real, planted)
	other := run(t, planted, "commit-tree", "-m", "planted", "HEAD^{tree}")
	run(t, planted, "update-ref", "refs/heads/main", other)
	run(t, planted, "config", "core.bare", "false")
	for _, config := range []string{filepath.Join(planted, "config"), filepath.Join(real, "config")} {
		for key, value := range map[string]string{
			"core.fsmonitor": program, "core.sshCommand": program, "core.hooksPath": filepath.Join(h, "hooks"),
			"credential.helper": program, "uploadpack.packObjectsHook": program, "filter.x.clean": program, "filter.x.smudge": program,
			"url.https://other.example/.insteadOf": "/",
		} {
			run(t, "/", "config", "--file", config, key, value)
		}
	}
	put(t, filepath.Join(leaf, ".git"), "gitdir: "+planted+"\n")
	put(t, filepath.Join(leaf, ".gitattributes"), "* filter=x\n")

	c, copied := made(t, dir, "")
	whole(t, c, copied)
	if c.Leaves["engine/a"].Start != pin {
		t.Errorf("the leaf is at %s, want %s", c.Leaves["engine/a"].Start, pin)
	}
	if b, err := os.ReadFile(mark); err == nil {
		t.Errorf("a program ran: %s", b)
	}
	cmd := exec.Command("git", "status")
	cmd.Dir = leaf
	_ = cmd.Run()
	if _, err := os.Stat(mark); err != nil {
		t.Errorf("a plain git status leaves no mark, so the plant does not work: %v", err)
	}
}

// The records of a run would lie where the start commit says, and not in the copy.
func TestMakeRefusesAFactoryFolderThatLeadsAway(t *testing.T) {
	home(t)
	link := func(at string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, at)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("engine/a", filepath.Join(dir, at)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		plant func(*testing.T, string)
		at    string
	}{
		"a link in capitals":   {link(".Factory"), ".Factory"},
		"a file for the runs":  {func(t *testing.T, dir string) { t.Helper(); put(t, filepath.Join(dir, ".factory", "runs"), "x\n") }, ".factory/runs"},
		"a file for the locks": {func(t *testing.T, dir string) { t.Helper(); put(t, filepath.Join(dir, ".factory", "Locks"), "x\n") }, ".factory/Locks"},
		"a link":               {link(".factory"), ".factory"},
		"a link in it":         {link(".factory/runs"), ".factory/runs"},
		"one lower":            {link(".factory/locks/a b"), ".factory/locks/a b"},
		"a file":               {func(t *testing.T, dir string) { t.Helper(); put(t, filepath.Join(dir, ".factory"), "x\n") }, ".factory"},
		"a repository": {func(t *testing.T, dir string) {
			t.Helper()
			run(t, dir, "clone", "-q", filepath.Join(dir, "engine", "a"), filepath.Join(dir, ".factory"))
		}, ".factory"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := checkedOut(t, "engine/a")
			c.plant(t, dir)
			run(t, dir, "add", "-f", "--", strings.Split(c.at, "/")[0])
			run(t, dir, "commit", "-q", "-m", "plant")
			way := "(git rm " + shell.Line(c.at) + ")" // it goes from the disk too, where the next run would follow it
			if name == "a repository" {
				way = "(git rm --cached .factory)"
			}
			notMade(t, dir, run(t, dir, "rev-parse", "HEAD"), c.at, way)
		})
	}
	t.Run("a folder with a file is none", func(t *testing.T) {
		dir := checkedOut(t, "engine/a")
		put(t, filepath.Join(dir, ".factory", "notes", "a.md"), "x\n")
		run(t, dir, "add", "-f", "--", ".factory")
		run(t, dir, "commit", "-q", "-m", "plant")
		made(t, dir, "")
	})
}

func TestMakeRefusesAPartialClone(t *testing.T) {
	home(t)
	for _, path := range []string{".", "engine/a"} {
		for name, c := range map[string]struct {
			args  []string
			words []string
		}{
			"a promisor remote":  {[]string{"config", "remote.origin.promisor", "true"}, []string{"partial clone", "full clone"}},
			"a partial clone":    {[]string{"config", "extensions.partialClone", "origin"}, []string{"partial clone", "full clone"}},
			"a branch named ygg": {[]string{"branch", "ygg"}, []string{" branch -m ygg '<another name>'"}},
		} {
			t.Run(name+" in "+path, func(t *testing.T) {
				dir := checkedOut(t, "engine/a")
				repo := filepath.Join(dir, path)
				gitDir := run(t, repo, "rev-parse", "--absolute-git-dir")
				run(t, repo, c.args...)
				notMade(t, dir, append(c.words, gitDir)...)
			})
		}
	}
}

// What a run in a copy needs of git at its end is asked at its start, before anything is spent.
func TestMakeRefusesAnOldGit(t *testing.T) {
	project := treetest.Project(t, "engine/a")
	path := os.Getenv("PATH")
	for version, old := range map[string]bool{"2.37.7": true, "2.38.0": false} {
		t.Run(version, func(t *testing.T) {
			bin := t.TempDir()
			script := "#!/bin/sh\nfor a; do [ \"$a\" = version ] && { echo 'git version " + version + "'; exit 0; }; done\nPATH=${PATH#*:}\nexec git \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+path)
			if old {
				notMade(t, project, "cannot work in a copy", version, "2.38 or later")
			} else {
				made(t, project, "")
			}
		})
	}
}

// A project in the project is in the copy, and a run can still start in the inner one alone.
func TestACopyOfAProjectAndOfTheOneInIt(t *testing.T) {
	home(t)
	dir, sub := treetest.SubProject(t, "engine/a")
	_, copied := made(t, dir, "")
	if _, err := os.Stat(filepath.Join(copied, "projects", "sub", "umbrella.yaml")); err != nil {
		t.Errorf("the copy of the outer project does not hold the inner one: %v", err)
	}
	if _, err := Notes(t.Context(), dir, ""); err != nil {
		t.Error(err)
	}
	if _, copied = made(t, sub, ""); filepath.Base(copied) != "root-sub" {
		t.Errorf("the copy of the inner project is %s", copied)
	}
}
