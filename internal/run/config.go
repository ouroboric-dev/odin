package run

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/odin/internal/credentials"
	projects "github.com/ouroboric-dev/odin/internal/project"
)

// KeptConfig refuses the config that run s recorded when it lies inside a project and holds other bytes than the run
// recorded: a session can reach it there. A config outside every project is the operator's to change between commands.
// Until done is called, the process parses the bytes that were checked. Whatever starts a program, asks an engine or
// decides what to hide from the recorded config takes it through this.
func KeptConfig(s *State) (done func(), err error) {
	if !ConfigInProject(s.ConfigPath) {
		return func() {}, nil
	}
	data, err := os.ReadFile(s.ConfigPath)
	if err != nil || sum(data) != s.ConfigSHA256 {
		return nil, fmt.Errorf("%s changed since the run began or last took it", s.ConfigPath)
	}
	return credentials.Expect(s.ConfigPath, data), nil
}

// ConfigInProject reports whether file, as it is named or with its links followed, lies in a project. A folder that
// cannot be looked into counts as one; no file does not.
func ConfigInProject(file string) bool {
	if file == "" {
		return false
	}
	dirs := []string{filepath.Dir(file)}
	if folder, err := filepath.EvalSymlinks(dirs[0]); err == nil {
		dirs = append(dirs, folder)
	}
	if target, err := filepath.EvalSymlinks(file); err == nil {
		dirs = append(dirs, filepath.Dir(target))
	}
	return slices.ContainsFunc(dirs, func(dir string) bool {
		_, err := projects.Find(dir)
		return !errors.Is(err, projects.ErrNone)
	})
}
