package uipage

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// A shell drawn alone (change ui-design-quality, spec §4.2): Odin measures each shell of an outline on a page of its
// own, before any screen session, so a fault of the shell goes to the session that wrote it. The page is written as
// a screen's is, with an empty page frame where the screen's main would be.

func TestTheOwnPageOfAShellHoldsItsHeaderAnEmptyFrameAndItsFooter(t *testing.T) {
	in := fixture(t)
	u := shelled()
	screens := sharedBy(u).Screens
	files, err := ShellFiles(in, u.Shells[0], screens)
	if err != nil {
		t.Fatalf("ShellFiles() = %v", err)
	}
	got := map[string]string{}
	for _, f := range files {
		if _, twice := got[f.Path]; twice {
			t.Errorf("the files of the shell hold %s twice", f.Path)
		}
		got[f.Path] = string(f.Data)
	}
	// The page has a name no page of a screen or of a state has: neither id holds an underscore.
	name := ShellPage("site")
	if name != "site._shell.html" || regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*)?\.html$`).MatchString(name) {
		t.Errorf("the page of the shell is named %q, want site._shell.html, the name of no screen's page", name)
	}
	page, ok := got[name]
	if !ok {
		t.Fatalf("the files of the shell hold no %s: %d files", name, len(got))
	}

	// What is around the main is what a screen's page holds, but for the link the screen's page marks as current.
	whole := pagesOf(t, u, in)
	before, main, after := around(t, name, page)
	homeBefore, _, homeAfter := around(t, "home.html", whole["home.html"])
	const mark = ` aria-current="page"`
	if !strings.Contains(homeBefore, mark) || !strings.Contains(homeAfter, mark) {
		t.Fatalf("the page of home marks no link of its shell, so the test proves nothing:\n%s", whole["home.html"])
	}
	if before != strings.ReplaceAll(homeBefore, mark, "") || after != strings.ReplaceAll(homeAfter, mark, "") {
		t.Errorf("the shell's own page does not hold the header and the footer of a page of the shell, with no link marked:\n%s", page)
	}
	if strings.Contains(page, "aria-current") {
		t.Errorf("the shell's own page marks a link as the current page, and it is the page of no screen:\n%s", page)
	}
	if main != `<main class="ds-page"></main>` {
		t.Errorf("the main of the shell's own page is %q, want the empty page frame", main)
	}
	// The empty frame is markup the prototype check accepts and writes as it is: the page is one the check could write.
	if r := schema.CheckPrototype(main, contextOf(in, screens)); len(r.Problems) != 0 || r.Body != main {
		t.Errorf("the prototype check says of the empty frame %q, and writes it as %q", r.Problems, r.Body)
	}
	// The logo of the mode, as on a screen's page.
	if !strings.Contains(before, `src="logo/logo.svg" alt="Example Studio" width="120" data-logo="light">`) ||
		!strings.Contains(before, `src="logo/logo-dark.svg" alt="Example Studio" width="120" data-logo="dark">`) {
		t.Errorf("the shell's own page does not show the logo of each mode:\n%s", before)
	}
	// The head is a screen's, with the shell's name as the title.
	head, _, _ := strings.Cut(page, "<body>")
	wantHead, _, _ := strings.Cut(whole["home.html"], "<body>")
	title := regexp.MustCompile(`<title>[^<]+</title>`)
	if head != title.ReplaceAllString(wantHead, "<title>site</title>") || !title.MatchString(wantHead) {
		t.Errorf("the head of the shell's own page is\n%s\nwant a screen's, with the title site:\n%s", head, wantHead)
	}

	// Beside the page is what a screen's page loads, each file the same. recipes.css holds the page's own styles and
	// no recipe: a shell shows base components only, and it is drawn before the recipes are written.
	for path, want := range whole {
		switch {
		case strings.HasSuffix(path, ".html"):
			if _, ok := got[path]; ok {
				t.Errorf("the files of the shell hold %s, the page of a screen", path)
			}
		case path == "recipes.css":
			if got[path] != pageStyles || !strings.HasPrefix(want, pageStyles) || want == pageStyles {
				t.Errorf("recipes.css of the shell's own page is not the page's styles alone:\n%s", got[path])
			}
		case got[path] != want:
			t.Errorf("%s beside the shell's own page is not the one beside a screen's", path)
		}
	}
	if len(got) != len(whole)-4+1 {
		t.Errorf("the files of the shell are %d, want the %d of the design with one page in place of four", len(got), len(whole)-3)
	}

	// A shell with a header only has no footer on its page, and a link may go to any screen of the outline.
	files, err = ShellFiles(in, schema.Shell{Name: "bare", Header: `<nav class="ds-nav" data-variant="left"><a href="login.html">Sign in</a></nav>`}, screens)
	if err != nil || len(files) == 0 || files[0].Path != "bare._shell.html" {
		t.Fatalf("ShellFiles() of a shell with no footer = %d files, %v", len(files), err)
	}
	if _, _, after := around(t, "bare._shell.html", string(files[0].Data)); after != "" {
		t.Errorf("a shell with no footer has %q after its main", after)
	}
}

func TestTheOwnPageOfAShellTheCheckRefusesIsNotWritten(t *testing.T) {
	in := fixture(t)
	screens := sharedBy(shelled()).Screens
	for name, c := range map[string]struct {
		shell schema.Shell
		want  string
	}{
		"a script in the header": {schema.Shell{Name: "site", Header: `<script>alert(1)</script>`}, "/header: "},
		"a class of its own":     {schema.Shell{Name: "site", Header: siteHeader, Footer: `<footer class="hero"><p>x</p></footer>`}, "/footer: "},
		"a link to no screen":    {schema.Shell{Name: "site", Header: `<nav class="ds-nav" data-variant="left"><a href="cart.html">Cart</a></nav>`}, "cart.html"},
	} {
		files, err := ShellFiles(in, c.shell, screens)
		var ve *schema.ValidationError
		if !errors.As(err, &ve) || len(files) != 0 || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "/shells/") {
			t.Errorf("%s: ShellFiles() = %d files, %v; want no file and a problem that names %s, by its place in the shell", name, len(files), err, c.want)
		}
	}
}
