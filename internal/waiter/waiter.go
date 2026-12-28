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
	"syscall"
	"time"

	"github.com/ouroboric-dev/odin/internal/lock"
)

const (
	lockFile    = "waiter.lock"
	stateFile   = "waiter.json"
	mailboxLock = "mailbox.lock"
	workLock    = "work.lock"
	answerFile  = "answer.json"
	endFile     = "end.json"
)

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

	beforeTake func() // tests only: called when an answer is pending, before the mailbox lock is taken
}

// Held says whether a process waits for the run in dir, and whether that can be told.
func Held(dir string) (held, known bool) { return lock.HeldOrUnknown(filepath.Join(dir, lockFile)) }

type state struct {
	Until time.Time `json:"until"`
}

// Until is until when the run in dir is waited for.
func Until(dir string) (time.Time, bool) {
	if held, known := Held(dir); !held || !known {
		return time.Time{}, false
	}
	data, err := os.ReadFile(filepath.Join(dir, stateFile))
	var s state
	if err != nil || json.Unmarshal(data, &s) != nil || s.Until.IsZero() {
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
// ends. A run that stops again gets the time of that stop anew. It returns lock.ErrHeld, wrapped, when a process
// waits for the run already.
func (w *Waiter) Wait(ctx context.Context) error {
	stop, waits := w.Stop()
	if !waits || stop.For <= 0 {
		return nil
	}
	release, err := lock.Take(w.path(lockFile))
	if err != nil {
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
	until := w.now().Add(stop.For)
	if err := w.begin(ctx, until); err != nil {
		return err
	}
	if w.Ready != nil {
		w.Ready()
	}
	for {
		if _, err := os.Stat(w.Dir); errors.Is(err, fs.ErrNotExist) {
			return nil // nothing is made in its place
		}
		if w.endAsked() {
			return nil
		}
		now, waits := w.Stop()
		over := !w.now().Before(until) || !waits || now.Code != stop.Code
		pending := usable(w.path(answerFile))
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
				a, work, ok, err := w.take()
				if err != nil {
					unlock()
					return err
				}
				now, waits = w.Stop() // another may have gone on with the run since
				switch gone := !waits || now.Code != stop.Code; {
				case ok:
					unlock()
					out, err := w.run(ctx, a)
					work()
					if err != nil {
						return err
					}
					after, waits := w.Stop()
					switch {
					case !waits || after.For <= 0:
						return nil
					case after.Code == stop.Code: // refused, or given back: no time is added
					case out.GiveBack || gone:
						return nil
					default: // the run worked, and stopped again
						stop, until = after, w.now().Add(after.For)
						if err := w.write(stateFile, state{Until: until}); err != nil {
							return err
						}
					}
					continue
				case gone || !w.now().Before(until):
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

var leftover = regexp.MustCompile(`\A(answer\.json|end\.json|(answer|waiter|end|result-[0-9a-f]+)\.json\..*\.tmp|result-[0-9a-f]+\.json|answer-[0-9a-f]+\.(out|err))\z`)

// begin removes what an earlier wait left, under the mailbox lock, and writes until.
func (w *Waiter) begin(ctx context.Context, until time.Time) error {
	unlock, err := locked(ctx, w.path(mailboxLock), w.Poll)
	if err != nil {
		return err
	}
	defer unlock()
	entries, err := os.ReadDir(w.Dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if leftover.MatchString(e.Name()) && !e.IsDir() {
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
	return w.write(stateFile, state{Until: until})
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

func read(path string) (a Answer, ok bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // in the run's folder
	if err != nil {
		return Answer{}, false
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !ownedAndSmall(info) {
		return Answer{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxAnswer))
	if err != nil || json.Unmarshal(data, &a) != nil || !idForm.MatchString(a.ID) {
		return Answer{}, false
	}
	return a, true
}

// take takes the pending answer, with the mailbox lock held: it removes the file and returns the answer with work.lock
// held. A file that is no answer is removed and not taken.
func (w *Waiter) take() (a Answer, done func(), ok bool, err error) {
	path := w.path(answerFile)
	if !usable(path) {
		return Answer{}, nil, false, nil
	}
	a, ok = read(path)
	if !ok {
		return Answer{}, nil, false, os.Remove(path)
	}
	done, err = lock.Take(w.path(workLock))
	if err != nil {
		return Answer{}, nil, false, err
	}
	if err := os.Remove(path); err != nil {
		done()
		return Answer{}, nil, false, err
	}
	return a, done, true, nil
}

// run runs the answer a, with what it prints in two files of the run's folder, and writes its result.
func (w *Waiter) run(ctx context.Context, a Answer) (Outcome, error) {
	var files [2]*os.File
	for i, suffix := range []string{".out", ".err"} {
		f, err := os.OpenFile(w.path("answer-"+a.ID+suffix), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a name of an id in idForm
		if err != nil {
			return Outcome{}, err
		}
		defer f.Close()
		files[i] = f
	}
	out := w.Do(ctx, a, files[0], files[1])
	if _, err := os.Stat(w.Dir); errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	return out, w.write("result-"+a.ID+".json", out)
}

// locked takes the lock at path, waiting for it.
func locked(ctx context.Context, path string, poll time.Duration) (unlock func(), err error) {
	for {
		unlock, err = lock.Take(path)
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

// Send hands a to the process that waits for the run in dir, copies what the answer prints to out and errw as it comes,
// and returns how it ended. It never sends again by itself.
func Send(ctx context.Context, dir string, a Answer, out, errw io.Writer, poll time.Duration) (Reply, error) {
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return Reply{}, err
	}
	a.ID = hex.EncodeToString(id)
	if err := post(ctx, dir, a, poll); err != nil {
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
		return reply, err
	}
	for {
		for _, t := range printed {
			t.copy()
		}
		if reply, ok := resultIn(result); ok {
			return finish(reply, nil)
		}
		if reply, done, err := gone(dir, a.ID, result); done {
			return finish(reply, err)
		}
		select {
		case <-ctx.Done():
			return Reply{}, ctx.Err()
		case <-time.After(poll):
		}
	}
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
	if held, _ := Held(dir); !held { // nothing is made for a run that nobody waits for
		return ErrNoWaiter
	}
	unlock, err := locked(ctx, filepath.Join(dir, mailboxLock), poll)
	if err != nil {
		return err
	}
	defer unlock()
	if held, known := Held(dir); !held || !known { // it ended meanwhile: it ends with this lock held
		return ErrNoWaiter
	}
	if _, err := os.Lstat(filepath.Join(dir, answerFile)); err == nil {
		return ErrPending
	}
	return write(filepath.Join(dir, answerFile), a)
}

func resultIn(path string) (Reply, bool) {
	var reply Reply
	data, err := os.ReadFile(path) //nolint:gosec // in the run's folder
	return reply, err == nil && json.Unmarshal(data, &reply) == nil
}

// gone says whether no result can come any more for the answer id, and why. It decides with the mailbox held, so that
// no process takes the answer meanwhile; while another holds it, it says nothing yet.
func gone(dir, id, result string) (reply Reply, done bool, err error) {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) { // nothing is made in its place
		return Reply{}, true, ErrMaybeTaken
	}
	unlock, err := lock.Take(filepath.Join(dir, mailboxLock))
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

// Takeover takes the run in dir from the process that waits for it, for a command that will work on it: with the
// mailbox held, so that no answer is posted or taken meanwhile, it makes check, then asks the process to end and returns
// when it has. An answer that is pending stays untaken, and its sender withdraws it. It is ErrBusy while the process
// works on an answer, and check's error leaves the process waiting. With no waiting process it checks alone.
func Takeover(ctx context.Context, dir string, check func() error, poll time.Duration) error {
	unlock, err := locked(ctx, filepath.Join(dir, mailboxLock), poll)
	if err != nil {
		return err
	}
	defer unlock()
	held, known := Held(dir)
	if !known {
		return errors.New("whether a process waits for this run can't be told")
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
	for {
		if held, known := Held(dir); !held && known {
			return nil
		}
		select {
		case <-ctx.Done():
			_ = os.Remove(filepath.Join(dir, endFile))
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}
