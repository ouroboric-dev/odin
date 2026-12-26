package runcopy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	runs "github.com/ouroboric-dev/odin/internal/run"
)

// errWork ends a look: there can be work.
var errWork = errors.New("work")

// holdsWork reports whether root, a folder in runs/, can hold work of its run or of a person. Work is a branch or a ref of the run, which
// begins with a branch in each leaf once its run.json is there, a commit that ygg did not copy there, and a file that is not as git has it.
// Anything that Make does not put there counts too, and so does a repository that is gone or cannot be read, with the error. c is the
// folder's copy.json. With nil, Make's note of a copy that is not finished tells what it was about to put there, and a part of that is no
// work; with no such note either, all counts.
func holdsWork(ctx context.Context, root string, c *Copy) (bool, error) {
	err := lookForWork(ctx, root, c)
	if errors.Is(err, errWork) {
		return true, nil
	}
	return err != nil, err
}

// leftNote is the name of a copy.json whose Make was killed when it wrote it: os.CreateTemp gives it digits.
var leftNote = regexp.MustCompile(`^copy-[0-9]+$`)

func lookForWork(ctx context.Context, root string, c *Copy) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	part := c == nil
	if part {
		if len(entries) == 0 {
			return nil
		}
		c, err = readNote(filepath.Join(root, Making), filepath.Base(root))
		var cut *json.SyntaxError
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return errWork
		case len(entries) == 1 && entries[0].Type().IsRegular() && errors.As(err, &cut): // Make was killed when it wrote it
			return nil
		case err != nil:
			return err
		}
	}
	there := false
	for _, e := range entries {
		switch file := e.Type().IsRegular(); {
		case e.IsDir() && e.Name() == c.Name:
			there = true
		case file && e.Name() == Making, file && !part && e.Name() == File, file && part && leftNote.MatchString(e.Name()):
		default:
			return errWork
		}
	}
	if !there {
		if part {
			return nil
		}
		return errWork
	}
	dir := filepath.Join(root, c.Name)
	own := filepath.Join(dir, ".git")
	projects := []string{own} // the git folders of the project and of those below it
	for path, l := range c.Leaves {
		if l.Kind == schema.ChildUmbrella {
			projects = append(projects, filepath.Join(dir, path, ".git"))
		}
	}
	for _, at := range projects {
		if info, err := os.Lstat(at); errors.Is(err, fs.ErrNotExist) {
			if !part {
				return errWork
			}
			if err := nothingIn(filepath.Dir(at), ""); err != nil {
				return err
			}
			if at == own {
				return nil
			}
		} else if err != nil {
			return err
		} else if !info.IsDir() {
			return errWork
		}
	}
	repos, err := repositories(dir, projects)
	if err != nil {
		return err
	}
	trees, starts, tips := map[string]string{own: dir}, map[string]string{own: c.Start}, map[string][]string{own: c.Tips} // by git folder
	known := map[string]bool{}                                                                                            // the working trees that are looked at
	for path, l := range c.Leaves {
		tree := filepath.Join(dir, path)
		known[tree] = true
		at, err := c.GitDirIn(dir, path)
		if err != nil {
			return err
		}
		if slices.Contains(repos, at) {
			trees[at], starts[at], tips[at] = tree, l.Start, l.Tips
		} else if !part {
			return errWork
		} else if err := nothingIn(tree, ".git"); err != nil {
			return err
		}
	}
	for _, gitDir := range repos {
		if trees[gitDir] == "" { // no note tells it
			if part {
				return errWork
			}
			at, err := ask(ctx, gitDir, "config", "--get", "core.worktree")
			if err != nil {
				return err
			}
			if at == "" || filepath.IsAbs(at) {
				return errWork
			}
			trees[gitDir] = filepath.Join(gitDir, at)
		}
		known[trees[gitDir]] = true
	}
	for _, gitDir := range repos {
		if part {
			err = lookAtPart(ctx, gitDir, trees[gitDir], starts[gitDir], filepath.Base(root), known)
		} else if err = historyOf(ctx, gitDir, filepath.Base(root), tips[gitDir]); err == nil {
			err = filesOf(ctx, at(gitDir), trees[gitDir], known)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// nothingIn is errWork when dir, which need not be there, holds anything but the entry but.
func nothingIn(dir, but string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for _, e := range entries {
		if e.Name() != but {
			return errWork
		}
	}
	return err
}

// repositories is the git folders of the project's copy at dir: those of projects, the git folders of its projects, and the ones of their
// submodules in there. A repository in a working tree, a git folder that lost its HEAD, and a file beside the git folders of the
// submodules is errWork.
func repositories(dir string, projects []string) (found []string, err error) {
	return found, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, held := "", false // where p is in the git folder of a project
		for _, top := range projects {
			if rel, err = filepath.Rel(top, p); err != nil {
				return err
			}
			if held = filepath.IsLocal(rel); held {
				break
			}
		}
		inside, err := isGitDir(filepath.Dir(p)) // a part of a git folder
		if err != nil {
			return err
		}
		if !d.IsDir() {
			if held && !inside {
				return errWork
			}
			return nil
		}
		is, err := isGitDir(p)
		if err != nil {
			return err
		}
		if !held { // in a working tree
			if is {
				return errWork
			}
			return nil
		}
		if inside && rel != "." && d.Name() != "modules" {
			return fs.SkipDir // but for the one of its submodules
		}
		if is {
			found = append(found, p)
			return nil
		}
		if _, err := os.Lstat(filepath.Join(p, "objects")); rel == "." || !errors.Is(err, fs.ErrNotExist) {
			return errWork
		}
		return nil
	})
}

// filesOf is errWork when a file of the working tree tree of the repository g is not as git has it, or when git keeps something of a
// person that is on no branch (setAside). known is the working trees that are looked at.
func filesOf(ctx context.Context, g git.Repo, tree string, known map[string]bool) error {
	if err := setAside(g.GitDir); err != nil {
		return err
	}
	g.WorkTree = tree
	changed, err := Changed(ctx, g)
	if err != nil {
		return err
	}
	return hiddenIn(ctx, g, known, len(changed))
}

// setAside is errWork when the repository of gitDir has a linked working tree, or a command there has not ended.
func setAside(gitDir string) error {
	for _, name := range []string{"worktrees", "rebase-merge", "rebase-apply", "MERGE_AUTOSTASH"} {
		if _, err := os.Lstat(filepath.Join(gitDir, name)); err == nil {
			return errWork
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// hiddenIn is errWork when there are changed files, or files that git status does not name.
func hiddenIn(ctx context.Context, g git.Repo, known map[string]bool, changed int) error {
	hidden, others, err := Hidden(ctx, g, known)
	if err == nil && changed+len(hidden)+len(others) > 0 {
		return errWork
	}
	return err
}

// lookAtPart is errWork when the repository of gitDir with the working tree tree holds what no clone, and no checkout of the commit start
// after it, leaves there when it is killed.
func lookAtPart(ctx context.Context, gitDir, tree, start, id string, known map[string]bool) error {
	if err := noRefOf(ctx, gitDir, id); err != nil {
		return err
	}
	// Make leaves all that it fetches in packs, keeps no log of the refs, and has git tidy up nothing. An object that stands alone, and what
	// a tidying git leaves, are of somebody else, whose work can be in no ref.
	if out, err := read(ctx, gitDir, "count-objects"); err != nil {
		return err
	} else if !strings.HasPrefix(out, "0 objects") {
		return errWork
	}
	for _, dir := range []string{"logs", filepath.Join("objects", "info")} {
		if err := filepath.WalkDir(filepath.Join(gitDir, dir), func(_ string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			} else if err == nil && !d.IsDir() {
				return errWork
			}
			return err
		}); err != nil {
			return err
		}
	}
	packs, err := os.ReadDir(filepath.Join(gitDir, "objects", "pack"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, p := range packs {
		if !ofAClone.MatchString(p.Name()) {
			return errWork
		}
	}

	// A checkout writes the index when all its files are there.
	if _, err := os.Lstat(filepath.Join(gitDir, "index")); err == nil {
		return filesOf(ctx, at(gitDir), tree, known)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := setAside(gitDir); err != nil {
		return err
	}
	if ok, err := has(ctx, gitDir, start+"^{commit}"); err != nil {
		return err
	} else if !ok {
		return nothingIn(tree, ".git")
	}
	// The files are compared with an index of their own, with the start commit in it.
	dir, err := os.MkdirTemp("", "ygg-look-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	g := at(gitDir)
	g.WorkTree = tree
	g.Env = append(slices.Clone(g.Env), "GIT_INDEX_FILE="+filepath.Join(dir, "index"))
	if _, err := g.Run(ctx, git.NoFetchArgs("read-tree", start)...); err != nil {
		return err
	}
	entries, err := status(ctx, g)
	if err != nil {
		return err
	}
	for _, e := range entries { // the first letter is on HEAD, which the checkout moves last
		switch e.about[1] {
		case ' ', 'D':
			continue
		case 'M':
			info, err := os.Lstat(filepath.Join(tree, e.path))
			if err != nil {
				return err
			}
			if info.Size() == 0 { // the kill came before its first bytes
				continue
			}
		}
		return errWork
	}
	return hiddenIn(ctx, g, known, 0)
}

// ofAClone is a file that git clone and git fetch leave among the packs, also when they are killed. Other commands give other names.
var ofAClone = regexp.MustCompile(`^(pack-[0-9a-f]+\.(pack|idx|rev|keep)|tmp_.*)$`)

// noRefOf is errWork when the repository of gitDir has a ref of the run id or a stash.
func noRefOf(ctx context.Context, gitDir, id string) error {
	refs, err := read(ctx, gitDir, "for-each-ref", "--count=1", "--format=%(refname)", localRefs+runs.Branch(id), "refs/ygg/", "refs/stash")
	if err == nil && refs != "" {
		return errWork
	}
	return err
}

// historyOf is errWork when the repository of gitDir has a ref of the run id or a commit that ygg did not copy there: tips is what its
// refs named then.
func historyOf(ctx context.Context, gitDir, id string, tips []string) error {
	if err := noRefOf(ctx, gitDir, id); err != nil {
		return err
	}
	var not strings.Builder
	for _, commit := range tips {
		not.WriteString("^" + commit + "\n")
	}
	own := ""
	err := at(gitDir).PipeIn(ctx, strings.NewReader(not.String()), func(r io.Reader) error {
		data, err := io.ReadAll(r)
		own = string(data)
		return err
	}, "rev-list", "--max-count=1", "--all", "--reflog", "--stdin")
	if err == nil && own != "" {
		return errWork
	}
	return err
}

// Changed is the files of the working tree of g that are changed, staged or not tracked. The files that git ignores do not count.
func Changed(ctx context.Context, g git.Repo) (changed []string, err error) {
	entries, err := status(ctx, g)
	for _, e := range entries {
		changed = append(changed, e.path)
	}
	return changed, err
}

// entry is a file that git status names: about is its two letters, for the index and for the working tree.
type entry struct{ about, path string }

// status is what git status says of the working tree of g.
func status(ctx context.Context, g git.Repo) (entries []entry, err error) {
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
	for e := range bytes.SplitSeq(out, []byte{0}) {
		if len(e) >= 4 {
			entries = append(entries, entry{string(e[:2]), string(e[3:])})
		}
	}
	return entries, nil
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
