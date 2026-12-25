package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/git"
	projects "github.com/ouroboric-dev/odin/internal/project"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// CommittedConfig refuses a factory.yaml that was found, and not named with --config, inside a project unless its bytes
// are those at HEAD of the repository that holds it, and HEAD is on no run's branch: a run works in the project, so any
// other may be a session's. The rest of the command then parses these bytes alone, until done
// is called.
// T022 takes it out of the start of a run, when no run works in the operator's project any more. It stays for the commands
// that ask the engine of a run's config (EngineConfig), and for the project's own file that ygg run clean --workspace finds.
func CommittedConfig(ctx context.Context, file string) (done func(), err error) {
	done, _, err = committed(ctx, file)
	if err != nil {
		return nil, fmt.Errorf("%s is not used: %w", file, err)
	}
	return done, nil
}

// committed is CommittedConfig, with whether the file lies in a project, so that it was checked at all, and the reason
// alone as the error.
func committed(ctx context.Context, file string) (done func(), checked bool, err error) {
	refuse := func(format string, a ...any) (func(), bool, error) { return nil, true, fmt.Errorf(format, a...) }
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
		return func() {}, false, nil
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
	n, err := nodeHolding(ctx, above, resolved)
	if err != nil {
		return refuse("the git repository that holds it cannot be found: %s", firstLine(err))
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
		return refuse("git cannot say what is committed: %s", firstLine(err))
	}
	if branch := strings.TrimPrefix(head, "refs/heads/"); strings.HasPrefix(branch, Branch("")) {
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
	return credentials.Expect(file, data), true, nil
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

// nodeHolding is the node of the tree whose repository holds file. above is the projects above the file, asked from the
// outermost whether they list a folder that holds it as a leaf: such a folder is a leaf, also when a session wrote a
// project file into it. No more is asked of a project that does not, such as one with no repository. Else the file is
// the innermost project's own. The git folder is the one that the umbrella above holds, never what a leaf's own .git
// file says, and nothing is checked out.
func nodeHolding(ctx context.Context, above []string, file string) (tree.Node, error) {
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

// firstLine is the first line of err, for a refusal of one line: git's message may have more.
func firstLine(err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, line)
}
