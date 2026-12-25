package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/git"
	projects "github.com/ouroboric-dev/odin/internal/project"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// runProject is the project of a new run: the folder --project names, else the nearest one at or above the current
// folder. Its project file is loaded here, so that one that cannot be read is refused by its name: tree.FindRoot takes
// a link to nothing for a plain folder.
func runProject(f *flags) (string, error) {
	var dir string
	var err error
	if f.set["project"] {
		dir, err = projects.At(f.project)
	} else if dir, err = projects.Find("."); err != nil {
		err = fmt.Errorf("%w; give --project", err)
	}
	if err != nil {
		return "", err
	}
	if _, err := schema.LoadUmbrella(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// runConfig is the path of the factory.yaml a new run reads: the one --config names, else the current folder's, else
// the work folder's. Only a file that is not there is passed over: a factory.yaml in the current folder that cannot be
// read or does not load is the run's to refuse, and never a reason to read the other.
func runConfig(f *flags) (string, error) {
	if f.set["config"] {
		return f.config, nil
	}
	here, err := filepath.Abs("factory.yaml")
	if err != nil {
		return "", err
	}
	if !missing(here) {
		return here, nil
	}
	work, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	if err != nil {
		return "", fmt.Errorf("there is no %s, and no work folder to look in (%w): run ygg init, or give --config", here, err)
	}
	inWork := filepath.Join(work, "factory.yaml")
	if inWork == here {
		return "", fmt.Errorf("there is no %s, in the current folder, which is the work folder too; give --config", here)
	}
	if missing(inWork) {
		return "", fmt.Errorf("there is no factory.yaml: neither %s nor %s is there; give --config", here, inWork)
	}
	return inWork, nil
}

// missing reports whether nothing is at path. A link to nothing is something.
func missing(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// committedConfig refuses a factory.yaml that ygg run, or ygg run clean --workspace, found with no --config inside a project, the run's or another, unless
// its bytes are those at HEAD of the repository that holds it, and HEAD is on no run's branch: a run works in the
// project, so any other may be a session's. The rest of the command then parses these bytes alone, until done is called.
// T022 takes this out, when no run works in the operator's project any more.
func committedConfig(ctx context.Context, file string) (done func(), err error) {
	refuse := func(format string, a ...any) (func(), error) {
		return nil, fmt.Errorf("%s is not used: %s; name it with --config <path> to use it as it is", file, fmt.Sprintf(format, a...))
	}
	folder, err := filepath.EvalSymlinks(filepath.Dir(file))
	if err != nil {
		return refuse("its folder cannot be read: %v", err)
	}
	above, err := projectsAbove(folder)
	if err != nil {
		return refuse("%v", err)
	}
	// As it is named: a link in a project may lead out of it.
	if named, err := projects.Find(filepath.Dir(file)); err == nil {
		if named, err = filepath.EvalSymlinks(named); err != nil || !slices.Contains(above, named) {
			return refuse("a symbolic link in the project leads to it")
		}
	} else if !errors.Is(err, projects.ErrNone) {
		return refuse("%v", err)
	}
	if len(above) == 0 {
		return func() {}, nil
	}
	resolved := filepath.Join(folder, filepath.Base(file))
	for _, p := range above {
		if rel, _ := inside(p, resolved); strings.HasPrefix(rel, ".factory"+string(filepath.Separator)) {
			return refuse("it lies below .factory/ of the project %s, where runs keep their files", p)
		}
	}
	if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() {
		return refuse("it is a symbolic link, or no regular file")
	}
	n, err := nodeOf(ctx, above, resolved)
	if err != nil {
		return refuse("the git repository that holds it cannot be found: %s", oneLine(err.Error()))
	}
	if !n.Present {
		return refuse("it is not committed: %s is not checked out", n.Path)
	}
	rel, _ := inside(n.Dir, resolved)
	// An object that a partial clone lacks is not fetched: a fetch starts the programs that the repository's config names.
	repo := git.Repo{GitDir: n.GitDir, WorkTree: n.Dir, Env: []string{"GIT_NO_LAZY_FETCH=1"}}
	head, err := repo.Run(ctx, "rev-parse", "--symbolic-full-name", "HEAD")
	if err == nil {
		_, err = repo.Run(ctx, "rev-parse", "--verify", "HEAD^{commit}")
	}
	if err != nil {
		return refuse("git cannot say what is committed: %s", oneLine(err.Error()))
	}
	if branch := strings.TrimPrefix(head, "refs/heads/"); strings.HasPrefix(branch, run.Branch("")) {
		return refuse("its repository is on %s, the branch of a run; switch back to your own branch first", branch)
	}
	data, err := os.ReadFile(file) //nolint:gosec // the config of the operator's folder
	if err != nil {
		return refuse("it cannot be read: %v", err)
	}
	if committed, err := repo.Output(ctx, "cat-file", "blob", "HEAD:"+filepath.ToSlash(rel)); err != nil {
		return refuse("it is not committed at HEAD of its repository, or its content is not in this clone")
	} else if !bytes.Equal(committed, data) {
		return refuse("it differs from the one committed at HEAD of its repository")
	}
	return credentials.Expect(file, data), nil
}

// projectsAbove is every folder at or above dir that holds a project file, the outermost first.
func projectsAbove(dir string) ([]string, error) {
	var above []string
	for {
		p, err := projects.Find(dir)
		if errors.Is(err, projects.ErrNone) {
			return above, nil
		} else if err != nil {
			return nil, err
		}
		above = append([]string{p}, above...)
		if dir = filepath.Dir(p); dir == p {
			return above, nil
		}
	}
}

// nodeOf is the node of the tree whose repository holds file. above is the projects above the file, asked from the
// outermost whether they list a folder that holds it as a leaf: such a folder is a leaf, also when a session wrote a
// project file into it. No more is asked of a project that does not, such as one with no repository. Else the file is
// the innermost project's own. The git folder is the one that the umbrella above holds, never what a leaf's own .git
// file says, and nothing is checked out.
func nodeOf(ctx context.Context, above []string, file string) (tree.Node, error) {
	project, leaf := above[len(above)-1], ""
	for _, p := range above {
		u, err := schema.LoadUmbrella(p)
		if err != nil {
			return tree.Node{}, err
		}
		paths := u.Paths()
		i := slices.IndexFunc(paths, func(c string) bool { _, in := inside(filepath.Join(p, c), file); return in })
		if i < 0 {
			continue
		}
		if u.Children[paths[i]].Kind == schema.ChildLeaf {
			project, leaf = p, paths[i]
			break
		}
		if !slices.Contains(above, filepath.Join(p, paths[i])) {
			return tree.Node{}, fmt.Errorf("%s lists %s as an umbrella, and it holds no %s", p, paths[i], schema.UmbrellaFile)
		}
	}
	root, at, err := tree.FindRoot(ctx, project)
	if err != nil {
		return tree.Node{}, err
	}
	return tree.Locate(ctx, root, filepath.Join(at, leaf))
}

// inside is path from dir, and whether it lies in dir.
func inside(dir, path string) (string, bool) {
	rel, err := filepath.Rel(dir, path)
	return rel, err == nil && filepath.IsLocal(rel)
}

// continued settles the config that a command goes on with in run id, before it decides or sends anything: the one that
// --config names, which the run then records, else the run's own (run.KeptConfig). Until done is called, the command parses
// the bytes that were checked.
func (c *command) continued(f *flags, id string) (done func(), err error) {
	if f.set["config"] {
		f.config, err = filepath.Abs(f.config)
		return func() {}, err
	}
	if !run.ValidID(id) {
		return func() {}, nil
	}
	s, err := run.LoadState(run.Dir(f.project, id))
	if err != nil {
		return func() {}, nil //nolint:nilerr // run.Open refuses a run that cannot be read, in its own words
	}
	f.config = s.ConfigPath
	if done, err = run.KeptConfig(s); err != nil {
		return nil, fmt.Errorf("%w; put it back, or name it with --config <path> to go on with the change", err)
	}
	return done, nil
}
