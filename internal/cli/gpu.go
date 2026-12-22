package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ouroboric-dev/odin/internal/engineenv"
	"go.yaml.in/yaml/v3"
)

// cudaImage is the CUDA image the GPU check runs, pinned by digest.
const cudaImage = "docker.io/nvidia/cuda@sha256:59436e8ac61921052d8f420be8b8cb8b117f1d7cc643397a289e37aaa0b83ea1"

// toolkitMin is the oldest NVIDIA container toolkit the factory accepts.
var toolkitMin = [3]int{1, 20, 1}

// cudaRunWait is how long the CUDA container has to finish, with a pull of the image.
const cudaRunWait = 15 * time.Minute

var versionRE = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// gpuResult is what gpuCheck found. Problem is "" when the GPU is ready, else engine, toolkit, spec, stale spec or
// container. Line is the engine's error, or the last output line of the container (with ", " made a space when it
// succeeded). Output is the last 20 lines of a failed container.
type gpuResult struct {
	Problem string
	Line    string
	Output  string
	Spec    string // the spec the check found; "" when it found none
}

// gpuCheck checks, in order and stopping at the first problem, that the engine answers, the NVIDIA container
// toolkit is 1.20.1 or later, a CDI spec exists with no stale host path, and the pinned CUDA image sees a GPU. It
// prints nothing, runs no sudo and writes nothing.
func (c *command) gpuCheck(env []string) gpuResult {
	ctx, cancel := context.WithTimeout(c.ctx, hostAnswerWait)
	defer cancel()
	if _, err := engineenv.Command(ctx, env, "podman", "info").Output(); err != nil {
		return gpuResult{Problem: "engine", Line: err.Error()}
	}
	out, err := engineenv.Command(ctx, env, c.host.nvidiaCtkName(), "--version").Output()
	if err != nil || !toolkitOK(string(out)) {
		return gpuResult{Problem: "toolkit"}
	}
	spec := ""
	for _, dir := range c.host.cdiFolders() {
		path := filepath.Join(dir, "nvidia.yaml")
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			spec = path
			break
		}
	}
	if spec == "" {
		return gpuResult{Problem: "spec"}
	}
	if !specFresh(spec) {
		return gpuResult{Problem: "stale spec", Spec: spec}
	}
	rctx, rcancel := context.WithTimeout(c.ctx, cudaRunWait)
	defer rcancel()
	out, err = engineenv.Command(rctx, env, "podman", "run", "--rm", "--device", "nvidia.com/gpu=all", cudaImage,
		"nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader").CombinedOutput()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if err != nil || last == "" {
		if err != nil && last == "" {
			last = err.Error()
		}
		if len(lines) > 20 {
			lines = lines[len(lines)-20:]
		}
		return gpuResult{Problem: "container", Line: last, Output: strings.Join(lines, "\n")}
	}
	return gpuResult{Line: strings.ReplaceAll(last, ", ", " ")}
}

// toolkitOK is whether the first x.y.z of the output of nvidia-ctk --version is at least toolkitMin.
func toolkitOK(out string) bool {
	m := versionRE.FindStringSubmatch(out)
	if m == nil {
		return false
	}
	for i := range toolkitMin {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return false
		}
		if n != toolkitMin[i] {
			return n > toolkitMin[i]
		}
	}
	return true
}

// specFresh is whether the CDI spec at path parses and every hostPath in it exists.
func specFresh(path string) bool {
	data, err := os.ReadFile(path) //nolint:gosec // a CDI folder's spec
	if err != nil {
		return false
	}
	var doc any
	if yaml.Unmarshal(data, &doc) != nil {
		return false
	}
	return hostPathsExist(doc)
}

func hostPathsExist(v any) bool {
	switch n := v.(type) {
	case map[string]any:
		for k, x := range n {
			if s, ok := x.(string); ok && k == "hostPath" && s != "" {
				if _, err := os.Lstat(s); err != nil {
					return false
				}
				continue
			}
			if !hostPathsExist(x) {
				return false
			}
		}
	case []any:
		for _, x := range n {
			if !hostPathsExist(x) {
				return false
			}
		}
	}
	return true
}

// gpuConfig is what the gpu section needs of the config at configPath (the work folder's factory.yaml when
// empty): the work folder and the sandbox engine. It does not look at models:. why is set when the section cannot run.
func gpuConfig(configPath string) (work, engine, why string) {
	work, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	if err != nil {
		return "", "", err.Error()
	}
	if configPath == "" {
		configPath = filepath.Join(work, "factory.yaml")
	}
	var hc hostConfig
	data, err := os.ReadFile(configPath) //nolint:gosec // the config the operator names, or the work folder's
	if err != nil || yaml.Unmarshal(data, &hc) != nil {
		return "", "", "cannot read " + configPath
	}
	if hc.Sandbox.Engine == "" {
		return "", "", "no sandbox engine is configured"
	}
	return work, hc.Sandbox.Engine, ""
}

// hasModels is whether the config at configPath (the work folder's factory.yaml when empty) has a models: entry.
// It is true when the work folder cannot be found, so that the section itself says why it cannot run.
func hasModels(configPath string) bool {
	work, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	if err != nil {
		return true
	}
	if configPath == "" {
		configPath = filepath.Join(work, "factory.yaml")
	}
	var hc hostConfig
	_, models, _ := hc.read(configPath)
	if hc.Models != nil {
		models = true
	}
	return models
}

// gpuPresent is whether a plain ygg doctor without a model list runs the gpu section: the config at configPath
// names a sandbox engine, a GPU device exists and the NVIDIA container toolkit is 1.20.1 or later.
func (c *command) gpuPresent(configPath string) bool {
	_, engine, why := gpuConfig(configPath)
	if why != "" || engine == "" {
		return false
	}
	found := false
	for _, dev := range c.host.gpuDeviceFiles() {
		if fi, err := os.Stat(dev); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	ctx, cancel := context.WithTimeout(c.ctx, hostAnswerWait)
	defer cancel()
	out, err := exec.CommandContext(ctx, c.host.nvidiaCtkName(), "--version").Output() //nolint:gosec // the toolkit's name
	return err == nil && toolkitOK(string(out))
}

// checkGPU is the gpu section of ygg doctor. It returns why the section cannot run (the config cannot be read or
// has no sandbox engine), or "" when it ran, and the code of ygg gpu check for what it found: 0 ready, 1 the CUDA
// container failed, 2 the engine does not answer, 3 not ready.
func (c *command) checkGPU(configPath string, report func(level, what, msg string)) (why string, code int) {
	work, engine, why := gpuConfig(configPath)
	if why != "" {
		return why, 0
	}
	env, err := engineenv.Env(os.Environ(), engine, work)
	if err != nil {
		report("ERROR", "gpu", fmt.Sprintf("the engine %s does not answer: %v", engine, err))
		return "", ExitRefused
	}
	res := c.gpuCheck(env)
	switch res.Problem {
	case "":
		report("OK", "gpu", res.Line)
		return "", ExitDone
	case "engine":
		report("ERROR", "gpu", fmt.Sprintf("the engine %s does not answer: %s", engine, res.Line))
		return "", ExitRefused
	case "toolkit":
		report("ERROR", "gpu toolkit", "missing: toolkit")
		report("fix", "", "install the NVIDIA container toolkit 1.20.1 or later with your package manager (https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html), then run: ygg gpu setup")
		return "", ExitStopped
	case "spec", "stale spec":
		report("ERROR", "gpu spec", "missing: "+res.Problem)
		report("fix", "", "ygg gpu setup")
		return "", ExitStopped
	}
	report("ERROR", "gpu", "the CUDA container failed: "+res.Line)
	lines := strings.Split(res.Output, "\n")
	for _, l := range lines[:len(lines)-1] {
		fmt.Fprintln(c.out, l)
	}
	report("fix", "", "after a driver update, run: ygg gpu setup")
	return "", ExitFailed
}

// sectionConfig is what the gpu and models sections share: the work folder, the sandbox engine and the bytes of
// the config at configPath (the work folder's factory.yaml when empty). why is set when the section cannot run.
func sectionConfig(configPath string) (work, engine string, data []byte, why string) {
	work, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	if err != nil {
		return "", "", nil, err.Error()
	}
	if configPath == "" {
		configPath = filepath.Join(work, "factory.yaml")
	}
	var hc hostConfig
	data, err = os.ReadFile(configPath) //nolint:gosec // the config the operator names, or the work folder's
	if err != nil || yaml.Unmarshal(data, &hc) != nil || hc.Models == nil {
		return "", "", nil, "no models are configured"
	}
	if hc.Sandbox.Engine == "" {
		return "", "", nil, "no sandbox engine is configured"
	}
	return work, hc.Sandbox.Engine, data, ""
}

// gpuOutcome prints what gpuCheck found, for ygg gpu, and returns the exit code: 0 ready, 1 the CUDA container
// failed, 2 the engine does not answer, 3 not ready.
func (c *command) gpuOutcome(engine string, res gpuResult) int {
	switch res.Problem {
	case "":
		fmt.Fprintln(c.out, "gpu: "+res.Line)
		return ExitDone
	case "toolkit":
		fmt.Fprintln(c.out, "missing: toolkit")
		fmt.Fprintln(c.out, "fix: install the NVIDIA container toolkit 1.20.1 or later with your package manager (https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html), then run: ygg gpu setup")
		return ExitStopped
	case "spec", "stale spec":
		fmt.Fprintln(c.out, "missing: "+res.Problem)
		fmt.Fprintln(c.out, "fix: ygg gpu setup")
		return ExitStopped
	case "engine":
		fmt.Fprintf(c.err, "ygg gpu: the engine %s does not answer: %s\n", engine, res.Line)
		return ExitRefused
	}
	if res.Output != "" {
		fmt.Fprintln(c.err, res.Output)
	}
	fmt.Fprintln(c.err, "ygg gpu: the CUDA container failed: "+res.Line)
	fmt.Fprintln(c.err, "fix: after a driver update, run: ygg gpu setup")
	return ExitFailed
}

// specTarget is the file ygg writes the CDI spec to: the stale spec the check found, else nvidia.yaml in the last
// CDI folder.
func specTarget(res gpuResult, cdi []string) string {
	if res.Spec != "" {
		return res.Spec
	}
	return filepath.Join(cdi[len(cdi)-1], "nvidia.yaml")
}
