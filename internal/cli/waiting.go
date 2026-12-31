package cli

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/backlog"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/waiter"
)

// defaultWait is how long a run waits at a stop when the config says nothing (change a-run-that-waits, R10).
const defaultWait = 12 * time.Hour

// waits is how a command stays for a run.
type waits struct {
	poll time.Duration    // how often it looks
	now  func() time.Time // nil is the wall clock
	// notice is how long a sender's answer is pending before the sender says why that can be.
	notice time.Duration
}

func defaultWaits() *waits { return &waits{poll: 200 * time.Millisecond, notice: 3 * time.Second} }

// leftStop is what the waiting process keeps of the command that left a run at a stop.
type leftStop struct {
	id, named string // named is what --project names in a printed command, "" for none
	place     runcopy.Place
	setup     *run.Setup // which endpoints serve its steps, by the config of an answer
	item      bool       // the run is of an item of the tracker, whose token it may need
	wait      time.Duration
}

// leave keeps what a waiting process needs of the run r, which the command leaves at a stop.
func (c *command) leave(r *run.Run) {
	if r.Setup == nil || r.Setup.Config == nil {
		return // no run that Odin opened
	}
	if place, err := placeOfRun(r); err == nil {
		c.leaveAt(r.State, place, r.Setup)
	}
}

func (c *command) leaveAt(s *run.State, place runcopy.Place, setup *run.Setup) {
	l := &leftStop{id: s.ID, named: s.CommandProject, place: place, setup: setup, item: s.Item != "", wait: defaultWait}
	if w := setup.Config.Wait; w != nil {
		l.wait = time.Duration(*w)
	}
	c.left = l
}

// handOn has a second process run resume or retry, when the run is waited for, or this command is to wait.
func (c *command) handOn(f *flags, id string) (code int, done bool) {
	held, err := waited(run.Dir(f.project, id))
	if err != nil {
		return c.refuse(err), true
	}
	if f.noWait || !held && !c.waitsFor(f, id) { // with --no-wait, a takeover is this command's own work
		return 0, false
	}
	return c.toSecond(held)
}

// stay waits at the stop that the command left, when it is one that stays: it holds the credentials, runs no
// credential's command any more, and runs each answer that is posted. It changes no exit code, which is code: a second
// process gives it to the first one once the wait began.
func (c *command) stay(code int) {
	if c.noWait {
		return
	}
	w := c.waits
	if w == nil && c.tookOver {
		w = defaultWaits() // the command takes the place of the process that it ended
	}
	if w == nil || c.left == nil || c.holder == nil {
		return
	}
	dir := run.Dir(c.left.place.Dir, c.left.id)
	if err := c.leaveTerminal(dir); err != nil {
		shell.Tell(c.err, "ygg: warning: this run is not waited for: %v\n", err)
		return
	}
	c.flush()
	c.holder.Seal()
	c.holder.Settle()
	wait := c.ctx
	if c.second != nil {
		wait = c.second.waiting
	}
	var held func() // work.lock goes once waiter.lock says that a process stays
	if c.second != nil {
		held = c.second.stoppable
	}
	err := (&waiter.Waiter{Dir: dir, Poll: w.poll, Now: w.now, Held: held,
		Stop: func() (waiter.Stop, bool) {
			s, err := run.LoadStateToRead(dir)
			if err != nil || s.Status != run.StatusStopped || s.Stop == nil {
				return waiter.Stop{}, false
			}
			return waiter.Stop{Code: s.Stop.Code, For: c.left.wait}, true
		},
		Do: c.answer,
		// The first process gets its exit code, and its caller goes on, once an answer finds this process.
		Ready: func() {
			// Only here has the wait begun: nothing is said of one that cannot.
			c.sayItWaits(time.Now().Add(c.left.wait))
			c.sendCode(code)
		},
	}).Wait(wait)
	switch {
	case errors.Is(err, lock.ErrHeld): // one that began while this command took the run over
		shell.Tell(c.err, "ygg: another process began to wait for run %s meanwhile: this command does not wait. Answers go to that one.\n", c.left.id)
	case err != nil && !errors.Is(err, context.Canceled):
		shell.Tell(c.err, "ygg: warning: this run is not waited for any more: %v\n", err)
	}
}

// sayItWaits says that a process stays at the stop that the run is at, and until when.
func (c *command) sayItWaits(until time.Time) {
	shell.Tell(c.out, "ygg waits for the answer until %s, and keeps the run's credentials until then. To end the wait: %s\n",
		until.Format(time.RFC3339), run.Command(c.left.named, "run stop", c.left.id))
}

// stopAt is when the stop of the run that l left was made, and whether the run stands at one.
func stopAt(l *leftStop) (time.Time, bool) {
	s, err := run.LoadStateToRead(run.Dir(l.place.Dir, l.id))
	if err != nil || s.Status != run.StatusStopped || s.Stop == nil {
		return time.Time{}, false
	}
	return s.Stop.At, true
}

// answer runs one posted answer in a command of its own, which has the holder and has learned no config, so that every
// config is read anew.
func (c *command) answer(ctx context.Context, a waiter.Answer, out, errw io.Writer) waiter.Outcome {
	if c.second != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		c.second.signals.doing(cancel)
		defer func() { c.second.signals.doing(nil); cancel() }()
	}
	s := c.sub(ctx, nil)
	s.out, s.err = shell.NewScreen(out), shell.NewScreen(errw)
	s.holder, s.hooks, s.build, s.asked = c.holder, c.hooks, c.build, c.asked
	defer s.flush()
	before, _ := stopAt(c.left)
	code, giveBack := s.answered(c.left, a)
	if s.left != nil {
		c.left = s.left
	}
	// An answer that led to a new stop, where the process stays, says so. A stop is told apart by its time: an answer
	// that leaves the run where it was changes its code alone.
	if at, stopped := stopAt(c.left); stopped && !at.Equal(before) && !a.NoWait && !giveBack && c.left.wait > 0 && ctx.Err() == nil {
		s.left = c.left // the run and the project that the printed command names
		s.sayItWaits(time.Now().Add(c.left.wait))
	}
	// With --no-wait an answer that was run ends the wait; one that was refused changed nothing.
	return waiter.Outcome{Code: code, GiveBack: giveBack, End: a.NoWait && !giveBack && code != ExitRefused}
}

// answered runs the answer a to the run that l left, or gives it back: when the sender is another build, or when the
// config that the answer goes on with needs a credential that this process can't give with no command run. The config
// is read once, and every part of the answer that reads it gets those bytes or is refused (credentials.Expect).
func (c *command) answered(l *leftStop, a waiter.Answer) (code int, giveBack bool) {
	if a.Build == "" || a.Build != c.myBuild() {
		return 0, true
	}
	if a.Verb != "approve" && a.Verb != "reject" {
		return c.refuse(errors.New("the answer is no approve and no reject")), false
	}
	f := &flags{project: l.place.Project, config: a.Config, mode: a.Mode, seen: a.Seen, note: a.Note, reason: a.Reason, overrule: a.Overrule,
		part: engine.PartAnswer{Live: a.Live, Merged: a.Merged, Part: a.Part}, command: commandLine("run "+a.Verb, l.id, a.Gate),
		set: map[string]bool{"project": l.named != "", "config": a.Config != "", "mode": a.Mode != "", "note": a.Note != "", "reason": a.Reason != "",
			"overrule": a.Overrule != "", "decisions": a.Decisions != nil, "live": len(a.Live) > 0, "merged": len(a.Merged) > 0, "part": a.Part != ""}}
	if err := c.findRun(f, l.id); err != nil {
		return c.refuse(err), false
	}
	state, err := run.LoadStateToRead(run.Dir(f.project, l.id))
	if err != nil {
		return c.refuse(err), false
	}
	if a.Config != "" && !filepath.IsAbs(a.Config) {
		return c.refuse(errors.New("the config of the answer is no whole path")), false
	}
	key := ""
	if l.item { // now, as backlog.Resolve does: the project's origin may have changed since
		key = backlog.MatchKey(c.ctx, l.place.Project)
		c.ctx = backlog.WithMatchKey(c.ctx, l.place.Project, key) // and it is the one that is used, to the end
	}
	if a.Config != "" {
		f.config = filepath.Clean(a.Config)
	}
	configs := []string{cmp.Or(f.config, state.ConfigPath)}
	if _, err := os.Stat(filepath.Join(run.Dir(f.project, l.id), pendingFile)); a.Config != "" && !errors.Is(err, fs.ErrNotExist) {
		configs = append(configs, state.ConfigPath) // the kept update of the tracker is sent with the config of before
	}
	for _, path := range configs {
		cfg, data, err := credentials.Load(path, adapters.All)
		if err != nil {
			return c.refuse(err), false
		}
		defer credentials.Expect(path, data)()
		var trackers []schema.FactoryTracker
		if key != "" {
			trackers = run.TrackerOf(cfg, key)
		}
		// A config with which the run has no place is refused by the sender, who has the terminal.
		endpoints, err := l.setup.EndpointsWith(cfg, path, state)
		if err != nil || !c.holder.CanGive(cfg, endpoints, trackers...) { // asked before the holder is asked for anything else
			return 0, true
		}
		if c.settled == nil {
			c.settled = map[string]*schema.Factory{}
		}
		c.settled[path] = cfg
	}
	if c.asked != nil {
		c.asked(c.ctx)
	}
	if err := atItsGate(f, a.Gate); err != nil {
		return c.refuse(err), false
	}
	q, err := checkedAnswer(f, a.Verb, a.Gate, func() (schema.Decisions, error) { return engine.ParseDecisions("the decisions file", a.Decisions) })
	if err != nil {
		return c.refuse(err), false
	}
	if err := c.checkSeen(f, l.id, a.Gate); err != nil {
		return c.refuse(err), false
	}
	return c.act(f, l.id, q), false
}

// busyWait is how long a takeover waits for an answer that the waiting process works on: of two answers that are both
// given back, the second is looked at while the first one's sender takes the run over.
const busyWait = 5 * time.Second

// waited is whether a process waits for the run in dir.
func waited(dir string) (bool, error) {
	held, known := waiter.Held(dir)
	if !known {
		return false, fmt.Errorf("whether a process waits for this run can't be told: look at %s", dir)
	}
	return held, nil
}

// openOfThisProcess says whether path names an open file by its number, which names another file in another process.
func openOfThisProcess(path string) bool {
	return namedFile.MatchString(path) || path == "/dev/stdin"
}

// toWaiting hands the answer q to the process that waits for run id, and follows it. sent is false when the command
// has to run the answer itself: no process waits, or the one that did gave the run back and was ended.
func (c *command) toWaiting(f *flags, id string, q answering, decisions []byte) (code int, sent bool) {
	dir := run.Dir(f.project, id)
	switch held, err := waited(dir); {
	case err != nil:
		return c.refuse(err), true
	case !held:
		return 0, false
	}
	a := waiter.Answer{Verb: q.name, Gate: q.gate, Seen: f.seen, Mode: f.mode, Build: c.myBuild(), Note: f.note, Reason: f.reason,
		Overrule: f.overrule, Decisions: decisions, Live: f.part.Live, Merged: f.part.Merged, Part: f.part.Part, NoWait: f.noWait}
	if f.set["config"] {
		if openOfThisProcess(f.config) {
			return c.refuse(fmt.Errorf("%s names an open file of this command, which the process that waits for run %s does not have: give --config a file", f.config, id)), true
		}
		path, err := filepath.Abs(f.config)
		if err != nil {
			return c.refuse(err), true
		}
		a.Config = path
	}
	w := c.waits
	if w == nil {
		w = defaultWaits()
	}
	notice := waiter.Notice{After: w.notice, Say: func(working bool) {
		if working {
			shell.Tell(c.err, "ygg: The process works on another answer; yours waits. Ctrl-C takes it back.\n")
			return
		}
		shell.Tell(c.err, "ygg: The process that waits has not taken the answer yet. If this stays so, see whether the disk is full. Ctrl-C takes it back.\n")
	}}
	again, stopHearing := secondSignal()
	defer stopHearing()
	notice.LetGo = again
	// Through the screens again: any program of the user can write the files that the answer's output is copied from.
	reply, err := waiter.Send(c.ctx, dir, a, c.out, c.err, w.poll, notice)
	named := f.named()
	held, _ := waiter.Held(dir)
	switch {
	case errors.Is(err, waiter.ErrNotTaken) && c.ctx.Err() != nil && held: // Ctrl-C took it back
		shell.Tell(c.err, "ygg: the answer was taken back, and nothing was done with it.\nThis shows the run: %s\n", run.Command(named, "view status", id))
		return ExitFailed, true
	case errors.Is(err, waiter.ErrNoWaiter):
		return 0, false
	case errors.Is(err, waiter.ErrLetGo):
		shell.Tell(c.err, "ygg: %s on run %s. Look with: %s\n", stillAtWork, id, run.Command(named, "view status", id))
		return ExitFailed, true
	case errors.Is(err, waiter.ErrNotTaken), errors.Is(err, waiter.ErrMaybeTaken):
		what := "was not taken: send it again"
		if errors.Is(err, waiter.ErrMaybeTaken) {
			what = "may have been taken: look first"
		}
		shell.Tell(c.err, "ygg: the process that waited for run %s ended, and the answer %s.\nThis shows the run: %s\nThis goes on with it: %s\n",
			id, what, run.Command(named, "view status", id), run.Command(named, "run resume", id))
		return ExitFailed, true
	case err != nil:
		return c.refuse(err), true
	case reply.GiveBack:
		if !f.noWait {
			if code, done := c.toSecond(true); done {
				return code, true
			}
		}
		if err := c.takeOver(f, id, false, func() error { return c.checkSeen(f, id, q.gate) }); err != nil {
			return c.refuse(err), true
		}
		return 0, false
	}
	return reply.Code, true
}

// takeOver ends the process that waits for run id, when one does, for a command that goes on with the run itself. It
// first gets the run's credentials, with no lock held, so that a command which can't get them leaves the process
// waiting. Then it takes the mailbox, makes check, and ends the process.
func (c *command) takeOver(f *flags, id string, goesOn bool, check func() error) error {
	dir := run.Dir(f.project, id)
	if held, err := waited(dir); err != nil || !held {
		return err
	}
	poll := defaultWaits().poll
	if c.waits != nil {
		poll = c.waits.poll
	}
	// An answer that is worked on is waited for before any source runs, so a command that is refused for it runs none.
	for until := time.Now().Add(busyWait); waiter.Working(dir); {
		if c.ctx.Err() != nil || !time.Now().Before(until) {
			return &stillWaits{id, waiter.ErrBusy}
		}
		time.Sleep(poll)
	}
	done, err := c.continued(f, id)
	if err != nil {
		return err
	}
	defer done()
	var setup *run.Setup
	holder, err := c.holderFor(f.config)
	if err == nil {
		setup, err = run.ReadyCredentials(c.ctx, f.project, id, goesOn, c.hooks, run.WithOperator(operatorOf(f.place)), run.WithCredentials(holder), run.WithConfig(f.config), run.WithServe(f.serve), run.WithCommandProject(f.named()))
	}
	notice := waiter.Notice{After: defaultWaits().notice, Say: func(bool) {
		shell.Tell(c.err, "ygg: The process that waits for run %s has not ended yet. Ctrl-C stops this command.\n", id)
	}}
	if c.waits != nil && c.waits.notice > 0 {
		notice.After = c.waits.notice
	}
	if err == nil {
		err = waiter.Takeover(c.ctx, dir, check, poll, notice)
		for until := time.Now().Add(busyWait); errors.Is(err, waiter.ErrBusy) && c.ctx.Err() == nil && time.Now().Before(until); {
			time.Sleep(poll)
			err = waiter.Takeover(c.ctx, dir, check, poll, notice)
		}
	}
	if errors.Is(err, waiter.ErrEndAsked) {
		return fmt.Errorf("run %s: %w: look with %s", id, err, run.Command(f.named(), "view status", id))
	}
	if err != nil {
		return &stillWaits{id, err}
	}
	c.tookOver = true
	// From here on the command answers for the wait, also when it goes on to refuse what it was asked for.
	if state, err := run.LoadStateToRead(dir); err == nil && setup != nil {
		c.leaveAt(state, f.place, setup)
	}
	return nil
}

type stillWaits struct {
	id  string
	why error
}

func (w *stillWaits) Error() string {
	return "the process that waits for run " + w.id + " goes on waiting: " + w.why.Error()
}

func (w *stillWaits) Unwrap() error { return w.why }

// standsStill is the check of a takeover by resume or retry: the run stands where it did when the command began.
func (c *command) standsStill(f *flags, id string) func() error {
	at := func() (string, error) {
		s, err := run.LoadStateToRead(run.Dir(f.project, id))
		if err != nil {
			return "", err
		}
		code := ""
		if s.Stop != nil {
			code = s.Stop.Code
		}
		return string(s.Status) + " " + s.Pending + " " + code, nil
	}
	was, _ := at()
	return func() error {
		now, err := at()
		if err == nil && now != was {
			err = errors.New("the run went on meanwhile: look at it again")
		}
		return err
	}
}

var thisBuild = sync.OnceValue(func() string {
	f, err := os.Open("/proc/self/exe")
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
})

// myBuild names the program of this process, "" when it can't be read, which counts as another one.
func (c *command) myBuild() string {
	if c.build != "" {
		return c.build
	}
	return thisBuild()
}
