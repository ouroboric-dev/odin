package tree

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/gungnir/schema"
)

// isRoot reports whether dir, which holds the umbrella.yaml u, is the root of its tree.
func isRoot(u *schema.Umbrella, dir string) bool { return u.Root || isCopy(dir) }

// isCopy reports whether dir is the project's copy of a run: the folder that the copy.json beside it names. Such a folder
// is the root of its tree, whatever its umbrella.yaml says and whatever lies above it. runcopy writes the file, and this
// package does not import it.
func isCopy(dir string) bool {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(dir), "copy.json")) //nolint:gosec // Odin's own note, beside the project
	if err != nil {
		return false
	}
	var c struct {
		Version int    `json:"version"`
		Run     string `json:"run"`
		Name    string `json:"name"`
	}
	return json.Unmarshal(data, &c) == nil && c.Version == 1 && c.Run != "" && c.Name == filepath.Base(dir)
}
