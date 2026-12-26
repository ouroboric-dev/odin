// Package delivery is what becomes of a run's change in the operator's own repositories.
package delivery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// Merge is what FindMerge found. Its commits are ids, the oldest first.
type Merge struct {
	Commit  string   // "" when it was not found
	Altered []string // not found: the commits that may be the merge
	Ask     []string // found, and one of these may be the reviewer's
	Warn    []string // found, and one of these may be a revert
	// Diff is a command that shows how the last of Altered, or of Ask, differs from the delivered change, in the files of
	// both; "" when there are none, or when the path of the repository cannot be printed. It runs in any folder.
	Diff string
}

const (
	maxLine      = 1000 // the commits of the default branch that FindMerge looks at, the newest ones
	maxDiffFiles = 20   // the files that Merge.Diff names; with more, or with one that cannot be printed, it shows every file
)

// FindMerge looks for the delivered change, the commits base..landed, in the default branch of the operator's
// repository of gitDir, as it was last fetched (runcopy.Fetched). branch is the one that the change was delivered on.
//
// It takes each commit C of the first-parent line after base, the oldest first. C is the merge when
//   - it is landed: a fast-forward;
//   - it ends as many commits as the change has, and each has the files that git gets by merging that commit of the change
//     into what was there before the first: a rebase;
//   - it has the files that git gets by merging landed into its first parent: a squash or a merge commit.
//
// The last rule, and a rebase of one commit, also want C to change as many lines of each file as the change does: without
// that, the last commit of a rebase whose first one was altered has the right files too. A commit that also changes as
// many as one of several commits of the change is no squash: when the others undo each other, it can be that one, with the
// rebase not yet at its end. So a real squash of such a change is in Altered.
//
// Any program can write a commit here, so nothing of it is trusted but what git computes from the objects. The commands
// run in an empty repository of their own that borrows the operator's objects: what git writes stays there, and no
// setting, attribute or program of the operator's repository counts. Only the time of an object that git would have
// written, and that the operator has, is set to now. Nothing is fetched. It needs git 2.38 (git.CheckMergeTree).
//
// It is an error when git cannot say, when the change is in none of the newest maxLine commits and there are more, and
// when the change changes no file.
func FindMerge(ctx context.Context, gitDir, base, landed, branch string) (Merge, error) {
	m, err := findMerge(ctx, gitDir, base, landed, branch)
	if exitCode(err) == 0 { // no error, or none of git's
		return m, err
	}
	var partial *git.PartialCloneError
	if _, why := git.OpenForeign(ctx, gitDir, gitDir); errors.As(why, &partial) {
		err = fmt.Errorf("the repository %q is a partial clone (its config sets %s), which lacks objects that this can need: run git fetch --refetch --no-filter origin in it to get them: %w",
			gitDir, partial.Key, err)
	}
	return Merge{}, err
}

func findMerge(ctx context.Context, gitDir, base, landed, branch string) (Merge, error) {
	head, tip, err := runcopy.Fetched(ctx, gitDir, branch)
	if err != nil {
		return Merge{}, err
	}
	dir, err := os.MkdirTemp("", "ygg-merge-")
	if err != nil {
		return Merge{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	repo, err := borrow(ctx, gitDir, dir)
	if err != nil {
		return Merge{}, err
	}
	f := &finder{repo: repo, gitDir: gitDir, base: base, landed: landed, head: head, tip: tip}
	return f.find(ctx)
}

// borrow makes an empty bare repository in dir that reads the objects of gitDir's. No command in either may use the
// network, or fetch an object that a partial clone lacks.
func borrow(ctx context.Context, gitDir, dir string) (git.Repo, error) {
	operator := git.Repo{GitDir: gitDir, WorkTree: gitDir, Env: git.NoFetchEnv}
	out, err := operator.Run(ctx, "rev-parse", "--path-format=absolute", "--show-object-format", "--git-path", "objects", "--git-path", "shallow")
	if err != nil {
		return git.Repo{}, err
	}
	said := strings.Split(out, "\n")
	if len(said) != 3 {
		return git.Repo{}, fmt.Errorf("the git folder %q is not understood", gitDir)
	}
	if _, err := git.OutputEnv(ctx, dir, git.NoFetchEnv, "init", "-q", "--bare", "--template=", "--object-format="+said[0], dir); err != nil {
		return git.Repo{}, err
	}
	info := filepath.Join(dir, "objects", "info")
	if err := os.MkdirAll(info, 0o700); err != nil {
		return git.Repo{}, err
	}
	if err := os.WriteFile(filepath.Join(info, "alternates"), []byte(said[1]+"\n"), 0o600); err != nil {
		return git.Repo{}, err
	}
	// The commits whose parents a shallow clone lacks.
	if shallow, err := os.ReadFile(said[2]); err == nil {
		if err := os.WriteFile(filepath.Join(dir, "shallow"), shallow, 0o600); err != nil {
			return git.Repo{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return git.Repo{}, err
	}
	return git.Repo{GitDir: dir, WorkTree: dir, Env: git.NoFetchEnv}, nil
}

type finder struct {
	repo         git.Repo
	gitDir       string // the operator's, for the command that a person runs
	base, landed string
	head, tip    string // the default branch, and the branch of the delivery or ""

	part  []commit // the commits of the change
	files []string // the files that it changes
	stat  string   // the lines that it changes in each
	line  []commit // the first-parent line of the default branch after base
	moved int      // the first of line that deletes a file of the change, as a rename does, or len(line); -1 is before it
}

// commit is one of a line, with the files that it changes against its first parent.
type commit struct {
	id, tree string
	parents  []string
	files    []string
}

func (f *finder) find(ctx context.Context) (Merge, error) {
	var err error
	if f.part, err = f.log(ctx, f.base+".."+f.landed); err != nil {
		return Merge{}, err
	}
	if len(f.part) == 0 {
		return Merge{}, fmt.Errorf("the delivered commit %s adds nothing to its base %s", f.landed, f.base)
	}
	newest := []string{"--first-parent", fmt.Sprintf("--max-count=%d", maxLine+1), f.base + ".." + f.head}
	if f.line, err = f.log(ctx, newest...); err != nil {
		return Merge{}, err
	}
	more := len(f.line) > maxLine
	if more {
		f.line = f.line[1:]
	}
	out, err := f.repo.Output(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", f.base, f.landed)
	if err != nil {
		return Merge{}, err
	}
	f.files = strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })
	if len(f.files) == 0 {
		return Merge{}, fmt.Errorf("the delivered commits up to %s change no file of their base %s, so no merge of them can be told", f.landed, f.base)
	}
	if f.stat, err = f.stats(ctx, f.base, f.landed); err != nil {
		return Merge{}, err
	}
	deletes, err := f.log(ctx, append([]string{"--diff-filter=D"}, newest...)...)
	if err != nil {
		return Merge{}, err
	}
	f.moved = len(f.line)
	if k := slices.IndexFunc(deletes, f.touches); k >= 0 {
		// -1 is the one commit more, which came before the line.
		f.moved = slices.IndexFunc(f.line, func(c commit) bool { return c.id == deletes[k].id })
	}
	for i := range f.line {
		found, linear, err := f.isMerge(ctx, i)
		if err != nil {
			return Merge{}, err
		}
		if found {
			return f.after(ctx, i, linear)
		}
	}
	if more {
		return Merge{}, fmt.Errorf("the merge of %s is not in the newest %d commits of the default branch, and there are more since its base: name the merge with --merged <repository>=<commit>", f.landed, maxLine)
	}
	return f.altered(ctx)
}

// isMerge reports whether the change is in the default branch with line[i], and whether it is there commit by commit, by
// a rebase or a fast-forward.
func (f *finder) isMerge(ctx context.Context, i int) (found, linear bool, err error) {
	c := f.line[i]
	if c.id == f.landed {
		return true, true, nil
	}
	if ok, err := f.isRebase(ctx, i); ok || err != nil {
		return ok, true, err
	}
	if len(c.parents) == 0 {
		return false, false, nil
	}
	ok, err := f.sameLines(ctx, c)
	if ok && err == nil && len(c.parents) == 1 {
		var step bool
		step, err = f.isStep(ctx, c)
		ok = !step
	}
	if ok && err == nil {
		ok, err = f.merges(ctx, c.parents[0], f.landed, c.tree)
	}
	return ok, false, err
}

// isStep reports whether one of the several commits of the change changes the lines that c does, which are those of the
// whole change. The others then undo each other, and c may be that one in a rebase whose last commit is still to come.
func (f *finder) isStep(ctx context.Context, c commit) (bool, error) {
	if len(f.part) == 1 {
		return false, nil
	}
	for _, p := range f.part {
		if len(p.parents) == 0 || !slices.Equal(p.files, c.files) {
			continue
		}
		if stat, err := f.stats(ctx, p.parents[0], p.id); stat == f.stat || err != nil {
			return err == nil, err
		}
	}
	return false, nil
}

// isRebase reports whether the commits that end with line[i] are those of the change, one for one.
func (f *finder) isRebase(ctx context.Context, i int) (bool, error) {
	first := i - len(f.part) + 1
	if first < 0 {
		return false, nil
	}
	window := f.line[first : i+1]
	for k := range window {
		if len(window[k].parents) != 1 || len(f.part[k].parents) != 1 {
			return false, nil
		}
	}
	// Commits that change no file leave what was there, so they have the right files after an altered squash.
	if !slices.ContainsFunc(window, func(c commit) bool { return len(c.files) > 0 }) {
		return false, nil
	}
	// Without a rename, the commits of a rebase change the files of the change. This saves the merges for all other work.
	if first <= f.moved && !slices.ContainsFunc(window, f.touches) {
		return false, nil
	}
	if len(window) == 1 {
		if ok, err := f.sameLines(ctx, window[0]); !ok || err != nil {
			return false, err
		}
	}
	for k := range window {
		if ok, err := f.merges(ctx, window[0].parents[0], f.part[k].id, window[k].tree); !ok || err != nil {
			return false, err
		}
	}
	return true, nil
}

// merges reports whether git's merge of the commit theirs into ours has no conflict, and tree is what it gives.
func (f *finder) merges(ctx context.Context, ours, theirs, tree string) (bool, error) {
	out, err := f.repo.Run(ctx, "merge-tree", "--write-tree", "--no-messages", "--allow-unrelated-histories", ours, theirs)
	if exitCode(err) == 1 { // a conflict
		return false, nil
	}
	return err == nil && out == tree, err
}

// exitCode is the exit code of the git that gave err, or 0.
func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return 0
}

// sameLines reports whether c changes as many lines of the same files as the change does, and the same modes.
func (f *finder) sameLines(ctx context.Context, c commit) (bool, error) {
	if !slices.Equal(c.files, f.files) {
		return false, nil
	}
	stat, err := f.stats(ctx, c.parents[0], c.id)
	return stat == f.stat, err
}

func (f *finder) stats(ctx context.Context, from, to string) (string, error) {
	return f.repo.Run(ctx, "diff-tree", "-r", "--numstat", "--summary", "--no-renames", from, to)
}

// after is the merge line[i], with the commits that came after it and need a person's eye.
func (f *finder) after(ctx context.Context, i int, linear bool) (Merge, error) {
	m := Merge{Commit: f.line[i].id}
	var same, other []commit // on the files of the change, and elsewhere
	for _, c := range f.line[i+1:] {
		if f.touches(c) {
			same = append(same, c)
		} else {
			other = append(other, c)
		}
	}
	if !linear {
		m.Warn = ids(same) // the change itself is whole, so what came later is other work, or a revert
		return m, nil
	}
	// What a reviewer added to the branch went into the default branch as commits like any later work.
	var own []commit
	shared := map[string]bool{} // the commits after the merge that the branch has too
	if f.tip != "" {
		out, err := f.repo.Run(ctx, "rev-list", m.Commit+".."+f.tip)
		if err != nil {
			return Merge{}, err
		}
		for _, id := range strings.Fields(out) {
			shared[id] = true
		}
		args := []string{f.landed + ".." + f.tip}
		if m.Commit != f.landed { // a rebase makes new commits, so Update branch and what it brought are not in question
			args = append(args, "--no-merges", "^"+f.head)
		}
		if own, err = f.log(ctx, args...); err != nil {
			return Merge{}, err
		}
	} else {
		m.Warn = ids(other)
	}
	ask := own
	for _, c := range f.line[i+1:] {
		// A host that rebases the branch and then moves the default branch to it leaves the same commits on both.
		if !f.touches(c) && !shared[c.id] {
			continue
		}
		if !slices.ContainsFunc(own, func(o commit) bool { return o.id == c.id }) {
			ask = append(ask, c)
		}
	}
	m.Ask, m.Diff = ids(ask), f.diff(ask)
	return m, nil
}

// altered is the answer when no commit is the merge.
func (f *finder) altered(ctx context.Context) (Merge, error) {
	holds := len(f.line) // the first commit that has landed in its history: all after it have it too
	var err error
	if n := sort.Search(len(f.line), func(i int) bool {
		if err != nil {
			return true
		}
		_, no := f.repo.Run(ctx, "merge-base", "--is-ancestor", f.landed, f.line[i].id)
		if exitCode(no) != 1 {
			err = no
		}
		return no == nil
	}); err == nil {
		holds = n
	} else {
		return Merge{}, err
	}
	// A file that one commit of the change adds and another removes is none of the change's, but a rebase has both.
	steps := map[string]bool{}
	for _, p := range f.part {
		for _, file := range p.files {
			steps[file] = true
		}
	}
	var may []commit
	for i, c := range f.line {
		ok := i == holds || f.touches(c) || slices.ContainsFunc(c.files, func(file string) bool { return steps[file] })
		if !ok && i > f.moved && len(c.files) > 0 && len(c.parents) > 0 {
			// A squash into a file that has another name now: its files are not those of the change.
			if ok, err = f.merges(ctx, c.parents[0], f.landed, c.tree); err != nil {
				return Merge{}, err
			}
		}
		if ok {
			may = append(may, c)
		}
	}
	return Merge{Altered: ids(may), Diff: f.diff(may)}, nil
}

func (f *finder) touches(c commit) bool {
	return slices.ContainsFunc(c.files, func(file string) bool {
		_, ok := slices.BinarySearch(f.files, file)
		return ok
	})
}

func ids(commits []commit) []string {
	var out []string
	for _, c := range commits {
		out = append(out, c.id)
	}
	return out
}

// diff is the command of Merge.Diff for commits.
func (f *finder) diff(commits []commit) string {
	if len(commits) == 0 || !printable(f.gitDir) {
		return ""
	}
	files := slices.Clone(f.files)
	for _, c := range commits {
		files = append(files, c.files...)
	}
	slices.Sort(files)
	files = slices.Compact(files)
	command := fmt.Sprintf("git --git-dir=%s diff %s %s", quote(f.gitDir), f.landed, commits[len(commits)-1].id)
	if len(files) > maxDiffFiles || slices.ContainsFunc(files, func(file string) bool { return !printable(file) }) {
		return command
	}
	command += " --"
	for _, file := range files {
		command += " " + quote(":(top,literal)"+file)
	}
	return command
}

// printable reports whether a terminal shows s as it is, and does nothing else with it.
func printable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsGraphic(r) })
}

// quote is s as one word of a shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// log is the commits that args choose, the oldest first.
func (f *finder) log(ctx context.Context, args ...string) ([]commit, error) {
	// The name of the temporary folder is random, so no file that somebody committed has a name that reads as a commit.
	mark := "commit " + filepath.Base(f.repo.GitDir) + " "
	out, err := f.repo.Output(ctx, slices.Concat([]string{"log", "--reverse", "--topo-order", "-m", "--diff-merges=first-parent",
		"--name-only", "--no-renames", "-z", "--format=" + mark + "%H %T %P"}, args, []string{"--"})...)
	if err != nil {
		return nil, err
	}
	var commits []commit
	for word := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if head, ok := strings.CutPrefix(word, mark); ok {
			ids := strings.Fields(head)
			if len(ids) < 2 {
				return nil, fmt.Errorf("git log says %q, which is not understood", word)
			}
			commits = append(commits, commit{id: ids[0], tree: ids[1], parents: ids[2:]})
			continue
		}
		if word == "" {
			continue
		}
		if len(commits) == 0 {
			return nil, fmt.Errorf("git log says %q, which is not understood", word)
		}
		c := &commits[len(commits)-1]
		if len(c.files) == 0 {
			word = strings.TrimPrefix(word, "\n") // it stands before the first file
		}
		c.files = append(c.files, word)
	}
	return commits, nil
}
