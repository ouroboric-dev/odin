package workspace

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
	if _, err := schema.ParseFactory(file, []byte(text)); err != nil {
		return fmt.Errorf("the example config does not parse: %w", err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Clean(file), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%w: %s is left as it is", ErrConfigExists, file)
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}
