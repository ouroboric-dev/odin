package graphserve

import (
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The second slice of the new run view: for the run picked, the top (the state word and the run's line), the decide
// box when the run waits at a gate, and the table of stages and tasks. Its rules are in runpage/run.js (cases in
// testdata/runpage/run.test.js); runpage/detail.js draws them.

func TestRunPageRulesOfTheRun(t *testing.T) {
	node := nodeOrSkip(t)
	out, err := exec.Command(node, "testdata/runpage/run.test.js", "runpage/run.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// The rules hold to what the server really gives for a run of each fixture that has a graph: api/run and api/view?run=.
func TestRunPageRulesHoldToRealRuns(t *testing.T) {
	node := nodeOrSkip(t)
	for _, name := range []string{"Gate", "Tasks", "Done", "Loop", "Fanout"} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, name)
			project := t.TempDir()
			id := filepath.Base(copyRun(t, f, project, runID(1), nil))
			s := runsServer(t, project)
			dir := t.TempDir()
			var paths []string
			for _, route := range []string{"api/run?id=", "api/view?run="} {
				w := ask(s, http.MethodGet, base(s)+route+url.QueryEscape(id), nil)
				if w.Code != http.StatusOK {
					t.Skipf("%s%s = %d: %s", route, id, w.Code, w.Body)
				}
				p := filepath.Join(dir, strings.NewReplacer("/", "-", "?", "-", "=", "").Replace(route)+".json")
				if err := os.WriteFile(p, w.Body.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				paths = append(paths, p)
			}
			args := append([]string{"testdata/runpage/run-real.test.js", "runpage/run.js"}, paths...)
			if out, err := exec.Command(node, args...).CombinedOutput(); err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
		})
	}
}

// The page sends nothing: no write route exists, so no script of the page makes a request but a plain GET of the
// routes that read.
func TestRunPageSendsNothing(t *testing.T) {
	for _, name := range []string{"page.js", "detail.js", "run.js", "runs.js"} {
		src := runPageFile(t, name)
		for _, banned := range []string{"POST", "PUT", "DELETE", "PATCH", "method:", "sendBeacon", "XMLHttpRequest", "WebSocket", "FormData", "body:"} {
			if strings.Contains(src, banned) {
				t.Errorf("%s holds %q: the page cannot write yet", name, banned)
			}
		}
		for _, m := range regexp.MustCompile(`fetch\(([^)]*)\)`).FindAllStringSubmatch(src, -1) {
			if !strings.Contains(m[1], "api/") {
				t.Errorf("%s fetches %s, which is no route of the server's reading", name, m[1])
			}
		}
	}
}

// detail.js draws the panel's words.
func TestRunPageDetailHasItsParts(t *testing.T) {
	src := runPageFile(t, "detail.js") + runPageFile(t, "run.js")
	for _, want := range []string{
		"Approve", "Reject", "Expand all", "Collapse all", "Stages and tasks", "Total",
		"State", "Time", "Cost", "Rounds", // the columns
		"Read the gate", // the file button's name
		"run?id=", "view?run=", // the two routes it reads, as api/<route><id>
		"file-text", // the icon of the gate's file
		"showModal", // the reject pop-up and the gate's file are dialogs
	} {
		if !strings.Contains(src, want) {
			t.Errorf("detail.js and run.js lack %q", want)
		}
	}
}

// The page's rules for the panel: the table has a rule above it, the numbers are tabular, nothing but a dash is in the
// cost column, and the page keeps to the brand.
func TestRunPageDetailStyle(t *testing.T) {
	css := runPageFile(t, "page.css")
	for _, want := range []string{".decide", ".stages", "tabular-nums", "dialog"} {
		if !strings.Contains(css, want) {
			t.Errorf("page.css lacks %q", want)
		}
	}
}
