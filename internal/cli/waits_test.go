package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runview"
	"github.com/ouroboric-dev/odin/internal/waiter"
)

// detaching is a project whose ygg starts a second process as the ygg program does: on --wait, or with a terminal.
func detaching(t *testing.T) *apart {
	t.Helper()
	p := detachedProject(t)
	for i, kv := range p.environ {
		if kv == "YGG_E2E_MAIN=waits" {
			p.environ[i] = "YGG_E2E_MAIN=detach"
		}
	}
	return p
}

// start is ygg run start of the tracker item, with more flags.
func (p *apart) start(t *testing.T, more ...string) []string {
	t.Helper()
	return append([]string{"run", "start", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7"}, more...)
}

// ran runs one command of p with stdin, and says its exit code, what it said and whether it started a second process.
func (p *apart) ran(t *testing.T, stdin *os.File, args ...string) (code int, said string, started bool) {
	t.Helper()
	_ = os.Remove(p.names)
	cmd := p.command(args...)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	out := &buffer{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	g := &going{cmd: cmd, said: out, done: make(chan struct{})}
	go func() { defer close(g.done); _ = cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-g.done })
	code = g.ended(t)
	_, err := os.Stat(p.names)
	return code, out.String(), err == nil
}

func (p *apart) waited(t *testing.T) bool {
	t.Helper()
	p.found(t)
	held, known := waiter.Held(p.runDir)
	if !known {
		t.Fatal("whether a process waits can't be told")
	}
	return held
}

// Only a command with a terminal or with --wait starts a process that stays.
func TestWhoWaits(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		terminal bool
		flags    []string
		waits    bool
	}{
		"a terminal":                 {terminal: true, waits: true},
		"--wait":                     {flags: []string{"--wait"}, waits: true},
		"--no-wait on a terminal":    {terminal: true, flags: []string{"--no-wait"}},
		"no terminal":                {},
		"a process of the dashboard": {}, // it is started with no standard input, as here
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := detaching(t)
			var stdin *os.File
			if c.terminal {
				stdin = openTerminal(t)
			}
			code, said, started := p.ran(t, stdin, p.start(t, c.flags...)...)
			if code != ExitStopped {
				t.Fatalf("exit %d:\n%s", code, said)
			}
			if started != c.waits || p.waited(t) != c.waits {
				t.Errorf("a second process: %t, a wait: %t, want %t:\n%s", started, p.waited(t), c.waits, said)
			}
		})
	}
	t.Run("ygg bridge gives its run no standard input", func(t *testing.T) {
		t.Parallel()
		if (&command{ctx: context.Background()}).waitsFor(&flags{}, "") {
			t.Error("a command with no input waits")
		}
	})
	t.Run("a dry run", func(t *testing.T) {
		t.Parallel()
		p := detaching(t)
		if code, said, started := p.ran(t, nil, p.start(t, "--wait", "--dry-run")...); code != ExitDone || started {
			t.Errorf("exit %d, started %t:\n%s", code, started, said)
		}
	})
	t.Run("both flags", func(t *testing.T) {
		t.Parallel()
		p := detaching(t)
		code, said, started := p.ran(t, nil, p.start(t, "--wait", "--no-wait")...)
		if code != ExitRefused || started || !strings.Contains(said, "not both") {
			t.Errorf("exit %d, started %t:\n%s", code, started, said)
		}
	})
}

// Once a run waits it waits on, whoever answers, until an answer says --no-wait.
func TestItKeepsWaiting(t *testing.T) {
	t.Parallel()
	p := detaching(t)
	if code, said, _ := p.ran(t, nil, p.start(t, "--wait")...); code != ExitStopped {
		t.Fatalf("exit %d:\n%s", code, said)
	}
	p.found(t)
	first := p.pid(t)
	for i, next := range []string{"spec-gate", "plan-gate"} {
		code, said := send(p.answer(t, "approve")...)
		if code != ExitStopped || !strings.Contains(said, "stopped at approval point "+next) {
			t.Fatalf("answer %d: exit %d:\n%s", i+1, code, said)
		}
		if p.pid(t) != first {
			t.Fatalf("answer %d: another process waits", i+1)
		}
	}
	if got := p.source.runs(t); got != 1 {
		t.Errorf("the source ran %d times, want 1", got)
	}
	// A refused answer ends nothing, whatever it says of the wait.
	if code, said := send("approve", p.id, p.state(t).WaitsAt(), "--seen", "00000000", "--project", p.dir, "--no-wait"); code != ExitRefused {
		t.Errorf("a wrong code: exit %d:\n%s", code, said)
	}
	if !p.waited(t) || p.pid(t) != first {
		t.Error("a refused answer ended the wait")
	}
	if code, said := send(p.answer(t, "approve", "--no-wait")...); code != ExitStopped {
		t.Fatalf("exit %d:\n%s", code, said)
	}
	p.noWait(t)
}

// A command that takes the place of a waiting process leaves none when it says --no-wait.
func TestATakeoverWithNoWaitLeavesNobody(t *testing.T) {
	t.Parallel()
	for name, command := range map[string]func(t *testing.T, p *apart) []string{
		"resume": func(_ *testing.T, p *apart) []string {
			return []string{"run", "resume", p.id, "--project", p.dir, "--no-wait"}
		},
		"an answer that is given back": func(t *testing.T, p *apart) []string {
			other := newSource(t)
			put(t, p.config, strings.Replace(read(t, p.config), p.source.path, other.path, 1))
			return append([]string{"run"}, p.answer(t, "approve", "--no-wait")...)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := detaching(t)
			if code, said, _ := p.ran(t, nil, p.start(t, "--wait")...); code != ExitStopped {
				t.Fatalf("exit %d:\n%s", code, said)
			}
			p.found(t)
			p.pid(t)
			code, said, started := p.ran(t, nil, command(t, p)...)
			if code != ExitStopped || started {
				t.Errorf("exit %d, started %t:\n%s", code, started, said)
			}
			p.noWait(t)
		})
	}
}

// wait: 0 starts nothing, also with --wait.
func TestWaitZeroStartsNothing(t *testing.T) {
	t.Parallel()
	p := detaching(t)
	put(t, p.config, strings.Replace(read(t, p.config), "wait: 2m", "wait: 0", 1))
	code, said, started := p.ran(t, openTerminal(t), p.start(t, "--wait")...)
	if code != ExitStopped || started || p.waited(t) {
		t.Errorf("exit %d, started %t:\n%s", code, started, said)
	}
	code, said, started = p.ran(t, nil, append([]string{"run"}, p.answer(t, "approve", "--wait")...)...)
	if code != ExitStopped || started || p.waited(t) {
		t.Errorf("an answer: exit %d, started %t:\n%s", code, started, said)
	}
}

// The decisions file is read once: what was checked is what the process that acts on it gets, also when the file changed
// by then. A pipe is no decisions file, in one process or in two.
func TestTheDecisionsFileIsReadOnce(t *testing.T) {
	t.Parallel()
	const text = "Use the warm palette."
	for name, prepare := range map[string]func(t *testing.T, p *apart){
		"to a second process of its own": func(t *testing.T, p *apart) {
			if code, said, _ := p.ran(t, nil, p.start(t)...); code != ExitStopped {
				t.Fatalf("exit %d:\n%s", code, said)
			}
			p.found(t)
		},
		"given back to a takeover": func(t *testing.T, p *apart) {
			if code, said, _ := p.ran(t, nil, p.start(t, "--wait")...); code != ExitStopped {
				t.Fatalf("exit %d:\n%s", code, said)
			}
			p.found(t)
			p.pid(t)
			other := newSource(t)
			put(t, p.config, strings.Replace(read(t, p.config), p.source.path, other.path, 1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := detaching(t)
			prepare(t, p)
			file := filepath.Join(p.tmp, "decisions.json")
			put(t, file, `{"decisions":[{"id":"the-team","text":"`+text+`"}]}`)
			p.environ = append(p.environ, "YGG_E2E_SECOND=names="+p.names+";rewrite="+file)
			code, said, started := p.ran(t, nil, append([]string{"run"}, p.answer(t, "approve", "--wait", "--decisions", file)...)...)
			if code != ExitStopped || !started {
				t.Fatalf("exit %d, started %t:\n%s", code, started, said)
			}
			if ledger := read(t, filepath.Join(p.runDir, "ledger.jsonl")); !strings.Contains(ledger, text) {
				t.Errorf("the ledger lacks the decision that was checked:\n%s", ledger)
			}
		})
	}
}

// wait: names the time that a process stays.
func TestTheWaitEndsAfterItsTime(t *testing.T) {
	t.Parallel()
	dir, config := itemProject(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateDown})
	put(t, config, "wait: 1h\n"+read(t, config))
	clock := &testClock{at: time.Now()}
	ctx, cancel := context.WithCancel(context.Background())
	s := &staying{out: &buffer{}, stop: cancel, code: make(chan int, 1)}
	c := &command{ctx: ctx, in: strings.NewReader(""), out: s.out, err: s.out, waits: &waits{poll: 5 * time.Millisecond, now: clock.now},
		environ: func() []string { return []string{"PATH=" + os.Getenv("PATH"), "MY_TOKEN=" + madeUpToken} }}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer c.closeCredentials()
		s.code <- c.runGroup([]string{"start", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7"})
	}()
	t.Cleanup(func() { cancel(); <-done })
	var runDir string
	until(t, "the wait", s.out, func() bool {
		entries, _ := os.ReadDir(filepath.Join(dir, ".factory", "runs"))
		if len(entries) != 1 {
			return false
		}
		runDir = run.Dir(dir, entries[0].Name())
		_, ok := waiter.Until(runDir)
		return ok
	})
	clock.pass(59 * time.Minute)
	time.Sleep(50 * time.Millisecond)
	if held, _ := waiter.Held(runDir); !held {
		t.Fatal("it ended before its hour")
	}
	clock.pass(2 * time.Minute)
	s.ended(t)
}

// ygg run stop ends a wait, and stops a run that the process works on, also before it first waited.
func TestRunStop(t *testing.T) {
	t.Parallel()
	stop := func(p *apart) (int, string) {
		return send("stop", p.id, "--project", p.dir)
	}
	t.Run("a wait", func(t *testing.T) {
		t.Parallel()
		p := detachedProject(t)
		p.started(t, toyRealm(t))
		p.pid(t)
		if code, said := stop(p); code != ExitDone || strings.Contains(said, "was stopped") {
			t.Fatalf("exit %d:\n%s", code, said)
		}
		if held, known := waiter.Held(p.runDir); held || !known {
			t.Error("a process still waits")
		}
		p.is(t, run.StatusStopped)
		if code, said := stop(p); code != ExitRefused || !strings.Contains(said, "no ygg waits for run "+p.id+" or works on it, so there is nothing to stop. This shows the run: ygg view status ") {
			t.Errorf("again: exit %d:\n%s", code, said)
		}
	})
	for name, begin := range map[string]func(t *testing.T, p *apart) *going{
		"an answer that is worked on": func(t *testing.T, p *apart) *going {
			p.started(t, toyRealm(t))
			p.pid(t)
			return p.begin(t, p.approve(t, "--mode", "unattended")...)
		},
		"a command that did not wait yet": func(t *testing.T, p *apart) *going {
			p.stoppedAndLeft(t)
			return p.works(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := detachedWith(t, "script-hang.yaml")
			follower := begin(t, p)
			p.building(t)
			follower.signal(t, syscall.SIGKILL) // the work goes on with nobody following it
			follower.ended(t)
			if code, said := stop(p); code != ExitDone || !strings.Contains(said, "The work on run "+p.id+" was stopped") ||
				!strings.Contains(said, "This goes on with it: ygg run resume "+p.id) {
				t.Fatalf("exit %d:\n%s", code, said)
			}
			if waiter.Working(p.runDir) {
				t.Error("the run still works")
			}
			p.noWait(t)
			p.is(t, run.StatusFailed)
		})
	}
	t.Run("another process holds the run", func(t *testing.T) {
		t.Parallel()
		p := detachedProject(t)
		p.stoppedAndLeft(t)
		release, err := lock.Take(filepath.Join(p.runDir, "lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		want := "process " + strconv.Itoa(os.Getpid()) + " works on run " + p.id + ", and ygg run stop does not reach it: stop it with Ctrl-C where it runs. This shows the run: "
		if code, said := stop(p); code != ExitRefused || !strings.Contains(said, want) {
			t.Errorf("exit %d:\n%s", code, said)
		}
	})
}

func TestStatusOfAWaitingRun(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	p.started(t, toyRealm(t))
	p.pid(t)
	status := func() string {
		code, out, errs := ygg(t, "view", "status", p.id, "--project", p.dir)
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errs)
		}
		return out
	}
	until, ok := waiter.Until(p.runDir)
	if !ok {
		t.Fatal("no time")
	}
	want := "waits:    ygg waits for the answer until " + until.Local().Format(time.RFC3339) + ". To end the wait: ygg run stop " + p.id
	if got := status(); !strings.Contains(got, want) || !strings.Contains(got, "status:   stopped") {
		t.Errorf("want %q in:\n%s", want, got)
	}
	if code, said := send("stop", p.id, "--project", p.dir); code != ExitDone {
		t.Fatalf("exit %d:\n%s", code, said)
	}
	if got := status(); strings.Contains(got, "waits:") {
		t.Errorf("after the stop:\n%s", got)
	}
}

// testClock is a clock that a test moves.
type testClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *testClock) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// The first process reads the config for its wait, and still hands the second one the variable that a token_env names.
func TestTheWaitIsReadAndTheTokenEnvStillReaches(t *testing.T) {
	t.Parallel()
	p := detaching(t)
	put(t, p.config, strings.Replace(read(t, p.config), "token: { command: ["+p.source.path+"] }", "token_env: MY_TOKEN", 1))
	code, said, started := p.ran(t, nil, p.start(t, "--wait")...)
	if code != ExitStopped || !started || strings.Contains(said, "MY_TOKEN is not set") || !p.waited(t) {
		t.Fatalf("exit %d, started %t:\n%s", code, started, said)
	}
	code, said, _ = p.ran(t, nil, append([]string{"run"}, p.answer(t, "approve", "--wait")...)...)
	if code != ExitStopped || strings.Contains(said, "MY_TOKEN is not set") {
		t.Errorf("an answer: exit %d:\n%s", code, said)
	}
}

// A path that names an open file of the sender names another one in the process that waits, so it is not sent.
func TestAnOpenFileIsNoConfigForTheWaitingProcess(t *testing.T) {
	t.Parallel()
	p := detaching(t)
	if code, said, _ := p.ran(t, nil, p.start(t, "--wait")...); code != ExitStopped {
		t.Fatalf("exit %d:\n%s", code, said)
	}
	p.found(t)
	first := p.pid(t)
	for path, redirect := range map[string]string{"/dev/fd/9": `9<"$0"`, "/proc/self/fd/9": `9<"$0"`, "/dev/stdin": `<"$0"`} {
		args := p.command(append([]string{"run"}, p.answer(t, "approve", "--config", path)...)...).Args
		sh := exec.Command("/bin/bash", append([]string{"-c", `"$@" ` + redirect, p.config}, args...)...)
		sh.Env = p.environ
		out := &buffer{}
		sh.Stdout, sh.Stderr = out, out
		sh.WaitDelay = time.Second
		_ = sh.Run()
		if code := sh.ProcessState.ExitCode(); code != ExitRefused || !strings.Contains(out.String(), "give --config a file") {
			t.Errorf("%s: exit %d:\n%s", path, code, out)
		}
	}
	if p.pid(t) != first {
		t.Error("another process waits")
	}
}

// Who is left with a process that holds the run's credentials is told of it, and until when, at each stop.
func TestItSaysThatItWaits(t *testing.T) {
	t.Parallel()
	const line = waitsLine
	p := detaching(t)
	code, said, _ := p.ran(t, nil, p.start(t, "--wait")...)
	if code != ExitStopped || !strings.Contains(said, line) {
		t.Fatalf("exit %d:\n%s", code, said)
	}
	p.found(t)
	p.pid(t)
	// The command that ends it comes last in the line, to be copied.
	if !regexp.MustCompile(`(?m)^` + waitsLine + `\S+, and keeps the run's credentials until then\. To end the wait: ygg run stop ` + p.id + ` --project \S+$`).MatchString(said) {
		t.Errorf("the line is not as it is to be:\n%s", said)
	}
	// An answer that is refused leads to no new stop.
	if code, said := send("approve", p.id, "design-gate", "--seen", "00000000", "--project", p.dir); code != ExitRefused || strings.Contains(said, line) {
		t.Errorf("a wrong code: exit %d:\n%s", code, said)
	}
	code, said = send(p.answer(t, "approve")...)
	if code != ExitStopped || strings.Count(said, line) != 1 {
		t.Errorf("an answer: exit %d:\n%s", code, said)
	}
	code, said = send(p.answer(t, "approve", "--no-wait")...)
	if code != ExitStopped || strings.Contains(said, line) {
		t.Errorf("--no-wait: exit %d:\n%s", code, said)
	}
}

const waitsLine = "ygg waits for the answer until "

// An answer that is taken and leaves the run at the stop that it was for says nothing of the wait again.
func TestAnAnswerWithNoNewStopSaysNothingOfTheWait(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _ := waitsBeforeAPart(t, "The page is up.")
	first := stayFor(t, "", "resume", id, "--project", dir)
	until(t, "the wait", first.out, func() bool { _, ok := waiter.Until(runDir); return ok })
	until(t, "the line", first.out, func() bool { return strings.Count(first.out.String(), waitsLine) == 1 })
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	code, said := send("approve", id, "part-done", "--seen", s.Stop.Code, "--note", "I asked the team.", "--project", dir)
	if code != ExitStopped || strings.Contains(said, waitsLine) {
		t.Errorf("exit %d:\n%s", code, said)
	}
	after, err := run.LoadState(runDir)
	if err != nil || after.Stop.Code == s.Stop.Code {
		t.Errorf("the answer was not taken: %v", err)
	}
}

const takenBack = "ygg: the answer was taken back, and nothing was done with it."

// --wait=false says what --no-wait says.
func TestWaitFalseIsNoWait(t *testing.T) {
	t.Parallel()
	p := detaching(t)
	code, said, started := p.ran(t, openTerminal(t), p.start(t, "--wait=false")...)
	if code != ExitStopped || started || p.waited(t) {
		t.Errorf("exit %d, started %t:\n%s", code, started, said)
	}
}

// --wait with wait: 0 says that it does nothing.
func TestWaitWithAWaitOfZeroSaysSo(t *testing.T) {
	t.Parallel()
	p := detaching(t)
	put(t, p.config, strings.Replace(read(t, p.config), "wait: 2m", "wait: 0", 1))
	const want = "--wait has no effect: the config says wait: 0, which leaves no process"
	_, said, _ := p.ran(t, nil, p.start(t, "--wait")...)
	if !strings.Contains(said, want) {
		t.Errorf("want %q in:\n%s", want, said)
	}
	p.found(t)
	if _, said, _ := p.ran(t, openTerminal(t), "run", "resume", p.id, "--project", p.dir); strings.Contains(said, want) {
		t.Errorf("with no --wait:\n%s", said)
	}
}

// Where no run can be waited for, only who asked with --wait is told.
func TestASystemThatCannotWaitSaysSoToWhoAsked(t *testing.T) {
	t.Parallel()
	for name, asked := range map[string]bool{"--wait": true, "a terminal": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := detaching(t)
			for i, kv := range p.environ {
				if kv == "YGG_E2E_MAIN=detach" {
					p.environ[i] = "YGG_E2E_MAIN=unmarked"
				}
			}
			var more []string
			if asked {
				more = []string{"--wait"}
			}
			code, said, _ := p.ran(t, openTerminal(t), p.start(t, more...)...)
			if code != ExitStopped || strings.Contains(said, "this run is not waited for") != asked {
				t.Errorf("exit %d:\n%s", code, said)
			}
		})
	}
}

// The status says that a ygg waits only while the run is stopped, not while that ygg works on it.
func TestStatusSaysNothingOfAWaitWhileTheRunWorks(t *testing.T) {
	t.Parallel()
	p := detachedWith(t, "script-hang.yaml")
	p.started(t, toyRealm(t))
	p.pid(t)
	follower := p.begin(t, p.approve(t, "--mode", "unattended")...)
	p.building(t)
	_, out, errs := ygg(t, "view", "status", p.id, "--project", p.dir)
	if !p.waited(t) || !strings.Contains(out, "status:   running") || strings.Contains(out, "waits:") {
		t.Errorf("while it works:\n%s%s", out, errs)
	}
	if code, said := send("stop", p.id, "--project", p.dir); code != ExitDone {
		t.Fatalf("exit %d:\n%s", code, said)
	}
	follower.ended(t)
}

// A request to stop that was there before the process left the terminal is nobody's.
func TestAnOldRequestToStopIsNobodys(t *testing.T) {
	t.Parallel()
	p := detaching(t)
	if code, said, _ := p.ran(t, nil, p.start(t)...); code != ExitStopped {
		t.Fatalf("exit %d:\n%s", code, said)
	}
	p.found(t)
	halt := filepath.Join(p.runDir, "halt.json")
	put(t, halt, "{}")
	if code, said, _ := p.ran(t, nil, "run", "resume", p.id, "--project", p.dir, "--wait"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s", code, said)
	}
	time.Sleep(time.Second) // several looks of the process
	if !p.waited(t) {
		t.Error("the old request ended the wait")
	}
	if _, err := os.Stat(halt); err == nil {
		t.Error("the old request is still there")
	}
}

// An answer with --no-wait that the waiting process refuses ends no wait. It is posted past the sender's own checks.
func TestARefusedAnswerWithNoWaitEndsNoWait(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, "")
	a := waiter.Answer{Verb: "approve", Gate: w.state(t).WaitsAt(), Seen: "00000000", Build: thisBuild(), NoWait: true}
	var said buffer
	reply, err := waiter.Send(context.Background(), w.runDir, a, &said, &said, 5*time.Millisecond)
	if err != nil || reply.Code != ExitRefused {
		t.Fatalf("%+v, %v:\n%s", reply, err, &said)
	}
	time.Sleep(100 * time.Millisecond)
	w.stillWaits(t)
}

// ygg bridge gives the run that it starts no standard input, so it leaves no process.
func TestTheBridgeLeavesNoProcess(t *testing.T) {
	t.Parallel()
	_, config := project(t, "script.yaml", "mode: key-points\n")
	tmp := t.TempDir()
	names, work := filepath.Join(tmp, "names"), filepath.Join(tmp, "w")
	cmd := exec.Command(os.Args[0], "bridge", "--config", config, "--graph", toyRealm(t), "--work", work)
	cmd.Env = append(os.Environ(), "YGG_E2E_MAIN=input", "YGG_E2E_SECOND=names="+names)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	said := &buffer{}
	cmd.Stderr = said
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	late := time.AfterFunc(60*time.Second, func() { _ = cmd.Process.Kill() })
	defer late.Stop()
	_, _ = fmt.Fprintln(in, bridgeStart("100"))
	for lines := bufio.NewScanner(out); lines.Scan(); {
		var req struct {
			ID any    `json:"id"`
			Op string `json:"op"`
		}
		if json.Unmarshal(lines.Bytes(), &req) != nil {
			continue
		}
		reply, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "passed": true})
		_, _ = fmt.Fprintln(in, string(reply))
		if req.Op == "done" {
			break
		}
	}
	_ = in.Close()
	_ = cmd.Wait()
	if code := cmd.ProcessState.ExitCode(); code != ExitStopped {
		t.Fatalf("exit %d:\n%s", code, said)
	}
	if _, err := os.Stat(names); err == nil {
		t.Errorf("a second process was started:\n%s", said)
	}
}

// A ygg that the dashboard starts has no standard input, also when the dashboard's own is a terminal.
func TestTheDashboardsCommandLeavesNoProcess(t *testing.T) {
	t.Parallel()
	p := detaching(t)
	if code, said, _ := p.ran(t, nil, p.start(t)...); code != ExitStopped {
		t.Fatalf("exit %d:\n%s", code, said)
	}
	p.found(t)
	server := p.command("graph", "--config", p.config, "--project", p.dir)
	server.Stdin = openTerminal(t)
	out := &buffer{}
	server.Stdout, server.Stderr = out, out
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	var address string
	until(t, "the address", out, func() bool {
		address = regexp.MustCompile(`http://127\.0\.0\.1:[0-9]+/g/[0-9a-f]+/`).FindString(out.String())
		return address != ""
	})
	v, err := runview.NewReader(1).View(p.runDir)
	if err != nil || v.Waiting == nil {
		t.Fatalf("no stop: %v", err)
	}
	body, err := json.Marshal(map[string]any{"gate": v.Waiting.Node, "stop": v.Waiting.Gate, "since": v.Waiting.Since, "seen": v.Waiting.Seen})
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(address+"api/approve?run="+p.id, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		text, _ := io.ReadAll(res.Body)
		t.Fatalf("%d: %s", res.StatusCode, text)
	}
	until(t, "the next stop", out, func() bool {
		s := p.state(t)
		held, known := run.Locked(p.runDir)
		return s.Status == run.StatusStopped && s.WaitsAt() != v.Waiting.Node && known && !held
	})
	if _, err := os.Stat(p.names); err == nil || p.waited(t) {
		t.Error("the dashboard's command started a second process")
	}
}

// A process that does not end in the time that ygg run stop looks for is told apart: one still works, one does not react.
func TestRunStopOfAProcessThatDoesNotEnd(t *testing.T) {
	t.Parallel()
	ran := func(t *testing.T, p *apart) string {
		t.Helper()
		code, said := send("stop", p.id, "--project", p.dir)
		if code != ExitFailed || !strings.Contains(said, "was asked to stop and has not ended yet. ") {
			t.Fatalf("exit %d:\n%s", code, said)
		}
		return said
	}
	t.Run("it still works", func(t *testing.T) {
		t.Parallel()
		p := detaching(t)
		hold := holding(t, p, "stepped=gate_approved:")
		p.ran(t, nil, p.start(t, "--wait")...)
		p.found(t)
		p.pid(t)
		follower := p.begin(t, p.approve(t)...)
		heldAt(t, hold)
		const want = "It is still ending its work, which can take some minutes. If it stays so, it may be suspended."
		if said := ran(t, p); !strings.Contains(said, want) {
			t.Errorf("want %q in:\n%s", want, said)
		}
		if err := os.Remove(hold); err != nil {
			t.Fatal(err)
		}
		follower.ended(t)
		p.noWait(t)
	})
	t.Run("it does not react", func(t *testing.T) {
		t.Parallel()
		p := detaching(t)
		p.ran(t, nil, p.start(t, "--wait")...)
		p.found(t)
		pid := p.pid(t) // the test's own program
		if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGCONT) })
		const want = "It does not react: it may be suspended."
		if said := ran(t, p); !strings.Contains(said, want) {
			t.Errorf("want %q in:\n%s", want, said)
		}
		if err := syscall.Kill(pid, syscall.SIGCONT); err != nil {
			t.Fatal(err)
		}
		p.noWait(t)
	})
}
