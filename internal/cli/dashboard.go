package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"syscall"

	"github.com/ouroboric-dev/odin/internal/graphserve"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

const dashboardUsage = "want ygg dashboard serve [--port <port>] | url [--port <port>] | rotate-key [--port <port>] | workspace ..."

// dashboardPort is the port of the dashboard when --port is not given: the address stays the same from one start to
// the next, so a bookmark of it keeps working.
const dashboardPort = 8787

// dashboardDo runs the dashboard's sub (url, rotate-key, or "" to serve) with the flags in args.
func (c *command) dashboardDo(sub string, args []string) int {
	var port int
	name := map[string]string{
		"":           "ygg dashboard serve",
		"url":        "ygg dashboard url",
		"rotate-key": "ygg dashboard rotate-key",
	}[sub]
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(c.err)
	fs.IntVar(&port, "port", dashboardPort, "the port on 127.0.0.1; 0 takes a free one (serving only)")
	if err := fs.Parse(args); err != nil {
		return ExitRefused
	}
	if fs.NArg() != 0 {
		return c.refuse(fmt.Errorf("%s; %q is not one", dashboardUsage, fs.Arg(0)))
	}
	if port < 0 || port > 65535 || (port == 0 && sub != "") {
		return c.refuse(fmt.Errorf("--port %d is no port of a fixed address", port))
	}
	cfg, err := workspace.ConfigDir(os.Getenv, os.UserHomeDir)
	if err != nil {
		return c.refuse(err)
	}
	switch sub {
	case "url":
		key, err := workspace.LoadKey(cfg)
		if err != nil {
			return c.refuse(err)
		}
		shell.Tell(c.out, "%s\n", dashboardAddress(port, key))
		return ExitDone
	case "rotate-key":
		key, err := workspace.RotateKey(cfg)
		if err != nil {
			return c.refuse(err)
		}
		shell.Tell(c.out, "The dashboard's new address:\n\n  %s\n\n"+
			"The old address no longer opens a dashboard started from now on. A dashboard that is running keeps the old key until it restarts.\n",
			dashboardAddress(port, key))
		return ExitDone
	}
	key, err := workspace.LoadKey(cfg)
	if err != nil {
		return c.refuse(err)
	}
	d, err := graphserve.NewDashboard(c.dashboardOptions(cfg, key))
	if err != nil {
		return c.refuse(err)
	}
	err = d.Serve(c.ctx, port, func(address string) {
		shell.Tell(c.out, "The run dashboard at:\n\n  %s\n\n"+
			"The address holds a key: give it to nobody. It works on this machine only. The page lists the runs of your "+
			"workspaces; its Approve and Reject answer a gate as ygg run approve and ygg run reject do.\n"+
			"Stop this with Ctrl-C.\n", address)
	})
	if errors.Is(err, syscall.EADDRINUSE) {
		shell.Tell(c.err, "ygg: the port %d is in use: stop what serves on it, or start the dashboard with --port <port> (%v)\n", port, err)
		return ExitFailed
	}
	if err != nil {
		shell.Tell(c.err, "ygg: %v\n", err)
		return ExitFailed
	}
	return ExitDone
}

// dashboardOptions is what ygg dashboard serve serves with, for the operator's config folder cfg. The dashboard reads
// no one config, so its holder has none: it holds the environment that a ygg the dashboard starts gets.
func (c *command) dashboardOptions(cfg, key string) graphserve.DashboardOptions {
	if c.holder == nil {
		c.holder = c.newHolder(nil)
	}
	work, hidden := copiesFolder()
	if hidden != nil {
		shell.Tell(c.err, "ygg: warning: %s, so the page does not say which run in a copy is not delivered\n", shown(hidden.Error()))
	}
	return graphserve.DashboardOptions{
		Work:   work,
		Source: dashboardSource{list: workspace.OpenList(cfg), index: runindex.Open(cfg)},
		Key:    key, Output: graphserve.AnswerLog, ConfigDir: cfg, Credentials: c.holder,
	}
}

// dashboardAddress is the address the dashboard serves on port with key: the one Serve prints.
func dashboardAddress(port int, key string) string {
	return fmt.Sprintf("http://127.0.0.1:%d/g/%s/", port, key)
}

// dashboardSource is what the dashboard reads for each request: the operator's list of workspaces and the run index.
type dashboardSource struct {
	list  *workspace.List
	index *runindex.Index
}

// Workspaces is the list without an entry called unassigned, which a list written by hand may hold: the dashboard's
// route unassigned/runs/ is the runs of no workspace, and the name would show twice.
func (s dashboardSource) Workspaces() ([]workspace.Entry, error) {
	all, err := s.list.All()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(e workspace.Entry) bool { return e.Name == workspace.Unassigned }), nil
}

func (s dashboardSource) Runs(name string) ([]runindex.Ref, error) { return s.index.Runs(name) }

func (s dashboardSource) All() ([]runindex.Ref, error) { return s.index.All() }
