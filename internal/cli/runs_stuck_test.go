package cli

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
)

// removing is the command that a refusal gives a person, as it stands in what ygg printed.
var removing = regexp.MustCompile(`(?s)This removes them: (podman .*?); then run the same command again`)

// typed gives command to a shell whose only program is a stand-in for podman, and returns the arguments podman got.
func typed(t *testing.T, command string) []string {
	t.Helper()
	bin, got := t.TempDir(), filepath.Join(t.TempDir(), "args")
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte("#!/bin/sh\nprintf '%s\\0' \"$@\" >> \"$GOT\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Dir, cmd.Env = t.TempDir(), []string{"PATH=" + bin, "GOT=" + got}
	if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
		t.Errorf("the shell on %s: %v, %s", command, err, out)
	}
	b, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

// full makes the folder dir with a file in it that this user may not remove, until the test ends.
func full(t *testing.T, dir string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root removes any file")
	}
	rmWrite(t, filepath.Join(dir, "x"), "")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

// A path in a command that ygg prints is exactly the path, for the shell that a person gives it to.
// serial: uses a helper that changes the process environment or a package variable.
func TestAPrintedCommandHoldsThePathAsItIs(t *testing.T) {
	stubEngine(t)
	w := newRmWorld(t)
	_, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	project := rmProject(t, "it's a \"studio\"")
	dir := w.add(t, project, rmRun{id: rmA, ws: "es", config: config})
	want := []string{"unshare", "rm", "-rf"}
	for _, name := range []string{`a b`, `a"b`, `a$HOME`, `a'b`, `a;b`, `a\nb`, "a`b`", `é*`} {
		full(t, filepath.Join(dir, "outputs", name))
		want = append(want, filepath.Join(dir, "outputs", name))
	}
	for _, args := range [][]string{{"--dry-run"}, {"--apply"}} {
		code, out, errOut := ygg(t, append([]string{"run", "rm", rmA}, args...)...)
		m := removing.FindStringSubmatch(out + errOut)
		if code == ExitDone || m == nil {
			t.Fatalf("%v: exit %d, no command:\n%s%s", args, code, out, errOut)
		}
		got := typed(t, m[1])
		slices.Sort(got[3:])
		slices.Sort(want[3:])
		if !slices.Equal(got, want) {
			t.Errorf("%v: podman got %q, want %q", args, got, want)
		}
	}
}

// serial: uses a helper that changes the process environment or a package variable.
func TestNoCommandIsPrintedForAPathThatDoesNotShow(t *testing.T) {
	stubEngine(t)
	w := newRmWorld(t)
	_, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	for i, name := range []string{"a\nb", "a'\x1bb", "a\u202eb", "a\u2028b", "a\xffb"} {
		for where, project := range map[string]string{"in the run": rmProject(t, "studio"), "the project": rmProject(t, name)} {
			if where == "the project" && !utf8.ValidString(name) {
				continue // the index, which is JSON, cannot hold it
			}
			id := fmt.Sprintf("2026120%d-090000-a1b2c3", i+1)
			if where == "the project" {
				id = fmt.Sprintf("2026120%d-100000-a1b2c3", i+1)
			}
			stuck := filepath.Join(w.add(t, project, rmRun{id: id, ws: "es", config: config}), "outputs", name)
			full(t, stuck)
			_, out, errOut := ygg(t, "run", "rm", id, "--dry-run")
			wants(t, where, out+errOut, strconv.Quote(stuck), "by hand")
			lacks(t, where, out+errOut, "podman unshare")
		}
	}
}

// serial: uses a helper that changes the process environment or a package variable.
func TestNoCommandWhileAContainerOfTheRunIsThere(t *testing.T) {
	log := stubEngine(t)
	w := newRmWorld(t)
	_, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	project := rmProject(t, "studio")
	dir := w.add(t, project, rmRun{id: rmA, ws: "es", config: config})
	stuck := filepath.Join(dir, "outputs", "data")
	full(t, stuck)
	stop := "ygg run clean --project " + project + " --config " + config + " --apply"
	ask := func(args ...string) string {
		t.Helper()
		code, out, errOut := ygg(t, append([]string{"run", "rm", rmA, "--dry-run"}, args...)...)
		if code == ExitDone {
			t.Errorf("exit %d:\n%s%s", code, out, errOut)
		}
		return out + errOut
	}
	none := ask()
	wants(t, "none is there", none, "podman unshare rm -rf")

	stubSays(t, log, "left", leftoverJSON(rmA, "repos/app", "ygg-p1"))
	text := ask()
	wants(t, "a sandbox is there", text, stuck, "c1c1c1", stop)
	lacks(t, "a sandbox is there", text, "podman unshare")

	stubSays(t, log, "left", leftoverJSON(rmB, "repos/app", "ygg-p1"))
	wants(t, "one of another run is there", ask(), "podman unshare rm -rf")

	name := "ygg-gateway-" + rmA + "-aa"
	stubSays(t, log, "gateways", gatewayJSON([3]string{name, rmA, "running"}))
	text = ask()
	wants(t, "a gateway is there", text, stuck, name, stop)
	lacks(t, "a gateway is there", text, "podman unshare")

	// The last look is made with the run's lock held, and sees the same.
	release, err := lock.Take(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := loadFactory(config)
	if err != nil {
		t.Fatal(err)
	}
	left, err := (&command{ctx: context.Background()}).containersOf(project, f, func(id string) bool { return id == rmA })
	release()
	if err != nil || len(left) != 1 || !strings.Contains(left[0], name) {
		t.Errorf("with the lock held: %q, %v", left, err)
	}
	stubSays(t, log, "gateways", "[]")

	text = ask("--no-containers")
	wants(t, "nobody looks", text, stuck, "did not look")
	lacks(t, "nobody looks", text, "podman unshare")

	stubSays(t, log, "rootless", "false")
	text = ask()
	wants(t, "it cannot be told", text, stuck, "cannot tell")
	lacks(t, "it cannot be told", text, "podman unshare")
}

// The containers that one engine lists say nothing of a run that ran on another.
// serial: uses a helper that changes the process environment or a package variable.
func TestNoCommandOnTheWordOfAnotherEngine(t *testing.T) {
	stubEngine(t)
	w := newRmWorld(t)
	_, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	project := rmProject(t, "studio")
	dir := w.add(t, project, rmRun{id: rmA, ws: "es", config: sandboxConfig(t, "unix:///run/other.sock")})
	full(t, filepath.Join(dir, "outputs", "data"))
	_, out, errOut := ygg(t, "run", "rm", rmA, "--dry-run", "--config", config)
	wants(t, "the refusal", out+errOut, "did not look")
	lacks(t, "the refusal", out+errOut, "podman unshare", "--config "+config)
}

// A config that nobody named and that lies in a project counts only with the bytes that the run recorded.
// serial: sets YGG_HOME, and changes the process's folder.
func TestRunsRmTakesAConfigOfAProjectAsItWasRecorded(t *testing.T) {
	stubEngine(t)
	w := newRmWorld(t)
	_, plain := project(t, "script.yaml", "")
	b, err := os.ReadFile(withSandbox(t, plain))
	if err != nil {
		t.Fatal(err)
	}
	project := rmClone(t, "")
	config := filepath.Join(project, "factory.yaml")
	add := func(id, path string) {
		dir := w.add(t, project, rmRun{id: id, ws: "es", config: path})
		file := filepath.Join(dir, "run.json")
		s, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		rmWrite(t, file, strings.Replace(string(s), `"config_path"`, fmt.Sprintf(`"config_sha256":"%x","config_path"`, sha256.Sum256(b)), 1))
	}
	add(rmA, config)
	add(rmB, filepath.Join(t.TempDir(), "gone.yaml"))
	f, err := loadFactory(withSandbox(t, plain))
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", project, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for name, c := range map[string]struct {
		id, body, from string
		commit, ok     bool
	}{
		"the recorded bytes":                        {id: rmA, body: string(b), from: t.TempDir(), ok: true},
		"other bytes":                               {id: rmA, body: string(b) + "# other\n", from: t.TempDir()},
		"other bytes, committed":                    {id: rmA, body: string(b) + "# other\n", from: t.TempDir(), commit: true},
		"of the folder, with the recorded bytes":    {id: rmB, body: string(b), from: project, ok: true},
		"of the folder, with other bytes":           {id: rmB, body: string(b) + "# other\n", from: project},
		"of the folder, with other bytes committed": {id: rmB, body: string(b) + "# other\n", from: project, commit: true},
	} {
		rmWrite(t, config, c.body)
		if c.commit {
			git("add", "factory.yaml")
			git("commit", "-q", "--allow-empty", "-m", "config")
		}
		t.Chdir(c.from)
		_, out, errOut := ygg(t, "run", "rm", c.id, "--dry-run", "--discard-unpushed")
		if asked := strings.Contains(out, "on the engine "+run.ShellWord(f.Sandbox.Engine)+" of "+config); asked != c.ok {
			t.Errorf("%s: the engine of the config is named: %v, want %v:\n%s%s", name, asked, c.ok, out, errOut)
		}
		if !c.ok {
			wants(t, name, errOut, "--config")
		}
	}
}
