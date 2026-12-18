package graphserve

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// The new run view lives in runpage/, beside page/, and is served only when Options.RunPage is set (the flag
// --new-page of ygg graph). The old page and its tests are not touched. These tests hold the slice: the bar, the run
// list in five foldable groups, and an empty panel on the right.

func runPageServer(t *testing.T, on bool) *Server {
	t.Helper()
	return newServer(t, Options{Config: &schema.Factory{}, RunPage: on})
}

func pageOf(t *testing.T, s *Server) string {
	t.Helper()
	return get(t, s, "/g/"+s.key+"/").Body.String()
}

func TestRunPageIsOffByDefault(t *testing.T) {
	body := pageOf(t, runPageServer(t, false))
	if !strings.Contains(body, "<title>Graph editor</title>") {
		t.Error("without the flag the old page is served")
	}
}

func TestRunPageServedWithTheFlag(t *testing.T) {
	s := runPageServer(t, true)
	body := pageOf(t, s)
	if !strings.Contains(body, "<title>Ouroboric</title>") {
		t.Errorf("with the flag the new page is served: %.200s", body)
	}
	for _, name := range []string{"runs.js", "mode.js", "page.js", "page.css", "tokens.css", "logo/logo.svg", "fonts/Inter-Regular.woff2"} {
		w := get(t, s, "/g/"+s.key+"/a/"+name)
		if w.Body.Len() == 0 {
			t.Errorf("a/%s is empty", name)
		}
	}
	// The new page's files are not the old page's: the old page's script is not served by the new.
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
	b, err := fs.ReadFile(RunPageAssets(), name)
	if err != nil {
		t.Fatalf("RunPageAssets() has no %s: %v", name, err)
	}
	return string(b)
}

// The page holds the bar and the list, and nothing of the later slices.
func TestRunPageHasTheBarAndTheList(t *testing.T) {
	html := pageOf(t, runPageServer(t, true))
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

// tokens.css is the copy tokens-copy.sh writes, and is current with the brand's source, when the brand repo is at
// the place the script lives (a sibling checkout); else the check is skipped, as the script cannot run.
func TestRunPageTokensAreTheBrandsCopy(t *testing.T) {
	script := os.Getenv("TOKENS_COPY_SCRIPT")
	if script == "" {
		home, _ := os.UserHomeDir()
		script = filepath.Join(home, "brunogbv/ouroboric/ouroboric/scripts/tokens-copy.sh")
	}
	if _, err := os.Stat(script); err != nil {
		t.Skip("tokens-copy.sh is not here: " + script)
	}
	abs, err := filepath.Abs("runpage/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", script, "--check", abs).CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && exit.ExitCode() == 2:
		t.Skipf("the script refuses its source (an older script than the adopted tokens?): %s", out)
	default:
		t.Errorf("runpage/tokens.css is not the current copy: %v\n%s", err, out)
	}
}

// The page's fonts are the old page's, byte for byte.
func TestRunPageFontsAreTheOldPagesFonts(t *testing.T) {
	for _, f := range []string{"Inter-Regular.woff2", "Inter-SemiBold.woff2", "JetBrainsMono-Regular.woff2", "JetBrainsMono-SemiBold.woff2"} {
		if runPageFile(t, "fonts/"+f) != string(read(t, "fonts/"+f)) {
			t.Errorf("fonts/%s differs from the old page's", f)
		}
	}
}

// runs.js holds the rules of the list: which group a run is in, the counts of the bar, the tab's title and the words
// of a row. Its cases are in testdata/runpage/runs.test.js, run by node.
func TestRunPageRulesOfTheList(t *testing.T) {
	node := nodeOrSkip(t)
	out, err := exec.Command(node, "testdata/runpage/runs.test.js", "runpage/runs.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
}

// The scripts: mode.js runs at once, in the head, so the page is never drawn in the other mode; the others wait for the
// body (defer), since they read it.
func TestRunPageScriptsWaitForTheBody(t *testing.T) {
	html := pageOf(t, runPageServer(t, true))
	tags := regexp.MustCompile(`<script[^>]*>`).FindAllString(html, -1)
	want := map[string]bool{"a/mode.js": false, "a/motion.js": false, "a/runs.js": true, "a/run.js": true, "a/layout.js": true, "a/map.js": true, "a/mapview.js": true, "a/detail.js": true, "a/page.js": true}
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
