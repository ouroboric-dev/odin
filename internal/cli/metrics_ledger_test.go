package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// ledgerFile writes lines as a ledger file in a folder of its own, outside any project.
func ledgerFile(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func folderNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

const (
	sessionOne = `{"event":"node_finished","ygg.node.id":"implement","gen_ai.usage.input_tokens":100,"gen_ai.usage.output_tokens":10,"ygg.usage.turns":1,"ygg.usage.cost_usd":0.01}`
	sessionTwo = `{"event":"node_finished","ygg.node.id":"review","gen_ai.usage.input_tokens":50,"gen_ai.usage.output_tokens":5,"gen_ai.usage.cache_read.input_tokens":20,"ygg.usage.turns":2,"ygg.usage.cost_usd":0.02,"ygg.usage.cost_estimated":true}`
	finished   = `{"event":"run_finished","gen_ai.usage.input_tokens":150}`
)

func TestYggMetricsLedgerPrintsTheCostLinesOfAFileOutsideAnyProject(t *testing.T) {
	t.Parallel()
	path := ledgerFile(t, sessionOne, sessionTwo, finished)
	before := folderNames(t, filepath.Dir(path))
	code, out, errOut := ygg(t, "view", "metrics", "--ledger", path)
	if code != 1 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	lines := strings.Split(out, "\n")
	want := []string{
		"ygg-cost: 2 session line(s): 150 tokens in, 15 out, 20 cache read, 3 turns",
		"ygg-cost: cost $0.0300 (at least one session's cost is an estimate)",
	}
	if !slices.Equal(lines[:2], want) {
		t.Fatalf("first lines %q, want %q", lines[:2], want)
	}
	if after := folderNames(t, filepath.Dir(path)); !slices.Equal(before, after) {
		t.Fatalf("folder held %v, now %v", before, after)
	}
	// The single-dash and = spellings read the same file.
	for _, args := range [][]string{{"view", "metrics", "--ledger", path}, {"view", "metrics", "-ledger=" + path}, {"view", "metrics", "--ledger=" + path}} {
		if c, o, e := ygg(t, args...); c != 1 || !strings.HasPrefix(o, want[0]+"\n"+want[1]+"\n") {
			t.Errorf("%v: exit %d, out %q, err %q", args, c, o, e)
		}
	}
}

func TestYggMetricsLedgerCostLineWithoutEstimateHasNoSuffix(t *testing.T) {
	t.Parallel()
	path := ledgerFile(t, sessionOne, `{"event":"node_finished","gen_ai.usage.input_tokens":1,"ygg.usage.cost_usd":0.02}`)
	code, out, errOut := ygg(t, "view", "metrics", "--ledger", path)
	if code != 1 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if lines := strings.Split(out, "\n"); lines[1] != "ygg-cost: cost $0.0300" {
		t.Fatalf("second line %q", lines[1])
	}
}

func TestYggMetricsLedgerWithNoCostPrintsZero(t *testing.T) {
	t.Parallel()
	path := ledgerFile(t, `{"event":"node_finished","gen_ai.usage.input_tokens":7}`)
	code, out, errOut := ygg(t, "view", "metrics", "--ledger", path)
	if code != 1 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if lines := strings.Split(out, "\n"); lines[1] != "ygg-cost: cost $0.0000" {
		t.Fatalf("second line %q", lines[1])
	}
}

func TestYggMetricsLedgerSkipsLinesThatAreNotJSONObjects(t *testing.T) {
	t.Parallel()
	path := ledgerFile(t, "not json", "[1]", "null", "", sessionOne)
	code, out, errOut := ygg(t, "view", "metrics", "--ledger", path)
	if code != 1 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if first := strings.SplitN(out, "\n", 2)[0]; first != "ygg-cost: 1 session line(s): 100 tokens in, 10 out, 0 cache read, 1 turns" {
		t.Fatalf("first line %q", first)
	}
}

func TestYggMetricsLedgerRefusals(t *testing.T) {
	t.Parallel()
	path := ledgerFile(t, sessionOne)
	missing := filepath.Join(t.TempDir(), "nope.jsonl")
	cases := []struct {
		name string
		args []string
		in   string // text the message must hold
	}{
		{"missing file", []string{"view", "metrics", "--ledger", missing}, missing},
		{"no value", []string{"view", "metrics", "--ledger"}, ""},
		{"empty value", []string{"view", "metrics", "--ledger", ""}, "ledger"},
		{"run id", []string{"view", "metrics", "--ledger", path, "20260101-000000-abcdef"}, ""},
		{"range", []string{"view", "metrics", "--ledger", path, "a..b"}, ""},
		{"compare", []string{"view", "metrics", "--ledger", path, "--compare", "a", "b"}, "compare"},
		{"json", []string{"view", "metrics", "--ledger", path, "--json"}, "json"},
		{"repair-path", []string{"view", "metrics", "--ledger", path, "--repair-path"}, "repair-path"},
		{"project", []string{"view", "metrics", "--ledger", path, "--project", "."}, "project"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			before := folderNames(t, filepath.Dir(path))
			code, out, errOut := ygg(t, tc.args...)
			if code != 2 {
				t.Errorf("exit %d, want 2", code)
			}
			if out != "" {
				t.Errorf("stdout %q, want nothing", out)
			}
			if errOut == "" || !strings.Contains(errOut, tc.in) {
				t.Errorf("stderr %q, want it to hold %q", errOut, tc.in)
			}
			if after := folderNames(t, filepath.Dir(path)); !slices.Equal(before, after) {
				t.Errorf("folder held %v, now %v", before, after)
			}
		})
	}
}

func TestYggMetricsLedgerRepairPathVerdictAndExitCode(t *testing.T) {
	t.Parallel()
	raised := `{"event":"finding_raised","ygg.finding.id":"F1","ygg.node.id":"implement"}`
	reviewer := `{"event":"node_finished","ygg.node.id":"implement-security"}`
	fixed := `{"event":"node_finished","ygg.node.id":"implement"}`
	closed := `{"event":"finding_closed","ygg.finding.id":"F1"}`
	overruled := `{"event":"finding_overruled","ygg.finding.id":"F1"}`
	count := func(r, x, c int) string {
		return "repair path: " + strings.Join([]string{itoa(r), "finding(s) raised,", itoa(x), "fixed,", itoa(c), "closed"}, " ")
	}
	missingClosed := "repair path: missing step closed: no finding_closed for finding F1 after node implement finished"
	cases := []struct {
		name  string
		lines []string
		code  int
		want  []string
	}{
		{"complete", []string{raised, reviewer, fixed, closed}, 0, []string{"repair path: finding raised, fixed, closed (finding F1 on node implement)", count(1, 1, 1)}},
		{"no finding", []string{reviewer, fixed}, 1, []string{"repair path: missing step raised: no finding_raised line", count(0, 0, 0)}},
		{"reviewer only", []string{raised, reviewer}, 1, []string{"repair path: missing step fixed: no node_finished on node implement after finding F1 was raised", count(1, 0, 0)}},
		{"no close", []string{raised, fixed}, 1, []string{missingClosed, count(1, 1, 0)}},
		{"overruled", []string{raised, fixed, overruled}, 1, []string{missingClosed, count(1, 1, 0)}},
	}
	for _, c := range cases {
		path := ledgerFile(t, append([]string{"not json"}, c.lines...)...)
		code, out, errOut := ygg(t, "view", "metrics", "--ledger", path)
		if code != c.code {
			t.Errorf("%s: exit %d, want %d, stderr %q", c.name, code, c.code, errOut)
		}
		lines := strings.Split(out, "\n")
		if len(lines) < 4 || !strings.HasPrefix(lines[0], "ygg-cost:") || !slices.Equal(lines[2:4], c.want) {
			t.Errorf("%s: out %q, want repair lines %q after the cost lines", c.name, out, c.want)
		}
	}
}

func TestYggMetricsRepairPathOfARunIDOnlyWhenNamed(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	code, out, errOut := ygg(t, "view", "metrics", id, "--project", dir, "--repair-path")
	if code != ExitFailed {
		t.Fatalf("exit %d, stderr %q:\n%s", code, errOut, out)
	}
	tail := "repair path: missing step raised: no finding_raised line\nrepair path: 0 finding(s) raised, 0 fixed, 0 closed\n"
	cost := strings.Index(out, "cost:")
	if cost < 0 || !strings.HasSuffix(out, tail) || strings.Index(out, "repair path:") < cost {
		t.Errorf("want the text output, then %q:\n%s", tail, out)
	}
	code, out, errOut = ygg(t, "view", "metrics", id, "--project", dir)
	if code != ExitDone || strings.Contains(out, "repair path:") {
		t.Errorf("without the flag: exit %d, stderr %q:\n%s", code, errOut, out)
	}
	code, out, _ = ygg(t, "view", "metrics", id, "--project", dir, "--json")
	if code != ExitDone || strings.Contains(out, "repair_path") || strings.Contains(out, "RepairPath") {
		t.Errorf("--json: exit %d:\n%s", code, out)
	}
	for name, args := range map[string][]string{
		"a range":  {"view", "metrics", id + ".." + id, "--project", dir, "--repair-path"},
		"compare":  {"view", "metrics", "--compare", id, id, "--project", dir, "--repair-path"},
		"json":     {"view", "metrics", id, "--project", dir, "--repair-path", "--json"},
		"a ledger": {"view", "metrics", "--ledger", filepath.Join(run.Dir(dir, id), "ledger.jsonl"), "--repair-path"},
	} {
		if code, out, errOut := ygg(t, args...); code != ExitRefused || out != "" || errOut == "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want a refusal", name, code, out, errOut)
		}
	}
	path := filepath.Join(run.Dir(dir, id), "ledger.jsonl")
	good, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(good), `"ygg.mode":"key-points"`, `"ygg.mode":"unattended"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := ygg(t, "view", "metrics", id, "--project", dir, "--repair-path"); code != ExitRefused || out != "" || !strings.Contains(errOut, "can't be trusted") {
		t.Errorf("a changed ledger: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestYggMetricsConfigPrintsThePerRunCap(t *testing.T) {
	t.Parallel()
	write := func(name, body string) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	capped := write("capped.yaml", "budget:\n  per_run: { usd: 5 }\n")
	uncapped := write("uncapped.yaml", "budget:\n  per_run: { tokens: 1 }\n")
	ledger := ledgerFile(t, sessionOne, sessionTwo, finished)

	for _, tc := range []struct{ config, want string }{
		{capped, "ygg-cost: per_run cap $5.00"},
		{uncapped, "ygg-cost: per_run cap unknown"},
	} {
		code, out, errOut := ygg(t, "view", "metrics", "--ledger", ledger, "--config", tc.config)
		if code != 1 {
			t.Fatalf("exit %d, stderr %q", code, errOut)
		}
		lines := strings.Split(out, "\n")
		if !strings.HasPrefix(lines[1], "ygg-cost: cost ") || lines[2] != tc.want || !strings.HasPrefix(lines[3], "repair path:") {
			t.Errorf("lines %q, want the cap line %q third", lines[:4], tc.want)
		}
	}
	if _, out, _ := ygg(t, "view", "metrics", "--ledger", ledger); strings.Contains(out, "per_run cap") {
		t.Errorf("without --config: %q", out)
	}

	dir, config := project(t, "script.yaml", "mode: key-points\n")
	id, _ := walk(t, dir, config)
	capLine := func(out string) (prev, got string) {
		lines := strings.Split(out, "\n")
		for i, l := range lines {
			if strings.HasPrefix(l, "cap:") {
				return lines[i-1], l
			}
		}
		return "", ""
	}
	for _, tc := range []struct{ config, want string }{{capped, "per_run $5.00"}, {uncapped, "per_run unknown"}} {
		code, out, errOut := ygg(t, "view", "metrics", id, "--project", dir, "--config", tc.config)
		if code != 0 {
			t.Fatalf("exit %d, stderr %q", code, errOut)
		}
		prev, got := capLine(out)
		if !strings.HasPrefix(prev, "cost:") || strings.Join(strings.Fields(got), " ") != "cap: "+tc.want {
			t.Errorf("cap line %q after %q, want %q after cost:", got, prev, tc.want)
		}
	}
	_, out, _ := ygg(t, "view", "metrics", id, "--project", dir)
	if _, got := capLine(out); got != "" {
		t.Errorf("without --config: %q", got)
	}
	if _, out, _ := ygg(t, "view", "metrics", id+".."+id, "--project", dir, "--config", capped); strings.Contains(out, "cap:") {
		t.Errorf("a range printed a cap: %q", out)
	}
	if _, out, _ := ygg(t, "view", "metrics", id, "--project", dir, "--json", "--config", capped); strings.Contains(out, "per_run") {
		t.Errorf("--json printed a cap: %q", out)
	}

	missing := filepath.Join(t.TempDir(), "nope.yaml")
	notYAML := write("bad.yaml", ": : [")
	for _, bad := range []string{missing, notYAML} {
		for _, args := range [][]string{{"--ledger", ledger}, {id, "--project", dir}} {
			code, out, errOut := ygg(t, append([]string{"view", "metrics", "--config", bad}, args...)...)
			if code != 2 || out != "" || !strings.Contains(errOut, bad) {
				t.Errorf("%s %v: exit %d, stdout %q, stderr %q", bad, args, code, out, errOut)
			}
		}
	}
}
