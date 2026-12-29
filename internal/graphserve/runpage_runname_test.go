package graphserve

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/nodetest"
)

// The run list shows entry.name with the run id, finds a run by its reference (and name, title and id), lists two runs
// of one reference each with its own title and id, and sets a name as text. Its cases are in
// testdata/runpage/runname.test.js and runs.test.js, run by node.
func TestRunListShowsNameAndFindsByReference(t *testing.T) {
	node := nodetest.Node(t)
	out, err := exec.Command(node, "testdata/runpage/runname.test.js", "runpage/page.js", "runpage/runs.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	out, err = exec.Command(node, "testdata/runpage/runs.test.js", "runpage/runs.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	html := pageOf(t, runPageServer(t))
	if !strings.Contains(html, `type="search"`) || !strings.Contains(html, `id="run-filter"`) || !strings.Contains(html, `aria-label="Filter runs`) {
		t.Errorf("the page has no labelled search input")
	}
	if strings.Contains(strings.ToLower(html), "rename") {
		t.Error("the page has a rename")
	}
}
