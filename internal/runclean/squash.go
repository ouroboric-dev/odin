package runclean

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// merger tells which commits of a copy were squash-merged: their changes are in the operator's default branch, and the
// commits are in no ref. It works in an empty repository of its own that borrows the objects of the copy and of the operator.
// So git writes nothing elsewhere, and no setting, attribute, merge driver or graft of either counts.
type merger struct {
	repo     git.Repo
	operator string // the git folder of the operator
	mains    []main // the default branch: one commit, or two when the local one and the one last fetched have diverged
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
	m := &merger{operator: r.operator, repo: git.Repo{GitDir: dir, WorkTree: dir, Env: append(slices.Clone(git.NoFetchEnv),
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
// changes nothing. What git cannot say is no. nothing says that commit has no changes, whatever b has, base is where the two parted,
// and lost is the file of dropped that alone keeps commit from being held.
func (m *merger) holds(ctx context.Context, b main, commit string) (held, nothing bool, base, lost string) {
	// 1 is a conflict, and more is an error, as when the two have no commit in common.
	got, err := m.run(ctx, "merge-tree", "--write-tree", "--no-messages", b.commit, commit)
	if err != nil || got != b.tree {
		return false, false, "", ""
	}
	if base, err = m.base(ctx, b.commit, commit); err != nil {
		return false, false, "", ""
	}
	if lost, err := m.dropped(ctx, base, commit); err != nil || lost != "" {
		return false, false, "", lost
	}
	was, err := m.run(ctx, "rev-parse", "--verify", base+"^{tree}")
	if err != nil {
		return false, false, "", ""
	}
	is, err := m.run(ctx, "rev-parse", "--verify", commit+"^{tree}")
	return err == nil, is == was, base, ""
}

// base is the one merge base of a and b.
func (m *merger) base(ctx context.Context, a, b string) (string, error) {
	base, err := m.run(ctx, "merge-base", "--all", a, b)
	if err == nil && (base == "" || strings.Contains(base, "\n")) {
		err = errors.New("not one merge base")
	}
	return base, err
}

// maxLooks is how many commits of a main heldOnce looks at, for each of its questions.
const maxLooks = 1000

// lookTime is how long the looks of heldOnce take together in one plan, and again when it is applied: each asks git for a merge with
// each of up to maxLooks commits.
const lookTime = 10 * time.Second

// Look is what is left of lookTime.
type Look struct {
	left time.Duration
	runs int // that share it
}

func newLook(runs int) *Look { return &Look{lookTime, runs} }

// heldOnce is the newest commit of the main b that had all the changes of commit, "" for none; it is not b itself, which holds was
// asked about. The work is then in the history of b, although b was changed since, in the same lines too. Of b, those commits since
// the merge base count that touch a path of the work, the newest maxLooks of them, along the first parents: what the branch was at
// one time. It is "" too when the work was taken back after that commit (tookBack), and when git cannot say. lost is as for holds.
func (m *merger) heldOnce(ctx context.Context, b main, commit string) (at, lost string) {
	base, err := m.base(ctx, b.commit, commit)
	if err != nil {
		return "", ""
	}
	work, err := m.between(ctx, base, commit)
	if err != nil || len(work) == 0 {
		return "", ""
	}
	since, err := m.log(ctx, work, base, b.commit, "--first-parent")
	if err != nil {
		return "", ""
	}
	for _, c := range since[:min(len(since), maxLooks)] {
		if c.commit == b.commit {
			continue
		}
		held, _, from, lost := m.holds(ctx, main{b.name, c.commit, c.tree}, commit)
		if lost != "" {
			return "", lost
		} else if !held {
			continue
		}
		if back, err := m.tookBack(ctx, work, base, c.commit, b.commit); err != nil || back || from != base {
			return "", ""
		}
		return c.commit, ""
	}
	return "", ""
}

// tookBack reports whether something of work, the changes of the run since base, went from the main b after its commit at, which had all
// of it: after at, in a side branch too, a file of work was deleted, or got a content or a mode again that it had between base and at, or came
// from a side branch without the work (mergedAway).
// The names are the run's. A file that main had renamed by at is not followed, and counts as taken back, and so does a main with
// more than maxLooks commits to ask about. A commit that takes a change back and makes another in that file is not seen.
func (m *merger) tookBack(ctx context.Context, work map[string]changed, base, at, b string) (bool, error) {
	is, err := m.readable(ctx, work, base, at)
	if err != nil {
		return false, err
	}
	if !sameNames(work, is) {
		return true, nil
	}
	had := map[string]bool{} // each path with a content or a mode that it had up to at
	before, err := m.log(ctx, work, base, at, "--full-history")
	if err != nil {
		return false, err
	}
	after, err := m.log(ctx, work, at, b, "--full-history")
	if err != nil {
		return false, err
	}
	if max(len(before), len(after)) > maxLooks {
		return true, nil
	}
	for _, c := range before {
		for _, x := range c.changes {
			for _, was := range []string{x.object, x.newObject, x.mode, x.newMode} {
				had[x.path+"\x00"+was] = true
			}
		}
	}
	for _, c := range after {
		for _, x := range c.changes {
			now, asked := is[x.path]
			switch {
			case !asked:
			case x.newObject != now.newObject && had[x.path+"\x00"+x.newObject],
				now.newMode != none && x.newMode != now.newMode && (x.newMode == none || had[x.path+"\x00"+x.newMode]):
				return true, nil
			}
		}
	}
	return m.mergedAway(ctx, work, at, b)
}

// mergedAway reports whether a merge after the commit at, on the way to the main b, took a file of work from a parent that does not have at:
// the merge has it as that parent has it, and not as one that has at. So it is when a conflict is solved with the file of a side branch. The merge
// can be in a side branch too. More than maxLooks merges with such a parent are too many to ask about, and count as one.
func (m *merger) mergedAway(ctx context.Context, work map[string]changed, at, b string) (bool, error) {
	out, err := m.run(ctx, "rev-list", "--ancestry-path", "--parents", b, "^"+at)
	if err != nil {
		return false, err
	}
	has := map[string]bool{at: true} // the commits that have at in their history
	var merges [][]string            // each with its parents
	for line := range strings.Lines(out) {
		ids := strings.Fields(line)
		has[ids[0]] = true
		if len(ids) > 2 {
			merges = append(merges, ids)
		}
	}
	merges = slices.DeleteFunc(merges, func(ids []string) bool {
		return !slices.ContainsFunc(ids[1:], func(parent string) bool { return !has[parent] })
	})
	if len(merges) == 0 {
		return false, nil
	} else if len(merges) > maxLooks {
		return true, nil
	}
	var ask strings.Builder
	asked := 0
	for _, ids := range merges {
		for _, parent := range ids[1:] {
			ask.WriteString(ids[0] + " " + parent + "\n")
			asked++
		}
	}
	// With --always git answers each line, also when nothing differs.
	all, err := m.ask(ctx, ask.String(), slices.Concat([]string{"--literal-pathspecs"}, diffTree, []string{"--stdin", "--always", "--format=%H %T", "--"},
		slices.Collect(maps.Keys(work)))...)
	if err != nil {
		return false, err
	} else if len(all) != asked {
		return false, fmt.Errorf("git diff-tree answers %d of %d questions", len(all), asked)
	}
	for _, ids := range merges {
		differs := map[bool]map[string]int{true: {}, false: {}} // by whether the parent has at: how many parents have the file another way
		old := 0
		for _, parent := range ids[1:] {
			if !has[parent] {
				old++
			}
			for _, c := range all[0].changes {
				differs[has[parent]][c.path]++
			}
			all = all[1:]
		}
		for path := range differs[true] {
			if differs[false][path] < old {
				return true, nil
			}
		}
	}
	return false, nil
}

// readable is what the commit at changed since base, by path, when the operator's own repository, without the copy, has the
// two commits, their folders and the files of work as at has them. Else they would go with the copy.
func (m *merger) readable(ctx context.Context, work map[string]changed, base, at string) (map[string]changed, error) {
	theirs := repoIn{gitDir: m.operator}
	out, err := read(ctx, theirs, nil, append(diffTree, base, at)...)
	if err != nil {
		return nil, err
	}
	is, err := byPath(out)
	if err != nil {
		return nil, err
	}
	of := work
	if !sameNames(work, is) { // main has a file under another name, and any may be it
		of = is
	}
	var ask strings.Builder
	for path := range of {
		if c := is[path]; c.newMode != none && c.newMode != "160000" { // no commit of a submodule is in it
			ask.WriteString(c.newObject + "\n")
		}
	}
	return is, reader(theirs, nil).PipeIn(ctx, strings.NewReader(ask.String()), func(r io.Reader) error {
		for in := bufio.NewReader(r); ; {
			about, err := in.ReadString('\n')
			if err == io.EOF && about == "" {
				return nil
			} else if err != nil {
				return err
			}
			var object, kind string
			var size int64
			if _, err := fmt.Sscan(about, &object, &kind, &size); err != nil { // <object> missing
				return fmt.Errorf("git cat-file says %q", about)
			}
			if _, err := io.CopyN(io.Discard, in, size+1); err != nil { // and a line end
				return err
			}
		}
	}, git.NoFetchArgs("cat-file", "--batch")...)
}

// none is the mode of a file that is not there.
const none = "000000"

// sameNames reports whether each file of work is there, or gone, in is as the run left it.
func sameNames(work, is map[string]changed) bool {
	for path, w := range work {
		if c, changed := is[path]; !changed || (c.newMode == none) != (w.newMode == none) {
			return false
		}
	}
	return true
}

var diffTree = []string{"diff-tree", "-r", "--raw", "-z", "--no-abbrev", "--no-renames", "--ignore-submodules=none"}

// between is what changed from the commit base to commit, by path.
func (m *merger) between(ctx context.Context, base, commit string) (map[string]changed, error) {
	out, err := m.run(ctx, append(diffTree, base, commit)...)
	if err != nil {
		return nil, err
	}
	return byPath(out)
}

func byPath(out string) (map[string]changed, error) {
	all, err := changes(out)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	paths := map[string]changed{}
	for _, c := range all[0].changes {
		paths[c.path] = c
	}
	return paths, nil
}

// log is the commits from after base up to tip that touch a path of work, the newest first, and no more than maxLooks and one.
func (m *merger) log(ctx context.Context, work map[string]changed, base, tip string, how ...string) ([]logged, error) {
	ask := tip + "\n^" + base + "\n--\n"
	for path := range work {
		if strings.ContainsAny(path, "\n\r") { // git reads one path from a line
			return nil, fmt.Errorf("the file name %q has a line end", path)
		}
		ask += path + "\n"
	}
	all, err := m.ask(ctx, ask, append([]string{"--literal-pathspecs", "log", "--stdin",
		fmt.Sprintf("--max-count=%d", maxLooks+1), "-m", "--raw", "-z", "--no-abbrev", "--no-renames", "--format=%H %T"}, how...)...)
	var once []logged // a merge comes once for each parent
	for _, c := range all {
		if n := len(once); n > 0 && once[n-1].commit == c.commit {
			once[n-1].changes = append(once[n-1].changes, c.changes...)
		} else {
			once = append(once, c)
		}
	}
	return once, err
}

// ask is what git says of the lines in question.
func (m *merger) ask(ctx context.Context, question string, args ...string) ([]logged, error) {
	var out string
	if err := m.repo.PipeIn(ctx, strings.NewReader(question), func(r io.Reader) error {
		data, err := io.ReadAll(r)
		out = string(data)
		return err
	}, git.NoFetchArgs(append([]string{"-c", "core.commitGraph=false"}, args...)...)...); err != nil {
		return nil, err
	}
	return changes(out)
}

// logged is a commit with its tree and what it changed, a merge against each of its parents.
type logged struct {
	commit, tree string
	changes      []changed
}

// changed is a path that a commit changed, with its mode and object before and after.
type changed struct{ path, mode, object, newMode, newObject string }

// changes reads what git log --raw -z "--format=%H %T" prints, or git diff-tree, which names no commit.
func changes(out string) (all []logged, err error) {
	for fields := strings.Split(out, "\x00"); len(fields) > 1; {
		first := strings.TrimLeft(fields[0], "\n")
		about := strings.Fields(first) // :<mode> <mode> <object> <object> <status>, then the path
		switch {
		case len(about) == 5 && about[0][0] == ':':
			if len(all) == 0 {
				all = append(all, logged{})
			}
			c := &all[len(all)-1]
			c.changes = append(c.changes, changed{fields[1], about[0][1:], about[2], about[1], about[3]})
			fields = fields[2:]
		case len(about) == 2:
			all = append(all, logged{commit: about[0], tree: about[1]})
			fields = fields[1:]
		default:
			return nil, fmt.Errorf("git says %q", first)
		}
	}
	return all, nil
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
	into  string   // where the changes of held are, in words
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
	now, once := map[string]bool{}, map[string][]string{} // by main: whether it has changes of held, and the commits of it that had some
	for _, c := range commits {
		var in, out []string
		had := map[string]string{} // by main, the commit that had it all when the main has it no more
		nothing, late, lost, unread := false, false, "", ""
		for _, b := range m.mains {
			held, no, base, file := m.holds(ctx, b, c)
			if held && !no {
				work, err := m.between(ctx, base, c)
				if err == nil {
					_, err = m.readable(ctx, work, base, b.commit)
				}
				if err != nil {
					held, unread = false, fmt.Sprintf("ygg cannot read all its changes in your repository, although %s should have them", b.name)
				}
			} else if !held && file == "" {
				before := time.Now()
				within, cancel := context.WithTimeout(ctx, o.look.left)
				had[b.name], file = m.heldOnce(within, b, c)
				late = late || had[b.name] == "" && within.Err() != nil
				cancel()
				o.look.left -= time.Since(before)
				held = had[b.name] != ""
			}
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
			for _, name := range in {
				if at := had[name]; at == "" {
					now[name] = true
				} else if !slices.Contains(once[name], at) {
					once[name] = append(once[name], at)
				}
			}
		case lost != "":
			s.alone = fmt.Sprintf("A commit of it added %s and a later one took it away; its content is nowhere else", lost)
		case unread != "":
			s.alone = unread
		case late:
			s.alone = fmt.Sprintf("ygg cannot tell whether your main had its changes at an earlier time: it looks for %.0f seconds in all, and they are over", lookTime.Seconds())
			if o.look.runs > 1 {
				s.alone += ". With fewer runs at once it can look longer for each"
			}
		case len(in) > 0:
			local, fetched := in[0], out[0]
			if strings.HasPrefix(local, "origin/") {
				local, fetched = fetched, local
			}
			s.alone = fmt.Sprintf("Changes of it are in %s and not in %s, and the two have diverged: merge %s into %s, or rebase %s on it, and try again",
				in[0], out[0], fetched, local, local)
		}
	}
	s.into = where(now, once)
	return s
}

// where says in which mains the changes of squash-merged commits are, and which commit of a main had all of them before it was changed.
func where(now map[string]bool, once map[string][]string) string {
	var said []string
	if len(now) > 0 {
		said = append(said, "are in "+strings.Join(slices.Sorted(maps.Keys(now)), " and "))
	}
	for _, name := range slices.Sorted(maps.Keys(once)) {
		var at []string
		for _, commit := range once[name] {
			at = append(at, fmt.Sprintf("%.12s", commit))
		}
		said = append(said, fmt.Sprintf("were all in %s at %s and were changed there later", name, strings.Join(at, " and ")))
	}
	return strings.Join(said, ", and ")
}

// notFound is what a person is told when the default branch does not have all the changes of a commit. name is that of its ref, and
// fetched whether a remote has the branch.
func notFound(name string, fetched bool) string {
	const fate = "ygg did not find all its changes in your %s%s. They may have been merged in part, changed when they were merged, or taken back since%s"
	if name = strings.TrimPrefix(name, "origin/"); fetched {
		return fmt.Sprintf(fate, name, " (as last fetched)", ", or not fetched: run git fetch and try again")
	}
	return fmt.Sprintf(fate, name, "", "")
}

// noteMerged says that n commits of what go although their changes alone are held, and that empty ones go that have none.
func (o *only) noteMerged(what string, n, empty int, into string) {
	if n > 0 {
		o.notes = append(o.notes, fmt.Sprintf("%d commit(s) of %s were squash-merged: their changes %s, and the commits themselves go", n, what, into))
	}
	if empty > 0 {
		o.notes = append(o.notes, fmt.Sprintf("%d commit(s) of %s change nothing in the end, and go", empty, what))
	}
}
