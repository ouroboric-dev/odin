package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/waiter"
)

// A command that is to stay for its run starts ygg a second time (change a-run-that-waits, R6). The second process runs
// the command: its sources share the terminal, and once the run is open it leaves the terminal and waits there. The first
// one follows it: it copies what the second writes, and returns its exit code.
//
// A socket and two pipes join them, the second process's files 3, 4 and 5: over the socket the first one gives the values
// of its environment, on a pipe the second one says where it is, and on the other the first one says what to stop. A
// pipe could be opened through /proc by another program of the user before the second process is marked; a socket
// cannot, and the second process takes it only from the process that started it. The values are in no argument and no file, and not in
// the environment that the second process is started with, which holds the marker and TZ alone. So what the Go runtime reads as
// it starts (GODEBUG, GOMAXPROCS, and on purpose GOTRACEBACK) has no effect on the second process.

// Detach is set by cmd/ygg, as Unsetenv is: only the ygg program may start itself a second time.
var Detach bool

// secondMarker is the one variable of the second process's first environment. No help names it.
const secondMarker = "YGG_SECOND_PROCESS"

// markerValue is what the marker is set to. A test gives its second process something to read there.
var markerValue = "1"

// terminalIn says whether the command was given a terminal as its standard input. A test says so for a command that has
// none.
var terminalIn = func(c *command) bool { return isTerminal(c.in) }

// markToStay is mark, for a command that is to start a second process. A test says that it cannot.
var markToStay = mark

// waitsFor says whether a command with f, of the run id, is to leave a process that stays for the run: it was given a
// terminal or --wait, and no --no-wait, and the config of the run does not say wait: 0. id is "" for a run that starts.
func (c *command) waitsFor(f *flags, id string) bool {
	if f.noWait || !f.wait && !terminalIn(c) {
		return false
	}
	path := f.config
	if path == "" && id != "" {
		if s, err := run.LoadStateToRead(run.Dir(f.project, id)); err == nil {
			path = s.ConfigPath
		}
	}
	cfg, _, err := credentials.Load(path, adapters.All)
	// A config that does not load is for the command itself to refuse.
	if err != nil || cfg.Wait == nil || *cfg.Wait != 0 {
		return true
	}
	if f.wait {
		shell.Tell(c.err, "ygg: warning: --wait has no effect: the config says wait: 0, which leaves no process\n")
	}
	return false
}

// beforeAnswerActs is for a test: a waiting second process calls it for an answer, before the answer acts.
var beforeAnswerActs func(context.Context)

// beforeDetachedWord is for a test: the second process calls it once it left the terminal, before it says so.
var beforeDetachedWord = func(c *command, runDir string) {}

// openedWait is how long the second process waits for the first one to open the files of what it copied, before it
// goes on to the wait, which sweeps them. A test gives it less.
var openedWait = 10 * time.Second

const (
	wordMarked   = "marked"
	wordDetached = "detached "
	wordCode     = "code "
	wordOpened   = "opened"
	wordOut      = "out " // what the file of stdout did not take, as base64
	wordErr      = "err "
	wordStop     = "stop"
)

// handover is what the first process gives the second one.
type handover struct {
	Env      [][]byte `json:"env"` // bytes: a value need not be UTF-8, which a JSON string has to be
	TakeOver bool     `json:"take_over,omitempty"`
	// Decisions is the text of the file of --decisions that the first process read already.
	Decisions []byte `json:"decisions,omitempty"`
}

// followed are the two files that the second process writes to once it left the terminal.
type followed struct{ Out, Err []byte }

// second is what a command has in the second process.
type second struct {
	takeOver       bool
	decisions      []byte // of --decisions, when the first process read it
	stoppable      func() // lets go of work.lock: from leaving the terminal until the wait began
	stdout, stderr *switched
	words          *os.File // to the first process
	said           chan string
	mu             sync.Mutex // for what orWords sends
	signals        stopper
	waiting        context.Context // the wait ends with it
	files          []*os.File
	left           bool // it left the terminal
	reported       bool
}

// stopper is what a signal ends in the second process: the work in hand, or the wait when it works on nothing.
type stopper struct {
	mu        sync.Mutex
	work, end context.CancelFunc
	stopped   bool // the first process asked before there was any work to stop
}

// doing says what ends the work in hand, nil for none.
func (s *stopper) doing(work context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.work = work
	if work != nil && s.stopped {
		s.stopped = false
		work()
	}
}

// own is a signal of the second process itself, which is to go: it ends the work in hand and the wait.
func (s *stopper) own() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, end := range []context.CancelFunc{s.work, s.end} {
		if end != nil {
			end()
		}
	}
}

// followers is a signal of the first process, which stops work and ends no wait.
func (s *stopper) followers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.work != nil:
		s.work()
	case s.end == nil:
		s.stopped = true
	}
}

// contexts gives the second process the context of its work, which it returns, and that of its wait. Neither ends with
// ctx, the program's: a signal ends one or the other.
func (s *second) contexts(ctx context.Context) context.Context {
	base := context.WithoutCancel(ctx)
	work, stopWork := context.WithCancel(base)
	wait, endWait := context.WithCancel(base)
	s.waiting = wait
	s.signals.doing(stopWork)
	s.signals.mu.Lock()
	s.signals.end = endWait
	s.signals.mu.Unlock()
	if ctx.Err() != nil { // a signal that came before this process listened for itself
		stopWork()
		endWait()
	}
	return work
}

// switched writes where it was last told to.
type switched struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *switched) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func (s *switched) to(w io.Writer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.w = w
}

// orWords writes to a file of the run's folder, and sends the first process what the file did not take: on a full disk
// the reason that the run is not waited for would be lost.
type orWords struct {
	file io.Writer
	s    *second
	word string
}

func (o orWords) Write(p []byte) (int, error) {
	n, err := o.file.Write(p)
	if err != nil {
		o.s.mu.Lock()
		defer o.s.mu.Unlock()
		for rest := p[n:]; len(rest) > 0; {
			part := rest[:min(len(rest), 16<<10)] // a line that the first process can read
			rest = rest[len(part):]
			_, _ = fmt.Fprintln(o.s.words, o.word+base64.StdEncoding.EncodeToString(part))
		}
	}
	return len(p), nil
}

// becomeSecond makes this process the second one: it marks itself, says so, and takes the environment from the first one.
// Nothing is read when it was not started so.
func becomeSecond() (*second, error) {
	plain := errors.New("this process was not started by ygg as its second one: unset " + secondMarker)
	for fd, kind := range map[int]uint32{3: syscall.S_IFSOCK, 4: syscall.S_IFIFO, 5: syscall.S_IFIFO} {
		var st syscall.Stat_t
		if syscall.Fstat(fd, &st) != nil || uint32(st.Mode)&syscall.S_IFMT != kind {
			return nil, plain
		}
	}
	if !peerIsParent(3) { // before anything else: a socket of another's making gives nothing
		return nil, plain
	}
	for fd := 3; fd <= 5; fd++ {
		syscall.CloseOnExec(fd) // no program that this one starts has a pipe
	}
	if err := mark(); err != nil {
		return nil, err
	}
	// The two pipes that stay open move up, so that an argument such as /dev/fd/4 names none of them.
	var up [2]uintptr
	for i := range up {
		fd, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(4+i), syscall.F_DUPFD_CLOEXEC, 100)
		if errno != 0 {
			return nil, errno
		}
		up[i] = fd
		_ = syscall.Close(4 + i)
	}
	values, words, stops := os.NewFile(3, "values"), os.NewFile(up[0], "words"), os.NewFile(up[1], "stops")
	gone := errors.New("the process that started this one ended before it gave what this one needs")
	if _, err := fmt.Fprintln(words, wordMarked); err != nil {
		return nil, gone
	}
	data, err := io.ReadAll(values)
	_ = values.Close() // before any source runs
	var given handover
	if err != nil || json.Unmarshal(data, &given) != nil {
		return nil, gone
	}
	_ = os.Unsetenv(secondMarker)
	for _, kv := range given.Env {
		name, value, ok := strings.Cut(string(kv), "=")
		if !ok || name == secondMarker {
			continue
		}
		// It names a folder, and the process leaves the folder that it was started in. A relative YGG_HOME is refused and a
		// relative XDG_STATE_HOME is not used, here as in any ygg, so they stay as they are.
		if name == "XDG_CONFIG_HOME" && value != "" {
			value = absolute(value)
		}
		_ = os.Setenv(name, value)
	}
	s := &second{takeOver: given.TakeOver, decisions: given.Decisions, words: words, said: make(chan string, 8)}
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		for range signals {
			s.signals.own()
		}
	}()
	go func() {
		defer close(s.said)
		for lines := bufio.NewScanner(stops); lines.Scan(); {
			if lines.Text() == wordStop { // the first process's signal
				s.signals.followers()
				continue
			}
			select {
			case s.said <- lines.Text():
			default:
			}
		}
	}()
	// A closed terminal ends the first process alone. The signal is heard and not ignored, once nothing else hears it:
	// a program that this process starts would inherit that it is ignored.
	signal.Ignore(syscall.SIGHUP)
	signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
	return s, nil
}

// leaveTerminal has the second process write to two files of the run's folder from here on, run no credential's command
// any more, and leave the terminal, its session and its folder.
func (c *command) leaveTerminal(runDir string) error {
	s := c.second
	if s == nil || s.left {
		return nil
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	var names followed
	for _, f := range []struct {
		name   *[]byte
		suffix string
		to     *switched
	}{{&names.Out, ".out", s.stdout}, {&names.Err, ".err", s.stderr}} {
		path := absolute(filepath.Join(runDir, "answer-"+hex.EncodeToString(id)+f.suffix))
		*f.name = []byte(path)
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // in the run's folder
		if err != nil {
			return err
		}
		s.files = append(s.files, file)
	}
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	if c.holder != nil {
		c.holder.Seal()
		c.holder.Settle()
	}
	c.flush() // what was written so far is the terminal's
	s.stdout.to(orWords{s.files[0], s, wordOut})
	s.stderr.to(orWords{s.files[1], s, wordErr})
	s.left = true
	// From here on nothing at the terminal stops this process: ygg run stop does, also before it first waits.
	s.stoppable = waiter.Haltable(runDir, defaultWaits().poll, s.signals.own)
	if _, err := syscall.Setsid(); err != nil {
		return fmt.Errorf("leaving the terminal's session: %w", err)
	}
	c.in = strings.NewReader("")
	if err := closeStd(null); err != nil {
		return err
	}
	// The run is open, so what an argument named is read: the process does not keep the caller's file for hours.
	_, named := namedFiles(c.argv)
	for fd := range named {
		_ = syscall.Close(fd)
	}
	if err := os.Chdir("/"); err != nil {
		return err
	}
	beforeDetachedWord(c, runDir)
	data, err := json.Marshal(names)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(s.words, wordDetached+string(data)) // the first process may be gone: the run goes on
	// The wait sweeps the files away as it begins: the first process has them open before that.
	for timeout := time.After(openedWait); ; {
		select {
		case word, ok := <-s.said:
			if ok && word != wordOpened {
				continue
			}
		case <-timeout:
		}
		break
	}
	return nil
}

// sendCode gives the first process the exit code, after the run was closed: the files and the pipes are closed then.
func (c *command) sendCode(code int) {
	s := c.second
	if s == nil || s.reported {
		return
	}
	s.reported = true
	if s.stoppable != nil {
		s.stoppable()
	}
	c.flush()
	s.stdout.to(io.Discard)
	s.stderr.to(io.Discard)
	for _, f := range s.files {
		_ = f.Close()
	}
	_, _ = fmt.Fprintln(s.words, wordCode+strconv.Itoa(code))
	_ = s.words.Close()
}

// decisions is the text of the file of --decisions that this command has already, nil when it is to read it.
func (c *command) decisions() []byte {
	if c.second != nil && c.second.decisions != nil {
		return c.second.decisions
	}
	return c.readDecisions
}

// toSecond has a second process run this command, and follows it, when this process may start one and is not that one.
// done is false when the command is to go on here.
func (c *command) toSecond(takeOver bool) (code int, done bool) {
	if !Detach || c.second != nil {
		return 0, false
	}
	return c.follow(takeOver)
}

// absolutePaths makes every path that f holds absolute, for the second process, which leaves its folder.
func absolutePaths(f *flags) {
	for _, path := range []*string{&f.project, &f.config, &f.brief, &f.design, &f.resources, &f.decisions} {
		if *path != "" {
			*path = absolute(*path)
		}
	}
	if run.ServeFile(f.serve) { // names of endpoints stay as they are
		f.serve = absolute(f.serve)
	}
	for name, dir := range f.libraries {
		f.libraries[name] = absolute(dir)
	}
	// The graph stays as it was given: whether <library>/<graph> is a library's or a folder is the config's to say
	// (run.LibraryGraph), and the run resolves it, and records its whole path, before the process leaves its folder.
}

// namedFile is an argument that names an open file, as a shell's <(command) does.
var namedFile = regexp.MustCompile(`(?:\A|=)(?:/dev/fd|/proc/self/fd)/([0-9]+)\z`)

// namedFiles is the files that the caller left open and argv names, which the second process is to have too. One whose
// number its own three files take, 3 to 5, is moved up, and the argument with it.
func namedFiles(argv []string) (args []string, keep map[int]bool) {
	args, keep = slices.Clone(argv), map[int]bool{}
	for i, a := range args {
		m := namedFile.FindStringSubmatchIndex(a)
		if m == nil {
			continue
		}
		fd, err := strconv.Atoi(a[m[2]:m[3]])
		flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
		if err != nil || fd <= 2 || errno != 0 || flags&syscall.FD_CLOEXEC != 0 {
			continue // not a file of the caller's
		}
		if fd <= 5 {
			moved, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_DUPFD, 10)
			if errno != 0 {
				continue
			}
			fd = int(moved)
			args[i] = a[:m[2]] + strconv.Itoa(fd)
		}
		keep[fd] = true
	}
	return args, keep
}

// follow starts the second process, which runs the command, and follows it to its exit code. takeOver says that the
// second one takes the run over from the process that waits for it. started is false when no second process can be.
func (c *command) follow(takeOver bool) (code int, started bool) {
	if err := markToStay(); err != nil {
		if takeOver {
			return c.refuse(fmt.Errorf("the run's waiting process cannot be replaced: %w", err)), true
		}
		if c.wait { // who only has a terminal asked for no wait
			shell.Tell(c.err, "ygg: warning: this run is not waited for: %v\n", err)
		}
		return 0, false
	}
	code, err := c.followSecond(takeOver)
	if err != nil {
		shell.Tell(c.err, "ygg: %v\n", err)
		return ExitFailed, true
	}
	return code, true
}

func (c *command) followSecond(takeOver bool) (int, error) {
	argv, keep := namedFiles(c.argv) // before this process opens a file of its own
	var pipes [6]*os.File            // values, words, stops: each a read end and a write end
	for i := 0; i < len(pipes); i += 2 {
		join := os.Pipe
		if i == 0 {
			join = socketpair
		}
		r, w, err := join()
		if err != nil {
			return 0, err
		}
		pipes[i], pipes[i+1] = r, w
		defer r.Close()
		defer w.Close()
	}
	valuesR, valuesW, wordsR, wordsW, stopsR, stopsW := pipes[0], pipes[1], pipes[2], pipes[3], pipes[4], pipes[5]
	cmd := exec.Command("/proc/self/exe", argv...) //nolint:gosec // this program, with its own arguments
	cmd.Args[0] = os.Args[0]
	cmd.Env = []string{secondMarker + "=" + markerValue}
	// The time zone is read at the first use of local time, which can be before the values are here. It is no secret.
	if zone, ok := os.LookupEnv("TZ"); ok {
		cmd.Env = append(cmd.Env, "TZ="+zone)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.in, c.rawOut, c.rawErr
	cmd.ExtraFiles = []*os.File{valuesR, wordsW, stopsR}
	// Heard from before the second process runs: it may have left the terminal's group when Ctrl-C comes.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	// A signal from before this process listened here has ended its context, and nobody else hears of it.
	if err := c.ctx.Err(); err != nil {
		return 0, fmt.Errorf("stopped before the work began: %w", err)
	}
	if err := closeInherited(keep); err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("starting ygg again: %w", err)
	}
	_, _, _ = valuesR.Close(), wordsW.Close(), stopsR.Close()
	words := make(chan string, 8)
	go func() {
		defer close(words)
		for lines := bufio.NewScanner(wordsR); lines.Scan(); {
			words <- lines.Text()
		}
	}()
	ended := errors.New("the process that was to work on the run ended: look at the run with ygg view status before you go on with it")
	if word, ok := <-words; !ok || word != wordMarked {
		return 0, ended
	}
	given := handover{TakeOver: takeOver, Decisions: c.readDecisions}
	for _, kv := range c.env() {
		given.Env = append(given.Env, []byte(kv))
	}
	data, err := json.Marshal(given)
	if err != nil {
		return 0, err
	}
	_, err = valuesW.Write(data)
	if err = errors.Join(err, valuesW.Close()); err != nil {
		return 0, ended
	}
	c.environ = func() []string { return nil } // the values are the second process's now
	return followWords(words, signals, stopsW, c.out, c.err, ended)
}

// stillAtWork is what a command says that lets a process go which does not react to being told to stop.
const stillAtWork = "not waiting any longer: the process may still be at work"

// secondSignal is closed at the second SIGINT or SIGTERM of this process: the first one stops the work, and the second
// one gives up on a process that does not react. Only the ygg program hears them; stop ends the listening.
func secondSignal() (again <-chan struct{}, stop func()) {
	if !Detach {
		return nil, func() {}
	}
	signals, done, second := make(chan os.Signal, 4), make(chan struct{}), make(chan struct{})
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		for n := 0; n < 2; n++ {
			select {
			case <-signals:
			case <-done:
				return
			}
		}
		close(second)
	}()
	return second, func() {
		signal.Stop(signals)
		close(done)
	}
}

// followWords copies what the second process writes, sends it what a signal of this process asks, and returns its code.
func followWords(words <-chan string, signals <-chan os.Signal, stops io.Writer, out, errw io.Writer, ended error) (int, error) {
	var tails []*waiter.Tail
	var paths []string
	defer func() {
		for i, t := range tails {
			t.Copy()
			_ = t.Close()
			_ = os.Remove(paths[i])
		}
	}()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	asked := false // the second process was told to stop
	for {
		select {
		case <-tick.C:
			for _, t := range tails {
				t.Copy()
			}
		case sig := <-signals:
			if sig == syscall.SIGHUP {
				return ExitFailed, nil // this process alone: the run goes on
			}
			if asked {
				shell.Tell(errw, "ygg: %s. Look with: ygg view status\n", stillAtWork)
				return ExitFailed, nil
			}
			asked = true
			_, _ = fmt.Fprintln(stops, wordStop)
		case word, ok := <-words:
			switch {
			case !ok:
				return 0, ended
			case strings.HasPrefix(word, wordCode):
				return strconv.Atoi(strings.TrimPrefix(word, wordCode))
			case strings.HasPrefix(word, wordOut), strings.HasPrefix(word, wordErr):
				to := out
				if strings.HasPrefix(word, wordErr) {
					to = errw
				}
				for _, t := range tails {
					t.Copy() // what the file did take came before
				}
				if data, err := base64.StdEncoding.DecodeString(word[len(wordOut):]); err == nil {
					_, _ = to.Write(data)
				}
			case strings.HasPrefix(word, wordDetached):
				var names followed
				if err := json.Unmarshal([]byte(strings.TrimPrefix(word, wordDetached)), &names); err != nil {
					return 0, ended
				}
				for _, named := range []struct {
					path string
					to   io.Writer
				}{{string(names.Out), out}, {string(names.Err), errw}} {
					t, err := waiter.OpenTail(named.path, named.to)
					if err != nil {
						if errors.Is(err, fs.ErrNotExist) {
							continue // the wait swept the file before this process opened it: the code is still to come
						}
						return 0, err
					}
					paths = append(paths, named.path)
					tails = append(tails, t)
				}
				_, _ = fmt.Fprintln(stops, wordOpened)
			}
		}
	}
}

// socketpair is two ends that are joined, which /proc lets no other program open, unlike those of a pipe.
func socketpair() (r, w *os.File, err error) {
	syscall.ForkLock.RLock() // no program that starts meanwhile gets an end
	defer syscall.ForkLock.RUnlock()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return nil, nil, err
	}
	syscall.CloseOnExec(fds[0])
	syscall.CloseOnExec(fds[1])
	return os.NewFile(uintptr(fds[0]), "values"), os.NewFile(uintptr(fds[1]), "values"), nil
}
