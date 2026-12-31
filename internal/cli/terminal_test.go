package cli

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// devNull is the standard input of a detached ygg: a character device, and no terminal.
func devNull(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestOnlyATerminalIsATerminal(t *testing.T) {
	t.Parallel()
	if isTerminal(devNull(t)) {
		t.Errorf("isTerminal(%s) = true", os.DevNull)
	}
	file, err := os.Create(filepath.Join(t.TempDir(), "input"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if isTerminal(file) {
		t.Error("isTerminal(a regular file) = true")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.Close(), w.Close() })
	if isTerminal(r) {
		t.Error("isTerminal(a pipe) = true")
	}
	if isTerminal(strings.NewReader("")) {
		t.Error("isTerminal(a reader that is no file) = true")
	}
}

func TestAPseudoTerminalIsATerminal(t *testing.T) {
	t.Parallel()
	if !isTerminal(openTerminal(t)) {
		t.Error("isTerminal(a pseudo-terminal) = false")
	}
}

// serial: puts a stand-in for the engine's client on PATH.
func TestADetachedRunIsToldToUnlockTheSecretTool(t *testing.T) {
	engineWithImages(t)
	dir, config := project(t, "script.yaml", "")
	tool := filepath.Join(t.TempDir(), "secret-tool.sh")
	if err := os.WriteFile(tool, []byte("exit 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	planner := regexp.MustCompile(`(?m)^  planner:.*$`)
	body := planner.ReplaceAllString(read(t, config), "  planner: { agent: claude-code, model: sonnet }") +
		"sandbox:\n  engine: unix:///nonexistent/podman.sock\nendpoints:\n  claude:\n    credential:\n      command: [sh, " + tool + "]\n"
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	c := &command{ctx: context.Background(), in: devNull(t), out: &out, err: &out,
		environ: func() []string { return []string{"PATH=/usr/bin:/bin"} }}
	defer c.closeCredentials()
	code := c.runGroup([]string{"start", "--disposable-clone", "--project", dir, "--config", config, "--graph", sandboxToy(t)})
	want := "endpoints.claude.credential: the command sh failed: exit status 1; with no terminal, unlock the secret tool first"
	if code != ExitRefused || !strings.Contains(out.String(), want) {
		t.Errorf("exit %d, %q; want %d and %q", code, out.String(), ExitRefused, want)
	}
}
