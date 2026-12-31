//go:build !sandbox

package programtest

import (
	"os"
	"os/exec"
	"testing"
)

// A package whose test starts a program of the machine fails, though the test did not look, and the program does not run.
func TestMainStandsBeforeTheMachinesPrograms(t *testing.T) {
	was := os.Getenv("PATH")
	for name, c := range map[string]struct {
		starts string // "" for none
		code   int
		want   int
	}{
		"none":                        {"", 0, 0},
		"none, and a test failed":     {"", 1, 1},
		"an agent":                    {"claude", 0, 1},
		"an engine in a shell":        {"true; podman ps", 0, 1},
		"one, and the tests panicked": {"opencode run", 2, 2},
		"one that is expected":        {"docker ps", 0, 0},
	} {
		t.Setenv("PATH", was)
		code := Main(func() int {
			if c.starts != "" {
				if err := exec.Command("sh", "-c", c.starts).Run(); err == nil { //nolint:gosec // the test's own words
					t.Errorf("%s: it ran", name)
				}
			}
			return c.code
		}, "docker")
		if code != c.want {
			t.Errorf("%s: exit code %d, want %d", name, code, c.want)
		}
	}
}
