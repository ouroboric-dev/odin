package cli

import (
	"flag"
	"path/filepath"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// pin runs ygg library pin: it moves the project's pin of a library to a commit of the library's folder (default its HEAD), in
// a commit of umbrella.yaml alone, and prints the old and the new commit. The commit is the full 40 hex digits.
func (c *command) pin(args []string) int {
	f, pos, ok := c.parse("library pin", args, -1, func(fs *flag.FlagSet, f *flags) {
		fs.StringVar(&f.config, "config", "", "the factory config, the one `file` that is tried (default factory.yaml in the current folder, else the one in the work folder of ygg init)")
	})
	if !ok {
		return ExitRefused
	}
	if len(pos) != 1 && len(pos) != 2 {
		shell.Tell(c.err, "ygg library pin: want a library and, optionally, a commit; got %d argument(s)\n%s", len(pos), shell.Own(usage))
		return ExitRefused
	}
	commit := ""
	if len(pos) == 2 {
		commit = pos[1]
	}
	var err error
	if f.config, err = foundConfig(f.set["config"], f.config); err != nil {
		return c.refuse(err)
	}
	project, err := filepath.Abs(f.project)
	if err != nil {
		return c.refuse(err)
	}
	res, err := run.PinLibrary(c.ctx, project, f.config, pos[0], commit)
	if err != nil {
		return c.refuse(err)
	}
	old := res.Old
	if old == "" {
		old = "none (not pinned before)"
	}
	if !res.Moved {
		shell.Tell(c.out, "The library %s is already pinned at %s; nothing to commit.\n", pos[0], res.New)
		return ExitDone
	}
	shell.Tell(c.out, "Pinned the library %s.\n  old: %s\n  new: %s\n", pos[0], old, res.New)
	return ExitDone
}
