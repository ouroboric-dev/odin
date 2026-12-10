// Package library reads a process library at a git commit (spec §3.9). A project pins each library, a git
// folder named in factory.yaml, at a commit, and Odin reads the library's files as that commit holds them,
// never the working tree's, and hands them to Gungnir's resolver as an fs.FS.
//
// The reading runs host git through internal/git's committed-tree reader (git.Foreign, shared with realm), so
// hooks, fsmonitor and the operator's git config are off, no transport may run, a partial clone is refused, and
// --no-optional-locks is on. A library is read with ls-tree and cat-file only, so nothing is checked out and nothing
// is written. Only regular files (modes 100644 and 100755) are accepted: a link or a submodule could lead out of the
// tree, and is refused with its path.
//
// One call looks at the work tree: Changes runs git status, through the same reader and its environment, so it too
// runs no transport and fetches nothing, and takes no index lock. Like the dirty check of a realm (realm's
// hashCommitted), git status may run the repo's own clean filters on a file whose stat changed; it reads the tracked
// files' contents and writes nothing.
package library

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing/fstest"

	"github.com/ouroboric-dev/odin/internal/git"
)

// The limits of a library are those of a realm: 5000 files and 64 MiB. They are copies of one another in
// three places, which must change together: realm's defaultLimits (internal/realm/realm.go), these, and
// gungnir's process.MaxLibraryFiles and process.MaxLibraryBytes.
const (
	MaxFiles = 5000
	MaxBytes = 64 << 20
)

type limits struct{ files, bytes int64 }

var defaultLimits = limits{files: MaxFiles, bytes: MaxBytes}

// A library's own .git/config may make its repo a partial clone, and git would then fetch an object it lacks by
// running the config's remote command. Every git call of this package goes through internal/git's committed-tree
// reader: git.ForeignOutput finds the repo, and git.Foreign, which refuses a partial clone, reads it, both with all
// transports forbidden (see internal/git/tree.go for the three layers). gitArgs, gitEnv and noTransport are those
// layers under this package's names, for its tests, which run git on a located repo directly.
var (
	gitArgs = git.NoFetchArgs
	gitEnv  = git.NoFetchEnv
)

const noTransport = git.NoTransport

var commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Head returns the commit of dir's HEAD, 40 hex digits. Tracked or untracked changes in the folder do not matter.
func Head(dir string) (string, error) {
	repo, err := open(dir)
	if err != nil {
		return "", err
	}
	out, err := repo.Output(context.Background(), "rev-parse", "--verify", "-q", "HEAD^{commit}")
	head := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("library %s: it has no HEAD commit: %w", dir, err)
	}
	if !commitRE.MatchString(head) {
		return "", fmt.Errorf("library %s: git gave HEAD as %q, not a 40-hex commit", dir, head)
	}
	return head, nil
}

// Has reports whether dir's repo holds commit as a commit. A commit it lacks is false and no error; a folder
// that is not a git work tree, or a commit that is not 40 hex digits, is an error.
func Has(dir, commit string) (bool, error) {
	repo, err := open(dir)
	if err != nil {
		return false, err
	}
	return has(repo, dir, commit)
}

func has(repo git.Foreign, dir, commit string) (bool, error) {
	if !commitRE.MatchString(commit) {
		return false, fmt.Errorf("library %s: %q is not a commit (40 hex digits)", dir, commit)
	}
	var found bool
	err := repo.PipeIn(context.Background(), strings.NewReader(commit+"^{commit}\n"), func(r io.Reader) error {
		line, err := bufio.NewReader(r).ReadString('\n')
		if err != nil {
			return err
		}
		f := strings.Fields(line)
		found = len(f) == 3 && f[0] == commit && f[1] == "commit"
		return nil
	}, "cat-file", "--batch-check")
	if err != nil {
		return false, fmt.Errorf("library %s: %w", dir, err)
	}
	return found, nil
}

// Open returns the tree of dir's repo at commit as an fs.FS, read through git into memory: each file has the
// mode 0644 or 0755 as the commit says, and the folders its paths imply are there. The working tree is not
// read. A folder that is not a git work tree, a commit it does not hold, a link, a submodule or another mode,
// and a library over MaxFiles files or MaxBytes bytes are refused, naming the folder.
func Open(dir, commit string) (fs.FS, error) { return openLimited(dir, commit, defaultLimits) }

func openLimited(dir, commit string, lim limits) (fs.FS, error) {
	repo, err := open(dir)
	if err != nil {
		return nil, err
	}
	ok, err := has(repo, dir, commit)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("library %s does not hold the commit %s", dir, commit)
	}
	ctx := context.Background()
	entries, err := repo.Tree(ctx, commit, "", git.Limits{Files: lim.files, Bytes: lim.bytes})
	var me *git.ModeError
	var pe *git.PathError
	var le *git.LimitError
	switch {
	case errors.As(err, &me) && me.Mode == "120000":
		return nil, fmt.Errorf("library %s: %s is a symlink; a library holds regular files, and a link could lead out of it", dir, me.Name)
	case errors.As(err, &me) && me.Mode == "160000":
		return nil, fmt.Errorf("library %s: %s is a submodule; a library holds regular files, and a submodule is another repo", dir, me.Name)
	case errors.As(err, &me):
		return nil, fmt.Errorf("library %s: %s is a git entry of mode %s, not a regular file", dir, me.Name, me.Mode)
	case errors.As(err, &pe):
		return nil, fmt.Errorf("library %s: %q is not a path the library may hold", dir, pe.Name)
	case errors.As(err, &le) && le.Bytes:
		return nil, fmt.Errorf("library %s holds more than %d bytes; a library is text and small, so this is not one", dir, le.Limit)
	case errors.As(err, &le):
		return nil, fmt.Errorf("library %s holds more than %d files; a library is text and small, so this is not one", dir, le.Limit)
	case err != nil:
		return nil, fmt.Errorf("library %s: %w", dir, err)
	}
	// A name that is a file and also the folder of another name cannot be read as a tree (git mktree can make one).
	isFile := map[string]bool{}
	for _, e := range entries {
		isFile[e.Name] = true
	}
	for _, e := range entries {
		for p := path.Dir(e.Name); p != "."; p = path.Dir(p) {
			if isFile[p] {
				return nil, fmt.Errorf("library %s: %s is a file and also the folder of %s", dir, p, e.Name)
			}
		}
	}
	files := fstest.MapFS{}
	err = repo.ReadBlobs(ctx, entries, func(e git.Entry, data []byte) error {
		mode := fs.FileMode(0o644)
		if e.Mode == "100755" {
			mode = 0o755
		}
		files[e.Name] = &fstest.MapFile{Data: data, Mode: mode}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("library %s: %w", dir, err)
	}
	return files, nil
}

// open is locate for a repo that is not a partial clone (git.OpenForeign), before anything is read.
func open(dir string) (git.Foreign, error) {
	repo, err := locate(dir)
	if err != nil {
		return git.Foreign{}, err
	}
	f, err := git.OpenForeign(context.Background(), repo.GitDir, repo.WorkTree)
	var pc *git.PartialCloneError
	if errors.As(err, &pc) {
		return git.Foreign{}, fmt.Errorf("library %s is a partial clone (its config sets %s); a library is read at a commit it holds in full, and git would fetch what it lacks by running the repo's own transport", dir, pc.Key)
	}
	if err != nil {
		return git.Foreign{}, fmt.Errorf("library %s: %w", dir, err)
	}
	return f, nil
}

// locate finds dir's repo and checks that dir is the top of its work tree: a folder inside a larger repo is
// not a library of its own, and reading the repo's whole tree for it would be wrong. The repo it returns carries
// gitEnv, for the tests that run git on it directly.
func locate(dir string) (git.Repo, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return git.Repo{}, err
	}
	out, err := git.ForeignOutput(context.Background(), abs, "rev-parse", "--is-inside-work-tree", "--show-toplevel", "--absolute-git-dir")
	if err != nil {
		return git.Repo{}, fmt.Errorf("library %s is not a git work tree: %w", dir, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 3 || lines[0] != "true" {
		return git.Repo{}, fmt.Errorf("library %s is not a git work tree", dir)
	}
	want, err1 := filepath.EvalSymlinks(abs)
	top, err2 := filepath.EvalSymlinks(lines[1])
	if err1 != nil || err2 != nil || want != top {
		return git.Repo{}, fmt.Errorf("library %s is not the top of a git work tree (the repo's top is %s); a library is a repo's own folder", dir, lines[1])
	}
	return git.Repo{GitDir: lines[2], WorkTree: lines[1], Env: gitEnv}, nil
}

// Changes lists the tracked files of dir's work tree that differ from its HEAD, in git's order, a renamed or copied
// file under its new and its old path; untracked files are not listed. It is the one call of this package that reads
// the work tree: git status, through the same committed-tree reader, so no transport runs and nothing is fetched. A run reads an unpinned library at HEAD all the same, and says it had changes (spec §3.9).
func Changes(dir string) ([]string, error) {
	repo, err := open(dir)
	if err != nil {
		return nil, err
	}
	out, err := repo.Output(context.Background(), "status", "--porcelain", "-z", "--untracked-files=no")
	if err != nil {
		return nil, fmt.Errorf("library %s: %w", dir, err)
	}
	// Each record is "XY path"; a rename or a copy (R or C in either column) is followed by a record that is the
	// source's path alone, with no status.
	var names []string
	recs := strings.Split(string(out), "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if len(rec) <= 3 {
			continue
		}
		names = append(names, rec[3:])
		if strings.ContainsAny(rec[:2], "RC") && i+1 < len(recs) && recs[i+1] != "" {
			i++
			names = append(names, recs[i])
		}
	}
	return names, nil
}
