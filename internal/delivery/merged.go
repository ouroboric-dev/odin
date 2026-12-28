// Package delivery is what becomes of a run's change in the operator's own repositories.
package delivery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// Merge is what FindMerge found. Its commits are ids, the oldest first but for Altered.
type Merge struct {
	Commit string // "" when it was not found
	// Altered is, when it was not found, the commits that may be the merge: those on the files of the change, and after them
	// those on files that only its steps change, each the oldest first.
	Altered []string
	Ask     []string // found, and one of these may be the reviewer's
	Warn    []string // found, and one of these may be a revert
	// Diff is a command that shows how the newest of Altered, or of Ask, differs from the delivered change, in the files of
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
//     into what was there before the first, and changes as many lines as that commit does: a rebase;
//   - it has the files that git gets by merging landed into its first parent: a squash or a merge commit.
//
// The last rule, and a rebase of one commit, also want C to change as many lines of each file as the change does: without
// that, the last commit of a rebase whose first one was altered has the right files too. When commits of the change undo
// each other, that does not tell a squash from a step of such a rebase. So a squash is not looked for after a commit of
// the line on a file that several commits of the change have changed: it is in Altered then, also when it is a clean one.
// Nor is a merge commit then, unless landed is in its history: one step can go in with a merge commit of its own.
//
// Two things it does not tell:
//   - The history cannot tell an alteration from the work of others when a reviewer commits something more by itself before
//     the squash, or gives another name to the file of a step that is undone. The answer then says nothing of it.
//   - It can give a wrong yes, with nothing in Ask, when all of this comes together: the default branch renamed a folder
//     meanwhile, a step that is undone adds a file in it, and somebody rebased the change by hand and altered it. The file
//     has another name there, so it does not count as one that several commits of the change have changed.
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
	f, remove, err := newFinder(ctx, gitDir, base, landed, branch)
	if err != nil {
		return Merge{}, err
	}
	defer remove()
	return f.find(ctx)
}

// newFinder looks at the default branch of gitDir from an empty repository of its own, which remove removes.
func newFinder(ctx context.Context, gitDir, base, landed, branch string) (f *finder, remove func(), err error) {
	head, tip, err := runcopy.Fetched(ctx, gitDir, branch)
	if err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp("", "ygg-merge-")
	if err != nil {
		return nil, nil, err
	}
	remove = func() { _ = os.RemoveAll(dir) }
	repo, err := borrow(ctx, gitDir, dir)
	if err != nil {
		remove()
		return nil, nil, err
	}
	return &finder{repo: repo, gitDir: gitDir, base: base, landed: landed, head: head, tip: tip}, remove, nil
}

// changed is the files that differ from one commit to the other.
func (f *finder) changed(ctx context.Context, from, to string) ([]string, error) {
	out, err := f.repo.Output(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", from, to)
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), err
}

// Since is the commits of the default branch after merge, as last fetched, that change a file of the change base..landed, the oldest
// first. It looks at the newest maxLine commits. Like FindMerge it fetches nothing and changes nothing there.
func Since(ctx context.Context, gitDir, base, landed, merge, branch string) ([]string, error) {
	f, remove, err := newFinder(ctx, gitDir, base, landed, branch)
	if err != nil {
		return nil, err
	}
	defer remove()
	if f.files, err = f.changed(ctx, base, landed); err != nil {
		return nil, err
	}
	line, err := f.log(ctx, "--first-parent", fmt.Sprintf("--max-count=%d", maxLine), merge+".."+f.head)
	if err != nil {
		return nil, err
	}
	return ids(slices.DeleteFunc(line, func(c commit) bool { return !f.touches(c) })), nil
}

// IsBefore reports whether commit is another one than later, and in its history, in the repository of gitDir.
func IsBefore(ctx context.Context, gitDir, commit, later string) (bool, error) {
	if commit == later {
		return false, nil
	}
	out, err := git.Repo{GitDir: gitDir, WorkTree: gitDir, Env: git.NoFetchEnv}.Run(ctx, "rev-list", "--max-count=1", commit, "^"+later)
	return err == nil && out == "", err
}

// namedCommit is what a person gives of a commit's id: enough of it to be no word and no other commit.
var namedCommit = regexp.MustCompile("^[0-9a-f]{7,64}$")

// IsCommitID reports whether name can name a commit by its id. Nothing else names one: a branch can move.
func IsCommitID(name string) bool { return namedCommit.MatchString(name) }

// NamedMerge is the commit that a person named as the last one of the change base..landed, by its id or the start of it. It must be on the
// first-parent line of the default branch after base, in the repository of gitDir as it was last fetched. same are the files of the
// change that are there as they were at base, and changes reports whether any is not. Like FindMerge it fetches nothing and changes
// nothing there.
func NamedMerge(ctx context.Context, gitDir, base, landed, name, branch string) (id string, same []string, changes bool, err error) {
	if !IsCommitID(name) {
		return "", nil, false, fmt.Errorf("%q is no commit id: give the whole id, or at least its first 7 characters, in small letters", name)
	}
	f, remove, err := newFinder(ctx, gitDir, base, landed, branch)
	if err != nil {
		return "", nil, false, err
	}
	defer remove()
	out, err := f.repo.Run(ctx, "rev-list", "--first-parent", base+".."+f.head)
	if err != nil {
		return "", nil, false, err
	}
	found := slices.DeleteFunc(strings.Fields(out), func(id string) bool { return !strings.HasPrefix(id, name) })
	switch len(found) {
	case 0:
		return "", nil, false, fmt.Errorf("no commit %s is on the first-parent line of the default branch, as last fetched, after %.12s, where the part began", name, base)
	case 1:
	default:
		return "", nil, false, fmt.Errorf("%s is the start of %d commits there: give more of the id", name, len(found))
	}
	if f.files, err = f.changed(ctx, base, landed); err != nil {
		return "", nil, false, err
	}
	there, err := f.changed(ctx, base, found[0])
	same = slices.DeleteFunc(slices.Clone(f.files), func(file string) bool { return slices.Contains(there, file) })
	return found[0], same, len(same) < len(f.files), err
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
	// steps is how many commits of the change change each file, some of which files it leaves as they were.
	steps  map[string]int
	shapes []string // the shape of each commit of the change
	mixed  int      // the first of line after which no squash is looked for (isMerge), or len(line); -1 is before it
	moved  int      // the first of line that deletes a file of the change, as a rename does, or len(line); -1 is before it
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
	f.steps, f.shapes = map[string]int{}, make([]string, len(f.part))
	for _, c := range f.part {
		for _, file := range c.files {
			f.steps[file]++
		}
	}
	newest := []string{"--first-parent", fmt.Sprintf("--max-count=%d", maxLine+1), f.base + ".." + f.head}
	if f.line, err = f.log(ctx, newest...); err != nil {
		return Merge{}, err
	}
	more := len(f.line) > maxLine
	if more {
		f.line = f.line[1:]
	}
	if f.files, err = f.changed(ctx, f.base, f.landed); err != nil {
		return Merge{}, err
	}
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
	f.mixed = len(f.line)
	if k := slices.IndexFunc(f.line, f.onSharedFile); k >= 0 {
		f.mixed = k
	}
	// The commit before the line could be on such a file. An empty commit of the change can have taken anything in.
	if more && slices.ContainsFunc(f.part, f.onSharedFile) || slices.ContainsFunc(f.part, commit.empty) {
		f.mixed = -1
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

func (c commit) empty() bool { return len(c.files) == 0 }

// onSharedFile reports whether c changes a file that several commits of the change have changed.
func (f *finder) onSharedFile(c commit) bool {
	return slices.ContainsFunc(c.files, func(file string) bool { return f.steps[file] > 1 })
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
	if len(c.parents) == 0 || len(c.parents) == 1 && i > f.mixed {
		return false, false, nil
	}
	if i > f.mixed {
		// One step can go in with a merge commit too. That of the whole change has landed in its history.
		if ok, err := f.hasLanded(ctx, c); !ok || err != nil {
			return false, false, err
		}
	}
	ok, err := f.sameLines(ctx, c)
	if ok && err == nil {
		ok, err = f.merges(ctx, c.parents[0], f.landed, c.tree)
	}
	return ok, false, err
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
	// A commit that does less than its own one has the right files too. The rest of it came before, with anything else.
	for k := range window {
		if ok, err := f.sameShape(ctx, k, window[k]); !ok || err != nil {
			return false, err
		}
	}
	return true, nil
}

// sameShape reports whether c changes as much as commit k of the change does, whatever the names of the files.
func (f *finder) sameShape(ctx context.Context, k int, c commit) (bool, error) {
	if f.shapes[k] == "" {
		stat, err := f.stats(ctx, f.part[k].parents[0], f.part[k].id)
		if err != nil {
			return false, err
		}
		f.shapes[k] = shape(stat)
	}
	stat, err := f.stats(ctx, c.parents[0], c.id)
	return shape(stat) == f.shapes[k], err
}

// shape is what stats says without the names of the files, since a file can have another name in the default branch: the
// lines added and deleted in each, and that a file is new or gone or has another mode.
func shape(stat string) string {
	var out []string
	for line := range strings.SplitSeq(stat, "\n") {
		words := strings.Fields(line)
		out = append(out, strings.Join(words[:min(2, len(words))], " "))
	}
	slices.Sort(out)
	return strings.Join(out, "\n") + "\n"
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
		var has bool
		has, err = f.hasLanded(ctx, f.line[i])
		return has || err != nil
	}); err == nil {
		holds = n
	} else {
		return Merge{}, err
	}
	var may, own, steps []commit
	for i, c := range f.line {
		ok := i == holds || f.touches(c)
		if !ok && i > f.moved && len(c.files) > 0 && len(c.parents) > 0 {
			// A squash into a file that has another name now: its files are not those of the change.
			if ok, err = f.merges(ctx, c.parents[0], f.landed, c.tree); err != nil {
				return Merge{}, err
			}
		}
		// A file that one commit of the change adds and another removes is none of the change's, but a rebase has both.
		step := slices.ContainsFunc(c.files, func(file string) bool { return f.steps[file] > 0 })
		if ok {
			own = append(own, c)
		} else if step {
			steps = append(steps, c)
		}
		if ok || step {
			may = append(may, c)
		}
	}
	if len(own) == 0 { // the commits on the files of the steps are other work then
		return Merge{}, nil
	}
	return Merge{Altered: ids(append(own, steps...)), Diff: f.diff(may)}, nil
}

// hasLanded reports whether landed is in the history of c.
func (f *finder) hasLanded(ctx context.Context, c commit) (bool, error) {
	_, err := f.repo.Run(ctx, "merge-base", "--is-ancestor", f.landed, c.id)
	if exitCode(err) == 1 {
		return false, nil
	}
	return err == nil, err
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

// diff is the command of Merge.Diff for commits. It names no file, and shows each, when there are many, when a name can't
// be printed, and when one has a quote mark: behind that, the rest of the name could read as the words of a command of Odin,
// which takes the code of the stop when the line is printed (run.State.WithCode).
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
	command := []string{"git", "--git-dir=" + f.gitDir, "diff", f.landed, commits[len(commits)-1].id}
	if len(files) > maxDiffFiles || slices.ContainsFunc(files, func(file string) bool { return !printable(file) || strings.Contains(file, "'") }) {
		return shell.Line(command...)
	}
	command = append(command, "--")
	for _, file := range files {
		command = append(command, ":(top,literal)"+file)
	}
	return shell.Line(command...)
}

// printable reports whether a terminal shows s as it is, and does nothing else with it.
func printable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsGraphic(r) })
}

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
