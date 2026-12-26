package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
	"go.yaml.in/yaml/v3"
)

// hostAnswerWait is how long the engine and the devcontainer CLI have to answer.
const hostAnswerWait = 20 * time.Second

// hostPaths are the host files the host section reads. The zero value means the real paths; tests build a command
// with their own, and no flag or environment variable changes them.
type hostPaths struct {
	subuid, subgid string   // /etc/subuid, /etc/subgid
	cgroupRoot     string   // /sys/fs/cgroup
	cdi            []string // /var/run/cdi, /etc/cdi
	nvidiaCtk      string   // nvidia-ctk
	sudo           string   // sudo
}

func (p hostPaths) sudoName() string { return orDefault(p.sudo, "sudo") }

func (p hostPaths) nvidiaCtkName() string { return orDefault(p.nvidiaCtk, "nvidia-ctk") }

func (p hostPaths) subuidFile() string { return orDefault(p.subuid, "/etc/subuid") }
func (p hostPaths) subgidFile() string { return orDefault(p.subgid, "/etc/subgid") }
func (p hostPaths) cgroups() string    { return orDefault(p.cgroupRoot, "/sys/fs/cgroup") }
func (p hostPaths) cdiFolders() []string {
	if p.cdi == nil {
		return []string{"/var/run/cdi", "/etc/cdi"}
	}
	return p.cdi
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// checkHost checks what the host must give the factory before a project does: a rootless engine, the devcontainer
// CLI ygg init installed, a git that is new enough, subordinate ids, delegated cgroup controllers and, when the config
// names models, a CDI spec for the GPU; then the copies in the work folder. It needs no project, never starts or stops
// the engine, and writes nothing but what engineenv.Env makes. After each ERROR or WARN line it reports a line of level
// "fix" that says what to do.
func (c *command) checkHost(configFlag string, configGiven bool, read configReader, report func(level, what, msg string)) {
	fail := func(level, what, msg, fix string) {
		report(level, what, msg)
		report("fix", "", fix)
	}
	work, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	var engine string
	var hasModels bool
	if err != nil {
		fail("ERROR", "host engine", err.Error(), "ygg init")
		fail("ERROR", "host devcontainer", "not checked: there is no work folder", "ygg init")
	} else {
		path := configFlag
		if !configGiven {
			path = filepath.Join(work, "factory.yaml")
		}
		var hc hostConfig
		engine, hasModels, err = hc.read(path, read)
		if err != nil {
			fail("ERROR", "host engine", err.Error(), "ygg init")
		}
		var env []string
		if engine != "" {
			env, err = engineenv.Env(os.Environ(), engine, work)
			if err != nil {
				fail("ERROR", "host engine", err.Error(), "ygg init")
				engine = ""
			}
		}
		if engine != "" {
			c.checkHostEngine(engine, env, fail, report)
		}
		if env == nil {
			env = os.Environ()
		}
		c.checkHostDevcontainer(work, env, fail, report)
		c.checkHostCopies(work, fail, report)
	}
	c.checkHostGit(fail, report)
	c.checkHostSubuid(fail, report)
	c.checkHostCgroups(fail, report)
	if hasModels {
		c.checkHostGPUSpec(fail, report)
	}
}

// hostConfig is the part of a factory.yaml the host section reads: the host needs no budget, roles or graphs.
type hostConfig struct {
	Sandbox struct {
		Engine string `yaml:"engine"`
	} `yaml:"sandbox"`
	Models any `yaml:"models"`
}

// read is the sandbox engine that the config at path names, and whether it has a models: entry.
func (hc *hostConfig) read(path string, read configReader) (engine string, models bool, err error) {
	_, data, err := read(path) // a config with a fault gives its bytes all the same
	if data == nil {
		return "", false, err
	}
	if err := yaml.Unmarshal(data, hc); err != nil {
		return "", false, fmt.Errorf("%s: %w", path, err)
	}
	if hc.Sandbox.Engine == "" {
		return "", false, fmt.Errorf("%s names no sandbox.engine", path)
	}
	return hc.Sandbox.Engine, hc.Models != nil, nil
}

func (c *command) checkHostEngine(engine string, env []string, fail func(level, what, msg, fix string), report func(level, what, msg string)) {
	const what = "host engine"
	sock := strings.TrimPrefix(engine, "unix://")
	if _, err := os.Stat(sock); err != nil {
		fail("ERROR", what, fmt.Sprintf("%s has no socket file: %v", engine, err), "systemctl --user start podman.socket")
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, hostAnswerWait)
	defer cancel()
	out, err := engineenv.Command(ctx, env, "podman", "--url", engine, "info", "--format", "{{.Host.Security.Rootless}}").Output()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		fail("ERROR", what, engine+" does not answer within 20s",
			"the engine may be busy; ask whoever runs it before restarting it (systemctl --user restart podman.socket)")
	case err != nil:
		fail("ERROR", what, fmt.Sprintf("%s doesn't answer: %v", engine, err), "systemctl --user start podman.socket")
	case strings.TrimSpace(string(out)) == "true":
		report("OK", what, engine+", rootless")
	case strings.TrimSpace(string(out)) == "false":
		fail("ERROR", what, engine+" is a rootful engine: a container escape would land as root there",
			"name a rootless socket in sandbox.engine (ygg init)")
	default:
		fail("ERROR", what, fmt.Sprintf("the answer of %s can't be read: %q", engine, out), "name a rootless socket in sandbox.engine (ygg init)")
	}
}

func (c *command) checkHostDevcontainer(work string, env []string, fail func(level, what, msg, fix string), report func(level, what, msg string)) {
	const what = "host devcontainer"
	cli := filepath.Join(work, "dc", "node_modules", ".bin", "devcontainer")
	ctx, cancel := context.WithTimeout(c.ctx, hostAnswerWait)
	defer cancel()
	out, err := engineenv.Command(ctx, env, cli, "--version").Output()
	v := strings.TrimSpace(string(out))
	switch {
	case err != nil:
		fail("ERROR", what, fmt.Sprintf("%s: %v", cli, err), "ygg init")
	case v != sandbox.DevcontainerVersion:
		fail("ERROR", what, fmt.Sprintf("CLI %s; the factory needs %s", v, sandbox.DevcontainerVersion), "ygg init")
	default:
		report("OK", what, "CLI "+v)
	}
}

func (c *command) checkHostSubuid(fail func(level, what, msg, fix string), report func(level, what, msg string)) {
	const what = "host subuid"
	u, err := user.Current()
	if err != nil {
		fail("ERROR", what, err.Error(), "sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 <user>")
		return
	}
	var missing []string
	for _, file := range []string{c.host.subuidFile(), c.host.subgidFile()} {
		data, err := os.ReadFile(file) //nolint:gosec // a host file, or a test's own
		if err != nil || !hasLineFor(string(data), u.Username) {
			missing = append(missing, file)
		}
	}
	if len(missing) > 0 {
		fail("ERROR", what, fmt.Sprintf("%s holds no line for %s", strings.Join(missing, " and "), u.Username),
			"sudo usermod --add-subuids 100000-165535 --add-subgids 100000-165535 "+u.Username)
		return
	}
	report("OK", what, fmt.Sprintf("%s and %s hold a line for %s", c.host.subuidFile(), c.host.subgidFile(), u.Username))
}

func hasLineFor(text, name string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, name+":") {
			return true
		}
	}
	return false
}

// checkHostGit checks that the host's git can say what a merge gives, which the search for a merged part needs.
func (c *command) checkHostGit(fail func(level, what, msg, fix string), report func(level, what, msg string)) {
	const what = "host git"
	if err := git.CheckMergeTree(c.ctx); err != nil {
		fail("ERROR", what, err.Error(), "install git 2.38 or later")
		return
	}
	report("OK", what, "2.38 or later")
}

func (c *command) checkHostCgroups(fail func(level, what, msg, fix string), report func(level, what, msg string)) {
	const what = "host cgroups"
	const fix = "add a systemd drop-in /etc/systemd/system/user@.service.d/delegate.conf with [Service] Delegate=memory pids, then log in again"
	uid := fmt.Sprint(os.Getuid())
	file := filepath.Join(c.host.cgroups(), "user.slice", "user-"+uid+".slice", "user@"+uid+".service", "cgroup.controllers")
	data, err := os.ReadFile(file) //nolint:gosec // a host file, or a test's own
	if err != nil {
		fail("ERROR", what, err.Error(), fix)
		return
	}
	have := strings.Fields(string(data))
	var missing []string
	for _, want := range []string{"memory", "pids"} {
		found := false
		for _, h := range have {
			found = found || h == want
		}
		if !found {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		fail("ERROR", what, fmt.Sprintf("%s does not list %s", file, strings.Join(missing, " and ")), fix)
		return
	}
	report("OK", what, "memory and pids are delegated to the user")
}

func (c *command) checkHostGPUSpec(fail func(level, what, msg, fix string), report func(level, what, msg string)) {
	const what = "host gpu spec"
	for _, dir := range c.host.cdiFolders() {
		path := filepath.Join(dir, "nvidia.yaml")
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			report("OK", what, path)
			return
		}
	}
	fail("ERROR", what, "no non-empty nvidia.yaml in "+strings.Join(c.host.cdiFolders(), " or "), "ygg models setup")
}

// checkHostCopies says how many copies of projects the work folder holds and their size, and names what a killed ygg left
// behind there, with the command that removes it, and each folder that can hold work and that no command can use, with
// none. It removes nothing.
func (c *command) checkHostCopies(work string, fail func(level, what, msg, fix string), report func(level, what, msg string)) {
	const what = "host copies"
	s, err := runcopy.Look(c.ctx, work, time.Now())
	if err != nil {
		fail("ERROR", what, err.Error(), "make the folder readable")
		return
	}
	if s.Copies > 0 {
		least := ""
		if s.AtLeast {
			least = "at least "
		}
		report("OK", what, fmt.Sprintf("%d, %s%s; ygg run rm <run-id> plans the removal of one", s.Copies, least, megabytes(s.Bytes)))
	}
	for _, dir := range s.Left {
		fail("WARN", what, shown(dir)+" was left behind by a ygg that was killed: it holds no run, and nothing changed in it for a day",
			shell.LineOr("remove it by hand: a command cannot hold its name", "rm", "-r", dir))
	}
	for _, dir := range s.Pushes {
		if runcopy.IsPushFolder(dir) {
			fail("WARN", what, shown(dir)+" was left behind by a ygg run push that was killed: what it holds is in the run's copy too, and nothing changed in it for a day",
				shell.LineOr("remove it by hand: a command cannot hold its name", "rm", "-r", dir))
			continue
		}
		fail("WARN", what, shown(dir)+" may have been left behind by a ygg that was killed: nothing changed in it for a day",
			"look into it first: ygg cannot tell whether it made it")
	}
	for _, dir := range s.Damaged {
		fail("WARN", what, fmt.Sprintf("%s is damaged: its %s is missing, cannot be read or is not that of its records, so no command finds a run in it",
			shown(dir), runcopy.File), "look into it first: it can hold work that is nowhere else")
	}
}

// megabytes is n bytes in megabytes, with one decimal.
func megabytes(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/1e6) }
