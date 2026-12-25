package cli

import (
	"flag"
	"fmt"
	"path/filepath"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/tracker"
)

// board runs ygg view board: the project's tasks by column (spec §10.3): those of its newest run, and of each older
// one that is not done, in place or in a copy. With --all it shows the board of every project in the operator's local list, and it shows nothing if
// any path of the list is not a project. It writes nothing.
func (c *command) board(args []string) int {
	var all bool
	var list string
	f, _, ok := c.parse("view board", args, 0, func(fs *flag.FlagSet, f *flags) {
		fs.BoolVar(&all, "all", false, "show every project of the local list")
		fs.StringVar(&list, "projects", "", "the list of projects (default $YGG_HOME/projects.yaml, else ~/.ygg/projects.yaml)")
	})
	if !ok {
		return ExitRefused
	}
	if !all && list != "" {
		return c.refuse(fmt.Errorf("--projects names the list of --all; give --all with it"))
	}
	if all {
		if f.set["project"] {
			return c.refuse(fmt.Errorf("--all shows the projects of the local list; it takes no --project"))
		}
		if list == "" {
			def, err := tracker.DefaultProjectsFile()
			if err != nil {
				return c.refuse(err)
			}
			list = def
		}
		projects, err := tracker.LoadProjects(list)
		if err != nil {
			return c.refuse(err)
		}
		var boards []gungnir.Board
		names, folders := map[string]map[string]string{}, map[string][]string{}
		for _, p := range projects {
			local, err := c.local(p)
			if err != nil {
				return c.refuse(fmt.Errorf("%q: %s", p, metrics.Clean(err.Error())))
			}
			b, err := local.Board(c.ctx)
			if err != nil {
				return c.refuse(fmt.Errorf("%q: %s", p, metrics.Clean(err.Error())))
			}
			boards = append(boards, b)
			names[p], folders[p] = local.RunNames(), local.Folders()
		}
		tracker.WriteAllNames(c.out, boards, names, folders)
		return ExitDone
	}
	project, err := filepath.Abs(f.project)
	if err != nil {
		return c.refuse(err)
	}
	local, err := c.local(project)
	if err != nil {
		return c.refuse(err)
	}
	b, err := local.Board(c.ctx)
	if err != nil {
		return c.refuse(err)
	}
	tracker.WriteBoardNames(c.out, b, local.RunNames(), local.Folders()...)
	return ExitDone
}

// local is the local tracker of project, over its runs in place and in copies.
func (c *command) local(project string) (tracker.Local, error) {
	runs, err := c.projectRuns(project)
	return tracker.Local{Project: project, Runs: runs}, err
}
