package tree

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/ouroboric-dev/gungnir/schema"
)

// isRoot reports whether dir, which holds the umbrella.yaml u, is the root of its tree.
func isRoot(u *schema.Umbrella, dir string) bool { return u.Root || isCopy(dir) }

// isCopy reports whether dir is the project's copy of a run: the folder that the copy.json beside it names. Such a folder
// is the root of its tree, whatever its umbrella.yaml says and whatever lies above it. runcopy writes the file, and this
// package does not import it.
func isCopy(dir string) bool {
	data, err := ReadNote(filepath.Join(filepath.Dir(dir), "copy.json"))
	if err != nil {
		return false
	}
	var c struct {
		Version int    `json:"version"`
		Run     string `json:"run"`
		Name    string `json:"name"`
	}
	return json.Unmarshal(data, &c) == nil && c.Version == 1 && c.Run != "" && c.Name == filepath.Base(dir)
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
