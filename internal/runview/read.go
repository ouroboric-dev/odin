package runview

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/odin/internal/lock"
)

// The guarded reads of spec §3.7. Every file the package opens goes through openIn: the folder it is in (a project),
// its local path from there, and a limit. Each part of the path is looked at with Lstat through an os.Root of the
// folder before anything is opened: a symbolic link at any part is refused, and nothing behind it is opened.

// The limits of a read (spec §3.7).
const (
	maxState  = 16 << 20 // run.json
	maxLedger = 64 << 20 // the ledger, in all
	maxLine   = 1 << 20  // one line of it; a longer line is unreadable
	maxGate   = 1 << 20  // a gate file
)

// folder, as the limit of openIn, asks for a folder, to read its names.
const folder = -1

// file is what openIn opens: an *os.File, which a test wraps.
type file interface {
	io.ReadSeekCloser
	Stat() (fs.FileInfo, error)
	ReadDir(n int) ([]fs.DirEntry, error)
}

// openIn opens the file rel of the folder dir for reading, as openFile does. A test replaces it to record what the
// package opens.
var openIn = openFile

// lockHeld says whether a process holds the lock at path; it takes no lock, and reads only the
// file's entry. A test replaces it to record it.
var lockHeld = lock.HeldOrUnknown

// openFile opens the file rel of the folder dir for reading. rel is a local path (filepath.IsLocal). Each of its
// parts is looked at first, as look does: a link at any part, a middle part that is not a folder, and a last part
// that is not a regular file of at most limit bytes (a folder, when limit is folder) are refused, and nothing is
// opened. A part that is not there gives an error that wraps fs.ErrNotExist. The caller closes the file.
func openFile(dir, rel string, limit int64) (file, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := check(root, dir, rel, limit)
	if err != nil {
		return nil, err
	}
	checked(dir, rel)
	// O_NONBLOCK: a part swapped for a pipe since it was looked at does not hold the read.
	f, err := root.OpenFile(filepath.Clean(rel), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, pathError(filepath.Join(dir, rel), err)
	}
	got, err := f.Stat()
	if err == nil && !os.SameFile(info, got) {
		err = fmt.Errorf("%s: %w", filepath.Join(dir, rel), errChanged)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// errChanged is openFile's error for a file that is not the one it looked at: it was replaced in between, as
// State.Save replaces run.json by a rename. The file is not read.
var errChanged = errors.New("the file changed while it was opened: the run view reads it again on a later request")

// checked runs between openFile's look at a path and its open. A test replaces it to replace the file there.
var checked = func(dir, rel string) {}

// openAgain is openIn, tried once more when the file was replaced between the look and the open (errChanged): a run
// saves run.json often, by a rename.
func openAgain(dir, rel string, limit int64) (file, error) {
	f, err := openIn(dir, rel, limit)
	if errors.Is(err, errChanged) {
		f, err = openIn(dir, rel, limit)
	}
	return f, err
}

// look looks at the file rel of the folder dir as openFile does, and opens nothing: it gives the file's Lstat.
func look(dir, rel string, limit int64) (fs.FileInfo, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return check(root, dir, rel, limit)
}

// check looks at each part of the path rel in the folder dir, which root holds open, and gives the last part's Lstat.
func check(root *os.Root, dir, rel string, limit int64) (fs.FileInfo, error) {
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("%s is not a path inside %s", rel, dir)
	}
	file := filepath.Join(dir, rel)
	parts := strings.Split(filepath.Clean(rel), string(filepath.Separator))
	var info fs.FileInfo
	for i := range parts {
		at := filepath.Join(parts[:i+1]...)
		var err error
		if info, err = root.Lstat(at); err != nil {
			return nil, pathError(file, err)
		}
		last := i == len(parts)-1
		switch mode := info.Mode(); {
		case mode&fs.ModeSymlink != 0:
			return nil, fmt.Errorf("%s is a symbolic link: the run view reads nothing behind a link", filepath.Join(dir, at))
		case !last && !mode.IsDir():
			return nil, fmt.Errorf("%s is not a folder", filepath.Join(dir, at))
		case !last:
		case limit == folder:
			if !mode.IsDir() {
				return nil, fmt.Errorf("%s is not a folder", file)
			}
		case !mode.IsRegular():
			return nil, fmt.Errorf("%s is not a regular file: the run view reads only a regular file", file)
		case info.Size() > limit:
			return nil, tooLarge(file, limit)
		}
	}
	return info, nil
}

// readAll reads f to its end, at most limit bytes in all from where it is: more is an error.
func readAll(f io.Reader, name string, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, tooLarge(name, limit)
	}
	return b, nil
}

func tooLarge(file string, limit int64) error {
	return fmt.Errorf("%s is over %d MiB, the most the run view reads of it", file, limit>>20)
}

// pathError gives a failure to reach a part of file the words os.Open has for it: "open FILE: no such file or
// directory". It wraps the cause, so a part that is not there is fs.ErrNotExist.
func pathError(file string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return &fs.PathError{Op: "open", Path: file, Err: pe.Err}
	}
	return fmt.Errorf("%s: %w", file, err)
}
