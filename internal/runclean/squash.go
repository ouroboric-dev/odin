package runclean

import (
	"cmp"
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
	mains []main // the default branch: one commit, or two when the local one and the one last fetched have diverged
	// fetched says that a remote has the branch.
	fetched bool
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
		m.fetched = m.fetched || strings.HasPrefix(name, "origin/")
	}
	if len(m.mains) < 2 {
		return m, nil
	}
	// The newer of the two says what became of the work, such as that it was reverted.
	a, b := m.mains[0], m.mains[1]
	switch base, err := no(m.run(ctx, "merge-base", "--all", a.commit, b.commit)); {
	case err != nil:
		return nil, err
	case base == b.commit:
		m.mains = m.mains[:1]
	case base == a.commit:
		m.mains = m.mains[1:]
	}
	return m, nil
}

func (m *merger) run(ctx context.Context, args ...string) (string, error) {
	return m.repo.Run(ctx, git.NoFetchArgs(append([]string{"-c", "core.commitGraph=false"}, args...)...)...)
}

// holds reports whether the main b has all the changes of commit. It has them when a merge of commit into it has no conflict and
// changes nothing. What git cannot say is no. nothing says that commit has no changes, whatever b has, and lost is the file of dropped
// that alone keeps commit from being held.
func (m *merger) holds(ctx context.Context, b main, commit string) (held, nothing bool, lost string) {
	// 1 is a conflict, and more is an error, as when the two have no commit in common.
	got, err := m.run(ctx, "merge-tree", "--write-tree", "--no-messages", b.commit, commit)
	if err != nil || got != b.tree {
		return false, false, ""
	}
	base, err := m.run(ctx, "merge-base", "--all", b.commit, commit)
	if err != nil || base == "" || strings.Contains(base, "\n") {
		return false, false, ""
	}
	if lost, err := m.dropped(ctx, base, commit); err != nil || lost != "" {
		return false, false, lost
	}
	was, err := m.run(ctx, "rev-parse", "--verify", base+"^{tree}")
	if err != nil {
		return false, false, ""
	}
	is, err := m.run(ctx, "rev-parse", "--verify", commit+"^{tree}")
	return err == nil, is == was, ""
}

// dropped is a file that a commit since base added and a later one, up to commit, took away, and whose last content is in no file of
// commit, "" for none. A merge says nothing of it, and no main has it. An empty file has no content, and what base has is not lost.
func (m *merger) dropped(ctx context.Context, base, commit string) (string, error) {
	// A merge is compared with each of its parents: it can take away what one of them has.
	out, err := m.run(ctx, "log", "--format=", "-m", "--raw", "-z", "--no-abbrev", "--no-renames", base+".."+commit)
	if err != nil {
		return "", err
	}
	added, last := map[string]bool{}, map[string][]string{} // by path; what it held each time it went
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 { // :<mode> <mode> <object> <object> <status>, then the path
		about := strings.Fields(fields[i])
		if len(about) != 5 {
			return "", fmt.Errorf("git log says %q", fields[i])
		}
		switch path := fields[i+1]; about[4] {
		case "A":
			added[path] = true
		case "D":
			last[path] = append(last[path], about[2])
		}
	}
	if len(last) == 0 {
		return "", nil
	}
	empty, err := m.run(ctx, "hash-object", "-t", "blob", "--no-filters", "--", os.DevNull)
	if err != nil {
		return "", err
	}
	paths, contents := map[string]bool{}, map[string]bool{empty: true}
	for _, at := range []string{base, commit} {
		out, err := m.run(ctx, "ls-tree", "-r", "-z", at)
		if err != nil {
			return "", err
		}
		for entry := range strings.SplitSeq(out, "\x00") {
			about, path, ok := strings.Cut(entry, "\t") // <mode> <type> <object>
			if !ok {
				continue
			}
			contents[about[strings.LastIndex(about, " ")+1:]] = true
			if at == commit {
				paths[path] = true
			}
		}
	}
	for _, path := range slices.Sorted(maps.Keys(last)) {
		if added[path] && !paths[path] && slices.ContainsFunc(last[path], func(o string) bool { return !contents[o] }) {
			return path, nil
		}
	}
	return "", nil
}

// squashed is what a look for squash merges found of the commits of one repository.
type squashed struct {
	held  []string // their changes are in the operator's default branch
	empty []string // they have no changes
	into  []string // the names of that branch
	alone string   // why a commit is not held that one of two mains has, or that lost a file on the way
	why   string   // what else a person is told of a commit that is not held
}

// merged looks for those of commits that were squash-merged into the operator's repository of r. An error is none.
func (o *only) merged(ctx context.Context, r repoIn, commits []string) (s squashed) {
	if is, err := runcopy.IsGitDir(r.operator); r.operator == "" || err != nil || !is {
		return s
	}
	s.why = "ygg could not look for its changes in your main"
	dir, err := os.MkdirTemp("", "ygg-rm-*")
	if err != nil {
		return s
	}
	defer os.RemoveAll(dir)
	m, err := newMerger(ctx, r, dir)
	if err != nil {
		return s
	}
	if len(m.mains) == 0 {
		s.why = "ygg does not know your default branch, so it did not look for its changes there"
		return s
	}
	s.why = notFound(m.mains[0].name, m.fetched)
	for _, b := range m.mains {
		s.into = append(s.into, b.name)
	}
	for _, c := range commits {
		var in, out []string
		nothing, lost := false, ""
		for _, b := range m.mains {
			held, no, file := m.holds(ctx, b, c)
			lost = cmp.Or(lost, file)
			if nothing = nothing || no; held {
				in = append(in, b.name)
			} else {
				out = append(out, b.name)
			}
		}
		switch {
		case len(out) == 0 && nothing:
			s.empty = append(s.empty, c)
		case len(out) == 0:
			s.held = append(s.held, c)
		case lost != "":
			s.alone = fmt.Sprintf("A commit of it added %s and a later one took it away; its content is nowhere else", lost)
		case len(in) > 0:
			local, fetched := in[0], out[0]
			if strings.HasPrefix(local, "origin/") {
				local, fetched = fetched, local
			}
			s.alone = fmt.Sprintf("Changes of it are in %s and not in %s, and the two have diverged: merge %s into %s, or rebase %s on it, and try again",
				in[0], out[0], fetched, local, local)
		}
	}
	return s
}

// notFound is what a person is told when the default branch does not have all the changes of a commit. name is that of its ref, and
// fetched whether a remote has the branch.
func notFound(name string, fetched bool) string {
	const fate = "ygg did not find all its changes in your %s%s. They may have been changed or taken back since%s"
	if name = strings.TrimPrefix(name, "origin/"); fetched {
		return fmt.Sprintf(fate, name, " (as last fetched)", ", or not fetched: run git fetch and try again")
	}
	return fmt.Sprintf(fate, name, "", "")
}

// noteMerged says that n commits of what go although their changes alone are held, and that empty ones go that have none.
func (o *only) noteMerged(what string, n, empty int, into []string) {
	if n > 0 {
		o.notes = append(o.notes, fmt.Sprintf("%d commit(s) of %s were squash-merged: their changes are in %s, and the commits themselves go", n, what, strings.Join(into, " and ")))
	}
	if empty > 0 {
		o.notes = append(o.notes, fmt.Sprintf("%d commit(s) of %s change nothing in the end, and go", empty, what))
	}
}
