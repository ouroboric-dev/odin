// Package waiter is how an answer reaches the process that waits at a run's stop: its lock, the mailbox in the run's
// folder, and the loop that waits (change a-run-that-waits).
//
// The folder holds, beside what the run keeps there:
//
//	waiter.lock   held by the one waiting process of the run
//	waiter.json   until when it waits; believed only while waiter.lock is held
//	mailbox.lock  held to post an answer, to take it, to withdraw it, and by a takeover
//	work.lock     held from the taking of an answer to its result
//	answer.json   the answer that is pending
//	stop-ID.json  the sender of the answer ID asks to stop the work on it
//	halt.json         ygg run stop asks the process to end its work and its wait
//	answer-ID.out, answer-ID.err, result-ID.json   what the answer ID printed, and how it ended
//	end.json      asks the waiting process to end; it sees it without the mailbox lock
//
// The mailbox is no proof of who answers: any program of the user can write it.
package waiter

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/ouroboric-dev/odin/internal/lock"
)

const (
	lockFile  = "waiter.lock"
	stateFile = "waiter.json"
	// A sender takes mailbox.lock before it marks itself as not dumpable, when it takes a run over. That is allowed
	// while no process asks who holds mailbox.lock; one that starts to must first move the mark up (lock.releaser).
	mailboxLock = "mailbox.lock"
	workLock    = "work.lock"
	haltFile    = "halt.json"
	answerFile  = "answer.json"
	endFile     = "end.json"
	runFile     = "run.json" // the run's own: without it the run is gone, and nothing is made in its folder
)

// cancelWait is how long a sender that is cancelled waits for the mailbox to withdraw its answer.
const cancelWait = 2 * time.Second

// removed says whether the run of the folder dir is gone, or is being removed.
func removed(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, runFile))
	return errors.Is(err, fs.ErrNotExist)
}

// MaxAnswer is the most bytes of an answer: its decisions file is at most 64 KiB, which JSON can write several times as long.
const MaxAnswer = 512 << 10

var (
	// ErrNoWaiter is Send's when no process waits for the run: nothing was posted.
	ErrNoWaiter = errors.New("no process waits for this run")
	// ErrPending is Send's when another answer is pending: nothing was posted.
	ErrPending = errors.New("another answer is waiting to be taken")
	// ErrNotTaken is Send's when the waiting process ended with the answer untaken: it was withdrawn.
	ErrNotTaken = errors.New("the answer was not taken")
	// ErrMaybeTaken is Send's when the waiting process took the answer and left no result.
	ErrMaybeTaken = errors.New("the answer may have been taken")
	// ErrBusy is Takeover's while the waiting process works on an answer.
	ErrBusy = errors.New("the process that waits for this run works on an answer")
)

// Answer is what a sender hands to the waiting process. It holds no credential.
type Answer struct {
	ID        string            `json:"id"`
	Verb      string            `json:"verb"`
	Gate      string            `json:"gate"`
	Seen      string            `json:"seen,omitempty"`
	Config    string            `json:"config,omitempty"` // an absolute path, as given
	Mode      string            `json:"mode,omitempty"`
	Build     string            `json:"build,omitempty"` // of the sender
	Note      string            `json:"note,omitempty"`
	Reason    string            `json:"reason,omitempty"`
	Overrule  string            `json:"overrule,omitempty"`
	Decisions []byte            `json:"decisions,omitempty"` // the text of the file of --decisions
	Live      []string          `json:"live,omitempty"`
	Merged    map[string]string `json:"merged,omitempty"`
	Part      string            `json:"part,omitempty"`
	// Wait and NoWait are --wait and --no-wait.
	Wait   bool `json:"wait,omitempty"`
	NoWait bool `json:"no_wait,omitempty"`
}

// Outcome is how an answer ended: its exit code, or that the sender has to take the run over.
type Outcome struct {
	Code     int  `json:"code"`
	GiveBack bool `json:"give_back,omitempty"`
	End      bool `json:"end,omitempty"` // the process waits no more after this answer
}

// Reply is what Send got back.
type Reply = Outcome

// Stop is the stop that a run waits at: its code, and how long to wait at it, 0 for not at all.
type Stop struct {
	Code string
	For  time.Duration
}

// Waiter is the waiting process of the run whose folder is Dir.
type Waiter struct {
	Dir  string
	Poll time.Duration
	Now  func() time.Time
	// Stop reads the stop that the run waits at now; false when it waits at none.
	Stop func() (Stop, bool)
	// Do runs one answer, with what it prints on out and errw.
	Do    func(ctx context.Context, a Answer, out, errw io.Writer) Outcome
	Ready func() // nil, or called once the wait began
	Held  func() // nil, or called once waiter.lock is taken, before the process touches work.lock

	beforeTake func()           // tests only: called when an answer is pending, before the mailbox lock is taken
	up         func() time.Time // tests only: in place of time.Now, for the time that passed
}

// errCannotTell is what a sender and a takeover say when it can't be told whether a process waits.
var errCannotTell = errors.New("whether a process waits for this run can't be told")

// Halt asks the process that stays for the run in dir to end its work and its wait. Nothing is made for a run that is
// gone.
func Halt(dir string) error {
	if removed(dir) {
		return ErrNoWaiter
	}
	return write(filepath.Join(dir, haltFile), struct{}{})
}

// Haltable has the process call halt once Halt asks it for the run in dir, and holds work.lock until release, so that
// Working says of it that it works before it waits. A request that was there before is nobody's: it goes.
func Haltable(dir string, poll time.Duration, halt func()) (release func()) {
	path := filepath.Join(dir, haltFile)
	_ = os.Remove(path)
	release = func() {}
	if unlock, err := lock.Take(filepath.Join(dir, workLock)); err == nil {
		release = sync.OnceFunc(unlock)
	}
	go func() {
		for ; ; time.Sleep(poll) {
			if _, asked := readOwn(path); asked {
				_ = os.Remove(path)
				halt()
				return
			}
		}
	}()
	return release
}

// Working says whether the process that waits for the run in dir works on an answer now.
func Working(dir string) bool {
	held, _ := lock.HeldOrUnknown(filepath.Join(dir, workLock))
	return held
}

// Held says whether a process waits for the run in dir, and whether that can be told.
func Held(dir string) (held, known bool) { return lock.HeldOrUnknown(filepath.Join(dir, lockFile)) }

type state struct {
	Until time.Time `json:"until"`
}

// Until is until when the run in dir is waited for. A caller asks Held first: with a process that waits, no time means
// that until when is not known.
func Until(dir string) (time.Time, bool) {
	if held, known := Held(dir); !held || !known {
		return time.Time{}, false
	}
	data, ok := readOwn(filepath.Join(dir, stateFile))
	var s state
	if !ok || json.Unmarshal(data, &s) != nil || s.Until.IsZero() {
		return time.Time{}, false
	}
	return s.Until, true
}

// now is the time by the wall clock, which jumps when it is set or the machine sleeps: the monotonic reading of
// time.Now, which does not, is dropped.
func (w *Waiter) now() time.Time {
	if w.Now != nil {
		return w.Now().Round(0)
	}
	return time.Now().Round(0)
}

// Wait waits at the stop that the run stands at, running each answer, until the time of the stop is over, the stop is
// gone for another reason than an answer of this process, the run's folder is gone, a takeover asks for the end, or ctx
// ends. The time is over by the wall clock, which counts the time a machine slept, or by the clock that is never set,
// whichever says it first. A run that stops again gets the time of that stop anew. It returns lock.ErrHeld, wrapped, when
// a process waits for the run already.
//
// What can't be written ends no wait, since the credentials of the process would go with it.
func (w *Waiter) Wait(ctx context.Context) error {
	if stop, waits := w.Stop(); !waits || stop.For <= 0 || removed(w.Dir) {
		return nil
	}
	// The mailbox is taken before waiter.lock: a takeover holds it while it waits for waiter.lock to be free.
	unlock, err := locked(ctx, w.path(mailboxLock), w.Poll, lock.Take)
	if err != nil {
		return err
	}
	stop, waits := w.Stop()
	if !waits || stop.For <= 0 {
		unlock()
		return nil
	}
	release, err := lock.Take(w.path(lockFile))
	if err != nil {
		unlock()
		return err
	}
	ended := false
	end := func() {
		if !ended {
			ended = true
			for _, name := range []string{stateFile, endFile} {
				_ = os.Remove(w.path(name))
			}
			release()
		}
	}
	defer end()
	if w.Held != nil {
		w.Held()
	}
	var until, from time.Time
	begin := func(length time.Duration) {
		until, from = w.now().Add(length), w.elapsing()
		if err := w.write(stateFile, state{Until: until}); err != nil {
			// Rather no time than one that is over: the file goes, or else loses its text.
			if os.Remove(w.path(stateFile)) != nil {
				empty(w.path(stateFile))
			}
		}
	}
	timeIsOver := func() bool { return !w.now().Before(until) || w.elapsing().Sub(from) >= stop.For }
	err = w.sweep()
	if err == nil {
		begin(stop.For)
	}
	unlock()
	if err != nil {
		return err
	}
	if w.Ready != nil {
		w.Ready()
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Without its lock no sender and no takeover finds the process, as after a removal that stopped halfway.
		if _, err := os.Lstat(w.path(lockFile)); errors.Is(err, fs.ErrNotExist) || removed(w.Dir) || w.endAsked() {
			return nil
		}
		now, waits := w.Stop()
		over := timeIsOver() || !waits || now.Code != stop.Code
		pending := usable(w.path(answerFile))
		if !waits && !pending {
			// Without the mailbox lock: the folder may be on its way out, and taking a lock makes its file again.
			return nil
		}
		if pending && w.beforeTake != nil {
			w.beforeTake()
		}
		if pending || over {
			// The end and the taking of an answer are decided under the mailbox lock, so that a sender that posted gets a
			// result or is told that its answer was not taken. A takeover holds that lock until this process is gone.
			unlock, err := lock.Take(w.path(mailboxLock))
			switch {
			case errors.Is(err, lock.ErrHeld): // looked at again
			case err != nil:
				return err
			default:
				if err := ctx.Err(); err != nil {
					unlock()
					return err
				}
				taken, ok := w.take()
				now, waits = w.Stop() // another may have gone on with the run since
				switch gone := !waits || now.Code != stop.Code; {
				case ok:
					unlock()
					out := w.run(ctx, taken)
					after, waits := w.Stop()
					switch {
					case out.End || !waits || after.For <= 0:
						return nil
					case after.Code == stop.Code: // refused, or given back: no time is added
					case out.GiveBack || gone:
						return nil
					default: // the run worked, and stopped again
						stop = after
						begin(after.For)
					}
					continue
				case gone || timeIsOver():
					end() // while the mailbox is held: no answer is posted to a process that ends
					unlock()
					return nil
				}
				unlock()
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(w.Poll):
		}
	}
}

// empty takes the text from the file at path, through no link and without a wait for a pipe.
func empty(path string) {
	if f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0); err == nil { //nolint:gosec // in the run's folder
		_ = f.Close()
	}
}

// elapsing is a reading of the clock that is never set, for the time that passed.
func (w *Waiter) elapsing() time.Time {
	if w.up != nil {
		return w.up()
	}
	return time.Now()
}

var leftover = regexp.MustCompile(`\A(answer\.json|end\.json|stop-[0-9a-f]+\.json|stop-[0-9a-f]+\.json\..*\.tmp|(answer|waiter|end|result-[0-9a-f]+)\.json\..*\.tmp|result-[0-9a-f]+\.json|answer-[0-9a-f]+\.(out|err))\z`)

// sweep removes what an earlier wait left, and only files: with the mailbox lock held.
func (w *Waiter) sweep() error {
	entries, err := os.ReadDir(w.Dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if leftover.MatchString(e.Name()) && e.Type().IsRegular() {
			if err := os.Remove(w.path(e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	// Made now, so that the folder holds the same files all through the wait.
	work, err := lock.Take(w.path(workLock))
	if err != nil {
		return err
	}
	work()
	return nil
}

func (w *Waiter) path(name string) string { return filepath.Join(w.Dir, name) }

func (w *Waiter) write(name string, v any) error { return write(w.path(name), v) }

// write writes v to path as JSON, by a temporary name and a rename, readable by its owner alone.
func write(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp") // mode 0600
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// usable says whether the file at path is one that the waiting process reads: a regular file of its user, which no other
// can write, through no link, within MaxAnswer.
func usable(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && ownedAndSmall(info)
}

func ownedAndSmall(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && int(st.Uid) == os.Getuid() && info.Mode().Perm()&0o022 == 0 && info.Size() <= MaxAnswer
}

func (w *Waiter) endAsked() bool { return usable(w.path(endFile)) }

var idForm = regexp.MustCompile(`\A[0-9a-f]{16}\z`)

// readOwn is the text of the file at path, when it is usable: it follows no link, waits for no pipe, and looks at what
// it opened.
func readOwn(path string) ([]byte, bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // in the run's folder
	if err != nil {
		return nil, false
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !ownedAndSmall(info) {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxAnswer))
	return data, err == nil
}

func read(path string) (a Answer, ok bool) {
	data, ok := readOwn(path)
	if !ok || json.Unmarshal(data, &a) != nil || !idForm.MatchString(a.ID) {
		return Answer{}, false
	}
	return a, true
}

// taken is an answer that was taken: with work.lock held, and the files for what it prints.
type taken struct {
	a        Answer
	out, err *os.File
	done     func()
}

// take takes the pending answer, with the mailbox lock held. A file of this user that is no answer is removed. When
// something for the answer can't be made, as on a full disk, it stays pending.
func (w *Waiter) take() (t taken, ok bool) {
	path := w.path(answerFile)
	if !usable(path) {
		return taken{}, false
	}
	a, ok := read(path)
	if !ok {
		_ = os.Remove(path)
		return taken{}, false
	}
	done, err := lock.Take(w.path(workLock))
	if err != nil {
		return taken{}, false
	}
	t = taken{a: a, done: done}
	var made []string
	for _, f := range []struct {
		to     **os.File
		suffix string
	}{{&t.out, ".out"}, {&t.err, ".err"}} {
		name := w.path("answer-" + a.ID + f.suffix)                              // a name of an id in idForm
		*f.to, err = os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // in the run's folder
		if err != nil {
			break
		}
		made = append(made, name)
	}
	if err == nil {
		err = os.Remove(path)
	}
	if err != nil {
		for _, name := range made {
			_ = os.Remove(name)
		}
		t.close()
		return taken{}, false
	}
	return t, true
}

func (t taken) close() {
	for _, f := range []*os.File{t.out, t.err} {
		if f != nil {
			_ = f.Close()
		}
	}
	t.done()
}

// run runs the taken answer and writes its result. Its sender says that it may have been taken when no result can be
// written; a result is written by a new file in the folder, so none is made for a folder that is gone.
func (w *Waiter) run(ctx context.Context, t taken) Outcome {
	defer t.close()
	work, stop := context.WithCancel(ctx)
	asked, done := make(chan struct{}), make(chan struct{})
	go func() { // until the sender asks to stop the work, or the work is done
		defer close(asked)
		for {
			select {
			case <-done:
				return
			case <-time.After(w.Poll):
			}
			if usable(w.path(stopName(t.a.ID))) {
				stop()
				return
			}
		}
	}()
	out := w.Do(work, t.a, t.out, t.err)
	close(done)
	<-asked
	stop()
	_ = os.Remove(w.path(stopName(t.a.ID)))
	_ = w.write("result-"+t.a.ID+".json", out)
	return out
}

// stopName is the file by which the sender of the answer id asks to stop the work on it.
func stopName(id string) string { return "stop-" + id + ".json" }

// hungUp says whether ctx was cancelled by a hangup, as signal.NotifyContext says it: the sender's terminal is gone, and
// nobody asked to stop the run.
func hungUp(ctx context.Context) bool {
	cause := context.Cause(ctx)
	return cause != nil && cause.Error() == syscall.SIGHUP.String()+" signal received"
}

// locked takes the lock at path with take, waiting for it. A sender takes with lock.TakeThere: a wait made mailbox.lock,
// and a sender makes nothing again in a folder that is being removed.
func locked(ctx context.Context, path string, poll time.Duration, take func(string) (func(), error)) (unlock func(), err error) {
	for {
		unlock, err = take(path)
		if !errors.Is(err, lock.ErrHeld) {
			return unlock, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(poll):
		}
	}
}

// Notice has Send say, once, that its answer is still pending after After: working is whether the process works on another
// answer then.
type Notice struct {
	After time.Duration
	Say   func(working bool)
	LetGo <-chan struct{} // nil, or closed to have a sender that follows on return ErrLetGo
}

// ErrLetGo is what a sender says that gave up on the result of an answer which it had asked to stop.
var ErrLetGo = errors.New("the answer is followed no longer")

// Send hands a to the process that waits for the run in dir, copies what the answer prints to out and errw as it comes,
// and returns how it ended. It never sends again by itself.
func Send(ctx context.Context, dir string, a Answer, out, errw io.Writer, poll time.Duration, notices ...Notice) (Reply, error) {
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return Reply{}, err
	}
	a.ID = hex.EncodeToString(id)
	if err := post(ctx, dir, a, poll); err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			err = errors.Join(ErrNotTaken, err) // cancelled before it posted
		}
		return Reply{}, err
	}
	at := func(name string) string { return filepath.Join(dir, name) }
	result := at("result-" + a.ID + ".json")
	printed := []*tail{{path: at("answer-" + a.ID + ".out"), to: out}, {path: at("answer-" + a.ID + ".err"), to: errw}}
	finish := func(reply Reply, err error) (Reply, error) {
		for _, t := range printed {
			t.copy()
			_ = os.Remove(t.path)
		}
		_ = os.Remove(result)
		_ = os.Remove(at(stopName(a.ID))) // asked just as the work ended
		return reply, err
	}
	posted := time.Now()
	var cancelled error // why a sender that follows on was told to stop
	var letGo <-chan struct{}
	if len(notices) > 0 {
		letGo = notices[0].LetGo
	}
	for {
		for _, t := range printed {
			t.copy()
		}
		if len(notices) > 0 && notices[0].Say != nil && time.Since(posted) >= notices[0].After {
			if pending, ok := read(at(answerFile)); ok && pending.ID == a.ID {
				notices[0].Say(Working(dir))
				notices = nil
			}
		}
		if reply, ok := resultIn(result); ok {
			return finish(reply, nil)
		}
		if reply, done, err := gone(dir, a.ID, result); done {
			if err != nil && cancelled != nil {
				err = errors.Join(err, cancelled)
			}
			return finish(reply, err)
		}
		select {
		case <-ctx.Done():
			reply, err := withdraw(dir, a.ID, poll)
			// An answer that is worked on is stopped, and followed to its result.
			if errors.Is(err, ErrMaybeTaken) && !hungUp(ctx) && Working(dir) && !removed(dir) && write(at(stopName(a.ID)), struct{}{}) == nil {
				cancelled, ctx = ctx.Err(), context.WithoutCancel(ctx)
				continue
			}
			if ended, ok := resultIn(result); ok { // written since: the work was over just then
				reply, err = ended, nil
			}
			if err != nil {
				err = errors.Join(err, ctx.Err())
			}
			return finish(reply, err)
		case <-letGo:
			if ctx.Err() != nil { // both came since the last look: the answer is taken back first
				continue
			}
			// Nothing is removed: the request to stop stays for the process, and the result for nobody goes with the next wait.
			return Reply{}, ErrLetGo
		case <-time.After(poll):
		}
	}
}

// withdraw takes back the answer id of a sender that is cancelled, so that no process runs it later.
func withdraw(dir, id string, poll time.Duration) (Reply, error) {
	result := filepath.Join(dir, "result-"+id+".json")
	if reply, ok := resultIn(result); ok {
		return reply, nil
	}
	if removed(dir) {
		return Reply{}, ErrMaybeTaken
	}
	ctx, cancel := context.WithTimeout(context.Background(), cancelWait)
	defer cancel()
	unlock, err := locked(ctx, filepath.Join(dir, mailboxLock), poll, lock.TakeThere)
	if err != nil {
		return Reply{}, ErrMaybeTaken
	}
	defer unlock()
	path := filepath.Join(dir, answerFile)
	if a, ok := read(path); ok && a.ID == id && os.Remove(path) == nil {
		return Reply{}, ErrNotTaken
	}
	if reply, ok := resultIn(result); ok { // written since the first look
		return reply, nil
	}
	return Reply{}, ErrMaybeTaken
}

// post puts a into the mailbox of the run in dir.
func post(ctx context.Context, dir string, a Answer, poll time.Duration) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if len(data) > MaxAnswer {
		return fmt.Errorf("the answer is %d bytes, and the process that waits takes %d at most", len(data), MaxAnswer)
	}
	// Nothing is made for a run that nobody waits for, or that is gone.
	switch held, known := Held(dir); {
	case !known:
		return errCannotTell
	case !held || removed(dir):
		return ErrNoWaiter
	}
	unlock, err := locked(ctx, filepath.Join(dir, mailboxLock), poll, lock.TakeThere)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNoWaiter
	}
	if err != nil {
		return err
	}
	defer unlock()
	switch held, known := Held(dir); { // it ends with this lock held, so it may have ended meanwhile
	case !known:
		return errCannotTell
	case !held:
		return ErrNoWaiter
	}
	path := filepath.Join(dir, answerFile)
	if _, err := os.Lstat(path); err == nil {
		if usable(path) {
			return ErrPending
		}
		return fmt.Errorf("%s is no answer, and none can be posted while it is there: look at it, and remove it", path)
	}
	return write(path, a)
}

func resultIn(path string) (Reply, bool) {
	var reply Reply
	data, ok := readOwn(path)
	return reply, ok && json.Unmarshal(data, &reply) == nil
}

// gone says whether no result can come any more for the answer id, and why. It decides with the mailbox held, so that
// no process takes the answer meanwhile; while another holds it, it says nothing yet.
func gone(dir, id, result string) (reply Reply, done bool, err error) {
	if removed(dir) { // nothing is made in its place
		return Reply{}, true, ErrMaybeTaken
	}
	unlock, err := lock.TakeThere(filepath.Join(dir, mailboxLock))
	if errors.Is(err, lock.ErrHeld) {
		return Reply{}, false, nil
	}
	if err != nil {
		return Reply{}, true, errors.Join(ErrMaybeTaken, err)
	}
	defer unlock()
	path := filepath.Join(dir, answerFile)
	if a, ok := read(path); ok && a.ID == id {
		if held, known := Held(dir); held || !known {
			return Reply{}, false, nil
		}
		if err := os.Remove(path); err != nil {
			return Reply{}, true, errors.Join(ErrMaybeTaken, err)
		}
		return Reply{}, true, ErrNotTaken
	}
	if held, known := lock.HeldOrUnknown(filepath.Join(dir, workLock)); held || !known {
		return Reply{}, false, nil // it is worked on
	}
	if reply, ok := resultIn(result); ok { // written since the last look
		return reply, true, nil
	}
	return Reply{}, true, ErrMaybeTaken
}

// Tail copies what is added to a file, which it holds open: what was written is read also when the file was removed.
type Tail struct {
	f  *os.File
	to io.Writer
}

// OpenTail is the Tail of the file at path, which copies to to. It follows no link and waits for no pipe.
func OpenTail(path string, to io.Writer) (*Tail, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // in the run's folder
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.Join(err, fmt.Errorf("%s is no file", path))
	}
	return &Tail{f, to}, nil
}

// Copy copies what was added since the last Copy.
func (t *Tail) Copy() { _, _ = io.Copy(t.to, t.f) }

// Close closes the file.
func (t *Tail) Close() error { return t.f.Close() }

// tail copies what is added to a file.
type tail struct {
	path string
	to   io.Writer
	at   int64
}

func (t *tail) copy() {
	f, err := os.OpenFile(t.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // in the run's folder
	if err != nil {
		return
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return
	}
	if _, err := f.Seek(t.at, io.SeekStart); err != nil {
		return
	}
	n, _ := io.Copy(t.to, f)
	t.at += n
}

// ErrEndAsked is a takeover that was stopped once it had asked the process to end.
var ErrEndAsked = errors.New("the process that waited for this run was asked to end, and may have ended")

// Takeover takes the run in dir from the process that waits for it, for a command that will work on it: with the
// mailbox held, so that no answer is posted or taken meanwhile, it makes check, then asks the process to end and returns
// when it has. An answer that is pending stays untaken, and its sender withdraws it. It is ErrBusy while the process
// works on an answer, and check's error leaves the process waiting. With no waiting process it checks alone.
func Takeover(ctx context.Context, dir string, check func() error, poll time.Duration, notices ...Notice) error {
	if removed(dir) {
		return errors.New("the run is gone")
	}
	unlock, err := locked(ctx, filepath.Join(dir, mailboxLock), poll, lock.Take)
	if err != nil {
		return err
	}
	defer unlock()
	held, known := Held(dir)
	if !known {
		return errCannotTell
	}
	if held {
		if working, known := lock.HeldOrUnknown(filepath.Join(dir, workLock)); working || !known {
			return ErrBusy
		}
	}
	if err := check(); err != nil || !held {
		return err
	}
	if err := write(filepath.Join(dir, endFile), struct{}{}); err != nil {
		return err
	}
	for asked := time.Now(); ; {
		if held, known := Held(dir); !held && known {
			return nil
		}
		if len(notices) > 0 && time.Since(asked) >= notices[0].After {
			notices[0].Say(false)
			notices = nil
		}
		select {
		case <-ctx.Done():
			_ = os.Remove(filepath.Join(dir, endFile)) // the process may have seen it
			return errors.Join(ErrEndAsked, ctx.Err())
		case <-time.After(poll):
		}
	}
}
