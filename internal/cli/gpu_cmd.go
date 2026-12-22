package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/odin/internal/engineenv"
	"go.yaml.in/yaml/v3"
)

// gpu is ygg gpu: the GPU check as a command. It never starts, stops or re-creates the engine, never installs the
// toolkit and never starts the model server.
func (c *command) gpu(args []string) int {
	if len(args) > 0 && isHelp(args[0]) {
		fmt.Fprint(c.out, groupHelp("gpu"))
		return ExitDone
	}
	refuse := func(format string, a ...any) int {
		fmt.Fprintf(c.err, "ygg gpu: "+format+"\n", a...)
		return ExitRefused
	}
	refuseUsage := func(format string, a ...any) int {
		code := refuse(format, a...)
		fmt.Fprintln(c.err, strings.Join(groupLines("gpu"), "\n"))
		return code
	}
	var folderFlag, configFlag string
	fs := flag.NewFlagSet("ygg gpu", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&folderFlag, "folder", "", "the work folder")
	fs.StringVar(&configFlag, "config", "", "the factory config")
	if err := fs.Parse(args); err != nil {
		return refuseUsage("%v", err)
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return refuseUsage("no subcommand")
	}
	sub := rest[0]
	if sub != "check" && sub != "setup" {
		return refuseUsage("unknown subcommand %q", sub)
	}
	if err := fs.Parse(rest[1:]); err != nil {
		return refuseUsage("%v", err)
	}
	if fs.NArg() > 0 {
		return refuseUsage("unexpected argument %q", fs.Arg(0))
	}

	work := folderFlag
	if work == "" {
		work = os.Getenv("YGG_FOLDER")
	}
	if work == "" {
		w, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
		if err != nil {
			return refuse("no work folder: %v; pass --folder or set YGG_FOLDER", err)
		}
		work = w
	}
	work, err := filepath.Abs(work)
	if err != nil {
		return refuse("no work folder: %v; pass --folder or set YGG_FOLDER", err)
	}
	configPath := configFlag
	if configPath == "" {
		configPath = filepath.Join(work, "factory.yaml")
	}
	var hc hostConfig
	data, err := os.ReadFile(configPath) //nolint:gosec // the config the operator names, or the work folder's
	if err == nil {
		err = yaml.Unmarshal(data, &hc)
	}
	if err != nil {
		return refuse("cannot read %s: %v", configPath, err)
	}
	engine := hc.Sandbox.Engine
	if engine == "" {
		return refuse("no sandbox engine is configured in %s", configPath)
	}
	if v := os.Getenv("YGG_NVIDIA_CTK"); v != "" {
		c.host.nvidiaCtk = v
	}
	if v := os.Getenv("YGG_SUDO"); v != "" {
		c.host.sudo = v
	}
	if v := os.Getenv("YGG_CDI_DIRS"); v != "" {
		dirs := strings.Split(v, ":")
		for _, d := range dirs {
			if !filepath.IsAbs(d) {
				return refuse("YGG_CDI_DIRS: %s is not an absolute path", d)
			}
		}
		c.host.cdi = dirs
	}
	env, err := engineenv.Env(os.Environ(), engine, work)
	if err != nil {
		return c.gpuOutcome(engine, gpuResult{Problem: "engine", Line: err.Error()})
	}
	if sub == "setup" {
		return c.gpuSetup(engine, env)
	}
	return c.gpuOutcome(engine, c.gpuCheck(env))
}

// gpuSetup is ygg gpu setup: it writes a missing or stale CDI spec with one printed sudo command, then checks.
func (c *command) gpuSetup(engine string, env []string) int {
	res := c.gpuCheck(env)
	if res.Problem == "spec" || res.Problem == "stale spec" {
		file := specTarget(res, c.host.cdiFolders())
		sudo, ctk := c.host.sudoName(), c.host.nvidiaCtkName()
		gen := ctk + " cdi generate --output=" + file
		fmt.Fprintf(c.out, "ygg gpu: the CDI spec is missing (%s); running as root:\n  %s %s\n", res.Problem, sudo, gen)
		fail := func() int {
			fmt.Fprintf(c.err, "ygg gpu: could not generate the spec; run this as root, then run ygg gpu check:\n  %s\n", gen)
			return ExitFailed
		}
		path, err := exec.LookPath(sudo)
		if err != nil {
			return fail()
		}
		cmd := exec.CommandContext(c.ctx, path, ctk, "cdi", "generate", "--output="+file) //nolint:gosec // the command was printed
		cmd.Stdin = c.in
		cmd.Stdout = c.err
		cmd.Stderr = c.err
		if cmd.Run() != nil {
			return fail()
		}
		res = c.gpuCheck(env)
	}
	return c.gpuOutcome(engine, res)
}
