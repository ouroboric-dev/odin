package lock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// TakeThere is Take for a lock whose file is there: it makes no file and no folder, so that a lock in a folder that is
// being removed does not bring it back. A file or a folder that is not there is fs.ErrNotExist.
func TakeThere(path string) (release func(), err error) {
	dir := filepath.Dir(path)
	if st, err := os.Lstat(dir); err != nil {
		return nil, err
	} else if st.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a link, and ygg writes into a lock file in it: remove it", dir)
	}
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("%s is a link, and ygg writes into a lock file: remove it: %w", path, err)
	}
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%s: %w", path, ErrHeld)
		}
		return nil, err
	}
	_ = WriteHolder(f) // as Take: the lock is this process's with or without its entry
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
}
