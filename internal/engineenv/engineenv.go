// Package engineenv is Odin's own container-engine environment: the engine the factory names, an empty registry
// login and the devcontainer CLI that `ygg init` installed, so a run does not depend on the operator's shell.
package engineenv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

// WorkFolder is the work folder that config.yaml names. A missing config.yaml is an error that wraps fs.ErrNotExist.
func WorkFolder(getenv func(string) string, home func() (string, error)) (string, error) {
	dir, err := workspace.ConfigDir(getenv, home)
	if err != nil {
		return "", err
	}
	return workspace.ReadFolder(dir)
}

// Env is a copy of environ for the factory's engine: CONTAINER_HOST is engine, CONTAINER_CONNECTION and DOCKER_HOST
// are gone, DOCKER_CONFIG and REGISTRY_AUTH_FILE name empty files in work, and PATH starts with the devcontainer CLI
// folder of work. A file or folder that exists is not rewritten.
func Env(environ []string, engine, work string) ([]string, error) {
	if !strings.HasPrefix(engine, "unix:///") {
		return nil, fmt.Errorf("engine %q is not a unix:/// socket", engine)
	}
	if !filepath.IsAbs(work) {
		return nil, fmt.Errorf("work folder %q is not an absolute path", work)
	}
	docker := filepath.Join(work, "empty-docker")
	if err := os.MkdirAll(docker, 0o700); err != nil {
		return nil, err
	}
	if err := writeIfMissing(filepath.Join(docker, "config.json")); err != nil {
		return nil, err
	}
	auth := filepath.Join(work, "empty-auth.json")
	if err := writeIfMissing(auth); err != nil {
		return nil, err
	}
	bin := filepath.Join(work, "dc", "node_modules", ".bin")
	oldPath := ""
	out := make([]string, 0, len(environ)+5)
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "CONTAINER_HOST", "CONTAINER_CONNECTION", "DOCKER_HOST", "DOCKER_CONFIG", "REGISTRY_AUTH_FILE":
		case "PATH":
			oldPath = v
		default:
			out = append(out, kv)
		}
	}
	path := bin
	if oldPath != "" {
		path += string(os.PathListSeparator) + oldPath
	}
	return append(out, "CONTAINER_HOST="+engine, "DOCKER_CONFIG="+docker, "REGISTRY_AUTH_FILE="+auth, "PATH="+path), nil
}

func writeIfMissing(path string) error {
	f, err := os.OpenFile(path, //nolint:gosec // path is under the work folder, made by Env
		os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := f.WriteString("{}"); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// Command is exec.CommandContext that runs in env.
func Command(ctx context.Context, env []string, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // the caller names the program
	cmd.Env = env
	return cmd
}

// NewDriver is sandbox.New; when work is not "" and the devcontainer CLI that `ygg init` installed is in work, the
// driver runs that one.
func NewDriver(engine string, cfg sandbox.Config, scratch, work string) (*sandbox.Driver, error) {
	d, err := sandbox.New(engine, cfg, scratch)
	if err != nil {
		return nil, err
	}
	if work != "" {
		cli := filepath.Join(work, "dc", "node_modules", ".bin", "devcontainer")
		if fi, err := os.Stat(cli); err == nil && !fi.IsDir() {
			d.Devcontainer = cli
		}
	}
	return d, nil
}

// OperatorWork is the work folder of the operator's config.yaml, or "" when there is none or it cannot be read; the
// driver is then as it is without a work folder.
func OperatorWork() string {
	work, err := WorkFolder(os.Getenv, os.UserHomeDir)
	if err != nil {
		return ""
	}
	return work
}
