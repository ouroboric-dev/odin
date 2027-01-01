package gateway

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/odin/internal/programtest"
)

// refusedOpen opens with o, which must be refused, and returns the message.
func refusedOpen(t *testing.T, ctx context.Context, o oneOptions) string {
	t.Helper()
	g, err := openOne(ctx, o)
	if err == nil {
		_ = g.Close()
		t.Fatal("Open succeeded")
	}
	return err.Error()
}

func called(w *world, part string) bool {
	return slices.ContainsFunc(w.calls(), func(c string) bool { return strings.Contains(c, part) })
}

// An empty id would make the filter of what is left match the gateway and the network of every run.
func TestOnlyARunIdReachesTheEngine(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"", "20261225", "../x", "20261225-100000-ABC123", "20261225-100000-abc123 x"} {
		w := newWorld()
		o := w.options()
		o.Run = id
		refusedOpen(t, t.Context(), o)
		if calls := w.calls(); len(calls) != 0 {
			t.Errorf("run %q: the engine saw %v", id, calls)
		}
	}
	state, err := os.ReadFile(filepath.Join("..", "run", "state.go"))
	if err != nil || !strings.Contains(string(state), "`"+runID.String()+"`") {
		t.Errorf("the rule %s is not the run package's: %v", runID, err)
	}
}

// A gateway whose ygg is dead ends by itself after eight seconds. One that lives on has a ygg.
func TestARunningGatewayOfTheRun(t *testing.T) {
	t.Parallel()
	t.Run("stays", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.left, w.leftNetworks = []string{"other running", "ended exited"}, []string{"ygg-gw-x"}
		o := w.options()
		o.leftWait, o.leftPoll = 300*time.Millisecond, 20*time.Millisecond
		from := time.Now()
		msg := refusedOpen(t, t.Context(), o)
		for _, want := range []string{"other is running", "another ygg may be working on this run", "a copy of the project",
			"podman rm -f other"} {
			if !strings.Contains(msg, want) {
				t.Errorf("Open() = %s; lacks %q", msg, want)
			}
		}
		if waited := time.Since(from); waited < o.leftWait {
			t.Errorf("waited %s, want %s", waited, o.leftWait)
		}
		if !called(w, "rm -i ended") || called(w, "rm -i other") || called(w, "rm -f") || called(w, "network rm") {
			t.Errorf("the ended one alone is removed: %v", w.calls())
		}
	})
	t.Run("ends while waited for", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.left, w.dies = []string{"other running"}, 3
		o := w.options()
		o.leftPoll = 10 * time.Millisecond
		open(t, o)
		if called(w, "rm -f") {
			t.Errorf("a running container was forced: %v", w.calls())
		}
	})
	t.Run("does not run", func(t *testing.T) {
		t.Parallel()
		w := newWorld()
		w.left = []string{"a exited", "b stopped"}
		from := time.Now()
		open(t, w.options())
		if !called(w, "rm -i a") || !called(w, "rm -i b") || time.Since(from) > 5*time.Second {
			t.Errorf("not removed at once: %v", w.calls())
		}
	})
}

func TestAWriteThatBlocks(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	o.writeWait, o.beginWait = 200*time.Millisecond, time.Second
	said := make(chan string, 1)
	o.Say = func(l string) { said <- l }
	g := open(t, o)
	resume := make(chan struct{})
	w.mu.Lock()
	w.stall = resume
	w.mu.Unlock()
	time.Sleep(50 * time.Millisecond) // a beat is taken, and the next one blocks
	done := make(chan error, 1)
	go func() {
		_, err := g.Begin(context.Background(), "claude-code", []string{"claude-sonnet-5"})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("Begin() succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Error("Begin() is still blocked")
	}
	close(resume) // the gateway reads again, and finds its input closed
	select {
	case line := <-said:
		if !strings.Contains(line, "the gateway took no input for 200ms") {
			t.Errorf("the restart says %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the input was not closed, or the gateway not started again")
	}
	w.up(t, 2)
	if _, err := g.Begin(context.Background(), "claude-code", []string{"claude-sonnet-5"}); err != nil {
		t.Errorf("Begin() after it = %v", err)
	}
}

func TestBeginHasALimitOfItsOwn(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		if key != "begin" {
			good(w, key, value, say)
		}
	}
	o := w.options()
	o.beginWait = 200 * time.Millisecond
	g := open(t, o)
	if _, err := g.Begin(context.Background(), "claude-code", []string{"claude-sonnet-5"}); err == nil || !strings.Contains(err.Error(), "within 200ms") {
		t.Errorf("Begin() = %v", err)
	}
	waitFor(t, "the end of a session that never began", func() bool { return slices.Contains(w.keys(), "end") })

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	w2 := newWorld()
	w2.reply = w.reply
	g2 := open(t, w2.options())
	if _, err := g2.Begin(ctx, "claude-code", []string{"claude-sonnet-5"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Begin() = %v", err)
	}
	waitFor(t, "the end of a cancelled begin", func() bool {
		return slices.ContainsFunc(w2.lines(), func(l string) bool { return l == `{"end":{"name":"s1"}}` })
	})
}

// The program ends the gateway, for every session, at a begin with no model.
func TestBeginRefusesNoModel(t *testing.T) {
	t.Parallel()
	w := newWorld()
	g := open(t, w.options())
	for _, models := range [][]string{nil, {}, {""}, {"claude-sonnet-5", ""}} {
		if _, err := g.Begin(context.Background(), "claude-code", models); err == nil {
			t.Errorf("Begin(%q) succeeded", models)
		}
	}
	if slices.Contains(w.keys(), "begin") {
		t.Errorf("a begin was written: %v", w.lines())
	}
}

func TestACancelDuringTheNetworkCreate(t *testing.T) {
	t.Parallel()
	w := newWorld()
	ctx, cancel := context.WithCancel(context.Background())
	w.onCreate = func() error { cancel(); return context.Canceled }
	refusedOpen(t, ctx, w.options())
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.Contains(w.engine, "network rm ygg-gw-"+w.options().Run) {
		t.Errorf("the network was not removed: %v", w.engine)
	}
}

func TestASandboxStillOnTheNetwork(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.leftNetworks, w.containers, w.stuck = []string{"ygg-gw-x"}, []string{"a-sandbox"}, errors.New("network is in use")
	msg := refusedOpen(t, t.Context(), w.options())
	for _, want := range []string{"ygg doctor", "ygg run clean", "a-sandbox", "network is in use"} {
		if !strings.Contains(msg, want) {
			t.Errorf("Open() = %s; lacks %q", msg, want)
		}
	}
	if called(w, "network rm -f") {
		t.Error("the network was forced")
	}
}

// A signal to the terminal's group does not reach the engine's client, so that ygg can still remove what it made.
func TestTheEnginesClientHasAGroupOfItsOwn(t *testing.T) {
	t.Parallel()
	script := filepath.Join(t.TempDir(), "podman")
	programtest.Write(t, script, "#!/bin/sh\nread -r _ _ _ _ group _ < /proc/$$/stat\necho $group\n")
	group, err := runner(gleipnir.Engine{Podman: script})(t.Context(), "ps")
	if err != nil || group == "" || group == strconv.Itoa(syscall.Getpgrp()) {
		t.Errorf("the client's group is %q, this one %d: %v", group, syscall.Getpgrp(), err)
	}
}

func TestALineTooLong(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		if key == "begin" {
			say(strings.Repeat("x", 2<<20))
			return
		}
		good(w, key, value, say)
	}
	g := open(t, w.options())
	if _, err := g.Begin(context.Background(), "claude-code", []string{"claude-sonnet-5"}); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("Begin() = %v", err)
	}
}

// The report may be there when the context or the wait ends at the same moment.
func TestAReportThatCameIsNotLost(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		good(w, key, value, say)
		if key == "begin" {
			say(`{"ended":{"name":` + quote(value["name"]) + `,"counts":[],"last":null}}`)
		}
	}
	g := open(t, w.options())
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for range 40 {
		s := begin(t, g)
		waitFor(t, "the report", func() bool { return len(s.ended) == 1 })
		if _, err := s.End(cancelled); err != nil {
			t.Fatalf("End() = %v", err)
		}
	}
}

// What ygg waits for when no test says otherwise. A beat comes well within the eight seconds that the gateway waits.
func TestTheTimes(t *testing.T) {
	t.Parallel()
	o := Options{}.withDefaults()
	for what, is := range map[string][2]time.Duration{
		"beat": {o.beat, time.Second}, "address refresh": {o.refresh, 5 * time.Minute}, "ready": {o.startWait, time.Minute},
		"report": {o.endWait, 10 * time.Second}, "report after a 401": {o.rejectWait, 20 * time.Second},
		"write": {o.writeWait, 10 * time.Second}, "begun": {o.beginWait, 30 * time.Second},
		"a running container": {o.leftWait, 10 * time.Second}, "its poll": {o.leftPoll, 500 * time.Millisecond},
	} {
		if is[0] != is[1] {
			t.Errorf("%s: %s, want %s", what, is[0], is[1])
		}
	}
	if silence := 8 * time.Second; o.beat > silence/4 {
		t.Errorf("beat %s against the gateway's %s of silence", o.beat, silence)
	}
}

func TestWhatTheStartIsGiven(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	o.Sessions = 5
	open(t, o)
	w.mu.Lock()
	defer w.mu.Unlock()
	want := gleipnir.Spec{Run: o.Run, Network: "ygg-gw-" + o.Run, Name: "ygg-gateway-claude", Port: 8443, Sessions: 5}
	if len(w.starts) != 1 || w.starts[0] != want {
		t.Errorf("starts %+v, want %+v", w.starts, want)
	}
}

func TestAnEngineThatDoesNotSay(t *testing.T) {
	t.Parallel()
	for _, says := range []string{`[{}]`, `[{"internal":true}]`, `[{"ipv6_enabled":false}]`, `[]`, `not JSON`,
		`[{"internal":true,"ipv6_enabled":false},{"internal":true,"ipv6_enabled":false}]`} {
		w := newWorld()
		w.says = says
		if msg := refusedOpen(t, t.Context(), w.options()); !strings.Contains(msg, "does not say") || called(w, "start") {
			t.Errorf("%s: Open() = %s, calls %v", says, msg, w.calls())
		}
	}
}

func TestTheErrorOfTheRemoval(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.unremoved = errors.New("the engine would not remove it")
	g := open(t, w.options())
	if err := g.Close(); !errors.Is(err, w.unremoved) {
		t.Errorf("Close() = %v", err)
	}
}

// Each line of the table has one key, and each of the seven is taken.
func TestOneLineOfEachKind(t *testing.T) {
	t.Parallel()
	for _, line := range []string{`{"ready":{}}`, `{"begun":{"name":"s1"}}`, `{"answered":{"name":"s1"}}`,
		`{"refused":{"name":""}}`, `{"cut":{"name":"s1"}}`, `{"rejected":{}}`, `{"ended":{"name":"s1","unknown":true}}`} {
		if _, err := parse([]byte(line)); err != nil {
			t.Errorf("%s: %v", line, err)
		}
		two := strings.TrimSuffix(line, "}") + `,"ready":{},"rejected":{}}`
		if _, err := parse([]byte(two)); err == nil {
			t.Errorf("%s was taken", two)
		}
	}
	for _, line := range []string{`{}`, `{"ready":null}`, `{"new":{}}`, `[]`, `ready`} {
		if _, err := parse([]byte(line)); err == nil {
			t.Errorf("%s was taken", line)
		}
	}
}

// A client that was killed during the start leaves a container that never ran. Another ygg may be starting it, so it is
// waited for, and then removed, without force.
func TestAContainerThatNeverRan(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"created", "configured", "initialized"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			w := newWorld()
			w.left = []string{"a " + state}
			o := w.options()
			o.leftWait, o.leftPoll = 200*time.Millisecond, 20*time.Millisecond
			from := time.Now()
			open(t, o)
			if waited := time.Since(from); waited < o.leftWait {
				t.Errorf("removed after %s, want %s", waited, o.leftWait)
			}
			if !called(w, "rm -i a") || called(w, "rm -f") {
				t.Errorf("not removed, or forced: %v", w.calls())
			}
		})
	}
}

func TestAPausedGatewayIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.left = []string{"other paused"}
	o := w.options()
	o.leftWait, o.leftPoll = 100*time.Millisecond, 20*time.Millisecond
	if msg := refusedOpen(t, t.Context(), o); !strings.Contains(msg, "other is paused") || called(w, "rm ") {
		t.Errorf("Open() = %s; calls %v", msg, w.calls())
	}
}

func TestTheErrorOfRemovingWhatIsLeft(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.left, w.unrm = []string{"a exited"}, errors.New("the engine would not remove it")
	if msg := refusedOpen(t, t.Context(), w.options()); !strings.Contains(msg, "would not remove it") {
		t.Errorf("Open() = %s", msg)
	}
}

func TestBeginIsEndedByClose(t *testing.T) {
	t.Parallel()
	w := newWorld()
	resume := make(chan struct{})
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		if key == "begin" { // never answered, and nothing more is read, so the gateway does not end by its input
			w.mu.Lock()
			w.stall = resume
			w.mu.Unlock()
			return
		}
		good(w, key, value, say)
	}
	g := open(t, w.options())
	done := make(chan error, 1)
	go func() {
		_, err := g.Begin(context.Background(), "claude-code", []string{"claude-sonnet-5"})
		done <- err
	}()
	waitFor(t, "the begin", func() bool { return slices.Contains(w.keys(), "begin") })
	closed := make(chan struct{})
	go func() { _ = g.Close(); close(closed) }()
	select {
	case err := <-done:
		if !errors.Is(err, errClosed) {
			t.Errorf("Begin() = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Begin() still waits")
	}
	close(resume)
	<-closed
}

func TestAStartThatNeverAnswers(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.reply = func(*world, string, map[string]any, func(string)) {}
	o := w.options()
	o.startWait = 200 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if msg := refusedOpen(t, ctx, o); !strings.Contains(msg, "not ready within 200ms") {
		t.Errorf("Open() = %s", msg)
	}
}

func TestAGatewayThatIsNotOnItsNetwork(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.apart = true
	refusedOpen(t, t.Context(), w.options())
}

// The gateway lives longer than the context that opened it: the addresses are still looked up, and written.
func TestTheFeedGoesOnAfterOpen(t *testing.T) {
	t.Parallel()
	w := newWorld()
	o := w.options()
	o.refresh = 20 * time.Millisecond
	lookup := o.lookup
	o.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return lookup(ctx, host)
	}
	ctx, cancel := context.WithCancel(context.Background())
	g, err := openOne(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = g.Close() }()
	cancel()
	w.mu.Lock()
	w.addresses = []netip.Addr{netip.MustParseAddr("192.0.2.8")}
	w.mu.Unlock()
	waitFor(t, "the new address", func() bool { return slices.Contains(w.lines(), `{"addresses":["192.0.2.8"]}`) })
}
