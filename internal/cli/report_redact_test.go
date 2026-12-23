package cli

import (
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
	got := redact("a abcdefgh abcdefghij ghp_ZYXWVUTSRQPONMLKJIHGF short", []string{"MY_SECRET=abcdefgh", "X_TOKEN=abcdefghij", "PASSWORD=short", "PLAIN=abcdefghijk"})
	if want := "a [REDACTED] [REDACTED] [REDACTED] short"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}
