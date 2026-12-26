package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

const workspaceUsage = "ygg dashboard workspace (a workspace is the operator's own slice of projects for the dashboard, not the work folder): want add <name> <dir> | list | remove <name> | reindex <name> [--root <dir>]"

// workspace runs ygg dashboard workspace: the operator's list of workspaces of the run dashboard.
func (c *command) workspace(args []string) int {
	if len(args) == 0 {
		return c.refuse(errors.New(workspaceUsage))
	}
	cfg, err := workspace.ConfigDir(os.Getenv, os.UserHomeDir)
	if err != nil {
		return c.refuse(err)
	}
	list := workspace.OpenList(cfg)
	rest := args[1:]
	switch args[0] {
	case "add":
		if len(rest) != 2 {
			return c.refuse(errors.New(workspaceUsage))
		}
		return c.workspaceAdd(list, rest[0], rest[1])
	case "list":
		if len(rest) != 0 {
			return c.refuse(errors.New(workspaceUsage))
		}
		all, err := list.All()
		if err != nil {
			return c.refuse(err)
		}
		for _, e := range all {
			fmt.Fprintf(c.out, "%s\t%s\n", e.Name, e.Dir)
		}
		return ExitDone
	case "remove":
		if len(rest) != 1 {
			return c.refuse(errors.New(workspaceUsage))
		}
		if err := list.Remove(rest[0]); err != nil {
			return c.refuse(err)
		}
		// The entry is gone: an index that cannot be rewritten is a warning, since lines of a workspace the list does
		// not hold show on no page.
		if err := runindex.Open(cfg).Forget(rest[0]); err != nil {
			fmt.Fprintf(c.err, "ygg: warning: workspace %s is removed from the list, but its lines stay in the run index (%v). "+
				"No page shows them while the list holds no workspace %s; if you add it again they come back with it, "+
				"and %s adds the runs they miss.\n", rest[0], err, rest[0],
				shell.Line("ygg", "dashboard", "workspace", "reindex", rest[0]))
		}
		return ExitDone
	case "reindex":
		return c.workspaceReindex(cfg, list, rest)
	}
	return c.refuse(fmt.Errorf("ygg dashboard workspace: unknown subcommand %q; %s", args[0], workspaceUsage))
}

func (c *command) workspaceAdd(list *workspace.List, name, dir string) int {
	if !filepath.IsAbs(dir) {
		return c.refuse(fmt.Errorf("the folder %q is not an absolute path", dir))
	}
	dir = filepath.Clean(dir)
	if err := list.Add(name, dir); err != nil { // refuses before anything is written
		return c.refuse(err)
	}
	err := workspace.WriteConfig(dir, name)
	if errors.Is(err, workspace.ErrConfigExists) {
		fmt.Fprintf(c.out, "%s holds a factory.yaml, left as it is; add this line to it:\nworkspace: %s\n", dir, name)
		return ExitDone
	}
	if err != nil {
		_ = list.Remove(name)
		return c.refuse(err)
	}
	return ExitDone
}

// workspaceReindex runs ygg dashboard workspace reindex <name> [--root <dir>]: it adds to the run index a start line, in the
// workspace, for each run under the root (default the workspace's folder) that the index does not hold. It deletes
// nothing and marks nothing.
func (c *command) workspaceReindex(cfg string, list *workspace.List, args []string) int {
	var root string
	f, pos, ok := c.parse("dashboard workspace reindex", args, 1, func(fs *flag.FlagSet, f *flags) {
		fs.StringVar(&root, "root", "", "the `folder` to scan for runs, to a depth of 4 (default the workspace's folder)")
	})
	if !ok {
		return ExitRefused
	}
	if f.set["project"] || f.set["mode"] {
		return c.refuse(errors.New(workspaceUsage))
	}
	e, err := list.Lookup(pos[0])
	if err != nil {
		return c.refuse(err)
	}
	if !f.set["root"] {
		root = e.Dir
	} else if !filepath.IsAbs(root) {
		return c.refuse(fmt.Errorf("--root %q is not an absolute path", root))
	}
	work, err := copiesFolder()
	if err != nil { // a line that named a copy as the project would stay
		return c.refuse(err)
	}
	added, unread, err := runindex.Open(cfg).ReindexWith(e.Name, filepath.Clean(root), work)
	for _, u := range unread {
		fmt.Fprintf(c.err, "ygg: warning: a run is not added: %s\n", shown(u.Error()))
	}
	if err != nil {
		return c.refuse(err)
	}
	fmt.Fprintf(c.out, "%d run(s) added to the index of workspace %s.\n", added, e.Name)
	return ExitDone
}
