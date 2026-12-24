package credentials

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/gungnir/schema"
)

// ErrInRepository is wrapped by CheckPlace's refusal of a config that lies inside a git work tree.
var ErrInRepository = errors.New("a credential's command may only be named in a config outside every repository")

// CheckPlace refuses a config that names a credential's command and lies inside a git work tree: a file an agent can
// edit must never name a program that ygg runs on the host. The place is the file's after its links are resolved, and
// a work tree is a folder that holds .git, a folder or a file, or any folder below one. It starts no git. f is the
// config as read from configPath.
func CheckPlace(configPath string, f *schema.Factory) error {
	if !f.NamesCredentialCommand() {
		return nil
	}
	path := configPath
	if !filepath.IsAbs(path) {
		// The working folder may be named through a link, and filepath.Abs would take a ".." off the text before the
		// links are resolved: join, and let EvalSymlinks walk the whole of it.
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("%s: %w", configPath, err)
		}
		path = wd + string(filepath.Separator) + path
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("%s: %w", configPath, err)
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		switch _, err := os.Lstat(filepath.Join(dir, ".git")); {
		case err == nil:
			return fmt.Errorf("%s: %w", configPath, ErrInRepository)
		case !errors.Is(err, fs.ErrNotExist): // a place that cannot be told is not outside
			return fmt.Errorf("%s: %w", configPath, err)
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}
