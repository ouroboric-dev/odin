package programtest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// machines are the programs of the machine that act for the person who uses it: agents, container engines, and those that
// hold or give credentials. No code of Odin names the commands of a host of repositories (internal/remote).
var machines = []string{"claude", "codex", "opencode", "pi", "podman", "docker", "devcontainer", "secret-tool", "kwallet-query",
	"security", "pass", "gopass", "op", "bw", "rbw", "vault", "gcloud", "aws", "az", "hf", "uvx", "sudo", "nvidia-ctk", "npm", "npx"}

// Main runs the tests of a package, for its TestMain, so that none reaches one of these programs through PATH: a program
// stands before each that fails and writes down that it was started, and then the package fails too. A test that needs one
// puts its own before it. A program of expected fails too, but its start is no fault. A run of the tests that use an engine
// has the machine's.
//
// The tests get a runtime folder of their own too, with a path short enough for a socket: a job in a container has none, and
// the person's own holds the sockets of real runs.
func Main(run func() int, expected ...string) int {
	if engine {
		return run()
	}
	dir, err := os.MkdirTemp("", "programtest-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	bin, reached := filepath.Join(dir, "bin"), filepath.Join(dir, "reached")
	if err := os.Mkdir(bin, 0o700); err != nil {
		panic(err)
	}
	runtime, err := os.MkdirTemp("", "rt") // not below dir, whose name is longer
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(runtime)
	if err := os.Setenv("XDG_RUNTIME_DIR", runtime); err != nil {
		panic(err)
	}
	for _, name := range machines {
		body := "#!/bin/sh\n"
		if !slices.Contains(expected, name) {
			body += "echo \"${0##*/} $*\" >>'" + reached + "'\n"
		}
		body += "echo \"a test reached for the machine's ${0##*/}\" >&2\nexit 99\n"
		if err := write(filepath.Join(bin, name), body); err != nil {
			panic(err)
		}
	}
	if err := os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		panic(err)
	}
	code := run()
	if b, err := os.ReadFile(reached); err == nil { //nolint:gosec // the folder made above
		fmt.Fprintf(os.Stderr, "FAIL: a test started a program of the machine; give it one of its own:\n%s", strings.TrimSpace(string(b))+"\n")
		return max(code, 1)
	}
	return code
}
