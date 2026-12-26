package cli

import (
	"bufio"
	_ "embed" // the example list
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/shell"
)

//go:embed models.example.yaml
var exampleModels string

// templateFile is the fixed chat template ygg models template saves, as the model server sees it.
const templateFile = "/models/chat-template.jinja"

// setupOpts are the flags of ygg models setup. yes is read by the GPU repair.
type setupOpts struct {
	weights, state, price, model string
	yes                          bool
}

var (
	setupPath  = regexp.MustCompile(`^/[A-Za-z0-9._/@+-]*$`)
	plainPrice = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
)

// setupRefuse prints why setup refuses and exits 2: nothing was changed.
func (c *command) setupRefuse(format string, a ...any) int {
	fmt.Fprintf(c.err, "ygg models: %s; nothing was changed\n", fmt.Sprintf(format, a...))
	return ExitRefused
}

// quiet runs f with the standard output thrown away: setup prints its own lines.
func (c *command) quiet(f func() int) int {
	out := c.out
	c.out = io.Discard
	defer func() { c.out = out }()
	return f()
}

// newList is the example with the folders and the price set, and the line that says where it came from.
func newList(weights, state string, price []string) string {
	var b strings.Builder
	b.WriteString("# Written by ygg models setup from Odin's example list.\n")
	for _, line := range strings.SplitAfter(exampleModels, "\n") {
		switch {
		case strings.HasPrefix(line, "  weights: "):
			line = "  weights: " + weights + "\n"
		case strings.HasPrefix(line, "  state: "):
			line = "  state: " + state + "\n"
		case strings.HasPrefix(line, "    price: "):
			p := "{input: " + price[0] + ", output: " + price[1]
			if len(price) == 3 {
				p += ", cache_read: " + price[2]
			}
			line = "    price: " + p + "}\n"
		}
		b.WriteString(line)
	}
	return b.String()
}

// modelsSetupRun is ygg models setup: it refuses first, then does each step that is not yet done.
func (c *command) modelsSetupRun(listFlag, folderFlag string, o setupOpts) int {
	m, err := c.modelsPaths(listFlag, folderFlag)
	if err != nil {
		return c.setupRefuse("%v", err)
	}
	for _, kv := range [][2]string{{"--weights", o.weights}, {"--state", o.state}} {
		if kv[1] != "" && (!setupPath.MatchString(kv[1]) || filepath.Clean(kv[1]) != kv[1] || kv[1] == "/") {
			return c.setupRefuse("%s %q is not an absolute path of letters, digits and . _ / @ + -", kv[0], kv[1])
		}
	}
	data, err := os.ReadFile(m.listPath) //nolint:gosec // the list the operator names
	fresh := errors.Is(err, os.ErrNotExist)
	switch {
	case fresh:
		var price []string
		if o.price != "" {
			price = strings.Split(o.price, ":")
		}
		ok := len(price) == 2 || len(price) == 3
		for _, p := range price {
			ok = ok && plainPrice.MatchString(p)
		}
		if o.price == "" {
			return c.setupRefuse("%s does not exist and --price is not given; give the price per million tokens: --price <in:out[:cache_read]>", m.listPath)
		}
		if !ok {
			return c.setupRefuse("--price %q is not <number>:<number>[:<number>] of plain decimals", o.price)
		}
		weights, state := o.weights, o.state
		if weights == "" {
			weights = filepath.Join(m.folder, "models", "weights")
		}
		if state == "" {
			state = filepath.Join(m.folder, "models", "state")
		}
		for _, kv := range [][2]string{{"weights", weights}, {"state", state}} {
			if !setupPath.MatchString(kv[1]) || filepath.Clean(kv[1]) != kv[1] {
				return c.setupRefuse("the %s folder %q is not an absolute path of letters, digits and . _ / @ + -; pass --%s", kv[0], kv[1], kv[0])
			}
		}
		data = []byte(newList(weights, state, price))
	case err != nil:
		return c.setupRefuse("%v", err)
	}
	if err := m.parse(data); err != nil {
		return c.setupRefuse("%v", err)
	}
	if len(m.list.Models) == 0 {
		return c.setupRefuse("%s has no model", m.listPath)
	}
	names := make([]string, 0, len(m.list.Models))
	for n := range m.list.Models {
		names = append(names, n)
	}
	slices.Sort(names)
	name := o.model
	if name == "" {
		name = names[0]
	}
	mod, ok := m.list.Models[name]
	if !ok {
		return c.setupRefuse("the model %q is not in %s (it has: %s)", name, m.listPath, strings.Join(names, ", "))
	}
	s := m.list.Server
	var missing []string
	for _, f := range downloadFiles(m) {
		if !downloadPath.MatchString(f) {
			return c.setupRefuse("the download path %q is not a plain path under the weights folder", f)
		}
		if !isFile(filepath.Join(s.Weights, filepath.FromSlash(f))) {
			missing = append(missing, f)
		}
	}
	tool := ""
	if len(missing) > 0 {
		for _, t := range []string{"hf", "uvx"} {
			if _, err := exec.LookPath(t); err == nil {
				tool = t
				break
			}
		}
		if tool == "" {
			return c.setupRefuse("the files %s are to be downloaded, and neither hf nor uvx is on PATH; install one (uv: https://docs.astral.sh/uv/; hf: pip install -U huggingface_hub)", strings.Join(missing, ", "))
		}
	}
	tplArg := mod.Args["chat-template-file"]
	tplFile := ""
	if rel, under := strings.CutPrefix(tplArg, "/models/"); under {
		if !downloadPath.MatchString(rel) {
			return c.setupRefuse("chat-template-file %q is not a plain path under /models", tplArg)
		}
		tplFile = filepath.Join(s.Weights, filepath.FromSlash(rel))
		if tplArg != templateFile && !isFile(tplFile) && !slices.Contains(missing, rel) {
			return c.setupRefuse("chat-template-file %q is not in the weights folder %s; put it there, or take the line out of %s", tplArg, s.Weights, m.listPath)
		}
	}
	mustMake := tplArg == templateFile && !isFile(tplFile)
	if mustMake {
		if env, err := engineenv.Env(os.Environ(), m.engine, m.folder); err == nil {
			out, err := engineenv.Command(c.ctx, env, "podman", "ps", "-a", "--filter", "network="+s.Network, "--format", "{{.Names}}").Output()
			if err == nil {
				for _, n := range strings.Fields(string(out)) {
					if n != m.name {
						return c.setupRefuse("the container %s is on the network %s: the chat template is made with the server alone on it; let its run end first", n, s.Network)
					}
				}
			}
		}
	}
	tag, err := sandbox.ModelsImageFor("")
	if err != nil {
		return c.setupRefuse("%v", err)
	}

	// 1. The GPU.
	if !c.engineEnv(m) {
		return ExitRefused
	}
	if code := c.setupGPU(m, o.yes); code != ExitDone {
		return code
	}

	// 2. The list.
	if fresh {
		if err := writeNewList(m.listPath, data, s.Weights, s.State); err != nil {
			fmt.Fprintf(c.err, "ygg models: writing %s failed: %v\n", m.listPath, err)
			return ExitFailed
		}
		fmt.Fprintf(c.out, "model list: written %s (weights %s, state %s)\n", m.listPath, s.Weights, s.State)
	} else {
		fmt.Fprintf(c.out, "model list: already in place (%s)\n", m.listPath)
		if o.weights != "" || o.state != "" || o.price != "" {
			fmt.Fprintf(c.out, "ygg models: %s exists: --weights, --state and --price count only for a new list, so it is used as is\n", m.listPath)
		}
	}

	// 3. The downloads.
	if code := c.setupDownloads(m, missing, tool); code != ExitDone {
		return code
	}

	// 4. The image.
	switch err := m.podman(c, "image", "exists", tag).Run(); {
	case err == nil:
		fmt.Fprintf(c.out, "image: already in place (%s)\n", tag)
	case exitCode(err) == 1:
		if c.quiet(func() int { return c.modelsBuild([]string{"--config", m.config}) }) != ExitDone {
			return ExitFailed
		}
		fmt.Fprintf(c.out, "image: built %s\n", tag)
	default:
		return c.engineDown(err)
	}

	// 5. The server.
	state, err := c.containerState(m.env, m.name)
	if err != nil {
		return c.engineDown(err)
	}
	if state == "running" {
		fmt.Fprintf(c.out, "server: already running on %s\n", m.url)
	} else {
		full := m.list.Models[name]
		if mustMake {
			m.list.Models[name] = withoutArg(full, "chat-template-file")
		}
		code := c.quiet(func() int { return c.modelsStart(m) })
		m.list.Models[name] = full
		if code != ExitDone {
			return code
		}
		if mustMake {
			fmt.Fprintf(c.out, "server: started on %s, without the chat template for now\n", m.url)
		} else {
			fmt.Fprintf(c.out, "server: started on %s\n", m.url)
		}
	}

	// 6. The model.
	if code := c.setupLoad(m, name, true); code != ExitDone {
		return code
	}

	// 7. The template.
	switch {
	case mustMake:
		if code := c.quiet(func() int { return c.modelsTemplate(m, name) }); code != ExitDone {
			return code
		}
		if !isFile(tplFile) {
			fmt.Fprintf(c.err, "ygg models: the server's template needs no fix, so %s was not saved; save the template there, or take the chat-template-file line out of %s\n", tplFile, m.listPath)
			return ExitFailed
		}
		fmt.Fprintf(c.out, "template: saved %s\n", tplFile)
		if code := c.quiet(func() int { return c.modelsStop(m) }); code != ExitDone {
			return code
		}
		if code := c.quiet(func() int { return c.modelsStart(m) }); code != ExitDone {
			return code
		}
		fmt.Fprintf(c.out, "server: started again on %s, with the chat template\n", m.url)
		return c.setupLoad(m, name, false)
	case tplArg == templateFile:
		fmt.Fprintf(c.out, "template: already in place (%s)\n", tplFile)
	default:
		fmt.Fprintf(c.out, "template: none in the list for %s\n", name)
	}
	return ExitDone
}

// setupGPU is step 1: the GPU check, and, after a printed command and a yes, the repair of the CDI spec.
func (c *command) setupGPU(m *modelsCtx, yes bool) int {
	res := c.gpuCheck(m.env)
	switch res.Problem {
	case "":
		fmt.Fprintf(c.out, "gpu: already in place (%s)\n", res.Line)
		return ExitDone
	case "engine":
		return c.engineDown(errors.New(res.Line))
	case "toolkit":
		fmt.Fprintln(c.out, "gpu: missing: toolkit")
		fmt.Fprintln(c.out, "fix: install the NVIDIA container toolkit 1.20.1 or later with your package manager (https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html), then run: ygg models setup")
		return ExitStopped
	case "spec", "stale spec":
	default:
		fmt.Fprintln(c.err, res.Output)
		fmt.Fprintf(c.err, "ygg models: the CUDA container failed: %s\n", res.Line)
		fmt.Fprintln(c.err, "ygg models: the GPU is not ready for the engine")
		return ExitFailed
	}
	spec := res.Spec
	if spec == "" {
		spec = "/etc/cdi/nvidia.yaml"
	}
	ctk := c.host.nvidiaCtkName()
	generate := []string{ctk, "cdi", "generate", "--output=" + spec}
	manual := func(head string) int {
		fmt.Fprintf(c.err, "ygg models: %s\n  %s\n", head, shell.Line(generate...))
		return ExitFailed
	}
	fmt.Fprintf(c.out, "ygg models: the GPU's CDI spec is missing (%s); this runs, as root:\n  %s\n", res.Problem, shell.Line(append([]string{"sudo"}, generate...)...))
	if !yes {
		if !isTerminal(c.in) {
			return manual("nothing was run; run this as root, then run ygg models setup again:")
		}
		fmt.Fprint(c.out, "Run it? [y/N] ")
		line, _ := bufio.NewReader(c.in).ReadString('\n')
		if !isYes(strings.TrimSpace(line)) {
			return manual("nothing was run; run this as root, then run ygg models setup again:")
		}
	}
	sudo, err := exec.LookPath(c.host.sudoName())
	if err != nil {
		return manual("could not generate the spec; run this as root, then run ygg models setup again:")
	}
	cmd := exec.CommandContext(c.ctx, sudo, generate...) //nolint:gosec // the command was printed and confirmed
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, c.err, c.err
	if os.Stdin == c.in {
		cmd.Stdin = os.Stdin // sudo may ask for a password
	}
	if err := cmd.Run(); err != nil {
		return manual("could not generate the spec; run this as root, then run ygg models setup again:")
	}
	again := c.gpuCheck(m.env)
	if again.Problem != "" {
		fmt.Fprintf(c.err, "ygg models: the GPU is still not ready after the repair (%s)\n", again.Problem)
		if again.Line != "" {
			fmt.Fprintln(c.err, again.Line)
		}
		return ExitFailed
	}
	fmt.Fprintf(c.out, "gpu: set up (%s)\n", again.Line)
	return ExitDone
}

// isTerminal is whether in is a terminal: a file that the system says is one, or a reader that says so with
// IsTerminal. /dev/null, the standard input of a detached ygg, is a character device and no terminal.
func isTerminal(in io.Reader) bool {
	if t, ok := in.(interface{ IsTerminal() bool }); ok {
		return t.IsTerminal()
	}
	f, ok := in.(*os.File)
	return ok && fileIsTerminal(f)
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// withoutArg is the model with one args key taken out; the list's own map stays as it is.
func withoutArg(m schema.LocalModelConfig, key string) schema.LocalModelConfig {
	args := make(map[string]string, len(m.Args))
	for k, v := range m.Args {
		if k != key {
			args[k] = v
		}
	}
	m.Args = args
	return m
}

// writeNewList makes the two folders and writes the list through a temporary file.
func writeNewList(list string, data []byte, folders ...string) error {
	for _, d := range append([]string{filepath.Dir(list)}, folders...) {
		if err := os.MkdirAll(d, 0o755); err != nil { //nolint:gosec // the model server reads them
			return err
		}
	}
	f, err := os.CreateTemp(filepath.Dir(list), ".models-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o644) //nolint:gosec // the operator's own list
	}
	if err == nil {
		err = os.Rename(tmp, list)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// setupDownloads fetches each missing file with hf, or with uvx running hf, and checks that it is there.
func (c *command) setupDownloads(m *modelsCtx, missing []string, tool string) int {
	files := downloadFiles(m)
	if len(files) == 0 {
		fmt.Fprintln(c.out, "download: none in the list")
		return ExitDone
	}
	weights := m.list.Server.Weights
	for _, f := range files {
		if !slices.Contains(missing, f) {
			fmt.Fprintf(c.out, "download: %s: already in place\n", f)
			continue
		}
		var repo, rev string
		for _, n := range sortedModelNames(m.list) {
			if d := m.list.Models[n].Download; d != nil && slices.Contains(d.Files, f) {
				repo, rev = d.Repo, d.Revision
				break
			}
		}
		if rev == "" {
			rev = "main"
		}
		args := []string{"hf", "download", repo, f, "--revision", rev, "--local-dir", weights}
		if tool == "uvx" {
			args = append([]string{"uvx", "--from", "huggingface_hub"}, args...)
		}
		if err := os.MkdirAll(weights, 0o755); err != nil { //nolint:gosec // the model server reads it
			fmt.Fprintf(c.err, "ygg models: %v\n", err)
			return ExitFailed
		}
		cmd := exec.CommandContext(c.ctx, args[0], args[1:]...) //nolint:gosec // the arguments were checked by the list's schema
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(c.err, "ygg models: download of %s failed: %v: %s\n", f, err, shown(strings.TrimSpace(string(out))))
			return ExitFailed
		}
		if !isFile(filepath.Join(weights, filepath.FromSlash(f))) {
			fmt.Fprintf(c.err, "ygg models: the download of %s finished, but the file is not in %s\n", f, weights)
			return ExitFailed
		}
		fmt.Fprintf(c.out, "download: %s: done\n", f)
	}
	return ExitDone
}

func sortedModelNames(l *schema.ModelList) []string {
	names := make([]string, 0, len(l.Models))
	for n := range l.Models {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// setupLoad loads the model and, when say is set, prints whether it was loaded already.
func (c *command) setupLoad(m *modelsCtx, name string, say bool) int {
	if ok, code := c.modelsRunning(m); !ok {
		return code
	}
	e, ok := c.findModel(m, name)
	if !ok {
		return ExitFailed
	}
	if e.Value == "loaded" {
		if say {
			fmt.Fprintf(c.out, "load: %s: already loaded\n", name)
		}
		return ExitDone
	}
	if code := c.quiet(func() int { return c.modelsLoad(m, name) }); code != ExitDone {
		return code
	}
	if say {
		fmt.Fprintf(c.out, "load: %s: loaded\n", name)
	}
	return ExitDone
}
