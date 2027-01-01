package cli

import (
	"errors"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// errLooked ends the start of a copy once the steps are known, before anything is made.
var errLooked = errors.New("a dry run")

// dryRun prints who would do each step of the run o and where, and starts nothing.
func (c *command) dryRun(f *flags, o run.Options, inPlace bool) int {
	var from runcopy.Begin
	var table *run.Table
	look := func(b runcopy.Begin) error {
		t, err := run.Look(o, b.Umbrella)
		if err != nil {
			return err
		}
		from, table = b, t
		return errLooked
	}
	var err error
	if inPlace {
		if from.Umbrella, err = run.ProjectFile(c.ctx, f.project); err == nil {
			err = look(from)
		}
	} else {
		_, err = c.beginCopy(o, f.from, look)
	}
	if !errors.Is(err, errLooked) {
		return c.refuse(err)
	}
	if f.json {
		return c.printJSON(table)
	}
	shell.Tell(c.out, "project: %s\n", f.project)
	if from.Commit != "" {
		shell.Tell(c.out, "start: %s\n", from.Commit)
	}
	shell.Tell(c.out, "config: %s\n", absolute(f.config))
	for _, l := range append(table.Lines(), table.Notes...) {
		shell.Tell(c.out, "%s\n", l)
	}
	if table.Refused != "" {
		shell.Tell(c.out, "ygg run would refuse this today: %s\n", table.Refused)
	}
	shell.Tell(c.out, "Nothing was started. This looked at the config, the steps of the graph and their places alone. "+
		"A run can still be refused for its brief, its item, its design or its resources, for a prompt or a repository that the graph names, for a realm or for a credential.\n")
	return ExitDone
}
