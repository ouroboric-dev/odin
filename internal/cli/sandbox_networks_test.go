package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// sandboxNetwork is the network name of the sandbox of leaf in run id, and the engine's entry for it.
func sandboxNetwork(id, leaf, network string) (name string, entry map[string]any) {
	project := sandbox.Project(gungnir.SandboxSpec{Run: id, Name: leaf})
	name = project + "_" + network
	return name, map[string]any{"name": name, "labels": map[string]string{"com.docker.compose.project": project, "com.docker.compose.network": network}}
}

func networksJSON(t *testing.T, entries ...map[string]any) string {
	t.Helper()
	b, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A ygg that was killed after the containers of a sandbox went and before its networks did leaves networks that no container's
// label names. doctor names them, run clean and run rm remove them, and those of a live run, of another project and of a
// sandbox whose containers are there stay to themselves.
//
// serial: sets YGG_HOME, PATH and XDG_RUNTIME_DIR.
func TestTheNetworksOfASandboxWithNoContainer(t *testing.T) {
	for _, by := range []string{"doctor", "clean", "rm", "busy"} {
		t.Run(by, func(t *testing.T) {
			ownRuntime(t)
			log, project, config, _, _ := cleanWorld(t)
			if err := os.WriteFile(filepath.Join(project, "umbrella.yaml"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			one, a := sandboxNetwork(rmA, "repos/app", "default")
			two, b := sandboxNetwork(rmA, "repos/app", "services")
			live, c := sandboxNetwork(rmB, "repos/app", "default")
			other, d := sandboxNetwork(rmC, "repos/app", "default")
			own := map[string]any{"name": "ygg-mine_default", "labels": map[string]string{"com.docker.compose.project": "ygg-mine", "com.docker.compose.network": "default"}}
			up, e := sandboxNetwork(rmA, "repos/up", "default") // its container is there, and the network goes with it
			stubSays(t, log, "left", leftoverJSON(rmA, "repos/up", strings.TrimSuffix(up, "_default")))
			stubSays(t, log, "sandbox-networks", networksJSON(t, a, b, c, d, own, e))
			removed := func() []string { return called(log, "podman network rm ") }
			want := []string{"podman network rm " + one, "podman network rm " + two}
			var out string
			switch by {
			case "doctor":
				_, out, _ = ygg(t, "doctor", "--project", project, "--config", config)
				want = nil
			case "clean":
				_, out, _ = ygg(t, "run", "clean", "--project", project, "--config", config)
				if len(removed()) != 0 {
					t.Error("the plan removed something")
				}
				ygg(t, "run", "clean", "--apply", "--project", project, "--config", config)
			case "rm":
				_, out, _ = ygg(t, "run", "rm", rmA, "--discard-unpushed", "--apply", "--project", project, "--config", config)
			case "busy": // a container is on it by then: the engine refuses, and ygg uses no force
				stubSays(t, log, "fail-network-rm", "")
				var code int
				if code, _, out = ygg(t, "run", "clean", "--apply", "--project", project, "--config", config); code == ExitDone {
					t.Error("a network that stays is no failure")
				}
			}
			for _, name := range []string{one, two} {
				if !strings.Contains(out, "sandbox network "+name) {
					t.Errorf("%s is not named in\n%s", name, out)
				}
			}
			for _, name := range []string{live, up, "ygg-mine_default"} {
				if strings.Contains(out, name) {
					t.Errorf("%s is named in\n%s", name, out)
				}
			}
			if by == "doctor" && !strings.Contains(out, other+", with no container, belongs to another project; ygg run clean in that project removes it. If no folder has the run any more: podman network rm "+other) {
				t.Errorf("the network of another project is not named in\n%s", out)
			}
			if got := removed(); !slices.Equal(got, want) {
				t.Errorf("removed %q, want %q", got, want)
			}
		})
	}
}

// Only a run's id ties a network or an empty pod to a run: no name of another folder does, and no part of an id. What is of a
// live run or of another project stays, whatever folders lie beside the runs.
//
// serial: sets YGG_HOME, PATH and XDG_RUNTIME_DIR.
func TestAFolderThatIsNoRunTiesNothing(t *testing.T) {
	near := rmA[:len(rmA)-6] + "ffffff" // of the same second as rmA
	for _, stray := range []string{"2026", "-", "20261210-090000", "20261210-090000-d4e5f", "20261215-090000"} {
		for _, in := range []string{"runs", "deps"} {
			for _, by := range [][]string{{"clean"}, {"rm", rmA, "--discard-unpushed"}} {
				t.Run(stray+" "+in+" "+by[0], func(t *testing.T) {
					ownRuntime(t)
					log, project, config, _, _ := cleanWorld(t)
					if err := os.MkdirAll(filepath.Join(project, ".factory", in, stray), 0o700); err != nil {
						t.Fatal(err)
					}
					mine, a := sandboxNetwork(rmA, "repos/app", "default")
					_, b := sandboxNetwork(rmB, "repos/app", "default")
					_, c := sandboxNetwork(rmC, "repos/app", "default")
					_, d := sandboxNetwork(near, "repos/app", "default")
					stubSays(t, log, "sandbox-networks", networksJSON(t, a, b, c, d))
					stubSays(t, log, "pods", podJSON(podOf(rmA), podOf(rmB), podOf(rmC), podOf(near)))
					ygg(t, slices.Concat([]string{"run"}, by, []string{"--apply", "--project", project, "--config", config})...)
					if got, want := called(log, "podman network rm "), []string{"podman network rm " + mine}; !slices.Equal(got, want) {
						t.Errorf("removed %q, want %q", got, want)
					}
					if got := called(log, "podman pod rm pod_"); len(got) != 1 || !strings.Contains(got[0], podOf(rmA)) {
						t.Errorf("removed %q, want the pod of %s alone", got, rmA)
					}
				})
			}
		}
	}
}

// The networks of a run or of a bump on which a ygg works stay, also when it began after the look, and a bump is called one.
//
// serial: sets YGG_HOME, PATH and XDG_RUNTIME_DIR, and a package variable.
func TestTheNetworkOfWhatIsLiveStays(t *testing.T) {
	ownRuntime(t)
	log, project, config, ended, _ := cleanWorld(t)
	if err := errors.Join(os.WriteFile(filepath.Join(project, "umbrella.yaml"), nil, 0o600), os.MkdirAll(filepath.Join(project, ".factory", "deps", rmC), 0o700)); err != nil {
		t.Fatal(err)
	}
	bump, a := sandboxNetwork(rmC, "repos/app", "default")
	stubSays(t, log, "sandbox-networks", networksJSON(t, a))
	doctor := func() string {
		_, out, _ := ygg(t, "doctor", "--project", project, "--config", config)
		return out
	}
	wants(t, "of a bump", doctor(), "bump "+rmC+" left the sandbox network "+bump)
	_, out, _ := ygg(t, "run", "clean", "--project", project, "--config", config)
	wants(t, "the plan", out, "would remove the sandbox network "+bump+" of bump "+rmC)
	release, err := lock.Take(run.RunsLock(project))
	if err != nil {
		t.Fatal(err)
	}
	if out := doctor(); strings.Contains(out, bump) {
		t.Errorf("the network of a live bump is named in\n%s", out)
	}
	release()

	name, b := sandboxNetwork(rmA, "repos/app", "default")
	stubSays(t, log, "sandbox-networks", networksJSON(t, b))
	if err := os.Truncate(log, 0); err != nil {
		t.Fatal(err)
	}
	old := runLocked
	t.Cleanup(func() { runLocked = old })
	runLocked = func(dir string) (bool, bool) {
		if dir == ended && len(called(log, "podman network ls --filter label=dev.ouroboric.ygg.gateway")) > 0 {
			return true, true
		}
		return old(dir)
	}
	code, out, errOut := ygg(t, "run", "clean", "--apply", "--project", project, "--config", config)
	if code != ExitFailed || len(called(log, "podman network rm ")) != 0 {
		t.Errorf("exit %d, removed %q:\n%s%s", code, called(log, "podman network rm "), out, errOut)
	}
	wants(t, "a run that began after the look", errOut, name, "a ygg may be working on the project now")
}

// A run that is done, whose ygg was killed before its sandboxes were stopped or its sockets removed, says so on a resume,
// with the command that removes what is left. One that cleaned up says nothing.
//
// serial: sets HOME, YGG_HOME and XDG_RUNTIME_DIR, and changes the process folder.
func TestAResumeOfADoneRunNamesWhatMayBeLeft(t *testing.T) {
	for name, c := range map[string]struct{ sandbox, socket, gateway, want bool }{
		"a sandbox": {sandbox: true, want: true}, "a socket": {socket: true, want: true}, "nothing": {},
		"the gateway of a run whose record does not say yet that it is done": {gateway: true, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			ownRuntime(t)
			work := workFolder(t)
			dir, copied, id := doneToy(t, work)
			t.Chdir(t.TempDir())
			records := run.Dir(copied, id)
			s, err := run.LoadState(records)
			if err != nil {
				t.Fatal(err)
			}
			if c.gateway {
				s.Status = run.StatusRunning
				if err := errors.Join(s.Save(records), os.WriteFile(filepath.Join(records, "gateway.jsonl"), nil, 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			if c.sandbox {
				s.Sandboxes = map[string]gungnir.Env{"repos/app": {Project: "ygg-p1"}}
				if err := s.Save(records); err != nil {
					t.Fatal(err)
				}
			}
			if c.socket {
				socketLeft(t, id, "00000001", true)
			}
			if c.want { // a ygg that works on the run may be cleaning up
				release, err := lock.Take(filepath.Join(records, "lock"))
				if err != nil {
					t.Fatal(err)
				}
				said := &buffer{}
				(&command{out: said, err: said}).sayLeft(runcopy.Place{Dir: copied, Project: dir}, id, true)
				if said.String() != "" {
					t.Errorf("of a run that is live it says %q", said)
				}
				release()
			}
			for _, again := range []bool{false, true} { // the first delivers the work, and the second has nothing to do
				_, out, errOut := ygg(t, "run", "resume", id)
				if got := strings.Contains(errOut, "ended before it had cleaned up") && strings.Contains(errOut, "To see them, run: ygg run clean --project "+dir+" --config "+s.ConfigPath+". With --apply"); got != (c.want && !(again && c.gateway)) {
					t.Errorf("again %t: it names the command: %t, want %t:\n%s%s", again, got, c.want, out, errOut)
				}
			}
		})
	}
}
