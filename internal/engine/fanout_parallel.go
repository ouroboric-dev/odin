package engine

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A fanout with parallel: N runs N screen sessions side by side (change ui-design-per-screen, UI-D05). One lock
// guards everything of the run that the sessions share: run.json, the ledger, the usage, the attempts and the node's
// record. A session holds it for all it does except the wait for its agent (and a retry's backoff): there it lets
// go, so the agents run together and Odin's own writes never do (released). A cap, a block or a failure found by one
// session stops the next launch; the sessions that run finish, and their answers stand.

// fanPool is the lock of the sessions of one fanout node that run together.
type fanPool struct{ mu sync.Mutex }

type fanPoolKey struct{}

// released runs wait, which does not touch the run's state, with the lock of the fanout's sessions let go, and takes
// it again after. Outside a parallel fanout it only runs wait.
func released(ctx context.Context, wait func()) {
	p, _ := ctx.Value(fanPoolKey{}).(*fanPool)
	if p == nil {
		wait()
		return
	}
	p.mu.Unlock()
	defer p.mu.Lock()
	wait()
}

// backoffSleep is the sleep a session's retries use: the run's own, or a real wait, with the lock let go when the
// session runs in a parallel fanout. It is nil (the retrier's own wait) outside one.
func backoffSleep(ctx context.Context, r *run.Run) func(context.Context, time.Duration) error {
	if _, ok := ctx.Value(fanPoolKey{}).(*fanPool); !ok {
		return r.Setup.Sleep
	}
	return func(ctx context.Context, d time.Duration) (err error) {
		released(ctx, func() {
			if r.Setup.Sleep != nil {
				err = r.Setup.Sleep(ctx, d)
				return
			}
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-t.C:
			case <-ctx.Done():
				err = ctx.Err()
			}
		})
		return err
	}
}

// askScreens runs the sessions of the screens in ids that have no answer that stands, up to n.Parallel at once, in
// the order of ids. It returns the error of the first screen, in that order, that stopped the node: the sessions
// running when one stops finish, and no other starts.
func askScreens(ctx context.Context, r *run.Run, n schema.Node, rec *run.FanoutRecord, ids []string) error {
	var pending []string
	for _, id := range ids {
		if rec.Done[id] && keptScreen(r, sessionKey(n, id)) {
			continue
		}
		delete(rec.Done, id)
		pending = append(pending, id)
	}
	if n.Parallel <= 1 {
		for _, id := range pending {
			if err := askScreen(ctx, r, n, rec, id); err != nil {
				return err
			}
		}
		return nil
	}
	pool := &fanPool{}
	wctx := context.WithValue(ctx, fanPoolKey{}, pool)
	slots := make(chan struct{}, n.Parallel)
	errs := make([]error, len(pending))
	var stopped atomic.Bool
	var wg sync.WaitGroup
launch:
	for i, id := range pending {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			break launch
		}
		if stopped.Load() {
			<-slots
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			pool.mu.Lock()
			defer pool.mu.Unlock()
			if stopped.Load() {
				return
			}
			if errs[i] = askScreen(wctx, r, n, rec, id); errs[i] != nil {
				stopped.Store(true)
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}
