package waiter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/lock"
)

const poll = time.Millisecond

const someID = "00112233445566aa"

// fake is a run that waits at a stop, and the clock that its waiting process reads.
type fake struct {
	mu     sync.Mutex
	dir    string
	now    time.Time
	code   string
	waits  bool
	length time.Duration
	ran    []Answer
	do     func(Answer, io.Writer, io.Writer) Outcome
	before func()        // Waiter.beforeTake
	up     time.Duration // what the clock that is never set says, over the start
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{dir: t.TempDir(), now: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC), code: "0123abcd", waits: true, length: time.Hour}
	put(t, filepath.Join(f.dir, "run.json"), "{}")
	return f
}

func (f *fake) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *fake) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fake) pass(d time.Duration) { f.set(func() { f.now = f.now.Add(d) }) }

func (f *fake) runs() []Answer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Answer(nil), f.ran...)
}

func (f *fake) waiter() *Waiter {
	start := time.Now()
	return &Waiter{Dir: f.dir, Poll: poll, Now: f.clock, beforeTake: f.before,
		up: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return start.Add(f.up)
		},
		Stop: func() (Stop, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			_, err := os.Stat(filepath.Join(f.dir, "run.json"))
			return Stop{Code: f.code, For: f.length}, f.waits && err == nil
		},
		Do: func(_ context.Context, a Answer, out, errw io.Writer) Outcome {
			f.mu.Lock()
			f.ran = append(f.ran, a)
			do := f.do
			f.mu.Unlock()
			if do != nil {
				return do(a, out, errw)
			}
			return Outcome{}
		}}
}

// start has the waiting process of f wait, and returns when it holds its lock. ended gives what Wait returned.
func (f *fake) start(t *testing.T) (ended chan error) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	ended = make(chan error, 2)
	done, ready := make(chan struct{}), make(chan struct{})
	w := f.waiter()
	w.Ready = func() { close(ready) }
	go func() {
		defer close(done)
		ended <- w.Wait(ctx)
	}()
	t.Cleanup(func() { stop(); <-done })
	select {
	case <-ready:
	case err := <-ended:
		t.Fatalf("Wait() = %v before it was ready", err)
	}
	return ended
}

type sent struct {
	reply     Reply
	out, errw string
	err       error
}

func send(dir string, a Answer) sent {
	var o, e bytes.Buffer
	reply, err := Send(context.Background(), dir, a, &o, &e, poll)
	return sent{reply, o.String(), e.String(), err}
}

func sending(dir string, a Answer) chan sent {
	c := make(chan sent, 1)
	go func() { c <- send(dir, a) }()
	return c
}

func mustEnd(t *testing.T, ended chan error) {
	t.Helper()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatalf("Wait() = %v", err)
		}
		ended <- nil // for a second look
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting process did not end")
	}
}

func stillWaits(t *testing.T, f *fake, ended chan error) {
	t.Helper()
	time.Sleep(20 * poll)
	select {
	case err := <-ended:
		t.Fatalf("the waiting process ended: %v", err)
	default:
	}
	if held, _ := Held(f.dir); !held {
		t.Fatal("nothing holds waiter.lock")
	}
}

// pretend holds waiter.lock as a waiting process that takes nothing.
func pretend(t *testing.T, dir string) (end func()) {
	t.Helper()
	release, err := lock.Take(filepath.Join(dir, "waiter.lock"))
	if err != nil {
		t.Fatal(err)
	}
	made, err := lock.Take(filepath.Join(dir, "mailbox.lock"))
	if err != nil {
		t.Fatal(err)
	}
	made()
	return release
}

const standing = "mailbox.lock run.json waiter.json waiter.lock work.lock" // what a waiting process has in the run's folder

func TestTheMailbox(t *testing.T) {
	t.Parallel()
	t.Run("an answer arrives whole, and its sender gets what was printed and the exit code", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		f.do = func(_ Answer, out, errw io.Writer) Outcome {
			fmt.Fprint(out, "said\n")
			fmt.Fprint(errw, "warned\n")
			return Outcome{Code: 2}
		}
		ended := f.start(t)
		a := Answer{Verb: "approve", Gate: "part-done", Seen: "0123abcd", Config: "/c/factory.yaml", Mode: "key-points", Build: "b",
			Live: []string{"repos/api"}, Merged: map[string]string{"repos/api": "abc"}, Part: "repos/web", Decisions: []byte(`{"schema":"ygg.decisions/v1"}`)}
		s := send(f.dir, a)
		if s.err != nil || s.reply.Code != 2 || s.out != "said\n" || s.errw != "warned\n" {
			t.Fatalf("Send() = %+v", s)
		}
		got := f.runs()
		if len(got) != 1 {
			t.Fatalf("%d answers were run", len(got))
		}
		got[0].ID = ""
		if fmt.Sprintf("%+v", got[0]) != fmt.Sprintf("%+v", a) {
			t.Errorf("the waiting process got %+v, want %+v", got[0], a)
		}
		stillWaits(t, f, ended) // a refused answer leaves it waiting
		if got := strings.Join(names(t, f.dir), " "); got != standing {
			t.Errorf("the run's folder holds %s, want %s", got, standing)
		}
	})
	t.Run("a second answer while one is pending is refused", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		end := pretend(t, f.dir)
		first := sending(f.dir, Answer{Verb: "approve"})
		waitForFile(t, filepath.Join(f.dir, "answer.json"))
		if s := send(f.dir, Answer{Verb: "reject"}); !errors.Is(s.err, ErrPending) {
			t.Errorf("the second Send() = %v, want ErrPending", s.err)
		}
		if info, err := os.Stat(filepath.Join(f.dir, "answer.json")); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("answer.json: %v, %v, want mode 0600", info, err)
		}
		end()
		if s := <-first; !errors.Is(s.err, ErrNotTaken) {
			t.Errorf("Send() with the process gone = %v, want ErrNotTaken", s.err)
		}
		if _, err := os.Lstat(filepath.Join(f.dir, "answer.json")); err == nil {
			t.Error("the answer that was not taken was not withdrawn")
		}
	})
	t.Run("a process that ends after it took the answer", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		end := pretend(t, f.dir)
		first := sending(f.dir, Answer{Verb: "approve"})
		waitForFile(t, filepath.Join(f.dir, "answer.json"))
		if err := os.Remove(filepath.Join(f.dir, "answer.json")); err != nil {
			t.Fatal(err)
		}
		end()
		if s := <-first; !errors.Is(s.err, ErrMaybeTaken) {
			t.Errorf("Send() = %v, want ErrMaybeTaken", s.err)
		}
	})
	t.Run("with no waiting process nothing is left", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		if s := send(f.dir, Answer{Verb: "approve"}); !errors.Is(s.err, ErrNoWaiter) {
			t.Errorf("Send() = %v, want ErrNoWaiter", s.err)
		}
		if got := strings.Join(names(t, f.dir), " "); strings.Contains(got, "answer") {
			t.Errorf("left: %s", got)
		}
	})
	t.Run("leftovers go when a wait begins", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		for _, name := range []string{"answer.json", "answer.json.123.tmp", "end.json", "waiter.json.9.tmp", "result-" + someID + ".json",
			"answer-" + someID + ".out", "answer-" + someID + ".err"} {
			put(t, filepath.Join(f.dir, name), `{"id":"`+someID+`","verb":"approve","gate":"g"}`)
		}
		put(t, filepath.Join(f.dir, "answer-design.log"), "the run page's")
		ended := f.start(t)
		stillWaits(t, f, ended)
		if got, want := strings.Join(names(t, f.dir), " "), "answer-design.log "+standing; got != want {
			t.Errorf("the folder holds %s, want %s", got, want)
		}
		if len(f.runs()) != 0 {
			t.Errorf("a leftover was run: %+v", f.runs())
		}
	})
	outside := filepath.Join(t.TempDir(), "answer.json")
	good := `{"id":"` + someID + `","verb":"approve","gate":"g"}`
	put(t, outside, good)
	renamed := func(text string, mode os.FileMode) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			put(t, path+".x", text)
			if err := errors.Join(os.Chmod(path+".x", mode), os.Rename(path+".x", path)); err != nil {
				t.Error(err)
			}
		}
	}
	for name, place := range map[string]func(*testing.T, string){
		"a link": func(t *testing.T, path string) {
			if err := os.Symlink(outside, path); err != nil {
				t.Error(err)
			}
		},
		"a folder": func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Error(err)
			}
		},
		"one too large":             renamed(`{"id":"`+someID+`","verb":"approve","note":"`+strings.Repeat("a", MaxAnswer)+`"}`, 0o600),
		"one that others can write": renamed(good, 0o622),
		"no JSON":                   renamed(`approve`, 0o600),
		"an id that is a path":      renamed(`{"id":"../../x","verb":"approve"}`, 0o600),
	} {
		t.Run(name+" is not taken, and ends nothing", func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			ended := f.start(t)
			place(t, filepath.Join(f.dir, "answer.json"))
			if name != "no JSON" && name != "an id that is a path" { // a file that asks for the end has the same rules
				place(t, filepath.Join(f.dir, "end.json"))
			}
			stillWaits(t, f, ended)
			if len(f.runs()) != 0 {
				t.Errorf("it was run: %+v", f.runs())
			}
		})
	}
	t.Run("too large an answer is not posted", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		ended := f.start(t)
		if s := send(f.dir, Answer{Verb: "approve", Note: strings.Repeat("a", MaxAnswer)}); s.err == nil {
			t.Error("Send() took it")
		}
		stillWaits(t, f, ended)
	})
	t.Run("one waiting process for a run", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		ended := f.start(t)
		if err := f.waiter().Wait(context.Background()); !errors.Is(err, lock.ErrHeld) {
			t.Errorf("a second Wait() = %v, want lock.ErrHeld", err)
		}
		stillWaits(t, f, ended)
	})
}

func TestTakeover(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("an answer that is given back, and the takeover that follows", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		f.do = func(Answer, io.Writer, io.Writer) Outcome { return Outcome{GiveBack: true} }
		ended := f.start(t)
		if s := send(f.dir, Answer{Verb: "approve"}); s.err != nil || !s.reply.GiveBack {
			t.Fatalf("Send() = %+v, want the run given back", s)
		}
		stillWaits(t, f, ended)
		if err := Takeover(ctx, f.dir, func() error { return errors.New("another stop") }, poll); err == nil {
			t.Error("Takeover() took a run that the check refused")
		}
		stillWaits(t, f, ended)
		checked := false
		if err := Takeover(ctx, f.dir, func() error { checked = true; return nil }, poll); err != nil || !checked {
			t.Fatalf("Takeover() = %v, checked %v", err, checked)
		}
		if held, _ := Held(f.dir); held {
			t.Error("waiter.lock is held after Takeover() returned")
		}
		mustEnd(t, ended)
		if len(f.runs()) != 1 {
			t.Errorf("the end was run as an answer: %+v", f.runs())
		}
	})
	t.Run("with no waiting process it checks, and leaves nothing", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		checked := false
		if err := Takeover(ctx, f.dir, func() error { checked = true; return nil }, poll); err != nil || !checked {
			t.Fatalf("Takeover() = %v, checked %v", err, checked)
		}
		if got := strings.Join(names(t, f.dir), " "); strings.Contains(got, "end.json") {
			t.Errorf("left: %s", got)
		}
	})
	// The waiting process saw the answer and has yet to take it, and the takeover holds the mailbox: whether the process goes on
	// before or after the end is asked for, the answer stays untaken and its sender withdraws it.
	for name, early := range map[string]bool{"while the waiting process is about to take an answer": true, "while an answer is pending": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			seen, goOn := make(chan struct{}), make(chan struct{})
			var once sync.Once
			f.before = func() { once.Do(func() { close(seen); <-goOn }) }
			ended := f.start(t)
			answered := sending(f.dir, Answer{Verb: "approve"})
			<-seen
			if !early {
				go func() { waitForFile(t, filepath.Join(f.dir, "end.json")); close(goOn) }()
			}
			err := Takeover(ctx, f.dir, func() error {
				if early {
					close(goOn)
					time.Sleep(20 * poll) // the process meets the held mailbox
				}
				return nil
			}, poll)
			if err != nil {
				t.Fatal(err)
			}
			mustEnd(t, ended)
			if s := <-answered; !errors.Is(s.err, ErrNotTaken) {
				t.Errorf("Send() = %v, want ErrNotTaken", s.err)
			}
			if len(f.runs()) != 0 {
				t.Errorf("the answer was run: %+v", f.runs())
			}
		})
	}
	t.Run("while an answer is worked on it is refused", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		working, goOn := make(chan struct{}), make(chan struct{})
		f.do = func(Answer, io.Writer, io.Writer) Outcome { close(working); <-goOn; return Outcome{} }
		ended := f.start(t)
		answered := sending(f.dir, Answer{Verb: "approve"})
		<-working
		if err := Takeover(ctx, f.dir, func() error { return nil }, poll); !errors.Is(err, ErrBusy) {
			t.Errorf("Takeover() = %v, want ErrBusy", err)
		}
		close(goOn)
		if s := <-answered; s.err != nil {
			t.Errorf("Send() = %v", s.err)
		}
		stillWaits(t, f, ended)
	})
}

// Both sides begin at a time of their own: the answer is taken, or not taken, or finds no process, and never otherwise
// than its sender is told. Each of these has to have happened often enough for the turns to mean something.
func TestAnAnswerAndTheEnd(t *testing.T) {
	t.Parallel()
	const turns = 900
	var taken, notTaken, noWaiter, tookOver, busy int
	after := func(d time.Duration) { time.Sleep(rand.N(d)) }
	for i := range turns {
		f := newFake(t)
		f.before = func() { after(2 * time.Millisecond) }
		ended := f.start(t)
		done := make(chan error, 1)
		go func() {
			after(4 * time.Millisecond)
			if i%3 != 0 {
				f.pass(2 * time.Hour)
				done <- nil
				return
			}
			done <- Takeover(context.Background(), f.dir, func() error { after(2 * time.Millisecond); return nil }, poll)
		}()
		after(4 * time.Millisecond)
		s := send(f.dir, Answer{Verb: "approve"})
		switch err := <-done; {
		case err == nil && i%3 == 0:
			tookOver++
		case errors.Is(err, ErrBusy):
			busy++
		case err != nil:
			t.Fatalf("turn %d: Takeover() = %v", i, err)
		}
		ran := len(f.runs())
		switch {
		case s.err == nil && ran == 1:
			taken++
		case errors.Is(s.err, ErrNotTaken) && ran == 0:
			notTaken++
		case errors.Is(s.err, ErrNoWaiter) && ran == 0:
			noWaiter++
		default:
			t.Fatalf("turn %d: Send() = %v, and the answer was run %d time(s)", i, s.err, ran)
		}
		f.pass(2 * time.Hour) // an answer that changed no stop added no time
		mustEnd(t, ended)
		if len(f.runs()) != ran {
			t.Fatalf("turn %d: the answer was run after its sender returned", i)
		}
	}
	t.Logf("%d taken, %d not taken, %d no waiter; %d takeovers, %d busy", taken, notTaken, noWaiter, tookOver, busy)
	for name, n := range map[string]int{"taken": taken, "not taken": notTaken, "no waiter": noWaiter, "a takeover": tookOver} {
		if n < 10 {
			t.Errorf("%s happened %d time(s) in %d turns", name, n, turns)
		}
	}
}

// A takeover and a wait that begin at once both come to an end.
func TestATakeoverAsAWaitBegins(t *testing.T) {
	t.Parallel()
	for i := range 30 {
		f := newFake(t)
		unlock, err := lock.Take(filepath.Join(f.dir, "mailbox.lock"))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		ended, taken := make(chan error, 1), make(chan error, 1)
		go func() { ended <- f.waiter().Wait(ctx) }()
		go func() { taken <- Takeover(context.Background(), f.dir, func() error { return nil }, poll) }()
		time.Sleep(3 * poll)
		unlock()
		select {
		case err := <-taken:
			if err != nil {
				t.Fatalf("turn %d: Takeover() = %v", i, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("turn %d: the takeover and the wait hold each other", i)
		}
		cancel()
		<-ended
	}
}

func TestASenderThatIsCancelled(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		taken bool
		want  error
	}{"with its answer pending": {false, ErrNotTaken}, "after the answer was taken": {true, ErrMaybeTaken}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			defer pretend(t, f.dir)()
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				_, err := Send(ctx, f.dir, Answer{Verb: "approve"}, io.Discard, io.Discard, poll)
				done <- err
			}()
			path := filepath.Join(f.dir, "answer.json")
			waitForFile(t, path)
			free := func() {}
			if c.taken { // and is worked on
				work, err := lock.Take(filepath.Join(f.dir, "work.lock"))
				if err != nil {
					t.Fatal(err)
				}
				free = sync.OnceFunc(work)
				defer free()
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			cancel()
			if c.taken { // it asks to stop the work, and follows on until no result can come any more
				for asked := 0; asked == 0; time.Sleep(poll) {
					names, _ := filepath.Glob(filepath.Join(f.dir, "stop-*.json"))
					asked = len(names)
				}
				free()
			}
			if err := <-done; !errors.Is(err, c.want) || !errors.Is(err, context.Canceled) {
				t.Errorf("Send() = %v, want %v and context.Canceled", err, c.want)
			}
			if _, err := os.Lstat(path); err == nil {
				t.Error("the answer is still there")
			}
		})
	}
}

func TestNoPendingAnswerIsTakenAfterTheEnd(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.before = cancel // the end is asked for between the look at the answer and its taking
	ready := make(chan struct{})
	w := f.waiter()
	w.Ready = func() { close(ready) }
	ended := make(chan error, 1)
	go func() { ended <- w.Wait(ctx) }()
	<-ready
	answered := sending(f.dir, Answer{Verb: "approve"})
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Errorf("Wait() = %v", err)
	}
	if s := <-answered; !errors.Is(s.err, ErrNotTaken) && !errors.Is(s.err, ErrNoWaiter) {
		t.Errorf("Send() = %v", s.err)
	}
	if len(f.runs()) != 0 {
		t.Errorf("it was run: %+v", f.runs())
	}
}

// The run's folder is removed while the process waits, as by ygg run rm: the removal works, and nothing is made again.
func TestTheRunIsRemoved(t *testing.T) {
	t.Parallel()
	for i := range 200 {
		f := newFake(t)
		ended := f.start(t)
		if err := os.RemoveAll(f.dir); err != nil {
			t.Fatalf("turn %d: the removal: %v", i, err)
		}
		mustEnd(t, ended)
		if _, err := os.Lstat(f.dir); err == nil {
			t.Fatalf("turn %d: the folder is there again, with %v", i, names(t, f.dir))
		}
	}
	t.Run("a removal that stops halfway, with run.json still there, ends the wait", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		ended := f.start(t)
		if err := os.Remove(filepath.Join(f.dir, "waiter.lock")); err != nil {
			t.Fatal(err)
		}
		mustEnd(t, ended)
	})
	t.Run("a sender makes no file again in a folder that is being removed", func(t *testing.T) {
		t.Parallel()
		for i := range 1500 {
			f := newFake(t)
			end := pretend(t, f.dir)
			answered := sending(f.dir, Answer{Verb: "approve"})
			waitForFile(t, filepath.Join(f.dir, "answer.json"))
			if err := os.RemoveAll(f.dir); err != nil {
				t.Fatalf("turn %d: the removal: %v", i, err)
			}
			<-answered
			end()
			if _, err := os.Lstat(f.dir); err == nil {
				t.Fatalf("turn %d: the folder is there again, with %v", i, names(t, f.dir))
			}
		}
	})
	t.Run("with no stop and no answer it ends without the mailbox", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		ended := f.start(t)
		unlock, err := lock.Take(filepath.Join(f.dir, "mailbox.lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		f.set(func() { f.waits = false })
		mustEnd(t, ended)
	})
	t.Run("a sender whose run goes says that the answer may have been taken", func(t *testing.T) {
		t.Parallel()
		for _, what := range []string{"run.json", ""} {
			f := newFake(t)
			end := pretend(t, f.dir)
			answered := sending(f.dir, Answer{Verb: "approve"})
			waitForFile(t, filepath.Join(f.dir, "answer.json"))
			if err := os.RemoveAll(filepath.Join(f.dir, what)); err != nil {
				t.Fatal(err)
			}
			select {
			case s := <-answered:
				if !errors.Is(s.err, ErrMaybeTaken) {
					t.Errorf("without %q: Send() = %v", what, s.err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("without %q: the sender still waits", what)
			}
			end()
		}
	})
	t.Run("a sender does not make the mailbox lock", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		defer pretend(t, f.dir)()
		if err := os.Remove(filepath.Join(f.dir, "mailbox.lock")); err != nil {
			t.Fatal(err)
		}
		if s := send(f.dir, Answer{Verb: "approve"}); !errors.Is(s.err, ErrNoWaiter) {
			t.Errorf("Send() = %v", s.err)
		}
		if got := strings.Join(names(t, f.dir), " "); got != "run.json waiter.lock" {
			t.Errorf("the folder holds %s", got)
		}
	})
	t.Run("nothing is made for a run that is gone", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		defer pretend(t, f.dir)()
		if err := os.Remove(filepath.Join(f.dir, "run.json")); err != nil {
			t.Fatal(err)
		}
		if s := send(f.dir, Answer{Verb: "approve"}); !errors.Is(s.err, ErrNoWaiter) {
			t.Errorf("Send() = %v", s.err)
		}
		if err := Takeover(context.Background(), f.dir, func() error { return nil }, poll); err == nil {
			t.Error("Takeover() took it")
		}
		if got := strings.Join(names(t, f.dir), " "); got != "mailbox.lock waiter.lock" {
			t.Errorf("the folder holds %s", got)
		}
	})
}

func TestWhatIsNoAnswer(t *testing.T) {
	t.Parallel()
	good := `{"id":"` + someID + `","verb":"approve","gate":"g"}`
	outside := filepath.Join(t.TempDir(), "answer.json")
	put(t, outside, good)
	for name, place := range map[string]func(string) error{
		"a link":   func(path string) error { return os.Symlink(outside, path) },
		"a folder": func(path string) error { return os.Mkdir(path, 0o700) },
		"a pipe":   func(path string) error { return syscall.Mkfifo(path, 0o600) },
		"one that others can write": func(path string) error {
			return errors.Join(os.WriteFile(path, []byte(good), 0o600), os.Chmod(path, 0o622))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			for _, file := range []string{"answer.json", "waiter.json", "result-" + someID + ".json"} {
				path := filepath.Join(f.dir, file)
				if err := place(path); err != nil {
					t.Fatal(err)
				}
				if _, ok := read(path); ok {
					t.Errorf("read() took %s", file)
				}
			}
			defer pretend(t, f.dir)()
			returns(t, "Until", func() {
				if until, ok := Until(f.dir); ok {
					t.Errorf("Until() = %v", until)
				}
			})
			returns(t, "resultIn", func() {
				if reply, ok := resultIn(filepath.Join(f.dir, "result-"+someID+".json")); ok {
					t.Errorf("resultIn() = %+v", reply)
				}
			})
			// The sender is told what is in the way, and nothing of it is removed.
			returns(t, "Send", func() {
				s := send(f.dir, Answer{Verb: "approve"})
				if s.err == nil || errors.Is(s.err, ErrPending) || !strings.Contains(s.err.Error(), filepath.Join(f.dir, "answer.json")) {
					t.Errorf("Send() = %v, want an error that names answer.json", s.err)
				}
			})
			if _, err := os.Lstat(filepath.Join(f.dir, "answer.json")); err != nil {
				t.Errorf("it was removed: %v", err)
			}
		})
	}
	t.Run("a file of another user", func(t *testing.T) {
		t.Parallel()
		info, err := os.Lstat(outside)
		if err != nil {
			t.Fatal(err)
		}
		if !ownedAndSmall(info) || ownedAndSmall(others{info}) {
			t.Error("the owner is not looked at")
		}
	})
	t.Run("what a wait begins with removes no link and no pipe", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		path := filepath.Join(f.dir, "answer.json")
		if err := os.Symlink(outside, path); err != nil {
			t.Fatal(err)
		}
		f.start(t)
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("the link was removed: %v", err)
		}
	})
}

// others is a file's info as another user's.
type others struct{ fs.FileInfo }

func (o others) Sys() any {
	st := *o.FileInfo.Sys().(*syscall.Stat_t)
	st.Uid++
	return &st
}

func returns(t *testing.T, what string, do func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); do() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s() does not return", what)
	}
}

// A sender that is cancelled is told what became of its answer.
func TestWhatACancelledSenderHears(t *testing.T) {
	t.Parallel()
	t.Run("the result, when the answer has ended", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		defer pretend(t, f.dir)()
		put(t, filepath.Join(f.dir, "result-"+someID+".json"), `{"code":4}`)
		if reply, err := withdraw(f.dir, someID, poll); err != nil || reply.Code != 4 {
			t.Errorf("withdraw() = %+v, %v", reply, err)
		}
	})
	t.Run("not taken, before it posted", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		defer pretend(t, f.dir)()
		unlock, err := lock.Take(filepath.Join(f.dir, "mailbox.lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err = Send(ctx, f.dir, Answer{Verb: "approve"}, io.Discard, io.Discard, poll)
		if !errors.Is(err, ErrNotTaken) || !errors.Is(err, context.Canceled) {
			t.Errorf("Send() = %v", err)
		}
	})
	t.Run("the first of two, worked on, leaves the second alone", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		working, goOn := make(chan struct{}), make(chan struct{})
		var once sync.Once
		f.do = func(Answer, io.Writer, io.Writer) Outcome {
			once.Do(func() { close(working); <-goOn })
			return Outcome{Code: 4}
		}
		f.start(t)
		ctx, cancel := context.WithCancel(context.Background())
		one := make(chan error, 1)
		go func() {
			_, err := Send(ctx, f.dir, Answer{Gate: "one"}, io.Discard, io.Discard, poll)
			one <- err
		}()
		<-working
		two := sending(f.dir, Answer{Gate: "two"})
		waitForFile(t, filepath.Join(f.dir, "answer.json"))
		cancel() // it asks to stop the work, and follows it to its result
		for asked := 0; asked == 0; time.Sleep(poll) {
			names, _ := filepath.Glob(filepath.Join(f.dir, "stop-*.json"))
			asked = len(names)
		}
		close(goOn)
		if err := <-one; err != nil {
			t.Errorf("the first: %v", err)
		}
		if s := <-two; s.err != nil || s.reply.Code != 4 {
			t.Errorf("the second: %+v", s)
		}
	})
}

// What an answer needs is made before the answer goes, and what was made goes again when the rest can't be.
func TestAnAnswerThatCannotBeTaken(t *testing.T) {
	t.Parallel()
	for _, inTheWay := range []string{"answer-" + someID + ".out", "answer-" + someID + ".err", "work.lock"} {
		t.Run(inTheWay, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			ended := f.start(t)
			path := filepath.Join(f.dir, inTheWay)
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(f.dir, "answer.json"), `{"id":"`+someID+`","verb":"approve","gate":"g"}`)
			stillWaits(t, f, ended)
			if _, err := os.Lstat(filepath.Join(f.dir, "answer.json")); err != nil || len(f.runs()) != 0 {
				t.Errorf("the answer is not pending: %v, %d run", err, len(f.runs()))
			}
			if strings.HasSuffix(inTheWay, ".err") { // the .out of each try goes again
				returns(t, "the look for a .out that is gone", func() {
					for {
						if _, err := os.Lstat(filepath.Join(f.dir, "answer-"+someID+".out")); errors.Is(err, fs.ErrNotExist) {
							return
						}
					}
				})
			}
		})
	}
	t.Run("one that is no answer goes, and a sender can post", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		ended := f.start(t)
		put(t, filepath.Join(f.dir, "answer.json"), "no answer")
		stillWaits(t, f, ended)
		if s := send(f.dir, Answer{Verb: "approve"}); s.err != nil {
			t.Errorf("Send() = %v", s.err)
		}
	})
	t.Run("a sender waits while its answer is worked on", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		f.do = func(Answer, io.Writer, io.Writer) Outcome { time.Sleep(20 * poll); return Outcome{Code: 4} }
		f.start(t)
		if s := send(f.dir, Answer{Verb: "approve"}); s.err != nil || s.reply.Code != 4 {
			t.Errorf("Send() = %+v", s)
		}
	})
}

// A takeover holds the mailbox until the process is gone, and one that is cancelled takes its word back.
func TestATakeoverHoldsTheMailbox(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	defer pretend(t, f.dir)()
	ctx, cancel := context.WithCancel(context.Background())
	took := make(chan error, 1)
	go func() { took <- Takeover(ctx, f.dir, func() error { return nil }, poll) }()
	path := filepath.Join(f.dir, "end.json")
	waitForFile(t, path)
	for range 20 {
		if unlock, err := lock.Take(filepath.Join(f.dir, "mailbox.lock")); !errors.Is(err, lock.ErrHeld) {
			t.Errorf("the mailbox is free while the process is asked to end: %v", err)
			unlock()
			break
		}
	}
	cancel()
	if err := <-took; !errors.Is(err, context.Canceled) {
		t.Errorf("Takeover() = %v", err)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Error("end.json stays")
	}
}

// Where it can't be told whether a process waits, a sender does not say that none does.
func TestASenderThatCannotTell(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root reads any folder")
	}
	f := newFake(t)
	if err := os.Chmod(f.dir, 0); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chmod(f.dir, 0o700); err != nil {
			t.Error(err)
		}
	}()
	if s := send(f.dir, Answer{Verb: "approve"}); s.err == nil || errors.Is(s.err, ErrNoWaiter) {
		t.Errorf("Send() = %v", s.err)
	}
}

// What cannot be written, as on a full disk, ends no wait. A folder that takes no new file stands in for it.
func TestWhatCannotBeWritten(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root writes into any folder")
	}
	shut := func(t *testing.T, dir string) (open func()) {
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Error(err)
		}
		open = func() {
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Error(err)
			}
		}
		t.Cleanup(open)
		return open
	}
	t.Run("the files for what an answer prints", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		shutNow := make(chan func(), 1)
		var once sync.Once
		f.before = func() { once.Do(func() { shutNow <- shut(t, f.dir) }) }
		ended := f.start(t)
		answered := sending(f.dir, Answer{Verb: "approve"})
		open := <-shutNow
		stillWaits(t, f, ended)
		if _, err := os.Lstat(filepath.Join(f.dir, "answer.json")); err != nil || len(f.runs()) != 0 {
			t.Errorf("the answer is not pending: %v, %d run", err, len(f.runs()))
		}
		open()
		if s := <-answered; s.err != nil || len(f.runs()) != 1 {
			t.Errorf("Send() = %v once it can be written, %d run", s.err, len(f.runs()))
		}
	})
	t.Run("a link at waiter.json is not followed", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		outside := filepath.Join(t.TempDir(), "kept")
		put(t, outside, "kept")
		done := make(chan func(), 1)
		f.do = func(Answer, io.Writer, io.Writer) Outcome {
			f.set(func() { f.code = "4567cdef" })
			path := filepath.Join(f.dir, "waiter.json")
			if err := errors.Join(os.Remove(path), os.Symlink(outside, path)); err != nil {
				t.Error(err)
			}
			done <- shut(t, f.dir)
			return Outcome{}
		}
		ended := f.start(t)
		answered := sending(f.dir, Answer{Verb: "approve"})
		open := <-done
		stillWaits(t, f, ended)
		<-answered
		if data, err := os.ReadFile(outside); err != nil || string(data) != "kept" {
			t.Errorf("the file that the link leads to: %q, %v", data, err)
		}
		open()
	})
	for name, code := range map[string]string{"the result": "0123abcd", "the time of a new stop": "4567cdef"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			opened := make(chan func(), 1)
			f.do = func(Answer, io.Writer, io.Writer) Outcome {
				f.set(func() { f.code = code })
				opened <- shut(t, f.dir)
				return Outcome{}
			}
			ended := f.start(t)
			answered := sending(f.dir, Answer{Verb: "approve"})
			open := <-opened
			stillWaits(t, f, ended)
			if s := <-answered; !errors.Is(s.err, ErrMaybeTaken) {
				t.Errorf("Send() = %v, want ErrMaybeTaken", s.err)
			}
			if until, ok := Until(f.dir); code != "0123abcd" && ok {
				t.Errorf("Until() = %v, the time of the stop before", until)
			}
			open()
		})
	}
}

func TestItEnds(t *testing.T) {
	t.Parallel()
	t.Run("at the time, by a clock that jumps", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		ended := f.start(t)
		if until, ok := Until(f.dir); !ok || !until.Equal(f.clock().Add(time.Hour)) {
			t.Errorf("Until() = %v, %v", until, ok)
		}
		f.pass(59 * time.Minute)
		stillWaits(t, f, ended)
		f.pass(time.Minute)
		mustEnd(t, ended)
		if _, ok := Until(f.dir); ok {
			t.Error("Until() still says a time")
		}
	})
	t.Run("a time that no process holds is not believed", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		put(t, filepath.Join(dir, "waiter.json"), `{"until":"2026-12-28T11:00:00Z"}`)
		if until, ok := Until(dir); ok {
			t.Errorf("Until() = %v", until)
		}
	})
	t.Run("the time begins at each stop, and a refused answer adds none", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		ended := f.start(t)
		f.pass(50 * time.Minute)
		if s := send(f.dir, Answer{Verb: "approve"}); s.err != nil {
			t.Fatal(s.err)
		}
		f.pass(10 * time.Minute)
		mustEnd(t, ended)

		g := newFake(t)
		g.do = func(Answer, io.Writer, io.Writer) Outcome { // the run worked, and stopped again
			g.set(func() { g.now = g.now.Add(5 * time.Hour); g.code = "4567cdef" })
			return Outcome{}
		}
		ended = g.start(t)
		if s := send(g.dir, Answer{Verb: "approve"}); s.err != nil {
			t.Fatal(s.err)
		}
		stillWaits(t, g, ended)
		if until, _ := Until(g.dir); !until.Equal(g.clock().Add(time.Hour)) {
			t.Errorf("Until() = %v after a new stop", until)
		}
		g.pass(time.Hour)
		mustEnd(t, ended)
	})
	for name, change := range map[string]func(*fake){
		"the stop is gone":                  func(f *fake) { f.code = "4567cdef" },
		"the run is done, failed or paused": func(f *fake) { f.waits = false },
	} {
		t.Run("when "+name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			ended := f.start(t)
			f.set(func() { change(f) })
			mustEnd(t, ended)
		})
	}
	t.Run("when the run's folder is gone", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		ended := f.start(t)
		if err := os.RemoveAll(f.dir); err != nil {
			t.Fatal(err)
		}
		mustEnd(t, ended)
		if _, err := os.Lstat(f.dir); err == nil {
			t.Error("the folder was made again")
		}
	})
	t.Run("when its own work left no stop", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		f.do = func(Answer, io.Writer, io.Writer) Outcome { f.set(func() { f.waits = false }); return Outcome{} }
		ended := f.start(t)
		if s := send(f.dir, Answer{Verb: "approve"}); s.err != nil {
			t.Fatal(s.err)
		}
		mustEnd(t, ended)
	})
	t.Run("at the time, also when the clock is set back", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		ended := f.start(t)
		f.set(func() { f.now, f.up = f.now.Add(-24*time.Hour), 59*time.Minute })
		stillWaits(t, f, ended)
		f.set(func() { f.up = time.Hour })
		mustEnd(t, ended)
	})
	t.Run("by the wall clock the time has no monotonic reading", func(t *testing.T) {
		t.Parallel()
		if now := (&Waiter{}).now().String(); strings.Contains(now, "m=") {
			t.Errorf("now() = %s", now)
		}
	})
	t.Run("when an answer ran after someone else changed the stop", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		f.before = func() { f.set(func() { f.code = "4567cdef" }) }
		ended := f.start(t)
		if s := send(f.dir, Answer{Verb: "approve"}); s.err != nil {
			t.Fatal(s.err)
		}
		mustEnd(t, ended)
	})
	t.Run("when an answer is given back after the run stopped again", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		f.do = func(Answer, io.Writer, io.Writer) Outcome {
			f.set(func() { f.code = "4567cdef" })
			return Outcome{GiveBack: true}
		}
		ended := f.start(t)
		if s := send(f.dir, Answer{Verb: "approve"}); s.err != nil || !s.reply.GiveBack {
			t.Fatalf("Send() = %+v", s)
		}
		mustEnd(t, ended)
	})
	t.Run("a wait of 0 begins none", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		f.length = 0
		if err := f.waiter().Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := names(t, f.dir); len(got) != 1 {
			t.Errorf("left: %v", got)
		}
	})
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Error(err)
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	for range 10000 {
		if _, err := os.Lstat(path); err == nil {
			return
		}
		time.Sleep(poll)
	}
	t.Errorf("%s did not come", path)
}

// A process that does not end is said once, and a takeover that is stopped then does not claim that it goes on.
func TestATakeoverOfAProcessThatDoesNotEnd(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, name := range []string{runFile, mailboxLock} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	release, err := lock.Take(filepath.Join(dir, lockFile)) // a wait that looks at nothing
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	said := 0
	err = Takeover(ctx, dir, func() error { return nil }, time.Millisecond, Notice{After: 10 * time.Millisecond, Say: func(bool) {
		said++
		time.AfterFunc(30*time.Millisecond, cancel)
	}})
	if !errors.Is(err, ErrEndAsked) || !errors.Is(err, context.Canceled) || said != 1 {
		t.Errorf("said %d times, and %v", said, err)
	}
	if _, err := os.Stat(filepath.Join(dir, endFile)); err == nil {
		t.Error("the end is still asked for")
	}
}

// A sender that is told to stop has the work cancelled and hears its result; one whose terminal is gone leaves it at work.
func TestASenderStopsTheWork(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		cause   error
		stopped bool
	}{"told to stop": {errors.New("interrupt signal received"), true}, "hung up": {errors.New("hangup signal received"), false}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			working, ended := make(chan struct{}), make(chan bool, 1)
			goOn := make(chan struct{})
			w := f.waiter()
			w.Do = func(ctx context.Context, _ Answer, _, _ io.Writer) Outcome {
				close(working)
				select {
				case <-ctx.Done():
					ended <- true
				case <-goOn:
					ended <- false
				}
				return Outcome{Code: 7}
			}
			wait, stop := context.WithCancel(context.Background())
			ready, done := make(chan struct{}), make(chan struct{})
			w.Ready = func() { close(ready) }
			go func() { defer close(done); _ = w.Wait(wait) }()
			t.Cleanup(func() { stop(); <-done })
			<-ready
			ctx, cancel := context.WithCancelCause(context.Background())
			result := make(chan sent, 1)
			go func() {
				reply, err := Send(ctx, f.dir, Answer{Verb: "approve"}, io.Discard, io.Discard, poll)
				result <- sent{reply: reply, err: err}
			}()
			<-working
			cancel(c.cause)
			s := <-result
			if !c.stopped {
				if !errors.Is(s.err, ErrMaybeTaken) {
					t.Errorf("Send() = %v", s.err)
				}
				time.Sleep(10 * poll)
				close(goOn)
			} else if s.err != nil || s.reply.Code != 7 {
				t.Errorf("Send() = %+v, %v", s.reply, s.err)
			}
			if got := <-ended; got != c.stopped {
				t.Errorf("the work was cancelled: %t, want %t", got, c.stopped)
			}
		})
	}
}

// A stop that was asked for and never taken goes with the next wait.
func TestAStopIsSweptWithTheLeftovers(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	left := filepath.Join(f.dir, stopName("0123456789abcdef"))
	put(t, left, "{}")
	f.start(t)
	until(t, "the sweep", func() bool { _, err := os.Lstat(left); return errors.Is(err, fs.ErrNotExist) })
}

// A sender that is told to stop asks for no stop when nobody is at work on its answer, or the run's folder is gone.
func TestNoStopIsAskedOfNobody(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ working, gone bool }{"nobody works": {false, false}, "the run is gone": {true, true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFake(t)
			release, err := lock.Take(filepath.Join(f.dir, lockFile)) // a process waits, as far as a sender can tell
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(release)
			put(t, filepath.Join(f.dir, "mailbox.lock"), "")
			ctx, cancel := context.WithCancel(context.Background())
			result := make(chan error, 1)
			go func() {
				_, err := Send(ctx, f.dir, Answer{Verb: "approve"}, io.Discard, io.Discard, poll)
				result <- err
			}()
			until(t, "the answer", func() bool { _, err := os.Lstat(filepath.Join(f.dir, answerFile)); return err == nil })
			// Taken, as by a process that then does nothing more.
			if err := os.Remove(filepath.Join(f.dir, answerFile)); err != nil {
				t.Fatal(err)
			}
			if c.working {
				done, err := lock.Take(filepath.Join(f.dir, workLock))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(done)
			}
			if c.gone {
				if err := os.Remove(filepath.Join(f.dir, runFile)); err != nil {
					t.Fatal(err)
				}
			}
			cancel()
			select {
			case err = <-result:
			case <-time.After(10 * time.Second):
				t.Fatal("the sender follows on")
			}
			if !errors.Is(err, ErrMaybeTaken) {
				t.Errorf("Send() = %v", err)
			}
			if left, _ := filepath.Glob(filepath.Join(f.dir, "stop-*")); len(left) != 0 {
				t.Errorf("a stop was asked for: %v", left)
			}
		})
	}
}

// until waits for what another goroutine brings about.
func until(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !done(); time.Sleep(poll) {
		if time.Now().After(end) {
			t.Fatal("no " + what)
		}
	}
}

// A stop that is asked for as the work ends is taken by nobody: the sender removes it with the result.
func TestAStopThatNobodyTookGoesWithTheResult(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	for _, name := range []string{lockFile, workLock} { // a process waits and works, as far as a sender can tell
		release, err := lock.Take(filepath.Join(f.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}
	put(t, filepath.Join(f.dir, "mailbox.lock"), "")
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan sent, 1)
	go func() {
		reply, err := Send(ctx, f.dir, Answer{Verb: "approve"}, io.Discard, io.Discard, poll)
		result <- sent{reply: reply, err: err}
	}()
	var a Answer
	until(t, "answer", func() (ok bool) { a, ok = read(filepath.Join(f.dir, answerFile)); return ok })
	if err := os.Remove(filepath.Join(f.dir, answerFile)); err != nil {
		t.Fatal(err)
	}
	cancel()
	stop := filepath.Join(f.dir, stopName(a.ID))
	until(t, "stop", func() bool { _, err := os.Lstat(stop); return err == nil })
	put(t, filepath.Join(f.dir, "result-"+a.ID+".json"), `{"code":7}`)
	if s := <-result; s.err != nil || s.reply.Code != 7 {
		t.Errorf("Send() = %+v, %v", s.reply, s.err)
	}
	if _, err := os.Lstat(stop); err == nil {
		t.Error("the request to stop is left")
	}
}
