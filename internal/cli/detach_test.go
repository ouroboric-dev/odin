package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/waiter"
)

// secondOfATest runs the test binary as the second process of ygg. value names what a test has it do, a file for each:
// "names" gets the names of the variables that it was started with, "where" its folder and YGG_HOME once it left the
// terminal, and "hold" keeps it between leaving the terminal and saying so, for as long as the file is there.
func secondOfATest(value string) int {
	for _, word := range strings.Split(value, ";") {
		what, path, _ := strings.Cut(word, "=")
		switch what {
		case "names":
			var names []string
			for _, kv := range os.Environ() {
				name, _, _ := strings.Cut(kv, "=")
				names = append(names, name)
			}
			if err := os.WriteFile(path, []byte(strings.Join(names, " ")), 0o600); err != nil {
				return 99
			}
		case "rewrite": // another process changes the decisions file before this one could read it
			if err := os.WriteFile(path, []byte(`{"decisions":[{"id":"other","text":"Changed."}]}`), 0o600); err != nil {
				return 99
			}
		case "where":
			beforeDetachedWord = func(*command, string) {
				cwd, _ := os.Getwd()
				_ = os.WriteFile(path, []byte(cwd+"\n"+os.Getenv("YGG_HOME")+"\n"+os.Getenv("XDG_CONFIG_HOME")+"\n"+time.Unix(0, 0).Format("-07:00")), 0o600)
			}
		case "hold":
			beforeDetachedWord = func(*command, string) { holdWhile(path) }
		case "wait":
			if d, err := time.ParseDuration(path); err == nil {
				openedWait = d
			}
		case "asked": // an answer is held before it acts
			beforeAnswerActs = func(context.Context) { holdWhile(path) }
		case "stepped": // <step>:<path> holds the engine at the step
			step, file, _ := strings.Cut(path, ":")
			engine.Stepped = func(reached string) {
				if reached == step {
					holdWhile(file)
				}
			}
		case "nolock", "full": // the lock of the wait cannot be taken; "full": no file takes a byte from here on
			beforeDetachedWord = func(c *command, runDir string) {
				if what == "nolock" {
					_ = os.Mkdir(filepath.Join(runDir, "waiter.lock"), 0o700)
					return
				}
				var limit syscall.Rlimit
				if syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit) == nil {
					limit.Cur = 0
					_ = syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit)
				}
			}
		case "sealed": // what a command that never ran is answered with when the terminal is left
			beforeDetachedWord = func(c *command, _ string) {
				_, _, err := c.holder.Tracker(context.Background(), schema.FactoryTracker{Project: "a/b", Token: &schema.CredentialSource{Command: []string{path + ".source"}}})
				_ = os.WriteFile(path, []byte(fmt.Sprint(errors.Is(err, credentials.ErrSealed))), 0o600)
			}
		}
	}
	Detach = true
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP) // as cmd/ygg
	defer stop()
	return Main(ctx, os.Args[1:], os.Stdout, os.Stderr)
}

// holdWhile says in <path>.held that it holds, and returns once path is gone; with no file at path it does nothing.
func holdWhile(path string) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	_ = os.WriteFile(path+".held", []byte(strconv.Itoa(os.Getpid())), 0o600)
	for _, err := os.Stat(path); err == nil; _, err = os.Stat(path) {
		time.Sleep(5 * time.Millisecond)
	}
}

// apart is a run that a ygg of its own process started, and the files of a test.
type apart struct {
	waitingRun
	tmp, names string
	environ    []string
}

// detachedProject is a run of a tracker item whose token a command gives, with a wait that ends by itself if a test
// leaves its process behind.
func detachedProject(t *testing.T) *apart {
	t.Helper()
	return detachedWith(t, "script.yaml")
}

// detachedWith is detachedProject with a script of its own for the roles.
func detachedWith(t *testing.T, script string) *apart {
	t.Helper()
	dir, config := project(t, script, "")
	itemSetup(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateDown}, dir, config)
	s := newSource(t)
	put(t, config, "wait: 2m\n"+strings.Replace(read(t, config), "token_env: MY_TOKEN", "token: { command: ["+s.path+"] }", 1))
	p := &apart{waitingRun: waitingRun{dir: dir, config: config, source: s}, tmp: t.TempDir()}
	p.names = filepath.Join(p.tmp, "names")
	p.environ = append(os.Environ(), "YGG_E2E_MAIN=waits", "YGG_E2E_SECOND=names="+p.names,
		"MY_TOKEN="+madeUpToken, "CLAUDE_CODE_OAUTH_TOKEN="+madeUpToken)
	t.Cleanup(func() { p.kill(t) })
	return p
}

func (p *apart) command(args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = p.environ
	return cmd
}

// started runs ygg start to its end and reads all that it says.
func (p *apart) started(t *testing.T, toy string) string {
	t.Helper()
	cmd := p.command("run", "start", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", toy, "--mode", "step-by-step", "--item", "B-7")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }() // Wait returns once nothing holds the output any more
	select {
	case <-ended:
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("a caller that reads to the end does not return:\n%s", &out)
	}
	if code := cmd.ProcessState.ExitCode(); code != ExitStopped {
		t.Fatalf("exit %d, want %d:\n%s", code, ExitStopped, &out)
	}
	p.found(t)
	return out.String()
}

func (p *apart) found(t *testing.T) {
	t.Helper()
	p.id = runID(t, p.dir)
	p.runDir = run.Dir(p.dir, p.id)
}

// pid is the process that waits for the run: the holder that waiter.lock names, which has to be this test binary.
func (p *apart) pid(t *testing.T) int {
	t.Helper()
	until(t, "the wait", &buffer{}, func() bool { _, ok := waiter.Until(p.runDir); return ok })
	fields := strings.Fields(read(t, filepath.Join(p.runDir, "waiter.lock")))
	if len(fields) != 2 {
		t.Fatalf("waiter.lock holds %q", fields)
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || !ours(pid) {
		t.Fatalf("waiter.lock names %q, which is not this test's program", fields[0])
	}
	return pid
}

// ours says whether pid runs this test binary. Of another user's program, or of one that is not dumpable, the link
// can't be read: the command line of pid is then compared with the path of this binary.
func ours(pid int) bool {
	line, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	return err == nil && strings.HasPrefix(string(line), os.Args[0]+"\x00")
}

// kill ends the process that waits for the run, when a test left one.
func (p *apart) kill(t *testing.T) {
	// Also a run that the test never came to look for.
	runs, _ := filepath.Glob(filepath.Join(p.dir, ".factory", "runs", "*"))
	for _, p.runDir = range runs {
		// A process that did not wait yet holds the other two locks alone, as after a test that failed.
		for _, name := range []string{"waiter.lock", "work.lock", "lock"} {
			path := filepath.Join(p.runDir, name)
			if held, known := lock.HeldOrUnknown(path); !held || !known {
				continue
			}
			data, _ := os.ReadFile(path)
			fields := strings.Fields(string(data))
			if len(fields) != 2 {
				continue
			}
			if pid, err := strconv.Atoi(fields[0]); err == nil && ours(pid) && pid != os.Getpid() {
				if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
					t.Errorf("ending the process of %s: %v", p.runDir, err)
				}
			}
		}
	}
}

func TestTheRunIsNobodysChild(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	out := p.started(t, toyRealm(t))
	if !strings.Contains(out, "stopped at approval point design-gate") || strings.Contains(out, madeUpToken) {
		t.Errorf("the caller read:\n%s", out)
	}
	// The first process returned: the wait began, and the files of what it copied are gone.
	if held, _ := waiter.Held(p.runDir); !held {
		t.Error("the caller has its exit code, and nobody waits yet")
	}
	if left, _ := filepath.Glob(filepath.Join(p.runDir, "answer-*")); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	pid := p.pid(t)
	if pid == os.Getpid() {
		t.Fatal("the test waits itself")
	}
	sid, _, errno := syscall.Syscall(syscall.SYS_GETSID, uintptr(pid), 0, 0)
	if errno != 0 || int(sid) != pid {
		t.Errorf("the waiting process %d is in session %d (%v), want one of its own", pid, sid, errno)
	}
	// A hangup ends the first process alone.
	if err := syscall.Kill(pid, syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if held, _ := waiter.Held(p.runDir); !held {
		t.Fatal("a hangup ended the waiting process")
	}
	// An answer straight after finds no lock held, and the process takes it.
	code, said := send(p.answer(t, "approve")...)
	if code != ExitStopped || !strings.Contains(said, "spec-gate") {
		t.Errorf("an answer: exit %d:\n%s", code, said)
	}
	if got := p.source.runs(t); got != 1 {
		t.Errorf("the source ran %d times, want 1", got)
	}
	entries, _ := filepath.Glob(filepath.Join(p.runDir, "answer-*"))
	if len(entries) != 0 {
		t.Errorf("left: %v", entries)
	}
}

func TestNotDumpable(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	p.started(t, toyRealm(t))
	pid := strconv.Itoa(p.pid(t))
	info, err := os.Stat("/proc/" + pid + "/environ")
	if err != nil {
		t.Fatal(err)
	}
	// The files of a process that is not dumpable are root's: no other program of the user reads them.
	if st := info.Sys().(*syscall.Stat_t); st.Uid != 0 && os.Getuid() != 0 {
		t.Errorf("/proc/%s/environ belongs to %d: the process is dumpable", pid, st.Uid)
	}
	limits := read(t, "/proc/"+pid+"/limits")
	for _, line := range strings.Split(limits, "\n") {
		if rest, ok := strings.CutPrefix(line, "Max core file size"); ok && strings.Fields(rest)[0] != "0" {
			t.Errorf("core limit: %s", line)
		}
	}
	if strings.Contains(read(t, "/proc/"+pid+"/cmdline"), madeUpToken) {
		t.Error("the token is in an argument")
	}
	want := []string{secondMarker}
	if _, ok := os.LookupEnv("TZ"); ok {
		want = append([]string{"TZ"}, want...)
	}
	if got := strings.Fields(read(t, p.names)); !slices.Equal(slices.Sorted(slices.Values(got)), want) {
		t.Errorf("it was started with the variables %v, want %v", got, want)
	}
	wantNoToken(t, p.runDir)
}

func TestThePipe(t *testing.T) {
	t.Parallel()
	// second starts the second process with pipes of the test's own, as the first one does.
	second := func(t *testing.T) (cmd *exec.Cmd, values *os.File, words *os.File, said *bytes.Buffer) {
		t.Helper()
		var ends [6]*os.File
		for i := 0; i < 6; i += 2 {
			r, w, err := os.Pipe()
			if i == 0 {
				r, w, err = socketpair()
			}
			if err != nil {
				t.Fatal(err)
			}
			ends[i], ends[i+1] = r, w
			t.Cleanup(func() { r.Close(); w.Close() })
		}
		cmd = exec.Command(os.Args[0], "view", "status")
		cmd.Env = []string{secondMarker + "=1"}
		said = &bytes.Buffer{}
		cmd.Stdout, cmd.Stderr, cmd.Dir = said, said, t.TempDir()
		cmd.ExtraFiles = []*os.File{ends[0], ends[3], ends[4]}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ends[0].Close()
		ends[3].Close()
		ends[4].Close()
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		return cmd, ends[1], ends[2], said
	}
	ends := func(t *testing.T, cmd *exec.Cmd, said *bytes.Buffer, words string) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); _ = cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("it hangs")
		}
		if code := cmd.ProcessState.ExitCode(); code != ExitFailed || !strings.Contains(said.String(), words) {
			t.Errorf("exit %d:\n%s", code, said)
		}
	}
	for name, give := range map[string]string{"nothing": "", "a part": `{"env":["A=`} {
		t.Run("the first process ends having given "+name, func(t *testing.T) {
			t.Parallel()
			cmd, values, words, said := second(t)
			marked := make([]byte, len(wordMarked)+1)
			if _, err := io.ReadFull(words, marked); err != nil {
				t.Fatal(err)
			}
			if _, err := values.WriteString(give); err != nil {
				t.Fatal(err)
			}
			values.Close()
			ends(t, cmd, said, "ended before it gave")
		})
	}
	// What another program of the user holds, or made, is not what the first process gives: it ends at once.
	for name, start := range map[string]struct {
		script string
		pipe   bool // the values would come through a pipe, which /proc lets another program open
	}{
		"the values would come through a pipe":             {script: `exec "$0" view status`, pipe: true},
		"the descriptors are from another than the parent": {script: `"$0" view status; exit $?`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			values, _, err := socketpair()
			if start.pipe {
				values, _, err = os.Pipe()
			}
			if err != nil {
				t.Fatal(err)
			}
			wordsR, wordsW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			stopsR, stopsW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _, _, _ = wordsR.Close(), stopsW.Close(), values.Close() }()
			cmd := exec.Command("/bin/sh", "-c", start.script, os.Args[0])
			cmd.Env = []string{secondMarker + "=1"}
			var said bytes.Buffer
			cmd.Stdout, cmd.Stderr, cmd.Dir = &said, &said, t.TempDir()
			cmd.ExtraFiles = []*os.File{values, wordsW, stopsR}
			cmd.WaitDelay = time.Second
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			_, _ = wordsW.Close(), stopsR.Close()
			t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
			ends(t, cmd, &said, "was not started by ygg as its second one")
		})
	}
	t.Run("the marker with no pipes", func(t *testing.T) {
		t.Parallel()
		cmd := exec.Command(os.Args[0], "view", "status")
		cmd.Env = []string{secondMarker + "=1"}
		var said bytes.Buffer
		cmd.Stdout, cmd.Stderr, cmd.Dir = &said, &said, t.TempDir()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ends(t, cmd, &said, "was not started by ygg as its second one")
	})
}

// Every value is relative, and the command is given from a folder below the project: the second process leaves it.
func TestRelativePaths(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	below := filepath.Join(p.dir, "below")
	if err := os.Mkdir(below, 0o755); err != nil {
		t.Fatal(err)
	}
	rel := func(path string) string {
		r, err := filepath.Rel(below, path)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	put(t, filepath.Join(below, "brief.md"), "A brief.\n")
	cmd := p.command("run", "start", "--disposable-clone", "--project", "..", "--config", rel(p.config), "--graph", rel(toyRealm(t)), "--brief", "brief.md", "--mode", "step-by-step")
	home := filepath.Join(p.tmp, "home")
	where := filepath.Join(p.tmp, "where")
	cmd.Dir, cmd.Env = below, append(slices.Clone(p.environ), "YGG_HOME="+home, "XDG_CONFIG_HOME=xdg", "YGG_E2E_SECOND=where="+where, "TZ=Etc/GMT-5")
	out, _ := cmd.CombinedOutput()
	if code := cmd.ProcessState.ExitCode(); code != ExitStopped {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	p.found(t)
	p.pid(t)
	// It left the folder, what it reads from the environment does not depend on one, and its local time is the caller's.
	if got := read(t, where); got != "/\n"+home+"\n"+filepath.Join(below, "xdg")+"\n+05:00" {
		t.Errorf("the second process is in, and has YGG_HOME: %q, want /, %s and +05:00", got, home)
	}
	if code, said := send(p.answer(t, "approve")...); code != ExitStopped {
		t.Errorf("an answer: exit %d:\n%s", code, said)
	}
	if _, err := os.Stat(filepath.Join(below, ".factory")); err == nil {
		t.Error("something was made below the project")
	}
}

// Why the wait did not begin reaches the caller.
func TestAWaitThatCannotBeginIsToldToTheCaller(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	p.environ = append(p.environ, "YGG_E2E_SECOND=nolock=1")
	cmd := p.startItem(t)
	out, _ := cmd.CombinedOutput()
	code := cmd.ProcessState.ExitCode()
	if code != ExitStopped || !strings.Contains(string(out), "stopped at approval point design-gate") || !strings.Contains(string(out), "this run is not waited for") {
		t.Errorf("exit %d, the caller read:\n%s", code, out)
	}
	if strings.Contains(string(out), waitsLine) {
		t.Errorf("a wait that did not begin is told of:\n%s", out)
	}
	// No wait swept the two files of the answer's output away: the first process removed them.
	if left, _ := filepath.Glob(filepath.Join(p.dir, ".factory", "runs", "*", "answer-*")); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
}

// What a file of the run's folder does not take reaches the caller all the same.
func TestOnAFullDiskTheReasonReachesTheCaller(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	p.environ = append(p.environ, "YGG_E2E_SECOND=full=1")
	out, _ := p.startItem(t).CombinedOutput()
	if !strings.Contains(string(out), "file too large") {
		t.Errorf("the caller read:\n%s", out)
	}
}

// From the moment that the second process leaves the terminal, no command of a credential is run (R6).
func TestNoCommandRunsOnceTheTerminalIsLeft(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	sealed := filepath.Join(p.tmp, "sealed")
	p.environ = append(p.environ, "YGG_E2E_SECOND=sealed="+sealed)
	p.started(t, toyRealm(t))
	if got := read(t, sealed); got != "true" {
		t.Errorf("a command that had not run was not refused as sealed: %s", got)
	}
}

// The first process is killed or hung up after the second one left the terminal: the run goes on, and waits.
func TestSignals(t *testing.T) {
	t.Parallel()
	for name, sig := range map[string]syscall.Signal{"SIGHUP": syscall.SIGHUP, "SIGKILL": syscall.SIGKILL} {
		t.Run(name+" ends the first process alone", func(t *testing.T) {
			t.Parallel()
			p := detachedProject(t)
			hold := filepath.Join(p.tmp, "hold")
			put(t, hold, "")
			p.environ = append(p.environ, "YGG_E2E_SECOND=hold="+hold)
			cmd := p.command("run", "start", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			until(t, "the leaving of the terminal", &buffer{}, func() bool { _, err := os.Stat(hold + ".held"); return err == nil })
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			if err := os.Remove(hold); err != nil {
				t.Fatal(err)
			}
			until(t, "the run", &buffer{}, func() bool {
				entries, _ := os.ReadDir(filepath.Join(p.dir, ".factory", "runs"))
				return len(entries) == 1
			})
			p.found(t)
			p.pid(t)
			if s := p.state(t); s.Status != run.StatusStopped || s.WaitsAt() != "design-gate" {
				t.Errorf("the run is %s at %q", s.Status, s.WaitsAt())
			}
		})
	}
}

// The sources run in the second process before it leaves the terminal: what they say reaches the caller, they get none of
// the pipes, and a refusal of theirs has the words and the exit code of a command that stays in one process.
func TestTheSourcesRunOnTheTerminal(t *testing.T) {
	t.Parallel()
	t.Run("what a source says reaches the caller, and it holds no pipe of ygg", func(t *testing.T) {
		t.Parallel()
		p := detachedProject(t)
		fds := filepath.Join(p.tmp, "fds")
		put(t, p.source.path, "#!/bin/sh\necho unlock-me >&2\nfor f in 3 4 5 6 7 8 9; do [ -e /proc/$$/fd/$f ] && echo $f >>'"+fds+"'; done\necho "+madeUpToken+"\n")
		if out := p.started(t, toyRealm(t)); !strings.Contains(out, "unlock-me") {
			t.Errorf("the caller read:\n%s", out)
		}
		if data, err := os.ReadFile(fds); err == nil {
			t.Errorf("the source holds the files %q", data)
		}
	})
	t.Run("a source that fails is a refusal", func(t *testing.T) {
		t.Parallel()
		p := detachedProject(t)
		put(t, p.source.path, "#!/bin/sh\nexit 1\n")
		cmd := p.command("run", "start", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", toyRealm(t), "--item", "B-7")
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != ExitRefused || !strings.Contains(string(out), "trackers.") {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
}

// A command that takes a run over does so in a second process of its own, which takes the place of the one that waited.
func TestATakeoverIsMadeByASecondProcess(t *testing.T) {
	t.Parallel()
	for name, command := range map[string]func(t *testing.T, p *apart) []string{
		"resume": func(_ *testing.T, p *apart) []string {
			return []string{"run", "resume", p.id, "--project", p.dir}
		},
		"an answer that is given back": func(t *testing.T, p *apart) []string {
			other := newSource(t)
			put(t, p.config, strings.Replace(read(t, p.config), p.source.path, other.path, 1))
			return append([]string{"run"}, p.answer(t, "approve")...)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := detachedProject(t)
			p.started(t, toyRealm(t))
			first := p.pid(t)
			cmd := p.command(command(t, p)...)
			out, _ := cmd.CombinedOutput()
			if code := cmd.ProcessState.ExitCode(); code != ExitStopped {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			second := p.pid(t)
			if second == first || second == cmd.Process.Pid {
				t.Errorf("process %d waits, after %d, and the command was %d", second, first, cmd.Process.Pid)
			}
			until(t, "the end of the first one", &buffer{}, func() bool { return !ours(first) })
			if code, said := send(p.answer(t, "approve")...); code != ExitStopped {
				t.Errorf("an answer to the new one: exit %d:\n%s", code, said)
			}
		})
	}
}

// TZ is given to the second process before the values: so no config may name it for a token.
func TestTZNamesNoToken(t *testing.T) {
	t.Parallel()
	if credentials.SecretName("TZ") {
		t.Error("a config may name TZ with token_env")
	}
}

// The waiting process is not dumpable, and has let go of the run's locks: the commands that look at them can tell.
func TestOtherCommandsBesideAWaitingRun(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	p.started(t, toyRealm(t))
	p.pid(t)
	for _, lock := range []string{filepath.Join(p.runDir, "lock"), run.RunsLock(p.dir)} {
		if data, err := os.ReadFile(lock); err != nil || len(data) != 0 {
			t.Errorf("%s holds %q (%v): its entry names a process that no other can look into", lock, data, err)
		}
	}
	for _, args := range [][]string{
		{"view", "status", p.id, "--project", p.dir},
		{"run", "clean", "--project", p.dir, "--config", p.config},
		{"doctor", "--project", p.dir, "--config", p.config},
		{"run", "clean", "--project", p.dir, "--config", p.config, "--apply"},
		// refused here for the toy's config, which has no sandbox section, and it says so for a run it can tell about
		{"run", "rm", p.id, "--project", p.dir, "--config", p.config},
	} {
		code, out, errs := ygg(t, args...)
		out += errs
		if strings.Contains(out, "can't be told") || strings.Contains(out, "cannot tell") || strings.Contains(out, "can't tell") {
			t.Errorf("ygg %s: exit %d:\n%s", strings.Join(args[:2], " "), code, out)
		}
		t.Logf("ygg %s: exit %d:\n%s", strings.Join(args[:2], " "), code, out)
	}
	if held, known := waiter.Held(p.runDir); !held || !known {
		t.Errorf("the run is waited for no more: held %t, known %t", held, known)
	}
}

// A process marks itself before the first lock that a reader may ask about: an entry that it left while it was still
// dumpable would stay for as long as it lives, and nobody could tell whether it still holds that lock. So the first
// process leaves none, and the waiting one names itself only in a lock that it holds.
func TestNoLockIsTakenBeforeTheMark(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	hold := filepath.Join(p.tmp, "hold")
	put(t, hold, "")
	p.environ = append(p.environ, "YGG_E2E_SECOND=hold="+hold)
	// naming is every file of the run's places that holds the entry of process pid.
	naming := func(pid int) (paths []string) {
		for _, root := range []string{p.dir, filepath.Dir(p.config), os.Getenv("XDG_STATE_HOME"), os.Getenv("YGG_HOME")} {
			_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
				if err != nil || !d.Type().IsRegular() {
					return nil //nolint:nilerr // what is gone names nobody
				}
				if data, err := os.ReadFile(path); err == nil && len(data) < 40 && strings.HasPrefix(string(data), strconv.Itoa(pid)+" ") {
					paths = append(paths, path)
				}
				return nil
			})
		}
		return paths
	}
	first := p.command("run", "start", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7")
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Process.Kill() })
	until(t, "the leaving of the terminal", &buffer{}, func() bool { _, err := os.Stat(hold + ".held"); return err == nil })
	if got := naming(first.Process.Pid); len(got) != 0 {
		t.Errorf("the first process has its entry in %v", got)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	_ = first.Wait()
	p.found(t)
	got := naming(p.pid(t))
	if want := []string{filepath.Join(p.runDir, "waiter.lock")}; !slices.Equal(got, want) {
		t.Errorf("the waiting process has its entry in %v, want %v, which it holds", got, want)
	}
}

// going is a ygg of its own process that runs.
type going struct {
	cmd  *exec.Cmd
	said *buffer
	done chan struct{}
}

func (p *apart) begin(t *testing.T, args ...string) *going {
	t.Helper()
	g := &going{cmd: p.command(args...), said: &buffer{}, done: make(chan struct{})}
	g.cmd.Stdout, g.cmd.Stderr = g.said, g.said
	if err := g.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { defer close(g.done); _ = g.cmd.Wait() }()
	t.Cleanup(func() { _ = g.cmd.Process.Kill(); <-g.done })
	return g
}

func (g *going) signal(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := g.cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
}

func (g *going) ended(t *testing.T) int {
	t.Helper()
	select {
	case <-g.done:
	case <-time.After(30 * time.Second):
		t.Fatalf("the command did not end:\n%s", g.said)
	}
	return g.cmd.ProcessState.ExitCode()
}

// stoppedAndLeft starts a run to its first stop and ends the wait, so that the next answer begins the work itself.
func (p *apart) stoppedAndLeft(t *testing.T) {
	t.Helper()
	p.started(t, toyRealm(t))
	if err := syscall.Kill(p.pid(t), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	p.noWait(t)
}

// works is a first process whose second one goes to the build without a stop, where the first attempt hangs.
func (p *apart) works(t *testing.T) *going {
	t.Helper()
	return p.begin(t, p.approve(t, "--mode", "unattended")...)
}

// building waits until the run is at the attempt that hangs.
func (p *apart) building(t *testing.T) {
	t.Helper()
	until(t, "the build", &buffer{}, func() bool {
		ledgers, _ := filepath.Glob(filepath.Join(p.dir, ".factory", "runs", "*", "ledger.jsonl"))
		return len(ledgers) == 1 && strings.Contains(read(t, ledgers[0]), `"build"`)
	})
	p.found(t)
}

func (p *apart) noWait(t *testing.T) {
	t.Helper()
	until(t, "the end of the waiting process", &buffer{}, func() bool { held, known := waiter.Held(p.runDir); return !held && known })
}

func (p *apart) is(t *testing.T, status run.Status) {
	t.Helper()
	if s := p.state(t); s.Status != status {
		t.Errorf("the run is %s, want %s", s.Status, status)
	}
}

func (p *apart) approve(t *testing.T, more ...string) []string {
	t.Helper()
	return append([]string{"run"}, p.answer(t, "approve", more...)...)
}

// holding has the second process hold at what, for as long as the file at the path that it returns is there.
func holding(t *testing.T, p *apart, what string) (path string) {
	t.Helper()
	path = filepath.Join(p.tmp, "hold")
	put(t, path, "")
	p.environ = append(p.environ, "YGG_E2E_SECOND="+what+path)
	return path
}

func heldAt(t *testing.T, path string) {
	t.Helper()
	until(t, "the hold", &buffer{}, func() bool { _, err := os.Stat(path + ".held"); return err == nil })
}

// SIGINT and SIGTERM to the first process or to a sender stop a run that works; none of theirs ends a wait.
func TestSignalsStopWork(t *testing.T) {
	t.Parallel()
	for name, sig := range map[string]syscall.Signal{"SIGINT": syscall.SIGINT, "SIGTERM": syscall.SIGTERM} {
		t.Run(name+" at the first process", func(t *testing.T) {
			t.Parallel()
			p := detachedWith(t, "script-hang.yaml")
			p.stoppedAndLeft(t)
			first := p.works(t)
			p.building(t)
			first.signal(t, sig)
			if code := first.ended(t); code == ExitDone {
				t.Errorf("exit %d:\n%s", code, first.said)
			}
			p.noWait(t)
			p.is(t, run.StatusFailed) // interrupted, as today: a resume starts the node again
		})
		t.Run(name+" at a sender", func(t *testing.T) {
			t.Parallel()
			p := detachedWith(t, "script-hang.yaml")
			p.started(t, toyRealm(t))
			p.pid(t)
			sender := p.begin(t, p.approve(t, "--mode", "unattended")...)
			p.building(t)
			sender.signal(t, sig)
			if code := sender.ended(t); code == ExitDone {
				t.Errorf("exit %d:\n%s", code, sender.said)
			}
			p.noWait(t)
			p.is(t, run.StatusFailed) // interrupted, as today: a resume starts the node again
		})
	}
	t.Run("SIGINT before the second process said that it left", func(t *testing.T) {
		t.Parallel()
		p := detachedWith(t, "script-hang.yaml")
		hold := holding(t, p, "hold=")
		if err := os.Remove(hold); err != nil { // the start is not held
			t.Fatal(err)
		}
		p.stoppedAndLeft(t)
		put(t, hold, "")
		first := p.works(t)
		heldAt(t, hold)
		first.signal(t, syscall.SIGINT)
		select {
		case <-first.done:
			t.Fatalf("the first process ended by itself:\n%s", first.said)
		case <-time.After(300 * time.Millisecond):
		}
		if err := os.Remove(hold); err != nil {
			t.Fatal(err)
		}
		code := first.ended(t)
		p.found(t)
		p.noWait(t)
		// The stop reached the work before its build: it ends as a command does that is interrupted, wherever it was.
		ledger := read(t, filepath.Join(p.runDir, "ledger.jsonl"))
		if held, known := run.Locked(p.runDir); held || !known || code == ExitDone || strings.Contains(ledger, `"build"`) {
			t.Errorf("exit %d, locked %t:\n%s", code, held, first.said)
		}
		until(t, "the end of the second process", &buffer{}, func() bool { return !waiter.Working(p.runDir) })
	})
	t.Run("SIGHUP at a sender leaves the run working and SIGINT at the process stops it", func(t *testing.T) {
		t.Parallel()
		p := detachedWith(t, "script-hang.yaml")
		p.started(t, toyRealm(t))
		pid := p.pid(t)
		sender := p.begin(t, p.approve(t, "--mode", "unattended")...)
		p.building(t)
		sender.signal(t, syscall.SIGHUP)
		sender.ended(t)
		time.Sleep(time.Second) // longer than the process takes to look for a stop
		if held, _ := waiter.Held(p.runDir); !held || !waiter.Working(p.runDir) {
			t.Fatal("the run works no more")
		}
		if err := syscall.Kill(pid, syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		p.noWait(t)
		p.is(t, run.StatusFailed) // interrupted, as today: a resume starts the node again
	})
	t.Run("SIGINT at a waiting process ends its wait", func(t *testing.T) {
		t.Parallel()
		p := detachedProject(t)
		p.started(t, toyRealm(t))
		if err := syscall.Kill(p.pid(t), syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		p.noWait(t)
		p.is(t, run.StatusStopped)
	})
	t.Run("an answer stopped by the sender before it acted leaves the process waiting", func(t *testing.T) {
		t.Parallel()
		p := detachedProject(t)
		hold := holding(t, p, "asked=")
		p.started(t, toyRealm(t))
		p.pid(t)
		sender := p.begin(t, p.approve(t)...)
		heldAt(t, hold)
		sender.signal(t, syscall.SIGINT)
		time.Sleep(time.Second)
		if err := os.Remove(hold); err != nil {
			t.Fatal(err)
		}
		code := sender.ended(t)
		p.is(t, run.StatusStopped)
		if s := p.state(t); s.Status != run.StatusStopped || s.WaitsAt() != "design-gate" || code == ExitDone {
			t.Errorf("exit %d, the run %s:\n%s", code, s.Status, sender.said)
		}
		if held, _ := waiter.Held(p.runDir); !held {
			t.Error("the process waits no more")
		}
	})
}

// A first process or a sender that is told to stop twice lets go of a process that does not react, and says so. The
// process that the tests freeze is their own.
func TestASecondSignalLetsAFrozenProcessBe(t *testing.T) {
	t.Parallel()
	twice := func(t *testing.T, g *going) {
		t.Helper()
		g.signal(t, syscall.SIGINT)
		select {
		case <-g.done:
			t.Fatalf("one signal ended it:\n%s", g.said)
		case <-time.After(time.Second):
		}
		g.signal(t, syscall.SIGINT)
		code := g.ended(t)
		if code != ExitFailed || !strings.Contains(g.said.String(), "may still be at work") || !strings.Contains(g.said.String(), "view status") {
			t.Errorf("exit %d:\n%s", code, g.said)
		}
	}
	t.Run("a sender", func(t *testing.T) {
		t.Parallel()
		p := detachedProject(t)
		hold := holding(t, p, "asked=")
		p.started(t, toyRealm(t))
		pid := p.pid(t)
		sender := p.begin(t, p.approve(t)...)
		heldAt(t, hold)
		if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
		twice(t, sender)
	})
	t.Run("a first process", func(t *testing.T) {
		t.Parallel()
		p := detachedProject(t)
		hold := holding(t, p, "hold=")
		first := p.begin(t, p.startItem(t).Args[1:]...)
		heldAt(t, hold)
		pid, err := strconv.Atoi(read(t, hold+".held"))
		if err != nil || !ours(pid) {
			// Not dumpable, its command line is still readable: it is this test binary, or nothing is signalled.
			t.Fatalf("%q is not this test's program", read(t, hold+".held"))
		}
		t.Cleanup(func() {
			if ours(pid) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		})
		if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
		twice(t, first)
	})
}

// A first process stopped while the second one leaves the terminal hears the code all the same: the second one
// goes on to the wait without it, and the wait sweeps the files of what it copied, but the first one goes on to
// the code, and does not end on a missing file.
func TestAFirstProcessStoppedPastTheOpenedWaitStillHearsTheCode(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	hold := holding(t, p, "wait=50ms;hold=")
	first := p.begin(t, p.startItem(t).Args[1:]...)
	heldAt(t, hold) // the second process is between leaving the terminal and saying so
	if err := syscall.Kill(first.cmd.Process.Pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hold); err != nil { // the second one says so, and waits no longer for the first one
		t.Fatal(err)
	}
	p.found(t)
	until(t, "the wait", &buffer{}, func() bool { held, _ := waiter.Held(p.runDir); return held })
	if err := syscall.Kill(first.cmd.Process.Pid, syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	if code := first.ended(t); code != ExitStopped || strings.Contains(first.said.String(), "no such file") {
		t.Errorf("exit %d:\n%s", code, first.said)
	}
}

// A first process that was told to stop before it listened starts no second one.
func TestNoSecondProcessAfterAStop(t *testing.T) {
	t.Parallel()
	ctx, stop := context.WithCancel(context.Background())
	stop()
	c := &command{ctx: ctx, in: strings.NewReader(""), rawOut: io.Discard, rawErr: io.Discard, out: shell.NewScreen(io.Discard), err: shell.NewScreen(io.Discard),
		environ: func() []string { return nil }}
	if code, err := c.followSecond(false); !errors.Is(err, context.Canceled) {
		t.Errorf("followSecond() = %d, %v, want that it was stopped", code, err)
	}
}

// What a signal ends in the second process, by where it came from and when.
func TestWhatASignalEnds(t *testing.T) {
	t.Parallel()
	count := func() (func(), *int) {
		n := new(int)
		return func() { *n++ }, n
	}
	t.Run("the first process's stop ends work and no wait", func(t *testing.T) {
		t.Parallel()
		end, ends := count()
		work, works := count()
		s := &stopper{end: end}
		s.doing(work)
		s.followers()
		s.doing(nil)
		s.followers()
		if *works != 1 || *ends != 0 {
			t.Errorf("work ended %d times, want 1, and the wait %d, want 0", *works, *ends)
		}
	})
	t.Run("the first process's stop before there is work ends the work that comes", func(t *testing.T) {
		t.Parallel()
		work, works := count()
		s := &stopper{}
		s.followers()
		s.doing(work)
		if *works != 1 {
			t.Errorf("work ended %d times, want 1", *works)
		}
	})
	t.Run("a signal of its own ends both", func(t *testing.T) {
		t.Parallel()
		end, ends := count()
		work, works := count()
		s := &stopper{end: end}
		s.doing(work)
		s.own()
		if *works != 1 || *ends != 1 {
			t.Errorf("work ended %d times and the wait %d, want 1 and 1", *works, *ends)
		}
	})
	t.Run("a signal before this process listened ends both", func(t *testing.T) {
		t.Parallel()
		ctx, stop := context.WithCancel(context.Background())
		stop()
		s := &second{}
		work := s.contexts(ctx)
		if work.Err() == nil || s.waiting.Err() == nil {
			t.Errorf("work: %v, wait: %v, want both ended", work.Err(), s.waiting.Err())
		}
	})
}

// The waiting process is killed: the sender says what it can know, sends nothing again, and returns 1. The same command
// given again has its effect once.
func TestKilled(t *testing.T) {
	t.Parallel()
	for _, k := range []struct {
		name, hold, mode, script, says string
		approvals                      int // in the ledger after the same command was given again, at most
	}{
		{name: "before it takes the answer", script: "script.yaml", says: "was not taken: send it again", approvals: 1},
		{name: "once it took it", hold: "asked=", script: "script.yaml", says: "may have been taken: look first", approvals: 1},
		{name: "once it logged the approval", hold: "stepped=gate_approved:", script: "script.yaml", says: "may have been taken: look first", approvals: 2},
		{name: "while the run works on", mode: "unattended", script: "script-hang.yaml", says: "may have been taken: look first", approvals: 1},
	} {
		t.Run(k.name, func(t *testing.T) {
			t.Parallel()
			p := detachedWith(t, k.script)
			var hold string
			if k.hold != "" {
				hold = holding(t, p, k.hold)
			}
			p.started(t, toyRealm(t))
			pid := p.pid(t)
			args := p.approve(t)
			if k.mode != "" {
				args = p.approve(t, "--mode", k.mode)
			}
			if hold == "" && k.mode == "" {
				if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
					t.Fatal(err)
				}
			}
			sender := p.begin(t, args...)
			switch {
			case hold != "":
				heldAt(t, hold)
			case k.mode != "":
				p.building(t)
			default:
				until(t, "the answer", sender.said, func() bool { _, err := os.Stat(filepath.Join(p.runDir, "answer.json")); return err == nil })
			}
			if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			if code := sender.ended(t); code != ExitFailed || !strings.Contains(sender.said.String(), k.says) {
				t.Errorf("exit %d:\n%s", code, sender.said)
			}
			if hold != "" {
				if err := os.Remove(hold); err != nil {
					t.Fatal(err)
				}
			}
			again := p.begin(t, args...)
			again.ended(t)
			ledger := read(t, filepath.Join(p.runDir, "ledger.jsonl"))
			if n := strings.Count(ledger, `"gate_approved","ygg.gate.name":"design-gate"`); n < 1 || n > k.approvals {
				t.Errorf("the approval is %d times in the ledger, want 1 to %d:\n%s", n, k.approvals, again.said)
			}
			if at := p.state(t).WaitsAt(); at == "design-gate" {
				t.Errorf("the run still waits at %s:\n%s", at, again.said)
			}
		})
	}
}
