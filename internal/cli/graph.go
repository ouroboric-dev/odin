package cli

import (
	"flag"
	"fmt"
	iofs "io/fs"
	"os"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphserve"
	"github.com/ouroboric-dev/odin/internal/realm"
)

// graph serves the graph editor (graph editor spec §3.1): a page that shows a graph pack as a map with the verdict
// of whether a run on this machine would accept it. It listens on 127.0.0.1 only and serves until it is interrupted.
// It reads and never writes.
func (c *command) graph(args []string) int {
	var port int
	var config string
	fs := flag.NewFlagSet("ygg graph", flag.ContinueOnError)
	fs.SetOutput(c.err)
	fs.StringVar(&config, "config", "factory.yaml", "the factory config")
	fs.IntVar(&port, "port", 0, "the port on 127.0.0.1 to serve the page on; 0 takes a free one")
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
		fmt.Fprintf(c.err, "ygg graph: want at most 1 argument, got %d\n%s", len(pos), usage)
		return ExitRefused
	}
	if port < 0 || port > 65535 {
		return c.refuse(fmt.Errorf("--port %d is no port", port))
	}
	data, err := os.ReadFile(config)
	if err != nil {
		return c.refuse(err)
	}
	cfg, err := schema.ParseFactory(config, data)
	if err != nil {
		return c.refuse(err)
	}
	open := ""
	if len(pos) == 0 {
		if cfg.Graphs == nil {
			return c.refuse(fmt.Errorf("ygg graph needs a graph: name a pack folder, or add a graphs section to %s", config))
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
	server, err := graphserve.NewServer(graphserve.Options{Config: cfg, ConfigPath: config, Open: open})
	if err != nil {
		return c.refuse(err)
	}
	err = server.Serve(c.ctx, port, func(address string) {
		fmt.Fprintf(c.out, "The graph editor at:\n\n  %s\n\n"+
			"The address holds a key: give it to nobody. It works on this machine only. The page reads your files and writes nothing.\n"+
			"Stop this with Ctrl-C.\n", address)
	})
	if err != nil {
		fmt.Fprintf(c.err, "ygg: %v\n", err)
		return ExitFailed
	}
	return ExitDone
}
