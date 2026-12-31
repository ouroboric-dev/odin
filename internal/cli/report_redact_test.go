package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/ledger"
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

// The login name of the person who answered stays in the ledger: no event that may hold it is evidence.
func TestReportRedactLeavesTheLoginNameOut(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	s, err := run.LoadState(run.Dir(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Open(filepath.Join(run.Dir(dir, id), "ledger.jsonl"), s.Ledger)
	if err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, name := range gungnir.Events() { // each event of the schema that may hold the name
		e := gungnir.Event{Name: name, Run: id, Repository: "repos/api", Login: "sam-the-approver", Time: time.Now().UTC()}
		if l.Append(e) == nil {
			named++
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if named < 3 {
		t.Fatalf("%d events hold the name, want gate_approved, part_merged and part_live at least", named)
	}
	code, out, errOut := ygg(t, "run", "report", id, "--redact", "--project", dir)
	if code != ExitDone || !strings.Contains(out, `"event":"run_started"`) {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	if strings.Contains(out+errOut, "sam-the-approver") {
		t.Errorf("the evidence names the person who answered:\n%s%s", out, errOut)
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

// everyLedgerLineIsJSON checks that what was hidden left each line of the ledger in the report one that a program can read.
func everyLedgerLineIsJSON(t *testing.T, report string) {
	t.Helper()
	_, ledger, _ := strings.Cut(report, "\n## ledger\n\n")
	ledger, _, _ = strings.Cut(ledger, "\n## ")
	lines := strings.Split(strings.TrimSpace(ledger), "\n")
	for _, l := range lines {
		if !json.Valid([]byte(l)) {
			t.Errorf("a line of the ledger is no JSON any more: %s", l)
		}
	}
	if len(lines) < 5 {
		t.Errorf("only %d lines of the ledger were looked at", len(lines))
	}
}

func redactedReport(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	c := &command{ctx: context.Background(), in: strings.NewReader(""), out: &o, err: &e, environ: func() []string {
		return []string{"PATH=/usr/bin:/bin", "GH_TOKEN=" + fromPlain}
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
		prepend(t, config, "endpoints:\n  claude:\n    credential:\n      command: "+claude+"\n  openrouter:\n    credential:\n      command: "+router+
			"\ntrackers:\n  - { project: a/b, kind: command, command: none, scope: a/b, token: { command: "+tracker+" } }\n"+
			"  - { project: a/c, kind: command, command: none, scope: a/c, token_env: GH_TOKEN }\n")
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
		prepend(t, config, "endpoints:\n  claude:\n    credential:\n      command: "+claude+"\n")
		prepend(t, given, "endpoints:\n  claude:\n    credential:\n      command: "+tracker+"\n")
		output := plant(t, dir, id, fromClaude+" "+fromTracker)
		code, out, errOut := redactedReport(t, id, "--project", dir, "--output", output, "--config", given)
		wantHidden(t, code, out, errOut, fromClaude, fromTracker)
	})

	t.Run("a command fails", func(t *testing.T) {
		t.Parallel()
		dir, config, id := walked(t)
		claude, _ := printer(t, fromClaude, "exit 1")
		prepend(t, config, "endpoints:\n  claude:\n    credential:\n      command: "+claude+"\n")
		output := plant(t, dir, id, fromClaude)
		for _, more := range [][]string{nil, {"--config", config}} {
			code, out, errOut := redactedReport(t, append([]string{id, "--project", dir, "--output", output}, more...)...)
			if code != ExitRefused || out != "" || !strings.Contains(errOut, "endpoints.claude.credential: the command sh failed: exit status 1") {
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
		if _, _, errOut := redactedReport(t, id, "--project", dir); !strings.Contains(errOut, "--config") {
			t.Errorf("the refusal does not name --config: %q", errOut)
		}
		if code, out, errOut := redactedReport(t, id, "--project", dir, "--config", good); code != ExitDone || !strings.Contains(out, "## ledger") {
			t.Errorf("the recorded config is gone, another is given: exit %d:\n%s%s", code, out, errOut)
		}
	})
}

func TestRedactHidesAValueWithoutItsWhiteSpaceAndByItsLines(t *testing.T) {
	t.Parallel()
	hidden := []string{"made-up-trailing-space  \n", "made-up-first-line\nbrief\n  made-up-last-line \r\n", "x ", "   "}
	environ := []string{"MY_TOKEN=made-up-in-a-variable   "}
	got := redact("a made-up-trailing-space b made-up-first-line c made-up-last-line d brief e x y   f made-up-in-a-variable g", environ, hidden)
	if want := "a [REDACTED] b [REDACTED] c [REDACTED] d brief e x y   f [REDACTED] g"; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// seeing is a credential's command that prints value and notes which of names it was given, never a value.
func seeing(t *testing.T, value string, names ...string) (command, seen string) {
	t.Helper()
	var more string
	seen = filepath.Join(t.TempDir(), "seen")
	more = "echo ran >> '" + seen + "'\n"
	for _, n := range names {
		more += "[ -z \"${" + n + "+set}\" ] || echo " + n + " >> '" + seen + "'\n"
	}
	command, _ = printer(t, value, more)
	return command, seen
}

// runGroupIn runs ygg run with args over a made-up environment.
func runGroupIn(t *testing.T, environ []string, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	c := &command{ctx: context.Background(), in: strings.NewReader(""), out: &o, err: &e,
		environ: func() []string { return append([]string{"PATH=/usr/bin:/bin"}, environ...) }}
	defer c.closeCredentials()
	code = c.runGroup(args)
	return code, o.String(), e.String()
}

// byCommand has the tracker entry of config take its token from command, not from MY_TOKEN, and adds an entry of
// another project that names patEnv.
func byCommand(t *testing.T, config, command, patEnv string) string {
	t.Helper()
	body := read(t, config)
	entry := "token: { command: " + command + " }\n  - { project: other/one, kind: command, command: none, scope: a/b, token_env: " + patEnv + " }\n"
	if !strings.Contains(body, "token_env: MY_TOKEN\n") {
		t.Fatalf("the config has no token_env:\n%s", body)
	}
	return strings.Replace(body, "token_env: MY_TOKEN\n", entry, 1)
}

// A report of a run with an update still to send asks the holder before it reads --config: it takes that one too.
func TestReportRedactAfterAPendingUpdateHidesTheOtherConfig(t *testing.T) {
	t.Parallel()
	for _, fails := range []bool{false, true} {
		t.Run(map[bool]string{false: "hidden", true: "a command fails"}[fails], func(t *testing.T) {
			t.Parallel()
			dir, _, _, st := startItem(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateDown})
			id, recorded := st["id"].(string), st["config_path"].(string)
			if _, _, ok := readPendingFile(t, dir, id); !ok {
				t.Fatal("no pending update")
			}
			given := filepath.Join(t.TempDir(), "factory.yaml")
			more := ""
			if fails {
				more = "exit 1"
			}
			claude, claudeRuns := printer(t, fromClaude, more)
			other := "endpoints:\n  claude:\n    credential:\n      command: " + claude + "\n" +
				strings.Replace(read(t, recorded), "token_env: MY_TOKEN\n", "token_env: OTHER_TOKEN\n", 1)
			if err := os.WriteFile(given, []byte(other), 0o600); err != nil {
				t.Fatal(err)
			}
			tracker, seen := seeing(t, fromTracker, "OTHER_TOKEN")
			if err := os.WriteFile(recorded, []byte(byCommand(t, recorded, tracker, "FIRST_TOKEN")), 0o600); err != nil {
				t.Fatal(err)
			}
			output := plant(t, dir, id, fromClaude)
			code, out, errOut := runGroupIn(t, []string{"OTHER_TOKEN=" + fromPlain}, "report", id, "--redact",
				"--project", dir, "--output", output, "--config", given)
			if got := read(t, seen); got != "ran\n" {
				t.Errorf("the recorded config's command saw %q, want no variable of --config", got)
			}
			if fails {
				if code != ExitRefused || out != "" || !strings.Contains(errOut, "endpoints.claude.credential: the command sh failed") {
					t.Errorf("exit %d, out %q, err %q; want 2, no output and the holder's message", code, out, errOut)
				}
				return
			}
			wantHidden(t, code, out, errOut, fromClaude)
			if n := strings.Count(read(t, claudeRuns), "\n"); n != 1 {
				t.Errorf("the command of --config ran %d times", n)
			}
		})
	}
}

func TestRunRmGivesNoConfigsCommandATokenVariable(t *testing.T) {
	t.Parallel()
	environ := []string{"MY_TOKEN=fake-token-123", "FIRST_TOKEN=made-up-first", "SECOND_TOKEN=made-up-second"}
	args := []string{"rm"}
	var seen []string
	for _, pat := range []string{"FIRST_TOKEN", "SECOND_TOKEN"} {
		_, _, _, st := startItem(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateAns})
		config := st["config_path"].(string)
		command, file := seeing(t, fromTracker, "FIRST_TOKEN", "SECOND_TOKEN")
		if err := os.WriteFile(config, []byte(byCommand(t, config, command, pat)), 0o600); err != nil {
			t.Fatal(err)
		}
		args, seen = append(args, st["id"].(string)), append(seen, file)
	}
	code, out, errOut := runGroupIn(t, environ, append(args, "--no-containers", "--apply")...)
	if code != ExitDone {
		t.Fatalf("rm: exit %d:\n%s%s", code, out, errOut)
	}
	for i, file := range seen {
		if got := read(t, file); got != "ran\n" {
			t.Errorf("the command of config %d saw %q, want it run once with no token variable", i+1, got)
		}
	}
}

// The floor for a secret-looking variable is on the value without its white space: a padded word hides no word.
func TestRedactFloorIsOnTheTrimmedValue(t *testing.T) {
	t.Parallel()
	text := "the switch is on, and stays on"
	if got := redact(text, []string{"FEATURE_KEY=on      "}, nil); got != text {
		t.Errorf("redact() = %q, want the text as it is", got)
	}
	if got, want := redact("the value is made-up-value here", []string{"SOME_KEY=  made-up-value  "}, nil), "the value is "+redacted+" here"; got != want {
		t.Errorf("redact() = %q, want %q", got, want)
	}
}

// The value of a variable whose name ends in _PAT is hidden with no config naming it.
func TestRedactHidesAPersonalAccessToken(t *testing.T) {
	t.Parallel()
	got := redact("a made-up-access-value b /made-up/search/path", []string{"GH_PAT=made-up-access-value", "PATH=/made-up/search/path"}, nil)
	if want := "a " + redacted + " b /made-up/search/path"; got != want {
		t.Errorf("redact() = %q, want %q", got, want)
	}
}

// A folder is replaced where a path begins and where its name ends, and nowhere else.
func TestFoldersAreCutWhole(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ folder, text, want string }{
		"in the middle of a path":       {"/a", "repos/api and x/a", "repos/api and x/a"},
		"another folder":                {"/home/ada", "/home/adam /home/ada-2 /home/ada.old /home/ada_x", "/home/adam /home/ada-2 /home/ada.old /home/ada_x"},
		"with a path below it":          {"/home/ada", `look in /home/ada/x, "/home/ada" and '/home/ada'`, `look in [REDACTED]/x, "[REDACTED]" and '[REDACTED]'`},
		"at both ends":                  {"/home/ada", "/home/ada", "[REDACTED]"},
		"at the end of a sentence":      {"/home/ada", "it is /home/ada. Then /home/ada: no", "it is [REDACTED]. Then [REDACTED]: no"},
		"in JSON":                       {`/home/a"b`, `{"note":"/home/a\"b/x\n/home/a\"b"}`, `{"note":"[REDACTED]/x\n[REDACTED]"}`},
		"in an option and an address":   {"/home/ada", "--git-dir=/home/ada/x file:///home/ada/y", "--git-dir=[REDACTED]/x file://[REDACTED]/y"},
		"after an escaped rune in JSON": {"/home/ada", `{"note":"\u003c/home/ada/x\u003e \u001B/home/ada"}`, `{"note":"\u003c[REDACTED]/x\u003e \u001B[REDACTED]"}`},
		"after a colour":                {"/home/ada", "\x1b[1;31m/home/ada/x\x1b[0m", "\x1b[1;31m[REDACTED]/x\x1b[0m"},
		"after a colour in JSON":        {"/home/ada", `"\u001b[31m/home/ada/x \x1b[m/home/ada"`, `"\u001b[31m[REDACTED]/x \x1b[m[REDACTED]"`},
		"after a flag of one letter":    {"/home/ada", "cc -I/home/ada/inc '-L/home/ada' -I/home/adam", "cc -I[REDACTED]/inc '-L[REDACTED]' -I/home/adam"},
		"after what is no flag":         {"/a", "x-y/a --ab/a a/-I/a", "x-y/a --ab/a a/-I/a"},
		"a host of the same name":       {"/home/ada", "https://home/ada/x and file:///home/ada", "https://home/ada/x and file://[REDACTED]"},
		"after two slashes":             {"/home/ada", "in //home/ada/x and a//home/ada", "in /[REDACTED]/x and a//home/ada"},
		"that is not clean":             {"/home/./ada/", "in /home/ada/x", "in [REDACTED]/x"},
		"the root":                      {"/", "a / b /x", "a / b /x"},
		"none":                          {"", "a . b", "a . b"},
	} {
		if got := cutFolders(c.text, []string{c.folder}); got != c.want {
			t.Errorf("%s: cutFolders(%q) = %q, want %q", name, c.text, got, c.want)
		}
	}
	// What follows a folder that is cut is a path below it, not another folder.
	text, want := "/work/ada/p/repos/api/a.go /repos/go/pack.yaml /repos/x", "[REDACTED]/repos/api/a.go [REDACTED]/pack.yaml [REDACTED]/x"
	if got := cutFolders(text, []string{"/repos/go", "/repos", "/work/ada/p"}); got != want {
		t.Errorf("below another folder: %q, want %q", got, want)
	}
	dir := filepath.Join(t.TempDir(), "real")
	link := filepath.Join(t.TempDir(), "link")
	if err := errors.Join(os.Mkdir(dir, 0o755), os.Symlink(dir, link)); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := cutFolders(dir+"/x "+link+"/y", []string{link}); got != "[REDACTED]/x [REDACTED]/y" {
		t.Errorf("through a link: %q", got)
	}
}

// The doctor of a redacted report names each endpoint and shows no host and no address of one, whatever is wrong with it.
func TestReportRedactShowsNoAddressOfAnEndpoint(t *testing.T) {
	t.Parallel()
	dir, config, id := walked(t)
	here := listOn(t, "127.0.0.2", `{"data": [{"id": "a"}]}`)
	prepend(t, config, "endpoints:\n  home: { url: '"+here+"', paid: false }\n  rack: { url: 'http://rack.example:8443/v1', paid: false }\n"+
		"  far: { url: 'https://models.example/v1', paid: false }\n")
	code, out, errOut := redactedReport(t, id, "--project", dir, "--config", config)
	if code != ExitDone {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, want := range []string{"endpoints.home: a run refuses its url", "endpoints.rack: its url is http", "endpoints.far: its models are not checked"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	_, port, _ := strings.Cut(strings.TrimSuffix(here, "/v1"), "127.0.0.2:")
	for _, not := range []string{"127.0.0.2", ":" + port, "rack.example", ":8443", "models.example"} { // a hash can hold the digits alone
		if !strings.Contains(read(t, config), not) {
			t.Fatalf("%q is not in the config", not)
		}
		if strings.Contains(out+errOut, not) {
			t.Errorf("%q in\n%s%s", not, out, errOut)
		}
	}
}

// Nor does it show the endpoint's own name of a model, whatever quotes it, or a folder that the config of --config names
// and the run's own config does not (review of T016).
func TestReportRedactShowsNoOwnNameOfAModel(t *testing.T) {
	t.Parallel()
	dir, _, id := walked(t)
	_, config := project(t, "script.yaml", paid)
	hidden := t.TempDir()
	broken, tasks, suites := filepath.Join(hidden, "acme-library"), filepath.Join(hidden, "acme-tasks"), filepath.Join(hidden, "acme-suites")
	for _, d := range []string{broken, tasks, suites} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := read(t, config)
	for _, c := range []struct{ name, as, choice, want string }{
		{"the refusal of a run", "acme-merger/hush:online", "agent: opencode, model: blind", "endpoints.home.models.blind.as: has :online"},
		{"the refusal of the adapter", "acme-gpt-5", "agent: opencode, model: blind", "it would choose a reasoning effort for endpoints.home.models.blind.as by itself"},
		{"a remark of the adapter", "acme-hush", "agent: pi, model: blind", "the name endpoints.home.models.blind.as shows no maker"},
	} {
		put(t, config, "default_graph: flows/site\nlibraries: { flows: { dir: "+siteLibrary(t, "roles:\n  reviewer: { "+c.choice+" }\n")+" }, gone: { dir: "+broken+" } }\nreplace: { gone/site: { planner: { agent: scripted, model: none } } }\n"+
			"grader: { tasks_dir: "+tasks+", suite_dir: "+suites+", timeout: 1m, memory: none, cpus: 0 }\n"+
			"endpoints: { home: { url: 'http://127.0.0.1:1/v1', paid: false, models: { blind: { as: '"+c.as+"', context: 8192, output: 1024 } } } }\n"+old)
		code, out, errOut := redactedReport(t, id, "--project", dir, "--config", config)
		if code != ExitDone || !strings.Contains(out, c.want) || !strings.Contains(out, "gone/site: not looked at: ") {
			t.Errorf("%s: exit %d, no %q in\n%s%s", c.name, code, c.want, out, errOut)
		}
		for _, not := range []string{"acme", hidden, filepath.Dir(config)} {
			if strings.Contains(out, not) {
				t.Errorf("%s: %q in\n%s", c.name, not, out)
			}
		}
	}
}

// A server that got no name for a model calls it by its file's path, which can name a person. The report has it nowhere,
// whether the ledger, run.json or the config is what knows it; another name stays, since it tells who did the work.
func TestReportRedactShowsNoPathOfAModel(t *testing.T) {
	t.Parallel()
	dir, _, id := walked(t)
	_, config := project(t, "script.yaml", paid)
	old := read(t, config)
	put(t, config, "endpoints: { home: { url: 'http://127.0.0.1:1/v1', paid: false, models: { blind: { as: '~/ada.example/c.GGUF', context: 8192, output: 1024 } } } }\n"+old)
	s, err := run.LoadState(run.Dir(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	s.Steps = map[string]run.StepRecord{"x": {Role: "planner", StepChoice: schema.StepChoice{Agent: "pi", Model: "q", Endpoint: "home", EndpointModel: `C:\ada.example\b`}}}
	if err := s.Save(run.Dir(dir, id)); err != nil {
		t.Fatal(err)
	}
	const note = `no model /home/ada.example/a.gguf, nor C:\ada.example\b, nor ~/ada.example/c.GGUF, and not acme/q-8`
	paidNot := false
	var lines strings.Builder
	for _, e := range []gungnir.Event{
		{Name: gungnir.EventNodeFailed, Endpoint: "home", EndpointModel: "/home/ada.example/a.gguf", Paid: &paidNot, Result: note},
		{Name: gungnir.EventNodeFailed, Endpoint: "home", EndpointModel: "acme/q-8", Paid: &paidNot},
	} {
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		lines.Write(append(b, '\n'))
	}
	f, err := os.OpenFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(lines.String()); err != nil {
		t.Fatal(err)
	}
	f.Close()
	output := filepath.Join(t.TempDir(), "out.log")
	put(t, output, note+"\n")
	if !strings.Contains(lines.String(), "ada.example") {
		t.Fatal("the test planted no path")
	}
	code, out, errOut := redactedReport(t, id, "--project", dir, "--config", config, "--output", output)
	if code != ExitDone || strings.Contains(out+errOut, "ada.example") {
		t.Errorf("exit %d, the path of a model in\n%s%s", code, out, errOut)
	}
	if n := strings.Count(out, "no model [REDACTED], nor [REDACTED], nor [REDACTED], and not acme/q-8"); n != 2 { // the ledger and the output
		t.Errorf("the note stands %d times, want 2:\n%s", n, out)
	}
	if !strings.Contains(out, `"ygg.endpoint.model":"[REDACTED]"`) || !strings.Contains(out, `"ygg.endpoint.model":"acme/q-8"`) {
		t.Errorf("the names in the ledger's lines are wrong:\n%s", out)
	}
}

// Free text of the config that doctor quotes: a value of params that the graph refuses, and the path of a script.
func TestReportRedactShowsNoValueOfParamsAndNoScript(t *testing.T) {
	t.Parallel()
	dir, _, id := walked(t)
	_, config := project(t, "script.yaml", "")
	library := t.TempDir()
	libRepo(t, library, map[string]string{"library.yaml": "name: flows\nlevels: [graphs]\n", "graphs/site/p.md": "Build.\n", "graphs/plain/p.md": "Build.\n",
		"graphs/plain/graph.yaml": "name: plain\nversion: 1.0.0\nschema: 3\nserves: [toy]\n" +
			"nodes:\n  - { id: spec, kind: agent, role: ghost, prompt: p.md, scratch: true, input: [decisions, refusal], output: ygg.spec/v1 }\n",
		"graphs/site/graph.yaml": "name: site\nversion: 1.0.0\nschema: 3\nserves: [toy]\nparams:\n  turns: { kind: count, default: 2, min: 1, max: 5, sets: spec.max_turns }\n" +
			"nodes:\n  - { id: spec, kind: agent, role: planner, prompt: p.md, scratch: true, max_turns: 2, input: [decisions, refusal], output: ygg.spec/v1 }\n"})
	old := read(t, config)
	for _, script := range []string{filepath.Join(t.TempDir(), "acme-scripts", "gone.yaml"), "acme-scripts/gone.yaml"} {
		put(t, config, "default_graph: flows/plain\nlibraries: { flows: { dir: "+library+" } }\nparams: { flows/site: { turns: acme-secret-value } }\n"+
			strings.Replace(old, "roles:\n", "roles:\n  ghost: { agent: scripted, model: none, options: { script: "+script+" } }\n", 1))
		// Both stand in what doctor says to the person at the terminal.
		said := doctorWith(t, nil, "--project", dir, "--config", config)
		for _, want := range []string{"acme-secret-value", script} {
			if !strings.Contains(said, want) {
				t.Fatalf("no %q in\n%s", want, said)
			}
		}
		code, out, errOut := redactedReport(t, id, "--project", dir, "--config", config)
		if code != ExitDone || !strings.Contains(out, "flows/site: not looked at: ") || !strings.Contains(out, "no such file") {
			t.Errorf("exit %d, not both lines in\n%s%s", code, out, errOut)
		}
		if strings.Contains(out, "acme") {
			t.Errorf("a value of the config in\n%s", out)
		}
	}
}

// What ygg itself prints of a look-up names the host and where it leads, and a session that succeeded can say a URL. None
// of it stands in the report, wherever it is and whichever config of the run has the endpoint.
func TestReportRedactShowsNoHostThatWasLookedUp(t *testing.T) {
	t.Parallel()
	dir, config, id := walked(t)
	_, other := project(t, "script.yaml", paid)
	const urls = "endpoints:\n  rack: { url: 'https://zelda-box.example:8443/v1', paid: false }\n"
	prepend(t, other, urls)
	prepend(t, config, "endpoints:\n  gone: { url: 'http://link-box.example/v1', paid: false }\n")
	const said = "looking up zelda-box.example: lookup zelda-box.example on 192.168.7.1:53: no such host\n" +
		"zelda-box.example leads to 203.0.113.9\n" +
		"looking up old-box.example: [2001:db8::7 fe80::5]\n" +
		"old-box leads to 198.51.100.4, and the folder /a leads to /b\n" +
		"dial tcp 203.0.113.9:8443: refused, [2001:db8::7]:8443 too\n" +
		"asked https://Zelda-Box.example:8443/v1/models and http://link-box.example/v1, on zelda-box.example:9000\n" +
		"looking up old-box.example: [127.0.0.1]\n" +
		"version 0.13.9, at 18:50:50, from 127.0.0.1, looking up: nothing\n"
	// A line break in the ledger is a backslash and an n, after which a host is no word of its own.
	plant(t, dir, id, `it is done: https://zelda-box.example:8443/v1 answers, at 203.0.113.9\nzelda-box.example\n\tlink-box.example is down\n203.0.113.9 too\r\nzelda-box.example:9000\n127.0.0.1 stays`)
	plant(t, dir, id, `first\nzelda-box.example is down\n\tzelda-box.example is down\nold-box.example leads to 198.51.100.4\nhttps://zelda-box.example:8443/v1`)
	output := filepath.Join(t.TempDir(), "out.log")
	put(t, output, said)
	code, out, errOut := redactedReport(t, id, "--project", dir, "--config", other, "--output", output)
	if code != ExitDone {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	everyLedgerLineIsJSON(t, out)
	if want := `"first\n[REDACTED] is down\n\t[REDACTED] is down\n[REDACTED] leads to [REDACTED]\n[REDACTED]"`; !strings.Contains(out, want) {
		t.Errorf("no %s in\n%s", want, out)
	}
	lower := strings.ToLower(out + errOut)
	for _, not := range []string{"zelda-box", "link-box", "old-box", "203.0.113.9", "198.51.100.4", "192.168.7.1", "2001:db8", "fe80::5", ":8443", ":9000"} {
		if !strings.Contains(strings.ToLower(said), not) {
			t.Fatalf("the test planted no %q", not)
		}
		if strings.Contains(lower, not) {
			t.Errorf("%q in\n%s%s", not, out, errOut)
		}
	}
	for _, want := range []string{"it is done: ", `too\r\n[REDACTED]\n127.0.0.1 stays`, "/a leads to /b", "version 0.13.9, at 18:50:50, from 127.0.0.1, looking up: nothing"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
}

// A host with no dot is often a common word, and the name of an endpoint or a step too. So it is hidden where it is a host, in a
// url, with its port or in the words of a look-up, and stays elsewhere (review of T038, N1).
func TestReportRedactHidesAShortHostOnlyWhereItIsOne(t *testing.T) {
	t.Parallel()
	dir, config, id := walked(t)
	prepend(t, config, "endpoints:\n  rack: { url: 'http://rack:8080/v1', paid: false }\n  shed: { url: 'http://build/v1', paid: false }\n")
	hosts := []string{
		"asked http://rack:8080/v1/models", "asked http://Rack:9000/x", "asked http://build/v1", "dial rack:8080 at once", "dial build:80 at once",
		"dial tcp: lookup rack on 192.168.7.1:53: no such host", "dial tcp: lookup rack: no such host", "it failed to lookup rack",
		"looking up build: lookup build on 192.168.7.1:53: no such host", `looking up "build" failed`, "curl: (6) Could not resolve host: rack",
		"ssh: Could not resolve hostname build", "getaddrinfo ENOTFOUND rack", "getaddrinfo EAI_AGAIN build",
		"Failed to connect to rack port 8080", "ping: rack: Name or service not known", "rack: no such host", "build: Temporary failure in name resolution",
		"rack leads to 203.0.113.9", "HTTPConnectionPool(host='rack', port=8080): Max retries exceeded", "NameResolutionError: Failed to resolve 'build'",
	}
	words := []string{
		"the gateway of rack ended", "endpoints.rack: its models are not checked", "at endpoints.rack.url", "a rack of servers, a build, and build: done",
		"the step build-ui ran at rack.", "build.go:42", "endpoints.rack: no such host", "the host names", "rack 8080", "it failed to resolve build conflicts",
	}
	plant(t, dir, id, `first\nlookup barn: no such host\nlookup rack: no such host\nrack: no such host\nhttp://rack:8080/v1 and the step build`)
	plant(t, dir, id, `x\nrack leads to 203.0.113.9\n\track:8080 is shut\r\nhttp://build/v1\nhost=\"rack\", and host='build'`)
	output := filepath.Join(t.TempDir(), "out.log")
	put(t, output, strings.Join(hosts, "\n")+"\n"+strings.Join(words, "\n")+"\n")
	code, out, errOut := redactedReport(t, id, "--project", dir, "--output", output)
	if code != ExitDone {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	everyLedgerLineIsJSON(t, out)
	if want := `"x\n[REDACTED] leads to [REDACTED]\n\t[REDACTED] is shut\r\n[REDACTED]\nhost=\"[REDACTED]\", and host='[REDACTED]'"`; !strings.Contains(out, want) {
		t.Errorf("no %s in\n%s", want, out)
	}
	_, printed, _ := strings.Cut(out, "## run output (last 80 lines)\n\n")
	lines := strings.Split(printed, "\n")
	if len(lines) < len(hosts)+len(words) {
		t.Fatalf("the report has %d lines of the output:\n%s", len(lines), out)
	}
	host := regexp.MustCompile(`(?i)\brack\b|\bbuild\b`)
	for i, line := range hosts {
		if !host.MatchString(line) || host.MatchString(lines[i]) || !strings.Contains(lines[i], "[REDACTED]") {
			t.Errorf("%q is %q", line, lines[i])
		}
	}
	for i, line := range words {
		if got := lines[len(hosts)+i]; got != line {
			t.Errorf("%q is %q, want it as it was", line, got)
		}
	}
	if !strings.Contains(out, "and the step build\"") || strings.Contains(out, "lookup rack") || strings.Contains(out, "barn") || strings.Contains(out, "nrack") || strings.Contains(out, "//rack") {
		t.Errorf("the planted line of the ledger:\n%s", out)
	}
	if !strings.Contains(out, `"ygg.node.id":"build"`) {
		t.Errorf("the step build has no name any more:\n%s", out)
	}
}

// What a small request cost, and how it ended, is evidence as a session is.
func TestReportRedactHasTheSmallRequests(t *testing.T) {
	t.Parallel()
	dir, _, id := walked(t)
	f, err := os.OpenFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	const line = `{"event":"small_request","ygg.endpoint.name":"rack","ygg.result":"503"}`
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := redactedReport(t, id, "--project", dir); code != ExitDone || !strings.Contains(out, line) {
		t.Errorf("exit %d, without the small request:\n%s%s", code, out, errOut)
	}
}

func TestWhichNameOfAModelIsAPath(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"/srv/ada/q": true, "./q": true, "../q": true, "~/q": true, "~ada/q": true, "$HOME/q": true, "file:///srv/ada/q": true,
		"C:/ada/q": true, `C:\ada\q`: true, "models/ada/q-safetensors": true, "ada/models/q.bin": true, "ada/q.gguf": true, "ada/q.GGUF:latest": true,
		"models/ada/q.gguf:latest": true,
		"":                         false, "q": false, "acme/q-8": false, "acme/q:free": false, "q.gguf": false, "qwen3:8b@q4_k_m": false, "claude-opus-5[1m]": false,
	} {
		if got := pathOfModel(name); got != want {
			t.Errorf("pathOfModel(%q) = %v, want %v", name, got, want)
		}
	}
}

// What stands before an address may take its first letter for its own: a line break or a colour of the ledger, which is JSON, or a
// backslash of a path. The address is hidden after each, and what was JSON is JSON still.
func TestAnAddressAfterABackslash(t *testing.T) {
	t.Parallel()
	for _, host := range []string{"box.example", "far.example", "nas.example", "rack.example", "tower.example", "zelda.example", "[fd00::9]"} {
		for text, want := range map[string]string{
			`x\nHOST down`:                    `x\n[REDACTED] down`,
			`x\r\n\tHOST down`:                `x\r\n\t[REDACTED] down`,
			`x\nhttp://HOST:8000/v1`:          `x\n[REDACTED]`,
			`x\\nHOST down`:                   `x\\n[REDACTED] down`, // JSON in JSON
			`\\\\HOST\\share`:                 `\\\\[REDACTED]\\share`,
			`C:\\HOST`:                        `C:\\[REDACTED]`,
			`\u001b[31mHOST\u001b[0m is down`: `\u001b[31m[REDACTED]\u001b[0m is down`,
			`\u001b[mHOST:8000 is down`:       `\u001b[m[REDACTED] is down`,
			`[1;31mHOST is down`:              `[1;31m[REDACTED] is down`, // the escape was taken out
		} {
			text = strings.ReplaceAll(text, "HOST", host)
			got := strings.ReplaceAll(cutAddresses(text, []string{"http://" + host + ":8000/v1"}), "["+redacted+"]", redacted)
			if got != want {
				t.Errorf("%s is %s, want %s", text, got, want)
			}
			if !json.Valid([]byte(`"` + got + `"`)) {
				t.Errorf("%s is no JSON any more: %s", text, got)
			}
		}
		// The output of a program is no JSON.
		for _, text := range []string{`\\HOST\share`, `C:\HOST\share`, "\x1b[31mHOST\x1b[0m is down"} {
			text = strings.ReplaceAll(text, "HOST", host)
			if got := cutAddresses(text, []string{"http://" + host + ":8000/v1"}); !strings.Contains(got, redacted) || strings.Contains(got, strings.Trim(host, "[]")[1:]) {
				t.Errorf("%q is %q", text, got)
			}
		}
	}
	for text, want := range map[string]string{
		`x\nrack:8080 is shut`:             `x\n[REDACTED] is shut`,
		`x\nhttp://rack:8080/v1 y`:         `x\n[REDACTED] y`,
		`\u001b[31mlookup rack: no`:        `\u001b[31mlookup [REDACTED]: no`,
		`x\nrack leads to 203.0.113.9`:     `x\n[REDACTED] leads to [REDACTED]`,
		`the rack\nand endpoints.rack too`: `the rack\nand endpoints.rack too`,
	} {
		if got := cutAddresses(text, []string{"http://rack:8080/v1"}); got != want {
			t.Errorf("%s is %s, want %s", text, got, want)
		}
	}
}
