package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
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

// committedConfig refuses a factory.yaml that was found with no --config inside a project, the run's or another, unless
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
	if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() {
		return refuse("it is a symbolic link, or no regular file")
	}
	repo, rel, err := repoOf(ctx, above, filepath.Join(folder, filepath.Base(file)))
	if err != nil {
		return refuse("the git repository that holds it cannot be found: %s", oneLine(err.Error()))
	}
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
		return refuse("it is not committed at HEAD of its repository")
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

// repoOf is the repository that holds file, and the file's path in it. above is the projects above the file, asked from
// the outermost: a folder that one of them lists as a leaf is a leaf, also when a session wrote a project file into it.
// The git folder is the one that the umbrella above holds, never what a leaf's own .git file says.
func repoOf(ctx context.Context, above []string, file string) (repo git.Repo, rel string, err error) {
	for _, p := range above {
		n, err := nodeOf(ctx, p, file)
		if err != nil {
			return git.Repo{}, "", err
		}
		repo = git.Repo{GitDir: n.GitDir, WorkTree: n.Dir}
		if rel, _ = inside(n.Dir, file); n.Kind == schema.ChildLeaf {
			break
		}
	}
	return repo, rel, nil
}

// nodeOf is the innermost node of the tree at or below project whose folder holds file.
func nodeOf(ctx context.Context, project, file string) (tree.Node, error) {
	root, at, err := tree.FindRoot(ctx, project)
	if err != nil {
		return tree.Node{}, err
	}
	for {
		nodes, err := tree.Resolve(ctx, root, at)
		if err != nil {
			return tree.Node{}, err
		}
		n := nodes[len(nodes)-1]
		if n.Umbrella == nil {
			return n, nil
		}
		paths := n.Umbrella.Paths()
		i := slices.IndexFunc(paths, func(p string) bool { _, in := inside(filepath.Join(n.Dir, p), file); return in })
		if i < 0 {
			return n, nil
		}
		at = filepath.Join(at, paths[i])
	}
}

// inside is path from dir, and whether it lies in dir.
func inside(dir, path string) (string, bool) {
	rel, err := filepath.Rel(dir, path)
	return rel, err == nil && filepath.IsLocal(rel)
}

// continued settles the config that a command goes on with in run id, before it decides or sends anything: the one that
// --config names, which the run then records, else the run's own (keptConfig). Until done is called, the command parses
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
	return keptConfig(s)
}

// keptConfig refuses the config that run s recorded when it lies inside a project and holds other bytes than the run
// recorded: a session can reach it there. A config outside every project is the operator's to change between commands.
func keptConfig(s *run.State) (done func(), err error) {
	if !inAProject(s.ConfigPath) {
		return func() {}, nil
	}
	data, err := os.ReadFile(s.ConfigPath) //nolint:gosec // the config the run recorded
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != s.ConfigSHA256 {
		return nil, fmt.Errorf("%s changed since the run began or last took it; put it back, or name it with --config <path> to go on with the change", s.ConfigPath)
	}
	return credentials.Expect(s.ConfigPath, data), nil
}

// inAProject reports whether file, as it is named or with its links followed, lies in a project. A folder that cannot
// be looked into counts as one.
func inAProject(file string) bool {
	dirs := []string{filepath.Dir(file)}
	if folder, err := filepath.EvalSymlinks(dirs[0]); err == nil {
		dirs = append(dirs, folder)
	}
	if target, err := filepath.EvalSymlinks(file); err == nil {
		dirs = append(dirs, filepath.Dir(target))
	}
	return slices.ContainsFunc(dirs, func(dir string) bool {
		_, err := projects.Find(dir)
		return !errors.Is(err, projects.ErrNone)
	})
}
