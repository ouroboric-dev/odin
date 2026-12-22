package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// serial: uses a helper that changes the process environment or a package variable.
func TestDoctorIsReadOnly(t *testing.T) {
	log := stubEngine(t)
	dir, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	id := stoppedRun(t, dir, plain)
	stubSays(t, log, "left", leftoverJSON(id, "repos/app", "ygg-p1"))
	stubSays(t, log, "pods", podJSON(podOf(id)))

	// A run of before graphs whose exec node left a process group running.
	old := "20261001-120000-abcdef"
	oldDir := filepath.Join(dir, ".factory", "runs", old)
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sleep := exec.Command("sleep", "60")
	sleep.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleep.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sleep.Process.Kill(); sleep.Wait() })
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", sleep.Process.Pid))
	if err != nil {
		t.Skip("no /proc: the leftover check needs it")
	}
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	state := fmt.Sprintf(`{"schema":"ygg.run/v2","id":%q,"status":"running","realm":"toy","exec":{"node":"build","pgid":%d,"start":%s}}`,
		old, sleep.Process.Pid, fields[19])
	if err := os.WriteFile(filepath.Join(oldDir, "run.json"), []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}

	hint := "; run: ygg run clean --project " + dir
	code, out, errOut := ygg(t, "doctor", "--project", dir, "--config", config)
	if code != ExitDone {
		t.Errorf("exit %d: leftovers are warnings:\n%s%s", code, out, errOut)
	}
	for _, want := range []string{
		"WARN  run " + old + ": node build left process group " + fmt.Sprint(sleep.Process.Pid) + " running" + hint,
		"WARN  pods: run " + id + " left the empty pod " + podOf(id) + " (Created)" + hint,
		"WARN  sandboxes: run " + id + " left the sandbox of repos/app (running)" + hint,
		"OK    sandboxes: 1 container(s) of ygg runs",
		"OK    pods: 1 empty pod(s) of ygg runs",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor's output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "stopped it") || strings.Contains(out, "removed it") {
		t.Errorf("doctor says it changed something:\n%s", out)
	}
	if got, _ := os.ReadFile(log); strings.Contains(string(got), "podman rm") || strings.Contains(string(got), "pod rm") || strings.Contains(string(got), "stop") {
		t.Errorf("the engine was asked to stop or remove something:\n%s", got)
	}
	if err := syscall.Kill(-sleep.Process.Pid, 0); err != nil {
		t.Errorf("the process group no longer runs: %v", err)
	}
}

// serial: uses a helper that changes the process environment or a package variable.
func TestDoctorOfARootReportsLeftoversAndRemovesNothing(t *testing.T) {
	log := stubEngine(t)
	dir, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	id := stoppedRun(t, dir, plain)
	stubSays(t, log, "left", leftoverJSON(id, "repos/app", "ygg-p1"))
	stubSays(t, log, "pods", podJSON(podOf(id)))
	code, out, errOut := ygg(t, "doctor", "--root", dir, "--config", config)
	if code != ExitDone {
		t.Errorf("exit %d:\n%s%s", code, out, errOut)
	}
	hint := "; run: ygg run clean --project " + dir
	for _, want := range []string{
		"WARN  sandboxes: run " + id + " left the sandbox of repos/app (running)" + hint,
		"WARN  pods: run " + id + " left the empty pod " + podOf(id) + " (Created)" + hint,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor's output lacks %q:\n%s", want, out)
		}
	}
	if got, _ := os.ReadFile(log); strings.Contains(string(got), "podman rm") || strings.Contains(string(got), "pod rm") {
		t.Errorf("the engine was asked to remove something:\n%s", got)
	}
}
