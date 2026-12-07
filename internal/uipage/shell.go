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
		header, footer := schema.CheckShell(sh.Header, ctx), schema.CheckShell(sh.Footer, ctx)
		frames[sh.Name] = frame{header.Body, footer.Body}
		for _, part := range []struct {
			name string
			r    schema.PrototypeResult
		}{{"header", header}, {"footer", footer}} {
			for _, p := range append(part.r.Problems, logoProblems(part.r.Body, in)...) {
				problems = append(problems, fmt.Sprintf("/shells/%d/%s: %s", i, part.name, p))
			}
		}
	}
	return frames, problems
}
