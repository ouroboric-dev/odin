package engine

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ouroboric-dev/odin/internal/run"
)

// A fanout with parallel: N runs N screen sessions side by side (change ui-design-per-screen, UI-D05). One lock
// guards everything of the run that the sessions share: run.json, the ledger, the usage, the attempts and the node's
// record. A session holds it for all it does except the wait for its agent (and a retry's backoff): there it lets
// go, so the agents run together and Odin's own writes never do (released). A cap, a block or a failure found by one
// session stops the next launch; the sessions that run finish, and their answers stand.

// fanPool is the lock of the sessions of one fanout node that run together, or of the reviewers of one loop
// (reviewPool).
type fanPool struct {
	mu sync.Mutex
	// starts lets one sandbox start at a time among the sessions that run together, with mu let go (startAlone).
	starts sync.Mutex
	// turns, when set, shares among the sessions that run together the turns the caps still allow (reviewPool); a
	// fanout's sessions take the turns as one session alone does.
	turns *turnShare
	// inputs are the input files Odin wrote for each reviewer of the round, by path relative to the leaf, with its
	// reviewer: another reviewer's read-only check leaves them out (reviewPool).
	inputs map[string]string
}

// turnShare is the turns that the sessions running together hold: each holds its turn bound until it ends, and a
// session is given at most what the caps allow less what the others hold, so together they never pass a turn cap
// (change reviewers-side-by-side). freed wakes a session that waits for turns when one ends.
type turnShare struct {
	held int64
	// holders is the number of sessions that hold turns; round, that of the reviewers of the round that have not ended
	// (loopSteps.SideBySide sets it, and each Review counts itself out when it returns).
	holders, round int
	freed          *sync.Cond
}

// part is the turns a session that starts now may take of left, the turns the caps allow: what the others do not hold,
// shared evenly with the reviewers of the round that hold none yet, and at least one.
func (s *turnShare) part(left int64) int64 {
	free := left - s.held
	return max(free/int64(max(s.round-s.holders, 1)), 1)
}

func (s *turnShare) hold(turns int) { s.held += int64(turns); s.holders++ }

func (s *turnShare) free(turns int) {
	s.held -= int64(turns)
	s.holders--
	s.freed.Broadcast()
}

// ended counts a reviewer of the round out.
func (s *turnShare) ended() { s.round = max(s.round-1, 0) }

// reviewPool is the lock of a loop's reviewers, which may run side by side (loopSteps.SideBySide): it shares the turns
// and keeps the input files of each.
func reviewPool() *fanPool {
	p := &fanPool{inputs: map[string]string{}}
	p.turns = &turnShare{freed: sync.NewCond(&p.mu)}
	return p
}

// sharedTurns is the turn share of the sessions ctx runs among, or nil.
func sharedTurns(ctx context.Context) *turnShare {
	p, _ := ctx.Value(fanPoolKey{}).(*fanPool)
	if p == nil {
		return nil
	}
	return p.turns
}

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

// locked runs do, which touches the run's state, with that lock held, inside a released.
func locked(ctx context.Context, do func()) {
	if p, _ := ctx.Value(fanPoolKey{}).(*fanPool); p != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
	}
	do()
}

// startAlone runs up, the start of a session's sandbox, with the lock of the sessions that run together let go, and
// with no other start of theirs at the same time: their agents run side by side, but their sandboxes start one after
// another, each waited for until it is up (B-369: three starts in the same instant made rootless podman fail one,
// "crun: mount devpts"). Outside a pool it only runs up.
func startAlone(ctx context.Context, up func()) {
	p, _ := ctx.Value(fanPoolKey{}).(*fanPool)
	if p == nil {
		up()
		return
	}
	released(ctx, func() {
		p.starts.Lock()
		defer p.starts.Unlock()
		up()
	})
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
func askScreens(ctx context.Context, r *run.Run, f *fanout, ids []string) error {
	n, rec := f.n, f.rec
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
			if err := askScreen(ctx, r, f, id); err != nil {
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
			if errs[i] = askScreen(wctx, r, f, id); errs[i] != nil {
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
