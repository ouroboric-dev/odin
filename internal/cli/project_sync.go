package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
	projects "github.com/ouroboric-dev/odin/internal/project"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// leafRef is one leaf of a project: a submodule of the project or of another leaf.
type leafRef struct {
	Parent string // the folder of the repository whose .gitmodules names the leaf
	Rel    string // the leaf's path from that repository
	Path   string // the leaf's path from the project folder, as printed
	Dir    string // the leaf's folder
}

// leavesOf lists the submodules of the repository at dir, from its .gitmodules. A repository without
// .gitmodules has none.
func leavesOf(ctx context.Context, dir string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(dir, ".gitmodules")); err != nil {
		return nil, nil
	}
	out, err := git.Output(ctx, dir, "config", "-f", ".gitmodules", "-z", "--get-regexp", `^submodule\..*\.path$`)
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 { // no such key: no leaves
			return nil, nil
		}
		return nil, err
	}
	var paths []string
	for _, rec := range strings.Split(string(out), "\x00") {
		if _, val, ok := strings.Cut(rec, "\n"); ok && val != "" {
			paths = append(paths, val)
		}
	}
	return paths, nil
}

// walkLeaves visits the leaves of the project at dir, depth first: a leaf, then its own leaves, down to depth
// levels (0 is no limit). visit runs before the leaf's own leaves are read, so it may check the leaf out.
// prefix is the path of dir from the project folder, empty for the project itself.
func walkLeaves(ctx context.Context, dir, prefix string, depth int, visit func(leafRef)) error {
	paths, err := leavesOf(ctx, dir)
	if err != nil {
		return err
	}
	for _, p := range paths {
		l := leafRef{Parent: dir, Rel: p, Path: filepath.ToSlash(filepath.Join(prefix, p)), Dir: filepath.Join(dir, p)}
		if !filepath.IsLocal(p) {
			l.Dir = ""
			visit(l)
			continue
		}
		visit(l)
		if depth == 1 {
			continue
		}
		if fi, err := os.Lstat(l.Dir); err != nil || !fi.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(l.Dir, ".git")); err != nil {
			continue
		}
		if err := walkLeaves(ctx, l.Dir, l.Path, max(depth-1, 0), visit); err != nil {
			return err
		}
	}
	return nil
}

// projectLeaves lists the leaves under dir that are checked out, depth first, down to depth levels (0 is no limit).
func projectLeaves(ctx context.Context, dir string, depth int) ([]leafRef, error) {
	var out []leafRef
	err := walkLeaves(ctx, dir, "", depth, func(l leafRef) { out = append(out, l) })
	return out, err
}

type syncTally struct{ updated, already, skipped int }

func (c *command) projectSync(args []string) int {
	var depth int
	f, _, ok := c.parse("project sync", args, 0, func(fs *flag.FlagSet, f *flags) {
		fs.Lookup("project").Usage = "acts on the tree --project names (default the project the current folder is in) and on nothing outside it"
		fs.IntVar(&depth, "depth", 0, "sync the leaves this many levels down (default to the bottom)")
		fs.BoolVar(&f.dryRun, "dry-run", false, "fetch and print what would change, and move no checkout")
	})
	if !ok {
		return ExitRefused
	}
	if f.set["depth"] && depth < 1 {
		return c.refuse(errors.New("--depth must be 1 or more"))
	}
	dir := f.project
	if !f.set["project"] {
		var err error
		if dir, err = projects.Find("."); err != nil {
			return c.refuse(fmt.Errorf("%w; give --project", err))
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return c.refuse(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return c.refuse(fmt.Errorf("%s is not a git repository", dir))
	}
	var t syncTally
	err = walkLeaves(c.ctx, dir, "", depth, func(l leafRef) { c.syncLeaf(l, f.dryRun, &t) })
	if err != nil {
		return c.refuse(err)
	}
	shell.Tell(c.out, "sync: %d updated, %d already at origin/main, %d skipped\n", t.updated, t.already, t.skipped)
	if t.skipped > 0 {
		return ExitFailed
	}
	return 0
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// syncLeaf brings one leaf to origin/main by a fast-forward alone, or says why it leaves it as it is.
func (c *command) syncLeaf(l leafRef, dry bool, t *syncTally) {
	name := shown(l.Path)
	skip := func(format string, a ...any) {
		t.skipped++
		shell.Tell(c.out, "SKIPPED %s: %s\n", name, shown(fmt.Sprintf(format, a...)))
	}
	if l.Dir == "" {
		skip("path leaves the project")
		return
	}
	if fi, err := os.Lstat(l.Dir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		skip("path is a symbolic link")
		return
	}
	ctx := c.ctx
	if _, err := os.Stat(filepath.Join(l.Dir, ".git")); err != nil {
		if dry {
			shell.Tell(c.out, "would initialise %s and sync it\n", name)
			t.updated++
			return
		}
		if _, err := git.Run(ctx, l.Parent, "submodule", "update", "--init", "--", l.Rel); err != nil {
			skip("cannot initialise")
			return
		}
	}
	if _, err := git.Run(ctx, l.Dir, "fetch", "origin", "main"); err != nil {
		skip("cannot fetch origin main")
		return
	}
	target, err := git.Run(ctx, l.Dir, "rev-parse", "--verify", "-q", "refs/remotes/origin/main^{commit}")
	if err != nil || target == "" {
		skip("no origin/main")
		return
	}
	head, err := git.Run(ctx, l.Dir, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	if err != nil {
		skip("no commit checked out")
		return
	}
	if st, err := git.Run(ctx, l.Dir, "status", "--porcelain"); err != nil {
		skip("cannot read status")
		return
	} else if st != "" {
		skip("uncommitted changes")
		return
	}
	isAncestor := func(a, b string) bool {
		_, err := git.Run(ctx, l.Dir, "merge-base", "--is-ancestor", a, b)
		return err == nil
	}
	branch, err := git.Run(ctx, l.Dir, "symbolic-ref", "-q", "--short", "HEAD")
	if err == nil && branch != "main" {
		skip("on branch %s", branch)
		return
	}
	if err == nil { // on main
		if head == target {
			t.already++
			shell.Tell(c.out, "already %s at origin/main (%s)\n", name, short(target))
			return
		}
		if !isAncestor(head, target) {
			skip("local main has commits origin/main lacks")
			return
		}
		if dry {
			shell.Tell(c.out, "would update %s %s..%s\n", name, short(head), short(target))
			t.updated++
			return
		}
		if _, err := git.Run(ctx, l.Dir, "merge", "--ff-only", "origin/main"); err != nil {
			skip("cannot fast-forward")
			return
		}
		t.updated++
		shell.Tell(c.out, "updated %s %s..%s\n", name, short(head), short(target))
		return
	}
	// detached
	if !isAncestor(head, target) {
		skip("detached at %s, not on origin/main", short(head))
		return
	}
	if wt, err := git.Run(ctx, l.Dir, "worktree", "list", "--porcelain"); err != nil {
		skip("cannot list worktrees")
		return
	} else if strings.Contains("\n"+wt+"\n", "\nbranch refs/heads/main\n") {
		skip("main is checked out in another worktree")
		return
	}
	if local, err := git.Run(ctx, l.Dir, "rev-parse", "--verify", "-q", "refs/heads/main^{commit}"); err == nil && local != "" && !isAncestor(local, target) {
		skip("local main has commits origin/main lacks")
		return
	}
	if dry {
		shell.Tell(c.out, "would check out main at origin/main in %s\n", name)
		t.updated++
		return
	}
	if _, err := git.Run(ctx, l.Dir, "checkout", "-q", "-B", "main", "origin/main"); err != nil {
		skip("cannot check out main")
		return
	}
	t.updated++
	if head != target {
		shell.Tell(c.out, "updated %s %s..%s\n", name, short(head), short(target))
	} else {
		shell.Tell(c.out, "checked out main at origin/main in %s\n", name)
	}
}
