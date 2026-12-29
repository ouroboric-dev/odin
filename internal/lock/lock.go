// Package lock holds Odin's file locks: a run's, a project's, and a merge target's (spec §4.5).
// They are flock locks, so the kernel drops them when the process ends, and a killed ygg never
// leaves one behind. Whoever takes one writes into its file which process holds it (WriteHolder), so that a reader can
// tell a held lock where the kernel's list of locks and the file system give the file different device numbers, and
// where the reader may not look into the holder's folder in /proc.
package lock

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// ErrHeld means another process holds the lock.
var ErrHeld = errors.New("another process holds the lock")

// Take takes the lock at path for this process, creating the file and its directory, writes into the file which
// process holds it, and returns the function that releases it. It never waits: a held lock is ErrHeld, and its file
// stays as it was. It refuses a lock file that is a link, or whose folder is one, since it writes into the file: a
// link that a repository holds could lead to any file of the person who runs ygg.
func Take(path string) (release func(), err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(dir); err != nil {
		return nil, err
	} else if st.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a link, and ygg writes into a lock file in it: remove it", dir)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o644)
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
	// The lock is this process's with or without its entry: on a full disk ygg run clean must still work, and a reader
	// that finds no entry looks into /proc/<pid>/fd.
	_ = WriteHolder(f)
	return releaser(f), nil
}

// releaser releases the lock of f. It unlocks before it closes: closing alone releases the lock only when no copy of
// the file is open, and a child being forked in this process holds one until its exec.
//
// The entry of the holder stays, except that of a process that no other may look into: it lives on, so a reader of a
// long list could not tell whether it still holds the lock. It empties its entry as the last thing before the unlock.
// The order promises only that no other holder's entry is lost: between the two, a reader of a long list that misses the
// lock may read "free". The holder's work is over then, and whoever wants the lock still has to take it.
//
// So a process marks itself as not dumpable before the first lock that a reader may ask about: an entry that it left
// before would stay for as long as it lives.
func releaser(f *os.File) func() {
	return func() {
		if unseen() {
			_ = f.Truncate(0)
		}
		_ = unlock(f)
		_ = f.Close()
	}
}

// unlock is a variable for a test, which looks at the entry at that moment.
var unlock = func(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }

// procLocks is the kernel's list of the locks held now. A test points it at a file that is not there.
var procLocks = "/proc/locks"

// procRoot is where the folders of the processes are. A test points it at a fake folder.
var procRoot = "/proc"

// entryPattern is what a lock file says of its holder: `<pid> <start>` and a line feed, two decimal numbers above 0
// with no zero in front. The line feed is the end, so an entry cut short is none.
var entryPattern = regexp.MustCompile(`\A([1-9][0-9]{0,9}) ([1-9][0-9]{0,19})\n\z`)

// entryMax is the most bytes an entry has.
const entryMax = 10 + 1 + 20 + 1

// WriteHolder writes into the lock file f that this process holds it: the one line `<pid> <start>`, with the start of
// ProcStart. Call it after f's lock is taken and never without it. The entry stays when the lock is released
// (releaser has the exception), so it says who took the lock last, and only the kernel's list says whether it is held. When it fails it leaves no entry,
// as far as it can.
func WriteHolder(f *os.File) error {
	if err := f.Truncate(0); err != nil {
		return err
	}
	pid := os.Getpid()
	start := ProcStart(pid)
	if start == 0 {
		return fmt.Errorf("the start time of process %d cannot be read", pid)
	}
	if _, err := f.WriteAt(fmt.Appendf(nil, "%d %d\n", pid, start), 0); err != nil {
		return errors.Join(err, f.Truncate(0))
	}
	return nil
}

// readHolder is the entry of the lock file at path, which st describes; ok is false when the file has none, or cannot
// be read. It closes the file before it returns: HeldOrUnknown may look at this process's own open files next.
func readHolder(path string, st *syscall.Stat_t) (pid int, start uint64, ok bool) {
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return 0, 0, false
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // never wait for a pipe put there since the stat
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, entryMax+1))
	if err != nil {
		return 0, 0, false
	}
	m := entryPattern.FindSubmatch(b)
	if m == nil {
		return 0, 0, false
	}
	p, err := strconv.ParseInt(string(m[1]), 10, 32)
	if err != nil {
		return 0, 0, false
	}
	start, err = strconv.ParseUint(string(m[2]), 10, 64)
	return int(p), start, err == nil
}

// HeldOrUnknown reports whether a process holds the lock at path, without taking the lock or creating the file, so a
// check never makes another process's Take fail. known is false when it cannot tell, and held is then false: a caller
// must not read that as "not held".
//
// It compares the FLOCK lines of /proc/locks with the file. Such a line is
// `1: FLOCK  ADVISORY  WRITE 4242 00:23:12345 0 EOF`: the holder's process id, then the file's device and inode. The
// lock is held when one of these is true:
//   - a line has the file's device and inode;
//   - a line has the file's inode and the process id of the file's entry (WriteHolder), and that process started when
//     the entry says. On some file systems the device differs: for btrfs, stat gives 0:3c and the list 00:23;
//   - a line has the file's inode, and /proc/<pid>/fd of its process shows the file open. This decides when there is
//     no entry, or one that an earlier holder left: an older ygg writes none.
//
// It is not held when the file is not there, or, as far as the list tells, when no line has its inode or the open files
// of each such line's process were read and none is the file. Otherwise it cannot tell.
//
// A long list comes in pieces, and one reading of it can lack a lock that is held all along (readLocks). When it shows
// no holder, and the file's entry names a process that lives, that process's open files tell. Without that the list is
// read again, up to looksMax times, until it shows the lock. So for a long list two answers of "not held" rest on
// odds: for a lock whose file has no entry of its holder (an older ygg took it), and in the moment between the lock
// and the entry. The same is so between the emptying of an entry and the unlock, by
// a process that is not dumpable (releaser).
//
// The kernel leaves a lock out of the list when its holder is outside the reader's process id namespace: a reader in a
// container does not see the lock of a process on the host.
func HeldOrUnknown(path string) (held, known bool) {
	known = true
	for range looksMax {
		h, k, sure := look(path)
		if h {
			return true, true
		}
		known = known && k // a later look that lacks the lock does not tell what an earlier one could not
		if sure {
			break
		}
	}
	return false, known
}

// looksMax is how often HeldOrUnknown reads a long list that does not show the lock. With locks churning as fast as two
// threads can, up to one reading in seven lacked a held lock.
const looksMax = 20

// look is one look of HeldOrUnknown. sure is true when another look has nothing to add: the list is sure to lack no
// lock, or the answer does not come from it.
func look(path string) (held, known, sure bool) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return false, errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR), true
	}
	entryPID, entryStart, named := readHolder(path, &st)
	list, err := readLocks()
	if err != nil {
		return false, false, true
	}
	sure = len(list) <= shortList
	pids, held, known := lines(list, &st)
	if held {
		return true, true, true
	}
	lives := named && ProcStart(entryPID) == entryStart
	if lives && slices.Contains(pids, entryPID) {
		return true, true, true
	}
	if lives && !sure && !ended(entryPID) {
		pids = append(pids, entryPID)
	}
	for _, pid := range pids {
		open, looked := hasOpen(pid, &st)
		if open {
			return true, true, true
		}
		known = known && looked
	}
	return false, known, sure
}

// ended reports whether process pid has ended and waits for its parent to reap it. It holds no lock then, but it keeps
// its id and its start, and its open files may refuse to be read.
func ended(pid int) bool {
	fields := ProcStat(pid)
	return len(fields) > 0 && fields[0] == "Z"
}

// shortList is the most bytes of a list that is sure to be complete: half of the smallest page. The kernel had room for
// more lines in the one piece it gave, so it was at the end of the list, which it keeps locked while it makes a piece.
const shortList = 2048

// openLocks opens the kernel's list of locks. A test replaces it, to give the list in pieces of its own.
var openLocks = func() (io.ReadCloser, error) { return os.Open(procLocks) }

// readLocks reads the kernel's list. The kernel gives at most about a page (some 60 locks) to each read, whatever the
// size of the buffer, and finds its place again by counting. A lock released between two reads moves the rest up by
// one, so the next piece lacks a lock, or is empty and looks like the end. Nothing in the list shows that.
func readLocks() ([]byte, error) {
	f, err := openLocks()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// More than a page. The kernel ends a piece as soon as it has what a read asks for, so with a small buffer (that of
	// io.ReadAll) a short list too would come in pieces, and shortList would be wrong.
	buf := make([]byte, 64<<10)
	var list []byte
	for {
		n, err := f.Read(buf)
		list = append(list, buf[:n]...)
		if errors.Is(err, io.EOF) {
			return list, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// lines looks in the kernel's list for the FLOCK lines of the file st describes: held is true when one has its device
// and inode, and pids are the processes of those that have its inode and another device. known is false when the
// process of such a line cannot be read.
func lines(list []byte, st *syscall.Stat_t) (pids []int, held, known bool) {
	major := (st.Dev>>8)&0xfff | (st.Dev>>32)&^0xfff
	minor := st.Dev&0xff | (st.Dev>>12)&^0xff
	id := fmt.Sprintf("%02x:%02x:%d", major, minor, st.Ino)
	ino := fmt.Sprint(st.Ino)
	known = true
	for line := range strings.Lines(string(list)) {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[1] != "FLOCK" {
			continue
		}
		if fields[5] == id {
			return nil, true, true
		}
		if fields[5][strings.LastIndexByte(fields[5], ':')+1:] != ino {
			continue
		}
		if pid, err := strconv.ParseUint(fields[4], 10, 31); err != nil || pid == 0 {
			known = false
		} else {
			pids = append(pids, int(pid))
		}
	}
	return pids, false, known
}

// hasOpen reports whether process pid has the file st describes open. It stats what /proc/<pid>/fd/<n> links to and
// opens none of it. looked is false when one of them could not be looked at; one closed meanwhile is no such case.
func hasOpen(pid int, st *syscall.Stat_t) (open, looked bool) {
	dir := filepath.Join(procRoot, strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(dir)
	looked = err == nil
	for _, e := range entries {
		var fst syscall.Stat_t
		switch err := syscall.Stat(filepath.Join(dir, e.Name()), &fst); {
		case err == nil && fst.Dev == st.Dev && fst.Ino == st.Ino:
			return true, true
		case err != nil && !errors.Is(err, syscall.ENOENT):
			looked = false
		}
	}
	return false, looked
}
