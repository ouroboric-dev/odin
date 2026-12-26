package cli

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// uiToy is a run of the toy realms with the web leaf declaring a user interface, and the lead graph holding the UI
// design stage and its gate: it is stopped at ui-gate.
func uiToy(t *testing.T) (dir, id string) {
	t.Helper()
	realms := t.TempDir()
	if err := os.CopyFS(realms, os.DirFS(realmsDir(t))); err != nil {
		t.Fatal(err)
	}
	change := func(name, old, new string) {
		t.Helper()
		p := filepath.Join(realms, "midgard-toy", name)
		b, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(b), old) {
			t.Fatalf("%s: %v; it lacks %q", p, err, old)
		}
		if err := os.WriteFile(p, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	change("pack.yaml", "leaf:\n", "design_input: true\nleaf:\n  ui: true\n")
	change("graph.yaml", "  - { id: plan, kind: agent,", "  - { id: ui-design, kind: agent, role: planner, prompt: prompts/ui-design.md, scratch: true, when: ui-realm, input: [spec, design_input, rejection], output: ygg.ui/v1 }\n"+
		"  - { id: ui-gate, kind: gate, gate: ui, reruns: ui-design }\n  - { id: ui-docs, kind: publish, from: ui-design, to: docs }\n  - { id: plan, kind: agent,")
	if err := os.WriteFile(filepath.Join(realms, "midgard-toy", "prompts", "ui-design.md"), []byte("Design the interface.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile("../../testdata/realms-scripts/gallery.yaml")
	if err != nil {
		t.Fatal(err)
	}
	design := "    - result: { status: ok, summary: designed the screens, usage: { in: 1000, out: 100, turns: 2 }, output: '" + galleryUIDesign + "' }\n"
	steps := strings.Replace(string(script), "steps:\n", "steps:\n  ui-design:\n"+design+design, 1)
	s := writeFile(t, "script.yaml", steps)
	config := writeFile(t, "factory.yaml", withJournal(t, "mode: key-points\nroles:\n  planner: { agent: scripted, model: none, options: { script: "+s+" } }\n  implementer: { agent: scripted, model: none, options: { script: "+s+" } }\n"+
		"budget:\n  per_run: { tokens: 1000000, turns: 1000 }\n  per_day: { tokens: 2000000, turns: 2000 }\nrealms:\n  dir: "+realms+"\ngraphs:\n  dir: "+realms+"\n"))
	input, err := filepath.Abs("../../testdata/design-input")
	if err != nil {
		t.Fatal(err)
	}
	dir = treetest.Project(t)
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", "midgard-toy", "--design", input, "--brief", writeFile(t, "brief.md", "Build the toy product.\n"))
	if code != ExitStopped {
		t.Fatalf("run: exit %d:\n%s%s", code, out, errOut)
	}
	id = runID(t, dir)
	code, out, errOut = ygg(t, "run", "approve", id, "design-gate", "--project", dir)
	if code != ExitStopped || !strings.Contains(out, "stopped at approval point ui-gate") || !strings.Contains(out, "ygg run review "+id+" ui-gate") {
		t.Fatalf("approve: exit %d:\n%s%s", code, out, errOut)
	}
	return dir, id
}

// chooseOnThePage serves the review with ygg run review, saves choices on it as the page does, and stops the server.
func chooseOnThePage(t *testing.T, dir, id, choices string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	read, write := io.Pipe()
	var errOut strings.Builder
	exit := make(chan int, 1)
	go func() {
		code := Main(ctx, []string{"run", "review", id, "ui-gate", "--project", dir}, write, &errOut)
		write.Close()
		exit <- code
	}()
	address := make(chan string, 1)
	go func() {
		lines := bufio.NewScanner(read)
		for lines.Scan() {
			if m := regexp.MustCompile(`http://127\.0\.0\.1:[0-9]+/r/[0-9a-f]+/`).FindString(lines.Text()); m != "" {
				address <- m
			}
		}
		close(address)
	}()
	var page string
	select {
	case page = <-address:
	case <-time.After(30 * time.Second):
		t.Fatal("ygg run review printed no address")
	}
	if page == "" {
		t.Fatalf("ygg review: exit %d: %s", <-exit, errOut.String())
	}
	u, err := url.Parse(page)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", page+"save", strings.NewReader(choices))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "http://"+u.Host)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Ygg-Token", strings.Split(u.Path, "/")[2])
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("save = %d %s", res.StatusCode, body)
	}
	cancel()
	select {
	case code := <-exit:
		if code != ExitDone {
			t.Errorf("ygg review: exit %d: %s", code, errOut.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("ygg run review did not stop")
	}
	// The key is the operator's alone: nothing of the run holds it.
	key := strings.Split(u.Path, "/")[2]
	filepath.WalkDir(run.Dir(dir, id), func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), key) {
				t.Errorf("%s holds the page's key", p)
			}
		}
		return nil
	})
}

const (
	screensApproved = `{"verdict": "approve", "screens": [{"id": "home", "verdict": "approve", "reason": "Keep the grid."}, {"id": "gallery", "verdict": "approve"}]}`
	screenToChange  = `{"verdict": "change", "screens": [{"id": "home", "verdict": "change", "reason": "Too dense."}, {"id": "gallery", "verdict": "approve"}]}`
)

// ygg run review saves the owner's choices; ygg run approve and ygg run reject read them, and each refuses the file of the other.
func TestApproveAndRejectReadTheChoicesSavedOnTheReviewPage(t *testing.T) {
	t.Parallel()
	dir, id := uiToy(t)
	chooseOnThePage(t, dir, id, screenToChange)
	if code, _, errOut := ygg(t, "run", "approve", id, "ui-gate", "--project", dir); code != ExitRefused || !strings.Contains(errOut, "ygg run reject "+id+" ui-gate") {
		t.Fatalf("approve over a change: exit %d: %s", code, errOut)
	}
	code, out, errOut := ygg(t, "run", "reject", id, "ui-gate", "--project", dir)
	if code != ExitStopped || !strings.Contains(out, "choices saved in") || !strings.Contains(out, "stopped at approval point ui-gate") {
		t.Fatalf("reject: exit %d:\n%s%s", code, out, errOut)
	}
	// The new design has no choice saved: a rejection needs one, or a reason.
	if code, _, errOut = ygg(t, "run", "reject", id, "ui-gate", "--project", dir); code != ExitRefused || !strings.Contains(errOut, "reason") {
		t.Fatalf("reject with nothing: exit %d: %s", code, errOut)
	}
	chooseOnThePage(t, dir, id, screensApproved)
	if code, _, errOut = ygg(t, "run", "reject", id, "ui-gate", "--project", dir); code != ExitRefused || !strings.Contains(errOut, "ygg run approve "+id+" ui-gate") {
		t.Fatalf("reject over an approval: exit %d: %s", code, errOut)
	}
	code, out, errOut = ygg(t, "run", "approve", id, "ui-gate", "--project", dir)
	if code != ExitDone || !strings.Contains(out, "choices saved in") {
		t.Fatalf("approve: exit %d:\n%s%s", code, out, errOut)
	}
	m, _ := filepath.Glob(filepath.Join(dir, "docs/2-engineering/ui/*-gallery/ui.md"))
	if len(m) != 1 {
		t.Fatalf("ui.md: %q", m)
	}
	if md, _ := os.ReadFile(m[0]); !strings.Contains(string(md), "- ui-r2-screen-home: Screen home, approved: Keep the grid.") {
		t.Errorf("ui.md lacks the choice:\n%s", md)
	}
}

// A note or a reason that says the opposite of the saved choices is refused: only a decisions file the operator names
// overrides them, and ygg says it left them. A note that agrees with them is taken, and ygg says so too.
func TestOnlyANamedDecisionsFileOverridesTheSavedVerdict(t *testing.T) {
	t.Parallel()
	dir, id := uiToy(t)
	chooseOnThePage(t, dir, id, screenToChange)
	for name, args := range map[string][]string{"a note": {"--note", "Approved after a call."}, "an empty note": {"--note", ""}} {
		code, _, errOut := ygg(t, append([]string{"run", "approve", id, "ui-gate", "--project", dir}, args...)...)
		if code != ExitRefused || !strings.Contains(errOut, "--decisions") {
			t.Fatalf("approve with %s over a send-back: exit %d: %s", name, code, errOut)
		}
	}
	file := writeFile(t, "decisions.json", `{"decisions": [{"id": "after-the-call", "text": "Approved after a call."}]}`)
	code, out, errOut := ygg(t, "run", "approve", id, "ui-gate", "--project", dir, "--decisions", file)
	if code != ExitDone || !strings.Contains(errOut, "were not used") {
		t.Fatalf("approve: exit %d:\n%s%s", code, out, errOut)
	}

	dir, id = uiToy(t)
	chooseOnThePage(t, dir, id, screensApproved)
	if code, _, errOut = ygg(t, "run", "reject", id, "ui-gate", "--project", dir, "--reason", "No."); code != ExitRefused || !strings.Contains(errOut, "--decisions") {
		t.Fatalf("reject with a reason over an approval: exit %d: %s", code, errOut)
	}
	code, out, errOut = ygg(t, "run", "approve", id, "ui-gate", "--project", dir, "--note", "Go.")
	if code != ExitDone || !strings.Contains(errOut, "were not used") {
		t.Fatalf("approve with a note over an approval: exit %d:\n%s%s", code, out, errOut)
	}
}

func TestReviewRefusesWhatHasNoPageAndExportsOne(t *testing.T) {
	t.Parallel()
	dir, id := uiToy(t)
	file := filepath.Join(t.TempDir(), "review.html")
	for name, args := range map[string][]string{
		"another gate":   {"run", "review", id, "design-gate", "--project", dir},
		"no gate":        {"run", "review", id, "--project", dir},
		"no run":         {"run", "review", "20261015-090000-a1b2c3", "ui-gate", "--project", dir},
		"a path as id":   {"run", "review", "../..", "ui-gate", "--project", dir},
		"a port and out": {"run", "review", id, "ui-gate", "--project", dir, "--port", "8000", "--export", file},
		"a bad port":     {"run", "review", id, "ui-gate", "--project", dir, "--port", "70000"},
	} {
		if code, _, errOut := ygg(t, args...); code != ExitRefused {
			t.Errorf("%s: exit %d: %s", name, code, errOut)
		}
	}
	if code, out, errOut := ygg(t, "run", "review", id, "ui-gate", "--project", dir, "--export", file); code != ExitDone || !strings.Contains(out, file) {
		t.Fatalf("export: exit %d:\n%s%s", code, out, errOut)
	}
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), "srcdoc=") {
		t.Errorf("the exported page: %v", err)
	}
	// An export never writes over a file.
	if code, _, _ := ygg(t, "run", "review", id, "ui-gate", "--project", dir, "--export", file); code != ExitRefused {
		t.Errorf("a second export: exit %d", code)
	}
	if s, err := run.LoadState(run.Dir(dir, id)); err != nil || s.Pending != "ui-gate" {
		t.Errorf("reviewing moved the run: %+v, %v", s, err)
	}
}
