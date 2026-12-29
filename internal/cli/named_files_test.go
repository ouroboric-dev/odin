package cli

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// inShell runs script in a shell, with ygg run start and its arguments as "$@" and a brief's path as "$0".
func inShell(t *testing.T, p *apart, script string) (code int, out string) {
	t.Helper()
	brief := filepath.Join(p.tmp, "brief.md")
	put(t, brief, "A brief.\n")
	args := p.command("run", "start", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", toyRealm(t), "--mode", "step-by-step").Args
	sh := exec.Command("/bin/bash", append([]string{"-c", script, brief}, args...)...)
	sh.Env = p.environ
	said := &buffer{}
	sh.Stdout, sh.Stderr = said, said
	sh.WaitDelay = time.Second
	if err := sh.Start(); err != nil {
		t.Fatal(err)
	}
	late := time.AfterFunc(20*time.Second, func() { _ = sh.Process.Kill() })
	defer late.Stop()
	_ = sh.Wait()
	return sh.ProcessState.ExitCode(), said.String()
}

// An argument that names a file which the caller did not open names none of ygg's own pipes, on which a read hangs.
func TestAnArgumentNamesNoPipeOfYgg(t *testing.T) {
	t.Parallel()
	for _, n := range []string{"4", "5"} {
		t.Run(n, func(t *testing.T) {
			t.Parallel()
			if code, out := inShell(t, detachedProject(t), `exec "$@" --brief /dev/fd/`+n); code != ExitRefused {
				t.Errorf("exit %d, want %d:\n%s", code, ExitRefused, out)
			}
		})
	}
}

// The file that an argument names is the caller's again once the run is open: the waiting process keeps no lock on it.
func TestANamedFileIsNotKept(t *testing.T) {
	t.Parallel()
	p := detachedProject(t)
	if code, out := inShell(t, p, `exec 9<"$0"; flock 9; "$@" --brief /dev/fd/9`); code != ExitStopped {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	p.found(t)
	p.pid(t)
	if out, err := exec.Command("flock", "-n", filepath.Join(p.tmp, "brief.md"), "true").CombinedOutput(); err != nil {
		t.Errorf("the waiting process holds the caller's lock: %v %s", err, strings.TrimSpace(string(out)))
	}
}
