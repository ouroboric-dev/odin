package runcopy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	runs "github.com/ouroboric-dev/odin/internal/run"
)

// pushes is the folder of the short-lived repositories that a leaf which is not checked out is pushed from. No sandbox mounts it.
func pushes(work string) string { return filepath.Join(work, "push") }

// PushFolder makes a new, empty folder for a push of the run of p, beside the folder of the copies. The caller removes it.
func PushFolder(p Place) (string, error) {
	if !p.InCopy() {
		return "", fmt.Errorf("%s is no run's copy", p.Dir)
	}
	dir := pushes(filepath.Dir(filepath.Dir(Beside(p.Dir)))) // <work>/runs/<run-id>/<name>
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if info, err := os.Lstat(dir); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", fmt.Errorf("%s is a link, and ygg makes a folder there", dir)
	}
	return os.MkdirTemp(dir, p.Copy.Run+"-*")
}

// IsPushFolder reports whether the folder dir in push/ has a name that PushFolder gives.
func IsPushFolder(dir string) bool {
	name := filepath.Base(dir)
	i := strings.LastIndex(name, "-")
	return i > 0 && runs.ValidID(name[:i]) && len(name) > i+1 && strings.Trim(name[i+1:], "0123456789") == ""
}
