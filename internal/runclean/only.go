package runclean

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// onlyWait bounds the look at one copy: a large one takes git some seconds.
const onlyWait = 2 * time.Minute

const copyMain = "refs/heads/main"

// Only is what the copy at p holds of run id that is nowhere else, one line for each find (change
// run-copy-and-single-repository, R24): work that was not delivered, commits that neither the operator's repository nor a
// push holds, the documents and pins of the project, and files that are changed or not tracked. What cannot be told is a
// line too, so that the copy stays. It changes nothing, neither in the copy nor in the operator's repositories, and runs no
// program that the copy names. notes is a line for each repository with commits that are nowhere else and count as held, since they
// were squash-merged (squash.go).
func (probe) Only(p runcopy.Place, id string) (found, notes []string) {
	ctx, cancel := context.WithTimeout(context.Background(), onlyWait)
	defer cancel()
	o := &only{place: p, id: id, own: filepath.Join(p.Dir, ".git"), dirs: map[string]bool{}}
	runDir := run.Dir(p.Dir, id)
	if s, err := run.LoadStateToRead(runDir); err != nil {
		o.unsure("the run", err)
	} else if open, why := delivery.Undelivered(p, s, runDir); open {
		o.add(fmt.Sprintf("not delivered (%s): %s", run.Command("", "run resume", id), strings.Join(why, "; ")))
	}
	var err error
	if o.recorded, err = delivery.Recorded(runDir, id); err != nil {
		o.unsure(schema.DeliveryFile, err)
	}
	if reason := realDir(o.own); reason != "" {
		o.unsure("the project", errors.New(reason))
		return o.found, nil
	}
	repos, err := o.modules(ctx)
	for _, r := range repos {
		if r.dir != "" {
			o.dirs[filepath.Clean(r.dir)] = true
		}
	}
	o.project(ctx)
	if err != nil {
		o.unsure("the leaves", err)
	}
	for _, r := range repos {
		o.repository(ctx, r)
	}
	return o.found, o.notes
}

// only is one look of Only.
type only struct {
	place    runcopy.Place
	id, own  string // own is the git folder of the project's copy
	recorded map[string]schema.DeliveredRepo
	dirs     map[string]bool // the working trees of the repositories that are looked at, but for the project's own
	found    []string
	notes    []string
	squash   squashed // the last look for squash merges
}

func (o *only) add(line string) { o.found = append(o.found, line) }

func (o *only) unsure(what string, err error) {
	o.add(fmt.Sprintf("%s: ygg cannot tell what is only here (%v)", what, err))
}

// repoIn is a repository of the copy with what is known to be elsewhere.
type repoIn struct {
	path     string // from the project, "." for the project itself
	gitDir   string
	dir      string // its working tree, "" for none
	operator string // the git folder of the operator's repository, "" for none
	known    []string
	pushed   string
	ours     []string // refs that are judged in another way
	main     string   // the ref of ours that hides no ref which stands behind it, "" for none
}

// name is what a person is told of r's place.
func (r repoIn) name() string {
	if r.path == "." {
		return "the project"
	}
	return r.path
}

// modules is each repository below the project, those that the run made among them.
func (o *only) modules(ctx context.Context) ([]repoIn, error) {
	paths := map[string]string{} // by name
	names, err := runcopy.SubmoduleNames(ctx, o.own, copyMain)
	for path, name := range names {
		paths[name] = path
	}
	var all []repoIn
	seen := map[string]bool{}
	for _, path := range slices.Sorted(maps.Keys(o.place.Copy.Leaves)) {
		l := o.place.Copy.Leaves[path]
		seen[l.Name] = true
		gitDir, gerr := runcopy.GitDirOf(o.own, l.Name)
		if gerr != nil {
			err = errors.Join(err, gerr)
			continue
		}
		all = append(all, repoIn{path: path, gitDir: gitDir, dir: filepath.Join(o.place.Dir, path), operator: l.GitDir,
			known: append([]string{l.Start}, l.Tips...), pushed: o.recorded[path].Pushed})
	}
	top := filepath.Join(o.own, "modules")
	werr := filepath.WalkDir(top, func(at string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.Type()&fs.ModeSymlink != 0 {
			return errors.New(symlink(at, at))
		}
		if !e.IsDir() || at == top {
			return nil
		}
		if is, err := runcopy.IsGitDir(filepath.Dir(at)); err != nil {
			return err
		} else if is && e.Name() != "modules" {
			return fs.SkipDir // a part of a git folder, but for the one of its own submodules
		}
		is, err := runcopy.IsGitDir(at)
		if err != nil || !is {
			return err
		}
		name, err := filepath.Rel(top, at)
		if err != nil || seen[name] {
			return err
		}
		h := repoIn{path: strings.ReplaceAll(name, "/modules/", "/"), gitDir: at}
		if p, ok := paths[name]; ok {
			h.path, h.pushed = p, o.recorded[p].Pushed
		} else if p := o.checkout(ctx, at); p != "" { // of a leaf of a leaf, or of one that main does not have
			h.path = p
		}
		if dir := filepath.Join(o.place.Dir, h.path); realDir(dir) == "" {
			h.dir = dir
		}
		if g, err := runcopy.GitDirOf(o.place.Copy.GitDir, name); err == nil {
			h.operator = g
		}
		all = append(all, h)
		return nil
	})
	if errors.Is(werr, fs.ErrNotExist) {
		if _, serr := os.Lstat(top); errors.Is(serr, fs.ErrNotExist) {
			werr = nil // a project with no leaf
		}
	}
	return all, errors.Join(err, werr)
}

// checkout is the folder that the repository of gitDir says is its working tree, from the project, "" for none in the project.
func (o *only) checkout(ctx context.Context, gitDir string) string {
	at, err := no(read(ctx, repoIn{gitDir: gitDir}, nil, "config", "--get", "core.worktree"))
	if err != nil || at == "" {
		return ""
	}
	if !filepath.IsAbs(at) {
		at = filepath.Join(gitDir, at)
	}
	path, err := filepath.Rel(o.place.Dir, at)
	if err != nil || path == "." || !filepath.IsLocal(path) {
		return ""
	}
	return path
}

// repository adds what r holds alone.
func (o *only) repository(ctx context.Context, r repoIn) {
	what := r.name()
	if is, err := runcopy.IsGitDir(r.gitDir); err != nil || !is {
		o.unsure(what, errors.Join(err, fmt.Errorf("%s is no git folder", r.gitDir)))
		return
	}
	if line, alone, err := o.commits(ctx, r); err != nil {
		o.unsure(what, err)
	} else if line != "" {
		o.add(what + ": " + line + o.whyAlone(ctx, r, alone[o.recorded[r.path].Landed]))
	}
	if trees, err := linked(r.gitDir); err != nil {
		o.unsure(what, err)
	} else if len(trees) > 0 {
		o.add(fmt.Sprintf("%s: %d linked working tree(s), which ygg does not look into: %s", what, len(trees), firstOf(trees)))
	}
	aside, err := setAside(r.gitDir)
	if err != nil {
		o.unsure(what, err)
	}
	for _, line := range aside {
		o.add(what + ": " + line)
	}
	if r.dir == "" {
		return
	}
	if info, err := os.Lstat(filepath.Join(r.dir, ".git")); err == nil && info.IsDir() && r.path != "." {
		o.add(what + ": its .git is a folder, which ygg did not make")
	}
	if changed, err := o.files(ctx, r); err != nil {
		o.unsure(what, err)
	} else if len(changed) > 0 {
		o.add(fmt.Sprintf("%s: %d file(s) changed or not in git: %s", what, len(changed), firstOf(changed)))
	}
	hidden, others, err := o.index(ctx, r)
	if err != nil {
		o.unsure(what, err)
	}
	if len(hidden) > 0 {
		o.add(fmt.Sprintf("%s: ygg cannot tell: %d file(s) are hidden from git status: %s", what, len(hidden), firstOf(hidden)))
	}
	if len(others) > 0 {
		o.add(fmt.Sprintf("%s: files in %s, which git has as a repository of its own and which ygg does not look into", what, firstOf(others)))
	}
}

// firstOf is the first three of names, and how many more there are.
func firstOf(names []string) string {
	const most = 3
	if len(names) <= most {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:most], ", "), len(names)-most)
}

// whyAlone is what a person is told of commits of r that are nowhere else: with landed, when the work that landed is one of them, that
// it was delivered once and its branch is gone, and what the look for a squash merge found.
func (o *only) whyAlone(ctx context.Context, r repoIn, landed bool) string {
	said := ""
	if landed && o.branchGone(ctx, r) {
		said = fmt.Sprintf(", delivered as %s, and that branch is gone", run.Branch(o.id))
	}
	switch {
	case o.squash.apart != "":
		said += ". " + o.squash.apart
	case said != "" && o.squash.why != "":
		said += ". " + o.squash.why
	}
	return said
}

// branchGone reports whether the work in r was delivered and its branch is not in the operator's repository any more.
func (o *only) branchGone(ctx context.Context, r repoIn) bool {
	if is, err := runcopy.IsGitDir(r.operator); o.recorded[r.path].State != "delivered" || r.operator == "" || err != nil || !is {
		return false
	}
	at, err := no(read(ctx, repoIn{gitDir: r.operator}, nil, "rev-parse", "--verify", "--quiet", "refs/heads/"+run.Branch(o.id)))
	return err == nil && at == ""
}

// setAside is a line for each command of git in the repository of gitDir that has not ended and that may hold changes of its own.
func setAside(gitDir string) (lines []string, err error) {
	for _, x := range [][2]string{{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_AUTOSTASH", "merge"}} {
		if _, serr := os.Lstat(filepath.Join(gitDir, x[0])); serr == nil {
			lines = append(lines, fmt.Sprintf("a %s that has not ended (%s), and ygg does not look into what git set aside for it", x[1], x[0]))
		} else if !errors.Is(serr, fs.ErrNotExist) {
			err = errors.Join(err, serr)
		}
	}
	return lines, err
}

// linked is the working trees that were linked to the repository of gitDir, by their folders. Such a tree has a HEAD and files of
// its own, and is of no use without the repository.
func linked(gitDir string) (trees []string, err error) {
	at := filepath.Join(gitDir, "worktrees")
	entries, err := os.ReadDir(at)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, e := range entries {
		tree := filepath.Join(at, e.Name())
		if data, err := os.ReadFile(filepath.Join(tree, "gitdir")); err == nil { //nolint:gosec // it is only named
			to := strings.TrimSpace(string(data))
			if !filepath.IsAbs(to) {
				to = filepath.Join(tree, to)
			}
			tree = filepath.Dir(to)
		}
		trees = append(trees, tree)
	}
	return trees, err
}

// project adds what the project's own copy holds alone. The commits of its main mix documents with moves of pointers, so the
// tree that its branch would get is judged in their place (R14).
func (o *only) project(ctx context.Context) {
	c := o.place.Copy
	mine := "refs/ygg/" + o.id + "/umbrella"
	r := repoIn{path: ".", gitDir: o.own, dir: o.place.Dir, operator: c.GitDir, known: append([]string{c.Start}, c.Tips...),
		pushed: o.recorded["."].Pushed, ours: []string{copyMain, mine}, main: copyMain}
	if is, err := runcopy.IsGitDir(r.gitDir); err != nil || !is {
		o.unsure("the project", errors.Join(err, fmt.Errorf("%s is no git folder", r.gitDir)))
		return
	}
	switch at, why, err := o.documents(ctx, r); {
	case err != nil:
		o.unsure("the project's documents and pins", err)
	case why != "":
		o.add("the project's documents and pins: " + why)
	case at != "":
		o.add("the project: documents or pins at " + at + o.whyAlone(ctx, r, at == o.recorded["."].Landed))
	}
	o.repository(ctx, r)
}

// documents is the commit of the copy whose documents and pins no commit elsewhere has, or why no branch can have them; both
// are "" when there are none.
func (o *only) documents(ctx context.Context, r repoIn) (at, why string, err error) {
	scratch, err := os.MkdirTemp("", "ygg-rm-*")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(scratch)
	tree, why, err := delivery.UmbrellaTree(ctx, o.place, o.id, o.recorded, scratch)
	if err != nil || why != "" {
		return "", why, err
	}
	treeOf := func(commit string) (string, error) {
		return read(ctx, r, nil, "rev-parse", "--verify", commit+"^{tree}")
	}
	start, err := treeOf(o.place.Copy.Start)
	if err != nil || start == tree {
		return "", "", err
	}
	if landed := o.recorded["."].Landed; landed != "" {
		// The commit is in the copy unless the copy was put together again; it is then compared with nothing.
		if have, err := treeOf(landed); err == nil && have == tree {
			alone, err := o.alone(ctx, r, []string{landed})
			if err != nil || len(alone) == 0 {
				return "", "", err
			}
			o.squash = o.merged(ctx, r, []string{landed})
			if len(o.squash.held)+len(o.squash.empty) > 0 {
				o.noteMerged("the project", len(alone), 0, o.squash.into) // it has documents or pins, so it is not empty
				return "", "", nil
			}
			return landed, "", nil
		}
	}
	if at, err = read(ctx, r, nil, "rev-parse", "--verify", copyMain+"^{commit}"); err != nil {
		return "", "", err
	}
	return at, "", nil
}

// commits is one line on the commits of r that are nowhere else, with their number and the refs that hold them, and these commits.
func (o *only) commits(ctx context.Context, r repoIn) (string, map[string]bool, error) {
	type ref struct{ name, commit string }
	var refs []ref
	out, err := read(ctx, r, nil, "for-each-ref", "--format=%(objectname) %(objecttype) %(refname)")
	if err != nil {
		return "", nil, err
	}
	var odd []string // the refs of what is no commit
	main := ""
	for line := range strings.Lines(out) {
		f := strings.SplitN(strings.TrimSpace(line), " ", 3)
		if len(f) != 3 {
			return "", nil, fmt.Errorf("git lists the ref %q", line)
		}
		object, kind, name := f[0], f[1], f[2]
		if slices.Contains(r.ours, name) {
			if name == r.main {
				main = object
			} else {
				r.known = append(r.known, object)
			}
			continue
		}
		if kind == "tag" {
			if object, err = no(read(ctx, r, nil, "rev-parse", "--verify", "--quiet", object+"^{commit}")); err != nil {
				return "", nil, err
			}
		}
		switch {
		case (kind == "commit" || kind == "tag") && object != "":
			refs = append(refs, ref{name, object})
		case !hasObject(ctx, r.operator, f[0]):
			odd = append(odd, quote(name))
		}
	}
	head, err := no(read(ctx, r, nil, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"))
	if err != nil {
		return "", nil, err
	}
	if head != "" && !slices.ContainsFunc(refs, func(x ref) bool { return x.commit == head }) {
		refs = append(refs, ref{"HEAD", head})
	}
	behind := map[string]bool{} // the refs that main has passed: what they hold may be gone from its files
	if main != "" {
		out, err := read(ctx, r, nil, "for-each-ref", "--merged="+main, "--format=%(refname)")
		if err != nil {
			return "", nil, err
		}
		for _, name := range strings.Fields(out) {
			behind[name] = true
		}
	}
	var tips, passed []string
	for _, x := range refs {
		if !behind[x.name] {
			tips = append(tips, x.commit)
		} else if x.commit != main {
			passed = append(passed, x.commit)
		}
	}
	// The commits of the refs that no other place holds, when the commits held and their history do not count.
	count := func(held []string) (map[string]bool, error) {
		all, r := map[string]bool{}, r
		r.known = slices.Concat(r.known, held)
		for _, tips := range [][]string{passed, tips} {
			alone, err := o.alone(ctx, r, tips)
			if err != nil {
				return nil, err
			}
			maps.Copy(all, alone)
			if main != "" {
				r.known = append(r.known, main)
			}
		}
		return all, nil
	}
	o.squash = squashed{}
	alone, err := count(nil)
	if err != nil {
		return "", nil, err
	}
	if len(alone) > 0 {
		var ends []string
		for _, x := range refs {
			if alone[x.commit] && !slices.Contains(ends, x.commit) {
				ends = append(ends, x.commit)
			}
		}
		o.squash = o.merged(ctx, r, ends)
		all, merged := len(alone), 0
		if len(o.squash.held) > 0 {
			if alone, err = count(o.squash.held); err != nil {
				return "", nil, err
			}
			merged = all - len(alone)
		}
		if len(o.squash.empty) > 0 {
			if alone, err = count(slices.Concat(o.squash.held, o.squash.empty)); err != nil {
				return "", nil, err
			}
		}
		o.noteMerged(r.name(), merged, all-merged-len(alone), o.squash.into)
	}
	var at []string
	for _, x := range refs {
		if alone[x.commit] {
			at = append(at, fmt.Sprintf("%s (%.12s)", quote(x.name), x.commit))
		}
	}
	var said []string
	if len(alone) > 0 {
		said = append(said, fmt.Sprintf("%d commit(s), at %s", len(alone), strings.Join(at, ", ")))
	}
	if len(odd) > 0 {
		said = append(said, "what "+strings.Join(odd, ", ")+" names")
	}
	return strings.Join(said, "; "), alone, nil
}

// alone is the commits that tips lead to and that neither the start of the run, nor a branch, a tag or a remote-tracking ref of the
// operator's repository, nor a push holds. Any other ref there, as of a bisect or a stash, goes without a word. An operator's repository that cannot be read holds nothing.
func (o *only) alone(ctx context.Context, r repoIn, tips []string) (map[string]bool, error) {
	if len(tips) == 0 {
		return nil, nil
	}
	theirs, borrow := []string(nil), []string(nil)
	if is, err := runcopy.IsGitDir(r.operator); r.operator != "" && err == nil && is {
		out, err := read(ctx, repoIn{gitDir: r.operator}, nil, "rev-list", "--no-walk", "--branches", "--tags", "--remotes")
		if err == nil {
			theirs, borrow = strings.Fields(out), []string{filepath.Join(r.operator, "objects")}
		}
	}
	list := func(theirs, borrow []string) (map[string]bool, error) {
		var in strings.Builder
		for _, t := range tips {
			fmt.Fprintln(&in, t)
		}
		known := slices.Concat(r.known, theirs)
		if r.pushed != "" {
			// A commit that is in neither repository cannot say what it holds.
			if at, err := no(read(ctx, r, borrow, "rev-parse", "--verify", "--quiet", r.pushed+"^{commit}")); err != nil {
				return nil, err
			} else if at != "" {
				known = append(known, at)
			}
		}
		for _, k := range known {
			fmt.Fprintln(&in, "^"+k)
		}
		out := map[string]bool{}
		err := reader(r, borrow).PipeIn(ctx, strings.NewReader(in.String()), func(from io.Reader) error {
			data, err := io.ReadAll(from)
			for _, c := range strings.Fields(string(data)) {
				out[c] = true
			}
			return err
		}, git.NoFetchArgs("-c", "core.commitGraph=false", "rev-list", "--stdin")...)
		return out, err
	}
	all, err := list(theirs, borrow)
	if err != nil && borrow != nil && ctx.Err() == nil {
		return list(nil, nil)
	}
	return all, err
}

// files is the files of r's working tree that are changed or not tracked. The files that git ignores, the records of the run
// and the lock files of ygg do not count.
func (o *only) files(ctx context.Context, r repoIn) ([]string, error) {
	// git status starts the filters that the repository's config names. An empty one is none.
	names, err := no(read(ctx, r, nil, "config", "--null", "--name-only", "--get-regexp", `^filter\.`))
	if err != nil {
		return nil, err
	}
	g := reader(r, nil)
	n := 0
	set := func(key, value string) {
		g.Env = append(g.Env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n, key), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, value))
		n++
	}
	drivers := map[string]bool{}
	for key := range strings.SplitSeq(names, "\x00") {
		if i := strings.LastIndex(key, "."); i > len("filter") {
			drivers[key[:i]] = true
		}
	}
	for _, d := range slices.Sorted(maps.Keys(drivers)) {
		set(d+".clean", "") // git 2.56 runs no clean beside a process that is set, also to nothing: this line does not lean on it
		set(d+".process", "")
		set(d+".required", "false")
	}
	g.Env = append(g.Env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", n))
	out, err := g.Output(ctx, git.NoFetchArgs("status", "--porcelain", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=all")...)
	if err != nil {
		return nil, err
	}
	records := run.Dir("", o.id) + "/"
	locks := filepath.Join(".factory", "locks") + "/"
	var changed []string
	for entry := range bytes.SplitSeq(out, []byte{0}) {
		if len(entry) < 4 {
			continue
		}
		path := string(entry[3:])
		if r.path == "." && (strings.HasPrefix(path, records) || strings.HasPrefix(path, locks) && strings.HasSuffix(path, ".lock")) {
			continue
		}
		changed = append(changed, path)
	}
	return changed, nil
}

// index is what git status does not say of r's working tree, by the index: the files on the disk that a flag of the index hides
// from it, and the folders with files that the index has as a repository, and that are none of those that are looked at.
func (o *only) index(ctx context.Context, r repoIn) (hidden, others []string, err error) {
	out, err := reader(r, nil).Output(ctx, git.NoFetchArgs("ls-files", "-v", "--stage", "-z")...)
	if err != nil {
		return nil, nil, err
	}
	for entry := range strings.SplitSeq(string(out), "\x00") {
		about, path, ok := strings.Cut(entry, "\t") // <flag> <mode> <object> <stage>
		if !ok {
			continue
		}
		at := filepath.Join(r.dir, path)
		repository := strings.Contains(about, " 160000 ")
		if flag := about[0]; !repository && flag != 'S' && (flag < 'a' || flag > 'z') || repository && o.dirs[at] {
			continue
		}
		info, err := os.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		} else if err != nil {
			return hidden, others, err
		}
		if !repository {
			hidden = append(hidden, path)
			continue
		}
		if info.IsDir() {
			inside, err := os.ReadDir(at)
			if err != nil {
				return hidden, others, err
			}
			if len(inside) == 0 {
				continue
			}
		}
		others = append(others, path)
	}
	return hidden, others, nil
}

// reader is the repository r for git commands that only read, with the objects in the folders borrow beside its own.
func reader(r repoIn, borrow []string) git.Repo {
	tree := r.dir
	if tree == "" {
		tree = r.gitDir
	}
	// A graft would let the copy say that a commit of the run is older than its start.
	g := git.Repo{GitDir: r.gitDir, WorkTree: tree, Env: append(slices.Clone(git.NoFetchEnv), "GIT_GRAFT_FILE=/dev/null")}
	if len(borrow) > 0 {
		g.Env = append(g.Env, git.BorrowFrom(borrow...))
	}
	return g
}

func read(ctx context.Context, r repoIn, borrow []string, args ...string) (string, error) {
	return reader(r, borrow).Run(ctx, git.NoFetchArgs(args...)...)
}

// no turns the exit code 1, with which git says "none", into "".
func no(out string, err error) (string, error) {
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	return out, err
}

// hasObject reports whether the repository of gitDir has the object.
func hasObject(ctx context.Context, gitDir, object string) bool {
	if gitDir == "" {
		return false
	}
	_, err := read(ctx, repoIn{gitDir: gitDir}, nil, "cat-file", "-e", object)
	return err == nil
}
