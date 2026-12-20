// Package workspace holds the operator's list of workspaces of the run dashboard, the dashboard's key file and the
// example config that `ygg workspace add` writes (spec run-dashboard-workspaces §3.2).
package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ConfigDir is the folder of the list, the key and the index: $XDG_CONFIG_HOME/ygg when that is an absolute path
// (a relative one is ignored, as the XDG spec says), else $HOME/.config/ygg. A HOME that is not an absolute path is
// an error that names it, since there is no folder to use and nothing may be written to the working directory.
func ConfigDir(getenv func(string) string, home func() (string, error)) (string, error) {
	if x := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
		return filepath.Join(x, "ygg"), nil
	}
	h, err := home()
	if err != nil || !filepath.IsAbs(h) {
		return "", errors.New("there is no folder for the workspaces: $HOME is not an absolute path; set XDG_CONFIG_HOME to an absolute folder")
	}
	return filepath.Join(h, ".config", "ygg"), nil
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
