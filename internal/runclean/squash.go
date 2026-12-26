package runclean

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// merger tells which commits of a copy were squash-merged: their changes are in the operator's default branch, and the
// commits are in no ref. It works in an empty repository of its own that borrows the objects of the copy and of the operator.
// So git writes nothing elsewhere, and no setting, attribute, merge driver or graft of either counts.
type merger struct {
	repo  git.Repo
	mains []main
}

// main is a commit of the operator's default branch, with the name of its ref.
type main struct{ name, commit, tree string }

// newMerger is the merger for r in the empty folder dir. It has no main when the operator's default branch cannot be told.
func newMerger(ctx context.Context, r repoIn, dir string) (*merger, error) {
	refs, err := runcopy.DefaultRefs(ctx, r.operator)
	if err != nil || len(refs) == 0 {
		return &merger{}, err
	}
	format, err := read(ctx, r, nil, "rev-parse", "--show-object-format")
	if err != nil {
		return nil, err
	}
	if _, err := git.OutputEnv(ctx, dir, git.NoFetchEnv, "init", "-q", "--bare", "--template=", "--object-format="+format, "--", dir); err != nil {
		return nil, err
	}
	m := &merger{repo: git.Repo{GitDir: dir, WorkTree: dir, Env: append(slices.Clone(git.NoFetchEnv),
		"GIT_ATTR_NOSYSTEM=1", git.BorrowFrom(filepath.Join(r.operator, "objects"), filepath.Join(r.gitDir, "objects")))}}
	for _, name := range slices.Sorted(maps.Keys(refs)) {
		tree, err := m.run(ctx, "rev-parse", "--verify", refs[name]+"^{tree}")
		if err != nil {
			return nil, err
		}
		m.mains = append(m.mains, main{name, refs[name], tree})
	}
	return m, nil
}

func (m *merger) run(ctx context.Context, args ...string) (string, error) {
	out, err := m.repo.Run(ctx, git.NoFetchArgs(append([]string{"-c", "core.commitGraph=false"}, args...)...)...)
	return out, err
}

// holds is the name of the default branch that has all the changes of commit, "" for none. It has them when a merge of commit
// into it has no conflict and changes nothing. What git cannot say is no.
func (m *merger) holds(ctx context.Context, commit string) string {
	for _, b := range m.mains {
		// 1 is a conflict, and more is an error, as when the two have no commit in common.
		got, err := m.run(ctx, "merge-tree", "--write-tree", "--no-messages", b.commit, commit)
		if err != nil || got != b.tree {
			continue
		}
		if whole, err := m.whole(ctx, b.commit, commit); err == nil && whole {
			return b.name
		}
	}
	return ""
}

// whole reports whether the merge of commit into base says something of every file that its commits changed. It says nothing of
// a file that one of them added and a later one took back: what was in it is in no main.
func (m *merger) whole(ctx context.Context, base, commit string) (bool, error) {
	from, err := m.run(ctx, "merge-base", "--all", base, commit)
	if err != nil || from == "" || strings.Contains(from, "\n") {
		return false, err
	}
	names := func(args ...string) (map[string]bool, error) {
		out, err := m.run(ctx, append(args, "-z", "--name-only", "--no-renames")...)
		all := map[string]bool{}
		for name := range strings.SplitSeq(out, "\x00") {
			all[strings.TrimPrefix(name, "\n")] = true
		}
		return all, err
	}
	left, err := names("diff-tree", "-r", from, commit)
	if err != nil {
		return false, err
	}
	touched, err := names("log", "--format=", "-c", from+".."+commit)
	if err != nil {
		return false, err
	}
	for name := range touched {
		if name != "" && !left[name] {
			return false, nil
		}
	}
	return true, nil
}

// merged is those of commits that were squash-merged into the operator's repository of r, and the names of the branches that
// have their changes. An error is none.
func (o *only) merged(ctx context.Context, r repoIn, commits []string) (held, into []string) {
	if is, err := runcopy.IsGitDir(r.operator); r.operator == "" || err != nil || !is {
		return nil, nil
	}
	dir, err := os.MkdirTemp("", "ygg-rm-*")
	if err != nil {
		return nil, nil
	}
	defer os.RemoveAll(dir)
	m, err := newMerger(ctx, r, dir)
	if err != nil {
		return nil, nil
	}
	for _, c := range commits {
		if name := m.holds(ctx, c); name != "" {
			held = append(held, c)
			if !slices.Contains(into, name) {
				into = append(into, name)
			}
		}
	}
	return held, into
}

// noteMerged says that n commits of what go although their changes alone are held.
func (o *only) noteMerged(what string, n int, into []string) {
	o.notes = append(o.notes, fmt.Sprintf("%d commit(s) of %s were squash-merged: their changes are in %s, and the commits themselves go", n, what, strings.Join(into, " and ")))
}
