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
	"github.com/ouroboric-dev/odin/internal/shell"
)

// source is a project at its start commit, with the repositories that it lists there: what a copy is made from. A project that
// another one lists is such a source too, at its pin.
type source struct {
	*project
	branch, commit string
	origin         string // the address of the project's origin, "" for none; it can hold a password
	umbrella       *schema.Umbrella
	leaves         []*leaf // in the order of their paths, and those of a project below after it; of the source of a run alone
	entry          *leaf   // what it is in the project that lists it; nil for the project of the run
}

// name is how a message names s.
func (s *source) name() string {
	if s.entry == nil {
		return "the project"
	}
	return s.entry.path
}

// leaf is a child of a project at the project's commit: a leaf, or a project of its own.
type leaf struct {
	in        *source  // the project that lists it
	below     *source  // what it is when it is a project; nil for a leaf
	path      string   // from the project of the run
	at        string   // from the project that lists it
	submodule          // as .gitmodules there has it
	pin       string   // the commit that the project's commit has for it
	gitDir    string   // the operator's; "" when it is not checked out
	objects   string   // the git folder to read the pin from: gitDir, or the copy's once it is made
	repo      git.Repo // its repository in the copy, once it is made
}

// submodule is an entry of .gitmodules.
type submodule struct {
	name    string
	address string // its url, which can hold a password
	update  string // how git updates it; a command here is refused
}

// relative reports whether m's address is resolved against the project's origin.
func (m submodule) relative() bool {
	return strings.HasPrefix(m.address, "./") || strings.HasPrefix(m.address, "../")
}

// openSource reads the project at its start commit and refuses, before anything is made, what no copy can be made of: a
// name or a path that is not plain, a partial clone, a branch ygg, a pin that its repository lacks, and an address with a
// password or a token that a leaf would have to be cloned from.
//
// With nested, the repositories of a project that it lists are in it too, at any depth. Without, such a project is refused.
func openSource(ctx context.Context, dir, from string, nested bool) (*source, error) {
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
	return s, s.open(ctx, s, nested)
}

// open reads s at its commit and adds what it lists to the leaves of the source of the run, top.
func (s *source) open(ctx context.Context, top *source, nested bool) (err error) {
	if s.origin, err = originOf(ctx, s.own); err != nil {
		return err
	}
	data, err := at(s.own).Output(ctx, "cat-file", "blob", s.commit+":"+schema.UmbrellaFile)
	if err != nil {
		return err
	}
	if s.umbrella, err = schema.ParseUmbrella(schema.UmbrellaFile+" of the commit "+s.commit, data); err != nil {
		return err
	}
	modules, err := submodules(ctx, s.own, s.commit)
	if err != nil {
		return err
	}
	for _, path := range s.umbrella.Paths() {
		l := &leaf{in: s, path: path, at: path, submodule: modules[path]}
		if s.entry != nil {
			l.path = s.entry.path + "/" + path
		}
		isProject := s.umbrella.Children[path].Kind == schema.ChildUmbrella
		if isProject && !nested {
			return listsProject(s.dir, path, "a run's copy does not hold the leaves of such a one")
		}
		if err := s.find(ctx, l); err != nil {
			return fmt.Errorf("the %s %s: %w", called(isProject), l.path, err)
		}
		top.leaves = append(top.leaves, l)
		if !isProject {
			continue
		}
		if l.gitDir == "" { // what it lists is checked before anything is made, and only its repository says that
			return fmt.Errorf("the project %s: it is not checked out, so nobody can say which repositories it lists: %s", l.path, s.checkOut(l))
		}
		l.below = &source{project: &project{dir: filepath.Join(s.dir, path), own: l.gitDir, common: l.gitDir}, commit: l.pin, entry: l}
		if err := l.below.open(ctx, top, nested); err != nil {
			return fmt.Errorf("the project %s: %w", l.path, err)
		}
	}
	return nil
}

func listsProject(dir, path, why string) error {
	return fmt.Errorf("the project lists %s as a project of its own (kind: umbrella), and %s: start the run in %s", path, why, filepath.Join(dir, path))
}

// InPlace refuses the project in dir for a run that works in it and makes no copy, when it lists a project of its own: Make refuses it for
// a run in a copy. An umbrella.yaml that can't be read is for the start of the run to refuse.
func InPlace(dir string) error {
	u, err := schema.LoadUmbrella(dir)
	if err != nil {
		return nil
	}
	for _, path := range u.Paths() {
		if u.Children[path].Kind == schema.ChildUmbrella {
			return listsProject(dir, path, "a run that works in the project itself cannot land in the leaves of such a one")
		}
	}
	return nil
}

func called(isProject bool) string {
	if isProject {
		return "project"
	}
	return "leaf"
}

// find fills in l's pin and git folder, and checks them.
func (s *source) find(ctx context.Context, l *leaf) error {
	if err := checkPlain(l.at); err != nil {
		return err
	}
	if l.name == "" {
		return errors.New("the start commit has no submodule there in .gitmodules")
	}
	switch {
	case l.address == "":
		return errors.New("it has no address in .gitmodules of the start commit")
	case strings.HasPrefix(l.address, "-"):
		return errors.New("its address in .gitmodules starts with -, so git would read it as an option")
	case strings.HasPrefix(l.update, "!"):
		return errors.New("its update setting in .gitmodules is a command, which git refuses there")
	}
	var err error
	if l.pin, err = pinOf(ctx, s.own, s.commit, l.at); err != nil {
		return err
	}
	if l.pin == "" {
		return errors.New("the start commit has no submodule there")
	}
	if l.gitDir, err = s.gitDirOf(l); err != nil {
		return err
	} else if l.gitDir == "" {
		return s.checkAddress(l)
	}
	l.objects = l.gitDir
	if _, err := os.Lstat(filepath.Join(l.gitDir, "commondir")); err == nil {
		return fmt.Errorf("its repository, %s, is refused: a file commondir there leads git to another repository", l.gitDir)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := checkRepository(ctx, "its repository", l.gitDir); err != nil {
		return err
	}
	if ok, err := has(ctx, l.gitDir, l.pin+"^{commit}"); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("its repository lacks the commit %s, which %s pins: run %s, then start again",
			l.pin, s.name(), shell.Line("git", "-C", filepath.Join(s.dir, l.at), "fetch"))
	}
	return nil
}

// checkAddress refuses the address that l, which is not checked out, would be cloned from when git may not fetch it, or
// when it holds a password or a token: that would stand on a command line and in the copy. No message repeats it.
func (s *source) checkAddress(l *leaf) error {
	what, address := "its address in .gitmodules", l.address
	if l.relative() && s.origin != "" {
		what, address = "the project's origin, which its address in .gitmodules is relative to,", s.origin
	}
	if err := git.CheckURL(address); err != nil {
		return fmt.Errorf("it is not checked out, and %s is refused: %w", what, err)
	}
	kept := Address(address)
	if kept == address {
		return nil
	} else if kept == "" && (strings.Contains(address, "://-") || strings.Contains(address, "@-")) {
		return fmt.Errorf("it is not checked out, and %s is refused: a user or host there starts with -, so ssh would read it as an option", what)
	}
	return fmt.Errorf("it is not checked out, and %s holds a password or a token, which a run must not keep: %s", what, s.checkOut(l))
}

// checkOut says how a person checks l out, for the end of a refusal.
func (s *source) checkOut(l *leaf) string {
	return "run " + shell.Line("git", "-C", s.dir, "submodule", "update", "--init", "--", l.at) + ", then start again"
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
	work, err := under(s.dir, l.at)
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
		err = fmt.Errorf("%s, %s, has a branch named ygg, so git can hold no branch ygg/<run-id> there: rename it with %s", what, gitDir, shell.Line("git", "--git-dir="+gitDir, "branch", "-m", "ygg", "<another name>"))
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

// submodules is each submodule in the .gitmodules of commit, by its path. Every name and path there must be
// plain, also of a submodule that the project does not list; no name lies inside another, and each path has one name.
func submodules(ctx context.Context, gitDir, commit string) (map[string]submodule, error) {
	if ok, err := has(ctx, gitDir, commit+":.gitmodules"); err != nil || !ok {
		return nil, err
	}
	out, err := at(gitDir).Output(ctx, "config", "--blob", commit+":.gitmodules", "--null", "--list")
	if err != nil {
		return nil, err
	}
	paths, entries := map[string]string{}, map[string]submodule{} // by name; the last value counts, as for git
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
		m := entries[name]
		m.name = name
		switch sub[dot+1:] {
		case "path":
			if err := checkPlain(value); err != nil {
				return nil, fmt.Errorf(".gitmodules of the start commit, submodule %q: %w", name, err)
			}
			paths[name] = value
		case "url":
			m.address = value
		case "update":
			m.update = value
		}
		entries[name] = m
	}
	names := slices.Sorted(maps.Keys(entries))
	if err := checkApart(names); err != nil {
		return nil, fmt.Errorf(".gitmodules of the start commit: %w", err)
	}
	byPath := map[string]submodule{}
	for _, name := range names {
		path := paths[name]
		if other, ok := byPath[path]; ok && path != "" {
			return nil, fmt.Errorf(".gitmodules of the start commit: the submodules %q and %q have one path, %s", other.name, name, path)
		}
		byPath[path] = entries[name]
	}
	delete(byPath, "")
	return byPath, nil
}
