package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/backlog"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
)

// refusedConfig is body, a factory.yaml, with a credential whose command would leave a marker, written into a folder
// that holds .git. It returns the config, the line that refuses it and the marker.
func refusedConfig(t *testing.T, body string) (config, line, marker string) {
	t.Helper()
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	marker = filepath.Join(t.TempDir(), "ran")
	command := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(command, []byte("#!/bin/sh\necho ran > "+marker+"\necho made-up\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	config = filepath.Join(repo, "factory.yaml")
	body = "endpoints:\n  claude:\n    credential:\n      command: [" + command + "]\n" + body
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return config, config + ": endpoints or a credential's command may only be named in a config outside every repository: move the file out of the repository, and name it with --config", marker
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// wantRefusal asserts the refusal's code and line, and that the credential's command has not run.
func wantRefusal(t *testing.T, code int, output, line, marker string) {
	t.Helper()
	if code != ExitRefused || !strings.Contains(output, line) {
		t.Errorf("exit %d, %q; want %d and %q", code, output, ExitRefused, line)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the credential's command ran")
	}
}

func TestACredentialCommandInsideARepositoryIsRefused(t *testing.T) {
	t.Parallel()

	t.Run("run", func(t *testing.T) {
		t.Parallel()
		dir, plain := project(t, "script.yaml", "")
		config, line, marker := refusedConfig(t, read(t, plain))
		// --set reads the config before the run does: that reading refuses it too.
		for _, extra := range [][]string{nil, {"--set", "a=b"}} {
			code, out, errOut := ygg(t, append([]string{"run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)}, extra...)...)
			wantRefusal(t, code, out+errOut, line, marker)
		}
		if _, err := os.Stat(filepath.Join(dir, ".factory", "runs")); err == nil {
			t.Error("a refused run made a run folder")
		}
	})

	t.Run("doctor", func(t *testing.T) {
		t.Parallel()
		dir, plain := project(t, "script.yaml", "")
		config, line, marker := refusedConfig(t, read(t, plain))
		code, out, errOut := ygg(t, "doctor", "--project", dir, "--config", config)
		wantRefusal(t, code, out+errOut, line, marker)
	})

	t.Run("backlog list", func(t *testing.T) {
		t.Parallel()
		project, plain, adir := backlogSetup(t, map[string]string{"describe": describeGithub})
		config, line, marker := refusedConfig(t, read(t, plain))
		code, out, errOut := ygg(t, "backlog", "list", "--project", project, "--config", config)
		wantRefusal(t, code, out+errOut, line, marker)
		if got := requests(t, adir); len(got) != 0 {
			t.Errorf("the tracker was asked: %v", got)
		}
	})

	t.Run("graph", func(t *testing.T) {
		t.Parallel()
		_, plain := project(t, "script.yaml", "")
		config, line, marker := refusedConfig(t, read(t, plain))
		// The project has no runs and the config no graphs, so a graph that took the config would refuse, not serve.
		code, out, errOut := ygg(t, "graph", "--project", t.TempDir(), "--config", config)
		wantRefusal(t, code, out+errOut, line, marker)
	})

	// The config lies outside every repository, and the path to it goes through a link inside one.
	t.Run("through a link in a repository", func(t *testing.T) {
		t.Parallel()
		_, plain := project(t, "script.yaml", "")
		inRepo, _, marker := refusedConfig(t, read(t, plain))
		out := filepath.Join(t.TempDir(), "factory.yaml")
		if err := os.Rename(inRepo, out); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(out, inRepo); err != nil {
			t.Fatal(err)
		}
		code, stdout, errOut := ygg(t, "graph", "--project", t.TempDir(), "--config", inRepo)
		wantRefusal(t, code, stdout+errOut, inRepo+": endpoints or a credential's command may only be named in a config outside every repository: move the file out of the repository, and name it with --config", marker)
	})

	t.Run("a run's own config", func(t *testing.T) {
		t.Parallel()
		_, plain := project(t, "script.yaml", "")
		config, line, marker := refusedConfig(t, read(t, plain))
		c := &command{ctx: context.Background()}
		if got := capsLine(&run.State{ConfigPath: config}); got != "" {
			t.Errorf("capsLine of a refused config = %q", got)
		}
		_, err := c.enginePaths(config, nil)
		if err == nil || err.Error() != line {
			t.Errorf("enginePaths = %v, want %q", err, line)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Error("the credential's command ran")
		}
	})
}

// A doctor of the host alone reads the config without loading it, and refuses it all the same: the config it is
// given, and the work folder's.
// serial: it sets the process environment
func TestDoctorOfTheHostRefusesACredentialCommandInsideARepository(t *testing.T) {
	config, line, marker := refusedConfig(t, "roles:\n  planner: { agent: scripted, model: none, options: { script: s.yaml } }\n"+
		"budget:\n  per_run: { tokens: 1, turns: 1 }\n  per_day: { tokens: 1, turns: 1 }\n")
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("folder: "+filepath.Dir(config)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YGG_HOME", home)
	for _, args := range [][]string{{"doctor", "--host"}, {"doctor", "--gpu", "--config", config}, {"doctor", "--models"}} {
		code, out, errOut := ygg(t, args...)
		wantRefusal(t, code, out+errOut, line, marker)
	}
}

// Endpoints that name no command are refused there too: the work folder's config, which a run finds with no --config,
// and one that --config names.
// serial: it sets the process environment
func TestEndpointsInsideARepositoryAreRefused(t *testing.T) {
	dir, plain := project(t, "script.yaml", "")
	config, line, marker := refusedConfig(t, "")
	if err := os.WriteFile(config, []byte("endpoints: { claude: {} }\n"+strings.Replace(read(t, plain), claudeEndpoint, "", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	graph, err := filepath.Abs(toyRealm(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("folder: "+filepath.Dir(config)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YGG_HOME", home)
	for _, args := range [][]string{
		{"run", "--disposable-clone", "--project", dir, "--graph", graph},
		{"run", "--disposable-clone", "--project", dir, "--graph", graph, "--config", config},
		{"doctor", "--host"},
		{"doctor", "--project", dir, "--config", config},
	} {
		code, out, errOut := ygg(t, args...)
		wantRefusal(t, code, out+errOut, line, marker)
	}
	if _, err := os.Stat(filepath.Join(dir, ".factory", "runs")); err == nil {
		t.Error("a refused run made a run folder")
	}
}

// pipe is a path to a pipe that holds text, as --config <(...) gives one. It can be read once.
func pipe(t *testing.T, text string) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Skipf("no pipe: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if _, err := w.WriteString(text); err != nil { // far less than a pipe holds
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/proc/self/fd/%d", r.Fd())
	if _, err := os.Stat(path); err != nil {
		t.Skipf("this platform names no open file under /proc/self/fd: %v", err)
	}
	return path
}

// Doctor reads a config once, so a config on a pipe gives the report the same config gives in a file.
func TestDoctorOfAConfigOnAPipe(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")

	t.Run("no command", func(t *testing.T) {
		t.Parallel()
		wantCode, want, _ := ygg(t, "doctor", "--project", dir, "--config", config)
		path := pipe(t, read(t, config))
		code, out, errOut := ygg(t, "doctor", "--project", dir, "--config", path)
		if got := strings.ReplaceAll(out, path, config); code != wantCode || got != want {
			t.Errorf("doctor of a pipe: exit %d (%s)\n%s\nwant exit %d\n%s", code, errOut, got, wantCode, want)
		}
	})

	t.Run("a command", func(t *testing.T) {
		t.Parallel()
		refusedCopy, _, marker := refusedConfig(t, read(t, config))
		path := pipe(t, read(t, refusedCopy))
		code, out, errOut := ygg(t, "doctor", "--project", dir, "--config", path)
		wantRefusal(t, code, out+errOut, path+": endpoints or a credential's command may only be named in a config file whose place can be checked", marker)
	})
}

// The sections of the host read the config too, and share the one reading with each other and the project section.
// serial: it sets the process environment
func TestDoctorOfTheHostReadsAConfigOnAPipeOnce(t *testing.T) {
	g := newGPUFixture(t)
	dir, _ := project(t, "script.yaml", "")
	doctor := func(config string) (int, string) {
		g.out.Reset()
		code := g.cmd.doctor([]string{"--host", "--gpu", "--models", "--project", dir, "--config", config})
		return code, g.out.String()
	}
	wantCode, want := doctor(g.config)
	path := pipe(t, read(t, g.config))
	code, out := doctor(path)
	if got := strings.ReplaceAll(out, path, g.config); code != wantCode || got != want {
		t.Errorf("doctor of a pipe: exit %d\n%s\nwant exit %d\n%s", code, got, wantCode, want)
	}
}

// engineWithImages puts first on PATH a client of an engine that has every image and does nothing else: a run with a
// gateway is refused before its credential's command when the engine cannot say that the gateway's image is there.
func engineWithImages(t *testing.T) { t.Helper(); engineOfImages(t, 0) }

// engineWithoutImages is engineWithImages for an engine that has no image.
func engineWithoutImages(t *testing.T) { t.Helper(); engineOfImages(t, 1) }

func engineOfImages(t *testing.T, exists int) {
	t.Helper()
	bin := t.TempDir()
	podman := "#!/bin/sh\n[ \"$1 $2\" = \"image exists\" ] && exit " + strconv.Itoa(exists) + "\necho 'the made-up engine does nothing else' >&2\nexit 125\n"
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte(podman), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// sandboxToy is the toy graph with no acceptance check, so that a config with a sandbox section takes it.
func sandboxToy(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("../../testdata/toy-sandbox")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// credentialCommand runs one ygg command with a made-up environment and no terminal, and returns its code and output.
func credentialCommand(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	c := &command{ctx: context.Background(), in: strings.NewReader(""), out: &out, err: &out,
		environ: func() []string { return []string{"PATH=/usr/bin:/bin"} }}
	defer c.closeCredentials()
	code := c.runGroup(withSeen(args))
	return code, out.String()
}

// serial: puts a stand-in for the engine's client on PATH.
func TestARunCommandAsksTheHolderOfItsConfig(t *testing.T) {
	engineWithImages(t)
	dir, config := project(t, "script.yaml", "")
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", sandboxToy(t))
	if code != ExitStopped {
		t.Fatalf("run: exit %d\n%s%s", code, out, errOut)
	}
	id := runID(t, dir)
	// The config now gives the implementer, whose step is left, a real agent, whose credential's command fails.
	tool := filepath.Join(t.TempDir(), "secret-tool.sh")
	if err := os.WriteFile(tool, []byte("echo unlock-the-tool >&2\nexit 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := read(t, config)
	implementer := regexp.MustCompile(`(?m)^  implementer:.*$`)
	if !implementer.MatchString(body) {
		t.Fatalf("the config holds no implementer line:\n%s", body)
	}
	body = implementer.ReplaceAllString(body, "  implementer: { agent: claude-code, model: sonnet }") +
		"sandbox:\n  engine: unix:///nonexistent/podman.sock\nendpoints:\n  claude:\n    credential:\n      command: [sh, " + tool + "]\n"
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	want := "endpoints.claude.credential: the command sh failed: exit status 1; with no terminal, unlock the secret tool first"
	for name, args := range map[string][]string{
		"resume":  {"resume", id, "--project", dir},
		"approve": {"approve", id, "design-gate", "--project", dir},
		"reject":  {"reject", id, "design-gate", "--reason", "made-up", "--project", dir},
		"start":   {"start", "--disposable-clone", "--project", dir, "--config", config, "--graph", sandboxToy(t)},
	} {
		code, out := credentialCommand(t, args...)
		// The command's standard error is ygg's: the holder is the one this command made.
		if code != ExitRefused || !strings.Contains(out, want) || !strings.Contains(out, "unlock-the-tool") {
			t.Errorf("%s: exit %d, %q; want %d, the command's standard error and %q", name, code, out, ExitRefused, want)
		}
	}
}

// A signal ends ygg's context: the credential's command that still runs must end with ygg.
//
// serial: puts a stand-in for the engine's client on PATH.
func TestNoCredentialCommandOutlivesYgg(t *testing.T) {
	engineWithImages(t)
	dir, config := project(t, "script.yaml", "")
	marks := t.TempDir()
	self, started, tool := filepath.Join(marks, "self"), filepath.Join(marks, "started"), filepath.Join(marks, "secret-tool.sh")
	if err := os.WriteFile(tool, []byte("echo $$ > "+self+"\n: > "+started+"\nsleep 30\necho made-up\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	planner := regexp.MustCompile(`(?m)^  planner:.*$`)
	body := planner.ReplaceAllString(read(t, config), "  planner: { agent: claude-code, model: sonnet }") +
		"sandbox:\n  engine: unix:///nonexistent/podman.sock\nendpoints:\n  claude:\n    credential:\n      command: [sh, " + tool + "]\n"
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	var out bytes.Buffer
	go func() {
		done <- MainWithInput(ctx, []string{"run", "--disposable-clone", "--project", dir, "--config", config, "--graph", sandboxToy(t)}, strings.NewReader(""), &out, &out)
	}()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal("the credential's command never started")
		}
	}
	cancel()
	if code := <-done; code != ExitRefused {
		t.Errorf("exit %d\n%s", code, out.String())
	}
	pid, err := strconv.Atoi(strings.TrimSpace(read(t, self)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); err == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Errorf("the credential's command (%d) outlives ygg", pid)
	}
}

// The holder's refusal of a config that comes too late is not dropped on the way to the command.
func TestHolderForReturnsTheRefusalOfALateConfig(t *testing.T) {
	t.Parallel()
	write := func(body string) string {
		path := filepath.Join(t.TempDir(), "factory.yaml")
		if err := os.WriteFile(path, []byte(body+backlogRoles), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := write("endpoints:\n  claude:\n    credential:\n      command: [echo, made-up-claude]\n")
	late := write("trackers:\n  - project: acme/shop\n    kind: command\n    command: adapter\n    scope: acme/shop\n    token_env: LATE_TOKEN\n")
	c := &command{ctx: context.Background(), err: &bytes.Buffer{},
		environ: func() []string { return []string{"PATH=" + os.Getenv("PATH"), "LATE_TOKEN=made-up-late"} }}
	defer c.closeCredentials()
	h, err := c.holderFor(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Get(c.ctx, schema.EndpointClaude); err != nil {
		t.Fatal(err)
	}
	if _, err := c.holderFor(late); !errors.Is(err, credentials.ErrAddedLate) {
		t.Errorf("holderFor() = %v, want ErrAddedLate", err)
	}
	if _, _, err := c.trackerToken(late)(c.ctx, schema.FactoryTracker{Project: "acme/shop", TokenEnv: "LATE_TOKEN"}); !errors.Is(err, credentials.ErrAddedLate) {
		t.Errorf("trackerToken() = %v, want ErrAddedLate", err)
	}
}

// startedWith is a command of an environment made up for the test, which records what it takes out instead of taking
// it out of the test process.
func startedWith(t *testing.T, environ ...string) (*command, *[]string) {
	t.Helper()
	current := slices.Clone(environ)
	var out []string
	c := &command{ctx: context.Background(), in: strings.NewReader(""), err: &bytes.Buffer{},
		environ: func() []string { return slices.Clone(current) }}
	t.Cleanup(c.closeCredentials)
	err := c.takeCredentials(func(name string) error {
		out = append(out, name)
		current = slices.DeleteFunc(current, func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, &out
}

// What ygg was started with is kept for what reads a credential, after the variables have left the process: by the
// command itself, by one that runs inside it, and by what the dashboard and the graph editor give a ygg they start.
func TestTheEnvironmentOfTheStartServesEveryReaderOfACredential(t *testing.T) {
	t.Parallel()
	environ := []string{"PATH=/usr/bin:/bin", "CLAUDE_CODE_OAUTH_TOKEN=made-up-claude", "OPENROUTER_API_KEY=made-up-openrouter"}
	c, out := startedWith(t, environ...)
	if want := []string{"CLAUDE_CODE_OAUTH_TOKEN", "OPENROUTER_API_KEY", "YGG_TRACKER_TOKEN"}; !slices.Equal(*out, want) {
		t.Errorf("taken out: %q, want %q", *out, want)
	}
	if got := c.sub(c.ctx, &bytes.Buffer{}).env(); !slices.Equal(got, environ) {
		t.Errorf("a command inside has %q, want %q", got, environ)
	}
	if got := c.dashboardOptions(t.TempDir(), "").Credentials.Environ(); !slices.Equal(got, environ) {
		t.Errorf("the dashboard's starter gets %q, want %q", got, environ)
	}

	c, _ = startedWith(t, environ...)
	config := filepath.Join(t.TempDir(), "factory.yaml")
	if err := os.WriteFile(config, []byte(backlogRoles), 0o600); err != nil {
		t.Fatal(err)
	}
	options, err := c.graphOptions(&schema.Factory{}, config, "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := options.Credentials.Environ(); !slices.Equal(got, environ) {
		t.Errorf("the graph editor's starter gets %q, want %q", got, environ)
	}
}

// commandStartedWith runs one ygg run command of a process started with the made-up environment environ.
func commandStartedWith(t *testing.T, environ []string, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	c := &command{ctx: context.Background(), in: strings.NewReader(""), out: &out, err: &out,
		environ: func() []string { return append([]string{"PATH=/usr/bin:/bin"}, environ...) }}
	defer c.closeCredentials()
	code := c.runGroup(withSeen(args))
	return code, out.String()
}

const (
	madeUpClaude = "CLAUDE_CODE_OAUTH_TOKEN=made-up-claude"
	noClaude     = "endpoints.claude.credential: CLAUDE_CODE_OAUTH_TOKEN is not set: name a command under endpoints.claude.credential, or set the variable"
)

// claudeEndpoint serves the sessions of claude-code, with the credential in its usual variable.
const claudeEndpoint = "endpoints:\n  claude: {}\n"

// claudeRole writes the config at path again with role on claude-code, which runs only in a sandbox: its engine is one
// that is not there, so no session of any role can start.
func claudeRole(t *testing.T, path, role string) {
	t.Helper()
	line := regexp.MustCompile(`(?m)^  ` + role + `:.*$`)
	body := read(t, path)
	if !line.MatchString(body) {
		t.Fatalf("the config holds no %s line:\n%s", role, body)
	}
	body = line.ReplaceAllString(body, "  "+role+": { agent: claude-code, model: sonnet }") +
		"sandbox:\n  engine: unix:///nonexistent/podman.sock\n" + claudeEndpoint
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// runFolder is every file of a run's folder with its bytes: a refused command leaves each as it was.
func runFolder(t *testing.T, runDir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(runDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(path)
		files[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// serial: puts a stand-in for the engine's client on PATH.
func TestRunRefusesAtTheStartWithNoSource(t *testing.T) {
	engineWithImages(t)

	t.Run("a role's credential", func(t *testing.T) {
		dir, config := project(t, "script.yaml", "")
		claudeRole(t, config, "implementer") // the planner's sessions come first, and none of them starts
		code, out := commandStartedWith(t, nil, "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", sandboxToy(t))
		if code != ExitRefused || !strings.Contains(out, noClaude) || strings.Contains(out, "started in") {
			t.Errorf("run: exit %d, %q; want %d and %q", code, out, ExitRefused, noClaude)
		}
		if entries, _ := os.ReadDir(filepath.Join(dir, ".factory", "runs")); len(entries) != 0 {
			t.Errorf("a refused run made a run folder: %v", entries)
		}
	})

	// A run with no item never asks the tracker, so its token is no need of the run.
	t.Run("a run with no item and the tracker's variable not set", func(t *testing.T) {
		dir, config := itemProject(t, map[string]string{"describe": describeGithub})
		code, out := commandStartedWith(t, nil, "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", sandboxToy(t))
		if code != ExitStopped {
			t.Errorf("run: exit %d, %q; want %d", code, out, ExitStopped)
		}
		id := runID(t, dir)
		if code, out := commandStartedWith(t, nil, "resume", id, "--project", dir); code != ExitStopped {
			t.Errorf("resume: exit %d, %q; want %d", code, out, ExitStopped)
		}
	})
}

// itemRunAtAGate is a run of a tracker item that waits at design-gate, started while the tracker took no update, so
// that one is kept. It returns the project, the config, the adapter's folder and the run's id.
func itemRunAtAGate(t *testing.T) (dir, config, adir, id string) {
	t.Helper()
	dir, config = itemProject(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateDown})
	adir = adirOf(t, config)
	if code, out, errOut := runItem(t, "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", sandboxToy(t), "--item", "B-7"); code != ExitStopped {
		t.Fatalf("run: exit %d\n%s%s", code, out, errOut)
	}
	id = runID(t, dir)
	if _, _, kept := readPendingFile(t, dir, id); !kept {
		t.Fatal("no update is kept")
	}
	setUpdate(t, adir, updateAns)
	return dir, config, adir, id
}

const madeUpTracker = "MY_TOKEN=fake-token-123"

// A refused command sends no kept tracker update and writes nothing; with the source, the same command sends it.
//
// serial: puts a stand-in for the engine's client on PATH.
func TestARefusalForNoSourceSendsNoKeptUpdate(t *testing.T) {
	engineWithImages(t)
	for name, command := range map[string][]string{
		"resume":  {"resume"},
		"approve": {"approve", "design-gate"},
		"reject":  {"reject", "design-gate", "--reason", "made-up"},
		"retry":   {"retry", "no-such-task"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, config, adir, id := itemRunAtAGate(t)
			claudeRole(t, config, "implementer")
			args := append([]string{command[0], id}, append(command[1:], "--project", dir)...)
			before, asked := runFolder(t, run.Dir(dir, id)), len(requests(t, adir))
			code, out := commandStartedWith(t, []string{madeUpTracker}, args...)
			if code != ExitRefused || !strings.Contains(out, noClaude) {
				t.Errorf("with no source: exit %d, %q; want %d and %q", code, out, ExitRefused, noClaude)
			}
			if n := len(requests(t, adir)); n != asked {
				t.Errorf("the refused command made %d adapter calls", n-asked)
			}
			if after := runFolder(t, run.Dir(dir, id)); !maps.Equal(before, after) {
				t.Error("the refused command changed the run's folder")
			}
			_, out = commandStartedWith(t, []string{madeUpTracker, madeUpClaude}, args...)
			if strings.Contains(out, noClaude) {
				t.Errorf("with a source: %q", out)
			}
			if reqs := requests(t, adir); len(reqs) <= asked || reqs[asked].Op != gungnir.TrackerOpUpdate {
				t.Errorf("the kept update is not sent: %+v", reqs[asked:])
			}
			if _, _, kept := readPendingFile(t, dir, id); kept {
				t.Error("the update is still kept")
			}
		})
	}
}

// The token of an item run's tracker is asked for at the start of a resume, whether a variable or a command gives it.
func TestAnItemRunAsksForItsTrackersToken(t *testing.T) {
	t.Parallel()
	// refused resumes the run and wants want, nothing sent and nothing written.
	refused := func(t *testing.T, dir, adir, id, want string) {
		t.Helper()
		before, asked := runFolder(t, run.Dir(dir, id)), len(requests(t, adir))
		code, out := commandStartedWith(t, nil, "resume", id, "--project", dir)
		if code != ExitRefused || !strings.Contains(out, want) {
			t.Errorf("resume: exit %d, %q; want %d and %q", code, out, ExitRefused, want)
		}
		if n := len(requests(t, adir)); n != asked || !maps.Equal(before, runFolder(t, run.Dir(dir, id))) {
			t.Errorf("the refused resume made %d adapter calls, or changed the run's folder", n-asked)
		}
	}

	t.Run("token_env", func(t *testing.T) {
		t.Parallel()
		dir, config, adir, id := itemRunAtAGate(t)
		key := "trackers." + backlog.MatchKey(context.Background(), dir) + ".token"
		want := key + ": MY_TOKEN is not set: name a command under " + key + ", or set the variable"
		refused(t, dir, adir, id, want)
		// With no update kept, the check of the open is the one that refuses.
		if err := os.Remove(filepath.Join(run.Dir(dir, id), pendingFile)); err != nil {
			t.Fatal(err)
		}
		refused(t, dir, adir, id, want)
		if code, out := commandStartedWith(t, []string{madeUpTracker}, "resume", id, "--project", dir); code != ExitStopped {
			t.Errorf("resume with %s: exit %d, %q", config, code, out)
		}
	})

	t.Run("token.command", func(t *testing.T) {
		t.Parallel()
		dir, config, adir, id := itemRunAtAGate(t)
		marks := t.TempDir()
		tool, runs := filepath.Join(marks, "secret-tool.sh"), filepath.Join(marks, "runs")
		write := func(body string) {
			t.Helper()
			if err := os.WriteFile(tool, []byte("echo run >> "+runs+"\n"+body+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		body := strings.Replace(read(t, config), "token_env: MY_TOKEN", "token: { command: [sh, "+tool+"] }", 1)
		if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		write("exit 1")
		refused(t, dir, adir, id, "trackers."+backlog.MatchKey(context.Background(), dir)+".token: the command sh failed: exit status 1")
		write("echo made-up-token")
		if err := os.Remove(runs); err != nil {
			t.Fatal(err)
		}
		if code, out := commandStartedWith(t, nil, "resume", id, "--project", dir); code != ExitStopped {
			t.Errorf("resume: exit %d, %q", code, out)
		}
		if got := read(t, runs); got != "run\n" {
			t.Errorf("the tracker's command ran: %q, want once", got)
		}
	})
}

// Each command that takes a run up again, with a step left that needs a source, refuses with none and records nothing. With one, the same command is
// taken: it records what it was given, and only then does the run fail, at the engine that is not there.
//
// serial: puts a stand-in for the engine's client on PATH.
func TestApproveRefusedForNoSourceIsNotRecorded(t *testing.T) {
	engineWithImages(t)
	stopped := func(t *testing.T) (dir, config, id string) {
		t.Helper()
		dir, config = project(t, "script.yaml", "")
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", sandboxToy(t)); code != ExitStopped {
			t.Fatalf("run: exit %d\n%s%s", code, out, errOut)
		}
		claudeRole(t, config, "implementer")
		return dir, config, runID(t, dir)
	}
	refusedThenTaken := func(t *testing.T, dir, id, event string, args ...string) {
		t.Helper()
		args = append(args, "--project", dir)
		before := runFolder(t, run.Dir(dir, id))
		code, out := commandStartedWith(t, nil, args...)
		if code != ExitRefused || !strings.Contains(out, noClaude) {
			t.Fatalf("%s with no source: exit %d, %q; want %d and %q", args[0], code, out, ExitRefused, noClaude)
		}
		if after := runFolder(t, run.Dir(dir, id)); !maps.Equal(before, after) {
			t.Errorf("the refused %s changed the run's folder", args[0])
		}
		code, out = commandStartedWith(t, []string{madeUpClaude}, args...)
		if code == ExitRefused || strings.Contains(out, noClaude) {
			t.Fatalf("%s with a source: exit %d, %q; want it taken", args[0], code, out)
		}
		ledger := read(t, filepath.Join(run.Dir(dir, id), "ledger.jsonl"))
		if event != "" && !strings.Contains(ledger, `"event":"`+event+`"`) {
			t.Errorf("%s with a source: the ledger lacks %s:\n%s", args[0], event, ledger)
		}
	}

	t.Run("approve", func(t *testing.T) {
		dir, _, id := stopped(t)
		refusedThenTaken(t, dir, id, "gate_approved", "approve", id, "design-gate")
	})
	t.Run("reject", func(t *testing.T) {
		dir, _, id := stopped(t)
		refusedThenTaken(t, dir, id, "gate_rejected", "reject", id, "design-gate", "--reason", "made-up")
	})
	t.Run("resume", func(t *testing.T) {
		dir, _, id := stopped(t)
		refusedThenTaken(t, dir, id, "", "resume", id)
	})
	t.Run("retry", func(t *testing.T) {
		dir, cfg, store, brief := givenUpProject(t)
		// The realms as a config with a sandbox takes them: each names a stack, and no node runs an acceptance check.
		for _, realm := range []string{"midgard-toy", "helheim-toy"} {
			pack := filepath.Join(store, realm, "pack.yaml")
			stack := "sandbox:\n  stack: docker.io/library/golang:1.26@sha256:" + strings.Repeat("0", 64) + "\n  egress: []\n"
			if err := os.WriteFile(pack, []byte(read(t, pack)+stack), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		graph := filepath.Join(store, "midgard-toy", "graph.yaml")
		if err := os.WriteFile(graph, []byte(strings.Replace(read(t, graph), "acceptance: [accept], ", "", 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", cfg, "--graph", "midgard-toy", "--brief", brief); code != ExitBlocked {
			t.Fatalf("run: exit %d\n%s%s", code, out, errOut)
		}
		id := runID(t, dir)
		claudeRole(t, cfg, "implementer")
		refusedThenTaken(t, dir, id, "task_retried", "retry", id, "gallery-T002")
	})
}

// ygg run --item is under the order of every other run: every variable is looked at before a command runs and before
// the tracker is asked for the item.
//
// serial: puts a stand-in for the engine's client on PATH.
func TestRunOfAnItemLooksAtEveryVariableFirst(t *testing.T) {
	engineWithImages(t)
	answers := map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateAns}
	// byCommand has the tracker's token of config come from a command, which leaves a line in the file it returns.
	byCommand := func(t *testing.T, config string) string {
		t.Helper()
		marks := t.TempDir()
		tool, runs := filepath.Join(marks, "secret-tool.sh"), filepath.Join(marks, "runs")
		if err := os.WriteFile(tool, []byte("echo run >> "+runs+"\necho made-up-token\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		body := strings.Replace(read(t, config), "token_env: MY_TOKEN", "token: { command: [sh, "+tool+"] }", 1)
		if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return runs
	}
	start := func(t *testing.T, dir, config string) []string {
		return []string{"start", "--disposable-clone", "--project", dir, "--config", config, "--graph", sandboxToy(t), "--item", "B-7"}
	}
	// refused wants the run refused with want, the tracker not asked and no run folder.
	refused := func(t *testing.T, dir, config, want string, environ ...string) {
		t.Helper()
		code, out := commandStartedWith(t, environ, start(t, dir, config)...)
		if code != ExitRefused || !strings.Contains(out, want) {
			t.Errorf("run --item: exit %d, %q; want %d and %q", code, out, ExitRefused, want)
		}
		if reqs := requests(t, adirOf(t, config)); len(reqs) != 0 {
			t.Errorf("the tracker was asked %d times", len(reqs))
		}
		if entries, _ := os.ReadDir(filepath.Join(dir, ".factory", "runs")); len(entries) != 0 {
			t.Errorf("a refused run made a run folder: %v", entries)
		}
	}

	t.Run("a role variable with a token command", func(t *testing.T) {
		dir, config := itemProject(t, answers)
		adir := adirOf(t, config) // read before the entry changes
		claudeRole(t, config, "planner")
		runs := byCommand(t, config)
		code, out := commandStartedWith(t, nil, start(t, dir, config)...)
		if code != ExitRefused || !strings.Contains(out, noClaude) {
			t.Errorf("run --item: exit %d, %q; want %d and %q", code, out, ExitRefused, noClaude)
		}
		if _, err := os.Stat(runs); err == nil {
			t.Error("the tracker's command ran")
		}
		if reqs := requests(t, adir); len(reqs) != 0 {
			t.Errorf("the tracker was asked %d times", len(reqs))
		}
	})

	t.Run("the token_env", func(t *testing.T) {
		dir, config := itemProject(t, answers)
		key := "trackers." + backlog.MatchKey(context.Background(), dir) + ".token"
		refused(t, dir, config, key+": MY_TOKEN is not set: name a command under "+key+", or set the variable")
	})

	for name, command := range map[string]bool{"the item is read once": false, "the item is read once by a command": true} {
		t.Run(name, func(t *testing.T) {
			dir, config := itemProject(t, answers)
			adir := adirOf(t, config)
			var runs string
			environ := []string{madeUpTracker}
			if command {
				runs, environ = byCommand(t, config), nil
			}
			if code, out := commandStartedWith(t, environ, start(t, dir, config)...); code != ExitStopped {
				t.Fatalf("run --item: exit %d, %q; want %d", code, out, ExitStopped)
			}
			gets := 0 // before the first update: a stop reads the item again, to warn of a change
			for _, r := range requests(t, adir) {
				if r.Op == gungnir.TrackerOpUpdate {
					break
				}
				if r.Op == gungnir.TrackerOpGet {
					gets++
				}
			}
			if gets != 1 {
				t.Errorf("the item was read %d times, want once", gets)
			}
			if command {
				if got := read(t, runs); got != "run\n" {
					t.Errorf("the tracker's command ran: %q, want once", got)
				}
			}
		})
	}
}

// The refusals of a run with a gateway hold for each command that takes a run up again: it is refused before the
// credential's command runs, records nothing and sends no kept update, with a credential and with none.
//
// serial: puts a stand-in for the engine's client on PATH.
func TestTheGatewaysRefusalsHoldWhenARunIsTakenUp(t *testing.T) {
	for name, c := range map[string]struct {
		engine func(*testing.T)
		model  string
		want   []string
	}{
		"no image": {engineWithoutImages, "sonnet", []string{"the gateway's image", "ygg sandbox build"}},
		"haiku":    {engineWithImages, "haiku", []string{"build: claude-code with haiku", "change roles.implementer.model in ", "a newer model needs a newer ygg"}},
	} {
		for _, command := range [][]string{{"resume"}, {"approve", "design-gate"}, {"reject", "design-gate", "--reason", "made-up"}, {"retry", "no-such-task"}} {
			for _, source := range []string{"a command", "none"} {
				t.Run(name+"/"+command[0]+"/"+source, func(t *testing.T) {
					c.engine(t)
					dir, config, adir, id := itemRunAtAGate(t)
					claudeRole(t, config, "implementer")
					body := strings.Replace(read(t, config), "model: sonnet", "model: "+c.model, 1)
					mark := filepath.Join(t.TempDir(), "asked")
					if source == "a command" {
						body = strings.Replace(body, claudeEndpoint, "endpoints:\n  claude:\n    credential:\n      command: [sh, -c, 'echo asked >"+mark+"; echo made-up-token-0123456789']\n", 1)
					}
					if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
					args := append([]string{command[0], id}, append(command[1:], "--project", dir)...)
					before, asked := runFolder(t, run.Dir(dir, id)), len(requests(t, adir))
					code, out := commandStartedWith(t, []string{madeUpTracker}, args...)
					if code != ExitRefused {
						t.Errorf("exit %d, %q; want %d", code, out, ExitRefused)
					}
					for _, w := range c.want {
						if !strings.Contains(out, w) {
							t.Errorf("the refusal %q does not say %q", out, w)
						}
					}
					if _, err := os.Stat(mark); err == nil {
						t.Error("the credential's command ran")
					}
					if n := len(requests(t, adir)); n != asked {
						t.Errorf("the refused command made %d adapter calls", n-asked)
					}
					if after := runFolder(t, run.Dir(dir, id)); !maps.Equal(before, after) {
						t.Error("the refused command changed the run's folder")
					}
				})
			}
		}
	}
}

// A command that opens a run shows what its gateway says, such as the line of a restart.
func TestAnOpenedRunShowsTheGatewaysLines(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	if code, out, errOut := ygg(t, "run", "--project", dir, "--config", config, "--graph", toyRealm(t), "--disposable-clone"); code != ExitStopped {
		t.Fatalf("run: exit %d\n%s%s", code, out, errOut)
	}
	var out bytes.Buffer
	c := &command{ctx: context.Background(), in: strings.NewReader(""), out: &out, err: &out}
	defer c.closeCredentials()
	r, code := c.open(&flags{project: dir, config: config}, runID(t, dir))
	if code != ExitDone {
		t.Fatalf("open: exit %d\n%s", code, out.String())
	}
	defer r.Close()
	if r.Say == nil {
		t.Fatal("an opened run shows nothing of its gateway")
	}
	r.Say("the gateway was started again")
	if !strings.Contains(out.String(), "the gateway was started again") {
		t.Errorf("the line is not shown: %q", out.String())
	}
}
