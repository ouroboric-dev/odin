package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/workspace"
	"go.yaml.in/yaml/v3"
)

// ExitNotRunning is what ygg models status exits with when the server is not running.
const ExitNotRunning = 3

// startWait is how long ygg models start waits for the server, in seconds, unless YGG_MODELS_START_TIMEOUT says.
const startWait = 120

// startPoll is the pause between two asks of the server while it starts.
var startPoll = time.Second

// engineStepWait is how long one engine call of ygg models has, a stop with its grace period apart.
const engineStepWait = 2 * time.Minute

var (
	containerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	reservedNets  = []string{"host", "none", "bridge", "pasta", "private", "slirp4netns"}
)

// modelsCtx is what start, stop and status share: the list, the folder, the engine and its environment.
type modelsCtx struct {
	listPath, folder, config, engine string
	list                             *schema.ModelList
	env                              []string
	url, name                        string
}

// modelsLife runs the subcommands of ygg models that act on the server's container: start, stop and status.
// The flags --models and --folder come before or after the subcommand.
func (c *command) modelsLife(sub string, args []string) int {
	var listFlag, folderFlag string
	var withState, withWeights bool
	var so setupOpts
	_, pos, ok := c.parse("models "+sub, args, -1, func(fs *flag.FlagSet, f *flags) {
		if sub == "clean" {
			fs.BoolVar(&withState, "state", false, "also remove preset.ini and allowed from the state folder")
			fs.BoolVar(&withWeights, "weights", false, "also delete the files the list downloads, and the Hugging Face download state")
		}
		if sub == "setup" {
			fs.StringVar(&so.weights, "weights", "", "setup: the weights folder of a new list (default <folder>/models/weights)")
			fs.StringVar(&so.state, "state", "", "setup: the state folder of a new list (default <folder>/models/state)")
			fs.StringVar(&so.price, "price", "", "setup: the price per million tokens of a new list, <in:out[:cache_read]>")
			fs.StringVar(&so.model, "model", "", "setup: the model to load (default the first in sorted order)")
			fs.BoolVar(&so.yes, "yes", false, "setup: do not ask before a repair")
		}
		fs.StringVar(&listFlag, "models", "", "the model list (default $YGG_HOME/models.yaml, else ~/.ygg/models.yaml)")
		fs.StringVar(&folderFlag, "folder", "", "the work folder (default YGG_FOLDER, else the folder config.yaml names)")
	})
	if !ok {
		return ExitRefused
	}
	if len(pos) > 0 && pos[0] == sub {
		pos = pos[1:]
	}
	want := 0
	if sub == "load" || sub == "template" {
		want = 1
	}
	if len(pos) < want {
		shell.Tell(c.err, "ygg models %s: needs a model name\n%s", sub, shell.Own(usage))
		return ExitRefused
	}
	if len(pos) > want {
		shell.Tell(c.err, "ygg models %s: unexpected argument %q\n%s", sub, pos[want], shell.Own(usage))
		return ExitRefused
	}
	switch sub {
	case "start", "stop", "status", "load", "template", "clean", "setup":
	default:
		shell.Tell(c.err, "ygg models %s: not available here\n", sub)
		return ExitRefused
	}
	if sub == "setup" {
		return c.modelsSetupRun(listFlag, folderFlag, so)
	}
	m, err := c.modelsSetup(listFlag, folderFlag)
	if err != nil {
		return c.refuse(fmt.Errorf("models: %w", err))
	}
	switch sub {
	case "load":
		return c.modelsLoad(m, pos[0])
	case "template":
		return c.modelsTemplate(m, pos[0])
	case "start":
		return c.modelsStart(m)
	case "stop":
		return c.modelsStop(m)
	case "clean":
		return c.modelsClean(m, withState, withWeights)
	}
	return c.modelsStatus(m)
}

// modelsSetup reads the list and the folder's config, and checks the names, before any engine call.
func (c *command) modelsSetup(listFlag, folderFlag string) (*modelsCtx, error) {
	m, err := c.modelsPaths(listFlag, folderFlag)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(m.listPath) //nolint:gosec // the list the operator names
	if err != nil {
		return nil, err
	}
	return m, m.parse(data)
}

// defaultModelList is where the model list is when no --models names one.
func defaultModelList() (string, error) {
	dir, err := workspace.ConfigDir(os.Getenv, os.UserHomeDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "models.yaml"), nil
}

// modelsPaths finds the list's path and the work folder.
func (c *command) modelsPaths(listFlag, folderFlag string) (*modelsCtx, error) {
	m := &modelsCtx{listPath: listFlag, folder: folderFlag}
	if m.listPath == "" {
		var err error
		if m.listPath, err = defaultModelList(); err != nil {
			return nil, err
		}
	}
	if m.folder == "" {
		m.folder = os.Getenv("YGG_FOLDER")
	}
	if m.folder == "" {
		f, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
		if err != nil {
			return nil, fmt.Errorf("no work folder: %w; pass --folder or set YGG_FOLDER", err)
		}
		m.folder = f
	}
	if !filepath.IsAbs(m.folder) {
		return nil, fmt.Errorf("the folder %q is not an absolute path", m.folder)
	}
	return m, nil
}

// parse reads the list's text and the folder's config into m.
func (m *modelsCtx) parse(data []byte) error {
	var err error
	if m.list, err = schema.ParseModels(m.listPath, data); err != nil {
		return err
	}
	s := m.list.Server
	if !containerName.MatchString(s.Name) {
		return fmt.Errorf("%s: server name %q is not a container name (letters, digits, . _ -)", m.listPath, s.Name)
	}
	if !containerName.MatchString(s.Network) || slices.Contains(reservedNets, s.Network) {
		return fmt.Errorf("%s: server network %q is not a name for an internal network (letters, digits, . _ -; not %s)", m.listPath, s.Network, strings.Join(reservedNets, ", "))
	}
	m.config = filepath.Join(m.folder, "factory.yaml")
	cfgData, err := os.ReadFile(m.config) //nolint:gosec // the work folder's config
	if err != nil {
		return err
	}
	// The config is read here and not loaded: its token variables leave the environment before podman starts.
	if err := credentials.UnsetTokenEnvs(cfgData); err != nil {
		return err
	}
	var hc hostConfig
	if err := yaml.Unmarshal(cfgData, &hc); err != nil || hc.Sandbox.Engine == "" {
		return fmt.Errorf("%s names no sandbox.engine", m.config)
	}
	m.engine = hc.Sandbox.Engine
	m.name, m.url = s.Name, m.list.HostURL()
	return nil
}

func (m *modelsCtx) podman(c *command, args ...string) *exec.Cmd {
	return engineenv.Command(c.ctx, m.env, "podman", args...)
}

// engineEnv sets the engine's environment; an engine that is no socket is as good as one that does not answer.
func (c *command) engineEnv(m *modelsCtx) bool {
	env, err := engineenv.Env(os.Environ(), m.engine, m.folder)
	if err != nil {
		shell.Tell(c.err, "ygg models: the engine does not answer: %v\n", err)
		return false
	}
	m.env = env
	return true
}

func (c *command) engineDown(err error) int {
	shell.Tell(c.err, "ygg models: the engine does not answer: %v\n", err)
	return ExitRefused
}

// exitCode is the exit code of a finished program, or -1 when it did not run or finish.
func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

func (c *command) modelsStart(m *modelsCtx) int {
	s := m.list.Server
	timeout := startWait
	if v := os.Getenv("YGG_MODELS_START_TIMEOUT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 86400 {
			shell.Tell(c.err, "ygg models: YGG_MODELS_START_TIMEOUT is %q; use a number of seconds, 1 or more\n", v)
			return ExitRefused
		}
		timeout = n
	}
	if fi, err := os.Stat(s.Weights); err != nil || !fi.IsDir() {
		shell.Tell(c.err, "ygg models: the weights folder %s does not exist (weights in %s); put the model files there\n", s.Weights, m.listPath)
		return ExitFailed
	}
	tag, err := sandbox.ModelsImageFor("")
	if err != nil {
		return c.refuse(err)
	}
	engPaths, err := c.enginePaths(m.config, [][2]string{{"weights", s.Weights}, {"state", s.State}})
	if err != nil {
		return c.refuse(fmt.Errorf("models: %w", err))
	}
	if !c.engineEnv(m) {
		return ExitRefused
	}
	if res := c.gpuCheck(m.env); res.Problem != "" {
		switch res.Problem {
		case "engine":
			return c.engineDown(errors.New(res.Line))
		case "container":
			fmt.Fprintln(c.err, shell.Log(res.Output))
			shell.Tell(c.err, "ygg models: the CUDA container failed: %s\n", res.Line)
		default:
			shell.Tell(c.err, "missing: %s\n", res.Problem)
		}
		fmt.Fprintln(c.err, "ygg models: the GPU is not ready for the engine; run ygg models setup")
		return ExitFailed
	}
	state, err := c.containerState(m.env, m.name)
	if err != nil {
		return c.engineDown(err)
	}
	switch state {
	case "running":
		shell.Tell(c.out, "already running on %s (stop first to apply list changes: ygg models stop)\n", m.url)
		return ExitDone
	case "stopped":
		if out, err := m.podman(c, "rm", "-f", m.name).CombinedOutput(); err != nil {
			shell.Tell(c.err, "ygg models: removing the stopped container %s failed: %v: %s\n", m.name, err, shown(strings.TrimSpace(string(out))))
			return ExitFailed
		}
	}
	// The network first: a network that is not internal refuses before a build of hours.
	if code := c.modelsNetwork(m); code != ExitDone {
		return code
	}
	switch err := m.podman(c, "image", "exists", tag).Run(); {
	case err == nil:
	case exitCode(err) == 1:
		shell.Tell(c.err, "ygg models: building the image %s (the first build takes a long time: CUDA)\n", tag)
		if c.modelsBuild([]string{"--config", m.config}) != ExitDone {
			return ExitFailed
		}
	default:
		return c.engineDown(err)
	}
	if err := writePreset(s.State, m.list.Preset()); err != nil {
		return c.refuse(fmt.Errorf("models: %w", err))
	}
	out, err := m.podman(c, "run", "-d", "--name", m.name, "--network", s.Network, "--device", "nvidia.com/gpu=all",
		"--cap-drop=ALL", "--security-opt=no-new-privileges",
		"-v", engPaths[0]+":/models:ro,Z", "-v", engPaths[1]+":/etc/ygg-models:ro,Z",
		"-p", "127.0.0.1:"+strconv.Itoa(s.HostPort)+":8080", "-e", "YGG_MODELGATE_PORT="+strconv.Itoa(s.Port), tag).CombinedOutput()
	if err != nil {
		text := strings.TrimSpace(string(out))
		shell.Tell(c.err, "ygg models: starting the container failed: %v: %s\n", err, shown(text))
		if strings.Contains(text, "unresolvable CDI devices") {
			fmt.Fprintln(c.err, "ygg models: the GPU is not ready for the engine; run ygg models setup")
		}
		return ExitFailed
	}
	return c.modelsWaitReady(m, timeout)
}

// modelsNetwork makes the internal network, or refuses one that is not internal.
func (c *command) modelsNetwork(m *modelsCtx) int {
	net := m.list.Server.Network
	err := m.podman(c, "network", "exists", net).Run()
	switch {
	case err == nil:
		out, err := m.podman(c, "network", "inspect", "--format", "{{.Internal}}", net).Output()
		if err != nil {
			return c.engineDown(err)
		}
		if strings.TrimSpace(string(out)) != "true" {
			shell.Tell(c.err, "ygg models: the network %s exists but is not internal; remove it (%s) or name another in %s\n", net, shell.Line("podman", "network", "rm", net), m.listPath)
			return ExitFailed
		}
	case exitCode(err) == 1:
		if out, err := m.podman(c, "network", "create", "--internal", net).CombinedOutput(); err != nil {
			shell.Tell(c.err, "ygg models: creating the network %s failed: %v: %s\n", net, err, shown(strings.TrimSpace(string(out))))
			return ExitFailed
		}
	default:
		return c.engineDown(err)
	}
	return ExitDone
}

// writePreset writes the preset as preset.ini in the state folder through a temporary file.
func writePreset(state string, data []byte) error {
	if err := os.MkdirAll(state, 0o755); err != nil { //nolint:gosec // the model server reads it
		return err
	}
	tmp := filepath.Join(state, "preset.ini.tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil { //nolint:gosec // the model server reads it
		return err
	}
	return os.Rename(tmp, filepath.Join(state, "preset.ini"))
}

func (c *command) modelsWaitReady(m *modelsCtx, timeout int) int {
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		if _, code, err := c.serverModels(m.url); err == nil && code == http.StatusOK {
			shell.Tell(c.out, "ready on %s (container %s; log: %s)\n", m.url, m.name, shell.Line("podman", "logs", m.name))
			return ExitDone
		}
		state, err := c.containerState(m.env, m.name)
		if err != nil {
			return c.engineDown(err)
		}
		if state != "running" {
			fmt.Fprintln(c.err, "ygg models: the container exited while starting; the end of its log:")
			c.containerLog(m)
			return ExitFailed
		}
		if !time.Now().Before(deadline) {
			shell.Tell(c.err, "ygg models: the container did not answer on %s within %ds; the end of its log:\n", m.url, timeout)
			c.containerLog(m)
			return ExitFailed
		}
		select {
		case <-c.ctx.Done():
			return ExitFailed
		case <-time.After(startPoll):
		}
	}
}

func (c *command) containerLog(m *modelsCtx) {
	ctx, cancel := context.WithTimeout(c.ctx, engineStepWait)
	defer cancel()
	out, _ := engineenv.Command(ctx, m.env, "podman", "logs", "--tail", "40", m.name).CombinedOutput()
	fmt.Fprint(c.err, shell.Log(string(out)))
}

func (c *command) modelsStop(m *modelsCtx) int {
	if !c.engineEnv(m) {
		return ExitRefused
	}
	state, err := c.containerState(m.env, m.name)
	if err != nil {
		return c.engineDown(err)
	}
	if state == "absent" {
		fmt.Fprintln(c.out, "not running")
		return ExitDone
	}
	if state == "running" {
		if out, err := m.podman(c, "stop", "-t", "30", m.name).CombinedOutput(); err != nil {
			shell.Tell(c.err, "ygg models: stopping %s failed: %v: %s\n", m.name, err, shown(strings.TrimSpace(string(out))))
			return ExitFailed
		}
	}
	if out, err := m.podman(c, "rm", "-f", m.name).CombinedOutput(); err != nil {
		shell.Tell(c.err, "ygg models: removing %s failed: %v: %s\n", m.name, err, shown(strings.TrimSpace(string(out))))
		return ExitFailed
	}
	shell.Tell(c.out, "stopped %s\n", m.name)
	return ExitDone
}

func (c *command) modelsStatus(m *modelsCtx) int {
	if !c.engineEnv(m) {
		return ExitRefused
	}
	state, err := c.containerState(m.env, m.name)
	if err != nil {
		return c.engineDown(err)
	}
	if state != "running" {
		fmt.Fprintln(c.out, "not running")
		return ExitNotRunning
	}
	entries, code, err := c.serverModels(m.url)
	if err != nil || code != http.StatusOK {
		shell.Tell(c.out, "running on %s, loaded: unknown (the server does not answer yet)\n", m.url)
		return ExitDone
	}
	shell.Tell(c.out, "running on %s, loaded: %s\n", m.url, shown(loadedModel(entries)))
	return ExitDone
}

// downloadPath is a path a download names under the weights folder: plain segments, none that starts with a dot.
var downloadPath = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*(/[A-Za-z0-9][A-Za-z0-9._+-]*)*$`)

// downloadFiles are the paths the list's downloads name, sorted and without repeats.
func downloadFiles(m *modelsCtx) []string {
	var files []string
	for _, mod := range m.list.Models {
		if mod.Download != nil {
			files = append(files, mod.Download.Files...)
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

// modelsClean removes what ygg models start made. It decides first, with no change, then changes.
func (c *command) modelsClean(m *modelsCtx, withState, withWeights bool) int {
	s := m.list.Server
	tag, err := sandbox.ModelsImageFor("")
	if err != nil {
		return c.refuse(err)
	}
	var files []string
	if withWeights {
		files = downloadFiles(m)
		for _, f := range files {
			if !downloadPath.MatchString(f) {
				shell.Tell(c.err, "ygg models: the download path %q is not a plain path under the weights folder; nothing was removed\n", f)
				return ExitRefused
			}
		}
	}
	if !c.engineEnv(m) {
		return ExitRefused
	}
	out, err := m.podman(c, "ps", "-a", "--filter", "network="+s.Network, "--format", "{{.Names}}").Output()
	if err != nil {
		return c.engineDown(err)
	}
	var others []string
	for _, n := range strings.Fields(string(out)) {
		if n != m.name {
			others = append(others, n)
		}
	}
	if len(others) > 0 {
		shell.Tell(c.err, "ygg models: other containers are on the network %s, so nothing was removed: %s - let their runs end, then run this again (ygg run clean removes the leftover containers of runs that have ended)\n", s.Network, shown(strings.Join(others, " ")))
		return ExitFailed
	}
	if withWeights {
		dirs := []string{filepath.Join(s.Weights, ".cache"), filepath.Join(s.Weights, ".cache", "huggingface")}
		for _, f := range files {
			for d := path.Dir(f); d != "."; d = path.Dir(d) {
				dirs = append(dirs, filepath.Join(s.Weights, filepath.FromSlash(d)))
			}
		}
		for _, d := range dirs {
			if fi, err := os.Lstat(d); err == nil && fi.Mode()&os.ModeSymlink != 0 {
				shell.Tell(c.err, "ygg models: %s is a symlink (it may be your own Hugging Face cache, with its token), so nothing was removed; remove the link yourself, then run clean again\n", d)
				return ExitFailed
			}
		}
	}
	state, err := c.containerState(m.env, m.name)
	if err != nil {
		return c.engineDown(err)
	}
	if state == "absent" {
		shell.Tell(c.out, "container %s: not there\n", m.name)
	} else {
		if state == "running" {
			if o, err := m.podman(c, "stop", "-t", "30", m.name).CombinedOutput(); err != nil {
				shell.Tell(c.err, "ygg models: stopping %s failed: %v: %s\n", m.name, err, shown(strings.TrimSpace(string(o))))
				return ExitFailed
			}
		}
		if o, err := m.podman(c, "rm", "-f", m.name).CombinedOutput(); err != nil {
			shell.Tell(c.err, "ygg models: removing %s failed: %v: %s\n", m.name, err, shown(strings.TrimSpace(string(o))))
			return ExitFailed
		}
		shell.Tell(c.out, "container %s: removed\n", m.name)
	}
	for _, r := range []struct{ kind, name string }{{"network", s.Network}, {"image", tag}} {
		err := m.podman(c, r.kind, "exists", r.name).Run()
		switch {
		case exitCode(err) == 1:
			shell.Tell(c.out, "%s %s: not there\n", r.kind, r.name)
			continue
		case err != nil:
			return c.engineDown(err)
		}
		if o, err := m.podman(c, r.kind, "rm", r.name).CombinedOutput(); err != nil {
			shell.Tell(c.err, "ygg models: removing the %s %s failed: %v: %s\n", r.kind, r.name, err, shown(strings.TrimSpace(string(o))))
			return ExitFailed
		}
		shell.Tell(c.out, "%s %s: removed\n", r.kind, r.name)
	}
	if withState {
		n := 0
		for _, f := range []string{"preset.ini", "allowed", "preset.ini.tmp", "allowed.tmp"} {
			switch err := os.Remove(filepath.Join(s.State, f)); {
			case err == nil:
				n++
			case !errors.Is(err, os.ErrNotExist):
				shell.Tell(c.err, "ygg models: removing %s failed: %v\n", filepath.Join(s.State, f), err)
				return ExitFailed
			}
		}
		shell.Tell(c.out, "state: removed %d files from %s (the folder stays)\n", n, s.State)
	}
	if withWeights {
		return c.cleanWeights(s.Weights, files)
	}
	return ExitDone
}

// cleanWeights deletes the downloaded files, and the Hugging Face download state under the weights folder.
func (c *command) cleanWeights(weights string, files []string) int {
	if len(files) == 0 {
		fmt.Fprintln(c.out, "weights: the list downloads no file; nothing deleted")
	}
	for _, f := range files {
		p := filepath.Join(weights, filepath.FromSlash(f))
		fi, err := os.Lstat(p)
		switch {
		case errors.Is(err, os.ErrNotExist):
			shell.Tell(c.out, "weights: %s: not there\n", f)
		case err != nil:
			shell.Tell(c.err, "ygg models: %v\n", err)
			return ExitFailed
		case fi.IsDir():
			shell.Tell(c.out, "weights: %s is a folder; left as it is\n", p)
		default:
			if err := os.Remove(p); err != nil {
				shell.Tell(c.err, "ygg models: %v\n", err)
				return ExitFailed
			}
			shell.Tell(c.out, "deleted %s\n", p)
		}
	}
	hf := filepath.Join(weights, ".cache", "huggingface")
	if fi, err := os.Lstat(hf); err == nil && fi.IsDir() {
		if err := os.RemoveAll(hf); err != nil {
			shell.Tell(c.err, "ygg models: %v\n", err)
			return ExitFailed
		}
		shell.Tell(c.out, "deleted %s (hf download's state)\n", hf)
	}
	return ExitDone
}
