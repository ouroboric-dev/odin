package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/endpoint"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/programtest"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// TestMain lets a test run this binary as ygg: YGG_E2E_MAIN=1 <test binary> <ygg args>. With YGG_E2E_MAIN=sandbox a stand-in takes
// the place of the sandbox (yggWith).
func TestMain(m *testing.M) {
	askList = listInATest                              // in every ygg that a test starts too
	if value := os.Getenv(secondMarker); value != "" { // the second process of a ygg that stays
		os.Exit(secondOfATest(value))
	}
	// "waits" is a ygg that stays for its run as with a terminal; "detach" is the ygg program as it is. "input" counts
	// every standard input that a command was given as a terminal, and "unmarked" is a system where no process is marked.
	if mode := os.Getenv("YGG_E2E_MAIN"); mode == "waits" || mode == "detach" || mode == "input" || mode == "unmarked" {
		Detach, markerValue = true, os.Getenv("YGG_E2E_SECOND")
		if mode == "input" {
			terminalIn = func(c *command) bool { return c.in != nil }
		}
		if mode == "unmarked" {
			markToStay = func() error { return errors.New("made up: no process is marked here") }
		}
		if mode == "detach" { // and it takes the credentials out of its environment, as cmd/ygg does
			Unsetenv = os.Unsetenv
		}
		if mode == "waits" {
			terminalIn = func(*command) bool { return true }
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP) // as cmd/ygg
		defer stop()
		os.Exit(Main(ctx, os.Args[1:], os.Stdout, os.Stderr))
	}
	if os.Getenv("YGG_E2E_MAIN") == "1" {
		os.Exit(Main(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
	}
	if os.Getenv("YGG_E2E_MAIN") == "sandbox" {
		os.Exit((&command{ctx: context.Background(), out: os.Stdout, err: os.Stderr, hooks: fakeSandbox(&sandboxfake.Sandbox{})}).runGroup(os.Args[2:]))
	}
	os.Exit(programtest.Main(func() int { return withStateFolder(m) }, "podman")) // doctor asks it, and finds no engine
}

// listInATest takes the place of endpoint.List: no test asks a server that is not its own. openrouter answers with a
// list that is made up here.
func listInATest(ctx context.Context, name string, e schema.Endpoint) (endpoint.Answer, error) {
	switch {
	case name == schema.EndpointOpenRouter:
		return endpoint.Answer{Models: []endpoint.Model{
			{Name: "made-up/model", Context: 32768, Output: 4096, Efforts: []string{"low"}, Price: &schema.Price{Input: 1, Output: 2, CacheRead: 1, CacheWrite: 1}},
			{Name: "made-up/thinker", Context: 32768, Output: 4096, Efforts: []string{"low"}, Reasons: true, Price: &schema.Price{Input: 1, Output: 2, CacheRead: 1, CacheWrite: 1}},
			{Name: "openrouter/auto", Context: 32768},
		}}, nil
	case name == schema.EndpointClaude || strings.HasPrefix(e.URL, "http://127.0.0.1:"), strings.HasPrefix(e.URL, "http://127.0.0.2:"):
		return endpoint.List(ctx, name, e)
	}
	return endpoint.Answer{}, errors.New("made up: a test asks no server but its own")
}

// withStateFolder points the operator's state folder, where the spend journal defaults to, and config folder, where
// the run index is, at folders of the test's own, so no test writes under the real HOME. A ygg the tests start
// inherits them. The go command keeps reading the operator's own go env file.
func withStateFolder(m *testing.M) int {
	dir, err := os.MkdirTemp("", "ygg-state-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	if os.Getenv("GOENV") == "" {
		if user, err := os.UserConfigDir(); err == nil {
			os.Setenv("GOENV", filepath.Join(user, "go", "env"))
		}
	}
	os.Setenv("XDG_STATE_HOME", dir)
	os.Setenv("YGG_HOME", filepath.Join(dir, "config", "ygg"))
	return m.Run()
}

// walk starts the toy run and approves every stop. It returns the gates it stopped at, in order.
func walk(t *testing.T, dir, config string, runArgs ...string) (string, []string) {
	t.Helper()
	args := append([]string{"run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)}, runArgs...)
	code, out, errOut := ygg(t, args...)
	id := runID(t, dir)
	var stops []string
	for code == ExitStopped {
		s, err := run.LoadState(run.Dir(dir, id))
		if err != nil {
			t.Fatal(err)
		}
		stops = append(stops, s.Pending)
		if len(stops) > 10 {
			t.Fatalf("more than 10 stops: %v", stops)
		}
		code, out, errOut = ygg(t, "run", "approve", id, s.Pending, "--project", dir)
	}
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	return id, stops
}

// events returns the event names in the run's ledger, after checking its chain against run.json.
func events(t *testing.T, dir, id string) []string {
	t.Helper()
	s, err := run.LoadState(run.Dir(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(run.Dir(dir, id), "ledger.jsonl")
	if _, err := ledger.Verify(path, s.Ledger); err != nil {
		t.Fatalf("the ledger doesn't verify: %v", err)
	}
	b, _ := os.ReadFile(path)
	var names []string
	for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var e struct{ Event string }
		json.Unmarshal(line, &e)
		names = append(names, e.Event)
	}
	return names
}

func count(names []string, name string) int {
	n := 0
	for _, x := range names {
		if x == name {
			n++
		}
	}
	return n
}

func TestToyGraphEndToEnd(t *testing.T) {
	t.Parallel()
	modes := []struct {
		name, extra, mode string
		stops             []string
	}{
		{"step-by-step stops at every approval point", "", "step-by-step",
			[]string{"design-gate", "spec-gate", "plan-gate", "feature-gate", "merge-gate", "pointer-gate"}},
		{"key-points stops only at design", "", "key-points", []string{"design-gate"}},
		{"unattended stops at design by default", "", "unattended", []string{"design-gate"}},
		{"unattended with design: auto never stops", "gates: { design: auto }\n", "unattended", nil},
		{"a plan: stop override adds a stop in key-points", "gates: { plan: stop }\n", "key-points",
			[]string{"design-gate", "plan-gate"}},
	}
	for _, m := range modes {
		t.Run(m.name, func(t *testing.T) {
			dir, config := project(t, "script.yaml", "mode: "+m.mode+"\n"+m.extra)
			id, stops := walk(t, dir, config)
			if !slices.Equal(stops, m.stops) {
				t.Errorf("stops = %v, want %v", stops, m.stops)
			}
			names := events(t, dir, id)
			if got := count(names, "gate_pending"); got != len(m.stops) {
				t.Errorf("gate_pending = %d, want %d", got, len(m.stops))
			}
			if got := count(names, "gate_auto_passed"); got != 6-len(m.stops) {
				t.Errorf("gate_auto_passed = %d, want %d", got, 6-len(m.stops))
			}
			if got := count(names, "gate_approved"); got != len(m.stops) {
				t.Errorf("gate_approved = %d, want %d", got, len(m.stops))
			}
			gates, _ := os.ReadDir(filepath.Join(run.Dir(dir, id), "gates"))
			if len(gates) != 6 {
				t.Errorf("%d gate files, want 6 (one per approval point, stopped or not)", len(gates))
			}
			if names[len(names)-1] != "run_finished" {
				t.Errorf("the last event is %s, want run_finished", names[len(names)-1])
			}
			if b, err := os.ReadFile(filepath.Join(dir, "repos", "app", "build.txt")); err != nil || string(b) != "done\n" {
				t.Errorf("repos/app/build.txt = %q, %v", b, err)
			}
			// The run's work landed: the leaf's main holds it, and the project points at it.
			s, _ := run.LoadState(run.Dir(dir, id))
			app := s.Leaves["repos/app"]
			if gitlink, _ := git.Run(context.Background(), dir, "rev-parse", "HEAD:repos/app"); gitlink != app.Checkpoint {
				t.Errorf("the project points repos/app at %s, want the run's merged commit %s", gitlink, app.Checkpoint)
			}
			if count(names, "pointer_moved") != 1 || count(names, "repo_created") != 1 {
				t.Errorf("pointer_moved %d, repo_created %d; want 1 of each", count(names, "pointer_moved"), count(names, "repo_created"))
			}
		})
	}

	t.Run("a rejection re-runs the node with the reason", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "mode: key-points\ngates: { spec: stop }\n")
		ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
		id := runID(t, dir)
		ygg(t, "run", "approve", id, "design-gate", "--project", dir)
		code, _, errOut := ygg(t, "run", "reject", id, "spec-gate", "--project", dir, "--reason", "Name the users.")
		if code != ExitStopped {
			t.Fatalf("reject: exit %d, %s; want 3 at spec-gate again", code, errOut)
		}
		b, _ := os.ReadFile(filepath.Join(run.Dir(dir, id), "transcripts", "spec-2.json"))
		if !strings.Contains(string(b), "Name the users.") {
			t.Errorf("spec's second attempt didn't get the reason:\n%s", b)
		}
		if code, _, _ := ygg(t, "run", "approve", id, "spec-gate", "--project", dir); code != ExitDone {
			t.Errorf("approve: exit %d, want 0", code)
		}
		if spec, _ := os.ReadFile(filepath.Join(dir, "repos", "app", "spec.md")); !strings.Contains(string(spec), "photographers") {
			t.Errorf("spec.md = %q, want attempt 2's text", spec)
		}
	})

	t.Run("a killed run resumes at the interrupted node", func(t *testing.T) {
		dir, config := project(t, "script-hang.yaml", "mode: unattended\ngates: { design: auto }\n")
		cmd := exec.Command(os.Args[0], "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
		cmd.Env = append(os.Environ(), "YGG_E2E_MAIN=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(20 * time.Second)
		var id string
		for {
			if entries, _ := os.ReadDir(filepath.Join(dir, ".factory", "runs")); len(entries) == 1 {
				id = entries[0].Name()
				b, _ := os.ReadFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl"))
				if strings.Contains(string(b), `"ygg.node.id":"build","event":"node_started"`) {
					break
				}
			}
			if time.Now().After(deadline) {
				cmd.Process.Kill()
				t.Fatal("build never started")
			}
			time.Sleep(20 * time.Millisecond)
		}
		cmd.Process.Kill()
		cmd.Wait()
		code, out, _ := ygg(t, "view", "status", id, "--project", dir)
		if code != ExitDone || !strings.Contains(out, "interrupted") {
			t.Errorf("status after the kill: exit %d:\n%s", code, out)
		}
		// A person's file in the leaf: the resume resets the leaf, but saves the file first.
		if err := os.WriteFile(filepath.Join(dir, "repos", "app", "fixed.txt"), []byte("a person's fix\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := ygg(t, "run", "resume", id, "--project", dir)
		if code != ExitDone {
			t.Fatalf("resume: exit %d:\n%s%s", code, out, errOut)
		}
		ref := "refs/ygg/" + id + "/discarded/1"
		if !strings.Contains(errOut, ref) {
			t.Errorf("resume doesn't say where the discarded changes went:\n%s", errOut)
		}
		if b, _ := os.ReadFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl")); !strings.Contains(string(b), `"event":"run_resumed"`) || !strings.Contains(string(b), ref) {
			t.Error("the run_resumed line doesn't record the saved ref")
		}
		s, _ := run.LoadState(run.Dir(dir, id))
		if s.Attempts["build"] != 2 || s.Attempts["design"] != 1 {
			t.Errorf("attempts = %v; want build 2 (the killed one counts) and design 1 (not re-run)", s.Attempts)
		}
		if names := events(t, dir, id); count(names, "run_resumed") != 1 {
			t.Errorf("run_resumed = %d, want 1", count(names, "run_resumed"))
		}
	})

	t.Run("no complete caps, no run", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "budget:\n  per_run: { tokens: 100000, turns: 100 }\n")
		code, _, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
		if code != ExitRefused || !strings.Contains(errOut, "budget.per_day") || !strings.Contains(errOut, "per_day: { tokens: <tokens>") {
			t.Errorf("run: exit %d:\n%s", code, errOut)
		}
		if _, err := os.Stat(filepath.Join(dir, ".factory")); err == nil {
			t.Error("a refused run created .factory/")
		}
	})

	t.Run("a stopped run refuses to continue once the caps are removed", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
		id := runID(t, dir)
		b, _ := os.ReadFile(config)
		os.WriteFile(config, []byte(strings.Split(string(b), "budget:")[0]), 0o644)
		for _, args := range [][]string{{"run", "resume", id}, {"run", "approve", id, "design-gate"}} {
			code, _, errOut := ygg(t, append(args, "--project", dir)...)
			if code != ExitRefused || !strings.Contains(errOut, "budget.per_run") {
				t.Errorf("%s: exit %d:\n%s", args[0], code, errOut)
			}
		}
	})
}

func TestARunThatReachesItsCapStopsAtBudgetCapAndOnlyApproveIsOffered(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "budget:\n  per_run: { tokens: 2500, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n")
	code, out, _ := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
	id := runID(t, dir)
	if code != ExitStopped {
		t.Fatalf("run: exit %d, %q", code, out)
	}
	code, out, errOut := ygg(t, "run", "approve", id, "design-gate", "--project", dir)
	if code != ExitStopped || !strings.Contains(out, "stopped at the hard approval point budget-cap") ||
		!strings.Contains(out, "ygg run approve "+id+" build") || strings.Contains(out, "ygg run reject") || !strings.Contains(out, "no rejection") {
		t.Fatalf("approve: exit %d:\n%s%s\nwant a stop at budget-cap that offers approve only", code, out, errOut)
	}
	if code, _, errOut := ygg(t, "run", "reject", id, "build", "--reason", "no", "--project", dir); code != ExitRefused || !strings.Contains(errOut, "takes approve") {
		t.Errorf("reject: exit %d, %q", code, errOut)
	}
	code, out, _ = ygg(t, "view", "status", id, "--project", dir)
	if code != ExitDone || !strings.Contains(out, "waiting:  build (budget-cap)") || !strings.Contains(out, "usage:    3000 tokens in") {
		t.Errorf("status: exit %d:\n%s", code, out)
	}
	// Raise the cap, approve, and the run goes on to the end (the design gate is behind it).
	b, _ := os.ReadFile(config)
	os.WriteFile(config, []byte(strings.Replace(string(b), "tokens: 2500", "tokens: 50000", 1)), 0o644)
	code, out, errOut = ygg(t, "run", "approve", id, "build", "--project", dir)
	for code == ExitStopped {
		s, _ := run.LoadState(run.Dir(dir, id))
		code, out, errOut = ygg(t, "run", "approve", id, s.Pending, "--project", dir)
	}
	if code != ExitDone {
		t.Errorf("after the cap was raised: exit %d:\n%s%s", code, out, errOut)
	}
}

func TestAUsedUpQuotaPausesTheRunWithExitCode4AndResumeGoesOn(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script-quota.yaml", "")
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
	if code != ExitPaused || ExitPaused != 4 || !strings.Contains(errOut, "paused") || !strings.Contains(errOut, "usage limit reached") || !strings.Contains(errOut, "ygg run resume") {
		t.Fatalf("run: exit %d:\n%s%s\nwant exit 4 and a message that says why and how to resume", code, out, errOut)
	}
	id := runID(t, dir)
	code, out, _ = ygg(t, "view", "status", id, "--project", dir)
	if code != ExitDone || !strings.Contains(out, "status:   paused") || !strings.Contains(out, "paused:   at design since") || !strings.Contains(out, "usage limit reached") {
		t.Errorf("status: exit %d:\n%s", code, out)
	}
	if code, _, errOut := ygg(t, "run", "approve", id, "design", "--project", dir); code != ExitRefused {
		t.Errorf("approve of a paused run: exit %d, %q; it waits for the provider, not for a decision", code, errOut)
	}
	code, out, errOut = ygg(t, "run", "resume", id, "--project", dir)
	if code != ExitStopped || !strings.Contains(out, "stopped at approval point design-gate") {
		t.Errorf("resume: exit %d:\n%s%s; want the run to go on to the design gate", code, out, errOut)
	}
	if _, out, _ = ygg(t, "view", "status", id, "--project", dir); strings.Contains(out, "paused:") {
		t.Errorf("status still says paused:\n%s", out)
	}
}

func TestStatusShowsHowMuchOfTheCapsTheRunAndTheDayHaveUsed(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
	id := runID(t, dir)
	_, out, _ := ygg(t, "view", "status", id, "--project", dir)
	if !strings.Contains(out, "caps:     this run 1100 of 100000 tokens, 2 of 100 turns; today 1100 of 200000 tokens, 2 of 200 turns") {
		t.Errorf("status:\n%s", out)
	}
	// A config that can't be read adds nothing to status; the rest still shows.
	os.WriteFile(config, []byte("not: [valid"), 0o644)
	if code, out, _ := ygg(t, "view", "status", id, "--project", dir); code != ExitDone || strings.Contains(out, "caps:") || !strings.Contains(out, "usage:") {
		t.Errorf("status with a broken config: exit %d:\n%s", code, out)
	}
}
