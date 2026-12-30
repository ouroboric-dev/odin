package cli

import (
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/starter"
)

// The exit codes of ygg project init, which has no run: done, refused (nothing written), bad usage.
const (
	starterDone    = 0
	starterRefused = 1
	starterUsage   = 2
)

// starter runs ygg project init: it renders the product's starter files into the umbrella (default the current folder)
// and its leaves, from umbrella.yaml and the realms it pins in factory.yaml's realms.dir, and writes the missing ones, and merges
// the lines of its .gitignore into the umbrella's (change product-starter-files). It prints one line per file and
// stages nothing.
func (c *command) starter(args []string) int {
	f, pos, ok := c.parse("project init", args, -1, func(fs *flag.FlagSet, f *flags) {
		fs.StringVar(&f.config, "config", "", "the factory config, whose realms.dir holds the realms the umbrella pins (default factory.yaml in the current folder, else the one in the work folder of ygg init)")
		fs.BoolVar(&f.replace, "replace", false, "overwrite a file that differs from the render, when git tracks it with no change to commit (.gitignore is never overwritten: its missing lines are appended)")
		fs.BoolVar(&f.dryRun, "dry-run", false, "write nothing; print what would be written")
	})
	if !ok {
		return starterUsage
	}
	if len(pos) > 1 || f.set["project"] || f.set["mode"] {
		shell.Tell(c.err, "ygg project init: want at most one umbrella folder, and no --project or --mode\n%s", shell.Own(usage))
		return starterUsage
	}
	dir := "."
	if len(pos) == 1 {
		dir = pos[0]
	}
	refuse := func(err error) int {
		shell.Tell(c.err, "ygg project init: %s\n", strings.TrimPrefix(err.Error(), "starter: ")) // Gungnir's renderer says starter: too
		return starterRefused
	}
	var err error
	if f.config, err = foundConfig(f.set["config"], f.config); err != nil {
		return refuse(err)
	}
	cfg, err := loadFactory(f.config)
	if err != nil {
		return refuse(err)
	}
	if cfg.Realms == nil {
		return refuse(errors.New(f.config + " has no realms section, which says where the realms the umbrella pins are: set realms: {dir: <folder>}"))
	}
	p, err := starter.Load(dir, &realm.Store{Dir: cfg.Realms.Dir, Kind: "realm"})
	if err != nil {
		return refuse(err)
	}
	files, err := p.Plan()
	if err != nil {
		return refuse(err)
	}
	res, err := starter.Write(c.ctx, p.Dir, files, starter.Options{Replace: f.replace, DryRun: f.dryRun})
	if err != nil {
		return refuse(err)
	}
	for _, r := range res {
		if r.Action == starter.Merged || r.Action == starter.WouldMerge {
			s := "s"
			if r.Added == 1 {
				s = ""
			}
			shell.Tell(c.out, "%s %s (+%d line%s)\n", r.Action, r.Path, r.Added, s)
			continue
		}
		shell.Tell(c.out, "%s %s\n", r.Action, r.Path)
	}
	if starter.Written(res) == 0 {
		fmt.Fprintln(c.out, "nothing to write")
	}
	return starterDone
}
