package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// serial: the test sets environment variables with t.Setenv.
func TestReportRedactHidesSecrets(t *testing.T) {
	oauth, apiKey := "oauth-value-0123456789", "apikey-value-9876543210" //nolint:gosec // made-up values
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", oauth)
	t.Setenv("SOME_API_KEY", apiKey)
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	sk, bearer := "sk-or-v1-abcdefghijklmnopqrstuvwx", "Bearer abcdefghijklmnop12345678"
	planted := strings.Join([]string{oauth, apiKey, sk, bearer}, " ")
	ledgerPath := filepath.Join(run.Dir(dir, id), "ledger.jsonl")
	f, err := os.OpenFile(ledgerPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"event":"node_failed","note":"` + planted + `"}` + "\n" + `{"event":"other","note":"` + planted + `"}` + "\n")
	f.Close()
	outFile := filepath.Join(t.TempDir(), "out.log")
	var lines []string
	for i := 0; i < 100; i++ {
		lines = append(lines, "line")
	}
	lines = append(lines, planted)
	os.WriteFile(outFile, []byte(strings.Join(lines, "\n")+"\n"), 0o644)

	for _, args := range [][]string{
		{"run", "report", id, "--redact", "--output", outFile, "--project", dir, "--config", config},
		{"run", "report", "--redact", "--output", outFile, "--project", dir},
	} {
		code, out, errOut := ygg(t, args...)
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		for _, s := range []string{oauth, apiKey, sk, "abcdefghijklmnop12345678"} {
			if strings.Contains(out+errOut, s) {
				t.Errorf("%v: output holds %q", args, s)
			}
		}
		for _, want := range []string{"# ygg evidence: run " + id + "\n", "## status", "## ledger", "## run output (last 80 lines)", "[REDACTED]"} {
			if !strings.Contains(out, want) {
				t.Errorf("%v: output lacks %q", args, want)
			}
		}
		if strings.Contains(out, `"event":"other"`) {
			t.Error("an unlisted event is in the ledger section")
		}
		if strings.Contains(out, "## doctor") != (len(args) > 7) {
			t.Errorf("%v: doctor section wrong", args)
		}
	}
	if _, err := os.Stat(filepath.Join(run.Dir(dir, id), "report.md")); err == nil {
		t.Error("--redact wrote report.md")
	}
}

func TestReportRedactWithoutMatchingLedgerLines(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	os.WriteFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl"), []byte(`{"event":"other"}`+"\n"), 0o644)
	code, out, _ := ygg(t, "run", "report", id, "--redact", "--project", dir)
	if code != ExitDone || !strings.Contains(out, "(no matching ledger lines)") || strings.Contains(out, "## doctor") || strings.Contains(out, "## run output") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

func TestReportRedactRefuses(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	empty := t.TempDir()
	noLedger := t.TempDir()
	os.MkdirAll(run.Dir(noLedger, id), 0o755)
	os.WriteFile(filepath.Join(run.Dir(noLedger, id), "run.json"), []byte("{}"), 0o644)
	for name, args := range map[string][]string{
		"missing project":       {"run", "report", "--redact", "--project", filepath.Join(empty, "nope")},
		"no run":                {"run", "report", "--redact", "--project", empty},
		"no ledger":             {"run", "report", id, "--redact", "--project", noLedger},
		"no ledger newest":      {"run", "report", "--redact", "--project", noLedger},
		"commit":                {"run", "report", id, "--redact", "--commit", "--project", dir},
		"output without redact": {"run", "report", id, "--output", "x", "--project", dir},
	} {
		if code, out, _ := ygg(t, args...); code != ExitRefused || out != "" {
			t.Errorf("%s: exit %d, out %q; want 2 and no output", name, code, out)
		}
	}
}

func TestRedactOrderAndThreshold(t *testing.T) {
	t.Parallel()
	got := redact("a abcdefgh abcdefghij ghp_ZYXWVUTSRQPONMLKJIHGF short", []string{"MY_SECRET=abcdefgh", "X_TOKEN=abcdefghij", "PASSWORD=short", "PLAIN=abcdefghijk"}, nil)
	if want := "a [REDACTED] [REDACTED] [REDACTED] short"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

// made-up credentials: the last has characters that a ledger line escapes, the tracker's variable a name that does not
// look secret.
const (
	fromClaude  = "made-up-claude-by-command"
	fromRouter  = `made-up "router" <by> \command`
	fromTracker = "made-up-tracker-by-command"
	fromPlain   = "made-up-value-of-a-plain-name"
	inJSON      = `made-up \"router\" \u003cby\u003e \\command`
	inRawJSON   = `made-up \"router\" <by> \\command`
)

// printer is a credential's command that prints value and notes each of its runs in the file it returns.
func printer(t *testing.T, value, more string) (command, runs string) {
	t.Helper()
	dir := t.TempDir()
	out, tool := filepath.Join(dir, "value"), filepath.Join(dir, "secret-tool.sh")
	runs = filepath.Join(dir, "runs")
	if err := os.WriteFile(out, []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tool, []byte("echo run >> '"+runs+"'\ncat '"+out+"'\n"+more+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return "[sh, " + tool + "]", runs
}

// walked is a run that is done, over a config that names no credential yet.
func walked(t *testing.T) (dir, config, id string) {
	t.Helper()
	dir, config = project(t, "script.yaml", "mode: key-points\n")
	id, _ = walk(t, dir, config)
	return dir, config, id
}

func prepend(t *testing.T, config, extra string) {
	t.Helper()
	if err := os.WriteFile(config, []byte(extra+read(t, config)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// plant puts note into the run's ledger and returns a file of run output that holds it too.
func plant(t *testing.T, dir, id, note string) string {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(`{"event":"node_failed","note":"` + note + `"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "out.log")
	if err := os.WriteFile(output, []byte(note+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return output
}

func redactedReport(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	c := &command{ctx: context.Background(), in: strings.NewReader(""), out: &o, err: &e, environ: func() []string {
		return []string{"PATH=/usr/bin:/bin", "GH_PAT=" + fromPlain}
	}}
	defer c.closeCredentials()
	code = c.runGroup(append([]string{"report", "--redact"}, args...))
	return code, o.String(), e.String()
}

func wantHidden(t *testing.T, code int, out, errOut string, values ...string) {
	t.Helper()
	if code != ExitDone || !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	for _, v := range values {
		if strings.Contains(out+errOut, v) {
			t.Errorf("the report holds %q", v)
		}
	}
}

func TestRedactHidesACredentialFromACommand(t *testing.T) {
	t.Parallel()
	planted := strings.Join([]string{fromClaude, inJSON, inRawJSON, fromTracker, fromPlain}, " ")
	all := []string{fromClaude, inJSON, inRawJSON, fromTracker, fromPlain}

	t.Run("every source", func(t *testing.T) {
		t.Parallel()
		dir, config, id := walked(t)
		claude, claudeRuns := printer(t, fromClaude, "")
		router, _ := printer(t, fromRouter, "")
		tracker, trackerRuns := printer(t, fromTracker, "")
		prepend(t, config, "credentials:\n  claude:\n    command: "+claude+"\n  openrouter:\n    command: "+router+
			"\ntrackers:\n  - { project: a/b, kind: command, command: none, scope: a/b, token: { command: "+tracker+" } }\n"+
			"  - { project: a/c, kind: command, command: none, scope: a/c, token_env: GH_PAT }\n")
		output := plant(t, dir, id, inJSON+" "+planted)
		// The config the run recorded is read with no --config too.
		for i, more := range [][]string{nil, {"--config", config}} {
			code, out, errOut := redactedReport(t, append([]string{id, "--project", dir, "--output", output}, more...)...)
			wantHidden(t, code, out, errOut, append(all, fromRouter)...)
			for _, runs := range []string{claudeRuns, trackerRuns} {
				if n := strings.Count(read(t, runs), "\n"); n != i+1 {
					t.Errorf("a command ran %d times in %d reports", n, i+1)
				}
			}
		}
	})

	t.Run("another config is given", func(t *testing.T) {
		t.Parallel()
		dir, config, id := walked(t)
		given := filepath.Join(t.TempDir(), "factory.yaml")
		if err := os.WriteFile(given, []byte(read(t, config)), 0o600); err != nil {
			t.Fatal(err)
		}
		claude, _ := printer(t, fromClaude, "")
		tracker, _ := printer(t, fromTracker, "")
		prepend(t, config, "credentials:\n  claude:\n    command: "+claude+"\n")
		prepend(t, given, "credentials:\n  claude:\n    command: "+tracker+"\n")
		output := plant(t, dir, id, fromClaude+" "+fromTracker)
		code, out, errOut := redactedReport(t, id, "--project", dir, "--output", output, "--config", given)
		wantHidden(t, code, out, errOut, fromClaude, fromTracker)
	})

	t.Run("a command fails", func(t *testing.T) {
		t.Parallel()
		dir, config, id := walked(t)
		claude, _ := printer(t, fromClaude, "exit 1")
		prepend(t, config, "credentials:\n  claude:\n    command: "+claude+"\n")
		output := plant(t, dir, id, fromClaude)
		for _, more := range [][]string{nil, {"--config", config}} {
			code, out, errOut := redactedReport(t, append([]string{id, "--project", dir, "--output", output}, more...)...)
			if code != ExitRefused || out != "" || !strings.Contains(errOut, "credentials.claude: the command sh failed: exit status 1") {
				t.Errorf("exit %d, out %q, err %q; want 2, no output and the holder's message", code, out, errOut)
			}
			if strings.Contains(errOut, fromClaude) {
				t.Error("the error holds what the command printed")
			}
		}
	})

	t.Run("a config that cannot be read", func(t *testing.T) {
		t.Parallel()
		dir, config, id := walked(t)
		good := filepath.Join(t.TempDir(), "factory.yaml")
		if err := os.WriteFile(good, []byte(read(t, config)), 0o600); err != nil {
			t.Fatal(err)
		}
		refused := func(why string, more ...string) {
			t.Helper()
			code, out, errOut := redactedReport(t, append([]string{id, "--project", dir}, more...)...)
			if code != ExitRefused || out != "" || !strings.Contains(errOut, config) {
				t.Errorf("%s: exit %d, out %q, err %q; want 2, no output and the config", why, code, out, errOut)
			}
		}
		prepend(t, config, "not_a_key: 1\n")
		refused("the recorded config does not load")
		refused("the recorded config does not load, another is given", "--config", good)
		if err := os.Remove(config); err != nil {
			t.Fatal(err)
		}
		refused("the recorded config is gone")
		if code, out, errOut := redactedReport(t, id, "--project", dir, "--config", good); code != ExitDone || !strings.Contains(out, "## ledger") {
			t.Errorf("the recorded config is gone, another is given: exit %d:\n%s%s", code, out, errOut)
		}
	})
}
