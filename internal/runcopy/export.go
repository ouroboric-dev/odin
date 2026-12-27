package runcopy

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/odin/internal/git"
)

// Fetch brings commit from the repository of the git folder source into the one of the git folder to, and changes no ref
// and no FETCH_HEAD there. The working tree that source belongs to need not be there. No setting of to runs a program or turns
// source into an address: only the file protocol is open.
func Fetch(ctx context.Context, source, commit, to string) error {
	return fetch(ctx, source, commit, to)
}

// FetchIntoCopy is Fetch into a repository of a run's copy. It takes where the history of a shallow source ends too, which git else leaves
// out without an error.
func FetchIntoCopy(ctx context.Context, source, commit, to string) error {
	return fetch(ctx, source, commit, to, "--update-shallow")
}

func fetch(ctx context.Context, source, commit, to string, more ...string) error {
	_, err := git.RunAloneEnv(ctx, to, []string{"GIT_ALLOW_PROTOCOL=file"}, slices.Concat([]string{"--git-dir=" + to, "--work-tree=" + to, "-c", "core.alternateRefsCommand=true", "fetch", "-q", uploadPack, "--no-tags",
		"--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-maintenance"}, more, []string{"--", source, commit})...)
	return err
}

// SubmoduleNames is the name of each submodule in the .gitmodules of commit, by its path. Every name and path there is
// plain, or it is an error.
func SubmoduleNames(ctx context.Context, gitDir, commit string) (map[string]string, error) {
	all, err := submodules(ctx, gitDir, commit)
	names := map[string]string{}
	for path, m := range all {
		names[path] = m.name
	}
	return names, err
}

// DefaultRefs is the commits of the default branch of the repository of gitDir by the short names of the refs that are there: the
// local branch, and what was last fetched from origin. It is empty when the default branch cannot be told.
func DefaultRefs(ctx context.Context, gitDir string) (map[string]string, error) {
	name, remote, missing, err := defaultName(ctx, gitDir)
	if err != nil || missing != "" {
		return nil, err
	}
	refs := map[string]string{name: localRefs + name}
	if remote {
		refs["origin/"+name] = originRefs + name
	}
	for short, ref := range refs {
		commit, err := resolve(ctx, gitDir, ref)
		if err != nil {
			return nil, err
		}
		if refs[short] = commit; commit == "" {
			delete(refs, short)
		}
	}
	return refs, nil
}

// OriginAddress is the address of the origin of the repository of gitDir, as Address has it: "" for none.
func OriginAddress(ctx context.Context, gitDir string) (string, error) {
	raw, err := originOf(ctx, gitDir)
	if err != nil || raw == "" {
		return "", err
	}
	return Address(raw), nil
}

// AddressIn is the address of the leaf at path that its umbrella in the project's copy at dir got when the copy was made: that of
// .gitmodules there at the start commit, a relative one resolved, as Address has it.
func (c *Copy) AddressIn(ctx context.Context, dir, path string) (string, error) {
	l := c.Leaves[path]
	if l.Umbrella != "" {
		var err error
		if dir, err = under(dir, l.Umbrella); err != nil {
			return "", err
		}
	}
	raw, err := ask(ctx, filepath.Join(dir, ".git"), "config", "--get", "submodule."+l.Name+".url")
	if err != nil || raw == "" {
		return "", err
	}
	return Address(raw), nil
}

// IsGitDir reports whether dir is there and holds a HEAD, as a git folder does.
func IsGitDir(dir string) (bool, error) { return isGitDir(filepath.Clean(dir)) }
