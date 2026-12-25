package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

// committedConfig refuses a factory.yaml that was found with no --config inside the project, unless its bytes are those
// at HEAD of the repository that holds it, and HEAD is on no run's branch: a run works in the project, so any other may
// be a session's. The rest of the command then parses these bytes alone, until done is called.
// T022 takes this out, when no run works in the operator's project any more.
func committedConfig(ctx context.Context, project, file string) (done func(), err error) {
	refuse := func(format string, a ...any) (func(), error) {
		return nil, fmt.Errorf("%s is not used: %s; name it with --config <path> to use it as it is", file, fmt.Sprintf(format, a...))
	}
	folder, err1 := filepath.EvalSymlinks(filepath.Dir(file))
	top, err2 := filepath.EvalSymlinks(project)
	if err := errors.Join(err1, err2); err != nil {
		return refuse("its folder cannot be read: %v", err)
	}
	rel, in := inside(top, filepath.Join(folder, filepath.Base(file)))
	if !in {
		if _, named := inside(project, file); named {
			return refuse("a symbolic link in the project leads to it")
		}
		return func() {}, nil
	}
	if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() {
		return refuse("it is a symbolic link, or no regular file")
	}
	repo, rel, err := repoOf(ctx, top, rel)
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

// inside is path from dir, and whether it lies in dir.
func inside(dir, path string) (string, bool) {
	rel, err := filepath.Rel(dir, path)
	return rel, err == nil && filepath.IsLocal(rel)
}

// repoOf is the repository of the project's tree that holds the file at rel from the project, and the file's path in it.
// Its git folder is the one that the umbrella above holds, never what a leaf's own .git file says.
func repoOf(ctx context.Context, project, rel string) (git.Repo, string, error) {
	root, at, err := tree.FindRoot(ctx, project)
	if err != nil {
		return git.Repo{}, "", err
	}
	file := filepath.Join(project, rel)
descend:
	for {
		nodes, err := tree.Resolve(ctx, root, at)
		if err != nil {
			return git.Repo{}, "", err
		}
		n := nodes[len(nodes)-1]
		if n.Umbrella != nil {
			for _, p := range n.Umbrella.Paths() {
				if _, in := inside(filepath.Join(n.Dir, p), file); in {
					at = filepath.Join(at, p)
					continue descend
				}
			}
		}
		rel, _ = inside(n.Dir, file)
		return git.Repo{GitDir: n.GitDir, WorkTree: n.Dir}, rel, nil
	}
}
