package gateway

// The gateway that ends while its ygg lives (change credential-gateway-claude-code, R21): it is started again at the
// same address with the live sessions, until ygg gives up. ygg keeps the token in its memory for this.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
)

// ygg gives up at the fourth end within ten minutes, at the tenth of its life, and after three failed first starts.
const (
	endsWithin  = 4
	within      = 10 * time.Minute
	endsInAll   = 10
	firstStarts = 3
)

// generation is one start of the gateway.
type generation struct {
	proc  *process // nil when the start failed
	ready chan struct{}
	gone  chan struct{} // closed when it ended; why and reason are set before

	broken error // why ygg ended it, under g.mu
	why    error
	reason string // why, as the message of a restart holds it
}

// givenUpError is the message of a run whose gateway cannot be started again.
type givenUpError struct{ what, toDo string }

func (e *givenUpError) Error() string        { return e.what + ". " + e.toDo }
func (e *givenUpError) Is(target error) bool { return target == ErrGivenUp }

// spawn starts a gateway at address, "" for any, and writes its first lines: the endpoint, its addresses, a begin for each
// live session, and only then a beat, since the gateway listens at the first beat.
func (g *Gateway) spawn(ctx context.Context, address, token string) *generation {
	gen := &generation{ready: make(chan struct{}), gone: make(chan struct{})}
	// The limit is for the engine's calls of the start: the gateway lives on past it.
	limit, cancel := context.WithTimeout(ctx, g.o.startWait)
	proc, err := g.network.start(limit, gleipnir.Spec{Run: g.o.Run, Network: g.network.name, Name: Host(g.at.Name), Port: port,
		Sessions: g.o.Sessions, Address: address, Socket: g.at.Socket})
	cancel()
	if err != nil {
		gen.why, gen.reason = err, err.Error()
		close(gen.gone)
	}
	gen.proc = proc
	g.in.Lock()
	defer g.in.Unlock()
	select {
	case <-g.stop: // a start that came back after Close gave up on it gets no token
		if err == nil {
			// Nothing reads it, so its end is not waited for: its input is closed and its container removed.
			g.broke(gen, errClosed)
			_ = proc.stdin.Close()
			go func() { // its client is waited for, so that none is left as a zombie
				_, _ = io.Copy(io.Discard, proc.stdout)
				proc.wait()
			}()
			after, cancel := context.WithTimeout(context.Background(), g.o.ending)
			defer cancel()
			_ = g.discard(after, proc)
		}
		return gen
	default:
	}
	g.mu.Lock()
	g.gen = gen // before the first write, so that Close finds it
	addresses, asked := g.addresses, (*smallLine)(nil)
	if g.answer != nil { // a small request that is waited for
		line := g.asked
		asked = &line
	}
	var live []*Session
	for i := 1; i <= g.count; i++ {
		if s := g.sessions["s"+strconv.Itoa(i)]; s != nil && !s.over.Load() {
			live = append(live, s)
		}
	}
	g.mu.Unlock()
	if err != nil {
		return gen
	}
	g.working.Add(1)
	go g.read(gen)
	for _, c := range g.opening(token, addresses) {
		g.send(gen, c)
	}
	for _, s := range live {
		g.send(gen, s.begin())
	}
	g.send(gen, command{Beat: true})
	if asked != nil {
		g.mu.Lock()
		g.asks++
		g.mu.Unlock()
		g.send(gen, command{Small: asked})
	}
	return gen
}

// await waits for gen to be ready. One that is not ready in time is ended for that, and is over also when its client
// does not end. It returns an error when ctx ended first.
func (g *Gateway) await(ctx context.Context, gen *generation) (ready bool, err error) {
	wait := time.NewTimer(g.o.startWait)
	defer wait.Stop()
	select {
	case <-gen.ready:
		return true, nil
	case <-gen.gone:
	case <-ctx.Done():
	case <-wait.C:
		g.broke(gen, fmt.Errorf("it was not ready within %s", g.o.startWait))
		_ = g.remove(ctx, gen) // one that stays is removed again in Close
		limit := time.NewTimer(g.o.closing)
		defer limit.Stop()
		select {
		case <-gen.gone:
		case <-ctx.Done():
		case <-limit.C:
		}
	}
	if ctx.Err() != nil {
		return false, notReady(ctx)
	}
	return false, nil
}

func notReady(ctx context.Context) error {
	return fmt.Errorf("the gateway was not ready: %w", ctx.Err())
}

// whyEnded is why gen ended, or why ygg ended one whose client does not end.
func (g *Gateway) whyEnded(gen *generation) (reason string, why error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if gen.why == nil && gen.broken != nil {
		return gen.broken.Error(), gen.broken
	}
	return gen.reason, gen.why
}

// remove ends gen and removes its container, in the time of ending at most. A container that it cannot remove is kept
// for Close.
func (g *Gateway) remove(ctx context.Context, gen *generation) error {
	if gen.proc == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, g.o.ending)
	defer cancel()
	// The input first: the gateway ends by itself, also when the engine has no container of it yet.
	_ = gen.proc.stdin.Close()
	select {
	case <-gen.gone:
	case <-time.After(g.o.closing / 3):
	case <-ctx.Done():
	}
	return g.discard(ctx, gen.proc)
}

// discard removes the container of p, and does not wait past ctx for an engine that does not answer.
func (g *Gateway) discard(ctx context.Context, p *process) error {
	done := make(chan error, 1)
	go func() { done <- p.remove(ctx) }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		err = fmt.Errorf("the engine did not remove it in time: %w", ctx.Err())
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err != nil {
		g.stuck[p.name] = p
	} else {
		delete(g.stuck, p.name)
	}
	return err
}

// removeAgain tries the containers that could not be removed once more, and names those that are still there.
func (g *Gateway) removeAgain(ctx context.Context) error {
	g.mu.Lock()
	stuck := maps.Clone(g.stuck)
	g.mu.Unlock()
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(stuck)) {
		if err := g.discard(ctx, stuck[name]); err != nil {
			errs = append(errs, fmt.Errorf("the gateway's container %s is still there: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// backoff is the wait after the failed-th start in a row that failed: first, then twice and four times as long.
func backoff(first time.Duration, failed int) time.Duration { return first << min(failed-1, 2) }

// pause waits after a start that failed, until ctx or Close ends the wait.
func (g *Gateway) pause(ctx context.Context, failed int) error {
	wait := time.NewTimer(backoff(g.o.retryWait, failed))
	defer wait.Stop()
	select {
	case <-wait.C:
		return nil
	case <-ctx.Done():
		return notReady(ctx)
	case <-g.stop:
		return errClosed
	}
}

// first starts the gateway, three times at most, and takes its address.
func (g *Gateway) first(ctx context.Context, token string) (*generation, error) {
	g.born = g.o.now()
	for try := 1; ; try++ {
		gen := g.spawn(ctx, "", token)
		ready, err := g.await(ctx, gen)
		if err != nil {
			return nil, err
		}
		failed := ""
		if ready {
			if failed, err = g.join(ctx, gen); err != nil {
				return nil, err
			}
			if failed == "" {
				return gen, nil
			}
		} else {
			failed, _ = g.whyEnded(gen)
		}
		_ = g.remove(ctx, gen)
		if try == firstStarts {
			return nil, g.giveUp(try, g.o.now().Sub(g.born), failed)
		}
		if err := g.pause(ctx, try); err != nil {
			return nil, err
		}
	}
}

// join looks at the network again before the first sandbox joins it (R18), and takes the gateway's address, which a
// restart takes again. failed says why the start is one that failed: the gateway ended meanwhile, or the engine gave no
// address. err stops the run.
func (g *Gateway) join(ctx context.Context, gen *generation) (failed string, err error) {
	// ended waits a moment: the engine can know of a gateway's end before ygg has read it.
	ended := func() bool {
		select {
		case <-gen.gone:
			failed, _ = g.whyEnded(gen)
			return true
		case <-time.After(g.o.goneWait):
		case <-ctx.Done():
		}
		return false
	}
	if err := g.network.look(ctx, gen.proc.name); err != nil {
		if ended() {
			return failed, nil
		}
		return "", err
	}
	limit, cancel := context.WithTimeout(ctx, g.o.closing)
	defer cancel()
	address, err := gen.proc.address(limit)
	switch {
	case err == nil:
		g.address = address
		return "", nil
	case ctx.Err() != nil:
		return "", notReady(ctx)
	case ended():
		return failed, nil
	}
	return "the engine gave no address for it: " + oneLine(err.Error()), nil
}

// oneLine makes the engine's words safe to print: one line, and no control or format character, which a terminal would
// act on. It is the rule of metrics.Clean, which this package cannot import.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)), " ")
}

// supervise starts the gateway again each time it ends, until Close or until ygg gives up.
func (g *Gateway) supervise(gen *generation, token string) {
	defer close(g.supervised)
	failed, over := 0, false // the starts in a row that failed; over: gen was given up, and may never be gone
	for restart := 1; ; restart++ {
		if !over {
			select {
			case <-gen.gone:
			case <-g.stop:
				return
			}
		}
		if g.ctx.Err() != nil || !g.ended(gen) { // Close ends the context before it ends the gateway
			return
		}
		_ = g.remove(g.ctx, gen) // it is gone, or going; its address must be free
		reason, _ := g.whyEnded(gen)
		if g.o.Say != nil {
			g.o.Say(fmt.Sprintf("the gateway of %s ended (%s); ygg starts it again (restart %d)", g.at.Name, reason, restart))
		}
		g.log.restart(restart, reason)
		if failed > 0 && g.pause(g.ctx, failed) != nil {
			return
		}
		gen = g.spawn(g.ctx, g.address, token)
		ready, err := g.await(g.ctx, gen)
		if err != nil {
			return // Close came
		}
		if over = !ready; ready {
			failed = 0
		} else {
			failed++
		}
	}
}

// ended keeps that gen ended, and tells the live sessions that ran. It returns false when ygg gives up.
func (g *Gateway) ended(gen *generation) bool {
	now := g.o.now()
	reason, why := g.whyEnded(gen)
	g.mu.Lock()
	g.ends = append(g.ends, now)
	recent, all := 0, len(g.ends)
	for _, at := range g.ends {
		if now.Sub(at) <= within {
			recent++
		}
	}
	for _, s := range g.sessions {
		select {
		case <-s.begun:
			s.seen.Died, s.restarted = why, true
		default: // it waits for the next gateway
		}
	}
	g.mu.Unlock()
	g.log.flush()
	switch {
	case recent >= endsWithin:
		_ = g.giveUp(recent, within, reason)
	case all >= endsInAll:
		_ = g.giveUp(all, now.Sub(g.born), reason)
	default:
		return true
	}
	return false
}

// giveUp ends the gateway's life: every wait for it returns the message.
func (g *Gateway) giveUp(times int, span time.Duration, last string) error {
	minutes, unit := int((span+time.Minute-1)/time.Minute), "minutes"
	if minutes <= 1 {
		minutes, unit = 1, "minute"
	}
	g.mu.Lock()
	ran := g.ran
	g.mu.Unlock()
	held := ""
	if ran {
		held = "Until the resume, a leaf may hold uncommitted work of its session. "
	}
	g.log.gaveUp(times, last)
	// The command ends the message, with nothing after it: it can end in a path.
	g.lost = &givenUpError{fmt.Sprintf("the gateway of %s ended %d times in %d %s (last: %s)", g.at.Name, times, minutes, unit, last),
		fmt.Sprintf("This is a fault of the factory, and no attempt was spent. %sRun: ygg doctor. Then: %s", held, g.o.Resume)}
	close(g.givenUp)
	return g.lost
}

// up says whether a gateway runs and is ready.
func (g *Gateway) up() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.gen == nil {
		return false
	}
	select {
	case <-g.gen.gone:
		return false
	default:
	}
	select {
	case <-g.gen.ready:
		return true
	default:
		return false
	}
}
