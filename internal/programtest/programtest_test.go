package programtest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Many goroutines write a program and start it, so that a start of one falls into a write of another.
func TestAProgramStartsAtOnceBesideOtherStarts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	body := "#!/bin/sh\necho started\n#" + strings.Repeat("x", 1<<20) + "\n" // long, so that a write takes a while
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Go(func() {
			for i := range 20 {
				path := filepath.Join(dir, fmt.Sprintf("program-%d-%d", g, i))
				Write(t, path, body)
				if out, err := exec.Command(path).CombinedOutput(); err != nil || string(out) != "started\n" { //nolint:gosec // the test's own program
					t.Errorf("%s: %q, %v", filepath.Base(path), out, err)
				}
				if err := os.Remove(path); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
}

func TestWriteReplacesAProgram(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "program")
	for _, says := range []string{"the first", "2nd"} {
		Write(t, path, "#!/bin/sh\necho "+says+"\n")
		if out, err := exec.Command(path).CombinedOutput(); err != nil || string(out) != says+"\n" { //nolint:gosec // the test's own program
			t.Errorf("%q, %v; want %q", out, err, says)
		}
	}
}
