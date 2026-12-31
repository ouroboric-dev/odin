package run

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gleipnir/skills"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/skillfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

const sandboxSection = "sandbox:\n  engine: unix:///mnt/wsl/podman-sockets/podman-machine-default/podman-user.sock\n  mounts: [ { host: /home/ana/ygg, engine: /mnt/wsl/ygg-bind } ]\n"

func toySandbox(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("../../testdata/toy-sandbox")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// withEndpoints adds the endpoint claude to the lines of a config that name no endpoint.
func withEndpoints(lines string) string {
	if strings.Contains(lines, "endpoints:\n") {
		return lines
	}
	return "endpoints:\n  claude: {}\n" + lines
}

// sandboxConfig writes a factory.yaml with a sandbox section, the endpoint claude, a scripted planner and the given
// implementer line.
func sandboxConfig(t *testing.T, implementer, extra string) string {
	t.Helper()
	script := filepath.Join(toySandbox(t), "script.yaml")
	body := "roles:\n  planner: { agent: scripted, model: none, options: { script: " + script + " } }\n  implementer: " + implementer + "\n" + fullCaps + sandboxSection + withEndpoints(extra)
	p := filepath.Join(t.TempDir(), "factory.yaml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPrepareSetsUpTheSandboxFromTheConfigAndThePack(t *testing.T) {
	t.Parallel()
	project := treetest.Project(t, "repos/app")
	cfg := sandboxConfig(t, "{ agent: claude-code, model: sonnet }", "")
	s, err := Prepare(ctx, Options{Project: project, Config: cfg, Graph: toySandbox(t), Hooks: Hooks{Gateways: &gatewayfake.Engines{}}, Credentials: madeUpCredentials(t)})
	if err != nil {
		t.Fatal(err)
	}
	if s.Sandbox == nil || s.Sandbox.Engine != "unix:///mnt/wsl/podman-sockets/podman-machine-default/podman-user.sock" ||
		s.Sandbox.Config.Images != sandbox.FactoryImages() || s.Sandbox.Config.Mounts[0].Engine != "/mnt/wsl/ygg-bind" {
		t.Errorf("Sandbox = %+v", s.Sandbox)
	}
	// A session reaches its model through the run's gateway, so a leaf's sandbox opens its realm's registries and no
	// more, once each, sorted.
	if _, egress, _, err := s.SandboxFor("repos/app"); err != nil || strings.Join(egress, ",") != "proxy.golang.org,sum.golang.org" {
		t.Errorf("the leaf's egress = %v, %v", egress, err)
	}
	if s.Agents["implementer"].Name() != "claude-code" {
		t.Errorf("the implementer is %s", s.Agents["implementer"].Name())
	}
}

func TestPrepareWithoutASandboxSectionLeavesTheHost(t *testing.T) {
	t.Parallel()
	project := treetest.Project(t, "repos/app")
	s, err := Prepare(ctx, Options{Project: project, Config: writeConfig(t, t.TempDir(), scriptedRoles+fullCaps), Graph: toy(t)})
	if err != nil || s.Sandbox != nil {
		t.Errorf("Prepare() = %v, sandbox %v; a scripted-only config runs on the host", err, s.Sandbox)
	}
}

// variant copies the sandboxed toy realm and rewrites one of its files.
func variant(t *testing.T, file string, change func(string) string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(toySandbox(t))); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, file), []byte(change(string(b))), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPrepareRefusesWhatWouldRunOutsideTheSandbox(t *testing.T) {
	t.Parallel()
	project := treetest.Project(t, "repos/app")
	script := "{ agent: scripted, model: none, options: { script: " + filepath.Join(toySandbox(t), "script.yaml") + " } }"
	cfg := sandboxConfig(t, script, "")
	// Acceptance checks run in the project umbrella, over several leaves: no sandbox holds them.
	acceptance := variant(t, "graph.yaml", func(g string) string {
		return strings.Replace(g, "kind: pointer, repo: repos/app, checks: [unit] }", "kind: pointer, repo: repos/app, checks: [unit], acceptance: [unit] }", 1)
	})
	if _, err := Prepare(ctx, Options{Project: project, Config: cfg, Graph: acceptance}); err == nil || !strings.Contains(err.Error(), "runs acceptance checks") {
		t.Errorf("a realm with acceptance checks and a sandbox: %v", err)
	}
	// The same in a task shape, whose nodes are the body of a foreach node.
	inBody := variant(t, "graph.yaml", func(g string) string {
		return g + "  - { id: tasks, kind: foreach, over: tasks, nodes: [ { id: move, kind: pointer, realm: leaf, acceptance: [unit] } ] }\n"
	})
	if _, err := Prepare(ctx, Options{Project: project, Config: cfg, Graph: inBody}); err == nil || !strings.Contains(err.Error(), "node move runs acceptance checks") {
		t.Errorf("a task shape with acceptance checks and a sandbox: %v", err)
	}
	// A pack with no stack can't build an image.
	noStack := variant(t, "pack.yaml", func(p string) string { return strings.SplitN(p, "sandbox:", 2)[0] })
	if _, err := Prepare(ctx, Options{Project: project, Config: cfg, Graph: noStack}); err == nil || !strings.Contains(err.Error(), "names no sandbox stack") {
		t.Errorf("a pack without a stack: %v", err)
	}
}

func skillLib(t *testing.T) *skills.Libraries {
	return skillfake.Libraries(t, "plain-language", "Use short words.")
}

// realmWithSkills copies the toy realm and names skills on its design node.
func realmWithSkills(t *testing.T, names string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(toy(t))); err != nil {
		t.Fatal(err)
	}
	g, _ := os.ReadFile(filepath.Join(dir, "graph.yaml"))
	g2 := strings.Replace(string(g), "prompt: prompts/design.md,", "prompt: prompts/design.md, skills: ["+names+"],", 1)
	if err := os.WriteFile(filepath.Join(dir, "graph.yaml"), []byte(g2), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAGraphNamingASkillNobodyVendoredNeverStarts(t *testing.T) {
	t.Parallel()
	project := treetest.Project(t, "repos/app")
	cfg := writeConfig(t, t.TempDir(), scriptedRoles+fullCaps)
	if _, err := Start(ctx, Options{Project: project, Config: cfg, Graph: realmWithSkills(t, "no-such-skill")}); err == nil || !strings.Contains(err.Error(), "skill") {
		t.Errorf("Start() = %v, want a refusal naming the missing skill", err)
	}
	if _, err := os.Stat(filepath.Join(project, ".factory")); err == nil {
		t.Error("a refused start created .factory/")
	}
}

func TestRunJSONRecordsTheSkillSetAndAResumeNeedsTheSameSkills(t *testing.T) {
	t.Parallel()
	project := treetest.Project(t, "repos/app")
	cfg := writeConfig(t, t.TempDir(), scriptedRoles+fullCaps)
	realm := realmWithSkills(t, "plain-language")
	r, err := Start(ctx, Options{Project: project, Config: cfg, Graph: realm, Hooks: Hooks{Libs: skillLib(t)}})
	if err != nil {
		t.Fatal(err)
	}
	id, hash := r.State.ID, r.State.Skills.Hash
	r.Close()
	s, err := LoadState(Dir(project, id))
	if err != nil || len(hash) != 64 || s.Skills.Hash != hash || strings.Join(s.Skills.Skills, ",") != "plain-language" {
		t.Errorf("run.json skills = %+v, %v", s.Skills, err)
	}
	// A library that lacks the skill (a different Havamal version) stops no run that kept it, only one with no copy.
	r, err = Open(ctx, project, id, "")
	if err != nil {
		t.Fatalf("Open() with the skill gone = %v", err)
	}
	r.Close()
	keepsNothing(t, Dir(project, id))
	if _, err := Open(ctx, project, id, ""); err == nil || !strings.Contains(err.Error(), "skill") {
		t.Errorf("Open() with the skill gone = %v, want a refusal", err)
	}
}

// servedNow is the text of an example config with its reviewer on Claude Code. The examples have an OpenCode reviewer,
// which no endpoint serves yet (TestARoleThatNoEndpointServesIsRefused); T011 of the change model-endpoints takes this away.
func servedNow(t *testing.T, config string) string {
	t.Helper()
	out := regexp.MustCompile(`reviewer: \{ agent: opencode, model: [^ ]+ \}`).ReplaceAllString(config, "reviewer: "+claudeRole)
	if out == config {
		t.Fatal("the example has no OpenCode reviewer")
	}
	return out
}

// A role that no endpoint serves stops the run before it starts: the graph's check and Prepare both say which role and
// why, and a role that the graph does not use stops nothing.
func TestARoleThatNoEndpointServesIsRefused(t *testing.T) {
	t.Parallel()
	const openCode = "{ agent: opencode, model: made-up }"
	router := "endpoints:\n  claude: {}\n  mine:\n    url: https://models.example/v1\n    paid: false\n    models: { made-up: { context: 32768, output: 4096 } }\n"
	for name, c := range map[string]struct{ implementer, endpoints, want string }{
		"opencode": {openCode, router, "role implementer: this build of ygg has no endpoint for opencode: use claude-code"},
		"no endpoint claude": {claudeRole, "endpoints:\n  mine:\n    url: https://models.example/v1\n    paid: false\n",
			"role implementer: claude-code is served at the endpoint claude, which the config does not have; add to it:\nendpoints:\n  claude: {}"},
		"a spare role": {claudeRole + "\n  spare: " + openCode, router, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := Options{Project: treetest.Project(t, "repos/app"), Config: sandboxConfig(t, c.implementer, c.endpoints), Graph: toySandbox(t),
				Hooks: Hooks{Gateways: &gatewayfake.Engines{}}, Credentials: madeUpCredentials(t)}
			if _, err := Prepare(ctx, o); (err == nil) != (c.want == "") || err != nil && !strings.HasSuffix(err.Error(), c.want) {
				t.Errorf("Prepare() = %v, want %q", err, c.want)
			}
		})
	}
}

func TestTheSmokeRealmPreparesWithBothRealAdapters(t *testing.T) {
	t.Parallel()
	smoke, err := filepath.Abs("../../testdata/smoke")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(smoke, "factory.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "factory.yaml")
	if err := os.WriteFile(cfg, []byte(servedNow(t, string(b))), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(ctx, Options{Project: treetest.Project(t), Config: cfg, Graph: smoke, Hooks: Hooks{Gateways: &gatewayfake.Engines{}}, Credentials: madeUpCredentials(t)})
	if err != nil {
		t.Fatal(err)
	}
	if s.Agents["implementer"].Name() != "claude-code" || s.Agents["reviewer"].Name() != "claude-code" {
		t.Errorf("agents %v", s.Agents)
	}
}

// The pack schema refuses a sandbox block with neither stack nor build, so a realm with an empty Stack should
// never load. If one reaches SandboxFor all the same, its leaf must not start silently on the factory layer.
func TestALeafWhoseRealmHasASandboxBlockButNoStackIsRefused(t *testing.T) {
	t.Parallel()
	project := treetest.Project(t, "repos/app")
	cfg := sandboxConfig(t, "{ agent: claude-code, model: sonnet }", "")
	s, err := Prepare(ctx, Options{Project: project, Config: cfg, Graph: toySandbox(t), Hooks: Hooks{Gateways: &gatewayfake.Engines{}}, Credentials: madeUpCredentials(t)})
	if err != nil {
		t.Fatal(err)
	}
	s.GraphPack.Stack = ""
	if _, _, _, err := s.SandboxFor("repos/app"); err == nil || !strings.Contains(err.Error(), "names no sandbox stack") {
		t.Errorf("SandboxFor() with an empty stack = %v; the leaf would start silently on the factory layer", err)
	}
}
