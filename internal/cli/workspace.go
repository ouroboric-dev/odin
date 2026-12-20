package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/odin/internal/workspace"
)

const workspaceUsage = "ygg workspace: want add <name> <dir> | list | remove <name>"

// workspace runs ygg workspace: the operator's list of workspaces of the run dashboard.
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
		return ExitDone
	}
	return c.refuse(fmt.Errorf("ygg workspace: unknown subcommand %q; %s", args[0], workspaceUsage))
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
