package uipage

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
)

// The shell of a screen (spec §4.2, change ui-design-quality): the outline holds each shell once, as prototype markup,
// and Odin writes its header before the prototype of every screen that names it and its footer after it. So the
// navigation is the same on each of those pages, but for the link to the page itself, which Odin marks.

// frame is a shell as Odin writes it: the markup of its header and of its footer, as the check wrote them again. The
// zero frame is the one of a screen that names no shell.
type frame struct{ header, footer string }

var (
	// The check writes markup with every quote and bracket of a text or a value escaped, so a tag is found as text.
	anchorTag   = regexp.MustCompile(`<a( [^>]*)?>`)
	anchorHref  = regexp.MustCompile(` href="([^"#]*)(#[^"]*)?"`)
	currentMark = regexp.MustCompile(` aria-current="[^"]*"`)
)

// around is the body of the page of screen: the shell's header, then main, the prototype's one main element as the
// check wrote it, then the shell's footer. The page of a state is its screen's, so it takes the screen's id.
func (f frame) around(screen, main string) string {
	parts := []string{main}
	if f.header != "" {
		parts = []string{current(f.header, screen), main}
	}
	if f.footer != "" {
		parts = append(parts, current(f.footer, screen))
	}
	return strings.Join(parts, "\n")
}

// current marks, in the markup of a shell, each link to the page of screen with aria-current="page", and no other
// element: a shell is written on many pages, so what its own markup calls current is true on one of them at most.
func current(markup, screen string) string {
	markup = currentMark.ReplaceAllString(markup, "")
	return anchorTag.ReplaceAllStringFunc(markup, func(tag string) string {
		if m := anchorHref.FindStringSubmatch(tag); m == nil || m[1] != screen+".html" {
			return tag
		}
		return strings.TrimSuffix(tag, ">") + ` aria-current="page">`
	})
}

// ShellProblems lists what is wrong with shells for the design input in: a header or a footer that the prototype check
// refuses with the classes and the gap steps of in's components.css and with in's button variant (schema.CheckShell),
// and one that shows a mark the company does not have. screens are the ids a link of a shell may go to. Each problem
// starts with its place, /shells/<n>/header or /shells/<n>/footer. The contract's own check reads a shell without the
// classes, the steps and the variant, which only the design input holds: Odin runs this one on the outline before any
// screen session starts, and on the joined design.
func ShellProblems(shells []schema.Shell, screens []string, in *design.Input) []string {
	_, problems := readShells(shells, screens, in)
	return problems
}

// readShells checks shells and returns the frame of each by its name, and the problems found.
func readShells(shells []schema.Shell, screens []string, in *design.Input) (map[string]frame, []string) {
	ctx := contextOf(in, screens)
	frames := map[string]frame{}
	var problems []string
	for i, sh := range shells {
		f, found := readShell(sh, ctx, in)
		frames[sh.Name] = f
		for _, p := range found {
			problems = append(problems, fmt.Sprintf("/shells/%d%s", i, p))
		}
	}
	return frames, problems
}

// readShell checks one shell and returns its frame, and the problems found, each from its place in the shell: /header
// or /footer.
func readShell(sh schema.Shell, ctx schema.PrototypeContext, in *design.Input) (frame, []string) {
	header, footer := schema.CheckShell(sh.Header, ctx), schema.CheckShell(sh.Footer, ctx)
	var problems []string
	for _, part := range []struct {
		name string
		r    schema.PrototypeResult
	}{{"header", header}, {"footer", footer}} {
		for _, p := range append(part.r.Problems, logoProblems(part.r.Body, in)...) {
			problems = append(problems, "/"+part.name+": "+p)
		}
	}
	return frame{header.Body, footer.Body}, problems
}

// The page of a shell drawn alone (spec §4.2, the measured check). A fault that lives only in a shell is on the page
// of every screen that names it, and no screen session can mend it. So Odin draws each shell on a page of its own,
// before any screen session, and a fault of it goes to the session of the outline, which wrote the shell.

// emptyFrame is the main of the page of a shell drawn alone: the page frame, with nothing in it. It is the smallest
// main the prototype check accepts, and the check writes it as it is. An empty frame keeps the shell where it is on a
// screen's page, the header before a main and the footer after it, and has no element of its own that a rule could
// find a fault in.
const emptyFrame = `<main class="ds-page"></main>`

// shellMark is what the name of the page of a shell holds where the page of a state holds the state's id. An id has
// no underscore, so the page of a shell has the name of no page of a screen, whatever the two are called.
const shellMark = "_shell"

// ShellPage is the name of the page of the shell name drawn alone: <name>._shell.html.
func ShellPage(name string) string { return name + "." + shellMark + ".html" }

// ShellFiles is the folder of the page of the shell sh drawn alone: the page, ShellPage(sh.Name), and beside it what
// a screen's page loads. The page is written as a screen's is: Odin's head, the header as the check wrote it, the
// empty page frame, the footer, and the logo of each mode. No link is marked as the current page: the page is the page
// of no screen. recipes.css holds the page's own styles and no recipe, since a shell shows base components only and is
// drawn before the recipes are written: the page of a shell is the same before and after them.
//
// screens are the ids a link of the shell may go to. A shell that ShellProblems refuses has no page: the error is a
// *schema.ValidationError, and each problem starts with its place in the shell, /header or /footer.
func ShellFiles(in *design.Input, sh schema.Shell, screens []string) ([]File, error) {
	f, problems := readShell(sh, contextOf(in, screens), in)
	if err := refusal(problems); err != nil {
		return nil, err
	}
	beside, err := loaded(nil, in)
	if err != nil {
		return nil, err
	}
	return append([]File{{ShellPage(sh.Name), page(sh.Name, f.around("", emptyFrame), in)}}, beside...), nil
}
