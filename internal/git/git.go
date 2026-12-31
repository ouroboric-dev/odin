// Package git runs host git for Odin (spec §3.3). Every call disables hooks and fsmonitor, ignores
// the operator's global and system git config and GIT_* variables, reads each object as it is stored
// (never a refs/replace of it), allows only the https, ssh and file transports, and commits as Odin.
// Leaves are always run with an explicit git dir, so a leaf's own .git file, which an agent can
// rewrite, is never trusted.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Odin's identity on every commit it makes.
const (
	Name  = "Yggdrasil"
	Email = "ygg@localhost"
)

// safe are the settings every host git call gets. -c settings reach the git processes git starts
// itself, such as a submodule clone.
var safe = append([]string{
	"-c", "core.hooksPath=/dev/null",
	"-c", "core.fsmonitor=false",
	"-c", "core.excludesFile=/dev/null", // git reads $XDG_CONFIG_HOME/git/ignore even without a global config
	"-c", "core.attributesFile=/dev/null", // and $XDG_CONFIG_HOME/git/attributes
	"-c", "protocol.allow=never",
	"-c", "protocol.https.allow=always",
	"-c", "protocol.ssh.allow=always",
	"-c", "protocol.file.allow=always",
	"-c", "submodule.recurse=false",
	"-c", "commit.gpgsign=false",
	"-c", "tag.gpgsign=false",
	"-c", "init.defaultBranch=main",
	"-c", "user.name=" + Name,
	"-c", "user.email=" + Email,
}, hooksOff()...)

// hookEvents is every hook of git (githooks(5)).
var hookEvents = strings.Fields(`applypatch-msg commit-msg fsmonitor-watchman p4-changelist p4-post-changelist p4-pre-submit
	p4-prepare-changelist post-applypatch post-checkout post-commit post-index-change post-merge post-receive post-rewrite
	post-update pre-applypatch pre-auto-gc pre-commit pre-merge-commit pre-push pre-rebase pre-receive prepare-commit-msg
	proc-receive push-to-checkout reference-transaction sendemail-validate update`)

// hooksOff is the settings that switch every event of hookEvents off. core.hooksPath stops only the hooks that are files:
// since git 2.54 a config names hooks too. When git pushes to a repository on the same machine, git drops all of Odin's settings on the
// receiving side, and that repository's own hooks run there. PushAsOperator alone pushes.
func hooksOff() []string {
	var args []string
	for _, e := range hookEvents {
		args = append(args, "-c", "hook."+e+".enabled=false")
	}
	return args
}

// usable holds the path of each git that checkGit found good.
var usable sync.Map

// versionNumber finds the first <major>.<minor> in what git version says, which a wrapper or a vendor may word in its own way.
var versionNumber = regexp.MustCompile(`([0-9]+)\.([0-9]+)`)

// checkGit refuses git 2.54, which runs the hooks that a config names and has no setting that switches an event off: that
// came with 2.55. An older git knows no such hooks. A git that passed is not asked again. One that was refused is, since a
// person may update it while this process runs.
func checkGit(ctx context.Context, path string) error {
	if _, ok := usable.Load(path); ok {
		return nil
	}
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.Env = env()
	out, err := cmd.Output()
	if err != nil {
		return nil //nolint:nilerr // the command itself then says what is wrong with this git
	}
	n := versionNumber.FindSubmatch(out)
	if n == nil {
		return nil // no version that is known: the command itself shows what this git is
	}
	major, errMajor := strconv.Atoi(string(n[1]))
	minor, errMinor := strconv.Atoi(string(n[2]))
	if errMajor == nil && errMinor == nil && major == 2 && minor == 54 {
		return fmt.Errorf("ygg does not run git 2.54, in which the hooks of a config cannot be switched off: install git 2.55 or later (%s)", path)
	}
	usable.Store(path, true)
	return nil
}

// env is the operator's environment without any GIT_* variable, plus Odin's own.
func env() []string {
	var e []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			e = append(e, kv)
		}
	}
	return append(e,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_NO_REPLACE_OBJECTS=1", // a refs/replace is of one copy: a push or a clone has the objects themselves
		"GIT_AUTHOR_NAME="+Name, "GIT_AUTHOR_EMAIL="+Email,
		"GIT_COMMITTER_NAME="+Name, "GIT_COMMITTER_EMAIL="+Email,
		"LC_ALL=C",
	)
}

// Run runs git with args in dir and returns its standard output, trimmed. An error carries the
// command and git's own message.
func Run(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := Output(ctx, dir, args...)
	return strings.TrimSpace(string(out)), err
}

// Output is Run with git's standard output as it is, for output a trim would change, such as a
// -z list whose first name starts with a space.
func Output(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return OutputEnv(ctx, dir, nil, args...)
}

// OutputEnv is Output with extra added to git's environment after Odin's own, so a later value wins. A caller
// that must tighten git, such as a reader of a repo it does not trust, uses it; the defaults of Output do not change.
func OutputEnv(ctx context.Context, dir string, extra []string, args ...string) ([]byte, error) {
	return output(ctx, dir, nil, extra, args...)
}

// output runs git with safe, then pre, then args. An error names args only: pre is Odin's own settings.
func output(ctx context.Context, dir string, pre, extra []string, args ...string) ([]byte, error) {
	return finish(ctx, command(ctx, dir, pre, extra, args), args)
}

// RunAlone is Run in a session of its own, for a command that starts others and can go on for long, such as a clone: when
// ctx ends they end too. An ssh there has no terminal, so it asks nothing in one, where it would wait unseen. A
// program that outlives a git that ended well, such as the shared connection of an ssh, is left alone.
func RunAlone(ctx context.Context, dir string, args ...string) (string, error) {
	return RunAloneEnv(ctx, dir, nil, args...)
}

// RunAloneEnv is RunAlone with extra added to git's environment after Odin's own, as OutputEnv does.
func RunAloneEnv(ctx context.Context, dir string, extra []string, args ...string) (string, error) {
	cmd := command(ctx, dir, nil, extra, args)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	out, err := finish(ctx, cmd, args)
	return strings.TrimSpace(string(out)), err
}

func command(ctx context.Context, dir string, pre, extra, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", slices.Concat(safe, pre, args)...)
	cmd.Dir = dir
	cmd.Env = append(env(), extra...)
	if cmd.Err == nil {
		cmd.Err = checkGit(ctx, cmd.Path)
	}
	return cmd
}

// failed is the error of git with args in dir, with git's own message when it has one.
func failed(args []string, dir string, err error, said string) error {
	if said = strings.TrimSpace(said); said != "" {
		return fmt.Errorf("git %s (in %s): %w: %s", strings.Join(args, " "), dir, err, said)
	}
	return fmt.Errorf("git %s (in %s): %w", strings.Join(args, " "), dir, err)
}

// stopped is err, or the end of ctx when that is what killed the program: "signal: killed" tells nobody who stopped it.
func stopped(ctx context.Context, err error) error {
	var exit *exec.ExitError
	if ctx.Err() != nil && errors.As(err, &exit) && !exit.Exited() {
		return ctx.Err()
	}
	return err
}

func finish(ctx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	// ErrWaitDelay is a git that ended well, while a program that it started holds its output open (RunAlone).
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return nil, failed(args, cmd.Dir, stopped(ctx, err), errOut.String())
	}
	return out.Bytes(), nil
}

// BorrowFrom is the environment that lets a git command read the objects in these folders beside its repository's own.
func BorrowFrom(objects ...string) string {
	var all []string
	for _, dir := range objects {
		all = append(all, `"`+strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(dir)+`"`) // git splits at a colon that is not quoted
	}
	return "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + strings.Join(all, ":")
}

// Repo is a repo whose git dir Odin chose itself.
type Repo struct {
	GitDir   string   // the repo's git dir, such as <parent>/.git/modules/<name>
	WorkTree string   // its working copy
	Env      []string // extra KEY=VALUE for every call, after Odin's own (see OutputEnv); nil for none
}

// Run runs git with args against r, with the git dir and work tree given explicitly.
func (r Repo) Run(ctx context.Context, args ...string) (string, error) {
	out, err := r.Output(ctx, args...)
	return strings.TrimSpace(string(out)), err
}

// Output is Run with git's standard output untrimmed.
func (r Repo) Output(ctx context.Context, args ...string) ([]byte, error) {
	return OutputEnv(ctx, r.WorkTree, r.Env, append([]string{"--git-dir=" + r.GitDir, "--work-tree=" + r.WorkTree}, args...)...)
}

// maxExclude bounds what Odin reads of a repo's info/exclude: a few rules of its own.
const maxExclude = 64 << 10

// Exclude adds pattern, one line of gitignore, to the exclude file of r's git dir, once. The git dir is Odin's,
// outside the working copy, and a sandbox mounts a leaf's read-only, so a session can't take the rule back; git
// add, git status and git clean, as Odin runs them, all keep to it.
func (r Repo) Exclude(pattern string) error {
	dir := filepath.Join(r.GitDir, "info")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	p := filepath.Join(dir, "exclude")
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxExclude+1))
	if err != nil {
		return err
	}
	if len(b) > maxExclude {
		return fmt.Errorf("%s is larger than Odin writes it", p)
	}
	if slices.Contains(strings.Split(string(b), "\n"), pattern) {
		return nil
	}
	line := pattern + "\n"
	if len(b) > 0 && !strings.HasSuffix(string(b), "\n") {
		line = "\n" + line
	}
	if _, err := f.WriteString(line); err != nil {
		return err
	}
	return f.Close()
}

// Pipe runs git with args against r and hands its standard output to read as it is produced, for output
// too big to hold, such as an archive of the repo. read decides how much it takes: if it returns early,
// git is stopped. An error of git's wins over one of read's only when read saw the end of the output.
func (r Repo) Pipe(ctx context.Context, read func(io.Reader) error, args ...string) error {
	return r.PipeIn(ctx, nil, read, args...)
}

// PipeIn is Pipe with stdin given to git as its standard input, for commands such as cat-file --batch.
func (r Repo) PipeIn(ctx context.Context, stdin io.Reader, read func(io.Reader) error, args ...string) error {
	return r.pipe(ctx, nil, stdin, read, args...)
}

// pipe is PipeIn with pre after safe, before the git dir and args.
func (r Repo) pipe(ctx context.Context, pre []string, stdin io.Reader, read func(io.Reader) error, args ...string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := command(ctx, r.WorkTree, pre, r.Env, append([]string{"--git-dir=" + r.GitDir, "--work-tree=" + r.WorkTree}, args...))
	cmd.Stdin = stdin
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return failed(args, r.WorkTree, err, "")
	}
	readErr := read(out)
	if readErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	switch {
	case readErr != nil:
		return readErr
	case waitErr != nil:
		return failed(args, r.WorkTree, stopped(ctx, waitErr), errOut.String())
	}
	return nil
}

// CheckURL refuses a repo URL that host git shouldn't fetch: anything but https, ssh (also in the
// git@host:path form) and local paths, and anything git could read as an option. No error repeats the address, which
// can hold a password or a token: the caller names the repo.
func CheckURL(url string) error {
	switch {
	case url == "":
		return errors.New("an empty repo URL")
	case strings.HasPrefix(url, "-"):
		return errors.New("the repo URL starts with -, so git would read it as an option")
	case strings.Contains(url, "::"):
		return errors.New("the repo URL uses a git remote helper (::)")
	case strings.HasPrefix(url, "https://"), strings.HasPrefix(url, "ssh://"),
		strings.HasPrefix(url, "/"), strings.HasPrefix(url, "./"), strings.HasPrefix(url, "../"):
		return nil
	case !strings.Contains(url, "://") && strings.Contains(url, "@") && strings.Contains(url, ":"):
		return nil // git@host:owner/repo
	}
	return errors.New("the repo URL is not https, ssh or a local path")
}
