package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// clock is a time that the test sets.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func newClock() *clock { return &clock{at: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)} }

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.at }

func (c *clock) pass(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.at = c.at.Add(d) }

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not within 5 s: %s", what)
		}
	}
}

func (w *world) started() int { w.mu.Lock(); defer w.mu.Unlock(); return len(w.starts) }

// sent returns the lines that the start n, the first being 1, got, without the beats after the first.
func (w *world) sent(n int) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, l := range w.per[n-1] {
		if l != `{"beat":true}` || !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// end ends the start n, the first being 1.
func (w *world) end(n int) {
	w.mu.Lock()
	die := w.dying[n-1]
	w.mu.Unlock()
	die(1, "no line for too long")
}

// up waits until the start n got its beat.
func (w *world) up(t *testing.T, n int) {
	t.Helper()
	until(t, "a start with a beat", func() bool {
		return w.started() >= n && slices.Contains(w.sent(n), `{"beat":true}`)
	})
}

// restart ends the start n and waits for the next one.
func (w *world) restart(t *testing.T, n int) {
	t.Helper()
	w.end(n)
	w.up(t, n+1)
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func TestARestart(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	var mu sync.Mutex
	var said []string
	tokens := 0
	o.Say = func(s string) { mu.Lock(); defer mu.Unlock(); said = append(said, s) }
	o.Token = func(context.Context) (string, error) { tokens++; return madeUp, nil }
	g := open(t, o)
	live, over := begin(t, g), begin(t, g)
	if _, err := over.End(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.restart(t, 1)
	again := w.sent(2)
	want := []string{firstLine, `{"addresses":["192.0.2.7"]}`,
		`{"begin":{"placeholder":"` + live.placeholder + `","name":"` + live.name + `","program":"claude-code","models":["claude-sonnet-5"]}}`, `{"beat":true}`}
	if !slices.Equal(again, want) {
		t.Errorf("the new gateway got %q, want %q", again, want)
	}
	w.mu.Lock()
	first, second := w.starts[0], w.starts[1]
	w.mu.Unlock()
	if first.Address != "" || second.Address != "10.89.0.2" || second.Network != first.Network || second.Sessions != first.Sessions {
		t.Errorf("the starts: %+v then %+v", first, second)
	}
	if tokens != 1 {
		t.Errorf("the credential's command ran %d times", tokens)
	}
	mu.Lock()
	if len(said) != 1 || !strings.Contains(said[0], "no line for too long") || !strings.Contains(said[0], "again") {
		t.Errorf("the terminal got %q", said)
	}
	mu.Unlock()
	// No later answer followed, so the gateway's end is what the session met.
	if r := live.Finish(t.Context()); r.Died == nil || r.Gone != nil || r.Ended == nil {
		t.Errorf("the report after a restart: %+v", r)
	}

	// An answer of the new gateway says that the session went on.
	s := begin(t, g)
	w.restart(t, 2)
	w.mu.Lock()
	say := w.say
	w.mu.Unlock()
	say(`{"answered":{"name":"` + s.name + `","path":"/v1/messages","status":200}}`)
	until(t, "the answer", func() bool { g.mu.Lock(); defer g.mu.Unlock(); return s.seen.Last != nil })
	if r := s.Finish(t.Context()); r.Died != nil || r.Last == nil || r.Last.Status != 200 {
		t.Errorf("the report of a session that went on: %+v", r)
	}
}

// While the gateway is down, a begin waits for the next one, which gets it once, and an end does not wait.
func TestWhileItIsDown(t *testing.T) {
	t.Parallel()
	w := newWorld()
	hold := make(chan struct{})
	w.starter = func(n int) error {
		if n == 2 {
			<-hold
		}
		return nil
	}
	g := open(t, w.options())
	old := begin(t, g)
	w.end(1)
	until(t, "the second start", func() bool { return w.started() == 2 })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if r := old.Finish(ctx); r.Gone == nil || errors.Is(r.Gone, ErrGivenUp) {
		t.Errorf("an end while it is down: %+v", r)
	}
	got := make(chan *Session, 1)
	go func() {
		s, err := g.Begin(ctx, "claude-code", []string{"m"})
		if err != nil {
			t.Error(err)
		}
		got <- s
	}()
	select {
	case <-got:
		t.Fatal("a session began while the gateway was down")
	case <-time.After(100 * time.Millisecond):
	}
	close(hold)
	s := <-got
	if s == nil {
		t.FailNow()
	}
	var begins []string
	for _, l := range w.sent(2) {
		if strings.HasPrefix(l, `{"begin"`) {
			begins = append(begins, l)
		}
	}
	var b struct{ Begin beginLine }
	if len(begins) != 1 || json.Unmarshal([]byte(begins[0]), &b) != nil || b.Begin.Name != s.name {
		t.Errorf("the new gateway got the begins %q", begins)
	}
}

const (
	fault = ". This is a fault of the factory, and no attempt was spent. "
	held  = "Until the resume, a leaf may hold uncommitted work of its session. "
	then  = "Run: ygg doctor. Then: ygg run resume 20261225-100000-abc123"
	tail  = fault + held + then // of a run with a session that ran
)

func TestItGivesUp(t *testing.T) {
	t.Parallel()
	gaveUp := func(t *testing.T, w *world, g *Gateway, starts int, message string) {
		t.Helper()
		until(t, "it gives up", func() bool { return closed(g.GivenUp()) })
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := g.Begin(ctx, "claude-code", []string{"m"})
		if !errors.Is(err, ErrGivenUp) || err.Error() != message {
			t.Errorf("Begin() after it gave up = %v\nwant %s", err, message)
		}
		time.Sleep(20 * time.Millisecond)
		if w.started() != starts {
			t.Errorf("%d starts, want %d", w.started(), starts)
		}
	}

	t.Run("the fourth end in ten minutes", func(t *testing.T) {
		t.Parallel()
		w, c := newWorld(), newClock()
		o := w.options()
		o.now = c.now
		g := open(t, o)
		s := begin(t, g)
		for n := 1; n <= 3; n++ {
			w.restart(t, n)
			c.pass(time.Minute)
		}
		w.end(4)
		gaveUp(t, w, g, 4, "the gateway of claude ended 4 times in 10 minutes (last: no line for too long, exit code 1)"+tail)
		if r := s.Finish(t.Context()); !errors.Is(r.Gone, ErrGivenUp) {
			t.Errorf("the live session: %+v", r)
		}
	})

	t.Run("the tenth end of its life", func(t *testing.T) {
		t.Parallel()
		w, c := newWorld(), newClock()
		o := w.options()
		o.now = c.now
		g := open(t, o)
		for n := 1; n <= 9; n++ {
			c.pass(4 * time.Minute)
			w.restart(t, n)
		}
		c.pass(4 * time.Minute)
		if closed(g.GivenUp()) {
			t.Fatal("it gave up before its tenth end")
		}
		w.end(10)
		gaveUp(t, w, g, 10, "the gateway of claude ended 10 times in 40 minutes (last: no line for too long, exit code 1)"+fault+then)
	})

	t.Run("three failed first starts", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.starter = func(int) error { return errors.New("made-up engine failure") }
		_, err := openOne(t.Context(), w.options())
		want := "the gateway of claude ended 3 times in 1 minute (last: made-up engine failure)" + fault + then
		if !errors.Is(err, ErrGivenUp) || err.Error() != want {
			t.Errorf("Open() = %v\nwant %s", err, want)
		}
		if w.started() != 3 || len(w.networks) != 0 || len(w.running) != 0 {
			t.Errorf("%d starts; left %v %v", w.started(), w.networks, w.running)
		}
	})

	t.Run("the run's own command ends the message", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.starter = func(int) error { return errors.New("made-up engine failure") }
		o := w.options()
		o.Resume = "ygg run resume 20261225-100000-abc123 --project /made/up"
		if _, err := openOne(t.Context(), o); err == nil || !strings.HasSuffix(err.Error(), "Then: "+o.Resume) {
			t.Errorf("Open() = %v", err)
		}
	})

	t.Run("restarts that fail count as ends", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.starter = func(n int) error {
			if n > 1 {
				return errors.New("made-up engine failure")
			}
			return nil
		}
		g := open(t, w.options())
		w.end(1)
		gaveUp(t, w, g, 4, "the gateway of claude ended 4 times in 10 minutes (last: made-up engine failure)"+fault+then)
	})

	t.Run("a third first start that works", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.starter = func(n int) error {
			if n < 3 {
				return errors.New("made-up engine failure")
			}
			return nil
		}
		g := open(t, w.options())
		begin(t, g)
		if w.started() != 3 || closed(g.GivenUp()) {
			t.Errorf("%d starts", w.started())
		}
	})
}

func TestTheMemory(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	o.Sessions = 2
	g := open(t, o)
	one := begin(t, g)
	begin(t, g)
	w.restart(t, 1)
	// Gleipnir sizes the container by this: 128 MiB, and 128 MiB for each session.
	w.mu.Lock()
	for i, s := range w.starts {
		if s.Sessions != 2 {
			t.Errorf("start %d has %d sessions", i+1, s.Sessions)
		}
	}
	w.mu.Unlock()
	short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := g.Begin(short, "claude-code", []string{"m"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a third session at once: %v", err)
	}
	third := make(chan error, 1)
	go func() {
		_, err := g.Begin(context.Background(), "claude-code", []string{"m"})
		third <- err
	}()
	select {
	case err := <-third:
		t.Fatalf("a third session began beside two: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	_, _ = one.End(t.Context())
	select {
	case err := <-third:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the third session does not begin when one has ended")
	}

	o = newWorld().options()
	o.Sessions = 0
	if _, err := openOne(t.Context(), o); err == nil {
		t.Error("Open() with no session succeeded")
	}
}
