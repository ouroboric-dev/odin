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
	"github.com/ouroboric-dev/odin/internal/programtest"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// removing is the command that a refusal gives a person, as it stands in what ygg printed.
var removing = regexp.MustCompile(`(?s)This removes them: (podman .*?); then run the same command again`)

// stopping is the command that a refusal gives a person to stop the containers of the run.
var stopping = regexp.MustCompile(`(?s)stop them first: (ygg run clean .*? --apply); then`)

// oddNames are names that a shell reads as they are only in the right quotes.
var oddNames = []string{`\`, `a\b`, `a\\b`, `a\\\b`, `end\`, `end\\`, `a\'b`, `a\\'b`, `a'\b`, `''`, `=ls`, `a\';>marker;'b`, `a\\';>marker;'b`, `a';>marker;'b`}

// typed gives command to each shell that is installed, whose only programs are stand-ins for podman and ygg, and returns
// the program and the arguments that it got.
func typed(t *testing.T, command string) []string {
	t.Helper()
	bin := t.TempDir()
	for _, program := range []string{"podman", "ygg"} {
		programtest.Write(t, filepath.Join(bin, program), "#!/bin/sh\nprintf '%s\\0' "+program+" \"$@\" >> \"$GOT\"\n")
	}
	var first []string
	for _, shell := range [][]string{{"sh"}, {"zsh", "-f"}, {"fish", "--no-config"}} {
		path, err := exec.LookPath(shell[0])
		if err != nil {
			t.Logf("%s is not installed, so nothing is typed into it", shell[0])
			continue
		}
		here, got := t.TempDir(), filepath.Join(t.TempDir(), "args")
		cmd := exec.Command(path, append(shell[1:], "-c", command)...)
		cmd.Dir, cmd.Env = here, []string{"PATH=" + bin, "GOT=" + got, "HOME=" + t.TempDir(), "LANG=C.UTF-8"}
		if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
			t.Errorf("%s on %s: %v, %s", shell[0], command, err, out)
		}
		if made, err := os.ReadDir(here); err != nil || len(made) > 0 {
			t.Errorf("%s did more than %s says: %v, %v", shell[0], command, made, err)
		}
		b, _ := os.ReadFile(got) // none when nothing was started
		args := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
		if first == nil {
			first = args
		} else if !slices.Equal(args, first) {
			t.Errorf("%s reads %s as %q, and sh as %q", shell[0], command, args, first)
		}
	}
	return first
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
	want := []string{"podman", "unshare", "rm", "-rf"}
	names := append([]string{`a b`, `a"b`, `a$HOME`, `a'b`, `a;b`, "a`b`", `é*`}, oddNames...)
	if len(names) > 20 {
		names = names[len(names)-20:] // a refusal names no more
	}
	for _, name := range names {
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
		if len(got) > 4 {
			slices.Sort(got[4:])
		}
		slices.Sort(want[4:])
		if !slices.Equal(got, want) {
			t.Errorf("%v: podman got %q, want %q", args, got, want)
		}
	}
}

// The command that stops the containers holds the paths of the project and of the config as they are.
// serial: uses a helper that changes the process environment or a package variable.
func TestTheCommandThatStopsHoldsItsPathsAsTheyAre(t *testing.T) {
	log := stubEngine(t)
	w := newRmWorld(t)
	_, plain := project(t, "script.yaml", "")
	b, err := os.ReadFile(withSandbox(t, plain))
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range oddNames {
		id := fmt.Sprintf("202612%02d-090000-a1b2c3", i+1)
		config, project := filepath.Join(t.TempDir(), name, "factory.yaml"), rmProject(t, name)
		rmWrite(t, config, string(b))
		dir := w.add(t, project, rmRun{id: id, ws: "es", config: strings.ReplaceAll(config, `\`, `\\`)})
		full(t, filepath.Join(dir, "outputs", "data"))
		stubSays(t, log, "left", leftoverJSON(id, "repos/app", "ygg-p1"))
		_, out, errOut := ygg(t, "run", "rm", id, "--dry-run", "--config", config)
		m := stopping.FindStringSubmatch(out + errOut)
		if m == nil {
			t.Errorf("%s: no command:\n%s%s", name, out, errOut)
			continue
		}
		if got, want := typed(t, m[1]), []string{"ygg", "run", "clean", "--project", project, "--config", config, "--apply"}; !slices.Equal(got, want) {
			t.Errorf("%s: ygg got %q, want %q", name, got, want)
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
	lacks(t, "a gateway is there", text, "podman unshare", "remove it with podman")

	// The last look is made with the run's lock held, and sees the same.
	release, err := lock.Take(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := loadFactory(config)
	if err != nil {
		t.Fatal(err)
	}
	left, err := (&command{ctx: context.Background()}).containersOf(project, f, func(id string) bool { return id == rmA }, func(string) bool { return false })
	release()
	if err != nil || len(left) != 1 || !strings.Contains(left[0], name) {
		t.Errorf("with the lock held: %q, %v", left, err)
	}
	// The label says whose a container is, whatever its name.
	stubSays(t, log, "gateways", gatewayJSON([3]string{"another-name", rmA, "running"}))
	text = ask()
	wants(t, "a gateway of another name is there", text, stuck, "another-name", "ygg run clean leaves it", "remove it with podman")
	lacks(t, "a gateway of another name is there", text, "podman unshare")
	stubSays(t, log, "gateways", "[]")

	stubSays(t, log, "graders", graderJSON(rmA))
	text = ask()
	wants(t, "a grader is there", text, stuck, "d2d2d2", "a grader", stop)
	lacks(t, "a grader is there", text, "podman unshare")
	stubSays(t, log, "graders", graderJSON(rmB))
	wants(t, "a grader of another run is there", ask(), "podman unshare rm -rf")
	stubSays(t, log, "graders", "[]")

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
		if asked := strings.Contains(out, "on the engine "+shell.Line(f.Sandbox.Engine)+" of "+config); asked != c.ok {
			t.Errorf("%s: the engine of the config is named: %v, want %v:\n%s%s", name, asked, c.ok, out, errOut)
		}
		if !c.ok {
			wants(t, name, errOut, "--config")
		}
	}
}

// A clone goes with every run that was in it: a container of a run whose folder is nowhere that ygg knows may be one of them.
// serial: uses a helper that changes the process environment or a package variable.
func TestNoCommandForACloneWhileAContainerIsOfNoKnownRun(t *testing.T) {
	log := stubEngine(t)
	w := newRmWorld(t)
	_, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	project := rmClone(t, "")
	stuck := filepath.Join(w.add(t, project, rmRun{id: rmA, ws: "es", config: config, disposable: true}), "outputs", "data")
	full(t, stuck)
	w.add(t, rmProject(t, "studio"), rmRun{id: rmB, ws: "es", config: config})
	ask := func(level string) string {
		_, out, errOut := ygg(t, "run", "rm", rmA, "--dry-run", "--discard-unpushed", "--level", level)
		return out + errOut
	}
	stubSays(t, log, "left", leftoverJSON(rmB, "repos/app", "ygg-p1"))
	wants(t, "a container of a run elsewhere", ask("clone"), stuck, "podman unshare rm -rf")
	stubSays(t, log, "left", leftoverJSON(rmC, "repos/app", "ygg-p1"))
	wants(t, "level run", ask("run"), stuck, "podman unshare rm -rf")
	text := ask("clone")
	wants(t, "a container of no known run", text, stuck, "c1c1c1", rmC)
	lacks(t, "a container of no known run", text, "podman unshare")
}
