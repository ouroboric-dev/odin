// Package programtest writes the programs that odin's tests start, such as a stand-in for a tracker's adapter.
package programtest

import (
	"os"
	"syscall"
	"testing"
)

// Write writes body as the program path, which the test can start at once.
//
// A program that some process holds open for writing does not start: the kernel answers "text file busy". Every
// process that a test starts gets a copy of the open files of the test process, and has it until it runs its own
// program. So a parallel test that starts a program while this one writes would hold this one for a moment after
// it is closed. Write therefore keeps every start of a process waiting until the file is closed.
func Write(t testing.TB, path, body string) {
	t.Helper()
	if err := write(path, body); err != nil {
		t.Fatal(err)
	}
}

func write(path, body string) error {
	syscall.ForkLock.RLock() // a start of a process holds it for writing
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, []byte(body), 0o700) //nolint:gosec // a program must be executable
}
