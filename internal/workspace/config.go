package workspace

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
)

// ErrConfigExists is what WriteConfig returns when dir already holds a factory.yaml.
var ErrConfigExists = errors.New("factory.yaml exists")

//go:embed example.factory.yaml
var exampleFactory string

// WriteConfig makes dir (when missing) and writes dir/factory.yaml from the embedded example with `workspace: name`.
// It refuses an existing factory.yaml and leaves it as it was.
func WriteConfig(dir, name string) error {
	if !schema.ValidWorkspace(name) {
		return fmt.Errorf("%q is not a workspace name", name)
	}
	text := strings.Replace(exampleFactory, "workspace: NAME\n", "workspace: "+name+"\n", 1)
	file := filepath.Join(dir, "factory.yaml")
	if _, err := schema.ParseFactory(file, []byte(text), adapters.All); err != nil {
		return fmt.Errorf("the example config does not parse: %w", err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "factory.yaml.tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := writeSynced(tmp, []byte(text), 0o600); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// A hard link fails when the file exists, so an existing config is never replaced, and a file that appears is whole.
	if err := os.Link(tmp.Name(), filepath.Clean(file)); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: %s is left as it is", ErrConfigExists, file)
		}
		return err
	}
	return nil
}
