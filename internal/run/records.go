package run

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// CheckRecords refuses a commit of the project whose git folder is gitDir when .factory is anything but a folder in it, when the
// folders of the runs or of their locks are files, or when it holds a link or a repository: the records of a run in that project would
// lie where it leads, and not where ygg looks after them. The names count in capitals too, since a disk may not tell them apart.
func CheckRecords(ctx context.Context, gitDir, commit string) error {
	repo := git.Repo{GitDir: gitDir, WorkTree: gitDir, Env: []string{"GIT_NO_LAZY_FETCH=1"}}
	list := func(args ...string) ([]string, error) {
		out, err := repo.Output(ctx, append([]string{"--literal-pathspecs", "ls-tree", "-z", "--full-tree"}, args...)...)
		return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), err
	}
	top, err := list(commit)
	if err != nil {
		return err
	}
	for _, entry := range top {
		_, name, _ := strings.Cut(entry, "\t")
		if !strings.EqualFold(name, ".factory") {
			continue
		}
		entries, err := list("-r", commit, "--", name)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			meta, path, _ := strings.Cut(entry, "\t")
			mode, _, _ := strings.Cut(meta, " ")
			what, way := "", []string{"git", "rm"}
			switch {
			case mode == "120000":
				what = "a link"
			case mode == "160000":
				what, way = "a repository of its own", []string{"git", "rm", "--cached"}
			case slices.Contains([]string{".factory", ".factory/runs", ".factory/locks"}, strings.ToLower(path)):
				what = "a file"
			default:
				continue
			}
			return fmt.Errorf("the project's commit %s holds %s as %s, and the records of a run go into .factory: take it out of git (%s) and commit that",
				commit, path, what, shell.Line(append(way, path)...))
		}
	}
	return nil
}

// checkRecordsHere is CheckRecords for a run that works in place in project: of its HEAD, which holds nothing before the first commit,
// and of the folder itself. A link of a person that git does not have may lead out of the project, and not to another place in it.
func checkRecordsHere(ctx context.Context, project tree.Node) error {
	repo := git.Repo{GitDir: project.GitDir, WorkTree: project.GitDir}
	_, err := repo.Run(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	var no *exec.ExitError
	switch {
	case err == nil:
		if err := CheckRecords(ctx, project.GitDir, "HEAD"); err != nil {
			return err
		}
	case ctx.Err() != nil || !errors.As(err, &no) || no.ExitCode() != 1:
		return err
	}
	top, err := filepath.EvalSymlinks(project.Dir)
	if err != nil {
		return err
	}
	for _, name := range []string{".factory", ".factory/runs", ".factory/locks"} {
		at := filepath.Join(project.Dir, name)
		if info, err := os.Lstat(at); errors.Is(err, fs.ErrNotExist) || err == nil && info.Mode()&fs.ModeSymlink == 0 {
			continue
		} else if err != nil {
			return err
		}
		to, err := filepath.EvalSymlinks(at)
		if err != nil {
			return fmt.Errorf("the records of a run go into .factory, and the link %s cannot be followed: %w", at, err)
		}
		if rel, err := filepath.Rel(top, to); err == nil && filepath.IsLocal(rel) {
			return fmt.Errorf("the records of a run go into .factory, and %s is a link to %s, which is in the project too: remove the link", at, to)
		}
	}
	return nil
}
