// Package project finds the operator's project: the folder that holds the project file, umbrella.yaml.
package project

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/gungnir/schema"
)

// Find is the nearest folder at or above dir that holds a project file, as an absolute path: from a product in a
// company's tree it is the product. With none, the error names dir and the file.
func Find(dir string) (string, error) {
	from, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for cur := from; ; {
		if holds(cur) {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("%s is in no project (no %s above it)", from, schema.UmbrellaFile)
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
	if !holds(named) {
		return "", fmt.Errorf("%s is not a project: it holds no %s", named, schema.UmbrellaFile)
	}
	return named, nil
}

func holds(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, schema.UmbrellaFile))
	return err == nil
}
