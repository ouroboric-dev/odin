package run

import (
	"context"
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
	return KeptUsed(UsedConfig{Path: s.ConfigPath, SHA256: s.ConfigSHA256})
}

// ErrConfigChanged is wrapped by the refusals of KeptConfig, KeptUsed and EngineConfig.
var ErrConfigChanged = errors.New("changed since the run began or last took it")

// KeptUsed is KeptConfig for any config that a run used.
func KeptUsed(u UsedConfig) (done func(), err error) {
	if !ConfigInProject(u.Path) {
		return func() {}, nil
	}
	data, err := os.ReadFile(u.Path)
	if err != nil || sum(data) != u.SHA256 {
		return nil, fmt.Errorf("%s %w", u.Path, ErrConfigChanged)
	}
	return credentials.Expect(u.Path, data), nil
}

// EngineConfig is KeptConfig for a command that asks only the sandbox engine that the config names: it takes a changed
// file of a project too when it is committed and unchanged (CommittedConfig), since a person landed it.
func EngineConfig(ctx context.Context, s *State) (done func(), err error) {
	done, kept := KeptConfig(s)
	if kept == nil {
		return done, nil
	}
	done, checked, err := committed(ctx, s.ConfigPath)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w, and %w", kept, err)
	case !checked: // a link from outside: its file was not checked
		return nil, fmt.Errorf("%w, and it is a symbolic link", kept)
	}
	return done, nil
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
