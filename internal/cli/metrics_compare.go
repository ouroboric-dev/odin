package cli

import (
	"flag"

	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// compare runs ygg view metrics --compare <runA> <runB>: what differed between two runs and the deltas (spec §10.2).
func (c *command) compare(args []string) int {
	f, pos, ok := c.parse("view metrics --compare", args, 2, func(fs *flag.FlagSet, f *flags) {
		fs.BoolVar(&f.json, "json", false, "print JSON, not text")
	})
	if !ok {
		return ExitRefused
	}
	var runs [2]*metrics.Run
	for i, id := range pos {
		place, err := c.runPlace(f.command, f.project, f.set["project"], id)
		if err != nil {
			return c.refuse(err)
		}
		ids, err := runIDs(place.Dir, id)
		if err != nil || len(ids) != 1 || id != ids[0] {
			if err == nil {
				err = errNotOneRun(id)
			}
			return c.refuse(err)
		}
		if runs[i], err = metrics.Collect(run.Dir(place.Dir, id)); err != nil {
			return c.refuse(err)
		}
	}
	cmp := metrics.Compare(runs[0], runs[1])
	if f.json {
		return c.printJSON(cmp)
	}
	cmp.WriteText(c.out)
	return ExitDone
}
