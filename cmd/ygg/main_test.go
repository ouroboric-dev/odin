package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const factory = `roles:
  planner: { agent: scripted, model: none, options: { script: /nonexistent/script.yaml } }
  implementer: { agent: scripted, model: none, options: { script: /nonexistent/script.yaml } }
budget:
  per_run: { tokens: 100000, turns: 100 }
  per_day: { tokens: 200000, turns: 200 }
`

const umbrella = `owner: acme
visibility: private
tracker:
  type: github
  stages:
    triage: [open]
    ready: [todo]
    active: [doing]
    review: [in-review]
    done: [closed]
    dropped: [wontfix]
`

// secrets are the variables no program that ygg starts may have: the two fixed ones, the tracker's hand-over variable
// and the config's token_env.
var secrets = []string{"CLAUDE_CODE_OAUTH_TOKEN", "OPENROUTER_API_KEY", "YGG_TRACKER_TOKEN", "SHOP_TOKEN"}

// TestAChildOfYggInheritsNoCredential builds the program and runs it, with a made-up environment, against stand-ins on
// PATH that write the names of the variables they were given.
func TestAChildOfYggInheritsNoCredential(t *testing.T) {
	t.Parallel()
	ygg := filepath.Join(t.TempDir(), "ygg")
	if out, err := exec.Command("go", "build", "-o", ygg, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	root := t.TempDir()
	dir := func(name string) string {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write := func(path, body string, mode os.FileMode) string {
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	bin, seen, home, work, project := dir("bin"), dir("seen"), dir("home"), dir("work"), dir("project")
	// standIn writes a program that records the names of its environment as seen/<name>.<pid>, then runs then.
	standIn := func(name, then string) string {
		return write(filepath.Join(bin, name), "#!/bin/sh\ntr '\\0' '\\n' </proc/$$/environ | cut -d= -f1 >'"+seen+"'/"+name+".$$\n"+then+"\n", 0o700)
	}
	standIn("git", "exit 0")
	standIn("podman", "exit 1")
	standIn("devcontainer", "exit 1")
	standIn("npm", "exit 1")
	standIn("adapter", `cat >/dev/null
echo '{"version":1,"op":"describe","tracker":"github","versions":[1],"can":{}}'`)

	dir("project/.git")
	write(filepath.Join(project, "umbrella.yaml"), umbrella, 0o600)
	// A socket the doctor can find; its path must be short.
	short, err := os.MkdirTemp("", "y")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	listener, err := net.Listen("unix", filepath.Join(short, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	socket := "unix://" + filepath.Join(short, "s")
	config := write(filepath.Join(dir("config"), "factory.yaml"), "trackers:\n  - project: "+project+
		"\n    kind: command\n    command: "+filepath.Join(bin, "adapter")+"\n    scope: acme/shop\n    token_env: SHOP_TOKEN\n"+factory, 0o600)
	hosted := write(filepath.Join(dir("hosted"), "factory.yaml"), "trackers:\n  - project: acme/shop\n    kind: command\n    command: adapter\n    scope: acme/shop\n    token_env: SHOP_TOKEN\n"+
		"sandbox:\n  engine: "+socket+"\n"+factory, 0o600)

	// run runs ygg and returns the names each stand-in was given, by stand-in, and removes the records.
	run := func(args ...string) (map[string][][]string, string) {
		cmd := exec.Command(ygg, args...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + home, "XDG_CONFIG_HOME=" + home,
			"YGG_HOME=" + filepath.Join(home, ".ygg"), "KEPT=yes"}
		for _, name := range secrets {
			cmd.Env = append(cmd.Env, name+"=made-up-"+strings.ToLower(name))
		}
		out, _ := cmd.CombinedOutput() // the stand-ins fail: what they were given is what is judged
		got := map[string][][]string{}
		records, err := filepath.Glob(filepath.Join(seen, "*"))
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range records {
			b, err := os.ReadFile(r)
			if err != nil {
				t.Fatal(err)
			}
			name, _, _ := strings.Cut(filepath.Base(r), ".")
			got[name] = append(got[name], strings.Fields(string(b)))
			if err := os.Remove(r); err != nil {
				t.Fatal(err)
			}
		}
		return got, string(out)
	}
	// check asserts that each of programs ran, and that none that ran was given any of names.
	check := func(what string, got map[string][][]string, out string, names []string, programs ...string) {
		t.Helper()
		for _, p := range programs {
			if len(got[p]) == 0 {
				t.Errorf("%s: %s did not run:\n%s", what, p, out)
			}
		}
		for program, runs := range got {
			for _, given := range runs {
				for _, name := range names {
					if slices.Contains(given, name) {
						t.Errorf("%s: %s was given %s", what, program, name)
					}
				}
			}
		}
	}

	// Host git and the tracker's adapter, with the config's token_env.
	got, out := run("backlog", "list", "--project", project, "--config", config)
	check("backlog list", got, out, []string{"CLAUDE_CODE_OAUTH_TOKEN", "OPENROUTER_API_KEY", "SHOP_TOKEN"}, "git", "adapter")
	for _, given := range got["adapter"] {
		if !slices.Contains(given, "YGG_TRACKER_TOKEN") {
			t.Errorf("the adapter was not handed its token: %q", given)
		}
	}
	// A command that reads no config: the fixed names are gone all the same. ygg init asks podman for its socket,
	// then installs the devcontainer CLI with npm.
	got, out = run("init", "--folder", work, "--yes")
	check("init --yes", got, out, secrets[:3], "podman")
	got, out = run("init", "--folder", work, "--engine", socket)
	check("init", got, out, secrets[:3], "npm")
	npm := got["npm"]
	// The engine's tools, with a config that makes no holder.
	got, out = run("doctor", "--host", "--config", hosted)
	check("doctor --host", got, out, secrets, "podman")
	// A config that does not load, here for want of roles, still gives ygg doctor its engine, and podman starts.
	faulty := write(filepath.Join(dir("faulty"), "factory.yaml"), "trackers:\n  - project: acme/shop\n    kind: command\n    command: adapter\n"+
		"    scope: acme/shop\n    token_env: SHOP_TOKEN\n  - project: acme/docs\n    kind: command\n    command: adapter\n    scope: acme/docs\n"+
		"    token_env: PATH\nsandbox:\n  engine: "+socket+"\n", 0o600)
	got, out = run("doctor", "--host", "--config", faulty)
	check("doctor --host, a config with a fault", got, out, secrets, "podman")
	for _, given := range got["podman"] {
		if !slices.Contains(given, "PATH") {
			t.Errorf("a config took PATH out of ygg: %q", given)
		}
	}
	// The model commands read the work folder's config themselves.
	example, err := os.ReadFile("../../internal/cli/models.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	list := write(filepath.Join(dir("models"), "models.yaml"), string(example), 0o600)
	write(filepath.Join(work, "factory.yaml"), "trackers:\n  - project: acme/shop\n    kind: command\n    command: adapter\n    scope: acme/shop\n"+
		"    token_env: SHOP_TOKEN\nsandbox:\n  engine: "+socket+"\n", 0o600)
	got, out = run("models", "--models", list, "--folder", work, "status")
	check("models status", got, out, secrets, "podman")
	// A program inherits the rest of the environment as before.
	for _, given := range npm {
		if !slices.Contains(given, "KEPT") {
			t.Errorf("npm lost the variable KEPT: %q", given)
		}
	}
}
