// Package project finds the operator's project: the folder that holds the project file, umbrella.yaml.
package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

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
