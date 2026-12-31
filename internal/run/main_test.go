package run

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/ouroboric-dev/odin/internal/programtest"
)

// TestMain makes the test process a child subreaper that never reaps orphans, as a container's
// PID 1 may be (CI's is). Killed descendants then stay zombies, so a test that takes a zombie for
// a running process fails here as it would in CI.
func TestMain(m *testing.M) {
	const prSetChildSubreaper = 36
	if _, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0); e != 0 {
		panic(e)
	}
	os.Exit(programtest.Main(func() int { return withStateFolder(m) }))
}

// withStateFolder points the operator's state folder, where the spend journal defaults to, at a
// folder of the test's own, so no test writes under the real HOME, and does the same for the runtime folder, where the
// sockets to the servers of this machine are.
func withStateFolder(m *testing.M) int {
	dir, err := os.MkdirTemp("", "ygg-state-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	os.Setenv("XDG_STATE_HOME", dir)
	runtime := filepath.Join(dir, "r")
	if err := os.Mkdir(runtime, 0o700); err != nil {
		panic(err)
	}
	os.Setenv("XDG_RUNTIME_DIR", runtime)
	return m.Run()
}
