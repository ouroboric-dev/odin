package runcopy

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// Pin is the commit that a project has for one of its leaves, and how the operator's repository of that leaf stands to it.
type Pin struct {
	Commit string
	GitDir string // the operator's repository; "" when it is not checked out
	// Out is the arguments of the git that checks out what is not: the repository, or else a project that it is in. Nil when GitDir is there.
	Out    []string
	Behind int    // how many commits its default branch, as last fetched, has that Commit lacks
	Lacks  string // why no work can start from that branch, to follow the name of the repository; "" when it holds Commit
	Origin bool   // the default branch is that of an origin, so a fetch brings what was merged there
	// Default is the name of its default branch, "" when that cannot be told.
	Default string
	Head    string // the commit of that branch as last fetched, "" for none
	Fetch   string // the arguments of a git fetch that can mend that; "" when none can
}

// Branch is the default branch as git shows it: origin/main, or main in a repository with no remote.
func (p Pin) Branch() string {
	if p.Origin {
		return "origin/" + p.Default
	}
	return p.Default
}

// HeadGone reports whether git has a name for the default branch of origin and no such branch, as after a rename there and a fetch that
// pruned the old one. SetHead asks origin for the name again.
func (p Pin) HeadGone() bool { return p.Origin && p.Default != "" && p.Head == "" }

// SetHead are the arguments of git that mend what HeadGone reports.
var SetHead = []string{"remote", "set-head", "origin", "--auto"}

// PinOf is the pin of the leaf at path, a path from the project, in the HEAD of the umbrella that lists it. above are the umbrellas
// from the project, which can be a run's copy, down to that one. operator is the folder of the operator's project, and the leaf's
// repository is looked for there. PinOf fetches nothing.
func PinOf(ctx context.Context, above []tree.Node, operator, path string) (Pin, error) {
	var pin Pin
	p, err := openProject(ctx, operator)
	if err != nil {
		return pin, err
	}
	for i, u := range above {
		next := filepath.Join(above[0].Dir, path)
		if i+1 < len(above) {
			next = above[i+1].Dir
		}
		at, err := filepath.Rel(u.Dir, next)
		if err != nil {
			return pin, err
		}
		if pin.Commit, err = pinOf(ctx, u.GitDir, "HEAD", at); err != nil {
			return pin, err
		} else if pin.Commit == "" {
			return pin, fmt.Errorf("the project has no commit of %q", path)
		}
		modules, err := submodules(ctx, u.GitDir, "HEAD")
		if err != nil {
			return pin, err
		}
		if pin.GitDir, err = (&source{project: p}).gitDirOf(&leaf{at: at, submodule: modules[at]}); err != nil {
			return pin, err
		} else if pin.GitDir == "" {
			pin.Out = []string{"-C", p.dir, "submodule", "update", "--init", "--", at}
			return pin, nil
		}
		p = &project{dir: filepath.Join(p.dir, at), own: pin.GitDir, common: pin.GitDir}
	}
	return pin, pin.compare(ctx)
}

// compare fills in how the default branch, as last fetched, stands to the commit.
func (p *Pin) compare(ctx context.Context) error {
	d, err := fetchedDefault(ctx, p.GitDir)
	if err != nil {
		return err
	}
	p.Origin, p.Default = d.refs == originRefs, d.name
	p.Head = d.head
	if d.missing != "" {
		p.Lacks = d.missing
		return nil
	}
	holds, err := has(ctx, p.GitDir, p.Commit+"^{commit}")
	if err != nil {
		return err
	}
	if holds {
		if _, err = read(ctx, p.GitDir, "merge-base", "--is-ancestor", p.Commit, d.head); err == nil {
			p.Behind, err = count(ctx, p.GitDir, d.head, "--not", p.Commit)
			return err
		} else if !saidNo(ctx, err) {
			return err
		}
	}
	p.Lacks = fmt.Sprintf("does not have the commit %.12s, which the project pins, in %q", p.Commit, strings.TrimPrefix(d.refs+d.name, "refs/"))
	if d.refs != originRefs {
		return nil
	}
	p.Lacks += " as last fetched"
	p.Fetch = "fetch origin"
	if shallow, err := read(ctx, p.GitDir, "rev-parse", "--is-shallow-repository"); err != nil {
		return err
	} else if shallow == "true" { // the history that would show the commit can be cut off
		p.Fetch = "fetch --unshallow origin"
	}
	return nil
}

// FileAt is the regular file at path in the commit of the repository, nil when it has none there.
func (p Pin) FileAt(ctx context.Context, path string) ([]byte, error) {
	return p.fileAt(ctx, p.Commit, path)
}

// FetchedFile is that file in the default branch as last fetched, and in the commit of the pin when there is no such branch.
func (p Pin) FetchedFile(ctx context.Context, path string) ([]byte, error) {
	return p.fileAt(ctx, cmp.Or(p.Head, p.Commit), path)
}

// CommitOf is the commit that a version of a Go module names, whose go.mod is at the top of the repository: a tag, or the
// commit at the end of a pseudo-version. It is "" when the repository has none, as last fetched.
func (p Pin) CommitOf(ctx context.Context, version string) (string, error) {
	name := "refs/tags/" + strings.TrimSuffix(version, "+incompatible")
	if m := pseudo.FindStringSubmatch(version); m != nil {
		name = m[1]
	}
	return resolve(ctx, p.GitDir, name)
}

var pseudo = regexp.MustCompile(`^v[0-9].*[.-][0-9]{14}-([0-9a-f]{12})(?:\+incompatible)?$`)

func (p Pin) fileAt(ctx context.Context, commit, path string) ([]byte, error) {
	blob, err := p.blobAt(ctx, commit, path)
	if err != nil || blob == "" {
		return nil, err
	}
	return p.readBlob(ctx, blob)
}

// ErrNoFile and ErrFileTooLarge are why FileWithin gives no file.
var (
	ErrNoFile       = errors.New("there is no regular file")
	ErrFileTooLarge = errors.New("the file is too large")
)

// FileWithin is the regular file at path in commit, ErrNoFile when it has none there, and ErrFileTooLarge when it has more than limit
// bytes. It reads no contents of one that is too large.
func (p Pin) FileWithin(ctx context.Context, commit, path string, limit int64) ([]byte, error) {
	blob, err := p.blobAt(ctx, commit, path)
	if err != nil {
		return nil, err
	} else if blob == "" {
		return nil, ErrNoFile
	}
	size, err := read(ctx, p.GitDir, "cat-file", "-s", blob)
	if err != nil {
		return nil, p.lacking(ctx, err)
	}
	if n, err := strconv.ParseInt(size, 10, 64); err != nil {
		return nil, err
	} else if n > limit {
		return nil, ErrFileTooLarge
	}
	return p.readBlob(ctx, blob)
}

// blobAt is the blob of the regular file at path in commit, "" when it has none there.
func (p Pin) blobAt(ctx context.Context, commit, path string) (string, error) {
	out, err := read(ctx, p.GitDir, "--literal-pathspecs", "ls-tree", "-z", commit, "--", filepath.ToSlash(path))
	if err != nil {
		return "", err
	}
	meta, _, _ := strings.Cut(out, "\t")
	if f := strings.Fields(meta); len(f) == 3 && f[1] == "blob" && strings.HasPrefix(f[0], "100") {
		return f[2], nil
	}
	return "", nil
}

func (p Pin) readBlob(ctx context.Context, blob string) ([]byte, error) {
	data, err := at(p.GitDir).Output(ctx, "cat-file", "blob", blob)
	return data, p.lacking(ctx, err)
}

// lacking is err, with what to run when the repository is a partial clone.
func (p Pin) lacking(ctx context.Context, err error) error {
	var partial *git.PartialCloneError
	if err != nil && ctx.Err() == nil {
		if _, why := git.OpenForeign(ctx, p.GitDir, p.GitDir); errors.As(why, &partial) {
			return fmt.Errorf("the repository %q is a partial clone (its config sets %s), which lacks the file: run git fetch --refetch --no-filter origin in it: %w",
				p.GitDir, partial.Key, err)
		}
	}
	return err
}
