package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// ConfigFile is the name of the operator's config file in the config folder.
const ConfigFile = "config.yaml"

type hostConfig struct {
	Folder string `yaml:"folder"`
}

// ReadFolder reads folder: of config.yaml in the config folder dir: the operator's work folder, where runs, model
// weights and grading suites live. The file is missing (an error that wraps os.ErrNotExist), or holds no folder, or
// a folder that is not an absolute path (a ~ is not expanded): all refused.
func ReadFolder(dir string) (string, error) {
	path := filepath.Join(dir, ConfigFile)
	data, err := os.ReadFile(path) //nolint:gosec // path is config.yaml in the operator's config folder
	if err != nil {
		return "", err
	}
	var c hostConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if c.Folder == "" {
		return "", fmt.Errorf("%s has no folder: (the work folder, an absolute path)", path)
	}
	if !filepath.IsAbs(c.Folder) {
		return "", fmt.Errorf("%s: folder %q is not an absolute path (a ~ is not expanded)", path, c.Folder)
	}
	return c.Folder, nil
}

// WriteHostConfig writes config.yaml in dir with folder, through a temporary file, for its owner alone (0600). It never
// replaces a file that is there: the caller has checked, and a file that appeared since is an error.
func WriteHostConfig(dir, folder string) error {
	data, err := yaml.Marshal(hostConfig{Folder: folder})
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, ConfigFile)); err == nil {
		return fmt.Errorf("%s already exists", filepath.Join(dir, ConfigFile))
	}
	return writeAtomic(dir, ConfigFile, data, 0o600)
}
