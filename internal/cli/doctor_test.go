package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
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

// Doctor reads an adapter's warnings with the environment that a run gives the adapter: the privacy and the folder of
// the config. It asks once for each role, and says each warning once.
func TestDoctorSaysEachAdaptersWarningOnce(t *testing.T) {
	t.Parallel()
	var got []agent.Env
	reg := agent.Registry{{Name: "fake", Doctor: func(env agent.Env) []string {
		got = append(got, env)
		return []string{"env: " + env.Getenv("MADE_UP"), "no colon"}
	}}}
	f := &schema.Factory{Privacy: "strict", Roles: map[string]schema.Role{"a": {Agent: "fake"}, "b": {Agent: "fake"}, "c": {}}}
	c := &command{environ: func() []string { return []string{"MADE_UP=first", "MADE_UP=last"} }}
	var said []string
	c.checkAdapters(reg, f, choicesOf(f, nil), "/made/up/factory.yaml", func(level, what, msg string) { said = append(said, level+" "+what+": "+msg) })
	if want := []string{"WARN env: last", "WARN adapter: no colon"}; !slices.Equal(said, want) {
		t.Errorf("said %q, want %q", said, want)
	}
	// No adapter is given a credential: not a usual variable, and not one that the config names.
	c = &command{environ: func() []string {
		return []string{"MADE_UP=last", "MINE_TOKEN=t0", "CLAUDE_CODE_OAUTH_TOKEN=t1", "DOCS_PAT=t2"}
	}}
	f.Endpoints = map[string]schema.Endpoint{"mine": {Credential: &schema.CredentialSource{Env: "MINE_TOKEN"}}}
	f.Trackers = []schema.FactoryTracker{{Project: "acme/docs", TokenEnv: "DOCS_PAT"}}
	c.checkAdapters(agent.Registry{{Name: "fake", Doctor: func(env agent.Env) []string {
		for _, name := range []string{"MINE_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "DOCS_PAT"} {
			if env.Getenv(name) != "" {
				t.Errorf("an adapter can read %s", name)
			}
		}
		if env.Getenv("MADE_UP") != "last" {
			t.Error("an adapter cannot read a variable that is no credential")
		}
		return nil
	}}}, f, choicesOf(f, nil), "/made/up/factory.yaml", func(string, string, string) {})
	if len(got) != 2 || got[0].Privacy != "strict" || got[0].ConfigDir != "/made/up" {
		t.Errorf("the adapter was given %+v", got)
	}
}

// Doctor says which variable of an endpoint is not set, and shows no name that may be the credential itself: a token
// pasted there can hold the word that makes it look like a name.
func TestDoctorOfAVariableThatIsNotSet(t *testing.T) {
	t.Parallel()
	dir, _ := leafProject(t, nil)
	const pasted = "esecret_madeup1234567890abcdef"
	base := read(t, servedConfig(t, filepath.Join(t.TempDir(), "asked")))
	for name, want := range map[string]string{
		"HOME_SERVER_TOKEN": "WARN  endpoints.home.credential: HOME_SERVER_TOKEN is not set",
		pasted:              "WARN  endpoints.home.credential: a variable whose name is not shown (it has lower case letters, so it may be a pasted token) is not set",
	} {
		i := strings.Index(base, "credential: { command: ")
		config := writeFile(t, "factory.yaml", base[:i]+"credential: { env: "+name+" }"+base[i+strings.Index(base[i:], "'] }")+len("'] }"):])
		_, out, errOut := ygg(t, "doctor", "--project", dir, "--config", config)
		if !strings.Contains(out, want) || strings.Contains(out+errOut, pasted) {
			t.Errorf("doctor of a config with %s:\n%s%s\nwant %q", name, out, errOut, want)
		}
	}
}
