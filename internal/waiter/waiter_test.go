package waiter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	before func() // Waiter.beforeTake
}

func newFake(t *testing.T) *fake {
	t.Helper()
	return &fake{dir: t.TempDir(), now: time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC), code: "0123abcd", waits: true, length: time.Hour}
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
	return &Waiter{Dir: f.dir, Poll: poll, Now: f.clock, beforeTake: f.before,
		Stop: func() (Stop, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return Stop{Code: f.code, For: f.length}, f.waits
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
	return release
}

const standing = "mailbox.lock waiter.json waiter.lock work.lock" // what a waiting process has in the run's folder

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

func TestAnAnswerAndTheEnd(t *testing.T) {
	t.Parallel()
	taken := 0
	for i := range 1000 {
		f := newFake(t)
		ended := f.start(t)
		late := make(chan struct{})
		go func() {
			defer close(late)
			f.pass(2 * time.Hour)
		}()
		if i%2 == 0 {
			<-late
		}
		s := send(f.dir, Answer{Verb: "approve"})
		<-late
		ran := len(f.runs())
		switch {
		case s.err == nil && ran == 1:
			taken++
		case (errors.Is(s.err, ErrNoWaiter) || errors.Is(s.err, ErrNotTaken)) && ran == 0:
		default:
			t.Fatalf("turn %d: Send() = %v, and the answer was run %d time(s)", i, s.err, ran)
		}
		f.pass(2 * time.Hour) // an answer that changed no stop added no time
		mustEnd(t, ended)
		if len(f.runs()) != ran {
			t.Fatalf("turn %d: the answer was run after its sender returned", i)
		}
	}
	t.Logf("%d of 1000 were taken", taken)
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
	t.Run("a wait of 0 begins none", func(t *testing.T) {
		t.Parallel()
		f := newFake(t)
		f.length = 0
		if err := f.waiter().Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := names(t, f.dir); len(got) != 0 {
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
