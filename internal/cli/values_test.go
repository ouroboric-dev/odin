package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/shell"
)

// The second process has closed the values' socket when its first source runs: the test plays the first process, and a
// read at its end ends only once no other end is open.
func TestTheValuesAreClosedBeforeASourceRuns(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	ran, goOn := filepath.Join(p.tmp, "ran"), filepath.Join(p.tmp, "go-on")
	put(t, p.source.path, "#!/bin/sh\n: >'"+ran+"'\ni=0; while [ ! -e '"+goOn+"' ] && [ $i -lt 600 ]; do sleep 0.05; i=$((i+1)); done\necho "+madeUpToken+"\n")
	valuesR, valuesW, err := socketpair()
	if err != nil {
		t.Fatal(err)
	}
	wordsR, wordsW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stopsR, stopsW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := p.startItem(t)
	cmd.Env = []string{secondMarker + "=names=" + p.names}
	var said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &said, &said
	cmd.ExtraFiles = []*os.File{valuesR, wordsW, stopsR}
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = wordsR.Close(); _ = stopsW.Close() })
	_, _, _ = valuesR.Close(), wordsW.Close(), stopsR.Close()
	if _, err := io.ReadFull(wordsR, make([]byte, len(wordMarked)+1)); err != nil {
		t.Fatal(err)
	}
	var given handover
	for _, kv := range p.environ {
		given.Env = append(given.Env, []byte(kv))
	}
	data, err := json.Marshal(given)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Dup(int(valuesW.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	_ = valuesW.Close()
	defer syscall.Close(fd)
	if _, err := syscall.Write(fd, data); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Shutdown(fd, syscall.SHUT_WR); err != nil {
		t.Fatal(err)
	}
	until(t, "the source", &buffer{}, func() bool { _, err := os.Stat(ran); return err == nil })
	_ = syscall.SetNonblock(fd, true)
	n, err := syscall.Read(fd, make([]byte, 1))
	if n != 0 || err != nil {
		t.Errorf("the values' socket is open while a source runs: read %d, %v", n, err)
	}
	put(t, goOn, "")
}

// The first process has no values any more once it gave them.
func TestTheFirstProcessLetsGoOfTheValues(t *testing.T) {
	t.Parallel()
	c := &command{ctx: context.Background(), argv: []string{"view", "status", "--project", t.TempDir()}, in: strings.NewReader(""), rawOut: io.Discard, rawErr: io.Discard,
		out: shell.NewScreen(io.Discard), err: shell.NewScreen(io.Discard), environ: func() []string { return []string{"MY_TOKEN=" + madeUpToken} }}
	if _, err := c.followSecond(false); err != nil {
		t.Fatal(err)
	}
	if got := c.env(); len(got) != 0 {
		t.Errorf("it still has %d variable(s)", len(got))
	}
}

// A first process that is slow, as on a busy machine or after Ctrl-Z, loses neither the exit code nor what was said.
func TestASlowFirstProcess(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	hold := filepath.Join(p.tmp, "hold")
	put(t, hold, "")
	p.environ = append(p.environ, "YGG_E2E_SECOND=hold="+hold)
	first := p.startItem(t)
	var said bytes.Buffer
	first.Stdout, first.Stderr = &said, &said
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Process.Kill() })
	until(t, "the leaving of the terminal", &buffer{}, func() bool { _, err := os.Stat(hold + ".held"); return err == nil })
	if err := first.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if err := first.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { defer close(ended); _ = first.Wait() }()
	select {
	case <-ended:
	case <-time.After(30 * time.Second):
		t.Fatal("the first process did not end")
	}
	if code := first.ProcessState.ExitCode(); code != ExitStopped || !strings.Contains(said.String(), "stopped at approval point") {
		t.Errorf("exit %d, want %d:\n%s", code, ExitStopped, &said)
	}
	p.found(t)
}

// A file that the caller's shell opened and an argument names is kept, in one process as in two, also where its number
// is one that the second process's own files take.
func TestABriefFromTheShell(t *testing.T) {
	t.Parallel()
	for name, script := range map[string]string{
		"a process substitution": `"$@" --brief <(echo "A brief.")`,
		"a low descriptor":       `"$@" --brief /dev/fd/3 3<<<"A brief."`,
		"after an equals sign":   `"$@" --brief=/proc/self/fd/4 4<<<"A brief."`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			inBoth(t, func(t *testing.T, p *apart) {
				args := p.command("run", "start", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", toyRealm(t), "--mode", "step-by-step").Args
				sh := exec.Command("/bin/bash", append([]string{"-c", script, "x"}, args...)...)
				sh.Env = p.environ
				out, _ := sh.CombinedOutput()
				if code := sh.ProcessState.ExitCode(); code != ExitStopped {
					t.Errorf("exit %d: %.600s", code, out)
				}
			})
		})
	}
}
