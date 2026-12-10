// Package library reads a process library at a git commit (spec §3.9). A project pins each library, a git
// folder named in factory.yaml, at a commit, and Odin reads the library's files as that commit holds them,
// never the working tree's, and hands them to Gungnir's resolver as an fs.FS.
//
// The reading runs host git as internal/git runs it, so hooks, fsmonitor and the operator's git config are
// off, with --no-optional-locks on top; it uses ls-tree and cat-file only, so nothing is checked out and
// nothing is written. Only regular files (modes 100644 and 100755) are accepted: a link or a submodule could
// lead out of the tree, and is refused with its path.
package library

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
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

// gitArgs puts in front of a git command what a library read needs on top of internal/git's settings. A library's
// own .git/config may make its repo a partial clone, and git then fetches an object it lacks by running the
// config's remote command (uploadpack, sshCommand, an ext:: or fd:: URL). A reading never fetches. Three layers
// enforce it: (1) open refuses a repo whose config sets extensions.partialClone, a promisor remote or a remote with a partialclonefilter (which makes it one); (2) every
// call runs with GIT_ALLOW_PROTOCOL=_, an allow-list that overrides every protocol.<name>.allow of the config
// (so no helper the repo names can be re-enabled), and GIT_NO_LAZY_FETCH=1 (upstream from git 2.45; some distributions backport it); (3) these
// -c flags, which cover a git that ignores the variable and name the common transports; the last -c wins over
// internal/git's. A missing object is then an error, or "missing" from cat-file --batch-check.
func gitArgs(args ...string) []string {
	return append([]string{
		"--no-optional-locks",
		"-c", "protocol.allow=never",
		"-c", "protocol.file.allow=never",
		"-c", "protocol.ssh.allow=never",
		"-c", "protocol.https.allow=never",
		"-c", "protocol.http.allow=never",
		"-c", "protocol.git.allow=never",
	}, args...)
}

// gitEnv is the environment of every library git call, after internal/git's own.
var gitEnv = []string{"GIT_ALLOW_PROTOCOL=" + noTransport, "GIT_NO_LAZY_FETCH=1"}

// noTransport is an allow-list that names no transport: a URL scheme cannot be made of it, whereas a value such
// as none would allow a helper named none (git-remote-none).
const noTransport = "_"

var commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Head returns the commit of dir's HEAD, 40 hex digits. Tracked or untracked changes in the folder do not matter.
func Head(dir string) (string, error) {
	repo, err := open(dir)
	if err != nil {
		return "", err
	}
	out, err := repo.Run(context.Background(), gitArgs("rev-parse", "--verify", "-q", "HEAD^{commit}")...)
	if err != nil {
		return "", fmt.Errorf("library %s: it has no HEAD commit: %w", dir, err)
	}
	if !commitRE.MatchString(out) {
		return "", fmt.Errorf("library %s: git gave HEAD as %q, not a 40-hex commit", dir, out)
	}
	return out, nil
}

// Has reports whether dir's repo holds commit as a commit. A commit it lacks is false and no error; a folder
// that is not a git work tree, or a commit that is not 40 hex digits, is an error.
func Has(dir, commit string) (bool, error) {
	repo, err := open(dir)
	if err != nil {
		return false, err
	}
	if !commitRE.MatchString(commit) {
		return false, fmt.Errorf("library %s: %q is not a commit (40 hex digits)", dir, commit)
	}
	var has bool
	err = repo.PipeIn(context.Background(), strings.NewReader(commit+"^{commit}\n"), func(r io.Reader) error {
		line, err := bufio.NewReader(r).ReadString('\n')
		if err != nil {
			return err
		}
		f := strings.Fields(line)
		has = len(f) == 3 && f[0] == commit && f[1] == "commit"
		return nil
	}, gitArgs("cat-file", "--batch-check")...)
	if err != nil {
		return false, fmt.Errorf("library %s: %w", dir, err)
	}
	return has, nil
}

// Open returns the tree of dir's repo at commit as an fs.FS, read through git into memory: each file has the
// mode 0644 or 0755 as the commit says, and the folders its paths imply are there. The working tree is not
// read. A folder that is not a git work tree, a commit it does not hold, a link, a submodule or another mode,
// and a library over MaxFiles files or MaxBytes bytes are refused, naming the folder.
func Open(dir, commit string) (fs.FS, error) { return openLimited(dir, commit, defaultLimits) }

type entry struct {
	mode, sha, name string
	size            int64
}

func openLimited(dir, commit string, lim limits) (fs.FS, error) {
	has, err := Has(dir, commit)
	if err != nil {
		return nil, err
	}
	if !has {
		return nil, fmt.Errorf("library %s does not hold the commit %s", dir, commit)
	}
	repo, err := open(dir)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	out, err := repo.Output(ctx, gitArgs("ls-tree", "-r", "-l", "-z", commit)...)
	if err != nil {
		return nil, fmt.Errorf("library %s: %w", dir, err)
	}
	var entries []entry
	var total int64
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, name, ok := strings.Cut(string(rec), "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 4 {
			return nil, fmt.Errorf("library %s: git ls-tree gave an entry that is not understood: %q", dir, rec)
		}
		e := entry{mode: f[0], sha: f[2], name: name}
		switch e.mode {
		case "100644", "100755":
		case "120000":
			return nil, fmt.Errorf("library %s: %s is a symlink; a library holds regular files, and a link could lead out of it", dir, name)
		case "160000":
			return nil, fmt.Errorf("library %s: %s is a submodule; a library holds regular files, and a submodule is another repo", dir, name)
		default:
			return nil, fmt.Errorf("library %s: %s is a git entry of mode %s, not a regular file", dir, name, e.mode)
		}
		if !fs.ValidPath(name) {
			return nil, fmt.Errorf("library %s: %q is not a path the library may hold", dir, name)
		}
		if e.size, err = strconv.ParseInt(f[3], 10, 64); err != nil {
			return nil, fmt.Errorf("library %s: git ls-tree gave a size that is not understood: %q", dir, rec)
		}
		if int64(len(entries)+1) > lim.files {
			return nil, fmt.Errorf("library %s holds more than %d files; a library is text and small, so this is not one", dir, lim.files)
		}
		if total += e.size; total > lim.bytes {
			return nil, fmt.Errorf("library %s holds more than %d bytes; a library is text and small, so this is not one", dir, lim.bytes)
		}
		entries = append(entries, e)
	}
	// A name that is a file and also the folder of another name cannot be read as a tree (git mktree can make one).
	isFile := map[string]bool{}
	for _, e := range entries {
		isFile[e.name] = true
	}
	for _, e := range entries {
		for p := path.Dir(e.name); p != "."; p = path.Dir(p) {
			if isFile[p] {
				return nil, fmt.Errorf("library %s: %s is a file and also the folder of %s", dir, p, e.name)
			}
		}
	}
	files := fstest.MapFS{}
	var want strings.Builder
	for _, e := range entries {
		want.WriteString(e.sha + "\n")
	}
	err = repo.PipeIn(ctx, strings.NewReader(want.String()), func(r io.Reader) error {
		br := bufio.NewReader(r)
		for _, e := range entries {
			head, err := br.ReadString('\n')
			if err != nil {
				return err
			}
			f := strings.Fields(head)
			if len(f) != 3 || f[0] != e.sha || f[1] != "blob" || f[2] != strconv.FormatInt(e.size, 10) {
				return fmt.Errorf("git cat-file gave %q for %s", strings.TrimSpace(head), e.name)
			}
			data := make([]byte, e.size)
			if _, err := io.ReadFull(br, data); err != nil {
				return err
			}
			if _, err := br.Discard(1); err != nil {
				return err
			}
			mode := fs.FileMode(0o644)
			if e.mode == "100755" {
				mode = 0o755
			}
			files[e.name] = &fstest.MapFile{Data: data, Mode: mode}
		}
		return nil
	}, gitArgs("cat-file", "--batch")...)
	if err != nil {
		return nil, fmt.Errorf("library %s: %w", dir, err)
	}
	return files, nil
}

// open is locate for a repo that is not a partial clone: it asks git for the config, so includes count, and
// refuses extensions.partialClone, any remote.<name>.promisor that is true and any remote.<name>.partialclonefilter, before anything is read.
func open(dir string) (git.Repo, error) {
	repo, err := locate(dir)
	if err != nil {
		return repo, err
	}
	out, err := repo.Output(context.Background(), gitArgs("config", "--null", "--get-regexp", `^(extensions\.partialclone|remote\..*\.promisor|remote\..*\.partialclonefilter)$`)...)
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return repo, nil // no such key
	}
	if err != nil {
		return git.Repo{}, fmt.Errorf("library %s: %w", dir, err)
	}
	for _, rec := range bytes.Split(out, []byte{0}) {
		key, val, _ := strings.Cut(string(rec), "\n")
		if key == "" {
			continue
		}
		on := true
		if strings.HasSuffix(key, ".promisor") {
			switch strings.ToLower(val) {
			case "false", "no", "off", "0":
				on = false
			}
		}
		if on {
			return git.Repo{}, fmt.Errorf("library %s is a partial clone (its config sets %s); a library is read at a commit it holds in full, and git would fetch what it lacks by running the repo's own transport", dir, key)
		}
	}
	return repo, nil
}

// locate finds dir's repo and checks that dir is the top of its work tree: a folder inside a larger repo is
// not a library of its own, and reading the repo's whole tree for it would be wrong.
func locate(dir string) (git.Repo, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return git.Repo{}, err
	}
	out, err := git.OutputEnv(context.Background(), abs, gitEnv, gitArgs("rev-parse", "--is-inside-work-tree", "--show-toplevel", "--absolute-git-dir")...)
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
