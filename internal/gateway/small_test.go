package gateway

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const smallSays = `{"small":{"model":"m","program":"pi","effort":"none","passed":true,"status":200,"size":9,"spent":{"tokens":null,"cost":null}}}`

func TestASmallRequest(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		if key == "small" {
			say(`{"small":{"model":"m","program":"pi","effort":"none","passed":false,"status":401,"confirms":true}}`) // not the answer
			say(strings.Replace(smallSays, `"m"`, `"n"`, 1))                                                          // of one that nobody waits for any more
			say(strings.Replace(smallSays, `"none"`, `"low"`, 1))
			say(smallSays)
			return
		}
		good(w, key, value, say)
	}
	o := w.options()
	o.Name = "openrouter"
	g := open(t, o)
	for range 2 {
		a, err := g.Small(t.Context(), "pi", "m", "off")
		if err != nil || a.Lost != 0 || a.Model != "m" || a.Effort != "none" || !a.Passed || a.Status != 200 || a.Confirms || a.Spent == nil || a.Spent.Tokens != nil || a.Spent.Cost != nil {
			t.Errorf("Small() = %+v, %v", a, err)
		}
	}
	if n := slices.Index(w.lines(), `{"small":{"model":"m","program":"pi","effort":"none"}}`); n < 0 {
		t.Errorf("ygg wrote %q", w.lines())
	}
	before := len(w.lines())
	for _, c := range [][2]string{{"claude-code", "m"}, {"pi", ""}} {
		if _, err := g.Small(t.Context(), c[0], c[1], ""); err == nil {
			t.Errorf("a small request of %q for %q was asked for", c[0], c[1])
		}
	}
	if got := w.lines()[before:]; slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, "small") }) {
		t.Errorf("ygg wrote %q", got)
	}
}

func TestASmallRequestWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	none := func(t *testing.T, change func(*oneOptions)) (*world, *Gateway) {
		w := newWorld()
		o := w.options()
		o.Name = "openrouter"
		if change != nil {
			change(&o)
		}
		return w, open(t, o)
	}
	asked := func(w *world) func() bool { return func() bool { return slices.Contains(w.keys(), "small") } }
	call := func(ctx context.Context, g *Gateway, lost int) chan error {
		out := make(chan error, 1)
		go func() {
			a, err := g.Small(ctx, "pi", "m", "")
			if a == nil && lost > 0 || a != nil && a.Lost != lost {
				t.Errorf("Small() = %+v; want %d lost", a, lost)
			}
			out <- err
		}()
		return out
	}
	t.Run("in time", func(t *testing.T) {
		t.Parallel()
		_, g := none(t, func(o *oneOptions) { o.smallWait = 20 * time.Millisecond })
		if err := <-call(t.Context(), g, 1); err == nil || !strings.Contains(err.Error(), "within 20ms") {
			t.Errorf("Small() = %v", err)
		}
	})
	again := func(t *testing.T, wait, before, start, answer time.Duration) {
		t.Parallel()
		w, g := none(t, func(o *oneOptions) { o.smallWait = wait })
		got := call(t.Context(), g, 1)
		until(t, "the line", asked(w))
		time.Sleep(before)
		w.mu.Lock()
		w.starter = func(int) error { time.Sleep(start); return nil }
		w.reply = func(w *world, key string, value map[string]any, say func(string)) {
			if key == "small" {
				time.Sleep(answer)
				say(strings.Replace(smallSays, `"none"`, `""`, 1))
				return
			}
			good(w, key, value, say)
		}
		w.mu.Unlock()
		w.end(1)
		if err := <-got; err != nil {
			t.Errorf("Small() = %v; want the answer of the gateway that was started again", err)
		}
	}
	t.Run("the gateway ends, and starts for longer than an answer may take", func(t *testing.T) {
		again(t, 100*time.Millisecond, 0, 300*time.Millisecond, 0)
	})
	t.Run("the gateway ends late, and the next one has all the time again", func(t *testing.T) {
		again(t, time.Second, 600*time.Millisecond, 0, 800*time.Millisecond)
	})
	t.Run("ctx ends, also while another one is asked for", func(t *testing.T) {
		t.Parallel()
		w, g := none(t, nil)
		ctx, cancel := context.WithCancel(t.Context())
		first := call(ctx, g, 1)
		until(t, "the line", asked(w))
		second := call(ctx, g, 0) // it was never sent
		time.Sleep(50 * time.Millisecond)
		if n := len(slices.DeleteFunc(w.lines(), func(l string) bool { return !strings.Contains(l, "small") })); n != 1 {
			t.Errorf("%d small requests at once", n)
		}
		cancel()
		for _, c := range []chan error{first, second} {
			if err := <-c; !errors.Is(err, context.Canceled) {
				t.Errorf("Small() = %v", err)
			}
		}
	})
	t.Run("the gateway cannot be started again", func(t *testing.T) {
		t.Parallel()
		w, g := none(t, nil)
		got := call(t.Context(), g, 1)
		until(t, "the line", asked(w))
		w.mu.Lock()
		w.starter = func(int) error { return errors.New("made up") }
		w.mu.Unlock()
		w.end(1)
		if err := <-got; !errors.Is(err, ErrGivenUp) {
			t.Errorf("Small() = %v", err)
		}
	})
	t.Run("the run ends", func(t *testing.T) {
		t.Parallel()
		w, g := none(t, nil)
		got := call(t.Context(), g, 1)
		until(t, "the line", asked(w))
		if err := g.Close(); err != nil {
			t.Error(err)
		}
		if err := <-got; err == nil {
			t.Error("Small() gave no error")
		}
	})
}
