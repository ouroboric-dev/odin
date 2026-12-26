package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/lock"
)

const cleanEngine = "unix:///run/ygg-test.sock"

// cleanWorld is a project with an ended run that left a container and an empty pod, and a live run with a container.
// The live run's lock is held for the test.
func cleanWorld(t *testing.T) (log, project, config, ended, live string) {
	t.Helper()
	log = stubEngine(t)
	w := newRmWorld(t)
	config = sandboxConfig(t, cleanEngine)
	project = rmProject(t, "slotbook")
	endedDir := w.add(t, project, rmRun{id: rmA, config: config})
	liveDir := w.add(t, project, rmRun{id: rmB, config: config, status: "running"})
	release, err := lock.Take(filepath.Join(liveDir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	two := `[{"Id":"c1c1c1c1c1c1c1","State":"running","Labels":{"dev.ouroboric.ygg.run":"` + rmA + `","dev.ouroboric.ygg.leaf":"repos/app","com.docker.compose.project":"ygg-p1"}},` +
		`{"Id":"c2c2c2c2c2c2c2","State":"running","Labels":{"dev.ouroboric.ygg.run":"` + rmB + `","dev.ouroboric.ygg.leaf":"repos/app","com.docker.compose.project":"ygg-p2"}}]`
	stubSays(t, log, "left", two)
	stubSays(t, log, "pods", podJSON(podOf(rmA)))
	return log, project, config, endedDir, liveDir
}

func engineCalls(t *testing.T, log string) string {
	t.Helper()
	b, _ := os.ReadFile(log)
	var rm []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "podman rm") || strings.HasPrefix(l, "podman pod rm") || strings.HasPrefix(l, "podman stop") {
			rm = append(rm, l)
		}
	}
	return strings.Join(rm, "\n")
}

// serial: sets YGG_HOME and PATH.
func TestRunCleanPlansThenApplies(t *testing.T) {
	log, project, config, ended, live := cleanWorld(t)
	before := rmTree(t, project)

	code, out, errOut := ygg(t, "run", "clean", "--project", project, "--config", config)
	if code != ExitStopped {
		t.Fatalf("plan: exit %d, want 3:\n%s%s", code, out, errOut)
	}
	wants(t, "the plan", out, "would stop the sandbox of repos/app of run "+rmA, "would remove the empty pod "+podOf(rmA)+" of run "+rmA,
		"plan: 1 to stop, 1 to remove", "skipped: "+project+": run "+rmB+" is live")
	if strings.Contains(out, "would stop the sandbox of repos/app of run "+rmB) {
		t.Errorf("the live run is in the plan:\n%s", out)
	}
	if calls := engineCalls(t, log); calls != "" {
		t.Errorf("the plan changed the engine:\n%s", calls)
	}
	rmSame(t, "a plan", before, rmTree(t, project))

	code, out, errOut = ygg(t, "run", "clean", "--project", project, "--config", config, "--apply")
	if code != ExitDone {
		t.Fatalf("apply: exit %d:\n%s%s", code, out, errOut)
	}
	wants(t, "the apply", out, "stopped the sandbox of repos/app of run "+rmA, "removed the empty pod "+podOf(rmA)+" of run "+rmA)
	calls := engineCalls(t, log)
	if strings.Count(calls, "podman rm ") != 1 || !strings.Contains(calls, "podman pod rm "+podOf(rmA)) {
		t.Errorf("engine calls:\n%s", calls)
	}
	for _, d := range []string{ended, live} {
		if gone(t, d) {
			t.Errorf("the run folder %s is gone", d)
		}
	}
}

// serial: sets YGG_HOME and PATH.
func TestRunCleanReportsAFailureAndGoesOn(t *testing.T) {
	log, project, config, _, _ := cleanWorld(t)
	stubSays(t, log, "fail-rm", "x")
	code, out, errOut := ygg(t, "run", "clean", "--project", project, "--config", config, "--apply")
	if code != ExitFailed {
		t.Fatalf("exit %d, want 1:\n%s%s", code, out, errOut)
	}
	wants(t, "the failure", errOut, "failed: the sandbox of repos/app of run "+rmA)
	wants(t, "the pod, which went on", out, "removed the empty pod "+podOf(rmA))
}

// serial: sets YGG_HOME and PATH.
func TestRunCleanRefusals(t *testing.T) {
	log, project, config, _, _ := cleanWorld(t)

	code, _, errOut := ygg(t, "run", "clean", "--project", project, "--workspace", "es", "--config", config)
	if code != ExitRefused {
		t.Errorf("--project with --workspace: exit %d, want 2: %s", code, errOut)
	}

	old := runLocked
	runLocked = func(string) (bool, bool) { return false, false }
	defer func() { runLocked = old }()
	code, _, errOut = ygg(t, "run", "clean", "--project", project, "--config", config, "--apply")
	if code != ExitRefused || !strings.Contains(errOut, "cannot tell whether a run is live") {
		t.Errorf("a lock that cannot tell: exit %d: %s", code, errOut)
	}
	if b, _ := os.ReadFile(log); strings.Contains(string(b), "podman") {
		t.Errorf("an engine call before liveness was known:\n%s", b)
	}
}

// serial: sets YGG_HOME and PATH.
func TestRunCleanWorkspaceSkipsAProjectWithNoConfig(t *testing.T) {
	log := stubEngine(t)
	w := newRmWorld(t)
	config := sandboxConfig(t, cleanEngine)
	good := rmProject(t, "good")
	bare := rmProject(t, "bare")
	w.add(t, good, rmRun{id: rmA, ws: "es", config: config})
	w.add(t, bare, rmRun{id: rmC, ws: "es"})
	stubSays(t, log, "left", leftoverJSON(rmA, "repos/app", "ygg-p1"))

	code, out, errOut := ygg(t, "run", "clean", "--workspace", "es", "--apply")
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	wants(t, "the output", out, "skipped: "+bare+": no config found", "stopped the sandbox of repos/app of run "+rmA)
}

// serial: sets YGG_HOME and PATH.
func TestRunCleanWarnsOfAVolumeThatStays(t *testing.T) {
	log, project, config, _, _ := cleanWorld(t)
	stubSays(t, log, "fail-container", "x")
	code, out, errOut := ygg(t, "run", "clean", "--project", project, "--config", config, "--apply")
	if code != ExitDone {
		t.Fatalf("exit %d, want 0:\n%s%s", code, out, errOut)
	}
	wants(t, "the warning", errOut, "ygg: warning: ", "sandbox of repos/app", "the volumes are not known")
	wants(t, "the apply", out, "stopped the sandbox of repos/app of run "+rmA)

	stubSays(t, log, "fail-rm", "x") // and a container that stays is a failure still
	if code, _, errOut := ygg(t, "run", "clean", "--project", project, "--config", config, "--apply"); code != ExitFailed {
		t.Errorf("exit %d, want 1:\n%s", code, errOut)
	}
}
