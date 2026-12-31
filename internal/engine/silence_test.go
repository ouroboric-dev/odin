package engine

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// saysNothing is a sandbox in which opencode never prints a line.
type saysNothing struct{ *sandboxfake.Sandbox }

func (s saysNothing) Exec(ctx context.Context, env gungnir.Env, c gungnir.Cmd) (gungnir.ExecResult, error) {
	switch {
	case c.Argv[0] != "opencode":
		return s.Sandbox.Exec(ctx, env, c)
	case c.Argv[1] != "run": // it asks for the version first
		_, err := io.WriteString(c.Stdout, "1.0.0\n")
		return gungnir.ExecResult{}, err
	}
	<-ctx.Done()
	return gungnir.ExecResult{}, ctx.Err()
}

// A session that prints nothing is ended after the time of its endpoint, else that of its role, else the adapter's own.
func TestTheSilenceOfAnEndpoint(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		endpoint, role string
		want           time.Duration
	}{
		"the endpoint's, longer than the role's":  {"inactivity: 20m, ", ", inactivity: 2m", 20 * time.Minute},
		"the endpoint's, shorter than the role's": {"inactivity: 30s, ", ", inactivity: 2m", 30 * time.Second},
		"the role's where the endpoint has none":  {"", ", inactivity: 2m", 2 * time.Minute},
		"none of the two":                         {"", "", 5 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			realm, cfg, project := t.TempDir(), filepath.Join(t.TempDir(), "factory.yaml"), treetest.Project(t, "repos/app")
			for file, body := range map[string]string{
				filepath.Join(realm, "pack.yaml"):    "name: test\nversion: 0.1.0\ngraph: graph.yaml\nchecks:\n  unit: [\"true\"]\n" + sandboxLeaves,
				filepath.Join(realm, "graph.yaml"):   "name: test\nversion: 1.0.0\nschema: 2\nnodes:\n" + buildNodes,
				filepath.Join(realm, "p.md"):         "Do the work.\n",
				filepath.Join(realm, "t", "LICENSE"): "MIT\n",
				cfg: "mode: unattended\nroles:\n  planner: { agent: opencode, model: glimmer" + c.role + " }\n" +
					"endpoints:\n  rack: { url: 'https://models.example/v1', paid: false, " + c.endpoint + "models: { glimmer: { context: 32768, output: 4096 } } }\n" +
					"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n  journal: " + filepath.Join(filepath.Dir(cfg), "spend") + "\n" +
					"sandbox:\n  engine: unix:///run/ygg-test.sock\n",
			} {
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			synctest.Test(t, func(t *testing.T) { // the minutes pass at once
				r, err := run.Start(context.Background(), run.Options{Project: project, Config: cfg, Graph: realm, Hooks: run.Hooks{Gateways: &gatewayfake.Engines{},
					NewSandbox: func(*run.SandboxSetup, string) (gungnir.Sandbox, error) {
						return saysNothing{&sandboxfake.Sandbox{}}, nil
					}}})
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				began := time.Now()
				_, _, err = session(context.Background(), r, sessionSpec{key: "a", step: "a", role: "planner", repo: "repos/app", text: "Do the work."})
				if err == nil || !strings.Contains(err.Error(), "no output for "+c.want.String()+": the session was ended as stalled") {
					t.Errorf("the session ended with: %v", err)
				}
				if took := time.Since(began); took < c.want || took > c.want+time.Minute {
					t.Errorf("it ended after %v, want %v", took, c.want)
				}
			})
		})
	}
}
