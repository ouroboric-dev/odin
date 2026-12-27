package cli

import (
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/private"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// beware prints a line when text, which a person can put into a public repository as file, names a private repository of the project.
// public says whether such a repository is there to put it.
func (c *command) beware(project, file string, text []byte, public func(*private.Names) bool) {
	names, err := private.Of(c.ctx, project)
	if err != nil {
		shell.Tell(c.out, "ygg can't tell whether %s names a private repository: %s\n", shown(file), sentence(err.Error()))
		return
	}
	if in := names.In(file, text); len(in) > 0 && public(names) {
		shell.Tell(c.out, "%s\n", shown(private.Beware(file, in)))
	}
}

// bewareSpec does it for the file beside delivery.json that is for the pull requests of the repositories at paths.
func (c *command) bewareSpec(place runcopy.Place, id string, paths []string) {
	file := filepath.Join(run.Dir(place.Dir, id), delivery.SpecFile)
	text, err := os.ReadFile(file) //nolint:gosec // a file of the run's records
	if err != nil {
		return // only a run of several parts has one
	}
	c.beware(place.Project, file, text, func(n *private.Names) bool {
		return slices.ContainsFunc(paths, n.IsPublic)
	})
}

// printPrivate prints what goes from a private repository to a public one in the run s.
func (c *command) printPrivate(s *run.State) {
	lines := 0
	for _, id := range slices.Sorted(maps.Keys(s.Private)) {
		for _, line := range s.Private[id] {
			if lines++; !c.noFolders {
				shell.Tell(c.out, "private:  %s: %s\n", shown(id), shown(line))
			}
		}
	}
	if c.noFolders && lines > 0 { // a person pastes this text elsewhere
		shell.Tell(c.out, "private:  %d line(s) on what goes from a private repository to a public one (ygg view status says what)\n", lines)
	}
}
