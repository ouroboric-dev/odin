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
// program that the copy names.
func (probe) Only(p runcopy.Place, id string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), onlyWait)
	defer cancel()
	o := &only{place: p, id: id, own: filepath.Join(p.Dir, ".git")}
	runDir := run.Dir(p.Dir, id)
	if s, err := run.LoadStateToRead(runDir); err != nil {
		o.unsure("the run", err)
	} else if open, why := delivery.Undelivered(p, s, runDir); open {
		for _, w := range why {
			o.add("not delivered: " + w)
		}
	}
	var err error
	if o.recorded, err = delivery.Recorded(runDir, id); err != nil {
		o.unsure(schema.DeliveryFile, err)
	}
	if reason := realDir(o.own); reason != "" {
		o.unsure("the project", errors.New(reason))
		return o.found
	}
	o.project(ctx)
	repos, err := o.modules(ctx)
	if err != nil {
		o.unsure("the leaves", err)
	}
	for _, r := range repos {
		o.repository(ctx, r)
	}
	return o.found
}

// only is one look of Only.
type only struct {
	place    runcopy.Place
	id, own  string // own is the git folder of the project's copy
	recorded map[string]schema.DeliveredRepo
	found    []string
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
		h := repoIn{path: name, gitDir: at}
		if p, ok := paths[name]; ok {
			h.path = p
		}
		if dir := filepath.Join(o.place.Dir, h.path); realDir(dir) == "" {
			h.dir = dir
		}
		h.pushed = o.recorded[h.path].Pushed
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

// repository adds what r holds alone.
func (o *only) repository(ctx context.Context, r repoIn) {
	what := r.path
	if what == "." {
		what = "the project"
	}
	if is, err := runcopy.IsGitDir(r.gitDir); err != nil || !is {
		o.unsure(what, errors.Join(err, fmt.Errorf("%s is no git folder", r.gitDir)))
		return
	}
	if line, err := o.commits(ctx, r); err != nil {
		o.unsure(what, err)
	} else if line != "" {
		o.add(what + ": " + line)
	}
	if r.dir == "" {
		return
	}
	n, err := files(ctx, r)
	if err != nil {
		o.unsure(what, err)
	} else if n > 0 {
		o.add(fmt.Sprintf("%s: %d file(s) changed or not in git", what, n))
	}
}

// project adds what the project's own copy holds alone. The commits of its main mix documents with moves of pointers, so the
// tree that its branch would get is judged in their place (R14).
func (o *only) project(ctx context.Context) {
	c := o.place.Copy
	mine := "refs/ygg/" + o.id + "/umbrella"
	r := repoIn{path: ".", gitDir: o.own, dir: o.place.Dir, operator: c.GitDir, known: append([]string{c.Start}, c.Tips...),
		pushed: o.recorded["."].Pushed, ours: []string{copyMain, mine}}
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
		o.add("the project: documents or pins at " + at)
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
			return landed, "", nil
		}
	}
	if at, err = read(ctx, r, nil, "rev-parse", "--verify", copyMain+"^{commit}"); err != nil {
		return "", "", err
	}
	return at, "", nil
}

// commits is one line on the commits of r that are nowhere else, with their number and the refs that hold them.
func (o *only) commits(ctx context.Context, r repoIn) (string, error) {
	type ref struct{ name, commit string }
	var refs []ref
	out, err := read(ctx, r, nil, "for-each-ref", "--format=%(objectname) %(objecttype) %(refname)")
	if err != nil {
		return "", err
	}
	var odd []string // the refs of what is no commit
	for line := range strings.Lines(out) {
		f := strings.SplitN(strings.TrimSpace(line), " ", 3)
		if len(f) != 3 {
			return "", fmt.Errorf("git lists the ref %q", line)
		}
		object, kind, name := f[0], f[1], f[2]
		if slices.Contains(r.ours, name) {
			r.known = append(r.known, object)
			continue
		}
		if kind == "tag" {
			if object, err = no(read(ctx, r, nil, "rev-parse", "--verify", "--quiet", object+"^{commit}")); err != nil {
				return "", err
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
		return "", err
	}
	if head != "" && !slices.ContainsFunc(refs, func(x ref) bool { return x.commit == head }) {
		refs = append(refs, ref{"HEAD", head})
	}
	var tips []string
	for _, x := range refs {
		tips = append(tips, x.commit)
	}
	alone, err := o.alone(ctx, r, tips)
	if err != nil {
		return "", err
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
	return strings.Join(said, "; "), nil
}

// alone is the commits that tips lead to and that neither the start of the run, nor a ref of the operator's repository, nor
// a push holds. An operator's repository that cannot be read holds nothing.
func (o *only) alone(ctx context.Context, r repoIn, tips []string) (map[string]bool, error) {
	if len(tips) == 0 {
		return nil, nil
	}
	theirs, borrow := []string(nil), []string(nil)
	if is, err := runcopy.IsGitDir(r.operator); r.operator != "" && err == nil && is {
		out, err := read(ctx, repoIn{gitDir: r.operator}, nil, "rev-list", "--no-walk", "--glob=refs/*")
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

// files is how many files of r's working tree are changed or not tracked. The files that git ignores and the records of the run do
// not count.
func files(ctx context.Context, r repoIn) (int, error) {
	// git status starts the filters that the repository's config names. An empty one is none.
	names, err := no(read(ctx, r, nil, "config", "--null", "--name-only", "--get-regexp", `^filter\.`))
	if err != nil {
		return 0, err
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
		set(d+".clean", "")
		set(d+".process", "")
		set(d+".required", "false")
	}
	g.Env = append(g.Env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", n))
	out, err := g.Output(ctx, git.NoFetchArgs("status", "--porcelain", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=all")...)
	if err != nil {
		return 0, err
	}
	count := 0
	for entry := range bytes.SplitSeq(out, []byte{0}) {
		if len(entry) < 4 || r.path == "." && bytes.HasPrefix(entry[3:], []byte(".factory/")) {
			continue
		}
		count++
	}
	return count, nil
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
