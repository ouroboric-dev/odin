package runcopy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	runs "github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// File is the name of Odin's own note of a copy. It lies beside the project's copy, outside every folder that a sandbox
// mounts, and is written last: a folder with none is a copy that was never finished.
const File = "copy.json"

// Making is the name of the same note, without the tips, while the copy is made: Make writes it first and removes it when File is
// there. With it and no File, Make was cut off, and what is in the folder can be compared with what Make was about to put there. With
// neither, nobody knows what became of the copy.
const Making = "unfinished.json"

// Spec says what to copy: the project at the commit that From names (see Start), for the run Run, into the work folder.
type Spec struct {
	Work, Run, Project, From string
	// Begin, when it is set, is told what the run starts from, before Make makes anything. Its error is Make's, as it is.
	Begin func(Begin) error
	// Nested says that the run can work in a project that lists projects. The copy then has those too, each with what it lists.
	// Without it Make refuses such a project.
	Nested bool
}

// Begin is what a run starts from: the commit, its branch, "" when a commit was named, and the project file there.
type Begin struct {
	Branch, Commit string
	Umbrella       *schema.Umbrella
}

// Copy is copy.json, version 1.
type Copy struct {
	Version int             `json:"version"`
	Run     string          `json:"run"`
	Project string          `json:"project"` // the operator's
	GitDir  string          `json:"git_dir"` // the operator's, chosen when the copy was made; of a linked worktree the common one
	Start   string          `json:"start"`
	Tips    []string        `json:"tips"`   // the commits that the refs of the copy named when it was made, each once
	Branch  string          `json:"branch"` // that Start is the head of; "" when a commit was named
	Name    string          `json:"name"`   // the folder of the project's copy, beside copy.json
	Leaves  map[string]Leaf `json:"leaves"` // by path from the project: every other repository, also a project that one lists
}

// Leaf is a repository of a copy beside the project. One that the project lists has no Umbrella, and one with no Kind is a leaf.
type Leaf struct {
	Kind     schema.ChildKind `json:"kind,omitempty"`     // schema.ChildUmbrella for a project
	Umbrella string           `json:"umbrella,omitempty"` // the path from the project of the one that lists it

	Name   string   `json:"name"` // the submodule's name, in the project that lists it
	Start  string   `json:"start"`
	Tips   []string `json:"tips"`
	GitDir string   `json:"git_dir"` // the operator's; "" when it is not checked out
}

// Copies is the folder that holds the copies of all runs, and nothing else.
func Copies(work string) string { return filepath.Join(work, "runs") }

// Root is the folder of a run's copy, which holds copy.json and the project's copy.
func Root(work, run string) string { return filepath.Join(Copies(work), run) }

// GitDirIn is the git folder of the repository at path in the project's copy at dir: <its umbrella>/.git/modules/<name> for a leaf,
// and a real folder .git of its own for a project. A symbolic link on the way there is an error. The folder need not be there.
func (c *Copy) GitDirIn(dir, path string) (string, error) {
	l, ok := c.Leaves[path]
	if !ok {
		return "", fmt.Errorf("the run's copy has no repository at %q", path)
	}
	in, name := l.Umbrella, l.Name
	if l.Kind == schema.ChildUmbrella {
		in, name = path, ""
	}
	at := dir
	if in != "" {
		var err error
		if at, err = under(dir, in); err != nil {
			return "", err
		}
	}
	if name == "" {
		return filepath.Join(at, ".git"), nil
	}
	return GitDirOf(filepath.Join(at, ".git"), name)
}

// Make makes the copy of s.Project for a run, and returns it with the notes on what it leaves out. The copy shares
// nothing with the operator's repositories, which are only read, and its git folders name none of them. The project and
// each child that it lists are on a branch main at their start commit. What Make refuses, it refuses before it makes a
// folder, a work folder inside the project too, but for a leaf that is not checked out and cannot be cloned; an error
// after that removes the copy again.
func Make(ctx context.Context, s Spec) (_ *Copy, notes []string, err error) {
	if err := checkPlain(s.Run); err != nil || strings.Contains(s.Run, "/") {
		return nil, nil, fmt.Errorf("%q is no run id", s.Run)
	}
	if err := git.CheckMergeTree(ctx); err != nil { // the delivery at the end needs such a git too, and the run is paid for by then
		return nil, nil, fmt.Errorf("a run cannot work in a copy with this git: %w", err)
	}
	work, err := filepath.Abs(s.Work)
	if err != nil {
		return nil, nil, err
	}
	if err := checkPath(work); err != nil {
		return nil, nil, err
	}
	src, err := openSource(ctx, s.Project, s.From, s.Nested)
	if err != nil {
		return nil, nil, err
	}
	root := Root(work, s.Run)
	if err := src.checkOutside(ctx, root); err != nil {
		return nil, nil, err
	}
	if err := runs.CheckRecords(ctx, src.own, src.commit); err != nil {
		return nil, nil, err
	}
	origin := Address(src.origin)
	name, err := copyName(origin, src.dir)
	if err != nil {
		return nil, nil, err
	}

	c := &Copy{Version: 1, Run: s.Run, Project: src.dir, GitDir: src.common, Start: src.commit, Branch: src.branch, Name: name, Leaves: map[string]Leaf{}}
	for _, l := range src.leaves {
		of := Leaf{Name: l.name, Start: l.pin, GitDir: l.gitDir}
		if l.below != nil {
			of.Kind = schema.ChildUmbrella
		}
		if l.in.entry != nil {
			of.Umbrella = l.in.entry.path
		}
		c.Leaves[l.path] = of
	}
	note, err := c.encode()
	if err != nil {
		return nil, nil, err
	}

	if s.Begin != nil {
		if err := s.Begin(Begin{Branch: src.branch, Commit: src.commit, Umbrella: src.umbrella}); err != nil {
			return nil, nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil { //nolint:gosec // a sandbox's user goes through it
		return nil, nil, err
	}
	if err := os.Mkdir(root, 0o755); errors.Is(err, fs.ErrExist) { //nolint:gosec // likewise
		return nil, nil, fmt.Errorf("the folder of the run's copy, %s, is there already", root)
	} else if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err == nil {
			return
		}
		if left := os.RemoveAll(root); left != nil {
			err = errors.Join(err, fmt.Errorf("the unfinished copy %s could not be removed: %w", root, left))
		}
	}()

	if err := os.WriteFile(filepath.Join(root, Making), note, 0o600); err != nil {
		return nil, nil, err
	}
	project := git.Repo{GitDir: filepath.Join(root, name, ".git"), WorkTree: filepath.Join(root, name)}
	if err := clone(ctx, src.common, src.commit, project); err != nil {
		return nil, nil, err
	}
	if err := project.Exclude(".factory/"); err != nil {
		return nil, nil, err
	}
	if err := setOrigin(ctx, project, origin); err != nil {
		return nil, nil, err
	}
	for _, l := range src.leaves { // a project before what it lists
		holder := project
		if l.in.entry != nil {
			holder = l.in.entry.repo
		}
		if err := l.in.copyLeaf(ctx, holder, l); err != nil {
			return nil, nil, fmt.Errorf("the %s %s: %w", called(l.below != nil), l.path, err)
		}
		done := c.Leaves[l.path]
		if done.Tips, err = tipsOf(ctx, l.repo.GitDir); err != nil {
			return nil, nil, err
		}
		c.Leaves[l.path] = done
	}
	if c.Tips, err = tipsOf(ctx, project.GitDir); err != nil {
		return nil, nil, err
	}
	if notes, err = src.notes(ctx); err != nil {
		return nil, nil, err
	}
	if err := c.write(root); err != nil {
		return nil, nil, err
	}
	if err := os.Remove(filepath.Join(root, Making)); err != nil {
		return nil, nil, err
	}
	return c, notes, nil
}

// notInCompose is what no path of a sandbox's mount may hold: Docker Compose takes % for an escape and $ for a variable, and : ends
// a path.
const notInCompose = "%$:"

// checkPath refuses a work folder with one of notInCompose in its path, as it is given or with its links resolved. The name of the
// project's copy has none (copyName).
func checkPath(work string) error {
	at, err := resolved(work)
	if err != nil {
		return err
	}
	i := strings.IndexAny(work+at, notInCompose)
	if i < 0 {
		return nil
	}
	leads := ""
	if at != work {
		leads = " (it leads to " + at + ")"
	}
	return fmt.Errorf("the work folder %s%s has a %c in its path, and Docker Compose, which starts the sandboxes of a run, "+
		"does not take that for a part of a name: name another work folder in config.yaml", work, leads, (work + at)[i])
}

// checkOutside refuses a folder of a run that lies in the project or one of its git folders, or in another working tree
// of the project's repository, with every link resolved.
func (s *source) checkOutside(ctx context.Context, root string) error {
	at, err := resolved(root)
	if err != nil {
		return err
	}
	near := at // the nearest folder that is there
	for {
		if st, err := os.Stat(near); err == nil && st.IsDir() || near == filepath.Dir(near) {
			break
		}
		near = filepath.Dir(near)
	}
	// The git folder of a leaf lies in the project's common one, so this finds a folder in a leaf too.
	common, err := git.Run(ctx, near, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil && !saidNo(ctx, err) {
		return err
	}
	held := false
	for _, in := range []struct{ dir, path string }{{s.dir, at}, {s.own, at}, {s.common, at}, {s.common, common}} {
		if in.path == "" {
			continue // near is in no repository
		}
		dir, err := resolved(in.dir)
		if err != nil {
			return err
		}
		path, err := resolved(in.path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		held = held || err == nil && filepath.IsLocal(rel)
	}
	if held {
		return fmt.Errorf("the folder of the run's copy, %s, is inside the project or another working tree of its repository (it leads to %s): name another work folder in config.yaml", root, at)
	}
	return nil
}

// resolved is path with its links resolved. The last parts of path need not be there.
func resolved(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(path) == path {
		return real, err
	}
	above, err := resolved(filepath.Dir(path))
	return filepath.Join(above, filepath.Base(path)), err
}

// copyName is the name of the project's copy: the last part of its origin's address, or the project's folder when the
// copy has no origin. Each of notInCompose becomes _.
func copyName(origin, project string) (string, error) {
	name, from := filepath.Base(project), "its folder"
	if origin != "" {
		name, from = lastPart(origin), "the address of its origin"
	}
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(notInCompose, r) {
			return '_'
		}
		return r
	}, name)
	err := checkPlain(name)
	if err == nil && (strings.EqualFold(name, File) || strings.EqualFold(name, Making)) {
		err = fmt.Errorf("the name %q is refused: Odin's own note stands there", name)
	}
	if err != nil {
		return "", fmt.Errorf("the project's copy is named after %s: %w", from, err)
	}
	return name, nil
}

// quiet keeps the address of the source out of the logs of a copy, and git from tidying up in the background. What git fetches stays in
// packs, so an object that stands alone in a copy is not of Make (standsAlone).
var quiet = []string{"-c", "core.logAllRefUpdates=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "fetch.unpackLimit=1"}

func quietly(ctx context.Context, r git.Repo, args ...string) error {
	_, err := r.Run(ctx, slices.Concat(quiet, args)...)
	return err
}

// uploadPack reads a repository of this machine with a working tree that is always there. The git folder of a leaf names
// the leaf's own, and git goes into that even to read objects, and fails when the operator removed it. git runs this
// constant in a shell, with the path behind it in quotes.
const uploadPack = "--upload-pack=GIT_WORK_TREE=/ git-upload-pack"

// clone makes the repository to from the one at source, a git folder or an address, with main alone at commit, checked
// out, and no origin. It goes through git's transport, also for a folder, so the two share no file and to borrows no
// object. A source may hold commit in no branch, and be shallow.
func clone(ctx context.Context, source, commit string, to git.Repo) error {
	args := slices.Concat(quiet, []string{"clone", "-q", "--no-local", "--no-checkout"})
	fetch := slices.Concat(quiet, []string{"--git-dir=" + to.GitDir, "--work-tree=" + to.WorkTree, "fetch", "-q", "--no-tags",
		"--no-write-fetch-head", "--no-recurse-submodules", "--update-shallow"})
	if filepath.IsAbs(source) {
		args, fetch = append(args, uploadPack), append(fetch, uploadPack)
	}
	apart := to.GitDir != filepath.Join(to.WorkTree, ".git")
	if apart {
		if err := os.MkdirAll(filepath.Dir(to.GitDir), 0o755); err != nil { //nolint:gosec // a sandbox's user goes through it
			return err
		}
		args = append(args, "--separate-git-dir="+to.GitDir)
	}
	if _, err := git.RunAlone(ctx, "/", append(args, "--", source, to.WorkTree)...); err != nil {
		return err
	}
	if apart {
		if err := join(ctx, to); err != nil {
			return err
		}
	}
	if ok, err := has(ctx, to.GitDir, commit+"^{commit}"); err != nil {
		return err
	} else if !ok {
		if _, err := git.RunAlone(ctx, to.WorkTree, append(fetch, "--", source, commit)...); err != nil {
			return err
		}
	}
	// The clone has the branch that the source's HEAD is on. It goes first, since git can hold no main beside a main/x.
	if err := quietly(ctx, to, "checkout", "-q", "--detach", commit, "--"); err != nil {
		return err
	}
	branches, err := read(ctx, to.GitDir, "for-each-ref", "--format=%(refname:lstrip=2)", localRefs)
	if err != nil {
		return err
	}
	for _, b := range strings.Fields(branches) {
		if err := quietly(ctx, to, "branch", "-q", "-D", "--", b); err != nil {
			return err
		}
	}
	if err := quietly(ctx, to, "checkout", "-q", "-B", mainBranch); err != nil {
		return err
	}
	return quietly(ctx, to, "config", "--remove-section", "remote.origin")
}

// join ties the working tree and the git folder of a submodule together as git does, by paths from one to the other.
func join(ctx context.Context, r git.Repo) error {
	toGitDir, err := filepath.Rel(r.WorkTree, r.GitDir)
	if err != nil {
		return err
	}
	toWorkTree, err := filepath.Rel(r.GitDir, r.WorkTree)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(r.WorkTree, ".git"), []byte("gitdir: "+toGitDir+"\n"), 0o644); err != nil { //nolint:gosec // as git writes it: a sandbox's user reads it
		return err
	}
	return quietly(ctx, r, "config", "core.worktree", toWorkTree)
}

// copyLeaf copies l into project, the copy of the project s that lists it, and gives project its address.
func (s *source) copyLeaf(ctx context.Context, project git.Repo, l *leaf) error {
	var to git.Repo
	var err error
	if to.WorkTree, err = under(project.WorkTree, l.at); err != nil {
		return err
	}
	if to.GitDir, err = GitDirOf(project.GitDir, l.name); err != nil {
		return err
	}
	if l.below != nil {
		to.GitDir = filepath.Join(to.WorkTree, ".git")
	}
	address, err := setSubmodule(ctx, project, l)
	if err != nil {
		return err
	}
	if l.gitDir != "" {
		if address, err = originOf(ctx, l.gitDir); err != nil {
			return err
		}
		err = clone(ctx, l.gitDir, l.pin, to)
	} else {
		if s.origin == "" && l.relative() {
			address = filepath.Join(s.dir, l.address) // as git resolves it in a project with no origin
		}
		// git's own message can name the address.
		if err = clone(ctx, address, l.pin, to); err != nil {
			why := ""
			if !filepath.IsAbs(address) && !strings.HasPrefix(address, "https://") {
				why = " (ssh could not ask in the terminal, so a key with a passphrase needs an agent)"
			}
			err = fmt.Errorf("it is not checked out, and the commit %s could not be cloned from its address in .gitmodules%s: %s", l.pin, why, s.checkOut(l))
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	} else if err != nil {
		return err
	}
	l.repo = to
	if l.objects == "" {
		l.objects = to.GitDir
	}
	return setOrigin(ctx, to, Address(address))
}

// setSubmodule makes l an active submodule of project and returns its address there, as Address has it: the one of
// .gitmodules, and a relative one as git submodule init resolves it against project's origin.
func setSubmodule(ctx context.Context, project git.Repo, l *leaf) (string, error) {
	key := "submodule." + l.name
	if err := quietly(ctx, project, "config", key+".active", "true"); err != nil {
		return "", err
	}
	if l.relative() {
		if _, err := project.Run(ctx, "submodule", "--quiet", "init", "--", l.at); err != nil {
			return "", err
		}
		return project.Run(ctx, "config", "--get", key+".url")
	}
	address := Address(l.address)
	if address == "" {
		return "", nil
	}
	return address, quietly(ctx, project, "config", key+".url", address)
}

// originOf is the address of the remote origin of the repository of gitDir, "" when it has none. It can hold a password.
func originOf(ctx context.Context, gitDir string) (string, error) {
	urls, err := ask(ctx, gitDir, "config", "--get-all", "remote.origin.url")
	first, _, _ := strings.Cut(urls, "\n") // git fetches from the first
	return first, err
}

// setOrigin gives r the remote origin, or none when address is "".
func setOrigin(ctx context.Context, r git.Repo, address string) error {
	if address == "" {
		return nil
	}
	return quietly(ctx, r, "remote", "add", "origin", address)
}

// tipsOf is each commit that a ref of the repository of gitDir names, once.
func tipsOf(ctx context.Context, gitDir string) ([]string, error) {
	out, err := read(ctx, gitDir, "rev-list", "--no-walk", "--all")
	return slices.Compact(slices.Sorted(slices.Values(strings.Fields(out)))), err
}

// encode is the bytes of c's copy.json. A path that JSON cannot hold as it is, one that is not UTF-8,
// and a note that no reader would take are refused.
func (c *Copy) encode() ([]byte, error) {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	var back Copy
	if err := json.Unmarshal(data, &back); err != nil {
		return nil, err
	} else if !reflect.DeepEqual(*c, back) {
		return nil, errors.New("a path or a branch of the project is not UTF-8, so " + File + " cannot hold it")
	}
	if len(data) >= tree.MaxNote {
		return nil, fmt.Errorf("the project has too many refs: %s would be larger than %d MB", File, tree.MaxNote>>20)
	}
	return append(data, '\n'), nil
}

// write writes c's copy.json into root, whole or not at all.
func (c *Copy) write(root string) error {
	data, err := c.encode()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(root, "copy-*") // a name of its own, since the project's copy may have any other
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(root, File))
}
