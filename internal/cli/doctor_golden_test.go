package cli

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateDoctorGolden = flag.Bool("update-doctor-golden", false, "rewrite testdata/golden/doctor-output.txt")

// ygg doctor's text is the same before and after the adapters answer for themselves (agent-adapters spec §4.2): a
// config with a claude-code role, an opencode role, which no endpoint serves yet, and a scripted role,
// with ANTHROPIC_API_KEY and CLAUDE_CODE_OAUTH_TOKEN set, prints the golden file byte for byte (the folders of the test are named {PROJECT}, {TMP} and
// {STATE}, and the host engine's own error text is {ENGINE}).
// serial: it sets the process environment.
func TestDoctorOutputIsUnchanged(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "dummy-not-a-key")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "dummy-not-a-token")
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	dir, config := projectWith(t, "script.yaml", "", false)
	script := filepath.Join(toyRealm(t), "script.yaml")
	text := claudeEndpoint +
		"  openrouter: { models: { made-up: { as: made-up/model, context: 32768, output: 4096, price: { input: 1, output: 2 } } } }\n" +
		"sandbox:\n  engine: unix:///run/ygg-golden.sock\n" +
		"roles:\n  reviewer: { agent: claude-code, model: opus }\n" +
		"  planner: { agent: opencode, model: made-up }\n" +
		"  implementer: { agent: scripted, model: none, options: { script: " + script + " } }\n" +
		"budget:\n  per_run: { tokens: 100000, turns: 100, usd: 5 }\n  per_day: { tokens: 200000, turns: 200, usd: 10 }\n"
	if err := os.WriteFile(config, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	_, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
	out = strings.ReplaceAll(out, dir, "{PROJECT}")
	out = strings.ReplaceAll(out, filepath.Dir(config), "{TMP}")
	out = strings.ReplaceAll(out, state, "{STATE}")
	// The engine line holds what this host's podman says about a socket that is not there, which is the host's text.
	lines := strings.Split(out, "\n")
	kept := lines[:0]
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "ERROR engine: "):
			kept = append(kept, "ERROR engine: {ENGINE}")
		case strings.HasPrefix(l, "SKIP  endpoints.") || strings.HasPrefix(l, "ERROR ") || strings.HasPrefix(l, "WARN  ") || strings.HasPrefix(l, "OK    ") || l == "":
			kept = append(kept, l)
		}
	}
	out = strings.Join(kept, "\n")
	path := filepath.Join("testdata", "golden", "doctor-output.txt")
	if *updateDoctorGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if out != string(want) {
		t.Errorf("ygg doctor output changed:\n--- got\n%s--- want\n%s", out, want)
	}
}
