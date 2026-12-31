// Package credentials holds the credentials of one ygg process: each comes from the command that the operator's
// config names, run once, or else from an environment variable. No error holds a credential or anything a
// credential's command printed on its standard output.
package credentials

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
)

// ErrNotSet is wrapped by the error for a credential whose variable is absent or empty.
var ErrNotSet = errors.New("is not set")

// ErrClosed is wrapped by the error of a holder that was closed.
var ErrClosed = errors.New("the credentials are closed: ygg is ending")

// ErrAddedLate is wrapped by the refusal of a config that names a further variable for a token once a command has
// started: that command was given the variable.
var ErrAddedLate = errors.New("a credential's command has already been given that variable")

// ErrSealed is wrapped by the error for a credential whose command a sealed holder was not allowed to start.
var ErrSealed = errors.New("the credentials are sealed: ygg runs no command for them any more")

// Timeout is how long a credential's command may take: a person may have to unlock the tool. Tests shorten it.
var Timeout = 5 * time.Minute

const maxOutput = 64 << 10

// usualVars names the variable from which the credential of each endpoint that ygg knows is read when its entry names no
// source.
var usualVars = map[string]string{
	schema.EndpointClaude:     "CLAUDE_CODE_OAUTH_TOKEN",
	schema.EndpointOpenRouter: "OPENROUTER_API_KEY",
}

// Variables names the variables that hold a credential whatever a config says: those of the two endpoints that ygg
// knows and the one a tracker's adapter is handed its token in. The variables that a config names come on top of them.
func Variables() []string {
	names := slices.AppendSeq([]string{gungnir.TrackerTokenEnv}, maps.Values(usualVars))
	slices.Sort(names)
	return names
}

// Option changes how New makes a holder.
type Option func(*Holder)

// Unsetting has the holder call unset for each credential variable of every config it takes, once it has the
// environment it was given, so that unset may take the variable out of the process's environment: the holder still
// serves it. Only the real program does that. With no Unsetting a holder changes no environment.
func Unsetting(unset func(string) error) Option {
	return func(h *Holder) { h.unset = unset }
}

// Holder serves the credentials of one ygg process. It is safe for use by several goroutines.
type Holder struct {
	made     *schema.Factory // the config the holder was made from, whose endpoints Get answers for
	environ  []string
	stderr   io.Writer
	terminal bool
	unset    func(string) error // nil, or Unsetting's

	// life is the context of every command: Close ends it, no caller does.
	life    context.Context
	end     context.CancelFunc
	running sync.WaitGroup // the commands that have not ended

	mu      sync.Mutex
	configs []*schema.Factory // the one the holder was made from, and those it took since
	secret  map[string]bool   // the names of the credential variables
	child   []string          // environ less those: the environment of a command; replaced, never written to
	answers map[string]*answer
	started bool // a command has started
	sealed  bool // Seal was called: no further command starts
	closed  bool
}

// String and GoString keep the environment and the answers of a holder out of anything that prints one.
func (h *Holder) String() string { return "credentials.Holder{...}" }

// GoString is the %#v of a holder.
func (h *Holder) GoString() string { return h.String() }

// answer is what one command gave, a failure too, so that it runs once. done is closed when value and err are set.
type answer struct {
	done  chan struct{}
	value string
	err   error
}

// New makes the holder of one ygg process. environ is the environment as "NAME=value" lines. The commands'
// standard error goes to stderr; terminal says whether a person can be asked to unlock a secret tool.
func New(f *schema.Factory, environ []string, stderr io.Writer, terminal bool, opts ...Option) *Holder {
	if f == nil {
		f = &schema.Factory{}
	}
	// A file goes to a command as it is. Any other writer is shared by commands that may run at the same time.
	if _, file := stderr.(*os.File); stderr != nil && !file {
		stderr = &lockedWriter{w: stderr}
	}
	life, end := context.WithCancel(context.Background())
	h := &Holder{made: f, environ: slices.Clone(environ), stderr: stderr, terminal: terminal,
		life: life, end: end, answers: map[string]*answer{}, secret: map[string]bool{}}
	for _, opt := range opts {
		opt(h)
	}
	for _, name := range Variables() {
		h.secret[name] = true
		if h.unset != nil {
			// Only an empty or impossible name fails, and these are neither.
			_ = h.unset(name)
		}
	}
	// No command has started, so none is refused. A variable that could not be taken out of the process is kept from
	// every command all the same, and UnsetOnLoad has already refused the config that named it.
	_ = h.Add(f)
	return h
}

// Environ returns the environment the holder was given, credential variables included: what a ygg that this one
// starts gets, so that it works when the source is the environment.
func (h *Holder) Environ() []string { return slices.Clone(h.environ) }

// Add has the holder take a further config, for a process that deals with more than one. Values covers what f names,
// and no command that starts from now on is given a variable f names for a token. So a caller adds every config before
// it asks for a credential of any. Get still answers from the config the holder was made from. A command that has
// been asked is not asked again. A nil f is no config.
//
// A config that names, for a token, a variable that is set and that a command which has started was given is refused
// with ErrAddedLate, and nothing of it is taken.
func (h *Holder) Add(f *schema.Factory) error {
	if f == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.late(f); err != nil {
		return err
	}
	h.configs = append(h.configs, f)
	var unsetErr error
	for _, v := range variablesOf(f) {
		if !h.secret[v.name] {
			h.secret[v.name] = true
			if h.unset != nil && SecretName(v.name) {
				unsetErr = errors.Join(unsetErr, h.unset(v.name))
			}
		}
	}
	// Never nil: exec hands a command with a nil environment the whole environment of this process.
	child := []string{}
	for _, kv := range h.environ {
		if name, _, _ := strings.Cut(kv, "="); !h.secret[name] {
			child = append(child, kv)
		}
	}
	h.child = child
	return unsetErr
}

// late is the refusal of a config that comes too late: it names, for a token, a variable that is set and that a
// command which has started was given. Add refuses such a config and CanGive says no to it. h.mu is held.
func (h *Holder) late(f *schema.Factory) error {
	if f == nil || !h.started {
		return nil
	}
	for _, v := range variablesOf(f) {
		if !h.secret[v.name] && h.set(v.name) {
			return fmt.Errorf("%s names %s: %w", v.key, v.name, ErrAddedLate)
		}
	}
	return nil
}

// variable is a variable of the environment that a config names for a credential, and the key that names it.
type variable struct{ key, name string }

// variablesOf is every variable that f names for a credential: at its endpoints, by their names, and at its trackers.
func variablesOf(f *schema.Factory) []variable {
	var out []variable
	for _, name := range slices.Sorted(maps.Keys(f.Endpoints)) {
		if c := f.Endpoints[name].Credential; c != nil && c.Env != "" {
			out = append(out, variable{key(name) + ".env", c.Env})
		}
	}
	for _, t := range f.Trackers {
		if t.TokenEnv != "" {
			out = append(out, variable{"trackers." + t.Project + ".token_env", t.TokenEnv})
		}
		// An auth: env entry's names are credentials too: out of every other program's environment, as for a token.
		if names, err := trackerEnvNames(t); err == nil {
			for _, name := range names {
				out = append(out, variable{"trackers." + t.Project + ".env", name})
			}
		}
	}
	return out
}

// IsSecret says whether name is a variable that holds a credential, whatever a config says or by one that the holder took.
func (h *Holder) IsSecret(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.secret[name]
}

// set says whether the environment the holder was given has the variable name.
func (h *Holder) set(name string) bool {
	return slices.ContainsFunc(h.environ, func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k == name
	})
}

// Seal has the holder start no command from now on, for a process that stays after it left its terminal. A command
// that has started is waited for as before, and its answer is given. A credential whose command never started is
// refused with ErrSealed. A variable is read as before.
func (h *Holder) Seal() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sealed = true
}

// Settle returns when no command runs. A sealed holder starts none, so after Seal and Settle none runs again: a
// process that is about to leave its terminal calls both.
func (h *Holder) Settle() { h.running.Wait() }

// AsMade says whether the endpoint has in f the address, the protocol and the source of the config the holder was made
// from. What Get gives is for no other: a credential that was asked for one server is never used at another.
func (h *Holder) AsMade(f *schema.Factory, endpoint string) bool {
	is, was := f.Endpoints[endpoint], h.made.Endpoints[endpoint]
	command, env := SourceOf(f, endpoint)
	c, e := SourceOf(h.made, endpoint)
	return is.URL == was.URL && is.API == was.API && slices.Equal(command, c) && env == e
}

// CanGive says whether the holder can take f and give the credentials of the endpoints and of the tracker entries with no
// command run. It says no when Add would refuse f with ErrAddedLate, so that a caller has this one question to ask.
// An endpoint has the address, the protocol and the source of the config the holder was made from, and a tracker entry is wholly an entry of that
// config; its command has answered or its variable is set. A token_env variable that is set and empty passes, as for
// Need. A nil f is no config, as for Add. It runs no command and waits for none.
func (h *Holder) CanGive(f *schema.Factory, endpoints []string, trackers ...schema.FactoryTracker) bool {
	if f == nil {
		f = &schema.Factory{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.late(f) != nil {
		return false
	}
	answered := func(at string, command []string) bool {
		a := h.answers[answerID(at, command)]
		return a != nil && a.ready() && a.err == nil
	}
	for _, name := range endpoints {
		if !h.AsMade(f, name) {
			return false
		}
		if command, env := SourceOf(f, name); len(command) > 0 {
			if !answered(key(name), command) {
				return false
			}
		} else if env != "" {
			if _, err := h.variable(env); err != nil {
				return false
			}
		}
	}
	for _, t := range trackers {
		var command []string
		if t.Token != nil {
			command = t.Token.Command
		}
		if !slices.ContainsFunc(h.configs[0].Trackers, func(made schema.FactoryTracker) bool {
			return reflect.DeepEqual(made, t)
		}) {
			return false
		}
		if len(command) > 0 {
			if !answered("trackers."+t.Project+".token", command) {
				return false
			}
		} else if t.TokenEnv != "" && !h.set(t.TokenEnv) {
			return false
		}
		if names, err := trackerEnvNames(t); err == nil {
			for _, name := range names {
				if !h.set(name) {
					return false
				}
			}
		}
	}
	return true
}

// Close stops every command that still runs, and returns when they have ended: no command outlives the holder. A
// holder that is closed gives nothing and starts nothing. A second Close does nothing.
func (h *Holder) Close() {
	h.mu.Lock()
	h.closed = true
	h.mu.Unlock()
	h.end()
	h.running.Wait()
}

func (h *Holder) isClosed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.closed
}

// Get returns the credential of the endpoint name, "" when it needs none. An answer the command has
// given is returned whatever ctx says. When ctx ends before the command has answered, Get returns the error of ctx;
// the command runs on, and its answer serves the others. After Close, the error wraps ErrClosed; after Seal, a
// command that never started gives an error that wraps ErrSealed.
func (h *Holder) Get(ctx context.Context, name string) (string, error) {
	if _, ok := h.made.Endpoints[name]; !ok {
		return "", fmt.Errorf("endpoints.%s: there is no such endpoint", name)
	}
	if h.isClosed() {
		return "", fmt.Errorf("%s: %w", key(name), ErrClosed)
	}
	command, env := SourceOf(h.made, name)
	switch {
	case len(command) > 0:
		return h.once(ctx, key(name), command)
	case env == "":
		return "", nil
	}
	return h.variable(env)
}

// Tracker returns the token of a tracker entry; ok is false when the entry names none. It waits as Get does. The
// errors of its command begin trackers.<project>.token, the key in the config; ok is true with an error too, so that a failure never passes for an entry with no token.
func (h *Holder) Tracker(ctx context.Context, t schema.FactoryTracker) (token string, ok bool, err error) {
	switch {
	case t.Token == nil && t.TokenEnv == "":
		return "", false, nil
	case h.isClosed():
		return "", true, fmt.Errorf("trackers.%s.token: %w", t.Project, ErrClosed)
	case t.Token != nil && len(t.Token.Command) > 0:
		token, err = h.once(ctx, "trackers."+t.Project+".token", t.Token.Command)
	case t.TokenEnv != "":
		token, err = h.variable(t.TokenEnv)
	default:
		return "", false, nil
	}
	return token, true, err
}

// Values returns every credential that the holder's configs can name, for what must hide them: the value of each
// credential variable that is set, and the answer of every command, asked for as Get asks. An error is the first
// failure, and then there are no values: the caller has not learned what to hide.
// trackerEnvNames is the names an entry's settings env lists, when the entry's auth is env, else nil. A malformed
// list is an error that names no value: empty, duplicate or a name that is not a variable's name.
func trackerEnvNames(t schema.FactoryTracker) ([]string, error) {
	if t.Settings["auth"] != "env" {
		return nil, nil
	}
	list, ok := t.Settings["env"]
	if !ok {
		return nil, fmt.Errorf("trackers.%s: the setting auth is env, and the setting env names no variables", t.Project)
	}
	var names []string
	seen := map[string]bool{}
	for _, name := range strings.Split(list, ",") {
		if name == "" || seen[name] || !envNamePattern.MatchString(name) {
			return nil, fmt.Errorf("trackers.%s: the setting env takes the names of variables, comma-separated, each with an upper letter or _ first and upper letters, digits and _ after it", t.Project)
		}
		seen[name] = true
		names = append(names, name)
	}
	return names, nil
}

var envNamePattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// TrackerEnv returns the values of the variables an auth: env entry names, in settings order, as "NAME=value"
// lines for the adapter's environment. It reads the holder's own environment, as Tracker does for a token, and
// never the process's. An entry that is not auth: env gives nil, nil. A name that is not set is an error that
// wraps ErrNotSet and names only the variable; a set and empty name is handed on as it is.
func (h *Holder) TrackerEnv(ctx context.Context, t schema.FactoryTracker) ([]string, error) {
	names, err := trackerEnvNames(t)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, nil
	}
	if h.isClosed() {
		return nil, fmt.Errorf("trackers.%s.env: %w", t.Project, ErrClosed)
	}
	var out []string
	for _, name := range names {
		value, set := "", false
		for _, kv := range h.environ {
			if k, v, ok := strings.Cut(kv, "="); ok && k == name {
				value, set = v, true
			}
		}
		if !set {
			return nil, fmt.Errorf("%s %w", name, ErrNotSet)
		}
		out = append(out, name+"="+value)
	}
	return out, nil
}

func (h *Holder) Values(ctx context.Context) ([]string, error) { return h.ValuesBut(ctx, nil) }

// ValuesBut is Values, but a command that fails is no error when it is of a config for which may, called with that
// config and the failure, says true: its value is then missing.
func (h *Holder) ValuesBut(ctx context.Context, may func(*schema.Factory, error) bool) ([]string, error) {
	if h.isClosed() {
		return nil, fmt.Errorf("credentials: %w", ErrClosed)
	}
	var values []string
	h.mu.Lock()
	configs := slices.Clone(h.configs)
	for _, kv := range h.environ {
		if name, value, ok := strings.Cut(kv, "="); ok && h.secret[name] && value != "" {
			values = append(values, value)
		}
	}
	h.mu.Unlock()
	ask := func(f *schema.Factory, key string, command []string) error {
		if len(command) == 0 {
			return nil
		}
		value, err := h.once(ctx, key, command)
		if err != nil && ctx.Err() == nil && !h.isClosed() && may != nil && may(f, err) {
			return nil
		}
		values = append(values, value)
		return err
	}
	for _, f := range configs {
		for _, name := range slices.Sorted(maps.Keys(f.Endpoints)) {
			command, _ := SourceOf(f, name)
			if err := ask(f, key(name), command); err != nil {
				return nil, err
			}
		}
		for _, t := range f.Trackers {
			if t.Token == nil {
				continue
			}
			if err := ask(f, "trackers."+t.Project+".token", t.Token.Command); err != nil {
				return nil, err
			}
		}
	}
	return values, nil
}

// variable reads name from the holder's environment; the last one wins, as in a process environment.
func (h *Holder) variable(name string) (string, error) {
	var value string
	for _, kv := range h.environ {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			value = v
		}
	}
	if value == "" {
		return "", fmt.Errorf("%s %w", Shown(name, false), ErrNotSet)
	}
	return value, nil
}

// once runs the command of the credential at key at its first need, and answers the same ever after. The command
// runs under no caller's context, so that one caller's end is never the answer of another: Timeout and Close alone
// end it.
func (h *Holder) once(ctx context.Context, key string, command []string) (string, error) {
	// Two tracker entries of one project may name two commands.
	id := answerID(key, command)
	h.mu.Lock()
	a := h.answers[id]
	if a == nil && h.closed { // Close came since the caller looked
		h.mu.Unlock()
		return "", fmt.Errorf("%s: %w", key, ErrClosed)
	}
	if a == nil && h.sealed {
		h.mu.Unlock()
		return "", fmt.Errorf("%s: the command %s was not run: %w", key, shownProgram(command[0]), ErrSealed)
	}
	// A caller that has already ended starts nothing: no person is asked to unlock a tool for it.
	if a == nil && ctx.Err() == nil {
		a = &answer{done: make(chan struct{})}
		h.answers[id] = a
		h.started = true
		h.running.Add(1) // under the lock that Close takes first, so that its Wait counts this command
		go h.answer(a, Timeout, key, command, h.child)
	}
	h.mu.Unlock()
	if a != nil {
		select {
		case <-a.done:
		case <-ctx.Done():
		}
		// Asked for again: of two ready cases a select takes either, and an answer that is there is always given.
		if a.ready() {
			return a.value, a.err
		}
	}
	return "", fmt.Errorf("%s: the command %s was not waited for: %w%s", key, shownProgram(command[0]), ctx.Err(), h.hint())
}

func answerID(key string, command []string) string {
	return key + "\x00" + strings.Join(command, "\x00")
}

func (a *answer) ready() bool {
	select {
	case <-a.done:
		return true
	default:
		return false
	}
}

// hint is what a failure adds when nobody can be asked to unlock a secret tool.
func (h *Holder) hint() string {
	if h.terminal {
		return ""
	}
	return "; with no terminal, unlock the secret tool first"
}

// answer runs command and sets a.
func (h *Holder) answer(a *answer, limit time.Duration, key string, command, env []string) {
	defer h.running.Done()
	defer close(a.done)
	value, err := h.run(h.life, limit, command, env)
	if err != nil {
		a.err = fmt.Errorf("%s: the command %s %w%s", key, shownProgram(command[0]), err, h.hint())
		return
	}
	a.value = value
}

// run runs command and returns its standard output less one line end. Its errors complete the words
// "the command <program>".
func (h *Holder) run(ctx context.Context, limit time.Duration, command, env []string) (string, error) {
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var out limitedBuffer
	cmd := exec.CommandContext(limited, command[0], command[1:]...)
	cmd.Env = env
	cmd.Stdout = &out
	cmd.Stderr = h.stderr
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error { return killTree(cmd.Process) }
	err := cmd.Run()
	// The command ended well and left a child that keeps its output open, such as an agent of the secret tool.
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	switch {
	case out.over:
		return "", fmt.Errorf("printed more than %d KiB", maxOutput>>10)
	case err != nil && ctx.Err() != nil:
		return "", errors.New("was stopped: ygg is ending")
	case err != nil && limited.Err() != nil:
		return "", fmt.Errorf("did not end within %s", limit)
	case err != nil:
		// These two name the program, which only shownProgram may do.
		if e := (*exec.Error)(nil); errors.As(err, &e) {
			err = e.Err
		} else if e := (*fs.PathError)(nil); errors.As(err, &e) {
			err = e.Err
		}
		return "", fmt.Errorf("failed: %w", err)
	}
	value := out.buf.String()
	if line, ended := strings.CutSuffix(value, "\n"); ended {
		value = strings.TrimSuffix(line, "\r")
	}
	if value == "" {
		return "", errors.New("printed nothing")
	}
	return value, nil
}

// limitedBuffer keeps up to maxOutput bytes and refuses the rest. The buffer is a field, not embedded, so that
// no ReadFrom of its own goes round the limit.
type limitedBuffer struct {
	buf  bytes.Buffer
	over bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > maxOutput {
		b.over = true
		return 0, errors.New("too much output")
	}
	return b.buf.Write(p)
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
