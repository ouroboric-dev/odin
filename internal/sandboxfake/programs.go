package sandboxfake

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// tools are the programs of the machine that a stand-in runs: those that a made-up check or session is written with. They
// act on the files that they are given, and none of them speaks to a model, a container engine or an account.
var tools = []string{"sh", "bash", "git", "basename", "cat", "chmod", "cmp", "cp", "echo", "env", "false",
	"find", "grep", "head", "ln", "ls", "mkdir", "mv", "printf", "pwd", "rm", "rmdir", "sed", "sleep", "sort",
	"tail", "tee", "test", "touch", "tr", "true", "wc", "yes"}

// machine holds the path of each of the tools that the machine has.
var machine = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	for _, name := range tools {
		for _, dir := range slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), ofATest) {
			if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
				out[name] = p
				break
			}
		}
	}
	return out
})

// ofATest says that path is below the folder where tests make theirs.
func ofATest(path string) bool {
	rel, err := filepath.Rel(os.TempDir(), path)
	return err == nil && filepath.IsLocal(rel)
}

// place makes a home and a folder of links to the tools below dir, and returns the PATH of a command: what the test itself
// put on its own, and that folder. Nothing else of the machine is on it, such as an agent's program with its user's account.
func place(dir string) (home, path string, err error) {
	home, bin := filepath.Join(dir, "home"), filepath.Join(dir, "bin")
	for _, d := range []string{home, bin} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return "", "", err
		}
	}
	for name, p := range machine() {
		if err := os.Symlink(p, filepath.Join(bin, name)); err != nil {
			return "", "", err
		}
	}
	own := slices.DeleteFunc(filepath.SplitList(os.Getenv("PATH")), func(d string) bool { return !ofATest(d) })
	return home, strings.Join(append(own, bin), string(os.PathListSeparator)), nil
}

// program finds the program name of a command that runs in dir with that PATH.
func program(name, dir, path string) (string, error) {
	if strings.Contains(name, "/") {
		p := name
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		if ofATest(p) || machine()[filepath.Base(p)] != "" && slices.Contains([]string{"/bin", "/usr/bin"}, filepath.Dir(p)) {
			return p, nil
		}
	} else {
		for _, d := range filepath.SplitList(path) {
			if p, err := exec.LookPath(filepath.Join(d, name)); err == nil {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("sandboxfake: %s is no program of the test, and a stand-in starts no other: give the test one of its own", name)
}
