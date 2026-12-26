package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ouroboric-dev/odin/internal/shell"
)

// loadWait is how long ygg models load waits for the model, in seconds, unless YGG_MODELS_TIMEOUT says.
const loadWait = 300

// loadPoll is the pause between two asks of the server while a model loads.
var loadPoll = time.Second

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

const (
	refusingLine = `{{- raise_exception('System message must be at the beginning.') }}`
	systemTurn   = `{{- '<|im_start|>system\n' + content + '<|im_end|>\n' }}`
)

// modelsRunning checks that the container runs; it prints why not and returns false.
func (c *command) modelsRunning(m *modelsCtx) (ok bool, code int) {
	if !c.engineEnv(m) {
		return false, ExitRefused
	}
	state, err := c.containerState(m.env, m.name)
	if err != nil {
		return false, c.engineDown(err)
	}
	if state != "running" {
		fmt.Fprintln(c.err, "ygg models: the model server is not running; start it: ygg models start")
		return false, ExitFailed
	}
	return true, ExitDone
}

// findModel asks GET /models for the entry of name; it prints why it has none and returns false.
func (c *command) findModel(m *modelsCtx, name string) (modelEntry, bool) {
	entries, code, err := c.serverModels(m.url)
	if err != nil {
		fmt.Fprintf(c.err, "ygg models: model %s: GET /models failed at %s: %v (start the server: ygg models start)\n", name, m.url, err)
		return modelEntry{}, false
	}
	if code != http.StatusOK {
		fmt.Fprintf(c.err, "ygg models: model %s: GET /models answered %d at %s (start the server: ygg models start)\n", name, code, m.url)
		return modelEntry{}, false
	}
	for _, e := range entries {
		if e.ID == name {
			return e, true
		}
	}
	fmt.Fprintf(c.err, "ygg models: model %s: the model server does not list it\n", name)
	return modelEntry{}, false
}

func (c *command) modelsLoad(m *modelsCtx, name string) int {
	timeout := loadWait
	if v := os.Getenv("YGG_MODELS_TIMEOUT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 86400 {
			fmt.Fprintf(c.err, "ygg models: YGG_MODELS_TIMEOUT is %q; use a number of seconds, 1 or more\n", v)
			return ExitRefused
		}
		timeout = n
	}
	if ok, code := c.modelsRunning(m); !ok {
		return code
	}
	e, ok := c.findModel(m, name)
	if !ok {
		return ExitFailed
	}
	if e.Value == "loaded" {
		fmt.Fprintf(c.out, "loaded %s\n", name)
		return ExitDone
	}
	if !c.postLoad(m, name) {
		return ExitFailed
	}
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		e, ok := c.findModel(m, name)
		if !ok {
			return ExitFailed
		}
		switch {
		case e.Value == "loaded":
			fmt.Fprintf(c.out, "loaded %s\n", name)
			return ExitDone
		case e.Failed:
			fmt.Fprintf(c.err, "ygg models: model %s: the load failed, exit_code %d\n", name, e.ExitCode)
			return ExitFailed
		case !time.Now().Before(deadline):
			fmt.Fprintf(c.err, "ygg models: model %s: not loaded within %ds (status %s, wanted loaded)\n", name, timeout, shown(e.Value))
			return ExitFailed
		}
		select {
		case <-c.ctx.Done():
			return ExitFailed
		case <-time.After(loadPoll):
		}
	}
}

// postLoad asks the server to load the model; it prints why not and returns false.
func (c *command) postLoad(m *modelsCtx, name string) bool {
	payload, _ := json.Marshal(map[string]string{"model": name})
	ctx, cancel := context.WithTimeout(c.ctx, engineStepWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url+"/models/load", bytes.NewReader(payload))
	if err != nil {
		fmt.Fprintf(c.err, "ygg models: model %s: %v\n", name, err)
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintf(c.err, "ygg models: model %s: the load request failed: %v\n", name, err)
		return false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	text := strings.TrimSpace(string(body))
	switch {
	case resp.StatusCode == http.StatusOK:
		return true
	case resp.StatusCode == http.StatusBadRequest && strings.Contains(text, "model is already running"):
		return true
	}
	fmt.Fprintf(c.err, "ygg models: model %s: the load request answered %d: %s\n", name, resp.StatusCode, shown(text))
	return false
}

func (c *command) modelsTemplate(m *modelsCtx, name string) int {
	if !modelName.MatchString(name) {
		fmt.Fprintf(c.err, "ygg models template: %q is not a model name (letters, digits, . _ -)\n", name)
		return ExitRefused
	}
	if ok, code := c.modelsRunning(m); !ok {
		return code
	}
	weights := m.list.Server.Weights
	if fi, err := os.Stat(weights); err != nil || !fi.IsDir() {
		fmt.Fprintf(c.err, "ygg models: the weights folder %s does not exist (weights in %s); put the model files there\n", weights, m.listPath)
		return ExitFailed
	}
	e, ok := c.findModel(m, name)
	if !ok {
		return ExitFailed
	}
	if e.Value != "loaded" {
		fmt.Fprintf(c.err, "ygg models: model %s is not loaded (status %s); load it first: %s\n", name, shown(e.Value), shell.Line("ygg", "models", "load", name))
		return ExitFailed
	}
	tpl, err := c.serverTemplate(m, name)
	if err != nil {
		fmt.Fprintf(c.err, "ygg models: model %s: %v\n", name, err)
		return ExitFailed
	}
	switch n := strings.Count(tpl, refusingLine); {
	case n == 0 && strings.Contains(tpl, systemTurn):
		fmt.Fprintf(c.out, "model %s: the fix is already in place (the server's template has the system turn); nothing saved\n", name)
		return ExitDone
	case n != 1:
		fmt.Fprintln(c.err, "ygg models: did not find the line that refuses later system messages in the chat template exactly once; check the template by hand")
		return ExitFailed
	}
	fixed := strings.Replace(tpl, refusingLine, systemTurn, 1)
	target := filepath.Join(weights, "chat-template.jinja")
	if err := writeAtomic(weights, target, []byte(fixed)); err != nil {
		fmt.Fprintf(c.err, "ygg models: saving %s failed: %v\n", target, err)
		return ExitFailed
	}
	fmt.Fprintf(c.out, "saved %s; the list's chat-template-file: /models/chat-template.jinja uses it from the next start:\n  ygg models stop && ygg models start\n", target)
	return ExitDone
}

// serverTemplate reads the chat template of the loaded model from GET /props.
func (c *command) serverTemplate(m *modelsCtx, name string) (string, error) {
	ctx, cancel := context.WithTimeout(c.ctx, engineStepWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.url+"/props?model="+url.QueryEscape(name), nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("GET /props failed at %s: %w", m.url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET /props answered %d at %s", resp.StatusCode, m.url)
	}
	var doc struct {
		ChatTemplate string `json:"chat_template"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&doc); err != nil {
		return "", fmt.Errorf("GET /props: %w", err)
	}
	return doc.ChatTemplate, nil
}

// writeAtomic writes data to a temporary file in dir and renames it to target.
func writeAtomic(dir, target string, data []byte) error {
	f, err := os.CreateTemp(dir, ".chat-template-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o644) //nolint:gosec // the model server reads it
	}
	if err == nil {
		err = os.Rename(tmp, target)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
