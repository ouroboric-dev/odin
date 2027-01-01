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
		if err != nil || a.Model != "m" || a.Effort != "none" || !a.Passed || a.Status != 200 || a.Confirms || a.Spent == nil || a.Spent.Tokens != nil || a.Spent.Cost != nil {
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
	call := func(ctx context.Context, g *Gateway) chan error {
		out := make(chan error, 1)
		go func() { _, err := g.Small(ctx, "pi", "m", ""); out <- err }()
		return out
	}
	t.Run("in time", func(t *testing.T) {
		t.Parallel()
		_, g := none(t, func(o *oneOptions) { o.smallWait = 20 * time.Millisecond })
		if err := <-call(t.Context(), g); err == nil || !strings.Contains(err.Error(), "within 20ms") {
			t.Errorf("Small() = %v", err)
		}
	})
	t.Run("the gateway ends", func(t *testing.T) {
		t.Parallel()
		w, g := none(t, nil)
		got := call(t.Context(), g)
		until(t, "the line", asked(w))
		w.end(1)
		if err := <-got; err == nil || !strings.Contains(err.Error(), "no line for too long") {
			t.Errorf("Small() = %v", err)
		}
	})
	t.Run("ctx ends, also while another one is asked for", func(t *testing.T) {
		t.Parallel()
		w, g := none(t, nil)
		ctx, cancel := context.WithCancel(t.Context())
		first := call(ctx, g)
		until(t, "the line", asked(w))
		second := call(ctx, g)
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
	t.Run("the run ends", func(t *testing.T) {
		t.Parallel()
		w, g := none(t, nil)
		got := call(t.Context(), g)
		until(t, "the line", asked(w))
		if err := g.Close(); err != nil {
			t.Error(err)
		}
		if err := <-got; err == nil {
			t.Error("Small() gave no error")
		}
	})
}
