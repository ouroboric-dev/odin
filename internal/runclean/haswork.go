package runclean

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
)

// HasWork reports whether the commit in, such as the head of the default branch as it was last fetched, has the work of a run now.
// The work is base..landed, and merge is the commit with which it went into the default branch of the repository of gitDir, changed on
// the way or not. The rule is the one by which ygg run rm tells that work was merged (holds and tookBack), a squash merge
// included. Work that was taken back is not there, and work that was changed since is. A merge can have nothing of the work, when a person
// named it. Then the work counts as there while the commit in changed one of its files since base, or has one under another name: nobody
// can tell more. Unlike ygg run rm it is an error when git cannot say. It fetches nothing and changes nothing there.
func HasWork(ctx context.Context, gitDir, base, landed, merge, in string) (bool, error) {
	dir, err := os.MkdirTemp("", "ygg-work-*")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(dir)
	r := repoIn{gitDir: gitDir, operator: gitDir}
	m := &merger{operator: gitDir}
	if m.repo, err = borrowing(ctx, r, dir); err != nil {
		return false, err
	}
	// The commits whose parents a shallow clone lacks.
	if shallow, err := os.ReadFile(filepath.Join(gitDir, "shallow")); err == nil { //nolint:gosec // only git reads it
		err = os.WriteFile(filepath.Join(dir, "shallow"), shallow, 0o600)
		if err != nil {
			return false, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}

	theirs, err := m.between(ctx, base, landed)
	if err != nil {
		return false, err
	}
	// What the merge brought to the files of the run. A file that has another name there is not followed.
	work, err := m.between(ctx, base, merge)
	if err != nil {
		return false, err
	}
	maps.DeleteFunc(work, func(path string, _ changed) bool { _, ours := theirs[path]; return !ours })
	since, err := m.between(ctx, merge, in)
	if err != nil {
		return false, err
	}
	same := len(work) > 0
	for path := range work {
		if _, differs := since[path]; differs {
			same = false
		}
	}
	if same {
		return true, nil // also when it was taken back and then merged again
	}
	tree, err := m.run(ctx, "rev-parse", "--verify", in+"^{tree}")
	if err != nil {
		return false, err
	}
	// With landed in the history of in, git's merge says nothing: it changes nothing, whatever became of the work.
	if held, nothing, _, _ := m.holds(ctx, main{commit: in, tree: tree}, landed); held && !nothing {
		return true, nil
	}
	for _, at := range []string{merge, landed} { // the branch of the run itself has landed, and not the merge
		if has, err := m.hasIn(ctx, at, in); err != nil {
			return false, err
		} else if !has {
			continue
		}
		if len(work) == 0 {
			return m.inAnotherForm(ctx, theirs, base, landed, in)
		}
		back, err := m.tookBack(ctx, work, base, at, in)
		return err == nil && !back, err
	}
	return false, nil
}

// inAnotherForm reports whether the commit in changed a file of theirs, the changes from base to landed, or has one of them under another
// name, as git tells a rename.
func (m *merger) inAnotherForm(ctx context.Context, theirs map[string]changed, base, landed, in string) (bool, error) {
	now, err := m.between(ctx, base, in)
	if err != nil {
		return false, err
	}
	for path := range theirs {
		if _, changes := now[path]; changes {
			return true, nil
		}
	}
	out, err := m.run(ctx, "diff-tree", "-r", "-z", "-M", "-l0", "--diff-filter=R", "--name-status", landed, in)
	if err != nil {
		return false, err
	}
	for fields := strings.Split(out, "\x00"); len(fields) > 2; fields = fields[3:] { // R<similarity>, the old name, the new one
		if _, ours := theirs[fields[1]]; ours {
			return true, nil
		}
	}
	return false, nil
}

// hasIn reports whether the commit at is in the history of the commit in.
func (m *merger) hasIn(ctx context.Context, at, in string) (bool, error) {
	out, err := no(m.run(ctx, "rev-list", "--max-count=1", at, "^"+in))
	return err == nil && out == "", err
}

// borrowing makes an empty repository in dir that borrows the objects of the two of r.
func borrowing(ctx context.Context, r repoIn, dir string) (git.Repo, error) {
	format, err := read(ctx, r, nil, "rev-parse", "--show-object-format")
	if err != nil {
		return git.Repo{}, err
	}
	if _, err := git.OutputEnv(ctx, dir, git.NoFetchEnv, "init", "-q", "--bare", "--template=", "--object-format="+format, "--", dir); err != nil {
		return git.Repo{}, err
	}
	return git.Repo{GitDir: dir, WorkTree: dir, Env: append(append([]string{}, git.NoFetchEnv...),
		"GIT_ATTR_NOSYSTEM=1", git.BorrowFrom(filepath.Join(r.operator, "objects"), filepath.Join(r.gitDir, "objects")))}, nil
}
