//go:build !sandbox

package programtest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// A test that asks for the machine's npm has it in the commands that it gives the PATH to, and nowhere else. What npm starts
// reaches no other program of the machine, and a start of one is still a fault.
func TestWithLendsOneProgramToOneCommand(t *testing.T) {
	machine := filepath.Join(t.TempDir(), "the machine's")
	if err := os.Mkdir(machine, 0o700); err != nil {
		t.Fatal(err)
	}
	Write(t, filepath.Join(machine, "npm"), "#!/bin/sh\necho real npm \"$@\"\n[ \"$1\" != agent ] || claude\n")
	Write(t, filepath.Join(machine, "claude"), "#!/bin/sh\necho real claude\n")
	was := machine + string(os.PathListSeparator) + os.Getenv("PATH")
	for name, c := range map[string]struct {
		lend   bool
		starts string
		says   string
		code   int
	}{
		"npm with the PATH":           {true, `npm ci "a b"`, "real npm ci a b\n", 0},
		"npm without it":              {false, "npm ci", "", 1},
		"an agent with the PATH":      {true, "claude", "", 1},
		"an agent that npm starts":    {true, "npm agent", "real npm agent\n", 1},
		"nothing, though it was lent": {true, "true", "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("PATH", was)
			code := Main(func() int {
				cmd := exec.Command("sh", "-c", c.starts) //nolint:gosec // the test's own words
				if c.lend {
					path, ok := With(t, "npm")
					if !ok {
						t.Fatal("With() finds no npm")
					}
					cmd.Env = append(os.Environ(), "PATH="+path)
				}
				if out, _ := cmd.Output(); string(out) != c.says {
					t.Errorf("it says %q, want %q", out, c.says)
				}
				return 0
			})
			if code != c.code {
				t.Errorf("exit code %d, want %d", code, c.code)
			}
		})
	}
}

// A machine with no npm has none to lend: the stand-in is not taken for one.
func TestWithFindsNoStandIn(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if code := Main(func() int {
		if path, ok := With(t, "npm"); ok {
			t.Errorf("With() = %q, though the machine has no npm", path)
		}
		return 0
	}); code != 0 {
		t.Errorf("exit code %d", code)
	}
}

// fatal is a test that With ends.
type fatal struct {
	testing.TB
	says string
}

func (f *fatal) Helper() {}

func (f *fatal) Fatalf(format string, _ ...any) {
	f.says = format
	panic(f)
}

// No test can have an agent, an engine or a program that holds credentials.
func TestWithLendsNothingElse(t *testing.T) {
	for _, name := range machines {
		if name == "npm" {
			continue
		}
		func() {
			f := &fatal{TB: t}
			defer func() {
				if r := recover(); r != any(f) || !strings.Contains(f.says, "no test may have") {
					t.Errorf("With(%q) was not refused: %v", name, r)
				}
			}()
			With(f, name)
		}()
	}
}
