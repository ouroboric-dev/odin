package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// startItem is ygg run start of the tracker item in p, which another process may be told to begin.
func (p *apart) startItem(t *testing.T) *exec.Cmd {
	return p.command("run", "start", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7")
}

// alone has the commands of p stay in one process, as every ygg did.
func (p *apart) alone() {
	for i, kv := range p.environ {
		if strings.HasPrefix(kv, "YGG_E2E_MAIN=") {
			p.environ[i] = "YGG_E2E_MAIN=1"
		}
	}
}

// inBoth runs f for a ygg of one process and for one of two.
func inBoth(t *testing.T, f func(t *testing.T, p *apart)) {
	t.Helper()
	for _, name := range []string{"one process", "two processes"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := detachedProject(t)
			if name == "one process" {
				p.alone()
			}
			f(t, p)
		})
	}
}

// The first process holds the token too, while it follows: no other program of the user looks into it.
func TestTheFirstProcessIsMarked(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	hold := filepath.Join(p.tmp, "hold")
	put(t, hold, "")
	p.environ = append(p.environ, "YGG_E2E_SECOND=hold="+hold)
	cmd := p.startItem(t)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	until(t, "the leaving of the terminal", &buffer{}, func() bool { _, err := os.Stat(hold + ".held"); return err == nil })
	proc := fmt.Sprintf("/proc/%d/", cmd.Process.Pid)
	info, err := os.Stat(proc + "environ")
	if err != nil {
		t.Fatal(err)
	}
	if st := info.Sys().(*syscall.Stat_t); st.Uid != 0 && os.Getuid() != 0 {
		t.Errorf("%senviron belongs to %d: the first process is dumpable", proc, st.Uid)
	}
	for _, line := range strings.Split(read(t, proc+"limits"), "\n") {
		if rest, ok := strings.CutPrefix(line, "Max core file size"); ok && strings.Fields(rest)[0] != "0" {
			t.Errorf("core limit: %s", line)
		}
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
}

// A program gets the same variables, byte for byte, and hears a hangup, whether one process runs the command or two.
func TestAProgramFindsWhatItFoundBefore(t *testing.T) {
	t.Parallel()
	inBoth(t, func(t *testing.T, p *apart) {
		place, ignored, marker := filepath.Join(p.tmp, "place"), filepath.Join(p.tmp, "ignored"), filepath.Join(p.tmp, "marker")
		put(t, p.source.path, "#!/bin/sh\nprintf %s \"$PLACE\" >'"+place+"'\ngrep SigIgn /proc/$$/status >'"+ignored+"'\nprintf %s \"$"+secondMarker+"\" >'"+marker+"'\necho "+madeUpToken+"\n")
		p.environ = append(p.environ, "PLACE=/data/caf\xe9")
		if out, err := p.startItem(t).CombinedOutput(); err == nil || !strings.Contains(string(out), "stopped at approval point") {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := read(t, place); got != "/data/caf\xe9" {
			t.Errorf("the variable came as %q", got)
		}
		if got := read(t, marker); got != "" {
			t.Errorf("the marker came as %q", got)
		}
		set, err := strconv.ParseUint(strings.Fields(read(t, ignored))[1], 16, 64)
		if err != nil {
			t.Fatal(err)
		}
		if set&(1<<(uint(syscall.SIGHUP)-1)) != 0 {
			t.Error("a program that ygg starts ignores a hangup")
		}
	})
}

// A project in a folder whose name is not UTF-8 is followed as any other.
func TestAFolderWhoseNameIsNotUTF8(t *testing.T) {
	t.Parallel()
	inBoth(t, func(t *testing.T, p *apart) {
		odd := filepath.Join(p.tmp, "caf\xe9")
		if err := os.Rename(p.dir, odd); err != nil {
			t.Skip(err)
		}
		p.dir = odd
		cmd := p.command("run", "start", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", toyRealm(t), "--mode", "step-by-step")
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != ExitStopped || !strings.Contains(string(out), "stopped at approval point design-gate") {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
}

// The process that waits keeps no file that the caller had open: a lock of a script ends with the script.
func TestTheCallersFilesAreNotKept(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	lock := filepath.Join(p.tmp, "callers")
	sh := exec.Command("/bin/sh", append([]string{"-c", `exec 9>"$0"; flock 9; "$@" >/dev/null 2>&1; echo $?`, lock}, p.startItem(t).Args...)...)
	sh.Env = p.environ
	if out, err := sh.Output(); err != nil || strings.TrimSpace(string(out)) != strconv.Itoa(ExitStopped) {
		t.Fatalf("%v %s", err, out)
	}
	p.found(t)
	p.pid(t)
	f, err := os.Open(lock)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Errorf("the lock of the script that ended is still held: %v", err)
	}
}

// <library>/<graph> is the graph of the config's library, also where a folder of that name is.
func TestALibrarysGraphIsNoFolder(t *testing.T) {
	t.Parallel()
	inBoth(t, func(t *testing.T, p *apart) {
		here := filepath.Join(p.tmp, "here")
		if err := os.MkdirAll(filepath.Join(here, "lib"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(filepath.Join(here, "lib", "toy"), os.DirFS(toyRealm(t))); err != nil {
			t.Fatal(err)
		}
		put(t, p.config, "libraries:\n  lib: { dir: "+filepath.Join(p.tmp, "nolib")+" }\n"+read(t, p.config))
		cmd := p.command("run", "start", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", "lib/toy", "--mode", "step-by-step")
		cmd.Dir = here
		out, _ := cmd.CombinedOutput()
		if code := cmd.ProcessState.ExitCode(); code != ExitRefused || !strings.Contains(string(out), "library lib") {
			t.Errorf("exit %d, want the refusal of the library that is not there:\n%s", code, out)
		}
	})
}

// A relative YGG_HOME is refused, and a relative XDG_STATE_HOME is not used, by any ygg.
func TestARelativeHomeIsNotMadeOne(t *testing.T) {
	t.Parallel()
	inBoth(t, func(t *testing.T, p *apart) {
		here := t.TempDir()
		p.environ = append(p.environ, "YGG_HOME=rel", "XDG_STATE_HOME=state")
		cmd := p.startItem(t)
		cmd.Dir = here
		out, _ := cmd.CombinedOutput()
		if !bytes.Contains(out, []byte("not an absolute path")) {
			t.Errorf("nothing is said about YGG_HOME:\n%s", out)
		}
		entries, err := os.ReadDir(here)
		if err != nil || len(entries) != 0 {
			t.Errorf("made in the caller's folder: %v (%v)", slices.Collect(func(yield func(string) bool) {
				for _, e := range entries {
					if !yield(e.Name()) {
						return
					}
				}
			}), err)
		}
	})
}
