package graphserve

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"

	"github.com/ouroboric-dev/odin/internal/nodetest"
)

// The run view lives in runpage/. These tests hold its first slice: the bar, the run list in five foldable groups,
// and an empty panel on the right.

func runPageServer(t *testing.T) *Server {
	t.Helper()
	return newServer(t, Options{Config: &schema.Factory{}})
}

func pageOf(t *testing.T, s *Server) string {
	t.Helper()
	return get(t, s, "/g/"+s.key+"/").Body.String()
}

func TestRunPageIsServed(t *testing.T) {
	s := runPageServer(t)
	body := pageOf(t, s)
	if !strings.Contains(body, "<title>Ouroboric</title>") {
		t.Errorf("the run view is served: %.200s", body)
	}
	for _, name := range []string{"runs.js", "mode.js", "page.js", "page.css", "tokens.css", "logo/logo.svg", "fonts/Inter-Regular.woff2"} {
		w := get(t, s, "/g/"+s.key+"/a/"+name)
		if w.Body.Len() == 0 {
			t.Errorf("a/%s is empty", name)
		}
	}
	// The old page's script is gone.
	if w := ask(s, "GET", "/g/"+s.key+"/a/watch.js", nil); w.Code != 404 {
		t.Errorf("a/watch.js on the new page = %d, want 404", w.Code)
	}
	// The page file itself is never an asset.
	if w := ask(s, "GET", "/g/"+s.key+"/a/page.html", nil); w.Code != 404 {
		t.Errorf("a/page.html = %d, want 404", w.Code)
	}
}

func runPageFile(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(Assets(), name)
	if err != nil {
		t.Fatalf("Assets() has no %s: %v", name, err)
	}
	return string(b)
}

// The page holds the bar and the list, and nothing of the later slices.
func TestRunPageHasTheBarAndTheList(t *testing.T) {
	html := pageOf(t, runPageServer(t))
	for _, want := range []string{
		`id="menu-button"`, `aria-label="Menu"`, // the menu icon
		`logo/logo`,   // the logo
		`id="counts"`, // "2 need you · 1 failed"
		`id="settings-button"`, `aria-label="Settings"`,
		`id="run-groups"`,             // the left list
		`id="detail"`,                 // the empty panel
		`name="mode"`, `value="dark"`, // the mode, three icon buttons
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	for _, later := range []string{"decide", "<table", "reject", "approve"} {
		if strings.Contains(strings.ToLower(html), later) {
			t.Errorf("the page holds %q, which is not in this slice", later)
		}
	}
	if regexp.MustCompile(`(?i)<style|<script[^>]*>[^<]|\son[a-z]+=|style=`).MatchString(html) {
		t.Error("the page has inline script or style; its policy allows only its own files")
	}
	if m := regexp.MustCompile(`(?:src|href)="(?:https?:)?//`).FindString(html); m != "" {
		t.Errorf("the page loads %s from elsewhere", m)
	}
}

func TestRunPageStyleKeepsTheBrand(t *testing.T) {
	css := runPageFile(t, "page.css")
	for _, banned := range []string{"opacity", "filter", "gradient", "rgba(", "backdrop-filter", "Cinzel", "Literata", "Noto Sans Runic", "box-shadow: 0"} {
		if strings.Contains(css, banned) {
			t.Errorf("page.css uses %q: the page has no opacity, filter, gradient, translucent panel, serif or rune", banned)
		}
	}
	if m := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`).FindString(css); m != "" {
		t.Errorf("page.css names the colour %s; a colour comes from a token", m)
	}
	if strings.Contains(css, "@media (max-width") || strings.Contains(css, "@media (min-width") {
		t.Error("the page is fluid and has no breakpoint")
	}
}

// brandCopyScript is the umbrella's scripts/tokens-copy.sh, seen from this package when Odin is checked out in the
// umbrella (products/yggdrasil/engine/odin). A standalone checkout does not have it.
const brandCopyScript = "../../../../../../scripts/tokens-copy.sh"

// tokens.css is the copy tokens-copy.sh writes, and is current with the brand's source, when the umbrella's script is
// there; else the check is skipped, as the script cannot run.
func TestRunPageTokensAreTheBrandsCopy(t *testing.T) {
	if _, err := os.Stat(brandCopyScript); err != nil {
		t.Skip("tokens-copy.sh is not here: " + brandCopyScript)
	}
	abs, err := filepath.Abs("runpage/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), "bash", brandCopyScript, "--check", abs).CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && exit.ExitCode() == 2:
		t.Skipf("the script refuses its source (an older script than the adopted tokens?): %s", out)
	default:
		t.Errorf("runpage/tokens.css is not the current copy: %v\n%s", err, out)
	}
}

// runs.js holds the rules of the list: which group a run is in, the counts of the bar, the tab's title and the words
// of a row. Its cases are in testdata/runpage/runs.test.js, run by node.
func TestRunPageRulesOfTheList(t *testing.T) {
	node := nodetest.Node(t)
	out, err := exec.Command(node, "testdata/runpage/runs.test.js", "runpage/runs.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// page.js writes the words of each row again every second, from the row's own list entry, also when two entries
// share an id. Its case is in testdata/runpage/page.test.js, run by node.
func TestRunPageRowsKeepTheirOwnEntry(t *testing.T) {
	node := nodetest.Node(t)
	out, err := exec.Command(node, "testdata/runpage/page.test.js", "runpage/page.js", "runpage/runs.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// The scripts: mode.js runs at once, in the head, so the page is never drawn in the other mode; the others wait for the
// body (defer), since they read it.
func TestRunPageScriptsWaitForTheBody(t *testing.T) {
	html := pageOf(t, runPageServer(t))
	tags := regexp.MustCompile(`<script[^>]*>`).FindAllString(html, -1)
	want := map[string]bool{"a/mode.js": false, "a/motion.js": false, "a/runs.js": true, "a/clean.js": true, "a/serpent.js": true, "a/run.js": true, "a/layout.js": true, "a/map.js": true, "a/mapview.js": true, "a/detail.js": true, "a/page.js": true}
	if len(tags) != len(want) {
		t.Fatalf("the page has %d script tags, want %d: %v", len(tags), len(want), tags)
	}
	for _, tag := range tags {
		m := regexp.MustCompile(`src="([^"]+)"`).FindStringSubmatch(tag)
		if m == nil {
			t.Fatalf("a script with no src: %s", tag)
		}
		deferred, ok := want[m[1]]
		if !ok {
			t.Errorf("the page loads %s", m[1])
		} else if got := strings.Contains(tag, " defer"); got != deferred {
			t.Errorf("%s: defer is %v, want %v", m[1], got, deferred)
		}
	}
}

// The delete of a run (run-cleaning spec §3.5, RC-T06): the picked row's delete asks for the level, reads api/clean-plan
// then and only then, shows a refusal in words with no confirm or the size and a confirm that POSTs exactly {id, level,
// discard_unpushed}, offers the discard of unpushed work only as the person's own tick, and follows the clean to its end.
// Its cases are in testdata/runpage/clean.test.js, run by node against clean.js, runs.js and page.js.
func TestRunPageDeletes(t *testing.T) {
	node := nodetest.Node(t)
	out, err := exec.Command(node, "testdata/runpage/clean.test.js", "runpage/clean.js", "runpage/runs.js", "runpage/page.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// The delete's icon is the brand's trash, a template of the page cloned by page.js, never markup a script writes.
func TestRunPageHasTheTrashIcon(t *testing.T) {
	html := pageOf(t, runPageServer(t))
	m := regexp.MustCompile(`(?s)<template id="trash">(.*?)</template>`).FindStringSubmatch(html)
	if m == nil {
		t.Fatal("page.html has no <template id=\"trash\">")
	}
	for _, d := range []string{`<path d="M10 11v6"/>`, `<path d="M14 11v6"/>`, `<path d="M3 6h18"/>`} {
		if !strings.Contains(m[1], d) {
			t.Errorf("the trash template is not the brand's trash.svg: it lacks %s", d)
		}
	}
	if !strings.Contains(m[1], `aria-hidden="true"`) {
		t.Error("the trash icon is not aria-hidden: the button carries the name")
	}
}

// The page asks once whether its server has the delete's routes, with GET api/clean-log and no id, which walks nothing:
// the graph editor's server, which has none, answers a plain 404 there and for api/clean-plan; the dashboard answers
// its own 404 with a JSON error, before any lookup. clean.js's routes reads the one from the other.
func TestRunPageDeleteRoutesProbe(t *testing.T) {
	s := runPageServer(t)
	for _, route := range []string{"api/clean-log", "api/clean-log?id=" + runID(1), "api/clean-plan?id=" + runID(1) + "&level=run"} {
		w := ask(s, http.MethodGet, "/g/"+s.key+"/"+route, nil)
		var body struct{ Error string }
		if w.Code != http.StatusNotFound || json.Unmarshal(w.Body.Bytes(), &body) == nil {
			t.Errorf("the editor's %s = %d %q, want a plain 404", route, w.Code, w.Body)
		}
	}
	x := newDashboard(t)
	w := dask(x.d, http.MethodGet, x.runs("example-studio")+"api/clean-log", nil)
	var body struct{ Error string }
	if w.Code != http.StatusNotFound || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Error == "" {
		t.Errorf("the dashboard's api/clean-log with no id = %d %q, want its JSON 404", w.Code, w.Body)
	}
	if !strings.Contains(runPageFile(t, "clean.js"), "'api/clean-log'") {
		t.Error("clean.js does not probe api/clean-log")
	}
}
