package cli

import (
	"context"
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
		if code, said := stop(p); code != ExitDone {
			t.Fatalf("exit %d:\n%s", code, said)
		}
		if held, known := waiter.Held(p.runDir); held || !known {
			t.Error("a process still waits")
		}
		p.is(t, run.StatusStopped)
		if code, said := stop(p); code != ExitRefused || !strings.Contains(said, "no ygg") {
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
			if code, said := stop(p); code != ExitDone {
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
		if code, said := stop(p); code != ExitRefused || !strings.Contains(said, "process "+strconv.Itoa(os.Getpid())) {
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
	want := "waits:    a ygg waits for the answer until " + until.Local().Format(time.RFC3339)
	if got := status(); !strings.Contains(got, want) || !strings.Contains(got, "status:   stopped") || !strings.Contains(got, "ygg run stop "+p.id) {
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
