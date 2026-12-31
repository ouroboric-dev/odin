package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// oldForm is what a config from before endpoints also held: the credentials' commands and the list of local models.
const oldForm = "credentials:\n  claude: { command: [op, read, made-up] }\nmodels:\n  file: /srv/models.yaml\n"

// madeOld gives config the form from before endpoints.
func madeOld(t *testing.T, config string) {
	t.Helper()
	body := strings.Replace(read(t, config), claudeEndpoint, "", 1)
	if err := os.WriteFile(config, []byte(oldForm+body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadFactory(config); err == nil || !strings.Contains(err.Error(), "endpoints:") {
		t.Fatalf("the config still loads for a run, or its refusal shows no endpoints: %v", err)
	}
}

// serial: sets YGG_HOME and PATH.
func TestRunCleanAndRmReadAnOldConfig(t *testing.T) {
	log, project, config, ended, _ := cleanWorld(t)
	madeOld(t, config)
	code, out, errOut := ygg(t, "run", "clean", "--project", project, "--config", config, "--apply")
	if code != ExitDone || !strings.Contains(engineCalls(t, log), "podman pod rm "+podOf(rmA)) {
		t.Fatalf("clean: exit %d:\n%s%s", code, out, errOut)
	}
	// With no --config, ygg run rm finds the one that the run recorded.
	if code, out, errOut = ygg(t, "run", "rm", rmA, "--apply"); code != ExitDone || !gone(t, ended) {
		t.Fatalf("rm: exit %d:\n%s%s", code, out, errOut)
	}
}

// The tracker learns that a run is given up, also when only the old form of its config is left.
func TestRunRmTellsTheTrackerOfARunWithAnOldConfig(t *testing.T) {
	t.Parallel()
	dir, adir, _, st := startItem(t, map[string]string{"describe": describeWith(canAll), "get": getAns(), "update": updateAns}, "tracker:\n", "tracker:\n  moves: true\n")
	id := st["id"].(string)
	madeOld(t, st["config_path"].(string))
	code, out, errOut := runItem(t, "rm", id, "--project", dir, "--no-containers", "--apply")
	if code != ExitDone || errOut != "" {
		t.Fatalf("rm: exit %d:\n%s%s", code, out, errOut)
	}
	reqs := requests(t, adir)
	if u := reqs[len(reqs)-1]; u.Op != gungnir.TrackerOpUpdate || momentOf(t, u, id) != "ended: given up" {
		t.Errorf("last request %+v, want the run given up", u)
	}
}

func TestStatusReadsAnOldConfig(t *testing.T) {
	t.Parallel()
	config := filepath.Join(t.TempDir(), "factory.yaml")
	body := oldForm + "roles:\n  planner: { agent: opencode, model: openrouter/made-up/model, images: true, price: { input: 1, output: 2 } }\n" +
		"budget:\n  per_run: { tokens: 100000, turns: 100, usd: 5 }\n  per_day: { tokens: 200000, turns: 200, usd: 10 }\n" +
		"sandbox:\n  engine: unix:///run/es.sock\n"
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &run.State{ConfigPath: config}
	s.Usage.BilledUSD = 1.25
	if got, want := capsLine(s), "this run 0 of 100000 tokens, 0 of 100 turns, $1.2500 billed of $5.0000; today "; !strings.HasPrefix(got, want) {
		t.Errorf("capsLine() = %q, want it to begin with %q", got, want)
	}
	s.Usage.CostEstimated = true // of a cost that nobody billed
	if got, want := capsLine(s), "$1.2500 billed of $5.0000; today "; !strings.Contains(got, want) {
		t.Errorf("capsLine() = %q, want %q in it", got, want)
	}
	s.Usage.BilledEstimated = true
	if got, want := capsLine(s), "$1.2500 (estimated) billed of $5.0000; today "; !strings.Contains(got, want) {
		t.Errorf("capsLine() = %q, want %q in it", got, want)
	}
}

// A redacted report hides each credential of the run's config, and this ygg cannot ask for those of an old one.
func TestReportRedactRefusesAnOldConfig(t *testing.T) {
	t.Parallel()
	dir, config, id := walked(t)
	madeOld(t, config)
	code, out, errOut := redactedReport(t, id, "--project", dir, "--config", config)
	if code != ExitRefused || out != "" || !strings.Contains(errOut, "the report is not written") ||
		!strings.Contains(errOut, "from before endpoints, and this ygg cannot ask for the credentials that it names") {
		t.Errorf("exit %d, out %q, err %q; want 2, no report and the reason", code, out, errOut)
	}
	if strings.Contains(errOut, "made-up") {
		t.Errorf("the refusal repeats the credential's command: %s", errOut)
	}
}

// Nothing starts from an old config.
func TestARunRefusesAnOldConfig(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	madeOld(t, config)
	c := &command{ctx: context.Background()}
	if err := c.learn(config); err == nil {
		t.Error("a command that starts a run took an old config")
	}
	code, out, errOut := ygg(t, "run", "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t))
	if code != ExitRefused || !strings.Contains(errOut, "endpoints:") {
		t.Errorf("run start: exit %d:\n%s%s", code, out, errOut)
	}
}

// Doctor and the graph editor speak for the runs to come, so they refuse what every run refuses.
func TestDoctorAndGraphRefuseAnOldConfig(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	madeOld(t, config)
	if code, out, errOut := ygg(t, "doctor", "--project", dir, "--config", config); code != ExitFailed || !strings.Contains(out, "ERROR config: ") {
		t.Errorf("doctor: exit %d:\n%s%s", code, out, errOut)
	}
	if code, out, errOut := ygg(t, "graph", "--project", dir, "--config", config); code != ExitRefused || !strings.Contains(errOut, "endpoints:") {
		t.Errorf("graph: exit %d:\n%s%s", code, out, errOut)
	}
}

// A new config with an address that no gateway serves is refused for that, and is not called an old one.
func TestReportRedactOfANewConfigSaysWhatIsWrong(t *testing.T) {
	t.Parallel()
	dir, config, id := walked(t)
	put(t, config, claudeEndpoint+"  mine: { url: 'http://[::1]:8080/v1', paid: false }\n"+strings.Replace(read(t, config), claudeEndpoint, "", 1))
	code, out, errOut := redactedReport(t, id, "--project", dir, "--config", config)
	if code != ExitRefused || out != "" || !strings.Contains(errOut, "endpoints.mine.url: an IPv6 address is not served") || strings.Contains(errOut, "from before endpoints") {
		t.Errorf("exit %d, out %q, err %q; want the reason", code, out, errOut)
	}
}

// A config on a pipe can be read once, and a run reads it more often. One with endpoints is refused for its place.
func TestARunOfAConfigOnAPipe(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	body := read(t, config)
	if !strings.Contains(body, "endpoints:") {
		body = claudeEndpoint + body
	}
	code, out, errOut := ygg(t, "run", "start", "--disposable-clone", "--project", dir, "--config", pipe(t, body), "--graph", toyRealm(t))
	if code != ExitRefused || !strings.Contains(errOut, "may only be named in a config file whose place can be checked") {
		t.Errorf("exit %d:\n%s%s", code, out, errOut)
	}
}
