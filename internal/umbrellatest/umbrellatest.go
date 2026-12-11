// Package umbrellatest finds, for odin's tests, the other leaves of the umbrella that holds odin and the repos
// beside the umbrella. The umbrella's .gitmodules says where each leaf is, so the tests work when the leaves sit
// in the umbrella's root and when they sit in grouped folders (engine/odin, libraries/voluspa). Every lookup says
// false when odin is not in an umbrella or the folder is not on disk, and the caller then skips as it always did.
package umbrellatest

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

const odinModule = "github.com/ouroboric-dev/odin"

// Leaf returns the absolute folder of the umbrella's submodule named name.
func Leaf(name string) (string, bool) {
	u, ok := umbrella()
	if !ok {
		return "", false
	}
	return existing(filepath.Join(u.dir, filepath.FromSlash(u.paths[name])), u.paths[name] != "")
}

// Beside returns the absolute folder <umbrella>/../name, such as ouroboric or mimir.
func Beside(name string) (string, bool) {
	u, ok := umbrella()
	if !ok {
		return "", false
	}
	return existing(filepath.Join(filepath.Dir(u.dir), name), true)
}

func existing(dir string, listed bool) (string, bool) {
	if !listed {
		return "", false
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", false
	}
	return dir, true
}

type found struct {
	dir   string            // the umbrella's folder
	paths map[string]string // submodule name -> path, slash-separated, relative to dir
}

// umbrella finds odin's root from the working directory, then the first folder above it whose .gitmodules lists a
// submodule at odin's path relative to that folder.
func umbrella() (found, bool) {
	wd, err := os.Getwd()
	if err != nil {
		return found{}, false
	}
	root, ok := odinRoot(wd)
	if !ok {
		return found{}, false
	}
	for dir := filepath.Dir(root); ; dir = filepath.Dir(dir) {
		if paths, err := parseGitmodules(filepath.Join(dir, ".gitmodules")); err == nil {
			rel, err := filepath.Rel(dir, root)
			if err == nil {
				rel = filepath.ToSlash(rel)
				for _, p := range paths {
					if p == rel {
						return found{dir: dir, paths: paths}, true
					}
				}
			}
		}
		if filepath.Dir(dir) == dir {
			return found{}, false
		}
	}
}

// odinRoot walks up from dir to the go.mod of the odin module.
func odinRoot(dir string) (string, bool) {
	for {
		if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
			for line := range strings.Lines(string(b)) {
				if f := strings.Fields(line); len(f) == 2 && f[0] == "module" {
					if f[1] == odinModule {
						return dir, true
					}
					break
				}
			}
		}
		if filepath.Dir(dir) == dir {
			return "", false
		}
		dir = filepath.Dir(dir)
	}
}

// parseGitmodules reads the sections [submodule "<name>"] and their path keys, and nothing else. It is deliberately
// minimal: no inline comments, and keys are case-sensitive.
func parseGitmodules(file string) (map[string]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	paths := map[string]string{}
	name := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "["):
			name = ""
			if rest, ok := strings.CutPrefix(line, "[submodule"); ok {
				rest = strings.TrimSpace(rest)
				if len(rest) >= 3 && rest[0] == '"' && strings.HasSuffix(rest, `"]`) {
					name = rest[1 : len(rest)-2]
				}
			}
		case name != "":
			if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == "path" {
				paths[name] = strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
	}
	return paths, sc.Err()
}
