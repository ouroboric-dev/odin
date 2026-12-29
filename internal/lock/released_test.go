package lock

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// What a release does to the entry, seen at the moment of the unlock: a process that no other may look into has emptied
// it by then, and every other process leaves it. A file that was put at the lock's path meanwhile is not touched.
func TestTheEntryAtTheUnlock(t *testing.T) {
	// serial: marks this process, and replaces unlock
	was := unlock
	t.Cleanup(func() { unlock = was })
	mark := func(dumpable uintptr) {
		t.Helper()
		if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, dumpable, 0); errno != 0 {
			t.Fatal(errno)
		}
	}
	t.Cleanup(func() { mark(1) })
	for name, take := range map[string]func(string) (func(), error){"Take": Take, "TakeThere": TakeThere} {
		for _, dumpable := range []uintptr{0, 1} {
			mark(1)
			path := filepath.Join(t.TempDir(), "l")
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			release, err := take(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path, path+".moved"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("1 1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			mark(dumpable)
			atUnlock := int64(-1)
			unlock = func(f *os.File) error {
				if st, err := f.Stat(); err == nil {
					atUnlock = st.Size()
				}
				return was(f)
			}
			release()
			if empty := atUnlock == 0; atUnlock < 0 || empty != (dumpable == 0) {
				t.Errorf("%s, dumpable %d: the entry has %d bytes at the unlock", name, dumpable, atUnlock)
			}
			if st, err := os.Stat(path + ".moved"); err != nil || st.Size() != atUnlock {
				t.Errorf("%s, dumpable %d: the entry changed after the unlock (%v)", name, dumpable, err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "1 1\n" {
				t.Errorf("%s, dumpable %d: another file at the path is %q (%v)", name, dumpable, data, err)
			}
			if again, err := take(path + ".moved"); err != nil {
				t.Errorf("%s, dumpable %d: it is still held: %v", name, dumpable, err)
			} else {
				again()
			}
		}
	}
}
