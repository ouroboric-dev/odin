package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/odin/internal/workspace"
)

// devcontainerCLIVersion is the devcontainer CLI the sandbox is built and tested with. The umbrella's
// scripts/ygg-engine.sh checks for the same version (YGG_CLI_VERSION): change both together.
const devcontainerCLIVersion = "0.89.0"

const initUsage = "ygg init sets up this machine, once: ygg init [--folder <dir>] [--engine <unix:// url or socket path>] [--yes]"

// init runs ygg init: the first-run command. It asks for the operator's work folder, shows the Podman socket it
// found and waits for a yes, and only then writes config.yaml in the config folder, makes the work folder and a
// first factory.yaml in it, then installs the pinned devcontainer CLI into <work folder>/dc. It never overwrites
// a file, never starts the engine, and writes nothing before the last answer. With --folder and --engine it asks nothing; --yes accepts the socket Podman names.
func (c *command) init(args []string) int {
	var folder, engine string
	var yes bool
	fs := flag.NewFlagSet("ygg init", flag.ContinueOnError)
	fs.SetOutput(c.err)
	fs.Usage = func() {
		fmt.Fprintf(c.err, "usage: %s\n", initUsage)
		fs.PrintDefaults()
	}
	fs.StringVar(&folder, "folder", "", "the work folder: an absolute path, one relative to the current folder, or ~/..., where runs, model weights and grading suites live")
	fs.StringVar(&engine, "engine", "", "the container engine's socket: a unix:// URL or an absolute path")
	fs.BoolVar(&yes, "yes", false, "accept the socket Podman names, and ask nothing else (needs --folder)")
	if err := fs.Parse(args); err != nil {
		return ExitRefused
	}
	if fs.NArg() != 0 {
		return c.refuse(errors.New("want: " + initUsage))
	}
	asked := folder == "" || engine == "" // false when both flags are given: nothing is asked
	if yes && folder == "" {
		return c.refuse(errors.New("--yes answers the questions it can, but the work folder is yours to name: pass --folder <dir>"))
	}
	if folder != "" {
		abs, err := absFolder(folder)
		if err != nil {
			return c.refuse(err)
		}
		folder = abs
	}
	home, err := workspace.ConfigDir(os.Getenv, os.UserHomeDir)
	if err != nil {
		return c.refuse(err)
	}
	// A config that is already there is never rewritten.
	if have, err := workspace.ReadFolder(home); err == nil {
		if folder != "" && filepath.Clean(folder) != have {
			return c.refuse(fmt.Errorf("%s already names the work folder %s; edit that file by hand to change it", filepath.Join(home, workspace.ConfigFile), have))
		}
		fmt.Fprintf(c.out, "already set up: the work folder is %s (%s); nothing changed\n", have, filepath.Join(home, workspace.ConfigFile))
		sock := ""
		if engine != "" {
			if sock, err = socketURL(engine); err != nil {
				return c.refuse(err)
			}
		}
		return c.initTools(have, c.initFactory(have, sock, nil, true))
	} else if !errors.Is(err, os.ErrNotExist) {
		return c.refuse(err)
	}

	in := bufio.NewReader(c.in)
	ask := func(q string) (string, bool) {
		fmt.Fprint(c.out, q)
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			return "", false
		}
		return strings.TrimSpace(line), true
	}
	if folder == "" {
		fmt.Fprintln(c.out, "The work folder holds your runs, model weights and grading suites. It can get large: choose a disk with room.")
		a, ok := ask("Work folder (a path; a relative one starts in the current folder): ")
		if !ok || a == "" {
			return c.refuse(errors.New("no work folder given; nothing was written"))
		}
		abs, err := absFolder(a)
		if err != nil {
			return c.refuse(fmt.Errorf("%w; nothing was written", err))
		}
		folder = abs
	}
	folder = filepath.Clean(folder)
	sock, err := c.initEngine(engine, yes, ask)
	if err != nil {
		return c.refuse(err)
	}
	if !yes && asked {
		fmt.Fprintf(c.out, "\nI will make:\n  %s  (folder: %s)\n  %s  (sandbox.engine: %s), unless it exists\n",
			filepath.Join(home, workspace.ConfigFile), folder, filepath.Join(folder, "factory.yaml"), sock)
		if a, ok := ask("Write these? [y/N] "); !ok || !isYes(a) {
			return c.refuse(errors.New("not confirmed; nothing was written"))
		}
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return c.refuse(err)
	}
	if err := workspace.WriteHostConfig(home, folder); err != nil {
		return c.refuse(err)
	}
	fmt.Fprintf(c.out, "wrote %s\n", filepath.Join(home, workspace.ConfigFile))
	return c.initTools(folder, c.initFactory(folder, sock, nil, false))
}

// initEngine settles the socket: the flag, else the one Podman names after a yes, else one the operator types.
func (c *command) initEngine(flagValue string, yes bool, ask func(string) (string, bool)) (string, error) {
	if flagValue != "" {
		return socketURL(flagValue)
	}
	if found := podmanSocket(); found != "" {
		if yes {
			return "unix://" + found, nil
		}
		fmt.Fprintf(c.out, "Podman's socket: unix://%s\n", found)
		if a, ok := ask("Use it as the container engine? [y/N] "); ok && isYes(a) {
			return "unix://" + found, nil
		}
	} else if yes {
		return "", errors.New("podman names no socket; pass --engine <socket>")
	} else {
		fmt.Fprintln(c.out, "Podman names no socket (is it installed? for a user socket: systemctl --user start podman.socket).")
	}
	a, ok := ask("Container engine socket (a unix:// URL or an absolute path): ")
	if !ok || a == "" {
		return "", errors.New("no container engine socket given; nothing was written")
	}
	return socketURL(a)
}

func socketURL(s string) (string, error) {
	p := strings.TrimPrefix(s, "unix://")
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("the socket %q is not an absolute path or a unix:// URL; nothing was written", s)
	}
	return "unix://" + p, nil
}

// initFactory makes the work folder and its first factory.yaml, each only when missing. quiet: say nothing of a
// factory.yaml that is there (the second run).
func (c *command) initFactory(folder, sock string, _ io.Writer, already bool) int {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return c.refuse(err)
	}
	path := filepath.Join(folder, "factory.yaml")
	if _, err := os.Stat(path); err == nil {
		if !already {
			fmt.Fprintf(c.out, "%s is there; left as it is\n", path)
		}
		return ExitDone
	}
	if sock == "" {
		return ExitDone // the second run knows no socket and writes no file
	}
	body := "# The factory config of this work folder. Add roles, budget caps and a grader section: see the example\n" +
		"# configs under engine/odin/testdata in the yggdrasil checkout, and the how-to on host setup.\n" +
		"sandbox:\n  engine: " + sock + "\n"
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // path is config.yaml in the operator's own config folder
	if err != nil {
		return c.refuse(err)
	}
	if _, err := f.WriteString(body); err != nil {
		_ = f.Close()
		return c.refuse(err)
	}
	if err := f.Close(); err != nil {
		return c.refuse(err)
	}
	fmt.Fprintf(c.out, "wrote %s\nNext: add roles and budget caps to it, then run: ygg doctor --config %s\n", path, path)
	return ExitDone
}

func isYes(a string) bool { a = strings.ToLower(a); return a == "y" || a == "yes" }

// podmanSocket is the path of the user's Podman socket as Podman names it, or "" when it names none.
func podmanSocket() string {
	out, err := exec.Command("podman", "info", "--format", "{{.Host.RemoteSocket.Path}}").Output()
	if err != nil {
		return ""
	}
	p := strings.TrimSpace(string(out))
	if !filepath.IsAbs(p) {
		return ""
	}
	return p
}

// absFolder makes the work folder an absolute path: a leading ~ is the home folder, a relative path starts in the
// current folder. config.yaml always holds the absolute one.
func absFolder(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("the work folder %q starts with ~, and the home folder is unknown: %w", p, err)
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("the work folder %q: %w", p, err)
	}
	return abs, nil
}

// initTools installs the devcontainer CLI at devcontainerCLIVersion into <work folder>/dc, where the umbrella's
// ygg-engine.sh looks for it, unless that version is already there. It runs after the config is written and keeps
// the config when it fails: the exit is 1, the message names the command, and a second `ygg init` tries again.
func (c *command) initTools(folder string, code int) int {
	if code != ExitDone {
		return code
	}
	prefix := filepath.Join(folder, "dc")
	if devcontainerCLIAt(prefix) == devcontainerCLIVersion {
		fmt.Fprintf(c.out, "devcontainer CLI %s already in place (%s)\n", devcontainerCLIVersion, prefix)
		return ExitDone
	}
	args := []string{"install", "--prefix", prefix, "@devcontainers/cli@" + devcontainerCLIVersion}
	byHand := "npm " + strings.Join(args, " ")
	npm, err := exec.LookPath("npm")
	if err != nil {
		fmt.Fprintf(c.err, "ygg: npm is not installed, so the devcontainer CLI was not installed. Install Node and npm, then run `ygg init` again, or run: %s\n", byHand)
		return ExitFailed
	}
	fmt.Fprintf(c.out, "installing the devcontainer CLI %s into %s\n", devcontainerCLIVersion, prefix)
	cmd := exec.Command(npm, args...) //nolint:gosec // npm is resolved by LookPath; the arguments are fixed apart from the prefix
	cmd.Stdout, cmd.Stderr = c.out, c.err
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(c.err, "ygg: the devcontainer CLI install failed (%v). The config is written; run `ygg init` again, or run: %s\n", err, byHand)
		return ExitFailed
	}
	if got := devcontainerCLIAt(prefix); got != devcontainerCLIVersion {
		fmt.Fprintf(c.err, "ygg: after the install the devcontainer CLI in %s is %q, want %s. Run: %s\n", prefix, got, devcontainerCLIVersion, byHand)
		return ExitFailed
	}
	fmt.Fprintf(c.out, "devcontainer CLI %s installed\n", devcontainerCLIVersion)
	return ExitDone
}

// devcontainerCLIAt is the version of the devcontainer CLI that npm installed under prefix, or "" when there is none.
func devcontainerCLIAt(prefix string) string {
	b, err := os.ReadFile(filepath.Join(prefix, "node_modules", "@devcontainers", "cli", "package.json")) //nolint:gosec // prefix is under the operator's work folder
	if err != nil {
		return ""
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(b, &pkg) != nil {
		return ""
	}
	return pkg.Version
}
