package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	"go.yaml.in/yaml/v3"
)

// modelEntry is one model of the server's GET /models answer.
type modelEntry struct {
	ID       string
	Value    string // loaded, loading or unloaded
	Failed   bool
	ExitCode int
}

// serverWait is how long the model server has to answer GET /models.
const serverWait = 3 * time.Second

// containerState is whether the container name is absent, running or stopped. It matches the exact name.
func (c *command) containerState(env []string, name string) (string, error) {
	ctx, cancel := context.WithTimeout(c.ctx, hostAnswerWait)
	defer cancel()
	out, err := engineenv.Command(ctx, env, "podman", "ps", "-a", "--format", "{{.Names}}").Output()
	if err != nil {
		return "", err
	}
	if !slices.Contains(strings.Split(string(out), "\n"), name) {
		return "absent", nil
	}
	out, err = engineenv.Command(ctx, env, "podman", "inspect", "--format", "{{.State.Running}}", name).Output()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(string(out)) == "true" {
		return "running", nil
	}
	return "stopped", nil
}

// serverModels asks the server at url for its models. code is the HTTP status.
func (c *command) serverModels(url string) (entries []modelEntry, code int, err error) {
	ctx, cancel := context.WithTimeout(c.ctx, serverWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/models", nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	var doc struct {
		Data []struct {
			ID     string `json:"id"`
			Status struct {
				Value    string `json:"value"`
				Failed   bool   `json:"failed"`
				ExitCode int    `json:"exit_code"`
			} `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("GET /models: %w", err)
	}
	for _, d := range doc.Data {
		entries = append(entries, modelEntry{ID: d.ID, Value: d.Status.Value, Failed: d.Status.Failed, ExitCode: d.Status.ExitCode})
	}
	return entries, resp.StatusCode, nil
}

// loadedModel is the id of the first loaded entry, else none.
func loadedModel(entries []modelEntry) string {
	for _, e := range entries {
		if e.Value == "loaded" {
			return e.ID
		}
	}
	return "none"
}

// checkModelServer is the models section of ygg doctor. It returns why the section cannot run (the config has no
// models: entry or no sandbox engine), or "" when it ran. It starts, stops and loads nothing.
func (c *command) checkModelServer(configPath string, report func(level, what, msg string)) (why string) {
	const noModels = "no models are configured"
	work, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir)
	if err != nil {
		return err.Error()
	}
	if configPath == "" {
		configPath = filepath.Join(work, "factory.yaml")
	}
	var cfg struct {
		Sandbox struct {
			Engine string `yaml:"engine"`
		} `yaml:"sandbox"`
		Models *schema.Models `yaml:"models"`
		Roles  map[string]struct {
			Model string `yaml:"model"`
		} `yaml:"roles"`
	}
	data, err := os.ReadFile(configPath) //nolint:gosec // the config the operator names, or the work folder's
	if err != nil || yaml.Unmarshal(data, &cfg) != nil || cfg.Models == nil {
		return noModels
	}
	if cfg.Sandbox.Engine == "" {
		return "no sandbox engine is configured"
	}
	listData, err := os.ReadFile(cfg.Models.File) //nolint:gosec // the model list the config names
	if err != nil {
		report("ERROR", "models", err.Error())
		return ""
	}
	list, err := schema.ParseModels(cfg.Models.File, listData)
	if err != nil {
		report("ERROR", "models", err.Error())
		return ""
	}
	env, err := engineenv.Env(os.Environ(), cfg.Sandbox.Engine, work)
	if err != nil {
		report("ERROR", "models", fmt.Sprintf("the engine %s does not answer: %v", cfg.Sandbox.Engine, err))
		return ""
	}
	state, err := c.containerState(env, list.Server.Name)
	if err != nil {
		report("ERROR", "models", fmt.Sprintf("the engine %s does not answer: %v", cfg.Sandbox.Engine, err))
		return ""
	}
	if state != "running" {
		report("ERROR", "models", "not running")
		report("fix", "", "ygg models start")
		return ""
	}
	url := list.HostURL()
	entries, code, err := c.serverModels(url)
	if err != nil || code != http.StatusOK {
		report("ERROR", "models", "running on "+url+", but the server does not answer yet")
		report("fix", "", "wait for it to load, then run ygg doctor --models (its log: podman logs "+list.Server.Name+")")
		return ""
	}
	loaded := loadedModel(entries)
	if loaded == "none" {
		var local []string
		for _, r := range cfg.Roles {
			if name, ok := schema.LocalModel(r.Model); ok {
				local = append(local, name)
			}
		}
		var names []string
		for name := range list.Models {
			names = append(names, name)
		}
		slices.Sort(local)
		slices.Sort(names)
		pick := ""
		switch {
		case len(local) > 0:
			pick = local[0]
		case len(names) > 0:
			pick = names[0]
		}
		report("ERROR", "models", "running on "+url+", loaded: none")
		report("fix", "", "ygg models load "+pick)
		return ""
	}
	report("OK", "models", "running on "+url+", loaded: "+loaded)
	return ""
}
