// Package sandboxfake is a stand-in for the devcontainer sandbox, for tests of Odin that must not
// need a container engine. It "starts" nothing, and runs commands on the host in the leaf's folder,
// so a test sees the files and processes a real sandbox would give it, and can count what went
// through the sandbox.
package sandboxfake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/ouroboric-dev/gleipnir/checks"
	"github.com/ouroboric-dev/gleipnir/scan"
	"github.com/ouroboric-dev/gungnir"
)

// Sandbox implements gungnir.Sandbox on the host.
type Sandbox struct {
	mu    sync.Mutex
	Ups   []gungnir.SandboxSpec
	Downs []gungnir.Env
	Execs []gungnir.Cmd // every command but the secret scan
	// ExecEnvs names the sandbox (Env.Name) each of Execs ran in, in the same order.
	ExecEnvs []string
	Scans    int // how many secret scans ran
	// ScanFiles is the files each secret scan was given, in order.
	ScanFiles [][]string
	// UpErr, if set, is what Up returns.
	UpErr error
	// BeforeUp, if set, is called at the start of every Up, before the fake's lock is taken, so a test sees starts
	// that overlap, as a real engine's do. An error it returns is what Up returns.
	BeforeUp func(gungnir.SandboxSpec) error
	// DownErr, if set, says what each Down returns.
	DownErr func(gungnir.Env) error
	// NeedLeaf, if set, makes Up refuse a spec whose leaf folder is not there, as an engine that makes no missing
	// mount source does (one behind a path map, for one). The default starts on any path.
	NeedLeaf bool
	// Scan is how the secret scan ends. The zero value is a clean tree. Exit 7 with a gitleaks
	// report in Report means secrets were found.
	Scan struct {
		Exit   int
		Report string
	}
	// OnScan, if set, sees each secret scan, with the files it was given, before the scan ends, which then ends as
	// Scan says after it (so OnScan can judge the files, as gitleaks does): a test
	// reads what the scan would read, or changes the files after it, as a real scan's timing allows.
	OnScan func(env gungnir.Env, c gungnir.Cmd, files []string)
	// Fail, if set, is asked before every command but the secret scan. An error it returns is what Exec
	// returns, as the real driver does when podman itself fails.
	Fail func(gungnir.Cmd) error
	// Intercept, if set, sees every command first. A true handled result is the command's result.
	Intercept func(gungnir.Cmd) (res gungnir.ExecResult, handled bool)
	// Dirs maps a folder of the real sandbox, such as /tmp/ygg-captures, to a folder of the host: where a command's
	// argument or variable is exactly that path, the host's folder takes its place, so tests that run at once do
	// not share one /tmp. Set it before the sandbox is used.
	Dirs map[string]string
	// results are what the last typed check of each sandbox wrote to its checks.ResultPath, by sandbox.
	results map[string][]byte
}

var _ gungnir.Sandbox = (*Sandbox)(nil)

func (s *Sandbox) Up(_ context.Context, spec gungnir.SandboxSpec) (gungnir.Env, error) {
	if s.BeforeUp != nil {
		if err := s.BeforeUp(spec); err != nil {
			return gungnir.Env{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.UpErr != nil {
		return gungnir.Env{}, s.UpErr
	}
	if s.NeedLeaf {
		st, err := os.Stat(spec.Leaf)
		if err != nil {
			return gungnir.Env{}, fmt.Errorf("the sandbox %s has no folder to mount: %w", spec.Name, err)
		}
		if !st.IsDir() {
			return gungnir.Env{}, fmt.Errorf("the sandbox %s has no folder to mount: %s is not a folder", spec.Name, spec.Leaf)
		}
	}
	s.Ups = append(s.Ups, spec)
	return gungnir.Env{Name: spec.Name, Project: "fake-" + spec.Run + "-" + filepath.Base(spec.Leaf), Container: "fake-" + filepath.Base(spec.Leaf), Workdir: spec.Leaf}, nil
}

// Exec runs the command with only PATH, and the variables the command names, in the leaf.
func (s *Sandbox) Exec(ctx context.Context, env gungnir.Env, c gungnir.Cmd) (gungnir.ExecResult, error) {
	if err := c.Validate(); err != nil {
		return gungnir.ExecResult{}, err
	}
	s.mu.Lock()
	hook, result, fail, onScan := s.Intercept, s.Scan, s.Fail, s.OnScan
	isScan := slices.Equal(c.Argv, scan.Argv()) // the secret scan: gitleaks isn't on the host
	var files []string
	if isScan {
		s.Scans++
		if c.Stdin != nil {
			b, _ := io.ReadAll(c.Stdin)
			files = strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
			if len(b) == 0 {
				files = []string{}
			}
		}
		s.ScanFiles = append(s.ScanFiles, files)
	} else {
		s.Execs = append(s.Execs, c)
		s.ExecEnvs = append(s.ExecEnvs, env.Name)
	}
	s.mu.Unlock()
	if isScan {
		if onScan != nil {
			onScan(env, c, files)
			s.mu.Lock()
			result = s.Scan // a scanner that judges what it is given sets how this scan ends
			s.mu.Unlock()
		}
		c.Stdout.Write([]byte(result.Report))
		return gungnir.ExecResult{ExitCode: result.Exit}, nil
	}
	if fail != nil {
		if err := fail(c); err != nil {
			return gungnir.ExecResult{}, err
		}
	}
	if hook != nil {
		if res, ok := hook(c); ok {
			return res, nil
		}
	}
	if res, ok := s.typedResult(env, c); ok {
		return res, nil
	}
	// A typed check writes its result to checks.ResultPath, in the sandbox's own /tmp. Here it is told a file of its
	// own instead, never the host's /tmp, which tests that run at once would share.
	var resultFile string
	if c.Env[checks.ResultEnv] == checks.ResultPath {
		dir, err := os.MkdirTemp("", "sandboxfake-result-")
		if err != nil {
			return gungnir.ExecResult{}, err
		}
		defer os.RemoveAll(dir)
		resultFile = filepath.Join(dir, filepath.Base(checks.ResultPath))
	}
	argv := make([]string, len(c.Argv))
	for i, a := range c.Argv {
		argv[i] = s.hostPath(a)
	}
	own, err := os.MkdirTemp("", "sandboxfake-")
	if err != nil {
		return gungnir.ExecResult{}, err
	}
	defer os.RemoveAll(own)
	home, path, err := place(own)
	if err != nil {
		return gungnir.ExecResult{}, err
	}
	dir := filepath.Join(env.Workdir, c.Dir)
	if argv[0], err = program(argv[0], dir, path); err != nil {
		return gungnir.ExecResult{}, err
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + path, "HOME=" + home, "LANG=C.UTF-8"}
	for k, v := range c.Env {
		if k == checks.ResultEnv && resultFile != "" {
			v = resultFile
		}
		v = s.hostPath(v)
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	err = cmd.Run()
	if resultFile != "" {
		s.keepResult(env, resultFile)
	}
	if ctx.Err() != nil { // like the real driver: a command stopped by its context is the context's error
		return gungnir.ExecResult{}, ctx.Err()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return gungnir.ExecResult{ExitCode: ee.ExitCode()}, nil
	}
	return gungnir.ExecResult{}, err
}

// hostPath is a (a folder of Dirs) as the host has it, or a itself.
func (s *Sandbox) hostPath(a string) string {
	if h, ok := s.Dirs[a]; ok {
		return h
	}
	return a
}

// typedResult answers the two commands of a typed check that act on checks.ResultPath, the removal before the check
// and the read after it, from what the sandbox's last typed check wrote. handled is false for any other command.
func (s *Sandbox) typedResult(env gungnir.Env, c gungnir.Cmd) (res gungnir.ExecResult, handled bool) {
	key := resultKey(env)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case slices.Equal(c.Argv, []string{"rm", "-f", "--", checks.ResultPath}):
		delete(s.results, key)
		return gungnir.ExecResult{}, true
	case len(c.Argv) == 5 && c.Argv[0] == "sh" && c.Argv[1] == "-c" && c.Argv[4] == checks.ResultPath:
		b, ok := s.results[key]
		if !ok {
			return gungnir.ExecResult{ExitCode: 1}, true // test -f fails: no result file
		}
		if c.Stdout != nil {
			c.Stdout.Write(b)
		}
		return gungnir.ExecResult{}, true
	}
	return gungnir.ExecResult{}, false
}

// keepResult keeps what a typed check wrote to file as the sandbox's result; a check that wrote none leaves none.
func (s *Sandbox) keepResult(env gungnir.Env, file string) {
	b, err := os.ReadFile(file)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		delete(s.results, resultKey(env))
		return
	}
	if s.results == nil {
		s.results = map[string][]byte{}
	}
	s.results[resultKey(env)] = b
}

func resultKey(env gungnir.Env) string { return env.Name + "\x00" + env.Workdir }

func (s *Sandbox) Down(_ context.Context, env gungnir.Env) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Downs = append(s.Downs, env)
	if s.DownErr != nil {
		return s.DownErr(env)
	}
	return nil
}

// ExecCount returns how many commands ran in the sandbox.
func (s *Sandbox) ExecCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.Execs)
}
