package cli

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// shellSafePath is what ygg models server prints unquoted for a path: nothing a shell reads as syntax.
var shellSafePath = regexp.MustCompile(`^/[A-Za-z0-9._/@+-]*$`)

// lifeSubs are the subcommands of ygg models that modelsLife runs.
var lifeSubs = []string{"setup", "start", "stop", "status", "load", "template", "clean"}

// models runs ygg models: the commands the umbrella's scripts/ygg-models.sh asks of the list of local models,
// so a shell never parses YAML (local-models spec §3.2, §3.3, §3.4).
//
//	ygg models preset FILE   llama-server's preset INI, on stdout
//	ygg models server FILE [--config FACTORY]   the server's six settings as KEY=value lines; with a config,
//	                         also ENGINE_WEIGHTS and ENGINE_STATE, mapped through its sandbox.mounts
//	ygg models sources FILE   one line per file to download: <model> <repo> <revision or main> <path>, by model name
//	ygg models image         the tag of the model server's image, without building it
//	ygg models build         builds the image; the one command of a model that pulls and builds
func (c *command) models(args []string) int {
	if len(args) > 0 && isHelp(args[0]) {
		fmt.Fprint(c.out, groupHelp("models"))
		return ExitDone
	}
	if len(args) == 0 {
		fmt.Fprint(c.err, usage)
		return ExitRefused
	}
	if strings.HasPrefix(args[0], "-") { // --models and --folder come before the subcommand
		_, pos, ok := c.parse("models", args, -1, func(fs *flag.FlagSet, f *flags) {
			fs.String("models", "", "the model list")
			fs.String("folder", "", "the work folder")
			fs.Bool("state", false, "clean: also remove the state files")
			fs.Bool("weights", false, "clean: also delete the downloaded files")
			fs.String("price", "", "setup: the price of a new list")
			fs.String("model", "", "setup: the model to load")
			fs.Bool("yes", false, "setup: do not ask before a repair")
		})
		if !ok {
			return ExitRefused
		}
		if len(pos) == 0 || !slices.Contains(lifeSubs, pos[0]) {
			fmt.Fprint(c.err, usage)
			return ExitRefused
		}
		return c.modelsLife(pos[0], args)
	}
	if slices.Contains(lifeSubs, args[0]) {
		return c.modelsLife(args[0], args[1:])
	}
	switch args[0] {
	case "preset", "server", "sources":
		f, pos, ok := c.parse("models "+args[0], args[1:], 1, func(fs *flag.FlagSet, f *flags) {
			if args[0] == "server" {
				fs.StringVar(&f.config, "config", "", "the factory config: also print the paths as the engine sees them")
			}
		})
		if !ok {
			return ExitRefused
		}
		data, err := os.ReadFile(pos[0])
		if err != nil {
			return c.refuse(err)
		}
		list, err := schema.ParseModels(pos[0], data)
		if err != nil {
			return c.refuse(err)
		}
		if args[0] == "preset" {
			c.out.Write(list.Preset())
			return ExitDone
		}
		if args[0] == "sources" {
			names := make([]string, 0, len(list.Models))
			for name := range list.Models {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				d := list.Models[name].Download
				if d == nil {
					continue
				}
				rev := d.Revision
				if rev == "" {
					rev = "main"
				}
				for _, file := range d.Files {
					shell.Tell(c.out, "%s %s %s %s\n", name, d.Repo, rev, file)
				}
			}
			return ExitDone
		}
		// ParseModels checked each value: a name of a DNS label, ports in range, clean absolute paths. A shell reads
		// them unquoted, and a clean path may still hold a newline, a space or $(…): the two paths are refused unless
		// they are plain.
		s := list.Server
		for _, kv := range [][2]string{{"weights", s.Weights}, {"state", s.State}} {
			if !shellSafePath.MatchString(kv[1]) {
				return c.refuse(fmt.Errorf("%s: server %s %q has characters a shell could misread; use a path of letters, digits and . _ / @ + - only, without spaces or special characters (a symlink works)", pos[0], kv[0], kv[1]))
			}
		}
		engine, err := c.enginePaths(f.config, [][2]string{{"weights", s.Weights}, {"state", s.State}})
		if err != nil {
			return c.refuse(err)
		}
		shell.Tell(c.out, "NAME=%s\nNETWORK=%s\nPORT=%d\nHOST_PORT=%d\nWEIGHTS=%s\nSTATE=%s\n", s.Name, s.Network, s.Port, s.HostPort, s.Weights, s.State)
		if f.config != "" {
			shell.Tell(c.out, "ENGINE_WEIGHTS=%s\nENGINE_STATE=%s\n", engine[0], engine[1])
		}
		return ExitDone
	case "image":
		arch := ""
		if _, _, ok := c.parse("models image", args[1:], 0, func(fs *flag.FlagSet, f *flags) {
			fs.StringVar(&arch, "cuda-arch", "", "the CUDA architectures the image is built for, as in models build (default 89)")
		}); !ok {
			return ExitRefused
		}
		tag, err := sandbox.ModelsImageFor(arch)
		if err != nil {
			return c.refuse(err)
		}
		shell.Tell(c.out, "%s\n", tag)
		return ExitDone
	case "build":
		return c.modelsBuild(args[1:])
	}
	fmt.Fprint(c.err, usage)
	return ExitRefused
}

// enginePaths maps the model server's host paths through the factory's sandbox.mounts, as the sandbox driver maps
// the paths it mounts (sandbox.Config.MapPath): the engine, a Podman machine, mounts only what it sees. With no
// config it maps nothing. A factory with no sandbox section, a path no mount covers, or a mapped path a shell could
// misread is an error.
func (c *command) enginePaths(config string, paths [][2]string) ([]string, error) {
	if config == "" {
		return nil, nil
	}
	cfg, err := loadFactory(config)
	if err != nil {
		return nil, err
	}
	if cfg.Sandbox == nil {
		return nil, fmt.Errorf("%s has no sandbox section: the server's folders are mounted through sandbox.mounts", config)
	}
	var sc sandbox.Config
	var hosts []string
	for _, m := range cfg.Sandbox.Mounts {
		sc.Mounts = append(sc.Mounts, sandbox.PathMap{Host: m.Host, Engine: m.Engine})
		hosts = append(hosts, m.Host)
	}
	var out []string
	for _, kv := range paths {
		p, err := sc.MapPath(kv[1])
		if err != nil {
			return nil, fmt.Errorf("%s: server %s %q is under none of %s's sandbox.mounts (host sides: %s); the folder must be under one of them: %v", config, kv[0], kv[1], config, strings.Join(hosts, ", "), err)
		}
		if !shellSafePath.MatchString(p) {
			return nil, fmt.Errorf("%s: server %s %q maps to %q, which has characters a shell could misread; use an engine path of letters, digits and . _ / @ + - only", config, kv[0], kv[1], p)
		}
		out = append(out, p)
	}
	return out, nil
}

func (c *command) modelsBuild(args []string) int {
	arch := ""
	f, _, ok := c.parse("models build", args, 0, func(fs *flag.FlagSet, f *flags) {
		fs.StringVar(&f.config, "config", "factory.yaml", "the factory config")
		fs.StringVar(&arch, "cuda-arch", "", "the CUDA architectures to build for, such as 89 or 86;89 (default 89)")
	})
	if !ok {
		return ExitRefused
	}
	cfg, err := loadFactory(f.config)
	if err != nil {
		return c.refuse(err)
	}
	if cfg.Sandbox == nil {
		return c.refuse(fmt.Errorf("%s has no sandbox section", f.config))
	}
	work, err := os.MkdirTemp("", "ygg-models-build-")
	if err != nil {
		return c.refuse(err)
	}
	defer os.RemoveAll(work)
	d, err := engineenv.NewDriver(cfg.Sandbox.Engine, sandbox.Config{}, work, engineenv.OperatorWork())
	if err != nil {
		return c.refuse(err)
	}
	tag, err := d.BuildModels(c.ctx, arch)
	if err != nil {
		return c.refuse(err)
	}
	shell.Tell(c.out, "%s\n", tag)
	return ExitDone
}
