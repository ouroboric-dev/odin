package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

// ygg init (native-linux-host, Y-T01): the first-run command. It asks for the work folder, shows the Podman socket
// it found and waits for a yes, and writes nothing before the operator has answered.

// initWorld is a fresh home: YGG_HOME of its own, and a fake podman first on PATH that prints sock for
// `podman info --format {{.Host.RemoteSocket.Path}}` (none when sock is "").
type initWorld struct{ home, work, sock, npmLog string }

func newInitWorld(t *testing.T, sock string) *initWorld {
	t.Helper()
	root := t.TempDir()
	w := &initWorld{home: filepath.Join(root, "home", ".ygg"), work: filepath.Join(root, "my work"), sock: sock}
	t.Setenv("YGG_HOME", w.home)
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n"
	if sock == "" {
		script += "exit 1\n"
	} else {
		script += "[ \"$1 $2 $3\" = 'info --format {{.Host.RemoteSocket.Path}}' ] || exit 97\necho '" + sock + "'\n"
	}
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// A fake npm: it logs its arguments and leaves the package.json of the version it was asked for, unless a file
	// named npm.fail is beside the log. The real npm is never run.
	w.npmLog = filepath.Join(root, "npm.log")
	npm := "#!/bin/sh\necho \"$*\" >>" + w.npmLog + "\n[ ! -e " + w.npmLog + ".fail ] || { echo 'npm: no network' >&2; exit 1; }\n" +
		"prefix=\"$3\"; ver=\"${4##*@}\"\nmkdir -p \"$prefix/node_modules/@devcontainers/cli\"\n" +
		"printf '{\"version\": \"%s\"}' \"$ver\" >\"$prefix/node_modules/@devcontainers/cli/package.json\"\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(npm), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return w
}

func (w *initWorld) npmCalls() []string {
	b, _ := os.ReadFile(w.npmLog)
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n") // one entry per call
}

func yggIn(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := MainWithInput(context.Background(), args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func (w *initWorld) config(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(w.home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// serial: sets YGG_HOME and PATH.
func TestInitAsksAndWritesAfterTheAnswers(t *testing.T) {
	w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	code, out, e := yggIn(t, w.work+"\ny\ny\n", "init")
	if code != ExitDone {
		t.Fatalf("init: exit %d, %s", code, e)
	}
	for _, want := range []string{"work folder", "unix:///run/user/1000/podman/podman.sock"} {
		if !strings.Contains(out, want) {
			t.Errorf("init printed no %q:\n%s", want, out)
		}
	}
	if got := w.config(t); got != "folder: "+w.work+"\n" {
		t.Errorf("config.yaml = %q", got)
	}
	fy, err := os.ReadFile(filepath.Join(w.work, "factory.yaml"))
	if err != nil || !strings.Contains(string(fy), "sandbox:\n  engine: unix:///run/user/1000/podman/podman.sock\n") {
		t.Errorf("factory.yaml = %q, %v", fy, err)
	}
	st, err := os.Stat(w.home)
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("the home folder: %v, %v; want mode 0700", st, err)
	}
}

// serial: sets YGG_HOME and PATH.
func TestInitWritesNothingWhenTheOperatorSaysNo(t *testing.T) {
	w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	code, _, _ := yggIn(t, w.work+"\ny\nn\n", "init")
	if code == ExitDone {
		t.Errorf("a no at the last question must not be exit 0")
	}
	for _, p := range []string{w.home, w.work} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s exists after a no", p)
		}
	}
}

// serial: sets YGG_HOME and PATH. No answers at all: the input ends, nothing is made.
func TestInitWritesNothingWhenTheInputEnds(t *testing.T) {
	w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	if code, _, _ := yggIn(t, "", "init"); code == ExitDone {
		t.Errorf("init with no input must not be exit 0")
	}
	if _, err := os.Stat(w.home); err == nil {
		t.Errorf("%s exists after no answers", w.home)
	}
}

// serial: sets YGG_HOME and PATH.
func TestInitAsksForTheSocketWhenPodmanNamesNone(t *testing.T) {
	w := newInitWorld(t, "")
	if code, _, e := yggIn(t, w.work+"\n/run/user/1000/podman/podman.sock\ny\n", "init"); code != ExitDone {
		t.Fatalf("init: exit %d, %s", code, e)
	}
	fy, _ := os.ReadFile(filepath.Join(w.work, "factory.yaml"))
	if !strings.Contains(string(fy), "engine: unix:///run/user/1000/podman/podman.sock") {
		t.Errorf("factory.yaml = %q", fy)
	}
	w2 := newInitWorld(t, "")
	if code, _, _ := yggIn(t, w2.work+"\n\n", "init"); code == ExitDone {
		t.Errorf("an empty socket answer must be refused")
	}
	if _, err := os.Stat(w2.home); err == nil {
		t.Errorf("nothing may be made after an empty socket answer")
	}
}

// serial: sets YGG_HOME and PATH. Both flags: nothing is asked.
func TestInitWithBothFlagsAsksNothing(t *testing.T) {
	w := newInitWorld(t, "")
	code, _, e := yggIn(t, "", "init", "--folder", w.work, "--engine", "unix:///run/user/1000/podman/podman.sock")
	if code != ExitDone {
		t.Fatalf("init: exit %d, %s", code, e)
	}
	if got := w.config(t); got != "folder: "+w.work+"\n" {
		t.Errorf("config.yaml = %q", got)
	}
}

// serial: sets YGG_HOME and PATH. --yes takes the socket podman found, with the folder given.
func TestInitYesTakesTheFoundSocket(t *testing.T) {
	w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	if code, _, e := yggIn(t, "", "init", "--folder", w.work, "--yes"); code != ExitDone {
		t.Fatalf("init --yes: exit %d, %s", code, e)
	}
	// --yes with no folder has nothing to answer for: refused.
	w2 := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	if code, _, _ := yggIn(t, "", "init", "--yes"); code != ExitRefused {
		t.Errorf("init --yes with no folder: want exit %d", ExitRefused)
	}
	if _, err := os.Stat(w2.home); err == nil {
		t.Errorf("nothing may be made")
	}
}

// serial: sets YGG_HOME, HOME, PATH and the working folder. A relative folder is taken from the working folder, a ~
// from the home folder, and config.yaml holds the absolute path.
func TestInitMakesAFolderAbsolute(t *testing.T) {
	for _, tc := range []struct{ name, flag, want string }{
		{"relative", "work/here", "cwd/work/here"},
		{"dot", "./work", "cwd/work"},
		{"tilde", "~/ygg-work", "home/ygg-work"},
		{"bare tilde", "~", "home"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
			base := t.TempDir()
			cwd, home := filepath.Join(base, "cwd"), filepath.Join(base, "home")
			for _, d := range []string{cwd, home} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(cwd)
			t.Setenv("HOME", home)
			want := filepath.Join(base, tc.want)
			code, _, e := yggIn(t, "", "init", "--folder", tc.flag, "--yes")
			if code != ExitDone {
				t.Fatalf("--folder %q: exit %d, %s", tc.flag, code, e)
			}
			got, err := workspace.ReadFolder(w.home)
			if err != nil || got != want {
				t.Errorf("--folder %q: config.yaml holds %q, %v; want %q", tc.flag, got, err, want)
			}
			if _, err := os.Stat(filepath.Join(want, "factory.yaml")); err != nil {
				t.Errorf("factory.yaml is not in %s: %v", want, err)
			}
		})
	}
}

// serial: the answer typed at the prompt is read the same way.
func TestInitAsksForAFolderAndTakesARelativeOne(t *testing.T) {
	w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	cwd := t.TempDir()
	t.Chdir(cwd)
	code, _, e := yggIn(t, "mywork\ny\n", "init", "--engine", "unix:///run/user/1000/podman/podman.sock")
	if code != ExitDone {
		t.Fatalf("exit %d, %s", code, e)
	}
	got, err := workspace.ReadFolder(w.home)
	want, _ := filepath.EvalSymlinks(cwd)
	if g, _ := filepath.EvalSymlinks(got); err != nil || g != filepath.Join(want, "mywork") {
		t.Errorf("config.yaml holds %q, %v; want %q", got, err, filepath.Join(cwd, "mywork"))
	}
}

// serial: sets YGG_HOME and PATH. A second run changes nothing, and says so. A folder that differs is refused, and
// neither file is ever overwritten.
func TestInitNeverOverwrites(t *testing.T) {
	w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	if code, _, e := yggIn(t, "", "init", "--folder", w.work, "--yes"); code != ExitDone {
		t.Fatalf("first init: exit %d, %s", code, e)
	}
	fyPath := filepath.Join(w.work, "factory.yaml")
	if err := os.WriteFile(fyPath, []byte("sandbox:\n  engine: unix:///mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := yggIn(t, "", "init", "--folder", w.work, "--yes")
	if code != ExitDone || !strings.Contains(out, "already") {
		t.Errorf("second init: exit %d, %q; want exit 0 and 'already'", code, out)
	}
	if b, _ := os.ReadFile(fyPath); string(b) != "sandbox:\n  engine: unix:///mine\n" {
		t.Errorf("factory.yaml was changed: %q", b)
	}
	other := filepath.Join(filepath.Dir(w.work), "other")
	code, _, e := yggIn(t, "", "init", "--folder", other, "--yes")
	if code != ExitRefused || !strings.Contains(e, "config.yaml") {
		t.Errorf("another folder: exit %d, %q; want a refusal that names config.yaml", code, e)
	}
	if got := w.config(t); got != "folder: "+w.work+"\n" {
		t.Errorf("config.yaml was changed: %q", got)
	}
}

// serial: sets YGG_HOME and PATH. A folder with a character that YAML needs quoted is written so that it reads back.
func TestInitQuotesAFolderThatNeedsIt(t *testing.T) {
	w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	work := filepath.Join(filepath.Dir(w.work), "a: b #c")
	if code, _, e := yggIn(t, "", "init", "--folder", work, "--yes"); code != ExitDone {
		t.Fatalf("init: exit %d, %s", code, e)
	}
	got, err := workspace.ReadFolder(w.home)
	if err != nil || got != work {
		t.Errorf("ReadFolder = %q, %v; want %q", got, err, work)
	}
}

// serial: sets YGG_HOME and PATH. Only the engine flag is given: the folder is asked, and the answers are confirmed.
func TestInitWithOnlyTheEngineFlagStillConfirms(t *testing.T) {
	w := newInitWorld(t, "")
	code, _, _ := yggIn(t, w.work+"\nn\n", "init", "--engine", "/run/user/1000/podman/podman.sock")
	if code == ExitDone {
		t.Errorf("a no at the confirmation must not be exit 0")
	}
	if _, err := os.Stat(w.home); err == nil {
		t.Errorf("nothing may be made after a no")
	}
}

// serial: sets YGG_HOME and PATH. The first run installs the pinned devcontainer CLI into <work folder>/dc.
func TestInitInstallsTheDevcontainerCLI(t *testing.T) {
	w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	code, out, e := yggIn(t, "", "init", "--folder", w.work, "--yes")
	if code != ExitDone {
		t.Fatalf("exit %d, %s", code, e)
	}
	dc := filepath.Join(w.work, "dc")
	if got := w.npmCalls(); len(got) != 1 || got[0] != "install --prefix "+dc+" @devcontainers/cli@0.89.0" {
		t.Errorf("npm was run as %q; want: install --prefix %s @devcontainers/cli@0.89.0", got, dc)
	}
	if !strings.Contains(out, "devcontainer CLI 0.89.0") {
		t.Errorf("output %q does not say the CLI was installed", out)
	}
}

// serial: sets YGG_HOME and PATH. A CLI of the pinned version is left alone, also on the second run; another version
// is installed over.
func TestInitLeavesThePinnedDevcontainerCLIAlone(t *testing.T) {
	w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	if code, _, e := yggIn(t, "", "init", "--folder", w.work, "--yes"); code != ExitDone {
		t.Fatalf("first: exit %d, %s", code, e)
	}
	before := len(w.npmCalls())
	code, out, _ := yggIn(t, "", "init")
	if code != ExitDone || len(w.npmCalls()) != before || !strings.Contains(out, "already in place") {
		t.Errorf("second run: exit %d, %d npm calls (was %d), %q; want exit 0, no npm, 'already in place'", code, len(w.npmCalls()), before, out)
	}
	pkg := filepath.Join(w.work, "dc", "node_modules", "@devcontainers", "cli", "package.json")
	if err := os.WriteFile(pkg, []byte(`{"version": "0.80.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, e := yggIn(t, "", "init"); code != ExitDone || len(w.npmCalls()) != before+1 {
		t.Errorf("an old CLI: exit %d, %d npm calls (want %d), %s", code, len(w.npmCalls()), before+1, e)
	}
}

// serial: sets YGG_HOME and PATH. A second run on a folder set up before this step existed installs the CLI.
func TestInitInstallsTheCLIOnAFolderThatHasNone(t *testing.T) {
	w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
	if err := os.MkdirAll(w.home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := workspace.WriteHostConfig(w.home, w.work); err != nil {
		t.Fatal(err)
	}
	if code, _, e := yggIn(t, "", "init"); code != ExitDone || len(w.npmCalls()) != 1 {
		t.Errorf("exit %d, npm %q, %s; want exit 0 and one install", code, w.npmCalls(), e)
	}
}

// serial: sets YGG_HOME and PATH. No npm, or an npm that fails: the config stays, exit 1, and the command is printed.
func TestInitSaysHowToInstallTheCLIByHand(t *testing.T) {
	for _, tc := range []string{"no npm", "failing npm"} {
		t.Run(tc, func(t *testing.T) {
			w := newInitWorld(t, "/run/user/1000/podman/podman.sock")
			if tc == "no npm" {
				if err := os.Remove(filepath.Join(filepath.Dir(w.npmLog), "bin", "npm")); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", filepath.Join(filepath.Dir(w.npmLog), "bin"))
			} else if err := os.WriteFile(w.npmLog+".fail", nil, 0o644); err != nil {
				t.Fatal(err)
			}
			code, out, e := yggIn(t, "", "init", "--folder", w.work, "--yes")
			want := shell.Line("npm", "install", "--prefix", filepath.Join(w.work, "dc"), "@devcontainers/cli@0.89.0")
			if code != ExitFailed || !strings.Contains(out+e, want) {
				t.Errorf("exit %d, out %q, err %q; want exit 1 naming: %s", code, out, e, want)
			}
			if got, err := workspace.ReadFolder(w.home); err != nil || got != w.work {
				t.Errorf("config.yaml was not kept: %q, %v", got, err)
			}
		})
	}
}
