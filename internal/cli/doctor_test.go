package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

func TestDoctorReportsMissingCaps(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "budget:\n  per_run: { tokens: 100000, turns: 100 }\n")
	code, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
	if code != ExitFailed || !strings.Contains(out, "ERROR caps:") || !strings.Contains(out, "budget.per_day") {
		t.Errorf("doctor: exit %d:\n%s", code, out)
	}
}

func TestDoctorFindsAChangedLedger(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
	id := runID(t, dir)
	if code, out, _ := ygg(t, "doctor", "--project", dir, "--config", config); code != ExitDone || !strings.Contains(out, "OK    run "+id+": stopped") {
		t.Fatalf("doctor on a good run: exit %d:\n%s", code, out)
	}
	path := filepath.Join(dir, ".factory", "runs", id, "ledger.jsonl")
	b, _ := os.ReadFile(path)
	os.WriteFile(path, bytes.Replace(b, []byte(`"gen_ai.usage.input_tokens":1000`), []byte(`"gen_ai.usage.input_tokens":1`), 1), 0o644)
	code, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
	if code != ExitFailed || !strings.Contains(out, "ERROR run "+id+": ledger:") {
		t.Errorf("doctor on a changed ledger: exit %d:\n%s", code, out)
	}
}

func TestDoctorChecksTheInstanceTree(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	code, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
	if code != ExitDone || !strings.Contains(out, "OK    tree: ") || !strings.Contains(out, "nodes") {
		t.Errorf("doctor in a project: exit %d:\n%s", code, out)
	}
	code, out, _ = ygg(t, "doctor", "--project", t.TempDir(), "--config", config)
	if code != ExitRefused || !strings.Contains(out, "ERROR project: cannot run: ") {
		t.Errorf("doctor outside a project: exit %d:\n%s", code, out)
	}
}

func TestDoctorWarnsWhenAPublicUmbrellaListsAPrivateChild(t *testing.T) {
	t.Parallel()
	root := treetest.Build(t, treetest.Node{Owner: "ouroboric-dev", Visibility: gungnir.VisibilityPublic, Children: map[string]treetest.Node{
		"projects/secret": {Owner: "ouroboric-dev", Visibility: gungnir.VisibilityPrivate}}})
	code, out, _ := ygg(t, "doctor", "--root", root)
	if code != ExitDone || !strings.Contains(out, "WARN  tree: ") || !strings.Contains(out, "projects/secret") {
		t.Errorf("doctor --root: exit %d:\n%s", code, out)
	}
	if strings.Contains(out, "config") {
		t.Errorf("doctor --root alone checked a config:\n%s", out)
	}
}

// daysFiles are the spend journal's files of today and of tomorrow, since midnight may come before doctor reads.
func daysFiles(journal string) [2]string {
	now := time.Now()
	return [2]string{filepath.Join(journal, now.Format("2006-01-02")+".jsonl"), filepath.Join(journal, now.AddDate(0, 0, 1).Format("2006-01-02")+".jsonl")}
}

// serial: uses a helper that changes the process environment or a package variable.
func TestDoctorChecksTheSpendJournal(t *testing.T) {
	dir, config := projectEnvJournal(t, "script.yaml", "")
	code, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
	if code != ExitDone || !strings.Contains(out, "OK    budget: this run 0 of 100000 tokens, 0 of 100 turns; today 0 of 200000 tokens, 0 of 200 turns (journal ") {
		t.Errorf("doctor: exit %d:\n%s", code, out)
	}
	// A journal that can't be read is an error: the day's cap can't be checked.
	journal := filepath.Join(t.TempDir(), "spend")
	os.MkdirAll(journal, 0o700)
	for _, file := range daysFiles(journal) {
		os.WriteFile(file, []byte("not json\nnot json\n"), 0o600)
	}
	b, _ := os.ReadFile(config)
	os.WriteFile(config, append(b, []byte("  journal: "+journal+"\n")...), 0o644)
	code, out, _ = ygg(t, "doctor", "--project", dir, "--config", config)
	if code != ExitFailed || !strings.Contains(out, "ERROR budget: ") || !strings.Contains(out, ".jsonl:1 is not a spend entry") {
		t.Errorf("doctor with a broken journal: exit %d:\n%s", code, out)
	}
	// A journal folder that can't be written to is an error too.
	if os.Getuid() != 0 {
		locked := filepath.Join(t.TempDir(), "locked")
		os.MkdirAll(locked, 0o500)
		b, _ = os.ReadFile(config)
		os.WriteFile(config, []byte(strings.Replace(string(b), "  journal: "+journal, "  journal: "+filepath.Join(locked, "spend"), 1)), 0o644)
		if code, out, _ := ygg(t, "doctor", "--project", dir, "--config", config); code != ExitFailed || !strings.Contains(out, "ERROR budget: the spend journal can't be made") {
			t.Errorf("doctor with a folder it can't write: exit %d:\n%s", code, out)
		}
	}
}

// Review I4: the journal folder can be fine while today's file can't take a line; doctor opens today's
// file for appending, as a session's spend does.
// serial: uses a helper that changes the process environment or a package variable.
func TestDoctorOpensTodaysJournalFileForAppending(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes to a file of mode 0400")
	}
	dir, config := projectEnvJournal(t, "script.yaml", "")
	journal := filepath.Join(t.TempDir(), "spend")
	os.MkdirAll(journal, 0o700)
	files := daysFiles(journal)
	for _, file := range files {
		if err := os.WriteFile(file, nil, 0o400); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(config)
	os.WriteFile(config, append(b, []byte("  journal: "+journal+"\n")...), 0o644)
	code, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
	if code != ExitFailed || !strings.Contains(out, "ERROR budget: ") || !strings.Contains(out, files[0]) && !strings.Contains(out, daysFiles(journal)[0]) {
		t.Errorf("doctor with today's journal file read-only: exit %d:\n%s", code, out)
	}
	for _, file := range files {
		if err := os.Chmod(file, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if code, out, _ := ygg(t, "doctor", "--project", dir, "--config", config); code != ExitDone || !strings.Contains(out, "OK    budget: ") {
		t.Errorf("doctor with today's journal file writable: exit %d:\n%s", code, out)
	}
	for _, file := range files {
		if b, _ := os.ReadFile(file); len(b) != 0 {
			t.Errorf("doctor wrote %q to today's journal file; it must write nothing", b)
		}
	}
}

// B-107: OpenRouter reports cost 0 for Claude models, so an unpriced role on one would add nothing to the
// dollar caps. Doctor says so before a run, instead of the session failing after it spent tokens.
func TestDoctorWarnsOfAClaudeRoleOnOpenRouterWithoutAPrice(t *testing.T) {
	t.Parallel()
	f := &schema.Factory{Roles: map[string]schema.Role{
		"reviewer":    {Agent: "opencode", Model: "openrouter/anthropic/claude-sonnet-5.5"},
		"implementer": {Agent: "opencode", Model: "openrouter/anthropic/claude-haiku-5.5", Price: &schema.Price{Input: 1, Output: 5}},
		"planner":     {Agent: "opencode", Model: "openrouter/qwen/qwen3.8-27b"},
		"fixer":       {Agent: "scripted", Model: "none"},
	}}
	var got []string
	checkPrices(f, "", func(level, what, msg string) { got = append(got, level+" "+what+": "+msg) })
	if len(got) != 1 || !strings.HasPrefix(got[0], "WARN price: role reviewer") || !strings.Contains(got[0], "price") {
		t.Errorf("checkPrices: %q; want one warning, for the unpriced Claude role only", got)
	}
}

// PI-T02: doctor gives an adapter's Doctor the same Env a run gives its New: the model list, when the config has one,
// and the folder of the config file.
func TestDoctorGivesAdaptersTheModelList(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	list := filepath.Join(dir, "models.yaml")
	data, err := os.ReadFile("testdata/models/models.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var got []agent.Env
	reg := agent.Registry{{Name: "fake", Doctor: func(_ schema.Role, env agent.Env) []string {
		got = append(got, env)
		return nil
	}}}
	roles := map[string]schema.Role{"implementer": {Agent: "fake", Model: "local/qwen"}}
	config := filepath.Join(dir, "factory.yaml")

	adapterWarnings(reg, &schema.Factory{Roles: roles, Models: &schema.Models{File: list}}, config, nil)
	if len(got) != 1 || got[0].Models == nil || got[0].ConfigDir != dir {
		t.Fatalf("with models: file: the Doctor got %+v; want a non-nil Models and ConfigDir %s", got, dir)
	}
	got = nil
	adapterWarnings(reg, &schema.Factory{Roles: roles}, config, nil)
	if len(got) != 1 || got[0].Models != nil || got[0].ConfigDir != dir {
		t.Fatalf("with no list: the Doctor got %+v; want a nil Models and ConfigDir %s", got, dir)
	}
}
