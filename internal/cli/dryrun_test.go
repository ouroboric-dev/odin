package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// --dry-run says where each step would be served and leaves nothing: no copy, no run folder, no container, and no
// credential's command has run. In a copy of the project and in the project itself.
//
// serial: sets HOME, YGG_HOME and XDG_RUNTIME_DIR.
func TestDryRunStartsNothing(t *testing.T) {
	ownRuntime(t)
	work := workFolder(t)
	dir, _ := leafProject(t, nil)
	mark := filepath.Join(t.TempDir(), "asked")
	config, graph := servedConfig(t, mark), sandboxGraph(t)
	before := runFolder(t, dir)
	for _, place := range [][]string{nil, {"--disposable-clone"}} {
		args := append([]string{"--project", dir, "--config", config, "--graph", graph, "--serve", "home", "--dry-run"}, place...)
		code, out, errOut, box := yggServed(t, args...)
		if code != ExitDone || !strings.Contains(out, "glimmer") || !strings.Contains(out, "home") || !strings.Contains(out, "Nothing was started. This looked only at the config, the steps of the graph, their places, and the hosts that the realms of the project open.") {
			t.Errorf("%v: exit %d:\n%s%s", place, code, out, errOut)
		}
		if strings.Contains(out, "started in") || strings.Contains(out, "run: ") {
			t.Errorf("%v: it speaks of a run:\n%s", place, out)
		}
		if _, err := os.Lstat(runcopy.Copies(work)); err == nil {
			t.Errorf("%v: a copy was begun", place)
		}
		if after := runFolder(t, dir); len(after) != len(before) {
			t.Errorf("%v: the project has %d files, and had %d", place, len(after), len(before))
		}
		if len(box.Ups) != 0 {
			t.Errorf("%v: %d containers came up", place, len(box.Ups))
		}
		if _, err := os.Stat(mark); err == nil {
			t.Fatalf("%v: the credential's command ran", place)
		}
	}

	// What refuses a run refuses its dry run.
	if code, _, errOut, _ := yggServed(t, "--project", dir, "--config", config, "--graph", graph, "--dry-run"); code != ExitRefused || !strings.Contains(errOut, "home and rack serve it") {
		t.Errorf("a step with no place: exit %d:\n%s", code, errOut)
	}
	text := read(t, config) // both steps are at glimmer, and the run file has an entry for one
	i := strings.Index(text, "  planner: ")
	both := writeFile(t, "factory.yaml", text[:i]+"  planner: { agent: opencode, model: glimmer }"+text[i+strings.Index(text[i:], "\n"):])
	some := writeFile(t, "run.yaml", "steps: { build: home }\n")
	if code, out, errOut, _ := yggServed(t, "--project", dir, "--config", both, "--graph", graph, "--serve", some, "--dry-run"); code != ExitRefused ||
		!strings.Contains(errOut, "design: opencode with glimmer. home and rack serve it, and the run file has no entry for this step") || strings.Contains(out, "SERVED AT") {
		t.Errorf("a step that the run file does not reach: exit %d:\n%s%s", code, out, errOut)
	}
	if code, _, errOut, _ := yggServed(t, "--project", dir, "--config", config, "--graph", graph, "--serve", "home", "--json"); code != ExitRefused || !strings.Contains(errOut, "--dry-run") {
		t.Errorf("--json alone: exit %d:\n%s", code, errOut)
	}
	open := filepath.Join(t.TempDir(), "open")
	if err := os.CopyFS(open, os.DirFS(graph)); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(open, "pack.yaml"), strings.Replace(read(t, filepath.Join(open, "pack.yaml")), "egress: [", "egress: [models.example, ", 1))
	if code, out, errOut, _ := yggServed(t, "--project", dir, "--config", config, "--graph", open, "--serve", "home", "--dry-run"); code != ExitRefused ||
		!strings.Contains(errOut, "the realm toy-sandbox opens the host of endpoints.rack ") || strings.Contains(out+errOut, "models.example") {
		t.Errorf("a realm that opens the host of an endpoint: exit %d:\n%s%s", code, out, errOut)
	}

	// The run itself prints the same table.
	_, dry, _, _ := yggServed(t, "--project", dir, "--config", config, "--graph", graph, "--serve", "home", "--dry-run")
	_, out, errOut, _ := yggServed(t, "--project", dir, "--config", config, "--graph", graph, "--serve", "home", "--disposable-clone")
	from, to := strings.Index(dry, "The steps of "), strings.Index(dry, "Nothing was started.")
	if from < 0 || to < from || !strings.Contains(out, dry[from:to]) {
		t.Errorf("the run says:\n%s%s\nand its dry run:\n%s", out, errOut, dry)
	}
}

// serial: sets HOME and YGG_HOME.
func TestTheTableAsData(t *testing.T) {
	workFolder(t)
	dir, _ := leafProject(t, nil)
	code, out, errOut, _ := yggServed(t, "--project", dir, "--config", servedConfig(t, filepath.Join(t.TempDir(), "asked")), "--graph", sandboxGraph(t), "--serve", "rack", "--dry-run", "--json")
	type row struct {
		Step      string   `json:"step"`
		Agent     string   `json:"agent"`
		Model     string   `json:"model"`
		Endpoint  string   `json:"endpoint"`
		SentModel string   `json:"sent_model"`
		Context   int      `json:"context"`
		Output    int      `json:"output"`
		Billed    *bool    `json:"billed_by_use"`
		Private   bool     `json:"private"`
		Also      []string `json:"also_served_by"`
		AtOnce    int      `json:"sessions_at_once"`
	}
	var got struct {
		Graph string `json:"graph"`
		Steps []row  `json:"steps"`
	}
	if err := json.Unmarshal([]byte(out), &got); code != ExitDone || err != nil {
		t.Fatalf("exit %d, %v:\n%s%s", code, err, out, errOut)
	}
	i := slices.IndexFunc(got.Steps, func(s row) bool {
		return s.Agent == "opencode"
	})
	if i < 0 || got.Graph == "" {
		t.Fatalf("no step of opencode in:\n%s", out)
	}
	if s := got.Steps[i]; s.Model != "glimmer" || s.Endpoint != "rack" || s.SentModel != "glimmer-fp16" || s.Context != 16384 || s.Output != 2048 ||
		s.Billed == nil || *s.Billed || !s.Private || !slices.Equal(s.Also, []string{"home"}) || s.AtOnce != 1 {
		t.Errorf("the step is %+v", s)
	}
}
