package tree

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/gungnir/schema"
)

// isRoot reports whether dir, which holds the umbrella.yaml u, is the root of its tree.
func isRoot(u *schema.Umbrella, dir string) bool { return u.Root || isCopy(dir) }

// isCopy reports whether dir is the project's copy of a run: the folder that the copy.json beside it names, in
// runs/<the run that it names>. Such a folder is the root of its tree, whatever its umbrella.yaml says and whatever lies
// above it. runcopy writes the file, and this package does not import it.
func isCopy(dir string) bool {
	root := filepath.Dir(dir)
	data, err := ReadNote(filepath.Join(root, "copy.json"))
	if err != nil {
		return false
	}
	var c struct {
		Version int    `json:"version"`
		Run     string `json:"run"`
		Name    string `json:"name"`
	}
	return json.Unmarshal(data, &c) == nil && c.Version == 1 && c.Name == filepath.Base(dir) &&
		c.Run == filepath.Base(root) && filepath.Base(filepath.Dir(root)) == "runs"
}

// ownGitDir is the git folder of the umbrella at path below dir, a project in a run's copy: runcopy makes a real folder .git there. It
// need not be there. A file or a link in place of it, or of a folder on the way to it, is an error, since it could lead anywhere.
func ownGitDir(dir, path string) (string, error) {
	at := dir
	for part := range strings.SplitSeq(filepath.ToSlash(path)+"/.git", "/") {
		at = filepath.Join(at, part)
		if st, err := os.Lstat(at); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return "", err
		} else if !st.IsDir() {
			return "", fmt.Errorf("%s is not a folder, and ygg made one", at)
		}
	}
	return filepath.Join(dir, path, ".git"), nil
}

// MaxNote is the most bytes that a copy.json has: it holds the commit of each ref of each repository of a project.
const MaxNote = 16 << 20

// ReadNote reads the copy.json at path. Every command may look for one, so it never waits, as a reader of a named pipe
// would: only a regular file, not a link to one, of at most MaxNote bytes is read.
func ReadNote(path string) ([]byte, error) {
	other := fmt.Errorf("%s is not a regular file, as ygg writes it", path)
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // Odin's own note
	if errors.Is(err, syscall.ELOOP) {
		return nil, other
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, other
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxNote+1))
	if err == nil && len(data) > MaxNote {
		err = fmt.Errorf("%s is larger than %d MB, and no note of ygg is", path, MaxNote>>20)
	}
	return data, err
}
