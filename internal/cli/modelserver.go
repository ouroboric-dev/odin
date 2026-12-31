package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/shell"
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

// checkModelServer is the models section of ygg doctor. It returns why the section cannot run (there is no
// model list at the default place, or no sandbox engine), or "" when it ran. It starts, stops and loads nothing.
func (c *command) checkModelServer(configPath string, read configReader, report func(level, what, msg string)) (why string) {
	work, engine, listPath, why := sectionConfig(configPath, read)
	if why != "" {
		return why
	}
	listData, err := os.ReadFile(listPath) //nolint:gosec // the operator's own model list
	if err != nil {
		report("ERROR", "models", err.Error())
		return ""
	}
	list, err := schema.ParseModels(listPath, listData)
	if err != nil {
		report("ERROR", "models", err.Error())
		return ""
	}
	env, err := engineenv.Env(os.Environ(), engine, work)
	if err != nil {
		report("ERROR", "models", fmt.Sprintf("the engine %s does not answer: %v", engine, err))
		return ""
	}
	state, err := c.containerState(env, list.Server.Name)
	if err != nil {
		report("ERROR", "models", fmt.Sprintf("the engine %s does not answer: %v", engine, err))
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
		report("fix", "", "wait for it to load, then run ygg doctor --models (its log: "+shell.Line("podman", "logs", list.Server.Name)+")")
		return ""
	}
	loaded := loadedModel(entries)
	if loaded == "none" {
		var names []string
		for name := range list.Models {
			names = append(names, name)
		}
		slices.Sort(names)
		pick := ""
		if len(names) > 0 {
			pick = names[0]
		}
		report("ERROR", "models", "running on "+url+", loaded: none")
		report("fix", "", shell.Line("ygg", "models", "load", pick))
		return ""
	}
	report("OK", "models", "running on "+url+", loaded: "+loaded)
	return ""
}
