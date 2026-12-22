package lock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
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

func TestHeldNeitherLocksNorCreates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	if Held(path) {
		t.Error("Held() = true for a lock file that doesn't exist")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("Held() created the lock file")
	}
	release, err := Take(path)
	if err != nil {
		t.Fatal(err)
	}
	if !Held(path) {
		t.Error("Held() = false while held")
	}
	release()
	if Held(path) {
		t.Error("Held() = true after release")
	}
	// Held only reads /proc/locks, so a Take right after it never meets a lock Held took.
	for i := 0; i < 100; i++ {
		Held(path)
		r, err := Take(path)
		if err != nil {
			t.Fatalf("Take() after Held() = %v", err)
		}
		r()
	}
}

// HeldOrUnknown gives what Held gives, and says when it cannot tell: Held reads a /proc/locks it cannot open as "not
// held", and HeldOrUnknown as not known.
func TestHeldOrUnknownAgreesWithHeld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	agree := func(when string, want bool) {
		t.Helper()
		held, known := HeldOrUnknown(path)
		if held != Held(path) || held != want || !known {
			t.Errorf("%s: HeldOrUnknown() = %t, %t and Held() = %t; want %t, true and %t", when, held, known, Held(path), want, want)
		}
	}
	agree("no lock file", false)
	release, err := Take(path)
	if err != nil {
		t.Fatal(err)
	}
	agree("held", true)
	release()
	agree("released", false)

	release, err = Take(path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	old := procLocks
	procLocks = filepath.Join(t.TempDir(), "no-locks")
	defer func() { procLocks = old }()
	if held, known := HeldOrUnknown(path); held || known {
		t.Errorf("HeldOrUnknown() with no /proc/locks = %t, %t; want false, false", held, known)
	}
	if Held(path) {
		t.Error("Held() with no /proc/locks = true; want false, as before")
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
	if !Held(path) {
		t.Error("Held() = false; want true")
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
	if Held(path) {
		t.Error("Held() = true; want false")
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
	if Held(path) {
		t.Error("Held() = true; want false")
	}
}

func TestHeldOrUnknownSameInodeOtherDevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	fd := filepath.Join(root, "4242", "fd")
	if err := os.MkdirAll(fd, 0o755); err != nil {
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
	if Held(path) {
		t.Error("Held() = true; want false")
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
