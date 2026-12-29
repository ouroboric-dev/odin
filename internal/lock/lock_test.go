package lock

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestTakeAllowsOneHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locks", "repos-api.lock")
	release, err := Take(path)
	if err != nil {
		t.Fatalf("Take() = %v (it creates the directory too)", err)
	}
	if _, err := Take(path); !errors.Is(err, ErrHeld) {
		t.Errorf("a second Take() = %v, want ErrHeld", err)
	}
	release()
	again, err := Take(path)
	if err != nil {
		t.Fatalf("Take() after release = %v", err)
	}
	again()
}

func TestHeldOrUnknownNeitherLocksNorCreates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	want(t, "no lock file", path, answerNotHeld)
	if _, err := os.Stat(path); err == nil {
		t.Error("HeldOrUnknown() created the lock file")
	}
	release, err := Take(path)
	if err != nil {
		t.Fatal(err)
	}
	want(t, "held", path, answerHeld)
	release()
	want(t, "released", path, answerNotHeld)
	// HeldOrUnknown only reads, so a Take right after it never meets a lock it took.
	for i := 0; i < 100; i++ {
		HeldOrUnknown(path)
		r, err := Take(path)
		if err != nil {
			t.Fatalf("Take() after HeldOrUnknown() = %v", err)
		}
		r()
	}
}

// fakeLocks points procLocks at a file holding line, and procRoot at root; it restores both after the test.
func fakeLocks(t *testing.T, line, root string) {
	t.Helper()
	oldL, oldR := procLocks, procRoot
	t.Cleanup(func() { procLocks, procRoot = oldL, oldR })
	procLocks = filepath.Join(t.TempDir(), "locks")
	if err := os.WriteFile(procLocks, []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	procRoot = root
}

// lockLine builds a FLOCK line for path's inode: on its own device, or on another one.
func lockLine(t *testing.T, path, kind string, pid int, otherDev bool) string {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		t.Fatal(err)
	}
	major := (st.Dev>>8)&0xfff | (st.Dev>>32)&^0xfff
	minor := st.Dev&0xff | (st.Dev>>12)&^0xff
	if otherDev {
		major++
	}
	return fmt.Sprintf("1: %s  ADVISORY  WRITE %d %02x:%02x:%d 0 EOF", kind, pid, major, minor, st.Ino)
}

func TestHeldOrUnknownFindsHolderOnOtherDevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	release, err := Take(path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	fakeLocks(t, lockLine(t, path, "FLOCK", os.Getpid(), true), "/proc")
	if held, known := HeldOrUnknown(path); !held || !known {
		t.Errorf("HeldOrUnknown() = %t, %t; want true, true", held, known)
	}
}

func TestHeldOrUnknownHolderWithoutLockFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fakeLocks(t, lockLine(t, path, "FLOCK", os.Getpid(), true), "/proc")
	if held, known := HeldOrUnknown(path); held || !known {
		t.Errorf("HeldOrUnknown() = %t, %t; want false, true", held, known)
	}
}

func TestHeldOrUnknownHolderUnreadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fakeLocks(t, lockLine(t, path, "FLOCK", 4242, true), t.TempDir())
	if held, known := HeldOrUnknown(path); held || known {
		t.Errorf("HeldOrUnknown() = %t, %t; want false, false", held, known)
	}
}

func TestHeldOrUnknownSameInodeOtherDevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	fd := filepath.Join(root, "4242", "fd")
	if err := os.MkdirAll(fd, 0o750); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(other, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fakeLocks(t, lockLine(t, path, "FLOCK", 4242, true), root)
	if held, known := HeldOrUnknown(path); held || !known {
		t.Errorf("empty fd folder: HeldOrUnknown() = %t, %t; want false, true", held, known)
	}
	if err := os.Symlink(other, filepath.Join(fd, "3")); err != nil {
		t.Fatal(err)
	}
	if held, known := HeldOrUnknown(path); held || !known {
		t.Errorf("other file: HeldOrUnknown() = %t, %t; want false, true", held, known)
	}
}

func TestHeldOrUnknownSameDeviceAnyPid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fakeLocks(t, lockLine(t, path, "FLOCK", 4242, false), t.TempDir())
	if held, known := HeldOrUnknown(path); !held || !known {
		t.Errorf("HeldOrUnknown() = %t, %t; want true, true", held, known)
	}
	for _, kind := range []string{"-> FLOCK", "POSIX"} {
		fakeLocks(t, lockLine(t, path, kind, 4242, false), t.TempDir())
		if held, known := HeldOrUnknown(path); held || !known {
			t.Errorf("%s line: HeldOrUnknown() = %t, %t; want false, true", kind, held, known)
		}
	}
}

// helperEnv names the lock file that TestHelperHoldsALock takes, in a process of its own.
const helperEnv = "ODIN_LOCK_TEST_HELPER"

// TestHelperHoldsALock is no test: another test starts it as a second process, which takes a lock, says so, and
// holds it until its standard input ends. The process marks itself, so that no other process of the user may look
// into its /proc/<pid>/fd: with TMPDIR on btrfs, only the entry of the lock file then tells that the lock is held.
func TestHelperHoldsALock(t *testing.T) {
	path := os.Getenv(helperEnv)
	if path == "" {
		t.Skip("only as another test's second process")
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		t.Fatal(errno)
	}
	release, err := Take(path)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("holding")
	if os.Getenv(helperEnv+"_RELEASE") != "" { // it releases when told, and lives on
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		release()
		fmt.Println("released")
		release = func() {}
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	release()
}

// A process that no other may look into releases a lock and lives on. Its entry would leave every reader of a long list
// unable to tell, so it takes the entry back.
func TestReleasedByAProcessThatIsNotSeen(t *testing.T) {
	// serial: replaces openLocks
	path := filepath.Join(t.TempDir(), "l")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldsALock$", "-test.v")
	cmd.Env = append(os.Environ(), helperEnv+"="+path, helperEnv+"_RELEASE=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); _, _ = io.Copy(io.Discard, out); _ = cmd.Wait() })
	lines := bufio.NewScanner(out)
	said := func(word string) {
		t.Helper()
		for lines.Scan() {
			if lines.Text() == word {
				return
			}
		}
		t.Fatalf("the helper never said %s: %v", word, lines.Err())
	}
	said("holding")
	if _, err := fmt.Fprintln(in); err != nil {
		t.Fatal(err)
	}
	said("released")
	longList(t)
	if held, known := HeldOrUnknown(path); held || !known {
		t.Errorf("HeldOrUnknown() = %t, %t; want false, true", held, known)
	}
}

// The entry goes while the lock is still held: emptied after it, it could be the next holder's.
func TestTheNextHoldersEntryIsNeverLost(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "l")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperTakesAndReleases$")
	cmd.Env = append(os.Environ(), helperEnv+"_LOOP="+path)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); _ = cmd.Wait() })
	mine := fmt.Sprintf("%d %d\n", os.Getpid(), ProcStart(os.Getpid()))
	for took, until := 0, time.Now().Add(20*time.Second); took < 2000; {
		if time.Now().After(until) {
			t.Fatalf("took the lock %d times only", took)
		}
		release, err := Take(path)
		if errors.Is(err, ErrHeld) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		took++
		for range 3 {
			if data, err := os.ReadFile(path); err != nil || string(data) != mine {
				release()
				t.Fatalf("while this process holds the lock, its entry is %q (%v)", data, err)
			}
		}
		release()
	}
}

// TestHelperTakesAndReleases is no test: a process that no other may look into takes and releases a lock in a loop,
// until its standard input ends.
func TestHelperTakesAndReleases(t *testing.T) {
	path := os.Getenv(helperEnv + "_LOOP")
	if path == "" {
		t.Skip("only as another test's second process")
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		t.Fatal(errno)
	}
	var ended atomic.Bool
	go func() { _, _ = io.Copy(io.Discard, os.Stdin); ended.Store(true) }()
	for !ended.Load() {
		if release, err := Take(path); err == nil {
			release()
		}
	}
}

// Between the emptying of the entry and the unlock the lock is held and has no entry: that is not "free".
func TestAHeldLockWithNoEntry(t *testing.T) {
	// serial: replaces openLocks and procRoot
	path := filepath.Join(t.TempDir(), "l")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fakeLocks(t, lockLine(t, path, "FLOCK", 4242, false), t.TempDir())
	if held, known := HeldOrUnknown(path); !held || !known {
		t.Errorf("the list has it: HeldOrUnknown() = %t, %t; want true, true", held, known)
	}
	// On a file system whose device differs in the list, the holder's open files decide, and they can't be read.
	fakeLocks(t, lockLine(t, path, "FLOCK", 4242, true), t.TempDir())
	if held, known := HeldOrUnknown(path); held || known {
		t.Errorf("another device: HeldOrUnknown() = %t, %t; want false, false", held, known)
	}
}

// A process that is killed leaves its entry. When its number is another program's now, the start tells: the lock is free,
// and nothing is asked of that program.
func TestTheEntryOfAKilledProcess(t *testing.T) {
	// serial: replaces openLocks
	path := filepath.Join(t.TempDir(), "l")
	stranger, _ := holdElsewhere(t, filepath.Join(t.TempDir(), "other")) // lives, and no other may look into it
	if err := os.WriteFile(path, fmt.Appendf(nil, "%d %d\n", stranger, ProcStart(stranger)+1), 0o644); err != nil {
		t.Fatal(err)
	}
	longList(t)
	if held, known := HeldOrUnknown(path); held || !known {
		t.Errorf("HeldOrUnknown() = %t, %t; want false, true", held, known)
	}
}

// A lock that a process holds that no other may look into, and that a long list misses, is never "free".
func TestAHeldLockThatTheListMisses(t *testing.T) {
	// serial: replaces openLocks
	path := filepath.Join(t.TempDir(), "l")
	holdElsewhere(t, path)
	longList(t)
	if held, known := HeldOrUnknown(path); held || known {
		t.Errorf("HeldOrUnknown() = %t, %t; want false, false", held, known)
	}
}

// longList gives a list of locks that is too long to be sure of, with none of them on a file of a test.
func longList(t *testing.T) {
	t.Helper()
	was := openLocks
	t.Cleanup(func() { openLocks = was })
	openLocks = func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(strings.Repeat("1: POSIX  ADVISORY  WRITE 1 00:00:1 0 EOF\n", 100))), nil
	}
}

// holdElsewhere takes the lock at path in another process and returns that process's id. The lock goes with stop, or
// at the end of the test.
func holdElsewhere(t *testing.T, path string) (pid int, stop func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldsALock$", "-test.v")
	cmd.Env = append(os.Environ(), helperEnv+"="+path)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := false
	stop = func() {
		if !done {
			done = true
			in.Close()
			_, _ = io.Copy(io.Discard, out)
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if sc.Text() == "holding" {
			return cmd.Process.Pid, stop
		}
	}
	t.Fatal("the second process did not take the lock")
	return 0, nil
}

// startOf is the test's own reading of field 22 of /proc/<pid>/stat.
func startOf(t *testing.T, pid int) string {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(b), ") ")
	if !ok {
		t.Fatalf("no command name in %q", b)
	}
	return strings.Fields(after)[19]
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fakeProcess makes process pid in the fake /proc at root: it started at start, and its command name holds spaces and
// brackets. Its fd folder is a file, so nobody can read it (also root).
func fakeProcess(t *testing.T, root string, pid int, start string) {
	t.Helper()
	dir := filepath.Join(root, strconv.Itoa(pid))
	// Fields 1 and 2, the state (3), fields 4 to 21, the start (22), and two more.
	write(t, filepath.Join(dir, "stat"), fmt.Sprintf("%d (a ) S 9 (b) S%s %s 77 88\n", pid, strings.Repeat(" 5", 18), start))
	if err := os.RemoveAll(filepath.Join(dir, "fd")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "fd"), "")
}

// opens gives the fake process pid an fd folder that can be read, with a link to each file.
func opens(t *testing.T, root string, pid int, files ...string) {
	t.Helper()
	fd := filepath.Join(root, strconv.Itoa(pid), "fd")
	if err := os.RemoveAll(fd); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fd, 0o755); err != nil {
		t.Fatal(err)
	}
	for i, f := range files {
		if err := os.Symlink(f, filepath.Join(fd, strconv.Itoa(3+i))); err != nil {
			t.Fatal(err)
		}
	}
}

const (
	answerHeld    = "held"
	answerNotHeld = "not held"
	answerUnknown = "cannot tell"
)

func answer(path string) string {
	held, known := HeldOrUnknown(path)
	switch {
	case held && known:
		return answerHeld
	case held:
		return "held, but not known"
	case known:
		return answerNotHeld
	}
	return answerUnknown
}

func want(t *testing.T, what, path, answered string) {
	t.Helper()
	if got := answer(path); got != answered {
		t.Errorf("%s: %s; want %s", what, got, answered)
	}
}

// R25: who takes a lock writes one line into its file, its process id and that process's start time.
func TestTheFileNamesItsHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	write(t, path, "4194304 18446744073709551615\nand more that an earlier writer left\n")
	release, err := Take(path)
	if err != nil {
		t.Fatal(err)
	}
	mine := fmt.Sprintf("%d %s\n", os.Getpid(), startOf(t, os.Getpid()))
	if got := content(t, path); got != mine {
		t.Errorf("after Take() the file holds %q, want %q", got, mine)
	}
	want(t, "held by this process", path, answerHeld)
	release()
	want(t, "released, its entry still there", path, answerNotHeld)

	pid, stop := holdElsewhere(t, path)
	theirs := fmt.Sprintf("%d %s\n", pid, startOf(t, pid))
	if got := content(t, path); got != theirs {
		t.Errorf("after another process took the lock the file holds %q, want %q", got, theirs)
	}
	if _, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid)); err == nil && os.Getuid() != 0 {
		t.Error("the other process's open files can be read: the next line does not show that the entry tells")
	}
	want(t, "held by another process", path, answerHeld)
	stop()
	want(t, "the other process ended", path, answerNotHeld)
}

// On a file system where only the inode of a line matches (btrfs), and with no right to look into any process, the
// file alone tells that the lock is held.
func TestHeldByTheFileAlone(t *testing.T) {
	path, root := filepath.Join(t.TempDir(), "lock"), t.TempDir()
	write(t, path, "4242 987654\n")
	fakeProcess(t, root, 4242, "987654")
	fakeProcess(t, root, 17, "11")
	other := lockLine(t, path, "FLOCK", 17, true)
	fakeLocks(t, other+"\n"+lockLine(t, path, "FLOCK", 4242, true), root)
	want(t, "the entry names the holder", path, answerHeld)
	fakeLocks(t, lockLine(t, path, "FLOCK", 4242, true)+"\n"+other, root)
	want(t, "the holder's line first", path, answerHeld)
}

// A process id is used again after its process ended: the start time tells the two apart.
func TestAnotherProcessWithTheSameID(t *testing.T) {
	path, root := filepath.Join(t.TempDir(), "lock"), t.TempDir()
	write(t, path, "4242 987654\n")
	fakeProcess(t, root, 4242, "987655")
	fakeLocks(t, lockLine(t, path, "FLOCK", 4242, true), root)
	want(t, "another start time", path, answerUnknown)
	if err := os.Remove(filepath.Join(root, "4242", "stat")); err != nil {
		t.Fatal(err)
	}
	want(t, "no start time to read", path, answerUnknown)
	write(t, filepath.Join(root, "4242", "stat"), "4242 (cut")
	want(t, "a start time cut short", path, answerUnknown)
}

func TestCannotTell(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "lock")
	write(t, path, "")
	fakeProcess(t, root, 4242, "987654")
	line := lockLine(t, path, "FLOCK", 4242, true)
	fakeLocks(t, line, root)
	want(t, "no entry, and fd cannot be read", path, answerUnknown)
	opens(t, root, 4242, path)
	want(t, "no entry, and fd shows the file", path, answerHeld)
	opens(t, root, 4242, root)
	want(t, "no entry, and fd does not show the file", path, answerNotHeld)

	// The folder can be listed, but one of its files cannot be looked at: that one may be the lock file.
	loop := filepath.Join(dir, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	opens(t, root, 4242, loop)
	want(t, "one open file cannot be looked at", path, answerUnknown)
	opens(t, root, 4242, loop, path)
	want(t, "one cannot, and another is the lock file", path, answerHeld)

	// One holder's folder can be read and the other's cannot.
	opens(t, root, 4242, root)
	fakeProcess(t, root, 17, "11")
	fakeLocks(t, line+"\n"+lockLine(t, path, "FLOCK", 17, true), root)
	want(t, "one of two holders cannot be read", path, answerUnknown)

	want(t, "a lock file that is not there", filepath.Join(dir, "none"), answerNotHeld)
	want(t, "a lock file in a folder that is not there", filepath.Join(dir, "none", "lock"), answerNotHeld)
	want(t, "a lock file that cannot be looked at", loop, answerUnknown)

	write(t, path, "4242 987654\n") // its process lives, and holds nothing
	fakeLocks(t, "1: FLOCK  ADVISORY  WRITE 4242 00:23:1 0 EOF", root)
	want(t, "a list with no line for the inode", path, answerNotHeld)
	procLocks = filepath.Join(dir, "no-locks")
	want(t, "a list that cannot be opened", path, answerUnknown)
	want(t, "no list and no lock file", filepath.Join(dir, "none"), answerNotHeld)
	procLocks = dir // it opens, and cannot be read
	want(t, "a list that cannot be read", path, answerUnknown)
}

// An older ygg writes no entry, so the file can name an earlier holder while another process holds the lock. Then the
// fd folder of the line's process tells, as before.
func TestAnEntryOfAnEarlierHolder(t *testing.T) {
	path, root := filepath.Join(t.TempDir(), "lock"), t.TempDir()
	write(t, path, "17 11\n")
	fakeProcess(t, root, 17, "11") // the earlier holder still lives
	fakeProcess(t, root, 4242, "987654")
	fakeLocks(t, lockLine(t, path, "FLOCK", 4242, true), root)
	want(t, "the holder's fd cannot be read", path, answerUnknown)
	opens(t, root, 4242, root, path)
	want(t, "the holder has the file open", path, answerHeld)
	opens(t, root, 4242, root)
	want(t, "the line's process does not have it open", path, answerNotHeld)
}

func TestABadEntry(t *testing.T) {
	path, root := filepath.Join(t.TempDir(), "lock"), t.TempDir()
	const good = "4242 987654\n"
	write(t, path, good)
	fakeProcess(t, root, 4242, "987654")
	fakeLocks(t, lockLine(t, path, "FLOCK", 4242, true), root)
	want(t, "a good entry", path, answerHeld)
	bad := map[string]string{
		"a negative process id":  "-4242 987654\n",
		"a negative start":       "4242 -987654\n",
		"a plus sign":            "+4242 987654\n",
		"letters":                "4242 987654x\n",
		"hexadecimal":            "0x1092 987654\n",
		"a zero in front":        "04242 987654\n",
		"1 MB of text":           strings.Repeat("x", 1<<20),
		"1 MB after a good one":  good + strings.Repeat("x", 1<<20),
		"a line break in it":     "4242\n987654\n",
		"a second line":          good + good,
		"an empty second line":   good + "\n",
		"a carriage return":      "4242 987654\r\n",
		"two spaces":             "4242  987654\n",
		"a tab":                  "4242\t987654\n",
		"a space in front":       " 4242 987654\n",
		"a space at the end":     "4242 987654 \n",
		"one number":             "4242\n",
		"three numbers":          "4242 987654 1\n",
		"a number past 64 bits":  "4242 98765498765498765498\n",
		"a process id past 31":   "4294971538 987654\n",
		"a NUL":                  "4242 987654\x00",
		"a NUL before the break": "4242 987654\x00\n",
	}
	for n := range len(good) {
		bad[fmt.Sprintf("cut short to %d bytes", n)] = good[:n]
	}
	for what, text := range bad {
		write(t, path, text)
		want(t, what, path, answerUnknown)
	}
	// A start of 0 is what an unknown one reads as: the two must never match.
	write(t, path, "4242 0\n")
	want(t, "a start of 0", path, answerUnknown)
	fakeProcess(t, root, 4242, "0")
	want(t, "a start of 0, twice", path, answerUnknown)
}

func TestAFailedTakeChangesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	holdElsewhere(t, path)
	const planted = "what the holder left there"
	write(t, path, planted) // it truncates, and keeps the inode
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if release, err := Take(path); err == nil {
		release()
		t.Fatal("Take() took a lock that another process holds")
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := content(t, path); got != planted || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("a failed Take() left %q, changed at %v; want %q, %v", got, after.ModTime(), planted, before.ModTime())
	}
}

// Take writes into the lock file, so it must not follow a link, at the file or at its folder: a repository could hold
// one that points at any file of the person who runs ygg.
func TestTakeFollowsNoLink(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "a folder of the person")
	target := filepath.Join(home, "lock")
	write(t, target, "precious")
	linkedFile, linkedFolder := filepath.Join(dir, "locks", "lock"), filepath.Join(dir, "linked")
	if err := os.Mkdir(filepath.Dir(linkedFile), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{linkedFile: target, linkedFolder: home} {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	for what, path := range map[string]string{"the file": linkedFile, "its folder": filepath.Join(linkedFolder, "lock"),
		"its folder, and no file there": filepath.Join(linkedFolder, "new")} {
		if release, err := Take(path); err == nil {
			release()
			t.Errorf("Take() followed a link: %s", what)
		} else if errors.Is(err, ErrHeld) || !strings.Contains(err.Error(), "is a link") {
			t.Errorf("%s: Take() = %v, want an error that names the link", what, err)
		}
	}
	if got := content(t, target); got != "precious" {
		t.Errorf("Take() wrote %q through a link", got)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 1 {
		t.Errorf("Take() made a file through a link: %v, %v", entries, err)
	}
}

// Two readers look while the holder writes its entry, over and over: they see the entry, or none, and never say that
// the lock is not held.
func TestReadersWhileTheHolderWrites(t *testing.T) {
	path, root := filepath.Join(t.TempDir(), "lock"), t.TempDir()
	write(t, path, "4194304 18446744073709551615\n")
	fakeProcess(t, root, os.Getpid(), "987654")
	fakeLocks(t, lockLine(t, path, "FLOCK", os.Getpid(), true), root)
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	stop, wrong := make(chan struct{}), make(chan string, 2)
	for range 2 {
		go func() {
			bad := ""
			for {
				select {
				case <-stop:
					wrong <- bad
					return
				default:
				}
				if got := answer(path); got != answerHeld && got != answerUnknown {
					bad = got
				}
			}
		}()
	}
	for range 5000 {
		if err := WriteHolder(f); err != nil {
			t.Error(err)
			break
		}
	}
	close(stop)
	for range 2 {
		if bad := <-wrong; bad != "" {
			t.Errorf("a reader said %q while the lock was held", bad)
		}
	}
	want(t, "after the last write", path, answerHeld)
}

// The kernel gives /proc/locks a page at a time, and a lock released between two pages moves the rest up by one, so
// one reading can lack a lock that is held all along. A held lock must never read as not held for that.
func TestAHeldLockIsSeenWhileOthersComeAndGo(t *testing.T) {
	dir := t.TempDir()
	open := func(name string) *os.File {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	// More than a page of locks that stay, and two goroutines that take and release others.
	for i := range 150 {
		if err := syscall.Flock(int(open(fmt.Sprint("stays-", i)).Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
	}
	stop, ended := make(chan struct{}), make(chan struct{})
	for g := range 2 {
		var files []*os.File
		for i := range 60 {
			files = append(files, open(fmt.Sprintf("goes-%d-%d", g, i)))
		}
		go func() {
			defer func() { ended <- struct{}{} }()
			for {
				for _, how := range []int{syscall.LOCK_EX, syscall.LOCK_UN} {
					for _, f := range files {
						_ = syscall.Flock(int(f.Fd()), how)
					}
				}
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
	}
	defer func() { close(stop); <-ended; <-ended }()

	named, unnamed := filepath.Join(dir, "named"), filepath.Join(dir, "unnamed")
	holdElsewhere(t, named)
	holdElsewhere(t, unnamed)
	write(t, unnamed, "") // as an older ygg leaves it
	for _, path := range []string{named, unnamed} {
		missed, looks := 0, 0
		for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); looks++ {
			if held, known := HeldOrUnknown(path); !held && known {
				missed++
			}
		}
		if missed > 0 {
			t.Errorf("%s: %d of %d looks said that a held lock is not held", filepath.Base(path), missed, looks)
		}
	}
}

// One lock that is taken and released without a pause, always with the same line in the list: each lock that is held
// all along must be seen, wherever it stands. Two readings that lack one can then be the same to the byte.
func TestEachHeldLockIsSeenWhileOneComesAndGoes(t *testing.T) {
	dir := t.TempDir()
	open := func(name string) *os.File {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	var stay []string
	for i := range 150 {
		f := open(fmt.Sprint("stays-", i))
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
		stay = append(stay, f.Name())
	}
	goes, stop, ended := open("goes"), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			select {
			case <-stop:
				return
			default:
				_ = syscall.Flock(int(goes.Fd()), syscall.LOCK_EX)
				_ = syscall.Flock(int(goes.Fd()), syscall.LOCK_UN)
			}
		}
	}()
	defer func() { close(stop); <-ended }()
	missed, looks := 0, 0
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); looks++ {
		if held, known := HeldOrUnknown(stay[looks%len(stay)]); !held && known {
			missed++
		}
	}
	t.Logf("%d of %d looks said that a held lock is not held", missed, looks)
	if missed > 0 {
		t.Fail()
	}
}

// inPieces is a list that the kernel gives piece by piece, one for each read.
type inPieces []string

func (p *inPieces) Read(b []byte) (int, error) {
	if len(*p) == 0 {
		return 0, io.EOF
	}
	n := copy(b, (*p)[0])
	*p = (*p)[1:]
	return n, nil
}

func (*inPieces) Close() error { return nil }

// fakeReadings makes each reading of the kernel's list the next of lists, and the last one again and again; it returns
// how many there were.
func fakeReadings(t *testing.T, lists ...inPieces) *int {
	t.Helper()
	was, reads := openLocks, 0
	t.Cleanup(func() { openLocks = was })
	openLocks = func() (io.ReadCloser, error) {
		list := slices.Clone(lists[min(reads, len(lists)-1)])
		reads++
		return &list, nil
	}
	return &reads
}

// fullPiece is as much of a list as the kernel gives to one read, with no line of a test's file. n tells two apart.
func fullPiece(n int) string {
	var b strings.Builder
	for i := 1; b.Len() < 4040; i++ {
		fmt.Fprintf(&b, "%d: POSIX  ADVISORY  WRITE %d 00:23:1 0 EOF\n", i, 5000+n)
	}
	return b.String()
}

// A list that lacks the lock is read again, until it shows the lock or was read looksMax times. Only a short list is
// sure: the kernel had room for more, so it was at its end.
func TestAListInPiecesIsReadAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	write(t, path, "")
	mine := lockLine(t, path, "FLOCK", 4242, false) + "\n"
	other := "9: FLOCK  ADVISORY  WRITE 17 00:23:1 0 EOF\n"
	check := func(what, answered string, times int, lists ...inPieces) {
		t.Helper()
		reads := fakeReadings(t, lists...)
		want(t, what, path, answered)
		if *reads != times {
			t.Errorf("%s: %d readings, want %d", what, *reads, times)
		}
	}
	check("a short list without it", answerNotHeld, 1, inPieces{other}, inPieces{mine})
	check("an empty list", answerNotHeld, 1, inPieces{}, inPieces{mine})
	check("it is in the second piece", answerHeld, 1, inPieces{fullPiece(0), mine})
	// A lock of the first piece was released between the reads: the second read starts past the end.
	check("one full piece", answerHeld, 2, inPieces{fullPiece(0)}, inPieces{fullPiece(0), mine})
	// The other locks come and go with the same lines.
	same := inPieces{fullPiece(0), other}
	check("the same list three times", answerHeld, 4, same, same, same, inPieces{fullPiece(0), mine})
	check("a list that never shows it", answerNotHeld, looksMax, same)
}

// When a long list does not show the lock, and the entry names a process that lives, that process is asked.
func TestALongListWithoutTheLockAsksTheEntrysProcess(t *testing.T) {
	path, root := filepath.Join(t.TempDir(), "lock"), t.TempDir()
	write(t, path, "4242 987654\n")
	fakeProcess(t, root, 4242, "987654")
	fakeLocks(t, "", root)
	long := inPieces{fullPiece(0), fullPiece(1)}
	fakeReadings(t, long)
	want(t, "its fd cannot be read", path, answerUnknown)
	opens(t, root, 4242, path)
	want(t, "it has the file open", path, answerHeld)
	opens(t, root, 4242, root)
	want(t, "it does not have the file open", path, answerNotHeld)

	// A process that ended and waits for its parent keeps its id and its start, but holds no lock, and its fd folder may
	// refuse to be read.
	fakeProcess(t, root, 4242, "987654")
	stat := filepath.Join(root, "4242", "stat")
	alive := content(t, stat)
	write(t, stat, strings.Replace(alive, "(b) S", "(b) Z", 1))
	want(t, "it ended and was not reaped", path, answerNotHeld)
	write(t, stat, alive)
	want(t, "the same process, alive", path, answerUnknown)

	// An answer that could not be told in one look is not made up for by a later look that lacks the lock.
	fakeProcess(t, root, 4242, "987654")
	fakeProcess(t, root, 17, "11")
	write(t, path, "")
	fakeReadings(t, inPieces{fullPiece(0), lockLine(t, path, "FLOCK", 17, true) + "\n"}, long)
	want(t, "a holder that cannot be read, then no line", path, answerUnknown)

	write(t, path, "4242 987655\n")
	fakeReadings(t, long)
	want(t, "the entry's process has ended, and its id is used again", path, answerNotHeld)
	write(t, path, "4242 987654\n")
	fakeReadings(t, inPieces{"1: FLOCK  ADVISORY  WRITE 17 00:23:1 0 EOF\n"})
	want(t, "a short list is sure", path, answerNotHeld)
}
