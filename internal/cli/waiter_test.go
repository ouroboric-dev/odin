package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/programtest"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/waiter"
)

const madeUpToken = "fake-token-123"

// buffer is a bytes.Buffer that a test reads while a command writes it.
type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// staying is a command that stays for the run that it leaves, as one that is started with --wait will.
type staying struct {
	out  *buffer
	stop context.CancelFunc
	code chan int
}

func stayFor(t *testing.T, build string, args ...string) *staying {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &staying{out: &buffer{}, stop: cancel, code: make(chan int, 1)}
	c := &command{ctx: ctx, in: strings.NewReader(""), out: s.out, err: s.out, build: build, waits: &waits{poll: 5 * time.Millisecond, notice: 100 * time.Millisecond},
		environ: func() []string { return []string{"PATH=" + os.Getenv("PATH")} }}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer c.closeCredentials()
		s.code <- c.runGroup(args)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return s
}

// ended is the exit code of a command that has stopped staying.
func (s *staying) ended(t *testing.T) int {
	t.Helper()
	select {
	case code := <-s.code:
		s.code <- code
		return code
	case <-time.After(60 * time.Second):
		t.Fatalf("the command still stays:\n%s", s.out)
		return 0
	}
}

func until(t *testing.T, what string, said *buffer, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen:\n%s", what, said)
		}
	}
}

// send runs one command of ygg run as a caller with no terminal and no token does.
func send(args ...string) (int, string) {
	var out buffer
	c := &command{ctx: context.Background(), in: strings.NewReader(""), out: &out, err: &out,
		environ: func() []string { return []string{"PATH=" + os.Getenv("PATH")} }}
	defer c.closeCredentials()
	code := c.runGroup(args)
	return code, out.String()
}

// source is a credential command of the test: it gives the made-up token and counts its runs.
type source struct{ path, count string }

func newSource(t *testing.T) source {
	t.Helper()
	dir := t.TempDir()
	s := source{filepath.Join(dir, "tool"), filepath.Join(dir, "count")}
	programtest.Write(t, s.path, "#!/bin/sh\necho run >>'"+s.count+"'\necho "+madeUpToken+"\n")
	return s
}

func (s source) runs(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(s.count)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "run")
}

// waitingRun is a run of a tracker item that waits at design-gate, whose tracker's token comes from a command. The
// tracker takes no update, so that each command sends the kept one, with the token.
type waitingRun struct {
	dir, config, id, runDir string
	source                  source
	first                   *staying
}

func startWaiting(t *testing.T, build string) waitingRun {
	t.Helper()
	// The tracker repeats the token in what it says, which ygg keeps out of its output.
	dir, config := itemProject(t, map[string]string{"describe": describeWith(canAll), "get": getAns(),
		"update": strings.Replace(updateDown, `"down"`, `"down, asked with `+madeUpToken+`"`, 1)})
	s := newSource(t)
	put(t, config, strings.Replace(read(t, config), "token_env: MY_TOKEN", "token: { command: ["+s.path+"] }", 1))
	w := waitingRun{dir: dir, config: config, source: s}
	w.first = stayFor(t, build, "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7")
	until(t, "the wait", w.first.out, func() bool {
		entries, _ := os.ReadDir(filepath.Join(dir, ".factory", "runs"))
		if len(entries) != 1 {
			return false
		}
		w.id = entries[0].Name()
		w.runDir = run.Dir(dir, w.id)
		_, ok := waiter.Until(w.runDir)
		return ok
	})
	return w
}

func (w waitingRun) state(t *testing.T) *run.State {
	t.Helper()
	s, err := run.LoadStateToRead(w.runDir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (w waitingRun) answer(t *testing.T, verb string, more ...string) []string {
	t.Helper()
	s := w.state(t)
	return append([]string{verb, w.id, s.WaitsAt(), "--seen", s.Stop.Code, "--project", w.dir}, more...)
}

func (w waitingRun) stillWaits(t *testing.T) {
	t.Helper()
	if held, _ := waiter.Held(w.runDir); !held {
		t.Errorf("no process waits any more:\n%s", w.first.out)
	}
	select {
	case code := <-w.first.code:
		t.Errorf("the waiting command ended with %d:\n%s", code, w.first.out)
	default:
	}
}

// wantNoToken wants the made-up token in no file of dir.
func wantNoToken(t *testing.T, dir string) {
	t.Helper()
	find := func() (found []string) {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(path)
			if strings.Contains(string(data), madeUpToken) {
				found = append(found, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	if got := find(); len(got) != 0 {
		t.Errorf("the token is in %v", got)
	}
	planted := filepath.Join(dir, "planted")
	put(t, planted, "a "+madeUpToken+" here")
	if len(find()) != 1 {
		t.Error("the token that was planted was not found")
	}
	if err := os.Remove(planted); err != nil {
		t.Fatal(err)
	}
}

func TestOneSourceRun(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, "")
	sent := len(w.first.out.String())
	for i, next := range []string{"spec-gate", "plan-gate", "feature-gate"} {
		gate := w.state(t).WaitsAt()
		code, out := send(w.answer(t, "approve")...)
		if strings.Contains(out, madeUpToken) || strings.Contains(w.first.out.String(), madeUpToken) {
			t.Error("the token is in what was printed")
		}
		if code != ExitStopped || !strings.Contains(out, "stopped at approval point "+next) {
			t.Fatalf("answer %d at %s: exit %d:\n%s", i+1, gate, code, out)
		}
	}
	if got := w.source.runs(t); got != 1 {
		t.Errorf("the source ran %d times, want 1", got)
	}
	if got := len(w.first.out.String()); got != sent {
		t.Errorf("an answer printed to the waiting command's own output:\n%s", w.first.out.String()[sent:])
	}
	// A refused answer returns 2, and the process still waits.
	code, out := send("approve", w.id, w.state(t).WaitsAt(), "--seen", "00000000", "--project", w.dir)
	if code != ExitRefused || !strings.Contains(out, "is not the code") {
		t.Errorf("a wrong code: exit %d:\n%s", code, out)
	}
	w.stillWaits(t)
	wantNoToken(t, w.runDir)
}

func TestItGivesTheRunBack(t *testing.T) {
	t.Parallel()
	// taken has the sender take the run over, and stay in the place of the process that waited.
	taken := func(t *testing.T, w waitingRun, args ...string) {
		t.Helper()
		sender := stayFor(t, "", args...)
		if code := w.first.ended(t); code != ExitStopped {
			t.Errorf("the first command: exit %d", code)
		}
		until(t, "the new wait", sender.out, func() bool {
			_, ok := waiter.Until(w.runDir)
			return ok && w.state(t).Status == run.StatusStopped && w.state(t).WaitsAt() == "spec-gate"
		})
		code, out := send(w.answer(t, "approve")...)
		if code != ExitStopped {
			t.Errorf("an answer to the new process: exit %d:\n%s%s", code, out, sender.out)
		}
	}
	t.Run("another build", func(t *testing.T) {
		t.Parallel()
		w := startWaiting(t, "an older ygg")
		taken(t, w, w.answer(t, "approve")...)
		if got := w.source.runs(t); got != 2 {
			t.Errorf("the source ran %d times, want one for each process", got)
		}
	})
	t.Run("another command for the tracker's token", func(t *testing.T) {
		t.Parallel()
		w := startWaiting(t, "")
		other := newSource(t)
		put(t, w.config, strings.Replace(read(t, w.config), w.source.path, other.path, 1))
		taken(t, w, w.answer(t, "approve")...)
		if first, second := w.source.runs(t), other.runs(t); first != 1 || second != 1 {
			t.Errorf("the sources ran %d and %d times, want 1 and 1", first, second)
		}
	})
	for name, change := range map[string]func(t *testing.T, w waitingRun) []string{
		"an added role that the sender has no source for": func(t *testing.T, w waitingRun) []string {
			// The planner becomes a role that needs a credential, which the waiting process was never given.
			lines := strings.Split(read(t, w.config), "\n")
			for i, line := range lines {
				if strings.HasPrefix(strings.TrimSpace(line), "planner:") {
					lines[i] = "  planner: { agent: opencode, model: made-up/model }"
				}
			}
			body := strings.Join(lines, "\n")
			put(t, w.config, "sandbox:\n  engine: unix:///nonexistent/podman.sock\n"+strings.ReplaceAll(body, "turns: ", "usd: 1, turns: "))
			return w.answer(t, "approve")
		},
		"a source that fails at an answer": func(t *testing.T, w waitingRun) []string {
			put(t, w.config, strings.Replace(read(t, w.config), "["+w.source.path+"]", `["false"]`, 1))
			return w.answer(t, "approve")
		},
		"a source that fails at a resume": func(t *testing.T, w waitingRun) []string {
			put(t, w.config, strings.Replace(read(t, w.config), "["+w.source.path+"]", `["false"]`, 1))
			return []string{"resume", w.id, "--project", w.dir}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := startWaiting(t, "")
			args := change(t, w)
			before := runFiles(t, w.runDir)
			code, out := send(args...)
			if code != ExitRefused || !strings.Contains(out, "goes on waiting") {
				t.Errorf("exit %d:\n%s", code, out)
			}
			if runFiles(t, w.runDir) != before {
				t.Error("run.json or the ledger changed")
			}
			w.stillWaits(t)
		})
	}
	t.Run("a retry that is refused once the run is taken over leaves a process that waits", func(t *testing.T) {
		t.Parallel()
		w := startWaiting(t, "")
		sender := stayFor(t, "", "retry", w.id, "no-such-task", "--project", w.dir)
		w.first.ended(t)
		until(t, "the new wait", sender.out, func() bool { _, ok := waiter.Until(w.runDir); return ok })
		if code, out := send(w.answer(t, "approve")...); code != ExitStopped {
			t.Errorf("an answer to the new process: exit %d:\n%s", code, out)
		}
		sender.stop()
		if code := sender.ended(t); code != ExitRefused {
			t.Errorf("the retry: exit %d:\n%s", code, sender.out)
		}
	})
	t.Run("a command that takes over stays also when nothing had it stay", func(t *testing.T) {
		t.Parallel()
		w := startWaiting(t, "")
		ctx, cancel := context.WithCancel(context.Background())
		said := &buffer{}
		c := &command{ctx: ctx, in: strings.NewReader(""), out: said, err: said,
			environ: func() []string { return []string{"PATH=" + os.Getenv("PATH")} }}
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer c.closeCredentials()
			c.runGroup([]string{"resume", w.id, "--project", w.dir})
		}()
		t.Cleanup(func() { cancel(); <-done })
		w.first.ended(t)
		until(t, "the new wait", said, func() bool { _, ok := waiter.Until(w.runDir); return ok })
	})
	t.Run("a resume takes the run over", func(t *testing.T) {
		t.Parallel()
		w := startWaiting(t, "")
		sender := stayFor(t, "", "resume", w.id, "--project", w.dir)
		w.first.ended(t)
		until(t, "the new wait", sender.out, func() bool { _, ok := waiter.Until(w.runDir); return ok })
		if got := w.source.runs(t); got != 2 {
			t.Errorf("the source ran %d times, want 2", got)
		}
	})
}

// held holds the lock of an answer that is worked on, as while another answer runs, and lets it go after a while.
func held(t *testing.T, runDir string) (letGo func()) {
	t.Helper()
	release, err := lock.Take(filepath.Join(runDir, "work.lock"))
	if err != nil {
		t.Fatal(err)
	}
	return sync.OnceFunc(release)
}

func TestASenderThatWaitsBehindAnotherAnswer(t *testing.T) {
	t.Parallel()
	t.Run("says so", func(t *testing.T) {
		t.Parallel()
		w := startWaiting(t, "")
		letGo := held(t, w.runDir)
		defer letGo()
		sender := stayFor(t, "", w.answer(t, "approve")...)
		until(t, "the word that it waits", sender.out, func() bool { return strings.Contains(sender.out.String(), "works on another answer") })
		letGo()
		if code := sender.ended(t); code != ExitStopped {
			t.Errorf("exit %d:\n%s", code, sender.out)
		}
	})
	t.Run("says to look at the disk when its answer stays untaken", func(t *testing.T) {
		t.Parallel()
		w := startWaiting(t, "")
		path := filepath.Join(w.runDir, "work.lock") // a folder there lets no answer be taken
		if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
			t.Fatal(err)
		}
		sender := stayFor(t, "", w.answer(t, "approve")...)
		until(t, "the word that it is not taken", sender.out, func() bool {
			return strings.Contains(sender.out.String(), "has not taken the answer yet. If this stays so, see whether the disk is full. Ctrl-C takes it back.")
		})
		sender.stop()
		if code := sender.ended(t); code != ExitFailed || !strings.Contains(sender.out.String(), "was not taken") {
			t.Errorf("Ctrl-C: exit %d:\n%s", code, sender.out)
		}
		if n := strings.Count(sender.out.String(), "has not taken"); n != 1 {
			t.Errorf("said %d times", n)
		}
	})
	t.Run("a takeover waits for it a while", func(t *testing.T) {
		t.Parallel()
		w := startWaiting(t, "")
		letGo := held(t, w.runDir)
		defer letGo()
		sender := stayFor(t, "", "resume", w.id, "--project", w.dir)
		until(t, "the second run of the source", sender.out, func() bool { return w.source.runs(t) == 2 })
		time.Sleep(100 * time.Millisecond) // it meets the answer that is worked on
		letGo()
		w.first.ended(t)
		until(t, "the new wait", sender.out, func() bool { _, ok := waiter.Until(w.runDir); return ok })
	})
}

// A process can begin to wait while a command takes the run over: the command says why it does not wait then.
func TestASecondWaiterSaysSo(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, "")
	said, never := &buffer{}, newSource(t)
	f := &schema.Factory{Credentials: map[string]schema.CredentialSource{schema.CredentialClaude: {Command: []string{never.path}}}}
	c := &command{ctx: context.Background(), out: said, err: said, waits: &waits{poll: 5 * time.Millisecond},
		left:   &leftStop{id: w.id, place: runcopy.Place{Dir: w.dir, Project: w.dir}, wait: time.Hour},
		holder: credentials.New(f, []string{"PATH=" + os.Getenv("PATH")}, io.Discard, false)}
	defer c.closeCredentials()
	c.stay()
	// The command that stays runs no credential's command from then on.
	if _, err := c.holder.Get(context.Background(), schema.CredentialClaude); !errors.Is(err, credentials.ErrSealed) || never.runs(t) != 0 {
		t.Errorf("Get() = %v, %d run(s), want ErrSealed", err, never.runs(t))
	}
	if !strings.Contains(said.String(), "another process began to wait for run "+w.id) {
		t.Errorf("said:\n%s", said)
	}
	w.stillWaits(t)
}

func TestARaisedCapLetsTheRunGoOn(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "budget:\n  per_run: { tokens: 2500, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n")
	first := stayFor(t, "", "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
	w := waitingRun{dir: dir, first: first}
	until(t, "the wait", first.out, func() bool {
		entries, _ := os.ReadDir(filepath.Join(dir, ".factory", "runs"))
		if len(entries) != 1 {
			return false
		}
		w.id = entries[0].Name()
		w.runDir = run.Dir(dir, w.id)
		_, ok := waiter.Until(w.runDir)
		return ok
	})
	if code, out := send(w.answer(t, "approve")...); code != ExitStopped || !strings.Contains(out, "budget-cap") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	put(t, config, strings.Replace(read(t, config), "tokens: 2500", "tokens: 50000", 1))
	code, out := send(w.answer(t, "approve")...)
	if strings.Contains(out, "budget-cap") || code != ExitStopped && code != ExitDone {
		t.Errorf("with the cap raised: exit %d:\n%s", code, out)
	}
}

func TestWhatWorksWhileARunWaits(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, "")
	free := func(when string) {
		t.Helper()
		for _, path := range []string{filepath.Join(w.runDir, "lock"), run.RunsLock(w.dir)} {
			if held, known := lock.HeldOrUnknown(path); held || !known {
				t.Errorf("%s: %s is held", when, path)
			}
		}
	}
	free("while the run waits")
	if code, out := send("clean", "--project", w.dir, "--config", w.config, "--apply"); code != ExitDone {
		t.Errorf("clean: exit %d:\n%s", code, out)
	}
	if code, out := send("push", w.id, "--project", w.dir); strings.Contains(out, "lock") || strings.Contains(out, "is running") {
		t.Errorf("push: exit %d:\n%s", code, out)
	}
	w.stillWaits(t)
	if code, out := send("start", "--disposable-clone", "--project", w.dir, "--config", w.config, "--graph", toyRealm(t), "--item", "B-7"); code != ExitStopped {
		t.Errorf("a second run: exit %d:\n%s", code, out)
	}
	w.stillWaits(t)
	free("after a second run")
	code, out := send("rm", w.id, "--project", w.dir, "--level", "run", "--apply", "--no-containers")
	if code != ExitDone {
		t.Fatalf("rm: exit %d:\n%s", code, out)
	}
	w.first.ended(t)
	if _, err := os.Stat(w.runDir); !os.IsNotExist(err) {
		t.Errorf("the run's folder is there after rm: %v", err)
	}
}

// waitFor leaves a process waiting for the run id of dir, which stands at a stop.
func waitFor(t *testing.T, dir, id string) waitingRun {
	t.Helper()
	w := waitingRun{dir: dir, id: id, runDir: run.Dir(dir, id)}
	w.first = stayFor(t, "", "resume", id, "--project", dir)
	until(t, "the wait", w.first.out, func() bool { _, ok := waiter.Until(w.runDir); return ok })
	return w
}

// The decisions file, the flags between two parts, --config and --mode reach the process that waits as they were given.
func TestWhatAnAnswerCarriesArrives(t *testing.T) {
	t.Parallel()
	t.Run("between two parts", func(t *testing.T) {
		t.Parallel()
		dir, id, _, merge := waitsBeforeAPart(t, "The page is up.")
		w := waitFor(t, dir, id)
		merge()
		code, out := send(w.answer(t, "approve", "--note", "I asked the team.")...)
		if code != ExitStopped || !strings.Contains(out, "Your note was kept") || !strings.Contains(out, "Wait until this is live") {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		w.stillWaits(t)
		code, out = send(w.answer(t, "approve", "--live", "repos/web", "--part", "repos/api")...)
		if code != ExitStopped && code != ExitDone || strings.Contains(out, "refused") {
			t.Errorf("with what is live said: exit %d:\n%s", code, out)
		}
		if ledger := read(t, filepath.Join(w.runDir, "ledger.jsonl")); !strings.Contains(ledger, "part_live") {
			t.Errorf("the ledger lacks what was answered:\n%s", ledger)
		}
	})
	t.Run("the config and the mode", func(t *testing.T) {
		t.Parallel()
		w := startWaiting(t, "")
		other := filepath.Join(t.TempDir(), "factory.yaml")
		put(t, other, read(t, w.config))
		file := filepath.Join(t.TempDir(), "decisions.json")
		put(t, file, `{"decisions":[{"id":"the-team","text":"Use the warm palette."}]}`)
		if code, out := send(w.answer(t, "approve", "--config", other, "--mode", "key-points", "--decisions", file)...); code != ExitDone {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		if s := w.state(t); s.ConfigPath != other || string(s.Mode) != "key-points" {
			t.Errorf("the run went on with %s in %s mode", s.ConfigPath, s.Mode)
		}
		if ledger := read(t, filepath.Join(w.runDir, "ledger.jsonl")); !strings.Contains(ledger, "Use the warm palette.") {
			t.Errorf("the ledger lacks the decision:\n%s", ledger)
		}
		w.first.ended(t) // a run that is done is waited for no more
	})
}

// The bytes of the config that was asked about are the ones that every later read of the answer gets.
func TestTheConfigAskedAboutIsTheOneUsed(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, "")
	w.first.stop()
	w.first.ended(t)
	other := newSource(t)
	ctx, cancel := context.WithCancel(context.Background())
	said := &buffer{}
	c := &command{ctx: ctx, in: strings.NewReader(""), out: said, err: said, waits: &waits{poll: 5 * time.Millisecond},
		environ: func() []string { return []string{"PATH=" + os.Getenv("PATH")} }}
	c.asked = func() { put(t, w.config, strings.Replace(read(t, w.config), w.source.path, other.path, 1)) }
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer c.closeCredentials()
		c.runGroup([]string{"resume", w.id, "--project", w.dir})
	}()
	t.Cleanup(func() { cancel(); <-done })
	until(t, "the wait", said, func() bool { _, ok := waiter.Until(w.runDir); return ok })
	before := runFiles(t, w.runDir)
	code, out := send(w.answer(t, "approve")...)
	if code != ExitRefused || !strings.Contains(out, "changed after ygg checked it") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if runFiles(t, w.runDir) != before || other.runs(t) != 0 {
		t.Errorf("the answer was taken, or the new command ran %d time(s)", other.runs(t))
	}
}

// Any program of the user can post to the mailbox: what arrives there is checked as the flags of a command are.
func TestAnAnswerThatNoCommandWouldSendIsRefused(t *testing.T) {
	t.Parallel()
	w := startWaiting(t, "")
	gate, code := w.state(t).WaitsAt(), w.state(t).Stop.Code
	for name, c := range map[string]struct {
		answer waiter.Answer
		says   string
	}{
		"overrule with no reason":   {waiter.Answer{Verb: "reject", Overrule: "f1"}, "--overrule needs --reason"},
		"overrule with an approval": {waiter.Answer{Verb: "approve", Overrule: "f1"}, "--overrule goes with a rejection"},
		"a note of two lines":       {waiter.Answer{Verb: "approve", Note: "a\nb"}, "one line of text"},
		"part flags elsewhere":      {waiter.Answer{Verb: "approve", Live: []string{"repos/api"}}, "answer the approval point part-done"},
		"another verb":              {waiter.Answer{Verb: "retry"}, "no approve and no reject"},
	} {
		a := c.answer
		a.Gate, a.Seen, a.Build = gate, code, thisBuild()
		var said buffer
		before := runFiles(t, w.runDir)
		reply, err := waiter.Send(context.Background(), w.runDir, a, &said, &said, 5*time.Millisecond)
		if err != nil || reply.Code != ExitRefused || !strings.Contains(said.String(), c.says) {
			t.Errorf("%s: %+v, %v:\n%s", name, reply, err, &said)
		}
		if runFiles(t, w.runDir) != before {
			t.Errorf("%s: the run changed", name)
		}
	}
	w.stillWaits(t)
}
