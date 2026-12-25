package runcopy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
)

// source is a project at its start commit, with the leaves that it lists there: what a copy is made from.
type source struct {
	*project
	branch, commit string
	leaves         []leaf // in the order of their paths
}

// leaf is a child of the project at the start commit.
type leaf struct {
	path, name string // from the project; the submodule's name
	pin        string // the commit that the start commit has for it
	gitDir     string // the operator's; "" when it is not checked out
	objects    string // the git folder to read the pin from: gitDir, or the copy's once it is made
}

// openSource reads the project at its start commit and refuses, before anything is made, what no copy can be made of: a
// name or a path that is not plain, a partial clone, a branch ygg, and a pin that its repository lacks.
func openSource(ctx context.Context, dir, from string) (*source, error) {
	p, err := openProject(ctx, dir)
	if err != nil {
		return nil, err
	}
	if err := checkRepository(ctx, "the project", p.common); err != nil {
		return nil, err
	}
	s := &source{project: p}
	if s.branch, s.commit, err = p.start(ctx, from); err != nil {
		return nil, err
	}
	data, err := at(p.own).Output(ctx, "cat-file", "blob", s.commit+":"+schema.UmbrellaFile)
	if err != nil {
		return nil, err
	}
	umbrella, err := schema.ParseUmbrella(schema.UmbrellaFile+" of the commit "+s.commit, data)
	if err != nil {
		return nil, err
	}
	names, err := submodules(ctx, p.own, s.commit)
	if err != nil {
		return nil, err
	}
	for _, path := range umbrella.Paths() {
		l := leaf{path: path, name: names[path]}
		if err := s.find(ctx, &l); err != nil {
			return nil, fmt.Errorf("the leaf %s: %w", path, err)
		}
		s.leaves = append(s.leaves, l)
	}
	return s, nil
}

// find fills in l's pin and git folder, and checks them.
func (s *source) find(ctx context.Context, l *leaf) error {
	if err := checkPlain(l.path); err != nil {
		return err
	}
	if l.name == "" {
		return errors.New("the start commit has no submodule there in .gitmodules")
	}
	var err error
	if l.pin, err = pinOf(ctx, s.own, s.commit, l.path); err != nil {
		return err
	}
	if l.pin == "" {
		return errors.New("the start commit has no submodule there")
	}
	if l.gitDir, err = s.gitDirOf(l); err != nil || l.gitDir == "" {
		return err
	}
	l.objects = l.gitDir
	if err := checkRepository(ctx, "its repository", l.gitDir); err != nil {
		return err
	}
	if ok, err := has(ctx, l.gitDir, l.pin+"^{commit}"); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("its repository lacks the commit %s, which the project pins: run git fetch in %s, then start again",
			l.pin, filepath.Join(s.dir, l.path))
	}
	return nil
}

// gitDirOf is the git folder of l's repository in the operator's project, "" when l is not checked out: the one that the
// project's git folder holds, then the common one of a linked worktree, then l's own .git when that is a real folder.
// Never what a .git file says.
func (s *source) gitDirOf(l *leaf) (string, error) {
	for _, holder := range []string{s.own, s.common} {
		dir, err := GitDirOf(holder, l.name)
		if err != nil {
			return "", err
		}
		if ok, err := isGitDir(dir); ok || err != nil {
			return dir, err
		}
	}
	work, err := under(s.dir, l.path)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(work, ".git")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return "", nil // a file, a link, or nothing there
	}
	if ok, err := isGitDir(dir); !ok {
		return "", err
	}
	return dir, nil
}

// isGitDir reports whether dir is there and holds a HEAD, as a git folder does.
func isGitDir(dir string) (bool, error) {
	_, err := os.Lstat(filepath.Join(dir, "HEAD"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// checkRepository refuses a repository that cannot be copied whole, or that can hold no branch of a run.
func checkRepository(ctx context.Context, what, gitDir string) error {
	_, err := git.OpenForeign(ctx, gitDir, gitDir)
	var partial *git.PartialCloneError
	if errors.As(err, &partial) {
		return fmt.Errorf("%s, %s, is a partial clone (its config sets %s), which lacks objects: a run needs a full clone", what, gitDir, partial.Key)
	} else if err != nil {
		return err
	}
	commit, err := resolve(ctx, gitDir, localRefs+"ygg")
	if err == nil && commit != "" {
		err = fmt.Errorf("%s, %s, has a branch named ygg, so git can hold no branch ygg/<run-id> there: rename it with git branch -m ygg <another name>", what, gitDir)
	}
	return err
}

// pinOf is the commit that commit has for the submodule at path, "" when it has none there.
func pinOf(ctx context.Context, gitDir, commit, path string) (string, error) {
	out, err := read(ctx, gitDir, "--literal-pathspecs", "ls-tree", "-z", commit, "--", path)
	if err != nil {
		return "", err
	}
	meta, _, _ := strings.Cut(out, "\t")
	if f := strings.Fields(meta); len(f) == 3 && f[1] == "commit" {
		return f[2], nil
	}
	return "", nil
}

// submodules is the name of each submodule in the .gitmodules of commit, by its path. Every name and path there must be
// plain, also of a submodule that the project does not list; no name lies inside another, and each path has one name.
func submodules(ctx context.Context, gitDir, commit string) (map[string]string, error) {
	if ok, err := has(ctx, gitDir, commit+":.gitmodules"); err != nil || !ok {
		return nil, err
	}
	out, err := at(gitDir).Output(ctx, "config", "--blob", commit+":.gitmodules", "--null", "--list")
	if err != nil {
		return nil, err
	}
	paths := map[string]string{} // by name; the last one counts, as for git
	for rec := range strings.SplitSeq(string(out), "\x00") {
		key, value, _ := strings.Cut(rec, "\n")
		sub, ok := strings.CutPrefix(key, "submodule.")
		dot := strings.LastIndex(sub, ".")
		if !ok || dot < 0 {
			continue
		}
		name := sub[:dot]
		if err := checkPlain(name); err != nil {
			return nil, fmt.Errorf(".gitmodules of the start commit: %w", err)
		}
		if sub[dot+1:] == "path" {
			if err := checkPlain(value); err != nil {
				return nil, fmt.Errorf(".gitmodules of the start commit, submodule %q: %w", name, err)
			}
			paths[name] = value
		} else if _, ok := paths[name]; !ok {
			paths[name] = ""
		}
	}
	names := slices.Sorted(maps.Keys(paths))
	if err := checkApart(names); err != nil {
		return nil, fmt.Errorf(".gitmodules of the start commit: %w", err)
	}
	byPath := map[string]string{}
	for _, name := range names {
		path := paths[name]
		if other, ok := byPath[path]; ok && path != "" {
			return nil, fmt.Errorf(".gitmodules of the start commit: the submodules %q and %q have one path, %s", other, name, path)
		}
		byPath[path] = name
	}
	delete(byPath, "")
	return byPath, nil
}
