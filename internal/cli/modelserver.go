package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/odin/internal/engineenv"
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
