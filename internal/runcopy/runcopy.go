// Package runcopy makes a run's own copy of a project (change run-copy-and-single-repository): a full clone of the
// project and of each leaf it lists, made from the operator's own repositories, which are only read. No git command here
// finds a repository through a leaf's .git file, which the leaf's code can rewrite: Odin names the git folder.
package runcopy

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
)

const (
	originHead  = "refs/remotes/origin/HEAD"
	originRefs  = "refs/remotes/origin/"
	localRefs   = "refs/heads/"
	mainBranch  = "main" // the branch of a project with no remote, and of every repository of a copy
	projectPath = "."    // how the project itself is named beside its leaves
)

// Start is the commit that a run of the project starts from, and its branch. With no from it is the head of the default
// branch, the one that origin's HEAD names: the local branch, or the remote-tracking one when there is none. With no
// remote it is main. from is any commit of the project's repository, by id, branch or tag; branch is "" when it names no
// local branch. The commit must hold the project file. Start fetches nothing.
func Start(ctx context.Context, project, from string) (branch, commit string, err error) {
	p, err := openProject(ctx, project)
	if err != nil {
		return "", "", err
	}
	return p.start(ctx, from)
}

func (p *project) start(ctx context.Context, from string) (branch, commit string, err error) {
	if from == "" {
		branch, commit, err = defaultBranch(ctx, p.own)
		if err == nil && commit == "" {
			err = fmt.Errorf("the project %s %s: name the commit to start from with --from", p.dir, branch)
		}
	} else {
		branch, commit, err = named(ctx, p.own, from)
	}
	if err != nil {
		return "", "", err
	}
	if ok, err := has(ctx, p.own, commit+":"+schema.UmbrellaFile); err != nil {
		return "", "", err
	} else if !ok {
		at := "the branch " + branch
		if branch == "" {
			at = from
		}
		return "", "", fmt.Errorf("the project's %s is not in %s (commit %s), so no run can start there: commit it there, or name another commit with --from",
			schema.UmbrellaFile, at, commit)
	}
	return branch, commit, nil
}

// defaultBranch is the default branch of the repository of gitDir and its head, by the rule of Start. With no such
// branch commit is "", and branch is what is missing instead.
func defaultBranch(ctx context.Context, gitDir string) (branch, commit string, err error) {
	branch, remote, missing, err := defaultName(ctx, gitDir)
	if err != nil || missing != "" {
		return missing, "", err
	}
	refs := []string{localRefs + branch}
	if remote {
		refs = append(refs, originRefs+branch)
	}
	for _, ref := range refs {
		if commit, err = resolve(ctx, gitDir, ref); err != nil || commit != "" {
			return branch, commit, err
		}
	}
	if remote {
		return "has no branch " + branch + ", the default one of origin", "", nil
	}
	return "has no remote and no branch " + branch, "", nil
}

// defaultName is the name of the default branch of the repository of gitDir, by the rule of Start, and whether origin
// gives it. missing says why there is none.
func defaultName(ctx context.Context, gitDir string) (branch string, remote bool, missing string, err error) {
	remotes, err := read(ctx, gitDir, "remote")
	if err != nil {
		return "", false, "", err
	}
	if remotes == "" {
		return mainBranch, false, "", nil
	}
	if !slices.Contains(strings.Split(remotes, "\n"), "origin") {
		return "", false, "has remotes and none is named origin, so its default branch is not known", nil
	}
	head, err := ask(ctx, gitDir, "symbolic-ref", "--quiet", originHead)
	if err != nil {
		return "", false, "", err
	}
	branch, ok := strings.CutPrefix(head, originRefs)
	if !ok {
		return "", false, "has an origin that names no default branch (git remote set-head origin --auto asks it)", nil
	}
	return branch, true, "", nil
}

// Fetched is what the operator's repository of gitDir last fetched from origin: the head of the default branch, and that
// of branch, "" when origin has no such branch there. A local branch of either name is not read, for it can be ahead. In
// a repository with no remote they are its own main and its own branch. Fetched fetches nothing.
func Fetched(ctx context.Context, gitDir, branch string) (head, tip string, err error) {
	d, err := fetchedDefault(ctx, gitDir)
	if err != nil {
		return "", "", err
	}
	if d.missing != "" {
		return "", "", fmt.Errorf("the repository %s %s", gitDir, d.missing)
	}
	tip, err = resolve(ctx, gitDir, d.refs+branch)
	return d.head, tip, err
}

// fetched is the default branch of a repository as it last fetched it.
type fetched struct {
	refs    string // where its branches are: those of origin, or its own in a repository with no remote
	name    string
	head    string
	missing string // why there is none, to follow the name of the repository; then head is ""
}

func fetchedDefault(ctx context.Context, gitDir string) (fetched, error) {
	d := fetched{refs: localRefs}
	name, remote, missing, err := defaultName(ctx, gitDir)
	if err != nil {
		return d, err
	}
	d.name, d.missing = name, missing
	if remote {
		d.refs = originRefs
	}
	if missing == "" {
		if d.head, err = resolve(ctx, gitDir, d.refs+name); err == nil && d.head == "" {
			d.missing = fmt.Sprintf("has no %q", strings.TrimPrefix(d.refs+name, "refs/"))
		}
	}
	return d, err
}

// named is the commit that from names, and the local branch when from is the name of one.
func named(ctx context.Context, gitDir, from string) (branch, commit string, err error) {
	if !strings.HasPrefix(from, "-") {
		if commit, err = resolve(ctx, gitDir, from); err != nil {
			return "", "", err
		}
	}
	if commit == "" {
		return "", "", fmt.Errorf("--from %q names no commit of the project's repository", from)
	}
	ref, err := ask(ctx, gitDir, "rev-parse", "--symbolic-full-name", "--verify", "--quiet", "--end-of-options", from)
	if err != nil {
		return "", "", err
	}
	if b, ok := strings.CutPrefix(ref, localRefs); ok {
		branch = b
	}
	return branch, commit, nil
}

// project is the operator's project as a copy needs it.
type project struct {
	dir string
	own string // the git folder of this working tree
	// common is the one that holds the refs and objects. It differs from own in a linked worktree alone, and stays when
	// that worktree is removed.
	common string
}

// openProject finds the git folder of the project at dir. dir must be the top of a repository.
func openProject(ctx context.Context, dir string) (*project, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	out, err := git.Run(ctx, abs, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	if err != nil {
		return nil, fmt.Errorf("the project %s is in no git repository: %w", abs, err)
	}
	own, common, ok := strings.Cut(out, "\n")
	if !ok || strings.Contains(common, "\n") {
		return nil, fmt.Errorf("the git folder of the project %q is not understood", abs)
	}
	if prefix, err := git.Run(ctx, abs, "rev-parse", "--show-prefix"); err != nil {
		return nil, err
	} else if prefix != "" {
		return nil, fmt.Errorf("the project %s is a folder inside a repository, and not the top of one", abs)
	}
	return &project{dir: abs, own: own, common: common}, nil
}

// at is the repository of gitDir with no working tree named. A partial clone fetches nothing that it lacks, and no command
// may use the network.
func at(gitDir string) git.Repo {
	return git.Repo{GitDir: gitDir, WorkTree: gitDir, Env: git.NoFetchEnv}
}

// read is the output of a git command that only reads the repository of gitDir.
func read(ctx context.Context, gitDir string, args ...string) (string, error) {
	return at(gitDir).Run(ctx, args...)
}

// ask is read for a question that git answers with an exit code of its own: the answer is "" when git says no.
func ask(ctx context.Context, gitDir string, args ...string) (string, error) {
	out, err := read(ctx, gitDir, args...)
	if saidNo(ctx, err) {
		return "", nil
	}
	return out, err
}

// saidNo tells a git that ran and answered no from one that was killed or could not start.
func saidNo(ctx context.Context, err error) bool {
	var exit *exec.ExitError
	return ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() > 0
}

// resolve is the id of the commit that name names in the repository of gitDir, "" when it names none.
func resolve(ctx context.Context, gitDir, name string) (string, error) {
	return ask(ctx, gitDir, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
}

// has reports whether the repository of gitDir holds object.
func has(ctx context.Context, gitDir, object string) (bool, error) {
	_, err := read(ctx, gitDir, "cat-file", "-e", object)
	if saidNo(ctx, err) {
		return false, nil
	}
	return err == nil, err
}
