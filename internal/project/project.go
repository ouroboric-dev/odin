// Package project finds the operator's project: the folder that holds the project file, umbrella.yaml.
package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/gungnir/schema"
)

// ErrNone is wrapped by Find's refusal of a folder that is in no project.
var ErrNone = errors.New("in no project")

// Find is the nearest folder at or above dir that holds a project file, as an absolute path: from a product in a
// company's tree it is the product. With none, the error names dir and the file. Only a file that is not there is passed over: one
// that cannot be read is the project's, for its loader to refuse, and a folder that cannot be looked into is an error,
// since going on upwards would take the company for the product.
func Find(dir string) (string, error) {
	from, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for cur := from; ; {
		if ok, err := holds(cur); err != nil {
			return "", fmt.Errorf("the project of %s cannot be found: %w", from, err)
		} else if ok {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("%s is %w (no %s above it)", from, ErrNone, schema.UmbrellaFile)
		}
		cur = parent
	}
}

// Above is every project at or above dir, the nearest first, each once: by the way that dir is named, and by its real
// place when a link led there, since what lies above the two differs. A folder that cannot be looked into is an error
// beside those that were found.
func Above(dir string) (found []string, err error) {
	from, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	ways := []string{from}
	real, err := filepath.EvalSymlinks(from)
	if err == nil && real != from {
		ways = append(ways, real)
	}
	var seen []os.FileInfo
	for _, cur := range ways {
		for parent := ""; cur != parent; cur, parent = filepath.Dir(cur), cur {
			ok, look := holds(cur)
			if look != nil {
				err = errors.Join(err, look)
			}
			if !ok {
				continue
			}
			info, look := os.Stat(cur)
			if look != nil {
				err = errors.Join(err, look)
			} else if slices.ContainsFunc(seen, func(s os.FileInfo) bool { return os.SameFile(s, info) }) {
				continue
			}
			seen, found = append(seen, info), append(found, cur)
		}
	}
	return found, err
}

// At is dir itself, as an absolute path. A dir with no project file is an error that names both, also when a folder
// above it is a project: a folder that is named is taken as it is.
func At(dir string) (string, error) {
	named, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if ok, err := holds(named); err != nil {
		return "", fmt.Errorf("%s is not a project: %w", named, err)
	} else if !ok {
		return "", fmt.Errorf("%s is not a project: it holds no %s", named, schema.UmbrellaFile)
	}
	return named, nil
}

// holds reports whether a project file is in dir, also one that is a link to nothing.
func holds(dir string) (bool, error) {
	_, err := os.Lstat(filepath.Join(dir, schema.UmbrellaFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
