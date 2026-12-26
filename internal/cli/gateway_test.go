package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
)

func called(log, prefix string) (out []string) {
	b, _ := os.ReadFile(log)
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

// serial: uses a helper that changes the process environment or a package variable.
func TestSandboxBuildBuildsTheGateway(t *testing.T) {
	log := stubEngine(t)
	_, config := realmsStore(t)
	code, out, errOut := ygg(t, "sandbox", "build", "--config", config, "--realm", "midgard-react", "--realm", "helheim-go")
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	var built []string
	for _, l := range called(log, "podman build ") {
		if strings.Contains(l, "-t "+gleipnir.Image()+" ") {
			built = append(built, l)
		}
	}
	if len(built) != 1 || !strings.Contains(out, "Built the gateway's image:\n  "+gleipnir.Image()+"\n") {
		t.Errorf("builds of the gateway's image: %q\n%s", built, out)
	}

	stubSays(t, log, "fail-gateway", "x")
	code, _, errOut = ygg(t, "sandbox", "build", "--config", config, "--realm", "midgard-react")
	if code != ExitFailed || !strings.Contains(errOut, "building the gateway's image failed") {
		t.Errorf("a build that fails: exit %d: %s", code, errOut)
	}
}

// needs gives the adapter of that name a gateway, as claude-code will have one (T014).
func needs(t *testing.T, name string) {
	t.Helper()
	old := gatewayAdapters
	t.Cleanup(func() { gatewayAdapters = old })
	gatewayAdapters = slices.Clone(old)
	i := slices.IndexFunc(gatewayAdapters, func(s agent.Spec) bool { return s.Name == name })
	gatewayAdapters[i].Gateway = func(schema.Role) (*agent.GatewayNeed, error) {
		return &agent.GatewayNeed{Provider: "anthropic"}, nil
	}
}

// gatewayJSON is the engine's answer for gateway containers: the name, the run and the state of each.
func gatewayJSON(containers ...[3]string) string {
	var out []string
	for _, c := range containers {
		out = append(out, `{"Names":["`+c[0]+`"],"State":"`+c[2]+`","Labels":{"dev.ouroboric.ygg.gateway":"`+c[1]+`"}}`)
	}
	return "[" + strings.Join(out, ",") + "]"
}

func networkJSON(runs ...string) string {
	var out []string
	for _, r := range runs {
		out = append(out, `{"name":"ygg-gw-`+r+`","labels":{"dev.ouroboric.ygg.gateway":"`+r+`"}}`)
	}
	return "[" + strings.Join(out, ",") + "]"
}

// serial: sets YGG_HOME and PATH, and a package variable.
func TestDoctorAndTheGateway(t *testing.T) {
	log := stubEngine(t)
	project, _ := project(t, "script.yaml", "")
	config := filepath.Join(t.TempDir(), "factory.yaml")
	rmWrite(t, config, "roles:\n  builder: { agent: claude-code, model: sonnet }\n  reviewer: { agent: opencode, model: openrouter/a/b }\n"+
		"  local: { agent: opencode, model: local/q }\nmodels:\n  file: /made-up/models.yaml\n"+
		"budget:\n  per_run: { usd: 1, tokens: 100000, turns: 100 }\n  per_day: { usd: 2, tokens: 200000, turns: 200 }\n"+
		"sandbox:\n  engine: "+cleanEngine+"\n")
	doctor := func() string {
		_, out, _ := ygg(t, "doctor", "--project", project, "--config", config)
		return out
	}
	const claude = "the session of the role builder is given this credential"
	const router = "the session of the role reviewer is given this credential"

	// While no adapter has a gateway, nothing changes for an operator.
	out := doctor()
	if strings.Contains(out, "is given this credential") || strings.Contains(out, gleipnir.Image()) {
		t.Errorf("before any adapter has a gateway:\n%s", out)
	}

	needs(t, "claude-code")
	out = doctor()
	wants(t, "with a gateway", out, router, "credentials.openrouter", gleipnir.Image()+" is there")
	if strings.Contains(out, claude) || strings.Contains(out, "role local is given") {
		t.Errorf("a role with a gateway, or a local one, is named:\n%s", out)
	}

	stubSays(t, log, "no-gateway-image", "x")
	out = doctor()
	wants(t, "with no image", out, "ERROR gateway", gleipnir.Image()+" is missing", "ygg sandbox build")

	stubSays(t, log, "gateways", gatewayJSON([3]string{"ygg-gateway-" + rmC + "-aa", rmC, "exited"}))
	stubSays(t, log, "gateway-networks", networkJSON(rmC))
	wants(t, "with leftovers of another project", doctor(),
		"ygg-gateway-"+rmC+"-aa of run "+rmC+" belongs to another project", "ygg-gw-"+rmC)

	w := newRmWorld(t)
	w.add(t, project, rmRun{id: rmC, config: config})
	wants(t, "with leftovers of this project", doctor(),
		"run "+rmC+" left the gateway container ygg-gateway-"+rmC+"-aa (exited); run: ygg run clean",
		"run "+rmC+" left the gateway network ygg-gw-"+rmC+"; run: ygg run clean")
}

// serial: sets YGG_HOME and PATH.
func TestCleanRemovesAGateway(t *testing.T) {
	const container = "ygg-gateway-" + rmA + "-aa"
	clean := func(t *testing.T, config, project string, more ...string) (int, string, string) {
		t.Helper()
		return ygg(t, append([]string{"run", "clean", "--project", project, "--config", config}, more...)...)
	}
	removals := func(log string) []string {
		return slices.Concat(called(log, "podman rm -i "), called(log, "podman network rm "))
	}

	// Whatever a run that no ygg works on records as its status.
	for _, status := range []string{"done", "running", "paused"} {
		log, project, config, ended, _ := cleanWorld(t)
		state := filepath.Join(ended, "run.json")
		put(t, state, strings.Replace(read(t, state), `"done"`, `"`+status+`"`, 1))
		stubSays(t, log, "gateways", gatewayJSON(
			[3]string{container, rmA, "exited"},
			[3]string{"ygg-gateway-" + rmB + "-bb", rmB, "exited"},
			[3]string{"ygg-gateway-" + rmC + "-cc", rmC, "exited"}))
		stubSays(t, log, "gateway-networks", networkJSON(rmA, rmB, rmC))
		code, out, errOut := clean(t, config, project)
		if code != ExitStopped {
			t.Fatalf("plan: exit %d:\n%s%s", code, out, errOut)
		}
		wants(t, "the plan of a run "+status, out, "would remove the gateway container "+container+" of run "+rmA,
			"would remove the gateway network ygg-gw-"+rmA+" of run "+rmA, "plan: 1 to stop, 3 to remove", "belongs to another project")
		if len(removals(log)) != 0 {
			t.Errorf("the plan removed: %q", removals(log))
		}
		code, out, errOut = clean(t, config, project, "--apply")
		if code != ExitDone {
			t.Fatalf("apply: exit %d:\n%s%s", code, out, errOut)
		}
		want := []string{"podman rm -i " + container, "podman network rm ygg-gw-" + rmA}
		if got := removals(log); !slices.Equal(got, want) { // the live run's and the other project's stay
			t.Errorf("a run %s: removed %q, want %q", status, got, want)
		}
	}

	// A gateway that runs has a ygg that feeds it, whatever the locks say: it stays, with its network.
	for _, state := range []string{"running", "paused"} {
		log, project, config, _, _ := cleanWorld(t)
		stubSays(t, log, "gateways", gatewayJSON([3]string{container, rmA, state}))
		stubSays(t, log, "gateway-networks", networkJSON(rmA))
		_, out, errOut := clean(t, config, project, "--apply")
		wants(t, "a gateway that is "+state, out+errOut, container+" of run "+rmA+" is "+state, "podman rm -f "+container)
		if len(removals(log)) != 0 {
			t.Errorf("removed: %q", removals(log))
		}
	}

	// For what it cannot tell, nothing goes.
	log, project, config, _, _ := cleanWorld(t)
	stubSays(t, log, "gateways", gatewayJSON([3]string{container, rmA, "exited"}))
	stubSays(t, log, "gateway-networks", networkJSON(rmA))
	old := runLocked
	runLocked = func(string) (bool, bool) { return false, false }
	defer func() { runLocked = old }()
	if code, _, _ := clean(t, config, project, "--apply"); code != ExitRefused || len(removals(log)) != 0 {
		t.Errorf("a lock that cannot tell: exit %d, removed %q", code, removals(log))
	}
}
