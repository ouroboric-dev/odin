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
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
)

// ErrNotSet is wrapped by the error for a credential whose variable is absent or empty.
var ErrNotSet = errors.New("is not set")

// Timeout is how long a credential's command may take: a person may have to unlock the tool. Tests shorten it.
var Timeout = 5 * time.Minute

const maxOutput = 64 << 10

// envVars names the variable of each credential that the config may hold.
var envVars = map[string]string{
	schema.CredentialClaude:     "CLAUDE_CODE_OAUTH_TOKEN",
	schema.CredentialOpenRouter: "OPENROUTER_API_KEY",
}

// EnvVar is the variable a credential is read from when the config names no command.
func EnvVar(name string) string { return envVars[name] }

// Holder serves the credentials of one ygg process. It is safe for use by several goroutines.
type Holder struct {
	sources  map[string]schema.CredentialSource
	environ  []string
	child    []string // environ less every credential variable: the environment of a command
	stderr   io.Writer
	terminal bool

	mu      sync.Mutex
	answers map[string]*answer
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
func New(f *schema.Factory, environ []string, stderr io.Writer, terminal bool) *Holder {
	if f == nil {
		f = &schema.Factory{}
	}
	secret := map[string]bool{gungnir.TrackerTokenEnv: true}
	for _, v := range envVars {
		secret[v] = true
	}
	for _, t := range f.Trackers {
		if t.TokenEnv != "" {
			secret[t.TokenEnv] = true
		}
	}
	// Never nil: exec hands a command with a nil environment the whole environment of this process.
	child := []string{}
	for _, kv := range environ {
		if name, _, _ := strings.Cut(kv, "="); !secret[name] {
			child = append(child, kv)
		}
	}
	// A file goes to a command as it is. Any other writer is shared by commands that may run at the same time.
	if _, file := stderr.(*os.File); stderr != nil && !file {
		stderr = &lockedWriter{w: stderr}
	}
	return &Holder{sources: f.Credentials, environ: slices.Clone(environ), child: child, stderr: stderr,
		terminal: terminal, answers: map[string]*answer{}}
}

// Get returns the credential name: schema.CredentialClaude or schema.CredentialOpenRouter. When ctx ends before
// the command has answered, Get returns the error of ctx; the command runs on, and its answer serves the others.
func (h *Holder) Get(ctx context.Context, name string) (string, error) {
	variable := EnvVar(name)
	if variable == "" {
		return "", fmt.Errorf("credentials.%s: there is no such credential", name)
	}
	if command := h.sources[name].Command; len(command) > 0 {
		return h.once(ctx, "credentials."+name, command)
	}
	return h.variable(variable)
}

// Tracker returns the token of a tracker entry; ok is false when the entry names none. It waits as Get does. The
// errors of its command begin trackers.<project>.token, the key in the config, since a tracker has no name under
// credentials; ok is true with an error too, so that a failure never passes for an entry with no token.
func (h *Holder) Tracker(ctx context.Context, t schema.FactoryTracker) (token string, ok bool, err error) {
	switch {
	case t.Token != nil && len(t.Token.Command) > 0:
		token, err = h.once(ctx, "trackers."+t.Project+".token", t.Token.Command)
	case t.TokenEnv != "":
		token, err = h.variable(t.TokenEnv)
	default:
		return "", false, nil
	}
	return token, true, err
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
		return "", fmt.Errorf("%s %w", name, ErrNotSet)
	}
	return value, nil
}

// once runs the command of the credential at key at its first need, and answers the same ever after. The command
// runs under no caller's context, so that one caller's end is never the answer of another: Timeout alone ends it.
func (h *Holder) once(ctx context.Context, key string, command []string) (string, error) {
	// Two tracker entries of one project may name two commands.
	id := key + "\x00" + strings.Join(command, "\x00")
	h.mu.Lock()
	a := h.answers[id]
	// A caller that has already ended starts nothing: no person is asked to unlock a tool for it.
	if a == nil && ctx.Err() == nil {
		a = &answer{done: make(chan struct{})}
		h.answers[id] = a
		go h.answer(context.WithoutCancel(ctx), a, Timeout, key, command)
	}
	h.mu.Unlock()
	if a != nil {
		select {
		case <-a.done:
			return a.value, a.err
		case <-ctx.Done():
		}
	}
	return "", fmt.Errorf("%s: the command %s was not waited for: %w", key, command[0], ctx.Err())
}

// answer runs command and sets a.
func (h *Holder) answer(ctx context.Context, a *answer, limit time.Duration, key string, command []string) {
	defer close(a.done)
	value, err := h.run(ctx, limit, command)
	if err != nil {
		hint := ""
		if !h.terminal {
			hint = "; with no terminal, unlock the secret tool first"
		}
		a.err = fmt.Errorf("%s: the command %s %w%s", key, command[0], err, hint)
		return
	}
	a.value = value
}

// run runs command and returns its standard output less one line end. Its errors complete the words
// "the command <program>".
func (h *Holder) run(ctx context.Context, limit time.Duration, command []string) (string, error) {
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var out limitedBuffer
	cmd := exec.CommandContext(limited, command[0], command[1:]...)
	cmd.Env = h.child
	cmd.Stdout = &out
	cmd.Stderr = h.stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	// The command ended well and left a child that keeps its output open, such as an agent of the secret tool.
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	switch {
	case out.over:
		return "", fmt.Errorf("printed more than %d KiB", maxOutput>>10)
	case err != nil && limited.Err() != nil:
		return "", fmt.Errorf("did not end within %s", limit)
	case err != nil:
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
