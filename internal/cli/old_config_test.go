package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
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
	// The lines that take the place of the old ones can be copied, as from the refusal of a run.
	_, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
	_, _, errOut := ygg(t, "run", "--project", dir, "--config", config, "--graph", toyRealm(t), "--disposable-clone")
	lines := "\n  endpoints:\n    claude:\n      credential: {command: [<program>, <argument>]}\n  models: gone, "
	if !strings.Contains(out, lines) || !strings.Contains(errOut, lines) {
		t.Errorf("no\n%s\nin what doctor says:\n%s\nor the run:\n%s", lines, out, errOut)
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

// before makes the run id of dir one that the ygg from before endpoints started: its run.json lacks what only a start of this
// one writes, and where the steps are.
func before(t *testing.T, dir, id string) {
	t.Helper()
	path := filepath.Join(run.Dir(dir, id), "run.json")
	var s map[string]any
	if err := json.Unmarshal([]byte(read(t, path)), &s); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"since_endpoints", "steps", "serve", "endpoints"} {
		delete(s, key)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	put(t, path, string(b))
}

// The records of a run from before endpoints can hold what only its config of then named. So the run decides, and not the
// config of today, also when this ygg took it up.
func TestReportRedactRefusesARunFromBeforeEndpoints(t *testing.T) {
	t.Parallel()
	const why = "is from before endpoints, and its records can hold credentials that only a config of that time named, which this ygg cannot ask for"
	refused := func(t *testing.T, want, not string, args ...string) {
		t.Helper()
		code, out, errOut := redactedReport(t, args...)
		if code != ExitRefused || out != "" || !strings.Contains(errOut, "the report is not written: ") || !strings.Contains(errOut, why) ||
			!strings.Contains(errOut, want) || strings.Contains(errOut, not) {
			t.Errorf("%v: exit %d, out %q, err %q; want 2, no report, and %q", args, code, out, errOut, want)
		}
	}
	const old, both = "The ygg from before endpoints can still write it", "This ygg has taken the run up since, so the one from before endpoints cannot read it either"
	t.Run("a new config", func(t *testing.T) {
		t.Parallel()
		dir, config, id := walked(t)
		before(t, dir, id)
		refused(t, old, both, id, "--project", dir)
		refused(t, old, both, id, "--project", dir, "--config", config)
		refused(t, old, both, "--project", dir) // the newest
	})
	t.Run("taken up again", func(t *testing.T) {
		t.Parallel()
		dir, config := project(t, "script.yaml", "mode: step-by-step\n")
		if code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t)); code != ExitStopped {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		id := runID(t, dir)
		before(t, dir, id)
		s, err := run.LoadState(run.Dir(dir, id))
		if err != nil {
			t.Fatal(err)
		}
		if code, out, errOut := ygg(t, "run", "approve", id, s.Pending, "--project", dir); code != ExitStopped && code != ExitDone {
			t.Fatalf("approve: exit %d:\n%s%s", code, out, errOut)
		}
		if s, err = run.LoadState(run.Dir(dir, id)); err != nil || s.Steps == nil {
			t.Fatalf("run.json has no steps after it was taken up: %v", err)
		}
		refused(t, both, old, id, "--project", dir)
		refused(t, both, old, id, "--project", dir, "--config", config)
	})
	t.Run("a run of this ygg", func(t *testing.T) {
		t.Parallel()
		dir, _, id := walked(t)
		if code, out, errOut := redactedReport(t, id, "--project", dir); code != ExitDone || !strings.Contains(out, "# ygg evidence: run "+id) || errOut != "" {
			t.Errorf("exit %d:\n%s%s", code, out, errOut)
		}
	})
	t.Run("a run.json that nobody can read", func(t *testing.T) {
		t.Parallel()
		dir, config, id := walked(t)
		put(t, filepath.Join(run.Dir(dir, id), "run.json"), "{")
		code, out, errOut := redactedReport(t, id, "--project", dir, "--config", config)
		if code != ExitRefused || out != "" || !strings.Contains(errOut, "whether the run is from before endpoints is unknown") {
			t.Errorf("exit %d, out %q, err %q; want 2, no report and the reason", code, out, errOut)
		}
	})
}

// Only a line break of the refusal itself breaks the line: one in the path of the config or in the name of a role
// stays on its line, and so does all that a refusal repeats of a file that is no YAML.
func TestARefusedConfigBreaksNoLineByItsWords(t *testing.T) {
	t.Parallel()
	const role = "roles:\n  %s: { agent: claude-code, model: opus, images: true }\n"
	for name, c := range map[string]struct {
		file, body string
		lines      bool // of the refusal's own
	}{
		"a role":   {"factory.yaml", fmt.Sprintf(role, strconv.Quote(foreign)), true},
		"the path": {foreign + ".yaml", fmt.Sprintf(role, "planner"), true},
		"no YAML":  {foreign + ".yaml", "roles: [\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, _ := project(t, "script.yaml", "")
			config := filepath.Join(t.TempDir(), c.file)
			put(t, config, c.body)
			_, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
			onOneLine(t, name, out)
			if strings.Contains(out, "\n  OK    said") {
				t.Errorf("a word of the config breaks the line:\n%s", out)
			}
			if got := strings.Contains(out, "\n  endpoints:\n    <endpoint>:\n"); got != c.lines {
				t.Errorf("the lines to copy: %v, want %v, in\n%s", got, c.lines, out)
			}
		})
	}
}
