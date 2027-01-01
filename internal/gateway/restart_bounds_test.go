package gateway

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/odin/internal/programtest"
)

// inTime runs do and fails the test when it does not return: a hang is the fault looked for.
func inTime(t *testing.T, what string, do func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); do() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("still waiting after 5 s: %s", what)
	}
}

// released ends the clients that hang, after the test.
func (w *world) released(t *testing.T) {
	t.Cleanup(func() {
		w.mu.Lock()
		all := slices.Clone(w.release)
		w.mu.Unlock()
		for _, r := range all {
			r()
		}
	})
}

// short gives a gateway limits that a test can wait for.
func short(o oneOptions) oneOptions {
	o.startWait, o.closing, o.ending = 100*time.Millisecond, 200*time.Millisecond, 200*time.Millisecond
	return o
}

func always(int) bool { return true }

func TestAClientThatNeverEnds(t *testing.T) {
	t.Parallel()
	t.Run("never ready", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.mute, w.hangs = always, always
		w.released(t)
		inTime(t, "Open", func() {
			_, err := openOne(t.Context(), short(w.options()))
			if !errors.Is(err, ErrGivenUp) || !strings.Contains(err.Error(), "not ready within 100ms") {
				t.Errorf("Open() = %v", err)
			}
		})
		if w.started() != 3 || len(w.networks) != 0 {
			t.Errorf("%d starts; networks left %v", w.started(), w.networks)
		}
	})
	t.Run("never ready, and an interrupt", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.mute, w.hangs = always, always
		w.released(t)
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		defer cancel()
		inTime(t, "Open", func() {
			if _, err := openOne(ctx, short(w.options())); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Open() = %v", err)
			}
		})
	})
	t.Run("at a restart", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		second := func(n int) bool { return n > 1 }
		w.mute, w.hangs = second, second
		w.released(t)
		g := open(t, short(w.options()))
		w.end(1)
		until(t, "it gives up", func() bool { return closed(g.GivenUp()) })
		if w.started() != 4 {
			t.Errorf("%d starts", w.started())
		}
		inTime(t, "Close", func() { _ = g.Close() })
	})
	t.Run("at Close", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.hangs = always
		w.released(t)
		g := open(t, short(w.options()))
		inTime(t, "Close", func() {
			if err := g.Close(); err == nil || !strings.Contains(err.Error(), "did not end") {
				t.Errorf("Close() = %v", err)
			}
		})
		if len(w.networks) != 0 {
			t.Errorf("the network is left: %v", w.networks)
		}
	})
	t.Run("a start that never returns, at Close", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		hold := make(chan struct{})
		t.Cleanup(func() { close(hold) })
		w.starter = func(n int) error {
			if n > 1 {
				<-hold
			}
			return nil
		}
		g := open(t, short(w.options()))
		w.end(1)
		until(t, "the second start", func() bool { return w.started() == 2 })
		inTime(t, "Close", func() {
			if err := g.Close(); err == nil {
				t.Error("Close() says nothing of the restart that did not end")
			}
		})
	})
}

func TestAContainerThatIsNotRemoved(t *testing.T) {
	t.Parallel()
	removals := func(w *world, name string) (n int) {
		for _, c := range w.calls() {
			if c == "remove "+name {
				n++
			}
		}
		return n
	}
	const first = "ygg-gateway-20261225-100000-abc123-0"

	w := newWorld()
	g := open(t, w.options())
	w.mu.Lock()
	w.unremove = 1
	w.mu.Unlock()
	w.restart(t, 1)
	if err := g.Close(); err != nil || removals(w, first) != 2 || len(w.running) != 0 {
		t.Errorf("Close() = %v; %d removals, left %v", err, removals(w, first), w.running)
	}

	w = newWorld()
	g = open(t, w.options())
	w.mu.Lock()
	w.unremove = 100
	w.mu.Unlock()
	w.restart(t, 1)
	err := g.Close()
	if err == nil || !strings.Contains(err.Error(), first) || !strings.Contains(err.Error(), "made-up removal failure") {
		t.Errorf("Close() = %v", err)
	}
}

func TestAGatewayThatDiesBeforeItsAddress(t *testing.T) {
	t.Parallel()
	const raw = "Error: no such container made-up"
	die := func(w *world, n int) {
		w.end(n)
		w.mu.Lock()
		delete(w.running, "ygg-gateway-20261225-100000-abc123-"+strconv.Itoa(n-1))
		w.mu.Unlock()
	}

	w := newWorld()
	w.addr = func(n int) (string, error) {
		if n == 1 {
			die(w, 1)
			return "", errors.New(raw)
		}
		return "10.89.0.3", nil
	}
	g := open(t, w.options())
	w.restart(t, 2)
	w.mu.Lock()
	if w.starts[2].Address != "10.89.0.3" {
		t.Errorf("the restart takes %q", w.starts[2].Address)
	}
	w.mu.Unlock()
	_ = g.Close()

	w = newWorld() // it dies before the second look at its network
	w.looked = func() {
		if w.started() == 1 && slices.Contains(w.calls(), "ready") {
			die(w, 1)
		}
	}
	open(t, w.options())
	if w.started() != 2 {
		t.Errorf("%d starts", w.started())
	}

	w = newWorld()
	w.addr = func(int) (string, error) { return "", errors.New("\x1b[31m" + raw + "\nof two lines\u202e") }
	_, err := openOne(t.Context(), w.options())
	// The engine's words are there, as one line that no terminal acts on.
	const cleaned = "the engine gave no address for it: [31m" + raw + " of two lines)"
	if !errors.Is(err, ErrGivenUp) || !strings.Contains(err.Error(), cleaned) {
		t.Errorf("Open() = %v", err)
	}
	if w.started() != 3 || len(w.running) != 0 || len(w.networks) != 0 {
		t.Errorf("%d starts; left %v %v", w.started(), w.running, w.networks)
	}
}

func TestASessionOfTheNewGatewayDidNotMeetTheEnd(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		if key == "begin" && w.started() == 1 {
			return // the first gateway ends before its begun
		}
		good(w, key, value, say)
	}
	g := open(t, w.options())
	got := make(chan *Session, 1)
	go func() {
		s, err := g.Begin(context.Background(), "claude-code", []string{"m"})
		if err != nil {
			t.Error(err)
		}
		got <- s
	}()
	until(t, "its begin", func() bool {
		return slices.ContainsFunc(w.sent(1), func(l string) bool { return strings.HasPrefix(l, `{"begin"`) })
	})
	w.end(1)
	s := <-got
	if s == nil {
		t.FailNow()
	}
	if r := s.Finish(t.Context()); r.Died != nil {
		t.Errorf("the report of a session of the new gateway: %+v", r)
	}
}

func TestARestartThatStaysUp(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	o.retryWait = time.Hour // none comes after a gateway that had been ready
	g := open(t, o)
	for n := 1; n <= 2; n++ {
		w.restart(t, n)
		until(t, "it is ready", g.up)
	}
	time.Sleep(50 * time.Millisecond)
	if !g.up() || w.started() != 3 {
		t.Errorf("up %v after %d starts", g.up(), w.started())
	}
	begin(t, g)
}

func TestTheWaitAfterAStartThatFailed(t *testing.T) {
	t.Parallel()
	if d := (Options{}).withDefaults(); d.retryWait != time.Second || d.closing != 30*time.Second {
		t.Errorf("the defaults: %s and %s", d.retryWait, d.closing)
	}
	fail := func(int) error { return errors.New("made-up engine failure") }
	gaps := func(w *world) (out []time.Duration) {
		w.mu.Lock()
		defer w.mu.Unlock()
		for i := 1; i < len(w.at); i++ {
			out = append(out, w.at[i].Sub(w.at[i-1]))
		}
		return out
	}

	w := newWorld()
	w.starter = fail
	o := w.options()
	o.retryWait = 100 * time.Millisecond
	_, _ = openOne(t.Context(), o)
	if d := gaps(w); len(d) != 2 || d[0] < 100*time.Millisecond || d[1] < 200*time.Millisecond {
		t.Errorf("between the first starts: %s", d)
	}
	for failed, want := range map[int]time.Duration{1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second, 9: 4 * time.Second} {
		if got := backoff(time.Second, failed); got != want {
			t.Errorf("after %d failed starts: %s", failed, got)
		}
	}

	w = newWorld()
	w.starter = fail
	o = w.options()
	o.retryWait = time.Hour
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	inTime(t, "Open", func() {
		if _, err := openOne(ctx, o); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Open() interrupted in a wait = %v", err)
		}
	})

	w = newWorld()
	w.starter = func(n int) error {
		if n > 1 {
			return errors.New("made-up engine failure")
		}
		return nil
	}
	o = w.options()
	o.retryWait = time.Hour
	g := open(t, o)
	w.end(1)
	until(t, "the second start", func() bool { return w.started() == 2 })
	time.Sleep(20 * time.Millisecond)
	inTime(t, "Close", func() {
		if err := g.Close(); err != nil {
			t.Errorf("Close() in a wait = %v", err)
		}
	})
	if w.started() != 2 {
		t.Errorf("%d starts", w.started())
	}
}

func TestOpenNeedsTheResumeCommand(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	o.Resume = ""
	if g, err := openOne(t.Context(), o); err == nil {
		_ = g.Close()
		t.Error("Open() took no command to resume with")
	}
	if len(w.calls()) != 0 {
		t.Errorf("the engine ran %q", w.calls())
	}
}

// What follows holds what the restart already does, and nothing else would show its loss.
func TestGuardsOfARestart(t *testing.T) {
	t.Parallel()
	t.Run("an ended session is not sent again", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		g := open(t, w.options())
		s := begin(t, g)
		s.over.Store(true) // its End waits for the report
		w.restart(t, 1)
		for _, l := range w.sent(2) {
			if strings.HasPrefix(l, `{"begin"`) {
				t.Errorf("the new gateway got %s", l)
			}
		}
	})
	t.Run("a slot is freed once", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		o := w.options()
		o.Sessions = 2
		g := open(t, o)
		one := begin(t, g)
		begin(t, g)
		inTime(t, "forget", func() { g.forget(one); g.forget(one) })
		begin(t, g)
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if _, err := g.Begin(ctx, "claude-code", []string{"m"}); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a third session beside two: %v", err)
		}
	})
	t.Run("the addresses of now, and the old container removed first", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		o := w.options()
		o.refresh = 10 * time.Millisecond
		open(t, o)
		w.mu.Lock()
		w.addresses[0] = w.addresses[0].Next()
		w.mu.Unlock()
		const now = `{"addresses":["192.0.2.8"]}`
		until(t, "the new address", func() bool { return slices.Contains(w.sent(1), now) })
		w.restart(t, 1)
		if got := w.sent(2); got[1] != now {
			t.Errorf("the new gateway got %q", got)
		}
		calls := w.calls()
		removed := slices.Index(calls, "remove ygg-gateway-20261225-100000-abc123-0")
		started := -1
		for i, c := range calls {
			if c == "start" {
				started = i // the last
			}
		}
		if removed < 0 || removed > started {
			t.Errorf("the engine ran %q", calls)
		}
	})
	t.Run("no restart once Close began", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		g := open(t, w.options())
		g.cancel() // what Close does before it ends the gateway
		w.end(1)
		inTime(t, "the supervisor", func() { <-g.supervised })
		if w.started() != 1 {
			t.Errorf("%d starts", w.started())
		}
	})
	t.Run("a begin waits past its limit while the gateway is down", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.starter = func(n int) error {
			if n == 2 {
				time.Sleep(300 * time.Millisecond)
			}
			return nil
		}
		o := w.options()
		o.beginWait = 50 * time.Millisecond
		g := open(t, o)
		w.end(1)
		until(t, "the second start", func() bool { return w.started() == 2 })
		begin(t, g)
	})
}

func TestTheLogsFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "gateway.jsonl")
	w := newWorld()
	o := w.options()
	o.Log = path
	g := open(t, o)
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the log: %v %v", st, err)
	}
	w.mu.Lock()
	say := w.say
	w.mu.Unlock()
	for range 103 {
		say(`{"refused":{"name":"","path":"/v1/messages","status":401,"kind":"a placeholder"}}`)
	}
	s := begin(t, g) // what was said before is read now
	// Only the gateway's own form of these two goes into the log.
	long := strings.Repeat("a", 65)
	for _, v := range [][2]string{{"rate_limit_error", "allowed_warning"}, {"Some text of a server", "not now"}, {long, long[:33]}, {long[:64], long[:32]}} {
		say(`{"answered":{"name":"` + s.name + `","path":"/v1/messages","status":429,"type":"` + v[0] + `","ratelimit":"` + v[1] + `"}}`)
	}
	if _, err := s.End(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	lines, _ := logged(t, path)
	if rest := of(lines, "refused-rest", ""); len(rest) != 1 || rest[0]["n"] != 3.0 {
		t.Errorf("the last count: %v", rest)
	}
	var got []string
	for _, l := range of(lines, "ratelimit", s.name) {
		got = append(got, l["type"].(string)+" "+l["ratelimit"].(string))
	}
	want := []string{"rate_limit_error allowed_warning", "other other", "other other", long[:64] + " " + long[:32]}
	if !slices.Equal(got, want) {
		t.Errorf("type and ratelimit: %q, want %q", got, want)
	}

	// A second ygg adds to the file.
	o = newWorld().options()
	o.Log = path
	if err := open(t, o).Close(); err != nil {
		t.Fatal(err)
	}
	if again, _ := logged(t, path); len(again) < len(lines) {
		t.Errorf("the log was cut to %d lines", len(again))
	}

	w = newWorld()
	o = w.options()
	o.Log = "/dev/full" // every write fails
	g = open(t, o)
	w.restart(t, 1)
	if err := g.Close(); err == nil || !strings.Contains(err.Error(), "the gateway's log") {
		t.Errorf("Close() after a failed write = %v", err)
	}
}

func TestTheLogSaysThatItGaveUp(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.starter = func(int) error { return errors.New("made-up engine failure") }
	o := w.options()
	o.Log = filepath.Join(t.TempDir(), "gateway.jsonl")
	_, _ = openOne(t.Context(), o)
	lines, _ := logged(t, o.Log)
	if l := of(lines, "gave-up", ""); len(l) != 1 || l[0]["n"] != 3.0 || l[0]["reason"] != "made-up engine failure" {
		t.Errorf("the log: %v", lines)
	}
}

// The engine's client can leave a child that holds its pipes, which the end of the context does not end.
func TestTheEnginesClientThatLeavesAChild(t *testing.T) {
	t.Parallel()
	script := filepath.Join(t.TempDir(), "podman")
	programtest.Write(t, script, "#!/bin/sh\nsleep 8 &\nwait\n")
	run := runner(gleipnir.Engine{Podman: script, Env: []string{"PATH=/usr/bin:/bin"}})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	inTime(t, "the engine's call", func() {
		if _, err := run(ctx, "network", "rm", "made-up"); err == nil {
			t.Error("the call succeeded")
		}
	})
}

func TestAStartThatReturnsAfterClose(t *testing.T) {
	t.Parallel()
	const second = "ygg-gateway-20261225-100000-abc123-1"
	// The second start returns when the test says.
	held := func(closing time.Duration) (w *world, g *Gateway, release func()) {
		w = newWorld()
		hold := make(chan struct{})
		release = sync.OnceFunc(func() { close(hold) })
		t.Cleanup(release)
		w.starter = func(n int) error {
			if n > 1 {
				<-hold
			}
			return nil
		}
		o := w.options()
		if closing > 0 {
			o.closing = closing
		}
		g = open(t, o)
		w.end(1)
		until(t, "the second start", func() bool { return w.started() == 2 })
		return w, g, release
	}
	gone := func(w *world) {
		t.Helper()
		until(t, "the late gateway is removed", func() bool {
			w.mu.Lock()
			defer w.mu.Unlock()
			return !w.running[second]
		})
		if got := w.sent(2); len(got) != 0 {
			t.Errorf("a gateway that started after Close got %q", got)
		}
	}

	w, g, release := held(100 * time.Millisecond)
	inTime(t, "Close", func() { _ = g.Close() })
	release()
	gone(w)

	// One that comes back just after Close began holds it for no time.
	w, g, release = held(0)
	go func() { <-g.stop; release() }()
	inTime(t, "Close", func() {
		if err := g.Close(); err != nil {
			t.Errorf("Close() = %v", err)
		}
	})
	gone(w)
}

func TestASessionLearnsThatItGaveUp(t *testing.T) {
	t.Parallel()
	w := newWorld()
	later := func(n int) bool { return n > 1 }
	w.mute, w.hangs = later, later
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		if key == "end" && w.started() > 1 {
			return // a start that hangs says nothing
		}
		good(w, key, value, say)
	}
	w.released(t)
	o := short(w.options())
	o.endWait = 3 * time.Second
	g := open(t, o)
	s := begin(t, g)
	w.end(1)
	until(t, "the last start", func() bool { return w.started() == 4 })
	inTime(t, "End", func() {
		if _, err := s.End(t.Context()); !errors.Is(err, ErrGivenUp) {
			t.Errorf("End() at the last start = %v", err)
		}
	})
}

func TestAStartsCallsHaveALimit(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := short(w.options())
	var starts atomic.Int32
	o.start = func(ctx context.Context, e gleipnir.Engine, s gleipnir.Spec) (*process, error) {
		if starts.Add(1) == 2 {
			<-ctx.Done() // an engine that does not answer
			return nil, ctx.Err()
		}
		return w.start(ctx, e, s)
	}
	g := open(t, o)
	w.end(1)
	until(t, "a start after the one that did not return", func() bool { return starts.Load() == 3 && g.up() })
}

func TestAGoodStartEndsTheWaits(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.starter = func(n int) error {
		if n == 2 {
			return errors.New("made-up engine failure")
		}
		return nil
	}
	o := w.options()
	o.retryWait = 500 * time.Millisecond
	g := open(t, o)
	w.end(1)
	until(t, "the start after the failed one", func() bool { return w.started() == 3 && g.up() })
	at := time.Now()
	w.end(3) // the one that was ready
	until(t, "the next start", func() bool { return w.started() == 4 })
	if d := time.Since(at); d >= 500*time.Millisecond {
		t.Errorf("a gateway that had been ready was started again after %s", d)
	}
}

func TestTheLogsRestIsWrittenWhenTheGatewayEnds(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	o.Log = filepath.Join(t.TempDir(), "gateway.jsonl")
	g := open(t, o)
	w.mu.Lock()
	say := w.say
	w.mu.Unlock()
	for range 103 {
		say(`{"refused":{"name":"","path":"/v1/messages","status":401,"kind":"a placeholder"}}`)
	}
	begin(t, g) // what was said before is read now
	w.restart(t, 1)
	lines, _ := logged(t, o.Log) // before Close, which counts too
	if rest := of(lines, "refused-rest", ""); len(rest) != 1 || rest[0]["n"] != 3.0 {
		t.Errorf("the count at the gateway's end: %v", rest)
	}
}
