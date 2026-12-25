package runcopy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// checkPlain refuses a name or path of a repository that may not be joined to a folder: it must be relative, with no
// part that is empty, ., .. or .git in any case, no control character and no leading -.
func checkPlain(name string) error {
	why := ""
	switch {
	case name == "":
		why = "it is empty"
	case strings.HasPrefix(name, "-"):
		why = "it starts with -"
	case strings.ContainsFunc(name, unicode.IsControl):
		why = "it holds a control character"
	}
	for part := range strings.SplitSeq(name, "/") {
		if why == "" && (part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git")) {
			why = "it has an empty part, or one that is ., .. or .git"
		}
	}
	if why != "" {
		return fmt.Errorf("the name %q is refused: %s", name, why)
	}
	return nil
}

// checkApart refuses two submodule names of which one lies inside the other, as their git folders would.
func checkApart(names []string) error {
	for _, outer := range names {
		for _, inner := range names {
			if strings.HasPrefix(inner, outer+"/") {
				return fmt.Errorf("the submodule name %q lies inside the name %q", inner, outer)
			}
		}
	}
	return nil
}

// under is path below dir. A path that is not plain is an error, and so is a symbolic link in place of any part of it,
// which could lead out of dir. The parts need not be there.
func under(dir, path string) (string, error) {
	if err := checkPlain(path); err != nil {
		return "", err
	}
	at := dir
	for part := range strings.SplitSeq(path, "/") {
		at = filepath.Join(at, part)
		st, err := os.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return "", err
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("%q is refused: %s is a symbolic link", path, at)
		}
	}
	return filepath.Join(dir, path), nil
}

// GitDirOf is <gitDir>/modules/<name>, the git folder of the submodule name of the repository of gitDir. A name that is
// not plain, or that a symbolic link leads out of gitDir, is an error. The folder need not be there.
func GitDirOf(gitDir, name string) (string, error) {
	if err := checkPlain(name); err != nil {
		return "", err
	}
	dir, err := under(gitDir, "modules/"+name)
	if err != nil {
		return "", fmt.Errorf("the git folder of the submodule %q: %w", name, err)
	}
	return dir, nil
}
