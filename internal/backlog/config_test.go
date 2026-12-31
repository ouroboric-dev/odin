package backlog

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
)

const umbrellaBody = `owner: acme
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

const rolesBody = `roles:
  planner: { agent: scripted, model: none, options: { script: /nonexistent/script.yaml } }
  implementer: { agent: scripted, model: none, options: { script: /nonexistent/script.yaml } }
budget:
  per_run: { tokens: 100000, turns: 100 }
  per_day: { tokens: 200000, turns: 200 }
`

// byVariable is the holder's lookup of a tracker's token in environ, as ygg wires it.
func byVariable(environ []string) func(context.Context, schema.FactoryTracker) (string, bool, error) {
	return credentials.New(&schema.Factory{}, environ, nil, true).Tracker
}

// byVariableEnv is the holder's lookup of a tracker's auth: env values in environ, as ygg wires it.
func byVariableEnv(environ []string) func(context.Context, schema.FactoryTracker) ([]string, error) {
	return credentials.New(&schema.Factory{}, environ, nil, true).TrackerEnv
}

func load(p string) (*schema.Factory, error) { return schema.LoadFactory(p, adapters.All) }

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// project makes a project with a tracker block and, when origin is set, that origin.
func project(t *testing.T, umbrella, origin string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "umbrella.yaml"), umbrella)
	if origin != "" {
		gitIn(t, dir, "init", "-q")
		gitIn(t, dir, "remote", "add", "origin", origin)
	}
	return dir
}

func factory(t *testing.T, trackers string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "factory.yaml")
	write(t, p, trackers+rolesBody)
	return p
}

func entry(key, tokenEnv string) string {
	s := "trackers:\n  - project: " + key + "\n    kind: command\n    command: bifrost-github\n    scope: acme/shop\n"
	if tokenEnv != "" {
		s += "    token_env: " + tokenEnv + "\n"
	}
	return s
}

func wantRefusal(t *testing.T, err error, parts ...string) {
	t.Helper()
	var r *Refusal
	if !errors.As(err, &r) {
		t.Fatalf("err = %v (%T), want a *Refusal", err, err)
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("err = %q, want it to contain %q", err, p)
		}
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("factory_inside_project", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "")
		for _, rel := range []string{"factory.yaml", "sub/factory.yaml"} {
			cfg := filepath.Join(dir, rel)
			write(t, cfg, entry(dir, ""))
			_, err := Resolve(ctx, dir, cfg, nil, load, byVariable(nil), byVariableEnv(nil))
			wantRefusal(t, err, "a run could change a factory.yaml inside the project", "it must lie outside the project")
		}
	})

	t.Run("factory_inside_via_symlink", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "")
		write(t, filepath.Join(dir, "real", "factory.yaml"), entry(dir, ""))
		link := filepath.Join(t.TempDir(), "link.yaml")
		if err := os.Symlink(filepath.Join(dir, "real", "factory.yaml"), link); err != nil {
			t.Fatal(err)
		}
		_, err := Resolve(ctx, dir, link, nil, load, byVariable(nil), byVariableEnv(nil))
		wantRefusal(t, err, "must lie outside the project")
		// A link to the project folder itself, from outside, is refused too.
		alias := filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(dir, alias); err != nil {
			t.Fatal(err)
		}
		_, err = Resolve(ctx, alias, filepath.Join(dir, "real", "factory.yaml"), nil, load, byVariable(nil), byVariableEnv(nil))
		wantRefusal(t, err, "must lie outside the project")
	})

	t.Run("no_tracker_block", func(t *testing.T) {
		t.Parallel()
		dir := project(t, "owner: acme\nvisibility: private\n", "")
		_, err := Resolve(ctx, dir, factory(t, entry(dir, "")), nil, load, byVariable(nil), byVariableEnv(nil))
		wantRefusal(t, err, "has no tracker block in umbrella.yaml")
	})

	t.Run("origin_forms", func(t *testing.T) {
		t.Parallel()
		for _, origin := range []string{
			"git@github.com:acme/shop.git",
			"https://github.com/acme/shop.git",
			"ssh://git@github.com/acme/shop",
			"git://github.com/acme/shop/",
		} {
			dir := project(t, umbrellaBody, origin)
			if got := MatchKey(ctx, dir); got != "github.com/acme/shop" {
				t.Errorf("MatchKey(%s) = %q", origin, got)
			}
			c, err := Resolve(ctx, dir, factory(t, entry("github.com/acme/shop", "")), nil, load, byVariable(nil), byVariableEnv(nil))
			if err != nil {
				t.Fatalf("%s: Resolve() = %v", origin, err)
			}
			if c.Entry.Project != "github.com/acme/shop" || c.Tracker.Type != "github" {
				t.Errorf("%s: Config = %+v", origin, c)
			}
		}
		for in, want := range map[string]string{
			"https://github.com/acme/shop.git/": "github.com/acme/shop",
			"http://example.org/a/b.git":        "example.org/a/b",
			"host:path/x.git":                   "host/path/x",
			"https://user@host.org/a":           "host.org/a",
		} {
			if got := NormalizeRemote(in); got != want {
				t.Errorf("NormalizeRemote(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("folder_match", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "")
		want := filepath.Clean(dir)
		if got := MatchKey(ctx, dir+"/"); got != want {
			t.Errorf("MatchKey = %q, want %q", got, want)
		}
		c, err := Resolve(ctx, dir, factory(t, entry(want, "")), nil, load, byVariable(nil), byVariableEnv(nil))
		if err != nil {
			t.Fatalf("Resolve() = %v", err)
		}
		if c.Project != want {
			t.Errorf("Project = %q, want %q", c.Project, want)
		}
	})

	t.Run("no_matching_entry", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "https://github.com/acme/shop.git")
		for _, body := range []string{entry("github.com/acme/other", ""), ""} {
			cfg := factory(t, body)
			_, err := Resolve(ctx, dir, cfg, nil, load, byVariable(nil), byVariableEnv(nil))
			wantRefusal(t, err, "no entry of trackers in "+cfg+" matches the project github.com/acme/shop",
				"trackers:\n  - project: github.com/acme/shop\n    kind: command\n", "token_env:")
		}
	})

	t.Run("environment", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "https://github.com/acme/shop.git")
		environ := []string{
			"PATH=/bin", "HOME=/home/x", "TMPDIR=/tmp", "LANG=C", "LANGUAGE=en", "LC_ALL=C", "LC_TIME=C",
			"SECRET=nope", "MY_TOKEN=fake-token-123", "YGG_TRACKER_TOKEN=other", "GH_TOKEN=nope",
		}
		c, err := Resolve(ctx, dir, factory(t, entry("github.com/acme/shop", "MY_TOKEN")), environ, load, byVariable(environ), byVariableEnv(environ))
		if err != nil {
			t.Fatalf("Resolve() = %v", err)
		}
		want := []string{"PATH=/bin", "HOME=/home/x", "TMPDIR=/tmp", "LANG=C", "LANGUAGE=en", "LC_ALL=C", "LC_TIME=C", "YGG_TRACKER_TOKEN=fake-token-123"}
		slices.Sort(want)
		got := slices.Clone(c.Env)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("Env = %v, want %v", got, want)
		}
		if c.Token != "fake-token-123" {
			t.Errorf("Token = %q", c.Token)
		}

		// With no token_env, no token reaches the adapter, even if the environment holds one; unset names stay out.
		env2 := []string{"PATH=/bin", "YGG_TRACKER_TOKEN=other"}
		c, err = Resolve(ctx, dir, factory(t, entry("github.com/acme/shop", "")), env2, load, byVariable(env2), byVariableEnv(env2))
		if err != nil {
			t.Fatalf("Resolve() = %v", err)
		}
		if !slices.Equal(c.Env, []string{"PATH=/bin"}) || c.Token != "" {
			t.Errorf("Env = %v, Token = %q", c.Env, c.Token)
		}
	})

	t.Run("token_env_unset", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "https://github.com/acme/shop.git")
		env2 := []string{"PATH=/bin", "OTHER=fake-value-9"}
		_, err := Resolve(ctx, dir, factory(t, entry("github.com/acme/shop", "MY_TOKEN")), env2, load, byVariable(env2), byVariableEnv(env2))
		wantRefusal(t, err, "token_env names the variable MY_TOKEN, which is not set")
		if strings.Contains(err.Error(), "fake-value-9") {
			t.Errorf("err = %q holds a value", err)
		}
	})
}

func TestResolveTakesTheTokenFromACommand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// entryBy is a tracker entry whose token comes from the script body, run by sh.
	entryBy := func(t *testing.T, dir, body string) string {
		t.Helper()
		tool := filepath.Join(t.TempDir(), "secret-tool.sh")
		write(t, tool, body+"\n")
		return factory(t, entry(dir, "")+"    token:\n      command: [sh, "+tool+"]\n")
	}

	t.Run("output", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "")
		environ := []string{"PATH=/usr/bin:/bin", "YGG_TRACKER_TOKEN=other"}
		c, err := Resolve(ctx, dir, entryBy(t, dir, "echo made-up-token-from-command"), environ, load, byVariable(environ), byVariableEnv(environ))
		if err != nil {
			t.Fatalf("Resolve() = %v", err)
		}
		want := []string{"PATH=/usr/bin:/bin", "YGG_TRACKER_TOKEN=made-up-token-from-command"}
		if !slices.Equal(c.Env, want) || c.Token != "made-up-token-from-command" {
			t.Errorf("Env = %v, Token = %q, want %v", c.Env, c.Token, want)
		}
	})

	t.Run("failing", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "")
		environ := []string{"PATH=/usr/bin:/bin"}
		_, err := Resolve(ctx, dir, entryBy(t, dir, "echo made-up-secret; exit 3"), environ, load, byVariable(environ), byVariableEnv(environ))
		wantRefusal(t, err, "trackers."+dir+".token: the command sh failed: exit status 3")
		if err != nil && strings.Contains(err.Error(), "made-up-secret") {
			t.Errorf("err = %q holds the output", err)
		}
	})

	t.Run("set_and_empty_variable", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "")
		environ := []string{"PATH=/bin", "MY_TOKEN="}
		c, err := Resolve(ctx, dir, factory(t, entry(dir, "MY_TOKEN")), environ, load, byVariable(environ), byVariableEnv(environ))
		if err != nil {
			t.Fatalf("Resolve() = %v", err)
		}
		if want := []string{"PATH=/bin", "YGG_TRACKER_TOKEN="}; !slices.Equal(c.Env, want) {
			t.Errorf("Env = %v, want %v", c.Env, want)
		}
	})
}

func TestResolveHandsEnvValuesToAnAuthEnvEntry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const engine = "unix:///run/user/1000/podman/podman.sock"
	r2Settings := "    settings:\n      run: container\n      auth: env\n      env: AWS_ACCESS_KEY_ID,AWS_SECRET_ACCESS_KEY\n      remote: s3://bucket/tracker\n"
	sandbox := "sandbox:\n  engine: " + engine + "\n"
	environ := []string{
		"PATH=/usr/bin:/bin", "AWS_ACCESS_KEY_ID=made-up-key", "AWS_SECRET_ACCESS_KEY=made-up-secret", "UNRELATED=fake-value-7",
	}

	t.Run("adapter gets the named values, and nothing else new", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "")
		c, err := Resolve(ctx, dir, factory(t, entry(dir, "")+r2Settings+sandbox), environ, load, byVariable(environ), byVariableEnv(environ))
		if err != nil {
			t.Fatalf("Resolve() = %v", err)
		}
		want := []string{
			"PATH=/usr/bin:/bin", "CONTAINER_HOST=" + engine,
			"AWS_ACCESS_KEY_ID=made-up-key", "AWS_SECRET_ACCESS_KEY=made-up-secret",
		}
		slices.Sort(want)
		got := slices.Clone(c.Env)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("Env = %v, want %v", got, want)
		}
	})

	t.Run("a name whose value is missing is refused before the adapter, holding no value", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "")
		partial := []string{"PATH=/usr/bin:/bin", "AWS_ACCESS_KEY_ID=made-up-key"}
		_, err := Resolve(ctx, dir, factory(t, entry(dir, "")+r2Settings+sandbox), partial, load, byVariable(partial), byVariableEnv(partial))
		wantRefusal(t, err, "AWS_SECRET_ACCESS_KEY")
		if strings.Contains(err.Error(), "made-up-key") {
			t.Errorf("err = %q holds a value", err)
		}
	})

	t.Run("a non-env entry gets no named values even when they are set", func(t *testing.T) {
		t.Parallel()
		dir := project(t, umbrellaBody, "")
		c, err := Resolve(ctx, dir, factory(t, entry(dir, "")), environ, load, byVariable(environ), byVariableEnv(environ))
		if err != nil {
			t.Fatalf("Resolve() = %v", err)
		}
		if !slices.Equal(c.Env, []string{"PATH=/usr/bin:/bin"}) {
			t.Errorf("Env = %v", c.Env)
		}
	})
}

func TestResolveHandsTheEngineToAContainerEntry(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const engine = "unix:///run/user/1000/podman/podman.sock"
	environ := []string{"CONTAINER_HOST=unix:///run/podman/other.sock", "PATH=/usr/bin", "SHOP_TOKEN=x"}
	resolve := func(t *testing.T, settings, sandbox string) (*Config, error, bool) {
		t.Helper()
		dir := project(t, umbrellaBody, "")
		body := entry(dir, "SHOP_TOKEN") + settings + sandbox
		asked := false
		c, err := Resolve(ctx, dir, factory(t, body), environ, load, func(ctx context.Context, e schema.FactoryTracker) (string, bool, error) {
			asked = true
			return byVariable(environ)(ctx, e)
		}, byVariableEnv(environ))
		return c, err, asked
	}
	engines := func(c *Config) []string {
		var out []string
		for _, kv := range c.Env {
			if strings.HasPrefix(kv, "CONTAINER_HOST=") {
				out = append(out, kv)
			}
		}
		return out
	}
	const container = "    settings: {run: container}\n"
	sandbox := "sandbox:\n  engine: " + engine + "\n"

	for name, tc := range map[string]struct {
		settings, sandbox string
		want              []string
	}{
		"a container entry": {container, sandbox, []string{"CONTAINER_HOST=" + engine}},
		"empty mounts":      {container, sandbox + "  mounts: []\n", []string{"CONTAINER_HOST=" + engine}},
		"run host":          {"    settings: {run: host}\n", sandbox, nil},
		"other settings":    {"    settings: {sync: yes}\n", sandbox, nil},
		"no settings":       {"", sandbox, nil},
		"host, no sandbox":  {"    settings: {run: host}\n", "", nil},
		"host with mounts":  {"", sandbox + "  mounts: [{host: /a, engine: /b}]\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, err, _ := resolve(t, tc.settings, tc.sandbox)
			if err != nil {
				t.Fatal(err)
			}
			if got := engines(c); !slices.Equal(got, tc.want) {
				t.Errorf("CONTAINER_HOST: %v, want %v", got, tc.want)
			}
		})
	}
	for name, tc := range map[string]struct{ sandbox, want string }{
		"no sandbox": {"", "runs in a container, and the config names no sandbox.engine"},
		"mounts":     {sandbox + "  mounts: [{host: /a, engine: /b}]\n", "runs in a container, which does not work with sandbox.mounts yet"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err, asked := resolve(t, container, tc.sandbox)
			wantRefusal(t, err, `trackers: project "`, tc.want)
			if asked {
				t.Error("the token was asked for")
			}
		})
	}
}

// A relative path is taken from the current folder, as the config is read, and never as one that has nothing to do with the other.
func TestCheckOutsideTakesRelativePaths(t *testing.T) { // serial: t.Chdir changes the process's folder
	base := t.TempDir()
	inside, outside := filepath.Join(base, "studio", "factory.yaml"), filepath.Join(base, "factory.yaml")
	write(t, inside, "")
	write(t, outside, "")
	t.Chdir(base)
	for _, c := range [][2]string{{"studio", inside}, {filepath.Join(base, "studio"), "studio/factory.yaml"}, {"studio", "studio/factory.yaml"}} {
		wantRefusal(t, CheckOutside("the project", c[0], c[1]), "a run could change a factory.yaml inside the project")
	}
	for _, c := range [][2]string{{"studio", outside}, {filepath.Join(base, "studio"), "factory.yaml"}} {
		if err := CheckOutside("the project", c[0], c[1]); err != nil {
			t.Errorf("%q: %v", c, err)
		}
	}
}
