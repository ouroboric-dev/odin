package runcopy

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/odin/internal/git"
	runs "github.com/ouroboric-dev/odin/internal/run"
)

// errWork ends a look: there can be work.
var errWork = errors.New("work")

// holdsWork reports whether root, a folder in runs/, can hold work of its run or of a person. Work is a branch or a ref of the run, which
// begins with a branch in each leaf once its run.json is there, a commit that ygg did not copy there, and a file that is not as git has it.
// Anything that Make does not put there counts too, and so does a repository that is gone or cannot be read, with the error. c is the
// folder's note, nil with none: Make may then have been killed at any place of its work, so a part of a clone and of a checkout is no work.
func holdsWork(ctx context.Context, root string, c *Copy) (bool, error) {
	err := lookForWork(ctx, root, c)
	if errors.Is(err, errWork) {
		return true, nil
	}
	return err != nil, err
}

func lookForWork(ctx context.Context, root string, c *Copy) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	name := ""
	for _, e := range entries {
		switch {
		case c != nil && e.Name() == File:
		case c == nil && e.Type().IsRegular() && strings.HasPrefix(e.Name(), "copy-"): // of a Make that was killed when it wrote the note
		case !e.IsDir() || name != "" || c != nil && e.Name() != c.Name:
			return errWork
		default:
			name = e.Name()
		}
	}
	if name == "" {
		if c != nil {
			return errWork
		}
		return nil
	}
	dir := filepath.Join(root, name)
	top := filepath.Join(dir, ".git")
	if info, err := os.Lstat(top); errors.Is(err, fs.ErrNotExist) {
		if inside, err := os.ReadDir(dir); err != nil || c == nil && len(inside) == 0 { // a Make that was killed at once
			return err
		}
		return errWork
	} else if err != nil {
		return err
	} else if !info.IsDir() {
		return errWork
	}
	repos, err := repositories(dir, c == nil)
	if err != nil {
		return err
	}
	trees := map[string]string{".": dir} // the working tree of each repository
	if c != nil {
		for path, l := range c.Leaves {
			at := filepath.Join("modules", l.Name)
			if !slices.Contains(repos, at) {
				return errWork
			}
			trees[at] = filepath.Join(dir, path)
		}
	}
	known := map[string]bool{}
	for _, rel := range repos {
		if trees[rel] == "" { // no note tells it
			at, err := ask(ctx, filepath.Join(top, rel), "config", "--get", "core.worktree")
			if err != nil {
				return err
			}
			if filepath.IsAbs(at) || at == "" && c != nil {
				return errWork
			}
			if at == "" { // killed before the clone of the leaf was joined to its folder: nothing is checked out
				continue
			}
			trees[rel] = filepath.Join(top, rel, at)
		}
		known[trees[rel]] = true
	}
	for _, rel := range repos {
		gitDir := filepath.Join(top, rel)
		if err := historyOf(ctx, gitDir, rel, filepath.Base(root), c); err != nil {
			return err
		}
		if trees[rel] == "" {
			continue
		}
		if err := filesOf(ctx, gitDir, trees[rel], known, c == nil); err != nil {
			return err
		}
	}
	return nil
}

// repositories is the git folders in the .git of the project's copy at dir, from there: "." and those of its submodules. A repository in
// the working tree, and a git folder that lost its HEAD, is errWork. When it may be part of a clone that was killed, a git
// folder with no HEAD and no object yet is none.
func repositories(dir string, part bool) (found []string, err error) {
	top := filepath.Join(dir, ".git")
	return found, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		is, err := isGitDir(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(top, p)
		if err != nil {
			return err
		}
		if !filepath.IsLocal(rel) { // in the working tree
			if is {
				return errWork
			}
			return nil
		}
		if inside, err := isGitDir(filepath.Dir(p)); err != nil {
			return err
		} else if inside && rel != "." && d.Name() != "modules" {
			return fs.SkipDir // a part of a git folder, but for the one of its submodules
		}
		if is {
			found = append(found, rel)
			return nil
		}
		if _, err := os.Lstat(filepath.Join(p, "objects")); rel != "." && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if !part {
			return errWork
		}
		if err := noFiles(filepath.Join(p, "objects")); err != nil {
			return err
		}
		if rel == "." { // a file beside it is a person's
			if inside, err := os.ReadDir(dir); err != nil || len(inside) > 1 {
				return cmp.Or(err, errWork)
			}
		}
		return fs.SkipDir
	})
}

// filesOf is errWork when a file of the working tree tree of gitDir is not as git has it, or when git keeps something of a person that is
// on no branch: a linked working tree, or a command that has not ended. known is the working trees that are looked at. part is as for
// repositories: a file whose content git has, an empty one and one that is gone are then of a checkout that was killed.
func filesOf(ctx context.Context, gitDir, tree string, known map[string]bool, part bool) error {
	for _, name := range []string{"worktrees", "rebase-merge", "rebase-apply", "MERGE_AUTOSTASH"} {
		if _, err := os.Lstat(filepath.Join(gitDir, name)); err == nil {
			return errWork
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	g := at(gitDir)
	g.WorkTree = tree
	changed, err := Changed(ctx, g)
	if err != nil {
		return err
	}
	hidden, others, err := Hidden(ctx, g, known)
	if err != nil {
		return err
	}
	if part {
		if changed, err = notOfACheckout(ctx, g, changed); err != nil {
			return err
		}
		others = slices.DeleteFunc(others, func(path string) bool { // the folder of a leaf whose clone was killed
			inside, err := os.ReadDir(filepath.Join(tree, path))
			return err == nil && len(inside) == 1 && inside[0].Name() == ".git" && inside[0].Type().IsRegular()
		})
	}
	if len(changed)+len(hidden)+len(others) > 0 {
		return errWork
	}
	return nil
}

// notOfACheckout is those of changed, the files of g that git status names, that a checkout which was killed did not leave.
func notOfACheckout(ctx context.Context, g git.Repo, changed []string) (left []string, err error) {
	for _, path := range changed {
		info, err := os.Lstat(filepath.Join(g.WorkTree, path))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		} else if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() && info.Size() == 0 {
			continue
		}
		object := ""
		switch {
		case info.Mode().IsRegular():
			// By the attributes, for the ends of the lines, and with no filter.
			env, err := noFilters(ctx, g.GitDir)
			if err != nil {
				return nil, err
			}
			with := g
			with.Env = append(slices.Clone(g.Env), env...)
			if object, err = with.Run(ctx, "hash-object", "--", path); err != nil {
				return nil, err
			}
		case info.Mode()&fs.ModeSymlink != 0:
			to, err := os.Readlink(filepath.Join(g.WorkTree, path))
			if err != nil {
				return nil, err
			}
			if err := g.PipeIn(ctx, strings.NewReader(to), func(r io.Reader) error {
				data, err := io.ReadAll(r)
				object = strings.TrimSpace(string(data))
				return err
			}, "hash-object", "--stdin"); err != nil {
				return nil, err
			}
		default:
			return []string{path}, nil
		}
		if ok, err := has(ctx, g.GitDir, object); err != nil {
			return nil, err
		} else if !ok {
			return []string{path}, nil
		}
	}
	return nil, nil
}

// noFiles is errWork when a file is under dir, which need not be there.
func noFiles(dir string) error {
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			return errWork
		}
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// historyOf is errWork when the repository of gitDir, which is at rel in the git folder of the project's copy, has a ref of the run id or a
// commit that ygg did not copy there.
func historyOf(ctx context.Context, gitDir, rel, id string, c *Copy) error {
	refs, err := read(ctx, gitDir, "for-each-ref", "--count=1", "--format=%(refname)", localRefs+runs.Branch(id), "refs/ygg/", "refs/stash")
	if err != nil {
		return err
	} else if refs != "" {
		return errWork
	}
	if c == nil { // which commits were copied is not known, but what git did there is
		if alone, err := standsAlone(ctx, gitDir); err != nil {
			return err
		} else if alone {
			return errWork
		}
		log, err := read(ctx, gitDir, "log", "--walk-reflogs", "--all", "--format=%gs")
		if err != nil {
			return err
		}
		for line := range strings.Lines(log) {
			what, _, _ := strings.Cut(strings.TrimSpace(line), ":")
			if !slices.Contains([]string{"", "clone", "checkout", "branch", "fetch"}, what) {
				return errWork
			}
		}
		return nil
	}
	var known []string
	if rel == "." {
		known = append(known, c.Tips...)
	}
	for _, l := range c.Leaves {
		if rel == filepath.Join("modules", l.Name) {
			known = append(known, l.Tips...)
		}
	}
	var not strings.Builder
	for _, commit := range known {
		not.WriteString("^" + commit + "\n")
	}
	own := ""
	err = at(gitDir).PipeIn(ctx, strings.NewReader(not.String()), func(r io.Reader) error {
		data, err := io.ReadAll(r)
		own = string(data)
		return err
	}, "rev-list", "--max-count=1", "--all", "--reflog", "--stdin")
	if err == nil && own != "" {
		return errWork
	}
	return err
}

// standsAlone reports whether the repository of gitDir has an object that is in no pack. What Make copies is in packs, and what a person
// or a session adds or commits is not.
func standsAlone(ctx context.Context, gitDir string) (bool, error) {
	out, err := read(ctx, gitDir, "count-objects")
	return !strings.HasPrefix(out, "0 objects"), err
}

// Changed is the files of the working tree of g that are changed, staged or not tracked. The files that git ignores do not count.
func Changed(ctx context.Context, g git.Repo) ([]string, error) {
	// git status starts the filters that the repository's config names. An empty one is none.
	names, err := ask(ctx, g.GitDir, "config", "--null", "--name-only", "--get-regexp", `^filter\.`)
	if err != nil {
		return nil, err
	}
	g.Env = slices.Clone(g.Env)
	n := 0
	set := func(key, value string) {
		g.Env = append(g.Env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n, key), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, value))
		n++
	}
	drivers := map[string]bool{}
	for key := range strings.SplitSeq(names, "\x00") {
		if i := strings.LastIndex(key, "."); i > len("filter") {
			drivers[key[:i]] = true
		}
	}
	for _, d := range slices.Sorted(maps.Keys(drivers)) {
		set(d+".clean", "") // git 2.56 runs no clean beside a process that is set, also to nothing: this line does not lean on it
		set(d+".process", "")
		set(d+".required", "false")
	}
	g.Env = append(g.Env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", n))
	out, err := g.Output(ctx, git.NoFetchArgs("status", "--porcelain", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=all")...)
	if err != nil {
		return nil, err
	}
	var changed []string
	for entry := range bytes.SplitSeq(out, []byte{0}) {
		if len(entry) >= 4 {
			changed = append(changed, string(entry[3:]))
		}
	}
	return changed, nil
}

// Hidden is what git status does not say of the working tree of g, by the index: the files on the disk that a flag of the index hides
// from it, and the folders with files that the index has as a repository, and that are not in known, the working trees that the caller
// looks at.
func Hidden(ctx context.Context, g git.Repo, known map[string]bool) (hidden, others []string, err error) {
	out, err := g.Output(ctx, git.NoFetchArgs("ls-files", "-v", "--stage", "-z")...)
	if err != nil {
		return nil, nil, err
	}
	for entry := range strings.SplitSeq(string(out), "\x00") {
		about, path, ok := strings.Cut(entry, "\t") // <flag> <mode> <object> <stage>
		if !ok {
			continue
		}
		at := filepath.Join(g.WorkTree, path)
		repository := strings.Contains(about, " 160000 ")
		if flag := about[0]; !repository && flag != 'S' && (flag < 'a' || flag > 'z') || repository && known[at] {
			continue
		}
		info, err := os.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		} else if err != nil {
			return hidden, others, err
		}
		if !repository {
			hidden = append(hidden, path)
			continue
		}
		if info.IsDir() {
			inside, err := os.ReadDir(at)
			if err != nil {
				return hidden, others, err
			}
			if len(inside) == 0 {
				continue
			}
		}
		others = append(others, path)
	}
	return hidden, others, nil
}
