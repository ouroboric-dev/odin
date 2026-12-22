// Package lock holds Odin's file locks: a run's, a project's, and a merge target's (spec §4.5).
// They are flock locks, so the kernel drops them when the process ends, and a killed ygg never
// leaves one behind.
package lock

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ErrHeld means another process holds the lock.
var ErrHeld = errors.New("another process holds the lock")

// Take takes the lock at path for this process, creating the file and its directory, and returns
// the function that releases it. It never waits: a held lock is ErrHeld.
func Take(path string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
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
	// Unlock before closing: closing alone releases the lock only when no copy of the file is open, and a
	// child being forked in this process holds one until its exec.
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
}

// procLocks is the kernel's list of the locks held now. A test points it at a file that is not there.
var procLocks = "/proc/locks"

// procRoot is where the folders of the processes are. A test points it at a fake folder.
var procRoot = "/proc"

// Held reports whether a process holds the lock at path. It reads /proc/locks and neither takes
// the lock nor creates the file, so a check never makes another process's Take fail. When /proc/locks
// cannot be opened it says false: HeldOrUnknown says that it cannot tell.
func Held(path string) bool {
	held, _ := HeldOrUnknown(path)
	return held
}

// HeldOrUnknown is Held with a second answer: known is false when /proc/locks cannot be opened, and held is then
// false. A lock file that is not there is not held, and that is known. It stats path and never opens it.
// A FLOCK line whose device and inode both match the stat is held. A FLOCK line whose inode matches but whose device
// differs (a btrfs subvolume: stat gives 0:3c, /proc/locks shows 00:23) is decided by its holder: the pid of the
// line (its fifth field, such as 4242 in `1: FLOCK  ADVISORY  WRITE 4242 00:23:12345 0 EOF`), whose open files
// /proc/<pid>/fd/<n> are stat'ed (following the link, never opened); the lock is held when one has the device and
// inode of path. When no line is held this way and the open files of such a holder cannot be read, held is false
// and known is false; when every such holder's files were read and none is the lock file, held is false and known
// is true.
func HeldOrUnknown(path string) (held, known bool) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return false, true
	}
	major := (st.Dev>>8)&0xfff | (st.Dev>>32)&^0xfff
	minor := st.Dev&0xff | (st.Dev>>12)&^0xff
	id := fmt.Sprintf("%02x:%02x:%d", major, minor, st.Ino)
	f, err := os.Open(procLocks)
	if err != nil {
		return false, false
	}
	defer f.Close()
	ino := fmt.Sprint(st.Ino)
	var holders []string
	unreadable := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// 1: FLOCK  ADVISORY  WRITE 4242 08:20:12345 0 EOF
		fields := strings.Fields(sc.Text())
		if len(fields) < 6 || fields[1] != "FLOCK" {
			continue
		}
		if fields[5] == id {
			return true, true
		}
		if fields[5][strings.LastIndexByte(fields[5], ':')+1:] != ino {
			continue
		}
		if pid, err := strconv.ParseUint(fields[4], 10, 31); err != nil || pid == 0 {
			unreadable = true
		} else {
			holders = append(holders, fields[4])
		}
	}
	for _, pid := range holders {
		dir := filepath.Join(procRoot, pid, "fd")
		entries, err := os.ReadDir(dir)
		if err != nil {
			unreadable = true
			continue
		}
		for _, e := range entries {
			var fst syscall.Stat_t
			if syscall.Stat(filepath.Join(dir, e.Name()), &fst) == nil && fst.Dev == st.Dev && fst.Ino == st.Ino {
				return true, true
			}
		}
	}
	return false, !unreadable
}
