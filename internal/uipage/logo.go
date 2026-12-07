package uipage

import (
	"regexp"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
)

// The logo of the mode (spec §4.2, change ui-design-quality). A page is one document for both modes, and markup names
// a logo by its file of light mode, which cannot be read on a dark background. So where a page shows a logo, Odin
// writes two pictures, the file of light mode and then the file of dark mode, each marked with its mode, and the
// page's stylesheet hides the one that is not of the mode. No script chooses.

// The pictures of light mode that have one of dark mode. A company always has a logo, and may have a mark. The file
// names are the list (brand tools spec), and Gungnir holds the rule that names the file of dark mode
// (schema.DarkImage), so the check that refuses that file in a prototype and the page that shows it read one source.
const (
	logo = "logo/logo.svg"
	mark = "logo/mark.svg"
)

// logoStyles are the rules of the page's stylesheet that hide the picture that is not of the mode. The mode is dark as
// tokens.css has it: when the person set it (data-theme="dark" on the root), or when the system's is dark and the
// person did not set light. A rule only hides, so the picture of the mode keeps the display its component gives it.
const logoStyles = `:root[data-theme="dark"] [data-logo="light"], :root[data-theme="light"] [data-logo="dark"] { display: none !important; }
@media (prefers-color-scheme: dark) { :root:not([data-theme="light"]) [data-logo="light"] { display: none !important; } }
@media not all and (prefers-color-scheme: dark) { :root:not([data-theme="dark"]) [data-logo="dark"] { display: none !important; } }
`

var (
	// The check writes markup with every quote and bracket of a text or a value escaped, so a tag is found as text.
	imgTag   = regexp.MustCompile(`<img( [^>]*)?>`)
	logoMark = regexp.MustCompile(` data-logo="[^"]*"`)
	idAttr   = regexp.MustCompile(` id="[^"]*"`)
)

// modeLogos writes the logo of each mode into body, markup as the check wrote it: after each picture that shows the
// logo or the mark by its file of light mode comes the same picture with the file of dark mode, the first marked
// data-logo="light" and the second data-logo="dark". The second has no id, which a page holds once. data-logo is
// Odin's mark: one that the markup brought is not kept.
func modeLogos(body string) string {
	body = logoMark.ReplaceAllString(body, "")
	return imgTag.ReplaceAllStringFunc(body, func(tag string) string {
		for _, light := range schema.PrototypeImages() {
			src, darkFile := ` src="`+light+`"`, schema.DarkImage(light)
			if darkFile == "" || !strings.Contains(tag, src) { // a picture with one file for both modes, or another picture
				continue
			}
			open := strings.TrimSuffix(tag, ">")
			dark := strings.Replace(idAttr.ReplaceAllString(open, ""), src, ` src="`+darkFile+`"`, 1)
			return open + ` data-logo="light">` + dark + ` data-logo="dark">`
		}
		return tag
	})
}

// missingMark is the first file of the mark that in lacks, or "" for a company that has a mark: its file of each mode.
func missingMark(in *design.Input) string {
	for _, name := range []string{mark, schema.DarkImage(mark)} {
		if _, ok := in.File(name); !ok {
			return name
		}
	}
	return ""
}

// logoProblems says why body, markup as the check wrote it, may not show the mark: the company has none.
func logoProblems(body string, in *design.Input) []string {
	if !strings.Contains(body, ` src="`+mark+`"`) {
		return nil
	}
	if name := missingMark(in); name != "" {
		return []string{"the page shows " + mark + ", and the company's design input holds no mark (it has no " + name + "): show " + logo}
	}
	return nil
}
