package cli

import (
	"flag"
	"fmt"
	iofs "io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/graphserve"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// graph serves the graph editor (graph editor spec §3.1): a page that shows a graph pack as a map with the verdict
// of whether a run on this machine would accept it, and the runs of the project on the map of their pack (watch spec
// §3.1). It listens on 127.0.0.1 only and serves until it is interrupted. It reads and never writes.
func (c *command) graph(args []string) int {
	var port int
	var config, project, runID string
	fs := flag.NewFlagSet("ygg graph", flag.ContinueOnError)
	fs.SetOutput(c.err)
	fs.StringVar(&config, "config", "", "the factory config, the one `file` that is tried (default factory.yaml in the current folder, else the one in the work folder of ygg init)")
	fs.IntVar(&port, "port", 0, "the port on 127.0.0.1 to serve the page on; 0 takes a free one")
	fs.StringVar(&project, "project", ".", "the project whose runs the page lists")
	fs.StringVar(&runID, "run", "", "a run of the project for the page to open on")
	// As c.parse does: flags may come before, between or after the argument, which is at most one.
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return ExitRefused
		}
		if args = fs.Args(); len(args) == 0 {
			break
		}
		pos, args = append(pos, args[0]), args[1:]
	}
	if len(pos) > 1 {
		shell.Tell(c.err, "ygg graph: want at most 1 argument, got %d\n%s", len(pos), shell.Own(usage))
		return ExitRefused
	}
	named := false
	fs.Visit(func(fl *flag.Flag) { named = named || fl.Name == "config" })
	if found, err := foundConfig(named, config); err != nil {
		return c.refuse(err)
	} else {
		config = found
	}
	if port < 0 || port > 65535 {
		return c.refuse(fmt.Errorf("--port %d is no port", port))
	}
	// --run names a run as ygg view status does, and the page then lists the runs of the folder that it is in. The id is
	// checked before it is joined to a path.
	if runID != "" {
		if !run.ValidID(runID) {
			return c.refuse(fmt.Errorf("%q is not a run id", runID))
		}
		named := false
		fs.Visit(func(fl *flag.Flag) { named = named || fl.Name == "project" })
		place, err := c.runPlace([]string{"ygg", "graph", "--run", runID}, project, named, runID)
		if err != nil {
			return c.refuse(err)
		}
		project = place.Dir
	}
	project, err := filepath.Abs(project)
	if err != nil {
		return c.refuse(err)
	}
	cfg, _, err := credentials.Load(config, adapters.All)
	if err != nil {
		return c.refuse(err)
	}
	open := ""
	if len(pos) == 0 {
		// The page needs something to show: the packs of graphs.dir, or the runs of the project.
		if cfg.Graphs == nil && !folderOrLink(filepath.Join(project, ".factory", "runs")) && !hasRuns(project) {
			return c.refuse(fmt.Errorf("ygg graph needs a graph or a run: name a pack folder, add a graphs section to %s, "+
				"or start it in a project with runs", config))
		}
	} else {
		var graphs *realm.Store
		if cfg.Graphs != nil {
			graphs = &realm.Store{Dir: cfg.Graphs.Dir, Kind: "graph"}
		}
		var byName bool
		if open, byName, err = realm.Resolve(pos[0], graphs, "graph"); err != nil {
			return c.refuse(err)
		}
		// An entry of graphs.dir that is a link is never opened by name, and nothing behind it is read; the words are
		// the server's own for it.
		if info, err := os.Lstat(open); byName && err == nil && info.Mode()&iofs.ModeSymlink != 0 {
			return c.refuse(fmt.Errorf("%s is a symlink; a link could lead out of graphs.dir, and a run refuses it", open))
		}
		// The pack is read, not loaded: the page shows a pack a run would refuse (a change not committed, nothing
		// committed, a link) and its machine part says so (spec §3.5). Only a pack with no graph has nothing to show.
		pack, err := schema.LoadPack(open)
		if err != nil {
			return c.refuse(err)
		}
		if pack.Graph == "" { // the words of run.Prepare; a test holds them equal
			return c.refuse(fmt.Errorf("the pack %s holds no graph; --graph names a graph pack, such as software in Voluspa", pack.Name))
		}
	}
	options, err := c.graphOptions(cfg, config, open, project)
	if err != nil {
		return c.refuse(err)
	}
	c.sayShared(project)
	server, err := graphserve.NewServer(options)
	if err != nil {
		return c.refuse(err)
	}
	err = server.Serve(c.ctx, port, func(address string) {
		if runID != "" {
			address += "#run=" + runID
		}
		shell.Tell(c.out, "The graph editor at:\n\n  %s\n\n"+
			"The address holds a key: give it to nobody. It works on this machine only. The page reads your files and writes nothing.\n"+
			"Stop this with Ctrl-C.\n", address)
	})
	if err != nil {
		shell.Tell(c.err, "ygg: %v\n", err)
		return ExitFailed
	}
	return ExitDone
}

// graphOptions is what ygg graph serves with: the holder of config, for the environment that a ygg it starts gets.
func (c *command) graphOptions(cfg *schema.Factory, config, open, project string) (graphserve.Options, error) {
	holder, err := c.holderFor(config)
	work, hidden := copiesFolder()
	if hidden != nil {
		shell.Tell(c.err, "ygg: warning: %s, so the page shows no run in a copy\n", shown(hidden.Error()))
	}
	return graphserve.Options{Config: cfg, ConfigPath: config, Open: open, Project: project, Work: work, Output: graphserve.AnswerLog,
		Credentials: holder}, err
}

// sayShared says of each id that a run of the project has in place and another in a copy which of the two the page shows.
func (c *command) sayShared(project string) {
	runs, _, err := runsOf(project)
	if err != nil {
		return // the page says it
	}
	for _, r := range runs {
		if !r.InCopy() {
			continue
		}
		if i := slices.IndexFunc(runs, func(o runcopy.Run) bool { return o.ID == r.ID && !o.InCopy() }); i >= 0 {
			shell.Tell(c.err, "ygg: run %s is in place in %s and in the copy %s: the page shows the one in place\n", r.ID, shown(runs[i].Dir), shown(r.Dir))
		}
	}
}

// hasRuns says that the project has a run, in place or in a copy.
func hasRuns(project string) bool {
	runs, _, err := runsOf(project)
	return err == nil && len(runs) > 0
}

// folderOrLink says that path is a folder, or a symbolic link, which it does not follow: the server refuses a link on a
// run's path (watch spec §3.7), with words of its own. Anything else, or nothing, is no folder of runs.
func folderOrLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && (info.IsDir() || info.Mode()&iofs.ModeSymlink != 0)
}
