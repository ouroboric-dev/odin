package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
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
	// One that is there is left, as a stack is.
	code, out, errOut := ygg(t, "sandbox", "build", "--config", config, "--realm", "midgard-react")
	if code != ExitDone || len(called(log, "podman build ")) == 0 || strings.Contains(read(t, log), "-t "+gleipnir.Image()+" ") ||
		!strings.Contains(out, "The gateway's image is there already:\n  "+gleipnir.Image()+"\n") {
		t.Errorf("with the image there: exit %d:\n%s%s", code, out, errOut)
	}
	put(t, log, "")
	stubSays(t, log, "no-gateway-image", "x")
	code, out, errOut = ygg(t, "sandbox", "build", "--config", config, "--realm", "midgard-react", "--realm", "helheim-go")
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
	// After the stacks and the services, so that a failure of it takes neither from an operator who needs no gateway.
	if at := strings.Index(out, "Building the gateway's image."); at < 0 || at < strings.LastIndex(out, "Built:") {
		t.Errorf("the gateway's image is not the last thing built:\n%s", out)
	}

	stubSays(t, log, "fail-gateway", "x")
	code, out, errOut = ygg(t, "sandbox", "build", "--config", config, "--realm", "midgard-react")
	if code != ExitFailed || !strings.Contains(errOut, "building the gateway's image failed") || !strings.Contains(out, "Pulling and building the images for") {
		t.Errorf("a build that fails: exit %d:\n%s%s", code, out, errOut)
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
	wants(t, "with leftovers that this project holds no record of", doctor(),
		"gateway container ygg-gateway-"+rmC+"-aa of run "+rmC+": this project's folder holds no record of that run",
		"another project, or of another copy of this one", "podman rm ygg-gateway-"+rmC+"-aa", "podman network rm ygg-gw-"+rmC)

	// The label alone does not decide: the names have the form that ygg gives.
	stubSays(t, log, "gateways", gatewayJSON([3]string{"my-own-thing", rmC, "exited"}, [3]string{"ygg-gateway-" + rmA + "-aa", rmC, "exited"}))
	stubSays(t, log, "gateway-networks", `[{"name":"my-own-network","labels":{"dev.ouroboric.ygg.gateway":"`+rmC+`"}}]`)
	if out := doctor(); strings.Contains(out, "my-own") || strings.Contains(out, "gateway container ygg-gateway") {
		t.Errorf("a thing with the label and another name is taken for a gateway:\n%s", out)
	}
	stubSays(t, log, "gateways", gatewayJSON([3]string{"ygg-gateway-" + rmC + "-aa", rmC, "exited"}))
	stubSays(t, log, "gateway-networks", networkJSON(rmC))

	w := newRmWorld(t)
	w.add(t, project, rmRun{id: rmC, config: config})
	wants(t, "with leftovers of this project", doctor(),
		"run "+rmC+" left the gateway container ygg-gateway-"+rmC+"-aa (exited); run: ygg run clean",
		"run "+rmC+" left the gateway network ygg-gw-"+rmC+"; run: ygg run clean")

	// A list that the engine does not give is told, and never read as empty.
	stubSays(t, log, "fail-gateway-list", "x")
	wants(t, "with no list", doctor(), "ERROR gateways", "the engine is busy")
	if err := os.Remove(filepath.Join(filepath.Dir(log), "fail-gateway-list")); err != nil {
		t.Fatal(err)
	}

	// What a label says is printed with no control character.
	stubSays(t, log, "left", `[{"Id":"c1c1c1c1c1c1c1","State":"running","Labels":{"dev.ouroboric.ygg.run":"x\u001b[31m","dev.ouroboric.ygg.leaf":"repos/app","com.docker.compose.project":"ygg-p1"}}]`)
	if out := doctor(); strings.Contains(out, "\x1b") || !strings.Contains(out, "c1c1c1c1c1c1") {
		t.Errorf("the run id of a label:\n%q", out)
	}

	// A model that the adapter refuses is told, and is no reason to say that the session gets the credential.
	gatewayAdapters[slices.IndexFunc(gatewayAdapters, func(s agent.Spec) bool { return s.Name == "claude-code" })].Gateway =
		func(schema.Role) (*agent.GatewayNeed, error) { return nil, errors.New("no such model on the lists") }
	out = doctor()
	wants(t, "with a refused model", out, "ERROR gateway: the role builder: no such model on the lists")
	if strings.Contains(out, claude) {
		t.Errorf("a role whose model is refused is said to get the credential:\n%s", out)
	}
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
			"would remove the gateway network ygg-gw-"+rmA+" of run "+rmA, "plan: 1 to stop, 3 to remove", "holds no record of that run",
			"podman network rm ygg-gw-"+rmC)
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
	for state, says := range map[string]string{
		"running": "run this again in ten seconds; if it still runs",
		"paused":  "does not end by itself, and it still holds the credential",
	} {
		log, project, config, _, _ := cleanWorld(t)
		stubSays(t, log, "gateways", gatewayJSON([3]string{container, rmA, state}))
		stubSays(t, log, "gateway-networks", networkJSON(rmA))
		_, out, errOut := clean(t, config, project, "--apply")
		wants(t, "a gateway that is "+state, out+errOut, container+" of run "+rmA+" is "+state, says, "podman rm -f "+container)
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

// A ygg that took the run between the look and the removal keeps its network.
//
// serial: sets YGG_HOME and PATH, and a package variable.
func TestCleanReadsTheLockAgainBeforeAGatewayNetworkGoes(t *testing.T) {
	log, project, config, ended, _ := cleanWorld(t)
	stubSays(t, log, "gateways", gatewayJSON([3]string{"ygg-gateway-" + rmA + "-aa", rmA, "exited"}))
	stubSays(t, log, "gateway-networks", networkJSON(rmA))
	old := runLocked
	t.Cleanup(func() { runLocked = old })
	runLocked = func(dir string) (bool, bool) {
		if dir == ended && len(called(log, "podman rm -i ygg-gateway-")) > 0 {
			return true, true
		}
		return old(dir)
	}
	code, out, errOut := ygg(t, "run", "clean", "--project", project, "--config", config, "--apply")
	if code != ExitFailed || len(called(log, "podman network rm ")) != 0 {
		t.Errorf("exit %d, network removals %q:\n%s%s", code, called(log, "podman network rm "), out, errOut)
	}
	wants(t, "the network that is left", errOut, "ygg-gw-"+rmA, "a ygg may be working on the run now")
}

// run rm takes a run's folder, which is what ties a gateway to its run: it takes nothing while a gateway of the run
// stands, and it is the one command whose removal of a gateway comes before any lock is taken.
//
// serial: sets YGG_HOME and PATH, and a package variable.
func TestRunRmAndAGateway(t *testing.T) {
	const container = "ygg-gateway-" + rmA + "-aa"
	removals := func(log string) []string {
		return slices.Concat(called(log, "podman rm "), called(log, "podman network rm "), called(log, "podman stop "), called(log, "podman pod rm "))
	}
	world := func(t *testing.T, state string) (log, project, config, ended string) {
		t.Helper()
		log, project, config, ended, _ = cleanWorld(t)
		stubSays(t, log, "gateways", gatewayJSON([3]string{container, rmA, state}))
		stubSays(t, log, "gateway-networks", networkJSON(rmA))
		return log, project, config, ended
	}
	rm := func(t *testing.T, project, config string) (int, string) {
		t.Helper()
		code, out, errOut := ygg(t, "run", "rm", rmA, "--project", project, "--config", config, "--apply", "--discard-unpushed")
		return code, out + errOut
	}

	log, project, config, ended := world(t, "exited")
	code, out := rm(t, project, config)
	if code != ExitDone || !gone(t, ended) || len(called(log, "podman rm -i "+container)) != 1 || len(called(log, "podman network rm ygg-gw-"+rmA)) != 1 {
		t.Errorf("a gateway that ended: exit %d, removed %q:\n%s", code, removals(log), out)
	}

	for state, says := range map[string]string{
		"running": "run this again in ten seconds",
		"paused":  "does not end by itself, and it still holds the credential",
	} {
		log, project, config, ended := world(t, state)
		code, out := rm(t, project, config)
		if code == ExitDone || gone(t, ended) || len(removals(log)) != 0 {
			t.Errorf("a gateway that is %s: exit %d, folder gone %v, removed %q:\n%s", state, code, gone(t, ended), removals(log), out)
		}
		wants(t, "a gateway that is "+state, out, says, "podman rm -f "+container, "nothing of it removed")
	}

	// A run whose lock cannot be told may be live: nothing of it goes either.
	log, project, config, ended = world(t, "exited")
	old := runLocked
	runLocked = func(dir string) (bool, bool) {
		if dir == ended {
			return false, false
		}
		return old(dir)
	}
	code, out = rm(t, project, config)
	runLocked = old
	if code == ExitDone || gone(t, ended) || len(removals(log)) != 0 {
		t.Errorf("a lock that cannot tell: exit %d, removed %q:\n%s", code, removals(log), out)
	}

	// The gateway of another run that is live stays.
	log, project, config, ended = world(t, "exited")
	stubSays(t, log, "gateways", gatewayJSON([3]string{"ygg-gateway-" + rmB + "-bb", rmB, "exited"}))
	stubSays(t, log, "gateway-networks", networkJSON(rmB))
	code, out = rm(t, project, config)
	if code != ExitDone || !gone(t, ended) || len(called(log, "podman rm -i ygg-gateway-"))+len(called(log, "podman network rm ")) != 0 {
		t.Errorf("a live run beside it: exit %d, removed %q:\n%s", code, removals(log), out)
	}

	// A gateway that runs for a run that stays holds up no other run's removal.
	log, project, config, ended = world(t, "running")
	stubSays(t, log, "gateways", gatewayJSON([3]string{"ygg-gateway-" + rmC + "-cc", rmC, "running"}))
	stubSays(t, log, "gateway-networks", networkJSON(rmC))
	(&rmWorld{ix: runindex.Open(os.Getenv("YGG_HOME"))}).add(t, project, rmRun{id: rmC, config: config})
	code, out = rm(t, project, config)
	if code != ExitDone || !gone(t, ended) {
		t.Errorf("another run's gateway that runs: exit %d, folder gone %v:\n%s", code, gone(t, ended), out)
	}

	// A removal that fails is an error, and the folder stays.
	for file, thing := range map[string]string{"fail-rm": "gateway container " + container, "fail-network-rm": "gateway network ygg-gw-" + rmA} {
		log, project, config, ended := world(t, "exited")
		stubSays(t, log, "left", "[]")
		stubSays(t, log, "pods", "[]")
		stubSays(t, log, file, "x")
		code, out := rm(t, project, config)
		if code == ExitDone || gone(t, ended) {
			t.Errorf("%s: exit %d, folder gone %v:\n%s", file, code, gone(t, ended), out)
		}
		wants(t, file, out, "couldn't remove the gateway", thing, "nothing of it removed")
	}
}

// The same for a run in its copy, whose folder goes with the copy.
//
// serial: sets YGG_HOME and PATH.
func TestRunRmOfACopyAndItsGateway(t *testing.T) {
	log := stubEngine(t)
	w := newCopyWorld(t)
	stubSays(t, log, "gateways", gatewayJSON([3]string{"ygg-gateway-" + rmA + "-aa", rmA, "running"}))
	stubSays(t, log, "gateway-networks", networkJSON(rmA))
	root := runcopy.Root(w.work, rmA)
	code, out, errOut := ygg(t, "run", "rm", rmA, "--project", w.p, "--config", w.config, "--apply", "--discard-unpushed")
	if code == ExitDone || gone(t, root) || len(called(log, "podman rm "))+len(called(log, "podman network rm ")) != 0 {
		t.Errorf("exit %d, the copy gone %v:\n%s%s", code, gone(t, root), out, errOut)
	}
	wants(t, "the refusal", out+errOut, "podman rm -f ygg-gateway-"+rmA+"-aa", "nothing of it removed")
}
