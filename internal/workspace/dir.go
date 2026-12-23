// Package workspace holds the operator's list of workspaces of the run dashboard, the dashboard's key file and the
// example config that `ygg dashboard workspace add` writes (spec run-dashboard-workspaces §3.2).
package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ConfigDir is the operator's folder of the list, the key, the index, the projects list, the model list and
// config.yaml: $YGG_HOME, else $HOME/.ygg. A YGG_HOME that is set and not an absolute path is an error, with no
// fallback to HOME: a folder the operator named wrongly is not replaced by another. A HOME that is not an absolute
// path is an error too, since there is no folder to use and nothing may be written to the working directory. The
// XDG variables are not read.
func ConfigDir(getenv func(string) string, home func() (string, error)) (string, error) {
	if x := getenv("YGG_HOME"); x != "" {
		if !filepath.IsAbs(x) {
			return "", fmt.Errorf("YGG_HOME is %q, which is not an absolute path; set it to an absolute folder, or unset it to use ~/.ygg", x)
		}
		return filepath.Clean(x), nil
	}
	h, err := home()
	if err != nil || !filepath.IsAbs(h) {
		return "", errors.New("there is no folder for the operator's config: $HOME is not an absolute path; set YGG_HOME to an absolute folder")
	}
	return filepath.Join(h, ".ygg"), nil
}

// writeAtomic writes data as dir/name through a temporary file in dir, synced and renamed, so a reader never sees a
// half-written file. It makes dir when it is missing, for its owner alone (0700), as the run index does.
func writeAtomic(dir, name string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, name+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := writeSynced(tmp, data, perm); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func writeSynced(f *os.File, data []byte, perm os.FileMode) error {
	if err := f.Chmod(perm); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}
