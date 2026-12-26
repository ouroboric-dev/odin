package gateway

// The gateway that ends while its ygg lives (change credential-gateway-claude-code, R21): it is started again at the
// same address with the live sessions, until ygg gives up. ygg keeps the token in its memory for this.

import (
	"context"
	"fmt"
	"strconv"
	"time"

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
type givenUpError struct{ text string }

func (e *givenUpError) Error() string        { return e.text }
func (e *givenUpError) Is(target error) bool { return target == ErrGivenUp }

// spawn starts a gateway at address, "" for any, and writes its first lines: the token, the addresses, a begin for each
// live session, and only then a beat, since the gateway listens at the first beat.
func (g *Gateway) spawn(ctx context.Context, address, token string) *generation {
	gen := &generation{ready: make(chan struct{}), gone: make(chan struct{})}
	proc, err := g.o.start(ctx, g.o.Engine, gleipnir.Spec{Run: g.o.Run, Network: g.network, Name: name, Port: port,
		Sessions: g.o.Sessions, Address: address})
	if err != nil {
		gen.why, gen.reason = err, err.Error()
		close(gen.gone)
	}
	gen.proc = proc
	g.in.Lock()
	defer g.in.Unlock()
	g.mu.Lock()
	g.gen = gen // before the first write, so that Close finds it
	addresses := g.addresses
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
	g.send(gen, command{Token: token})
	g.send(gen, command{Addresses: addresses})
	for _, s := range live {
		g.send(gen, s.begin())
	}
	g.send(gen, command{Beat: true})
	return gen
}

// await waits for gen to be ready. One that is not ready in time is ended for that. It returns an error when ctx ended
// first.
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
		_ = g.remove(ctx, gen) // the engine's word on the removal changes nothing here
		<-gen.gone
	}
	if ctx.Err() != nil {
		return false, fmt.Errorf("the gateway was not ready: %w", ctx.Err())
	}
	return false, nil
}

// remove ends gen and removes its container.
func (g *Gateway) remove(ctx context.Context, gen *generation) error {
	if gen.proc == nil {
		return nil
	}
	// The input first: the gateway ends by itself, also when the engine has no container of it yet.
	_ = gen.proc.stdin.Close()
	select {
	case <-gen.gone:
	case <-time.After(closing / 3):
	}
	return gen.proc.remove(ctx)
}

// first starts the run's gateway, three times at most.
func (g *Gateway) first(ctx context.Context, token string) (*generation, error) {
	g.born = g.o.now()
	for try := 1; ; try++ {
		gen := g.spawn(ctx, "", token)
		ready, err := g.await(ctx, gen)
		switch {
		case err != nil:
			return nil, err
		case ready:
			return gen, nil
		}
		_ = g.remove(ctx, gen)
		if try == firstStarts {
			return nil, g.giveUp(try, g.o.now().Sub(g.born), gen.reason)
		}
	}
}

// supervise starts the gateway again each time it ends, until Close or until ygg gives up.
func (g *Gateway) supervise(gen *generation, token string) {
	defer close(g.supervised)
	for restart := 1; ; restart++ {
		select {
		case <-gen.gone:
		case <-g.stop:
			return
		}
		if g.ctx.Err() != nil || !g.ended(gen) { // Close ends the context before it ends the gateway
			return
		}
		ctx, cancel := context.WithTimeout(g.ctx, closing)
		_ = g.remove(ctx, gen) // it is gone, or going; its address must be free
		cancel()
		if g.o.Say != nil {
			g.o.Say(fmt.Sprintf("the gateway ended (%s); ygg starts it again (restart %d)", gen.reason, restart))
		}
		g.log.restart(restart, gen.reason)
		gen = g.spawn(g.ctx, g.address, token)
		if _, err := g.await(g.ctx, gen); err != nil {
			return // Close came
		}
	}
}

// ended keeps that gen ended, and tells the live sessions. It returns false when ygg gives up.
func (g *Gateway) ended(gen *generation) bool {
	now := g.o.now()
	g.mu.Lock()
	g.ends = append(g.ends, now)
	recent, all := 0, len(g.ends)
	for _, at := range g.ends {
		if now.Sub(at) <= within {
			recent++
		}
	}
	for _, s := range g.sessions {
		s.seen.Died, s.restarted = gen.why, true
	}
	g.mu.Unlock()
	g.log.flush()
	switch {
	case recent >= endsWithin:
		_ = g.giveUp(recent, within, gen.reason)
	case all >= endsInAll:
		_ = g.giveUp(all, now.Sub(g.born), gen.reason)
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
	resume := g.o.Resume
	if resume == "" {
		resume = "ygg run resume " + g.o.Run
	}
	// The command ends the message, with nothing after it: it can end in a path.
	g.lost = &givenUpError{fmt.Sprintf("the gateway ended %d times in %d %s (last: %s). This is a fault of the factory, "+
		"and no attempt was spent. Until the resume, a leaf holds the uncommitted work of its session. Run: ygg doctor. "+
		"Then: %s", times, minutes, unit, last, resume)}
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
